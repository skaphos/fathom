/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package scripts

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Masterminds/semver/v3"
	"sigs.k8s.io/kustomize/api/krusty"
	"sigs.k8s.io/kustomize/kyaml/filesys"
)

// TestReleaseAttachesAttestedManifests: install.yaml and the CRD-only
// crds.yaml (skaphos/fathom#442) are rendered by the build-installer task,
// attached to the GitHub Release, and covered by build provenance. Dropping
// one of the three silently ships a release whose documented verification
// fails, or one without the file.
func TestReleaseAttachesAttestedManifests(t *testing.T) {
	t.Parallel()
	taskfile, err := os.ReadFile(filepath.Join("..", "Taskfile.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for file, source := range map[string]string{
		"dist/install.yaml": "config/default",
		"dist/crds.yaml":    "config/crd",
	} {
		if render := "build " + source + " > " + file; !strings.Contains(string(taskfile), render) {
			t.Errorf("Taskfile.yml does not render %s from %s", file, source)
		}
	}

	steps, _ := workflowJobs(t, ".github/workflows/release.yml")["release"]["steps"].([]any)
	if len(steps) == 0 {
		t.Fatal("release.yml: the release job has no steps")
	}
	var attested, attached string
	for _, raw := range steps {
		step, _ := raw.(map[string]any)
		uses, _ := step["uses"].(string)
		with, _ := step["with"].(map[string]any)
		switch {
		case strings.HasPrefix(uses, "actions/attest-build-provenance@"):
			path, _ := with["subject-path"].(string)
			attested += path
		case strings.HasPrefix(uses, "softprops/action-gh-release@"):
			attached, _ = with["files"].(string)
		}
	}
	for _, file := range []string{"dist/install.yaml", "dist/crds.yaml"} {
		if !strings.Contains(attested, file+"\n") {
			t.Errorf("release.yml records no build provenance for %s", file)
		}
		if !strings.Contains(attached, file+"\n") {
			t.Errorf("release.yml does not attach %s to the GitHub Release", file)
		}
	}
}

// renderCRDs builds a kustomization as the build-installer task does and
// returns its CustomResourceDefinitions by name, and how many other objects
// it rendered. It uses the kustomize library at the version go.mod resolves,
// not the CLI the Taskfile pins; see TestKustomizeLibraryTracksTheTaskfileCLI.
func renderCRDs(t *testing.T, dir string) (crds map[string]string, others int) {
	t.Helper()
	rendered, err := krusty.MakeKustomizer(krusty.MakeDefaultOptions()).Run(filesys.MakeFsOnDisk(), filepath.Join("..", dir))
	if err != nil {
		t.Fatalf("kustomize build %s: %v", dir, err)
	}
	crds = map[string]string{}
	for _, resource := range rendered.Resources() {
		if resource.GetKind() != "CustomResourceDefinition" {
			others++
			continue
		}
		manifest, err := resource.AsYAML()
		if err != nil {
			t.Fatalf("%s: %s: %v", dir, resource.GetName(), err)
		}
		crds[resource.GetName()] = string(manifest)
	}
	return crds, others
}

// TestReleaseCRDsFileMatchesInstallManifest: crds.yaml is documented as the
// CRDs of install.yaml and nothing else. The two are separate renderings
// (config/crd and config/default), so a label, patch or replacement added to
// config/default that reaches a CRD would make them differ without any other
// check noticing.
//
// What this proves: with the kustomize library in go.mod, the two
// kustomizations in this tree render the same CRDs, and config/crd renders
// nothing else. What it cannot prove: that the files a release attaches are
// equal. Those are rendered at release time by the kustomize CLI the Taskfile
// pins, which is a different build of the same code, and are not compared
// there. TestKustomizeLibraryTracksTheTaskfileCLI keeps the two within a
// patch release of each other.
func TestReleaseCRDsFileMatchesInstallManifest(t *testing.T) {
	t.Parallel()
	alone, others := renderCRDs(t, "config/crd")
	if others != 0 {
		t.Errorf("config/crd renders %d objects that are not CRDs: crds.yaml must hold CRDs only", others)
	}
	bases, err := filepath.Glob(filepath.Join("..", "config", "crd", "bases", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(alone) == 0 || len(alone) != len(bases) {
		t.Errorf("config/crd renders %d CRDs, config/crd/bases holds %d", len(alone), len(bases))
	}

	installed, _ := renderCRDs(t, "config/default")
	for name, manifest := range alone {
		switch got, found := installed[name]; {
		case !found:
			t.Errorf("install.yaml lacks the CRD %s that crds.yaml holds", name)
		case got != manifest:
			t.Errorf("the CRD %s differs between crds.yaml (config/crd) and install.yaml (config/default)", name)
		}
	}
	for name := range installed {
		if _, found := alone[name]; !found {
			t.Errorf("crds.yaml lacks the CRD %s that install.yaml holds", name)
		}
	}
}

// kustomizeLibraries reads the versions of the two kustomize libraries a
// go.mod requires.
func kustomizeLibraries(t *testing.T, gomod string) map[string]*semver.Version {
	t.Helper()
	raw, err := os.ReadFile(gomod)
	if err != nil {
		t.Fatal(err)
	}
	versions := map[string]*semver.Version{}
	for _, library := range []string{"api", "kyaml"} {
		m := regexp.MustCompile(`(?m)^\s*(?:require\s+)?sigs\.k8s\.io/kustomize/` + library + ` (v\S+)`).FindSubmatch(raw)
		if m == nil {
			t.Fatalf("%s does not require sigs.k8s.io/kustomize/%s", gomod, library)
		}
		version, err := semver.NewVersion(string(m[1]))
		if err != nil {
			t.Fatalf("%s: kustomize/%s %s: %v", gomod, library, m[1], err)
		}
		versions[library] = version
	}
	return versions
}

// TestKustomizeLibraryTracksTheTaskfileCLI: the equality test above renders
// with the kustomize library in go.mod, and a release renders with the CLI
// the Taskfile runs. The CLI is built from the same two libraries, at the
// versions its own go.mod names. This fails when ours differ from those by
// more than a patch release, so the test does not go on vouching for a
// renderer the release no longer uses.
//
// It asks the Go module cache, or the module proxy, for the CLI's go.mod.
// Without network and without a cached copy it is skipped, except in CI,
// where it has to run.
func TestKustomizeLibraryTracksTheTaskfileCLI(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("may ask the Go module proxy for the kustomize CLI's go.mod")
	}
	taskfile, err := os.ReadFile(filepath.Join("..", "Taskfile.yml"))
	if err != nil {
		t.Fatal(err)
	}
	cli := regexp.MustCompile(`sigs\.k8s\.io/kustomize/kustomize/v[0-9]+@v[0-9]+\.[0-9]+\.[0-9]+`).Find(taskfile)
	if cli == nil {
		t.Fatal("Taskfile.yml no longer runs a pinned sigs.k8s.io/kustomize/kustomize CLI")
	}
	out, err := exec.Command("go", "list", "-m", "-json", string(cli)).Output()
	var module struct{ GoMod string }
	if err == nil {
		err = json.Unmarshal(out, &module)
	}
	if err != nil || module.GoMod == "" {
		if os.Getenv("CI") != "" {
			t.Fatalf("cannot read the go.mod of %s: %v\n%s", cli, err, out)
		}
		t.Skipf("cannot read the go.mod of %s (offline?): %v", cli, err)
	}
	theirs := kustomizeLibraries(t, module.GoMod)
	ours := kustomizeLibraries(t, filepath.Join("..", "go.mod"))
	for library, want := range theirs {
		got := ours[library]
		if got.Major() != want.Major() || got.Minor() != want.Minor() {
			t.Errorf("go.mod has sigs.k8s.io/kustomize/%s %s, and %s is built with %s: "+
				"bring them within a patch release of each other", library, got, cli, want)
		}
	}
}
