/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package scripts

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Masterminds/semver/v3"
	"sigs.k8s.io/yaml"
)

// latest-published-release.sh answers "which release is the last one anyone
// could install" for every gate that compares against it
// (skaphos/fathom#465). A release tag exists before its release is published
// and stays if the release fails, so the highest tag is not that answer.
const (
	publishedReleaseHelper = "latest-published-release.sh"
	releaseVersionLibrary  = "release-version.sh"
	failedReleaseTags      = ".failed-release-tags.yaml"
)

// The helper's exit statuses that callers tell apart.
const (
	lookupFound      = 0
	lookupUndecided  = 1 // the tags, the list and GitHub do not agree
	lookupCannotTell = 3
)

// fakeRelease is the part of a GitHub Release the helper reads.
type fakeRelease struct {
	Tag        string
	Draft      bool
	Prerelease bool
}

// fakeReleases stands in for the GitHub releases list of one repository. The
// repository name is random, so a request for anything else is not this
// test's own: it is answered 404 and otherwise ignored.
type fakeReleases struct {
	t        *testing.T
	repo     string
	mu       sync.Mutex
	releases []fakeRelease
	// statuses answers the n-th request with that HTTP status; 0 or past
	// the end means the list.
	statuses []int
	// body replaces the list.
	body string
	// rejectTokens answers any request that carries a token with 401.
	rejectTokens bool
	requests     int
	tokens       []string
	srv          *httptest.Server
}

func newFakeReleases(t *testing.T, releases ...fakeRelease) *fakeReleases {
	t.Helper()
	name := make([]byte, 6)
	if _, err := rand.Read(name); err != nil {
		t.Fatal(err)
	}
	f := &fakeReleases{t: t, repo: "fixtures/r" + hex.EncodeToString(name), releases: releases}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func published(tags ...string) []fakeRelease {
	var releases []fakeRelease
	for _, tag := range tags {
		releases = append(releases, fakeRelease{Tag: tag})
	}
	return releases
}

func (f *fakeReleases) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path != "/repos/"+f.repo+"/releases" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Method != http.MethodGet {
		f.t.Errorf("%s %s: the helper must only read", r.Method, r.URL)
	}
	n := f.requests
	f.requests++
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	f.tokens = append(f.tokens, token)
	if f.rejectTokens && token != "" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if n < len(f.statuses) && f.statuses[n] != 0 {
		w.WriteHeader(f.statuses[n])
		return
	}
	if f.body != "" {
		_, _ = w.Write([]byte(f.body))
		return
	}
	query := r.URL.Query()
	page, err := strconv.Atoi(query.Get("page"))
	if err != nil || page < 1 || query.Get("per_page") != "100" {
		f.t.Errorf("release listing query = %q", r.URL.RawQuery)
		page = 1
	}
	list := []map[string]any{}
	for i := (page - 1) * 100; i < len(f.releases) && i < page*100; i++ {
		release := f.releases[i]
		list = append(list, map[string]any{
			"tag_name": release.Tag, "draft": release.Draft, "prerelease": release.Prerelease,
		})
	}
	raw, err := json.Marshal(list)
	if err != nil {
		f.t.Error(err)
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}

func (f *fakeReleases) seen() (requests int, tokens []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests, append([]string(nil), f.tokens...)
}

// env points the helper at this fake. Later entries win, so these replace
// whatever the machine or a CI runner already sets.
func (f *fakeReleases) env() []string {
	return []string{
		"GITHUB_API_URL=" + f.srv.URL, "RELEASE_REPOSITORY=" + f.repo, "GH_TOKEN=test-token",
		"RELEASE_LOOKUP_ATTEMPTS=1", "RELEASE_LOOKUP_DELAY=0",
		// Whatever the machine or the CI job sets for the live run does
		// not apply to a fixture.
		"RELEASE_BASELINE_REQUIRED=", "CRD_COMPAT_BASELINE_REF=", "CRD_COMPAT_OLD_DIR=",
	}
}

// twoAttempts lets the helper try a request twice, for the tests about that.
const twoAttempts = "RELEASE_LOOKUP_ATTEMPTS=2"

// lookupPublishedRelease runs the helper inside dir and returns the tag it
// printed, its exit status and what it wrote to stderr.
func lookupPublishedRelease(t *testing.T, dir string, env []string, args ...string) (tag string, status int, notes string) {
	t.Helper()
	script, err := filepath.Abs(publishedReleaseHelper)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", append([]string{script}, args...)...)
	cmd.Dir, cmd.Env = dir, env
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		status = exit.ExitCode()
	default:
		t.Fatalf("%s: %v", publishedReleaseHelper, err)
	}
	return strings.TrimSpace(string(out)), status, stderr.String()
}

// thisRepository caches the answer for the repository under test: it costs a
// request to GitHub, and several tests need it.
var thisRepository struct {
	once   sync.Once
	tag    string
	status int
	notes  string
}

// baselineRequired is set where a baseline must exist: the CI job that
// fetches the release tags.
func baselineRequired() bool { return os.Getenv("RELEASE_BASELINE_REQUIRED") != "" }

// latestReleaseTag is the latest published release of this repository, as
// every gate picks it. A test that needs it is skipped when the clone has no
// release tags, and when GitHub cannot be asked: tags alone do not say which
// releases were published. Where the baseline is required both are failures,
// and the second is one anywhere in CI.
func latestReleaseTag(t *testing.T) (string, *semver.Version) {
	t.Helper()
	if named := os.Getenv("CRD_COMPAT_BASELINE_REF"); named != "" {
		// Named by hand, with the variable the CRD gate reads: the way to
		// run these tests without network.
		if err := namedBaseline(".", named, baselineRequired()); err != nil {
			t.Fatal(err)
		}
		return named, releaseVersion(t, named)
	}
	thisRepository.once.Do(func() {
		thisRepository.tag, thisRepository.status, thisRepository.notes = lookupPublishedRelease(t, ".", os.Environ())
	})
	tag, notes := thisRepository.tag, thisRepository.notes
	switch thisRepository.status {
	case lookupFound:
		if tag == "" {
			t.Skip("no release tag in this clone; nothing to compare against")
		}
	case lookupCannotTell:
		if os.Getenv("CI") != "" || baselineRequired() {
			t.Fatalf("the latest published release could not be determined:\n%s", notes)
		}
		t.Skipf("the latest published release could not be determined (offline?), and the highest tag is not used in its place:\n%s", notes)
	default:
		t.Fatalf("%s exited %d:\n%s", publishedReleaseHelper, thisRepository.status, notes)
	}
	return tag, releaseVersion(t, tag)
}

// namedBaseline checks a baseline named by hand the way check-crd-compat.sh
// does: it has to name a commit of the clone in dir, and where a baseline is
// required it may not be named by hand at all. For the upgrade-path tests it
// also has to be a release tag, because they compare versions.
func namedBaseline(dir, ref string, required bool) error {
	if required {
		return fmt.Errorf("CRD_COMPAT_BASELINE_REF is set, and a baseline is required here " +
			"(RELEASE_BASELINE_REQUIRED): where the baseline is required it is never named by hand")
	}
	cmd := exec.Command("git", "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	cmd.Dir = dir
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("CRD_COMPAT_BASELINE_REF: baseline %q is not a commit in this clone", ref)
	}
	if _, err := semver.StrictNewVersion(strings.TrimPrefix(ref, "v")); err != nil || !strings.HasPrefix(ref, "v") {
		return fmt.Errorf("CRD_COMPAT_BASELINE_REF: baseline %q is not a release tag (vX.Y.Z), which these tests need", ref)
	}
	return nil
}

// releaseVersion parses a release tag. The helper only prints release tags,
// so anything else is a failed test, not a panic.
func releaseVersion(t *testing.T, tag string) *semver.Version {
	t.Helper()
	version, err := semver.StrictNewVersion(strings.TrimPrefix(tag, "v"))
	if err != nil || !strings.HasPrefix(tag, "v") {
		t.Fatalf("%q is not a release tag: %v", tag, err)
	}
	return version
}

// releaseTag is a tag of a throwaway clone and how long ago it was made.
type releaseTag struct {
	name string
	age  time.Duration
}

// How old the tags of the fixtures are, against the seven days a release may
// be in flight.
const (
	longAgo   = 30 * 24 * time.Hour
	justNow   = time.Hour
	overdue   = 8 * 24 * time.Hour
	almostDue = 7*24*time.Hour - time.Hour
)

// released are tags from long ago, oldest first.
func released(names ...string) []releaseTag {
	var tags []releaseTag
	for _, name := range names {
		tags = append(tags, releaseTag{name, longAgo})
	}
	return tags
}

