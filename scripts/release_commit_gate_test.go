/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package scripts

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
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

func TestReleaseCommitAcceptsValidVersions(t *testing.T) {
	r := newReleaseRepo(t)
	for _, version := range []string{
		"0.10.0", "1.0.0-0", "1.0.0-rc.1", "1.0.0-rc10", "1.0.0-rc-1.x--y", "1.0.0-0a", "1.0.0",
	} {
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

// TestReleaseCommitRejectsLaterCommit: the manifest still says 0.1.0 on every
// commit up to the next release, but only one of them is the 0.1.0 release.
func TestReleaseCommitRejectsLaterCommit(t *testing.T) {
	newReleaseRepo(t).wantRejected("its subject is", "v0.1.0")

	r := newReleaseRepo(t)
	r.commit("chore(main): release 0.1.0", "")
	r.publishMain()
	r.wantRejected("does not change the version", "v0.1.0")
}

func TestReleaseCommitRejectsMalformedTag(t *testing.T) {
	r := newReleaseRepo(t)
	for _, tag := range []string{
		"", "v", "v1", "v0.2", "0.2.0", "v0.2.0.1", "v01.2.0", "v0.2.0-", "v0.2.0+build",
		"v1.0.0-01", "v1.0.0-rc.01", "v1.0.0-.rc", "v1.0.0-rc.", "v1.0.0-rc..1", "v1.0.0-rc_1",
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

var pinnedCheckout = regexp.MustCompile(`^actions/checkout@[0-9a-f]{40}$`)

// hostedRunner matches the labels of GitHub's own Ubuntu runners, whichever
// image version the workflow pins. Anything else, a self-hosted runner above
// all, is not where the gates and the signing identity belong.
var hostedRunner = regexp.MustCompile(`^ubuntu-(latest|[0-9]+\.[0-9]+)(-arm)?$`)

// releaseWorkflowProblems reports changes to release.yml that could bypass
// either gate: the release commit check, or the wait for CI and e2e. It allows
// only the keys known to be harmless, so a new one has to be considered here.
//
// The shape it holds the workflow to: it runs for v* tag pushes only; a
// read-only checks job runs both gates and nothing else; the release job needs
// it and runs both gates again before anything else, because a re-run of the
// release job alone does not run the checks job again; every other job needs
// the release job. Environment variables are set only where listed
// here, because one such as BASH_ENV or PATH changes what a gate step runs.
//
// A failed gate stops the job only while every later step keeps the default
// "run if everything before succeeded". So no step in the file, in any job,
// may carry its own condition, tolerate its own failure or choose its shell,
// and no script may switch off the shell's stop-on-error. No step needs any
// of these today.
//
// It reads the file strictly. A repeated key, a second YAML document or both
// spellings of "on" would leave it checking one reading of the file while
// GitHub might run another.
func releaseWorkflowProblems(t *testing.T, raw string) []string {
	t.Helper()
	var problems []string
	// Any line that starts or ends a document, whatever follows the marker
	// on it. The workflow has no such line, not even a leading one.
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "---") || strings.HasPrefix(line, "...") {
			problems = append(problems, "workflow holds a YAML document marker")
		}
	}
	var workflow map[string]any
	if err := yaml.UnmarshalStrict([]byte(raw), &workflow); err != nil {
		t.Logf("release.yml: %v", err)
		return append(problems, "workflow is not strict YAML")
	}
	allowOnly := func(what string, got map[string]any, allowed ...string) {
		for key := range got {
			if !slices.Contains(allowed, key) {
				problems = append(problems, what+" sets "+key)
			}
		}
	}
	// checkCommitGate holds the first two steps of a job to the checkout of
	// the tagged commit and the release commit gate.
	checkCommitGate := func(job string, steps []any) {
		checkout, _ := steps[0].(map[string]any)
		gate, _ := steps[1].(map[string]any)
		// actions/checkout itself, at a full commit: not a fork, a path
		// inside it, or a tag or branch that can move.
		if uses, _ := checkout["uses"].(string); !pinnedCheckout.MatchString(uses) {
			problems = append(problems, job+" job: first step is not the checkout")
		}
		allowOnly(job+" checkout step", checkout, "name", "uses", "with")
		with, _ := checkout["with"].(map[string]any)
		allowOnly(job+" checkout input", with, "fetch-depth", "persist-credentials")
		if gate["run"] != "./scripts/"+releaseCommitGate+` "${GITHUB_REF_NAME}" HEAD` {
			problems = append(problems, job+" job: second step is not the commit gate")
		}
		allowOnly(job+" commit gate step", gate, "name", "run")
	}

	// YAML 1.1 reads the bare key on as the boolean true, and a quoted "on"
	// as the string. Only one of them may be there.
	allowOnly("workflow", workflow, "name", "on", "true", "permissions", "env", "jobs")
	triggers, quoted := workflow["on"]
	if bare, found := workflow["true"]; found {
		if quoted {
			problems = append(problems, "workflow sets on twice")
		}
		triggers = bare
	}
	if !reflect.DeepEqual(triggers, map[string]any{"push": map[string]any{"tags": []any{"v*"}}}) {
		problems = append(problems, "workflow is not triggered by v* tag pushes alone")
	}
	// Names the build steps use. None of them changes how a step is run.
	env, _ := workflow["env"].(map[string]any)
	allowOnly("workflow env", env, "REGISTRY", "IMAGE_NAMESPACE", "IMAGE_NAME", "PROBE_NAME",
		"NODE_AGENT_NAME", "BUNDLE_NAME", "CATALOG_NAME")

	jobs := map[string]map[string]any{}
	rawJobs, _ := workflow["jobs"].(map[string]any)
	for name, job := range rawJobs {
		jobs[name], _ = job.(map[string]any)
	}
	for name, job := range jobs {
		// A job has no env of its own, and runs on a GitHub-hosted runner.
		allowed := []string{"name", "permissions", "runs-on", "steps", "timeout-minutes"}
		if runner, _ := job["runs-on"].(string); !hostedRunner.MatchString(runner) {
			problems = append(problems, name+" job does not run on a GitHub-hosted Ubuntu runner")
		}
		if name != "checks" {
			allowed = append(allowed, "needs")
			needs := "release"
			if name == "release" {
				needs = "checks"
			}
			if job["needs"] != needs {
				problems = append(problems, name+" job does not need the "+needs+" job")
			}
		}
		allowOnly(name+" job", job, allowed...)
	}

	// checkCIGate holds the third step of a job to the CI gate, with exactly
	// the environment given. The script's settings only change how long it
	// waits, and GITHUB_API_URL where it asks; none has a place here beyond
	// what is listed.
	checkCIGate := func(job string, steps []any, env map[string]any) {
		gate, _ := steps[2].(map[string]any)
		if gate["run"] != "./scripts/"+releaseCIGate+" HEAD" {
			problems = append(problems, job+" job: third step is not the CI gate")
		}
		allowOnly(job+" CI gate step", gate, "name", "run", "env")
		if !reflect.DeepEqual(gate["env"], env) {
			problems = append(problems, job+" CI gate step env is not as pinned")
		}
	}
	const token = "${{ github.token }}"

	checks := jobs["checks"]
	// The job that waits holds no write scope, and the job that can write
	// does not start until it has passed.
	if !reflect.DeepEqual(checks["permissions"], map[string]any{"contents": "read", "actions": "read"}) {
		problems = append(problems, "checks job permissions are not contents: read and actions: read")
	}
	if steps, _ := checks["steps"].([]any); len(steps) != 3 {
		problems = append(problems, "checks job is not the checkout and the two gates")
	} else {
		checkCommitGate("checks", steps)
		checkCIGate("checks", steps, map[string]any{"GH_TOKEN": token})
	}

	// The release job runs both gates again as its first steps. The checks
	// job has done the waiting, so here the CI gate gives up after five
	// minutes. The job's scopes are pinned: what it publishes and signs with,
	// plus actions: read for that gate.
	release := jobs["release"]
	if !reflect.DeepEqual(release["permissions"], map[string]any{
		"contents": "write", "packages": "write", "id-token": "write", "attestations": "write", "actions": "read",
	}) {
		problems = append(problems, "release job permissions are not as pinned")
	}
	if steps, _ := release["steps"].([]any); len(steps) < 3 {
		problems = append(problems, "release job lacks the checkout and the two gates")
	} else {
		checkCommitGate("release", steps)
		checkCIGate("release", steps, map[string]any{"GH_TOKEN": token, "RELEASE_CI_TIMEOUT": "300"})
	}

	// Every step of every job, the gates included and everything after them.
	// The keys left out are the ones that change whether or how a step runs
	// after a failure: if, continue-on-error, shell, and whatever GitHub adds.
	for name, job := range jobs {
		steps, _ := job["steps"].([]any)
		for i, raw := range steps {
			step, _ := raw.(map[string]any)
			what := name + " step '" + stepLabel(step, i) + "'"
			allowOnly(what, step, "name", "id", "uses", "with", "env", "run")
			if script, scripted := step["run"].(string); scripted {
				for _, problem := range scriptProblems(script) {
					problems = append(problems, what+" "+problem)
				}
			}
		}
	}
	return problems
}

// stepLabel names a step for a problem report: its name, else the action it
// uses without the commit, else its position.
func stepLabel(step map[string]any, index int) string {
	if name, _ := step["name"].(string); name != "" {
		return name
	}
	if uses, _ := step["uses"].(string); uses != "" {
		return strings.SplitN(uses, "@", 2)[0]
	}
	return fmt.Sprintf("#%d", index+1)
}

// ignoresFailure matches the common ways a script carries on after a command
// fails: switching errexit or pipefail off, and swallowing an exit status. It
// cannot catch every shell idiom; it catches the ones a quick edit reaches
// for.
var ignoresFailure = regexp.MustCompile(
	`set\s+\+[a-zA-Z]*e|set\s+\+o\s+(errexit|pipefail)|\|\|\s*(true\b|:(\s|$)|exit\s+0\b)`)

// scriptProblems reports what lets a step's script carry on after one of its
// commands failed. A script of more than one command has to open with
// "set -euo pipefail", as every such script in the workflow does: the
// runner's default shell stops on a failed command but not on a failed
// pipeline.
func scriptProblems(script string) []string {
	var problems []string
	// Logical lines: comments and blank lines dropped, "\" continuations
	// joined.
	var commands []string
	continued := false
	for _, line := range strings.Split(script, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if continued {
			commands[len(commands)-1] += " " + trimmed
		} else {
			commands = append(commands, trimmed)
		}
		continued = strings.HasSuffix(trimmed, "\\")
	}
	for _, command := range commands {
		if ignoresFailure.MatchString(command) {
			problems = append(problems, "ignores a failing command")
			break
		}
	}
	if len(commands) > 1 && commands[0] != "set -euo pipefail" {
		problems = append(problems, "does not start with set -euo pipefail")
	}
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

// TestReleaseWorkflowRunsGatesFirst: the gates only help if nothing but a
// checkout precedes them and their failure stops everything.
func TestReleaseWorkflowRunsGatesFirst(t *testing.T) {
	if problems := releaseWorkflowProblems(t, readReleaseWorkflow(t)); len(problems) > 0 {
		t.Fatalf("release.yml does not enforce the release gates:\n%s", strings.Join(problems, "\n"))
	}
}

// jobLine returns the first line of one job of a workflow that starts with
// prefix. The cases below take the lines they edit from release.yml this way,
// so that a routine update of what follows the prefix, such as a new action
// commit or runner image, does not break them.
func jobLine(t *testing.T, workflow, job, prefix string) string {
	t.Helper()
	start := strings.Index(workflow, "\n  "+job+":\n")
	if start < 0 {
		t.Fatalf("release.yml has no %s job", job)
	}
	at := strings.Index(workflow[start:], "\n"+prefix)
	if at < 0 {
		t.Fatalf("the %s job of release.yml has no line starting %q", job, prefix)
	}
	line := workflow[start+at+1:]
	return line[:strings.Index(line, "\n")+1]
}

// editJob applies one replacement inside the text of one job of a workflow,
// because the checks and release jobs share several lines. An empty job means
// anywhere in the workflow.
func editJob(t *testing.T, workflow, job, old, replacement string) string {
	t.Helper()
	start := 0
	if job != "" {
		start = strings.Index(workflow, "\n  "+job+":\n")
	}
	if start < 0 {
		t.Fatalf("release.yml has no %s job", job)
	}
	at := strings.Index(workflow[start:], old)
	if at < 0 {
		t.Fatalf("the %s job of release.yml does not contain %q", job, old)
	}
	at += start
	return workflow[:at] + replacement + workflow[at+len(old):]
}

// TestReleaseWorkflowCheckDetectsBypasses edits the real workflow in each way
// the check above must catch.
func TestReleaseWorkflowCheckDetectsBypasses(t *testing.T) {
	const (
		jobs       = "\njobs:\n"
		env        = "\nenv:\n"
		checks     = "\n  checks:\n"
		release    = "\n  release:\n"
		public     = "\n  verify-public:\n"
		commitGate = "      - name: Check the tag is a release commit on main\n"
		ciGate     = "      - name: Wait for CI and the full e2e suite to pass on this commit\n"
		recheck    = "      - name: Check CI and e2e are still green on this commit\n"
		fetch      = "          fetch-depth: 0\n"
		ciRun      = "        run: ./scripts/check-release-ci.sh HEAD\n"
		token      = "          GH_TOKEN: ${{ github.token }}\n"

		notTagsAlone = "workflow is not triggered by v* tag pushes alone"
		notStrict    = "workflow is not strict YAML"
	)
	var (
		workflow        = readReleaseWorkflow(t)
		checksRunner    = jobLine(t, workflow, "checks", "    runs-on: ")
		releaseRunner   = jobLine(t, workflow, "release", "    runs-on: ")
		checksCheckout  = jobLine(t, workflow, "checks", "      - uses: actions/checkout@")
		releaseCheckout = jobLine(t, workflow, "release", "      - uses: actions/checkout@")
		someCommit      = strings.Repeat("0123456789", 4)
		notHosted       = " job does not run on a GitHub-hosted Ubuntu runner"
	)
	for _, tc := range []struct{ name, job, old, new, want string }{
		{"workflow defaults", "", jobs, "\ndefaults: {run: {shell: sh}}\n" + jobs, "workflow sets defaults"},
		{"workflow concurrency", "", jobs, "\nconcurrency: {group: release, cancel-in-progress: true}\n" + jobs, "workflow sets concurrency"},
		{"workflow env BASH_ENV", "", env, env + "  BASH_ENV: ./scripts/env.sh\n", "workflow env sets BASH_ENV"},
		{"workflow env PATH", "", env, env + "  PATH: ./bin\n", "workflow env sets PATH"},
		{"workflow env PYTHONPATH", "", env, env + "  PYTHONPATH: ./hack\n", "workflow env sets PYTHONPATH"},
		{"workflow env LD_PRELOAD", "", env, env + "  LD_PRELOAD: ./hook.so\n", "workflow env sets LD_PRELOAD"},
		{"manual trigger", "", "\non:\n", "\non:\n  workflow_dispatch:\n", notTagsAlone},
		{"branch trigger", "", "    tags:\n", "    branches: [main]\n    tags:\n", notTagsAlone},
		{"other tags", "", "      - \"v*\"\n", "      - \"v*\"\n      - \"*\"\n", notTagsAlone},
		{"second on", "", jobs, "\n\"on\": {workflow_dispatch: {}}\n" + jobs, "workflow sets on twice"},
		{"second env block", "", jobs, "\nenv:\n  BASH_ENV: ./scripts/env.sh\n" + jobs, notStrict},
		{"second jobs block", "", "\n  verify-public:\n", "\njobs:\n  verify-public:\n", notStrict},
		{"second document", "", jobs, "\n---\n" + jobs, "workflow holds a YAML document marker"},
		{"second document, marker with a tag", "", jobs, "\n---\t!!map\n" + jobs, "workflow holds a YAML document marker"},
		{"second document after an end marker", "", jobs, "\n...\n" + jobs, "workflow holds a YAML document marker"},
		{"second run in a gate step", "checks", ciRun, ciRun + "        run: echo skipped\n", notStrict},
		{"second run in the commit gate", "release", commitGate, commitGate + "        run: echo skipped\n", notStrict},

		{"release env", "release", release, release + "    env: {BASH_ENV: ./scripts/env.sh}\n", "release job sets env"},
		{"release runner", "release", releaseRunner, "    runs-on: self-hosted\n", "release" + notHosted},
		{"release runner by labels", "release", releaseRunner, "    runs-on: [self-hosted, linux]\n", "release" + notHosted},
		{"release runner group", "release", releaseRunner, "    runs-on: {group: builders}\n", "release" + notHosted},
		{"release gate env", "release", commitGate, commitGate + "        env: {BASH_ENV: ./scripts/env.sh}\n", "release commit gate step sets env"},

		{"release defaults", "release", release, release + "    defaults: {run: {shell: sh}}\n", "release job sets defaults"},
		{"release continue-on-error", "release", release, release + "    continue-on-error: true\n", "release job sets continue-on-error"},
		{"release if", "release", release, release + "    if: always()\n", "release job sets if"},
		{"release without the checks", "release", "    needs: checks\n", "", "release job does not need the checks job"},
		{"release needs another job", "release", "    needs: checks\n", "    needs: verify-public\n", "release job does not need the checks job"},
		{"release checkout ref", "release", fetch, fetch + "          ref: main\n", "release checkout input sets ref"},
		{"release checkout of another repository", "release", fetch, fetch + "          repository: example/fork\n", "release checkout input sets repository"},
		{"release checkout at a tag", "release", releaseCheckout, "      - uses: actions/checkout@v7\n", "release job: first step is not the checkout"},
		{"release checkout from a fork", "release", releaseCheckout, "      - uses: example/checkout@" + someCommit + "\n", "release job: first step is not the checkout"},
		{"release checkout of a path in the action", "release", releaseCheckout, "      - uses: actions/checkout/sub@" + someCommit + "\n", "release job: first step is not the checkout"},
		{"release gate if", "release", commitGate, commitGate + "        if: false\n", "release commit gate step sets if"},
		{"release gate continue-on-error", "release", commitGate, commitGate + "        continue-on-error: true\n", "release commit gate step sets continue-on-error"},
		{"release gate shell", "release", commitGate, commitGate + "        shell: bash {0} || true\n", "release commit gate step sets shell"},
		{"release step before gate", "release", commitGate, "      - run: echo early\n" + commitGate, "release job: second step is not the commit gate"},
		{"release step between gates", "release", recheck, "      - run: echo between\n" + recheck, "release job: third step is not the CI gate"},
		{"release CI gate result ignored", "release", ciRun, "        run: ./scripts/check-release-ci.sh HEAD || true\n", "release job: third step is not the CI gate"},
		{"release CI gate if", "release", recheck, recheck + "        if: github.run_attempt == 1\n", "release CI gate step sets if"},
		{"release CI gate continue-on-error", "release", recheck, recheck + "        continue-on-error: true\n", "release CI gate step sets continue-on-error"},
		{"release CI gate shell", "release", recheck, recheck + "        shell: bash {0} || true\n", "release CI gate step sets shell"},
		{"release CI gate pointed elsewhere", "release", token, token + "          GITHUB_API_URL: https://example.test\n", "release CI gate step env is not as pinned"},
		{"release CI gate timeout", "release", "          RELEASE_CI_TIMEOUT: \"300\"\n", "          RELEASE_CI_TIMEOUT: \"0\"\n", "release CI gate step env is not as pinned"},
		{"release without actions: read", "release", "      actions: read\n", "", "release job permissions are not as pinned"},
		{"release with another scope", "release", "      actions: read\n", "      actions: write\n", "release job permissions are not as pinned"},

		{"dependent job if", "verify-public", public, public + "    if: always()\n", "verify-public job sets if"},
		{"independent job", "verify-public", "    needs: release\n", "", "verify-public job does not need the release job"},
		{"job that skips the release", "verify-public", "    needs: release\n", "    needs: checks\n", "verify-public job does not need the release job"},

		{"checks if", "checks", checks, checks + "    if: false\n", "checks job sets if"},
		{"checks env", "checks", checks, checks + "    env: {BASH_ENV: ./scripts/env.sh}\n", "checks job sets env"},
		{"checks runner", "checks", checksRunner, "    runs-on: self-hosted\n", "checks" + notHosted},
		{"checks commit gate env", "checks", commitGate, commitGate + "        env: {PATH: ./bin}\n", "checks commit gate step sets env"},
		{"checks continue-on-error", "checks", checks, checks + "    continue-on-error: true\n", "checks job sets continue-on-error"},
		{"checks needs", "checks", checks, checks + "    needs: verify-public\n", "checks job sets needs"},
		{"checks with a write scope", "checks", "      actions: read\n", "      actions: read\n      packages: write\n", "checks job permissions are not contents: read and actions: read"},
		{"checks checkout ref", "checks", fetch, fetch + "          ref: main\n", "checks checkout input sets ref"},
		{"checks checkout at a branch", "checks", checksCheckout, "      - uses: actions/checkout@main\n", "checks job: first step is not the checkout"},
		{"checks commit gate if", "checks", commitGate, commitGate + "        if: false\n", "checks commit gate step sets if"},
		{"checks step before gates", "checks", commitGate, "      - run: echo early\n" + commitGate, "checks job is not the checkout and the two gates"},
		{"checks step between gates", "checks", ciGate, "      - run: echo between\n" + ciGate, "checks job is not the checkout and the two gates"},
		{"CI gate result ignored", "checks", ciRun, "        run: ./scripts/check-release-ci.sh HEAD || true\n", "checks job: third step is not the CI gate"},
		{"CI gate on another commit", "checks", ciRun, "        run: ./scripts/check-release-ci.sh origin/main\n", "checks job: third step is not the CI gate"},
		{"CI gate if", "checks", ciGate, ciGate + "        if: false\n", "checks CI gate step sets if"},
		{"CI gate continue-on-error", "checks", ciGate, ciGate + "        continue-on-error: true\n", "checks CI gate step sets continue-on-error"},
		{"CI gate shell", "checks", ciGate, ciGate + "        shell: bash {0} || true\n", "checks CI gate step sets shell"},
		{"CI gate setting", "checks", token, token + "          RELEASE_CI_TIMEOUT: 0\n", "checks CI gate step env is not as pinned"},
		{"CI gate pointed elsewhere", "checks", token, token + "          GITHUB_API_URL: https://example.test\n", "checks CI gate step env is not as pinned"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edited := editJob(t, workflow, tc.job, tc.old, tc.new)
			if problems := releaseWorkflowProblems(t, edited); !slices.Contains(problems, tc.want) {
				t.Errorf("problems = %q, want %q", problems, tc.want)
			}
		})
	}

	// A step after the gates that would still run, or carry on, after a
	// failure. The step lines come from release.yml, as above.
	label := func(nameLine string) string {
		return strings.TrimSuffix(strings.TrimPrefix(nameLine, "      - name: "), "\n")
	}
	var (
		publish  = jobLine(t, workflow, "release", "      - name: Create GitHub release")
		push     = jobLine(t, workflow, "release", "      - name: Build and push operator image")
		attest   = jobLine(t, workflow, "release", "      - name: Attest operator image provenance")
		sign     = jobLine(t, workflow, "release", "      - name: Sign images and chart")
		setupGo  = jobLine(t, workflow, "release", "      - uses: actions/setup-go@")
		anonPull = jobLine(t, workflow, "verify-public", "      - name: Check anonymous pull access")
		strict   = "          set -euo pipefail\n"
		stepOf   = func(job, line string) string { return job + " step '" + label(line) + "'" }
		lateStep = []struct{ name, job, old, new, want string }{
			{"GitHub Release step if always", "release", publish, publish + "        if: always()\n", stepOf("release", publish) + " sets if"},
			{"GitHub Release step if not cancelled", "release", publish, publish + "        if: ${{ !cancelled() }}\n", stepOf("release", publish) + " sets if"},
			{"GitHub Release step if success", "release", publish, publish + "        if: success()\n", stepOf("release", publish) + " sets if"},
			{"image push step if failure", "release", push, push + "        if: failure()\n", stepOf("release", push) + " sets if"},
			{"image push step continue-on-error", "release", push, push + "        continue-on-error: true\n", stepOf("release", push) + " sets continue-on-error"},
			{"image push step shell", "release", push, push + "        shell: bash {0}\n", stepOf("release", push) + " sets shell"},
			{"attestation step if always", "release", attest, attest + "        if: always()\n", stepOf("release", attest) + " sets if"},
			{"attestation step if cancelled", "release", attest, attest + "        if: cancelled() || failure()\n", stepOf("release", attest) + " sets if"},
			{"attestation step continue-on-error", "release", attest, attest + "        continue-on-error: ${{ true }}\n", stepOf("release", attest) + " sets continue-on-error"},
			{"unnamed step if always", "release", setupGo, setupGo + "        if: always()\n", "release step 'actions/setup-go' sets if"},
			{"later job step if always", "verify-public", anonPull, anonPull + "        if: always()\n", stepOf("verify-public", anonPull) + " sets if"},
		}
	)
	for _, tc := range lateStep {
		t.Run(tc.name, func(t *testing.T) {
			edited := editJob(t, workflow, tc.job, tc.old, tc.new)
			if problems := releaseWorkflowProblems(t, edited); !slices.Contains(problems, tc.want) {
				t.Errorf("problems = %q, want %q", problems, tc.want)
			}
		})
	}
	// Scripts that carry on after a failed command: each edit replaces the
	// "set -euo pipefail" that opens the signing step's script.
	signAt := strings.Index(workflow, sign)
	strictAt := strings.Index(workflow[signAt:], strict)
	if signAt < 0 || strictAt < 0 {
		t.Fatal("the signing step of release.yml no longer opens with set -euo pipefail")
	}
	for name, tc := range map[string]struct{ opening, want string }{
		"errexit off":            {"          set +e\n", "ignores a failing command"},
		"errexit off with more":  {"          set -uo pipefail\n          set +eux\n", "ignores a failing command"},
		"pipefail off":           {strict + "          set +o pipefail\n", "ignores a failing command"},
		"status swallowed":       {strict + "          cosign version || true\n", "ignores a failing command"},
		"status swallowed by :":  {strict + "          cosign version || :\n", "ignores a failing command"},
		"status turned into 0":   {strict + "          cosign version || exit 0\n", "ignores a failing command"},
		"no strict mode":         {"", "does not start with set -euo pipefail"},
		"strict mode not first":  {"          echo signing\n" + strict, "does not start with set -euo pipefail"},
		"strict mode without -e": {"          set -uo pipefail\n", "does not start with set -euo pipefail"},
	} {
		t.Run("signing step: "+name, func(t *testing.T) {
			at := signAt + strictAt
			edited := workflow[:at] + tc.opening + workflow[at+len(strict):]
			want := stepOf("release", sign) + " " + tc.want
			if problems := releaseWorkflowProblems(t, edited); !slices.Contains(problems, want) {
				t.Errorf("problems = %q, want %q", problems, want)
			}
		})
	}

	// What a routine update changes is not a problem: another commit of the
	// checkout action, with or without a version comment, and another
	// GitHub-hosted Ubuntu image.
	for name, edit := range map[string][2]string{
		"new checkout commit": {releaseCheckout, "      - uses: actions/checkout@" + someCommit + " # v99.0.0\n"},
		"no version comment":  {checksCheckout, "      - uses: actions/checkout@" + someCommit + "\n"},
		"pinned runner image": {releaseRunner, "    runs-on: ubuntu-24.04\n"},
		"arm runner image":    {checksRunner, "    runs-on: ubuntu-24.04-arm\n"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, job := range []string{"checks", "release"} {
				if !strings.Contains(workflow[strings.Index(workflow, "\n  "+job+":\n"):], edit[0]) {
					continue
				}
				edited := editJob(t, workflow, job, edit[0], edit[1])
				if problems := releaseWorkflowProblems(t, edited); len(problems) > 0 {
					t.Errorf("%s job: problems = %q, want none", job, problems)
				}
			}
		})
	}

	// Each CI gate step, cut out whole: from its name to its run line.
	for _, tc := range []struct{ name, step, want string }{
		{"checks CI gate removed", ciGate, "checks job is not the checkout and the two gates"},
		{"release CI gate removed", recheck, "release job: third step is not the CI gate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workflow := readReleaseWorkflow(t)
			start := strings.Index(workflow, tc.step)
			if start < 0 {
				t.Fatalf("release.yml does not contain the step %q", tc.step)
			}
			end := strings.Index(workflow[start:], ciRun)
			if end < 0 {
				t.Fatalf("the step %q does not run the CI gate", tc.step)
			}
			edited := workflow[:start] + workflow[start+end+len(ciRun):]
			if problems := releaseWorkflowProblems(t, edited); !slices.Contains(problems, tc.want) {
				t.Errorf("problems = %q, want %q", problems, tc.want)
			}
		})
	}
}
