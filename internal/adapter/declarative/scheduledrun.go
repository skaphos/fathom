/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package declarative

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/skaphos/fathom/pkg/adapter"
)

// stuckFailFactor is how many grace periods a run may stay unfinished before it
// is a Fail rather than a Warn. Velero's two long stages, pod volume backups and
// asynchronous operations, each time out after 4h by default. With a grace of 4h
// six periods is a day: three times both timeouts together, which leaves room for
// queueing and large uploads.
const stuckFailFactor = 6

// scheduleState is the part of one schedule object the check keeps.
type scheduleState struct {
	key     types.NamespacedName
	created time.Time
	paused  bool
	phase   string
	// submitted is when the last run was submitted; zero means never.
	submitted time.Time
}

// failedRun is a finished run that left nothing usable.
type failedRun struct {
	started time.Time
	phase   string
}

// runHistory is what one schedule's runs say about it, folded one run at a time
// in any order. Runs are ordered by when they started.
type runHistory struct {
	// usable is when the newest usable run started; zero means none.
	usable      time.Time
	usablePhase string
	// failed holds the newest two failed runs, newest first. Two are enough to
	// tell one failure from a series.
	failed [2]failedRun
	// unfinished holds the start of each unfinished run newer than usable.
	unfinished []time.Time
	// ignoredFuture counts runs dated in the future, which say nothing.
	ignoredFuture int
}

func (h *runHistory) addUsable(started time.Time, phase string) {
	if h.usablePhase != "" && !started.After(h.usable) {
		return
	}
	h.usable, h.usablePhase = started, phase
	h.unfinished = slices.DeleteFunc(h.unfinished, func(t time.Time) bool { return !t.After(started) })
}

func (h *runHistory) addFailed(started time.Time, phase string) {
	run := failedRun{started: started, phase: phase}
	switch {
	case h.failed[0].phase == "" || started.After(h.failed[0].started):
		h.failed = [2]failedRun{run, h.failed[0]}
	case h.failed[1].phase == "" || started.After(h.failed[1].started):
		h.failed[1] = run
	}
}

func (h *runHistory) addUnfinished(started time.Time) {
	if h.usablePhase == "" || started.After(h.usable) {
		h.unfinished = append(h.unfinished, started)
	}
}

// recentFailures counts the failed runs that describe the schedule now: 0, 1, or
// 2, where 2 means two or more.
//
// With a usable run, those are the failures since it. Without one, good runs may
// have come and gone since an old failure, so a failure counts only while the
// known runs, unfinished ones included, follow each other without a gap longer
// than maxGap. Measuring from run to run, and not from the newest run, keeps an
// always-failing schedule at the same count while its next run is in progress.
func (h *runHistory) recentFailures(maxGap time.Duration) int {
	known := slices.Clone(h.unfinished)
	for _, f := range h.failed {
		if f.phase != "" && f.started.After(h.usable) {
			known = append(known, f.started)
		}
	}
	slices.SortFunc(known, func(a, b time.Time) int { return b.Compare(a) })
	if h.usablePhase == "" {
		for i := 1; i < len(known); i++ {
			if known[i-1].Sub(known[i]) > maxGap {
				known = known[:i]
				break
			}
		}
	}
	n := 0
	for _, f := range h.failed {
		if f.phase != "" && f.started.After(h.usable) && !f.started.Before(known[len(known)-1]) {
			n++
		}
	}
	return n
}

// lastRunGone reports that the schedule's latest submission has no run left and
// nothing that remains is usable. The runs that do remain are older than that
// submission and say nothing about how it went. Once the next run is submitted
// this no longer holds, and recentFailures keeps the old failures out instead.
func (h *runHistory) lastRunGone(submitted, now time.Time) bool {
	if h.usablePhase != "" || submitted.IsZero() {
		return false
	}
	newest := h.failed[0].started
	for _, t := range h.unfinished {
		if t.After(newest) {
			newest = t
		}
	}
	if newest.IsZero() {
		return true
	}
	// A submission time in the future cannot be compared with anything.
	return submitted.Sub(now) <= clockSkewGrace && newest.Before(submitted.Add(-clockSkewGrace))
}

