/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package scripts

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/kustomize/api/krusty"
	"sigs.k8s.io/kustomize/kyaml/filesys"
	"sigs.k8s.io/yaml"
)

// This file renders each install method and works out what every account may do
// in it. The tests that use it are in capability_rbac_test.go.

const (
	installNamespace = "fathom-system"
	// helmRelease makes the chart's fullname "fathom-fathom-operator".
	helmRelease = "fathom"
)

// rbacObject holds the fields of the objects that matter here.
type rbacObject struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Name      string            `json:"name"`
		Namespace string            `json:"namespace"`
		Labels    map[string]string `json:"labels"`
	} `json:"metadata"`
	Rules    []rbacv1.PolicyRule `json:"rules"`
	RoleRef  rbacv1.RoleRef      `json:"roleRef"`
	Subjects []rbacv1.Subject    `json:"subjects"`
	Spec     struct {
		Install struct {
			Spec struct {
				Permissions        []csvPermission `json:"permissions"`
				ClusterPermissions []csvPermission `json:"clusterPermissions"`
			} `json:"spec"`
		} `json:"install"`
	} `json:"spec"`
}

// csvPermission is how an OLM bundle grants rules to an account.
type csvPermission struct {
	ServiceAccountName string              `json:"serviceAccountName"`
	Rules              []rbacv1.PolicyRule `json:"rules"`
}

func (o rbacObject) id() string {
	return o.Kind + " " + o.Metadata.Namespace + "/" + o.Metadata.Name
}

func decodeRBAC(t *testing.T, manifests []byte) []rbacObject {
	t.Helper()
	var objects []rbacObject
	for _, document := range bytes.Split(append([]byte("\n"), manifests...), []byte("\n---")) {
		var kind struct {
			Kind string `json:"kind"`
		}
		if err := yaml.Unmarshal(document, &kind); err != nil {
			t.Fatalf("decode a rendered object: %v", err)
		}
		switch kind.Kind {
		case "ServiceAccount", "ClusterRole", "ClusterRoleBinding", "Role", "RoleBinding", "ClusterServiceVersion":
			var object rbacObject
			if err := yaml.Unmarshal(document, &object); err != nil {
				t.Fatalf("decode a rendered %s: %v", kind.Kind, err)
			}
			objects = append(objects, object)
		}
	}
	if len(objects) == 0 {
		t.Fatal("the render has no RBAC objects")
	}
	return objects
}

// requireTool skips a test whose tool is missing. In GitHub Actions, where nobody
// sees a skip, and while recording the baseline, where it would leave an old file
// behind, it fails.
func requireTool(t *testing.T, name string) {
	t.Helper()
	_, err := exec.LookPath(name)
	switch {
	case err == nil:
	case os.Getenv("GITHUB_ACTIONS") != "":
		t.Fatalf("%s is not installed; the workflow has to install it, or these tests check nothing", name)
	case *updateRBACBaseline:
		t.Fatalf("%s is not installed, so the baseline cannot be recorded completely", name)
	default:
		t.Skipf("%s is not installed", name)
	}
}

