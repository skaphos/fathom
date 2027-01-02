/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package declarative

import (
	"context"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/skaphos/fathom/pkg/adapter"
)

// queuedRun builds a run submitted age ago that has not started.
func queuedRun(name, planName, phase string, age time.Duration) *unstructured.Unstructured {
	run := planRun(name, planName, phase, 0)
	unstructured.RemoveNestedField(run.Object, "status", "started")
	run.SetCreationTimestamp(metav1.NewTime(time.Now().Add(-age)))
	return run
}

// startedRun builds a run submitted and started at different times.
func startedRun(name, planName, phase string, submitted, started time.Duration) *unstructured.Unstructured {
	run := planRun(name, planName, phase, started)
	run.SetCreationTimestamp(metav1.NewTime(time.Now().Add(-submitted)))
	return run
}

func scoreRuns(t *testing.T, policy adapter.FamilyPolicy, runs ...*unstructured.Unstructured) adapter.CheckResult {
	t.Helper()
	checks := runPlans(t, planCheck(), policy, pagedClient(t, []clientObject{plan("p", 1000*time.Hour)}, runs, 500, nil))
	if len(checks) != 1 {
		t.Fatalf("got %d results, want one: %#v", len(checks), checks)
	}
	return checks[0]
}

// Timestamps have whole seconds, so runs can tie. The order the API returns them in
// must not decide, and the worse outcome must win.
func TestScheduledRun_TiedRuns(t *testing.T) {
	const at = 2 * time.Hour
	for name, tc := range map[string]struct {
		phases  []string
		want    adapter.Outcome
		summary string
	}{
		"complete and incomplete":        {[]string{"Done", "Partial"}, adapter.OutcomeWarn, "last finished Run is Partial"},
		"complete and failed":            {[]string{"Done", "Broken"}, adapter.OutcomeWarn, "last finished Run is Broken"},
		"complete and two failed":        {[]string{"Done", "Broken", "Broken"}, adapter.OutcomeFail, "two or more failed"},
		"two complete":                   {[]string{"Done", "Done"}, adapter.OutcomePass, "last finished Run is Done"},
		"complete and unfinished":        {[]string{"Done", "Going"}, adapter.OutcomeWarn, "longer than the grace period"},
		"failed in two different phases": {[]string{"Broken", "Rejected"}, adapter.OutcomeFail, "the newest is Rejected"},
	} {
		t.Run(name, func(t *testing.T) {
			sc := planCheck()
			sc.RunPhases["Rejected"] = adapter.OutcomeFail
			var runs []*unstructured.Unstructured
			for i, phase := range tc.phases {
				runs = append(runs, planRun(strconv.Itoa(i), "p", phase, at))
			}
			for range runs {
				runs = append(runs[1:], runs[0])
				for _, order := range [][]*unstructured.Unstructured{runs, reversed(runs)} {
					checks := runPlans(t, sc, adapter.FamilyPolicy{}, pagedClient(t, []clientObject{plan("p", 1000*time.Hour)}, order, 1, nil))
					assertHasOutcome(t, checks, "Plan", "p", tc.want, tc.summary)
				}
			}
		})
	}
}

func reversed(runs []*unstructured.Unstructured) []*unstructured.Unstructured {
	out := slices.Clone(runs)
	slices.Reverse(out)
	return out
}

