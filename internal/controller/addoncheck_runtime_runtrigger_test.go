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

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	execution "github.com/skaphos/fathom/internal/adapter/runtime"
	"github.com/skaphos/fathom/pkg/adapter"
)

// These tests cover the on-demand trigger for AddonChecks that the runtime pool
// executes (#443): status.lastRunTrigger must name a run that finished, so it
// may only move in the status write that publishes that run's verdict.

// triggeredRuntimeFixture is a runtime-backed check that passed moments ago and
// has nothing due except the on-demand tokens a test writes.
func triggeredRuntimeFixture(t *testing.T) *runtimeCheckFixture {
	t.Helper()
	f := newRuntimeCheckFixture(t)
	f.ready()
	// Due-ness is measured on the wall clock, so the runner must share it.
	f.clock = time.Now()
	check := f.check()
	check.Status.LastResult = string(fathomv1.HealthReportResultPass)
	check.Status.LastRunTime = &metav1.Time{Time: f.clock.Add(-time.Minute)}
	check.Status.ObservedGeneration = check.Generation
	if err := f.store.Status().Update(context.Background(), check); err != nil {
		t.Fatalf("seed the previous verdict: %v", err)
	}
	return f
}

func (f *runtimeCheckFixture) trigger(token string) {
	f.t.Helper()
	check := f.check()
	check.Annotations = map[string]string{fathomv1.AnnotationRunNow: token}
	f.update(check)
}

// scriptOutcome makes every evaluation report outcome.
func (f *runtimeCheckFixture) scriptOutcome(outcome adapter.Outcome) {
	f.script(func(context.Context, adapter.Request) (adapter.Result, error) {
		return adapter.Result{Checks: []adapter.CheckResult{{Family: "health", Outcome: outcome, Summary: "scripted"}}}, nil
	})
}

func reconcileRuntimeCheck(t *testing.T, r *AddonCheckReconciler) {
	t.Helper()
	if _, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: runtimeCheckKey()}); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
}

func runtimeCheckWork() execution.Work {
	return execution.Work{Definition: lifecycleAddon, Check: runtimeCheckKey()}
}

func TestQueuedRuntimeRunLeavesItsTriggerPending(t *testing.T) {
	for _, tc := range []struct {
		name  string
		queue *fakeRuntimeQueue
	}{
		{name: "queued", queue: &fakeRuntimeQueue{}},
		{name: "refused by the queue", queue: &fakeRuntimeQueue{err: errors.New("refused")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := triggeredRuntimeFixture(t)
			f.trigger("tok-1")
			_, _, writesBefore, _ := f.counters()

			reconcileRuntimeCheck(t, runtimeWiredReconciler(f, tc.queue))

			status := f.check().Status
			if status.LastRunTrigger != "" {
				t.Fatalf("lastRunTrigger = %q beside the previous %s before anything ran", status.LastRunTrigger, status.LastResult)
			}
			if _, _, writes, _ := f.counters(); writes != writesBefore {
				t.Errorf("queueing wrote status %d times; each write would trigger another reconcile", writes-writesBefore)
			}

			// The queue lives in memory. A restarted operator, or the next
			// leader, starts empty and must find the request still due.
			restarted := &fakeRuntimeQueue{}
			reconcileRuntimeCheck(t, runtimeWiredReconciler(f, restarted))
			if works := restarted.works(); len(works) != 1 {
				t.Fatalf("a restarted operator queued %d runs for the pending request, want 1", len(works))
			}
		})
	}
}

func TestCompletedRuntimeRunConsumesItsTriggerWithTheVerdict(t *testing.T) {
	f := triggeredRuntimeFixture(t)
	f.scriptOutcome(adapter.OutcomeFail)
	f.trigger("tok-1")

	// Run stops before the report path's second status write, so this is the
	// state the verdict's own write left behind.
	if attempt := f.runOK(); !attempt.Published {
		t.Fatalf("attempt = %+v, want a published run", attempt)
	}
	status := f.check().Status
	if status.LastRunTrigger != "tok-1" || status.LastResult != string(fathomv1.HealthReportResultFail) {
		t.Fatalf("lastRunTrigger = %q, lastResult = %q, want tok-1 and Fail in one write", status.LastRunTrigger, status.LastResult)
	}

	queue := &fakeRuntimeQueue{}
	reconcileRuntimeCheck(t, runtimeWiredReconciler(f, queue))
	if works := queue.works(); len(works) != 0 {
		t.Fatalf("a consumed trigger queued %d more runs", len(works))
	}

	// A later run without the annotation must not make the spent value due again.
	check := f.check()
	check.Annotations = nil
	f.update(check)
	f.runOK()
	if got := f.check().Status.LastRunTrigger; got != "tok-1" {
		t.Fatalf("lastRunTrigger = %q after an untriggered run, want tok-1 kept", got)
	}
}

