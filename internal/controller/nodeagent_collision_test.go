/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	"github.com/skaphos/fathom/internal/nodecert"
	"github.com/skaphos/fathom/internal/nodehealth"
)

// nodeAgentTestKind drives one node-scoped kind through the tests that both
// kinds must pass: they provision the same object shapes under different names.
type nodeAgentTestKind struct {
	kind      string
	newCheck  func(name string, uid types.UID) client.Object
	agentName func(checkName string) string
	labels    func(check client.Object) map[string]string
	reconcile func(cl client.Client, scheme *runtime.Scheme, check client.Object) (reconcile.Result, error)
}

func nodeAgentTestKinds() []nodeAgentTestKind {
	return []nodeAgentTestKind{
		{
			kind: nodecert.KindNodeCertificateCheck,
			newCheck: func(name string, uid types.UID) client.Object {
				return &fathomv1.NodeCertificateCheck{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default", UID: uid, Generation: 1}}
			},
			agentName: func(checkName string) string { return checkName + "-node-agent" },
			labels: func(check client.Object) map[string]string {
				return agentLabels(check.(*fathomv1.NodeCertificateCheck))
			},
			reconcile: func(cl client.Client, scheme *runtime.Scheme, check client.Object) (reconcile.Result, error) {
				r := &NodeCertificateCheckReconciler{Client: cl, APIReader: cl, Scheme: scheme, NodeAgentImage: "img:test"}
				return r.Reconcile(context.Background(), reconcile.Request{NamespacedName: client.ObjectKeyFromObject(check)})
			},
		},
		{
			kind: nodehealth.KindNodeHealthCheck,
			newCheck: func(name string, uid types.UID) client.Object {
				return &fathomv1.NodeHealthCheck{
					ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default", UID: uid, Generation: 1},
					Spec: fathomv1.NodeHealthCheckSpec{Checks: []fathomv1.NodeHealthCheckItem{
						{Type: fathomv1.NodeHealthCheckDiskHeadroom, Path: "/var/lib/kubelet"},
					}},
				}
			},
			agentName: func(checkName string) string { return checkName + "-node-health-agent" },
			labels: func(check client.Object) map[string]string {
				return nodeHealthAgentLabels(check.(*fathomv1.NodeHealthCheck))
			},
			reconcile: func(cl client.Client, scheme *runtime.Scheme, check client.Object) (reconcile.Result, error) {
				r := &NodeHealthCheckReconciler{Client: cl, APIReader: cl, Scheme: scheme, NodeAgentImage: "img:test"}
				return r.Reconcile(context.Background(), reconcile.Request{NamespacedName: client.ObjectKeyFromObject(check)})
			},
		},
	}
}

func (k nodeAgentTestKind) conditions(t *testing.T, cl client.Client, check client.Object) []metav1.Condition {
	t.Helper()
	switch check.(type) {
	case *fathomv1.NodeCertificateCheck:
		got := &fathomv1.NodeCertificateCheck{}
		if err := cl.Get(context.Background(), client.ObjectKeyFromObject(check), got); err != nil {
			t.Fatal(err)
		}
		return got.Status.Conditions
	default:
		got := &fathomv1.NodeHealthCheck{}
		if err := cl.Get(context.Background(), client.ObjectKeyFromObject(check), got); err != nil {
			t.Fatal(err)
		}
		return got.Status.Conditions
	}
}

func (k nodeAgentTestKind) statusClient(scheme *runtime.Scheme, objects ...client.Object) client.Client {
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).
		WithStatusSubresource(&fathomv1.NodeCertificateCheck{}, &fathomv1.NodeHealthCheck{}).Build()
}

// nodeAgentChildren builds an object under each of the five names the
// operator uses for a check's node-agent. None is controlled by the check.
func nodeAgentChildren(agentName string) map[string]client.Object {
	accessName := scopedReportAccessName(agentName)
	meta := func(name string) metav1.ObjectMeta {
		return metav1.ObjectMeta{Name: name, Namespace: "default", Labels: map[string]string{"app": "theirs"}, UID: types.UID("theirs-" + name)}
	}
	return map[string]client.Object{
		"ServiceAccount": &corev1.ServiceAccount{ObjectMeta: meta(agentName)},
		"Role": &rbacv1.Role{
			ObjectMeta: meta(accessName),
			Rules:      []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"get"}}},
		},
		"RoleBinding": &rbacv1.RoleBinding{
			ObjectMeta: meta(accessName),
			// The roleRef the operator would choose itself, so nothing but
			// ownership stands between this binding and a takeover.
			RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: accessName},
			Subjects: []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: "theirs", Namespace: "default"}},
		},
		"NetworkPolicy": &networkingv1.NetworkPolicy{
			ObjectMeta: meta(agentName),
			Spec:       networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": "theirs"}}},
		},
		"DaemonSet": &appsv1.DaemonSet{
			ObjectMeta: meta(agentName),
			Spec: appsv1.DaemonSetSpec{
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "theirs"}},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "theirs"}},
					Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "theirs", Image: "example.invalid/theirs:1"}}},
				},
			},
		},
	}
}

