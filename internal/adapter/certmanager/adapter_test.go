/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package certmanager

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	admissionv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apixv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/skaphos/fathom/pkg/adapter"
)

func TestAdapterMetadata(t *testing.T) {
	a := New()
	if a.Name() != "cert-manager" {
		t.Fatalf("Name: got %q, want cert-manager", a.Name())
	}
	if a.ContractVersion() != adapter.ContractVersion {
		t.Fatalf("ContractVersion: got %q, want %q", a.ContractVersion(), adapter.ContractVersion)
	}
	caps := a.Capabilities()
	if len(caps.AddonTypes) != 1 || caps.AddonTypes[0] != "cert-manager" {
		t.Fatalf("AddonTypes: got %#v, want [cert-manager]", caps.AddonTypes)
	}
	if len(caps.Families) != 3 {
		t.Fatalf("Families: got %#v, want 3 families", caps.Families)
	}
}

func TestRun_SystemHealthPassesByDefault(t *testing.T) {
	result, err := New().Run(context.Background(), adapter.Request{
		Client: newFakeClient(t, healthyObjects(false)...),
		Logger: logr.Discard(),
		Target: adapter.TargetRef{APIVersion: "fathom.skaphos.io/v1", Kind: "AddonCheck", Namespace: "default", Name: "cert-manager"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(result.Checks) != 12 {
		t.Fatalf("checks: got %d, want 12", len(result.Checks))
	}
	for _, check := range result.Checks {
		if check.Outcome != adapter.OutcomePass {
			t.Fatalf("check %s/%s outcome: got %s, want Pass: %s", check.TargetRef.Kind, check.TargetRef.Name, check.Outcome, check.Summary)
		}
	}
}

func TestRun_WebhookProbeEnabledChecksService(t *testing.T) {
	result, err := New().Run(context.Background(), adapter.Request{
		Client: newFakeClient(t, healthyObjects(true)...),
		Logger: logr.Discard(),
		Policy: map[adapter.Family]adapter.FamilyPolicy{
			FamilySystemHealth: {Enabled: true, Thresholds: map[string]string{thresholdWebhookProbe: "true"}},
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(result.Checks) != 16 {
		t.Fatalf("checks: got %d, want 16", len(result.Checks))
	}
	assertHasOutcome(t, result.Checks, "Service", "cert-manager-webhook", adapter.OutcomePass, "routable")
	assertHasOutcome(t, result.Checks, "ValidatingWebhookConfiguration", "cert-manager-webhook", adapter.OutcomePass, "ready")
	assertHasOutcome(t, result.Checks, "MutatingWebhookConfiguration", "cert-manager-webhook", adapter.OutcomePass, "ready")
	assertHasOutcome(t, result.Checks, "Certificate", "fathom-webhook-probe", adapter.OutcomePass, "dry-run admission succeeded")
}

func TestRun_SystemHealthDisabledSkips(t *testing.T) {
	result, err := New().Run(context.Background(), adapter.Request{
		Client: newFakeClient(t),
		Logger: logr.Discard(),
		Target: adapter.TargetRef{APIVersion: "fathom.skaphos.io/v1", Kind: "AddonCheck", Namespace: "default", Name: "cert-manager"},
		Policy: map[adapter.Family]adapter.FamilyPolicy{
			FamilySystemHealth: {Enabled: false},
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(result.Checks) != 1 {
		t.Fatalf("checks: got %d, want 1", len(result.Checks))
	}
	if result.Checks[0].Outcome != adapter.OutcomeSkipped {
		t.Fatalf("outcome: got %s, want Skipped", result.Checks[0].Outcome)
	}
}

func TestRun_MissingDeploymentFails(t *testing.T) {
	objects := healthyObjects(false)
	objects = objects[1:]
	result, err := New().Run(context.Background(), adapter.Request{Client: newFakeClient(t, objects...), Logger: logr.Discard()})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	assertHasOutcome(t, result.Checks, "Deployment", "cert-manager", adapter.OutcomeFail, "missing")
}

func TestRun_UnreadyPodWarns(t *testing.T) {
	// A live not-ready pod is Warn, not Fail: checkDeployment is the
	// authoritative outage signal and the deployment here is available (#160).
	objects := healthyObjects(false)
	pod := objects[1].(*corev1.Pod)
	pod.Status.Conditions[0].Status = corev1.ConditionFalse
	result, err := New().Run(context.Background(), adapter.Request{Client: newFakeClient(t, objects...), Logger: logr.Discard()})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	assertHasOutcome(t, result.Checks, "Pod", "cert-manager", adapter.OutcomeWarn, "not ready")
	assertNoOutcome(t, result.Checks, "Pod", "cert-manager", adapter.OutcomeFail)
	// A present-but-unhealthy target is not absent: the marker must distinguish
	// "not installed" from "installed but degraded" (SKA-526).
	assertHasDetail(t, result.Checks, "Pod", "cert-manager", adapter.DetailAbsent, "")
}

func TestRun_TerminatingAndEvictedPodsNotGraded(t *testing.T) {
	// Rolling update + a lingering Evicted pod: the cert-manager deployment is
	// available with one ready pod, plus a terminating old pod and an Evicted
	// pod. Neither churned-out pod may force a Fail.
	objects := healthyObjects(false)
	objects = append(objects,
		terminatingPodNamed("cert-manager-old", "cert-manager"),
		evictedPodNamed("cert-manager-evicted", "cert-manager"),
	)
	result, err := New().Run(context.Background(), adapter.Request{Client: newFakeClient(t, objects...), Logger: logr.Discard()})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	assertHasOutcome(t, result.Checks, "Pod", "cert-manager", adapter.OutcomePass, "ready")
	// Filtered pods must produce no verdict at all — not merely no Fail.
	for _, filtered := range []string{"cert-manager-old", "cert-manager-evicted"} {
		for _, o := range []adapter.Outcome{adapter.OutcomeFail, adapter.OutcomeWarn, adapter.OutcomePass} {
			assertNoOutcome(t, result.Checks, "Pod", filtered, o)
		}
	}
}

func TestRun_AllPodsTerminatingButUnavailableStillFails(t *testing.T) {
	// Safety invariant: when every pod is filtered out AND the deployment is
	// unavailable, checkDeployment still Fails; checkPods only Skips.
	objects := []clientObject{
		unavailableDeployment("cert-manager"),
		terminatingPodNamed("cert-manager-old", "cert-manager"),
	}
	for _, cv := range crds {
		objects = append(objects, establishedCRD(cv.name))
	}
	result, err := New().Run(context.Background(), adapter.Request{Client: newFakeClient(t, objects...), Logger: logr.Discard()})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	assertHasOutcome(t, result.Checks, "Deployment", "cert-manager", adapter.OutcomeFail, "not fully available")
	assertHasOutcome(t, result.Checks, "Pod", "cert-manager", adapter.OutcomeSkipped, "only terminating")
}

func TestRun_RestartAnomalyWarns(t *testing.T) {
	objects := healthyObjects(false)
	pod := objects[1].(*corev1.Pod)
	pod.Status.ContainerStatuses[0].RestartCount = 4
	result, err := New().Run(context.Background(), adapter.Request{Client: newFakeClient(t, objects...), Logger: logr.Discard()})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	assertHasOutcome(t, result.Checks, "Pod", "cert-manager", adapter.OutcomeWarn, "restart count")
}

func TestRun_MultiReplicaDeploymentReportsEveryPod(t *testing.T) {
	objects := healthyObjects(false)
	deployment := objects[0].(*appsv1.Deployment)
	replicas := int32(2)
	deployment.Spec.Replicas = &replicas
	deployment.Status.AvailableReplicas = 2
	objects = append(objects, readyPodNamed("cert-manager-extra", "cert-manager"))

	result, err := New().Run(context.Background(), adapter.Request{Client: newFakeClient(t, objects...), Logger: logr.Discard()})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	assertHasOutcome(t, result.Checks, "Pod", "cert-manager", adapter.OutcomePass, "ready")
	assertHasOutcome(t, result.Checks, "Pod", "cert-manager-extra", adapter.OutcomePass, "ready")
}

func TestRun_WebhookProbeMissingConfigurationFails(t *testing.T) {
	objects := healthyObjects(true)
	objects = objects[:len(objects)-1]
	result, err := New().Run(context.Background(), adapter.Request{
		Client: newFakeClient(t, objects...),
		Logger: logr.Discard(),
		Policy: map[adapter.Family]adapter.FamilyPolicy{
			FamilySystemHealth: {Enabled: true, Thresholds: map[string]string{thresholdWebhookProbe: "true"}},
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	assertHasOutcome(t, result.Checks, "MutatingWebhookConfiguration", "cert-manager-webhook", adapter.OutcomeFail, "missing")
}

func TestRun_MissingCRDFails(t *testing.T) {
	objects := healthyObjects(false)
	objects = objects[:len(objects)-1]
	result, err := New().Run(context.Background(), adapter.Request{Client: newFakeClient(t, objects...), Logger: logr.Discard()})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	assertHasOutcome(t, result.Checks, "CustomResourceDefinition", "orders.acme.cert-manager.io", adapter.OutcomeFail, "missing")
}

// TestRun_AbsentComponentsCarryMarker runs against a cluster with no cert-manager
// objects (webhook probe enabled) and asserts every not-installed component —
// Deployment, CRD, webhook Service, and both webhook configurations — is a Fail
// that carries the adapter.DetailAbsent marker so status.absent counts it and it
// stays distinct from an installed-but-broken component (SKA-526).
func TestRun_AbsentComponentsCarryMarker(t *testing.T) {
	result, err := New().Run(context.Background(), adapter.Request{
		Client: newFakeClient(t),
		Logger: logr.Discard(),
		Policy: map[adapter.Family]adapter.FamilyPolicy{
			FamilySystemHealth: {Enabled: true, Thresholds: map[string]string{thresholdWebhookProbe: "true"}},
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, tc := range []struct{ kind, name string }{
		{"Deployment", "cert-manager"},
		{"CustomResourceDefinition", "orders.acme.cert-manager.io"},
		{"Service", "cert-manager-webhook"},
		{"ValidatingWebhookConfiguration", "cert-manager-webhook"},
		{"MutatingWebhookConfiguration", "cert-manager-webhook"},
	} {
		assertHasOutcome(t, result.Checks, tc.kind, tc.name, adapter.OutcomeFail, "missing")
		assertHasDetail(t, result.Checks, tc.kind, tc.name, adapter.DetailAbsent, "true")
	}
}

func TestRun_SystemHealthSupportsCustomNames(t *testing.T) {
	result, err := New().Run(context.Background(), adapter.Request{
		Client: newFakeClient(t,
			healthyDeployment("rke2-cert-manager"), readyPodNamed("rke2-cert-manager", "rke2-cert-manager"),
			healthyDeployment("rke2-cert-manager-webhook"), readyPodNamed("rke2-cert-manager-webhook", "rke2-cert-manager-webhook"),
			healthyDeployment("rke2-cert-manager-cainjector"), readyPodNamed("rke2-cert-manager-cainjector", "rke2-cert-manager-cainjector"),
			webhookService("rke2-cert-manager-webhook"),
			validatingWebhookConfigurationNamed("rke2-cert-manager-webhook", "rke2-cert-manager-webhook", defaultNamespace),
			mutatingWebhookConfigurationNamed("rke2-cert-manager-webhook", "rke2-cert-manager-webhook", defaultNamespace),
		),
		Logger: logr.Discard(),
		Policy: map[adapter.Family]adapter.FamilyPolicy{
			FamilySystemHealth: {Enabled: true, Thresholds: map[string]string{
				thresholdControllerName: "rke2-cert-manager",
				thresholdWebhookName:    "rke2-cert-manager-webhook",
				thresholdCainjectorName: "rke2-cert-manager-cainjector",
				thresholdWebhookService: "rke2-cert-manager-webhook",
				thresholdWebhookConfig:  "rke2-cert-manager-webhook",
				thresholdWebhookProbe:   "true",
			}},
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	assertHasOutcome(t, result.Checks, "Deployment", "rke2-cert-manager", adapter.OutcomePass, "available")
	assertHasOutcome(t, result.Checks, "Deployment", "rke2-cert-manager-webhook", adapter.OutcomePass, "available")
	assertHasOutcome(t, result.Checks, "Deployment", "rke2-cert-manager-cainjector", adapter.OutcomePass, "available")
	assertHasOutcome(t, result.Checks, "Service", "rke2-cert-manager-webhook", adapter.OutcomePass, "routable")
}

func TestRun_IssuerHealthChecksIssuersAndClusterIssuers(t *testing.T) {
	result, err := New().Run(context.Background(), adapter.Request{
		Client: newFakeClient(t,
			readyIssuer("Issuer", defaultNamespace, "local-issuer"),
			notReadyIssuer("ClusterIssuer", "", "global-issuer"),
		),
		Logger: logr.Discard(),
		Policy: map[adapter.Family]adapter.FamilyPolicy{
			FamilyIssuerHealth: {Enabled: true},
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	assertHasOutcome(t, result.Checks, "Issuer", "local-issuer", adapter.OutcomePass, "ready")
	assertHasOutcome(t, result.Checks, "ClusterIssuer", "global-issuer", adapter.OutcomeFail, "not ready")
}

func TestRun_IssuerHealthSupportsKindSelector(t *testing.T) {
	result, err := New().Run(context.Background(), adapter.Request{
		Client: newFakeClient(t,
			readyIssuer("Issuer", defaultNamespace, "local-issuer"),
			readyIssuer("ClusterIssuer", "", "global-issuer"),
		),
		Logger: logr.Discard(),
		Policy: map[adapter.Family]adapter.FamilyPolicy{
			FamilyIssuerHealth: {Enabled: true, Thresholds: map[string]string{thresholdKinds: "Issuer"}},
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	assertHasOutcome(t, result.Checks, "Issuer", "local-issuer", adapter.OutcomePass, "ready")
	assertNoKind(t, result.Checks, "ClusterIssuer")
}

func TestRun_CertificateHealthChecksReadinessAndExpiry(t *testing.T) {
	now := time.Now().UTC()
	result, err := New().Run(context.Background(), adapter.Request{
		Client: newFakeClient(t,
			readyCertificate("healthy-cert", now.Add(60*24*time.Hour), now.Add(30*24*time.Hour)),
			readyCertificate("warning-cert", now.Add(20*24*time.Hour), now.Add(10*24*time.Hour)),
			notReadyCertificate("broken-cert"),
		),
		Logger: logr.Discard(),
		Policy: map[adapter.Family]adapter.FamilyPolicy{
			FamilyCertHealth: {Enabled: true, Thresholds: map[string]string{thresholdWarnDays: "30", thresholdFailDays: "7"}},
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	assertHasOutcome(t, result.Checks, "Certificate", "healthy-cert", adapter.OutcomePass, "ready")
	assertHasOutcome(t, result.Checks, "Certificate", "warning-cert", adapter.OutcomeWarn, "warnDays")
	assertHasOutcome(t, result.Checks, "Certificate", "broken-cert", adapter.OutcomeFail, "not ready")
	assertHasDetail(t, result.Checks, "Certificate", "healthy-cert", "issuerRefName", "local-issuer")
	assertHasDetail(t, result.Checks, "Certificate", "healthy-cert", "secretName", "healthy-cert-tls")
}

func TestRun_CertificateHealthFailsNearExpiryAndWarnsOnPastRenewal(t *testing.T) {
	now := time.Now().UTC()
	result, err := New().Run(context.Background(), adapter.Request{
		Client: newFakeClient(t,
			readyCertificate("expiring-cert", now.Add(3*24*time.Hour), now.Add(24*time.Hour)),
			readyCertificate("renewal-due-cert", now.Add(60*24*time.Hour), now.Add(-24*time.Hour)),
		),
		Logger: logr.Discard(),
		Policy: map[adapter.Family]adapter.FamilyPolicy{
			FamilyCertHealth: {Enabled: true, Thresholds: map[string]string{thresholdWarnDays: "30", thresholdFailDays: "7"}},
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	assertHasOutcome(t, result.Checks, "Certificate", "expiring-cert", adapter.OutcomeFail, "failDays")
	assertHasOutcome(t, result.Checks, "Certificate", "renewal-due-cert", adapter.OutcomeWarn, "renewal time")
}

// TestRun_FamilyAttribution locks the contract that every CheckResult is
// tagged with the policy family that gated its execution. SKA-428: the
// `check()` and `skipped()` helpers used to hardcode Family=system_health,
// so checkIssuers/checkCertificates emissions (both Pass and empty-cluster
// Skipped) showed up under the wrong family — breaking the join between
// AddonCheck.spec.policy.<family> and HealthReport.spec.checks[].family.
func TestRun_FamilyAttribution(t *testing.T) {
	now := time.Now().UTC()
	result, err := New().Run(context.Background(), adapter.Request{
		Client: newFakeClient(t,
			append(
				healthyObjects(false),
				readyIssuer("Issuer", defaultNamespace, "local-issuer"),
				readyCertificate("healthy-cert", now.Add(60*24*time.Hour), now.Add(30*24*time.Hour)),
			)...,
		),
		Logger: logr.Discard(),
		Policy: map[adapter.Family]adapter.FamilyPolicy{
			FamilySystemHealth: {Enabled: true},
			FamilyIssuerHealth: {Enabled: true},
			FamilyCertHealth:   {Enabled: true, Thresholds: map[string]string{thresholdWarnDays: "30", thresholdFailDays: "7"}},
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	// system_health emissions
	assertFamily(t, result.Checks, "Deployment", "cert-manager", FamilySystemHealth)
	assertFamily(t, result.Checks, "Deployment", "cert-manager-webhook", FamilySystemHealth)
	assertFamily(t, result.Checks, "CustomResourceDefinition", "certificates.cert-manager.io", FamilySystemHealth)

	// issuer_health emission must carry FamilyIssuerHealth, not the
	// hardcoded FamilySystemHealth of the pre-SKA-428 contract.
	assertFamily(t, result.Checks, "Issuer", "local-issuer", FamilyIssuerHealth)

	// certificate_health emission must carry FamilyCertHealth.
	assertFamily(t, result.Checks, "Certificate", "healthy-cert", FamilyCertHealth)
}

// TestRun_EmptyClusterSkippedFamilyAttribution covers the original SKA-428
// reproducer: with issuer_health / certificate_health enabled and no
// matching resources in the cluster, the synthesized Skipped entries
// must carry the policy family, not system_health.
func TestRun_EmptyClusterSkippedFamilyAttribution(t *testing.T) {
	result, err := New().Run(context.Background(), adapter.Request{
		Client: newFakeClient(t, healthyObjects(false)...),
		Logger: logr.Discard(),
		Policy: map[adapter.Family]adapter.FamilyPolicy{
			FamilySystemHealth: {Enabled: true},
			FamilyIssuerHealth: {Enabled: true},
			FamilyCertHealth:   {Enabled: true},
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	assertHasOutcome(t, result.Checks, "Issuer", "issuers", adapter.OutcomeSkipped, "no matching issuers")
	assertFamily(t, result.Checks, "Issuer", "issuers", FamilyIssuerHealth)

	assertHasOutcome(t, result.Checks, "Certificate", "certificates", adapter.OutcomeSkipped, "no matching certificates")
	assertFamily(t, result.Checks, "Certificate", "certificates", FamilyCertHealth)
}

func TestPolicyNamespaces_EmptyMeansAllNamespaces(t *testing.T) {
	got := policyNamespaces(adapter.FamilyPolicy{})
	if len(got) != 1 || got[0] != "" {
		t.Fatalf("policyNamespaces(empty) = %v, want an all-namespaces selector", got)
	}
}

func TestRun_AllNamespaceSelectorErrorsUseStableTargetNames(t *testing.T) {
	invalid := &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
		Key: "app", Operator: metav1.LabelSelectorOperator("invalid"),
	}}}
	result, err := New().Run(context.Background(), adapter.Request{
		Client: newFakeClient(t),
		Logger: logr.Discard(),
		Policy: map[adapter.Family]adapter.FamilyPolicy{
			FamilyIssuerHealth: {Enabled: true, LabelSelector: invalid},
			FamilyCertHealth:   {Enabled: true, LabelSelector: invalid},
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	assertHasOutcome(t, result.Checks, "Issuer", "issuers", adapter.OutcomeError, "selector is invalid")
	assertHasOutcome(t, result.Checks, "Certificate", "certificates", adapter.OutcomeError, "selector is invalid")
}

func assertHasOutcome(t *testing.T, checks []adapter.CheckResult, kind, name string, outcome adapter.Outcome, summaryContains string) {
	t.Helper()
	for _, check := range checks {
		if check.TargetRef.Kind == kind && check.TargetRef.Name == name && check.Outcome == outcome {
			if summaryContains == "" || strings.Contains(check.Summary, summaryContains) {
				return
			}
		}
	}
	t.Fatalf("missing %s/%s outcome %s containing %q in %#v", kind, name, outcome, summaryContains, checks)
}

func assertNoOutcome(t *testing.T, checks []adapter.CheckResult, kind, name string, outcome adapter.Outcome) {
	t.Helper()
	for _, check := range checks {
		if check.TargetRef.Kind == kind && check.TargetRef.Name == name && check.Outcome == outcome {
			t.Fatalf("unexpected %s/%s outcome %s: %#v", kind, name, outcome, check)
		}
	}
}

// assertFamily asserts that every CheckResult matching (kind, name) is
// tagged with the expected adapter family. Multiple matches are allowed
// (e.g., Pod-level checks under a Deployment) and each must agree.
func assertFamily(t *testing.T, checks []adapter.CheckResult, kind, name string, want adapter.Family) {
	t.Helper()
	matched := 0
	for _, check := range checks {
		if check.TargetRef.Kind != kind || check.TargetRef.Name != name {
			continue
		}
		matched++
		if check.Family != want {
			t.Fatalf("family for %s/%s: got %q, want %q (outcome=%s summary=%q)",
				kind, name, check.Family, want, check.Outcome, check.Summary)
		}
	}
	if matched == 0 {
		t.Fatalf("no checks matched %s/%s in %#v", kind, name, checks)
	}
}

func assertNoKind(t *testing.T, checks []adapter.CheckResult, kind string) {
	t.Helper()
	for _, check := range checks {
		if check.TargetRef.Kind == kind {
			t.Fatalf("unexpected %s check: %#v", kind, check)
		}
	}
}

func assertHasDetail(t *testing.T, checks []adapter.CheckResult, kind, name, key, want string) {
	t.Helper()
	for _, check := range checks {
		if check.TargetRef.Kind == kind && check.TargetRef.Name == name {
			if got := check.Details[key]; got != want {
				t.Fatalf("detail %s for %s/%s: got %q, want %q", key, kind, name, got, want)
			}
			return
		}
	}
	t.Fatalf("missing %s/%s in %#v", kind, name, checks)
}

// TestCheckCRD_HonorsPerCRDVersions proves each CRD is matched against its own
// descending-preference version slice, not a single shared global (SKA-425). A
// CRD that serves only v2 passes when its slice includes v2 (even at lower
// priority) and fails when its slice is {"v1"} — so a future heterogeneous CRD
// keying a different version is handled by its own entry.
func TestCheckCRD_HonorsPerCRDVersions(t *testing.T) {
	const crdName = "widgets.acme.cert-manager.io"
	cl := newFakeClient(t, establishedCRDServing(crdName, "v2"))

	cases := []struct {
		name        string
		versions    []string
		wantOutcome adapter.Outcome
		wantVersion string
	}{
		{"served version is the preferred entry", []string{"v2"}, adapter.OutcomePass, "v2"},
		{"served version lower in preference still matches", []string{"v3", "v2"}, adapter.OutcomePass, "v2"},
		{"no supported version served fails", []string{"v1"}, adapter.OutcomeFail, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Adapter{}.checkCRD(context.Background(), cl, crdName, tc.versions)
			if got.Outcome != tc.wantOutcome {
				t.Fatalf("outcome = %s, want %s (summary %q, details %v)", got.Outcome, tc.wantOutcome, got.Summary, got.Details)
			}
			if tc.wantVersion != "" && got.Details["version"] != tc.wantVersion {
				t.Errorf("details[version] = %q, want %q", got.Details["version"], tc.wantVersion)
			}
		})
	}
}

func newFakeClient(t *testing.T, objects ...clientObject) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatalf("add client-go scheme: %v", err)
	}
	if err := admissionv1.AddToScheme(scheme); err != nil {
		t.Fatalf("add admissionregistration scheme: %v", err)
	}
	if err := appsv1.AddToScheme(scheme); err != nil {
		t.Fatalf("add apps scheme: %v", err)
	}
	if err := apixv1.AddToScheme(scheme); err != nil {
		t.Fatalf("add apiextensions scheme: %v", err)
	}
	clientObjects := make([]runtime.Object, 0, len(objects))
	for _, obj := range objects {
		clientObjects = append(clientObjects, obj)
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(clientObjects...).Build()
}

type clientObject interface {
	runtime.Object
	client.Object
}

func healthyObjects(includeWebhookService bool) []clientObject {
	objects := make([]clientObject, 0, len(defaultComponents)*2+len(crds)+1)
	for _, component := range defaultComponents {
		objects = append(objects, healthyDeployment(component), readyPod(component))
	}
	for _, cv := range crds {
		objects = append(objects, establishedCRD(cv.name))
	}
	if includeWebhookService {
		objects = append(objects, webhookService("cert-manager-webhook"))
		objects = append(objects, validatingWebhookConfiguration(), mutatingWebhookConfiguration())
	}
	return objects
}

func webhookService(name string) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: defaultNamespace},
		Spec:       corev1.ServiceSpec{ClusterIP: "10.0.0.10"},
	}
}

func healthyDeployment(name string) *appsv1.Deployment {
	replicas := int32(1)
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: defaultNamespace},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": name}},
		},
		Status: appsv1.DeploymentStatus{
			AvailableReplicas: 1,
			Conditions: []appsv1.DeploymentCondition{{
				Type:   appsv1.DeploymentAvailable,
				Status: corev1.ConditionTrue,
			}},
		},
	}
}

func readyPod(component string) *corev1.Pod {
	return readyPodNamed(component, component)
}

func readyPodNamed(name, component string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: defaultNamespace, Labels: map[string]string{"app.kubernetes.io/name": component}},
		Status: corev1.PodStatus{
			Conditions:        []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			ContainerStatuses: []corev1.ContainerStatus{{Name: component, RestartCount: 0}},
		},
	}
}

// terminatingPodNamed is a not-ready pod with a DeletionTimestamp — the old
// ReplicaSet's pod during a rolling update.
func terminatingPodNamed(name, component string) *corev1.Pod {
	p := readyPodNamed(name, component)
	p.Status.Conditions[0].Status = corev1.ConditionFalse
	now := metav1.Now()
	p.DeletionTimestamp = &now
	p.Finalizers = []string{"kubernetes.io/test"}
	return p
}

// evictedPodNamed is a terminal-phase pod still matching the deployment selector.
func evictedPodNamed(name, component string) *corev1.Pod {
	p := readyPodNamed(name, component)
	p.Status.Conditions[0].Status = corev1.ConditionFalse
	p.Status.Phase = corev1.PodFailed
	return p
}

// unavailableDeployment reports desired>available with no Available condition,
// so checkDeployment Fails while still returning the deployment for pod checks.
func unavailableDeployment(name string) *appsv1.Deployment {
	d := healthyDeployment(name)
	d.Status.AvailableReplicas = 0
	d.Status.Conditions = nil
	return d
}

func validatingWebhookConfiguration() *admissionv1.ValidatingWebhookConfiguration {
	return validatingWebhookConfigurationNamed("cert-manager-webhook", "cert-manager-webhook", defaultNamespace)
}

func validatingWebhookConfigurationNamed(configName, serviceName, serviceNamespace string) *admissionv1.ValidatingWebhookConfiguration {
	return &admissionv1.ValidatingWebhookConfiguration{
		ObjectMeta: metav1.ObjectMeta{Name: configName},
		Webhooks: []admissionv1.ValidatingWebhook{{
			Name:         "webhook.cert-manager.io",
			ClientConfig: webhookClientConfig(serviceName, serviceNamespace),
		}},
	}
}

func mutatingWebhookConfiguration() *admissionv1.MutatingWebhookConfiguration {
	return mutatingWebhookConfigurationNamed("cert-manager-webhook", "cert-manager-webhook", defaultNamespace)
}

func mutatingWebhookConfigurationNamed(configName, serviceName, serviceNamespace string) *admissionv1.MutatingWebhookConfiguration {
	return &admissionv1.MutatingWebhookConfiguration{
		ObjectMeta: metav1.ObjectMeta{Name: configName},
		Webhooks: []admissionv1.MutatingWebhook{{
			Name:         "webhook.cert-manager.io",
			ClientConfig: webhookClientConfig(serviceName, serviceNamespace),
		}},
	}
}

func webhookClientConfig(serviceName, serviceNamespace string) admissionv1.WebhookClientConfig {
	path := "/mutate"
	return admissionv1.WebhookClientConfig{
		CABundle: []byte("ca"),
		Service: &admissionv1.ServiceReference{
			Namespace: serviceNamespace,
			Name:      serviceName,
			Path:      &path,
		},
	}
}

func establishedCRD(name string) *apixv1.CustomResourceDefinition {
	return establishedCRDServing(name, "v1")
}

// establishedCRDServing builds an Established CRD that serves exactly the given
// API version, so tests can exercise per-CRD version matching (SKA-425). Group
// and Plural are derived from the CRD name (`<plural>.<group>`) so fixtures for
// both cert-manager.io and acme.cert-manager.io CRDs stay internally consistent.
func establishedCRDServing(name, version string) *apixv1.CustomResourceDefinition {
	plural, group, _ := strings.Cut(name, ".")
	return &apixv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: apixv1.CustomResourceDefinitionSpec{
			Group: group,
			Names: apixv1.CustomResourceDefinitionNames{Plural: plural, Kind: "Test"},
			Versions: []apixv1.CustomResourceDefinitionVersion{{
				Name:    version,
				Served:  true,
				Storage: true,
				Schema:  &apixv1.CustomResourceValidation{OpenAPIV3Schema: &apixv1.JSONSchemaProps{Type: "object"}},
			}},
			Scope: apixv1.NamespaceScoped,
		},
		Status: apixv1.CustomResourceDefinitionStatus{Conditions: []apixv1.CustomResourceDefinitionCondition{{
			Type:   apixv1.Established,
			Status: apixv1.ConditionTrue,
		}}},
	}
}

func readyIssuer(kind, namespace, name string) *unstructured.Unstructured {
	return certManagerResource(kind, namespace, name, map[string]any{
		"status": map[string]any{
			"conditions": []any{map[string]any{"type": "Ready", "status": "True", "reason": "Ready", "message": "issuer is ready"}},
		},
	})
}

func notReadyIssuer(kind, namespace, name string) *unstructured.Unstructured {
	return certManagerResource(kind, namespace, name, map[string]any{
		"status": map[string]any{
			"conditions": []any{map[string]any{"type": "Ready", "status": "False", "reason": "Failed", "message": "issuer failed"}},
		},
	})
}

func readyCertificate(name string, notAfter, renewalTime time.Time) *unstructured.Unstructured {
	return certManagerResource("Certificate", defaultNamespace, name, map[string]any{
		"spec": map[string]any{
			"secretName": name + "-tls",
			"issuerRef":  map[string]any{"name": "local-issuer", "kind": "Issuer", "group": "cert-manager.io"},
		},
		"status": map[string]any{
			"conditions":  []any{map[string]any{"type": "Ready", "status": "True", "reason": "Ready", "message": "certificate is ready"}},
			"notAfter":    notAfter.Format(time.RFC3339),
			"renewalTime": renewalTime.Format(time.RFC3339),
		},
	})
}

func notReadyCertificate(name string) *unstructured.Unstructured {
	return certManagerResource("Certificate", defaultNamespace, name, map[string]any{
		"spec": map[string]any{
			"secretName": name + "-tls",
			"issuerRef":  map[string]any{"name": "local-issuer", "kind": "Issuer", "group": "cert-manager.io"},
		},
		"status": map[string]any{
			"conditions": []any{map[string]any{"type": "Ready", "status": "False", "reason": "DoesNotExist", "message": "secret missing"}},
		},
	})
}

func certManagerResource(kind, namespace, name string, fields map[string]any) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "cert-manager.io/v1",
		"kind":       kind,
		"metadata": map[string]any{
			"name": name,
		},
	}}
	if namespace != "" {
		obj.SetNamespace(namespace)
	}
	for key, value := range fields {
		obj.Object[key] = value
	}
	return obj
}

func TestRun_DryRunFailureOutcome(t *testing.T) {
	// Messages are the ones k8s.io/apiserver builds in
	// pkg/admission/plugin/webhook (NewInternalError over ErrCallingWebhook, and
	// ToStatusErr for a rejection).
	gr := schema.GroupResource{Group: "cert-manager.io", Resource: "issuers"}
	const freeText = "text chosen by whoever wrote the webhook"
	rejectionCode := func(webhook string, code int32, reason metav1.StatusReason) error {
		return &apierrors.StatusError{ErrStatus: metav1.Status{
			Status: metav1.StatusFailure, Code: code, Reason: reason,
			Message: fmt.Sprintf("admission webhook %q denied the request: %s", webhook, freeText),
		}}
	}
	rejection := func(webhook string) error { return rejectionCode(webhook, 403, metav1.StatusReasonForbidden) }
	callFailure := func(webhook string) error {
		return apierrors.NewInternalError(fmt.Errorf("failed calling webhook %q: failed to call webhook: Post \"https://x\": connection refused", webhook))
	}
	tests := []struct {
		name    string
		err     error
		outcome adapter.Outcome
		absent  bool
	}{
		{"cert-manager webhook unreachable", callFailure("webhook.cert-manager.io"), adapter.OutcomeFail, false},
		{"cert-manager webhook rejects", rejection("webhook.cert-manager.io"), adapter.OutcomeFail, false},
		{"cert-manager API missing", &apimeta.NoKindMatchError{GroupKind: schema.GroupKind{Group: "cert-manager.io", Kind: "Issuer"}}, adapter.OutcomeFail, true},
		{"install namespace missing", apierrors.NewNotFound(schema.GroupResource{Resource: "namespaces"}, "cert-manager"), adapter.OutcomeFail, true},

		{"cert-manager webhook rejects with 404", rejectionCode("webhook.cert-manager.io", 404, metav1.StatusReasonNotFound), adapter.OutcomeFail, false},

		{"other webhook rejects with 404", rejectionCode("validate.kyverno.svc-fail", 404, metav1.StatusReasonNotFound), adapter.OutcomeError, false},
		{"RBAC refusal", apierrors.NewForbidden(gr, "probe", errors.New("cannot create")), adapter.OutcomeError, false},
		{"other webhook unreachable", callFailure("validate.kyverno.svc-fail"), adapter.OutcomeError, false},
		{"other webhook rejects", rejection("validate.kyverno.svc-fail"), adapter.OutcomeError, false},
		{"other webhook quotes cert-manager's", apierrors.NewBadRequest(`admission webhook "x" denied the request: failed calling webhook "webhook.cert-manager.io"`), adapter.OutcomeError, false},
		{"admission policy rejects", apierrors.NewForbidden(gr, "probe", errors.New("ValidatingAdmissionPolicy 'p' with binding 'b' denied request: "+freeText)), adapter.OutcomeError, false},
		{"webhook without dry-run support", apierrors.NewBadRequest(`admission webhook "webhook.cert-manager.io" does not support dry run`), adapter.OutcomeError, false},
		{"schema rejection", apierrors.NewInvalid(schema.GroupKind{Kind: "Issuer"}, "probe", nil), adapter.OutcomeError, false},
		{"throttled", apierrors.NewTooManyRequests("slow down", 1), adapter.OutcomeError, false},
		{"API server timeout", apierrors.NewTimeoutError("request did not complete", 0), adapter.OutcomeError, false},
		{"check timeout", context.DeadlineExceeded, adapter.OutcomeError, false},
	}
	for _, tc := range tests {
		for _, kind := range []string{"Issuer", "Certificate"} {
			t.Run(tc.name+"/"+kind, func(t *testing.T) {
				c := interceptor.NewClient(newFakeClient(t, healthyObjects(true)...).(client.WithWatch), interceptor.Funcs{
					Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
						if obj.GetObjectKind().GroupVersionKind().Kind == kind {
							return tc.err
						}
						return c.Create(ctx, obj, opts...)
					},
				})
				result, err := New().Run(context.Background(), adapter.Request{
					Client: c,
					Logger: logr.Discard(),
					Policy: map[adapter.Family]adapter.FamilyPolicy{
						FamilySystemHealth: {Enabled: true, Thresholds: map[string]string{thresholdWebhookProbe: "true"}},
					},
				})
				if err != nil {
					t.Fatalf("Run: %v", err)
				}
				assertHasOutcome(t, result.Checks, "Certificate", "fathom-webhook-probe", tc.outcome, strings.ToLower(kind)+" dry-run admission")
				assertHasDetail(t, result.Checks, "Certificate", "fathom-webhook-probe", "resource", kind)
				for _, check := range result.Checks {
					if check.TargetRef.Name != "fathom-webhook-probe" {
						continue
					}
					if adapter.IsAbsent(check.Details) != tc.absent {
						t.Errorf("absent marker = %t, want %t", !tc.absent, tc.absent)
					}
					if strings.Contains(check.Summary, freeText) {
						t.Errorf("summary copies the webhook's own text: %s", check.Summary)
					}
					// fathomctl identifies a result by its target, so the target must
					// not move with the outcome.
					want := adapter.TargetRef{APIVersion: "cert-manager.io/v1", Kind: "Certificate", Namespace: "cert-manager", Name: "fathom-webhook-probe"}
					if check.TargetRef != want || check.Family != FamilySystemHealth {
						t.Errorf("identity = %s %+v, want %s %+v", check.Family, check.TargetRef, FamilySystemHealth, want)
					}
				}
			})
		}
	}
}

// A Fail counts toward failRatio where an Error decided the family by itself, so
// one broken webhook among many healthy checks can stay under the ratio.
func TestRun_BrokenWebhookUnderFailRatio(t *testing.T) {
	unreachable := apierrors.NewInternalError(errors.New(`failed calling webhook "webhook.cert-manager.io": connection refused`))
	c := interceptor.NewClient(newFakeClient(t, healthyObjects(true)...).(client.WithWatch), interceptor.Funcs{
		Create: func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error {
			return unreachable
		},
	})
	result, err := New().Run(context.Background(), adapter.Request{
		Client: c,
		Logger: logr.Discard(),
		Policy: map[adapter.Family]adapter.FamilyPolicy{
			FamilySystemHealth: {Enabled: true, Thresholds: map[string]string{thresholdWebhookProbe: "true"}},
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, tc := range []struct {
		thresholds map[string]string
		want       adapter.Outcome
	}{
		{nil, adapter.OutcomeFail},
		{map[string]string{"failRatio": "1"}, adapter.OutcomeFail},
		{map[string]string{"failRatio": "50"}, adapter.OutcomePass},
		{map[string]string{"failRatio": "50", "warnRatio": "1"}, adapter.OutcomeWarn},
	} {
		ratios, err := adapter.ParseRatioThresholds(tc.thresholds)
		if err != nil {
			t.Fatal(err)
		}
		if got := adapter.FamilyRatioVerdict(result.Checks, FamilySystemHealth, ratios).Verdict; got != tc.want {
			t.Errorf("thresholds %v: verdict %s, want %s", tc.thresholds, got, tc.want)
		}
	}
}

func TestRun_ListFailureOutcome(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		outcome adapter.Outcome
	}{
		{"API not installed", &apimeta.NoKindMatchError{GroupKind: schema.GroupKind{Group: "cert-manager.io", Kind: "Issuer"}}, adapter.OutcomeFail},
		{"API removed but still cached by the REST mapper", apierrors.NewGenericServerResponse(404, "get", schema.GroupResource{Group: "cert-manager.io"}, "", "404 page not found", 0, true), adapter.OutcomeFail},
		{"RBAC refusal", apierrors.NewForbidden(schema.GroupResource{Group: "cert-manager.io"}, "", nil), adapter.OutcomeError},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := interceptor.NewClient(newFakeClient(t).(client.WithWatch), interceptor.Funcs{
				List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error { return tc.err },
			})
			result, err := New().Run(context.Background(), adapter.Request{
				Client: c,
				Logger: logr.Discard(),
				Policy: map[adapter.Family]adapter.FamilyPolicy{FamilyIssuerHealth: {Enabled: true}, FamilyCertHealth: {Enabled: true}},
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			for kind, name := range map[string]string{"Issuer": "issuers", "ClusterIssuer": "clusterissuers", "Certificate": "certificates"} {
				assertHasOutcome(t, result.Checks, kind, name, tc.outcome, "")
			}
		})
	}
}
