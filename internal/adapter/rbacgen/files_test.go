/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package rbacgen_test

import (
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/skaphos/fathom/internal/adapter/rbacgen"
	"github.com/skaphos/fathom/internal/adapter/rbacgen/operatorrbac"
	"github.com/skaphos/fathom/internal/capability"
	"github.com/skaphos/fathom/pkg/adapter"
)

// TestFilesRejectsIncompleteRule proves the codegen guardrail fails fast on a
// PolicyRule that would render an unapplyable manifest — one missing apiGroups,
// resources, or verbs — instead of emitting RBAC the API server rejects at apply
// time. The core group is the "" element, so a rule with APIGroups: []string{""}
// is complete and must NOT trip the guard.
func TestFilesRejectsIncompleteRule(t *testing.T) {
	cases := []struct {
		name    string
		rule    adapter.PolicyRule
		wantErr bool
	}{
		{
			name:    "complete core-group rule",
			rule:    adapter.PolicyRule{APIGroups: []string{""}, Resources: []string{"configmaps"}, Verbs: []string{"get", "list"}, Justification: "read config"},
			wantErr: false,
		},
		{
			name:    "missing apiGroups",
			rule:    adapter.PolicyRule{Resources: []string{"configmaps"}, Verbs: []string{"get"}, Justification: "read config"},
			wantErr: true,
		},
		{
			name:    "missing resources",
			rule:    adapter.PolicyRule{APIGroups: []string{""}, Verbs: []string{"get"}, Justification: "read config"},
			wantErr: true,
		},
		{
			name:    "missing verbs",
			rule:    adapter.PolicyRule{APIGroups: []string{""}, Resources: []string{"configmaps"}, Justification: "read config"},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := input(t, rbacgen.AddonRBAC{
				Addon: "probe-addon", ServiceAccount: "addon-probe-addon", Rules: []adapter.PolicyRule{tc.rule},
			})
			_, err := rbacgen.Files(in)
			if tc.wantErr && err == nil {
				t.Fatalf("Files() returned nil error, want an error for an incomplete rule")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("Files() = %v, want no error for a complete rule", err)
			}
		})
	}
}

var readPods = adapter.PolicyRule{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"list"}, Justification: "read pods"}

// input is a generator input with the given adapters, each with a capability that
// is on by default, and every capability that is not an adapter.
func input(t *testing.T, addons ...rbacgen.AddonRBAC) rbacgen.Input {
	t.Helper()
	in := rbacgen.Input{Addons: addons, Operator: operatorrbac.Roles{}}
	rule := func(resource string) []operatorrbac.Rule {
		return []operatorrbac.Rule{{APIGroups: []string{""}, Resources: []string{resource}, Verbs: []string{"list"}}}
	}
	in.Operator[operatorrbac.CoreRole] = operatorrbac.Rules{Cluster: rule("core-things"), Namespaced: rule("core-accounts")}
	for _, c := range capability.All() {
		if c.Adapter == "" {
			in.Capabilities = append(in.Capabilities, c)
			in.Operator[operatorrbac.RoleName(c.ID)] = operatorrbac.Rules{Cluster: rule(c.ID + "-things")}
		}
	}
	for _, a := range addons {
		in.Capabilities = append(in.Capabilities, capability.Capability{ID: "addon-" + a.Addon, Adapter: a.Addon, DefaultOn: true})
	}
	return in
}

func addon(name string, rules ...adapter.PolicyRule) rbacgen.AddonRBAC {
	return rbacgen.AddonRBAC{Addon: name, ServiceAccount: adapter.AddonServiceAccountName(name), Rules: rules}
}

// TestFilesRejectsInconsistentInput: an adapter and its capability must come
// together, and a rule can only be tagged with a capability that exists.
func TestFilesRejectsInconsistentInput(t *testing.T) {
	unlisted := input(t, addon("one", readPods))
	unlisted.Capabilities = unlisted.Capabilities[:len(unlisted.Capabilities)-1]
	orphan := input(t, addon("one", readPods))
	orphan.Addons = nil
	tagged, active := readPods, readPods
	if _, err := rbacgen.Files(rbacgen.Input{Capabilities: []capability.Capability{{Adapter: "two"}, {Adapter: "three"}, {Adapter: "one"}}}); err == nil ||
		!strings.Contains(err.Error(), "one, three, two") {
		t.Errorf("err = %v, want all three adapters that are missing, in order", err)
	}
	tagged.Capability, active.Capability = "dns-check", adapter.CapabilityActiveProbes
	for name, in := range map[string]rbacgen.Input{
		"an adapter without a capability":   unlisted,
		"a capability without its adapter":  orphan,
		"a rule with an unknown capability": input(t, addon("one", readPods, tagged)),
		"an adapter that can only probe":    input(t, addon("one", active)),
		"an adapter that declares nothing":  input(t, addon("one")),
	} {
		if _, err := rbacgen.Files(in); err == nil {
			t.Errorf("Files accepted %s", name)
		}
	}
}