func emptyLike(obj client.Object) client.Object {
	fresh := obj.DeepCopyObject().(client.Object)
	switch o := fresh.(type) {
	case *corev1.ServiceAccount:
		*o = corev1.ServiceAccount{}
	case *rbacv1.Role:
		*o = rbacv1.Role{}
	case *rbacv1.RoleBinding:
		*o = rbacv1.RoleBinding{}
	case *networkingv1.NetworkPolicy:
		*o = networkingv1.NetworkPolicy{}
	case *appsv1.DaemonSet:
		*o = appsv1.DaemonSet{}
	}
	return fresh
}

// assertNameCollision fails unless the check reports the collision in a way a
// user can act on: which object, and that nothing runs.
func assertNameCollision(t *testing.T, conditions []metav1.Condition, wantKind, wantName string) {
	t.Helper()
	for _, typ := range []string{nodeCertConditionReady, nodeCertConditionAgentReady, nodeCertConditionCoverage} {
		condition := apiMeta.FindStatusCondition(conditions, typ)
		if condition == nil || condition.Status != metav1.ConditionFalse || condition.Reason != "NameCollision" {
			t.Errorf("%s = %+v, want False/NameCollision", typ, condition)
			continue
		}
		if !strings.Contains(condition.Message, wantKind+" default/"+wantName) || !strings.Contains(condition.Message, "Delete it, or give the check another name") {
			t.Errorf("%s message %q does not name %s default/%s and what to do about it", typ, condition.Message, wantKind, wantName)
		}
		// Both kinds say the same thing on all three conditions: the collision,
		// with nothing in front of it.
		if !strings.HasPrefix(condition.Message, wantKind+" default/") && !strings.Contains(condition.Message, "; "+wantKind+" default/") {
			t.Errorf("%s message %q carries more than the collision", typ, condition.Message)
		}
		if ready := apiMeta.FindStatusCondition(conditions, nodeCertConditionReady); ready != nil && condition.Message != ready.Message {
			t.Errorf("%s message %q differs from Ready's %q", typ, condition.Message, ready.Message)
		}
	}
}

// assertCollisionRequeue fails unless a reconcile that met a collision asked to
// be run again after the fixed recheck period, without an error: nothing
// notifies the operator when the other object goes, and an error would wait
// for a backoff that grows with every attempt.
func assertCollisionRequeue(t *testing.T, result reconcile.Result, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("Reconcile returned %v for a name collision; want a fixed requeue instead of error backoff", err)
	}
	if result.RequeueAfter != nodeAgentCollisionRecheck || nodeAgentCollisionRecheck != time.Minute {
		t.Fatalf("RequeueAfter = %s (recheck period %s); want one minute", result.RequeueAfter, nodeAgentCollisionRecheck)
	}
}

// assertNoAgentOf fails if a DaemonSet controlled by the check exists, or if a
// report-access Role controlled by the check still grants anything.
func assertNoAgentOf(t *testing.T, cl client.Client, check client.Object, agentName string) {
	t.Helper()
	ds := &appsv1.DaemonSet{}
	err := cl.Get(context.Background(), client.ObjectKey{Namespace: "default", Name: agentName}, ds)
	if err == nil && metav1.IsControlledBy(ds, check) {
		t.Errorf("the check's node-agent DaemonSet %s is running", agentName)
	} else if err != nil && !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
	role := &rbacv1.Role{}
	err = cl.Get(context.Background(), client.ObjectKey{Namespace: "default", Name: scopedReportAccessName(agentName)}, role)
	if err == nil && metav1.IsControlledBy(role, check) && len(role.Rules) != 0 {
		t.Errorf("the check's report-access Role still grants %+v", role.Rules)
	} else if err != nil && !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
}

