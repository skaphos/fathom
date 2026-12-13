/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package v1_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/yaml"

	fathomv1 "github.com/skaphos/fathom/api/v1"
)

// TestGeneratedCRDsEmbedCadenceFloors pins the generated CRD schemas to the
// MinCheckInterval/MinCheckTimeout constants. The CEL markers on the spec
// types spell the floors as string literals, and the controllers clamp with
// the constants — this test is what keeps the two from drifting apart.
func TestGeneratedCRDsEmbedCadenceFloors(t *testing.T) {
	wantRules := []string{
		fmt.Sprintf("duration(self.interval) >= duration('%s')", fathomv1.MinCheckInterval),
		fmt.Sprintf("duration(self.timeout) >= duration('%s')", fathomv1.MinCheckTimeout),
	}
	crds := []string{
		"fathom.skaphos.io_addonchecks.yaml",
		"fathom.skaphos.io_nodecertificatechecks.yaml",
		"fathom.skaphos.io_nodehealthchecks.yaml",
	}
	for _, name := range crds {
		path := filepath.Join("..", "..", "config", "crd", "bases", name)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read generated CRD %s: %v", path, err)
		}
		var crd apiextensionsv1.CustomResourceDefinition
		if err := yaml.Unmarshal(raw, &crd); err != nil {
			t.Fatalf("decode %s: %v", name, err)
		}
		specRules := specValidationRules(t, &crd)
		for _, want := range wantRules {
			found := false
			for _, rule := range specRules {
				if strings.Contains(rule, want) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("%s: no spec-level validation rule contains %q; "+
					"either the CEL marker drifted from the api/v1 constants "+
					"or `task manifests` was not re-run (rules: %q)", name, want, specRules)
			}
		}
	}
}

// TestGeneratedCRDsDeclareTheFathomCategory pins FR-027: one listing command
// must surface every health-intent kind. A category on some kinds and not
// others is worse than none at all — `kubectl get fathom` would return a
// partial answer that looks complete.
//
// Definitions and bindings are catalog/authorization objects, not health intent,
// and are excluded from the category. HealthReport is excluded on purpose. Reports are evidence, retained
// HistoryLimit-deep per check, so including them would bury the checks the
// grouping exists to surface. The exclusion is asserted too, so flipping it
// has to be a deliberate edit rather than a side effect of adding a marker.
func TestGeneratedCRDsDeclareTheFathomCategory(t *testing.T) {
	const category = "fathom"
	tests := map[string]bool{
		"fathom.skaphos.io_addondefinitions.yaml":        false,
		"fathom.skaphos.io_addondefinitionbindings.yaml": false,
		"fathom.skaphos.io_addonchecks.yaml":             true,
		"fathom.skaphos.io_healthchecks.yaml":            true,
		"fathom.skaphos.io_clusterhealths.yaml":          true,
		"fathom.skaphos.io_nodecertificatechecks.yaml":   true,
		"fathom.skaphos.io_nodehealthchecks.yaml":        true,
		"fathom.skaphos.io_dnschecks.yaml":               true,
		"fathom.skaphos.io_healthreports.yaml":           false,
	}
	for name, want := range tests {
		path := filepath.Join("..", "..", "config", "crd", "bases", name)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read generated CRD %s: %v", path, err)
		}
		var crd apiextensionsv1.CustomResourceDefinition
		if err := yaml.Unmarshal(raw, &crd); err != nil {
			t.Fatalf("decode %s: %v", name, err)
		}
		got := slices.Contains(crd.Spec.Names.Categories, category)
		switch {
		case want && !got:
			t.Errorf("%s: missing the %q category (categories: %v); "+
				"either the marker was dropped or `task manifests` was not re-run. "+
				"A partial category makes `kubectl get %s` a misleading answer",
				name, category, crd.Spec.Names.Categories, category)
		case !want && got:
			t.Errorf("%s: unexpectedly carries the %q category. Reports are "+
				"evidence, not health intent; including them buries the checks "+
				"`kubectl get %s` exists to surface", name, category, category)
		}
	}
}

// TestEveryGeneratedCRDIsCategorised fails when a new kind is added without a
// deliberate choice about the category. The map above is the decision record;
// this asserts nothing escapes it.
func TestEveryGeneratedCRDIsCategorised(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join("..", "..", "config", "crd", "bases"))
	if err != nil {
		t.Fatalf("read CRD bases: %v", err)
	}
	known := map[string]bool{
		"fathom.skaphos.io_addondefinitions.yaml":        true,
		"fathom.skaphos.io_addondefinitionbindings.yaml": true,
		"fathom.skaphos.io_addonchecks.yaml":             true,
		"fathom.skaphos.io_healthchecks.yaml":            true,
		"fathom.skaphos.io_clusterhealths.yaml":          true,
		"fathom.skaphos.io_nodecertificatechecks.yaml":   true,
		"fathom.skaphos.io_nodehealthchecks.yaml":        true,
		"fathom.skaphos.io_dnschecks.yaml":               true,
		"fathom.skaphos.io_healthreports.yaml":           true,
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		if !known[entry.Name()] {
			t.Errorf("%s is a new CRD with no recorded category decision; add it to "+
				"TestGeneratedCRDsDeclareTheFathomCategory with an explicit true/false",
				entry.Name())
		}
	}
}

