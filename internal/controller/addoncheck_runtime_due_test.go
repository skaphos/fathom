/*
SPDX-FileCopyrightText: 2027 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"context"
	"errors"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	execution "github.com/skaphos/fathom/internal/adapter/runtime"
	"github.com/skaphos/fathom/pkg/adapter"
	limits "github.com/skaphos/fathom/pkg/addondefinition"
)

// A wake is evaluated only while the check still wants a run. These tests count
// evaluations, because a dropped wake and a redundant one look alike in
// HealthReport history.

func (f *runtimeCheckFixture) evaluations() int {
	_, _, _, runs := f.counters()
	return runs
}

func (f *runtimeCheckFixture) updateStatus(mutate func(*fathomv1.AddonCheckStatus)) {
	f.t.Helper()
	check := f.check()
	mutate(&check.Status)
	if err := f.store.Status().Update(context.Background(), check); err != nil {
		f.t.Fatalf("update status: %v", err)
	}
}

// settledRuntimeFixture has completed one run and has nothing due.
func settledRuntimeFixture(t *testing.T) (*runtimeCheckFixture, *AddonCheckReconciler) {
	t.Helper()
	f := triggeredRuntimeFixture(t)
	f.scriptOutcome(adapter.OutcomePass)
	r := runtimeWiredReconciler(f, &fakeRuntimeQueue{})
	if got := r.RunRuntimeWork(context.Background(), runtimeCheckWork()); got != execution.Completed {
		t.Fatalf("first run disposition = %v, want Completed", got)
	}
	return f, r
}

func TestRuntimeWakeEvaluatesOnlyWhatIsDue(t *testing.T) {
	for _, tc := range []struct {
		name    string
		arrange func(*runtimeCheckFixture)
		want    int
	}{
		{name: "nothing due", arrange: func(*runtimeCheckFixture) {}, want: 0},
		{name: "spec edit alone", want: 1, arrange: func(f *runtimeCheckFixture) {
			check := f.check()
			check.Generation++
			f.update(check)
			// The reconciler stores this when it queues the run.
			f.updateStatus(func(s *fathomv1.AddonCheckStatus) { s.ObservedGeneration = check.Generation })
		}},
		{name: "interval alone", want: 1, arrange: func(f *runtimeCheckFixture) {
			f.advance(addonCheckInterval(f.check()))
		}},
		{name: "interval not quite elapsed", want: 0, arrange: func(f *runtimeCheckFixture) {
			f.advance(addonCheckInterval(f.check()) - 2*time.Second)
		}},
		{name: "request alone", want: 1, arrange: func(f *runtimeCheckFixture) { f.trigger("tok-1") }},
		{name: "failed attempt alone", want: 1, arrange: func(f *runtimeCheckFixture) {
			f.updateStatus(func(s *fathomv1.AddonCheckStatus) {
				apiMeta.SetStatusCondition(&s.Conditions, metav1.Condition{
					Type: addonCheckConditionReady, Status: metav1.ConditionFalse, Reason: reasonRuntimeTimeout,
					ObservedGeneration: f.check().Generation,
				})
			})
		}},
		{name: "missing history alone", want: 1, arrange: func(f *runtimeCheckFixture) {
			f.updateStatus(func(s *fathomv1.AddonCheckStatus) { s.LastReportName = "" })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, r := settledRuntimeFixture(t)
			tc.arrange(f)
			before := f.evaluations()
			if got := r.RunRuntimeWork(context.Background(), runtimeCheckWork()); got != execution.Completed {
				t.Fatalf("disposition = %v, want Completed", got)
			}
			if got := f.evaluations() - before; got != tc.want {
				t.Fatalf("the wake caused %d evaluations, want %d", got, tc.want)
			}
			if got := r.RunRuntimeWork(context.Background(), runtimeCheckWork()); got != execution.Completed {
				t.Fatalf("second disposition = %v, want Completed", got)
			}
			if got := f.evaluations() - before; got != tc.want {
				t.Fatalf("a second wake evaluated again: %d evaluations, want %d", got, tc.want)
			}
		})
	}
}

// The cache can still hold the check from before the run that answered it.
func TestRuntimeWakeIsJudgedPastTheCache(t *testing.T) {
	f := triggeredRuntimeFixture(t)
	f.scriptOutcome(adapter.OutcomePass)
	f.trigger("tok-1")
	stale := f.check()
	r := runtimeWiredReconciler(f, &fakeRuntimeQueue{})
	r.APIReader = f.store
	r.Client = interceptor.NewClient(f.cached, interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if check, ok := obj.(*fathomv1.AddonCheck); ok {
				stale.DeepCopyInto(check)
				return nil
			}
			return c.Get(ctx, key, obj, opts...)
		},
	})
	for range 2 {
		if got := r.RunRuntimeWork(context.Background(), runtimeCheckWork()); got != execution.Completed {
			t.Fatalf("disposition = %v, want Completed", got)
		}
	}
	if got := f.evaluations(); got != 1 {
		t.Fatalf("a stale cache caused %d evaluations, want 1", got)
	}
}

// A pool worker is one of a few, so a read that never answers must give it back.
func TestRuntimeWakeReadsAreCapped(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stalls func(client.Object) bool
	}{
		{name: "check", stalls: func(obj client.Object) bool { _, ok := obj.(*fathomv1.AddonCheck); return ok }},
		{name: "report lookup", stalls: func(obj client.Object) bool { _, ok := obj.(*fathomv1.HealthReport); return ok }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, r := settledRuntimeFixture(t)
			settled := f.check().Status
			before := f.evaluations()
			var stall bool
			var read context.Context
			r.Client = interceptor.NewClient(f.cached, interceptor.Funcs{
				Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					if !tc.stalls(obj) {
						return c.Get(ctx, key, obj, opts...)
					}
					read = ctx
					if stall {
						<-ctx.Done()
						return ctx.Err()
					}
					return c.Get(ctx, key, obj, opts...)
				},
			})

			if got := r.RunRuntimeWork(t.Context(), runtimeCheckWork()); got != execution.Completed {
				t.Fatalf("disposition = %v, want Completed", got)
			}
			if deadline, ok := read.Deadline(); !ok || time.Until(deadline) > limits.MaxRequestDuration {
				t.Errorf("the read deadline is %v (set %v), want at most the per-request cap", deadline, ok)
			}
			if read.Err() == nil {
				t.Error("the read context was not released after the read")
			}

			stall, r.readTimeout = true, 10*time.Millisecond
			// Bounds the test if the cap is missing.
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			if got := r.RunRuntimeWork(ctx, runtimeCheckWork()); got != execution.Retry {
				t.Errorf("disposition = %v, want Retry", got)
			}
			if ctx.Err() != nil {
				t.Error("the stalled read held the worker until its own deadline")
			}
			if got := f.evaluations() - before; got != 0 {
				t.Errorf("a stalled read caused %d evaluations", got)
			}
			if !equality.Semantic.DeepEqual(f.check().Status, settled) {
				t.Error("a stalled read changed status")
			}
		})
	}
}

// One request, a reconcile during its run, and a failure that starts as soon as
// the run is over. The duplicate wake has nothing to do, so the failure is not
// its to report or retry with evaluations.
func TestDuplicateRuntimeWakeIgnoresFailuresAfterTheRun(t *testing.T) {
	for _, tc := range []struct {
		name string
		// fail starts the failure and returns what ends it.
		fail func(*runtimeCheckFixture, *bool) func()
		// retries reports whether the wake is queued again while it lasts.
		retries bool
	}{
		{name: "admission refused", fail: func(f *runtimeCheckFixture, _ *bool) func() {
			f.session.admitErr = errors.New("draining")
			return func() { f.session.admitErr = nil }
		}},
		{name: "pre-run fence", fail: func(f *runtimeCheckFixture, _ *bool) func() {
			binding := f.binding()
			binding.Spec.Enabled = false
			f.update(binding)
			return func() {
				restored := f.binding()
				restored.Spec.Enabled = true
				f.update(restored)
			}
		}},
		{name: "report lookup", retries: true, fail: func(_ *runtimeCheckFixture, lookupFails *bool) func() {
			*lookupFails = true
			return func() { *lookupFails = false }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := triggeredRuntimeFixture(t)
			scheduler := execution.NewScheduler(func() float64 { return 0 })
			r := runtimeWiredReconciler(f, scheduler)
			lookupFails := false
			r.Client = interceptor.NewClient(f.cached, interceptor.Funcs{
				Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					if _, report := obj.(*fathomv1.HealthReport); report && lookupFails {
						return errors.New("synthetic report lookup failure")
					}
					return c.Get(ctx, key, obj, opts...)
				},
			})
			f.script(func(context.Context, adapter.Request) (adapter.Result, error) {
				reconcileRuntimeCheck(t, r)
				return adapter.Result{Checks: []adapter.CheckResult{{Family: "health", Outcome: adapter.OutcomePass}}}, nil
			})
			f.trigger("tok-1")
			reconcileRuntimeCheck(t, r)

			now := time.Now()
			work := func() (wakes int) {
				for admission, _ := scheduler.Next(now); admission != nil; admission, _ = scheduler.Next(now) {
					admission.Finish(r.RunRuntimeWork(context.Background(), admission.Work()), now)
					if wakes++; wakes > 10 {
						t.Fatal("the check keeps being queued without backoff")
					}
				}
				return wakes
			}
			admission, _ := scheduler.Next(now)
			admission.Finish(r.RunRuntimeWork(context.Background(), admission.Work()), now)
			settled := f.check().Status

			recovered := tc.fail(f, &lookupFails)
			wakes := 0
			for range 5 {
				wakes += work()
				now = now.Add(time.Minute)
			}
			during := f.evaluations()
			if status := f.check().Status; !equality.Semantic.DeepEqual(status, settled) {
				t.Errorf("a wake with nothing to do changed status: Ready = %+v", runtimeReadyCondition(t, f.check()))
			}
			if tc.retries && wakes < 2 {
				t.Errorf("the wake was not retried while the lookup failed")
			}
			if !tc.retries && wakes != 1 {
				t.Errorf("the duplicate wake was admitted %d times, want once", wakes)
			}
			recovered()
			for range 3 {
				work()
				now = now.Add(time.Minute)
			}
			if total := f.evaluations(); total != 1 {
				t.Errorf("one request caused %d evaluations while failing and %d after recovery, want 1 in all", during, total)
			}
		})
	}
}