// taggedRepo is a throwaway clone with the given tags, oldest first, each an
// annotated tag on a commit of its own and dated by its age.
func taggedRepo(t *testing.T, tags ...releaseTag) *releaseRepo {
	t.Helper()
	r := &releaseRepo{t: t, dir: t.TempDir()}
	r.git("init", "--quiet", "--initial-branch=main")
	r.git("commit", "--quiet", "--allow-empty", "-m", "start")
	for _, tag := range tags {
		r.git("commit", "--quiet", "--allow-empty", "-m", "release "+tag.name)
		r.tag(tag)
	}
	return r
}

// tag makes an annotated tag on HEAD whose own date is tag.age ago.
func (r *releaseRepo) tag(tag releaseTag) {
	r.t.Helper()
	cmd := exec.Command("git", "tag", "--annotate", "--message", tag.name, tag.name)
	cmd.Dir = r.dir
	cmd.Env = append(r.env(), fmt.Sprintf("GIT_COMMITTER_DATE=@%d +0000", time.Now().Add(-tag.age).Unix()))
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git tag %s: %v\n%s", tag.name, err, out)
	}
}

// listFailed writes the clone's list of failed releases.
func (r *releaseRepo) listFailed(tags ...string) {
	r.t.Helper()
	var list strings.Builder
	list.WriteString("# Failed releases of the fixture.\n")
	for _, tag := range tags {
		fmt.Fprintf(&list, "- tag: %s\n  reason: e2e failed on the release commit\n  issue: https://example.test/issues/1\n", tag)
	}
	writeFile(r.t, filepath.Join(r.dir, failedReleaseTags), list.String())
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// baselineCase is one state of a clone, its list and GitHub, and what the
// helper has to make of it.
type baselineCase struct {
	tags     []releaseTag
	failed   []string
	releases []fakeRelease
	// want is the baseline; empty means the helper must refuse, with status
	// and every note on stderr.
	want   string
	status int
	notes  []string
}

func (tc baselineCase) run(t *testing.T) {
	t.Helper()
	api := newFakeReleases(t, tc.releases...)
	repo := taggedRepo(t, tc.tags...)
	if tc.failed != nil {
		repo.listFailed(tc.failed...)
	}
	got, status, notes := lookupPublishedRelease(t, repo.dir, append(repo.env(), api.env()...))
	if got != tc.want || status != tc.status {
		t.Fatalf("answer = %q (exit %d), want %q (exit %d):\n%s", got, status, tc.want, tc.status, notes)
	}
	for _, note := range tc.notes {
		if !strings.Contains(notes, note) {
			t.Errorf("stderr does not say %q:\n%s", note, notes)
		}
	}
}

// TestPublishedReleaseBaseline: the baseline is the highest final release tag
// that is published and not listed as failed.
func TestPublishedReleaseBaseline(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]baselineCase{
		"every tag published": {
			tags: released("v0.6.0", "v0.7.0"), releases: published("v0.7.0", "v0.6.0"), want: "v0.7.0",
		},
		"numeric order": {
			tags: released("v0.9.0", "v0.10.0"), releases: published("v0.9.0", "v0.10.0"), want: "v0.10.0",
		},
		"patch published after a failed, listed release": {
			tags: released("v0.7.0", "v1.0.0", "v1.0.1"), failed: []string{"v1.0.0"},
			releases: published("v1.0.1", "v0.7.0"), want: "v1.0.1",
		},
		"failed release listed, no patch yet": {
			tags: released("v0.7.0", "v1.0.0"), failed: []string{"v1.0.0"},
			releases: published("v0.7.0"), want: "v0.7.0",
			notes: []string{"v1.0.0 is listed in .failed-release-tags.yaml as a failed release; it is not the baseline"},
		},
		"two failed releases in a row, both listed": {
			tags: released("v0.7.0", "v1.0.0", "v1.0.1"), failed: []string{"v1.0.0", "v1.0.1"},
			releases: published("v0.7.0"), want: "v0.7.0",
		},
		"older failed release stays listed": {
			tags: released("v0.5.0", "v0.6.0", "v0.7.0"), failed: []string{"v0.6.0"},
			releases: published("v0.7.0", "v0.5.0"), want: "v0.7.0",
		},
		"release for a tag below the baseline that this clone lacks": {
			tags: released("v0.7.0"), releases: published("v0.7.0", "v0.6.0"), want: "v0.7.0",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tc.run(t)
		})
	}
}

// TestPublishedReleaseWhileAReleaseIsInFlight is the case that matters for
// the next release: its tag exists for about an hour before the release is
// published. Until then the baseline is the release before. A tag that stays
// unpublished for more than seven days has to be decided: published, or
// listed as failed.
func TestPublishedReleaseWhileAReleaseIsInFlight(t *testing.T) {
	t.Parallel()
	v070 := releaseTag{"v0.7.0", longAgo}
	undecided := "has no published GitHub Release in fixtures/"
	maintainer := "A maintainer decides which: the release is published, or the tag is listed in .failed-release-tags.yaml"
	for name, tc := range map[string]baselineCase{
		"tagged an hour ago, not published yet": {
			tags: []releaseTag{v070, {"v1.0.0", justNow}}, releases: published("v0.7.0"), want: "v0.7.0",
			notes: []string{"v1.0.0 is tagged and has no published GitHub Release yet; its release can still be in flight"},
		},
		"release still a draft": {
			tags:     []releaseTag{v070, {"v1.0.0", justNow}},
			releases: []fakeRelease{{Tag: "v1.0.0", Draft: true}, {Tag: "v0.7.0"}}, want: "v0.7.0",
		},
		"published": {
			tags: []releaseTag{v070, {"v1.0.0", justNow}}, releases: published("v1.0.0", "v0.7.0"), want: "v1.0.0",
		},
		"still in flight just before the window ends": {
			tags: []releaseTag{v070, {"v1.0.0", almostDue}}, releases: published("v0.7.0"), want: "v0.7.0",
		},
		"not published after the window": {
			tags: []releaseTag{v070, {"v1.0.0", overdue}}, releases: published("v0.7.0"), status: lookupUndecided,
			notes: []string{
				"v1.0.0 was tagged 8 days ago, " + undecided,
				"is not listed in .failed-release-tags.yaml. " + maintainer,
				"RELEASE.md, 'A tag whose release was never published'",
				"A pull request that adds the entry passes this check.",
				"the baseline is decided in a reviewed change",
			},
		},
		"listed after the window": {
			tags: []releaseTag{v070, {"v1.0.0", overdue}}, failed: []string{"v1.0.0"},
			releases: published("v0.7.0"), want: "v0.7.0",
		},
		"listed while still in flight": {
			tags: []releaseTag{v070, {"v1.0.0", justNow}}, failed: []string{"v1.0.0"},
			releases: published("v0.7.0"), want: "v0.7.0",
		},
		"patch in flight after a listed failure": {
			tags: []releaseTag{v070, {"v1.0.0", overdue}, {"v1.0.1", justNow}}, failed: []string{"v1.0.0"},
			releases: published("v0.7.0"), want: "v0.7.0",
		},
		"tag dated in the future": {
			tags: []releaseTag{v070, {"v1.0.0", -48 * time.Hour}}, releases: published("v0.7.0"), status: lookupUndecided,
			notes: []string{"its tag is dated 4", "hours in the future", maintainer},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tc.run(t)
		})
	}
}

// TestPublishedReleaseNeedsAReviewedDecision: GitHub is asked to confirm the
// baseline, not to decide it. Where its answer and the repository disagree,
// the helper names what to change and prints no tag. The answer never moves
// by itself, in either direction.
func TestPublishedReleaseNeedsAReviewedDecision(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]baselineCase{
		"listed as failed, but published": {
			tags: released("v0.7.0", "v1.0.0"), failed: []string{"v1.0.0"},
			releases: published("v1.0.0", "v0.7.0"), status: lookupUndecided,
			notes: []string{".failed-release-tags.yaml lists v1.0.0 as a failed release, but it has a published GitHub Release", "remove the entry"},
		},
		"older release listed as failed, but published": {
			tags: released("v0.6.0", "v0.7.0"), failed: []string{"v0.6.0"},
			releases: published("v0.7.0", "v0.6.0"), status: lookupUndecided,
			notes: []string{"lists v0.6.0 as a failed release, but it has a published GitHub Release"},
		},
		"old tag without a published release": {
			tags: released("v0.6.0", "v0.7.0"), releases: published("v0.6.0"), status: lookupUndecided,
			notes: []string{"v0.7.0 was tagged 30 days ago", "A maintainer decides which"},
		},
		"nothing published at all": {
			tags: released("v0.6.0", "v0.7.0"), status: lookupUndecided,
			notes: []string{"v0.7.0 was tagged", "v0.6.0 was tagged"},
		},
		"every release a draft": {
			tags:     released("v0.7.0"),
			releases: []fakeRelease{{Tag: "v0.7.0", Draft: true}}, status: lookupUndecided,
			notes: []string{"v0.7.0 was tagged"},
		},
		"everything listed": {
			tags: released("v0.7.0"), failed: []string{"v0.7.0"}, status: lookupUndecided,
			notes: []string{"none of this clone's release tags is a published final release"},
		},
		"listed tag that does not exist": {
			tags: released("v0.7.0"), failed: []string{"v0.70.0"},
			releases: published("v0.7.0"), status: lookupUndecided,
			notes: []string{"lists v0.70.0, which is not a tag of this clone"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tc.run(t)
		})
	}
}

