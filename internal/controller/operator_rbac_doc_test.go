/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

// Package controller_test hosts the operator-RBAC documentation guard. It is a
// plain file-contract test (no envtest, no controller internals): every rule in
// the generated operator roles must carry a justification row in
// docs/reference/operator-rbac.md, and every row must still correspond to a
// live rule — the same lockstep doctrine the addon-RBAC generator enforces for
// docs/reference/rbac.md (#153).
package controller_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"

	"github.com/skaphos/fathom/internal/capability"
)

const (
	rbacDir           = "../../config/rbac"
	operatorRolePath  = rbacDir + "/role.yaml"
	operatorRBACDoc   = "../../docs/reference/operator-rbac.md"
	docTableBeginMark = "<!-- operator-clusterrole-table:begin -->"
	docTableEndMark   = "<!-- operator-clusterrole-table:end -->"

	// minJustificationLen rejects placeholder justifications ("needed", "TODO")
	// without judging prose quality; real defensive justifications are long.
	minJustificationLen = 80
)

const (
	clusterScope   = "cluster"
	namespaceScope = "operator namespace"
	// activeProbesRoles stands for the cleanup roles, which are the same for every
	// adapter that launches probe pods.
	activeProbesPrefix = "manager-active-probes-"
	activeProbesRoles  = activeProbesPrefix + "<adapter>"
)

// operatorRole is one of the operator's generated roles.
type operatorRole struct {
	name, scope string
	rules       []rbacv1.PolicyRule
}

