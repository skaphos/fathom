/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package declarative

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	apixv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/skaphos/fathom/pkg/adapter"
)

const (
	promOpWebhookName       = "kube-prometheus-stack-admission"
	promOpWebhookDeployment = "prometheus-operator-admission-webhook"
)

// promOpCRDVersions maps the plural of each CRD to its served version.
var promOpCRDVersions = map[string]string{
	"prometheuses":        "v1",
	"alertmanagers":       "v1",
	"thanosrulers":        "v1",
	"prometheusagents":    "v1alpha1",
	"scrapeconfigs":       "v1alpha1",
	"servicemonitors":     "v1",
	"podmonitors":         "v1",
	"probes":              "v1",
	"prometheusrules":     "v1",
	"alertmanagerconfigs": "v1alpha1",
}

const promOpCRDSuffix = ".monitoring.coreos.com"

var promOpKinds = []struct {
	apiVersion, kind, plural string
}{
	{"monitoring.coreos.com/v1", "Prometheus", "prometheuses"},
	{"monitoring.coreos.com/v1", "Alertmanager", "alertmanagers"},
	{"monitoring.coreos.com/v1alpha1", "PrometheusAgent", "prometheusagents"},
	{"monitoring.coreos.com/v1", "ThanosRuler", "thanosrulers"},
}

// promOpHealthyObjects is a default install with no instances and no webhook.
func promOpHealthyObjects() []clientObject {
	objs := []clientObject{
		deploymentInNamespace("prometheus-operator", "monitoring"),
		podInNamespace("prometheus-operator-abc", "prometheus-operator", "monitoring"),
	}
	for plural, version := range promOpCRDVersions {
		objs = append(objs, establishedCRD(plural+promOpCRDSuffix, version, true, true))
	}
	return objs
}

