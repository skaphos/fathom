/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package cli

import (
	"context"
	"errors"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	helmchart "github.com/skaphos/fathom/deploy/helm"
)

// upgradeEnv is a cluster with Fathom at version installed by Helm, its CRDs
// recorded at crdVersion and shaped by mutate.
func upgradeEnv(t *testing.T, installed, crdVersion string, mutate func(*apiextensionsv1.CustomResourceDefinition), config map[string]any) *lifecycleEnv {
	t.Helper()
	env := newLifecycleEnv(t, append(liveCRDs(t, crdVersion, mutate), namespaceObj("fathom-system"))...)
	env.rc.seed(helmRelease{Name: "fathom", Namespace: "fathom-system", ChartVersion: installed, Config: config}, true)
	return env
}

// withUpgradePath swaps the embedded declaration for one test.
func withUpgradePath(t *testing.T, raw string) {
	t.Helper()
	old := readUpgradePathFile
	readUpgradePathFile = func() ([]byte, error) { return []byte(raw), nil }
	t.Cleanup(func() { readUpgradePathFile = old })
}

func TestUpgradeCompatibleAppliesCRDsBeforeTheRollout(t *testing.T) {
	withVersion(t, "v0.6.0", true)
	env := upgradeEnv(t, "0.5.1", "0.5.1", func(c *apiextensionsv1.CustomResourceDefinition) {
		if c.Name == dnsCRD {
			spec := crdSchema(c).Properties["spec"]
			delete(spec.Properties, "timeout")
			crdSchema(c).Properties["spec"] = spec
		}
	}, nil)
	before := len(env.log.all())
	out, _, err := execVerb(env.f, "upgrade")
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	events := env.log.all()[before:]
	crd, rel := -1, -1
	for i, e := range events {
		if strings.HasPrefix(e, "update CustomResourceDefinition") && crd < 0 {
			crd = i
		}
		if strings.HasPrefix(e, "release:upgrade") {
			rel = i
		}
	}
	if crd < 0 || rel < 0 || crd > rel {
		t.Errorf("events = %v, want CRD updates before the release upgrade (FR-020)", events)
	}
	for _, want := range []string{"Fathom upgrade plan: v0.5.1 -> v0.6.0", dnsCRD, "update", "Upgraded Fathom to v0.6.0"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestUpgradeRefusals(t *testing.T) {
	const stops = `
floor: 0.5.0
releases:
  - version: 0.6.0
    stop: true
`
	cases := []struct {
		name     string
		cli      string
		decl     string
		env      func(t *testing.T) *lifecycleEnv
		args     []string
		reason   string
		mentions []string
		absent   []string
	}{
		{
			name: "sanctioned incompatible without the flag",
			env: func(t *testing.T) *lifecycleEnv {
				return upgradeEnv(t, "0.5.1", "0.5.1", unboundClusterHealthChildren, nil)
			},
			reason:   reasonAckRequired,
			mentions: []string{"clusterhealths.fathom.skaphos.io ^.status.children", "issues/277", "next: fathomctl upgrade -n fathom-system --accept-incompatible-crds"},
		},
		{
			// Helm compares versions only after the CRDs were applied.
			name: "Kubernetes below the chart's minimum",
			env: func(t *testing.T) *lifecycleEnv {
				env := upgradeEnv(t, "0.5.1", "0.5.1", unboundClusterHealthChildren, nil)
				env.f.serverVersion = func(context.Context, *factory) (string, error) { return "v1.34.13", nil }
				return env
			},
			args:     []string{"--accept-incompatible-crds"},
			reason:   reasonKubernetesUnsupported,
			mentions: []string{"v1.34.13", ">=1.35.0-0", "the installed v0.5.1 was not changed"},
		},
		{
			name: "--yes does not acknowledge",
			env: func(t *testing.T) *lifecycleEnv {
				return upgradeEnv(t, "0.5.1", "0.5.1", unboundClusterHealthChildren, nil)
			},
			args:   []string{"--set", "leaderElect=true"},
			reason: reasonAckRequired,
		},
		{
			name: "unsanctioned incompatible",
			env: func(t *testing.T) *lifecycleEnv {
				return upgradeEnv(t, "0.5.1", "0.5.1", addLegacyProperty, nil)
			},
			reason:   reasonUnsanctioned,
			mentions: []string{dnsCRD, "^.spec", "existingFieldRemoval"},
		},
		{
			name: "scope change",
			env: func(t *testing.T) *lifecycleEnv {
				return upgradeEnv(t, "0.5.1", "0.5.1", func(c *apiextensionsv1.CustomResourceDefinition) {
					if c.Name == dnsCRD {
						c.Spec.Scope = apiextensionsv1.ClusterScoped
					}
				}, nil)
			},
			args:     []string{"--accept-incompatible-crds"},
			reason:   reasonScopeChange,
			mentions: []string{"uninstall --purge-crds --export"},
		},
		{
			name:     "skipped stop",
			cli:      "v0.7.0",
			decl:     stops,
			env:      func(t *testing.T) *lifecycleEnv { return upgradeEnv(t, "0.5.1", "0.5.1", nil, nil) },
			args:     []string{"--accept-incompatible-crds"},
			reason:   reasonStopSkipped,
			mentions: []string{"Upgrade path: v0.5.1 -> v0.6.0 -> v0.7.0", `next: download fathomctl v0.6.0 and run "fathomctl upgrade -n fathom-system"`},
		},
		{
			name:     "below the floor",
			env:      func(t *testing.T) *lifecycleEnv { return upgradeEnv(t, "0.4.1", "", nil, nil) },
			reason:   reasonBelowFloor,
			mentions: []string{"v0.5.x", publishedChart},
		},
		{
			name:     "CLI older than the install",
			env:      func(t *testing.T) *lifecycleEnv { return upgradeEnv(t, "0.7.0", "0.7.0", nil, nil) },
			reason:   reasonDowngrade,
			mentions: []string{"fathomctl v0.7.0"},
		},
		{
			name:     "not installed",
			env:      func(t *testing.T) *lifecycleEnv { return newLifecycleEnv(t) },
			reason:   reasonNotInstalled,
			mentions: []string{"next: fathomctl install"},
		},
		{
			name: "pending release",
			env: func(t *testing.T) *lifecycleEnv {
				env := newLifecycleEnv(t)
				env.rc.seed(helmRelease{Name: "fathom", Namespace: "fathom-system", ChartVersion: "0.5.1", Status: "pending-upgrade", Revision: 2}, true)
				return env
			},
			reason:   reasonReleasePending,
			mentions: []string{"helm rollback"},
		},
		{
			name: "kustomize install",
			env: func(t *testing.T) *lifecycleEnv {
				return newLifecycleEnv(t, managerDeployment("fathom-system", map[string]string{managedByKey: "kustomize"}, true))
			},
			reason:   reasonNotHelm,
			mentions: []string{"kustomize"},
		},
		{
			name: "missing permissions",
			env: func(t *testing.T) *lifecycleEnv {
				env := upgradeEnv(t, "0.5.1", "0.5.1", nil, nil)
				env.denied["update customresourcedefinitions"] = true
				return env
			},
			reason:   reasonMissingPermissions,
			mentions: []string{"update customresourcedefinitions"},
		},
		{
			name: "two releases",
			env: func(t *testing.T) *lifecycleEnv {
				env := upgradeEnv(t, "0.5.1", "0.5.1", nil, nil)
				env.rc.seed(helmRelease{Name: "fathom", Namespace: "fathom-b", ChartVersion: "0.5.1"}, true)
				return env
			},
			reason: reasonMultipleInstalls,
		},
		{
			name:     "image override",
			env:      func(t *testing.T) *lifecycleEnv { return upgradeEnv(t, "0.5.1", "0.5.1", nil, nil) },
			args:     []string{"--set", "nodeAgent.image.digest=" + fakeOperatorDigest},
			reason:   "image values cannot be overridden",
			mentions: []string{"nodeAgent.image.digest"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cli := tc.cli
			if cli == "" {
				cli = "v0.6.0"
			}
			withVersion(t, cli, true)
			if tc.decl != "" {
				withUpgradePath(t, tc.decl)
			}
			env := tc.env(t)
			before := len(env.log.all())
			_, _, err := execVerb(env.f, "upgrade", tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("err = %v, want %s", err, tc.reason)
			}
			for _, m := range tc.mentions {
				if !strings.Contains(err.Error(), m) {
					t.Errorf("error does not mention %q:\n%v", m, err)
				}
			}
			if w := env.log.all()[before:]; len(w) != 0 {
				t.Errorf("refused upgrade changed the cluster: %v", w)
			}
		})
	}
}

// dropped is what the 0.7.0 chart had and the new one does not, and an object that
// Helm never deletes.
const dropped = `
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: {name: fathom-fathom-operator-addon-impersonator, namespace: fathom-system}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata: {name: fathom-fathom-operator-addon-impersonator, namespace: fathom-system}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: kept, annotations: {helm.sh/resource-policy: keep}}
`

// An upgrade is refused up front if the caller cannot delete what the new chart no
// longer has, and only for that (#422). The installed release here is the new
// chart's own render, plus what 0.7.0 had and the new chart does not.
func TestUpgradeNeedsToDeleteWhatTheChartDropped(t *testing.T) {
	withVersion(t, "v0.6.0", true)
	rendered, err := (&helmReleaseClient{renderConfig: offlineConfig}).Render(context.Background(),
		releaseRequest{Name: "fathom", Namespace: "fathom-system", Version: "0.6.0", Upgrade: true})
	if err != nil {
		t.Fatal(err)
	}
	clusterRole, _, ok := strings.Cut(rendered[strings.Index(rendered, "kind: ClusterRole\n"):], "\n---")
	if !ok {
		t.Fatal("the chart renders no ClusterRole")
	}
	without := strings.Replace(rendered, clusterRole, "kind: \"\"", 1)
	for _, tc := range []struct {
		name, manifest string
		denied, args   []string
		// wants are in the refusal; without any, the upgrade runs.
		wants []string
		// broken is set when the error is no refusal.
		broken bool
	}{
		{name: "nothing is dropped", manifest: rendered, denied: []string{"delete roles", "delete rolebindings", "delete clusterroles", "delete serviceaccounts"}},
		{name: "only what is not dropped is denied", manifest: rendered + dropped, denied: []string{"delete clusterroles", "delete clusterrolebindings", "delete serviceaccounts", "delete configmaps"}},
		{
			name: "what is dropped is denied", manifest: rendered + dropped, denied: []string{"delete roles", "delete rolebindings", "delete clusterroles"},
			wants: []string{
				"delete roles.rbac.authorization.k8s.io/fathom-fathom-operator-addon-impersonator in namespace fathom-system",
				"delete rolebindings.rbac.authorization.k8s.io/fathom-fathom-operator-addon-impersonator in namespace fathom-system",
				"no longer has them",
			},
		},
		{name: "what is added does not matter without a rollback", manifest: without, denied: []string{"delete clusterroles"}},
		{
			name: "a rollback deletes what is added", manifest: without, denied: []string{"delete clusterroles"}, args: []string{"--rollback-on-failure"},
			wants: []string{"delete clusterroles.rbac.authorization.k8s.io/", "with --rollback-on-failure"},
		},
		{
			name: "what is dropped cannot be read", manifest: rendered + dropped, denied: []string{"get roles"},
			wants: []string{"lacks: get roles.rbac.authorization.k8s.io/fathom-fathom-operator-addon-impersonator in namespace fathom-system;"},
		},
		{
			name: "a dropped cluster-scoped object", manifest: rendered + "\n---\napiVersion: rbac.authorization.k8s.io/v1\nkind: ClusterRole\nmetadata: {name: old}\n",
			denied: []string{"delete clusterroles"},
			wants:  []string{"lacks: delete clusterroles.rbac.authorization.k8s.io/old (cluster-wide);"},
		},
		{name: "another version of the same object", manifest: strings.ReplaceAll(rendered, "rbac.authorization.k8s.io/v1\n", "rbac.authorization.k8s.io/v1beta1\n"), denied: []string{"delete roles", "delete clusterroles"}},
		{name: "a release without a manifest", denied: []string{"get roles", "delete roles", "delete clusterroles"}},
		{name: "a manifest that is no YAML", manifest: "kind: [", broken: true, wants: []string{"read the installed release's manifest:"}},
		{
			name: "a dropped kind the cluster does not know", manifest: rendered + "\n---\napiVersion: example.com/v1\nkind: Widget\nmetadata: {name: old}\n",
			broken: true, wants: []string{"this upgrade deletes Widget old:"},
		},
		{name: "a dry run deletes nothing", manifest: rendered + dropped, denied: []string{"delete roles"}, args: []string{"--dry-run"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := upgradeEnv(t, "0.5.1", "0.5.1", nil, nil)
			env.rc.releases["fathom-system/fathom"].Manifest = tc.manifest
			for _, permission := range tc.denied {
				env.denied[permission] = true
			}
			before := len(env.log.all())
			_, _, err := execVerb(env.f, "upgrade", tc.args...)
			if len(tc.wants) == 0 {
				if err != nil {
					t.Fatalf("upgrade: %v", err)
				}
				return
			}
			if err == nil || strings.Contains(err.Error(), reasonMissingPermissions) == tc.broken {
				t.Fatalf("err = %v, want %s: %v", err, reasonMissingPermissions, !tc.broken)
			}
			for _, want := range tc.wants {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal does not say %q:\n%v", want, err)
				}
			}
			if strings.Count(err.Error(), "delete clusterroles") > 1 || strings.Contains(err.Error(), "/kept") {
				t.Errorf("the refusal names objects that stay:\n%v", err)
			}
			if w := env.log.all()[before:]; len(w) != 0 {
				t.Errorf("refused upgrade changed the cluster: %v", w)
			}
		})
	}
}

// The new chart's manifest comes from a render, so only a fake can break it.
func TestUpgradeNamesAnUnreadableNewManifest(t *testing.T) {
	err := requireDeletes(context.Background(), nil, nil, &install{}, "kind: [", false)
	if err == nil || !strings.Contains(err.Error(), "read the new chart's manifest:") {
		t.Errorf("err = %v, want it to name the new chart's manifest", err)
	}
}

// An upgrade that failed before Helm deleted anything leaves a revision with the
// new manifest. Helm still deletes what the last deployed revision had, so the
// retry must check for that, and start from that revision's values.
func TestUpgradeRetryComparesWithTheDeployedRevision(t *testing.T) {
	env := replaceEnv(t)
	rel := env.rc.releases["fathom-system/fathom"]
	rel.Config = map[string]any{"leaderElectionID": "deployed.example.com"}
	rendered, err := env.rc.Render(context.Background(), releaseRequest{Name: "fathom", Namespace: "fathom-system", Version: "0.7.0", Values: rel.Config, Upgrade: true})
	if err != nil {
		t.Fatal(err)
	}
	rel.Manifest = rendered + dropped
	env.rc.upgradeErr = errors.New("helm upgrade: the API server went away")
	if _, _, err := execVerb(env.f, "upgrade", "--accept-incompatible-crds", "--set", "leaderElectionID=failed.example.com"); err == nil {
		t.Fatal("the first upgrade did not fail")
	}
	if rel := env.rc.releases["fathom-system/fathom"]; rel.Status != releaseFailed || strings.Contains(rel.Manifest, "addon-impersonator\n") {
		t.Fatalf("the failed revision is %s with the manifest\n%s", rel.Status, rel.Manifest)
	}

	env.rc.upgradeErr = nil
	env.denied["delete roles"] = true
	_, _, err = execVerb(env.f, "upgrade")
	if err == nil || !strings.Contains(err.Error(), "delete roles.rbac.authorization.k8s.io/fathom-fathom-operator-addon-impersonator") {
		t.Fatalf("the retry's err = %v, want the Role the deployed revision still has", err)
	}
	delete(env.denied, "delete roles")
	if _, _, err := execVerb(env.f, "upgrade"); err != nil {
		t.Fatalf("the retry: %v", err)
	}
	if got := env.rc.releases["fathom-system/fathom"].Config["leaderElectionID"]; got != "deployed.example.com" {
		t.Errorf("the retry kept leaderElectionID %v, want the deployed revision's", got)
	}
}

func TestUpgradeAcceptsSanctionedChangesWithTheFlag(t *testing.T) {
	withVersion(t, "v0.6.0", true)
	env := upgradeEnv(t, "0.5.1", "0.5.1", unboundClusterHealthChildren, nil)
	if _, _, err := execVerb(env.f, "upgrade", "--accept-incompatible-crds"); err != nil {
		t.Fatalf("upgrade --accept-incompatible-crds: %v", err)
	}
	got := &apiextensionsv1.CustomResourceDefinition{}
	if err := env.c.Get(context.Background(), client.ObjectKey{Name: "clusterhealths.fathom.skaphos.io"}, got); err != nil {
		t.Fatal(err)
	}
	if crdSchema(got).Properties["status"].Properties["children"].MaxItems == nil {
		t.Error("the sanctioned change was not applied")
	}
}

// Values the release was installed with survive an upgrade; --set wins over
// them; image values a previous revision recorded never survive (FR-007,
// FR-025).
func TestUpgradeValues(t *testing.T) {
	withVersion(t, "v0.6.0", true)
	installed := map[string]any{
		"metrics":     map[string]any{"prometheusRule": map[string]any{"enabled": true}},
		"leaderElect": true,
		"image":       map[string]any{"repository": operatorRepository, "tag": "v0.5.1-custom"},
		"nodeAgent":   map[string]any{"image": map[string]any{"repository": nodeAgentRepository, "digest": fakeProbeDigest}},
	}
	env := upgradeEnv(t, "0.5.1", "0.5.1", nil, installed)
	if _, _, err := execVerb(env.f, "upgrade", "--set", "leaderElect=false"); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	cfg := env.rc.releases["fathom-system/fathom"].Config
	if v, _ := lookupValue(cfg, []string{"metrics", "prometheusRule", "enabled"}); v != true {
		t.Errorf("installed value metrics.prometheusRule.enabled lost: %v", v)
	}
	if v, _ := lookupValue(cfg, []string{"leaderElect"}); v != false {
		t.Errorf("--set leaderElect=false did not win: %v", v)
	}
	if v, _ := lookupValue(cfg, []string{"image", "tag"}); v != "v0.6.0" {
		t.Errorf("image.tag = %v, want the CLI's v0.6.0", v)
	}
	if v, _ := lookupValue(cfg, []string{"image", "digest"}); v != fakeOperatorDigest {
		t.Errorf("image.digest = %v, want the CLI's", v)
	}
	if v, _ := lookupValue(cfg, []string{"nodeAgent", "image", "digest"}); v != fakeNodeAgentDigest {
		t.Errorf("nodeAgent.image.digest = %v, want the CLI's, not the previous release's", v)
	}
}

func TestUpgradeSameVersionIsANoOp(t *testing.T) {
	withVersion(t, "v0.6.0", true)
	env := upgradeEnv(t, "0.6.0", "0.6.0", nil, nil)
	before := len(env.log.all())
	out, _, err := execVerb(env.f, "upgrade")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "nothing to do") {
		t.Errorf("output = %q", out)
	}
	if w := env.log.all()[before:]; len(w) != 0 {
		t.Errorf("no-op upgrade wrote %v", w)
	}
}

