/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// grant is one verb on one resource. A subresource is part of the resource,
// as in RBAC ("pods/status").
type grant struct{ verb, group, resource string }

func (g grant) String() string {
	if g.group == "" {
		return g.verb + " " + g.resource
	}
	return g.verb + " " + g.resource + "." + g.group
}

func roleGrants(rules []rbacv1.PolicyRule) map[grant]bool {
	grants := map[grant]bool{}
	for _, rule := range rules {
		for _, group := range rule.APIGroups {
			for _, resource := range rule.Resources {
				for _, verb := range rule.Verbs {
					grants[grant{verb, group, resource}] = true
				}
			}
		}
	}
	return grants
}

func grantRules(grants map[grant]bool) []rbacv1.PolicyRule {
	rules := make([]rbacv1.PolicyRule, 0, len(grants))
	for g := range grants {
		rules = append(rules, rbacv1.PolicyRule{APIGroups: []string{g.group}, Resources: []string{g.resource}, Verbs: []string{g.verb}})
	}
	return rules
}

// permissions are grants in every namespace, and grants in the operator namespace.
type permissions struct{ cluster, operatorNamespace map[grant]bool }

func noPermissions() permissions {
	return permissions{cluster: map[grant]bool{}, operatorNamespace: map[grant]bool{}}
}

func (p permissions) add(other permissions) {
	maps.Copy(p.cluster, other.cluster)
	maps.Copy(p.operatorNamespace, other.operatorNamespace)
}

func (p permissions) equal(other permissions) bool {
	return maps.Equal(p.cluster, other.cluster) && maps.Equal(p.operatorNamespace, other.operatorNamespace)
}

// named returns every grant under the name an excuse uses for it.
func (p permissions) named() map[string]grant {
	out := map[string]grant{}
	for g := range p.cluster {
		out[g.String()] = g
	}
	for g := range p.operatorNamespace {
		out[g.String()+inOperatorNamespace] = g
	}
	return out
}

const inOperatorNamespace = " in the operator namespace"

func sum(roles map[string]permissions) permissions {
	total := noPermissions()
	for _, p := range roles {
		total.add(p)
	}
	return total
}

func markerGrants(t *testing.T, files ...string) permissions {
	t.Helper()
	total := noPermissions()
	for _, file := range files {
		found := parseMarkers(t, filepath.Join("..", filepath.FromSlash(file)))
		if len(found) == 0 {
			t.Fatalf("%s declares no permissions", file)
		}
		total.add(sum(found))
	}
	return total
}

var rbacMarker = regexp.MustCompile(`^\s*//\s*\+kubebuilder:rbac:(.*)$`)

// parseMarkers reads the markers of one file, by the role they go to. It accepts
// only the fields this repository uses, so a marker it would misread fails the
// test.
func parseMarkers(t *testing.T, path string) map[string]permissions {
	t.Helper()
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	roles := map[string]permissions{}
	for line := range strings.Lines(string(raw)) {
		m := rbacMarker.FindStringSubmatch(strings.TrimRight(line, "\r\n"))
		if m == nil {
			continue
		}
		fields := map[string][]string{}
		for field := range strings.SplitSeq(m[1], ",") {
			key, value, ok := strings.Cut(field, "=")
			if !ok || !slices.Contains([]string{"groups", "resources", "verbs", "roleName", "namespace"}, key) {
				t.Fatalf("%s: cannot read marker field %q in %q", path, field, line)
			}
			for v := range strings.SplitSeq(value, ";") {
				fields[key] = append(fields[key], strings.Trim(v, `"`))
			}
		}
		role := managerRoleName
		if name := fields["roleName"]; name != nil {
			role = name[0]
		}
		if _, ok := roles[role]; !ok {
			roles[role] = noPermissions()
		}
		into := roles[role].cluster
		if namespace := fields["namespace"]; namespace != nil {
			if !slices.Equal(namespace, []string{"system"}) {
				t.Fatalf("%s: namespace %q is not the operator namespace in %q", path, namespace, line)
			}
			into = roles[role].operatorNamespace
		}
		maps.Copy(into, roleGrants([]rbacv1.PolicyRule{{
			APIGroups: fields["groups"], Resources: fields["resources"], Verbs: fields["verbs"],
		}}))
	}
	return roles
}

// operatorRolePrefix starts the name of every role generated from the markers.
const operatorRolePrefix = "manager-"

