/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package scripts

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// TestKubernetesFloorInSync enforces ADR 0011: Fathom supports the Kubernetes
// minor it is built against and the two before it. Moving the k8s.io modules
// fails this test until ENVTEST_MIN_K8S_VERSION, the version
// `task test:min-k8s` tests, and every place that states it move too.
func TestKubernetesFloorInSync(t *testing.T) {
	taskfile := readKubernetesVersions(t)
	current := goModKubernetesMinor(t)
	if want := fmt.Sprintf("1.%d", current); taskfile.Vars.Current != want {
		t.Errorf("ENVTEST_K8S_VERSION = %q, want %q to match k8s.io/api in go.mod", taskfile.Vars.Current, want)
	}
	minor := fmt.Sprintf("1.%d", current-2)
	floor := minor + ".0"
	if taskfile.Vars.Floor != floor {
		t.Errorf("ENVTEST_MIN_K8S_VERSION = %q, want %q: the k8s.io minor in go.mod minus two (ADR 0011)", taskfile.Vars.Floor, floor)
	}

	var chart struct {
		KubeVersion string `json:"kubeVersion"`
	}
	readFloorYAML(t, "deploy/helm/fathom-operator/Chart.yaml", &chart)
	if want := ">=" + floor + "-0"; chart.KubeVersion != want {
		t.Errorf("Chart.yaml kubeVersion = %q, want %q", chart.KubeVersion, want)
	}

	var csv struct {
		Spec struct {
			MinKubeVersion string `json:"minKubeVersion"`
		} `json:"spec"`
	}
	readFloorYAML(t, "config/manifests/bases/fathom.clusterserviceversion.yaml", &csv)
	if csv.Spec.MinKubeVersion != floor {
		t.Errorf("CSV minKubeVersion = %q, want %q", csv.Spec.MinKubeVersion, floor)
	}

	supported := fmt.Sprintf("Kubernetes %s to 1.%d", minor, current)
	for doc, phrases := range map[string][]string{
		"README.md":  {supported},
		"RELEASE.md": {supported, "Upgrade Kubernetes to " + minor + " or later"},
		"docs/guides/getting-started.md": {
			supported,
			"running Kubernetes " + minor + " or later",
			"server version is " + minor + " or later",
			"the objects the operator creates on " + minor + ",",
			fmt.Sprintf("the end-to-end suite on v1.%d.", current),
			fmt.Sprintf("For 1.31 to 1.%d that is a support decision", current-3),
		},
		"docs/guides/agent-operations.md": {"must be " + minor + " or later"},
	} {
		raw, err := os.ReadFile(filepath.Join("..", doc))
		if err != nil {
			t.Fatal(err)
		}
		// Compare across line wraps.
		text := strings.Join(strings.Fields(string(raw)), " ")
		for _, want := range phrases {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not say %q", doc, want)
			}
		}
	}
}

// kubernetesVersions are the Taskfile's Kubernetes version settings.
type kubernetesVersions struct {
	Vars struct {
		Current string `json:"ENVTEST_K8S_VERSION"`
		Floor   string `json:"ENVTEST_MIN_K8S_VERSION"`
	} `json:"vars"`
}

func readKubernetesVersions(t *testing.T) kubernetesVersions {
	t.Helper()
	var v kubernetesVersions
	readFloorYAML(t, "Taskfile.yml", &v)
	return v
}

// goModKubernetesMinor returns N for the k8s.io/api v0.N.x requirement.
func goModKubernetesMinor(t *testing.T) int {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	// A replacement would decide the real version, and the requirement below
	// would then say something untrue.
	if regexp.MustCompile(`(?m)^\s*(replace\s+)?k8s\.io/api(\s+v\S+)?\s+=>`).Match(raw) {
		t.Fatal("go.mod replaces k8s.io/api; teach this test which Kubernetes minor the replacement is")
	}
	m := regexp.MustCompile(`(?m)^\s*k8s\.io/api v0\.(\d+)\.`).FindSubmatch(raw)
	if m == nil {
		t.Fatal("go.mod does not require k8s.io/api v0.N.x")
	}
	minor, err := strconv.Atoi(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	return minor
}

func readFloorYAML(t *testing.T, path string, into any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", path))
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(raw, into); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
}
