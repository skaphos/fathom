/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package scripts

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"sigs.k8s.io/yaml"
)

const (
	releaseCIGate = "check-release-ci.sh"
	ciWorkflow    = ".github/workflows/ci.yml"
	e2eWorkflow   = ".github/workflows/e2e.yml"
)

// actionsJob and actionsRun are the fields of the GitHub API's job and
// workflow run objects that the gate reads.
type actionsJob struct {
	Name, Status, Conclusion string
}

type actionsRun struct {
	ID, Number          int
	Workflow            string
	Event, Branch, SHA  string
	Status, Conclusion  string
	Jobs                []actionsJob
	jobsStatus          int    // answer the job list with this HTTP status
	jobsBody            string // answer the job list with this body
	jobsBeyondFirstPage bool   // report more jobs than the list holds
}

// actionsPoll is what the API answers to one poll of the gate. status and
// body, when set, replace the run list.
type actionsPoll struct {
	runs    []actionsRun
	status  int
	body    string
	headers map[string]string // sent with an error status
}

// fakeActions stands in for the two GitHub API endpoints the gate reads. It
// answers the n-th run listing from the n-th poll, repeating the last one, and
// fails the test if the gate sends anything but a GET with the expected
// filters.
//
// Each fake has a token of its own, and only a request that carries it is the
// test's own. On a crowded machine a listener's port can be one that another
// process still sends to, for example a gate left running by a test that was
// stopped. Such a request is answered as GitHub answers a bad token, and is
// left out of every count and check. The gate has to send the token all the
// same: without it, it is the one that gets the 401.
type fakeActions struct {
	t     *testing.T
	sha   string
	token string
	mu    sync.Mutex
	polls []actionsPoll
	lists int
	srv   *httptest.Server
}

func newFakeActions(t *testing.T, sha string, polls ...actionsPoll) *fakeActions {
	t.Helper()
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	f := &fakeActions{t: t, sha: sha, token: "test-" + hex.EncodeToString(random), polls: polls}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

// env points the gate at this fake, with the token that marks its requests.
func (f *fakeActions) env() []string {
	return []string{"GITHUB_API_URL=" + f.srv.URL, "GH_TOKEN=" + f.token}
}

func (f *fakeActions) listings() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lists
}

func (f *fakeActions) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodGet {
		f.t.Errorf("%s %s: the gate must only read", r.Method, r.URL)
	}
	const root = "/repos/skaphos/fathom/actions/runs"
	query := r.URL.Query()
	if r.URL.Path == root {
		want := map[string]string{"head_sha": f.sha, "event": "push", "branch": "main", "per_page": "100"}
		for key, value := range want {
			if query.Get(key) != value {
				f.t.Errorf("run listing %s = %q, want %q", key, query.Get(key), value)
			}
		}
		poll := f.polls[min(f.lists, len(f.polls)-1)]
		f.lists++
		f.answer(w, poll.status, poll.headers, poll.body, runList(poll.runs))
		return
	}
	var id int
	if _, err := fmt.Sscanf(r.URL.Path, root+"/%d/jobs", &id); err != nil {
		f.t.Errorf("unexpected request %s", r.URL)
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if query.Get("filter") != "latest" || query.Get("per_page") != "100" {
		f.t.Errorf("job listing query = %q", r.URL.RawQuery)
	}
	// Job lists are read right after the run list of the same poll.
	for _, run := range f.polls[min(f.lists-1, len(f.polls)-1)].runs {
		if run.ID == id {
			f.answer(w, run.jobsStatus, nil, run.jobsBody, jobList(run))
			return
		}
	}
	f.t.Errorf("job listing for unknown run %d", id)
	w.WriteHeader(http.StatusNotFound)
}

