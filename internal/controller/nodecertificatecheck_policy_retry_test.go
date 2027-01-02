/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/go-logr/logr"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	"github.com/skaphos/fathom/internal/nodecert"
)

// TestEnsureReportAuthenticityPolicyRetriesConflict verifies that a transient
// conflict while converging the shared policy does not fail provisioning.
func TestEnsureReportAuthenticityPolicyRetriesConflict(t *testing.T) {
	t.Parallel()

	scheme := newProvisioningScheme(t)
	policy := &admissionregistrationv1.ValidatingAdmissionPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: reportAuthenticityPolicyName},
	}
	var conflicts atomic.Int32
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(policy).
		WithInterceptorFuncs(interceptor.Funcs{
			Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
				if _, ok := obj.(*admissionregistrationv1.ValidatingAdmissionPolicy); ok && conflicts.Load() == 0 {
					conflicts.Add(1)
					return apierrors.NewConflict(
						schema.GroupResource{Group: admissionregistrationv1.GroupName, Resource: "validatingadmissionpolicies"},
						reportAuthenticityPolicyName,
						errors.New("concurrent update"),
					)
				}
				return c.Update(ctx, obj, opts...)
			},
		}).Build()

	enforced, err := ensureReportAuthenticityPolicy(context.Background(), cl, logr.Discard())
	if err != nil {
		t.Fatalf("ensureReportAuthenticityPolicy returned error %v after one conflict", err)
	}
	if !enforced {
		t.Fatal("ensureReportAuthenticityPolicy returned enforced=false")
	}
	if conflicts.Load() != 1 {
		t.Fatalf("policy update conflicts = %d, want 1", conflicts.Load())
	}

	got := &admissionregistrationv1.ValidatingAdmissionPolicy{}
	if err := cl.Get(context.Background(), types.NamespacedName{Name: reportAuthenticityPolicyName}, got); err != nil {
		t.Fatal(err)
	}
	if got.Labels[nodecert.LabelManagedBy] != nodecert.ManagedByValue {
		t.Errorf("policy labels = %v, want %s=%s", got.Labels, nodecert.LabelManagedBy, nodecert.ManagedByValue)
	}
	if len(got.Spec.Validations) == 0 {
		t.Errorf("policy spec was not converged: %+v", got.Spec)
	}
}

// TestNodeCertPolicyConflictKeepsAgentRunning verifies that a reconciler seeing
// a conflict on the shared policy retries instead of revoking the DaemonSet.
func TestNodeCertPolicyConflictKeepsAgentRunning(t *testing.T) {
	t.Parallel()

	check := &fathomv1.NodeCertificateCheck{
		ObjectMeta: metav1.ObjectMeta{Name: "nc-policy-conflict", Namespace: "default", UID: "check-uid", Generation: 1},
	}
	controller := true
	agent := &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: agentResourceName(check), Namespace: check.Namespace, UID: "agent-uid",
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: fathomv1.GroupVersion.String(), Kind: nodecert.KindNodeCertificateCheck,
				Name: check.Name, UID: check.UID, Controller: &controller,
			}},
		},
	}
	policy := &admissionregistrationv1.ValidatingAdmissionPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: reportAuthenticityPolicyName},
	}
	scheme := newProvisioningScheme(t)
	var conflicts atomic.Int32
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(check, agent, policy).
		WithStatusSubresource(&fathomv1.NodeCertificateCheck{}).
		WithInterceptorFuncs(interceptor.Funcs{
			Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
				if _, ok := obj.(*admissionregistrationv1.ValidatingAdmissionPolicy); ok && conflicts.Load() == 0 {
					conflicts.Add(1)
					return apierrors.NewConflict(
						schema.GroupResource{Group: admissionregistrationv1.GroupName, Resource: "validatingadmissionpolicies"},
						reportAuthenticityPolicyName,
						errors.New("concurrent update"),
					)
				}
				return c.Update(ctx, obj, opts...)
			},
		}).Build()

	r := &NodeCertificateCheckReconciler{Client: cl, Scheme: scheme, NodeAgentImage: "img"}
	key := client.ObjectKeyFromObject(check)
	if _, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: key}); err != nil {
		t.Fatalf("Reconcile returned error %v after one policy conflict", err)
	}
	if conflicts.Load() != 1 {
		t.Fatalf("policy update conflicts = %d, want 1", conflicts.Load())
	}

	gotAgent := &appsv1.DaemonSet{}
	if err := cl.Get(context.Background(), client.ObjectKeyFromObject(agent), gotAgent); err != nil {
		t.Fatalf("agent DaemonSet was revoked after transient conflict: %v", err)
	}
	if gotAgent.UID != "agent-uid" {
		t.Errorf("agent DaemonSet UID = %q, want the existing UID %q", gotAgent.UID, "agent-uid")
	}

	got := &fathomv1.NodeCertificateCheck{}
	if err := cl.Get(context.Background(), key, got); err != nil {
		t.Fatal(err)
	}
	for _, condition := range got.Status.Conditions {
		if condition.Reason == "AdmissionPolicyProvisioningFailed" || condition.Reason == "AgentRevocationFailed" {
			t.Errorf("condition %s = %s/%s, want no provisioning or revocation failure", condition.Type, condition.Status, condition.Reason)
		}
	}
	if authentic := apiMeta.FindStatusCondition(got.Status.Conditions, nodeCertConditionAuthentic); authentic == nil || authentic.Status != metav1.ConditionTrue {
		t.Errorf("ReportsAuthentic = %+v, want True after retried policy convergence", authentic)
	}
}
