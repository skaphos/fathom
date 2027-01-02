/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package declarative

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	apixv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/skaphos/fathom/internal/adapter/crdutil"
	"github.com/skaphos/fathom/pkg/adapter"
)

// Evaluate implements Evaluator for ConditionCheck. It scores a
// status.conditions[ConditionType]==ExpectedStatus predicate per object — over
// a list of managed CRs across the resolved namespaces, or, when Names is set,
// over each named singleton fetched individually.
//
// List mode: an empty result set across all namespaces -> OutcomeSkipped with
// Details["skipReason"]="NoMatchingObjects". Named mode: a NotFound name ->
// the effective Absence posture (Required default -> Fail) with the absent
// marker. Either mode: a missing condition -> AbsentCondition (default Fail);
// a status other than ExpectedStatus -> its StatusOutcomes entry, else Mismatch
// (default Fail); a passing status for an older generation -> Warn with
// WarnOnStaleGeneration. Transport and invalid-selector errors -> OutcomeError.
func (cc ConditionCheck) Evaluate(ec EvalContext) ([]adapter.CheckResult, error) {
	started := time.Now()
	absent := cc.AbsentCondition
	if absent == "" {
		absent = adapter.OutcomeFail
	}
	mismatch := cc.Mismatch
	if mismatch == "" {
		mismatch = adapter.OutcomeFail
	}

	kindRef := adapter.TargetRef{APIVersion: cc.APIVersion, Kind: cc.Kind, Name: cc.listName()}

	// Named mode branches before the selector parse: policy.LabelSelector does
	// not apply to named gets, so a malformed selector must not error a check
	// that never uses it (mirroring WorkloadCheck, which ignores it too).
	if len(cc.Names) > 0 {
		gv, err := schema.ParseGroupVersion(cc.APIVersion)
		if err != nil {
			return []adapter.CheckResult{result(ec.Family, kindRef, adapter.OutcomeError,
				fmt.Sprintf("invalid apiVersion %q: %v", cc.APIVersion, err), cc.listDetails(), started)}, nil
		}
		return cc.evaluateNamed(ec,
			schema.GroupVersionKind{Group: gv.Group, Version: cc.resolveVersion(ec, gv.Version), Kind: cc.Kind},
			absent, mismatch), nil
	}

	sel, err := policySelector(ec.Policy.LabelSelector)
	if err != nil {
		return []adapter.CheckResult{result(ec.Family, kindRef, adapter.OutcomeError,
			fmt.Sprintf("invalid label selector: %v", err), cc.listDetails(), started)}, nil
	}

	gv, err := schema.ParseGroupVersion(cc.APIVersion)
	if err != nil {
		return []adapter.CheckResult{result(ec.Family, kindRef, adapter.OutcomeError,
			fmt.Sprintf("invalid apiVersion %q: %v", cc.APIVersion, err), cc.listDetails(), started)}, nil
	}
	perCondition := cc.perCondition()
	// Resolve the served version so the list succeeds on clusters that serve only
	// a legacy version (e.g. external-secrets.io/v1beta1); falls back to gv.Version.
	listGVK := schema.GroupVersionKind{Group: gv.Group, Version: cc.resolveVersion(ec, gv.Version), Kind: cc.ListKind}

	var out []adapter.CheckResult
	namespaces := policyNamespaces(ec.Policy, cc.DefaultNamespace)
	if cc.ClusterScoped {
		namespaces = []string{""}
	}
	for _, ns := range namespaces {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(listGVK)
		before := len(out)
		err := ec.walkPages(list, func(raw client.ObjectList) error {
			page := raw.(*unstructured.UnstructuredList)
			for i := range page.Items {
				for _, one := range perCondition {
					if err := ec.appendResults(&out, one.scoreObject(ec, &page.Items[i], absent, mismatch, time.Now())); err != nil {
						return err
					}
				}
			}
			return nil
		}, func() { out = out[:before] }, client.InNamespace(ns), client.MatchingLabelsSelector{Selector: sel})
		if err != nil {
			if resourceAbsent(err) {
				return []adapter.CheckResult{cc.absentListResult(ec, kindRef, started)}, nil
			}
			return []adapter.CheckResult{result(ec.Family, kindRef, adapter.OutcomeError, fmt.Sprintf("failed to list %s in %s: %v", cc.Kind, namespaceScope(ns), err), cc.listDetails(), started)}, nil
		}
	}
	if len(out) == 0 {
		c := skippedResult(ec.Family, kindRef, fmt.Sprintf("no %s objects matched", cc.Kind), "NoMatchingObjects")
		for k, v := range cc.listDetails() {
			c.Details[k] = v
		}
		return []adapter.CheckResult{c}, nil
	}
	return out, nil
}

