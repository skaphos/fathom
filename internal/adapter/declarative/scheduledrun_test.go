/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package declarative

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/skaphos/fathom/pkg/adapter"
)

const testRunLabel = "example.io/plan"

// planCheck is a ScheduledRunCheck over an invented kind, so these tests pin the
// evaluator rather than Velero. Grace is 1h (so stuck fails after 6h) and a new
// schedule has ten days to submit its first run.
func planCheck() ScheduledRunCheck {
	return ScheduledRunCheck{
		APIVersion:        "example.io/v1",
		Kind:              "Plan",
		ListKind:          "PlanList",
		ListName:          "plans",
		PausedPath:        []string{"spec", "paused"},
		PhasePath:         []string{"status", "phase"},
		RejectedPhases:    []string{"Refused"},
		LastSubmittedPath: []string{"status", "last"},
		RunKind:           "Run",
		RunListKind:       "RunList",
		RunScheduleLabel:  testRunLabel,
		RunPhasePath:      []string{"status", "phase"},
		RunStartedPath:    []string{"status", "started"},
		RunPhases: map[string]adapter.Outcome{
			"Done":    adapter.OutcomePass,
			"Partial": adapter.OutcomeWarn,
			"Broken":  adapter.OutcomeFail,
		},
		IgnoredRunPhases:   []string{"Deleting"},
		GraceThresholdKey:  "grace",
		DefaultGrace:       time.Hour,
		FirstRunGrace:      240 * time.Hour,
		MaxAgeThresholdKey: "maxAge",
	}
}

// plan builds an accepted schedule created age ago.
func plan(name string, age time.Duration) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "example.io/v1",
		"kind":       "Plan",
		"metadata":   map[string]any{"name": name, "namespace": "ns"},
		"status":     map[string]any{"phase": "Enabled"},
	}}
	obj.SetCreationTimestamp(metav1.NewTime(time.Now().Add(-age)))
	return obj
}

// planRun builds a run of planName that started age ago.
func planRun(name, planName, phase string, age time.Duration) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "example.io/v1",
		"kind":       "Run",
		"metadata": map[string]any{
			"name": name, "namespace": "ns",
			"labels": map[string]any{testRunLabel: planName},
		},
		"status": map[string]any{"phase": phase, "started": time.Now().Add(-age).UTC().Format(time.RFC3339)},
	}}
}

// identity returns the details that say what a result checked, as opposed to what
// it found. fathomctl tells results about one target apart by them.
func identity(c adapter.CheckResult) map[string]string {
	out := map[string]string{}
	for _, k := range []string{"type", "path", "source", "recordType", "resolver", "conditionType", "field", "annotation", "key", "selector"} {
		if v, ok := c.Details[k]; ok {
			out[k] = v
		}
	}
	return out
}

// runPlans evaluates sc. It also requires every result, whatever its outcome, to be
// identified by its target alone: a schedule has only one, so it needs no detail.
func runPlans(t *testing.T, sc ScheduledRunCheck, policy adapter.FamilyPolicy, c client.Client) []adapter.CheckResult {
	t.Helper()
	policy.Enabled = true
	checks, err := sc.Evaluate(EvalContext{
		Ctx: context.Background(), Client: c, Logger: logr.Discard(), Family: "f", Policy: policy,
	})
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	targets := map[adapter.TargetRef]bool{}
	for _, c := range checks {
		if id := identity(c); len(id) != 0 || targets[c.TargetRef] {
			t.Errorf("%s result for %s: identifying details %v, or its target is not unique", c.Outcome, c.TargetRef.Name, id)
		}
		targets[c.TargetRef] = true
	}
	return checks
}

