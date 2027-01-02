/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const scopedReportAccessSuffix = "-report-access"

func scopedReportAccessName(serviceAccount string) string {
	if len(serviceAccount)+len(scopedReportAccessSuffix) <= 253 {
		return serviceAccount + scopedReportAccessSuffix
	}
	sum := sha256.Sum256([]byte(serviceAccount))
	return "fathom-report-access-" + hex.EncodeToString(sum[:])[:32]
}

// clearScopedReportAccess revokes an existing check-owned Role without
// creating RBAC for a check that never provisioned an agent. reader must be
// uncached: absence from a label-filtered cache is not proof that access has
// already been revoked. Writes remain on c. A Role of that name the check does
// not control is not the check's grant: it is left alone and returned as a
// nodeAgentCollisionError.
func clearScopedReportAccess(ctx context.Context, reader client.Reader, c client.Client, owner client.Object, serviceAccount string) error {
	role := &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: scopedReportAccessName(serviceAccount), Namespace: owner.GetNamespace()}}
	if err := reader.Get(ctx, client.ObjectKeyFromObject(role), role); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !metav1.IsControlledBy(role, owner) {
		return newNodeAgentCollision(role, owner)
	}
	if len(role.Rules) == 0 {
		return nil
	}
	role.Rules = nil
	return c.Update(ctx, role)
}

// clearSharedAgentBindingAccess takes away what a RoleBinding under the
// earlier binding name grants the agent. Current reconciliation uses the
// per-check report-access RoleBinding for all ConfigMap access, so a binding
// under the earlier name has no use left, whatever role it refers to. reader
// must be uncached because such bindings can predate the manager cache's label.
//
//   - The check controls the binding: its subjects are cleared, without
//     deleting it or changing what it refers to. A failed update of a binding
//     to the legacy shared ClusterRole is returned as it is, and stops
//     provisioning. For a binding to any other role it is returned as an
//     undrainedBindingError, which does not.
//   - The check does not control it, and it names the agent's ServiceAccount
//     (bindingNamesServiceAccount): the binding is left unmodified and returned
//     as a nodeAgentCollisionError. The agent would otherwise run with access
//     the operator did not give it and cannot take away.
//   - The check does not control it, and it does not name the agent's
//     ServiceAccount: it is left alone and is not in the agent's way.
func clearSharedAgentBindingAccess(ctx context.Context, reader client.Reader, c client.Client, owner client.Object, serviceAccount, expectedClusterRole string) error {
	binding := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: serviceAccount, Namespace: owner.GetNamespace()}}
	if err := reader.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !metav1.IsControlledBy(binding, owner) {
		if !bindingNamesServiceAccount(binding, serviceAccount) {
			return nil
		}
		collision := newNodeAgentCollision(binding, owner)
		collision.Detail = "its subjects include the node-agent's ServiceAccount"
		return collision
	}
	if len(binding.Subjects) == 0 {
		return nil
	}
	binding.Subjects = nil
	err := c.Update(ctx, binding)
	legacy := rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: expectedClusterRole}
	if err != nil && binding.RoleRef != legacy {
		return &undrainedBindingError{namespace: binding.Namespace, name: binding.Name, err: err}
	}
	return err
}

// bindingNamesServiceAccount reports whether one of the binding's subjects
// covers the ServiceAccount of that name in the binding's namespace. It
// follows how the RBAC authorizer matches a subject to a ServiceAccount's
// identity, and counts every subject that matches:
//
//   - a ServiceAccount subject of that name, in the binding's namespace or with
//     no namespace, which a RoleBinding reads as its own;
//   - a User subject that is the account's user name,
//     system:serviceaccount:<namespace>:<name>;
//   - a Group subject that every such account belongs to:
//     system:serviceaccounts:<namespace>, system:serviceaccounts and
//     system:authenticated.
//
// A subject of an unrecognised kind or API group counts as well: when in
// doubt, the binding is reported rather than ignored.
func bindingNamesServiceAccount(binding *rbacv1.RoleBinding, serviceAccount string) bool {
	namespace := binding.Namespace
	for _, subject := range binding.Subjects {
		switch {
		case subject.Kind == rbacv1.ServiceAccountKind && subject.APIGroup == "":
			if subject.Name == serviceAccount && (subject.Namespace == "" || subject.Namespace == namespace) {
				return true
			}
		case subject.Kind == rbacv1.UserKind && (subject.APIGroup == "" || subject.APIGroup == rbacv1.GroupName):
			if subject.Name == "system:serviceaccount:"+namespace+":"+serviceAccount {
				return true
			}
		case subject.Kind == rbacv1.GroupKind && (subject.APIGroup == "" || subject.APIGroup == rbacv1.GroupName):
			switch subject.Name {
			case "system:serviceaccounts:" + namespace, "system:serviceaccounts", "system:authenticated":
				return true
			}
		default:
			return true
		}
	}
	return false
}

// clearNodeAgentAccess independently revokes the agent's per-check
// create/get/update access and legacy shared grant, returning every failure so
// callers can report partial cleanup honestly. reader must be uncached; a
// filtered-cache miss cannot establish that either grant is absent.
func clearNodeAgentAccess(ctx context.Context, reader client.Reader, c client.Client, owner client.Object, serviceAccount, expectedClusterRole string) error {
	return errors.Join(
		clearScopedReportAccess(ctx, reader, c, owner, serviceAccount),
		clearSharedAgentBindingAccess(ctx, reader, c, owner, serviceAccount, expectedClusterRole),
	)
}

