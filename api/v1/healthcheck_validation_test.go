/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package v1_test

import (
	"context"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// healthCheckWithAPIVersion builds an unstructured HealthCheck so the test can
// send checkRef.apiVersion exactly as written. The typed CheckTargetRef carries
// omitempty, so an explicit "" through the typed client is dropped on the wire
// and never reaches the enum; only an unstructured object exercises it.
// present=false omits the key entirely.
func healthCheckWithAPIVersion(apiVersion string, present bool) *unstructured.Unstructured {
	checkRef := map[string]any{"kind": "DNSCheck", "name": "cluster-dns"}
	if present {
		checkRef["apiVersion"] = apiVersion
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "fathom.skaphos.io/v1",
		"kind":       "HealthCheck",
		"metadata":   map[string]any{"generateName": "healthcheck-", "namespace": "default"},
		"spec":       map[string]any{"checkRef": checkRef},
	}}
}

// TestHealthCheckTargetAPIVersionAdmission pins the checkRef.apiVersion
// contract (specs/014-api-v1-promotion/contracts/api-v1.md): an empty value,
// explicit or omitted, is accepted and selects fathom.skaphos.io/v1; the
// stable version is accepted; anything else is rejected at admission.
func TestHealthCheckTargetAPIVersionAdmission(t *testing.T) {
	requireAPIServer(t)
	cases := []struct {
		name       string
		apiVersion string
		present    bool
		wantError  string
	}{
		{name: "omitted", present: false},
		{name: "explicit empty", apiVersion: "", present: true},
		{name: "stable v1", apiVersion: "fathom.skaphos.io/v1", present: true},
		{name: "retired alpha", apiVersion: "fathom.skaphos.io/v1alpha1", present: true, wantError: "spec.checkRef.apiVersion: Unsupported value"},
		{name: "foreign group", apiVersion: "example.com/v1", present: true, wantError: "spec.checkRef.apiVersion: Unsupported value"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			obj := healthCheckWithAPIVersion(tc.apiVersion, tc.present)
			err := k8sClient.Create(ctx, obj)
			if err == nil {
				_ = k8sClient.Delete(ctx, obj)
			}
			switch {
			case tc.wantError == "" && err != nil:
				t.Fatalf("checkRef.apiVersion %q (present=%v) was rejected: %v", tc.apiVersion, tc.present, err)
			case tc.wantError != "" && err == nil:
				t.Fatalf("checkRef.apiVersion %q was accepted; want rejection", tc.apiVersion)
			case tc.wantError != "" && !strings.Contains(err.Error(), tc.wantError):
				t.Fatalf("rejection must name %q; got: %v", tc.wantError, err)
			}
		})
	}
}
