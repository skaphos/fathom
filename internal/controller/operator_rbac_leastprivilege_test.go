/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"
)

// TestPrimaryCRDGrantsAreReadOnly is the regression test for the over-grant
// finding (adversarial review RBAC-1): the operator's ClusterRole granted
// create/update/patch/delete on addonchecks, clusterhealths, and healthchecks,
// but the reconcilers only read these objects and write their /status
// subresource (granted separately). The unused write verbs were pure attack
// surface — a compromised operator token could delete or forge every one of the
// product's primary resources. This test fails if any write verb is re-added to
// the top-level (non-status) grant for these kinds. The DNS and node-scoped kinds
// joined the list when their equally unused update/patch was removed (#397).
func TestPrimaryCRDGrantsAreReadOnly(t *testing.T) {
	role := loadOperatorClusterRole(t)

	// The primary kinds whose objects the operator must never mutate directly.
	primary := map[string]bool{
		"addonchecks":           true,
		"clusterhealths":        true,
		"dnschecks":             true,
		"healthchecks":          true,
		"nodecertificatechecks": true,
		"nodehealthchecks":      true,
	}
	readOnly := map[string]bool{"get": true, "list": true, "watch": true}

	seen := map[string]bool{}
	for _, rule := range role.Rules {
		for _, res := range rule.Resources {
			// Only the top-level object grant, never the /status or /finalizers
			// subresources (those legitimately carry update/patch).
			if !primary[res] {
				continue
			}
			seen[res] = true
			for _, v := range rule.Verbs {
				if !readOnly[v] {
					t.Errorf("the operator's roles grant verb %q on %q; the reconcilers only read these kinds and write /status separately — the top-level grant must be get;list;watch only", v, res)
				}
			}
		}
	}

	for kind := range primary {
		if !seen[kind] {
			t.Errorf("the operator's roles have no top-level rule for %q; the reconcilers need to read it, or the role.yaml layout changed and this guard must follow", kind)
		}
	}
}

// TestFinalizersGrantsMatchOwnerKinds pins the /finalizers grants to the three
// kinds the operator sets as a blocking controller owner (#397). It compares
// the manifest with a fixed list and cannot tell whether the list still matches
// the code; "Owner reference permission enforcement" in the envtest suite
// proves each listed grant is needed.
func TestFinalizersGrantsMatchOwnerKinds(t *testing.T) {
	want := map[string][]string{
		"fathom.skaphos.io / dnschecks/finalizers":             {"update"},
		"fathom.skaphos.io / nodecertificatechecks/finalizers": {"update"},
		"fathom.skaphos.io / nodehealthchecks/finalizers":      {"update"},
	}

	got := verbsByResource(loadOperatorClusterRole(t).Rules)
	for key := range got {
		if !strings.HasSuffix(key, "/finalizers") {
			delete(got, key)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the operator's /finalizers grants = %v, want %v: grant update only on kinds set as a blocking controller owner", got, want)
	}
}

// TestLeaderElectionRoleGrantsExactVerbs pins the leader-election Role (#397).
// The Lease verbs are the ones client-go's LeaseLock calls. The chart's copy is
// compared with this file in scripts.
func TestLeaderElectionRoleGrantsExactVerbs(t *testing.T) {
	const path = "../../config/rbac/leader_election_role.yaml"
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	role := &rbacv1.Role{}
	if err := yaml.UnmarshalStrict(raw, role); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}

	want := map[string][]string{
		"coordination.k8s.io / leases": {"create", "get", "update"},
		"core / events":                {"create", "patch"},
	}
	if got := verbsByResource(role.Rules); !reflect.DeepEqual(got, want) {
		t.Errorf("%s grants %v, want exactly %v", path, got, want)
	}
}

// TestNamespacedRolesGrantExactVerbs pins what the operator's generated Roles add
// in its own namespace: for each node check the
// ConfigMap delete that adopting a report needs (#397). Cluster-wide, that delete
// would reach every ConfigMap.
func TestNamespacedRolesGrantExactVerbs(t *testing.T) {
	adoption := map[string][]string{"core / configmaps": {"delete"}}
	want := map[string]map[string][]string{
		"manager-node-certificate-check": adoption,
		"manager-node-health-check":      adoption,
	}
	got := map[string]map[string][]string{}
	for _, role := range operatorRoles(t) {
		if role.scope == namespaceScope {
			got[role.name] = verbsByResource(role.rules)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the operator's namespaced roles grant %v, want %v", got, want)
	}
	for _, rule := range loadOperatorClusterRole(t).Rules {
		if contains(rule.Resources, "configmaps") && contains(rule.Verbs, "delete") {
			t.Error("the operator may delete ConfigMaps in every namespace")
		}
	}
}

// verbsByResource flattens rules to sorted verbs per "group / resource".
func verbsByResource(rules []rbacv1.PolicyRule) map[string][]string {
	out := map[string][]string{}
	for _, rule := range rules {
		for _, group := range rule.APIGroups {
			for _, resource := range rule.Resources {
				key := ruleKey([]string{group}, []string{resource})
				out[key] = normalizeSet(append(out[key], rule.Verbs...))
			}
		}
	}
	return out
}

// TestOperatorCannotManageClusterRoles prevents the runtime node-agent RBAC
// migration from reintroducing cluster-scoped privilege management. Node-agent
// permissions are now expressed entirely through per-check namespaced Roles;
// legacy ClusterRole grants are drained by clearing their namespaced
// RoleBinding subjects.
func TestOperatorCannotManageClusterRoles(t *testing.T) {
	role := loadOperatorClusterRole(t)

	for _, rule := range role.Rules {
		grantsRBAC := contains(rule.APIGroups, "rbac.authorization.k8s.io") || contains(rule.APIGroups, "*")
		grantsClusterRoles := contains(rule.Resources, "clusterroles") || contains(rule.Resources, "*")
		if !grantsRBAC || !grantsClusterRoles {
			continue
		}
		t.Errorf("the operator's roles grant %v on clusterroles; node-agent access must remain namespaced", rule.Verbs)
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
