/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

// Package operatorrbac splits the operator's own roles by capability.
//
// controller-gen writes one role for every roleName in the +kubebuilder:rbac
// markers, all into one file. The core's stay together in config/rbac/role.yaml.
// Each capability's get a directory of their own, with their bindings, so that
// kustomize can add them one by one.
//
// The manifests task runs this right after controller-gen, before any other
// generator. It must therefore not import internal/app or the API types, which
// other generators still have to bring up to date.
package operatorrbac

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"

	"github.com/skaphos/fathom/internal/capability"
)

const (
	// CoreRole is the role of everything that is not a capability.
	CoreRole = "manager-role"
	// CoreFile holds it.
	CoreFile = "config/rbac/role.yaml"

	rolePrefix = "manager-"
	task       = "manifests"
	source     = "the +kubebuilder:rbac markers"
)

// RoleName is the base name of a capability's operator role.
func RoleName(capabilityID string) string { return rolePrefix + capabilityID }

// Rules are what one role name grants.
type Rules struct {
	// Cluster holds the ClusterRole's rules.
	Cluster []Rule
	// Namespaced holds the rules of the Role in the operator namespace.
	Namespaced []Rule
}

// Roles are the operator's roles by base name, as the markers declare them.
type Roles map[string]Rules

// Read parses controller-gen's output. It fails when a role belongs to no
// capability, and when one that needs a role has none.
func Read(raw []byte, capabilities []capability.Capability) (Roles, error) {
	known := map[string]bool{CoreRole: true}
	for _, c := range capabilities {
		if c.Adapter == "" {
			known[RoleName(c.ID)] = true
		}
	}
	roles := Roles{}
	decoder := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(raw)))
	for {
		document, err := decoder.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		var object Object
		if err := yaml.UnmarshalStrict(document, &object); err != nil {
			return nil, fmt.Errorf("parse a generated role: %w", err)
		}
		if object.Kind == "" {
			continue
		}
		name := object.Metadata.Name
		if !known[name] {
			return nil, fmt.Errorf("the markers name the role %s, which is neither %s nor %s<capability>", name, CoreRole, rolePrefix)
		}
		rules := roles[name]
		switch {
		case object.Kind == "ClusterRole" && rules.Cluster == nil:
			rules.Cluster = object.Rules
		case object.Kind == "Role" && object.Metadata.Namespace == Namespace && rules.Namespaced == nil:
			rules.Namespaced = object.Rules
		default:
			return nil, fmt.Errorf("unexpected or repeated %s %s/%s in the generated roles", object.Kind, object.Metadata.Namespace, name)
		}
		roles[name] = rules
	}
	for name := range known {
		if len(roles[name].Cluster) == 0 {
			return nil, fmt.Errorf("no marker declares a cluster-wide permission for the role %s", name)
		}
	}
	return roles, nil
}

// Files returns the core file and a directory for every capability that runs a
// check kind, by path from the repository root. Active probes are left to the
// caller, which knows the adapters that use them.
func Files(roles Roles, capabilities []capability.Capability) (map[string][]byte, error) {
	header := Header(source, task)
	files := map[string][]byte{}
	// The core's bindings are written by hand, in role_binding.yaml.
	var core []Object
	for _, object := range objects(CoreRole, nil, roles[CoreRole]) {
		if !strings.HasSuffix(object.Kind, "Binding") {
			core = append(core, object)
		}
	}
	var err error
	if files[CoreFile], err = Marshal(header, core...); err != nil {
		return nil, err
	}
	for _, c := range capabilities {
		if c.Kind == "" {
			continue
		}
		name := RoleName(c.ID)
		dir := filepath.Join(Dir, c.ID)
		if files[filepath.Join(dir, "role.yaml")], err = Marshal(header, objects(name, Labels(c.ID, nil), roles[name])...); err != nil {
			return nil, err
		}
		files[filepath.Join(dir, "kustomization.yaml")] = Kustomization(header, []string{"role.yaml"}, nil)
	}
	return files, nil
}

func objects(name string, labels map[string]string, rules Rules) []Object {
	out := ClusterRole(name, ServiceAccount, labels, rules.Cluster)
	if len(rules.Namespaced) > 0 {
		out = append(out, Role(name, ServiceAccount, labels, rules.Namespaced)...)
	}
	return out
}

// WriteAll writes files under root and returns their paths, sorted.
func WriteAll(root string, files map[string][]byte) ([]string, error) {
	paths := make([]string, 0, len(files))
	for path, body := range files {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(full, body, 0o644); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	slices.Sort(paths)
	return paths, nil
}