// TestScheduledRun_Outcomes has a case for every verdict score can return.
func TestScheduledRun_Outcomes(t *testing.T) {
	const h = time.Hour
	type run struct {
		phase string
		age   time.Duration
	}
	cases := []struct {
		name      string
		age       time.Duration // of the schedule; default 1000h
		phase     string        // of the schedule; default Enabled, "-" unsets it
		paused    bool
		submitted time.Duration // how long ago; 0 is never
		maxAge    string
		runs      []run
		want      adapter.Outcome
		summary   string
	}{
		{name: "complete", runs: []run{{"Done", 2 * h}}, want: adapter.OutcomePass, summary: "last finished Run is Done"},
		{name: "complete, however old", runs: []run{{"Done", 900 * h}}, want: adapter.OutcomePass, summary: "is Done"},
		{name: "incomplete", runs: []run{{"Done", 26 * h}, {"Partial", 2 * h}}, want: adapter.OutcomeWarn, summary: "is Partial"},
		{name: "always incomplete never fails", runs: []run{{"Partial", 50 * h}, {"Partial", 26 * h}, {"Partial", 2 * h}}, want: adapter.OutcomeWarn, summary: "is Partial"},
		{name: "one failure", runs: []run{{"Done", 26 * h}, {"Broken", 2 * h}}, want: adapter.OutcomeWarn, summary: "is Broken"},
		{name: "one failure, nothing else", runs: []run{{"Broken", 2 * h}}, want: adapter.OutcomeWarn, summary: "is Broken"},
		{name: "two failures", runs: []run{{"Done", 50 * h}, {"Broken", 26 * h}, {"Broken", 2 * h}}, want: adapter.OutcomeFail, summary: "two or more failed"},
		{name: "an incomplete run ends a series of failures", runs: []run{{"Broken", 50 * h}, {"Broken", 26 * h}, {"Partial", 2 * h}}, want: adapter.OutcomeWarn, summary: "is Partial"},
		{name: "replaced failures are ignored", runs: []run{{"Broken", 50 * h}, {"Broken", 26 * h}, {"Done", 2 * h}}, want: adapter.OutcomePass, summary: "is Done"},

		{name: "run in progress after a good one", runs: []run{{"Done", 26 * h}, {"Going", h / 2}}, want: adapter.OutcomePass, summary: "is Done"},
		{name: "first run in progress", age: 2 * h, submitted: h / 2, runs: []run{{"Going", h / 2}}, want: adapter.OutcomePass, summary: "first Run is in progress"},
		{name: "only a run in progress on an old schedule", submitted: h / 2, runs: []run{{"Going", h / 2}}, want: adapter.OutcomeWarn, summary: "no usable Run; one is in progress"},
		{name: "unfinished past the grace period", runs: []run{{"Done", 26 * h}, {"Going", 2 * h}}, want: adapter.OutcomeWarn, summary: "longer than the grace period"},
		{name: "unfinished past six grace periods", runs: []run{{"Done", 26 * h}, {"Going", 7 * h}}, want: adapter.OutcomeFail, summary: "more than 6 grace periods"},
		{name: "a queued run is unfinished", runs: []run{{"Done", 26 * h}, {"Queued", 7 * h}}, want: adapter.OutcomeFail, summary: "more than 6 grace periods"},
		{name: "a newer run does not hide a stuck one", runs: []run{{"Done", 26 * h}, {"Going", 7 * h}, {"Going", h / 2}}, want: adapter.OutcomeFail, summary: "more than 6 grace periods"},
		{name: "a stuck run older than a good one is ignored", runs: []run{{"Going", 26 * h}, {"Done", 2 * h}}, want: adapter.OutcomePass, summary: "is Done"},
		{name: "a run being deleted is not unfinished", runs: []run{{"Done", 26 * h}, {"Deleting", 7 * h}}, want: adapter.OutcomePass, summary: "is Done"},

		{name: "runs expired or deleted", submitted: 2 * h, want: adapter.OutcomeWarn, summary: "no longer exists, and none is usable"},
		{name: "only a run being deleted is left", submitted: 2 * h, runs: []run{{"Deleting", 2 * h}}, want: adapter.OutcomeWarn, summary: "no longer exists, and none is usable"},
		// Good runs expired first, or the newest run was deleted: old failures say
		// nothing about the last submission.
		{name: "old failures outlive the good runs", submitted: 2 * h, runs: []run{{"Broken", 90 * h}, {"Broken", 80 * h}}, want: adapter.OutcomeWarn, summary: "no longer exists, and none is usable"},
		{name: "an old stuck run outlives the good runs", submitted: 2 * h, runs: []run{{"Going", 80 * h}}, want: adapter.OutcomeWarn, summary: "no longer exists, and none is usable"},
		// The next run ends the gap, but must not bring the old failures back. Failures
		// add up across gaps of at most FirstRunGrace, 240h here.
		{name: "old failures, next run in progress", submitted: h / 2, runs: []run{{"Broken", 900 * h}, {"Broken", 800 * h}, {"Going", h / 2}}, want: adapter.OutcomeWarn, summary: "no usable Run; one is in progress"},
		{name: "one old failure and one new", submitted: 2 * h, runs: []run{{"Broken", 800 * h}, {"Broken", 2 * h}}, want: adapter.OutcomeWarn, summary: "last finished Run is Broken"},
		{name: "always failing at the longest cadence that adds up", submitted: 230 * h, runs: []run{{"Broken", 465 * h}, {"Broken", 230 * h}}, want: adapter.OutcomeFail, summary: "two or more failed"},
		{name: "the same with its next run in progress", submitted: h / 2, runs: []run{{"Broken", 465 * h}, {"Broken", 230 * h}, {"Going", h / 2}}, want: adapter.OutcomeFail, summary: "two or more failed"},
		{name: "always failing at a slower cadence", submitted: 2 * h, runs: []run{{"Broken", 502 * h}, {"Broken", 252 * h}, {"Broken", 2 * h}}, want: adapter.OutcomeWarn, summary: "last finished Run is Broken"},
		{name: "failures since a usable run add up across any gap", submitted: 2 * h, runs: []run{{"Done", 900 * h}, {"Broken", 800 * h}, {"Broken", 2 * h}}, want: adapter.OutcomeFail, summary: "two or more failed"},
		{name: "failures up to the last submission still fail", submitted: 2 * h, runs: []run{{"Broken", 26 * h}, {"Broken", 2 * h}}, want: adapter.OutcomeFail, summary: "two or more failed"},
		{name: "last run starts within clock skew of its submission", submitted: 2 * h, runs: []run{{"Broken", 26 * h}, {"Broken", 2*h + 4*time.Minute}}, want: adapter.OutcomeFail, summary: "two or more failed"},
		{name: "a usable run is judged even if a later one is gone", submitted: 2 * h, runs: []run{{"Done", 26 * h}}, want: adapter.OutcomePass, summary: "is Done"},
		{name: "future submission time does not hide failures", submitted: -100 * h, runs: []run{{"Broken", 26 * h}, {"Broken", 2 * h}}, want: adapter.OutcomeFail, summary: "two or more failed"},
		{name: "runs gone, past the maximum age", submitted: 2 * h, maxAge: "20h", want: adapter.OutcomeFail, summary: "maximum age"},
		{name: "new and idle", age: 200 * h, want: adapter.OutcomePass, summary: "has not submitted a Run yet"},
		{name: "never submitted", want: adapter.OutcomeWarn, summary: "never submitted"},
		{name: "just created, no phase", age: h / 2, phase: "-", want: adapter.OutcomePass, summary: "has not submitted a Run yet"},
		{name: "never processed", age: 2 * h, phase: "-", want: adapter.OutcomeWarn, summary: "not been processed"},

		{name: "paused", paused: true, runs: []run{{"Broken", 26 * h}, {"Broken", 2 * h}}, want: adapter.OutcomeWarn, summary: "is paused"},
		{name: "rejected", phase: "Refused", runs: []run{{"Done", 2 * h}}, want: adapter.OutcomeFail, summary: "Refused and will not run"},

		{name: "within the maximum age", maxAge: "30h", runs: []run{{"Done", 26 * h}}, want: adapter.OutcomePass, summary: "is Done"},
		{name: "past the maximum age", maxAge: "20h", runs: []run{{"Done", 26 * h}}, want: adapter.OutcomeFail, summary: "maximum age"},
		{name: "past the maximum age with a run in progress", maxAge: "20h", runs: []run{{"Done", 26 * h}, {"Going", h / 2}}, want: adapter.OutcomeFail, summary: "maximum age"},
		{name: "never submitted, past the maximum age", age: 26 * h, maxAge: "20h", want: adapter.OutcomeFail, summary: "maximum age"},
		{name: "new, within the maximum age", age: 2 * h, maxAge: "20h", want: adapter.OutcomePass, summary: "has not submitted"},
		{name: "zero maximum age is off", maxAge: "0", runs: []run{{"Done", 900 * h}}, want: adapter.OutcomePass, summary: "is Done"},

		// A future date must neither count as progress nor outrank real runs.
		{name: "future unfinished run", runs: []run{{"Broken", 26 * h}, {"Broken", 2 * h}, {"Going", -100 * h}}, want: adapter.OutcomeFail, summary: "two or more failed"},
		{name: "future good run", runs: []run{{"Broken", 26 * h}, {"Broken", 2 * h}, {"Done", -100 * h}}, want: adapter.OutcomeFail, summary: "two or more failed"},
		{name: "clock skew is tolerated", runs: []run{{"Broken", 2 * h}, {"Done", -time.Minute}}, want: adapter.OutcomePass, summary: "is Done"},

		// Operations that change a schedule without anything being wrong.
		{name: "recreated or restored with older good runs", age: h / 2, runs: []run{{"Done", 900 * h}}, want: adapter.OutcomePass, summary: "is Done"},
		{name: "unpaused long after its last run", submitted: 2 * h, runs: []run{{"Done", 900 * h}}, want: adapter.OutcomePass, summary: "is Done"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.age == 0 {
				tc.age = 1000 * h
			}
			p := plan("p", tc.age)
			if tc.phase == "-" {
				unstructured.RemoveNestedField(p.Object, "status", "phase")
			} else if tc.phase != "" {
				_ = unstructured.SetNestedField(p.Object, tc.phase, "status", "phase")
			}
			if tc.submitted != 0 {
				_ = unstructured.SetNestedField(p.Object, time.Now().Add(-tc.submitted).UTC().Format(time.RFC3339), "status", "last")
			}
			_ = unstructured.SetNestedField(p.Object, tc.paused, "spec", "paused")
			objs := []clientObject{p}
			for i, r := range tc.runs {
				objs = append(objs, planRun("r"+strconv.Itoa(i), "p", r.phase, r.age))
			}
			policy := adapter.FamilyPolicy{}
			if tc.maxAge != "" {
				policy.Thresholds = map[string]string{"maxAge": tc.maxAge}
			}
			checks := runPlans(t, planCheck(), policy, newFakeClient(t, objs...))
			if len(checks) != 1 {
				t.Fatalf("got %d results, want one per schedule: %#v", len(checks), checks)
			}
			assertHasOutcome(t, checks, "Plan", "p", tc.want, tc.summary)
		})
	}
}

