/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

// conditionReasonNameCollision marks a node-scoped check whose node-agent
// cannot be provisioned because an object with a name the agent needs already
// exists and the check does not control it (#395).
const conditionReasonNameCollision = "NameCollision"

// nodeAgentCollisionRecheck is how often a check stopped at a name collision
// is reconciled again. The colliding object is not the check's, so nothing
// watches it for the check: without a fixed requeue, recovery after the object
// is removed would wait for an error backoff that grows to many minutes.
const nodeAgentCollisionRecheck = time.Minute

// maxLeftAloneNamesBytes is enough for one object with the longest kind, namespace
// and name, and leaves more than half of a message for the rest of its text.
const maxLeftAloneNamesBytes = 400

// nodeAgentCollisionError reports one object that has a name the check's
// node-agent needs but is not controlled by the check.
//
// An object is recognised as the check's by its controller owner reference to
// the check, matched by UID: it is what the operator writes on every object it
// creates, what garbage collection acts on, and what the revocation helpers
// already require. An object without it is never modified, bound to, run with,
// or deleted.
type nodeAgentCollisionError struct {
	Kind      string
	Namespace string
	Name      string
	OwnerKind string
	OwnerName string
	// Controller describes the object's current controller owner, or is empty
	// when it has none.
	Controller string
	// Detail says why the object is in the agent's way when its name alone
	// does not: see clearSharedAgentBindingAccess.
	Detail string
}

func (e *nodeAgentCollisionError) Error() string {
	controller := "it has no controller owner"
	if e.Controller != "" {
		controller = "it is controlled by " + e.Controller
	}
	if e.Detail != "" {
		controller += "; " + e.Detail
	}
	return fmt.Sprintf("%s %s/%s already exists and is not controlled by %s %s (%s)",
		e.Kind, e.Namespace, e.Name, e.OwnerKind, e.OwnerName, controller)
}

// newNodeAgentCollision describes found, which exists under a name owner's
// node-agent needs without being controlled by owner.
func newNodeAgentCollision(found, owner client.Object) *nodeAgentCollisionError {
	collision := &nodeAgentCollisionError{
		Kind: objectKindName(found), Namespace: found.GetNamespace(), Name: found.GetName(),
		OwnerKind: objectKindName(owner), OwnerName: owner.GetName(),
	}
	if ref := metav1.GetControllerOf(found); ref != nil {
		collision.Controller = ref.Kind + " " + ref.Name
		if ref.Kind == collision.OwnerKind && ref.Name == collision.OwnerName {
			// Same kind and name, another UID: what a deleted check of this name
			// leaves until garbage collection has removed it.
			collision.Controller += " with another UID; garbage collection removes it once that check is gone"
		}
	}
	return collision
}

// objectKindName is the Go type name of a typed API object, which for the
// kinds used here is its Kind. A typed object read from the API carries no
// TypeMeta, so the kind cannot be read from the object itself.
func objectKindName(obj client.Object) string {
	t := reflect.TypeOf(obj)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Name()
}

// nodeAgentCollisions is every collision one provisioning attempt met. Its
// text becomes the condition message, so it says what the user can do. It fits in
// maxStatusTextBytes: with long names the list of objects is cut, never the advice
// that follows it.
type nodeAgentCollisions []*nodeAgentCollisionError

func (c nodeAgentCollisions) Error() string {
	parts := make([]string, 0, len(c))
	for _, collision := range c {
		parts = append(parts, collision.Error())
	}
	advice := ". Fathom does not modify, use or delete an object the check does not control, so no node-agent runs for this check." +
		" Delete it, or give the check another name"
	for _, collision := range c {
		if collision.Detail != "" {
			advice += "; for the RoleBinding, removing the node-agent's ServiceAccount from its subjects is enough"
			break
		}
	}
	advice += "; the operator looks again every minute."
	return shortenText(strings.Join(parts, "; "), maxStatusTextBytes-len(advice)) + advice
}

func (c nodeAgentCollisions) Unwrap() []error {
	errs := make([]error, 0, len(c))
	for _, collision := range c {
		errs = append(errs, collision)
	}
	return errs
}