// kustomizeBuild renders dir, relative to the repository root or absolute.
func kustomizeBuild(t *testing.T, dir string) []byte {
	t.Helper()
	if !filepath.IsAbs(dir) {
		dir = filepath.Join("..", dir)
	}
	rendered, err := krusty.MakeKustomizer(krusty.MakeDefaultOptions()).Run(filesys.MakeFsOnDisk(), dir)
	if err != nil {
		t.Fatalf("kustomize build %s: %v", dir, err)
	}
	out, err := rendered.AsYaml()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// configDir stands for the path of config/ in the files of an overlay.
const configDir = "CONFIG_DIR"

// kustomizeOverlay renders files as a kustomization outside the repository.
func kustomizeOverlay(t *testing.T, files map[string]string) []byte {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config, err := filepath.Abs(filepath.Join("..", "config"))
	if err != nil {
		t.Fatal(err)
	}
	// kustomize takes a directory outside the overlay by a relative path only.
	if config, err = filepath.Rel(dir, config); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.ReplaceAll(body, configDir, config)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return kustomizeBuild(t, dir)
}

func helmTemplate(t *testing.T, chart string, args ...string) []byte {
	t.Helper()
	requireTool(t, "helm")
	var stderr bytes.Buffer
	cmd := exec.Command("helm", append([]string{"template", helmRelease, chart, "--namespace", installNamespace,
		"--kube-version", readKubernetesVersions(t).Vars.Floor}, args...)...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("helm template %v: %v\n%s", args, err, stderr.String())
	}
	return out
}

// olmBundle builds the bundle as `task bundle` does, in a directory of its own.
func olmBundle(t *testing.T) []byte {
	t.Helper()
	requireTool(t, "operator-sdk")
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "config", "manifests"), os.DirFS(filepath.Join("..", "config", "manifests"))); err != nil {
		t.Fatal(err)
	}
	project, err := os.ReadFile(filepath.Join("..", "PROJECT"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "PROJECT"), project, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("operator-sdk", "generate", "bundle", "-q", "--version", "0.0.1")
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(kustomizeBuild(t, "config/manifests"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("operator-sdk generate bundle: %v\n%s", err, out)
	}
	files, err := filepath.Glob(filepath.Join(dir, "bundle", "manifests", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var manifests bytes.Buffer
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		manifests.WriteString("\n---\n")
		manifests.Write(raw)
	}
	return manifests.Bytes()
}

// effectivePermissions lists what each account may do, one permission per line:
// account, scope, verb, and resource or URL. Permissions of several roles add up,
// and one that a cluster-wide permission of the same account covers is left out,
// so two installs compare equal when their accounts can do the same things.
func effectivePermissions(t *testing.T, objects []rbacObject) []string {
	t.Helper()
	type key struct{ account, scope, what string }
	granted := map[key]bool{}
	grant := func(account, scope string, rules []rbacv1.PolicyRule) {
		for _, rule := range rules {
			for _, verb := range rule.Verbs {
				for _, url := range rule.NonResourceURLs {
					granted[key{account, scope, verb + " " + url}] = true
				}
				for _, group := range rule.APIGroups {
					if group == "" {
						group = "core"
					}
					for _, resource := range rule.Resources {
						names := rule.ResourceNames
						if len(names) == 0 {
							names = []string{""}
						}
						for _, name := range names {
							what := verb + " " + group + "/" + resource
							if name != "" {
								what += " name=" + name
							}
							granted[key{account, scope, what}] = true
						}
					}
				}
			}
		}
	}

	roles := map[string][]rbacv1.PolicyRule{}
	for _, o := range objects {
		if o.Kind == "Role" || o.Kind == "ClusterRole" {
			if _, twice := roles[o.id()]; twice {
				t.Errorf("%s is rendered twice", o.id())
			}
			roles[o.id()] = o.Rules
		}
	}
	for _, o := range objects {
		switch o.Kind {
		case "ClusterRoleBinding", "RoleBinding":
			scope, role := "cluster", o.RoleRef.Kind+" /"+o.RoleRef.Name
			if o.Kind == "RoleBinding" {
				scope = "namespace=" + o.Metadata.Namespace
				if o.RoleRef.Kind == "Role" {
					role = "Role " + o.Metadata.Namespace + "/" + o.RoleRef.Name
				}
			}
			rules, ok := roles[role]
			if !ok {
				t.Errorf("%s names %s, which is not rendered", o.id(), role)
			}
			for _, s := range o.Subjects {
				grant(s.Namespace+"/"+s.Name, scope, rules)
			}
		case "ClusterServiceVersion":
			// OLM grants permissions in the namespace the operator runs in.
			for _, p := range o.Spec.Install.Spec.Permissions {
				grant(installNamespace+"/"+p.ServiceAccountName, "namespace="+installNamespace, p.Rules)
			}
			for _, p := range o.Spec.Install.Spec.ClusterPermissions {
				grant(installNamespace+"/"+p.ServiceAccountName, "cluster", p.Rules)
			}
		}
	}

	var lines []string
	for k := range granted {
		unnamed, _, _ := strings.Cut(k.what, " name=")
		covered := k.what != unnamed && granted[key{k.account, k.scope, unnamed}]
		if k.scope != "cluster" {
			covered = covered || granted[key{k.account, "cluster", unnamed}]
		}
		if !covered {
			lines = append(lines, k.account+" "+k.scope+" "+k.what)
		}
	}
	slices.Sort(lines)
	return lines
}