// A schedule that always fails must stay failed while its next run is in
// progress, and the verdict must not flap as that run comes and goes.
func TestScheduledRun_AlwaysFailingIsStableAcrossARun(t *testing.T) {
	base := []clientObject{plan("p", 1000*time.Hour),
		planRun("a", "p", "Broken", 50*time.Hour), planRun("b", "p", "Broken", 26*time.Hour)}
	for name, next := range map[string]*unstructured.Unstructured{
		"before": nil,
		"queued": planRun("c", "p", "Queued", 0),
		"during": planRun("c", "p", "Going", time.Minute),
		"after":  planRun("c", "p", "Broken", 2*time.Minute),
	} {
		objs := slices.Clone(base)
		if next != nil {
			objs = append(objs, next)
		}
		checks := runPlans(t, planCheck(), adapter.FamilyPolicy{}, newFakeClient(t, objs...))
		if checks[0].Outcome != adapter.OutcomeFail || !strings.Contains(checks[0].Summary, "two or more failed") {
			t.Errorf("%s the run: %s %q, want the same Fail throughout", name, checks[0].Outcome, checks[0].Summary)
		}
	}
}

// Pages arrive in any order, so folding must not depend on it.
func TestScheduledRun_FoldIgnoresOrder(t *testing.T) {
	runs := []*unstructured.Unstructured{
		planRun("a", "p", "Going", 60*time.Hour), planRun("b", "p", "Done", 50*time.Hour),
		planRun("c", "p", "Broken", 40*time.Hour), planRun("d", "p", "Going", 30*time.Hour),
		planRun("e", "p", "Broken", 20*time.Hour),
	}
	sc, now := planCheck(), time.Now()
	s := scheduleState{created: now.Add(-1000 * time.Hour)}
	var want string
	var permute func(int)
	permute = func(k int) {
		if k == len(runs) {
			h := &runHistory{}
			for _, r := range runs {
				sc.fold(h, r, runLimits{grace: time.Hour}, now)
			}
			o, summary, details := sc.score(s, h, runLimits{grace: time.Hour}, now)
			got := fmt.Sprint(o, summary, details)
			if want == "" {
				want = got
			}
			if got != want {
				t.Fatalf("order changed the verdict:\n%s\n%s", got, want)
			}
			return
		}
		for i := k; i < len(runs); i++ {
			runs[k], runs[i] = runs[i], runs[k]
			permute(k + 1)
			runs[k], runs[i] = runs[i], runs[k]
		}
	}
	permute(0)
}

