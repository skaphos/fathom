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

// notRequested lists grants no scenario requests, and why. A name ending in
// "/status" or "/finalizers" stands for that subresource of every kind.
var notRequested = map[string]string{
	"get /status":                "no code path requests this; kept pending the decision in spec 016 T064",
	"patch /status":              "no code path requests this; kept pending the decision in spec 016 T064",
	"create events":              "no code path requests this through the manager role; kept pending the decision in spec 016 T064",
	"patch events":               "no code path requests this through the manager role; kept pending the decision in spec 016 T064",
	"patch events.events.k8s.io": "the recorder patches only when an event repeats for an unchanged object",
	"update /finalizers":         "not a request: admission checks it when a dependent is written (see control/no-finalizers)",
	"create configmaps":          "escalation prevention: the operator grants it to node-agents, and the API server refuses the Role without it",
}

// excused reports whether a grant needs no request of its own. Kinds read
// through the cache are granted get, list and watch together, and a watch
// excuses the other two. This suite does not verify that those are needed: its
// API server streams the initial list over the watch, where others need list.
func excused(g grant, requested map[grant]bool) bool {
	if (g.verb == "get" || g.verb == "list") && requested[grant{"watch", g.group, g.resource}] {
		return true
	}
	name := g.String()
	if _, sub, ok := strings.Cut(g.resource, "/"); ok {
		name = g.verb + " /" + sub
	}
	_, ok := notRequested[name]
	return ok
}
