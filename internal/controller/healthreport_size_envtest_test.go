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

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	"github.com/skaphos/fathom/internal/adapter/registry"
	"github.com/skaphos/fathom/internal/healthreport"
	"github.com/skaphos/fathom/internal/nodecert"
	"github.com/skaphos/fathom/internal/nodehealth"
	"github.com/skaphos/fathom/pkg/adapter"
)

// fixedAdapter returns the same results on every run.
type fixedAdapter struct {
	fakeAddonAdapter
	checks  []adapter.CheckResult
	version string
	err     error
}

func (a fixedAdapter) Run(context.Context, adapter.Request) (adapter.Result, error) {
	return adapter.Result{Checks: a.checks, DetectedVersion: a.version}, a.err
}

// These run against a real API server, because its limits are the point: the fake
// client stores an object of any size.
var _ = Describe("HealthReport size", func() {
	storedReport := func(name string) *fathomv1.HealthReport {
		GinkgoHelper()
		report := &fathomv1.HealthReport{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: "default", Name: name}, report)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, report))).To(Succeed()) })
		return report
	}
	expectTruncated := func(report *fathomv1.HealthReport, observed int) {
		GinkgoHelper()
		note := report.Spec.Truncation
		Expect(note).NotTo(BeNil())
		Expect(note.ObservedChecks).To(BeEquivalentTo(observed))
		Expect(note.OmittedChecks).To(BeEquivalentTo(observed - len(report.Spec.Checks)))
		Expect(note.OmittedChecks).To(BeNumerically(">", 0))
		counted := int32(0)
		for _, c := range note.OmittedByResult {
			counted += c.Count
		}
		Expect(counted).To(Equal(note.OmittedChecks))
	}
	count := func(report *fathomv1.HealthReport, result fathomv1.HealthReportResult) int {
		n := 0
		for _, c := range report.Spec.Checks {
			if c.Result == result {
				n++
			}
		}
		return n
	}

	It("stores the verdict and the worst results of a large add-on check", func() {
		const total = 8000
		checks := make([]adapter.CheckResult, total)
		for i := range checks {
			checks[i] = adapter.CheckResult{Family: "system_health", Outcome: adapter.OutcomePass,
				TargetRef: adapter.TargetRef{APIVersion: "example.io/v1", Kind: "Widget", Namespace: "team", Name: fmt.Sprintf("widget-%05d", i)},
				Summary:   "Widget condition Ready is True", Details: map[string]string{"conditionType": "Ready", "status": "True"}}
		}
		checks[total-2].Outcome = adapter.OutcomeWarn
		checks[total-1].Outcome = adapter.OutcomeFail
		adapter.MarkAbsent(checks[10].Details)
		adapters := registry.New(logr.Discard())
		Expect(adapters.Register(fixedAdapter{checks: checks})).To(Succeed())

		check := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: "large-addon", Namespace: "default"}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
		Expect(k8sClient.Create(ctx, check)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, check))).To(Succeed()) })
		key := client.ObjectKeyFromObject(check)
		_, err := (&AddonCheckReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), Adapters: adapters}).
			Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())

		Expect(k8sClient.Get(ctx, key, check)).To(Succeed())
		Expect(check.Status.LastResult).To(Equal("Fail"))
		// Status is computed from every result, not from the stored ones.
		Expect(check.Status.Absent).To(BeEquivalentTo(1))
		report := storedReport(check.Status.LastReportName)
		expectTruncated(report, total)
		Expect(report.Spec.Result).To(Equal(fathomv1.HealthReportResultFail))
		Expect(count(report, "Fail")).To(Equal(1))
		Expect(count(report, "Warn")).To(Equal(1))
		Expect(report.Spec.Truncation.OmittedByResult).To(HaveLen(1))
		Expect(report.Spec.Truncation.OmittedByResult[0].Result).To(Equal(fathomv1.HealthReportResultPass))

		By("changing the metadata of a report at the bound")
		patch := client.MergeFrom(report.DeepCopy())
		report.Annotations = map[string]string{"example.io/note": strings.Repeat("x", 1000)}
		Expect(k8sClient.Patch(ctx, report, patch)).To(Succeed())
	})

	It("stores one result of an extreme length", func() {
		adapters := registry.New(logr.Discard())
		Expect(adapters.Register(fixedAdapter{checks: []adapter.CheckResult{{Family: "system_health", Outcome: adapter.OutcomeError,
			TargetRef: adapter.TargetRef{Kind: "Widget", Name: "w"}, Summary: strings.Repeat("<", 2<<20)}}})).To(Succeed())
		check := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: "long-addon", Namespace: "default"}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
		Expect(k8sClient.Create(ctx, check)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, check))).To(Succeed()) })
		key := client.ObjectKeyFromObject(check)
		_, err := (&AddonCheckReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), Adapters: adapters}).
			Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, key, check)).To(Succeed())
		Expect(check.Status.LastResult).To(Equal("Error"))
		report := storedReport(check.Status.LastReportName)
		Expect(report.Spec.Checks).To(HaveLen(1))
		Expect(report.Spec.Truncation.ShortenedChecks).To(BeEquivalentTo(1))
	})

	for _, length := range []int{40_000, 2 << 20} {
		It(fmt.Sprintf("bounds the condition message for an adapter error of %d characters", length), func() {
			adapters := registry.New(logr.Discard())
			Expect(adapters.Register(fixedAdapter{err: errors.New(strings.Repeat("é", length)), version: strings.Repeat("v", length)})).To(Succeed())
			check := &fathomv1.AddonCheck{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("long-error-%d", length), Namespace: "default"}, Spec: fathomv1.AddonCheckSpec{AddonType: "cert-manager"}}
			Expect(k8sClient.Create(ctx, check)).To(Succeed())
			DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, check))).To(Succeed()) })
			key := client.ObjectKeyFromObject(check)
			_, err := (&AddonCheckReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), Adapters: adapters}).
				Reconcile(ctx, reconcile.Request{NamespacedName: key})
			Expect(err).NotTo(HaveOccurred())

			Expect(k8sClient.Get(ctx, key, check)).To(Succeed())
			Expect(check.Status.LastResult).To(Equal("Error"))
			Expect(check.Status.DetectedVersion).To(HaveLen(maxDetectedVersionBytes))
			ready := apiMeta.FindStatusCondition(check.Status.Conditions, addonCheckConditionReady)
			Expect(ready).NotTo(BeNil())
			Expect(ready.Reason).To(Equal("AdapterRunFailed"))
			Expect(ready.Message).To(HaveSuffix(healthreport.ShortenedMarker))
			storedReport(check.Status.LastReportName)
		})
	}

	It("warns once when an older CRD drops the truncation note", func() {
		// The suite's client refuses unknown fields. The operator's uses the API
		// server's default, which drops them.
		operatorClient, err := client.New(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		crdKey := types.NamespacedName{Name: "healthreports.fathom.skaphos.io"}
		crd := &unstructured.Unstructured{}
		crd.SetAPIVersion("apiextensions.k8s.io/v1")
		crd.SetKind("CustomResourceDefinition")
		Expect(k8sClient.Get(ctx, crdKey, crd)).To(Succeed())
		original := crd.DeepCopy()

		noteSurvives := func() bool {
			GinkgoHelper()
			probe := sizedReport()
			probe.Namespace, probe.Name, probe.GenerateName = "default", "", "note-probe-"
			probe.Spec.Truncation = &fathomv1.HealthReportTruncation{ObservedChecks: 1}
			Expect(operatorClient.Create(ctx, probe)).To(Succeed())
			survives := probe.Spec.Truncation != nil
			Expect(k8sClient.Delete(ctx, probe)).To(Succeed())
			return survives
		}
		DeferCleanup(func() {
			current := crd.DeepCopy()
			Expect(k8sClient.Get(ctx, crdKey, current)).To(Succeed())
			current.Object["spec"] = original.Object["spec"]
			Expect(k8sClient.Update(ctx, current)).To(Succeed())
			Eventually(noteSurvives, 30*time.Second, 200*time.Millisecond).Should(BeTrue())
		})
		versions, _, err := unstructured.NestedSlice(crd.Object, "spec", "versions")
		Expect(err).NotTo(HaveOccurred())
		unstructured.RemoveNestedField(versions[0].(map[string]any), "schema", "openAPIV3Schema", "properties", "spec", "properties", "truncation")
		Expect(unstructured.SetNestedSlice(crd.Object, versions, "spec", "versions")).To(Succeed())
		Expect(k8sClient.Update(ctx, crd)).To(Succeed())
		Eventually(noteSurvives, 30*time.Second, 200*time.Millisecond).Should(BeFalse())

		var checks []fathomv1.HealthReportCheck
		for i := range 5000 {
			checks = append(checks, sizedCheck(fmt.Sprint(i), "Pass", "fine"))
		}
		recorder := events.NewFakeRecorder(10)
		for _, want := range []bool{true, false} { // It warns once per report.
			report := sizedReport(checks...)
			report.Namespace, report.Name = "default", "no-room-for-a-note"
			_, created, err := createOrReuseHealthReport(ctx, operatorClient, recorder, &fathomv1.AddonCheck{}, report)
			Expect(err).NotTo(HaveOccurred())
			Expect(created).To(Equal(want))
		}
		Expect(storedReport("no-room-for-a-note").Spec.Truncation).To(BeNil())
		Expect(recorder.Events).To(HaveLen(1))
		Expect(<-recorder.Events).To(And(HavePrefix("Warning HealthReportCRDOutdated"), ContainSubstring("the HealthReport CRD is older than the operator and must be updated")))
	})

	It("stores a certificate check of a large fleet", func() {
		check := &fathomv1.NodeCertificateCheck{ObjectMeta: metav1.ObjectMeta{Name: "large-certs", Namespace: "default"},
			Spec: fathomv1.NodeCertificateCheckSpec{Paths: []string{"/etc/kubernetes/pki"}}}
		Expect(k8sClient.Create(ctx, check)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, check))).To(Succeed()) })

		const nodes, certs = 600, 10
		var reports []nodecert.NodeReport
		for n := range nodes {
			r := nodecert.NodeReport{Node: fmt.Sprintf("node-%04d", n), ObservedAt: time.Now()}
			for c := range certs {
				outcome := nodecert.OutcomePass
				if n == nodes-1 && c == certs-1 {
					outcome = nodecert.OutcomeFail
				}
				r.Certs = append(r.Certs, nodecert.CertResult{Path: fmt.Sprintf("/etc/kubernetes/pki/cert-%d.crt", c), Source: "file",
					Subject: "CN=kube-apiserver", Issuer: "CN=kubernetes", Serial: "0123456789abcdef", NotAfter: time.Now().Add(time.Hour),
					SANs: []string{"kubernetes.default.svc", "10.96.0.1"}, Outcome: outcome, Summary: "certificate expires in 90 days"})
			}
			reports = append(reports, r)
		}
		r := &NodeCertificateCheckReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}
		Expect(r.rollup(ctx, logr.Discard(), check, reports, aggregateNodeReports(reports), time.Minute)).To(Succeed())
		Expect(k8sClient.Status().Update(ctx, check)).To(Succeed())

		Expect(check.Status.LastResult).To(Equal("Fail"))
		report := storedReport(check.Status.LastReportName)
		expectTruncated(report, nodes*certs)
		Expect(count(report, "Fail")).To(Equal(1))
	})

	It("stores a node health check of a large fleet", func() {
		check := &fathomv1.NodeHealthCheck{ObjectMeta: metav1.ObjectMeta{Name: "large-nodes", Namespace: "default"},
			Spec: fathomv1.NodeHealthCheckSpec{Checks: []fathomv1.NodeHealthCheckItem{{Type: fathomv1.NodeHealthCheckNodeCondition}}}}
		Expect(k8sClient.Create(ctx, check)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, check))).To(Succeed()) })

		const nodes, items = 500, 16
		var evals []nodeHealthEvaluation
		for n := range nodes {
			e := nodeHealthEvaluation{Node: fmt.Sprintf("node-%04d", n), ObservedAt: time.Now(), Outcome: nodehealth.OutcomePass}
			for i := range items {
				e.Checks = append(e.Checks, nodehealth.CheckResult{Type: "DiskHeadroom", Path: fmt.Sprintf("/var/lib/data-%d", i),
					Outcome: nodehealth.OutcomePass, Summary: "41.0% free", PercentFree: ptr.To(41.0), Total: 1 << 40, Free: 1 << 39})
			}
			evals = append(evals, e)
		}
		last := &evals[nodes-1]
		last.Checks[items-1].Outcome, last.Outcome = nodehealth.OutcomeFail, nodehealth.OutcomeFail
		r := &NodeHealthCheckReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}
		Expect(r.rollup(ctx, logr.Discard(), check, evals, aggregateNodeHealth(evals), time.Minute)).To(Succeed())
		Expect(k8sClient.Status().Update(ctx, check)).To(Succeed())

		Expect(check.Status.LastResult).To(Equal("Fail"))
		report := storedReport(check.Status.LastReportName)
		expectTruncated(report, nodes*items)
		Expect(count(report, "Fail")).To(Equal(1))
	})

	It("stores a report of exactly the largest size in full", func() {
		report := sizedReport()
		report.Namespace, report.Name = "default", "at-the-bound"
		report.Spec.SourceRef.Namespace = "default"
		// All names have one length, so every result takes the same room.
		each, err := encodedSize(sizedCheck("p00000", "Pass", "fine"))
		Expect(err).NotTo(HaveOccurred())
		empty, err := encodedSize(report)
		Expect(err).NotTo(HaveOccurred())
		for i := range (maxHealthReportBytes - empty - listOverhead) / (each + 1) {
			report.Spec.Checks = append(report.Spec.Checks, sizedCheck(fmt.Sprintf("p%05d", i), "Pass", "fine"))
		}
		size, err := encodedSize(report)
		Expect(err).NotTo(HaveOccurred())
		report.Spec.Checks[0].Summary += strings.Repeat("x", maxHealthReportBytes-size)
		Expect(encodedSize(report)).To(Equal(maxHealthReportBytes))
		want := len(report.Spec.Checks)

		_, created, err := createOrReuseHealthReport(ctx, k8sClient, nil, report, report)
		Expect(err).NotTo(HaveOccurred())
		Expect(created).To(BeTrue())
		stored := storedReport("at-the-bound")
		Expect(stored.Spec.Checks).To(HaveLen(want))
		Expect(stored.Spec.Truncation).To(BeNil())
	})
})
