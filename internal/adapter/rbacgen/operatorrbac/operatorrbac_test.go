/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package operatorrbac_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/skaphos/fathom/internal/adapter/rbacgen/operatorrbac"
	"github.com/skaphos/fathom/internal/capability"
)

var capabilities = []capability.Capability{
	{ID: "dns-check", Kind: "DNSCheck"}, {ID: "active-probes"}, {ID: "addon-coredns", Adapter: "coredns"},
}

func role(kind, name, resource string) string {
	namespace := ""
	if kind == "Role" {
		namespace = "  namespace: system\n"
	}
	return "---\napiVersion: rbac.authorization.k8s.io/v1\nkind: " + kind + "\nmetadata:\n  name: " + name + "\n" + namespace +
		"rules:\n- apiGroups: [\"\"]\n  resources: [" + resource + "]\n  verbs: [get]\n"
}

var markers = role("ClusterRole", "manager-active-probes", "probe-things") +
	role("ClusterRole", "manager-dns-check", "dns-things") +
	role("ClusterRole", "manager-role", "core-things") +
	role("Role", "manager-dns-check", "dns-local") +
	role("Role", "manager-role", "core-local")

func TestFilesSplitsTheRoles(t *testing.T) {
	t.Parallel()
	roles, err := operatorrbac.Read([]byte(markers), capabilities)
	if err != nil {
		t.Fatal(err)
	}
	files, err := operatorrbac.Files(roles, capabilities)
	if err != nil {
		t.Fatal(err)
	}
	const dns = "config/rbac/capabilities/dns-check/"
	paths := slices.Sorted(maps.Keys(files))
	if want := []string{dns + "kustomization.yaml", dns + "role.yaml", "config/rbac/role.yaml"}; !slices.Equal(paths, want) {
		t.Fatalf("files = %v, want %v", paths, want)
	}
	for path, want := range map[string]struct {
		has, lacks []string
		objects    int
	}{
		// The core's bindings are in role_binding.yaml.
		"config/rbac/role.yaml": {has: []string{"core-things", "core-local"}, lacks: []string{"dns-", "probe-", "Binding"}, objects: 2},
		dns + "role.yaml": {
			has:     []string{"dns-things", "dns-local", "ClusterRoleBinding", "kind: RoleBinding", "fathom.skaphos.io/capability: dns-check"},
			lacks:   []string{"core-", "probe-"},
			objects: 4,
		},
	} {
		body := string(files[path])
		for _, s := range want.has {
			if !strings.Contains(body, s) {
				t.Errorf("%s lacks %q:\n%s", path, s, body)
			}
		}
		for _, s := range want.lacks {
			if strings.Contains(body, s) {
				t.Errorf("%s has %q:\n%s", path, s, body)
			}
		}
		if got := strings.Count(body, "\napiVersion:"); got != want.objects {
			t.Errorf("%s holds %d objects, want %d", path, got, want.objects)
		}
	}
}

func TestReadRejectsUnexpectedRoles(t *testing.T) {
	t.Parallel()
	for name, raw := range map[string]string{
		"a misspelled role name":            markers + role("ClusterRole", "manager-dns-chek", "things"),
		"a role for an adapter":             markers + role("ClusterRole", "manager-addon-coredns", "things"),
		"a repeated role":                   markers + role("ClusterRole", "manager-role", "things"),
		"a Role in another namespace":       markers + strings.Replace(role("Role", "manager-active-probes", "things"), "system", "elsewhere", 1),
		"a capability without a marker":     strings.Replace(markers, "manager-active-probes", "manager-role", 1),
		"no core role":                      role("ClusterRole", "manager-dns-check", "x") + role("ClusterRole", "manager-active-probes", "x"),
		"a field this package would ignore": markers + "---\nkind: ClusterRole\nmetadata: {name: manager-role}\naggregationRule: {}\n",
	} {
		if _, err := operatorrbac.Read([]byte(raw), capabilities); err == nil {
			t.Errorf("Read accepted %s", name)
		}
	}
}

func TestWriteAll(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	paths, err := operatorrbac.WriteAll(root, map[string][]byte{"b/two": []byte("2"), "a/one": []byte("1")})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(paths, []string{"a/one", "b/two"}) {
		t.Errorf("paths = %v", paths)
	}
	if body, err := os.ReadFile(filepath.Join(root, "b", "two")); err != nil || string(body) != "2" {
		t.Errorf("b/two = %q, %v", body, err)
	}
	if _, err := operatorrbac.WriteAll(filepath.Join(root, "a", "one"), map[string][]byte{"c": nil}); err == nil {
		t.Error("WriteAll wrote below a file")
	}
}