// TestNodeAgentProvisioningRefusesObjectTheCheckDoesNotControl is the
// regression for #395: an object that already has a name the node-agent needs,
// and that the check does not control, is left exactly as it was. Nothing is
// bound to it, no agent runs, and the check says which object is in the way.
func TestNodeAgentProvisioningRefusesObjectTheCheckDoesNotControl(t *testing.T) {
	t.Parallel()
	for _, kind := range nodeAgentTestKinds() {
		for _, objectKind := range []string{"ServiceAccount", "Role", "RoleBinding", "NetworkPolicy", "DaemonSet"} {
			t.Run(kind.kind+"/"+objectKind, func(t *testing.T) {
				t.Parallel()
				scheme := newProvisioningScheme(t)
				check := kind.newCheck("collide", "check-uid")
				agentName := kind.agentName("collide")
				theirs := nodeAgentChildren(agentName)[objectKind]
				cl := kind.statusClient(scheme, check, theirs)

				before := emptyLike(theirs)
				if err := cl.Get(context.Background(), client.ObjectKeyFromObject(theirs), before); err != nil {
					t.Fatal(err)
				}

				// Twice: the second pass must not undo the first or start an agent.
				for pass := 1; pass <= 2; pass++ {
					result, reconcileErr := kind.reconcile(cl, scheme, check)
					after := emptyLike(theirs)
					if err := cl.Get(context.Background(), client.ObjectKeyFromObject(theirs), after); err != nil {
						t.Fatalf("pass %d: the pre-existing %s is gone: %v", pass, objectKind, err)
					}
					if !equality.Semantic.DeepEqual(before, after) {
						t.Fatalf("pass %d: the pre-existing %s was modified:\n before: %+v\n after:  %+v", pass, objectKind, before, after)
					}
					assertCollisionRequeue(t, result, reconcileErr)
					assertNoAgentOf(t, cl, check, agentName)
					assertNameCollision(t, kind.conditions(t, cl, check), objectKind, theirs.GetName())
				}
			})
		}
	}
}

// TestNodeAgentProvisioningRefusesObjectsOfAnotherCheck covers objects with
// the agent's names and Fathom's labels that no check controls, or that an
// earlier check of the same name controls: what is left when a check is
// deleted without cascading, or while garbage collection has not caught up.
// This check does not control them, so it leaves them as they are.
func TestNodeAgentProvisioningRefusesObjectsOfAnotherCheck(t *testing.T) {
	t.Parallel()
	for _, kind := range nodeAgentTestKinds() {
		for _, predecessor := range []string{"orphaned", "owned by a deleted check of the same name"} {
			t.Run(kind.kind+"/"+predecessor, func(t *testing.T) {
				t.Parallel()
				scheme := newProvisioningScheme(t)
				check := kind.newCheck("again", "new-uid")
				agentName := kind.agentName("again")

				objects := []client.Object{check}
				children := nodeAgentChildren(agentName)
				for _, child := range children {
					child.SetLabels(kind.labels(check))
					if predecessor != "orphaned" {
						child.SetOwnerReferences([]metav1.OwnerReference{{
							APIVersion: fathomv1.GroupVersion.String(), Kind: kind.kind, Name: check.GetName(),
							UID: "old-uid", Controller: ptr.To(true), BlockOwnerDeletion: ptr.To(true),
						}})
					}
					objects = append(objects, child)
				}
				cl := kind.statusClient(scheme, objects...)
				before := map[string]client.Object{}
				for name, child := range children {
					stored := emptyLike(child)
					if err := cl.Get(context.Background(), client.ObjectKeyFromObject(child), stored); err != nil {
						t.Fatal(err)
					}
					before[name] = stored
				}

				result, reconcileErr := kind.reconcile(cl, scheme, check)
				for name, child := range children {
					after := emptyLike(child)
					if err := cl.Get(context.Background(), client.ObjectKeyFromObject(child), after); err != nil {
						t.Fatalf("%s is gone: %v", name, err)
					}
					if !equality.Semantic.DeepEqual(before[name], after) {
						t.Errorf("%s was taken over:\n before: %+v\n after:  %+v", name, before[name].GetOwnerReferences(), after.GetOwnerReferences())
					}
				}
				assertCollisionRequeue(t, result, reconcileErr)
				ready := apiMeta.FindStatusCondition(kind.conditions(t, cl, check), nodeCertConditionReady)
				if ready == nil || ready.Status != metav1.ConditionFalse || ready.Reason != "NameCollision" {
					t.Fatalf("Ready = %+v, want False/NameCollision", ready)
				}
			})
		}
	}
}