// perCondition returns one single-condition check per scored condition type.
func (cc ConditionCheck) perCondition() []ConditionCheck {
	if len(cc.ConditionTypes) == 0 {
		return []ConditionCheck{cc}
	}
	out := make([]ConditionCheck, len(cc.ConditionTypes))
	for i, conditionType := range cc.ConditionTypes {
		out[i] = cc
		out[i].ConditionType, out[i].ConditionTypes = conditionType, nil
	}
	return out
}

func resourceAbsent(err error) bool {
	return crdutil.APINotServed(err)
}

func (cc ConditionCheck) absentListResult(ec EvalContext, ref adapter.TargetRef, started time.Time) adapter.CheckResult {
	details := cc.listDetails()
	details = adapter.MarkAbsent(details)
	return result(ec.Family, ref, absenceOutcome(effectiveAbsence(cc.Absence, ec.DefaultPosture)),
		fmt.Sprintf("%s API is not installed", cc.Kind), details, started)
}

// evaluateNamed is the named (get-by-name) mode: each entry in Names is
// fetched and scored individually. A NotFound name is a verdict — the
// effective Absence posture (Required, the default -> Fail; Optional ->
// Skipped) tagged with the adapter.DetailAbsent marker (SKA-526) — never the
// list mode's NoMatchingObjects skip, because a named singleton's existence is
// itself the check (e.g. an aggregated APIService). policy.LabelSelector is
// intentionally not applied to named gets.
func (cc ConditionCheck) evaluateNamed(ec EvalContext, gvk schema.GroupVersionKind, absent, mismatch adapter.Outcome) []adapter.CheckResult {
	namespace := ""
	if !cc.ClusterScoped {
		namespace = firstNamespace(ec.Policy, cc.DefaultNamespace)
	}
	out := make([]adapter.CheckResult, 0, len(cc.Names))
	for _, name := range cc.Names {
		started := time.Now()
		ref := adapter.TargetRef{APIVersion: cc.APIVersion, Kind: cc.Kind, Namespace: namespace, Name: name}

		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(gvk)
		if err := ec.Client.Get(ec.Ctx, types.NamespacedName{Namespace: namespace, Name: name}, obj); err != nil {
			if resourceAbsent(err) || apierrors.IsNotFound(err) {
				o := absenceOutcome(effectiveAbsence(cc.Absence, ec.DefaultPosture))
				out = append(out, result(ec.Family, ref, o,
					fmt.Sprintf("%s %s not found", cc.Kind, name),
					adapter.MarkAbsent(map[string]string{"conditionType": cc.ConditionType}), started))
				continue
			}
			out = append(out, result(ec.Family, ref, adapter.OutcomeError,
				fmt.Sprintf("failed to read %s %s: %v", cc.Kind, name, err), map[string]string{"conditionType": cc.ConditionType}, started))
			continue
		}
		out = append(out, cc.scoreObject(ec, obj, absent, mismatch, started))
	}
	return out
}

// resolveVersion returns the CR version to list. When VersionCRD is set it uses
// the CRD's preferred served version among SupportedVersions -- matching the
// crd-established check -- and falls back to the given default when the CRD is
// absent, unreadable, or serves no supported version. This preserves the
// hand-written adapter's behavior of listing whichever version the cluster
// actually serves.
func (cc ConditionCheck) resolveVersion(ec EvalContext, fallback string) string {
	if cc.VersionCRD == "" {
		return fallback
	}
	var crd apixv1.CustomResourceDefinition
	if err := ec.Client.Get(ec.Ctx, types.NamespacedName{Name: cc.VersionCRD}, &crd); err != nil {
		return fallback
	}
	if v, ok := crdutil.PreferredServedVersion(&crd, cc.SupportedVersions); ok {
		return v
	}
	return fallback
}

