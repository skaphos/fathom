/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package scripts

import (
	"os"
	"reflect"
	"testing"

	"sigs.k8s.io/yaml"
)

// The chart's leader-election Role is hand-written rather than synced, so its
// rules are compared with the kustomize source. The source's own contents are
// pinned in internal/controller (#397).
func TestHelmLeaderElectionRoleMatchesKustomize(t *testing.T) {
	const source = "../config/rbac/leader_election_role.yaml"
	raw, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read %s: %v", source, err)
	}
	var want map[string]any
	if err := yaml.Unmarshal(raw, &want); err != nil {
		t.Fatalf("parse %s: %v", source, err)
	}

	objects, out, err := renderRuntimeChart(t)
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	role := helmObjectNamed(objects, "Role", "-leader-election")
	if role == nil {
		t.Fatal("the default render has no leader-election Role")
	}
	if !reflect.DeepEqual(role["rules"], want["rules"]) {
		t.Errorf("chart leader-election rules = %v, want %v from %s", role["rules"], want["rules"], source)
	}
}
