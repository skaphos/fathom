/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const sbomIndexRef = "registry.example/skaphos/fathom-operator@sha256:"

// runGenerateSBOMs runs the script with docker and syft replaced: docker
// prints the given platform listing, and syft writes an SBOM naming the digest
// it was given and the architecture in FAKE_ARCH, or the real one if unset.
func runGenerateSBOMs(t *testing.T, listing, fakeArch string, refs ...string) (ok bool, stdout, stderr, out string) {
	t.Helper()
	bin, out := t.TempDir(), t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/usr/bin/env bash\n"+body), 0o700); err != nil { //nolint:gosec // the stub must be executable
			t.Fatal(err)
		}
	}
	write("docker", `printf '%s' "$FAKE_LISTING"`)
	write("syft", `ref="$2"; file="${!#}"; file="${file#spdx-json=}"
arch=amd64; [[ "$ref" == *bbbb ]] && arch=arm64
[[ "$ref" == registry:* ]] || exit 1
echo "{\"referenceLocator\":\"pkg:oci/x@sha256%3A${ref##*:}?arch=${FAKE_ARCH:-$arch}\"}" > "$file"
echo "syft chatter"`)

	cmd := exec.Command("bash", append([]string{"generate-sboms.sh", "1.2.3", out}, refs...)...)
	cmd.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"SYFT="+filepath.Join(bin, "syft"), "FAKE_LISTING="+listing, "FAKE_ARCH="+fakeArch)
	var so, se strings.Builder
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	return err == nil, so.String(), se.String(), out
}

func sbomDigest(c string) string { return "sha256:" + strings.Repeat(c, 64) }

// sbomListing is what buildx prints for a release image, including the
// attestation manifests BuildKit adds.
func sbomListing(platforms ...string) string {
	var b strings.Builder
	for i, platform := range platforms {
		b.WriteString(platform + " " + sbomDigest(string(rune('a'+i))) + "\n")
	}
	return b.String() + "unknown/unknown " + sbomDigest("e") + "\n\n"
}

// TestGenerateSBOMsPerPlatform: one SBOM per platform, and stdout carries only
// the outputs, because it goes to $GITHUB_OUTPUT.
func TestGenerateSBOMsPerPlatform(t *testing.T) {
	ok, stdout, stderr, out := runGenerateSBOMs(t, sbomListing("linux/amd64", "linux/arm64"), "", sbomIndexRef+strings.Repeat("0", 64))
	if !ok {
		t.Fatalf("script failed:\n%s", stderr)
	}
	want := "fathom-operator_amd64=" + sbomDigest("a") + "\nfathom-operator_arm64=" + sbomDigest("b") + "\n"
	if stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		if _, err := os.Stat(filepath.Join(out, "fathom-operator-1.2.3_linux_"+arch+".spdx.json")); err != nil {
			t.Error(err)
		}
	}
}

func TestGenerateSBOMsRejects(t *testing.T) {
	index := sbomIndexRef + strings.Repeat("0", 64)
	both := sbomListing("linux/amd64", "linux/arm64")
	for _, tc := range []struct{ name, listing, arch, ref, want string }{
		{"missing platform", sbomListing("linux/amd64"), "", index, "has platforms 'linux/amd64'"},
		{"new platform", sbomListing("linux/amd64", "linux/arm64", "linux/s390x"), "", index, "linux/s390x"},
		{"not an index", "", "", index, "has platforms ''"},
		{"SBOM of another platform", both, "arm64", index, "does not describe"},
		{"mutable tag", both, "", "registry.example/skaphos/fathom-operator:v1.2.3", "not pinned by digest"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ok, stdout, stderr, _ := runGenerateSBOMs(t, tc.listing, tc.arch, tc.ref)
			if ok || !strings.Contains(stderr, tc.want) {
				t.Fatalf("ok = %v, want a failure mentioning %q:\n%s%s", ok, tc.want, stdout, stderr)
			}
		})
	}
}

// TestReleaseWorkflowAttestsEverySBOM: the script's output names and the
// workflow's attest steps are matched only by spelling, and an unknown output
// reads as empty. Each SBOM needs one step, pairing its digest with its file.
func TestReleaseWorkflowAttestsEverySBOM(t *testing.T) {
	workflow := readReleaseWorkflow(t)
	pair := regexp.MustCompile(`subject-digest: \$\{\{ steps\.sboms\.outputs\.(\S+)_(\w+) \}\}\n\s+sbom-path: dist/sbom/(\S+)-\$\{\{ steps\.vars\.outputs\.version \}\}_linux_(\w+)\.spdx\.json\n`)
	seen := map[string]int{}
	for _, m := range pair.FindAllStringSubmatch(workflow, -1) {
		if m[1] != m[3] || m[2] != m[4] {
			t.Errorf("attest step pairs the digest of %s_%s with the SBOM of %s_%s", m[1], m[2], m[3], m[4])
		}
		seen[m[1]+"_"+m[2]]++
	}
	for _, image := range []string{"fathom-operator", "fathom-probe", "fathom-node-agent"} {
		for _, arch := range []string{"amd64", "arm64"} {
			if got := seen[image+"_"+arch]; got != 1 {
				t.Errorf("%d attest steps for %s_%s, want 1", got, image, arch)
			}
		}
	}
	generate := strings.Index(workflow, "./scripts/generate-sboms.sh")
	firstAttest := strings.Index(workflow, "uses: actions/attest@")
	lastAttest := strings.LastIndex(workflow, "uses: actions/attest@")
	sign := strings.Index(workflow, "cosign sign ")
	if generate < 0 || firstAttest < generate || sign < lastAttest {
		t.Error("SBOMs must be generated, then attested, before the images are signed")
	}
}
