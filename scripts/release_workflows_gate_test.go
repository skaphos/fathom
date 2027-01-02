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
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// releaseWorkflow is the one workflow that may run for a tag and hold the
// scopes that publish and sign. Its own shape is held by
// releaseWorkflowProblems.
const releaseWorkflow = ".github/workflows/release.yml"

// publishingScopes are the token scopes a release is published and signed
// with: pushing packages, minting the signing identity, recording
// attestations. No other workflow may hold one.
var publishingScopes = []string{"packages", "id-token", "attestations"}

// workflowAllowance is what one workflow other than release.yml may do beyond
// the rule, each with the reason. An empty reason means it may not.
type workflowAllowance struct {
	// contentsWrite: hold contents: write, the scope that can create a
	// GitHub Release.
	contentsWrite string
	// secrets: use a repository secret.
	secrets string
	// unisolatedPython: run Python outside isolated mode, by job id. Such a
	// job may hold no write scope.
	unisolatedPython map[string]string
}

// workflowAllowances lists every such exception. None of them is an event:
// no workflow but release.yml needs to run for anything except a pull request
// or a push to a branch, so every other trigger is rejected outright,
// workflow_dispatch included.
var workflowAllowances = map[string]workflowAllowance{
	".github/workflows/release-please.yml": {
		contentsWrite: "maintains the release PR and its labels",
		secrets:       "mints the release bot's token, which opens the release PR and pushes the release tag",
	},
	".github/workflows/ci.yml": {
		unisolatedPython: map[string]string{
			"reuse": "installs the REUSE tool with pip, in a job that can only read and runs the pull request's own code",
		},
	},
}

// workflowTriggers returns a workflow's events with their filters. The "on"
// key may be one event, a list of events or a map; YAML 1.1 reads the bare
// key as the boolean true.
func workflowTriggers(workflow map[string]any) (triggers map[string]map[string]any, problems []string) {
	on, bare := workflow["true"]
	if quoted, found := workflow["on"]; found {
		if bare {
			problems = append(problems, "sets on twice")
		}
		on = quoted
	}
	triggers = map[string]map[string]any{}
	switch on := on.(type) {
	case string:
		triggers[on] = nil
	case []any:
		for _, event := range on {
			triggers[fmt.Sprint(event)] = nil
		}
	case map[string]any:
		for event, filters := range on {
			triggers[event], _ = filters.(map[string]any)
		}
	}
	if len(triggers) == 0 {
		problems = append(problems, "has no readable triggers")
	}
	return triggers, problems
}

// triggerProblems reports every trigger but the two a workflow outside the
// release needs: a pull request, and a push to a branch. It names what is
// allowed and rejects the rest, because the events that can run a workflow
// for a tag, or after a release, are many and GitHub adds more.
func triggerProblems(triggers map[string]map[string]any) []string {
	var problems []string
	for event, filters := range triggers {
		switch event {
		case "pull_request":
		case "push":
			// A push trigger without a branch filter also runs for tags.
			_, branches := filters["branches"]
			_, branchesIgnore := filters["branches-ignore"]
			if !branches && !branchesIgnore {
				problems = append(problems, "is triggered by every push, tags included")
			}
			for _, key := range []string{"tags", "tags-ignore"} {
				if _, set := filters[key]; set {
					problems = append(problems, "is triggered by pushes of tags")
				}
			}
		default:
			problems = append(problems, "is triggered by "+event)
		}
	}
	slices.Sort(problems)
	return problems
}

// scopeProblems reports where a permissions value grants a scope the workflow
// may not hold. A job with no value of its own and none to inherit counts:
// its token gets the repository's default scopes, which this test cannot see.
func scopeProblems(where string, permissions any, inherited bool, allowed workflowAllowance) []string {
	switch permissions := permissions.(type) {
	case nil:
		if inherited {
			return nil
		}
		return []string{where + " sets no permissions"}
	case string:
		if permissions != "read-all" {
			return []string{where + " sets permissions: " + permissions}
		}
	case map[string]any:
		var problems []string
		for _, scope := range publishingScopes {
			if permissions[scope] == "write" {
				problems = append(problems, where+" holds "+scope+": write")
			}
		}
		if permissions["contents"] == "write" && allowed.contentsWrite == "" {
			problems = append(problems, where+" holds contents: write")
		}
		return problems
	default:
		return []string{where + " has unreadable permissions"}
	}
	return nil
}

// canWrite tells whether a job's token may hold any write scope, given its
// own permissions and the workflow's. Unknown counts as yes.
func canWrite(job, workflow any) bool {
	permissions := job
	if permissions == nil {
		permissions = workflow
	}
	switch permissions := permissions.(type) {
	case string:
		return permissions != "read-all"
	case map[string]any:
		for _, level := range permissions {
			if level != "read" && level != "none" {
				return true
			}
		}
		return false
	}
	return true
}

