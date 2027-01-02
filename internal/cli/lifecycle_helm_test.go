/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"helm.sh/helm/v4/pkg/action"
	"helm.sh/helm/v4/pkg/chart/common"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/kube"
	kubefake "helm.sh/helm/v4/pkg/kube/fake"
	"helm.sh/helm/v4/pkg/storage"
	"helm.sh/helm/v4/pkg/storage/driver"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/version"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	helmchart "github.com/skaphos/fathom/deploy/helm"
)

// memoryHelm is the production helmReleaseClient over Helm's in-memory
// release store and a kube client that only prints: the real action wiring,
// no cluster.
func memoryHelm(t *testing.T) *helmReleaseClient {
	t.Helper()
	mem := driver.NewMemory()
	return &helmReleaseClient{
		newConfig: func(namespace string) (*action.Configuration, error) {
			mem.SetNamespace(namespace)
			cfg := action.NewConfiguration(action.ConfigurationSetLogger(slog.NewTextHandler(io.Discard, nil)))
			cfg.Releases = storage.Init(mem)
			cfg.KubeClient = &kubefake.PrintingKubeClient{Out: io.Discard}
			cfg.Capabilities = offlineConfig().Capabilities
			return cfg, nil
		},
		renderConfig: offlineConfig,
	}
}

func TestHelmReleaseClientRoundTrip(t *testing.T) {
	ctx := context.Background()
	h := memoryHelm(t)
	req := releaseRequest{Name: "fathom", Namespace: "fathom-system", Version: "0.6.0", Values: imageValues("0.6.0"), Timeout: time.Second}

	installed, err := h.Install(ctx, req)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if installed.Revision != 1 || installed.Status != releaseDeployed || installed.AppVersion != "0.6.0" || installed.ChartName != chartName {
		t.Errorf("installed = %+v", installed)
	}
	if installed.Labels[installedByLabel] != installedByCLI {
		t.Errorf("labels = %v, want %s=%s", installed.Labels, installedByLabel, installedByCLI)
	}

	list, err := h.List(ctx, []string{"fathom-system", "elsewhere"})
	if err != nil || len(list) != 1 || list[0].Name != "fathom" {
		t.Fatalf("List = %+v, %v", list, err)
	}

	req.Version, req.ReuseValues = "0.7.0", true
	req.Values = mergeValues(map[string]any{"leaderElect": true}, imageValues("0.7.0"))
	upgraded, err := h.Upgrade(ctx, req)
	if err != nil {
		t.Fatalf("Upgrade: %v", err)
	}
	if upgraded.Revision != 2 || upgraded.AppVersion != "0.7.0" {
		t.Errorf("upgraded = %+v", upgraded)
	}

	if err := h.Rollback(ctx, "fathom", "fathom-system", time.Second); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	list, _ = h.List(ctx, []string{"fathom-system"})
	if len(list) != 1 || list[0].Revision != 3 || list[0].AppVersion != "0.6.0" {
		t.Errorf("after rollback = %+v, want revision 3 at 0.6.0", list)
	}

	if err := h.Uninstall(ctx, "fathom", "fathom-system", time.Second); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if list, _ = h.List(ctx, []string{"fathom-system"}); len(list) != 0 {
		t.Errorf("after uninstall List = %+v, want none", list)
	}
	// Uninstalling what is already gone is not an error.
	if err := h.Uninstall(ctx, "fathom", "fathom-system", time.Second); err != nil {
		t.Errorf("second Uninstall: %v", err)
	}
}