func TestFailedRuntimeAttemptLeavesItsTriggerPending(t *testing.T) {
	for _, tc := range []struct {
		name    string
		arrange func(*runtimeCheckFixture)
		recover func(*runtimeCheckFixture)
	}{
		{
			name: "evaluation error",
			arrange: func(f *runtimeCheckFixture) {
				f.script(func(context.Context, adapter.Request) (adapter.Result, error) {
					return adapter.Result{}, errors.New("target unreachable")
				})
			},
			recover: func(f *runtimeCheckFixture) { f.scriptOutcome(adapter.OutcomeWarn) },
		},
		{
			// The binding is revoked while the run is in flight.
			name: "canceled mid-run",
			arrange: func(f *runtimeCheckFixture) {
				f.script(func(ctx context.Context, _ adapter.Request) (adapter.Result, error) {
					f.session.revoke(lifecycleAddon)
					<-ctx.Done()
					return adapter.Result{}, ctx.Err()
				})
			},
			recover: func(f *runtimeCheckFixture) {
				delete(f.session.revoked, lifecycleAddon)
				f.scriptOutcome(adapter.OutcomeWarn)
			},
		},
		{
			name:    "admission refused",
			arrange: func(f *runtimeCheckFixture) { f.session.admitErr = errors.New("draining") },
			recover: func(f *runtimeCheckFixture) { f.session.admitErr = nil },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := triggeredRuntimeFixture(t)
			f.scriptOutcome(adapter.OutcomeWarn)
			tc.arrange(f)
			f.trigger("tok-1")
			r := runtimeWiredReconciler(f, &fakeRuntimeQueue{})
			reconcileRuntimeCheck(t, r)

			if got := r.RunRuntimeWork(context.Background(), runtimeCheckWork()); got == execution.Completed {
				t.Fatal("a failed attempt reported Completed; nothing would retry the request")
			}
			status := f.check().Status
			if status.LastRunTrigger != "" {
				t.Fatalf("lastRunTrigger = %q beside the previous %s after a failed attempt", status.LastRunTrigger, status.LastResult)
			}
			if status.LatestAttemptOutcome != fathomv1.AddonCheckAttemptError {
				t.Errorf("latestAttemptOutcome = %q, want the failure reported", status.LatestAttemptOutcome)
			}

			tc.recover(f)
			if got := r.RunRuntimeWork(context.Background(), runtimeCheckWork()); got != execution.Completed {
				t.Fatalf("retry disposition = %v, want Completed", got)
			}
			status = f.check().Status
			if status.LastRunTrigger != "tok-1" || status.LastResult != string(fathomv1.HealthReportResultWarn) {
				t.Fatalf("after the retry lastRunTrigger = %q, lastResult = %q, want tok-1 and Warn", status.LastRunTrigger, status.LastResult)
			}
		})
	}
}

// A run may only answer a request it started after seeing. A newer one written
// while it runs stays due and gets its own run.
func TestRuntimeRunOvertakenByANewerTrigger(t *testing.T) {
	for _, tc := range []struct {
		name         string
		first        string
		wantConsumed string
	}{
		{name: "an on-demand run", first: "tok-1", wantConsumed: "tok-1"},
		// Passes without the #443 fix; it guards against the fix consuming a
		// request the run never saw.
		{name: "an interval run", first: "", wantConsumed: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := triggeredRuntimeFixture(t)
			if tc.first != "" {
				f.trigger(tc.first)
			}
			f.runner.barrier = func(_ context.Context, phase string) {
				if phase == runtimeBarrierAfterPreFence {
					f.trigger("tok-2")
				}
			}
			if attempt := f.runOK(); !attempt.Published {
				t.Fatalf("attempt = %+v; an annotation write must not discard the run", attempt)
			}
			f.runner.barrier = nil
			if got := f.check().Status.LastRunTrigger; got != tc.wantConsumed {
				t.Fatalf("lastRunTrigger = %q, want %q: this run began before tok-2 was written", got, tc.wantConsumed)
			}

			queue := &fakeRuntimeQueue{}
			r := runtimeWiredReconciler(f, queue)
			reconcileRuntimeCheck(t, r)
			if works := queue.works(); len(works) != 1 {
				t.Fatalf("the newer request queued %d runs, want 1", len(works))
			}
			if got := r.RunRuntimeWork(context.Background(), runtimeCheckWork()); got != execution.Completed {
				t.Fatalf("disposition = %v, want Completed", got)
			}
			if got := f.check().Status.LastRunTrigger; got != "tok-2" {
				t.Fatalf("lastRunTrigger = %q, want tok-2", got)
			}
		})
	}
}

