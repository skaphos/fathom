/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package scripts

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Masterminds/semver/v3"
	"sigs.k8s.io/yaml"
)

// The upgrade-path declaration is what every later fathomctl reads to decide
// which upgrades it may perform (skaphos/fathom#330, contracts/upgrade-path.md).
// It must not fall behind the crd-compat allowlist, and released entries must
// never change, or a CLI built later would plan against rewritten history.

const upgradePathFile = "deploy/helm/fathom-operator/upgrade-path.yaml"

type upgradePathDoc struct {
	Floor    string `json:"floor"`
	Releases []struct {
		Version    string `json:"version"`
		Stop       bool   `json:"stop,omitempty"`
		Sanctioned []struct {
			CRD    string `json:"crd"`
			Path   string `json:"path"`
			Reason string `json:"reason"`
			Issue  string `json:"issue"`
		} `json:"sanctioned,omitempty"`
	} `json:"releases"`
}

func parseUpgradePathDoc(t *testing.T, raw []byte) upgradePathDoc {
	t.Helper()
	var doc upgradePathDoc
	if err := yaml.UnmarshalStrict(raw, &doc); err != nil {
		t.Fatalf("parse upgrade-path declaration: %v", err)
	}
	return doc
}

func readUpgradePath(t *testing.T) upgradePathDoc {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", upgradePathFile))
	if err != nil {
		t.Fatalf("read %s: %v", upgradePathFile, err)
	}
	return parseUpgradePathDoc(t, raw)
}

// upgradePathAt reads the declaration as it was at a tag of the clone in dir.
// A tag from before the declaration existed has none.
func upgradePathAt(t *testing.T, dir, tag string) (doc upgradePathDoc, found bool) {
	t.Helper()
	cmd := exec.Command("git", "show", tag+":"+upgradePathFile)
	cmd.Dir = dir
	raw, err := cmd.Output()
	if err != nil {
		return doc, false
	}
	return parseUpgradePathDoc(t, raw), true
}

func TestUpgradePathDeclarationIsWellFormed(t *testing.T) {
	doc := readUpgradePath(t)
	if _, err := semver.StrictNewVersion(doc.Floor); err != nil {
		t.Fatalf("floor %q: %v", doc.Floor, err)
	}
	var prev *semver.Version
	for i, r := range doc.Releases {
		v, err := semver.StrictNewVersion(r.Version)
		if err != nil {
			t.Fatalf("releases[%d].version %q: %v", i, r.Version, err)
		}
		if prev != nil && !v.GreaterThan(prev) {
			t.Errorf("releases[%d].version %s does not increase on %s", i, v, prev)
		}
		prev = v
		for j, s := range r.Sanctioned {
			if s.CRD == "" || s.Path == "" || s.Reason == "" || s.Issue == "" {
				t.Errorf("releases[%d].sanctioned[%d] needs crd, path, reason and issue: %+v", i, j, s)
			}
		}
	}
}

// Released entries are append-only: anything at or below the latest published
// release must match that release's copy exactly. The baseline is the latest
// published release, not the highest tag (latestReleaseTag, in
// published_release_gate_test.go): an entry for a version that was tagged and
// never published is not history anyone depends on.
func TestUpgradePathReleasedEntriesAreUnchanged(t *testing.T) {
	tag, tagVersion := latestReleaseTag(t)
	released, found := upgradePathAt(t, ".", tag)
	if !found {
		t.Skipf("%s has no %s (it predates the declaration)", tag, upgradePathFile)
	}
	for _, v := range releasedHistoryViolations(released, readUpgradePath(t), tag, tagVersion) {
		t.Error(v)
	}
}

// releasedHistoryViolations compares the declaration with the copy released
// at tag: the floor and every entry at or below the tag are fixed, and no
// entry at or below it may be added.
func releasedHistoryViolations(released, current upgradePathDoc, tag string, tagVersion *semver.Version) []string {
	var out []string
	if current.Floor != released.Floor {
		out = append(out, fmt.Sprintf("floor changed from %s (at %s) to %s; it is never changed once released", released.Floor, tag, current.Floor))
	}
	byVersion := map[string]any{}
	for _, r := range current.Releases {
		byVersion[r.Version] = r
	}
	releasedVersions := map[string]bool{}
	for _, r := range released.Releases {
		releasedVersions[r.Version] = true
	}
	for _, r := range current.Releases {
		if !semver.MustParse(r.Version).GreaterThan(tagVersion) && !releasedVersions[r.Version] {
			out = append(out, fmt.Sprintf("entry %s is at or below %s but was not in that release's declaration; released history is never added to", r.Version, tag))
		}
	}
	for _, r := range released.Releases {
		if semver.MustParse(r.Version).GreaterThan(tagVersion) {
			continue
		}
		got, ok := byVersion[r.Version]
		if !ok {
			out = append(out, fmt.Sprintf("released entry %s was removed", r.Version))
			continue
		}
		if !reflect.DeepEqual(got, any(r)) {
			out = append(out, fmt.Sprintf("released entry %s was edited:\n got %+v\nwant %+v", r.Version, got, r))
		}
	}
	return out
}

