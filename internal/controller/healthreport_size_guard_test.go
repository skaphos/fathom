/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A HealthReport created anywhere else would have no size bound. The guard looks for
// functions that both mention a HealthReport and call a method named Create.
func TestOnlyOneFunctionCreatesHealthReports(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			creates, mentions := false, false
			ast.Inspect(fn, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					if sel, ok := n.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Create" {
						creates = true
					}
				case *ast.SelectorExpr:
					mentions = mentions || n.Sel.Name == "HealthReport"
				}
				return true
			})
			if creates && mentions {
				found = append(found, fn.Name.Name)
			}
		}
	}
	if !slices.Equal(found, []string{"createBoundedHealthReport"}) {
		t.Errorf("functions that create HealthReports: %v, want only createBoundedHealthReport", found)
	}
}