// TestNodeAgentCollisionWithdrawsTheChecksOwnAgent covers a check that has a
// DaemonSet and report access of its own while the ServiceAccount name is held
// by an object it does not control. The check's own DaemonSet and report
// access are withdrawn and the ServiceAccount is left as it is.
func TestNodeAgentCollisionWithdrawsTheChecksOwnAgent(t *testing.T) {
	t.Parallel()
	for _, kind := range nodeAgentTestKinds() {
		t.Run(kind.kind, func(t *testing.T) {
			t.Parallel()
			scheme := newProvisioningScheme(t)
			check := kind.newCheck("swapped", "check-uid")
			agentName := kind.agentName("swapped")
			accessName := scopedReportAccessName(agentName)
			owned := []metav1.OwnerReference{{
				APIVersion: fathomv1.GroupVersion.String(), Kind: kind.kind, Name: check.GetName(),
				UID: check.GetUID(), Controller: ptr.To(true), BlockOwnerDeletion: ptr.To(true),
			}}
			ours := func(name string) metav1.ObjectMeta {
				return metav1.ObjectMeta{Name: name, Namespace: "default", Labels: kind.labels(check), OwnerReferences: owned}
			}
			theirs := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: agentName, Namespace: "default", UID: "theirs"}}
			cl := kind.statusClient(scheme, check, theirs,
				&appsv1.DaemonSet{ObjectMeta: ours(agentName)},
				&rbacv1.Role{ObjectMeta: ours(accessName), Rules: []rbacv1.PolicyRule{
					{APIGroups: []string{""}, Resources: []string{"configmaps"}, Verbs: []string{"create"}},
				}},
				&rbacv1.RoleBinding{
					ObjectMeta: ours(accessName),
					RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: accessName},
					Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: agentName, Namespace: "default"}},
				},
			)

			result, reconcileErr := kind.reconcile(cl, scheme, check)
			got := &corev1.ServiceAccount{}
			if err := cl.Get(context.Background(), client.ObjectKeyFromObject(theirs), got); err != nil {
				t.Fatal(err)
			}
			if len(got.OwnerReferences) != 0 || len(got.Labels) != 0 {
				t.Errorf("the ServiceAccount was taken over: labels=%v owners=%v", got.Labels, got.OwnerReferences)
			}
			assertCollisionRequeue(t, result, reconcileErr)
			assertNoAgentOf(t, cl, check, agentName)
			assertNameCollision(t, kind.conditions(t, cl, check), "ServiceAccount", agentName)
		})
	}
}

// TestNodeAgentProvisioningKeepsObjectsFromEarlierRelease pins the upgrade
// path. Fathom 0.7.0 created every node-agent object with a controller owner
// reference to its check and Fathom's labels; those are the check's own, so an
// upgraded operator keeps converging them in place and reports no collision.
func TestNodeAgentProvisioningKeepsObjectsFromEarlierRelease(t *testing.T) {
	t.Parallel()
	for _, kind := range nodeAgentTestKinds() {
		t.Run(kind.kind, func(t *testing.T) {
			t.Parallel()
			scheme := newProvisioningScheme(t)
			check := kind.newCheck("upgraded", "check-uid")
			agentName := kind.agentName("upgraded")

			objects := []client.Object{check}
			children := nodeAgentChildren(agentName)
			for _, child := range children {
				child.SetLabels(kind.labels(check))
				child.SetOwnerReferences([]metav1.OwnerReference{{
					APIVersion: fathomv1.GroupVersion.String(), Kind: kind.kind, Name: check.GetName(),
					UID: check.GetUID(), Controller: ptr.To(true), BlockOwnerDeletion: ptr.To(true),
				}})
				objects = append(objects, child)
			}
			cl := kind.statusClient(scheme, objects...)

			if _, err := kind.reconcile(cl, scheme, check); err != nil {
				t.Fatalf("Reconcile of a check with objects from an earlier release: %v", err)
			}
			for name, child := range children {
				after := emptyLike(child)
				if err := cl.Get(context.Background(), client.ObjectKeyFromObject(child), after); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if after.GetUID() != child.GetUID() {
					t.Errorf("%s was recreated instead of kept: uid %q, want %q", name, after.GetUID(), child.GetUID())
				}
				if !metav1.IsControlledBy(after, check) {
					t.Errorf("%s lost its owner reference", name)
				}
			}
			for _, condition := range kind.conditions(t, cl, check) {
				if condition.Reason == "NameCollision" {
					t.Errorf("%s reports a collision with the check's own objects: %+v", condition.Type, condition)
				}
			}
			role := &rbacv1.Role{}
			if err := cl.Get(context.Background(), client.ObjectKey{Namespace: "default", Name: scopedReportAccessName(agentName)}, role); err != nil {
				t.Fatal(err)
			}
			if len(role.Rules) != 1 || len(role.Rules[0].Verbs) != 1 || role.Rules[0].Verbs[0] != "create" {
				t.Errorf("the report-access Role was not converged: %+v", role.Rules)
			}
		})
	}
}

// TestNodeAgentKindsWithOneNameDoNotCollide pins that a NodeCertificateCheck
// and a NodeHealthCheck of the same name in one namespace each get their own
// objects: neither is a collision for the other.
func TestNodeAgentKindsWithOneNameDoNotCollide(t *testing.T) {
	t.Parallel()
	scheme := newProvisioningScheme(t)
	kinds := nodeAgentTestKinds()
	checks := []client.Object{kinds[0].newCheck("shared", "cert-uid"), kinds[1].newCheck("shared", "health-uid")}
	cl := kinds[0].statusClient(scheme, checks...)

	for pass := 1; pass <= 2; pass++ {
		for i, kind := range kinds {
			if _, err := kind.reconcile(cl, scheme, checks[i]); err != nil {
				t.Fatalf("pass %d: %s: %v", pass, kind.kind, err)
			}
		}
	}
	for i, kind := range kinds {
		agentName := kind.agentName("shared")
		for name, child := range nodeAgentChildren(agentName) {
			got := emptyLike(child)
			if err := cl.Get(context.Background(), client.ObjectKeyFromObject(child), got); err != nil {
				t.Fatalf("%s %s: %v", kind.kind, name, err)
			}
			if !metav1.IsControlledBy(got, checks[i]) {
				t.Errorf("%s %s %s is not controlled by its own check: %+v", kind.kind, name, got.GetName(), got.GetOwnerReferences())
			}
		}
	}
}

