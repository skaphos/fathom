/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package declarative

import (
	"context"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/skaphos/fathom/pkg/adapter"
)

// crdAbsenceEngine builds a single-CRD crd_health family with the given component
// Posture (blank inherits the addon default) and addon-level Optional, to exercise
// CRD absence resolution and the per-component override (SKA-526).
func crdAbsenceEngine(component Posture, addonOptional bool) *Engine {
	return MustEngine(AddonDefinition{
		AddonType:      "app",
		AdapterVersion: "0.0.1",
		Optional:       addonOptional,
		Families: []FamilyDefinition{{
			Name:           "crd_health",
			DefaultEnabled: true,
			CRDs: []CRDCheck{{
				Names:             []string{"widgets.example.com"},
				SupportedVersions: []string{"v1"},
				Absence:           component,
			}},
		}},
	})
}

// TestCRD_AbsenceResolution mirrors TestWorkload_AbsenceResolution for CRDCheck: an
// unset Posture is Required by default (Fail), the addon-level Optional flips the
// default to Skipped, and a component Posture always wins over the addon default.
// Every path, Fail or Skipped, tags the NotFound CRD with the absent marker so
// "not installed" stays queryable independent of the verdict (SKA-526).
func TestCRD_AbsenceResolution(t *testing.T) {
	tests := []struct {
		name          string
		component     Posture
		addonOptional bool
		want          adapter.Outcome
	}{
		{"unset posture defaults to Required -> Fail", "", false, adapter.OutcomeFail},
		{"addon Optional makes unset posture Skipped", "", true, adapter.OutcomeSkipped},
		{"component Required overrides addon Optional", Required, true, adapter.OutcomeFail},
		{"component Optional overrides required default", Optional, false, adapter.OutcomeSkipped},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			checks := runEngine(t, crdAbsenceEngine(tc.component, tc.addonOptional), nil) // no objects
			assertHasOutcome(t, checks, "CustomResourceDefinition", "widgets.example.com", tc.want, "not found")
			// Every absence path, Fail or Skipped, carries the absent marker.
			assertHasDetail(t, checks, "CustomResourceDefinition", "widgets.example.com", adapter.DetailAbsent, "true")
		})
	}
}

// TestCRD_RequiredWith covers the conditional posture, including a companion
// CRD that cannot be read: that must not pass as an optional absence.
func TestCRD_RequiredWith(t *testing.T) {
	check := CRDCheck{
		Names: []string{"foos.example.io"}, SupportedVersions: []string{"v1"},
		Absence: Optional, RequiredWith: []string{"bars.example.io", "bazes.example.io"},
	}
	unreadable := interceptor.NewClient(newFakeClient(t).(client.WithWatch), interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if key.Name == "bars.example.io" {
				return apierrors.NewServiceUnavailable("down")
			}
			return c.Get(ctx, key, obj, opts...)
		},
	})
	for name, tc := range map[string]struct {
		client      client.Client
		want        adapter.Outcome
		wantSummary string
	}{
		"no companion":         {newFakeClient(t), adapter.OutcomeSkipped, "CRD not found"},
		"second companion":     {newFakeClient(t, establishedCRD("bazes.example.io", "v1", true, true)), adapter.OutcomeFail, "bazes.example.io is installed and needs it"},
		"unreadable companion": {unreadable, adapter.OutcomeError, "failed to read bars.example.io"},
		"unsupported version, no companion": {newFakeClient(t, establishedCRD("foos.example.io", "v2", true, true)),
			adapter.OutcomeWarn, "CRD serves no recognized version"},
		"unsupported version, companion": {newFakeClient(t, establishedCRD("foos.example.io", "v2", true, true), establishedCRD("bars.example.io", "v1", true, true)),
			adapter.OutcomeFail, "CRD serves no recognized version, but bars.example.io is installed and needs it"},
		"supported version, companion": {newFakeClient(t, establishedCRD("foos.example.io", "v1", true, true), establishedCRD("bars.example.io", "v1", true, true)),
			adapter.OutcomePass, "CRD established"},
	} {
		t.Run(name, func(t *testing.T) {
			checks, err := check.Evaluate(EvalContext{Ctx: context.Background(), Client: tc.client, Family: "crd_health"})
			if err != nil {
				t.Fatal(err)
			}
			assertHasOutcome(t, checks, "CustomResourceDefinition", "foos.example.io", tc.want, tc.wantSummary)
		})
	}
}
