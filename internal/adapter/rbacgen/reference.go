/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package rbacgen

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"github.com/skaphos/fathom/internal/adapter/rbacgen/operatorrbac"
	"github.com/skaphos/fathom/internal/capability"
)

// verbOrder is the order verbs are listed in.
var verbOrder = []string{"get", "list", "watch", "create", "update", "patch", "delete", "impersonate"}

// permissionRow is one resource of the operator's own roles, with the verbs each
// column grants on it.
type permissionRow struct {
	resource string
	columns  []string
}

// permissionRows lists what each of roles grants, one row per resource and scope,
// in the order of first appearance.
func permissionRows(roles []operatorrbac.Rules) []permissionRow {
	var rows []permissionRow
	verbs := map[string][][]string{}
	add := func(column int, rules []operatorrbac.Rule, scope string) {
		for _, rule := range rules {
			for _, group := range rule.APIGroups {
				for _, resource := range rule.Resources {
					name := "`" + resource + "`"
					if group != "" {
						name += " (" + group + ")"
					}
					name += scope
					if verbs[name] == nil {
						verbs[name] = make([][]string, len(roles))
						rows = append(rows, permissionRow{resource: name})
					}
					verbs[name][column] = append(verbs[name][column], rule.Verbs...)
				}
			}
		}
	}
	for i, role := range roles {
		add(i, role.Cluster, "")
		add(i, role.Namespaced, ", operator namespace only")
	}
	for i := range rows {
		for _, granted := range verbs[rows[i].resource] {
			rows[i].columns = append(rows[i].columns, verbList(granted))
		}
	}
	return rows
}

func verbList(granted []string) string {
	var out []string
	for _, verb := range verbOrder {
		if slices.Contains(granted, verb) {
			out = append(out, verb)
		}
	}
	for _, verb := range granted {
		if !slices.Contains(verbOrder, verb) && !slices.Contains(out, verb) {
			out = append(out, verb)
		}
	}
	return strings.Join(out, ", ")
}

// renderCapabilities writes the page that says which permissions belong to which
// capability.
func renderCapabilities(in Input, addons map[string]AddonRBAC) []byte {
	var out bytes.Buffer
	out.WriteString(`<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Permissions by capability

` + generatedByMarkdown + `
A capability is a part of Fathom with roles of its own. Everything else is the
core. This page lists which role grants what. Why each permission is needed is in
[Operator RBAC](operator-rbac.md) and [Addon adapter RBAC](rbac.md).

An install cannot turn a capability off yet; every role below is installed.

A default install has the roles of every capability marked as on below. A
permission that several capabilities need is in the role of each, so leaving one
role out removes exactly what nothing else grants.

**When the operator's token loses power.** It drops materially once nothing below
lets the operator run pods: no ` + "`dns-check`" + `, no node check, and no
` + "`active-probes`" + ` together with coredns, node-local-dns or kube-state-metrics.
Doing without ` + "`dns-check`, `active-probes`" + ` and both node checks is the simple way
to get there. Until an install can turn them off (#422), see the [trust boundary](operator-rbac.md#trust-boundary).

Names are those of ` + "`config/default`" + `. The Helm chart uses its full name in place
of ` + "`fathom`" + `, and its core role is ` + "`<fullname>-manager`" + `.

## Core

` + "The ClusterRole `fathom-manager-role`." + `

| Resource | Verbs |
| --- | --- |
`)
	for _, row := range permissionRows([]operatorrbac.Rules{in.Operator[operatorrbac.CoreRole]}) {
		fmt.Fprintf(&out, "| %s | %s |\n", row.resource, row.columns[0])
	}
	out.WriteString(`
Two more roles of the core are written by hand: ` + "`fathom-leader-election-role`" + `, for
the Lease and its events in the operator namespace, and
` + "`fathom-metrics-auth-role`" + `, for reviewing who reads the metrics endpoint.

## Operator, per capability

The roles are ` + "`fathom-manager-<capability>`" + `. Those of ` + "`active-probes`" + ` exist once per
adapter that launches probe pods, as ` + "`fathom-manager-active-probes-<adapter>`" + `, and
need both the capability and that adapter.

`)
	var columns []operatorrbac.Rules
	head, line := "| Resource |", "| --- |"
	for _, c := range in.Capabilities {
		if c.Adapter == "" {
			columns = append(columns, in.Operator[operatorrbac.RoleName(c.ID)])
			head += " `" + c.ID + "` |"
			line += " --- |"
		}
	}
	out.WriteString(head + "\n" + line + "\n")
	for _, row := range permissionRows(columns) {
		fmt.Fprintf(&out, "| %s | %s |\n", row.resource, strings.Join(row.columns, " | "))
	}
	out.WriteString(`
## Adapters

Each adapter has a ServiceAccount, a ClusterRole for it, and a Role that lets the
operator impersonate that one account. An adapter with active probes has a second
ClusterRole, which needs ` + "`active-probes`" + ` as well.

| Capability | On by default | ServiceAccount and ClusterRole | Impersonation Role | With ` + "`active-probes`" + ` |
| --- | --- | --- | --- | --- |
`)
	for _, c := range in.Capabilities {
		if c.Adapter == "" {
			continue
		}
		a := addons[c.Adapter]
		active := "nothing more"
		if rules := a.active(); len(rules) > 0 {
			var granted []string
			for _, row := range permissionRows([]operatorrbac.Rules{{Cluster: rules}}) {
				granted = append(granted, row.resource+" "+row.columns[0])
			}
			active = fmt.Sprintf("`fathom-%s%s`: %s", c.ID, activeSuffix, strings.Join(granted, "; "))
		}
		fmt.Fprintf(&out, "| `%s` | %s | `fathom-%s` | `fathom-%s%s` | %s |\n",
			c.ID, yesNo(c.DefaultOn), a.ServiceAccount, impersonatorPrefix, a.Addon, active)
	}
	out.WriteString("\nThe other capabilities: ")
	var others []string
	for _, c := range in.Capabilities {
		if c.Adapter == "" {
			others = append(others, fmt.Sprintf("`%s` (%s)", c.ID, map[bool]string{true: "on", false: "off"}[c.DefaultOn]))
		}
	}
	fmt.Fprintf(&out, "%s by default.\n", strings.Join(others, ", "))
	out.WriteString(`
## Finding the objects

Every object of a capability carries the label ` + "`" + capability.Label + "`" + ` with the
capability's name, and every object of one adapter also ` + "`fathom.skaphos.io/addon`" + `.
The labels are the same in every install in a cluster, so use them to look, and
delete only by name.
`)
	return out.Bytes()
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
