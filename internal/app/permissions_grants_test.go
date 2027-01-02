/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package app

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"
)

// grant is one verb on one resource. A subresource is part of the resource,
// as in RBAC ("pods/status").
type grant struct{ verb, group, resource string }

func (g grant) String() string {
	if g.group == "" {
		return g.verb + " " + g.resource
	}
	return g.verb + " " + g.resource + "." + g.group
}

func roleGrants(rules []rbacv1.PolicyRule) map[grant]bool {
	grants := map[grant]bool{}
	for _, rule := range rules {
		for _, group := range rule.APIGroups {
			for _, resource := range rule.Resources {
				for _, verb := range rule.Verbs {
					grants[grant{verb, group, resource}] = true
				}
			}
		}
	}
	return grants
}

func grantRules(grants map[grant]bool) []rbacv1.PolicyRule {
	rules := make([]rbacv1.PolicyRule, 0, len(grants))
	for g := range grants {
		rules = append(rules, rbacv1.PolicyRule{APIGroups: []string{g.group}, Resources: []string{g.resource}, Verbs: []string{g.verb}})
	}
	return rules
}

func markerGrants(t *testing.T, files ...string) map[grant]bool {
	t.Helper()
	grants := map[grant]bool{}
	for _, file := range files {
		found := parseMarkers(t, filepath.Join("..", filepath.FromSlash(file)))
		if len(found) == 0 {
			t.Fatalf("%s declares no permissions", file)
		}
		maps.Copy(grants, found)
	}
	return grants
}

var rbacMarker = regexp.MustCompile(`^\s*//\s*\+kubebuilder:rbac:(.*)$`)

// parseMarkers reads the markers of one file. It accepts only the three fields
// this repository uses, so a marker it would misread fails the test.
func parseMarkers(t *testing.T, path string) map[grant]bool {
	t.Helper()
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	grants := map[grant]bool{}
	for line := range strings.Lines(string(raw)) {
		m := rbacMarker.FindStringSubmatch(strings.TrimRight(line, "\r\n"))
		if m == nil {
			continue
		}
		fields := map[string][]string{}
		for field := range strings.SplitSeq(m[1], ",") {
			key, value, ok := strings.Cut(field, "=")
			if !ok || !slices.Contains([]string{"groups", "resources", "verbs"}, key) {
				t.Fatalf("%s: cannot read marker field %q in %q", path, field, line)
			}
			for v := range strings.SplitSeq(value, ";") {
				fields[key] = append(fields[key], strings.Trim(v, `"`))
			}
		}
		maps.Copy(grants, roleGrants([]rbacv1.PolicyRule{{
			APIGroups: fields["groups"], Resources: fields["resources"], Verbs: fields["verbs"],
		}}))
	}
	return grants
}

func loadManagerRole(t *testing.T) *rbacv1.ClusterRole {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "config", "rbac", "role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	role := &rbacv1.ClusterRole{}
	if err := yaml.UnmarshalStrict(raw, role); err != nil {
		t.Fatal(err)
	}
	if role.Name != managerRoleName || len(role.Rules) == 0 {
		t.Fatalf("config/rbac/role.yaml: unexpected role %q with %d rules", role.Name, len(role.Rules))
	}
	return role
}

// The excuses below explain grants a case declares but never requests. Each case
// lists its own: what one controller is excused for, another must not declare
// unused.

const pendingT064 = "kept pending the decision in spec 016 T064"

// unusedStatusVerbs excuses the two verbs of a kind's status subresource that no
// code path requests. Status is written with update.
func unusedStatusVerbs(resource string) map[string]string {
	reason := "no code path requests this; " + pendingT064
	return map[string]string{
		grant{"get", "fathom.skaphos.io", resource + "/status"}.String():   reason,
		grant{"patch", "fathom.skaphos.io", resource + "/status"}.String(): reason,
	}
}

// ownerFinalizers excuses a grant that is checked without a request.
func ownerFinalizers(resource string) map[string]string {
	return map[string]string{
		grant{"update", "fathom.skaphos.io", resource + "/finalizers"}.String(): "admission checks it when a dependent is written (see control/no-finalizers)",
	}
}

var (
	repeatedEvents = map[string]string{
		"patch events.events.k8s.io": "the recorder patches only when an event repeats for an unchanged object",
	}
	coreEvents = map[string]string{
		"create events": "no code path requests this through the manager role; " + pendingT064,
		"patch events":  "no code path requests this through the manager role; " + pendingT064,
	}
	agentReports = map[string]string{
		"create configmaps": "escalation prevention: the operator grants it to node-agents, and the API server refuses the Role without it",
	}
)

func excuses(parts ...map[string]string) map[string]string {
	all := map[string]string{}
	for _, part := range parts {
		maps.Copy(all, part)
	}
	return all
}

// unexplained lists the grants that were neither requested nor excused. Kinds
// read through the cache are granted get, list and watch together, and a watch
// in the same run excuses the other two. This suite does not verify that those
// are needed: its API server streams the initial list over the watch, where
// others need list.
func unexplained(grants, requested map[grant]bool, excused map[string]string) []string {
	var out []string
	for g := range grants {
		cached := (g.verb == "get" || g.verb == "list") && requested[grant{"watch", g.group, g.resource}]
		if _, ok := excused[g.String()]; !ok && !cached && !requested[g] {
			out = append(out, g.String())
		}
	}
	slices.Sort(out)
	return out
}

// staleExcuses lists the excuses for grants that are not declared.
func staleExcuses(grants map[grant]bool, excused map[string]string) []string {
	declared := map[string]bool{}
	for g := range grants {
		declared[g.String()] = true
	}
	var out []string
	for name := range excused {
		if !declared[name] {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// An excuse holds for the case that lists it and no other.
func TestExcusesBelongToTheirCase(t *testing.T) {
	createConfigMaps := grant{"create", "", "configmaps"}
	for _, tc := range permissionCases() {
		grants := markerGrants(t, tc.files...)
		if stale := staleExcuses(grants, tc.excused); len(stale) > 0 {
			t.Errorf("case %s excuses grants its files do not declare: %s", tc.name, strings.Join(stale, ", "))
		}
		if grants[createConfigMaps] {
			continue
		}
		// A controller that takes up a grant another is excused for.
		grants[createConfigMaps] = true
		if got := unexplained(grants, nil, tc.excused); !slices.Contains(got, createConfigMaps.String()) {
			t.Errorf("case %s accepts an unused %s", tc.name, createConfigMaps)
		}
	}
	if got := staleExcuses(map[grant]bool{}, agentReports); !slices.Equal(got, []string{createConfigMaps.String()}) {
		t.Errorf("staleExcuses = %v, want the one excuse without a grant", got)
	}
}
