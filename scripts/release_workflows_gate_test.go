/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package scripts

import (
	"fmt"
	"path/filepath"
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
// attestations.
var publishingScopes = []string{"packages", "id-token", "attestations"}

// workflowTriggers returns a workflow's events with their filters. The "on"
// key may be one event, a list of events or a map; YAML 1.1 reads the bare
// key as the boolean true.
func workflowTriggers(t *testing.T, path string, workflow map[string]any) map[string]map[string]any {
	t.Helper()
	on, found := workflow["true"]
	if quoted, both := workflow["on"]; both {
		if found {
			t.Errorf("%s sets on twice", path)
		}
		on = quoted
	}
	triggers := map[string]map[string]any{}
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
		t.Errorf("%s: no triggers found", path)
	}
	return triggers
}

// tagTriggerProblems reports the triggers that can start a workflow for a
// tag, or as a follow-up to the workflows that handle one.
func tagTriggerProblems(triggers map[string]map[string]any) []string {
	var problems []string
	for event, filters := range triggers {
		switch event {
		case "create", "release", "workflow_run":
			problems = append(problems, "is triggered by "+event)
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
		}
	}
	slices.Sort(problems)
	return problems
}

// publishingScopeProblems reports where a permissions value grants a
// publishing scope. A job with no value of its own and none to inherit
// counts: its token gets the repository's default scopes, which this test
// cannot see.
func publishingScopeProblems(where string, permissions any, inherited bool) []string {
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
		return problems
	default:
		return []string{where + " has unreadable permissions"}
	}
	return nil
}

// otherWorkflowProblems reports what would let a workflow other than
// release.yml run for a tag or publish.
func otherWorkflowProblems(t *testing.T, path string, workflow map[string]any) []string {
	t.Helper()
	problems := tagTriggerProblems(workflowTriggers(t, path, workflow))
	problems = append(problems, publishingScopeProblems("the workflow", workflow["permissions"], true)...)
	_, topLevel := workflow["permissions"]
	jobs, _ := workflow["jobs"].(map[string]any)
	for id, raw := range jobs {
		job, _ := raw.(map[string]any)
		problems = append(problems, publishingScopeProblems("job "+id, job["permissions"], topLevel)...)
	}
	return problems
}

// TestOnlyTheReleaseWorkflowPublishes: the release gates live in release.yml.
// They mean little if another workflow can run for a release tag, or holds
// the scopes a release is published and signed with. A workflow that needs
// either has to be added here as a reviewed exception, with the reason.
func TestOnlyTheReleaseWorkflowPublishes(t *testing.T) {
	t.Parallel()
	var paths []string
	for _, pattern := range []string{"*.yml", "*.yaml"} {
		matches, err := filepath.Glob(filepath.Join("..", ".github", "workflows", pattern))
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, matches...)
	}
	seenRelease := false
	for _, file := range paths {
		path := strings.TrimPrefix(filepath.ToSlash(file), "../")
		if path == releaseWorkflow {
			seenRelease = true
			continue
		}
		for _, problem := range otherWorkflowProblems(t, path, workflowFile(t, path)) {
			t.Errorf("%s %s: only %s may", path, problem, releaseWorkflow)
		}
	}
	if !seenRelease || len(paths) < 2 {
		t.Errorf("found %d workflows, release.yml among them: %v", len(paths), seenRelease)
	}
}

// TestOtherWorkflowCheckDetectsProblems feeds the check above the workflows
// it must reject, and the shapes it must accept.
func TestOtherWorkflowCheckDetectsProblems(t *testing.T) {
	t.Parallel()
	const jobs = "\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps: []\n"
	for _, tc := range []struct{ name, workflow, want string }{
		{"branch pushes and pull requests", "on:\n  push:\n    branches: [main]\n  pull_request:\npermissions:\n  contents: read\n" + jobs, ""},
		{"read-all", "on: pull_request\npermissions: read-all\n" + jobs, ""},
		{"permissions per job", "on: [pull_request]\njobs:\n  build:\n    permissions: {contents: write}\n    steps: []\n", ""},

		{"tag pushes", "on:\n  push:\n    tags: ['v*']\npermissions: {}\n" + jobs, "is triggered by pushes of tags"},
		{"tags beside branches", "on:\n  push:\n    branches: [main]\n    tags: ['v*']\npermissions: {}\n" + jobs, "is triggered by pushes of tags"},
		{"every push", "on: push\npermissions: {}\n" + jobs, "is triggered by every push, tags included"},
		{"every push in a list", "on: [push, pull_request]\npermissions: {}\n" + jobs, "is triggered by every push, tags included"},
		{"pushes filtered by path only", "on:\n  push:\n    paths: ['docs/**']\npermissions: {}\n" + jobs, "is triggered by every push, tags included"},
		{"created refs", "on: create\npermissions: {}\n" + jobs, "is triggered by create"},
		{"releases", "on:\n  release:\n    types: [published]\npermissions: {}\n" + jobs, "is triggered by release"},
		{"other workflows", "on:\n  workflow_run:\n    workflows: [Release]\npermissions: {}\n" + jobs, "is triggered by workflow_run"},
		{"quoted on", "\"on\":\n  push:\n    tags: ['v*']\npermissions: {}\n" + jobs, "is triggered by pushes of tags"},

		{"packages", "on: pull_request\npermissions:\n  packages: write\n" + jobs, "the workflow holds packages: write"},
		{"id-token in a job", "on: pull_request\npermissions: {}\njobs:\n  build:\n    permissions: {id-token: write}\n    steps: []\n", "job build holds id-token: write"},
		{"attestations in a job", "on: pull_request\npermissions: {}\njobs:\n  build:\n    permissions: {attestations: write}\n    steps: []\n", "job build holds attestations: write"},
		{"write-all", "on: pull_request\npermissions: write-all\n" + jobs, "the workflow sets permissions: write-all"},
		{"write-all in a job", "on: pull_request\npermissions: {}\njobs:\n  build:\n    permissions: write-all\n    steps: []\n", "job build sets permissions: write-all"},
		{"no permissions at all", "on: pull_request\n" + jobs, "job build sets no permissions"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workflow := map[string]any{}
			if err := yaml.UnmarshalStrict([]byte(tc.workflow), &workflow); err != nil {
				t.Fatal(err)
			}
			problems := otherWorkflowProblems(t, "test.yml", workflow)
			switch {
			case tc.want == "" && len(problems) > 0:
				t.Errorf("problems = %q, want none", problems)
			case tc.want != "" && !slices.Contains(problems, tc.want):
				t.Errorf("problems = %q, want %q", problems, tc.want)
			}
		})
	}
}
