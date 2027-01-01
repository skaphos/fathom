/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

const releaseCommitGate = "check-release-commit.sh"

// releaseRepo is a throwaway repository standing in for the release job's
// checkout: a main branch published as origin/main, holding the history each
// test builds.
type releaseRepo struct {
	t   *testing.T
	dir string
}

func newReleaseRepo(t *testing.T) *releaseRepo {
	t.Helper()
	r := &releaseRepo{t: t, dir: t.TempDir()}
	r.git("init", "--quiet", "--initial-branch=main")
	r.commit("chore(main): release 0.1.0", "0.1.0")
	r.commit("feat: something", "")
	r.publishMain()
	return r
}

// env drops inherited GIT_* variables (a git hook sets GIT_DIR) and ignores
// user configuration, so commands act only on the throwaway repository.
func (r *releaseRepo) env() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return append(env,
		"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
}

func (r *releaseRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = r.dir, r.env()
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit records a commit, first setting the manifest version unless empty.
func (r *releaseRepo) commit(subject, version string) {
	r.t.Helper()
	if version != "" {
		r.writeManifest(`{".": "` + version + `"}`)
	}
	r.git("commit", "--quiet", "--allow-empty", "-m", subject)
}

func (r *releaseRepo) writeManifest(body string) {
	r.t.Helper()
	path := filepath.Join(r.dir, ".release-please-manifest.json")
	if err := os.WriteFile(path, []byte(body+"\n"), 0o600); err != nil {
		r.t.Fatal(err)
	}
	r.git("add", ".release-please-manifest.json")
}

func (r *releaseRepo) publishMain() {
	r.t.Helper()
	r.git("update-ref", "refs/remotes/origin/main", "refs/heads/main")
}

func (r *releaseRepo) check(args ...string) (bool, string) {
	r.t.Helper()
	script, err := filepath.Abs(releaseCommitGate)
	if err != nil {
		r.t.Fatal(err)
	}
	cmd := exec.Command("bash", append([]string{script}, args...)...)
	cmd.Dir, cmd.Env = r.dir, r.env()
	out, err := cmd.CombinedOutput()
	return err == nil, string(out)
}

func (r *releaseRepo) wantAccepted(args ...string) {
	r.t.Helper()
	if ok, out := r.check(args...); !ok {
		r.t.Fatalf("gate rejected %v:\n%s", args, out)
	}
}

// wantRejected also matches the reason, so a case cannot pass because an
// unrelated check happened to fail first.
func (r *releaseRepo) wantRejected(reason string, args ...string) {
	r.t.Helper()
	ok, out := r.check(args...)
	if ok {
		r.t.Fatalf("gate accepted %v:\n%s", args, out)
	}
	if !strings.Contains(out, reason) {
		r.t.Fatalf("gate rejected %v without %q:\n%s", args, reason, out)
	}
}

// TestReleaseCommitAcceptsSquashMerge: the normal case, including when main
// has moved on by the time the workflow runs.
func TestReleaseCommitAcceptsSquashMerge(t *testing.T) {
	r := newReleaseRepo(t)
	r.commit("chore(main): release 0.2.0 (#2)", "0.2.0")
	release := r.git("rev-parse", "HEAD")
	r.publishMain()
	r.wantAccepted("v0.2.0")

	r.commit("feat: later work", "")
	r.publishMain()
	r.wantAccepted("v0.2.0", release)
}

// TestReleaseCommitAcceptsPreviousSubject: the form release PRs used up to 0.3.0.
func TestReleaseCommitAcceptsPreviousSubject(t *testing.T) {
	r := newReleaseRepo(t)
	r.commit("chore(release): bump . to 0.2.0 (#2)", "0.2.0")
	r.publishMain()
	r.wantAccepted("v0.2.0")
}

// TestReleaseCommitRejectsMergeCommit: only squash merges are enabled here.
func TestReleaseCommitRejectsMergeCommit(t *testing.T) {
	r := newReleaseRepo(t)
	r.git("checkout", "--quiet", "-b", "release-please")
	r.commit("chore(main): release 0.2.0", "0.2.0")
	r.git("checkout", "--quiet", "main")
	r.git("merge", "--quiet", "--no-ff", "-m", "Merge pull request #2 from release-please", "release-please")
	r.publishMain()
	r.wantRejected("its subject is", "v0.2.0")
}

// TestReleaseCommitAcceptsVersionIncreases covers orderings a plain string
// comparison gets wrong.
func TestReleaseCommitAcceptsVersionIncreases(t *testing.T) {
	r := newReleaseRepo(t)
	for _, version := range []string{"0.9.0", "0.10.0", "1.0.0-rc.2", "1.0.0-rc.10", "1.0.0", "1.0.1"} {
		r.commit("chore(main): release "+version, version)
		r.publishMain()
		r.wantAccepted("v" + version)
	}
}

// TestReleaseCommitRejectsCommitNotOnMain is the SCM-2 scenario: a commit
// that looks like a release in every other way but was never merged.
func TestReleaseCommitRejectsCommitNotOnMain(t *testing.T) {
	r := newReleaseRepo(t)
	r.git("checkout", "--quiet", "-b", "unreviewed")
	r.commit("chore(main): release 0.2.0", "0.2.0")
	r.wantRejected("not reachable from origin/main", "v0.2.0")
}

func TestReleaseCommitRejectsVersionMismatch(t *testing.T) {
	r := newReleaseRepo(t)
	r.commit("chore(main): release 0.3.0", "0.2.0")
	r.publishMain()
	r.wantRejected("does not match", "v0.3.0")
}

// TestReleaseCommitRejectsOtherSubjects: a commit on main that changes the
// manifest to the tag's version is still not a release unless it says so.
func TestReleaseCommitRejectsOtherSubjects(t *testing.T) {
	for _, subject := range []string{
		"chore: edit the manifest (#2)",
		"chore(main): release 0.2.1 (#2)",
		"chore(main): release 0.2.0 and more (#2)",
		`Revert "chore(main): release 0.2.0 (#2)" (#3)`,
	} {
		r := newReleaseRepo(t)
		r.commit(subject, "0.2.0")
		r.publishMain()
		r.wantRejected("its subject is", "v0.2.0")
	}
}

// TestReleaseCommitRejectsVersionDecrease: going back to an older version is
// not a release of it, whatever the subject says.
func TestReleaseCommitRejectsVersionDecrease(t *testing.T) {
	for _, versions := range [][2]string{
		{"0.3.0", "0.2.0"}, {"0.10.0", "0.9.0"}, {"1.0.0", "1.0.0-rc.1"},
	} {
		r := newReleaseRepo(t)
		r.commit("chore(main): release "+versions[0], versions[0])
		r.commit("chore(main): release "+versions[1], versions[1])
		r.publishMain()
		r.wantRejected("does not raise the version", "v"+versions[1])
	}
}

// TestReleaseCommitRejectsLaterCommit: the manifest still says 0.1.0 on every
// commit up to the next release, but only one of them is the 0.1.0 release.
func TestReleaseCommitRejectsLaterCommit(t *testing.T) {
	newReleaseRepo(t).wantRejected("its subject is", "v0.1.0")

	r := newReleaseRepo(t)
	r.commit("chore(main): release 0.1.0", "")
	r.publishMain()
	r.wantRejected("does not raise the version", "v0.1.0")
}

func TestReleaseCommitRejectsMalformedTag(t *testing.T) {
	r := newReleaseRepo(t)
	for _, tag := range []string{
		"", "v", "v1", "v0.2", "0.2.0", "v0.2.0.1", "v01.2.0", "v0.2.0-", "v0.2.0+build",
		"v0.2.0 ", "v0.2.0/x", "v0.2.0\nv0.1.0", "--help",
	} {
		r.wantRejected("malformed release tag", tag)
	}
}

// TestReleaseCommitFailsClosed: when a check cannot be made, the answer is no.
func TestReleaseCommitFailsClosed(t *testing.T) {
	t.Run("no origin/main", func(t *testing.T) {
		r := newReleaseRepo(t)
		r.git("update-ref", "-d", "refs/remotes/origin/main")
		r.wantRejected("is missing", "v0.1.0")
	})
	t.Run("unknown commit", func(t *testing.T) {
		newReleaseRepo(t).wantRejected("is not a commit", "v0.1.0", "no-such-ref")
	})
	t.Run("no previous release", func(t *testing.T) {
		newReleaseRepo(t).wantRejected("at the parent of", "v0.1.0", "HEAD^")
	})
	t.Run("unreadable manifest", func(t *testing.T) {
		for _, body := range []string{`not json`, `{}`, `{".": null}`, `{".": ""}`, `{".": "0.2"}`} {
			r := newReleaseRepo(t)
			r.writeManifest(body)
			r.commit("chore(main): release 0.2.0", "")
			r.publishMain()
			r.wantRejected("no valid version in", "v0.2.0")
		}
	})
	t.Run("shallow clone", func(t *testing.T) {
		r := newReleaseRepo(t)
		shallow := &releaseRepo{t: t, dir: t.TempDir()}
		shallow.git("clone", "--quiet", "--depth=1", "file://"+r.dir, ".")
		shallow.wantRejected("shallow clone", "v0.1.0")
	})
	t.Run("no tag", func(t *testing.T) {
		newReleaseRepo(t).wantRejected("usage:")
	})
}

// releaseWorkflowProblems reports changes to release.yml that could bypass the
// gate. It allows only the keys known to be harmless, so a new one has to be
// considered here.
func releaseWorkflowProblems(t *testing.T, raw string) []string {
	t.Helper()
	var workflow struct {
		Defaults any                       `json:"defaults"`
		Jobs     map[string]map[string]any `json:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(raw), &workflow); err != nil {
		t.Fatal(err)
	}
	var problems []string
	allowOnly := func(what string, got map[string]any, allowed ...string) {
		for key := range got {
			if !slices.Contains(allowed, key) {
				problems = append(problems, what+" sets "+key)
			}
		}
	}
	if workflow.Defaults != nil {
		problems = append(problems, "workflow sets defaults")
	}
	for name, job := range workflow.Jobs {
		allowed := []string{"name", "permissions", "runs-on", "steps", "timeout-minutes"}
		if name != "release" {
			allowed = append(allowed, "needs")
			if job["needs"] != "release" {
				problems = append(problems, name+" job does not need the release job")
			}
		}
		allowOnly(name+" job", job, allowed...)
	}
	steps, _ := workflow.Jobs["release"]["steps"].([]any)
	if len(steps) < 2 {
		return append(problems, "release job lacks the checkout and the gate")
	}
	checkout, _ := steps[0].(map[string]any)
	gate, _ := steps[1].(map[string]any)
	if uses, _ := checkout["uses"].(string); !strings.HasPrefix(uses, "actions/checkout@") {
		problems = append(problems, "first step is not the checkout")
	}
	allowOnly("checkout step", checkout, "name", "uses", "with")
	with, _ := checkout["with"].(map[string]any)
	allowOnly("checkout input", with, "fetch-depth", "persist-credentials")
	if gate["run"] != "./scripts/"+releaseCommitGate+` "${GITHUB_REF_NAME}" HEAD` {
		problems = append(problems, "second step is not the gate")
	}
	allowOnly("gate step", gate, "name", "run")
	return problems
}

func readReleaseWorkflow(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestReleaseWorkflowRunsCommitGateFirst: the gate only helps if nothing but
// the checkout precedes it and its failure stops everything.
func TestReleaseWorkflowRunsCommitGateFirst(t *testing.T) {
	if problems := releaseWorkflowProblems(t, readReleaseWorkflow(t)); len(problems) > 0 {
		t.Fatalf("release.yml does not enforce the release commit gate:\n%s", strings.Join(problems, "\n"))
	}
}

// TestReleaseWorkflowCheckDetectsBypasses edits the real workflow in each way
// the check above must catch.
func TestReleaseWorkflowCheckDetectsBypasses(t *testing.T) {
	const (
		jobs     = "\njobs:\n"
		release  = "\n  release:\n"
		public   = "\n  verify-public:\n"
		gateName = "      - name: Check the tag is a release commit on main\n"
		fetch    = "          fetch-depth: 0\n"
	)
	for _, tc := range []struct{ name, old, new, want string }{
		{"workflow defaults", jobs, "\ndefaults: {run: {shell: sh}}\n" + jobs, "workflow sets defaults"},
		{"job defaults", release, release + "    defaults: {run: {shell: sh}}\n", "release job sets defaults"},
		{"job continue-on-error", release, release + "    continue-on-error: true\n", "release job sets continue-on-error"},
		{"dependent job if", public, public + "    if: always()\n", "verify-public job sets if"},
		{"independent job", "    needs: release\n", "", "verify-public job does not need the release job"},
		{"checkout ref", fetch, fetch + "          ref: main\n", "checkout input sets ref"},
		{"gate if", gateName, gateName + "        if: false\n", "gate step sets if"},
		{"gate continue-on-error", gateName, gateName + "        continue-on-error: true\n", "gate step sets continue-on-error"},
		{"gate shell", gateName, gateName + "        shell: bash {0} || true\n", "gate step sets shell"},
		{"step before gate", gateName, "      - run: echo early\n" + gateName, "second step is not the gate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := readReleaseWorkflow(t)
			edited := strings.Replace(original, tc.old, tc.new, 1)
			if edited == original {
				t.Fatalf("release.yml does not contain %q", tc.old)
			}
			if problems := releaseWorkflowProblems(t, edited); !slices.Contains(problems, tc.want) {
				t.Errorf("problems = %q, want %q", problems, tc.want)
			}
		})
	}
}
