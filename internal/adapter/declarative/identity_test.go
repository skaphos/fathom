/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package declarative

import (
	"context"
	"maps"
	"slices"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/skaphos/fathom/pkg/adapter"
)

// unavailableClient fails every read with an error that is not an absence.
type unavailableClient struct{ client.Client }

func (unavailableClient) Get(context.Context, client.ObjectKey, client.Object, ...client.GetOption) error {
	return apierrors.NewServiceUnavailable("down")
}

func (unavailableClient) List(context.Context, client.ObjectList, ...client.ListOption) error {
	return apierrors.NewServiceUnavailable("down")
}

// fathomctl tells results on one target apart by a detail naming what was
// checked (healthreport.IdentityDetails). If some outcomes left it
// out, one changed result would be counted as two. So each evaluator that sets
// such a detail is walked through its outcomes here, and every result must carry
// it with the same value.
func TestEvaluators_EveryOutcomeIsIdentified(t *testing.T) {
	badSelector := adapter.FamilyPolicy{LabelSelector: &metav1.LabelSelector{
		MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "k", Operator: "Nonsense"}},
	}}

	named := widgetCheck()
	named.Names = []string{"w"}
	namedOptional := named
	namedOptional.Absence = Optional
	namedBadVersion := named
	namedBadVersion.APIVersion = "a/b/c"
	unknownPasses := widgetCheck()
	unknownPasses.StatusOutcomes = map[string]adapter.Outcome{"Unknown": adapter.OutcomePass}
	listBadVersion := widgetCheck()
	listBadVersion.APIVersion = "a/b/c"
	graded := widgetCheck()
	graded.StatusOutcomes = map[string]adapter.Outcome{"Unknown": adapter.OutcomeWarn}
	graded.WarnOnStaleGeneration = true
	stale := widget("default", "w", "", "")
	stale.SetGeneration(2)
	stale.Object["status"] = map[string]any{"conditions": []any{
		map[string]any{"type": "Ready", "status": "True", "observedGeneration": int64(1)},
	}}

	fieldBadVersion := gaugeCheck()
	fieldBadVersion.APIVersion = "a/b/c"

	lock := lockCheck()
	lockOptional := lock
	lockOptional.Absence = Optional
	lockBadVersion := lock
	lockBadVersion.APIVersion = "a/b/c"
	held := func(value string) clientObject {
		return daemonSetWithAnnotations("kured", "kube-system", map[string]string{lock.AnnotationKey: value})
	}
	waiting := AnnotationStalenessCheck{APIVersion: "v1", Kind: "Node", ListKind: "NodeList", ListName: "nodes", ClusterScoped: true,
		AnnotationKey: lock.AnnotationKey, DefaultMaxAge: time.Hour}

	policy := ConfigMapCheck{DefaultNamespace: "kube-system", DefaultName: "cm", Key: "policy.yaml", RecognizedAPIVersions: []string{"v1"}}
	policyOptional := policy
	policyOptional.Absence = Optional
	document := func(key, value string) clientObject {
		return configMap("cm", "kube-system", map[string]string{key: value})
	}

	type scenario struct {
		name   string
		check  Evaluator
		policy adapter.FamilyPolicy
		objs   []clientObject
		// wrap replaces the client that serves objs.
		wrap func(client.Client) client.Client
		want adapter.Outcome
	}
	unavailable := func(c client.Client) client.Client { return unavailableClient{c} }
	notServed := func(c client.Client) client.Client { return noMatchListClient{c} }
	removed := func(c client.Client) client.Client { return removedAPIClient{c} }

	for _, evaluator := range []struct {
		name, detail, value string
		scenarios           []scenario
	}{
		{"ConditionCheck named", "conditionType", "Ready", []scenario{
			{name: "pass", check: named, objs: []clientObject{widget("default", "w", "Ready", "True")}, want: adapter.OutcomePass},
			{name: "mismatch", check: named, objs: []clientObject{widget("default", "w", "Ready", "False")}, want: adapter.OutcomeFail},
			{name: "condition absent", check: named, objs: []clientObject{widget("default", "w", "", "")}, want: adapter.OutcomeFail},
			{name: "not found", check: named, want: adapter.OutcomeFail},
			{name: "not found, optional", check: namedOptional, want: adapter.OutcomeSkipped},
			{name: "read error", check: named, wrap: unavailable, want: adapter.OutcomeError},
			{name: "invalid apiVersion", check: namedBadVersion, want: adapter.OutcomeError},
		}},
		{"ConditionCheck list", "conditionType", "Ready", []scenario{
			{name: "pass", check: widgetCheck(), objs: []clientObject{widget("default", "w", "Ready", "True")}, want: adapter.OutcomePass},
			{name: "mismatch", check: widgetCheck(), objs: []clientObject{widget("default", "w", "Ready", "False")}, want: adapter.OutcomeFail},
			{name: "status with its own outcome", check: graded, objs: []clientObject{widget("default", "w", "Ready", "Unknown")}, want: adapter.OutcomeWarn},
			{name: "stale generation", check: graded, objs: []clientObject{stale}, want: adapter.OutcomeWarn},
			{name: "no objects", check: widgetCheck(), want: adapter.OutcomeSkipped},
			{name: "status outcome", check: unknownPasses, objs: []clientObject{widget("default", "w", "Ready", "Unknown")}, want: adapter.OutcomePass},
			{name: "API not served", check: widgetCheck(), wrap: notServed, want: adapter.OutcomeFail},
			{name: "API removed", check: widgetCheck(), wrap: removed, want: adapter.OutcomeFail},
			{name: "list error", check: widgetCheck(), wrap: unavailable, want: adapter.OutcomeError},
			{name: "invalid selector", check: widgetCheck(), policy: badSelector, want: adapter.OutcomeError},
			{name: "invalid apiVersion", check: listBadVersion, want: adapter.OutcomeError},
		}},
		{"FieldCheck", "field", "status.state.phase", []scenario{
			{name: "pass", check: gaugeCheck(), objs: []clientObject{gauge("default", "g", "Steady")}, want: adapter.OutcomePass},
			{name: "fail", check: gaugeCheck(), objs: []clientObject{gauge("default", "g", "Broken")}, want: adapter.OutcomeFail},
			{name: "unset", check: gaugeCheck(), objs: []clientObject{gauge("default", "g", "")}, want: adapter.OutcomeWarn},
			{name: "no objects", check: gaugeCheck(), want: adapter.OutcomeSkipped},
			{name: "API not served", check: gaugeCheck(), wrap: notServed, want: adapter.OutcomeFail},
			{name: "API removed", check: gaugeCheck(), wrap: removed, want: adapter.OutcomeFail},
			{name: "list error", check: gaugeCheck(), wrap: unavailable, want: adapter.OutcomeError},
			{name: "invalid selector", check: gaugeCheck(), policy: badSelector, want: adapter.OutcomeError},
			{name: "invalid apiVersion", check: fieldBadVersion, want: adapter.OutcomeError},
		}},
		{"AnnotationStalenessCheck named", "annotation", lock.AnnotationKey, []scenario{
			{name: "not held", check: lock, objs: []clientObject{daemonSetWithAnnotations("kured", "kube-system", nil)}, want: adapter.OutcomePass},
			{name: "fresh", check: lock, objs: []clientObject{held(lockJSON(time.Now()))}, want: adapter.OutcomePass},
			{name: "stale", check: lock, objs: []clientObject{held(lockJSON(time.Now().Add(-2 * time.Hour)))}, want: adapter.OutcomeWarn},
			{name: "future", check: lock, objs: []clientObject{held(lockJSON(time.Now().Add(2 * time.Hour)))}, want: adapter.OutcomeWarn},
			{name: "unreadable", check: lock, objs: []clientObject{held("junk")}, want: adapter.OutcomeWarn},
			{name: "not found", check: lock, want: adapter.OutcomeFail},
			{name: "not found, optional", check: lockOptional, want: adapter.OutcomeSkipped},
			{name: "read error", check: lock, wrap: unavailable, want: adapter.OutcomeError},
			{name: "invalid apiVersion", check: lockBadVersion, want: adapter.OutcomeError},
		}},
		{"AnnotationStalenessCheck list", "annotation", lock.AnnotationKey, []scenario{
			{name: "fresh", check: waiting, want: adapter.OutcomePass,
				objs: []clientObject{nodeWithAnnotations("n", map[string]string{lock.AnnotationKey: time.Now().UTC().Format(time.RFC3339)})}},
			{name: "no objects", check: waiting, want: adapter.OutcomeSkipped},
			{name: "list error", check: waiting, wrap: unavailable, want: adapter.OutcomeError},
		}},
		{"ConfigMapCheck", "key", "policy.yaml", []scenario{
			{name: "pass", check: policy, objs: []clientObject{document("policy.yaml", "apiVersion: v1")}, want: adapter.OutcomePass},
			{name: "unrecognized", check: policy, objs: []clientObject{document("policy.yaml", "apiVersion: v2")}, want: adapter.OutcomeWarn},
			{name: "not YAML", check: policy, objs: []clientObject{document("policy.yaml", "a: [")}, want: adapter.OutcomeFail},
			{name: "key missing", check: policy, objs: []clientObject{document("other.yaml", "")}, want: adapter.OutcomeFail},
			{name: "not found", check: policy, want: adapter.OutcomeFail},
			{name: "not found, optional", check: policyOptional, want: adapter.OutcomeSkipped},
			{name: "read error", check: policy, wrap: unavailable, want: adapter.OutcomeError},
		}},
		{"PodProjectionCheck", "selector", "azure.workload.identity/use=true", []scenario{
			{name: "pass", check: testProjection(), objs: []clientObject{optedInPod("p", "default", true, true)}, want: adapter.OutcomePass},
			{name: "not injected", check: testProjection(), objs: []clientObject{optedInPod("p", "default", false, false)}, want: adapter.OutcomeFail},
			{name: "no pods", check: testProjection(), want: adapter.OutcomeSkipped},
			{name: "list error", check: testProjection(), wrap: unavailable, want: adapter.OutcomeError},
		}},
	} {
		t.Run(evaluator.name, func(t *testing.T) {
			seen := map[adapter.Outcome]bool{}
			for _, s := range evaluator.scenarios {
				c := newFakeClient(t, s.objs...)
				if s.wrap != nil {
					c = s.wrap(c)
				}
				checks, err := s.check.Evaluate(EvalContext{Ctx: context.Background(), Client: c, Family: "f", Policy: s.policy})
				if err != nil {
					t.Fatalf("%s: Evaluate: %v", s.name, err)
				}
				if len(checks) != 1 || checks[0].Outcome != s.want {
					t.Errorf("%s: got %#v, want one %s", s.name, checks, s.want)
					continue
				}
				seen[s.want] = true
				if got := checks[0].Details[evaluator.detail]; got != evaluator.value {
					t.Errorf("%s: detail %s is %q, want %q", s.name, evaluator.detail, got, evaluator.value)
				}
			}
			for _, o := range []adapter.Outcome{adapter.OutcomePass, adapter.OutcomeSkipped, adapter.OutcomeError} {
				if !seen[o] {
					t.Errorf("no scenario reached %s; walked %v", o, slices.Sorted(maps.Keys(seen)))
				}
			}
		})
	}
}