// A run keeps the time it was submitted as it moves through its phases, so its
// age never restarts and the order of runs never changes.
func TestScheduledRun_PhaseChanges(t *testing.T) {
	const h = time.Hour
	good := planRun("good", "p", "Done", 50*h)
	for _, tc := range []struct {
		name    string
		run     *unstructured.Unstructured
		want    adapter.Outcome
		summary string
	}{
		{"queued for 25h", queuedRun("r", "p", "Queued", 25*h), adapter.OutcomeFail, "grace periods"},
		{"then just started", startedRun("r", "p", "Going", 25*h, time.Minute), adapter.OutcomeFail, "grace periods"},
		{"then complete", startedRun("r", "p", "Done", 25*h, h), adapter.OutcomePass, "is Done"},
		{"or failed", startedRun("r", "p", "Broken", 25*h, h), adapter.OutcomeWarn, "is Broken"},
		{"or rejected without starting", queuedRun("r", "p", "Broken", 25*h), adapter.OutcomeWarn, "is Broken"},
		{"or being deleted", startedRun("r", "p", "Deleting", 25*h, h), adapter.OutcomePass, "is Done"},
		// An object re-created from elsewhere is younger than the run it describes.
		{"re-created while unfinished", startedRun("r", "p", "Going", time.Minute, 25*h), adapter.OutcomeFail, "grace periods"},
	} {
		got := scoreRuns(t, adapter.FamilyPolicy{}, good, tc.run)
		if got.Outcome != tc.want || !strings.Contains(got.Summary, tc.summary) {
			t.Errorf("%s: %s %q, want %s containing %q", tc.name, got.Outcome, got.Summary, tc.want, tc.summary)
		}
	}

	// A later run that overtook a queued one in the queue does not change places
	// with it when the queued run starts.
	overtaking := startedRun("later", "p", "Done", 2*h, 2*h)
	for _, r := range []*unstructured.Unstructured{queuedRun("r", "p", "Queued", 3*h), startedRun("r", "p", "Going", 3*h, h)} {
		if got := scoreRuns(t, adapter.FamilyPolicy{}, overtaking, r); got.Outcome != adapter.OutcomePass {
			t.Errorf("overtaken run: %s %q, want Pass before and after it starts", got.Outcome, got.Summary)
		}
	}
}

// A comparable struct holds no slice or map, so the memory kept per schedule does
// not grow with its runs.
func TestScheduledRun_HistoryIsFixedSize(t *testing.T) {
	typ := reflect.TypeFor[runHistory]()
	if !typ.Comparable() {
		t.Errorf("runHistory can grow: %v", typ)
	}
}

// Ten thousand older runs must not change the verdict their newest runs give.
func TestScheduledRun_ManyRuns(t *testing.T) {
	const h = time.Hour
	for name, tc := range map[string]struct {
		newest  []*unstructured.Unstructured
		filler  string
		want    adapter.Outcome
		summary string
	}{
		"failures behind a good run":   {[]*unstructured.Unstructured{planRun("a", "p", "Done", h)}, "Broken", adapter.OutcomePass, "is Done"},
		"good runs behind two failed":  {[]*unstructured.Unstructured{planRun("a", "p", "Broken", h), planRun("b", "p", "Broken", 2*h)}, "Done", adapter.OutcomeFail, "two or more failed"},
		"unfinished behind a good run": {[]*unstructured.Unstructured{planRun("a", "p", "Done", h)}, "Going", adapter.OutcomePass, "is Done"},
		"nothing but unfinished":       {nil, "Going", adapter.OutcomeFail, "grace periods"},
		"nothing but failed":           {nil, "Broken", adapter.OutcomeFail, "two or more failed"},
	} {
		t.Run(name, func(t *testing.T) {
			runs := slices.Clone(tc.newest)
			for i := range 10000 {
				runs = append(runs, planRun("old"+strconv.Itoa(i), "p", tc.filler, time.Duration(i)*time.Minute+3*h))
			}
			for _, order := range [][]*unstructured.Unstructured{runs, reversed(runs)} {
				if got := scoreRuns(t, adapter.FamilyPolicy{}, order...); got.Outcome != tc.want || !strings.Contains(got.Summary, tc.summary) {
					t.Errorf("%s %q, want %s containing %q", got.Outcome, got.Summary, tc.want, tc.summary)
				}
			}
		})
	}
}