// TestPublishedReleaseIsNeverAPrerelease: a release candidate is published,
// so its tag is not a failed one, but it is not a baseline. The fixes between
// a candidate and its release must not count as incompatible changes.
func TestPublishedReleaseIsNeverAPrerelease(t *testing.T) {
	t.Parallel()
	candidate := fakeRelease{Tag: "v1.0.0-rc.1", Prerelease: true}
	for name, tc := range map[string]baselineCase{
		"published candidate": {
			tags:     released("v0.7.0", "v1.0.0-rc.1"),
			releases: []fakeRelease{candidate, {Tag: "v0.7.0"}}, want: "v0.7.0",
		},
		"candidates in semver order, none a baseline": {
			tags:     released("v0.7.0", "v1.0.0-rc.2", "v1.0.0-rc.10"),
			releases: published("v1.0.0-rc.10", "v1.0.0-rc.2", "v0.7.0"), want: "v0.7.0",
		},
		"release published after its candidate": {
			tags:     released("v0.7.0", "v1.0.0-rc.1", "v1.0.0"),
			releases: []fakeRelease{{Tag: "v1.0.0"}, candidate, {Tag: "v0.7.0"}}, want: "v1.0.0",
		},
		"candidate in flight": {
			tags: []releaseTag{{"v0.7.0", longAgo}, {"v1.0.0-rc.1", justNow}}, releases: published("v0.7.0"), want: "v0.7.0",
			notes: []string{"v1.0.0-rc.1 is tagged and has no published GitHub Release yet"},
		},
		"candidate never published, past the window": {
			// Nothing to decide: it could never be the baseline.
			tags: released("v0.7.0", "v1.0.0-rc.1"), releases: published("v0.7.0"), want: "v0.7.0",
			notes: []string{"v1.0.0-rc.1 is a prerelease with no published GitHub Release", "nothing has to be decided about it"},
		},
		"first candidate never published, second published": {
			tags:     released("v0.7.0", "v1.0.0-rc.1", "v1.0.0-rc.2"),
			releases: []fakeRelease{{Tag: "v1.0.0-rc.2", Prerelease: true}, {Tag: "v0.7.0"}}, want: "v0.7.0",
		},
		"candidate never published, release published": {
			tags: released("v0.7.0", "v1.0.0-rc.1", "v1.0.0"), releases: published("v1.0.0", "v0.7.0"), want: "v1.0.0",
		},
		"candidate dated in the future": {
			tags: []releaseTag{{"v0.7.0", longAgo}, {"v1.0.0-rc.1", -48 * time.Hour}}, releases: published("v0.7.0"), want: "v0.7.0",
		},
		"failed candidate listed": {
			tags: released("v0.7.0", "v1.0.0-rc.1"), failed: []string{"v1.0.0-rc.1"},
			releases: published("v0.7.0"), want: "v0.7.0",
		},
		"candidate listed as failed, but published": {
			tags: released("v0.7.0", "v1.0.0-rc.1"), failed: []string{"v1.0.0-rc.1"},
			releases: []fakeRelease{candidate, {Tag: "v0.7.0"}}, status: lookupUndecided,
			notes: []string{"lists v1.0.0-rc.1 as a failed release, but it has a published GitHub Release", "remove the entry"},
		},
		"only candidates published": {
			tags:     released("v1.0.0-rc.1"),
			releases: []fakeRelease{candidate}, status: lookupUndecided,
			notes: []string{"none of this clone's release tags is a published final release"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tc.run(t)
		})
	}
}

// TestPublishedReleaseCountsOnlyReleaseTags: a v* tag that is not "v" and a
// release version is not a release, wherever it sorts and whatever GitHub
// says about it.
func TestPublishedReleaseCountsOnlyReleaseTags(t *testing.T) {
	t.Parallel()
	others := []string{"vNext", "v2", "v1.0", "vault-1", "v1.0.0+build.5", "v01.0.0", "v1.0.0-", "v1.0.0-rc.01", "nightly"}
	baselineCase{
		tags:     released(append([]string{"v0.7.0"}, others...)...),
		releases: published(append([]string{"v0.7.0"}, others...)...), want: "v0.7.0",
	}.run(t)
	// Not listed, not published and old: nothing has to be decided about them.
	baselineCase{tags: released(append([]string{"v0.7.0"}, others...)...), releases: published("v0.7.0"), want: "v0.7.0"}.run(t)
}

// TestPublishedReleaseNeedsEveryPublishedTag: a clone that lacks the tag of
// the newest published release would compare against an older one and say
// nothing. The helper stops and asks for the tags.
func TestPublishedReleaseNeedsEveryPublishedTag(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]baselineCase{
		"newest release not fetched": {
			tags: released("v0.6.0"), releases: published("v0.7.0", "v0.6.0"), status: lookupCannotTell,
			notes: []string{"has published v0.7.0, which this clone has no tag for", "git fetch --tags"},
		},
		"no published tag fetched at all": {
			tags: []releaseTag{{"v1.0.0", justNow}}, releases: published("v0.7.0"), status: lookupCannotTell,
			notes: []string{"has published v0.7.0, which this clone has no tag for"},
		},
		"newer candidate not fetched": {
			// It is not a baseline, so its absence changes nothing.
			tags:     released("v0.7.0"),
			releases: []fakeRelease{{Tag: "v1.0.0-rc.1", Prerelease: true}, {Tag: "v0.7.0"}}, want: "v0.7.0",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tc.run(t)
		})
	}
}

// TestPublishedReleaseReadsTheListStrictly: the list decides the baseline, so
// an entry that cannot be read as the file documents is an error, not an
// entry ignored.
func TestPublishedReleaseReadsTheListStrictly(t *testing.T) {
	t.Parallel()
	const entry = "- tag: v1.0.0\n  reason: failed\n  issue: https://example.test/1\n"
	for name, tc := range map[string]struct{ list, want, note string }{
		"empty list":               {list: "# none\n[]\n", want: "v0.7.0"},
		"comments and blanks":      {list: "# a comment\n\n" + entry + "\n# another\n", want: "v0.7.0"},
		"quoted values":            {list: "- tag: \"v1.0.0\"\n  reason: 'failed: e2e'\n  issue: https://example.test/1\n", want: "v0.7.0"},
		"issue with a fragment":    {list: "- tag: v1.0.0\n  reason: failed\n  issue: https://example.test/1#issuecomment-2 # see there\n", want: "v0.7.0"},
		"issue in quotes":          {list: "- tag: v1.0.0\n  reason: failed\n  issue: \"#470\"\n", want: "v0.7.0"},
		"issue as a bare #number":  {list: "- tag: v1.0.0\n  reason: failed\n  issue: #470\n", note: "a bare #123 is a YAML comment"},
		"no reason":                {list: "- tag: v1.0.0\n  issue: https://example.test/1\n", note: "entry 1 needs exactly tag, reason and issue"},
		"empty reason":             {list: "- tag: v1.0.0\n  reason:\n  issue: https://example.test/1\n", note: "entry 1 needs exactly tag, reason and issue"},
		"unknown key":              {list: entry + "  until: 2099-01-01\n", note: "entry 1 needs exactly tag, reason and issue"},
		"key set twice":            {list: entry + "  tag: v0.7.0\n", note: "tag is set twice in one entry"},
		"tag listed twice":         {list: entry + entry, note: "v1.0.0 is listed twice"},
		"not a release tag":        {list: "- tag: v1.0\n  reason: failed\n  issue: https://example.test/1\n", note: "v1.0 is not a release tag"},
		"a pattern, not a tag":     {list: "- tag: v*\n  reason: failed\n  issue: https://example.test/1\n", note: "v* is not a release tag"},
		"a mapping, not a list":    {list: "tag: v1.0.0\nreason: failed\n", note: "expected `- tag: vX.Y.Z` list entries"},
		"nested under another key": {list: "failed:\n  - tag: v1.0.0\n", note: "expected `- tag: vX.Y.Z` list entries"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api := newFakeReleases(t, published("v0.7.0")...)
			repo := taggedRepo(t, released("v0.7.0", "v1.0.0")...)
			writeFile(t, filepath.Join(repo.dir, failedReleaseTags), tc.list)
			got, status, notes := lookupPublishedRelease(t, repo.dir, append(repo.env(), api.env()...))
			switch {
			case tc.note == "" && tc.list == "# none\n[]\n":
				// Nothing listed, so the old unpublished v1.0.0 is undecided.
				if status != lookupUndecided || !strings.Contains(notes, "v1.0.0 was tagged") {
					t.Errorf("answer = %q (exit %d), want the undecided v1.0.0 reported:\n%s", got, status, notes)
				}
			case tc.note == "":
				if status != lookupFound || got != tc.want {
					t.Errorf("answer = %q (exit %d), want %q:\n%s", got, status, tc.want, notes)
				}
			default:
				if got != "" || status != lookupUndecided || !strings.Contains(notes, tc.note) {
					t.Errorf("answer = %q (exit %d), want exit 1 with %q:\n%s", got, status, tc.note, notes)
				}
			}
		})
	}
}

