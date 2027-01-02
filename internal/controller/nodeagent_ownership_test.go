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
	"testing"

	"github.com/go-logr/logr/funcr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8sscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	"github.com/skaphos/fathom/internal/nodecert"
)

func labelServiceAccount(labels map[string]string) func(*corev1.ServiceAccount, bool) error {
	return func(sa *corev1.ServiceAccount, _ bool) error {
		sa.Labels = mergeLabels(sa.Labels, labels)
		return nil
	}
}

func TestEnsureOwnedCreatesThenLeavesAConvergedObjectAlone(t *testing.T) {
	t.Parallel()
	scheme := newProvisioningScheme(t)
	owner := &fathomv1.NodeCertificateCheck{ObjectMeta: metav1.ObjectMeta{Name: "owner", Namespace: "ns", UID: "owner-uid"}}
	var updates int
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(owner).
		WithInterceptorFuncs(interceptor.Funcs{Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			updates++
			return c.Update(ctx, obj, opts...)
		}}).Build()
	key := client.ObjectKey{Namespace: "ns", Name: "agent"}

	created, err := ensureOwned(context.Background(), c, c, scheme, owner, key, labelServiceAccount(map[string]string{"a": "1"}))
	if err != nil {
		t.Fatal(err)
	}
	ref := metav1.GetControllerOf(created)
	if ref == nil || ref.UID != owner.UID || ref.BlockOwnerDeletion == nil || !*ref.BlockOwnerDeletion {
		t.Fatalf("created object's controller owner reference = %+v, want the owner with blockOwnerDeletion", ref)
	}

	if _, err := ensureOwned(context.Background(), c, c, scheme, owner, key, labelServiceAccount(map[string]string{"a": "1"})); err != nil {
		t.Fatal(err)
	}
	if updates != 0 {
		t.Fatalf("a converged object was written %d time(s)", updates)
	}

	updated, err := ensureOwned(context.Background(), c, c, scheme, owner, key, labelServiceAccount(map[string]string{"a": "2"}))
	if err != nil {
		t.Fatal(err)
	}
	if updates != 1 || updated.Labels["a"] != "2" || updated.UID != created.UID {
		t.Fatalf("drift was not repaired in place: updates=%d labels=%v uid %q→%q", updates, updated.Labels, created.UID, updated.UID)
	}
}

// TestEnsureOwnedDecidesFromTheAPIServerWhenTheCacheMisses covers the read the
// manager cache cannot answer: it holds only labeled objects for some kinds,
// so a miss does not mean the name is free.
func TestEnsureOwnedDecidesFromTheAPIServerWhenTheCacheMisses(t *testing.T) {
	t.Parallel()
	scheme := newProvisioningScheme(t)
	owner := &fathomv1.NodeCertificateCheck{ObjectMeta: metav1.ObjectMeta{Name: "owner", Namespace: "ns", UID: "owner-uid"}}
	key := client.ObjectKey{Namespace: "ns", Name: "agent"}
	blind := func(live client.WithWatch) client.Client {
		return interceptor.NewClient(live, interceptor.Funcs{Get: func(_ context.Context, _ client.WithWatch, key client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
			return apierrors.NewNotFound(schema.GroupResource{Resource: "serviceaccounts"}, key.Name)
		}})
	}

	t.Run("an object of somebody else is a collision and is not written", func(t *testing.T) {
		t.Parallel()
		theirs := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace, UID: "theirs"}}
		// A copy: Build writes to the objects it is given, and the two subtests
		// run in parallel.
		owner := owner.DeepCopy()
		live := fake.NewClientBuilder().WithScheme(scheme).WithObjects(owner, theirs).Build()
		_, err := ensureOwned(context.Background(), live, blind(live), scheme, owner, key, labelServiceAccount(map[string]string{"a": "1"}))
		var collision *nodeAgentCollisionError
		if !errors.As(err, &collision) || collision.Kind != "ServiceAccount" || collision.Name != key.Name || collision.Controller != "" {
			t.Fatalf("error = %v, want a ServiceAccount collision with no controller", err)
		}
		got := &corev1.ServiceAccount{}
		if err := live.Get(context.Background(), key, got); err != nil {
			t.Fatal(err)
		}
		if len(got.Labels) != 0 || len(got.OwnerReferences) != 0 {
			t.Fatalf("the object was written: %+v", got.ObjectMeta)
		}
	})

	t.Run("the owner's own object is converged in place", func(t *testing.T) {
		t.Parallel()
		ours := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
			Name: key.Name, Namespace: key.Namespace, UID: "ours",
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: fathomv1.GroupVersion.String(), Kind: nodecert.KindNodeCertificateCheck,
				Name: owner.Name, UID: owner.UID, Controller: ptr.To(true), BlockOwnerDeletion: ptr.To(true),
			}},
		}}
		owner := owner.DeepCopy()
		live := fake.NewClientBuilder().WithScheme(scheme).WithObjects(owner, ours).Build()
		got, err := ensureOwned(context.Background(), live, blind(live), scheme, owner, key, labelServiceAccount(map[string]string{"a": "1"}))
		if err != nil {
			t.Fatal(err)
		}
		if got.UID != "ours" || got.Labels["a"] != "1" {
			t.Fatalf("the owner's object was not converged in place: %+v", got.ObjectMeta)
		}
	})
}