func TestReleasedHistoryViolations(t *testing.T) {
	parse := func(src string) upgradePathDoc { return parseUpgradePathDoc(t, []byte(src)) }
	released := parse("floor: 0.5.0\nreleases:\n- version: 0.5.0\n- version: 0.6.0\n")
	cases := map[string]struct {
		current string
		want    []string
	}{
		"appended after the tag": {current: "floor: 0.5.0\nreleases:\n- version: 0.5.0\n- version: 0.6.0\n- version: 0.7.0\n"},
		"floor changed":          {current: "floor: 0.4.0\nreleases:\n- version: 0.5.0\n- version: 0.6.0\n", want: []string{"floor changed"}},
		"released entry removed": {current: "floor: 0.5.0\nreleases:\n- version: 0.6.0\n", want: []string{"0.5.0 was removed"}},
		"released entry edited":  {current: "floor: 0.5.0\nreleases:\n- version: 0.5.0\n- version: 0.6.0\n  stop: true\n", want: []string{"0.6.0 was edited"}},
		"entry backdated":        {current: "floor: 0.5.0\nreleases:\n- version: 0.5.0\n- version: 0.5.5\n- version: 0.6.0\n", want: []string{"entry 0.5.5 is at or below v0.6.0"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := releasedHistoryViolations(released, parse(tc.current), "v0.6.0", semver.MustParse("0.6.0"))
			if len(got) != len(tc.want) {
				t.Fatalf("violations = %q, want %d matching %q", got, len(tc.want), tc.want)
			}
			for i, w := range tc.want {
				if !strings.Contains(got[i], w) {
					t.Errorf("violation %d = %q, want it to mention %q", i, got[i], w)
				}
			}
		})
	}
}

// sanctionedFindings runs the crd-compat gate and returns its SANCTIONED
// findings as "crd path". The report prints each CRD as a heading line and
// its findings indented beneath it.
func sanctionedFindings(t *testing.T, env map[string]string) []string {
	t.Helper()
	ok, out := runCRDCompat(t, env)
	if !ok {
		t.Fatalf("crd-compat gate failed; fix it first:\n%s", out)
	}
	return parseSanctioned(out)
}

func parseSanctioned(report string) []string {
	var findings []string
	crd := ""
	sc := bufio.NewScanner(strings.NewReader(report))
	for sc.Scan() {
		line := sc.Text()
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "    ") && strings.HasSuffix(trimmed, "finding(s)"):
			crd = strings.SplitN(trimmed, ":", 2)[0]
		case strings.HasPrefix(trimmed, "SANCTIONED "):
			path := strings.Fields(strings.TrimPrefix(trimmed, "SANCTIONED "))[0]
			findings = append(findings, crd+" "+path)
		}
	}
	return findings
}

func TestParseSanctionedReadsTheGateReport(t *testing.T) {
	report := `check-crd-compat: baseline is release tag v0.5.1
  OK addonchecks.fathom.skaphos.io: compatible
  clusterhealths.fathom.skaphos.io: 1 finding(s)
    SANCTIONED ^.status.children (maxItems): capped — https://example.test/277
  healthchecks.fathom.skaphos.io: 2 finding(s)
    SANCTIONED ^.spec.checkRef.apiVersion (maxLength): bounded — https://example.test/267
    INCOMPATIBLE ^.spec.other (type):
check-crd-compat: OK`
	got := parseSanctioned(report)
	want := []string{"clusterhealths.fathom.skaphos.io ^.status.children", "healthchecks.fathom.skaphos.io ^.spec.checkRef.apiVersion"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseSanctioned = %v, want %v", got, want)
	}
}

// Every change the crd-compat gate sanctions for the upcoming release is
// recorded in the declaration's single unreleased entry, so fathomctl can
// tell users about it and require --accept-incompatible-crds.
func TestUpgradePathRecordsEverySanctionedFinding(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the crd-compat gate")
	}
	tag, tagVersion := latestReleaseTag(t)
	// The gate is told the baseline this test uses, so that GitHub is asked
	// once. Where a baseline is required nobody may name it, and the gate
	// works it out again, by the same rule.
	var env map[string]string
	if !baselineRequired() {
		env = map[string]string{"CRD_COMPAT_BASELINE_REF": tag}
	}
	findings := sanctionedFindings(t, env)
	for _, v := range unrecordedSanctions(readUpgradePath(t), tagVersion, findings) {
		t.Error(v)
	}
}