// At the same version, value changes still upgrade (adversarial review F4).
func TestUpgradeSameVersionWithValuesUpgrades(t *testing.T) {
	withVersion(t, "v0.6.0", true)
	env := upgradeEnv(t, "0.6.0", "0.6.0", nil, nil)
	if _, _, err := execVerb(env.f, "upgrade", "--set", "leaderElect=false"); err != nil {
		t.Fatalf("upgrade --set: %v", err)
	}
	if env.log.index("release:upgrade") < 0 {
		t.Fatal("--set at the same version was dropped")
	}
	if v := env.rc.releases["fathom-system/fathom"].Config["leaderElect"]; v != false {
		t.Errorf("leaderElect = %v, want false", v)
	}
}

// A dry run is read-only, so it needs no write permissions (F7).
func TestUpgradeDryRunNeedsNoWritePermissions(t *testing.T) {
	withVersion(t, "v0.6.0", true)
	env := upgradeEnv(t, "0.5.1", "0.5.1", olderDNSCheck, nil)
	env.denied["update customresourcedefinitions"] = true
	out, _, err := execVerb(env.f, "upgrade", "--dry-run")
	if err != nil {
		t.Fatalf("read-only dry run refused: %v", err)
	}
	if !strings.Contains(out, "Values:") {
		t.Errorf("table plan omits the values in effect (FR-024):\n%s", out)
	}
}

func TestEmbeddedDeclarationIsTheDefault(t *testing.T) {
	raw, err := readUpgradePathFile()
	if err != nil {
		t.Fatal(err)
	}
	want, _ := helmchart.ReadFile(helmchart.UpgradePathFile)
	if string(raw) != string(want) {
		t.Error("readUpgradePathFile is not the embedded declaration")
	}
}