// secretMention finds a use of the secrets context in any spelling:
// secrets.NAME, secrets['NAME'], toJSON(secrets), secrets: inherit. A hyphen
// on either side makes it part of a name, such as external-secrets.
var secretMention = regexp.MustCompile(`(^|[^A-Za-z0-9_-])secrets([^A-Za-z0-9_-]|$)`)

func usesSecrets(raw string) bool {
	for _, line := range strings.Split(raw, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") && secretMention.MatchString(line) {
			return true
		}
	}
	return false
}

// pythonProblems reports the jobs of a workflow that run Python outside
// isolated mode in a step's script: all of them, but for the jobs allowed to,
// and those only while they hold no write scope.
func pythonProblems(workflow map[string]any, allowed workflowAllowance) []string {
	var problems []string
	jobs, _ := workflow["jobs"].(map[string]any)
	for id, raw := range jobs {
		job, _ := raw.(map[string]any)
		steps, _ := job["steps"].([]any)
		unisolated := false
		for _, raw := range steps {
			step, _ := raw.(map[string]any)
			script, _ := step["run"].(string)
			unisolated = unisolated || len(unisolatedPython(script)) > 0
		}
		switch {
		case !unisolated:
		case allowed.unisolatedPython[id] == "":
			problems = append(problems, "job "+id+" runs Python outside isolated mode")
		case canWrite(job["permissions"], workflow["permissions"]):
			problems = append(problems, "job "+id+" runs Python outside isolated mode with a write scope")
		}
	}
	slices.Sort(problems)
	return problems
}

// otherWorkflowProblems reports what would let a workflow other than
// release.yml run for a tag, publish, or reach a credential that can.
func otherWorkflowProblems(t *testing.T, path, raw string) []string {
	t.Helper()
	var workflow map[string]any
	if err := yaml.UnmarshalStrict([]byte(raw), &workflow); err != nil {
		t.Logf("%s: %v", path, err)
		return []string{"is not strict YAML"}
	}
	allowed := workflowAllowances[path]
	triggers, problems := workflowTriggers(workflow)
	problems = append(problems, triggerProblems(triggers)...)
	problems = append(problems, scopeProblems("the workflow", workflow["permissions"], true, allowed)...)
	_, topLevel := workflow["permissions"]
	jobs, _ := workflow["jobs"].(map[string]any)
	var perJob []string
	for id, raw := range jobs {
		job, _ := raw.(map[string]any)
		perJob = append(perJob, scopeProblems("job "+id, job["permissions"], topLevel, allowed)...)
	}
	slices.Sort(perJob)
	problems = append(problems, perJob...)
	if usesSecrets(raw) && allowed.secrets == "" {
		problems = append(problems, "uses a secret")
	}
	return append(problems, pythonProblems(workflow, allowed)...)
}

