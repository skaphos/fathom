/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package scripts

import (
	"os"
	"reflect"
	"slices"
	"strings"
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

// The node checks need ConfigMap delete in the operator namespace to adopt their
// reports where OwnerReferencesPermissionEnforcement runs. That has nothing to do
// with leader election, so turning it off must take only the Lease Role away.
func TestHelmWithoutLeaderElectionKeepsReportAdoption(t *testing.T) {
	objects := decodeRBAC(t, helmTemplate(t, runtimeChart, "--set", "leaderElect=false"))
	for _, o := range objects {
		if strings.Contains(o.Metadata.Name, "leader-election") {
			t.Errorf("leaderElect=false still renders %s", o.id())
		}
	}
	const account = installNamespace + "/" + helmRelease + "-fathom-operator"
	permissions := effectivePermissions(t, objects)
	if want := account + " namespace=" + installNamespace + " delete core/configmaps"; !slices.Contains(permissions, want) {
		t.Errorf("leaderElect=false loses %q", want)
	}
	for _, p := range permissions {
		if strings.HasPrefix(p, account+" ") && strings.Contains(p, "/leases") {
			t.Errorf("leaderElect=false still grants %q", p)
		}
	}
}