// logNameCollision logs a collision when it first appears or changes, not on
// every recheck: conditions is the check's status before this reconcile.
func logNameCollision(log logr.Logger, conditions []metav1.Condition, collisions nodeAgentCollisions) {
	prior := apiMeta.FindStatusCondition(conditions, checkConditionReady)
	if prior != nil && prior.Reason == conditionReasonNameCollision && prior.Message == collisions.Error() {
		return
	}
	log.Info("node-agent provisioning stopped at a name collision", "collisions", collisions.Error(), "recheckAfter", nodeAgentCollisionRecheck.String())
}

// isNameCollision reports whether err is a name collision and nothing else.
// Both node-scoped kinds judge a provisioning failure with it. A collision
// beside any other failure is not reported as a collision: the other failure
// is the one to act on, so it keeps its own reason and is returned as an
// error.
func isNameCollision(err error) bool {
	return len(collisionsIn(err)) > 0 && withoutCollisions(err) == nil
}

// collisionsIn returns the distinct collisions anywhere in err, in the order
// they were met.
func collisionsIn(err error) nodeAgentCollisions {
	var found nodeAgentCollisions
	seen := map[string]struct{}{}
	var walk func(error)
	walk = func(err error) {
		switch e := err.(type) {
		case nil:
		case *nodeAgentCollisionError:
			key := e.Kind + "/" + e.Namespace + "/" + e.Name
			if _, dup := seen[key]; !dup {
				seen[key] = struct{}{}
				found = append(found, e)
			}
		case interface{ Unwrap() []error }:
			for _, inner := range e.Unwrap() {
				walk(inner)
			}
		case interface{ Unwrap() error }:
			walk(e.Unwrap())
		}
	}
	walk(err)
	return found
}

// withoutCollisions returns what is left of err once every collision is taken
// out, or nil when nothing is. Callers apply it to the result of revoking a
// check's own agent: an object the check does not control is not the check's
// agent, so leaving it alone is not a failed revocation, but any other error
// beside it still is.
func withoutCollisions(err error) error {
	rest, _ := stripCollisions(err)
	return rest
}

// leftAlone names the objects a withdrawal met under the agent's names and did
// not touch, because the check does not control them. It is empty when there
// were none. A status message that reports a withdrawal adds it, so that it
// never says an object was removed which is still there. The list of names is cut
// at maxLeftAloneNamesBytes, so that what the message says around it stays.
func leftAlone(revoked error) string {
	collisions := collisionsIn(revoked)
	if len(collisions) == 0 {
		return ""
	}
	names := make([]string, 0, len(collisions))
	for _, collision := range collisions {
		name := fmt.Sprintf("%s %s/%s", collision.Kind, collision.Namespace, collision.Name)
		if collision.Detail != "" {
			name += " (" + collision.Detail + ")"
		}
		names = append(names, name)
	}
	list := shortenText(strings.Join(names, ", "), maxLeftAloneNamesBytes)
	if len(names) == 1 {
		return list + " is not controlled by this check and was left as it is"
	}
	return list + " are not controlled by this check and were left as they are"
}

func stripCollisions(err error) (rest error, stripped bool) {
	switch e := err.(type) {
	case nil:
		return nil, false
	case *nodeAgentCollisionError:
		return nil, true
	case interface{ Unwrap() []error }:
		var kept []error
		for _, inner := range e.Unwrap() {
			innerRest, innerStripped := stripCollisions(inner)
			stripped = stripped || innerStripped
			if innerRest != nil {
				kept = append(kept, innerRest)
			}
		}
		if !stripped {
			return err, false
		}
		return errors.Join(kept...), true
	case interface{ Unwrap() error }:
		inner := e.Unwrap()
		innerRest, innerStripped := stripCollisions(inner)
		if !innerStripped {
			return err, false
		}
		if innerRest == nil {
			return nil, true
		}
		// Keep the context the wrapper added ("<context>: <cause>").
		if context, ok := strings.CutSuffix(err.Error(), ": "+inner.Error()); ok {
			return fmt.Errorf("%s: %w", context, innerRest), true
		}
		return innerRest, true
	default:
		return err, false
	}
}