// TestNodeAgentBindingUnderTheEarlierName covers the RoleBinding name that
// earlier releases used, which is the agent's own name. The operator creates
// nothing under it any more.
//
//   - One that the check controls has its subjects cleared, whatever role it
//     refers to, and the agent runs.
//   - One that the check does not control and that names the agent's
//     ServiceAccount is left exactly as it is and stops provisioning as a name
//     collision: no ServiceAccount is created for it to apply to and no agent
//     runs.
//   - One that the check does not control and that does not name the agent's
//     ServiceAccount is left alone, and the agent runs.
func TestNodeAgentBindingUnderTheEarlierName(t *testing.T) {
	t.Parallel()
	const agent = "<agent>" // replaced by the agent's name for each kind
	serviceAccount := func(name, namespace string) []rbacv1.Subject {
		return []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: name, Namespace: namespace}}
	}
	group := func(name string) []rbacv1.Subject {
		return []rbacv1.Subject{{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName, Name: name}}
	}
	for _, kind := range nodeAgentTestKinds() {
		for _, tc := range []struct {
			name     string
			owner    string // "", "other" or "check"
			role     string
			subjects []rbacv1.Subject
			want     string // "collision", "ignored" or "drained"
		}{
			{name: "not controlled, the agent's ServiceAccount", subjects: serviceAccount(agent, "default"), want: "collision"},
			{name: "another controller, the agent's ServiceAccount", owner: "other", subjects: serviceAccount(agent, "default"), want: "collision"},
			{name: "not controlled, the agent's ServiceAccount without a namespace", subjects: serviceAccount(agent, ""), want: "collision"},
			{name: "not controlled, the agent's ServiceAccount among others", subjects: append(serviceAccount("other", "default"), serviceAccount(agent, "default")...), want: "collision"},
			{name: "not controlled, the account's user name", subjects: []rbacv1.Subject{{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "system:serviceaccount:default:" + agent}}, want: "collision"},
			{name: "not controlled, the namespace's service accounts group", subjects: group("system:serviceaccounts:default"), want: "collision"},
			{name: "not controlled, the all service accounts group", subjects: group("system:serviceaccounts"), want: "collision"},
			{name: "not controlled, the authenticated group", subjects: group("system:authenticated"), want: "collision"},
			{name: "not controlled, other subjects only", subjects: append(serviceAccount("other", "default"), group("developers")...), want: "ignored"},
			{name: "not controlled, the same account name in another namespace", subjects: serviceAccount(agent, "elsewhere"), want: "ignored"},
			{name: "not controlled, another namespace's service accounts group", subjects: group("system:serviceaccounts:elsewhere"), want: "ignored"},
			{name: "not controlled, no subjects", want: "ignored"},
			{name: "controlled, the shared role", owner: "check", role: defaultNodeAgentRoleName, subjects: serviceAccount(agent, "default"), want: "drained"},
			{name: "controlled, another role", owner: "check", role: "view", subjects: serviceAccount(agent, "default"), want: "drained"},
		} {
			t.Run(kind.kind+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				scheme := newProvisioningScheme(t)
				check := kind.newCheck("earlier", "check-uid")
				agentName := kind.agentName("earlier")
				subjects := make([]rbacv1.Subject, len(tc.subjects))
				for i, subject := range tc.subjects {
					subject.Name = strings.ReplaceAll(subject.Name, agent, agentName)
					subjects[i] = subject
				}
				role := tc.role
				if role == "" {
					role = defaultNodeAgentRoleName
				}
				binding := earlierNameBinding(kind, check, agentName, tc.owner, role, subjects)
				cl := kind.statusClient(scheme, check, binding)
				before := &rbacv1.RoleBinding{}
				if err := cl.Get(context.Background(), client.ObjectKeyFromObject(binding), before); err != nil {
					t.Fatal(err)
				}

				for pass := 1; pass <= 2; pass++ {
					result, err := kind.reconcile(cl, scheme, check)
					after := &rbacv1.RoleBinding{}
					if err := cl.Get(context.Background(), client.ObjectKeyFromObject(binding), after); err != nil {
						t.Fatal(err)
					}
					if tc.want == "drained" {
						if len(after.Subjects) != 0 || after.RoleRef != before.RoleRef {
							t.Errorf("pass %d: the check's own binding was not drained in place: %+v", pass, after)
						}
					} else if !equality.Semantic.DeepEqual(before, after) {
						t.Errorf("pass %d: a binding the check does not control was changed:\n before: %+v\n after:  %+v", pass, before, after)
					}
					if tc.want != "collision" {
						if err != nil {
							t.Fatalf("pass %d: %v", pass, err)
						}
						assertAgentRunning(t, cl, kind, check, agentName)
						continue
					}
					assertCollisionRequeue(t, result, err)
					assertNoAgentOf(t, cl, check, agentName)
					assertNameCollision(t, kind.conditions(t, cl, check), "RoleBinding", agentName)
					ready := apiMeta.FindStatusCondition(kind.conditions(t, cl, check), nodeCertConditionReady)
					if !strings.Contains(ready.Message, "its subjects include the node-agent's ServiceAccount") || !strings.Contains(ready.Message, "removing the node-agent's ServiceAccount from its subjects is enough") {
						t.Errorf("pass %d: Ready message %q does not say why this binding stops the check or the lighter way out", pass, ready.Message)
					}
					for _, notCreated := range []client.Object{
						&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: agentName, Namespace: "default"}},
						&appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: agentName, Namespace: "default"}},
					} {
						if err := cl.Get(context.Background(), client.ObjectKeyFromObject(notCreated), notCreated); !apierrors.IsNotFound(err) {
							t.Errorf("pass %d: %T %s exists beside a binding that names the agent's ServiceAccount (err=%v)", pass, notCreated, agentName, err)
						}
					}
				}
			})
		}
	}
}