// expectedOutcome scores runs from the full list, the way the rules read. It is the
// reference for the fixed-size summary. All runs are usable, failed, or unfinished.
func expectedOutcome(sc ScheduledRunCheck, runs []*unstructured.Unstructured, submitted, now time.Time) adapter.Outcome {
	type item struct {
		at    time.Time
		phase string
	}
	rank := map[string]int{"Done": 0, "Partial": 1, "Broken": 2, "Going": 3}
	var all []item
	for _, r := range runs {
		at, _ := time.Parse(time.RFC3339, nestedText(r, sc.RunStartedPath))
		all = append(all, item{at, nestedText(r, sc.RunPhasePath)})
	}
	slices.SortFunc(all, func(a, b item) int { // newest first
		if c := b.at.Compare(a.at); c != 0 {
			return c
		}
		return rank[b.phase] - rank[a.phase]
	})
	since := all
	usable := slices.IndexFunc(all, func(i item) bool { return rank[i.phase] < 2 })
	if usable >= 0 {
		since = all[:usable]
	} else if !submitted.IsZero() && (len(all) == 0 || all[0].at.Before(submitted.Add(-clockSkewGrace))) {
		return adapter.OutcomeWarn
	}
	failures, inReach := 0, true
	var oldest time.Duration
	for i, r := range since {
		if usable < 0 && i > 0 && since[i-1].at.Sub(r.at) > sc.FirstRunGrace {
			inReach = false
		}
		if r.phase == "Broken" && inReach {
			failures++
		}
		if r.phase == "Going" {
			oldest = max(oldest, now.Sub(r.at))
		}
	}
	switch {
	case failures > 1, oldest > stuckFailFactor*sc.DefaultGrace:
		return adapter.OutcomeFail
	case failures == 1, oldest > sc.DefaultGrace, usable < 0, all[usable].phase == "Partial":
		return adapter.OutcomeWarn
	}
	return adapter.OutcomePass
}

func TestScheduledRun_SummaryMatchesFullHistory(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	sc := planCheck()
	seen := map[adapter.Outcome]int{}
	for i := range 20000 {
		now := time.Now()
		var runs []*unstructured.Unstructured
		phases := []string{"Going", "Broken", "Broken", "Done", "Partial"}
		if rng.IntN(2) == 0 {
			phases = phases[:3] // Nothing usable.
		}
		for j := range rng.IntN(7) {
			// Few distinct ages, so that runs tie and gaps straddle the limits.
			age := []time.Duration{0, 30 * time.Minute, 2 * time.Hour, 5 * time.Hour, 7 * time.Hour,
				100 * time.Hour, 230 * time.Hour, 300 * time.Hour, 460 * time.Hour, 700 * time.Hour}[rng.IntN(10)]
			runs = append(runs, planRun(strconv.Itoa(j), "p", phases[rng.IntN(len(phases))], age+30*time.Second))
		}
		s := scheduleState{created: now.Add(-1000 * time.Hour), phase: "Enabled"}
		if rng.IntN(2) == 0 {
			s.submitted = now.Add(-[]time.Duration{time.Minute, 7 * time.Hour, 300 * time.Hour}[rng.IntN(3)])
		}
		limits := runLimits{grace: sc.DefaultGrace}
		h := &runHistory{}
		for _, r := range runs {
			sc.fold(h, r, limits, now)
		}
		got, summary, _ := sc.score(s, h, limits, now)
		if want := expectedOutcome(sc, runs, s.submitted, now); got != want {
			var desc []string
			for _, r := range runs {
				desc = append(desc, nestedText(r, sc.RunPhasePath)+"@"+nestedText(r, sc.RunStartedPath))
			}
			t.Fatalf("case %d: %s %q, want %s\nsubmitted %v\n%s", i, got, summary, want, s.submitted, strings.Join(desc, "\n"))
		}
		seen[got]++
	}
	if len(seen) != 3 {
		t.Errorf("covered %v, want Pass, Warn, and Fail", seen)
	}
}

func TestScheduledRun_RepeatedNamespaces(t *testing.T) {
	c := newFakeClient(t, plan("p", 1000*time.Hour), planRun("r", "p", "Done", time.Hour))
	checks := runPlans(t, planCheck(), adapter.FamilyPolicy{Namespaces: []string{"ns", "other", "ns"}}, c)
	if len(checks) != 1 {
		t.Errorf("got %d results, want one for the one schedule", len(checks))
	}
}

func TestScheduledRun_EmptyMaximumAgeIsAnError(t *testing.T) {
	c := newFakeClient(t, plan("p", 1000*time.Hour), planRun("r", "p", "Done", 900*time.Hour))
	for _, v := range []string{"", "  "} {
		checks := runPlans(t, planCheck(), adapter.FamilyPolicy{Thresholds: map[string]string{"maxAge": v}}, c)
		assertHasOutcome(t, checks, "Plan", "plans", adapter.OutcomeError, "threshold maxAge")
	}
	checks := runPlans(t, planCheck(), adapter.FamilyPolicy{Thresholds: map[string]string{"grace": "2h"}}, c)
	assertHasOutcome(t, checks, "Plan", "p", adapter.OutcomePass, "is Done")
}