// A failed latest revision comes with the last deployed one, which Helm upgrades
// from. Without any, there is only the failed one.
func TestHelmReleaseClientListsTheDeployedRevision(t *testing.T) {
	ctx := context.Background()
	h := memoryHelm(t)
	req := releaseRequest{Name: "fathom", Namespace: "fathom-system", Version: "0.6.0", Values: imageValues("0.6.0"), Timeout: time.Second}
	if _, err := h.Install(ctx, req); err != nil {
		t.Fatal(err)
	}
	list, err := h.List(ctx, []string{"fathom-system"})
	if err != nil || len(list) != 1 || list[0].Deployed != nil || !strings.Contains(list[0].Manifest, "kind: ClusterRole\n") {
		t.Fatalf("List = %+v, %v; want the deployed revision with its manifest and no other", list, err)
	}

	newConfig := h.newConfig
	h.newConfig = func(namespace string) (*action.Configuration, error) {
		cfg, err := newConfig(namespace)
		if err == nil {
			cfg.KubeClient = &kubefake.FailingKubeClient{PrintingKubeClient: kubefake.PrintingKubeClient{Out: io.Discard}, UpdateError: errors.New("the API server went away")}
		}
		return cfg, err
	}
	req.Version, req.Values, req.ReuseValues = "0.7.0", mergeValues(imageValues("0.7.0"), map[string]any{"leaderElect": false}), true
	if _, err := h.Upgrade(ctx, req); err == nil {
		t.Fatal("the upgrade did not fail")
	}
	list, err = h.List(ctx, []string{"fathom-system"})
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %+v, %v", list, err)
	}
	latest, from := list[0], list[0].upgradesFrom()
	if latest.Revision != 2 || latest.Status != releaseFailed || from.Revision != 1 || from.AppVersion != "0.6.0" {
		t.Errorf("latest revision %d (%s), upgrades from %d at %s; want 2 (failed), 1 at 0.6.0", latest.Revision, latest.Status, from.Revision, from.AppVersion)
	}
	if strings.Contains(latest.Manifest, "-leader-election\n") || !strings.Contains(from.Manifest, "-leader-election\n") {
		t.Error("the two revisions do not have their own manifests")
	}

	never := memoryHelm(t)
	working := never.newConfig
	never.newConfig = func(namespace string) (*action.Configuration, error) {
		cfg, err := working(namespace)
		if err == nil {
			cfg.KubeClient = &kubefake.FailingKubeClient{PrintingKubeClient: kubefake.PrintingKubeClient{Out: io.Discard}, WaitError: errors.New("the API server went away")}
		}
		return cfg, err
	}
	if _, err := never.Install(ctx, req); err == nil {
		t.Fatal("the install did not fail")
	}
	list, err = never.List(ctx, []string{"fathom-system"})
	if err != nil || len(list) != 1 || list[0].Status != releaseFailed || list[0].Deployed != nil || list[0].upgradesFrom().Revision != 1 {
		t.Errorf("after a failed install List = %+v, %v; want the failed revision alone", list, err)
	}
}

// A newer chart that adds a default its templates read must upgrade a release
// made from the older chart: the new defaults are kept and the release's own
// values laid over them (adversarial review F1; Helm's ReuseValues would
// substitute the old chart's defaults and fail the render).
func TestHelmReleaseClientUpgradeKeepsTheNewChartsDefaults(t *testing.T) {
	ctx := context.Background()
	h := memoryHelm(t)
	if _, err := h.Install(ctx, releaseRequest{Name: "fathom", Namespace: "fathom-system", Version: "0.5.1",
		Values: mergeValues(map[string]any{"leaderElect": false}, imageValues("0.5.1"))}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	h.loadChart = func(version string) (*chart.Chart, error) {
		c, err := helmchart.Load(version)
		if err != nil {
			return nil, err
		}
		c.Values["newFeature"] = map[string]any{"enabled": false}
		c.Templates = append(c.Templates, &common.File{
			Name: "templates/new-feature.yaml",
			Data: []byte("{{- if .Values.newFeature.enabled }}\nkind: ConfigMap\n{{- end }}\n"),
		})
		return c, nil
	}
	rel, err := h.Upgrade(ctx, releaseRequest{Name: "fathom", Namespace: "fathom-system", Version: "0.6.0",
		Values: imageValues("0.6.0"), ReuseValues: true})
	if err != nil {
		t.Fatalf("upgrade to a chart with a new default: %v", err)
	}
	if rel.Config["leaderElect"] != false {
		t.Errorf("the release's own value was lost: leaderElect = %v", rel.Config["leaderElect"])
	}
}

// fathomctl applies through Helm as field manager "helm" whatever its binary
// is called, so fathomctl and the helm CLI never conflict on a release's
// fields (found by the lifecycle e2e: a renamed binary conflicted on every
// object).
func TestHelmReleaseClientUsesHelmsFieldManager(t *testing.T) {
	old := kube.ManagedFieldsManager
	t.Cleanup(func() { kube.ManagedFieldsManager = old })
	kube.ManagedFieldsManager = ""
	if _, err := newHelmReleaseClient(newFactory()); err != nil {
		t.Fatal(err)
	}
	if kube.ManagedFieldsManager != "helm" {
		t.Errorf("field manager = %q, want helm", kube.ManagedFieldsManager)
	}
}

// Other charts' releases in the same namespace are not Fathom installs.
func TestHelmReleaseClientListFiltersByChart(t *testing.T) {
	ctx := context.Background()
	h := memoryHelm(t)
	if _, err := h.Install(ctx, releaseRequest{Name: "fathom", Namespace: "shared", Version: "0.6.0", Values: imageValues("0.6.0")}); err != nil {
		t.Fatal(err)
	}
	list, err := h.List(ctx, []string{"shared"})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		if r.ChartName != chartName {
			t.Errorf("listed a %s release", r.ChartName)
		}
	}
}

