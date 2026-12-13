/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/prometheus/client_golang/prometheus/testutil"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	"github.com/skaphos/fathom/internal/metrics"
)

// HealthReport retention (spec 014, contracts/retention.md): the window, the
// stamp, the per-kind cap, the recreated-check boundary, the budget and the
// observability signals, against a real API server.
var _ = Describe("HealthReport retention", func() {
	var (
		ns       string
		now      time.Time
		recorder *events.FakeRecorder
		r        *HealthReportRetentionReconciler
	)

	newReport := func(name, kind, checkName, uid string, observed time.Time) *fathomv1.HealthReport {
		return &fathomv1.HealthReport{
			ObjectMeta: metav1.ObjectMeta{
				Name: name, Namespace: ns,
				Labels: map[string]string{
					fathomv1.LabelHealthReportSourceKind: kind,
					fathomv1.LabelHealthReportSourceName: checkName,
					fathomv1.LabelHealthReportSourceUID:  uid,
				},
			},
			Spec: fathomv1.HealthReportSpec{
				SourceRef:  fathomv1.HealthReportTargetRef{Kind: kind, Name: checkName, Namespace: ns},
				Result:     fathomv1.HealthReportResultPass,
				ObservedAt: metav1.NewTime(observed),
			},
		}
	}
	create := func(objs ...client.Object) {
		for _, o := range objs {
			Expect(k8sClient.Create(ctx, o)).To(Succeed())
		}
	}
	reconcile := func() ctrl.Result {
		res, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
		Expect(err).NotTo(HaveOccurred())
		return res
	}
	names := func() []string {
		var list fathomv1.HealthReportList
		Expect(k8sClient.List(ctx, &list, client.InNamespace(ns))).To(Succeed())
		var out []string
		for _, item := range list.Items {
			out = append(out, item.Name)
		}
		return out
	}
	deletedAt := func(name string) string {
		var report fathomv1.HealthReport
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: ns}, &report)).To(Succeed())
		return report.Annotations[fathomv1.AnnotationHealthReportSourceDeletedAt]
	}

	BeforeEach(func() {
		ns = fmt.Sprintf("retention-%d", GinkgoRandomSeed()+int64(GinkgoParallelProcess())*1000+time.Now().UnixNano()%100000)
		Expect(k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})).To(Succeed())
		now = time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
		recorder = events.NewFakeRecorder(16)
		metrics.HealthReportsRetained.Reset()
		metrics.HealthReportsPrunedTotal.Reset()
		r = &HealthReportRetentionReconciler{Client: k8sClient, Recorder: recorder, Window: 24 * time.Hour, CapPerKind: 500, Clock: func() time.Time { return now }}
	})

	It("stamps a deleted check's reports once and prunes them after the window", func() {
		check := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: "gone", Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
		create(check)
		create(newReport("gone-1", "AddonCheck", "gone", string(check.UID), now.Add(-2*time.Hour)))
		Expect(k8sClient.Delete(ctx, check)).To(Succeed())

		reconcile()
		Expect(deletedAt("gone-1")).To(Equal(now.Format(time.RFC3339)), "the first sweep stamps the deletion time")
		Expect(testutil.ToFloat64(metrics.HealthReportsRetained.WithLabelValues(ns, "AddonCheck"))).To(Equal(1.0))

		now = now.Add(time.Hour)
		reconcile()
		Expect(deletedAt("gone-1")).To(Equal(now.Add(-time.Hour).Format(time.RFC3339)), "the stamp is never rewritten")
		Expect(names()).To(ContainElement("gone-1"), "inside the window the report stays")

		now = now.Add(24 * time.Hour)
		reconcile()
		Expect(names()).NotTo(ContainElement("gone-1"))
		Expect(testutil.ToFloat64(metrics.HealthReportsPrunedTotal.WithLabelValues(ns, "AddonCheck", "window"))).To(Equal(1.0))
		Expect(testutil.ToFloat64(metrics.HealthReportsRetained.WithLabelValues(ns, "AddonCheck"))).To(Equal(0.0))
		Eventually(recorder.Events).Should(Receive(ContainSubstring("ReportsPruned")), "one Event per pass that deleted something")
		Expect(recorder.Events).NotTo(Receive(), "and no second Event for the same pass")
	})

	It("keeps a namespace's pruned counters until the namespace is gone", func() {
		r.Window = 0
		create(newReport("orphan-1", "DNSCheck", "never-existed", "uid-x", now))
		reconcile()
		Expect(names()).To(BeEmpty())
		Expect(testutil.CollectAndCount(metrics.HealthReportsPrunedTotal)).To(Equal(1))

		Expect(reconcile().RequeueAfter).To(Equal(retentionResync), "nothing watched remains to signal its deletion, so it is swept again")
		Expect(testutil.CollectAndCount(metrics.HealthReportsPrunedTotal)).To(Equal(1), "the namespace lives: its counter stays")

		// envtest runs no namespace controller, so the namespace stays terminating.
		Expect(k8sClient.Delete(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})).To(Succeed())
		Expect(reconcile().RequeueAfter).To(Equal(retentionStalledAfter), "a terminating namespace is looked at again")
		Expect(testutil.CollectAndCount(metrics.HealthReportsPrunedTotal)).To(Equal(1), "and keeps its counter until it is gone")

		r.APIReader = goneNamespaceReader{Reader: k8sClient}
		Expect(reconcile().RequeueAfter).To(BeZero(), "with its series gone, nothing is scheduled")
		Expect(testutil.CollectAndCount(metrics.HealthReportsPrunedTotal)).To(BeZero(), "a gone namespace's counters are removed")
		Expect(testutil.CollectAndCount(metrics.HealthReportsRetained)).To(BeZero())
	})

	It("spends no read and schedules nothing for an empty namespace without counters", func() {
		calls := 0
		r.APIReader = countingReader{Reader: k8sClient, calls: &calls}
		Expect(reconcile().RequeueAfter).To(BeZero())
		Expect(calls).To(BeZero())
	})

	It("reports a failed namespace read and keeps the counters", func() {
		r.Window = 0
		create(newReport("orphan-1", "DNSCheck", "never-existed", "uid-x", now))
		reconcile()
		calls := 0
		r.APIReader = countingReader{Reader: k8sClient, calls: &calls, fail: true}
		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
		Expect(err).To(HaveOccurred())
		Expect(testutil.CollectAndCount(metrics.HealthReportsPrunedTotal)).To(Equal(1))
	})

	It("prunes orphans on the first pass when the window is zero", func() {
		r.Window = 0
		create(newReport("orphan-1", "DNSCheck", "never-existed", "uid-x", now))
		reconcile()
		Expect(names()).NotTo(ContainElement("orphan-1"))
	})

	It("leaves a recreated check's predecessor history alone and distinct", func() {
		old := newReport("old-1", "AddonCheck", "same-name", "old-uid", now.Add(-time.Hour))
		create(old)
		recreated := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: "same-name", Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
		create(recreated)
		create(newReport("new-1", "AddonCheck", "same-name", string(recreated.UID), now))

		reconcile()
		Expect(deletedAt("old-1")).NotTo(BeEmpty(), "the old UID's report is an orphan although a same-name check exists")
		Expect(deletedAt("new-1")).To(BeEmpty(), "the live check's report is not")
		Expect(names()).To(ConsistOf("old-1", "new-1"))
	})

	It("keeps a namespace under the per-kind cap, oldest first, live and orphaned alike", func() {
		r.CapPerKind = 2
		check := &fathomv1.DNSCheck{ObjectMeta: metav1.ObjectMeta{Name: "dns", Namespace: ns}, Spec: fathomv1.DNSCheckSpec{Targets: []fathomv1.DNSTarget{{Name: "kubernetes.default.svc.cluster.local"}}}}
		create(check)
		create(
			newReport("dns-oldest", "DNSCheck", "dns", string(check.UID), now.Add(-3*time.Hour)),
			newReport("dns-mid", "DNSCheck", "dns", string(check.UID), now.Add(-2*time.Hour)),
			newReport("orphan-newest", "DNSCheck", "other", "other-uid", now.Add(-time.Hour)),
			newReport("ncc-1", "NodeCertificateCheck", "ncc", "ncc-uid", now.Add(-5*time.Hour)),
		)
		reconcile()
		Expect(names()).To(ConsistOf("dns-mid", "orphan-newest", "ncc-1"), "only the DNSCheck kind was over its cap; its oldest went")
		Expect(testutil.ToFloat64(metrics.HealthReportsPrunedTotal.WithLabelValues(ns, "DNSCheck", "cap"))).To(Equal(1.0))
		Eventually(recorder.Events).Should(Receive(ContainSubstring("cap: 1")))
	})

	It("never touches a report it did not write", func() {
		foreign := &fathomv1.HealthReport{
			ObjectMeta: metav1.ObjectMeta{Name: "foreign", Namespace: ns},
			Spec:       fathomv1.HealthReportSpec{SourceRef: fathomv1.HealthReportTargetRef{Kind: "AddonCheck", Name: "x", Namespace: ns}, Result: fathomv1.HealthReportResultPass, ObservedAt: metav1.NewTime(now)},
		}
		// A kind this operator does not write is alive to orphan detection, and
		// a report without a source name is skipped by it; the cap must agree.
		otherKind := func(name string, observed time.Time) *fathomv1.HealthReport {
			return newReport(name, "SomeoneElsesCheck", "theirs", "their-uid", observed)
		}
		nameless := func(name string, observed time.Time) *fathomv1.HealthReport {
			report := newReport(name, "AddonCheck", "x", "", observed)
			delete(report.Labels, fathomv1.LabelHealthReportSourceName)
			return report
		}
		// Stamped long ago, by whoever: a stamp never makes a foreign report
		// an orphan, so no window expires it either.
		stampedLongAgo := func(report *fathomv1.HealthReport) *fathomv1.HealthReport {
			report.Annotations = map[string]string{fathomv1.AnnotationHealthReportSourceDeletedAt: now.Add(-48 * time.Hour).Format(time.RFC3339)}
			return report
		}
		create(foreign,
			otherKind("other-old", now.Add(-2*time.Hour)), otherKind("other-new", now.Add(-time.Hour)),
			nameless("nameless-old", now.Add(-2*time.Hour)), nameless("nameless-new", now.Add(-time.Hour)),
			stampedLongAgo(otherKind("other-stamped", now.Add(-3*time.Hour))),
			stampedLongAgo(nameless("nameless-stamped", now.Add(-3*time.Hour))),
		)
		all := []string{"foreign", "other-old", "other-new", "nameless-old", "nameless-new", "other-stamped", "nameless-stamped"}
		r.CapPerKind = 1
		reconcile()
		Expect(names()).To(ConsistOf(all), "an expired window does not reach a foreign report")
		r.Window = 0
		reconcile()
		Expect(names()).To(ConsistOf(all),
			"neither an unknown kind nor a nameless report is pruned by the window or counted against, or removed by, the cap")
	})

	It("sweeps again shortly when a fresh stamp is already overdue", func() {
		// A sub-second window and a clock at .900: the stamp is written in
		// whole seconds, so it is 900ms old, past the window, as it lands.
		r.Window = 100 * time.Millisecond
		now = now.Add(900 * time.Millisecond)
		create(newReport("quick", "AddonCheck", "gone", "gone-uid", now))
		res := reconcile()
		Expect(deletedAt("quick")).NotTo(BeEmpty())
		Expect(res.RequeueAfter).To(Equal(retentionContinueAfter), "the overdue report is swept again shortly, not at the hourly resync")
		reconcile()
		Expect(names()).NotTo(ContainElement("quick"))
	})

	It("deletes at most the budget per pass and continues shortly after", func() {
		r.Window = 0
		var objs []client.Object
		for i := 0; i < retentionWriteBudget+5; i++ {
			objs = append(objs, newReport(fmt.Sprintf("o-%03d", i), "AddonCheck", "gone", "gone-uid", now.Add(-time.Duration(i)*time.Minute)))
		}
		create(objs...)
		res := reconcile()
		Expect(res.RequeueAfter).To(Equal(retentionContinueAfter), "the budget was spent, so another pass follows shortly")
		Expect(names()).To(HaveLen(5))
		res = reconcile()
		Expect(res.RequeueAfter).To(Equal(retentionResync), "nothing left: back to the hourly resync")
		Expect(names()).To(BeEmpty())
	})

	It("sweeps again when the earliest retained report's window elapses", func() {
		r.Window = 10 * time.Minute
		create(newReport("soon", "AddonCheck", "gone", "gone-uid", now.Add(-time.Hour)))
		res := reconcile()
		Expect(res.RequeueAfter).To(Equal(10*time.Minute), "a fresh stamp expires one window from now")

		now = now.Add(4 * time.Minute)
		res = reconcile()
		Expect(res.RequeueAfter).To(Equal(6*time.Minute), "the pause shrinks to the time left on the earliest stamp")
		Expect(names()).To(ContainElement("soon"))

		now = now.Add(6 * time.Minute)
		res = reconcile()
		Expect(names()).NotTo(ContainElement("soon"))
		Expect(res.RequeueAfter).To(Equal(retentionResync), "nothing retained: back to the hourly resync")
	})

	It("stamps at most the budget per pass and continues shortly after", func() {
		var objs []client.Object
		for i := 0; i < retentionWriteBudget+5; i++ {
			objs = append(objs, newReport(fmt.Sprintf("s-%03d", i), "AddonCheck", "gone", "gone-uid", now.Add(-time.Duration(i)*time.Minute)))
		}
		create(objs...)
		stamped := func() int {
			var list fathomv1.HealthReportList
			Expect(k8sClient.List(ctx, &list, client.InNamespace(ns))).To(Succeed())
			n := 0
			for _, item := range list.Items {
				if _, ok := item.Annotations[fathomv1.AnnotationHealthReportSourceDeletedAt]; ok {
					n++
				}
			}
			return n
		}
		res := reconcile()
		Expect(res.RequeueAfter).To(Equal(retentionContinueAfter), "the budget was spent on stamps")
		Expect(stamped()).To(Equal(retentionWriteBudget))
		res = reconcile()
		Expect(stamped()).To(Equal(retentionWriteBudget + 5))
		Expect(res.RequeueAfter).To(Equal(retentionResync), "a 24h window: the hourly resync comes first")
	})

	It("keeps sweeping past a report it cannot stamp or delete", func() {
		r.Client = refusingClient{Client: k8sClient, name: "stuck"}
		r.CapPerKind = 2
		create(
			newReport("stuck", "AddonCheck", "gone", "gone-uid", now.Add(-3*time.Hour)),
			newReport("gone-2", "AddonCheck", "gone", "gone-uid", now.Add(-2*time.Hour)),
			newReport("dns-old", "DNSCheck", "dns", "dns-uid", now.Add(-3*time.Hour)),
			newReport("dns-mid", "DNSCheck", "dns", "dns-uid", now.Add(-2*time.Hour)),
			newReport("dns-new", "DNSCheck", "dns", "dns-uid", now.Add(-time.Hour)),
		)
		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
		Expect(err).To(MatchError(ContainSubstring("stuck")), "the refused write is still reported")
		Expect(deletedAt("stuck")).To(BeEmpty())
		Expect(deletedAt("gone-2")).NotTo(BeEmpty(), "the other orphans were stamped regardless")
		Expect(names()).To(ConsistOf("stuck", "gone-2", "dns-mid", "dns-new"), "and the cap still took the oldest DNSCheck report")

		r.Window = 0
		_, err = r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
		Expect(err).To(HaveOccurred())
		Expect(names()).To(ConsistOf("stuck"), "a refused delete does not stop the others")
	})

	It("caps a newer report when the oldest victim's delete is refused", func() {
		r.Client = refusingClient{Client: k8sClient, name: "dns-oldest"}
		r.CapPerKind = 2
		create(
			newReport("dns-oldest", "DNSCheck", "gone", "gone-uid", now.Add(-3*time.Hour)),
			newReport("dns-mid", "DNSCheck", "gone", "gone-uid", now.Add(-2*time.Hour)),
			newReport("dns-new", "DNSCheck", "gone", "gone-uid", now.Add(-time.Hour)),
		)
		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
		Expect(err).To(MatchError(ContainSubstring("dns-oldest")), "the refusal is still reported")
		Expect(names()).To(ConsistOf("dns-oldest", "dns-new"), "the refused victim did not count as removed; the next oldest went instead")
		Expect(testutil.ToFloat64(metrics.HealthReportsPrunedTotal.WithLabelValues(ns, "DNSCheck", "cap"))).To(Equal(1.0))
	})

	It("keeps capping when every stamp is refused", func() {
		// A policy that refuses patches but allows deletes, and more unstamped
		// orphans than one pass's budget: stamps must not starve the cap.
		r.Client = refusingClient{Client: k8sClient, all: true, patchOnly: true}
		r.CapPerKind = retentionWriteBudget + 4
		// Created oldest first, so creation order (the cap's first key) agrees
		// with observation order even when the creates straddle a second.
		var objs []client.Object
		for i := retentionWriteBudget + 4; i >= 0; i-- {
			objs = append(objs, newReport(fmt.Sprintf("p-%03d", i), "AddonCheck", "gone", "gone-uid", now.Add(-time.Duration(i)*time.Minute)))
		}
		create(objs...)
		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
		Expect(err).To(MatchError(ContainSubstring("stamp")), "the refused stamps are still reported")
		Expect(names()).To(HaveLen(retentionWriteBudget+4), "the kind is back at its cap")
		Expect(names()).NotTo(ContainElement(fmt.Sprintf("p-%03d", retentionWriteBudget+4)), "the oldest report went")
		Expect(testutil.ToFloat64(metrics.HealthReportsPrunedTotal.WithLabelValues(ns, "AddonCheck", "cap"))).To(Equal(1.0))
	})

	It("does not spend the cap's budget retrying deletes the window was refused", func() {
		half := retentionWriteBudget / 2
		r.Client = refusingClient{Client: k8sClient, prefix: "expired-"}
		r.CapPerKind = half
		stamped := func(name string, observed, deleted time.Time) *fathomv1.HealthReport {
			report := newReport(name, "AddonCheck", "gone", "gone-uid", observed)
			report.Annotations = map[string]string{fathomv1.AnnotationHealthReportSourceDeletedAt: deleted.Format(time.RFC3339)}
			return report
		}
		// Oldest first: the refused, expired orphans are the cap's first picks.
		var objs []client.Object
		for i := range half {
			objs = append(objs, stamped(fmt.Sprintf("expired-%03d", i), now.Add(-time.Duration(4*half-i)*time.Minute), now.Add(-48*time.Hour)))
		}
		for i := range half {
			objs = append(objs, stamped(fmt.Sprintf("fresh-%03d", i), now.Add(-time.Duration(2*half-i)*time.Minute), now.Add(-time.Hour)))
		}
		create(objs...)
		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
		Expect(err).To(MatchError(ContainSubstring("expired-")), "the window's refusals are still reported")
		Expect(names()).To(HaveLen(half), "the cap removed the deletable newer orphans with the budget left")
		Expect(names()).To(HaveEach(HavePrefix("expired-")))
	})

	It("counts a finalizer-held report as pruned once, by the pass that deleted it", func() {
		r.Window = 0
		held := newReport("held", "AddonCheck", "gone", "gone-uid", now)
		held.Finalizers = []string{"example.com/hold"}
		create(held)
		DeferCleanup(func() {
			Expect(client.IgnoreNotFound(k8sClient.Patch(ctx, &fathomv1.HealthReport{ObjectMeta: metav1.ObjectMeta{Name: "held", Namespace: ns}},
				client.RawPatch(types.MergePatchType, []byte(`{"metadata":{"finalizers":null}}`))))).To(Succeed())
		})

		reconcile()
		Expect(names()).To(ContainElement("held"), "the finalizer keeps it listable")
		Expect(testutil.ToFloat64(metrics.HealthReportsPrunedTotal.WithLabelValues(ns, "AddonCheck", "window"))).To(Equal(1.0))
		Eventually(recorder.Events).Should(Receive(ContainSubstring("ReportsPruned")))

		reconcile()
		Expect(testutil.ToFloat64(metrics.HealthReportsPrunedTotal.WithLabelValues(ns, "AddonCheck", "window"))).To(Equal(1.0), "the second pass deleted nothing")
		Expect(recorder.Events).NotTo(Receive(), "and records no Event")
		Expect(testutil.ToFloat64(metrics.HealthReportsRetained.WithLabelValues(ns, "AddonCheck"))).To(BeZero(), "a report being deleted is not retained")
	})

	It("counts a report already being deleted as gone for the cap", func() {
		r.CapPerKind = 1
		held := newReport("held", "AddonCheck", "gone", "gone-uid", now.Add(-2*time.Hour))
		held.Finalizers = []string{"example.com/hold"}
		create(held)
		DeferCleanup(func() {
			Expect(client.IgnoreNotFound(k8sClient.Patch(ctx, &fathomv1.HealthReport{ObjectMeta: metav1.ObjectMeta{Name: "held", Namespace: ns}},
				client.RawPatch(types.MergePatchType, []byte(`{"metadata":{"finalizers":null}}`))))).To(Succeed())
		})
		Expect(k8sClient.Delete(ctx, held)).To(Succeed())
		create(newReport("keep", "AddonCheck", "gone", "gone-uid", now.Add(-time.Hour)))

		reconcile()
		Expect(names()).To(ConsistOf("held", "keep"), "one report on its way out and one kept: the kind is at its cap")
		Expect(testutil.ToFloat64(metrics.HealthReportsPrunedTotal.WithLabelValues(ns, "AddonCheck", "cap"))).To(BeZero())
		Expect(recorder.Events).NotTo(Receive())
		Expect(testutil.ToFloat64(metrics.HealthReportsRetained.WithLabelValues(ns, "AddonCheck"))).To(Equal(1.0), "only the kept orphan is retained")
	})

	It("bounds the uncached status re-reads per pass, failed ones included", func() {
		sources := retentionReadBudget + 1
		var objs []client.Object
		for i := range sources {
			check := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("c-%03d", i), Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
			create(check)
			objs = append(objs,
				newReport(fmt.Sprintf("c-%03d-old", i), "AddonCheck", check.Name, string(check.UID), now.Add(-2*time.Hour)),
				newReport(fmt.Sprintf("c-%03d-new", i), "AddonCheck", check.Name, string(check.UID), now.Add(-time.Hour)),
			)
		}
		create(objs...)
		// Every check has a cap victim (its older report), and the API server
		// refuses every uncached read.
		reads := 0
		r.APIReader = countingReader{Reader: k8sClient, calls: &reads, fail: true}
		r.CapPerKind = sources
		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
		Expect(err).To(HaveOccurred(), "the refused reads are reported")
		Expect(reads).To(Equal(retentionReadBudget), "an outage cannot drive unbounded reads per pass")
		Expect(names()).To(HaveLen(2*sources), "and nothing unconfirmed was capped")
	})

	It("bounds the uncached orphan confirmations per pass and continues shortly after", func() {
		var objs []client.Object
		for i := range retentionReadBudget + 1 {
			// Unstamped: a stamped report's check is already known gone.
			objs = append(objs, newReport(fmt.Sprintf("g-%03d", i), "AddonCheck", fmt.Sprintf("gone-%03d", i), "gone-uid", now))
		}
		create(objs...)
		reads := 0
		r.APIReader = countingReader{Reader: k8sClient, calls: &reads}
		res := reconcile()
		Expect(reads).To(Equal(retentionReadBudget), "one confirmation per gone check, up to the budget")
		Expect(res.RequeueAfter).To(Equal(retentionContinueAfter), "the unconfirmed rest is picked up a second later")
	})

	It("spends no uncached read on a check already confirmed gone", func() {
		create(
			newReport("expired", "AddonCheck", "gone-a", "uid-a", now.Add(-2*time.Hour)),
			newReport("retained", "AddonCheck", "gone-b", "uid-b", now.Add(-time.Hour)),
		)
		for name, at := range map[string]time.Time{"expired": now.Add(-48 * time.Hour), "retained": now.Add(-time.Hour)} {
			Expect(k8sClient.Patch(ctx, &fathomv1.HealthReport{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}},
				client.RawPatch(types.MergePatchType, []byte(fmt.Sprintf(`{"metadata":{"annotations":{%q:%q}}}`,
					fathomv1.AnnotationHealthReportSourceDeletedAt, at.Format(time.RFC3339)))))).To(Succeed())
		}
		reads := 0
		r.APIReader = countingReader{Reader: k8sClient, calls: &reads}
		reconcile()
		Expect(names()).To(ConsistOf("retained"), "the expired one went")
		Expect(reads).To(Equal(2), "a stamp is no confirmation: each check is read once")

		reads = 0
		reconcile()
		Expect(reads).To(BeZero(), "a check this reconciler confirmed gone is not read again")
	})

	It("never lets a UID confirmed gone settle a report naming another check", func() {
		create(newReport("a-1", "AddonCheck", "gone-a", "uid-a", now))
		reads := 0
		r.APIReader = countingReader{Reader: k8sClient, calls: &reads}
		reconcile()
		Expect(reads).To(Equal(1), "gone-a/uid-a is confirmed gone")

		check := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: "alive", Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
		create(check)
		forged := newReport("alive-x", "AddonCheck", "alive", "uid-a", now.Add(-time.Hour))
		forged.Annotations = map[string]string{fathomv1.AnnotationHealthReportSourceDeletedAt: now.Add(-48 * time.Hour).Format(time.RFC3339)}
		create(forged, newReport("alive-1", "AddonCheck", "alive", string(check.UID), now))
		// The check informer has not caught up with "alive".
		r.Client = staleCheckClient{Client: k8sClient, missing: "alive"}

		reads = 0
		reconcile()
		Expect(reads).To(Equal(2), "both sources naming alive are read uncached; the confirmed gone-a is not")
		Expect(names()).To(ContainElement("alive-1"))
		Expect(deletedAt("alive-1")).To(BeEmpty(), "the live check's own report is neither stamped nor deleted")
	})

	It("never lets a stamp outvote a live check the cache has not seen yet", func() {
		check := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: "alive", Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
		create(check)
		older := newReport("alive-1", "AddonCheck", "alive", string(check.UID), now.Add(-2*time.Hour))
		current := newReport("alive-2", "AddonCheck", "alive", string(check.UID), now.Add(-time.Hour))
		// Hand-written, already expired: anyone who can patch a report can add it.
		for _, report := range []*fathomv1.HealthReport{older, current} {
			report.Annotations = map[string]string{fathomv1.AnnotationHealthReportSourceDeletedAt: now.Add(-48 * time.Hour).Format(time.RFC3339)}
		}
		create(older, current)
		// The check informer has not caught up; the API server has the check.
		r.Client = staleCheckClient{Client: k8sClient, missing: "alive"}
		r.APIReader = k8sClient

		reconcile()
		Expect(names()).To(ConsistOf("alive-1", "alive-2"), "an expired stamp deletes nothing of a live check")
		r.Window = 0
		reconcile()
		Expect(names()).To(ConsistOf("alive-1", "alive-2"), "nor does a zero window")
	})

	It("reaches a gone check behind more than a budget's worth of unconfirmed ones", func() {
		r.Window = 0
		var objs []client.Object
		for i := range retentionReadBudget {
			check := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("a-%03d", i), Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
			create(check)
			objs = append(objs, newReport(check.Name+"-r", "AddonCheck", check.Name, string(check.UID), now))
		}
		// Sorts after every live check's report.
		objs = append(objs, newReport("z-gone", "AddonCheck", "zz", "zz-uid", now))
		create(objs...)
		// The cache has seen none of the live checks, so each costs an uncached
		// confirmation that finds it alive: the budget is gone before "z-gone".
		r.Client = staleCheckClient{Client: k8sClient, missingPrefix: "a-"}
		r.APIReader = k8sClient

		res := reconcile()
		Expect(res.RequeueAfter).To(Equal(retentionContinueAfter))
		Expect(names()).To(ContainElement("z-gone"), "the first pass ran out of reads before it")
		for range 2 {
			reconcile()
		}
		Expect(names()).NotTo(ContainElement("z-gone"), "a later pass starts where the last one stopped")
		Expect(names()).To(HaveLen(retentionReadBudget), "and no live check's report went")
	})

	It("backs off instead of spinning when a spent pass made no progress", func() {
		// A stale view: the cache still lists expired, stamped orphans that are
		// already gone, so every delete of the pass meets NotFound.
		var objs []client.Object
		for i := range retentionWriteBudget + 5 {
			report := newReport(fmt.Sprintf("x-%03d", i), "AddonCheck", "gone", "gone-uid", now)
			report.Annotations = map[string]string{fathomv1.AnnotationHealthReportSourceDeletedAt: now.Add(-48 * time.Hour).Format(time.RFC3339)}
			objs = append(objs, report)
		}
		create(objs...)
		stale := &snapshotClient{Client: k8sClient}
		Expect(stale.List(ctx, &fathomv1.HealthReportList{}, client.InNamespace(ns))).To(Succeed())
		for _, o := range objs {
			Expect(k8sClient.Delete(ctx, o)).To(Succeed())
		}
		r.Client = stale
		// An earlier pass already confirmed the check gone, so this one reads nothing.
		r.memory = map[string]retentionMemory{ns: {confirmedGone: map[string]bool{"AddonCheck/gone/gone-uid": true}}}
		res := reconcile()
		Expect(res.RequeueAfter).To(Equal(retentionStalledAfter), "the budget went on reports already gone: no reason to retry within a second")
		Expect(testutil.ToFloat64(metrics.HealthReportsPrunedTotal.WithLabelValues(ns, "AddonCheck", "window"))).To(BeZero())
	})

	It("finishes the pass past a check it cannot read, sparing that check's reports", func() {
		r.CapPerKind = 1
		create(
			newReport("flaky-old", "AddonCheck", "flaky", "flaky-uid", now.Add(-3*time.Hour)),
			newReport("flaky-new", "AddonCheck", "flaky", "flaky-uid", now.Add(-2*time.Hour)),
			newReport("expired", "DNSCheck", "gone", "gone-uid", now.Add(-time.Hour)),
		)
		Expect(k8sClient.Patch(ctx, &fathomv1.HealthReport{ObjectMeta: metav1.ObjectMeta{Name: "expired", Namespace: ns}},
			client.RawPatch(types.MergePatchType, []byte(fmt.Sprintf(`{"metadata":{"annotations":{%q:%q}}}`,
				fathomv1.AnnotationHealthReportSourceDeletedAt, now.Add(-48*time.Hour).Format(time.RFC3339)))))).To(Succeed())
		// Every read of "flaky" fails; the API server would otherwise say it is gone.
		r.Client = staleCheckClient{Client: k8sClient, failing: "flaky"}
		r.APIReader = k8sClient

		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
		Expect(err).To(MatchError(ContainSubstring("flaky")), "the failed read is still reported")
		Expect(names()).To(ConsistOf("flaky-old", "flaky-new"), "the unrelated expired report went; the unreadable check's reports, over the cap, stayed")
		Expect(deletedAt("flaky-old")).To(BeEmpty(), "and were not stamped on a guess")

		r.Window = 0
		_, err = r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
		Expect(err).To(HaveOccurred())
		Expect(names()).To(ConsistOf("flaky-old", "flaky-new"), "nor does a zero window take them")
	})

	It("re-reads a readable check's status even when a budget's worth of others keep failing", func() {
		var objs []client.Object
		newCheck := func(name string) {
			check := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
			create(check)
			objs = append(objs,
				newReport(name+"-old", "AddonCheck", name, string(check.UID), now.Add(-2*time.Hour)),
				newReport(name+"-new", "AddonCheck", name, string(check.UID), now.Add(-time.Hour)),
			)
		}
		// The failing checks' victims are the oldest, so the cap reaches them first.
		for i := range retentionReadBudget {
			newCheck(fmt.Sprintf("bad-%03d", i))
		}
		newCheck("good")
		create(objs...)
		reads := 0
		r.APIReader = countingReader{Reader: k8sClient, calls: &reads, failPrefix: "bad-"}
		r.CapPerKind = retentionReadBudget + 1

		for pass := range 3 {
			reads = 0
			_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
			Expect(err).To(HaveOccurred(), "the failing reads are reported")
			Expect(reads).To(BeNumerically("<=", retentionReadBudget), "pass %d stays within the read budget", pass)
		}
		Expect(names()).NotTo(ContainElement("good-old"), "the readable check's victim went once the failing ones were deferred")
		Expect(names()).To(HaveLen(2*retentionReadBudget+1), "and no unreadable check lost a report")
	})

	It("rotates the leftover reads among deferred checks so a recovered one is reached", func() {
		var objs []client.Object
		newCheck := func(name string) {
			check := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
			create(check)
			objs = append(objs,
				newReport(name+"-old", "AddonCheck", name, string(check.UID), now.Add(-2*time.Hour)),
				newReport(name+"-new", "AddonCheck", name, string(check.UID), now.Add(-time.Hour)),
			)
		}
		// More failing checks than one pass can retry; "bad-z" sorts and ages last.
		for i := range retentionReadBudget + 10 {
			newCheck(fmt.Sprintf("bad-%03d", i))
		}
		newCheck("bad-z")
		create(objs...)
		reads := 0
		r.CapPerKind = retentionReadBudget + 11
		r.APIReader = countingReader{Reader: k8sClient, calls: &reads, failPrefix: "bad-"}
		for range 2 {
			_, _ = r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
		}
		Expect(names()).To(ContainElement("bad-z-old"))

		// "bad-z" recovers; every check is deferred by now.
		r.APIReader = countingReader{Reader: k8sClient, calls: &reads, failPrefix: "bad-0"}
		_, _ = r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
		Expect(names()).NotTo(ContainElement("bad-z-old"), "the retries resumed where the last pass stopped and reached it")
	})

	It("never lets a stamp outvote a check the cache can see", func() {
		r.Window = 0
		check := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: "alive", Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
		create(check)
		report := newReport("alive-1", "AddonCheck", "alive", string(check.UID), now)
		// Hand-written: anyone who can patch a report can add the annotation.
		report.Annotations = map[string]string{fathomv1.AnnotationHealthReportSourceDeletedAt: now.Add(-48 * time.Hour).Format(time.RFC3339)}
		create(report)
		reconcile()
		Expect(names()).To(ConsistOf("alive-1"), "the check exists, so its report is no orphan")
	})

	It("reaches a deletable report behind a budget's worth of refused deletes", func() {
		r.Window = 0
		r.Client = refusingClient{Client: k8sClient, prefix: "a-"}
		var objs []client.Object
		for i := range retentionWriteBudget {
			objs = append(objs, newReport(fmt.Sprintf("a-%03d", i), "AddonCheck", "gone", "gone-uid", now))
		}
		objs = append(objs, newReport("b-ok", "AddonCheck", "gone", "gone-uid", now))
		create(objs...)
		for range 3 {
			_, _ = r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
		}
		Expect(names()).NotTo(ContainElement("b-ok"), "the permitted delete was reached")
		Expect(names()).To(HaveLen(retentionWriteBudget), "and every refused report is still there")
	})

	It("keeps reads for the cap while orphan confirmations keep failing", func() {
		var objs []client.Object
		for i := range retentionReadBudget + 1 {
			// Their checks are gone from the cache and unreadable uncached.
			objs = append(objs, newReport(fmt.Sprintf("o-%03d", i), "AddonCheck", fmt.Sprintf("fail-%03d", i), "f-uid", now.Add(-3*time.Hour)))
		}
		check := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: "live", Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
		create(check)
		objs = append(objs,
			newReport("live-old", "AddonCheck", "live", string(check.UID), now.Add(-2*time.Hour)),
			newReport("live-new", "AddonCheck", "live", string(check.UID), now.Add(-time.Hour)),
		)
		create(objs...)
		reads := 0
		r.APIReader = countingReader{Reader: k8sClient, calls: &reads, failPrefix: "fail-"}
		r.CapPerKind = retentionReadBudget + 2
		for pass := range 3 {
			reads = 0
			_, _ = r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
			Expect(reads).To(BeNumerically("<=", retentionReadBudget), "pass %d stays within the read budget", pass)
		}
		Expect(names()).NotTo(ContainElement("live-old"), "the readable live check's cap victim was confirmed and pruned")
		Expect(names()).To(ContainElement("live-new"))
		Expect(names()).To(HaveLen(retentionReadBudget+2), "and no unconfirmed orphan went")
		Expect(deletedAt("o-000")).To(BeEmpty(), "or was stamped")
	})

	It("reaches every permitted action while every kind of write and read keeps failing", func() {
		const n = 30 // per failing group: together they exceed both budgets
		stamp := func(report *fathomv1.HealthReport, at time.Time) *fathomv1.HealthReport {
			report.Annotations = map[string]string{fathomv1.AnnotationHealthReportSourceDeletedAt: at.Format(time.RFC3339)}
			return report
		}
		dnsCheck := func(name string) *fathomv1.DNSCheck {
			c := &fathomv1.DNSCheck{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}, Spec: fathomv1.DNSCheckSpec{Targets: []fathomv1.DNSTarget{{Name: "kubernetes.default.svc.cluster.local"}}}}
			create(c)
			return c
		}
		var objs []client.Object
		for i := range n {
			// Window: expired orphans whose deletes are refused.
			objs = append(objs, stamp(newReport(fmt.Sprintf("rw-%03d", i), "NodeCertificateCheck", "wgone", "w-uid", now.Add(-5*time.Hour)), now.Add(-48*time.Hour)))
			// Stamp: unstamped orphans whose stamps are refused.
			objs = append(objs, newReport(fmt.Sprintf("rs-%03d", i), "NodeHealthCheck", "sgone", "s-uid", now.Add(-5*time.Hour)))
			// Orphan reads: checks gone from the cache whose uncached reads fail.
			objs = append(objs, newReport(fmt.Sprintf("fo-%03d", i), "AddonCheck", fmt.Sprintf("fo-%03d", i), "fo-uid", now.Add(-5*time.Hour)))
			// Cap deletes refused: retained orphans of the capped kind, oldest.
			objs = append(objs, stamp(newReport(fmt.Sprintf("rc-%03d", i), "DNSCheck", "cgone", "c-uid", now.Add(-6*time.Hour)), now.Add(-time.Hour)))
			// Status reads: live checks whose re-reads fail, each with a cap victim.
			c := dnsCheck(fmt.Sprintf("fs-%03d", i))
			objs = append(objs,
				newReport(fmt.Sprintf("fs-%03d-old", i), "DNSCheck", c.Name, string(c.UID), now.Add(-4*time.Hour)),
				newReport(fmt.Sprintf("fs-%03d-new", i), "DNSCheck", c.Name, string(c.UID), now.Add(-time.Minute)),
			)
		}
		// The permitted action of each kind.
		gs := dnsCheck("gs")
		objs = append(objs,
			stamp(newReport("pw", "NodeCertificateCheck", "wgone", "w-uid", now.Add(-5*time.Hour)), now.Add(-48*time.Hour)), // window delete
			newReport("ps", "NodeHealthCheck", "sgone", "s-uid", now.Add(-5*time.Hour)),                                     // stamp
			newReport("go-1", "AddonCheck", "go", "go-uid", now.Add(-5*time.Hour)),                                          // orphan read, then stamp
			newReport("pc-old", "DNSCheck", "gs", string(gs.UID), now.Add(-3*time.Hour)),                                    // status read, then cap delete
			newReport("pc-new", "DNSCheck", "gs", string(gs.UID), now.Add(-time.Minute)),
		)
		create(objs...)
		writes, reads := 0, 0
		r.Client = refusingClient{Client: k8sClient, prefix: "r", calls: &writes}
		r.APIReader = countingReader{Reader: k8sClient, calls: &reads, failPrefix: "f"}
		// Each kind but DNSCheck holds n+1 reports. DNSCheck holds 3n+2, of
		// which 2n+1 are victims (rc, fs-*-old, pc-old).
		r.CapPerKind = n + 1
		for pass := range 8 {
			writes, reads = 0, 0
			_, _ = r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
			Expect(writes).To(BeNumerically("<=", retentionWriteBudget), "pass %d: writes within budget", pass)
			Expect(reads).To(BeNumerically("<=", retentionReadBudget), "pass %d: reads within budget", pass)
		}
		got := names()
		Expect(got).NotTo(ContainElement("pw"), "the permitted window delete happened")
		Expect(deletedAt("ps")).NotTo(BeEmpty(), "the permitted stamp happened")
		Expect(deletedAt("go-1")).NotTo(BeEmpty(), "the readable gone check was confirmed and its report stamped")
		Expect(got).NotTo(ContainElement("pc-old"), "the readable live check's cap victim went")
		Expect(got).To(ContainElement("pc-new"))
		for i := range n {
			Expect(got).To(ContainElement(fmt.Sprintf("rw-%03d", i)))
			Expect(got).To(ContainElement(fmt.Sprintf("rc-%03d", i)))
			Expect(got).To(ContainElement(fmt.Sprintf("fs-%03d-old", i)), "an unreadable live check loses nothing")
			Expect(deletedAt(fmt.Sprintf("fo-%03d", i))).To(BeEmpty(), "an unconfirmed orphan is not stamped")
			Expect(deletedAt(fmt.Sprintf("rs-%03d", i))).To(BeEmpty())
		}
	})

	It("spends the budget on refused writes too", func() {
		calls := 0
		r.Client = refusingClient{Client: k8sClient, all: true, calls: &calls}
		r.Window = 0
		var objs []client.Object
		for i := 0; i < retentionWriteBudget+10; i++ {
			objs = append(objs, newReport(fmt.Sprintf("r-%03d", i), "AddonCheck", "gone", "gone-uid", now))
		}
		create(objs...)
		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
		Expect(err).To(HaveOccurred())
		Expect(calls).To(Equal(retentionWriteBudget), "a locked-down namespace cannot drive unbounded API churn per pass")
	})

	It("drops the namespace's gauge series once it holds no reports", func() {
		r.Window = 0
		create(newReport("only", "AddonCheck", "gone", "gone-uid", now))
		reconcile()
		Expect(testutil.CollectAndCount(metrics.HealthReportsRetained)).To(Equal(4), "one series per report-writing kind while the namespace holds reports")
		reconcile()
		Expect(testutil.CollectAndCount(metrics.HealthReportsRetained)).To(BeZero(), "an empty namespace keeps no series")
	})

	It("never caps away the report a live check's status still names", func() {
		quiet := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: "quiet", Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
		busy := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: "busy", Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
		create(quiet, busy)
		quiet.Status.LastReportName = "quiet-only"
		Expect(k8sClient.Status().Update(ctx, quiet)).To(Succeed())
		create(
			newReport("quiet-only", "AddonCheck", "quiet", string(quiet.UID), now.Add(-3*time.Hour)),
			newReport("busy-old", "AddonCheck", "busy", string(busy.UID), now.Add(-2*time.Hour)),
			newReport("busy-new", "AddonCheck", "busy", string(busy.UID), now.Add(-time.Hour)),
		)
		r.CapPerKind = 2
		reconcile()
		Expect(names()).To(ConsistOf("quiet-only", "busy-new"), "the oldest is the quiet check's only report, so the next oldest went instead")
	})

	It("never caps away a live check's newest report before its status names it", func() {
		// The writer's order: create the new report, then publish
		// status.lastReportName. The creation triggers this sweep, which runs
		// while status still names the previous report.
		check := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: "flip", Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
		create(check)
		check.Status.LastReportName = "flip-pass"
		Expect(k8sClient.Status().Update(ctx, check)).To(Succeed())
		create(
			newReport("orphan-old", "AddonCheck", "gone", "gone-uid", now.Add(-3*time.Hour)),
			newReport("flip-pass", "AddonCheck", "flip", string(check.UID), now.Add(-2*time.Hour)),
			newReport("flip-fail", "AddonCheck", "flip", string(check.UID), now.Add(-time.Hour)),
		)
		r.CapPerKind = 1
		reconcile()
		Expect(names()).To(ConsistOf("flip-pass", "flip-fail"), "the orphan went; the named report and the in-flight newest one stay")

		// The writer now publishes the new name; the next sweep may take the old one.
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(check), check)).To(Succeed())
		check.Status.LastReportName = "flip-fail"
		Expect(k8sClient.Status().Update(ctx, check)).To(Succeed())
		reconcile()
		Expect(names()).To(ConsistOf("flip-fail"), "once published, the cap settles back to one per kind")
	})

	It("spares every report tied for a live check's newest", func() {
		// The in-flight report shares its predecessor's creation and observation
		// second, and its hash name sorts first: the name tie-break would call
		// the predecessor newest.
		check := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: "tied", Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
		create(check)
		check.Status.LastReportName = "zz-prev"
		Expect(k8sClient.Status().Update(ctx, check)).To(Succeed())
		create(
			newReport("zz-prev", "AddonCheck", "tied", string(check.UID), now),
			newReport("aa-new", "AddonCheck", "tied", string(check.UID), now),
		)
		created := metav1.NewTime(now.Truncate(time.Second))
		r.Client = &snapshotClient{Client: k8sClient, edit: func(list *fathomv1.HealthReportList) {
			for i := range list.Items {
				list.Items[i].CreationTimestamp = created
			}
		}}
		r.CapPerKind = 1
		reconcile()
		Expect(names()).To(ConsistOf("zz-prev", "aa-new"), "an ambiguous tie spares both")
	})

	It("spares the report a live check's status names now, not only the cached name", func() {
		check := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: "moving", Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
		create(check)
		check.Status.LastReportName = "moving-b"
		Expect(k8sClient.Status().Update(ctx, check)).To(Succeed())
		create(
			newReport("moving-a", "AddonCheck", "moving", string(check.UID), now.Add(-3*time.Hour)),
			newReport("moving-b", "AddonCheck", "moving", string(check.UID), now.Add(-2*time.Hour)),
			newReport("moving-c", "AddonCheck", "moving", string(check.UID), now.Add(-time.Hour)),
		)
		// The API names B; the check informer still names A. C is in flight.
		r.Client = staleCheckClient{Client: k8sClient, staleStatus: "moving", staleLatest: "moving-a"}
		r.APIReader = k8sClient
		r.CapPerKind = 2
		reconcile()
		Expect(names()).To(ContainElement("moving-b"), "the report the check names now is never capped away")
		Expect(names()).To(ConsistOf("moving-a", "moving-b", "moving-c"), "the cached name is spared too until the cache catches up")
	})

	It("spends no read on reports the cached view already spares", func() {
		// Every check ahead holds two reports tied for newest, one named by its
		// status: both are spared, and a re-read would only say so again.
		var objs []client.Object
		for i := range retentionReadBudget {
			check := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("t-%03d", i), Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
			create(check)
			check.Status.LastReportName = check.Name + "-a"
			Expect(k8sClient.Status().Update(ctx, check)).To(Succeed())
			objs = append(objs,
				newReport(check.Name+"-a", "AddonCheck", check.Name, string(check.UID), now.Add(-3*time.Hour)),
				newReport(check.Name+"-b", "AddonCheck", check.Name, string(check.UID), now.Add(-3*time.Hour)),
			)
		}
		v := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: "v", Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
		create(v)
		objs = append(objs,
			newReport("v-old", "AddonCheck", "v", string(v.UID), now.Add(-2*time.Hour)),
			newReport("v-new", "AddonCheck", "v", string(v.UID), now.Add(-time.Hour)),
		)
		create(objs...)
		// The tied pairs share a creation time too, older than v's reports.
		tied, later := metav1.NewTime(now.Add(-3*time.Hour)), metav1.NewTime(now.Add(-2*time.Hour))
		r.Client = &snapshotClient{Client: k8sClient, edit: func(list *fathomv1.HealthReportList) {
			for i := range list.Items {
				if strings.HasPrefix(list.Items[i].Name, "t-") {
					list.Items[i].CreationTimestamp = tied
				} else {
					list.Items[i].CreationTimestamp = later
				}
			}
		}}
		reads := 0
		r.APIReader = countingReader{Reader: k8sClient, calls: &reads}
		r.CapPerKind = 2*retentionReadBudget + 1
		for range 2 {
			_, _ = r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: ns}})
		}
		Expect(names()).NotTo(ContainElement("v-old"), "the victim behind them was re-read and pruned")
		Expect(names()).To(HaveLen(2*retentionReadBudget+1), "and nothing spared went")
	})

	It("confirms a check's absence uncached before orphaning its reports", func() {
		fresh := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: "fresh", Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
		recreated := &fathomv1.DNSCheck{ObjectMeta: metav1.ObjectMeta{Name: "recreated", Namespace: ns}, Spec: fathomv1.DNSCheckSpec{Targets: []fathomv1.DNSTarget{{Name: "kubernetes.default.svc.cluster.local"}}}}
		create(fresh, recreated)
		create(
			newReport("fresh-1", "AddonCheck", "fresh", string(fresh.UID), now),
			newReport("recreated-1", "DNSCheck", "recreated", string(recreated.UID), now),
		)
		// The cache has not caught up: it has not seen "fresh" at all, and still
		// holds the predecessor of "recreated". The API server has both.
		r.Client = staleCheckClient{Client: k8sClient, missing: "fresh", staleUID: "recreated"}
		r.APIReader = k8sClient

		reconcile()
		Expect(deletedAt("fresh-1")).To(BeEmpty(), "a check the cache has not seen yet is not deleted")
		Expect(deletedAt("recreated-1")).To(BeEmpty(), "nor is a recreated one the cache still holds with the old UID")

		r.Window = 0
		reconcile()
		Expect(names()).To(ConsistOf("fresh-1", "recreated-1"), "a zero window deletes nothing a stale cache calls orphaned")
	})

	It("never rewrites a stamp from a stale, unstamped copy", func() {
		create(newReport("once", "AddonCheck", "gone", "gone-uid", now.Add(-time.Hour)))
		stale := &snapshotClient{Client: k8sClient}
		Expect(stale.List(ctx, &fathomv1.HealthReportList{}, client.InNamespace(ns))).To(Succeed())
		r.Client = stale

		reconcile()
		first := deletedAt("once")
		Expect(first).To(Equal(now.Format(time.RFC3339)))

		// A second pass (say, triggered by another report's creation) reads the
		// same cached snapshot, from before the stamp landed.
		now = now.Add(time.Hour)
		reconcile()
		Expect(deletedAt("once")).To(Equal(first), "the original stamp stands; the window is not extended")
	})

	It("claims no stamp when an unrelated change makes the stamp conflict", func() {
		r.Window = 90 * time.Second
		create(newReport("touched", "AddonCheck", "gone", "gone-uid", now))
		stale := &snapshotClient{Client: k8sClient}
		Expect(stale.List(ctx, &fathomv1.HealthReportList{}, client.InNamespace(ns))).To(Succeed())
		// Someone else annotates the report after the list: the stamp conflicts.
		Expect(k8sClient.Patch(ctx, &fathomv1.HealthReport{ObjectMeta: metav1.ObjectMeta{Name: "touched", Namespace: ns}},
			client.RawPatch(types.MergePatchType, []byte(`{"metadata":{"annotations":{"example.com/note":"hi"}}}`)))).To(Succeed())
		r.Client = stale

		res := reconcile()
		Expect(deletedAt("touched")).To(BeEmpty(), "the conflicting stamp was not written")
		Expect(res.RequeueAfter).To(Equal(retentionContinueAfter), "so the report is looked at again shortly, not one window later")

		r.Client = k8sClient
		reconcile()
		Expect(deletedAt("touched")).To(Equal(now.Format(time.RFC3339)), "the next pass stamps it")
	})

	It("does not count a report someone else deleted after the list", func() {
		r.Window = 0
		create(newReport("racy", "AddonCheck", "gone", "gone-uid", now))
		stale := &snapshotClient{Client: k8sClient}
		Expect(stale.List(ctx, &fathomv1.HealthReportList{}, client.InNamespace(ns))).To(Succeed())
		r.Client = stale
		// The list sees "racy"; it is gone before the delete (a stale cache, or
		// the check's own history prune).
		Expect(k8sClient.Delete(ctx, &fathomv1.HealthReport{ObjectMeta: metav1.ObjectMeta{Name: "racy", Namespace: ns}})).To(Succeed())
		reconcile()
		Expect(testutil.ToFloat64(metrics.HealthReportsPrunedTotal.WithLabelValues(ns, "AddonCheck", "window"))).To(BeZero(), "this pass deleted nothing")
		Expect(recorder.Events).NotTo(Receive(), "and so records no ReportsPruned Event")
		Expect(testutil.ToFloat64(metrics.HealthReportsRetained.WithLabelValues(ns, "AddonCheck"))).To(BeZero(), "nor counts it as retained")
	})

	It("never deletes a same-name replacement of the report it listed", func() {
		r.Window = 0
		create(newReport("same", "AddonCheck", "gone", "gone-uid", now))
		stale := &snapshotClient{Client: k8sClient}
		Expect(stale.List(ctx, &fathomv1.HealthReportList{}, client.InNamespace(ns))).To(Succeed())
		// Since the list: the orphan went, and a live check's report took its name.
		Expect(k8sClient.Delete(ctx, &fathomv1.HealthReport{ObjectMeta: metav1.ObjectMeta{Name: "same", Namespace: ns}})).To(Succeed())
		check := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: "live", Namespace: ns}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
		create(check)
		Eventually(func() error {
			return k8sClient.Create(ctx, newReport("same", "AddonCheck", "live", string(check.UID), now))
		}).Should(Succeed())
		r.Client = stale

		reconcile()
		Expect(names()).To(ConsistOf("same"), "the replacement is not the report the window judged")
		var replacement fathomv1.HealthReport
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "same", Namespace: ns}, &replacement)).To(Succeed())
		Expect(replacement.Labels[fathomv1.LabelHealthReportSourceName]).To(Equal("live"))
		Expect(testutil.ToFloat64(metrics.HealthReportsPrunedTotal.WithLabelValues(ns, "AddonCheck", "window"))).To(BeZero(), "nothing was pruned")
	})

	It("tolerates a report that vanished between the list and the delete", func() {
		r.Window = 0
		rep := newReport("racy", "AddonCheck", "gone", "gone-uid", now)
		create(rep)
		Expect(k8sClient.Delete(ctx, rep)).To(Succeed())
		Eventually(func() bool {
			return apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(rep), &fathomv1.HealthReport{}))
		}).Should(BeTrue())
		reconcile()
	})
})