func TestNodeAgentCollisionSaysWhoControlsTheObject(t *testing.T) {
	t.Parallel()
	owner := &fathomv1.NodeHealthCheck{ObjectMeta: metav1.ObjectMeta{Name: "disk", Namespace: "ns", UID: "new"}}
	for name, tc := range map[string]struct {
		owners []metav1.OwnerReference
		want   string
	}{
		"nobody": {want: "it has no controller owner"},
		"another object": {
			owners: []metav1.OwnerReference{{Kind: "Deployment", Name: "web", UID: "d", Controller: ptr.To(true)}},
			want:   "it is controlled by Deployment web)",
		},
		"an earlier check of the same name": {
			owners: []metav1.OwnerReference{{Kind: "NodeHealthCheck", Name: "disk", UID: "old", Controller: ptr.To(true)}},
			want:   "it is controlled by NodeHealthCheck disk with another UID",
		},
	} {
		found := &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: "disk-node-health-agent-report-access", Namespace: "ns", OwnerReferences: tc.owners}}
		got := newNodeAgentCollision(found, owner).Error()
		if !strings.HasPrefix(got, "Role ns/disk-node-health-agent-report-access already exists and is not controlled by NodeHealthCheck disk (") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: message = %q, want it to say %q", name, got, tc.want)
		}
	}
}

// TestWithoutCollisionsKeepsEveryOtherFailure pins the distinction the
// collision path relies on: a refusal to touch a foreign object is not a
// failed revocation, but a real failure next to it must not be dropped.
func TestWithoutCollisionsKeepsEveryOtherFailure(t *testing.T) {
	t.Parallel()
	collision := &nodeAgentCollisionError{Kind: "DaemonSet", Namespace: "ns", Name: "agent"}
	denied := errors.New("role update denied")

	onlyCollisions := errors.Join(
		fmt.Errorf("clear access: %w", errors.Join(collision, nil)),
		fmt.Errorf("delete DaemonSet: %w", collision),
	)
	if rest := withoutCollisions(onlyCollisions); rest != nil {
		t.Fatalf("withoutCollisions(collisions only) = %v, want nil", rest)
	}
	if got := collisionsIn(onlyCollisions); len(got) != 1 {
		t.Fatalf("collisionsIn = %v, want the one object once", got)
	}

	mixed := errors.Join(
		fmt.Errorf("clear access: %w", errors.Join(denied, collision)),
		fmt.Errorf("delete DaemonSet: %w", collision),
	)
	rest := withoutCollisions(mixed)
	if !errors.Is(rest, denied) || isNameCollision(rest) {
		t.Fatalf("withoutCollisions(mixed) = %v, want only %v", rest, denied)
	}
	if rest.Error() != "clear access: role update denied" {
		t.Fatalf("withoutCollisions(mixed) = %q, want the wrapper's context kept", rest)
	}
	if rest := withoutCollisions(denied); !errors.Is(rest, denied) {
		t.Fatalf("withoutCollisions(no collision) = %v, want the error unchanged", rest)
	}
	if withoutCollisions(nil) != nil || isNameCollision(nil) {
		t.Fatal("nil is neither a collision nor a failure")
	}
}