func TestHelmReleaseClientRenderValidatesTheSchema(t *testing.T) {
	h := memoryHelm(t)
	_, err := h.Render(context.Background(), releaseRequest{
		Name: "fathom", Namespace: "fathom-system", Version: "0.6.0",
		Values: map[string]any{"leaderElect": "sometimes"},
	})
	if err == nil || !strings.Contains(err.Error(), "leaderElect") {
		t.Errorf("Render err = %v, want a schema violation naming leaderElect", err)
	}
	manifest, err := h.Render(context.Background(), releaseRequest{Name: "fathom", Namespace: "fathom-system", Version: "0.6.0", Values: imageValues("0.6.0")})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !strings.Contains(manifest, "kind: Deployment") {
		t.Error("rendered manifest has no Deployment")
	}
	if strings.Contains(manifest, "kind: CustomResourceDefinition") {
		t.Error("rendered manifest includes CRDs; the CLI applies them itself")
	}
}

func TestHelmReleaseClientMergeValuesUsesHelmSemantics(t *testing.T) {
	h := memoryHelm(t)
	vals, err := h.MergeValues(valueFlags{
		sets:       []string{"replicaCount=2", "metrics.prometheusRule.enabled=true"},
		setStrings: []string{"leaderElectionID=12345"},
		setJSON:    []string{`resources={"limits":{"cpu":"1"}}`},
	})
	if err != nil {
		t.Fatal(err)
	}
	if vals["replicaCount"] != int64(2) {
		t.Errorf("replicaCount = %#v, want int64 2", vals["replicaCount"])
	}
	if vals["leaderElectionID"] != "12345" {
		t.Errorf("--set-string kept the string: %#v", vals["leaderElectionID"])
	}
	if _, err := h.MergeValues(valueFlags{files: []string{"/nonexistent/values.yaml"}}); err == nil {
		t.Error("a missing values file was accepted")
	}
}

// The preflight must decide exactly as Helm does when it creates the release:
// stricter blocks a good cluster, looser lets CRDs change before Helm refuses.
// The last three are versions Helm itself cannot parse from a live cluster.
func TestPreflightKubernetesVersionAgreesWithHelm(t *testing.T) {
	ctx := context.Background()
	for version, want := range map[string]bool{
		"v1.34.13":            false,
		"v1.34.9-eks-1234567": false,
		"v1.35.0":             true,
		"v1.35.0-eks-1234567": true,
		"v1.35.4-gke.100":     true,
		"v1.35.2+k3s1":        true,
		"v1.38.0":             true,
		"v1.35.4-01":          false,
		"v1.35.4-eks_1":       false,
		"v1.35.4+k3s_1":       false,
	} {
		t.Run(version, func(t *testing.T) {
			h := memoryHelm(t)
			newConfig := h.newConfig
			h.newConfig = func(namespace string) (*action.Configuration, error) {
				cfg, err := newConfig(namespace)
				if err == nil {
					// As Helm fills it in from a live cluster's /version.
					cfg.Capabilities.KubeVersion = common.KubeVersion{Version: version}
				}
				return cfg, err
			}
			_, helmErr := h.Install(ctx, releaseRequest{Name: "fathom", Namespace: "fathom-system", Version: "1.0.0", Values: imageValues("1.0.0"), Timeout: time.Second})
			if accepted := helmErr == nil; accepted != want {
				t.Errorf("Helm accepted = %v, want %v (%v)", accepted, want, helmErr)
			}
			f := newFactory()
			f.serverVersion = func(context.Context, *factory) (string, error) { return version, nil }
			_, err := preflightKubernetesVersion(ctx, f, "1.0.0", nil)
			if accepted := err == nil; accepted != want {
				t.Errorf("preflight accepted = %v, want %v (%v)", accepted, want, err)
			}
		})
	}
}