// TestPublishedReleaseWithoutTags: a clone without release tags has nothing
// to compare against, as before, and needs no network to say so. Where the
// baseline is required, that is a failure.
func TestPublishedReleaseWithoutTags(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		env    []string
		status int
		note   string
	}{
		"a contributor's shallow clone": {status: lookupFound, note: "this clone has no release tag: nothing to compare against"},
		"where a baseline is required": {
			env: []string{"RELEASE_BASELINE_REQUIRED=1"}, status: lookupUndecided,
			note: "this clone has no release tag, and a baseline is required here",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api := newFakeReleases(t, published("v0.7.0")...)
			repo := taggedRepo(t, released("nightly", "vNext")...)
			got, status, notes := lookupPublishedRelease(t, repo.dir, append(append(repo.env(), api.env()...), tc.env...))
			if got != "" || status != tc.status || !strings.Contains(notes, tc.note) {
				t.Fatalf("answer = %q (exit %d), want none, exit %d and %q:\n%s", got, status, tc.status, tc.note, notes)
			}
			if requests, _ := api.seen(); requests != 0 {
				t.Errorf("requests = %d, want none", requests)
			}
		})
	}
}

// TestPublishedReleaseNeverGuesses: when GitHub cannot be read, the helper
// prints no tag at all. The highest tag is not an answer: nothing local says
// it was published.
func TestPublishedReleaseNeverGuesses(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		prepare  func(*fakeReleases)
		requests int
		note     string
	}{
		"server error":         {prepare: func(f *fakeReleases) { f.statuses = []int{500, 500, 500} }, requests: 2, note: "HTTP 500"},
		"rate limit":           {prepare: func(f *fakeReleases) { f.statuses = []int{403, 429} }, requests: 2, note: "HTTP 429"},
		"repository not found": {prepare: func(f *fakeReleases) { f.statuses = []int{404, 404} }, requests: 1, note: "HTTP 404"},
		"no connection":        {prepare: func(f *fakeReleases) { f.srv.Close() }, note: "transfer failed"},
		"answer is not JSON": {
			prepare: func(f *fakeReleases) { f.body = "<html>try later</html>" }, requests: 1, note: "JSONDecodeError",
		},
		"answer is not a list": {
			prepare: func(f *fakeReleases) { f.body = `{"message": "Not Found"}` }, requests: 1, note: "not a list of releases",
		},
		"release without a draft flag": {
			prepare: func(f *fakeReleases) { f.body = `[{"tag_name": "v1.0.0"}]` }, requests: 1, note: "KeyError: 'draft'",
		},
		"release without a tag name": {
			prepare: func(f *fakeReleases) { f.body = `[{"draft": false, "tag_name": null}]` }, requests: 1, note: "a release without a tag name or draft flag",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api := newFakeReleases(t, published("v1.0.0", "v0.7.0")...)
			tc.prepare(api)
			repo := taggedRepo(t, released("v0.7.0", "v1.0.0")...)
			got, status, notes := lookupPublishedRelease(t, repo.dir, append(append(repo.env(), api.env()...), twoAttempts))
			if got != "" {
				t.Errorf("answer = %q, want nothing printed", got)
			}
			if status != lookupCannotTell || !strings.Contains(notes, tc.note) {
				t.Errorf("exit %d, want %d, with %q on stderr:\n%s", status, lookupCannotTell, tc.note, notes)
			}
			if requests, _ := api.seen(); tc.requests != 0 && requests != tc.requests {
				t.Errorf("requests = %d, want %d", requests, tc.requests)
			}
		})
	}
}

func TestPublishedReleaseRetriesAPassingError(t *testing.T) {
	t.Parallel()
	api := newFakeReleases(t, published("v0.7.0")...)
	api.statuses = []int{502}
	repo := taggedRepo(t, released("v0.7.0")...)
	got, status, notes := lookupPublishedRelease(t, repo.dir, append(append(repo.env(), api.env()...), twoAttempts))
	if status != lookupFound || got != "v0.7.0" {
		t.Fatalf("answer = %q (exit %d), want v0.7.0:\n%s", got, status, notes)
	}
	if requests, _ := api.seen(); requests != 2 {
		t.Errorf("requests = %d, want 2", requests)
	}
}

// TestPublishedReleaseReadsWithoutAToken: the releases of a public repository
// need no token, so a missing one is fine and one GitHub rejects is dropped.
func TestPublishedReleaseReadsWithoutAToken(t *testing.T) {
	t.Parallel()
	t.Run("token sent", func(t *testing.T) {
		t.Parallel()
		api := newFakeReleases(t, published("v0.7.0")...)
		repo := taggedRepo(t, released("v0.7.0")...)
		got, status, notes := lookupPublishedRelease(t, repo.dir, append(repo.env(), api.env()...))
		if status != lookupFound || got != "v0.7.0" {
			t.Fatalf("answer = %q (exit %d), want v0.7.0:\n%s", got, status, notes)
		}
		if requests, tokens := api.seen(); requests != 1 || tokens[0] != "test-token" || strings.Contains(notes, "test-token") {
			t.Errorf("requests = %d with tokens %q, want one with the token, and the token not printed:\n%s", requests, tokens, notes)
		}
	})
	t.Run("no token", func(t *testing.T) {
		t.Parallel()
		api := newFakeReleases(t, published("v0.7.0")...)
		repo := taggedRepo(t, released("v0.7.0")...)
		got, status, notes := lookupPublishedRelease(t, repo.dir, append(append(repo.env(), api.env()...), "GH_TOKEN="))
		if status != lookupFound || got != "v0.7.0" {
			t.Fatalf("answer = %q (exit %d), want v0.7.0:\n%s", got, status, notes)
		}
		if _, tokens := api.seen(); len(tokens) != 1 || tokens[0] != "" {
			t.Errorf("tokens sent = %q, want one request without any", tokens)
		}
	})
	t.Run("rejected token", func(t *testing.T) {
		t.Parallel()
		api := newFakeReleases(t, published("v0.7.0")...)
		api.rejectTokens = true
		repo := taggedRepo(t, released("v0.7.0")...)
		got, status, notes := lookupPublishedRelease(t, repo.dir, append(repo.env(), api.env()...))
		if status != lookupFound || got != "v0.7.0" || !strings.Contains(notes, "GitHub rejected GH_TOKEN") {
			t.Fatalf("answer = %q (exit %d), want v0.7.0 and a note about the token:\n%s", got, status, notes)
		}
		if _, tokens := api.seen(); len(tokens) != 2 || tokens[0] != "test-token" || tokens[1] != "" {
			t.Errorf("tokens sent = %q, want the token, then none", tokens)
		}
	})
}

func TestPublishedReleaseReadsEveryPage(t *testing.T) {
	t.Parallel()
	var releases []fakeRelease
	for i := range 230 {
		releases = append(releases, fakeRelease{Tag: fmt.Sprintf("nightly-%d", i)})
	}
	releases = append(releases, fakeRelease{Tag: "v0.7.0"})
	api := newFakeReleases(t, releases...)
	repo := taggedRepo(t, releaseTag{"v0.7.0", longAgo}, releaseTag{"v1.0.0", justNow})
	got, status, notes := lookupPublishedRelease(t, repo.dir, append(repo.env(), api.env()...))
	if status != lookupFound || got != "v0.7.0" {
		t.Fatalf("answer = %q (exit %d), want v0.7.0:\n%s", got, status, notes)
	}
	if requests, _ := api.seen(); requests != 3 {
		t.Errorf("requests = %d, want 3 pages", requests)
	}
}

