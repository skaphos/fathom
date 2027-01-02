/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package operatorrbac

import (
	"bytes"
	"fmt"
	"maps"

	"sigs.k8s.io/yaml"

	"github.com/skaphos/fathom/internal/capability"
)

// These are the kustomize base names. An install method renames them: see
// "Object names" in specs/016-capability-selection/contracts/permissions.md.
const (
	// Namespace is the placeholder for the operator namespace.
	Namespace = "system"
	// ServiceAccount is the operator's account.
	ServiceAccount = "controller-manager"
	// Dir holds one directory per capability.
	Dir = "config/rbac/capabilities"

	rbacGroup = "rbac.authorization.k8s.io"
)

// Object is a ServiceAccount or an RBAC object, with only the fields Fathom sets
// so that its YAML stays short.
type Object struct {
	APIVersion string    `json:"apiVersion"`
	Kind       string    `json:"kind"`
	Metadata   Metadata  `json:"metadata"`
	Rules      []Rule    `json:"rules,omitempty"`
	RoleRef    *RoleRef  `json:"roleRef,omitempty"`
	Subjects   []Subject `json:"subjects,omitempty"`
}

type Metadata struct {
	Name      string            `json:"name"`
	Namespace string            `json:"namespace,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
}

// Rule is one RBAC rule.
type Rule struct {
	APIGroups     []string `json:"apiGroups"`
	ResourceNames []string `json:"resourceNames,omitempty"`
	Resources     []string `json:"resources"`
	Verbs         []string `json:"verbs"`
}

type RoleRef struct {
	APIGroup string `json:"apiGroup"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
}

type Subject struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Namespace string `json:"namespace,omitempty"`
}

// Labels are the labels of an object that exists for one capability, or for the
// core when capabilityID is empty, plus extra.
func Labels(capabilityID string, extra map[string]string) map[string]string {
	labels := map[string]string{
		"app.kubernetes.io/name":       "fathom",
		"app.kubernetes.io/managed-by": "kustomize",
	}
	if capabilityID != "" {
		labels[capability.Label] = capabilityID
	}
	maps.Copy(labels, extra)
	return labels
}

// Account is the named ServiceAccount in the operator namespace.
func Account(name string, labels map[string]string) Object {
	return Object{APIVersion: "v1", Kind: "ServiceAccount", Metadata: Metadata{Name: name, Namespace: Namespace, Labels: labels}}
}

// ClusterRole returns a ClusterRole and its binding to account.
func ClusterRole(name, account string, labels map[string]string, rules []Rule) []Object {
	return bound("ClusterRole", "", name, account, labels, rules)
}

// Role returns a Role in the operator namespace and its binding to account.
func Role(name, account string, labels map[string]string, rules []Rule) []Object {
	return bound("Role", Namespace, name, account, labels, rules)
}

func bound(kind, namespace, name, account string, labels map[string]string, rules []Rule) []Object {
	meta := Metadata{Name: name, Namespace: namespace, Labels: labels}
	return []Object{
		{APIVersion: rbacGroup + "/v1", Kind: kind, Metadata: meta, Rules: rules},
		{
			APIVersion: rbacGroup + "/v1", Kind: kind + "Binding", Metadata: meta,
			RoleRef:  &RoleRef{APIGroup: rbacGroup, Kind: kind, Name: name},
			Subjects: []Subject{{Kind: "ServiceAccount", Name: account, Namespace: Namespace}},
		},
	}
}

// Header is the first line of a file that task generates.
func Header(source, task string) string {
	return fmt.Sprintf("# Generated from %s. DO NOT EDIT.\n# Regenerate with `go -C tools tool task %s`.\n", source, task)
}

// Marshal writes objects as one YAML file.
func Marshal(header string, objects ...Object) ([]byte, error) {
	var out bytes.Buffer
	out.WriteString(header)
	for i, object := range objects {
		if i > 0 {
			out.WriteString("---\n")
		}
		raw, err := yaml.Marshal(object)
		if err != nil {
			return nil, err
		}
		out.Write(raw)
	}
	return out.Bytes(), nil
}

// Kustomization lists resources, and configurations if any.
func Kustomization(header string, resources, configurations []string) []byte {
	var out bytes.Buffer
	out.WriteString(header)
	out.WriteString("apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\n")
	for _, list := range []struct {
		name  string
		items []string
	}{{"resources", resources}, {"configurations", configurations}} {
		if len(list.items) == 0 {
			continue
		}
		fmt.Fprintf(&out, "%s:\n", list.name)
		for _, item := range list.items {
			fmt.Fprintf(&out, "- %s\n", item)
		}
	}
	return out.Bytes()
}