// With a label selector, only the runs of the selected schedules may be read.
func TestScheduledRun_SelectorAlsoNarrowsRuns(t *testing.T) {
	var objs []clientObject
	total := 2*runNameBatch + 1
	for i := range total {
		ns := "ns" + strconv.Itoa(i%2)
		for _, tier := range []string{"gold", "lead"} {
			name := fmt.Sprintf("%s-%d", tier, i)
			p, r := plan(name, 1000*time.Hour), planRun("run-"+name, name, "Done", time.Hour)
			p.SetNamespace(ns)
			r.SetNamespace(ns)
			p.SetLabels(map[string]string{"tier": tier})
			objs = append(objs, p, r)
		}
	}
	// No run can carry this name as a label value, so none is asked for.
	long := plan(strings.Repeat("x", 64), 1000*time.Hour)
	long.SetNamespace("ns0")
	long.SetLabels(map[string]string{"tier": "gold"})
	objs = append(objs, long)

	lists, read := 0, 0
	c := interceptor.NewClient(newFakeClient(t, objs...).(client.WithWatch), interceptor.Funcs{
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			err := c.List(ctx, list, opts...)
			if out := list.(*unstructured.UnstructuredList); out.GroupVersionKind().Kind == "RunList" {
				o := new(client.ListOptions).ApplyOptions(opts)
				if n := len(o.LabelSelector.String()); n > 64*(runNameBatch+1) {
					t.Errorf("selector is %d bytes long", n)
				}
				lists++
				read += len(out.Items)
			}
			return err
		},
	})
	gold := &metav1.LabelSelector{MatchLabels: map[string]string{"tier": "gold"}}
	checks := runPlans(t, planCheck(), adapter.FamilyPolicy{LabelSelector: gold}, c)
	if len(checks) != total+1 {
		t.Fatalf("got %d results, want %d", len(checks), total+1)
	}
	for _, check := range checks {
		if name := check.TargetRef.Name; len(name) < 64 && check.Outcome != adapter.OutcomePass {
			t.Errorf("%s: %s %q", name, check.Outcome, check.Summary)
		}
	}
	// 51 and 50 schedules in two namespaces, 50 names at a time.
	if read != total || lists != 3 {
		t.Errorf("read %d runs in %d lists, want only the %d selected ones in 3", read, lists, total)
	}

	lists, read = 0, 0
	runPlans(t, planCheck(), adapter.FamilyPolicy{}, c)
	if read != 2*total || lists != 1 {
		t.Errorf("without a selector: read %d runs in %d lists, want all %d in one", read, lists, 2*total)
	}
}

// A restarted listing starts only its own batch again: runs of an earlier batch
// stay counted, and its own are not counted twice.
func TestScheduledRun_RestartKeepsOtherBatches(t *testing.T) {
	var objs []clientObject
	for i := range runNameBatch + 1 {
		name := "p" + strconv.Itoa(i)
		p := plan(name, 1000*time.Hour)
		p.SetLabels(map[string]string{"tier": "gold"})
		objs = append(objs, p, planRun("run-"+name, name, "Broken", time.Hour))
	}
	calls := 0
	c := interceptor.NewClient(newFakeClient(t, objs...).(client.WithWatch), interceptor.Funcs{
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			out := list.(*unstructured.UnstructuredList)
			if out.GroupVersionKind().Kind != "RunList" {
				return c.List(ctx, list, opts...)
			}
			if calls++; calls == 3 {
				return apierrors.NewResourceExpired("expired")
			}
			err := c.List(ctx, list, opts...)
			if calls == 2 {
				out.SetContinue("next")
			}
			return err
		},
	})
	gold := &metav1.LabelSelector{MatchLabels: map[string]string{"tier": "gold"}}
	for _, check := range runPlans(t, planCheck(), adapter.FamilyPolicy{LabelSelector: gold}, c) {
		if check.Outcome != adapter.OutcomeWarn || !strings.Contains(check.Summary, "last finished Run is Broken") {
			t.Errorf("%s: %s %q, want one failure counted once", check.TargetRef.Name, check.Outcome, check.Summary)
		}
	}
	if calls != 4 {
		t.Errorf("made %d run listings, want 4", calls)
	}
}