// refusingClient fails every Patch and Delete of one report, standing in for
// an admission policy or RBAC gap that affects a single object.
type refusingClient struct {
	client.Client
	name      string
	all       bool   // refuse every report, not just name
	prefix    string // refuse every report whose name starts with prefix
	patchOnly bool   // refuse only patches (stamps); deletes go through
	calls     *int   // writes attempted, refused or not
}

func (c refusingClient) refuses(obj client.Object) bool {
	if c.calls != nil {
		*c.calls++
	}
	return c.all || obj.GetName() == c.name || (c.prefix != "" && strings.HasPrefix(obj.GetName(), c.prefix))
}

func (c refusingClient) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	if c.refuses(obj) {
		return apierrors.NewForbidden(schema.GroupResource{Group: "fathom.skaphos.io", Resource: "healthreports"}, c.name, errors.New("denied by policy"))
	}
	return c.Client.Patch(ctx, obj, patch, opts...)
}

func (c refusingClient) Delete(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error {
	if c.refuses(obj) && !c.patchOnly {
		return apierrors.NewForbidden(schema.GroupResource{Group: "fathom.skaphos.io", Resource: "healthreports"}, c.name, errors.New("denied by policy"))
	}
	return c.Client.Delete(ctx, obj, opts...)
}

// staleCheckClient stands in for an informer cache that lags the API server:
// it has not seen the check named missing yet, still holds the deleted
// predecessor (another UID) of the check named staleUID, and still sees the
// AddonCheck named staleStatus naming staleLatest as its last report.
type staleCheckClient struct {
	client.Client
	missing, staleUID        string
	missingPrefix            string
	failing                  string // every Get of this check fails
	staleStatus, staleLatest string
}

func (c staleCheckClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if _, report := obj.(*fathomv1.HealthReport); !report && c.failing != "" && key.Name == c.failing {
		return apierrors.NewServiceUnavailable("check " + key.Name + " unreadable")
	}
	if _, report := obj.(*fathomv1.HealthReport); !report && (key.Name == c.missing || (c.missingPrefix != "" && strings.HasPrefix(key.Name, c.missingPrefix))) {
		return apierrors.NewNotFound(schema.GroupResource{Group: "fathom.skaphos.io"}, key.Name)
	}
	if err := c.Client.Get(ctx, key, obj, opts...); err != nil {
		return err
	}
	if _, report := obj.(*fathomv1.HealthReport); !report && key.Name == c.staleUID {
		obj.SetUID("predecessor-uid")
	}
	if check, ok := obj.(*fathomv1.AddonCheck); ok && key.Name == c.staleStatus {
		check.Status.LastReportName = c.staleLatest
	}
	return nil
}

// snapshotClient serves HealthReport lists from the first list it took (or
// from a list set up front), standing in for an informer cache that lags the
// API server. edit, if set, adjusts the snapshot once when it is taken. Every
// other call goes to the API server.
type snapshotClient struct {
	client.Client
	snapshot *fathomv1.HealthReportList
	edit     func(*fathomv1.HealthReportList)
}

func (c *snapshotClient) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	reports, ok := list.(*fathomv1.HealthReportList)
	if !ok {
		return c.Client.List(ctx, list, opts...)
	}
	if c.snapshot == nil {
		c.snapshot = &fathomv1.HealthReportList{}
		if err := c.Client.List(ctx, c.snapshot, opts...); err != nil {
			c.snapshot = nil
			return err
		}
		if c.edit != nil {
			c.edit(c.snapshot)
		}
	}
	c.snapshot.DeepCopyInto(reports)
	return nil
}

// countingReader counts uncached reads and, with fail set, refuses them all,
// standing in for an API server outage.
// goneNamespaceReader answers every Namespace read with NotFound, as the API
// server does once a namespace's deletion finishes.
type goneNamespaceReader struct {
	client.Reader
}

func (g goneNamespaceReader) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if _, ok := obj.(*corev1.Namespace); ok {
		return apierrors.NewNotFound(corev1.Resource("namespaces"), key.Name)
	}
	return g.Reader.Get(ctx, key, obj, opts...)
}

type countingReader struct {
	client.Reader
	calls      *int
	fail       bool
	failPrefix string // refuse only reads of objects whose name starts with this
}

func (c countingReader) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	*c.calls++
	if c.fail || (c.failPrefix != "" && strings.HasPrefix(key.Name, c.failPrefix)) {
		return apierrors.NewServiceUnavailable("api server unavailable")
	}
	return c.Reader.Get(ctx, key, obj, opts...)
}