// Evaluate implements Evaluator for ScheduledRunCheck. It lists the schedules
// across the resolved namespaces (policy.LabelSelector narrows the schedules,
// not their runs), then the labeled runs, and emits one result per schedule; see
// score for the verdicts.
//
// Schedules are listed first. A controller creates a run before it records the
// submission, so a submission seen here always has its run in the later list,
// unless the run has since been removed.
//
// No schedules -> Skipped (NoMatchingObjects). An uninstalled API is scored by
// Absence. An unreadable maximum age, or any other read failure -> Error.
func (sc ScheduledRunCheck) Evaluate(ec EvalContext) ([]adapter.CheckResult, error) {
	started := time.Now()
	listRef := adapter.TargetRef{APIVersion: sc.APIVersion, Kind: sc.Kind, Name: sc.listName()}
	single := func(o adapter.Outcome, summary string, details map[string]string) []adapter.CheckResult {
		return []adapter.CheckResult{result(ec.Family, listRef, o, summary, details, started)}
	}
	failed := func(kind string, err error) []adapter.CheckResult {
		if resourceAbsent(err) {
			return single(absenceOutcome(effectiveAbsence(sc.Absence, ec.DefaultPosture)),
				fmt.Sprintf("%s API is not installed", kind), adapter.MarkAbsent(nil))
		}
		return single(adapter.OutcomeError, err.Error(), nil)
	}

	limits, err := sc.limits(ec.Policy)
	if err != nil {
		return single(adapter.OutcomeError, err.Error(), nil), nil
	}
	sel, err := policySelector(ec.Policy.LabelSelector)
	if err != nil {
		return single(adapter.OutcomeError, fmt.Sprintf("invalid label selector: %v", err), nil), nil
	}
	schedules, err := sc.listSchedules(ec, sel)
	if err != nil {
		return failed(sc.Kind, err), nil
	}
	if len(schedules) == 0 {
		return []adapter.CheckResult{skippedResult(ec.Family, listRef,
			fmt.Sprintf("no %s objects matched", sc.Kind), "NoMatchingObjects")}, nil
	}
	now := time.Now()
	histories, err := sc.listRuns(ec, schedules, now)
	if err != nil {
		return failed(sc.RunKind, err), nil
	}

	out := make([]adapter.CheckResult, 0, len(schedules))
	for _, s := range schedules {
		outcome, summary, details := sc.score(s, histories[s.key], limits, now)
		ref := adapter.TargetRef{APIVersion: sc.APIVersion, Kind: sc.Kind, Namespace: s.key.Namespace, Name: s.key.Name}
		out = append(out, result(ec.Family, ref, outcome, summary, details, now))
	}
	return out, nil
}

// runLimits are the time limits resolved from policy. A zero maxAge is off.
type runLimits struct{ grace, maxAge time.Duration }

func (sc ScheduledRunCheck) limits(policy adapter.FamilyPolicy) (runLimits, error) {
	limits := runLimits{grace: durationThreshold(policy, sc.GraceThresholdKey, sc.DefaultGrace)}
	if limits.grace == 0 {
		limits.grace = sc.DefaultGrace // Zero would fail every run as it starts.
	}
	raw := strings.TrimSpace(policy.Thresholds[sc.MaxAgeThresholdKey])
	if sc.MaxAgeThresholdKey == "" || raw == "" {
		return limits, nil
	}
	maxAge, err := time.ParseDuration(raw)
	if err != nil || maxAge < 0 {
		// The limit is off by default, so falling back to the default here would
		// silently drop the protection the policy asked for.
		return runLimits{}, fmt.Errorf("threshold %s must be a duration in hours or smaller units, such as 192h", sc.MaxAgeThresholdKey)
	}
	limits.maxAge = maxAge
	return limits, nil
}

