/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package rbacgen_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/skaphos/fathom/internal/adapter/rbacgen"
)

// TestWritePrunesStaleDirectories: the directory of a removed adapter, and the
// active-probes one of an adapter that no longer probes, must not stay behind.
func TestWritePrunesStaleDirectories(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "config", "rbac", "capabilities")
	ghosts := []string{filepath.Join(dir, "addon-ghost"), filepath.Join(dir, "active-probes", "addon-reader")}
	for _, ghost := range ghosts {
		if err := os.MkdirAll(ghost, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ghost, "rbac.yaml"), []byte("stale\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Written by the split of the operator's roles, and not this generator's.
	kept := filepath.Join(dir, "dns-check", "role.yaml")
	if err := os.MkdirAll(filepath.Dir(kept), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, []byte("kept\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := rbacgen.Write(root, input(t, addon("reader", readPods))); err != nil {
		t.Fatal(err)
	}
	for _, ghost := range ghosts {
		if _, err := os.Stat(ghost); !os.IsNotExist(err) {
			t.Errorf("%s was not pruned (stat err = %v)", ghost, err)
		}
	}
	for _, path := range []string{kept, filepath.Join(dir, "addon-reader", "rbac.yaml"), filepath.Join(root, "docs", "reference", "capabilities.md")} {
		if _, err := os.Stat(path); err != nil {
			t.Error(err)
		}
	}
}