func TestScheduledRun_MatchesRunsToTheirOwnSchedule(t *testing.T) {
	elsewhere := planRun("x", "bad", "Done", time.Minute)
	elsewhere.SetNamespace("other")
	unlabeled := planRun("y", "good", "Broken", time.Minute)
	unlabeled.SetLabels(nil)
	checks := runPlans(t, planCheck(), adapter.FamilyPolicy{}, newFakeClient(t,
		plan("good", 1000*time.Hour), plan("bad", 1000*time.Hour), elsewhere, unlabeled,
		planRun("orphan", "gone", "Broken", time.Hour),
		planRun("g", "good", "Done", time.Hour),
		planRun("b1", "bad", "Broken", 2*time.Hour), planRun("b2", "bad", "Broken", time.Hour)))
	if len(checks) != 2 {
		t.Fatalf("got %d results, want one per schedule: %#v", len(checks), checks)
	}
	assertHasOutcome(t, checks, "Plan", "good", adapter.OutcomePass, "is Done")
	assertHasOutcome(t, checks, "Plan", "bad", adapter.OutcomeFail, "two or more failed")
}

func TestScheduledRun_Policy(t *testing.T) {
	kept := plan("kept", 1000*time.Hour)
	kept.SetLabels(map[string]string{"tier": "gold"})
	// The selector picks schedules; the run does not carry its labels.
	c := newFakeClient(t, kept, plan("other", time.Hour), planRun("r", "kept", "Going", 7*time.Hour))
	gold := &metav1.LabelSelector{MatchLabels: map[string]string{"tier": "gold"}}

	checks := runPlans(t, planCheck(), adapter.FamilyPolicy{LabelSelector: gold}, c)
	assertHasOutcome(t, checks, "Plan", "kept", adapter.OutcomeFail, "grace periods")
	if len(checks) != 1 {
		t.Errorf("selector did not narrow schedules: %#v", checks)
	}
	checks = runPlans(t, planCheck(), adapter.FamilyPolicy{LabelSelector: gold, Thresholds: map[string]string{"grace": "2h"}}, c)
	assertHasOutcome(t, checks, "Plan", "kept", adapter.OutcomeWarn, "longer than the grace period")
	checks = runPlans(t, planCheck(), adapter.FamilyPolicy{LabelSelector: gold, Thresholds: map[string]string{"grace": "0"}}, c)
	assertHasDetail(t, checks, "Plan", "kept", "grace", "1h0m0s")

	checks = runPlans(t, planCheck(), adapter.FamilyPolicy{Namespaces: []string{"empty"}}, c)
	assertHasOutcome(t, checks, "Plan", "plans", adapter.OutcomeSkipped, "no Plan objects matched")
	assertHasDetail(t, checks, "Plan", "plans", "skipReason", "NoMatchingObjects")
	checks = runPlans(t, planCheck(), adapter.FamilyPolicy{Namespaces: []string{"empty", "ns"}}, c)
	assertHasOutcome(t, checks, "Plan", "kept", adapter.OutcomeFail, "grace periods")

	bad := &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "k", Operator: "Nope"}}}
	checks = runPlans(t, planCheck(), adapter.FamilyPolicy{LabelSelector: bad}, c)
	assertHasOutcome(t, checks, "Plan", "plans", adapter.OutcomeError, "invalid label selector")

	// An unreadable limit must be loud: it is off by default.
	for _, v := range []string{"8d", "-1h"} {
		checks = runPlans(t, planCheck(), adapter.FamilyPolicy{Thresholds: map[string]string{"maxAge": v}}, c)
		assertHasOutcome(t, checks, "Plan", "plans", adapter.OutcomeError, "threshold maxAge")
	}
}