func TestPublishedReleaseRejectsBadInvocations(t *testing.T) {
	t.Parallel()
	api := newFakeReleases(t, published("v0.7.0")...)
	repo := taggedRepo(t, released("v0.7.0")...)
	base := append(repo.env(), api.env()...)
	for reason, tc := range map[string]struct{ args, env []string }{
		"takes no arguments":               {[]string{"v0.7.0"}, nil},
		"RELEASE_REPOSITORY must be":       {nil, []string{"RELEASE_REPOSITORY=skaphos/fathom/../x"}},
		"RELEASE_LOOKUP_ATTEMPTS must be":  {nil, []string{"RELEASE_LOOKUP_ATTEMPTS=0"}},
		"RELEASE_LOOKUP_DELAY must be":     {nil, []string{"RELEASE_LOOKUP_DELAY=soon"}},
		"whole seconds, got '-1'":          {nil, []string{"RELEASE_LOOKUP_DELAY=-1"}},
		"a positive number, got 'several'": {nil, []string{"RELEASE_LOOKUP_ATTEMPTS=several"}},
	} {
		got, status, notes := lookupPublishedRelease(t, repo.dir, append(base, tc.env...), tc.args...)
		if status != 2 || got != "" || !strings.Contains(notes, reason) {
			t.Errorf("%v %v: answer %q, exit %d, want exit 2 with %q:\n%s", tc.args, tc.env, got, status, reason, notes)
		}
	}
	if requests, _ := api.seen(); requests != 0 {
		t.Errorf("requests = %d, want 0: a bad invocation must not reach the API", requests)
	}
}

// TestPublishedReleaseStopsAtAnEndlessList: a release list that never ends is
// not one, and the helper gives up and says so.
func TestPublishedReleaseStopsAtAnEndlessList(t *testing.T) {
	t.Parallel()
	var releases []fakeRelease
	for i := range 2100 {
		releases = append(releases, fakeRelease{Tag: fmt.Sprintf("nightly-%d", i)})
	}
	api := newFakeReleases(t, append(releases, fakeRelease{Tag: "v0.7.0"})...)
	repo := taggedRepo(t, released("v0.7.0")...)
	got, status, notes := lookupPublishedRelease(t, repo.dir, append(repo.env(), api.env()...))
	if got != "" || status != lookupCannotTell || !strings.Contains(notes, "lists more than 20 pages of releases") {
		t.Fatalf("answer = %q (exit %d), want none and exit 3 at the page limit:\n%s", got, status, notes)
	}
	if requests, _ := api.seen(); requests != 20 {
		t.Errorf("requests = %d, want 20", requests)
	}
}

// TestPublishedReleaseNeedsACloneAndItsTools: outside a clone, or without one
// of its tools, the helper says what is missing and asks nobody.
func TestPublishedReleaseNeedsACloneAndItsTools(t *testing.T) {
	t.Parallel()
	api := newFakeReleases(t, published("v0.7.0")...)
	t.Run("not a clone", func(t *testing.T) {
		t.Parallel()
		repo := &releaseRepo{t: t, dir: t.TempDir()}
		got, status, notes := lookupPublishedRelease(t, repo.dir, append(repo.env(), api.env()...))
		if got != "" || status != 2 || !strings.Contains(notes, "not inside a git clone") {
			t.Errorf("answer = %q (exit %d), want exit 2 outside a clone:\n%s", got, status, notes)
		}
	})
	for _, missing := range []string{"git", "curl", "python3"} {
		t.Run("no "+missing, func(t *testing.T) {
			t.Parallel()
			// A PATH with everything the helper runs before its check,
			// and every tool but one.
			bin := t.TempDir()
			for _, tool := range []string{"bash", "dirname", "git", "curl", "python3"} {
				if tool == missing {
					continue
				}
				path, err := exec.LookPath(tool)
				if err != nil {
					t.Skipf("%s is not installed here: %v", tool, err)
				}
				if err := os.Symlink(path, filepath.Join(bin, tool)); err != nil {
					t.Fatal(err)
				}
			}
			repo := taggedRepo(t, released("v0.7.0")...)
			got, status, notes := lookupPublishedRelease(t, repo.dir, append(append(repo.env(), api.env()...), "PATH="+bin))
			if got != "" || status != 2 || !strings.Contains(notes, missing+" is required and not on PATH") {
				t.Errorf("answer = %q (exit %d), want exit 2 naming %s:\n%s", got, status, missing, notes)
			}
		})
	}
	if requests, _ := api.seen(); requests != 0 {
		t.Errorf("requests = %d, want none", requests)
	}
}

// TestNamedBaselineIsChecked: a baseline named by hand has to be a release tag
// of the clone. The upgrade-path tests read it from the same variable as the
// CRD gate, so that both can run without network.
func TestNamedBaselineIsChecked(t *testing.T) {
	t.Parallel()
	repo := taggedRepo(t, released("v0.7.0", "v1.0.0-rc.1")...)
	head := repo.git("rev-parse", "HEAD")
	for ref, want := range map[string]string{
		"v0.7.0":      "",
		"v1.0.0-rc.1": "",
		"v0.70.0":     "is not a commit in this clone",
		"--all":       "is not a commit in this clone",
		"-h":          "is not a commit in this clone",
		head:          "is not a release tag",
		"main":        "is not a release tag",
	} {
		err := namedBaseline(repo.dir, ref, false)
		if required := namedBaseline(repo.dir, ref, true); required == nil || !strings.Contains(required.Error(), "never named by hand") {
			t.Errorf("%s where a baseline is required: error %v, want it refused", ref, required)
		}
		switch {
		case want == "" && err != nil:
			t.Errorf("%s: %v, want it accepted", ref, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%s: error %v, want one saying %q", ref, err, want)
		}
	}
}

// crdCompatRepo is a throwaway clone that carries the CRD compatibility gate
// and a widget CRD with this history: v0.7.0 has the base field, v1.0.0 adds
// one, and the working tree has taken it back. That is a patch release
// undoing something only 1.0.0 had. v1.0.0 was tagged age ago.
func crdCompatRepo(t *testing.T, age time.Duration) (repo *releaseRepo, env []string) {
	t.Helper()
	repo = &releaseRepo{t: t, dir: t.TempDir()}
	repo.git("init", "--quiet", "--initial-branch=main")
	for _, script := range []string{"check-crd-compat.sh", publishedReleaseHelper, releaseVersionLibrary} {
		raw, err := os.ReadFile(script)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(repo.dir, "scripts", script), string(raw))
	}
	const added = `                colour:
                  type: string
`
	crd := filepath.Join(repo.dir, "config", "crd", "bases", "fixtures.skaphos.io_widgets.yaml")
	for _, step := range []struct {
		tag   releaseTag
		props string
	}{
		{releaseTag{"v0.7.0", longAgo}, baseProps}, {releaseTag{"v1.0.0", age}, baseProps + added}, {props: baseProps},
	} {
		writeFile(t, crd, fixtureCRD(step.props))
		repo.git("add", "--all")
		repo.git("commit", "--quiet", "-m", "crd "+step.tag.name)
		if step.tag.name != "" {
			repo.tag(step.tag)
		}
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	return repo, append(repo.env(),
		"CRDIFY=go -C "+filepath.Join(root, "tools")+" tool crdify",
		"CRD_COMPAT_CONFIG="+filepath.Join(root, ".crdify.yaml"),
	)
}

// crdCompatRun is one run of the gate in a crdCompatRepo.
type crdCompatRun struct {
	age      time.Duration // of the v1.0.0 tag
	failed   []string
	releases []string
	broken   bool // GitHub answers 503
	env      []string
}

func (run crdCompatRun) do(t *testing.T) (passed bool, out string, api *fakeReleases) {
	t.Helper()
	api = newFakeReleases(t, published(run.releases...)...)
	if run.broken {
		api.statuses = []int{503, 503}
	}
	repo, env := crdCompatRepo(t, run.age)
	if run.failed != nil {
		repo.listFailed(run.failed...)
	}
	cmd := exec.Command("bash", filepath.Join(repo.dir, "scripts", "check-crd-compat.sh"))
	cmd.Dir, cmd.Env = repo.dir, append(append(env, api.env()...), run.env...)
	raw, err := cmd.CombinedOutput()
	return err == nil, string(raw), api
}

// TestCRDCompatBaselineIsTheLatestPublishedRelease is the case that matters
// for the next release: the 1.0.0 tag exists before its release is published,
// and stays if the release never is. The gate must compare against the last
// release users have, which is 0.7.0 until 1.0.0 is published.
func TestCRDCompatBaselineIsTheLatestPublishedRelease(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the crd-compat gate")
	}
	t.Parallel()
	const against070, against100 = "baseline is release tag v0.7.0", "baseline is release tag v1.0.0"
	for name, tc := range map[string]struct {
		run    crdCompatRun
		passes bool
		says   []string
		unsaid string
	}{
		"1.0.0 tagged an hour ago, release in flight": {
			run: crdCompatRun{age: justNow, releases: []string{"v0.7.0"}}, passes: true,
			says: []string{against070, "v1.0.0 is tagged and has no published GitHub Release yet"},
		},
		"1.0.0 published": {
			run:  crdCompatRun{age: justNow, releases: []string{"v1.0.0", "v0.7.0"}},
			says: []string{against100, "INCOMPATIBLE"},
		},
		"1.0.0 never published, not decided": {
			run:    crdCompatRun{age: overdue, releases: []string{"v0.7.0"}},
			says:   []string{"v1.0.0 was tagged 8 days ago", "A maintainer decides which", "no baseline"},
			unsaid: "check-crd-compat: baseline is",
		},
		"1.0.0 listed as failed": {
			run: crdCompatRun{age: overdue, failed: []string{"v1.0.0"}, releases: []string{"v0.7.0"}}, passes: true,
			says: []string{against070},
		},
		"1.0.0 listed as failed, but published": {
			run:    crdCompatRun{age: overdue, failed: []string{"v1.0.0"}, releases: []string{"v1.0.0", "v0.7.0"}},
			says:   []string{"lists v1.0.0 as a failed release, but it has a published GitHub Release", "remove the entry"},
			unsaid: "check-crd-compat: baseline is",
		},
		"GitHub cannot be read": {
			run:    crdCompatRun{age: justNow, releases: []string{"v0.7.0"}, broken: true},
			says:   []string{"the latest published release could not be determined", "CRD_COMPAT_BASELINE_REF=vX.Y.Z"},
			unsaid: "check-crd-compat: baseline is",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			passed, out, _ := tc.run.do(t)
			if passed != tc.passes {
				t.Errorf("gate passed = %v, want %v:\n%s", passed, tc.passes, out)
			}
			for _, want := range tc.says {
				if !strings.Contains(out, want) {
					t.Errorf("output does not say %q:\n%s", want, out)
				}
			}
			if tc.unsaid != "" && strings.Contains(out, tc.unsaid) {
				t.Errorf("output says %q:\n%s", tc.unsaid, out)
			}
			if !tc.passes && strings.Contains(out, "gate passes") {
				t.Errorf("gate says it passes:\n%s", out)
			}
		})
	}
}