// ensureOwned creates the object at key for owner, or updates it when owner
// already controls it. An object that exists without owner as its controller
// is left exactly as found and reported as a nodeAgentCollisionError.
//
// mutate sets the desired state; creating tells it whether the object is new,
// for fields that can only be set at creation. The controller owner reference
// is set here, on both paths.
//
// The reader comes before the client, as in the revocation helpers. c may be a
// cached client; live must not be. A miss in c is not proof of
// absence: for some kinds the manager's cache holds only objects that carry
// Fathom's managed-by label, and it lags for all of them. So a create that
// finds the name taken reads the object through live before deciding whose it
// is. In the steady state that costs no extra request.
func ensureOwned[T any, PT interface {
	*T
	client.Object
}](ctx context.Context, live client.Reader, c client.Client, scheme *runtime.Scheme, owner client.Object, key client.ObjectKey, mutate func(obj PT, creating bool) error) (PT, error) {
	obj := PT(new(T))
	err := c.Get(ctx, key, obj)
	if apierrors.IsNotFound(err) {
		created := PT(new(T))
		created.SetNamespace(key.Namespace)
		created.SetName(key.Name)
		if err := mutate(created, true); err != nil {
			return nil, err
		}
		if err := controllerutil.SetControllerReference(owner, created, scheme); err != nil {
			return nil, err
		}
		err = c.Create(ctx, created)
		if err == nil {
			return created, nil
		}
		if !apierrors.IsAlreadyExists(err) {
			return nil, err
		}
		obj = PT(new(T))
		err = live.Get(ctx, key, obj)
	}
	if err != nil {
		return nil, err
	}

	if !metav1.IsControlledBy(obj, owner) {
		return nil, newNodeAgentCollision(obj, owner)
	}
	before := obj.DeepCopyObject()
	if err := mutate(obj, false); err != nil {
		return nil, err
	}
	if err := controllerutil.SetControllerReference(owner, obj, scheme); err != nil {
		return nil, err
	}
	if equality.Semantic.DeepEqual(before, obj) {
		return obj, nil
	}
	if err := c.Update(ctx, obj); err != nil {
		return nil, err
	}
	return obj, nil
}

// undrainedBindingError reports that the subjects of a RoleBinding the check
// controls under the earlier binding name could not be cleared. Provisioning
// goes on without it: the reconcile reports the error once everything else is
// done, and the agent is not withdrawn for it.
type undrainedBindingError struct {
	namespace, name string
	err             error
}

func (e *undrainedBindingError) Error() string {
	return fmt.Sprintf("clear the subjects of RoleBinding %s/%s: %v", e.namespace, e.name, e.err)
}

func (e *undrainedBindingError) Unwrap() error { return e.err }

// splitUndrainedBinding separates an undrainedBindingError, which does not
// stop provisioning, from any other error, which does.
func splitUndrainedBinding(err error) (undrained, fatal error) {
	if leftover := (*undrainedBindingError)(nil); errors.As(err, &leftover) {
		return err, nil
	}
	return nil, err
}

// provisionNodeAgentRBAC settles the RoleBinding under the earlier binding
// name (clearSharedAgentBindingAccess), provisions the check's ServiceAccount,
// and claims the names of the namespaced report-access Role and RoleBinding,
// which grant the current permissions after pod discovery. Both node-scoped
// kinds use it.
//
// Each step stops at an object that the check does not control (#395). The
// earlier binding is looked at first, before the ServiceAccount it may name is
// created, and every step runs before the DaemonSet is written. An
// undrainedBindingError is returned only after every step has run.
func provisionNodeAgentRBAC(ctx context.Context, live client.Reader, c client.Client, scheme *runtime.Scheme, owner client.Object, name string, labels map[string]string, legacyClusterRole string) error {
	undrained, err := splitUndrainedBinding(clearSharedAgentBindingAccess(ctx, live, c, owner, name, legacyClusterRole))
	if err != nil {
		return err
	}
	key := client.ObjectKey{Namespace: owner.GetNamespace(), Name: name}
	if _, err := ensureOwned(ctx, live, c, scheme, owner, key, func(sa *corev1.ServiceAccount, _ bool) error {
		sa.Labels = mergeLabels(sa.Labels, labels)
		return nil
	}); err != nil {
		return err
	}
	if err := claimScopedReportRBAC(ctx, live, c, scheme, owner, labels, name); err != nil {
		return err
	}
	return undrained
}