func TestScheduledRun_ListFailures(t *testing.T) {
	failList := func(kind string, err error) client.Client {
		base := newFakeClient(t, plan("p", time.Hour)).(client.WithWatch)
		return interceptor.NewClient(base, interceptor.Funcs{
			List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
				if list.GetObjectKind().GroupVersionKind().Kind == kind {
					return err
				}
				return c.List(ctx, list, opts...)
			},
		})
	}
	noMatch := &apimeta.NoKindMatchError{GroupKind: schema.GroupKind{Group: "example.io", Kind: "Plan"}}

	checks := runPlans(t, planCheck(), adapter.FamilyPolicy{Namespaces: []string{"ns"}}, failList("RunList", errors.New("forbidden")))
	assertHasOutcome(t, checks, "Plan", "plans", adapter.OutcomeError, `failed to list Run in namespace "ns": forbidden`)
	checks = runPlans(t, planCheck(), adapter.FamilyPolicy{}, failList("PlanList", errors.New("forbidden")))
	assertHasOutcome(t, checks, "Plan", "plans", adapter.OutcomeError, "failed to list Plan in all namespaces")

	checks = runPlans(t, planCheck(), adapter.FamilyPolicy{}, failList("PlanList", noMatch))
	assertHasOutcome(t, checks, "Plan", "plans", adapter.OutcomeFail, "Plan API is not installed")
	assertHasDetail(t, checks, "Plan", "plans", adapter.DetailAbsent, "true")
	optional := planCheck()
	optional.Absence = Optional
	checks = runPlans(t, optional, adapter.FamilyPolicy{}, failList("RunList", noMatch))
	assertHasOutcome(t, checks, "Plan", "plans", adapter.OutcomeSkipped, "Run API is not installed")
}