// TestCRDCompatBaselineNamedByHand: CRD_COMPAT_BASELINE_REF names the
// baseline without asking anyone, which is the way to run the gate offline.
// A ref that names no commit must fail: compared against nothing, every CRD
// would look new and the gate would pass.
func TestCRDCompatBaselineNamedByHand(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the crd-compat gate")
	}
	t.Parallel()
	for name, tc := range map[string]struct {
		ref    string
		passes bool
		says   string
	}{
		"the release before":       {ref: "v0.7.0", passes: true, says: "baseline is v0.7.0, named by CRD_COMPAT_BASELINE_REF"},
		"the unpublished tag":      {ref: "v1.0.0", says: "INCOMPATIBLE"},
		"a typo":                   {ref: "v0.70.0", says: "baseline 'v0.70.0' is not a commit in this clone; nothing was compared"},
		"a tag that never existed": {ref: "v9.9.9", says: "baseline 'v9.9.9' is not a commit in this clone"},
		"an option":                {ref: "--all", says: "baseline '--all' is not a commit in this clone"},
		"a short option":           {ref: "-h", says: "baseline '-h' is not a commit in this clone"},
		"a path, not a ref":        {ref: "config/crd/bases", says: "is not a commit in this clone"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			passed, out, api := crdCompatRun{
				age: overdue, releases: []string{"v0.7.0"}, broken: true, env: []string{"CRD_COMPAT_BASELINE_REF=" + tc.ref},
			}.do(t)
			if passed != tc.passes || !strings.Contains(out, tc.says) {
				t.Errorf("gate passed = %v, want %v and %q:\n%s", passed, tc.passes, tc.says, out)
			}
			if !tc.passes && strings.Contains(out, "gate passes") {
				t.Errorf("gate says it passes:\n%s", out)
			}
			if requests, _ := api.seen(); requests != 0 {
				t.Errorf("requests = %d, want none when the baseline is named", requests)
			}
		})
	}
}

// TestCRDCompatRequiresABaselineWhereOneMustExist: in a clone without release
// tags the gate has nothing to compare against and says so. That is fine on a
// contributor's machine. In the CI job that fetches the tags it means the
// tags were not fetched, and the gate must not pass.
func TestCRDCompatRequiresABaselineWhereOneMustExist(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the crd-compat gate")
	}
	t.Parallel()
	run := func(t *testing.T, env ...string) (bool, string) {
		t.Helper()
		repo, base := crdCompatRepo(t, justNow)
		repo.git("tag", "--delete", "v0.7.0", "v1.0.0")
		api := newFakeReleases(t, published("v0.7.0")...)
		cmd := exec.Command("bash", filepath.Join(repo.dir, "scripts", "check-crd-compat.sh"))
		cmd.Dir, cmd.Env = repo.dir, append(append(base, api.env()...), env...)
		out, err := cmd.CombinedOutput()
		return err == nil, string(out)
	}
	if passed, out := run(t); !passed || !strings.Contains(out, "no release tag reachable") {
		t.Errorf("without tags the gate did not pass with its notice:\n%s", out)
	}
	passed, out := run(t, "RELEASE_BASELINE_REQUIRED=1")
	if passed || strings.Contains(out, "gate passes") || !strings.Contains(out, "a baseline is required here") {
		t.Errorf("with the baseline required and no tags, the gate did not fail:\n%s", out)
	}
}

// TestUpgradePathBaselineIsTheLatestPublishedRelease: the same window for the
// upgrade-path declaration. While 1.0.0 is tagged and not published, its
// entry is not released history: a patch release may correct it, and has to
// carry it under its own version. Once 1.0.0 is published the entry is fixed.
func TestUpgradePathBaselineIsTheLatestPublishedRelease(t *testing.T) {
	t.Parallel()
	const (
		at070 = "floor: 0.5.0\nreleases:\n- version: 0.7.0\n  stop: true\n"
		at100 = at070 + "- version: 1.0.0\n  stop: true\n"
		// The patch that follows a failed 1.0.0: the stop moves to the
		// version users can actually get.
		patch = at070 + "- version: 1.0.1\n  stop: true\n"
	)
	next := semver.MustParse("1.0.1")
	// check returns what the gate holds against current, and the baseline
	// it used, for a clone whose v1.0.0 tag is age old.
	check := func(t *testing.T, current string, age time.Duration, failed []string, releases ...string) ([]string, string) {
		t.Helper()
		repo := &releaseRepo{t: t, dir: t.TempDir()}
		repo.git("init", "--quiet", "--initial-branch=main")
		for _, step := range []struct {
			tag         releaseTag
			declaration string
		}{{releaseTag{"v0.7.0", longAgo}, at070}, {releaseTag{"v1.0.0", age}, at100}} {
			writeFile(t, filepath.Join(repo.dir, upgradePathFile), step.declaration)
			repo.git("add", "--all")
			repo.git("commit", "--quiet", "-m", "release "+step.tag.name)
			repo.tag(step.tag)
		}
		if failed != nil {
			repo.listFailed(failed...)
		}
		api := newFakeReleases(t, published(releases...)...)
		tag, status, notes := lookupPublishedRelease(t, repo.dir, append(repo.env(), api.env()...))
		if status != lookupFound {
			t.Fatalf("exit %d:\n%s", status, notes)
		}
		version := releaseVersion(t, tag)
		released, found := upgradePathAt(t, repo.dir, tag)
		if !found {
			t.Fatalf("%s has no declaration", tag)
		}
		doc := parseUpgradePathDoc(t, []byte(current))
		return append(releasedHistoryViolations(released, doc, tag, version), unreleasedEntryMismatches(doc, version, next)...), tag
	}

	t.Run("1.0.0 in flight", func(t *testing.T) {
		t.Parallel()
		violations, baseline := check(t, patch, justNow, nil, "v0.7.0")
		if baseline != "v0.7.0" || len(violations) != 0 {
			t.Errorf("baseline %s, violations %q: want v0.7.0 and none", baseline, violations)
		}
	})
	t.Run("1.0.0 listed as failed", func(t *testing.T) {
		t.Parallel()
		violations, baseline := check(t, patch, overdue, []string{"v1.0.0"}, "v0.7.0")
		if baseline != "v0.7.0" || len(violations) != 0 {
			t.Errorf("baseline %s, violations %q: want v0.7.0 and none", baseline, violations)
		}
	})
	t.Run("1.0.0 published", func(t *testing.T) {
		t.Parallel()
		violations, baseline := check(t, patch, justNow, nil, "v1.0.0", "v0.7.0")
		if baseline != "v1.0.0" || len(violations) != 1 || !strings.Contains(violations[0], "released entry 1.0.0 was removed") {
			t.Errorf("baseline %s, violations %q: want v1.0.0 and the removed entry", baseline, violations)
		}
	})
	t.Run("entry left under the failed version", func(t *testing.T) {
		t.Parallel()
		// The patch release PR has to move the entry to its own version.
		violations, _ := check(t, at100, overdue, []string{"v1.0.0"}, "v0.7.0")
		if len(violations) != 1 || !strings.Contains(violations[0], "unreleased entry 1.0.0 does not match the release being cut (1.0.1)") {
			t.Errorf("violations = %q, want the 1.0.0 entry reported", violations)
		}
	})
}

