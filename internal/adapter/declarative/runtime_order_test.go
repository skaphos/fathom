/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package declarative_test

import (
	"context"
	"maps"
	"os"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	kruntime "k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"

	api "github.com/skaphos/fathom/api/v1alpha1"
	"github.com/skaphos/fathom/internal/adapter/declarative"
	execution "github.com/skaphos/fathom/internal/adapter/runtime"
	"github.com/skaphos/fathom/pkg/adapter"
)

// Two checks of one definition may score the same condition of the same object,
// and nothing in their results but the order tells them apart. fathomctl pairs
// such results by position when it compares reports, so the results must follow
// the declared order.
func TestRuntimeResultsFollowDeclaredOrder(t *testing.T) {
	data, err := os.ReadFile("../../../config/samples/addondefinition/condition.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var d api.AddonDefinition
	if err := yaml.UnmarshalStrict(data, &d); err != nil {
		t.Fatal(err)
	}
	family := &d.Spec.Families[0]
	family.DefaultEnabled = true
	second := family.Checks[0].DeepCopy()
	second.Name, second.Condition.ExpectedStatus = "inverted", "False"
	family.Checks = append(family.Checks, *second)

	service := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apiregistration.k8s.io/v1", "kind": "APIService", "metadata": map[string]any{"name": "v1.metrics.k8s.io"},
		"status": map[string]any{"conditions": []any{map[string]any{"type": "Available", "status": "True"}}},
	}}
	for _, inverted := range []bool{false, true} {
		want := []adapter.Outcome{adapter.OutcomePass, adapter.OutcomeFail}
		if inverted {
			family.Checks[0], family.Checks[1] = family.Checks[1], family.Checks[0]
			want = []adapter.Outcome{adapter.OutcomeFail, adapter.OutcomePass}
		}
		engine, err := declarative.CompileRuntime(context.Background(), &d)
		if err != nil {
			t.Fatal(err)
		}
		b, done := execution.NewBudget(context.Background(), 0)
		defer done()
		c := fake.NewClientBuilder().WithScheme(kruntime.NewScheme()).WithRuntimeObjects(service.DeepCopy()).Build()
		got, err := engine.Run(declarative.WithExecutionBudget(b.Context(), b), adapter.Request{Client: c})
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Checks) != 2 || got.Checks[0].Outcome != want[0] || got.Checks[1].Outcome != want[1] {
			t.Fatalf("got %+v, want %v", got.Checks, want)
		}
		if got.Checks[0].TargetRef != got.Checks[1].TargetRef || !maps.Equal(identity(got.Checks[0]), identity(got.Checks[1])) {
			t.Errorf("the two results are no longer identical in target and conditionType: %+v", got.Checks)
		}
	}
}

func identity(c adapter.CheckResult) map[string]string {
	return map[string]string{"family": string(c.Family), "conditionType": c.Details["conditionType"]}
}
