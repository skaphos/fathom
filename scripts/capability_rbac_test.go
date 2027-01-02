/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package scripts

import (
	"flag"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/skaphos/fathom/internal/capability"
	"github.com/skaphos/fathom/pkg/adapter"
)

// kustomizeOperator is the operator's account in config/default.
const kustomizeOperator = installNamespace + "/fathom-controller-manager"

var (
	updateRBACBaseline = flag.Bool("update-rbac-baseline", false, "record the baseline from the current tree")
	rbacBaselineDir    = flag.String("rbac-baseline-dir", "testdata/rbac-baseline", "where the baseline is")
)

// removedPermissions are the operator's permissions that the split left out,
// because nothing requests them (#422, T064 in specs/016-capability-selection).
// The suite in internal/app runs the operator without them, and RELEASE.md lists
// them.
func removedPermissions() []string {
	removed := []string{"create core/events", "patch core/events"}
	for _, kind := range []string{
		"addonchecks", "addondefinitionbindings", "addondefinitions", "clusterhealths",
		"dnschecks", "healthchecks", "nodecertificatechecks", "nodehealthchecks",
	} {
		removed = append(removed, "get fathom.skaphos.io/"+kind+"/status", "patch fathom.skaphos.io/"+kind+"/status")
	}
	return removed
}