// TestFailedReleaseTagsFileIsWellFormed reads the repository's own list the
// strict way: a flat list of entries with exactly tag, reason and issue, each
// tag a release tag and listed once.
func TestFailedReleaseTagsFileIsWellFormed(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", failedReleaseTags))
	if err != nil {
		t.Fatal(err)
	}
	var entries []struct {
		Tag    string `json:"tag"`
		Reason string `json:"reason"`
		Issue  string `json:"issue"`
	}
	if err := yaml.UnmarshalStrict(raw, &entries); err != nil {
		t.Fatalf("%s: %v", failedReleaseTags, err)
	}
	seen := map[string]bool{}
	for i, entry := range entries {
		if _, err := semver.StrictNewVersion(strings.TrimPrefix(entry.Tag, "v")); err != nil || !strings.HasPrefix(entry.Tag, "v") {
			t.Errorf("entry %d: %q is not a release tag", i+1, entry.Tag)
		}
		if entry.Reason == "" || entry.Issue == "" {
			t.Errorf("entry %d (%s) needs a reason and an issue", i+1, entry.Tag)
		}
		if seen[entry.Tag] {
			t.Errorf("%s is listed twice", entry.Tag)
		}
		seen[entry.Tag] = true
	}
}

// TestReleaseVersionPatternIsShared: what a release version looks like is
// written down once, in release-version.sh, and the scripts that read release
// tags take it from there.
func TestReleaseVersionPatternIsShared(t *testing.T) {
	t.Parallel()
	for _, script := range []string{releaseCommitGate, publishedReleaseHelper} {
		raw, err := os.ReadFile(script)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `/`+releaseVersionLibrary+`"`) || !strings.Contains(string(raw), "release_version_re") {
			t.Errorf("%s does not take release_version_re from %s", script, releaseVersionLibrary)
		}
		if strings.Contains(string(raw), "[1-9][0-9]*)") {
			t.Errorf("%s spells out a version pattern of its own", script)
		}
	}
}

// ciBaselineWiringProblems reports what in ci.yml would let a compatibility
// gate pass without comparing against the baseline the repository decides, or
// let a pull request merge although a gate failed.
//
// The crd-compat job is the one job that can know the baseline. It is held to
// this shape: it fetches the release tags (fetch-depth: 0); it runs both
// gates, each told that a baseline is required and handed the job token, and
// nothing else is handed that token; apart from those two steps it only uses
// actions, so no step can set a variable for the gates; and neither the job
// nor the workflow sets an environment, a default shell or a container that
// would reach them. Keys are allowlisted, so a new one has to be considered
// here.
//
// "CRD Schema Compatibility" is not a required status check on main, and
// Build is. So Build needs the job and fails, in its first step, unless the
// job succeeded. The job is deliberately absent from Build's condition: a job
// skipped by its condition counts as a passed required check.
func ciBaselineWiringProblems(t *testing.T, raw string) []string {
	t.Helper()
	const (
		crdGate     = "go -C tools tool task crd-compat"
		historyGate = "go -C tools tool task verify-upgrade-path"
		token       = "${{ github.token }}"
		result      = "${{ needs.crd-compat.result }}"
		requireStep = `if [ "$CRD_COMPAT_RESULT" != "success" ]; then
  echo "::error::The CRD Schema Compatibility job ended as '$CRD_COMPAT_RESULT'. It has to succeed before this can merge."
  exit 1
fi
`
	)
	var workflow map[string]any
	if err := yaml.UnmarshalStrict([]byte(raw), &workflow); err != nil {
		t.Logf("ci.yml: %v", err)
		return []string{"ci.yml is not strict YAML"}
	}
	var problems []string
	allowOnly := func(what string, got map[string]any, allowed ...string) {
		for key := range got {
			if !slices.Contains(allowed, key) {
				problems = append(problems, what+" sets "+key)
			}
		}
	}
	// YAML 1.1 reads the bare key on as the boolean true.
	allowOnly("ci.yml", workflow, "name", "on", "true", "permissions", "jobs")
	jobs, _ := workflow["jobs"].(map[string]any)

	job, _ := jobs["crd-compat"].(map[string]any)
	if job == nil {
		return append(problems, "ci.yml has no crd-compat job")
	}
	allowOnly("crd-compat job", job, "name", "permissions", "runs-on", "needs", "steps")
	if !reflect.DeepEqual(job["permissions"], map[string]any{"contents": "read"}) {
		problems = append(problems, "crd-compat job permissions are not contents: read alone")
	}
	steps, _ := job["steps"].([]any)
	gates := map[string]int{}
	for i, rawStep := range steps {
		step, _ := rawStep.(map[string]any)
		run, scripted := step["run"].(string)
		switch {
		case i == 0:
			with, _ := step["with"].(map[string]any)
			if uses, _ := step["uses"].(string); !strings.HasPrefix(uses, "actions/checkout@") || fmt.Sprint(with["fetch-depth"]) != "0" {
				problems = append(problems, "crd-compat job does not start with a checkout at fetch-depth: 0")
			}
			allowOnly("crd-compat checkout step", step, "name", "uses", "with")
			allowOnly("crd-compat checkout input", with, "fetch-depth", "persist-credentials")
		case run == crdGate || run == historyGate:
			gates[run]++
			allowOnly("crd-compat step '"+run+"'", step, "name", "env", "run")
			if !reflect.DeepEqual(step["env"], map[string]any{"GH_TOKEN": token, "RELEASE_BASELINE_REQUIRED": "1"}) {
				problems = append(problems, "crd-compat step '"+run+"' env is not as pinned")
			}
		case scripted:
			problems = append(problems, "crd-compat job runs a script besides the two gates")
		default:
			allowOnly(fmt.Sprintf("crd-compat step %d", i+1), step, "name", "uses", "with")
		}
	}
	if gates[crdGate] != 1 || gates[historyGate] != 1 {
		problems = append(problems, "crd-compat job does not run each gate exactly once")
	}
	// The token goes to those two steps and nowhere else in the workflow.
	if strings.Count(raw, "github.token") != 2 || strings.Contains(raw, "GITHUB_TOKEN") {
		problems = append(problems, "the job token is handed to more than the two gate steps")
	}

	build, _ := jobs["build"].(map[string]any)
	needs, _ := build["needs"].([]any)
	if !slices.Contains(needs, any("crd-compat")) {
		problems = append(problems, "build job does not need the crd-compat job")
	}
	condition, _ := build["if"].(string)
	if !strings.Contains(condition, "always()") || strings.Contains(condition, "crd-compat") {
		problems = append(problems, "build job's condition would skip it, and so pass it, when crd-compat fails")
	}
	buildSteps, _ := build["steps"].([]any)
	var first map[string]any
	if len(buildSteps) > 0 {
		first, _ = buildSteps[0].(map[string]any)
	}
	if first["run"] != requireStep || !reflect.DeepEqual(first["env"], map[string]any{"CRD_COMPAT_RESULT": result}) {
		problems = append(problems, "build job's first step does not fail it unless crd-compat succeeded")
	}
	allowOnly("build job's first step", first, "name", "env", "run")
	return problems
}

