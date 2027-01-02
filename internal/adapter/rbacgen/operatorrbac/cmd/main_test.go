/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/skaphos/fathom/internal/adapter/rbacgen/operatorrbac"
	"github.com/skaphos/fathom/internal/capability"
)

func TestRun(t *testing.T) {
	t.Parallel()
	var markers strings.Builder
	add := func(name string) {
		markers.WriteString("---\napiVersion: rbac.authorization.k8s.io/v1\nkind: ClusterRole\nmetadata:\n  name: " + name +
			"\nrules:\n- apiGroups: [\"\"]\n  resources: [pods]\n  verbs: [list]\n")
	}
	add(operatorrbac.CoreRole)
	for _, c := range capability.All() {
		if c.Adapter == "" {
			add(operatorrbac.RoleName(c.ID))
		}
	}
	dir := t.TempDir()
	good, bad := filepath.Join(dir, "good.yaml"), filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(good, []byte(markers.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte("kind: ClusterRole\nmetadata: {name: other}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	root := filepath.Join(dir, "root")
	if err := run([]string{good, root}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{operatorrbac.CoreFile, operatorrbac.Dir + "/node-health-check/role.yaml"} {
		if _, err := os.Stat(filepath.Join(root, path)); err != nil {
			t.Error(err)
		}
	}
	for name, args := range map[string][]string{
		"no arguments":   nil,
		"too many":       {good, root, root},
		"a missing file": {filepath.Join(dir, "absent")},
		"unknown roles":  {bad, root},
		"a file as root": {good, bad},
	} {
		if err := run(args); err == nil {
			t.Errorf("run accepted %s", name)
		}
	}
}
