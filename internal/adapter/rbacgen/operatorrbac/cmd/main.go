/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

// Command cmd splits controller-gen's operator roles by capability. The
// manifests task runs it from the repository root:
//
//	cmd <controller-gen output> [root]
package main

import (
	"fmt"
	"os"

	"github.com/skaphos/fathom/internal/adapter/rbacgen/operatorrbac"
	"github.com/skaphos/fathom/internal/capability"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "split the operator roles:", err)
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
	roles, err := operatorrbac.Read(raw, capability.All())
	if err != nil {
		return err
	}
	files, err := operatorrbac.Files(roles, capability.All())
	if err != nil {
		return err
	}
	_, err = operatorrbac.WriteAll(root, files)
	return err
}