// shippedOperatorRoles returns what the roles generated from the markers grant.
func shippedOperatorRoles(t *testing.T) map[string]permissions {
	t.Helper()
	roles := map[string]permissions{}
	for _, obj := range shippedRBAC(t) {
		kind, name := obj.GetKind(), obj.GetName()
		if !strings.HasPrefix(name, operatorRolePrefix) || (kind != "ClusterRole" && kind != "Role") {
			continue
		}
		role := &rbacv1.ClusterRole{} // A Role has the same rules field.
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, role); err != nil {
			t.Fatal(err)
		}
		if len(role.Rules) == 0 {
			t.Fatalf("%s %s has no rules", kind, name)
		}
		if _, ok := roles[name]; !ok {
			roles[name] = noPermissions()
		}
		into := roles[name].cluster
		if kind == "Role" {
			into = roles[name].operatorNamespace
		}
		maps.Copy(into, roleGrants(role.Rules))
	}
	return roles
}

// The excuses below explain grants a case declares but never requests. Each case
// lists its own: what one controller is excused for, another must not declare
// unused.

// ownerFinalizers excuses a grant that is checked without a request.
func ownerFinalizers(resource string) map[string]string {
	return map[string]string{
		grant{"update", "fathom.skaphos.io", resource + "/finalizers"}.String(): "admission checks it when a dependent is written (see control/no-finalizers)",
	}
}

var (
	repeatedEvents = map[string]string{
		"patch events.events.k8s.io": "the recorder patches only when an event repeats for an unchanged object",
	}
	agentReports = map[string]string{
		"create configmaps":                       "escalation prevention: the operator grants it to node-agents, and the API server refuses the Role without it",
		"delete configmaps" + inOperatorNamespace: "admission checks it when a report is adopted; a tenant namespace, where nothing grants it, shows the refusal",
	}
)

func excuses(parts ...map[string]string) map[string]string {
	all := map[string]string{}
	for _, part := range parts {
		maps.Copy(all, part)
	}
	return all
}

