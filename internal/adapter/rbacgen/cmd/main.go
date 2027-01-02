/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

// Command rbacgen regenerates the per-addon RBAC manifests, the chart's data file
// and the RBAC reference pages from the compiled-in adapters' declared RBAC
// (SKA-58) and the operator roles controller-gen wrote. It is wired as the
// `gen:addon-rbac` task and gated by `verify-generated`; run it from the repo root:
//
//	rbacgen <controller-gen output> [root]
package main

import (
	"fmt"
	"os"

	"github.com/skaphos/fathom/internal/adapter/rbacgen"
	"github.com/skaphos/fathom/internal/adapter/rbacgen/operatorrbac"
	"github.com/skaphos/fathom/internal/app"
	"github.com/skaphos/fathom/internal/capability"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "rbacgen:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || len(args) > 2 {
		return fmt.Errorf("want the controller-gen output and an optional root, got %d arguments", len(args))
	}
	root := "."
	if len(args) == 2 {
		root = args[1]
	}
	raw, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	operator, err := operatorrbac.Read(raw, capability.All())
	if err != nil {
		return err
	}
	paths, err := rbacgen.Write(root, rbacgen.Input{
		Addons:       rbacgen.Collect(app.BuiltInAdapters()),
		Capabilities: capability.All(),
		Operator:     operator,
	})
	if err != nil {
		return err
	}
	for _, p := range paths {
		fmt.Println("wrote", p)
	}
	return nil
}