// TestNodeAgentBindingThatAppearsLaterWithdrawsTheAgent covers a binding under
// the earlier name, not controlled by the check and naming the agent's
// ServiceAccount, beside an agent that is already running: the check's own
// DaemonSet and report access are withdrawn and the binding is left as it is.
func TestNodeAgentBindingThatAppearsLaterWithdrawsTheAgent(t *testing.T) {
	t.Parallel()
	for _, kind := range nodeAgentTestKinds() {
		t.Run(kind.kind, func(t *testing.T) {
			t.Parallel()
			scheme := newProvisioningScheme(t)
			check := kind.newCheck("later", "check-uid")
			agentName := kind.agentName("later")
			cl := kind.statusClient(scheme, check)
			if _, err := kind.reconcile(cl, scheme, check); err != nil {
				t.Fatal(err)
			}
			assertAgentRunning(t, cl, kind, check, agentName)

			binding := earlierNameBinding(kind, check, agentName, "", "view",
				[]rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: agentName, Namespace: "default"}})
			if err := cl.Create(context.Background(), binding); err != nil {
				t.Fatal(err)
			}
			result, err := kind.reconcile(cl, scheme, check)
			assertCollisionRequeue(t, result, err)
			assertNoAgentOf(t, cl, check, agentName)
			assertNameCollision(t, kind.conditions(t, cl, check), "RoleBinding", agentName)
			after := &rbacv1.RoleBinding{}
			if err := cl.Get(context.Background(), client.ObjectKeyFromObject(binding), after); err != nil || len(after.Subjects) != 1 || len(after.OwnerReferences) != 0 {
				t.Fatalf("the binding was changed or removed: %+v, %v", after, err)
			}

			// Removing the subject is enough for the check to recover.
			after.Subjects = nil
			if err := cl.Update(context.Background(), after); err != nil {
				t.Fatal(err)
			}
			if _, err := kind.reconcile(cl, scheme, check); err != nil {
				t.Fatal(err)
			}
			assertAgentRunning(t, cl, kind, check, agentName)
		})
	}
}

// TestNodeAgentUndrainedBindingIsReportedWithoutStoppingTheAgent covers a
// binding the check controls under the earlier name, referring to a role other
// than the shared one, whose update fails. The failure is returned from the
// reconcile, and the agent is provisioned all the same.
func TestNodeAgentUndrainedBindingIsReportedWithoutStoppingTheAgent(t *testing.T) {
	t.Parallel()
	for _, kind := range nodeAgentTestKinds() {
		t.Run(kind.kind, func(t *testing.T) {
			t.Parallel()
			scheme := newProvisioningScheme(t)
			check := kind.newCheck("undrained", "check-uid")
			agentName := kind.agentName("undrained")
			binding := earlierNameBinding(kind, check, agentName, "check", "view",
				[]rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: agentName, Namespace: "default"}})
			denied := errors.New("rolebinding update denied")
			cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(check, binding).
				WithStatusSubresource(&fathomv1.NodeCertificateCheck{}, &fathomv1.NodeHealthCheck{}).
				WithInterceptorFuncs(interceptor.Funcs{Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
					if rb, ok := obj.(*rbacv1.RoleBinding); ok && rb.Name == agentName {
						return denied
					}
					return c.Update(ctx, obj, opts...)
				}}).Build()

			for pass := 1; pass <= 2; pass++ {
				if _, err := kind.reconcile(cl, scheme, check); !errors.Is(err, denied) {
					t.Fatalf("pass %d: Reconcile error = %v, want the failed update reported", pass, err)
				}
				assertAgentRunning(t, cl, kind, check, agentName)
			}
			role := &rbacv1.Role{}
			if err := cl.Get(context.Background(), client.ObjectKey{Namespace: "default", Name: scopedReportAccessName(agentName)}, role); err != nil || len(role.Rules) == 0 {
				t.Fatalf("the agent's report access was withdrawn: rules=%+v err=%v", role.Rules, err)
			}
		})
	}
}

