/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/skaphos/fathom/internal/adapter/rbacgen/operatorrbac"
	"github.com/skaphos/fathom/internal/capability"
)

// runMainSubprocess re-executes the test binary so the child enters main()
// instead of the test harness. The child detects this by the TEST_MAIN_ARGS
// env var, which carries the os.Args main() should observe (NUL-separated).
// Because the child inherits GOCOVERDIR from `go test`, main()'s coverage is
// merged back into this package's profile — mirrors cmd/main_test.go.
const (
	envMainArgs = "TEST_MAIN_ARGS"
	argSep      = "\x1f" // ASCII unit separator
)

// TestMain_RunsAsMainOnDemand acts as the rbacgen binary when TEST_MAIN_ARGS is
// set, so sibling tests can drive main() in a subprocess.
func TestMain_RunsAsMainOnDemand(t *testing.T) {
	if raw, ok := os.LookupEnv(envMainArgs); ok {
		os.Args = strings.Split(raw, argSep)
		main()
		return
	}
	t.Skip("re-executed by sibling tests")
}

// markers writes operator roles like controller-gen's, enough to generate from.
func markers(t *testing.T) string {
	t.Helper()
	var out strings.Builder
	names := []string{operatorrbac.CoreRole}
	for _, c := range capability.All() {
		if c.Adapter == "" {
			names = append(names, operatorrbac.RoleName(c.ID))
		}
	}
	for _, name := range names {
		out.WriteString("---\napiVersion: rbac.authorization.k8s.io/v1\nkind: ClusterRole\nmetadata:\n  name: " + name +
			"\nrules:\n- apiGroups: [\"\"]\n  resources: [pods]\n  verbs: [list]\n")
	}
	path := filepath.Join(t.TempDir(), "role.yaml")
	if err := os.WriteFile(path, []byte(out.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestMain_WritesArtifacts exercises the happy path: main() takes the root from
// its second argument, generates every artifact under it, prints the written
// paths, and falls through without calling os.Exit.
func TestMain_WritesArtifacts(t *testing.T) {
	root := t.TempDir()
	out, err := runMain(t, "rbacgen", markers(t), root)
	if err != nil {
		t.Fatalf("main(%s) returned error: %v\noutput:\n%s", root, err, out)
	}
	if !strings.Contains(out, "wrote") {
		t.Errorf("expected 'wrote' lines in output, got:\n%s", out)
	}
	// Sanity: a real per-addon manifest landed under the given root, proving the
	// root override reached rbacgen.Write.
	if _, err := os.Stat(filepath.Join(root, "config", "rbac", "capabilities", "addon-coredns", "rbac.yaml")); err != nil {
		t.Errorf("expected the coredns roles under root: %v", err)
	}
}

// TestMain_ExitsNonZero drives the fail-closed os.Exit(1) branch. A regular file
// as root makes MkdirAll under it fail (ENOTDIR), so rbacgen.Write errors.
func TestMain_ExitsNonZero(t *testing.T) {
	notADir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(notADir, []byte("x"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	for name, args := range map[string][]string{
		"a root that is a file": {"rbacgen", markers(t), notADir},
		"missing markers":       {"rbacgen", filepath.Join(t.TempDir(), "absent.yaml")},
		"no arguments":          {"rbacgen"},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := runMain(t, args...)
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() == 0 {
				t.Fatalf("main() = %v, want a non-zero exit\noutput:\n%s", err, out)
			}
			if !strings.Contains(out, "rbacgen:") {
				t.Errorf("expected 'rbacgen:' error prefix in output, got:\n%s", out)
			}
		})
	}
}

func runMain(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestMain_RunsAsMainOnDemand$")
	cmd.Env = append(os.Environ(), envMainArgs+"="+strings.Join(args, argSep))
	out, err := cmd.CombinedOutput()
	return string(out), err
}