// operatorRoles reads the operator's own generated roles: the core's, and those
// of every capability it runs itself. It fails when any of them is missing, so
// that a guard that only looks for forbidden permissions cannot go blind.
func operatorRoles(t *testing.T) []operatorRole {
	t.Helper()
	files := []string{operatorRolePath}
	err := filepath.WalkDir(rbacDir+"/capabilities", func(path string, d fs.DirEntry, err error) error {
		if err == nil && (d.Name() == "role.yaml" || d.Name() == "rbac.yaml") {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var roles []operatorRole
	found := map[string]bool{}
	for _, file := range files {
		raw, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			t.Fatal(err)
		}
		for _, document := range strings.Split("\n"+string(raw), "\n---\n") {
			role := &rbacv1.ClusterRole{} // A Role has the same fields.
			if err := yaml.Unmarshal([]byte(document), role); err != nil {
				t.Fatalf("parse %s: %v", file, err)
			}
			if !strings.HasPrefix(role.Name, "manager-") || (role.Kind != "ClusterRole" && role.Kind != "Role") {
				continue
			}
			if len(role.Rules) == 0 {
				t.Fatalf("%s: %s %s has no rules", file, role.Kind, role.Name)
			}
			scope := clusterScope
			if role.Kind == "Role" {
				scope = namespaceScope
			}
			roles = append(roles, operatorRole{name: role.Name, scope: scope, rules: role.Rules})
			found[role.Name+"/"+scope] = true
		}
	}

	want := []string{"manager-role/" + clusterScope}
	for _, c := range capability.All() {
		if c.Kind != "" {
			want = append(want, "manager-"+c.ID+"/"+clusterScope)
		}
	}
	for _, id := range []string{capability.NodeCertificateCheck, capability.NodeHealthCheck} {
		want = append(want, "manager-"+id+"/"+namespaceScope)
	}
	for _, adapter := range []string{"coredns", "node-local-dns", "kube-state-metrics"} {
		want = append(want, activeProbesPrefix+adapter+"/"+clusterScope)
	}
	for _, name := range want {
		if !found[name] {
			t.Fatalf("no generated role %s; run `task gen:addon-rbac`", name)
		}
	}
	if len(roles) != len(want) {
		t.Fatalf("found the operator roles %v, want exactly %v", found, want)
	}
	return roles
}

// loadOperatorClusterRole returns the sum of the operator's cluster-wide
// permissions, as one role.
func loadOperatorClusterRole(t *testing.T) *rbacv1.ClusterRole {
	t.Helper()
	sum := &rbacv1.ClusterRole{}
	for _, role := range operatorRoles(t) {
		if role.scope == clusterScope {
			sum.Rules = append(sum.Rules, role.rules...)
		}
	}
	return sum
}

// docRow is one parsed justification-table row, keyed the same way rules are.
type docRow struct {
	// keys has one entry per role the row names.
	keys          []string
	verbs         []string
	justification string
	line          int
}

func TestOperatorRoleRulesAreJustifiedInDoc(t *testing.T) {
	rows := loadJustificationRows(t)

	rowsByKey := make(map[string]docRow, len(rows))
	for _, row := range rows {
		for _, key := range row.keys {
			if dup, ok := rowsByKey[key]; ok {
				t.Fatalf("%s: rows at lines %d and %d document the same rule (%s); merge them", operatorRBACDoc, dup.line, row.line, key)
			}
			rowsByKey[key] = row
		}
	}

	seen := map[string]bool{}
	for _, role := range operatorRoles(t) {
		for _, rule := range role.rules {
			key := roleRuleKey(role.name, role.scope, rule.APIGroups, rule.Resources)
			seen[key] = true
			row, ok := rowsByKey[key]
			if !ok {
				t.Errorf("the rule %s has no justification row in %s — every operator grant must be defended (see the table between the %q markers)",
					key, operatorRBACDoc, docTableBeginMark)
				continue
			}
			if got, want := normalizeSet(row.verbs), normalizeSet(rule.Verbs); !equalStrings(got, want) {
				t.Errorf("%s line %d (%s): documented verbs %v do not match the generated rule's verbs %v — update the row (and its justification)",
					operatorRBACDoc, row.line, key, got, want)
			}
			if len(row.justification) < minJustificationLen {
				t.Errorf("%s line %d (%s): justification is too short to be defensive — explain why the grant is needed and why a narrower one would not suffice", operatorRBACDoc, row.line, key)
			}
		}
	}

	for key, row := range rowsByKey {
		if !seen[key] {
			t.Errorf("%s line %d documents the rule %s, which no generated role holds — remove or update the stale row", operatorRBACDoc, row.line, key)
		}
	}
}

// roleRuleKey identifies a rule within a role.
func roleRuleKey(role, scope string, groups, resources []string) string {
	if strings.HasPrefix(role, activeProbesPrefix) {
		role = activeProbesRoles
	}
	return role + " (" + scope + "): " + ruleKey(groups, resources)
}

func loadJustificationRows(t *testing.T) []docRow {
	t.Helper()
	raw, err := os.ReadFile(filepath.Clean(operatorRBACDoc))
	if err != nil {
		t.Fatalf("read %s: %v (the operator RBAC justification doc is mandatory)", operatorRBACDoc, err)
	}
	lines := strings.Split(string(raw), "\n")

	begin, end := -1, -1
	for i, line := range lines {
		switch strings.TrimSpace(line) {
		case docTableBeginMark:
			begin = i
		case docTableEndMark:
			end = i
		}
	}
	if begin == -1 || end == -1 || end <= begin {
		t.Fatalf("%s: missing %q/%q markers around the justification table", operatorRBACDoc, docTableBeginMark, docTableEndMark)
	}

	var rows []docRow
	for i := begin + 1; i < end; i++ {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := splitTableRow(line)
		if len(cells) != 6 {
			t.Fatalf("%s line %d has %d cells, want 6", operatorRBACDoc, i+1, len(cells))
		}
		// Skip the header and its separator row.
		if cells[0] == "Role" || strings.HasPrefix(cells[0], "---") {
			continue
		}
		row := docRow{verbs: splitList(cells[4]), justification: cells[5], line: i + 1}
		for _, role := range splitList(cells[0]) {
			row.keys = append(row.keys, roleRuleKey(role, cells[1], splitList(cells[2]), splitList(cells[3])))
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		t.Fatalf("%s: no justification rows parsed between the table markers", operatorRBACDoc)
	}
	return rows
}

// splitTableRow returns the trimmed cells of a markdown table row.
func splitTableRow(line string) []string {
	parts := strings.Split(strings.Trim(line, "|"), "|")
	cells := make([]string, 0, len(parts))
	for _, part := range parts {
		cells = append(cells, strings.TrimSpace(part))
	}
	return cells
}

// splitList parses a comma-separated doc cell. API groups stay in display form
// ("core" for the empty group, matching docs/reference/rbac.md); ruleKey
// normalizes the manifest side to the same form.
func splitList(cell string) []string {
	var out []string
	for _, item := range strings.Split(cell, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// ruleKey identifies a rule by its sorted API groups and resources, the same
// granularity controller-gen emits rules at.
func ruleKey(groups, resources []string) string {
	display := func(group string) string {
		if group == "" {
			return "core"
		}
		return group
	}
	g := make([]string, 0, len(groups))
	for _, group := range groups {
		g = append(g, display(group))
	}
	r := normalizeSet(resources)
	g = normalizeSet(g)
	return strings.Join(g, ",") + " / " + strings.Join(r, ",")
}

func normalizeSet(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