// TestConditionTypes_EveryOutcomeIsIdentified does the same for a check of
// several conditions. An object gets one result per type, each naming its own. A
// result about the list as a whole is one check of both, so it names them
// together, the same way on every outcome.
func TestConditionTypes_EveryOutcomeIsIdentified(t *testing.T) {
	both := widgetCheck()
	both.ConditionType, both.ConditionTypes = "", []string{"Ready", "Synced"}
	both.StatusOutcomes = map[string]adapter.Outcome{"Unknown": adapter.OutcomeWarn}
	badVersion := both
	badVersion.APIVersion = "a/b/c"
	badSelector := adapter.FamilyPolicy{LabelSelector: &metav1.LabelSelector{
		MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "k", Operator: "Nonsense"}},
	}}
	object := func(conditions map[string]string) []clientObject {
		return []clientObject{conditionCR("example.io/v1", "Widget", "default", "w", conditions)}
	}
	perObject, list := []string{"Ready", "Synced"}, []string{"Ready,Synced"}

	for _, tc := range []struct {
		name   string
		check  ConditionCheck
		policy adapter.FamilyPolicy
		objs   []clientObject
		wrap   func(client.Client) client.Client
		want   []adapter.Outcome
		types  []string
	}{
		{name: "pass and fail", check: both, objs: object(map[string]string{"Ready": "True", "Synced": "False"}),
			want: []adapter.Outcome{adapter.OutcomePass, adapter.OutcomeFail}, types: perObject},
		{name: "own outcome and absent", check: both, objs: object(map[string]string{"Ready": "Unknown"}),
			want: []adapter.Outcome{adapter.OutcomeWarn, adapter.OutcomeFail}, types: perObject},
		{name: "no objects", check: both, want: []adapter.Outcome{adapter.OutcomeSkipped}, types: list},
		{name: "API not served", check: both, want: []adapter.Outcome{adapter.OutcomeFail}, types: list,
			wrap: func(c client.Client) client.Client { return noMatchListClient{c} }},
		{name: "list error", check: both, want: []adapter.Outcome{adapter.OutcomeError}, types: list,
			wrap: func(c client.Client) client.Client { return unavailableClient{c} }},
		{name: "invalid selector", check: both, policy: badSelector, want: []adapter.Outcome{adapter.OutcomeError}, types: list},
		{name: "invalid apiVersion", check: badVersion, want: []adapter.Outcome{adapter.OutcomeError}, types: list},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newFakeClient(t, tc.objs...)
			if tc.wrap != nil {
				c = tc.wrap(c)
			}
			checks, err := tc.check.Evaluate(EvalContext{Ctx: context.Background(), Client: c, Family: "f", Policy: tc.policy})
			if err != nil {
				t.Fatal(err)
			}
			var outcomes []adapter.Outcome
			var types []string
			for _, check := range checks {
				outcomes = append(outcomes, check.Outcome)
				types = append(types, check.Details["conditionType"])
			}
			if !slices.Equal(outcomes, tc.want) || !slices.Equal(types, tc.types) {
				t.Errorf("got %v for condition types %q, want %v for %q", outcomes, types, tc.want, tc.types)
			}
		})
	}
}