// unrecordedSanctions reports each finding ("crd path") the declaration's
// unreleased entry does not record, and more than one unreleased entry. A
// finding is recorded by its exact path or by an explicit path "*" for its
// CRD — the same match fathomctl applies, so the gate never accepts a
// declaration the CLI would read as incomplete.
func unrecordedSanctions(doc upgradePathDoc, tagVersion *semver.Version, findings []string) []string {
	var out []string
	unreleased := map[string]bool{}
	var unreleasedVersions []string
	for _, r := range doc.Releases {
		if !semver.MustParse(r.Version).GreaterThan(tagVersion) {
			continue
		}
		unreleasedVersions = append(unreleasedVersions, r.Version)
		for _, s := range r.Sanctioned {
			unreleased[s.CRD+" "+s.Path] = true
		}
	}
	if len(unreleasedVersions) > 1 {
		out = append(out, fmt.Sprintf("more than one unreleased entry (%v); the upcoming release has exactly one", unreleasedVersions))
	}
	for _, f := range findings {
		crd := strings.SplitN(f, " ", 2)[0]
		if !unreleased[f] && !unreleased[crd+" *"] {
			out = append(out, fmt.Sprintf("crd-compat sanctions %q but %s has no unreleased entry for it; add it (RELEASE.md, upgrade-path upkeep)", f, upgradePathFile))
		}
	}
	return out
}

func TestUnrecordedSanctions(t *testing.T) {
	doc := parseUpgradePathDoc(t, []byte(`floor: 0.5.0
releases:
- version: 0.5.0
- version: 0.6.0
  sanctioned:
  - {crd: healthchecks.fathom.skaphos.io, path: ^.spec.a, reason: r, issue: i}
  - {crd: clusterhealths.fathom.skaphos.io, path: "*", reason: r, issue: i}
`))
	tag := semver.MustParse("0.5.0")
	cases := map[string]struct {
		findings []string
		want     int
	}{
		"exact path":            {findings: []string{"healthchecks.fathom.skaphos.io ^.spec.a"}},
		"explicit wildcard":     {findings: []string{"clusterhealths.fathom.skaphos.io ^.status.anything"}},
		"other path, same CRD":  {findings: []string{"healthchecks.fathom.skaphos.io ^.spec.b"}, want: 1},
		"unrecorded CRD":        {findings: []string{"dnschecks.fathom.skaphos.io ^.spec.a"}, want: 1},
		"one recorded, one not": {findings: []string{"healthchecks.fathom.skaphos.io ^.spec.a", "healthchecks.fathom.skaphos.io ^.spec.c"}, want: 1},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := unrecordedSanctions(doc, tag, tc.findings); len(got) != tc.want {
				t.Errorf("violations = %q, want %d", got, tc.want)
			}
		})
	}
}

// When release-please has moved the manifest ahead of the latest published
// release, the unreleased entry, if any, must be for exactly the manifest's
// version. That is the case in a release PR. It is also the case on main
// after a release was tagged and never published: the entry then has to move
// to the version of the patch release that replaces it.
func TestUpgradePathUnreleasedEntryMatchesTheReleasePR(t *testing.T) {
	_, tagVersion := latestReleaseTag(t)
	raw, err := os.ReadFile(filepath.Join("..", ".release-please-manifest.json"))
	if err != nil {
		t.Fatalf("read release-please manifest: %v", err)
	}
	var manifest map[string]string
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("decode release-please manifest: %v", err)
	}
	next := semver.MustParse(manifest["."])
	if !next.GreaterThan(tagVersion) {
		t.Skip("not a release PR: the manifest records the last published release")
	}
	for _, v := range unreleasedEntryMismatches(readUpgradePath(t), tagVersion, next) {
		t.Error(v)
	}
}

// unreleasedEntryMismatches reports each entry above the latest published
// release that is not for next, the version being cut. With next at or below
// that release there is nothing being cut, and nothing to report.
func unreleasedEntryMismatches(doc upgradePathDoc, published, next *semver.Version) []string {
	var out []string
	if !next.GreaterThan(published) {
		return out
	}
	for _, r := range doc.Releases {
		v := semver.MustParse(r.Version)
		if v.GreaterThan(published) && !v.Equal(next) {
			out = append(out, fmt.Sprintf("unreleased entry %s does not match the release being cut (%s)", r.Version, next))
		}
	}
	return out
}