func runPromOp(t *testing.T, c client.Client, policy map[adapter.Family]adapter.FamilyPolicy) adapter.Result {
	t.Helper()
	result, err := NewPrometheusOperatorEngine().Run(context.Background(), adapter.Request{
		Client: c,
		Logger: logr.Discard(),
		Target: adapter.TargetRef{Kind: "AddonCheck", Namespace: "default", Name: "prometheus-operator"},
		Policy: policy,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return result
}

func TestPrometheusOperator_HealthyInstances(t *testing.T) {
	objs := append(promOpHealthyObjects(),
		deploymentInNamespace(promOpWebhookDeployment, "monitoring"),
		podInNamespace(promOpWebhookDeployment+"-abc", promOpWebhookDeployment, "monitoring"),
		validatingConfig(promOpWebhookName, wiredEntry("prometheusrulevalidate.monitoring.coreos.com", "monitoring", "op", []byte("ca"))),
		mutatingConfig(promOpWebhookName, wiredEntry("prometheusrulemutate.monitoring.coreos.com", "monitoring", "op", []byte("ca"))),
	)
	for _, k := range promOpKinds {
		// Instances live in any namespace, not only the operator's.
		objs = append(objs, conditionCR(k.apiVersion, k.kind, "team-a", "main",
			map[string]string{"Reconciled": "True", "Available": "True"}))
	}
	result := runPromOp(t, newFakeClient(t, objs...), nil)

	assertHasOutcome(t, result.Checks, "Deployment", "prometheus-operator", adapter.OutcomePass, "available")
	assertFamily(t, result.Checks, "Deployment", "prometheus-operator", "system_health")
	for _, kind := range []string{KindValidatingWebhookConfiguration, KindMutatingWebhookConfiguration} {
		assertHasOutcome(t, result.Checks, kind, promOpWebhookName, adapter.OutcomePass, "wired")
	}
	for _, k := range promOpKinds {
		assertHasOutcome(t, result.Checks, k.kind, "main", adapter.OutcomePass, "Reconciled is True")
		assertHasOutcome(t, result.Checks, k.kind, "main", adapter.OutcomePass, "Available is True")
		assertFamily(t, result.Checks, k.kind, "main", "instance_health")
	}
	for _, c := range result.Checks {
		if c.Outcome != adapter.OutcomePass {
			t.Errorf("healthy install: %s/%s = %s (%s), want Pass", c.TargetRef.Kind, c.TargetRef.Name, c.Outcome, c.Summary)
		}
	}
}

// TestPrometheusOperator_ConditionMapping pins every upstream status value of
// both conditions, including the non-standard Available=Degraded, for each kind.
func TestPrometheusOperator_ConditionMapping(t *testing.T) {
	cases := []struct {
		name        string
		conditions  map[string]string
		want        adapter.Outcome
		wantSummary string
	}{
		{"reconcile failed", map[string]string{"Reconciled": "False", "Available": "True"}, adapter.OutcomeFail, `Reconciled is "False"`},
		{"reconcile unknown", map[string]string{"Reconciled": "Unknown", "Available": "True"}, adapter.OutcomeWarn, `Reconciled is "Unknown"`},
		{"unavailable", map[string]string{"Reconciled": "True", "Available": "False"}, adapter.OutcomeFail, `Available is "False"`},
		{"degraded", map[string]string{"Reconciled": "True", "Available": "Degraded"}, adapter.OutcomeWarn, `Available is "Degraded"`},
		{"available unknown", map[string]string{"Reconciled": "True", "Available": "Unknown"}, adapter.OutcomeWarn, `Available is "Unknown"`},
		{"reconciled missing", map[string]string{"Available": "True"}, adapter.OutcomeWarn, "Reconciled is absent"},
		{"available missing", map[string]string{"Reconciled": "True"}, adapter.OutcomeWarn, "Available is absent"},
	}
	for _, k := range promOpKinds {
		for _, tc := range cases {
			t.Run(k.kind+"/"+tc.name, func(t *testing.T) {
				result := runPromOp(t, newFakeClient(t, append(promOpHealthyObjects(),
					conditionCR(k.apiVersion, k.kind, "monitoring", "main", tc.conditions))...), nil)
				assertHasOutcome(t, result.Checks, k.kind, "main", tc.want, tc.wantSummary)
			})
		}
	}
}

// TestPrometheusOperator_ListsEachKindOnce pins that scoring two conditions
// does not read the cluster's instances twice.
func TestPrometheusOperator_ListsEachKindOnce(t *testing.T) {
	lists := map[string]int{}
	c := interceptor.NewClient(newFakeClient(t, promOpHealthyObjects()...).(client.WithWatch), interceptor.Funcs{
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if u, ok := list.(*unstructured.UnstructuredList); ok {
				lists[u.GetKind()]++
			}
			return c.List(ctx, list, opts...)
		},
	})
	runPromOp(t, c, nil)
	for _, k := range promOpKinds {
		if got := lists[k.kind+"List"]; got != 1 {
			t.Errorf("%s listed %d times, want 1", k.kind, got)
		}
	}
}

// TestPrometheusOperator_PausedScoredOnConditions pins the documented limit: a
// pause is not surfaced, and the conditions are still scored.
func TestPrometheusOperator_PausedScoredOnConditions(t *testing.T) {
	paused := conditionCR("monitoring.coreos.com/v1", "Prometheus", "monitoring", "main",
		map[string]string{"Reconciled": "True", "Available": "False"})
	paused.Object["spec"] = map[string]any{"paused": true}
	paused.Object["status"].(map[string]any)["paused"] = true

	result := runPromOp(t, newFakeClient(t, append(promOpHealthyObjects(), paused)...), nil)
	assertHasOutcome(t, result.Checks, "Prometheus", "main", adapter.OutcomePass, "Reconciled is True")
	assertHasOutcome(t, result.Checks, "Prometheus", "main", adapter.OutcomeFail, `Available is "False"`)
}

func TestPrometheusOperator_UnusedKindsAndWebhookSkipped(t *testing.T) {
	result := runPromOp(t, newFakeClient(t, promOpHealthyObjects()...), nil)
	for _, k := range promOpKinds {
		assertHasOutcome(t, result.Checks, k.kind, k.plural, adapter.OutcomeSkipped, "objects matched")
	}
	for _, kind := range []string{KindValidatingWebhookConfiguration, KindMutatingWebhookConfiguration} {
		assertHasOutcome(t, result.Checks, kind, promOpWebhookName, adapter.OutcomeSkipped, "not found")
		assertHasDetail(t, result.Checks, kind, promOpWebhookName, adapter.DetailAbsent, "true")
	}
	assertHasOutcome(t, result.Checks, "Deployment", promOpWebhookDeployment, adapter.OutcomeSkipped, "not found")
	for _, c := range result.Checks {
		if c.Outcome != adapter.OutcomePass && c.Outcome != adapter.OutcomeSkipped {
			t.Errorf("idle install: %s/%s = %s (%s)", c.TargetRef.Kind, c.TargetRef.Name, c.Outcome, c.Summary)
		}
	}
}

// promOpObjectsWithCRDs is promOpHealthyObjects with only these CRDs installed.
func promOpObjectsWithCRDs(plurals ...string) []clientObject {
	return slices.DeleteFunc(promOpHealthyObjects(), func(o clientObject) bool {
		crd, ok := o.(*apixv1.CustomResourceDefinition)
		return ok && !slices.Contains(plurals, strings.TrimSuffix(crd.Name, promOpCRDSuffix))
	})
}

// TestPrometheusOperator_ControllerCRDs pins what each operator controller
// needs, as read from prometheus-operator v0.96.0: an install with one workload
// kind and exactly those CRDs is not red, and losing any one of them is a Fail.
func TestPrometheusOperator_ControllerCRDs(t *testing.T) {
	for workload, needs := range map[string][]string{
		"prometheuses":     {"servicemonitors", "podmonitors", "probes", "prometheusrules"},
		"prometheusagents": {"servicemonitors", "podmonitors", "probes"},
		"alertmanagers":    {"alertmanagerconfigs"},
		"thanosrulers":     {"prometheusrules"},
	} {
		t.Run(workload+" only", func(t *testing.T) {
			installed := append([]string{workload}, needs...)
			result := runPromOp(t, newFakeClient(t, promOpObjectsWithCRDs(installed...)...), nil)
			for plural := range promOpCRDVersions {
				want := adapter.OutcomeSkipped
				if slices.Contains(installed, plural) {
					want = adapter.OutcomePass
				}
				assertHasOutcome(t, result.Checks, "CustomResourceDefinition", plural+promOpCRDSuffix, want, "CRD")
			}
			for _, c := range result.Checks {
				if c.Outcome != adapter.OutcomePass && c.Outcome != adapter.OutcomeSkipped {
					t.Errorf("%s/%s = %s (%s)", c.TargetRef.Kind, c.TargetRef.Name, c.Outcome, c.Summary)
				}
			}
		})
		for _, lost := range needs {
			t.Run(workload+" without "+lost, func(t *testing.T) {
				installed := slices.DeleteFunc(append([]string{workload}, needs...), func(p string) bool { return p == lost })
				result := runPromOp(t, newFakeClient(t, promOpObjectsWithCRDs(installed...)...), nil)
				name := lost + promOpCRDSuffix
				assertHasOutcome(t, result.Checks, "CustomResourceDefinition", name, adapter.OutcomeFail, workload+promOpCRDSuffix+" is installed and needs it")
				assertHasDetail(t, result.Checks, "CustomResourceDefinition", name, adapter.DetailAbsent, "true")
				assertHasDetail(t, result.Checks, "CustomResourceDefinition", name, "requiredBy", workload+promOpCRDSuffix)

				// The controllers watch one fixed version, so a CRD that does
				// not serve it is as bad as a missing one.
				objs := append(promOpObjectsWithCRDs(installed...), establishedCRD(name, "v9", true, true))
				result = runPromOp(t, newFakeClient(t, objs...), nil)
				assertHasOutcome(t, result.Checks, "CustomResourceDefinition", name, adapter.OutcomeFail, "serves no recognized version, but "+workload+promOpCRDSuffix)
			})
		}
	}
}

// TestPrometheusOperator_StaleConditionWarns covers a spec edit the operator
// has not evaluated yet: the old Reconciled=True must not pass.
func TestPrometheusOperator_StaleConditionWarns(t *testing.T) {
	for _, k := range promOpKinds {
		obj := conditionCR(k.apiVersion, k.kind, "monitoring", "main", nil)
		obj.SetGeneration(3)
		obj.Object["status"] = map[string]any{"conditions": []any{
			map[string]any{"type": "Reconciled", "status": "True", "observedGeneration": int64(2)},
			map[string]any{"type": "Available", "status": "True", "observedGeneration": int64(3)},
		}}
		result := runPromOp(t, newFakeClient(t, append(promOpHealthyObjects(), obj)...), nil)
		assertHasOutcome(t, result.Checks, k.kind, "main", adapter.OutcomeWarn, "Reconciled was reported for generation 2, but the object is at 3")
		assertHasOutcome(t, result.Checks, k.kind, "main", adapter.OutcomePass, "Available is True")
	}
}

func TestPrometheusOperator_UnavailableWebhookDeploymentFails(t *testing.T) {
	webhook := deploymentInNamespace("kps-operator-webhook", "monitoring")
	webhook.Status.AvailableReplicas = 0
	webhook.Status.Conditions = nil
	result := runPromOp(t, newFakeClient(t, append(promOpHealthyObjects(), webhook)...), map[adapter.Family]adapter.FamilyPolicy{
		"system_health": {Enabled: true, Thresholds: map[string]string{"webhookDeploymentName": "kps-operator-webhook"}},
	})
	assertHasOutcome(t, result.Checks, "Deployment", "kps-operator-webhook", adapter.OutcomeFail, "not fully available")
	assertHasOutcome(t, result.Checks, "Deployment", "prometheus-operator", adapter.OutcomePass, "available")
}

func TestPrometheusOperator_EmptyWebhookCABundleFails(t *testing.T) {
	result := runPromOp(t, newFakeClient(t, append(promOpHealthyObjects(),
		validatingConfig(promOpWebhookName, wiredEntry("prometheusrulevalidate.monitoring.coreos.com", "monitoring", "op", nil)))...), nil)
	assertHasOutcome(t, result.Checks, KindValidatingWebhookConfiguration, promOpWebhookName, adapter.OutcomeFail, "unpopulated caBundle")
}

// TestPrometheusOperator_AbsentCluster covers a cluster with neither the
// operator nor its APIs: the missing operator Fails and the rest is Skipped.
func TestPrometheusOperator_AbsentCluster(t *testing.T) {
	result := runPromOp(t, noMatchListClient{Client: newFakeClient(t)}, map[adapter.Family]adapter.FamilyPolicy{
		"instance_health": {Enabled: true},
	})
	for _, k := range promOpKinds {
		assertHasOutcome(t, result.Checks, k.kind, k.plural, adapter.OutcomeSkipped, "API is not installed")
		assertHasDetail(t, result.Checks, k.kind, k.plural, adapter.DetailAbsent, "true")
	}

	result = runPromOp(t, newFakeClient(t), nil)
	assertHasOutcome(t, result.Checks, "Deployment", "prometheus-operator", adapter.OutcomeFail, "not found")
	for plural := range promOpCRDVersions {
		assertHasOutcome(t, result.Checks, "CustomResourceDefinition", plural+promOpCRDSuffix, adapter.OutcomeSkipped, "not found")
	}
}

// TestPrometheusOperator_KubePrometheusStackOverrides covers a Helm install
// whose object names derive from the release. The chart version label must not
// be reported as the operator version.
func TestPrometheusOperator_KubePrometheusStackOverrides(t *testing.T) {
	const ns, name, webhook = "observability", "prometheus-kube-prometheus-operator", "prometheus-kube-prometheus-admission"
	deployment := deploymentInNamespace(name, ns)
	deployment.Labels = map[string]string{versionLabel: "97.3.1"}
	instance := func(namespace, reconciled string) clientObject {
		return conditionCR("monitoring.coreos.com/v1", "Prometheus", namespace, "in-"+namespace,
			map[string]string{"Reconciled": reconciled, "Available": "True"})
	}
	result := runPromOp(t, newFakeClient(t,
		deployment, podInNamespace(name+"-abc", name, ns),
		validatingConfig(webhook, wiredEntry("v", ns, name, []byte("ca"))),
		mutatingConfig(webhook, wiredEntry("m", ns, name, []byte("ca"))),
		instance(ns, "True"), instance("other", "False"),
	), map[adapter.Family]adapter.FamilyPolicy{
		"system_health": {Enabled: true, Namespaces: []string{ns}, Thresholds: map[string]string{
			"deploymentName":           name,
			"webhookConfigurationName": webhook,
		}},
		"crd_health":      {Enabled: false},
		"instance_health": {Enabled: true, Namespaces: []string{ns}},
	})

	assertHasOutcome(t, result.Checks, "Deployment", name, adapter.OutcomePass, "available")
	assertHasOutcome(t, result.Checks, KindValidatingWebhookConfiguration, webhook, adapter.OutcomePass, "wired")
	assertHasOutcome(t, result.Checks, KindMutatingWebhookConfiguration, webhook, adapter.OutcomePass, "wired")
	assertHasOutcome(t, result.Checks, "Prometheus", "in-"+ns, adapter.OutcomePass, "Reconciled is True")
	for _, c := range result.Checks {
		if c.TargetRef.Name == "in-other" {
			t.Errorf("instance_health.namespaces did not narrow the scan: %+v", c)
		}
	}
	if result.DetectedVersion != "" {
		t.Errorf("DetectedVersion = %q, want empty (the label carries the chart version)", result.DetectedVersion)
	}
}

// TestPrometheusOperator_RBACIsReadOnlyWithoutSecrets pins the boundary the
// docs promise: the managed kinds reference Secrets the adapter cannot read.
func TestPrometheusOperator_RBACIsReadOnlyWithoutSecrets(t *testing.T) {
	for _, r := range NewPrometheusOperatorEngine().RBACRules() {
		for _, v := range r.Verbs {
			if v != "get" && v != "list" {
				t.Errorf("rule %v grants verb %q, want only get or list", r.Resources, v)
			}
		}
		if slices.ContainsFunc(r.Resources, func(res string) bool {
			return res == "*" || strings.HasPrefix(res, "secrets")
		}) {
			t.Errorf("rule grants access to Secrets: %v", r.Resources)
		}
	}
}
