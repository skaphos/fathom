/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// E2E_LIFECYCLE_VERSIONS (Taskfile.yml) names every version the lifecycle
// shard tags the locally built images under. The alpha-to-v1 scenario builds
// its CLI at the newest upgrade stop, so that version must be in the list
// whether or not the pair is overridden; otherwise the scenario's install
// pulls published images instead of testing the local build.

func lifecycleVersionsSnippet(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "Taskfile.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Vars map[string]any `json:"vars"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse Taskfile.yml: %v", err)
	}
	v, _ := doc.Vars["E2E_LIFECYCLE_VERSIONS"].(map[string]any)
	sh, _ := v["sh"].(string)
	if sh == "" {
		t.Fatal("Taskfile.yml has no vars.E2E_LIFECYCLE_VERSIONS.sh")
	}
	return sh
}

// newestStop is the stop the scenario upgrades to, read the way the Taskfile
// reads it: the newest release marked stop.
func newestStop(t *testing.T) string {
	t.Helper()
	stop := ""
	for _, r := range readUpgradePath(t).Releases {
		if r.Stop {
			stop = r.Version
		}
	}
	if stop == "" {
		t.Fatal("upgrade-path.yaml declares no stop")
	}
	return stop
}

func TestE2ELifecycleVersionsAlwaysIncludeTheUpgradeStop(t *testing.T) {
	snippet := lifecycleVersionsSnippet(t)
	stop := newestStop(t)
	cases := []struct {
		name, override string
		wantPrefix     []string
	}{
		{name: "default"},
		{name: "two-version override", override: "0.6.0 0.6.1", wantPrefix: []string{"0.6.0", "0.6.1"}},
		{name: "override already naming the stop", override: "0.6.0 0.6.1 " + stop, wantPrefix: []string{"0.6.0", "0.6.1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("sh", "-c", snippet)
			cmd.Dir = ".."
			cmd.Env = append(os.Environ(), "E2E_LIFECYCLE_VERSIONS="+tc.override)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("run snippet: %v", err)
			}
			got := strings.Fields(string(out))
			n := 0
			for i, v := range got {
				if v == stop {
					n++
				}
				if i < len(tc.wantPrefix) && v != tc.wantPrefix[i] {
					t.Errorf("versions = %v, want them to start with %v", got, tc.wantPrefix)
				}
			}
			if n != 1 {
				t.Errorf("versions = %v, want the upgrade stop %s exactly once", got, stop)
			}
			if len(got) != 3 {
				t.Errorf("versions = %v, want the pair and the stop", got)
			}
		})
	}
}