const (
	capabilitiesDir = "config/rbac/capabilities/"
	chartData       = "deploy/helm/fathom-operator/files/capability-rbac.yaml"
)

// TestFilesForACapabilityThatShipsOff uses a fake one, since none exists yet: its
// roles are generated, a default install does not list them, and the chart is told
// that it is off.
func TestFilesForACapabilityThatShipsOff(t *testing.T) {
	create := adapter.PolicyRule{
		APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"create"},
		Justification: rbacgen.WriteExceptionPrefix + ": probe", Capability: adapter.CapabilityActiveProbes,
	}
	in := input(t, addon("usual", readPods, create), addon("later", readPods, create))
	in.Capabilities[len(in.Capabilities)-1].DefaultOn = false
	files, err := rbacgen.Files(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"addon-later/rbac.yaml", "addon-later/kustomization.yaml", "active-probes/addon-later/rbac.yaml"} {
		if files[capabilitiesDir+path] == nil {
			t.Errorf("%s is not generated", path)
		}
	}
	for _, path := range []string{"kustomization.yaml", "active-probes/kustomization.yaml"} {
		body := string(files[capabilitiesDir+path])
		if !strings.Contains(body, "- addon-usual\n") || strings.Contains(body, "addon-later") {
			t.Errorf("%s should list addon-usual and not addon-later:\n%s", path, body)
		}
	}
	var data struct {
		Capabilities []struct {
			ID        string `json:"id"`
			DefaultOn *bool  `json:"defaultOn"`
		} `json:"capabilities"`
	}
	if err := yaml.Unmarshal(files[chartData], &data); err != nil {
		t.Fatal(err)
	}
	for _, c := range data.Capabilities {
		if c.DefaultOn == nil || *c.DefaultOn != (c.ID != "addon-later") {
			t.Errorf("the chart data has defaultOn %v for %s", c.DefaultOn, c.ID)
		}
	}
}

// TestFilesSplitsActiveProbes: what a tagged rule grants is only in the role that
// needs active probes, and the operator gets a cleanup role for an adapter that
// launches pods and for no other.
func TestFilesSplitsActiveProbes(t *testing.T) {
	active := func(resource string) adapter.PolicyRule {
		return adapter.PolicyRule{
			APIGroups: []string{""}, Resources: []string{resource}, Verbs: []string{"create"},
			Justification: rbacgen.WriteExceptionPrefix + ": probe", Capability: adapter.CapabilityActiveProbes,
		}
	}
	files, err := rbacgen.Files(input(t,
		addon("pods", readPods, active("pods")), addon("dryrun", readPods, active("certificates")), addon("reader", readPods)))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pods", "dryrun", "reader"} {
		if body := string(files[capabilitiesDir+"addon-"+name+"/rbac.yaml"]); body == "" || strings.Contains(body, "- create\n") {
			t.Errorf("the role of %s without active probes is missing or holds a write:\n%s", name, body)
		}
	}
	for name, want := range map[string]struct{ active, cleanup bool }{
		"pods": {true, true}, "dryrun": {true, false}, "reader": {false, false},
	} {
		body := string(files[capabilitiesDir+"active-probes/addon-"+name+"/rbac.yaml"])
		if got := strings.Contains(body, "name: addon-"+name+"-active\n"); got != want.active {
			t.Errorf("%s has an active role: %v, want %v", name, got, want.active)
		}
		if got := strings.Contains(body, "name: manager-active-probes-"+name+"\n"); got != want.cleanup {
			t.Errorf("%s has a cleanup role: %v, want %v", name, got, want.cleanup)
		}
	}
	for path, body := range files {
		// The marker's own role is only a source of rules.
		if strings.Contains(string(body), "name: manager-active-probes\n") {
			t.Errorf("%s writes the role manager-active-probes, which no adapter needs as it is", path)
		}
	}
}