func earlierNameBinding(kind nodeAgentTestKind, check client.Object, agentName, owner, role string, subjects []rbacv1.Subject) *rbacv1.RoleBinding {
	binding := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: agentName, Namespace: "default", Labels: map[string]string{"keep": "me"}},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role},
		Subjects:   subjects,
	}
	switch owner {
	case "other":
		binding.OwnerReferences = []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: "web", UID: "web-uid", Controller: ptr.To(true)}}
	case "check":
		binding.OwnerReferences = []metav1.OwnerReference{{
			APIVersion: fathomv1.GroupVersion.String(), Kind: kind.kind, Name: check.GetName(),
			UID: check.GetUID(), Controller: ptr.To(true), BlockOwnerDeletion: ptr.To(true),
		}}
	}
	return binding
}

// assertAgentRunning fails unless the check's DaemonSet exists, is controlled
// by the check, and no condition reports a collision or a withdrawn agent.
func assertAgentRunning(t *testing.T, cl client.Client, kind nodeAgentTestKind, check client.Object, agentName string) {
	t.Helper()
	ds := &appsv1.DaemonSet{}
	if err := cl.Get(context.Background(), client.ObjectKey{Namespace: "default", Name: agentName}, ds); err != nil || !metav1.IsControlledBy(ds, check) {
		t.Fatalf("the agent DaemonSet is not running: %v", err)
	}
	for _, condition := range kind.conditions(t, cl, check) {
		switch condition.Reason {
		case conditionReasonNameCollision, "RBACProvisioningFailed", "AgentRevocationFailed":
			t.Errorf("%s = %s/%s: %s", condition.Type, condition.Status, condition.Reason, condition.Message)
		}
	}
}

// TestNodeAgentCollisionBesideAnotherFailureReportsTheFailure pins how both
// kinds judge a provisioning failure. A collision and nothing else is
// NameCollision, rechecked without an error. Any other failure keeps its own
// reason and is returned, whether or not an object the check does not control
// also holds one of the agent's names.
func TestNodeAgentCollisionBesideAnotherFailureReportsTheFailure(t *testing.T) {
	t.Parallel()
	apiDown := apierrors.NewInternalError(errors.New("serviceaccount read failed"))
	noPolicyAPI := &apiMeta.NoKindMatchError{
		GroupKind:        schema.GroupKind{Group: admissionregistrationv1.GroupName, Kind: "ValidatingAdmissionPolicy"},
		SearchedVersions: []string{"v1"},
	}
	for _, kind := range nodeAgentTestKinds() {
		for _, tc := range []struct {
			name       string
			collision  bool
			failure    error // returned by the read named in failOn
			failOn     string
			wantReason string
		}{
			{name: "collision only", collision: true, wantReason: conditionReasonNameCollision},
			{name: "error only", failure: apiDown, failOn: "ServiceAccount", wantReason: "RBACProvisioningFailed"},
			{name: "collision and error", collision: true, failure: apiDown, failOn: "ServiceAccount", wantReason: "RBACProvisioningFailed"},
			{name: "collision and unavailable admission policy", collision: true, failure: noPolicyAPI, failOn: "ValidatingAdmissionPolicy", wantReason: "AdmissionPolicyProvisioningFailed"},
		} {
			t.Run(kind.kind+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				scheme := newProvisioningScheme(t)
				check := kind.newCheck("judged", "check-uid")
				agentName := kind.agentName("judged")
				objects := []client.Object{check}
				theirs := nodeAgentChildren(agentName)["DaemonSet"]
				if tc.collision {
					objects = append(objects, theirs)
				}
				cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).
					WithStatusSubresource(&fathomv1.NodeCertificateCheck{}, &fathomv1.NodeHealthCheck{}).
					WithInterceptorFuncs(interceptor.Funcs{Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						if tc.failure != nil && objectKindName(obj) == tc.failOn {
							return tc.failure
						}
						return c.Get(ctx, key, obj, opts...)
					}}).Build()

				result, err := kind.reconcile(cl, scheme, check)
				ready := apiMeta.FindStatusCondition(kind.conditions(t, cl, check), nodeCertConditionReady)
				if ready == nil || ready.Status != metav1.ConditionFalse || ready.Reason != tc.wantReason {
					t.Fatalf("Ready = %+v, want False/%s", ready, tc.wantReason)
				}
				if tc.failure == nil {
					assertCollisionRequeue(t, result, err)
				} else {
					if !errors.Is(err, tc.failure) && !errors.Is(err, errReportAuthenticityUnavailable) {
						t.Fatalf("Reconcile error = %v, want %v returned", err, tc.failure)
					}
					if !strings.Contains(ready.Message, tc.failure.Error()) {
						t.Errorf("Ready message %q does not carry the failure %q", ready.Message, tc.failure)
					}
				}
				if tc.collision {
					after := &appsv1.DaemonSet{}
					if err := cl.Get(context.Background(), client.ObjectKeyFromObject(theirs), after); err != nil || after.UID != theirs.GetUID() || len(after.OwnerReferences) != 0 {
						t.Errorf("the DaemonSet the check does not control was changed or removed: %+v, %v", after.ObjectMeta, err)
					}
				}
			})
		}
	}
}