// unexplained lists the grants that were neither requested nor excused. Kinds
// read through the cache are granted get, list and watch together, and a watch
// in the same run excuses the other two. This suite does not verify that those
// are needed: its API server streams the initial list over the watch, where
// others need list.
func unexplained(granted permissions, requested map[grant]bool, excused map[string]string) []string {
	var out []string
	for name, g := range granted.named() {
		cached := (g.verb == "get" || g.verb == "list") && requested[grant{"watch", g.group, g.resource}]
		if _, ok := excused[name]; !ok && !cached && !requested[g] {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// staleExcuses lists the excuses for grants that are not declared.
func staleExcuses(granted permissions, excused map[string]string) []string {
	declared := granted.named()
	var out []string
	for name := range excused {
		if _, ok := declared[name]; !ok {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// An excuse holds for the case that lists it and no other.
func TestExcusesBelongToTheirCase(t *testing.T) {
	createConfigMaps := grant{"create", "", "configmaps"}
	for _, tc := range permissionCases() {
		grants := markerGrants(t, tc.files...)
		if stale := staleExcuses(grants, tc.excused); len(stale) > 0 {
			t.Errorf("case %s excuses grants its files do not declare: %s", tc.name, strings.Join(stale, ", "))
		}
		if grants.cluster[createConfigMaps] {
			continue
		}
		// A controller that takes up a grant another is excused for.
		grants.cluster[createConfigMaps] = true
		if got := unexplained(grants, nil, tc.excused); !slices.Contains(got, createConfigMaps.String()) {
			t.Errorf("case %s accepts an unused %s", tc.name, createConfigMaps)
		}
	}
	if got, want := staleExcuses(noPermissions(), agentReports), slices.Sorted(maps.Keys(agentReports)); !slices.Equal(got, want) {
		t.Errorf("staleExcuses = %v, want the excuses without a grant, %v", got, want)
	}
}

// The operator holds no permission to read or patch a status, or to write core
// events outside the operator namespace, because nothing requests it (#422). The
// runs above show that for the code they reach. This is a backstop for the rest: it
// looks for the usual ways to request one of them. It cannot see a helper in
// another module that does it, or an Event written as an unstructured object.
func TestNothingNeedsTheRemovedGrants(t *testing.T) {
	files := 0
	for _, dir := range []string{"api", "internal", "pkg", "cmd"} {
		err := filepath.WalkDir(filepath.Join("..", "..", dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			files++
			for _, call := range removedGrantCalls(t, path, nil) {
				t.Errorf(`%s: the operator has no permission for what this may request.
Write a status with Status().Update, and record events with the manager's GetEventRecorder, which uses events.k8s.io.
If neither will do, declare the permission in a +kubebuilder:rbac marker, and take it out of removedPermissions in scripts/capability_rbac_test.go and out of "Removed permissions" in RELEASE.md.`, call)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 100 {
		t.Fatalf("searched only %d files", files)
	}

	const (
		core  = `"k8s.io/api/core/v1"`
		start = "package p\nimport corev1 " + core + "\nvar _ corev1.Pod\nfunc f() {\n"
	)
	for name, tc := range map[string]struct {
		source string
		allow  bool
	}{
		"an update":                            {source: start + "r.Status().Update(ctx, obj)\n}", allow: true},
		"an update over several lines":         {source: start + "r.\nStatus().\nUpdate(ctx, obj)\n}", allow: true},
		"the status of an API error":           {source: start + "var status apierrors.APIStatus; _ = errors.As(err, &status); _, _ = status.Status().Message, status.Status().Details\n}", allow: true},
		"a patch of the object":                {source: start + "r.Get(ctx, key, obj); r.Patch(ctx, obj, p)\n}", allow: true},
		"the events.k8s.io recorder":           {source: "package p\nimport \"k8s.io/client-go/tools/events\"\nvar _ events.EventRecorder = mgr.GetEventRecorder(name)", allow: true},
		"leader election next to the operator": {source: start + "_ = ctrl.Options{LeaderElectionNamespace: opts.Namespace}\n}", allow: true},

		"a patch over several lines":      {source: start + "r.Status().\nPatch(ctx, obj, p)\n}"},
		"a status writer's apply":         {source: start + "status.Status().Apply(ctx, obj)\n}"},
		"a status kept for later":         {source: start + "s := status.Status(); _ = s.Message\n}"},
		"a status read":                   {source: start + `r.SubResource("status").Get(ctx, a, b)` + "\n}"},
		"a status writer in a variable":   {source: start + "sw := r.Status(); sw.Patch(ctx, obj, p)\n}"},
		"a status writer as an argument":  {source: start + "write(r.Status())\n}"},
		"a helper that takes one":         {source: start + "}\nfunc write(w client.SubResourceWriter) {}"},
		"a method value":                  {source: start + "patch := r.Status().Patch; _ = patch\n}"},
		"the method that returns one":     {source: start + "}\nfunc (r *CheckReconciler) f() { status := r.Status; status().Patch(ctx, obj, p) }"},
		"the method of a client field":    {source: start + "status := r.Client.Status; status().Patch(ctx, obj, p)\n}"},
		"a field named Status":            {source: start + "check.Status.LastResult = check.Status.Previous; write(check.Status)\n}", allow: true},
		"a patch helper":                  {source: "package p\nimport \"sigs.k8s.io/cluster-api/util/patch\"\nvar _ patch.Helper"},
		"CreateOrPatch":                   {source: start + "controllerutil.CreateOrPatch(ctx, c, obj, mutate)\n}"},
		"an event":                        {source: start + "r.Create(ctx, &corev1.Event{Reason: reason})\n}"},
		"an event by another import name": {source: "package p\nimport v1 " + core + "\nvar e = v1.Event{}"},
		"an event without a name":         {source: "package p\nimport " + core + "\nvar e = new(v1.Event)"},
		"the core recorder":               {source: start + "mgr.GetEventRecorderFor(name)\n}"},
		"a client for core events":        {source: start + "kube.CoreV1().\nEvents(ns)\n}"},
		"a broadcaster":                   {source: "package p\nimport \"k8s.io/client-go/tools/record\"\nvar b = record.NewBroadcasterWithCorrelatorOptions(o)"},
		"a broadcaster by another name":   {source: "package p\nimport rec \"k8s.io/client-go/tools/record\"\nvar b = rec.NewBroadcaster()"},
		"a dynamic client":                {source: "package p\nimport \"k8s.io/client-go/dynamic\"\nvar c = dynamic.NewForConfigOrDie(cfg)"},
		"leader election elsewhere":       {source: start + `_ = ctrl.Options{LeaderElectionNamespace: "kube-system"}` + "\n}"},
		"leader election moved later":     {source: start + "o.LeaderElectionNamespace = opts.Namespace\n}"},
	} {
		if got := removedGrantCalls(t, "source.go", tc.source); (len(got) == 0) != tc.allow {
			t.Errorf("%s: found %q, want it allowed: %v", name, got, tc.allow)
		}
	}
}

// removedGrantCalls parses a file and lists the uses of a client that may read or
// patch a status or write core events. It works on the syntax tree, so the layout
// of a call does not matter. It does not know types, and so goes by name.
func removedGrantCalls(t *testing.T, path string, source any) []string {
	t.Helper()
	positions := token.NewFileSet()
	file, err := parser.ParseFile(positions, path, source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	report := func(node ast.Node, what string) {
		found = append(found, positions.Position(node.Pos()).String()+" uses "+what)
	}
	core := ""
	for _, spec := range file.Imports {
		if strings.HasSuffix(strings.Trim(spec.Path.Value, `"`), "/util/patch") {
			report(spec, spec.Path.Value+", whose helpers patch the status")
		}
		switch strings.Trim(spec.Path.Value, `"`) {
		case "k8s.io/client-go/tools/record", // records core events
			"k8s.io/client-go/dynamic": // requests this could not see
			report(spec, spec.Path.Value)
		case "k8s.io/api/core/v1":
			core = "v1"
			if spec.Name != nil {
				core = spec.Name.Name
			}
			if core == "." {
				report(spec, "a dot import, which hides what it uses of "+spec.Path.Value)
			}
		}
	}
	isSelector := func(expr ast.Expr, x, name string) bool {
		selector, ok := expr.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != name {
			return false
		}
		ident, ok := selector.X.(*ast.Ident)
		return ok && ident.Name == x
	}
	harmless := map[ast.Node]bool{}
	called := map[ast.Node]bool{}
	receiver := ""
	ast.Inspect(file, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.FuncDecl:
			receiver = clientReceiver(n)
		case *ast.SelectorExpr:
			if n.Sel.Name == "Status" && !called[n] && isClient(n.X, receiver) {
				report(n, "the method that returns a status writer, without calling it")
			}
			if core != "" && isSelector(n, core, "Event") {
				report(n, "a core event")
			}
			switch n.Sel.Name {
			case "Update",
				// Fields of the metav1.Status in an API error. No status writer has
				// them, and reading them requests nothing.
				"Message", "Details", "Reason", "Code":
				harmless[n.X] = true // Seen before n.X itself.
			case "SubResource", "SubResourceWriter", "StatusWriter", "CreateOrPatch",
				"GetEventRecorderFor", "NewEventBroadcasterAdapter", "NewEventBroadcasterAdapterWithContext":
				report(n, n.Sel.Name)
			case "LeaderElectionNamespace":
				report(n, "LeaderElectionNamespace, which the options may set only once, to the operator namespace")
			}
		case *ast.KeyValueExpr:
			// The leader-election Role covers events in the operator namespace only.
			if key, ok := n.Key.(*ast.Ident); ok && key.Name == "LeaderElectionNamespace" && !isSelector(n.Value, "opts", "Namespace") {
				report(n, "LeaderElectionNamespace with something other than opts.Namespace")
			}
		case *ast.CallExpr:
			selector, ok := n.Fun.(*ast.SelectorExpr)
			if !ok {
				break
			}
			called[selector] = true // Seen before the selector itself.
			if selector.Sel.Name == "Status" && len(n.Args) == 0 && !harmless[n] {
				report(n, "a status writer for something other than an immediate Update")
			}
			if selector.Sel.Name == "Events" && len(n.Args) == 1 {
				report(n, "a client for events")
			}
		}
		return true
	})
	return found
}

// clientReceiver returns the receiver's name in a method of a type that embeds a
// client: here, every reconciler and runner does.
func clientReceiver(f *ast.FuncDecl) string {
	if f.Recv == nil || len(f.Recv.List) == 0 || len(f.Recv.List[0].Names) == 0 {
		return ""
	}
	typ := f.Recv.List[0].Type
	if star, ok := typ.(*ast.StarExpr); ok {
		typ = star.X
	}
	if name, ok := typ.(*ast.Ident); ok && (strings.HasSuffix(name.Name, "Reconciler") || strings.HasSuffix(name.Name, "Runner")) {
		return f.Recv.List[0].Names[0].Name
	}
	return ""
}

// isClient guesses from names that expr is a client. An object also has a Status,
// which is a field and may be used freely.
func isClient(expr ast.Expr, receiver string) bool {
	switch x := expr.(type) {
	case *ast.Ident:
		return x.Name == receiver || strings.EqualFold(x.Name, "client")
	case *ast.SelectorExpr:
		return strings.HasSuffix(x.Sel.Name, "Client")
	case *ast.CallExpr:
		selector, ok := x.Fun.(*ast.SelectorExpr)
		return ok && selector.Sel.Name == "GetClient"
	}
	return false
}
