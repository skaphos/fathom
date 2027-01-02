/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package scripts

import (
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// The envtest suites install CRDs and create objects, so an environment the
// caller happens to have must never point them at a real cluster, nor at a
// server other than the version they claim to test. Both gates read source:
// proving it by running with USE_EXISTING_CLUSTER=true would risk exactly that.

// TestEnvtestTasksIsolateTheServer checks that each task that runs envtest
// suites drops the variables that would override its choice of server, and
// tells the suites which version to expect.
func TestEnvtestTasksIsolateTheServer(t *testing.T) {
	var taskfile struct {
		Tasks map[string]struct {
			Cmds []any `json:"cmds"`
		} `json:"tasks"`
	}
	readFloorYAML(t, "Taskfile.yml", &taskfile)
	for task, version := range map[string]string{
		"test":         "ENVTEST_K8S_VERSION",
		"test:api":     "ENVTEST_K8S_VERSION",
		"test:min-k8s": "ENVTEST_MIN_K8S_VERSION",
	} {
		t.Run(task, func(t *testing.T) {
			ran := false
			for _, cmd := range taskfile.Tasks[task].Cmds {
				script, _ := cmd.(string)
				setup, _, runsTests := strings.Cut(script, "go test ")
				if !runsTests {
					continue
				}
				ran = true
				lines := map[string]bool{}
				for _, line := range strings.Split(setup, "\n") {
					lines[strings.TrimSpace(line)] = true
				}
				for _, want := range []string{
					"export USE_EXISTING_CLUSTER=false",
					"unset TEST_ASSET_KUBE_APISERVER TEST_ASSET_ETCD TEST_ASSET_KUBECTL",
					`export FATHOM_EXPECT_K8S_VERSION="{{.` + version + `}}"`,
					`ASSETS="$({{.SETUP_ENVTEST}} use {{.` + version + `}} -p path)"`,
				} {
					if !lines[want] {
						t.Errorf("no line %q before the first go test", want)
					}
				}
			}
			if !ran {
				t.Fatal("the task runs no go test")
			}
		})
	}
}

// TestEnvtestSuitesNeverUseAnExistingCluster covers runs outside the tasks:
// envtest consults USE_EXISTING_CLUSTER only while the field is nil.
func TestEnvtestSuitesNeverUseAnExistingCluster(t *testing.T) {
	found := 0
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// Hidden directories hold other checkouts (.claude/worktrees).
			if name := d.Name(); name != ".." && strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok || source(fset, lit.Type) != "envtest.Environment" {
				return true
			}
			found++
			for _, elt := range lit.Elts {
				if kv, ok := elt.(*ast.KeyValueExpr); ok &&
					source(fset, kv.Key) == "UseExistingCluster" && source(fset, kv.Value) == "ptr.To(false)" {
					return true
				}
			}
			t.Errorf("%s: envtest.Environment does not set UseExistingCluster: ptr.To(false)", fset.Position(lit.Pos()))
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found == 0 {
		t.Fatal("found no envtest.Environment; this gate no longer checks anything")
	}
}

func source(fset *token.FileSet, n ast.Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	_ = printer.Fprint(&b, fset, n)
	return b.String()
}