// listDetails returns the Details carried by list-level results (invalid
// input, list failure, no-matching-objects): the conditionType, so two
// ConditionChecks over the same kind (e.g. Gateway Accepted vs Programmed)
// stay distinguishable in a HealthReport. Nil when no condition type is set.
func (cc ConditionCheck) listDetails() map[string]string {
	if len(cc.ConditionTypes) > 0 {
		return map[string]string{"conditionType": strings.Join(cc.ConditionTypes, ",")}
	}
	if cc.ConditionType == "" {
		return nil
	}
	return map[string]string{"conditionType": cc.ConditionType}
}

// policySelector converts a family policy's LabelSelector to a labels.Selector,
// honoring the FamilyPolicy contract that a nil selector means "no label-based
// narrowing" (match everything). metav1.LabelSelectorAsSelector maps nil to
// labels.Nothing() — which would silently match zero managed resources when an
// AddonCheck enables a family without a labelSelector — so a nil is mapped to
// labels.Everything() here, matching ClusterHealth's selectorFromSpec.
func policySelector(sel *metav1.LabelSelector) (labels.Selector, error) {
	if sel == nil {
		return labels.Everything(), nil
	}
	return metav1.LabelSelectorAsSelector(sel)
}

// listName is the stable placeholder Name for list-level results, defaulting to
// the singular Kind when ListName is unset.
func (cc ConditionCheck) listName() string {
	if cc.ListName != "" {
		return cc.ListName
	}
	return cc.Kind
}

// scoreObject evaluates the configured condition on one object. started marks
// the beginning of the work this result's Duration should cover: a fresh
// timestamp in list mode (the fetch is already accounted for once, across the
// whole list), or the per-name Get's start in named mode, so the Duration
// reflects the full get+evaluate work for that object.
func (cc ConditionCheck) scoreObject(ec EvalContext, obj *unstructured.Unstructured, absent, mismatch adapter.Outcome, started time.Time) adapter.CheckResult {
	ref := adapter.TargetRef{
		APIVersion: cc.APIVersion,
		Kind:       cc.Kind,
		Namespace:  obj.GetNamespace(),
		Name:       obj.GetName(),
	}
	details := map[string]string{"conditionType": cc.ConditionType}

	condition, found := findCondition(obj, cc.ConditionType)
	if !found {
		return result(ec.Family, ref, absent,
			fmt.Sprintf("%s condition %s is absent", cc.Kind, cc.ConditionType), details, started)
	}
	status, _, _ := unstructured.NestedString(condition, "status")
	details["status"] = status
	if status != cc.ExpectedStatus {
		if o, ok := cc.StatusOutcomes[status]; ok {
			mismatch = o
		}
		if mismatch != adapter.OutcomePass {
			details["expectedStatus"] = cc.ExpectedStatus
			return result(ec.Family, ref, mismatch,
				fmt.Sprintf("%s condition %s is %q, want %q", cc.Kind, cc.ConditionType, status, cc.ExpectedStatus), details, started)
		}
	}
	if cc.WarnOnStaleGeneration {
		observed, set, _ := unstructured.NestedInt64(condition, "observedGeneration")
		if generation := obj.GetGeneration(); set && observed < generation {
			details[adapter.DetailStaleness] = adapter.StaleObservedGeneration
			if reason, _, _ := unstructured.NestedString(condition, "reason"); reason != "" {
				details["reason"] = reason
			}
			details["observedGeneration"] = strconv.FormatInt(observed, 10)
			details["generation"] = strconv.FormatInt(generation, 10)
			return result(ec.Family, ref, adapter.OutcomeWarn,
				fmt.Sprintf("%s condition %s was reported for generation %d, but the object is at %d", cc.Kind, cc.ConditionType, observed, generation), details, started)
		}
	}
	return result(ec.Family, ref, adapter.OutcomePass,
		fmt.Sprintf("%s condition %s is %s", cc.Kind, cc.ConditionType, status), details, started)
}

// findCondition returns the status.conditions entry of type condType from an
// unstructured object. The second return is false when the condition is absent.
func findCondition(obj *unstructured.Unstructured, condType string) (map[string]any, bool) {
	conditions, found, err := unstructured.NestedSlice(obj.Object, "status", "conditions")
	if err != nil || !found {
		return nil, false
	}
	for _, raw := range conditions {
		cond, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		ctype, _, _ := unstructured.NestedString(cond, "type")
		if ctype != condType {
			continue
		}
		return cond, true
	}
	return nil, false
}