// TestDefaultInstallPermissions compares what every account of a default install
// may do with a recorded baseline. It was first recorded at fe1ece0, the commit
// before the roles were split by capability (#422), and so proves that the split
// changed no account's permissions, apart from the removed ones.
//
// A later change of a permission fails this test on purpose. Review the
// difference, then record it: go test ./scripts -run TestDefaultInstallPermissions
// -update-rbac-baseline
func TestDefaultInstallPermissions(t *testing.T) {
	for _, method := range []struct {
		name     string
		operator string
		render   func(*testing.T) []byte
	}{
		{"kustomize", kustomizeOperator, func(t *testing.T) []byte { return kustomizeBuild(t, "config/default") }},
		{"helm", installNamespace + "/" + helmRelease + "-fathom-operator", func(t *testing.T) []byte { return helmTemplate(t, runtimeChart) }},
		{"olm", kustomizeOperator, olmBundle},
	} {
		t.Run(method.name, func(t *testing.T) {
			got := effectivePermissions(t, decodeRBAC(t, method.render(t)))
			file := filepath.Join(*rbacBaselineDir, method.name+".txt")
			if *updateRBACBaseline {
				if err := os.MkdirAll(*rbacBaselineDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(strings.Join(got, "\n")+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, difference := range comparePermissions(method.operator, strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n"), got) {
				t.Error(difference)
			}
		})
	}
}

// comparePermissions lists what differs between a baseline and an install.
//
// The removed permissions may be gone only all together, and only from a baseline
// that still has them. Once the baseline is recorded again it does not, and the
// list is history: one that comes back then counts as gained.
func comparePermissions(operator string, baseline, got []string) []string {
	var differences, removed []string
	for _, line := range baseline {
		if slices.Contains(got, line) {
			continue
		}
		if account, permission, _ := strings.Cut(line, " cluster "); account == operator && slices.Contains(removedPermissions(), permission) {
			removed = append(removed, permission)
			continue
		}
		differences = append(differences, "lost:   "+line)
	}
	if len(removed) != 0 && len(removed) != len(removedPermissions()) {
		differences = append(differences, "only some of the removed permissions are gone: "+strings.Join(removed, ", "))
	}
	for _, line := range got {
		// A namespaced permission that the baseline grants cluster-wide shows only
		// when the cluster-wide one is gone. It is no gain.
		wider := strings.Replace(line, " namespace="+installNamespace+" ", " cluster ", 1)
		if !slices.Contains(baseline, line) && !slices.Contains(baseline, wider) {
			differences = append(differences, "gained: "+line)
		}
	}
	return differences
}

func TestComparePermissions(t *testing.T) {
	const operator = installNamespace + "/operator"
	kept := []string{operator + " cluster get core/namespaces", "x/reader cluster list core/pods"}
	before := slices.Clone(kept)
	for _, permission := range removedPermissions() {
		before = append(before, operator+" cluster "+permission)
	}
	for _, tc := range []struct {
		name          string
		baseline, got []string
		want          []string
	}{
		{name: "nothing changed", baseline: kept, got: kept},
		{name: "all of the removed permissions are gone", baseline: before, got: kept},
		{name: "a baseline recorded after the removal", baseline: kept, got: kept},
		{
			name: "only one is gone", baseline: before, got: slices.Concat(kept, before[len(kept)+1:]),
			want: []string{"only some of the removed permissions are gone: create core/events"},
		},
		{
			name: "one comes back", baseline: kept, got: before[:len(kept)+1],
			want: []string{"gained: " + operator + " cluster create core/events"},
		},
		{
			name: "another account loses one", baseline: append(slices.Clone(kept), "x/reader cluster create core/events"), got: kept,
			want: []string{"lost:   x/reader cluster create core/events"},
		},
		{name: "another permission is lost", baseline: before, got: kept[1:], want: []string{"lost:   " + kept[0]}},
		{
			name: "the namespaced rest of a cluster-wide permission", baseline: before,
			got: append(slices.Clone(kept), operator+" namespace="+installNamespace+" create core/events"),
		},
	} {
		if got := comparePermissions(operator, tc.baseline, tc.got); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestRecordBaseline follows the instructions above: it records the baseline in a
// directory of its own, and the comparison with it must then pass.
func TestRecordBaseline(t *testing.T) {
	requireTool(t, "helm")
	requireTool(t, "operator-sdk")
	dir := t.TempDir()
	run := func(env []string, args ...string) (string, error) {
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestDefaultInstallPermissions$", "-rbac-baseline-dir=" + dir}, args...)...)
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run(nil, "-update-rbac-baseline"); err != nil {
		t.Fatalf("record the baseline: %v\n%s", err, out)
	}
	if out, err := run(nil, "-test.v"); err != nil || strings.Count(out, "    --- PASS") != 3 {
		t.Errorf("the comparison with the new baseline: %v\n%s", err, out)
	}

	// A tool that is missing must not leave its file as it was without a word.
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	if err := os.Symlink(helm, filepath.Join(tools, "helm")); err != nil {
		t.Fatal(err)
	}
	out, err := run([]string{"PATH=" + tools, "GITHUB_ACTIONS="}, "-update-rbac-baseline")
	if err == nil || !strings.Contains(out, "operator-sdk is not installed") {
		t.Errorf("recording without operator-sdk: %v\n%s", err, out)
	}
	out, err = run([]string{"PATH=" + tools, "GITHUB_ACTIONS=true"})
	if err == nil || !strings.Contains(out, "operator-sdk is not installed") {
		t.Errorf("comparing without operator-sdk in GitHub Actions: %v\n%s", err, out)
	}
}

// TestOverlayOnRBACAlone builds an overlay that takes config/rbac without
// config/default, which 0.7.x allowed. It must still get every account and every
// permission, and not silently only the core's.
func TestOverlayOnRBACAlone(t *testing.T) {
	overlay := decodeRBAC(t, kustomizeOverlay(t, map[string]string{
		"kustomization.yaml": "namespace: " + installNamespace + "\nnamePrefix: fathom-\nresources:\n- " + configDir + "/rbac\n",
	}))
	raw, err := os.ReadFile(filepath.Join(*rbacBaselineDir, "kustomize.txt"))
	if err != nil {
		t.Fatal(err)
	}
	baseline := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	for _, difference := range comparePermissions(kustomizeOperator, baseline, effectivePermissions(t, overlay)) {
		t.Error(difference)
	}
	rendered := map[string]bool{}
	for _, o := range overlay {
		if o.Kind == "ServiceAccount" {
			rendered[o.Metadata.Namespace+"/"+o.Metadata.Name] = true
		}
	}
	recorded := map[string]bool{}
	for _, line := range baseline {
		account, _, _ := strings.Cut(line, " ")
		recorded[account] = true
	}
	if !maps.Equal(rendered, recorded) {
		t.Errorf("the overlay has the accounts %v, and the baseline %v", rendered, recorded)
	}
}

// object is a rendered object and the labels that say what it exists for.
type object struct{ id, capability, addon string }

// wantObjects lists the RBAC objects that the names table in
// specs/016-capability-selection/contracts/permissions.md describes, apart from
// the ones that are not split by capability. rename turns a base name into the
// installed one.
func wantObjects(rename func(string) string, namespace string) []object {
	var want []object
	cluster := func(name, capability, addon string) {
		want = append(want, object{"ClusterRole /" + rename(name), capability, addon}, object{"ClusterRoleBinding /" + rename(name), capability, addon})
	}
	namespaced := func(name, capability, addon string) {
		want = append(want, object{"Role " + namespace + "/" + rename(name), capability, addon},
			object{"RoleBinding " + namespace + "/" + rename(name), capability, addon})
	}
	want = append(want,
		object{id: "ClusterRole /" + rename("manager-role")}, object{id: "ClusterRoleBinding /" + rename("manager-rolebinding")})
	for _, id := range []string{capability.DNSCheck, capability.NodeCertificateCheck, capability.NodeHealthCheck} {
		cluster("manager-"+id, id, "")
	}
	for _, id := range []string{capability.NodeCertificateCheck, capability.NodeHealthCheck} {
		namespaced("manager-"+id, id, "")
	}
	for _, c := range capability.All() {
		if c.Adapter == "" {
			continue
		}
		want = append(want, object{"ServiceAccount " + namespace + "/" + rename(c.ID), c.ID, c.Adapter})
		cluster(c.ID, c.ID, c.Adapter)
		namespaced("addon-impersonator-"+c.Adapter, c.ID, c.Adapter)
	}
	for _, name := range []string{"cert-manager", "coredns", "kube-state-metrics", "node-local-dns"} {
		cluster("addon-"+name+"-active", capability.ActiveProbes, name)
	}
	for _, name := range []string{"coredns", "kube-state-metrics", "node-local-dns"} {
		cluster("manager-active-probes-"+name, capability.ActiveProbes, name)
	}
	return want
}

// TestCapabilityRoleNames checks every name and label of each install method, and
// that the operator may impersonate every reader account by one Role each.
func TestCapabilityRoleNames(t *testing.T) {
	prefix := func(p string) func(string) string { return func(name string) string { return p + name } }
	chart := func(fullname string) func(string) string {
		return func(name string) string {
			if name == "manager-role" || name == "manager-rolebinding" {
				name = "manager"
			}
			return fullname + "-" + name
		}
	}
	longest := strings.Repeat("f", 63)
	aux := []string{
		"ClusterRole /metrics-auth-role", "ClusterRole /metrics-reader", "ClusterRoleBinding /metrics-auth-rolebinding",
		"Role leader-election-role", "RoleBinding leader-election-rolebinding", "ServiceAccount controller-manager",
		"ClusterRole /fathomctl-runner-role", "ClusterRole /fathomctl-viewer-role",
	}
	for _, kind := range []string{"clusterhealth", "healthcheck", "healthreport", "nodecertificatecheck", "nodehealthcheck"} {
		for _, role := range []string{"admin", "editor", "viewer"} {
			aux = append(aux, "ClusterRole /"+kind+"-"+role+"-role")
		}
	}
	chartAux := []string{
		"ClusterRole /metrics-auth", "ClusterRole /metrics-reader", "ClusterRoleBinding /metrics-auth",
		"Role leader-election", "RoleBinding leader-election", "ServiceAccount ",
	}
	for _, install := range []struct {
		name, namespace string
		rename          func(string) string
		// others are the objects that are not split, kind and base name.
		others []string
		render func(*testing.T) []byte
	}{
		{"kustomize", installNamespace, prefix("fathom-"), aux, func(t *testing.T) []byte { return kustomizeBuild(t, "config/default") }},
		{"kustomize with its own prefix and namespace", "elsewhere", prefix("team-a-"), aux, func(t *testing.T) []byte {
			return kustomizeOverlay(t, map[string]string{"kustomization.yaml": "namespace: elsewhere\nnamePrefix: team-a-\nresources:\n" +
				"- " + configDir + "/rbac\n"})
		}},
		{"helm", installNamespace, chart(helmRelease + "-fathom-operator"), chartAux, func(t *testing.T) []byte { return helmTemplate(t, runtimeChart) }},
		{"helm with the longest fullnameOverride", installNamespace, chart(longest), chartAux, func(t *testing.T) []byte {
			return helmTemplate(t, runtimeChart, "--set", "fullnameOverride="+longest)
		}},
	} {
		t.Run(install.name, func(t *testing.T) {
			rendered := decodeRBAC(t, install.render(t))
			want := map[string]object{}
			for _, o := range wantObjects(install.rename, install.namespace) {
				want[o.id] = o
			}
			others := map[string]bool{}
			for _, other := range install.others {
				kind, name, _ := strings.Cut(other, " ")
				if base, ok := strings.CutPrefix(name, "/"); ok {
					others[kind+" /"+install.rename(base)] = true
				} else {
					others[kind+" "+install.namespace+"/"+strings.TrimSuffix(install.rename(name), "-")] = true
				}
			}
			readers, impersonated := map[string]int{}, map[string]int{}
			seen := map[string]bool{}
			for _, o := range rendered {
				if seen[o.id()] {
					t.Errorf("%s is rendered twice", o.id())
				}
				seen[o.id()] = true
				got := object{o.id(), o.Metadata.Labels[capability.Label], o.Metadata.Labels[adapter.AddonLabel]}
				if others[o.id()] {
					if got.capability != "" || got.addon != "" {
						t.Errorf("%s belongs to no capability, but is labeled %q, %q", got.id, got.capability, got.addon)
					}
					continue
				}
				if expected, ok := want[got.id]; !ok {
					t.Errorf("unexpected %s", got.id)
				} else if got != expected {
					t.Errorf("%s has the labels %q, %q, want %q, %q", got.id, got.capability, got.addon, expected.capability, expected.addon)
				}
				if o.Kind == "ServiceAccount" {
					readers[o.Metadata.Name]++
				}
				if strings.Contains(o.Metadata.Name, "addon-impersonator-") && o.Kind == "Role" {
					if len(o.Rules) != 1 || len(o.Rules[0].ResourceNames) != 1 || !slices.Equal(o.Rules[0].Verbs, []string{"impersonate"}) {
						t.Errorf("%s should allow impersonating one account: %v", got.id, o.Rules)
						continue
					}
					impersonated[o.Rules[0].ResourceNames[0]]++
				}
			}
			for id := range want {
				if !seen[id] {
					t.Errorf("missing %s", id)
				}
			}
			for id := range others {
				if !seen[id] {
					t.Errorf("missing %s", id)
				}
			}
			if !maps.Equal(readers, impersonated) {
				t.Errorf("the operator may impersonate %v, and the reader accounts are %v", impersonated, readers)
			}
		})
	}

	// OLM puts the operator's rules into the ClusterServiceVersion and keeps the
	// names of everything else.
	t.Run("olm", func(t *testing.T) {
		want := map[string]object{}
		for _, o := range wantObjects(prefix("fathom-"), "") {
			want[o.id] = o
		}
		accounts, rules := map[string]bool{}, map[string]int{}
		for _, o := range decodeRBAC(t, olmBundle(t)) {
			label := o.Metadata.Labels[capability.Label]
			if label != "" && want[o.id()] != (object{o.id(), label, o.Metadata.Labels[adapter.AddonLabel]}) {
				t.Errorf("unexpected %s", o.id())
			}
			if o.Kind == "ServiceAccount" {
				accounts[o.Metadata.Name] = true
			}
			install := o.Spec.Install.Spec
			for _, p := range slices.Concat(install.Permissions, install.ClusterPermissions) {
				rules[p.ServiceAccountName] += len(p.Rules)
			}
		}
		for _, c := range capability.All() {
			if c.Adapter != "" && !accounts["fathom-"+c.ID] {
				t.Errorf("the bundle has no ServiceAccount fathom-%s", c.ID)
			}
		}
		if len(rules) != 1 || rules["fathom-controller-manager"] == 0 {
			t.Errorf("the ClusterServiceVersion grants rules to %v, want only fathom-controller-manager", rules)
		}
	})
}

// TestHelmLeavesOutCapabilitiesThatShipOff renders a copy of the chart whose data
// turns three capabilities off by default. No capability ships off yet.
func TestHelmLeavesOutCapabilitiesThatShipOff(t *testing.T) {
	render := func(off ...string) map[string]bool {
		t.Helper()
		copied := filepath.Join(t.TempDir(), "chart")
		if err := os.CopyFS(copied, os.DirFS(runtimeChart)); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(copied, "files", "capability-rbac.yaml")
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var data map[string]any
		if err := yaml.Unmarshal(raw, &data); err != nil {
			t.Fatal(err)
		}
		found := 0
		for _, c := range data["capabilities"].([]any) {
			c := c.(map[string]any)
			if slices.Contains(off, c["id"].(string)) {
				c["defaultOn"] = false
				found++
			}
		}
		if found != len(off) {
			t.Fatalf("found %d of %v in the chart data", found, off)
		}
		if raw, err = yaml.Marshal(data); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, o := range decodeRBAC(t, helmTemplate(t, copied)) {
			out[o.id()] = true
		}
		return out
	}
	rename := func(name string) string {
		return helmRelease + "-fathom-operator-" + strings.Replace(strings.Replace(name, "manager-rolebinding", "manager", 1), "manager-role", "manager", 1)
	}
	for name, tc := range map[string]struct {
		off  []string
		gone func(object) bool
	}{
		"a check":       {[]string{capability.DNSCheck}, func(o object) bool { return o.capability == capability.DNSCheck }},
		"active probes": {[]string{capability.ActiveProbes}, func(o object) bool { return o.capability == capability.ActiveProbes }},
		// Its active-probes roles go as well.
		"an adapter": {[]string{"addon-coredns"}, func(o object) bool { return o.addon == "coredns" }},
	} {
		t.Run(name, func(t *testing.T) {
			rendered := render(tc.off...)
			gone := 0
			for _, o := range wantObjects(rename, installNamespace) {
				if tc.gone(o) {
					gone++
				}
				if rendered[o.id] == tc.gone(o) {
					t.Errorf("%s: rendered %v, want %v", o.id, rendered[o.id], !tc.gone(o))
				}
			}
			if gone == 0 {
				t.Error("nothing was expected to go")
			}
		})
	}
}

// documentedYAML returns the YAML between the begin and end comments of a block in
// a document.
func documentedYAML(t *testing.T, document, name string) string {
	t.Helper()
	raw, err := os.ReadFile(document)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(raw), "<!-- "+name+":begin -->\n\n```yaml\n")
	body, _, ok := strings.Cut(rest, "```\n\n<!-- "+name+":end -->")
	if !ok {
		t.Fatalf("%s has no block %s", document, name)
	}
	return body
}

// TestRestoreRemovedPermissions adds the role that RELEASE.md gives for restoring
// the removed permissions, and expects exactly those back.
func TestRestoreRemovedPermissions(t *testing.T) {
	const document = "../RELEASE.md"
	want := effectivePermissions(t, decodeRBAC(t, kustomizeBuild(t, "config/default")))
	for _, permission := range removedPermissions() {
		want = append(want, kustomizeOperator+" cluster "+permission)
		// The cluster-wide permission covers leader election's own.
		want = slices.DeleteFunc(want, func(line string) bool {
			return line == kustomizeOperator+" namespace="+installNamespace+" "+permission
		})
	}
	slices.Sort(want)
	got := effectivePermissions(t, decodeRBAC(t, kustomizeOverlay(t, map[string]string{
		"kustomization.yaml": "resources:\n- " + configDir + "/default\n- restored.yaml\n",
		"restored.yaml":      documentedYAML(t, document, "removed-permissions:restore"),
	})))
	if !slices.Equal(got, want) {
		t.Errorf("with the documented role the install grants\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	raw, err := os.ReadFile(document)
	if err != nil {
		t.Fatal(err)
	}
	for _, permission := range removedPermissions() {
		_, resource, _ := strings.Cut(permission, " ")
		resource = strings.TrimPrefix(resource, "fathom.skaphos.io/")
		if resource != "core/events" && !strings.Contains(string(raw), "| `"+resource+"` | `get`, `patch` |") {
			t.Errorf("%s does not list %s as removed", document, permission)
		}
	}
	if !strings.Contains(string(raw), "| `events` in the core group | `create`, `patch` |") {
		t.Errorf("%s does not list the core events as removed", document)
	}
}

// TestRestrictedInstall builds the overlay that docs/reference/operator-rbac.md
// gives for limiting the node checks to one namespace.
func TestRestrictedInstall(t *testing.T) {
	block := func(name string) string {
		t.Helper()
		return documentedYAML(t, "../docs/reference/operator-rbac.md", "restricted-install:"+name)
	}
	const remote = "https://github.com/skaphos/fathom//config/default?ref=vX.Y.Z"
	overlay := block("kustomization")
	if !strings.Contains(overlay, remote) {
		t.Fatalf("the overlay does not use %s", remote)
	}
	rendered := kustomizeOverlay(t, map[string]string{
		"kustomization.yaml": strings.Replace(overlay, remote, configDir+"/default", 1),
		"node-checks.yaml":   block("node-checks"),
	})

	const account = kustomizeOperator + " "
	writes := regexp.MustCompile("^" + account + "cluster (create|update|patch|delete) " +
		`(core/(configmaps|serviceaccounts)|apps/daemonsets|networking\.k8s\.io/networkpolicies|rbac\.authorization\.k8s\.io/(roles|rolebindings))$`)
	normal := effectivePermissions(t, decodeRBAC(t, kustomizeBuild(t, "config/default")))
	restricted := effectivePermissions(t, decodeRBAC(t, rendered))
	moved := 0
	for _, line := range normal {
		if !writes.MatchString(line) {
			if !slices.Contains(restricted, line) {
				t.Errorf("the overlay loses %q", line)
			}
			continue
		}
		moved++
		if slices.Contains(restricted, line) {
			t.Errorf("the overlay keeps the cluster-wide write %q", line)
		}
		if want := strings.Replace(line, " cluster ", " namespace=node-checks ", 1); !slices.Contains(restricted, want) {
			t.Errorf("the overlay does not grant %q", want)
		}
	}
	if moved == 0 {
		t.Error("the default install has no node-check writes; the pattern is wrong")
	}
	for _, line := range restricted {
		if !slices.Contains(normal, line) && !strings.HasPrefix(line, account+"namespace=node-checks ") {
			t.Errorf("the overlay adds %q", line)
		}
	}
}