func readCIWorkflow(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", ciWorkflow))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestCIJobThatNeedsTheBaselineIsWired: see ciBaselineWiringProblems. It also
// pins what the two tasks run.
func TestCIJobThatNeedsTheBaselineIsWired(t *testing.T) {
	t.Parallel()
	if problems := ciBaselineWiringProblems(t, readCIWorkflow(t)); len(problems) > 0 {
		t.Fatalf("ci.yml does not hold the compatibility gates to the baseline:\n%s", strings.Join(problems, "\n"))
	}
	taskfile, err := os.ReadFile(filepath.Join("..", "Taskfile.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for task, command := range map[string]string{
		"crd-compat":          "- ./scripts/check-crd-compat.sh",
		"verify-upgrade-path": "- go test ./scripts/ -count=1 -timeout 5m -run '^TestUpgradePath'",
	} {
		at := strings.Index(string(taskfile), "\n  "+task+":\n")
		if at < 0 {
			t.Errorf("Taskfile.yml has no %s task", task)
			continue
		}
		body := string(taskfile)[at+1:]
		if end := strings.Index(body, "\n\n"); end >= 0 {
			body = body[:end]
		}
		if !strings.Contains(body, command) {
			t.Errorf("the %s task does not run %q:\n%s", task, command, body)
		}
	}
}

// TestCIBaselineWiringCheckDetectsGaps edits the real ci.yml in each way the
// check above must catch.
func TestCIBaselineWiringCheckDetectsGaps(t *testing.T) {
	t.Parallel()
	workflow := readCIWorkflow(t)
	// inJob replaces old with replacement once, inside the text of one job.
	inJob := func(t *testing.T, job, old, replacement string) string {
		t.Helper()
		start := 0
		if job != "" {
			start = strings.Index(workflow, "\n  "+job+":\n")
		}
		at := -1
		if start >= 0 {
			at = strings.Index(workflow[start:], old)
		}
		if at < 0 {
			t.Fatalf("the %q job of ci.yml does not contain %q", job, old)
		}
		at += start
		return workflow[:at] + replacement + workflow[at+len(old):]
	}
	const (
		jobs        = "\njobs:\n"
		compat      = "\n  crd-compat:\n"
		required    = "          RELEASE_BASELINE_REQUIRED: \"1\"\n"
		crdRun      = "        run: go -C tools tool task crd-compat\n"
		historyRun  = "        run: go -C tools tool task verify-upgrade-path\n"
		depth       = "          fetch-depth: 0\n"
		requireName = "      - name: Require the CRD and upgrade-path compatibility gates\n"
		pinned      = "env is not as pinned"
		skipsBuild  = "build job's condition would skip it, and so pass it, when crd-compat fails"
		notRequired = "build job's first step does not fail it unless crd-compat succeeded"
	)
	for _, tc := range []struct{ name, job, old, new, want string }{
		{"workflow env", "", jobs, "\nenv:\n  CRD_COMPAT_OLD_DIR: config/crd/bases\n" + jobs, "ci.yml sets env"},
		{"workflow defaults", "", jobs, "\ndefaults: {run: {shell: 'bash {0} || true'}}\n" + jobs, "ci.yml sets defaults"},
		{"job env", "crd-compat", compat, compat + "    env: {CRD_COMPAT_BASELINE_REF: HEAD}\n", "crd-compat job sets env"},
		{"job defaults", "crd-compat", compat, compat + "    defaults: {run: {shell: 'bash {0} || true'}}\n", "crd-compat job sets defaults"},
		{"job container", "crd-compat", compat, compat + "    container: {image: alpine, env: {CRD_COMPAT_BASELINE_REF: HEAD}}\n", "crd-compat job sets container"},
		{"job if", "crd-compat", compat, compat + "    if: github.event_name == 'push'\n", "crd-compat job sets if"},
		{"job continue-on-error", "crd-compat", compat, compat + "    continue-on-error: true\n", "crd-compat job sets continue-on-error"},
		{"job with a write scope", "crd-compat", "      contents: read\n", "      contents: write\n", "crd-compat job permissions are not contents: read alone"},
		{"shallow checkout", "crd-compat", depth, "", "crd-compat job does not start with a checkout at fetch-depth: 0"},
		{"checkout of another ref", "crd-compat", depth, depth + "          ref: main\n", "crd-compat checkout input sets ref"},
		{"baseline not required", "crd-compat", required, "", "crd-compat step 'go -C tools tool task crd-compat' " + pinned},
		{"baseline named by hand", "crd-compat", required, required + "          CRD_COMPAT_BASELINE_REF: HEAD\n", "crd-compat step 'go -C tools tool task crd-compat' " + pinned},
		{"another repository's releases", "crd-compat", required, required + "          RELEASE_REPOSITORY: example/fork\n", "crd-compat step 'go -C tools tool task crd-compat' " + pinned},
		{"gate step if", "crd-compat", crdRun, "        if: github.event_name == 'push'\n" + crdRun, "crd-compat step 'go -C tools tool task crd-compat' sets if"},
		{"gate step continue-on-error", "crd-compat", historyRun, "        continue-on-error: true\n" + historyRun, "crd-compat step 'go -C tools tool task verify-upgrade-path' sets continue-on-error"},
		{"gate step shell", "crd-compat", crdRun, "        shell: bash {0} || true\n" + crdRun, "crd-compat step 'go -C tools tool task crd-compat' sets shell"},
		{"gate result ignored", "crd-compat", crdRun, "        run: go -C tools tool task crd-compat || true\n", "crd-compat job does not run each gate exactly once"},
		{"history gate dropped", "crd-compat", historyRun, "        run: echo skipped\n", "crd-compat job does not run each gate exactly once"},
		{"step that sets a variable for the gates", "crd-compat", "      - name: Check CRD schema compatibility", "      - run: echo CRD_COMPAT_BASELINE_REF=HEAD >> \"$GITHUB_ENV\"\n      - name: Check CRD schema compatibility", "crd-compat job runs a script besides the two gates"},
		{"action step with env", "crd-compat", "      - uses: actions/setup-go@", "      - env: {CRD_COMPAT_BASELINE_REF: HEAD}\n        uses: actions/setup-go@", "crd-compat step 2 sets env"},
		{"token for another step", "test", "      - name: Run test task\n", "      - name: Run test task\n        env:\n          GH_TOKEN: ${{ github.token }}\n", "the job token is handed to more than the two gate steps"},

		{"build without the gates", "build", "crd-compat, lint", "lint", "build job does not need the crd-compat job"},
		{"build skipped when the gates fail", "build", "        needs.lint.result == 'success' &&\n", "        needs.lint.result == 'success' &&\n        needs.crd-compat.result == 'success' &&\n", skipsBuild},
		{"build on the default condition", "build", "        always() &&\n", "", skipsBuild},
		{"build's check removed", "build", requireName, "      - name: Say hello\n        run: echo hello\n" + requireName, notRequired},
		{"build's check softened", "build", "            exit 1\n", "            exit 0\n", notRequired},
		{"build's check of another result", "build", "${{ needs.crd-compat.result }}", "${{ needs.lint.result }}", notRequired},
		{"build's check if", "build", requireName, requireName + "        if: github.event_name == 'pull_request'\n", "build job's first step sets if"},
		{"build's check continue-on-error", "build", requireName, requireName + "        continue-on-error: true\n", "build job's first step sets continue-on-error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			edited := inJob(t, tc.job, tc.old, tc.new)
			if problems := ciBaselineWiringProblems(t, edited); !slices.Contains(problems, tc.want) {
				t.Errorf("problems = %q, want %q", problems, tc.want)
			}
		})
	}
}

// TestCRDCompatBaselineIsNotNamedWhereRequired: in CI the baseline is the one
// the repository decides. Where RELEASE_BASELINE_REQUIRED is set the gate
// refuses a baseline it is handed, by ref or as a directory: with HEAD as the
// ref it would compare the tree with itself and pass.
func TestCRDCompatBaselineIsNotNamedWhereRequired(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the crd-compat gate")
	}
	t.Parallel()
	for name, named := range map[string]string{
		"the tree itself":    "CRD_COMPAT_BASELINE_REF=HEAD",
		"the release before": "CRD_COMPAT_BASELINE_REF=v0.7.0",
		"a directory":        "CRD_COMPAT_OLD_DIR=config/crd/bases",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			variable, _, _ := strings.Cut(named, "=")
			passed, out, api := crdCompatRun{
				age: justNow, releases: []string{"v0.7.0"}, env: []string{"RELEASE_BASELINE_REQUIRED=1", named},
			}.do(t)
			if passed || !strings.Contains(out, variable+" is set, and a baseline is required here") ||
				!strings.Contains(out, "never named by hand; nothing was compared") {
				t.Errorf("gate passed = %v, want it to refuse %s:\n%s", passed, variable, out)
			}
			if strings.Contains(out, "check-crd-compat: OK") || strings.Contains(out, "gate passes") {
				t.Errorf("gate says it passed:\n%s", out)
			}
			if requests, _ := api.seen(); requests != 0 {
				t.Errorf("requests = %d, want none", requests)
			}
		})
	}
	// Without the setting the same tree passes against itself, which is why
	// the setting matters.
	passed, out, _ := crdCompatRun{age: justNow, releases: []string{"v0.7.0"}, env: []string{"CRD_COMPAT_BASELINE_REF=HEAD"}}.do(t)
	if !passed || !strings.Contains(out, "baseline is HEAD, named by CRD_COMPAT_BASELINE_REF") {
		t.Errorf("a contributor naming HEAD: passed = %v:\n%s", passed, out)
	}
	// Required and not named: the gate works out the baseline as in CI.
	passed, out, _ = crdCompatRun{age: justNow, releases: []string{"v0.7.0"}, env: []string{"RELEASE_BASELINE_REQUIRED=1"}}.do(t)
	if !passed || !strings.Contains(out, "baseline is release tag v0.7.0") {
		t.Errorf("required, not named: passed = %v:\n%s", passed, out)
	}
}