// specValidationRules returns the x-kubernetes-validations rule expressions
// attached to .spec of the CRD's single served version.
func specValidationRules(t *testing.T, crd *apiextensionsv1.CustomResourceDefinition) []string {
	t.Helper()
	if len(crd.Spec.Versions) != 1 {
		t.Fatalf("%s: expected exactly one version, got %d", crd.Name, len(crd.Spec.Versions))
	}
	schema := crd.Spec.Versions[0].Schema.OpenAPIV3Schema
	spec, ok := schema.Properties["spec"]
	if !ok {
		t.Fatalf("%s: schema has no .spec property", crd.Name)
	}
	rules := make([]string, 0, len(spec.XValidations))
	for _, v := range spec.XValidations {
		rules = append(rules, v.Rule)
	}
	return rules
}

// TestGeneratedCRDEmbedsChildCap pins the child-list cap against schema drift
// (skaphos/fathom#277).
//
// Two values must agree: the MaxItems marker the API server enforces, and the
// MaxClusterHealthChildren constant the controller trims to. If the constant
// were ever the larger of the two, every aggregate above the marker would fail
// its status write — wedging reconciliation for exactly the biggest and most
// important aggregates, which is the failure this cap must never cause.
func TestGeneratedCRDEmbedsChildCap(t *testing.T) {
	path := filepath.Join("..", "..", "config", "crd", "bases", "fathom.skaphos.io_clusterhealths.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read generated CRD: %v", err)
	}
	var crd apiextensionsv1.CustomResourceDefinition
	if err := yaml.Unmarshal(raw, &crd); err != nil {
		t.Fatalf("decode CRD: %v", err)
	}

	for _, v := range crd.Spec.Versions {
		status, ok := v.Schema.OpenAPIV3Schema.Properties["status"]
		if !ok {
			t.Fatalf("version %s has no status schema", v.Name)
		}
		children, ok := status.Properties["children"]
		if !ok {
			t.Fatalf("version %s has no status.children schema", v.Name)
		}
		if children.MaxItems == nil {
			t.Fatalf("version %s: status.children has no MaxItems; an unbounded list lets one selector grow the stored object without limit", v.Name)
		}
		if got, want := *children.MaxItems, int64(fathomv1.MaxClusterHealthChildren); got != want {
			t.Errorf("version %s: schema MaxItems = %d, controller cap = %d; the controller must never trim to more than the schema accepts",
				v.Name, got, want)
		}
	}
}

func TestGeneratedHealthCheckTargetAPIVersionContract(t *testing.T) {
	t.Parallel()

	path := filepath.Join("..", "..", "config", "crd", "bases", "fathom.skaphos.io_healthchecks.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read generated CRD: %v", err)
	}
	var crd apiextensionsv1.CustomResourceDefinition
	if err := yaml.Unmarshal(raw, &crd); err != nil {
		t.Fatalf("decode CRD: %v", err)
	}
	if len(crd.Spec.Versions) != 1 {
		t.Fatalf("expected one version, got %d", len(crd.Spec.Versions))
	}
	spec := crd.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"]
	checkRef := spec.Properties["checkRef"]
	apiVersion := checkRef.Properties["apiVersion"]
	if apiVersion.MaxLength == nil || *apiVersion.MaxLength != 317 {
		t.Fatalf("checkRef.apiVersion maxLength = %v, want 317", apiVersion.MaxLength)
	}
	// v1 admits exactly its own group version (FR-009, spec 014): every kind a
	// HealthCheck can target is served at v1, so a foreign group or the
	// retired alpha version is rejected at admission rather than mirrored.
	// The empty string is also admitted because the contract says an empty
	// value selects fathom.skaphos.io/v1, and an unstructured client can send
	// "" explicitly. Widening this enum later (a v2) is a compatible change.
	var got []string
	for _, v := range apiVersion.Enum {
		got = append(got, string(v.Raw))
	}
	if len(got) != 2 || got[0] != `""` || got[1] != `"fathom.skaphos.io/v1"` {
		t.Fatalf("checkRef.apiVersion enum = %v, want exactly [\"\" fathom.skaphos.io/v1]", got)
	}

	foundImmutable := false
	for _, validation := range checkRef.XValidations {
		if validation.Rule == "self == oldSelf" && validation.Message == "checkRef is immutable" {
			foundImmutable = true
		}
	}
	if !foundImmutable {
		t.Fatalf("checkRef immutability validation changed: %v", checkRef.XValidations)
	}
}