// pagedClient serves runs pageSize at a time. before, when set, may fail a page.
func pagedClient(t *testing.T, schedules []clientObject, runs []*unstructured.Unstructured, pageSize int, before func(call, offset int) error) client.Client {
	t.Helper()
	calls := 0
	return interceptor.NewClient(newFakeClient(t, schedules...).(client.WithWatch), interceptor.Funcs{
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			out := list.(*unstructured.UnstructuredList)
			if out.GetKind() != "RunList" {
				return c.List(ctx, list, opts...)
			}
			o := new(client.ListOptions).ApplyOptions(opts)
			if o.Limit <= 0 {
				t.Error("runs listed without a page limit")
			}
			if len(out.Items) != 0 {
				t.Error("previous page was handed back to the client")
			}
			offset, _ := strconv.Atoi(o.Continue)
			calls++
			if before != nil {
				if err := before(calls, offset); err != nil {
					return err
				}
			}
			end := min(offset+pageSize, len(runs))
			for _, r := range runs[offset:end] {
				out.Items = append(out.Items, *r)
			}
			if end < len(runs) {
				out.SetContinue(strconv.Itoa(end))
			}
			return nil
		},
	})
}

func TestScheduledRun_FoldsEveryPage(t *testing.T) {
	// The newest run, and so the verdict, is on the last of four pages.
	var runs []*unstructured.Unstructured
	for i := range 9 {
		runs = append(runs, planRun(fmt.Sprint(i), "p", "Broken", time.Duration(20-i)*time.Hour))
	}
	runs = append(runs, planRun("last", "p", "Done", time.Hour))
	schedules := []clientObject{plan("p", 1000*time.Hour)}

	offsets := []int{}
	c := pagedClient(t, schedules, runs, 3, func(_, offset int) error { offsets = append(offsets, offset); return nil })
	checks := runPlans(t, planCheck(), adapter.FamilyPolicy{}, c)
	assertHasOutcome(t, checks, "Plan", "p", adapter.OutcomePass, "is Done")
	if !slices.Equal(offsets, []int{0, 3, 6, 9}) {
		t.Errorf("read pages at %v", offsets)
	}
}

