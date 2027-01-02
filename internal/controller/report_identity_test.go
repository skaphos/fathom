/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	"github.com/skaphos/fathom/internal/nodehealth"
	"github.com/skaphos/fathom/internal/probe"
)

// Report history tells results on one target apart by details naming what was
// checked (checkKeyDetails in internal/cli/reports.go), so every outcome must
// carry them. These tests walk the outcomes of the check kinds that build their
// reports here.

func assertIdentified(t *testing.T, report *fathomv1.HealthReport, result fathomv1.HealthReportResult, details map[string]string) {
	t.Helper()
	if len(report.Spec.Checks) != 1 || report.Spec.Checks[0].Result != result {
		t.Fatalf("got %+v, want one %s", report.Spec.Checks, result)
	}
	for key, want := range details {
		if got := report.Spec.Checks[0].Details[key]; got != want {
			t.Errorf("detail %s: got %q, want %q", key, got, want)
		}
	}
}

func TestDNSCheckReport_EveryOutcomeIsIdentified(t *testing.T) {
	t.Parallel()
	answer := func(result probe.Result, err error) *fakeDNSLauncher {
		return &fakeDNSLauncher{respond: func(probe.Request) (probe.Result, error) { return result, err }}
	}
	for _, tc := range []struct {
		name     string
		launcher *fakeDNSLauncher
		address  string
		bound    time.Duration
		want     fathomv1.HealthReportResult
	}{
		{"pass", answer(probe.Result{Outcome: probe.OutcomePass}, nil), "10.0.0.10", time.Minute, fathomv1.HealthReportResultPass},
		{"fail", answer(probe.Result{Outcome: probe.OutcomeFail}, nil), "10.0.0.10", time.Minute, fathomv1.HealthReportResultFail},
		{"probe error", answer(probe.Result{Outcome: probe.OutcomeError}, nil), "10.0.0.10", time.Minute, fathomv1.HealthReportResultError},
		{"probe never ran", answer(probe.Result{}, errors.New("forbidden")), "10.0.0.10", time.Minute, fathomv1.HealthReportResultError},
		{"invalid resolver address", answer(probe.Result{}, nil), "not-an-ip", time.Minute, fathomv1.HealthReportResultError},
		{"run bound elapsed during the probe", &fakeDNSLauncher{delay: time.Minute}, "10.0.0.10", 50 * time.Millisecond, fathomv1.HealthReportResultUnknown},
		{"not started", answer(probe.Result{}, nil), "10.0.0.10", time.Nanosecond, fathomv1.HealthReportResultUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			check := &fathomv1.DNSCheck{
				ObjectMeta: metav1.ObjectMeta{Name: "dns", Namespace: "default"},
				Spec: fathomv1.DNSCheckSpec{
					Targets:   []fathomv1.DNSTarget{{Name: "example.com", RecordType: fathomv1.DNSRecordA, Resolver: "upstream"}},
					Resolvers: []fathomv1.DNSResolver{{Name: "upstream", From: fathomv1.DNSResolverExplicit, Address: tc.address}},
				},
			}
			r := &DNSCheckReconciler{Launcher: tc.launcher, MinPairBudget: time.Millisecond}
			outcomes := r.evaluate(context.Background(), check, tc.bound, time.Now())
			assertIdentified(t, healthReportForDNSCheck(check, outcomes, tc.want, metav1.Now()), tc.want,
				map[string]string{"recordType": "A", "resolver": "upstream"})
		})
	}
}

func TestNodeHealthReport_EveryNodeConditionOutcomeIsIdentified(t *testing.T) {
	t.Parallel()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	node := func(conditions ...corev1.NodeCondition) *corev1.Node {
		return &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "n"}, Status: corev1.NodeStatus{Conditions: conditions}}
	}
	for _, tc := range []struct {
		name    string
		node    *corev1.Node
		readErr error
		want    fathomv1.HealthReportResult
	}{
		{"pass", node(corev1.NodeCondition{Type: corev1.NodeReady, Status: corev1.ConditionTrue}), nil, fathomv1.HealthReportResultPass},
		{"fail", node(corev1.NodeCondition{Type: corev1.NodeReady, Status: corev1.ConditionFalse}), nil, fathomv1.HealthReportResultFail},
		{"condition not reported", node(), nil, fathomv1.HealthReportResultSkipped},
		{"node not readable", node(), apierrors.NewForbidden(schema.GroupResource{Resource: "nodes"}, "n", nil), fathomv1.HealthReportResultError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tc.node).
				WithInterceptorFuncs(interceptor.Funcs{Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					if tc.readErr != nil {
						return tc.readErr
					}
					return c.Get(ctx, key, obj, opts...)
				}}).Build()
			check := &fathomv1.NodeHealthCheck{Spec: fathomv1.NodeHealthCheckSpec{Checks: []fathomv1.NodeHealthCheckItem{{
				Type: fathomv1.NodeHealthCheckNodeCondition, Conditions: []string{"Ready"},
			}}}}
			evals, err := (&NodeHealthCheckReconciler{Client: cl, APIReader: cl}).evaluateNodes(
				context.Background(), logr.Discard(), check, []nodehealth.NodeReport{{Node: "n"}}, map[string]struct{}{"n": {}})
			if err != nil {
				t.Fatal(err)
			}
			assertIdentified(t, healthReportForNodeHealth(check, evals, tc.want, metav1.Now()), tc.want,
				map[string]string{"type": nodehealth.TypeNodeCondition, "path": "Ready"})
		})
	}
}
