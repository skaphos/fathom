/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"context"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/config"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	"github.com/skaphos/fathom/internal/metrics"
	"github.com/skaphos/fathom/internal/probe"
)

// #394. A DNSCheck is reconciled for many reasons besides its cadence: its own
// status write after every run, a label or annotation edit, a restart's initial
// sync. These specs pin that only the schedule starts a run.
var _ = Describe("DNSCheck cadence", func() {
	var (
		ns       string
		launcher *fakeDNSLauncher
		clock    *dnsTestClock
		r        *DNSCheckReconciler
	)

	oneTarget := func(interval time.Duration) fathomv1.DNSCheckSpec {
		return fathomv1.DNSCheckSpec{
			Targets:  []fathomv1.DNSTarget{{Name: "a.example.com", RecordType: fathomv1.DNSRecordA}},
			Interval: &metav1.Duration{Duration: interval},
		}
	}

	BeforeEach(func() {
		ns = newDNSNamespace(ctx)
		launcher = &fakeDNSLauncher{}
		clock = newDNSTestClock()
		r = newDNSCheckReconciler(launcher, 4)
		r.Clock = clock.Now
	})

	// The regression test for #394, on the real clock exactly as the issue
	// reproduced it: before the fix this launched one probe per reconcile.
	It("starts exactly one run for several reconciles inside one interval", func() {
		check := createDNSCheck(ctx, ns, "once", oneTarget(time.Hour))
		r.Clock = nil

		reconcileDNSCheck(ctx, r, check)
		stored := reloadDNSCheck(ctx, check)
		Expect(stored.Status.LastRunTime).NotTo(BeNil())

		for range 3 {
			result := reconcileDNSCheck(ctx, r, check)
			Expect(result.RequeueAfter).To(BeNumerically(">", 59*time.Minute),
				"a reconcile that is not due must requeue for the rest of the interval")
			Expect(result.RequeueAfter).To(BeNumerically("<=", time.Hour))
		}

		Expect(launcher.launches()).To(Equal(1), "spec.interval is the cadence, not the reconcile rate")
		Expect(reloadDNSCheck(ctx, check).ResourceVersion).To(Equal(stored.ResourceVersion),
			"a reconcile that is not due must not write status, or it would wake itself")
	})

	It("runs again once an interval has passed since the previous run started", func() {
		check := createDNSCheck(ctx, ns, "elapsed", oneTarget(time.Minute))

		reconcileDNSCheck(ctx, r, check)
		firstRun := reloadDNSCheck(ctx, check).Status.LastRunTime.Time

		clock.Advance(time.Minute - time.Second)
		result := reconcileDNSCheck(ctx, r, check)
		Expect(launcher.launches()).To(Equal(1))
		Expect(result.RequeueAfter).To(Equal(time.Second))

		clock.Advance(time.Second)
		reconcileDNSCheck(ctx, r, check)
		Expect(launcher.launches()).To(Equal(2))
		Expect(reloadDNSCheck(ctx, check).Status.LastRunTime.Time).
			To(BeTemporally("==", firstRun.Add(time.Minute)))
	})

	DescribeTable("does not run for a write that is not a trigger",
		func(name string, edit func(*fathomv1.DNSCheck)) {
			check := createDNSCheck(ctx, ns, name, oneTarget(time.Minute))
			reconcileDNSCheck(ctx, r, check)

			current := reloadDNSCheck(ctx, check)
			edit(current)
			Expect(k8sClient.Update(ctx, current)).To(Succeed())
			Expect(current.Generation).To(Equal(check.Generation), "the edit must not be a specification change")

			clock.Advance(10 * time.Second)
			result := reconcileDNSCheck(ctx, r, check)
			Expect(launcher.launches()).To(Equal(1))
			Expect(result.RequeueAfter).To(Equal(50 * time.Second))
		},
		Entry("a label", "label-edit", func(c *fathomv1.DNSCheck) {
			c.Labels = map[string]string{"team": "platform"}
		}),
		Entry("an unrelated annotation", "annotation-edit", func(c *fathomv1.DNSCheck) {
			c.Annotations = map[string]string{"example.com/note": "reviewed"}
		}),
	)

	// A changed interval is a specification change: it runs at once, as every
	// spec edit does on every kind, and the new value schedules what follows.
	DescribeTable("runs at once when the interval changes, then keeps the new one",
		func(name string, from, to time.Duration) {
			check := createDNSCheck(ctx, ns, name, oneTarget(from))
			reconcileDNSCheck(ctx, r, check)

			clock.Advance(time.Second)
			edited := reloadDNSCheck(ctx, check)
			edited.Spec.Interval = &metav1.Duration{Duration: to}
			Expect(k8sClient.Update(ctx, edited)).To(Succeed())
			reconcileDNSCheck(ctx, r, check)
			Expect(launcher.launches()).To(Equal(2), "a specification change must not wait for the interval")

			clock.Advance(to - time.Second)
			result := reconcileDNSCheck(ctx, r, check)
			Expect(launcher.launches()).To(Equal(2), "the previous interval must not schedule the next run")
			Expect(result.RequeueAfter).To(Equal(time.Second))

			clock.Advance(time.Second)
			reconcileDNSCheck(ctx, r, check)
			Expect(launcher.launches()).To(Equal(3))
		},
		Entry("lengthened", "lengthened", time.Minute, 10*time.Minute),
		Entry("shortened", "shortened", 10*time.Minute, 30*time.Second),
	)

	// The schedule lives in status.lastRunTime, so a new process — a restart, or
	// another replica taking the lease — neither re-runs every check at once nor
	// forgets when the next run is due.
	It("resumes the stored schedule after a restart", func() {
		check := createDNSCheck(ctx, ns, "restart", oneTarget(time.Minute))
		reconcileDNSCheck(ctx, r, check)

		// A new process starts with an empty registry and no memory of the run.
		metrics.DeleteDNSCheckTargetSeries(ns, check.Name)
		metrics.DeleteCheckSeries(dnsCheckKind, ns, check.Name)
		restarted := newDNSCheckReconciler(launcher, 4)
		restarted.Clock = clock.Now

		clock.Advance(20 * time.Second)
		result := reconcileDNSCheck(ctx, restarted, check)
		Expect(launcher.launches()).To(Equal(1), "a restart inside the interval must not start a run")
		Expect(result.RequeueAfter).To(Equal(40 * time.Second))
		Expect(dnsTargetGauge(ns, check.Name)).To(HaveKeyWithValue("a.example.com|A|cluster|Pass", 1.0),
			"the stored results must be served as metrics without waiting for the next run")
		Expect(checkResultGauge(dnsCheckKind, ns, check.Name)).To(HaveKeyWithValue("Pass", 1.0))

		clock.Advance(40 * time.Second)
		reconcileDNSCheck(ctx, restarted, check)
		Expect(launcher.launches()).To(Equal(2))
	})

	// The floor is stored only after the status write succeeded.
	It("stores the minimum gap only after the status write succeeded", func() {
		check := createDNSCheck(ctx, ns, "unstored", oneTarget(time.Hour))
		conflict := true
		r.Client = conflictOnceStatusClient{Client: k8sClient, conflict: &conflict}
		key := types.NamespacedName{Namespace: ns, Name: check.Name}
		request := reconcile.Request{NamespacedName: key}

		_, err := r.Reconcile(ctx, request)
		Expect(apierrors.IsConflict(err)).To(BeTrue(), "the injected conflict must surface: %v", err)
		Expect(launcher.launches()).To(Equal(1))
		Expect(reloadDNSCheck(ctx, check).Status.LastRunTime).To(BeNil())
		Expect(r.runFloor(key).IsZero()).To(BeTrue())

		reconcileDNSCheck(ctx, r, check)
		Expect(launcher.launches()).To(Equal(2))
		stored := reloadDNSCheck(ctx, check).Status.LastRunTime
		Expect(stored).NotTo(BeNil())
		floor := r.runFloor(key)
		Expect(floor).To(BeTemporally("==", stored.Add(dnsCheckMinRunGap)))

		// A second run, one interval later, whose status write fails, leaves
		// the floor as the stored run set it.
		clock.Advance(time.Hour)
		conflict = true
		_, err = r.Reconcile(ctx, request)
		Expect(apierrors.IsConflict(err)).To(BeTrue(), "the injected conflict must surface: %v", err)
		Expect(launcher.launches()).To(Equal(3))
		Expect(r.runFloor(key)).To(BeTemporally("==", floor))

		reconcileDNSCheck(ctx, r, check)
		Expect(launcher.launches()).To(Equal(4))
		Expect(reloadDNSCheck(ctx, check).Status.LastRunTime.Time).To(BeTemporally("==", stored.Add(time.Hour)))
	})

	// FR-107a. A run that used its whole cadence leaves the next one already
	// due, and the reconcile its status write causes arrives at that moment.
	It("holds a check that used its whole cadence to the minimum gap", func() {
		const cadence = 10 * time.Second
		spec := oneTarget(cadence)
		spec.Timeout = &metav1.Duration{Duration: cadence}
		check := createDNSCheck(ctx, ns, "saturated", spec)
		launcher.respond = func(probe.Request) (probe.Result, error) {
			clock.Advance(cadence) // the probe took the whole run bound
			return probe.Result{Outcome: probe.OutcomePass, Summary: "resolved"}, nil
		}

		result := reconcileDNSCheck(ctx, r, check)
		Expect(result.RequeueAfter).To(Equal(dnsCheckMinRunGap))

		result = reconcileDNSCheck(ctx, r, check)
		Expect(launcher.launches()).To(Equal(1), "runs must not follow each other back-to-back")
		Expect(result.RequeueAfter).To(Equal(dnsCheckMinRunGap))

		clock.Advance(dnsCheckMinRunGap - time.Second)
		result = reconcileDNSCheck(ctx, r, check)
		Expect(launcher.launches()).To(Equal(1))
		Expect(result.RequeueAfter).To(Equal(time.Second))

		clock.Advance(time.Second)
		reconcileDNSCheck(ctx, r, check)
		Expect(launcher.launches()).To(Equal(2))
	})

	It("forgets a deleted check's minimum gap", func() {
		check := createDNSCheck(ctx, ns, "forgotten", oneTarget(time.Minute))
		key := types.NamespacedName{Namespace: ns, Name: check.Name}
		reconcileDNSCheck(ctx, r, check)
		Expect(r.runFloor(key).IsZero()).To(BeFalse())

		Expect(k8sClient.Delete(ctx, reloadDNSCheck(ctx, check))).To(Succeed())
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(r.runFloor(key).IsZero()).To(BeTrue())
	})

	// The specs above call Reconcile directly. This one runs the reconciler
	// under a manager with the production watch wiring, because the defect was a
	// loop through that wiring: each run's status write is an update event on
	// the watched object, and that event started the next run.
	It("is not re-run by its own status write or a label edit under a running manager", func() {
		exporter := tracetest.NewInMemoryExporter()
		provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
		DeferCleanup(func() { _ = provider.Shutdown(context.Background()) })

		mgr, err := ctrl.NewManager(cfg, ctrl.Options{
			Scheme:                 k8sClient.Scheme(),
			Metrics:                metricsserver.Options{BindAddress: "0"},
			HealthProbeBindAddress: "0",
			// Only this spec's namespace: other specs leave their checks behind.
			Cache:      cache.Options{DefaultNamespaces: map[string]cache.Config{ns: {}}},
			Controller: config.Controller{SkipNameValidation: ptr.To(true)},
		})
		Expect(err).NotTo(HaveOccurred())
		managed := &DNSCheckReconciler{
			Client:              mgr.GetClient(),
			Scheme:              mgr.GetScheme(),
			ProbeClient:         k8sClient,
			ProbeImage:          "ghcr.io/skaphos/fathom-probe:test",
			MaxConcurrentProbes: 4,
			Launcher:            launcher,
			Tracer:              provider.Tracer(TracerScope),
		}
		Expect(managed.SetupWithManager(mgr)).To(Succeed())
		mgrCtx, stop := context.WithCancel(ctx)
		stopped := make(chan error, 1)
		go func() { stopped <- mgr.Start(mgrCtx) }()
		DeferCleanup(func() {
			stop()
			Eventually(stopped, 30*time.Second).Should(Receive(Succeed()))
		})

		// One span per Reconcile: the only way to know the manager has handled
		// an event that, correctly, leaves nothing else behind.
		reconciles := func() int { return len(exporter.GetSpans()) }

		check := createDNSCheck(ctx, ns, "managed", oneTarget(time.Hour))
		Eventually(launcher.launches, 15*time.Second, 20*time.Millisecond).Should(Equal(1))
		// The run's status write is an update event. Wait for the reconcile it
		// causes, which before the fix was the next run.
		Eventually(reconciles, 15*time.Second, 20*time.Millisecond).Should(BeNumerically(">=", 2))
		Expect(launcher.launches()).To(Equal(1), "a run's own status write must not start another run")

		seen := reconciles()
		labelled := reloadDNSCheck(ctx, check)
		labelled.Labels = map[string]string{"team": "platform"}
		Expect(k8sClient.Update(ctx, labelled)).To(Succeed())
		Eventually(reconciles, 15*time.Second, 20*time.Millisecond).Should(BeNumerically(">", seen))
		Expect(launcher.launches()).To(Equal(1), "a metadata-only write must not start a run")

		// The on-demand trigger still cuts through the interval.
		triggered := reloadDNSCheck(ctx, check)
		triggered.Annotations = map[string]string{fathomv1.AnnotationRunNow: "now-1"}
		Expect(k8sClient.Update(ctx, triggered)).To(Succeed())
		Eventually(launcher.launches, 15*time.Second, 20*time.Millisecond).Should(Equal(2))
		Eventually(func(g Gomega) {
			stored := &fathomv1.DNSCheck{}
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(check), stored)).To(Succeed())
			g.Expect(stored.Status.LastRunTrigger).To(Equal("now-1"))
		}, 15*time.Second, 20*time.Millisecond).Should(Succeed())
	})
})