func TestScheduledRun_RestartsOnExpiredToken(t *testing.T) {
	// One failure on the first page. Counting it again after the restart would
	// make two, and a Fail.
	runs := []*unstructured.Unstructured{
		planRun("a", "p", "Broken", time.Hour), planRun("b", "p", "Done", 30*time.Hour), planRun("c", "p", "Done", 40*time.Hour),
	}
	schedules := []clientObject{plan("p", 1000*time.Hour)}
	expired := apierrors.NewResourceExpired("continue token expired")

	c := pagedClient(t, schedules, runs, 1, func(call, _ int) error {
		if call == 3 {
			return expired
		}
		return nil
	})
	checks := runPlans(t, planCheck(), adapter.FamilyPolicy{}, c)
	assertHasOutcome(t, checks, "Plan", "p", adapter.OutcomeWarn, "is Broken")

	calls := 0
	c = pagedClient(t, schedules, runs, 1, func(_, offset int) error {
		calls++
		if offset > 0 {
			return expired
		}
		return nil
	})
	checks = runPlans(t, planCheck(), adapter.FamilyPolicy{}, c)
	assertHasOutcome(t, checks, "Plan", "plans", adapter.OutcomeError, "continue token expired")
	if want := 2 * (builtInPageRestarts + 1); calls != want {
		t.Errorf("made %d calls, want the restarts bounded at %d", calls, want)
	}
}

func TestScheduledRun_StopsBetweenPagesWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	c := pagedClient(t, []clientObject{plan("p", time.Hour)},
		[]*unstructured.Unstructured{planRun("a", "p", "Done", time.Hour), planRun("b", "p", "Done", time.Hour)}, 1,
		func(int, int) error { calls++; cancel(); return nil })
	checks, err := planCheck().Evaluate(EvalContext{Ctx: ctx, Client: c, Logger: logr.Discard(), Family: "f"})
	if err != nil || len(checks) != 1 || calls != 1 {
		t.Fatalf("Evaluate = %#v, %v after %d pages; want one result after one page", checks, err, calls)
	}
	assertHasOutcome(t, checks, "Plan", "plans", adapter.OutcomeError, "context canceled")
}

func TestNewEngine_ScheduledRunValidation(t *testing.T) {
	build := func(mutate func(*ScheduledRunCheck)) error {
		sc := planCheck()
		mutate(&sc)
		_, err := NewEngine(AddonDefinition{AddonType: "x", Families: []FamilyDefinition{{Name: "f", ScheduledRuns: []ScheduledRunCheck{sc}}}})
		return err
	}
	if err := build(func(*ScheduledRunCheck) {}); err != nil {
		t.Fatalf("complete check rejected: %v", err)
	}
	for name, mutate := range map[string]func(*ScheduledRunCheck){
		"no api version":     func(s *ScheduledRunCheck) { s.APIVersion = "" },
		"no run kind":        func(s *ScheduledRunCheck) { s.RunKind = "" },
		"no run label":       func(s *ScheduledRunCheck) { s.RunScheduleLabel = "" },
		"no phases":          func(s *ScheduledRunCheck) { s.RunPhases = nil },
		"no grace":           func(s *ScheduledRunCheck) { s.DefaultGrace = 0 },
		"grace too long":     func(s *ScheduledRunCheck) { s.DefaultGrace = s.FirstRunGrace/stuckFailFactor + 1 },
		"no first-run grace": func(s *ScheduledRunCheck) { s.FirstRunGrace = 0 },
	} {
		if err := build(mutate); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