// helmBackedReleases runs the real Helm action first, so its version check
// counts, and then the fake, which plays the cluster's part of the release.
type helmBackedReleases struct {
	*fakeReleaseClient
	helm *helmReleaseClient
}

func (r *helmBackedReleases) Install(ctx context.Context, req releaseRequest) (*helmRelease, error) {
	if _, err := r.helm.Install(ctx, req); err != nil {
		return nil, err
	}
	return r.fakeReleaseClient.Install(ctx, req)
}

func (r *helmBackedReleases) Upgrade(ctx context.Context, req releaseRequest) (*helmRelease, error) {
	if _, err := r.helm.Upgrade(ctx, req); err != nil {
		return nil, err
	}
	return r.fakeReleaseClient.Upgrade(ctx, req)
}

// While a control plane is being upgraded, one API server can report the
// minimum and the next an older version. The verbs must decide once, before
// the CRDs change: a refusal from Helm's own reading would come after.
func TestLifecycleDecidesOnOneKubernetesVersionReading(t *testing.T) {
	// Helm's client getter loads the default kubeconfig even with a server
	// set; keep the developer's own out of the test.
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "none"))
	for _, verb := range []string{"install", "upgrade"} {
		t.Run(verb, func(t *testing.T) {
			withVersion(t, "v0.6.0", true)
			var env *lifecycleEnv
			if verb == "install" {
				env = newLifecycleEnv(t, namespaceObj("fathom-system"))
			} else {
				env = upgradeEnv(t, "0.5.1", "0.5.1", nil, nil)
			}

			// The first reading is supported, every later one is not.
			var readings atomic.Int32
			write := func(w http.ResponseWriter, v any) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(v)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/version":
					v := version.Info{Major: "1", Minor: "34", GitVersion: "v1.34.9"}
					if readings.Add(1) == 1 {
						v = version.Info{Major: "1", Minor: "35", GitVersion: "v1.35.0"}
					}
					write(w, v)
				case "/api":
					write(w, metav1.APIVersions{Versions: []string{"v1"}})
				case "/api/v1":
					write(w, metav1.APIResourceList{GroupVersion: "v1"})
				case "/apis":
					write(w, metav1.APIGroupList{})
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			helm := memoryHelm(t)
			if verb == "upgrade" {
				if _, err := helm.Install(context.Background(), releaseRequest{Name: "fathom", Namespace: "fathom-system", Version: "0.5.1", Values: imageValues("0.5.1")}); err != nil {
					t.Fatal(err)
				}
			}
			newConfig, cache := helm.newConfig, t.TempDir()
			helm.newConfig = func(namespace string) (*action.Configuration, error) {
				cfg, err := newConfig(namespace)
				if err != nil {
					return nil, err
				}
				flags := genericclioptions.NewConfigFlags(false)
				flags.APIServer, flags.CacheDir = &srv.URL, &cache
				cfg.RESTClientGetter = flags
				cfg.Capabilities = nil // as in production: Helm asks the cluster
				return cfg, nil
			}
			env.f.newReleaseClient = func(*factory) (releaseClient, error) {
				return &helmBackedReleases{fakeReleaseClient: env.rc, helm: helm}, nil
			}
			env.f.clientConfig = func(*globalOptions) clientcmd.ClientConfig {
				return stubClientConfig{cfg: &rest.Config{Host: srv.URL}, namespace: "team-a"}
			}
			env.f.serverVersion = discoverServerVersion

			if _, _, err := execVerb(env.f, verb); err != nil {
				t.Fatalf("%s: %v\nwrites: %v", verb, err, env.log.all())
			}
			if n := readings.Load(); n != 1 {
				t.Errorf("the Kubernetes version was read %d times, want once", n)
			}
		})
	}
}