// TestLogNameCollisionLogsATransitionOnce pins that a collision is logged when
// it appears and when it changes, not on every recheck.
func TestLogNameCollisionLogsATransitionOnce(t *testing.T) {
	t.Parallel()
	var lines int
	log := funcr.New(func(_, _ string) { lines++ }, funcr.Options{})
	first := nodeAgentCollisions{{Kind: "ServiceAccount", Namespace: "ns", Name: "agent", OwnerKind: "NodeHealthCheck", OwnerName: "disk"}}
	both := append(nodeAgentCollisions{}, first[0], &nodeAgentCollisionError{Kind: "DaemonSet", Namespace: "ns", Name: "agent", OwnerKind: "NodeHealthCheck", OwnerName: "disk"})
	recorded := func(c nodeAgentCollisions) []metav1.Condition {
		return []metav1.Condition{{Type: checkConditionReady, Status: metav1.ConditionFalse, Reason: conditionReasonNameCollision, Message: c.Error()}}
	}

	logNameCollision(log, nil, first)
	logNameCollision(log, recorded(first), first)
	logNameCollision(log, recorded(first), first)
	if lines != 1 {
		t.Fatalf("an unchanged collision was logged %d time(s) over three reconciles, want 1", lines)
	}
	logNameCollision(log, recorded(first), both)
	if lines != 2 {
		t.Fatalf("a changed collision was not logged: %d line(s)", lines)
	}
}

// The manager cache holds DaemonSets, RoleBindings and NetworkPolicies only
// when they carry Fathom's managed-by label, so an unlabeled object with the
// agent's name is invisible to the cached read. Against a real API server the
// create is then refused, and the decision has to come from an uncached read.
var _ = DescribeTable("node-agent ownership through the filtered manager cache",
	func(owned bool) {
		namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "node-agent-owned-"}}
		Expect(k8sClient.Create(ctx, namespace)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, namespace))).To(Succeed()) })

		check := &fathomv1.NodeCertificateCheck{ObjectMeta: metav1.ObjectMeta{Name: "hidden", Namespace: namespace.Name}}
		Expect(k8sClient.Create(ctx, check)).To(Succeed())

		var owner client.Object
		if owned {
			owner = check
		}
		existing := unlabeledNodeAgentDaemonSet(owner, agentResourceName(check))
		existing.Namespace = namespace.Name
		Expect(k8sClient.Create(ctx, existing)).To(Succeed())

		cachedClient, stopCache := newFilteredNodeAgentClient()
		DeferCleanup(stopCache)
		Expect(cachedClient.Get(ctx, client.ObjectKeyFromObject(existing), &appsv1.DaemonSet{})).To(MatchError(apierrors.IsNotFound, "be NotFound"))

		got, err := ensureOwned(ctx, k8sClient, cachedClient, k8sscheme.Scheme, check, client.ObjectKeyFromObject(existing),
			func(ds *appsv1.DaemonSet, creating bool) error {
				ds.Labels = mergeLabels(ds.Labels, agentLabels(check))
				if creating {
					// A valid object, so the API server answers that the name is
					// taken instead of rejecting the request for its content.
					ds.Spec = unlabeledNodeAgentDaemonSet(nil, existing.Name).Spec
				}
				return nil
			})

		stored := &appsv1.DaemonSet{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(existing), stored)).To(Succeed())
		Expect(stored.UID).To(Equal(existing.UID))
		if owned {
			Expect(err).NotTo(HaveOccurred())
			Expect(got.UID).To(Equal(existing.UID))
			Expect(stored.Labels).To(HaveKeyWithValue(nodecert.LabelManagedBy, nodecert.ManagedByValue))
			return
		}
		var collision *nodeAgentCollisionError
		Expect(errors.As(err, &collision)).To(BeTrue(), "error = %v", err)
		Expect(collision.Kind).To(Equal("DaemonSet"))
		Expect(stored.Labels).To(BeEmpty())
		Expect(stored.OwnerReferences).To(BeEmpty())
		Expect(stored.ResourceVersion).To(Equal(existing.ResourceVersion))
	},
	Entry("an object the check does not control is a collision and is left as found", false),
	Entry("the check's own object that lost its labels is repaired in place", true),
)
