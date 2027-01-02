/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package scripts

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// fathomctl is a workstation client: it must never link the operator's
// runtime (skaphos/fathom#330 R12). The rule was documentation-only until the
// lifecycle verbs pulled in Helm, which makes an accidental import costlier
// to notice by binary size alone.
var operatorRuntime = []string{"internal/app", "internal/adapter", "internal/controller"}

func TestFathomctlDoesNotImportOperatorRuntime(t *testing.T) {
	requireNoImports(t, "cmd/fathomctl", operatorRuntime...)
}

// The manager and the RBAC generator both read the capability list.
func TestCapabilityListImportsNoUsers(t *testing.T) {
	requireNoImports(t, "internal/capability", operatorRuntime...)
}

// `task manifests` runs the split of the operator's roles before the other
// generators, so it must build while what they generate is missing or stale.
func TestOperatorRoleSplitBuildsBeforeGeneratedCode(t *testing.T) {
	requireNoImports(t, "internal/adapter/rbacgen/operatorrbac/cmd", "internal/app", "internal/controller", "api", "pkg/addondefinition")
}

// requireNoImports fails if the package in dir depends on a forbidden one, or on
// anything below it, directly or not.
func requireNoImports(t *testing.T, dir string, forbidden ...string) {
	t.Helper()
	const module = "github.com/skaphos/fathom/"
	out, err := exec.Command("go", "list", "-deps", "../"+dir).CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps ./%s: %v\n%s", dir, err, out)
	}
	packages := strings.Fields(string(out))
	if !slices.Contains(packages, module+dir) {
		t.Fatalf("go list -deps ./%s does not list the package itself:\n%s", dir, out)
	}
	for _, pkg := range packages {
		for _, f := range forbidden {
			if pkg == module+f || strings.HasPrefix(pkg, module+f+"/") {
				t.Errorf("%s links %s; it must not import %s", dir, pkg, f)
			}
		}
	}
}