func workflowPaths(t *testing.T) []string {
	t.Helper()
	var paths []string
	for _, pattern := range []string{"*.yml", "*.yaml"} {
		matches, err := filepath.Glob(filepath.Join("..", ".github", "workflows", pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range matches {
			paths = append(paths, strings.TrimPrefix(filepath.ToSlash(match), "../"))
		}
	}
	return paths
}

func readWorkflow(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", path))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestOnlyTheReleaseWorkflowPublishes: the release gates live in release.yml.
// They mean little if another workflow can run for a release tag, holds the
// scopes a release is published and signed with, or reaches a credential that
// can do either. A workflow that needs more than the rule allows has to be
// added to workflowAllowances, with the reason.
func TestOnlyTheReleaseWorkflowPublishes(t *testing.T) {
	t.Parallel()
	paths := workflowPaths(t)
	if !slices.Contains(paths, releaseWorkflow) || len(paths) < 2 {
		t.Fatalf("workflows found: %q, want %s among several", paths, releaseWorkflow)
	}
	for _, path := range paths {
		raw := readWorkflow(t, path)
		if path == releaseWorkflow {
			// Its triggers, scopes and steps are held by
			// releaseWorkflowProblems. Its scripts are still read here: it
			// may never run Python outside isolated mode.
			for _, problem := range pythonProblems(workflowFile(t, path), workflowAllowance{}) {
				t.Errorf("%s %s", path, problem)
			}
			continue
		}
		for _, problem := range otherWorkflowProblems(t, path, raw) {
			t.Errorf("%s %s: see workflowAllowances", path, problem)
		}
	}
}

// TestWorkflowAllowancesAreUsed: an exception that no longer applies is
// removed, so that it cannot cover something new.
func TestWorkflowAllowancesAreUsed(t *testing.T) {
	t.Parallel()
	for path, allowed := range workflowAllowances {
		raw := readWorkflow(t, path)
		workflow := workflowFile(t, path)
		// What the workflow would be reported for without its allowance.
		problems := strings.Join(otherWorkflowProblems(t, "no-allowance.yml", raw), "\n")
		if allowed.contentsWrite != "" && !strings.Contains(problems, "holds contents: write") {
			t.Errorf("%s no longer holds contents: write: drop that allowance", path)
		}
		if allowed.secrets != "" && !strings.Contains(problems, "uses a secret") {
			t.Errorf("%s no longer uses a secret: drop that allowance", path)
		}
		jobs, _ := workflow["jobs"].(map[string]any)
		for id := range allowed.unisolatedPython {
			if _, found := jobs[id]; !found || !strings.Contains(problems, "job "+id+" runs Python outside isolated mode") {
				t.Errorf("%s job %s no longer runs Python outside isolated mode: drop that allowance", path, id)
			}
		}
	}
}

// TestOtherWorkflowCheckDetectsProblems feeds the check above the workflows
// it must reject, and the shapes it must accept.
func TestOtherWorkflowCheckDetectsProblems(t *testing.T) {
	t.Parallel()
	const (
		jobs      = "\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps: []\n"
		readOnly  = "on: pull_request\npermissions:\n  contents: read\n"
		plain     = "test.yml"
		allowedTo = ".github/workflows/release-please.yml"
		pip       = "\njobs:\n  reuse:\n    runs-on: ubuntu-latest\n    steps:\n      - run: python -m pip install reuse\n"
	)
	for _, tc := range []struct{ name, path, workflow, want string }{
		{"branch pushes and pull requests", plain, "on:\n  push:\n    branches: [main]\n  pull_request:\npermissions:\n  contents: read\n" + jobs, ""},
		{"pushes but for one branch", plain, "on:\n  push:\n    branches-ignore: [gh-pages]\npermissions: {}\n" + jobs, ""},
		{"read-all", plain, "on: pull_request\npermissions: read-all\n" + jobs, ""},
		{"permissions per job", plain, "on: [pull_request]\njobs:\n  build:\n    permissions: {issues: write}\n    steps: []\n", ""},

		{"tag pushes", plain, "on:\n  push:\n    tags: ['v*']\npermissions: {}\n" + jobs, "is triggered by pushes of tags"},
		{"tags beside branches", plain, "on:\n  push:\n    branches: [main]\n    tags: ['v*']\npermissions: {}\n" + jobs, "is triggered by pushes of tags"},
		{"all tags but some", plain, "on:\n  push:\n    branches: [main]\n    tags-ignore: ['x*']\npermissions: {}\n" + jobs, "is triggered by pushes of tags"},
		{"every push", plain, "on: push\npermissions: {}\n" + jobs, "is triggered by every push, tags included"},
		{"every push in a list", plain, "on: [push, pull_request]\npermissions: {}\n" + jobs, "is triggered by every push, tags included"},
		{"every push, empty filters", plain, "on:\n  push:\npermissions: {}\n" + jobs, "is triggered by every push, tags included"},
		{"pushes filtered by path only", plain, "on:\n  push:\n    paths: ['docs/**']\npermissions: {}\n" + jobs, "is triggered by every push, tags included"},
		{"created refs", plain, "on: create\npermissions: {}\n" + jobs, "is triggered by create"},
		{"releases", plain, "on:\n  release:\n    types: [published]\npermissions: {}\n" + jobs, "is triggered by release"},
		{"other workflows", plain, "on:\n  workflow_run:\n    workflows: [Release]\npermissions: {}\n" + jobs, "is triggered by workflow_run"},
		{"manual runs", plain, "on: workflow_dispatch\npermissions: {}\n" + jobs, "is triggered by workflow_dispatch"},
		{"manual runs beside others", plain, "on:\n  pull_request:\n  workflow_dispatch:\n    inputs: {}\npermissions: {}\n" + jobs, "is triggered by workflow_dispatch"},
		{"manual runs, even where more is allowed", allowedTo, "on: [workflow_dispatch]\npermissions: {}\n" + jobs, "is triggered by workflow_dispatch"},
		{"calls from other workflows", plain, "on: workflow_call\npermissions: {}\n" + jobs, "is triggered by workflow_call"},
		{"schedules", plain, "on:\n  schedule:\n    - cron: '0 0 * * *'\npermissions: {}\n" + jobs, "is triggered by schedule"},
		{"published packages", plain, "on: registry_package\npermissions: {}\n" + jobs, "is triggered by registry_package"},
		{"quoted on", plain, "\"on\":\n  push:\n    tags: ['v*']\npermissions: {}\n" + jobs, "is triggered by pushes of tags"},
		{"both spellings of on", plain, "on: pull_request\n\"on\": workflow_dispatch\npermissions: {}\n" + jobs, "sets on twice"},
		{"no triggers", plain, "permissions: {}\n" + jobs, "has no readable triggers"},
		{"a repeated key", plain, "on: pull_request\npermissions: {}\npermissions: write-all\n" + jobs, "is not strict YAML"},

		{"packages", plain, "on: pull_request\npermissions:\n  packages: write\n" + jobs, "the workflow holds packages: write"},
		{"packages, even where more is allowed", allowedTo, "on: pull_request\npermissions:\n  packages: write\n" + jobs, "the workflow holds packages: write"},
		{"id-token in a job", plain, "on: pull_request\npermissions: {}\njobs:\n  build:\n    permissions: {id-token: write}\n    steps: []\n", "job build holds id-token: write"},
		{"attestations in a job", plain, "on: pull_request\npermissions: {}\njobs:\n  build:\n    permissions: {attestations: write}\n    steps: []\n", "job build holds attestations: write"},
		{"write-all", plain, "on: pull_request\npermissions: write-all\n" + jobs, "the workflow sets permissions: write-all"},
		{"write-all in a job", plain, "on: pull_request\npermissions: {}\njobs:\n  build:\n    permissions: write-all\n    steps: []\n", "job build sets permissions: write-all"},
		{"no permissions at all", plain, "on: pull_request\n" + jobs, "job build sets no permissions"},

		{"contents: write", plain, "on: pull_request\npermissions:\n  contents: write\n" + jobs, "the workflow holds contents: write"},
		{"contents: write in a job", plain, "on: pull_request\npermissions: {}\njobs:\n  build:\n    permissions: {contents: write}\n    steps: []\n", "job build holds contents: write"},
		{"contents: write where allowed", allowedTo, "on: pull_request\npermissions:\n  contents: write\n" + jobs, ""},

		{"a secret", plain, readOnly + "\njobs:\n  build:\n    steps:\n      - run: deploy\n        env:\n          KEY: ${{ secrets.KEY }}\n", "uses a secret"},
		{"a secret by index", plain, readOnly + "\njobs:\n  build:\n    steps:\n      - run: deploy\n        env:\n          KEY: ${{ secrets['KEY'] }}\n", "uses a secret"},
		{"every secret", plain, readOnly + "\njobs:\n  build:\n    steps:\n      - run: deploy\n        env:\n          ALL: ${{ toJSON(secrets) }}\n", "uses a secret"},
		{"inherited secrets", plain, readOnly + "\njobs:\n  build:\n    uses: ./.github/workflows/other.yml\n    secrets: inherit\n", "uses a secret"},
		{"a secret where allowed", allowedTo, readOnly + "\njobs:\n  build:\n    steps:\n      - run: deploy\n        env:\n          KEY: ${{ secrets.KEY }}\n", ""},
		{"a comment about secrets", plain, readOnly + "# This workflow uses no secrets.\n" + jobs, ""},
		{"a name that contains the word", plain, readOnly + "\njobs:\n  build:\n    steps:\n      - run: kubectl get pods -n external-secrets\n", ""},

		{"python in a step", plain, readOnly + "\njobs:\n  build:\n    steps:\n      - run: |\n          set -e\n          python3 -c 'import json'\n", "job build runs Python outside isolated mode"},
		{"pip in a step", plain, readOnly + pip, "job reuse runs Python outside isolated mode"},
		{"isolated python in a step", plain, readOnly + "\njobs:\n  build:\n    steps:\n      - run: python3 -I -c 'import json'\n", ""},
		{"pip where allowed", ".github/workflows/ci.yml", readOnly + pip, ""},
		{"pip where allowed, with a write scope", ".github/workflows/ci.yml", "on: pull_request\npermissions:\n  issues: write\n" + pip, "job reuse runs Python outside isolated mode with a write scope"},
		{"pip where allowed, in another job", ".github/workflows/ci.yml", readOnly + strings.Replace(pip, "reuse:", "lint:", 1), "job lint runs Python outside isolated mode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			problems := otherWorkflowProblems(t, tc.path, tc.workflow)
			switch {
			case tc.want == "" && len(problems) > 0:
				t.Errorf("problems = %q, want none", problems)
			case tc.want != "" && !slices.Contains(problems, tc.want):
				t.Errorf("problems = %q, want %q", problems, tc.want)
			}
		})
	}
}