// TestNodeAgentWithdrawalNamesWhatItLeftAlone covers a withdrawal beside
// objects of the agent's names that the check does not control. They are left
// as they are, so the status names them as left and does not say that the
// agent's DaemonSet was removed or that nothing runs.
func TestNodeAgentWithdrawalNamesWhatItLeftAlone(t *testing.T) {
	t.Parallel()
	for _, kind := range nodeAgentTestKinds() {
		// What makes the operator withdraw the agent differs by kind: a
		// specification it refuses, or RBAC it cannot provision. Only the first
		// reaches a withdrawal beside a binding under the earlier name; for
		// NodeCertificateCheck that binding is a plain collision.
		cases := []string{"DaemonSet", "nothing"}
		if kind.kind == nodeHealthKind {
			cases = append(cases, "DaemonSet and RoleBinding")
		}
		for _, present := range cases {
			t.Run(kind.kind+"/"+present, func(t *testing.T) {
				t.Parallel()
				scheme := newProvisioningScheme(t)
				check := kind.newCheck("withdrawn", "check-uid")
				agentName := kind.agentName("withdrawn")
				failure := apierrors.NewInternalError(errors.New("serviceaccount read failed"))
				if health, ok := check.(*fathomv1.NodeHealthCheck); ok {
					health.Spec.Checks = []fathomv1.NodeHealthCheckItem{{Type: fathomv1.NodeHealthCheckDiskHeadroom, Path: "/etc/shadow"}}
					failure = nil
				}
				objects := []client.Object{check}
				theirs := nodeAgentChildren(agentName)["DaemonSet"]
				left := ""
				switch present {
				case "DaemonSet":
					objects = append(objects, theirs)
					left = "DaemonSet default/" + agentName + " is not controlled by this check and was left as it is"
				case "DaemonSet and RoleBinding":
					objects = append(objects, theirs, earlierNameBinding(kind, check, agentName, "", "view",
						[]rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: agentName, Namespace: "default"}}))
					left = "RoleBinding default/" + agentName + " (its subjects include the node-agent's ServiceAccount), DaemonSet default/" + agentName +
						" are not controlled by this check and were left as they are"
				}
				cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).
					WithStatusSubresource(&fathomv1.NodeCertificateCheck{}, &fathomv1.NodeHealthCheck{}).
					WithInterceptorFuncs(interceptor.Funcs{Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						if _, ok := obj.(*corev1.ServiceAccount); ok && failure != nil {
							return failure
						}
						return c.Get(ctx, key, obj, opts...)
					}}).Build()

				if _, err := kind.reconcile(cl, scheme, check); (err != nil) != (failure != nil) {
					t.Fatalf("Reconcile error = %v", err)
				}

				conditions := kind.conditions(t, cl, check)
				for _, typ := range []string{nodeCertConditionAgentReady, nodeCertConditionCoverage, nodeHealthConditionPrivileged} {
					condition := apiMeta.FindStatusCondition(conditions, typ)
					if condition == nil {
						if typ == nodeHealthConditionPrivileged && kind.kind != nodeHealthKind {
							continue // NodeCertificateCheck has no such condition.
						}
						t.Fatalf("no %s condition", typ)
					}
					if left == "" {
						if strings.Contains(condition.Message, "left as") {
							t.Errorf("%s message %q names an object left alone although there is none", typ, condition.Message)
						}
						continue
					}
					if !strings.Contains(condition.Message, left) {
						t.Errorf("%s message %q does not say %q", typ, condition.Message, left)
					}
					if strings.Contains(condition.Message, "has been removed") || strings.Contains(condition.Message, "No agent is running") {
						t.Errorf("%s message %q says the agent is gone while an object of its name is still there", typ, condition.Message)
					}
				}
				if left != "" {
					after := &appsv1.DaemonSet{}
					if err := cl.Get(context.Background(), client.ObjectKeyFromObject(theirs), after); err != nil || after.UID != theirs.GetUID() || len(after.OwnerReferences) != 0 {
						t.Errorf("the DaemonSet the check does not control was changed or removed: %+v, %v", after.ObjectMeta, err)
					}
				}
			})
		}
	}
}