// A request stays due for the whole run that answers it, so a reconcile during
// that run queues the check again. The extra wake must not evaluate again.
func TestReconcileDuringARuntimeRunDoesNotEvaluateTwice(t *testing.T) {
	for _, tc := range []struct {
		name    string
		arrange func(*runtimeCheckFixture)
	}{
		{name: "request", arrange: func(f *runtimeCheckFixture) { f.trigger("tok-1") }},
		{name: "request with a spec edit", arrange: func(f *runtimeCheckFixture) {
			check := f.check()
			check.Generation++
			check.Annotations = map[string]string{fathomv1.AnnotationRunNow: "tok-1"}
			f.update(check)
		}},
		{name: "first run", arrange: func(f *runtimeCheckFixture) {
			check := f.check()
			check.Status = fathomv1.AddonCheckStatus{}
			if err := f.store.Status().Update(context.Background(), check); err != nil {
				t.Fatalf("clear status: %v", err)
			}
			f.trigger("tok-1")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := triggeredRuntimeFixture(t)
			scheduler := execution.NewScheduler(func() float64 { return 0 })
			r := runtimeWiredReconciler(f, scheduler)
			f.script(func(context.Context, adapter.Request) (adapter.Result, error) {
				reconcileRuntimeCheck(t, r)
				return adapter.Result{Checks: []adapter.CheckResult{{Family: "health", Outcome: adapter.OutcomePass}}}, nil
			})
			tc.arrange(f)
			reconcileRuntimeCheck(t, r)

			now := time.Now()
			wakes := 0
			for {
				admission, _ := scheduler.Next(now)
				if admission == nil {
					break
				}
				if wakes++; wakes > 5 {
					t.Fatal("the check keeps being queued")
				}
				admission.Finish(r.RunRuntimeWork(context.Background(), admission.Work()), now)
			}
			if wakes != 2 {
				t.Fatalf("the pool admitted %d wakes, want 2: the run and the one queued during it", wakes)
			}
			if _, _, _, runs := f.counters(); runs != 1 {
				t.Fatalf("one request caused %d evaluations, want 1", runs)
			}
			if got := f.check().Status.LastRunTrigger; got != "tok-1" {
				t.Fatalf("lastRunTrigger = %q, want tok-1", got)
			}
		})
	}
}

// A published verdict whose report could not be written is retried at once. The
// retry must run even though nothing else is due.
//
// This one passes without the #443 fix. It guards the check that skips work an
// earlier run already answered.
func TestRuntimeRetryRepairsHistoryBeforeTheNextInterval(t *testing.T) {
	f := triggeredRuntimeFixture(t)
	r := runtimeWiredReconciler(f, &fakeRuntimeQueue{})
	blocked := true
	r.Client = interceptor.NewClient(f.cached, interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if blocked {
				return errors.New("synthetic history write failure")
			}
			return c.Create(ctx, obj, opts...)
		},
	})
	f.trigger("tok-1")
	if got := r.RunRuntimeWork(context.Background(), runtimeCheckWork()); got != execution.Retry {
		t.Fatalf("disposition = %v, want Retry", got)
	}
	blocked = false
	if got := r.RunRuntimeWork(context.Background(), runtimeCheckWork()); got != execution.Completed {
		t.Fatalf("disposition = %v, want Completed", got)
	}
	if reports := f.reports(); len(reports) != 1 {
		t.Fatalf("stored %d reports, want the repaired one", len(reports))
	}
}

// The real queue, driven on a synthetic clock: a pending request must neither
// escape the retry backoff nor leave work behind once it is answered.
//
// This one passes without the #443 fix. It guards the fix itself, which keeps
// requests pending, against turning one into a loop.
func TestPendingRuntimeTriggerDoesNotLoop(t *testing.T) {
	f := triggeredRuntimeFixture(t)
	scheduler := execution.NewScheduler(func() float64 { return 0 })
	r := runtimeWiredReconciler(f, scheduler)
	failing := true
	f.script(func(context.Context, adapter.Request) (adapter.Result, error) {
		if failing {
			return adapter.Result{}, errors.New("target unreachable")
		}
		return adapter.Result{Checks: []adapter.CheckResult{{Family: "health", Outcome: adapter.OutcomePass}}}, nil
	})

	f.trigger("tok-1")
	reconcileRuntimeCheck(t, r)
	// Replaced while queued: one run answers, for the value it finds.
	f.trigger("tok-2")
	reconcileRuntimeCheck(t, r)

	now := time.Now()
	admission, _ := scheduler.Next(now)
	if admission == nil {
		t.Fatal("the request was not queued")
	}
	admission.Finish(r.RunRuntimeWork(context.Background(), admission.Work()), now)

	// The attempt's status write reconciles the check, which is still due.
	for range 3 {
		reconcileRuntimeCheck(t, r)
	}
	early, delay := scheduler.Next(now)
	if early != nil || delay <= 0 {
		t.Fatalf("a pending request bypassed the retry backoff (admission %v, delay %v)", early, delay)
	}

	failing = false
	now = now.Add(delay)
	admission, _ = scheduler.Next(now)
	if admission == nil {
		t.Fatal("the failed request was not retried after its backoff")
	}
	admission.Finish(r.RunRuntimeWork(context.Background(), admission.Work()), now)
	if got := f.check().Status.LastRunTrigger; got != "tok-2" {
		t.Fatalf("lastRunTrigger = %q, want tok-2", got)
	}
	reconcileRuntimeCheck(t, r)
	if again, _ := scheduler.Next(now.Add(time.Minute)); again != nil {
		t.Fatal("an answered request kept running")
	}
	if _, _, _, runs := f.counters(); runs != 2 {
		t.Fatalf("evaluator ran %d times, want one failure and one success", runs)
	}
}