func (sc ScheduledRunCheck) listSchedules(ec EvalContext, sel labels.Selector) ([]scheduleState, error) {
	var out []scheduleState
	for _, ns := range policyNamespaces(ec.Policy, "") {
		before := len(out)
		err := sc.walk(ec, sc.Kind, sc.ListKind, ns, sel, func(obj *unstructured.Unstructured) {
			s := scheduleState{key: client.ObjectKeyFromObject(obj), created: obj.GetCreationTimestamp().Time}
			if len(sc.PausedPath) > 0 {
				s.paused, _, _ = unstructured.NestedBool(obj.Object, sc.PausedPath...)
			}
			s.phase = nestedText(obj, sc.PhasePath)
			s.submitted, _ = time.Parse(time.RFC3339, nestedText(obj, sc.LastSubmittedPath))
			out = append(out, s)
		}, func() { out = out[:before] })
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// listRuns folds the runs of the given schedules, a page at a time, so memory
// grows with the number of schedules and not with how many runs are retained.
func (sc ScheduledRunCheck) listRuns(ec EvalContext, schedules []scheduleState, now time.Time) (map[types.NamespacedName]*runHistory, error) {
	labeled, err := labels.NewRequirement(sc.RunScheduleLabel, selection.Exists, nil)
	if err != nil {
		return nil, fmt.Errorf("invalid run label %q: %w", sc.RunScheduleLabel, err)
	}
	sel := labels.NewSelector().Add(*labeled)
	out := make(map[types.NamespacedName]*runHistory, len(schedules))
	// clearScope drops what the listing of ns has folded so far.
	clearScope := func(ns string) {
		for _, s := range schedules {
			if ns == "" || s.key.Namespace == ns {
				out[s.key] = &runHistory{}
			}
		}
	}
	for _, ns := range policyNamespaces(ec.Policy, "") {
		clearScope(ns)
		err := sc.walk(ec, sc.RunKind, sc.RunListKind, ns, sel, func(run *unstructured.Unstructured) {
			key := types.NamespacedName{Namespace: run.GetNamespace(), Name: run.GetLabels()[sc.RunScheduleLabel]}
			if h := out[key]; h != nil {
				sc.fold(h, run, now)
			}
		}, func() { clearScope(ns) })
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// walk visits every matching object in one namespace. reset must undo the visits
// made so far; it is called when the listing has to start again.
func (sc ScheduledRunCheck) walk(ec EvalContext, kind, listKind, ns string, sel labels.Selector, visit func(*unstructured.Unstructured), reset func()) error {
	gv, err := schema.ParseGroupVersion(sc.APIVersion)
	if err != nil {
		return fmt.Errorf("invalid apiVersion %q: %w", sc.APIVersion, err)
	}
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(gv.WithKind(listKind))
	err = ec.walkPages(list, func(raw client.ObjectList) error {
		page := raw.(*unstructured.UnstructuredList)
		for i := range page.Items {
			visit(&page.Items[i])
		}
		return nil
	}, reset, client.InNamespace(ns), client.MatchingLabelsSelector{Selector: sel})
	if err != nil {
		return fmt.Errorf("failed to list %s in %s: %w", kind, namespaceScope(ns), err)
	}
	return nil
}

// fold adds one run to its schedule's history. A run dated in the future is
// counted and otherwise ignored: it would outrank every real run.
func (sc ScheduledRunCheck) fold(h *runHistory, run *unstructured.Unstructured, now time.Time) {
	phase := nestedText(run, sc.RunPhasePath)
	if slices.Contains(sc.IgnoredRunPhases, phase) {
		return
	}
	// A run that is queued or was rejected has no start time yet.
	started, err := time.Parse(time.RFC3339, nestedText(run, sc.RunStartedPath))
	if err != nil {
		started = run.GetCreationTimestamp().Time
	}
	if started.Sub(now) > clockSkewGrace {
		h.ignoredFuture++
		return
	}
	achieved, finished := sc.RunPhases[phase]
	switch {
	case !finished:
		h.addUnfinished(started)
	case achieved == adapter.OutcomeFail:
		h.addFailed(started, phase)
	default:
		h.addUsable(started, phase)
	}
}

// score grades one schedule. It judges the runs that were submitted and never
// reads the cron expression, so it does not have to agree with the addon's cron
// parser about when a run was due. In order:
//
//	paused                                                  -> Warn
//	rejected by the addon                                   -> Fail
//	no usable run within the optional maximum age           -> Fail
//	nothing usable, and the last submitted run is gone      -> Warn
//	two or more recent failed runs, none usable since       -> Fail
//	a run since the last usable one unfinished for 6x grace -> Fail
//	a run since the last usable one unfinished for 1x grace -> Warn
//	one recent failed run, none usable since                -> Warn
//	newest usable run incomplete                            -> Warn
//	newest usable run complete                              -> Pass
//	nothing usable, a run in progress on a new schedule     -> Pass
//	nothing usable, a run in progress on an old schedule    -> Warn
//	nothing submitted for longer than expected              -> Warn
//	nothing submitted yet                                   -> Pass
//
// No verdict that an unfinished run can lead to comes before a Fail, so starting
// a new run never softens one. The exception is a run that starts after a gap
// longer than FirstRunGrace with nothing usable left: see recentFailures.
func (sc ScheduledRunCheck) score(s scheduleState, h *runHistory, limits runLimits, now time.Time) (adapter.Outcome, string, map[string]string) {
	details := map[string]string{"grace": limits.grace.String()}
	stamp := func(key string, t time.Time) { details[key] = t.UTC().Format(time.RFC3339) }
	if limits.maxAge > 0 {
		details["maxAge"] = limits.maxAge.String()
	}
	if h.ignoredFuture > 0 {
		details["ignoredFutureRuns"] = strconv.Itoa(h.ignoredFuture)
	}
	hasUsable := h.usablePhase != ""
	ageFrom := s.created
	if hasUsable {
		stamp("lastUsableRun", h.usable)
		ageFrom = h.usable
	}
	failures := h.recentFailures(sc.FirstRunGrace)
	if failures > 0 {
		stamp("lastFailedRun", h.failed[0].started)
		details["lastFailedPhase"] = h.failed[0].phase
	}
	var stuckFor time.Duration
	if len(h.unfinished) > 0 {
		oldest := slices.MinFunc(h.unfinished, time.Time.Compare)
		stamp("oldestUnfinishedRun", oldest)
		stuckFor = now.Sub(oldest)
	}

	switch {
	case s.paused:
		return adapter.OutcomeWarn, fmt.Sprintf("%s is paused", sc.Kind), details
	case slices.Contains(sc.RejectedPhases, s.phase):
		return adapter.OutcomeFail, fmt.Sprintf("%s is %s and will not run", sc.Kind, s.phase), details
	case limits.maxAge > 0 && now.Sub(ageFrom) > limits.maxAge:
		return adapter.OutcomeFail, fmt.Sprintf("%s has no usable %s within the maximum age", sc.Kind, sc.RunKind), details
	case h.lastRunGone(s.submitted, now):
		return adapter.OutcomeWarn, fmt.Sprintf("Its latest %s no longer exists, and none is usable", sc.RunKind), details
	case failures > 1:
		return adapter.OutcomeFail, fmt.Sprintf("%s has two or more failed %s runs since the last usable one; the newest is %s", sc.Kind, sc.RunKind, h.failed[0].phase), details
	case stuckFor > stuckFailFactor*limits.grace:
		return adapter.OutcomeFail, fmt.Sprintf("%s has a %s unfinished for more than %d grace periods", sc.Kind, sc.RunKind, stuckFailFactor), details
	case stuckFor > limits.grace:
		return adapter.OutcomeWarn, fmt.Sprintf("%s has a %s unfinished for longer than the grace period", sc.Kind, sc.RunKind), details
	case failures == 1:
		return adapter.OutcomeWarn, fmt.Sprintf("%s last finished %s is %s", sc.Kind, sc.RunKind, h.failed[0].phase), details
	case hasUsable:
		// Pass for a complete run, Warn for an incomplete one.
		return sc.RunPhases[h.usablePhase], fmt.Sprintf("%s last finished %s is %s", sc.Kind, sc.RunKind, h.usablePhase), details
	case len(h.unfinished) > 0 && now.Sub(s.created) <= sc.FirstRunGrace:
		return adapter.OutcomePass, fmt.Sprintf("%s first %s is in progress", sc.Kind, sc.RunKind), details
	case len(h.unfinished) > 0:
		return adapter.OutcomeWarn, fmt.Sprintf("%s has no usable %s; one is in progress", sc.Kind, sc.RunKind), details
	case len(sc.PhasePath) > 0 && s.phase == "" && now.Sub(s.created) > limits.grace:
		return adapter.OutcomeWarn, fmt.Sprintf("%s has not been processed since it was created", sc.Kind), details
	case now.Sub(s.created) > sc.FirstRunGrace:
		return adapter.OutcomeWarn, fmt.Sprintf("%s has never submitted a %s", sc.Kind, sc.RunKind), details
	default:
		return adapter.OutcomePass, fmt.Sprintf("%s is new and has not submitted a %s yet", sc.Kind, sc.RunKind), details
	}
}

// listName is the stable placeholder Name for list-level results, defaulting to
// Kind when ListName is unset.
func (sc ScheduledRunCheck) listName() string {
	if sc.ListName != "" {
		return sc.ListName
	}
	return sc.Kind
}

// nestedText reads a string field, or "" when the path is empty or the field is
// missing or of another type.
func nestedText(obj *unstructured.Unstructured, path []string) string {
	if len(path) == 0 {
		return ""
	}
	value, _, _ := unstructured.NestedString(obj.Object, path...)
	return value
}