func (f *fakeActions) answer(w http.ResponseWriter, status int, headers map[string]string, body string, doc any) {
	if status != 0 {
		for name, value := range headers {
			w.Header().Set(name, value)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
		return
	}
	if body == "" {
		raw, err := json.Marshal(doc)
		if err != nil {
			f.t.Error(err)
		}
		body = string(raw)
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

// orNull renders an unset conclusion as the API does: null.
func orNull(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func runList(runs []actionsRun) any {
	list := []map[string]any{}
	for _, run := range runs {
		list = append(list, map[string]any{
			"id": run.ID, "run_number": run.Number, "path": run.Workflow,
			"event": run.Event, "head_branch": run.Branch, "head_sha": run.SHA,
			"status": run.Status, "conclusion": orNull(run.Conclusion),
			"html_url": fmt.Sprintf("https://example.test/runs/%d", run.ID),
		})
	}
	return map[string]any{"total_count": len(list), "workflow_runs": list}
}

func jobList(run actionsRun) any {
	list := []map[string]any{}
	for _, job := range run.Jobs {
		list = append(list, map[string]any{
			"name": job.Name, "status": job.Status, "conclusion": orNull(job.Conclusion),
		})
	}
	total := len(list)
	if run.jobsBeyondFirstPage {
		total++
	}
	return map[string]any{"total_count": total, "jobs": list}
}

// fullE2EMatrix is the shard list the planner emits without a base ref, which
// is what a push to main runs.
func fullE2EMatrix(t *testing.T) []string {
	t.Helper()
	out, err := exec.Command("bash", "e2e-shards.sh").Output()
	if err != nil {
		t.Fatalf("e2e-shards.sh: %v", err)
	}
	var shards []string
	if err := json.Unmarshal(out, &shards); err != nil || len(shards) < 2 {
		t.Fatalf("full matrix %q: %v", out, err)
	}
	return shards
}

func passed(names ...string) []actionsJob {
	var jobs []actionsJob
	for _, name := range names {
		jobs = append(jobs, actionsJob{name, "completed", "success"})
	}
	return jobs
}

// releaseCIScenario is one release commit with its two green runs, as the API
// shows them once CI and e2e have passed. Tests copy and break them.
type releaseCIScenario struct {
	t    *testing.T
	repo *releaseRepo
	sha  string
	env  []string // added to the environment of every gate run
	out  string   // what the last gate run printed
}

func newReleaseCIScenario(t *testing.T) *releaseCIScenario {
	t.Helper()
	repo := newReleaseRepo(t)
	return &releaseCIScenario{t: t, repo: repo, sha: repo.git("rev-parse", "HEAD")}
}

func (s *releaseCIScenario) run(id int, workflow string, jobs []actionsJob) actionsRun {
	return actionsRun{
		ID: id, Number: id, Workflow: workflow, Event: "push", Branch: "main", SHA: s.sha,
		Status: "completed", Conclusion: "success", Jobs: jobs,
	}
}

// ciJobNames reads ci.yml: the names of the jobs a push to main runs, and of
// the jobs that only run on pull requests, each sorted.
func ciJobNames(t *testing.T) (onPush, pullRequestOnly []string) {
	t.Helper()
	for _, job := range workflowJobs(t, ciWorkflow) {
		name, _ := job["name"].(string)
		if job["if"] == "github.event_name == 'pull_request'" {
			pullRequestOnly = append(pullRequestOnly, name)
		} else {
			onPush = append(onPush, name)
		}
	}
	slices.Sort(onPush)
	slices.Sort(pullRequestOnly)
	return onPush, pullRequestOnly
}

// ci is the CI run of a push to main as ci.yml defines it today: every job
// passed, except the pull-request-only ones, which were skipped.
func (s *releaseCIScenario) ci() actionsRun {
	onPush, pullRequestOnly := ciJobNames(s.t)
	var jobs []actionsJob
	for _, name := range pullRequestOnly {
		jobs = append(jobs, actionsJob{name, "completed", "skipped"})
	}
	return s.run(1, ciWorkflow, append(jobs, passed(onPush...)...))
}

func (s *releaseCIScenario) e2e() actionsRun {
	jobs := passed("plan shards")
	for _, shard := range fullE2EMatrix(s.t) {
		jobs = append(jobs, passed("e2e ("+shard+")")...)
	}
	return s.run(2, e2eWorkflow, append(jobs, passed("kind e2e")...))
}

func (s *releaseCIScenario) green() actionsPoll {
	return actionsPoll{runs: []actionsRun{s.ci(), s.e2e()}}
}

// running returns the run as the API shows it before it completes.
func running(run actionsRun, status string) actionsRun {
	run.Status, run.Conclusion = status, ""
	return run
}

func concluded(run actionsRun, conclusion string) actionsRun {
	run.Conclusion = conclusion
	return run
}

// withoutJob drops the named job from the run's job list.
func withoutJob(run actionsRun, name string) actionsRun {
	run.Jobs = slices.DeleteFunc(slices.Clone(run.Jobs), func(job actionsJob) bool { return job.Name == name })
	return run
}

// withJob replaces the named job's conclusion, or its status when the
// conclusion is empty.
func withJob(run actionsRun, name, status, conclusion string) actionsRun {
	run.Jobs = slices.Clone(run.Jobs)
	for i, job := range run.Jobs {
		if job.Name == name {
			run.Jobs[i] = actionsJob{name, status, conclusion}
			return run
		}
	}
	panic("no job " + name)
}

// check runs the gate against the polls. The poll interval is zero, and the
// timeout and the grace for a missing run are in seconds: 0 means one poll
// decides.
func (s *releaseCIScenario) check(timeout, grace int, polls ...actionsPoll) (bool, string, *fakeActions) {
	s.t.Helper()
	api := newFakeActions(s.t, s.sha, polls...)
	ok, out := s.exec([]string{"HEAD"}, append(api.env(),
		fmt.Sprintf("RELEASE_CI_TIMEOUT=%d", timeout),
		fmt.Sprintf("RELEASE_CI_MISSING_GRACE=%d", grace),
	)...)
	return ok, out, api
}

func (s *releaseCIScenario) exec(args []string, env ...string) (bool, string) {
	s.t.Helper()
	script, err := filepath.Abs(releaseCIGate)
	if err != nil {
		s.t.Fatal(err)
	}
	cmd := exec.Command("bash", append([]string{script}, args...)...)
	cmd.Dir = s.repo.dir
	// Later entries win, so these replace whatever a CI runner already sets.
	cmd.Env = append(s.repo.env(),
		"GITHUB_REPOSITORY=skaphos/fathom", "GH_TOKEN=no-fakes-token", "RELEASE_CI_INTERVAL=0")
	cmd.Env = append(append(cmd.Env, s.env...), env...)
	out, err := cmd.CombinedOutput()
	s.out = string(out)
	return err == nil, s.out
}

// wantRejected also matches the reason, so a case cannot pass because an
// unrelated check happened to fail first.
func (s *releaseCIScenario) wantRejected(reason string, timeout, grace int, polls ...actionsPoll) *fakeActions {
	s.t.Helper()
	ok, out, api := s.check(timeout, grace, polls...)
	if ok {
		s.t.Fatalf("gate passed:\n%s", out)
	}
	if !strings.Contains(out, reason) || !strings.Contains(out, "Refusing to release") {
		s.t.Fatalf("gate failed without %q:\n%s", reason, out)
	}
	return api
}

func TestReleaseCIGatePassesWhenBothRunsAreGreen(t *testing.T) {
	t.Parallel()
	s := newReleaseCIScenario(t)
	ok, out, api := s.check(30, 30, s.green())
	if !ok || !strings.Contains(out, "ok: CI and the full e2e suite passed on "+s.sha) {
		t.Fatalf("gate did not pass:\n%s", out)
	}
	if got := api.listings(); got != 1 {
		t.Errorf("run listings = %d, want 1:\n%s", got, s.out)
	}
}

// TestReleaseCIGateWaitsForRunningRuns is the normal release: the tag lands
// while both runs are still going.
func TestReleaseCIGateWaitsForRunningRuns(t *testing.T) {
	t.Parallel()
	s := newReleaseCIScenario(t)
	ok, out, api := s.check(30, 30,
		actionsPoll{runs: []actionsRun{running(s.ci(), "queued"), running(s.e2e(), "queued")}},
		actionsPoll{runs: []actionsRun{s.ci(), running(s.e2e(), "in_progress")}},
		s.green(),
	)
	if !ok {
		t.Fatalf("gate did not pass once the runs completed:\n%s", out)
	}
	if got := api.listings(); got != 3 {
		t.Errorf("run listings = %d, want 3:\n%s", got, s.out)
	}
}

func TestReleaseCIGateGivesUpAtTheTimeout(t *testing.T) {
	t.Parallel()
	s := newReleaseCIScenario(t)
	for _, status := range []string{"queued", "in_progress", "waiting", "requested", "pending"} {
		s.wantRejected("e2e: wait: "+status, 0, 30,
			actionsPoll{runs: []actionsRun{s.ci(), running(s.e2e(), status)}})
	}
}

// TestReleaseCIGateFailsAtOnce: a run that ended any other way than success
// stops the release without waiting for the other run or the timeout.
func TestReleaseCIGateFailsAtOnce(t *testing.T) {
	t.Parallel()
	s := newReleaseCIScenario(t)
	for _, conclusion := range []string{
		"failure", "cancelled", "timed_out", "skipped", "neutral", "action_required", "startup_failure", "stale",
	} {
		api := s.wantRejected("e2e: fail: concluded "+conclusion, 30, 30,
			actionsPoll{runs: []actionsRun{running(s.ci(), "in_progress"), concluded(s.e2e(), conclusion)}})
		if got := api.listings(); got != 1 {
			t.Errorf("%s: run listings = %d, want 1:\n%s", conclusion, got, s.out)
		}
	}
	s.wantRejected("CI: fail: concluded failure", 30, 30,
		actionsPoll{runs: []actionsRun{concluded(s.ci(), "failure"), running(s.e2e(), "in_progress")}})
}

// TestReleaseCIGateRequiresTheFullMatrix: a green e2e run proves nothing if
// the planner planned fewer shards than the full matrix, or none.
func TestReleaseCIGateRequiresTheFullMatrix(t *testing.T) {
	t.Parallel()
	shards := fullE2EMatrix(t)
	last := "e2e (" + shards[len(shards)-1] + ")"

	t.Run("a shard was not planned", func(t *testing.T) {
		s := newReleaseCIScenario(t)
		s.wantRejected("job '"+last+"' did not run", 30, 30,
			actionsPoll{runs: []actionsRun{s.ci(), withoutJob(s.e2e(), last)}})
	})
	t.Run("nothing was planned", func(t *testing.T) {
		s := newReleaseCIScenario(t)
		e2e := s.e2e()
		e2e.Jobs = append(passed("plan shards", "kind e2e"), actionsJob{"e2e", "completed", "skipped"})
		s.wantRejected("job 'e2e (core)' did not run", 30, 30, actionsPoll{runs: []actionsRun{s.ci(), e2e}})
	})
	t.Run("a shard was skipped", func(t *testing.T) {
		s := newReleaseCIScenario(t)
		e2e := withJob(s.e2e(), "e2e (core)", "completed", "skipped")
		s.wantRejected("job 'e2e (core)' concluded skipped", 30, 30, actionsPoll{runs: []actionsRun{s.ci(), e2e}})
	})
}

// TestReleaseCIGateRequiresEveryJob: a green run whose job list is empty or
// short does not pass. Every job a push to main must run has to be listed.
func TestReleaseCIGateRequiresEveryJob(t *testing.T) {
	t.Parallel()
	s := newReleaseCIScenario(t)

	empty := s.ci()
	empty.Jobs = nil
	s.wantRejected("CI: fail: the run lists no jobs", 30, 30, actionsPoll{runs: []actionsRun{empty, s.e2e()}})

	onPush, pullRequestOnly := ciJobNames(t)
	for _, name := range onPush {
		s.wantRejected("CI: fail: job '"+name+"' did not run", 30, 30,
			actionsPoll{runs: []actionsRun{withoutJob(s.ci(), name), s.e2e()}})
	}
	// A job list holding only a skipped job says nothing either.
	onlySkipped := s.ci()
	onlySkipped.Jobs = []actionsJob{{pullRequestOnly[0], "completed", "skipped"}}
	s.wantRejected("did not run", 30, 30, actionsPoll{runs: []actionsRun{onlySkipped, s.e2e()}})

	for _, name := range []string{"plan shards", "kind e2e"} {
		s.wantRejected("e2e: fail: job '"+name+"' did not run", 30, 30,
			actionsPoll{runs: []actionsRun{s.ci(), withoutJob(s.e2e(), name)}})
	}
}

// TestReleaseCIGateChecksEveryJob: only the pull-request-only CI job may be
// skipped, and a run's own conclusion is not taken on trust.
func TestReleaseCIGateChecksEveryJob(t *testing.T) {
	t.Parallel()
	s := newReleaseCIScenario(t)
	s.wantRejected("job 'Test' concluded skipped", 30, 30,
		actionsPoll{runs: []actionsRun{withJob(s.ci(), "Test", "completed", "skipped"), s.e2e()}})
	// The CI exception does not carry over to e2e.
	extra := s.e2e()
	extra.Jobs = append(extra.Jobs, actionsJob{"DCO", "completed", "skipped"})
	s.wantRejected("job 'DCO' concluded skipped", 30, 30, actionsPoll{runs: []actionsRun{s.ci(), extra}})
	s.wantRejected("job 'Build' concluded failure", 30, 30,
		actionsPoll{runs: []actionsRun{withJob(s.ci(), "Build", "completed", "failure"), s.e2e()}})
	s.wantRejected("jobs not completed: kind e2e", 0, 30,
		actionsPoll{runs: []actionsRun{s.ci(), withJob(s.e2e(), "kind e2e", "in_progress", "")}})

	beyond := s.e2e()
	beyond.jobsBeyondFirstPage = true
	s.wantRejected("more jobs than one page holds", 30, 30, actionsPoll{runs: []actionsRun{s.ci(), beyond}})
}

// TestReleaseCIGateHandlesAMissingRun: a run that never appears fails the
// release after the grace period; one that appears late is waited for.
func TestReleaseCIGateHandlesAMissingRun(t *testing.T) {
	t.Parallel()
	s := newReleaseCIScenario(t)
	onlyCI := actionsPoll{runs: []actionsRun{s.ci()}}

	api := s.wantRejected("e2e: missing: no run for this commit from a push to main", 30, 0, onlyCI)
	if got := api.listings(); got != 1 {
		t.Errorf("run listings = %d, want 1:\n%s", got, s.out)
	}
	s.wantRejected("CI: missing", 30, 0, actionsPoll{runs: []actionsRun{s.e2e()}})
	s.wantRejected("no CI or e2e run for "+s.sha, 30, 0, actionsPoll{})

	ok, out, api := s.check(30, 30, onlyCI, s.green())
	if !ok {
		t.Fatalf("gate did not wait for the run to appear:\n%s", out)
	}
	if got := api.listings(); got != 2 {
		t.Errorf("run listings = %d, want 2:\n%s", got, s.out)
	}
}

// TestReleaseCIGateIgnoresOtherRuns: only the run of this workflow, for this
// commit, from the push to main counts, whatever else the API lists.
func TestReleaseCIGateIgnoresOtherRuns(t *testing.T) {
	t.Parallel()
	s := newReleaseCIScenario(t)
	for name, change := range map[string]func(*actionsRun){
		"pull request":     func(run *actionsRun) { run.Event = "pull_request" },
		"manual run":       func(run *actionsRun) { run.Event = "workflow_dispatch" },
		"another branch":   func(run *actionsRun) { run.Branch = "release" },
		"another commit":   func(run *actionsRun) { run.SHA = strings.Repeat("0", 40) },
		"another workflow": func(run *actionsRun) { run.Workflow = ".github/workflows/charts.yaml" },
	} {
		other := s.e2e()
		change(&other)
		ok, out, _ := s.check(30, 0, actionsPoll{runs: []actionsRun{s.ci(), other}})
		if ok || !strings.Contains(out, "e2e: missing") {
			t.Errorf("%s: gate counted the run:\n%s", name, out)
		}
	}
}

// TestReleaseCIGateUsesTheNewestRun: what counts is the current state of the
// commit, as the GitHub UI shows it.
func TestReleaseCIGateUsesTheNewestRun(t *testing.T) {
	t.Parallel()
	s := newReleaseCIScenario(t)
	older, newer := s.e2e(), s.e2e()
	newer.ID, newer.Number = 3, 3

	s.wantRejected("e2e: fail: concluded failure (https://example.test/runs/3)", 30, 30,
		actionsPoll{runs: []actionsRun{s.ci(), older, concluded(newer, "failure")}})
	if ok, out, _ := s.check(30, 30, actionsPoll{runs: []actionsRun{newer, s.ci(), concluded(older, "failure")}}); !ok {
		t.Fatalf("gate did not use the newest run:\n%s", out)
	}
}

// TestReleaseCIGateNeverPassesOnAnAPIError: an answer that cannot be read is
// retried and, if it stays that way, fails the release.
func TestReleaseCIGateNeverPassesOnAnAPIError(t *testing.T) {
	t.Parallel()
	s := newReleaseCIScenario(t)

	ok, out, api := s.check(30, 30, actionsPoll{status: http.StatusBadGateway}, s.green())
	if !ok {
		t.Fatalf("gate did not retry after an API error:\n%s", out)
	}
	if got := api.listings(); got != 2 {
		t.Errorf("run listings = %d, want 2:\n%s", got, s.out)
	}

	brokenJobs := func(status int, body string) actionsPoll {
		e2e := s.e2e()
		e2e.jobsStatus, e2e.jobsBody = status, body
		return actionsPoll{runs: []actionsRun{s.ci(), e2e}}
	}
	// Each reason names what went wrong, so the job log is enough to act on.
	for reason, poll := range map[string]actionsPoll{
		"HTTP 500": {status: http.StatusInternalServerError},
		"HTTP 429": {status: http.StatusTooManyRequests},
		"HTTP 403, rate limited": {
			status: http.StatusForbidden, headers: map[string]string{"X-RateLimit-Remaining": "0"},
		},
		"the run list could not be read: JSONDecodeError":                  {body: "not json"},
		"CI: unknown: the run list could not be read: KeyError: 'workflow": {body: `{}`},
		"e2e: unknown: the run list could not be read: KeyError: 'head_sha'": {
			body: `{"total_count": 1, "workflow_runs": [{}]}`,
		},
		"/jobs?filter=latest&per_page=100: HTTP 500":                       brokenJobs(http.StatusInternalServerError, ""),
		"the job list of run 2 could not be read: KeyError: 'name'":        brokenJobs(0, `{"total_count": 1, "jobs": [{}]}`),
		"e2e: unknown: the job list of run 2 could not be read: TypeError": brokenJobs(0, `[]`),
	} {
		s.wantRejected(reason, 0, 30, poll)
	}

	// A rate limit passes, so it is waited out like a server error. GitHub
	// answers 429 or 403 for one; a 403 is told from a missing permission by
	// the header or message that comes with it.
	forbidden := func(headers map[string]string, message string) actionsPoll {
		body, err := json.Marshal(map[string]string{"message": message})
		if err != nil {
			t.Fatal(err)
		}
		return actionsPoll{status: http.StatusForbidden, headers: headers, body: string(body)}
	}
	for name, limited := range map[string]actionsPoll{
		"429":                           {status: http.StatusTooManyRequests},
		"403, primary limit":            forbidden(map[string]string{"X-RateLimit-Remaining": "0"}, "API rate limit exceeded for installation."),
		"403, primary limit by header":  forbidden(map[string]string{"x-ratelimit-remaining": "0"}, "Forbidden"),
		"403, secondary limit":          forbidden(map[string]string{"Retry-After": "60"}, "Forbidden"),
		"403, secondary limit by words": forbidden(nil, "You have exceeded a secondary rate limit. Please wait a few minutes."),
	} {
		ok, out, api := s.check(30, 30, limited, s.green())
		if !ok || api.listings() != 2 {
			t.Errorf("%s: gate did not retry (%d listings):\n%s", name, api.listings(), out)
		}
	}

	s.wantRejected("more runs for this commit than one page holds", 30, 30,
		actionsPoll{body: `{"total_count": 101, "workflow_runs": []}`})
}

// TestReleaseCIGateFailsAtOnceOnAPermanentAPIError: a bad token or a wrong
// repository does not get better by waiting, so the release job log says so
// at once and not after the timeout.
func TestReleaseCIGateFailsAtOnceOnAPermanentAPIError(t *testing.T) {
	t.Parallel()
	s := newReleaseCIScenario(t)
	for _, status := range []int{http.StatusUnauthorized, http.StatusNotFound} {
		reason := fmt.Sprintf("HTTP %d, which waiting will not change", status)
		api := s.wantRejected(reason, 30, 30, actionsPoll{status: status}, s.green())
		if got := api.listings(); got != 1 {
			t.Errorf("HTTP %d on the run list: run listings = %d, want 1:\n%s", status, got, s.out)
		}

		e2e := s.e2e()
		e2e.jobsStatus = status
		api = s.wantRejected("e2e: fail: GET actions/runs/2/jobs", 30, 30,
			actionsPoll{runs: []actionsRun{s.ci(), e2e}}, s.green())
		if got := api.listings(); got != 1 {
			t.Errorf("HTTP %d on a job list: run listings = %d, want 1:\n%s", status, got, s.out)
		}
	}

	// A 403 that is not a rate limit is a permission the token lacks. The
	// log carries GitHub's own message; an answer without one still fails.
	// Quota left over is not a rate limit either.
	for reason, denied := range map[string]actionsPoll{
		"HTTP 403 'Resource not accessible by integration', which waiting will not change": {
			status:  http.StatusForbidden,
			headers: map[string]string{"X-RateLimit-Remaining": "4999"},
			body:    `{"message": "Resource not accessible by integration", "status": "403"}`,
		},
		"HTTP 403 'no message in the answer', which waiting will not change": {status: http.StatusForbidden},
	} {
		api := s.wantRejected(reason, 30, 30, denied, s.green())
		if got := api.listings(); got != 1 {
			t.Errorf("%s: run listings = %d, want 1:\n%s", reason, got, s.out)
		}
	}
}

// TestReleaseCIGateImportsOnlyTheStandardLibrary: the script judges the API
// answers with embedded Python, run from the checkout. A module of that
// checkout, or one named by PYTHONPATH, must not stand in for the standard
// library's.
func TestReleaseCIGateImportsOnlyTheStandardLibrary(t *testing.T) {
	t.Parallel()
	// A json module that answers "pass" for whatever it is asked.
	const planted = "import sys\nprint(\"pass\\tplanted\")\nsys.exit(0)\n"
	plant := func(t *testing.T, dir string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "json.py"), []byte(planted), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, prepare := range map[string]func(*testing.T, *releaseCIScenario){
		"module in the working directory": func(t *testing.T, s *releaseCIScenario) { plant(t, s.repo.dir) },
		"module on PYTHONPATH": func(t *testing.T, s *releaseCIScenario) {
			dir := t.TempDir()
			plant(t, dir)
			s.env = []string{"PYTHONPATH=" + dir}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newReleaseCIScenario(t)
			prepare(t, s)
			s.wantRejected("CI: fail: concluded failure", 30, 30,
				actionsPoll{runs: []actionsRun{concluded(s.ci(), "failure"), concluded(s.e2e(), "failure")}})
			if ok, out, _ := s.check(30, 30, s.green()); !ok || strings.Contains(out, "planted") {
				t.Errorf("gate did not judge the green runs itself:\n%s", out)
			}
		})
	}
}

// pythonMention finds the interpreter by any of its names: python, python3,
// python3.14, with or without a path in front.
var pythonMention = regexp.MustCompile(`python[0-9.]*`)

// pythonNotInvoked lists the lines that name the interpreter without running
// it.
var pythonNotInvoked = []string{
	`for tool in git curl python3; do`, // check-release-ci.sh: is it on PATH?
}

// unisolatedPython returns the lines of a shell script that run Python
// outside isolated mode. It does not try to tell how Python is run: a -c
// string, a heredoc, a file, a module, through env, or from a variable that
// holds the interpreter. Every mention of the interpreter has to be followed
// directly by -I, or the line is reported.
func unisolatedPython(script string) []string {
	var found []string
	for number, line := range strings.Split(script, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") || slices.Contains(pythonNotInvoked, trimmed) {
			continue
		}
		for _, at := range pythonMention.FindAllStringIndex(line, -1) {
			if at[0] > 0 && isWordByte(line[at[0]-1]) {
				continue // part of a longer word, such as "ipython"
			}
			rest := line[at[1]:]
			if rest != "" && isWordByte(rest[0]) {
				continue // part of a longer word, such as "python_version"
			}
			fields := strings.Fields(rest)
			if rest == "" || !strings.ContainsAny(rest[:1], " \t") || len(fields) == 0 || fields[0] != "-I" {
				found = append(found, fmt.Sprintf("line %d: %s", number+1, trimmed))
				break
			}
		}
	}
	return found
}

func isWordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// TestScriptsRunEmbeddedPythonIsolated: every script here that runs Python
// does so in isolated mode, as they all run inside a checkout.
func TestScriptsRunEmbeddedPythonIsolated(t *testing.T) {
	t.Parallel()
	scripts, err := filepath.Glob("*.sh")
	if err != nil || len(scripts) == 0 {
		t.Fatalf("no scripts found: %v", err)
	}
	mentions := 0
	for _, script := range scripts {
		raw, err := os.ReadFile(script)
		if err != nil {
			t.Fatal(err)
		}
		mentions += len(pythonMention.FindAllString(string(raw), -1))
		for _, line := range unisolatedPython(string(raw)) {
			t.Errorf("%s %s\n  runs Python outside isolated mode: put -I directly after the interpreter, "+
				"so that only the standard library is imported", script, line)
		}
	}
	if mentions == 0 {
		t.Error("found no Python in any script: this test no longer matches how the scripts run it")
	}
	// A helper file would be run by path, from inside the checkout.
	if helpers, _ := filepath.Glob("*.py"); len(helpers) > 0 {
		t.Errorf("scripts/ holds Python files %v: keep Python embedded in the scripts, where this test reads it", helpers)
	}
}

// TestUnisolatedPythonFindsEveryForm feeds the check above each way a script
// can run Python.
func TestUnisolatedPythonFindsEveryForm(t *testing.T) {
	t.Parallel()
	for _, line := range []string{
		`python3 -c "${judge}" run`,
		`python3 - "$workdir" <<'PYEOF'`,
		`python3 <<'PYEOF'`,
		`python3 helper.py`,
		`python3 scripts/helper.py "$1"`,
		`python -m pip install reuse`,
		`python3 -m json.tool < answer.json`,
		`python3.14 -c 'import json'`,
		`/usr/bin/python3 -c 'import json'`,
		`env python3 -c 'import json'`,
		`exec python3`,
		`PYTHON=python3`,
		`PYTHON="${PYTHON:-python3}"`,
		`"$(command -v python3)" -c 'import json'`,
		`line=$(python3 -c "${judge}" run 2>/dev/null)`,
		`echo '{}' | python3 -c 'import json'`,
		`python3 -E -I -c 'import json'`,
		`python3 -Ic 'import json'`,
		`python3 -i -c 'import json'`,
		`python3 --version`,
		`  python3 -c 'import json' # python3 -I`,
	} {
		if got := unisolatedPython(line); len(got) != 1 {
			t.Errorf("%q: found %q, want the line reported", line, got)
		}
	}
	for _, line := range []string{
		`python3 -I -c "${judge}" run`,
		`python3 -I - "$workdir" <<'PYEOF'`,
		`python3 -I <<'PYEOF'`,
		`python3 -I helper.py`,
		`python -I -m pip install reuse`,
		`python3.14 -I -c 'import json'`,
		`env python3 -I -c 'import json'`,
		`line=$(python3 -I -c "${judge}" run 2>/dev/null)`,
		`python3 -I \`,
		`# python3 -c 'import json'`,
		`  # Requires python3 (jq is not a repository dependency).`,
		`for tool in git curl python3; do`,
		`ipython3 -c 'import json'`,
		`python_version="3.14"`,
		`echo no interpreter here`,
	} {
		if got := unisolatedPython(line); len(got) != 0 {
			t.Errorf("%q: found %q, want nothing", line, got)
		}
	}
}

func TestReleaseCIGateRejectsBadInvocations(t *testing.T) {
	t.Parallel()
	s := newReleaseCIScenario(t)
	api := newFakeActions(t, s.sha, s.green())
	for reason, tc := range map[string]struct{ args, env []string }{
		"GITHUB_REPOSITORY must be": {[]string{"HEAD"}, []string{"GITHUB_REPOSITORY="}},
		"must be <owner>/<name>":    {[]string{"HEAD"}, []string{"GITHUB_REPOSITORY=skaphos/fathom/../x"}},
		"timeouts must be whole":    {[]string{"HEAD"}, []string{"RELEASE_CI_TIMEOUT=soon"}},
		"whole seconds, got '-1'":   {[]string{"HEAD"}, []string{"RELEASE_CI_MISSING_GRACE=-1"}},
		"too many arguments":        {[]string{"HEAD", "HEAD"}, nil},
		"is not a commit":           {[]string{"no-such-ref"}, nil},
	} {
		ok, out := s.exec(tc.args, append(api.env(), tc.env...)...)
		if ok || !strings.Contains(out, reason) {
			t.Errorf("gate accepted %v %v, or failed without %q:\n%s", tc.args, tc.env, reason, out)
		}
	}
	if got := api.listings(); got != 0 {
		t.Errorf("run listings = %d, want 0: a bad invocation must not reach the API:\n%s", got, s.out)
	}
}

// workflowFile parses a workflow into a generic map. It reads strictly, so a
// repeated key fails the test and is not silently resolved one way.
func workflowFile(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", path))
	if err != nil {
		t.Fatal(err)
	}
	var workflow map[string]any
	if err := yaml.UnmarshalStrict(raw, &workflow); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return workflow
}

func workflowJobs(t *testing.T, path string) map[string]map[string]any {
	t.Helper()
	jobs := map[string]map[string]any{}
	raw, _ := workflowFile(t, path)["jobs"].(map[string]any)
	for id, job := range raw {
		jobs[id], _ = job.(map[string]any)
	}
	if len(jobs) == 0 {
		t.Fatalf("%s has no jobs", path)
	}
	return jobs
}

// TestReleaseCIGateMatchesTheWorkflows pins what the gate assumes about
// ci.yml and e2e.yml: the file names, the shard job names, and which CI jobs a
// push to main skips.
func TestReleaseCIGateMatchesTheWorkflows(t *testing.T) {
	t.Parallel()
	script, err := os.ReadFile(releaseCIGate)
	if err != nil {
		t.Fatal(err)
	}
	setting := func(name string) string {
		t.Helper()
		m := regexp.MustCompile(`(?m)^` + name + `="([^"]*)"$`).FindSubmatch(script)
		if m == nil {
			t.Fatalf("%s: %s=\"...\" assignment not found", releaseCIGate, name)
		}
		return string(m[1])
	}
	if got := setting("ci_workflow"); got != ciWorkflow {
		t.Errorf("ci_workflow = %q, want %q", got, ciWorkflow)
	}
	if got := setting("e2e_workflow"); got != e2eWorkflow {
		t.Errorf("e2e_workflow = %q, want %q", got, e2eWorkflow)
	}

	// A CI job is either pull-request only or runs on a push to main. Any
	// other condition needs a decision here: may a release go out when the
	// job did not run on the release commit?
	for id, job := range workflowJobs(t, ciWorkflow) {
		condition, conditional := job["if"].(string)
		if conditional && condition != "github.event_name == 'pull_request'" && !strings.Contains(condition, "always()") {
			t.Errorf("ci.yml job %s has the condition %q: decide whether the release may skip it", id, condition)
		}
	}
	// The gate looks jobs up by a fixed name. A matrix, a called workflow or
	// an expression in the name makes GitHub report other names, and the
	// next release would then fail with "did not run".
	fixedName := func(path, id string, job map[string]any) {
		t.Helper()
		name, _ := job["name"].(string)
		switch {
		case name == "":
			t.Errorf("%s job %s has no name: the release gate requires its jobs by name", path, id)
		case strings.Contains(name, "${{"):
			t.Errorf("%s job %s is named %q: the release gate needs a fixed name", path, id, name)
		}
		for _, key := range []string{"strategy", "uses"} {
			if _, set := job[key]; set {
				t.Errorf("%s job %s sets %s, so its jobs are reported under other names: update %s",
					path, id, key, releaseCIGate)
			}
		}
	}
	for id, job := range workflowJobs(t, ciWorkflow) {
		fixedName(ciWorkflow, id, job)
	}
	list := func(name string) []string {
		names := strings.Split(setting(name), ",")
		slices.Sort(names)
		return names
	}
	onPush, pullRequestOnly := ciJobNames(t)
	if got := list("ci_required_jobs"); !slices.Equal(got, onPush) {
		t.Errorf("ci_required_jobs = %q, the jobs ci.yml runs on a push are %q", got, onPush)
	}
	if got := list("ci_skipped_on_push"); !slices.Equal(got, pullRequestOnly) {
		t.Errorf("ci_skipped_on_push = %q, ci.yml's pull-request-only jobs are %q", got, pullRequestOnly)
	}

	// The shard job is named per shard; every other e2e job is required by
	// name.
	const shardJobName = "e2e (${{ matrix.shard }})"
	var e2eJobs []string
	for id, job := range workflowJobs(t, e2eWorkflow) {
		if id == "shard" {
			continue
		}
		fixedName(e2eWorkflow, id, job)
		name, _ := job["name"].(string)
		e2eJobs = append(e2eJobs, name)
	}
	slices.Sort(e2eJobs)
	if got := list("e2e_required_jobs"); !slices.Equal(got, e2eJobs) {
		t.Errorf("e2e_required_jobs = %q, e2e.yml's jobs besides the shards are %q", got, e2eJobs)
	}
	if got := workflowJobs(t, e2eWorkflow)["shard"]["name"]; got != shardJobName {
		t.Errorf("e2e.yml shard job name = %q, the gate looks for %q", got, shardJobName)
	}
	if !strings.Contains(string(script), `f"e2e ({shard})"`) {
		t.Errorf("%s no longer names shard jobs \"e2e (<shard>)\"", releaseCIGate)
	}

	// A job or step that may fail without failing its job would show the
	// gate a success that is not one.
	for _, path := range []string{ciWorkflow, e2eWorkflow} {
		if where := findKey(workflowFile(t, path), "continue-on-error", "workflow"); where != "" {
			t.Errorf("%s sets continue-on-error at %s: the release gate would read that failure as a pass", path, where)
		}
	}
}

// findKey returns where in a parsed YAML document the key first occurs, or "".
func findKey(node any, key, path string) string {
	switch node := node.(type) {
	case map[string]any:
		if _, found := node[key]; found {
			return path
		}
		for name, child := range node {
			if where := findKey(child, key, path+"."+name); where != "" {
				return where
			}
		}
	case []any:
		for i, child := range node {
			if where := findKey(child, key, fmt.Sprintf("%s[%d]", path, i)); where != "" {
				return where
			}
		}
	}
	return ""
}

// releaseSubjectPrefixes reads check-release-commit.sh: the release commit
// subjects it accepts, each up to the version, in its order.
func releaseSubjectPrefixes(t *testing.T) []string {
	t.Helper()
	script, err := os.ReadFile(releaseCommitGate)
	if err != nil {
		t.Fatal(err)
	}
	// The one case arm that lists the subjects: "<prefix>${version}" | ...) ;;
	arm := regexp.MustCompile(`(?m)^\s*"[^"]*\$\{version\}"(\s*\|\s*"[^"]*\$\{version\}")*\)\s*;;\s*$`).FindAll(script, -1)
	if len(arm) != 1 {
		t.Fatalf("%s: found %d case arms listing release subjects, want 1", releaseCommitGate, len(arm))
	}
	var prefixes []string
	for _, subject := range regexp.MustCompile(`"([^"]*)\$\{version\}"`).FindAllSubmatch(arm[0], -1) {
		prefixes = append(prefixes, string(subject[1]))
	}
	return prefixes
}

// TestE2ERunOfAReleaseCommitIsNotCancelled: e2e.yml cancels a run on main
// when the next push arrives. A release waits for its commit's run, so that
// run gets a concurrency group of its own. The group has to recognise every
// subject check-release-commit.sh accepts as a release commit, and no other:
// the expected expression is built from that script, so a subject added to
// either side fails here until the other follows.
func TestE2ERunOfAReleaseCommitIsNotCancelled(t *testing.T) {
	t.Parallel()
	prefixes := releaseSubjectPrefixes(t)
	if len(prefixes) < 2 || !slices.Contains(prefixes, "chore(main): release ") {
		t.Fatalf("release subject prefixes read from %s = %q", releaseCommitGate, prefixes)
	}
	var recognised []string
	for _, prefix := range prefixes {
		recognised = append(recognised, "startsWith(github.event.head_commit.message, '"+prefix+"')")
	}
	group := "e2e-${{ github.event_name == 'push' && (" + strings.Join(recognised, " || ") +
		") && github.sha || github.ref }}"
	concurrency, _ := workflowFile(t, e2eWorkflow)["concurrency"].(map[string]any)
	if got := concurrency["group"]; got != group {
		t.Errorf("e2e.yml concurrency group =\n  %q\nwant, from the subjects %s accepts,\n  %q", got, releaseCommitGate, group)
	}
}

// TestFakeActionsIgnoresRequestsThatAreNotItsOwn: a request without the
// fake's token gets a 401 and changes nothing the tests count, whatever it
// asks for. The gate's own requests are counted as before.
func TestFakeActionsIgnoresRequestsThatAreNotItsOwn(t *testing.T) {
	t.Parallel()
	s := newReleaseCIScenario(t)
	api := newFakeActions(t, s.sha, s.green())
	listing := api.srv.URL + "/repos/skaphos/fathom/actions/runs?head_sha=" + s.sha + "&event=push&branch=main&per_page=100"
	for name, stray := range map[string]func() (*http.Request, error){
		"another fake's token": func() (*http.Request, error) {
			request, err := http.NewRequest(http.MethodGet, listing, nil)
			request.Header.Set("Authorization", "Bearer test-0000000000000000")
			return request, err
		},
		"no token": func() (*http.Request, error) { return http.NewRequest(http.MethodGet, listing, nil) },
		"another commit": func() (*http.Request, error) {
			return http.NewRequest(http.MethodGet, api.srv.URL+"/repos/skaphos/fathom/actions/runs?head_sha=0", nil)
		},
		"a write":         func() (*http.Request, error) { return http.NewRequest(http.MethodPost, listing, nil) },
		"an unknown path": func() (*http.Request, error) { return http.NewRequest(http.MethodGet, api.srv.URL+"/", nil) },
	} {
		request, err := stray()
		if err != nil {
			t.Fatal(err)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_ = response.Body.Close()
		if response.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, response.StatusCode)
		}
	}
	if got := api.listings(); got != 0 {
		t.Errorf("run listings = %d after requests that were not the test's own, want 0", got)
	}

	ok, out := s.exec([]string{"HEAD"}, append(api.env(), "RELEASE_CI_TIMEOUT=30")...)
	if !ok || api.listings() != 1 {
		t.Errorf("the gate's own run: passed=%v with %d listings, want a pass with 1:\n%s", ok, api.listings(), out)
	}
	// A gate without the fake's token is turned away like any other stray,
	// so a gate that stopped sending its token could not pass these tests.
	ok, out = s.exec([]string{"HEAD"}, "GITHUB_API_URL="+api.srv.URL, "RELEASE_CI_TIMEOUT=30")
	if ok || !strings.Contains(out, "HTTP 401") || api.listings() != 1 {
		t.Errorf("a gate with another token: passed=%v with %d listings, want a 401 and still 1:\n%s", ok, api.listings(), out)
	}
}