// deleteOwnedNodeAgentDaemonSet removes only the DaemonSet controlled by the
// check. Preconditions bind the delete to the object that passed the ownership
// check, so a same-name replacement cannot be deleted between Get and Delete.
// reader must be uncached because an old or relabeled DaemonSet may be hidden
// from the manager cache while it is still running.
func deleteOwnedNodeAgentDaemonSet(ctx context.Context, reader client.Reader, c client.Client, owner client.Object, name string) error {
	ds := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: owner.GetNamespace()}}
	if err := reader.Get(ctx, client.ObjectKeyFromObject(ds), ds); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !metav1.IsControlledBy(ds, owner) {
		return newNodeAgentCollision(ds, owner)
	}
	return client.IgnoreNotFound(c.Delete(ctx, ds, client.Preconditions{
		UID:             &ds.UID,
		ResourceVersion: &ds.ResourceVersion,
	}))
}

func activeAgentReportNames(ctx context.Context, reader client.Reader, namespace string, labels map[string]string, ds *appsv1.DaemonSet, reportName func(string) string) ([]string, error) {
	var pods corev1.PodList
	if err := reader.List(ctx, &pods, client.InNamespace(namespace), client.MatchingLabels(labels)); err != nil {
		return nil, err
	}

	nameSet := make(map[string]struct{}, len(pods.Items))
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.DeletionTimestamp != nil || !metav1.IsControlledBy(pod, ds) || pod.Spec.NodeName == "" {
			continue
		}
		nameSet[reportName(pod.Spec.NodeName)] = struct{}{}
	}
	names := make([]string, 0, len(nameSet))
	for name := range nameSet {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

// ensureScopedReportRBAC grants a check's agent ConfigMap create access in its
// namespace and get/update only on reports for its current pods. The create
// rule has no resourceNames because Kubernetes RBAC cannot restrict create by
// resourceNames. An empty fleet omits the named read/update rule: an empty
// resourceNames list would otherwise match every ConfigMap.
//
// A Role or RoleBinding of the expected name that owner does not control is
// left as found and returned as a nodeAgentCollisionError. reader must be
// uncached (see ensureOwned).
func ensureScopedReportRBAC(ctx context.Context, reader client.Reader, c client.Client, scheme *runtime.Scheme, owner client.Object, labels map[string]string, serviceAccount string, reportNames []string) error {
	return applyScopedReportRBAC(ctx, reader, c, scheme, owner, labels, serviceAccount, reportNames, true)
}

// claimScopedReportRBAC makes sure the report-access Role and RoleBinding
// names are owner's before any agent is started: it creates them when absent,
// with the create rule only, and leaves an existing pair of owner's exactly as
// it is for ensureScopedReportRBAC to converge once the fleet is known.
// Provisioning runs it before the DaemonSet, so a collision on either name
// stops the check before a pod exists.
func claimScopedReportRBAC(ctx context.Context, reader client.Reader, c client.Client, scheme *runtime.Scheme, owner client.Object, labels map[string]string, serviceAccount string) error {
	return applyScopedReportRBAC(ctx, reader, c, scheme, owner, labels, serviceAccount, nil, false)
}

func applyScopedReportRBAC(ctx context.Context, reader client.Reader, c client.Client, scheme *runtime.Scheme, owner client.Object, labels map[string]string, serviceAccount string, reportNames []string, converge bool) error {
	key := client.ObjectKey{Namespace: owner.GetNamespace(), Name: scopedReportAccessName(serviceAccount)}
	if _, err := ensureOwned(ctx, reader, c, scheme, owner, key, func(role *rbacv1.Role, creating bool) error {
		if !creating && !converge {
			return nil
		}
		role.Labels = mergeLabels(role.Labels, labels)
		role.Rules = []rbacv1.PolicyRule{{
			APIGroups: []string{""},
			Resources: []string{"configmaps"},
			Verbs:     []string{"create"},
		}}
		if len(reportNames) > 0 {
			role.Rules = append(role.Rules, rbacv1.PolicyRule{
				APIGroups:     []string{""},
				Resources:     []string{"configmaps"},
				ResourceNames: append([]string(nil), reportNames...),
				Verbs:         []string{"get", "update"},
			})
		}
		return nil
	}); err != nil {
		return err
	}

	_, err := ensureOwned(ctx, reader, c, scheme, owner, key, func(binding *rbacv1.RoleBinding, creating bool) error {
		if creating {
			binding.RoleRef = rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: key.Name}
		} else if binding.RoleRef.APIGroup != rbacv1.GroupName || binding.RoleRef.Kind != "Role" || binding.RoleRef.Name != key.Name {
			return fmt.Errorf("rolebinding %s/%s has immutable roleRef %s/%s, want Role/%s", binding.Namespace, binding.Name, binding.RoleRef.Kind, binding.RoleRef.Name, key.Name)
		}
		if !creating && !converge {
			return nil
		}
		binding.Labels = mergeLabels(binding.Labels, labels)
		binding.Subjects = []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: serviceAccount, Namespace: owner.GetNamespace()}}
		return nil
	})
	return err
}
