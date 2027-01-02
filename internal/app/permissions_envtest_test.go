/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package app

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/meta/testrestmapper"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/yaml"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	"github.com/skaphos/fathom/internal/adapter/impersonation"
	"github.com/skaphos/fathom/internal/capability"
	"github.com/skaphos/fathom/internal/probe"
)

// These tests run the operator through Run, with a real ServiceAccount token
// that holds only shipped permissions, and read the API server's audit log.
// The audit log sees every request, including those whose errors the code logs
// and drops, and attributes each to the operator even when it impersonates a
// reader account.
//
// Two kinds of run use the same scenarios:
//
//   - each controller alone, holding only the +kubebuilder:rbac markers of its
//     own source files. A permission that only another controller declares is
//     refused, which the merged role hides (#422);
//   - the whole operator, holding the roles in config/rbac: all of them, and all
//     but those of one capability, with that capability's controller not running.
//
// A run fails on any 403. It also fails when a grant was neither requested nor
// excused, so a scenario that stops reaching the code is noticed.

const (
	permissionNamespace = "permissions-operator"
	// tenantNamespace holds checks outside the operator namespace, where its
	// namespaced Roles do not reach.
	tenantNamespace = "permissions-tenant"
	operatorAccount = "controller-manager"
	managerRoleName = "manager-role"
	// These two are written by hand, unlike the manager's roles.
	leaderElectionRole = "leader-election-role"
	metricsRole        = "metrics-auth-role"

	// caseWait bounds one wait of a run, so a failure ends in seconds.
	caseWait = 20 * time.Second
	// wholeWait is longer because Run waits out the 30s takeover grace before it
	// evaluates runtime definitions.
	wholeWait = 60 * time.Second
	// discoveryWait covers the API server's 30s discovery refresh.
	discoveryWait = 45 * time.Second
)

// permissionCase runs one controller, or the sweeper, alone.
type permissionCase struct {
	name string
	// components name what to start, as componentName does.
	components []string
	// files hold the markers this case is granted, relative to internal/.
	files []string
	// excused explains the grants in files that no scenario requests.
	excused map[string]string
	// runtime builds the runtime addon-definition wiring.
	runtime bool
	// publish has an administrator publish definitions in place of the operator.
	publish   bool
	scenarios []permissionScenario
}

// permissionScenario makes a running operator use its permissions.
type permissionScenario struct {
	// seed runs before the operator starts, drive after. Either may be nil.
	seed, drive func(*permissionRun)
}

func permissionCases() []permissionCase {
	return []permissionCase{
		{
			name: "addoncheck", components: []string{"AddonCheck"},
			files:     []string{"controller/addoncheck_controller.go"},
			excused:   repeatedEvents,
			scenarios: []permissionScenario{addonCheckScenario()},
		},
		{
			name: "healthcheck", components: []string{"HealthCheck"},
			files:     []string{"controller/healthcheck_controller.go"},
			excused:   repeatedEvents,
			scenarios: []permissionScenario{healthCheckScenario()},
		},
		{
			name: "clusterhealth", components: []string{"ClusterHealth"},
			files:     []string{"controller/clusterhealth_controller.go"},
			excused:   repeatedEvents,
			scenarios: []permissionScenario{clusterHealthScenario()},
		},
		{
			name: "retention", components: []string{"HealthReportRetention"},
			files:     []string{"controller/healthreport_retention_controller.go"},
			excused:   repeatedEvents,
			scenarios: []permissionScenario{retentionScenario()},
		},
		{
			name: "sweeper", components: []string{"Sweeper"},
			files:     []string{"probe/sweeper.go"},
			scenarios: []permissionScenario{sweeperScenario()},
		},
		{
			name: "addondefinition", components: []string{"AddonDefinition"},
			files:     []string{"controller/addondefinition_controller.go"},
			runtime:   true,
			scenarios: []permissionScenario{definitionScenario(definitionSteps{publish: true})},
		},
		{
			name: "addondefinitionbinding", components: []string{"AddonDefinitionBinding"},
			files:     []string{"controller/addondefinitionbinding_controller.go"},
			runtime:   true,
			scenarios: []permissionScenario{definitionScenario(definitionSteps{bind: true})},
		},
		{
			// A runtime check runs only on a snapshot published in the same
			// process. An administrator publishes it here, so that the definition
			// controllers' markers do not stand in for these.
			name: "runtime-addoncheck", components: []string{"AddonCheck"},
			files:   []string{"controller/addoncheck_controller.go", "controller/addoncheck_runtime.go"},
			excused: repeatedEvents,
			runtime: true, publish: true,
			scenarios: []permissionScenario{addonCheckScenario(), definitionScenario(definitionSteps{evaluate: true})},
		},
		{
			name: "dnscheck", components: []string{"DNSCheck"},
			files:     []string{"controller/dnscheck_controller.go"},
			excused:   excuses(ownerFinalizers("dnschecks"), repeatedEvents),
			scenarios: []permissionScenario{dnsCheckScenario(permissionNamespace), dnsCheckScenario(tenantNamespace)},
		},
		{
			name: "nodecertificatecheck", components: []string{"NodeCertificateCheck"},
			files:     []string{"controller/nodecertificatecheck_controller.go"},
			excused:   excuses(ownerFinalizers("nodecertificatechecks"), repeatedEvents, agentReports),
			scenarios: []permissionScenario{nodeCertificateScenario(permissionNamespace), nodeCertificateScenario(tenantNamespace)},
		},
		{
			name: "nodehealthcheck", components: []string{"NodeHealthCheck"},
			files:     []string{"controller/nodehealthcheck_controller.go"},
			excused:   excuses(ownerFinalizers("nodehealthchecks"), repeatedEvents, agentReports),
			scenarios: []permissionScenario{nodeHealthScenario(permissionNamespace), nodeHealthScenario(tenantNamespace)},
		},
	}
}

func TestOperatorRunsOnDeclaredPermissions(t *testing.T) {
	env := startPermissionEnv(t)

	for _, tc := range permissionCases() {
		t.Run(tc.name, func(t *testing.T) {
			grants := markerGrants(t, tc.files...)
			run := env.newRun(t, tc.name, &grants, unusedAlone(tc.runtime)...)
			run.files, run.publish = tc.files, tc.publish
			run.start(run.options(), tc.components, tc.runtime, tc.scenarios)
			run.requireComplete(grants, tc.excused)
		})
	}

	// The controls prove that a missing permission is noticed and attributed.
	for _, control := range []struct {
		name, component, file string
		withheldRole          string
		withheld              func(grant) bool
		scenario              permissionScenario
		wantRefused           string
	}{
		{
			name: "undeclared", component: "AddonCheck", file: "controller/addoncheck_controller.go",
			withheld: func(g grant) bool { return g.resource == "serviceaccounts" },
			scenario: addonCheckScenario(), wantRefused: "list serviceaccounts refused by RBAC ",
		},
		{
			name: "other-markers", component: "AddonCheck", file: "controller/clusterhealth_controller.go",
			scenario: addonCheckScenario(), wantRefused: "list addonchecks.fathom.skaphos.io refused by RBAC ",
		},
		{
			name: "no-impersonation", component: "AddonCheck", file: "controller/addoncheck_controller.go",
			withheldRole: "addon-impersonator-coredns",
			scenario:     addonCheckScenario(), wantRefused: "get deployments.apps refused by impersonation ",
		},
		{
			name: "no-finalizers", component: "DNSCheck", file: "controller/dnscheck_controller.go",
			withheld: func(g grant) bool { return strings.HasSuffix(g.resource, "/finalizers") },
			scenario: dnsCheckScenario(tenantNamespace), wantRefused: "create pods refused by admission ",
		},
	} {
		t.Run("control/"+control.name, func(t *testing.T) {
			grants := markerGrants(t, control.file)
			if control.withheld != nil {
				maps.DeleteFunc(grants.cluster, func(g grant, _ bool) bool { return control.withheld(g) })
			}
			run := env.newRun(t, control.name, &grants, append(unusedAlone(false), control.withheldRole)...)
			run.files = []string{control.file}
			// Driving would fail the test at the refusal this looks for.
			control.scenario.drive = nil
			run.start(run.options(), []string{control.component}, false, []permissionScenario{control.scenario})
			// refusalError is what fails every other run.
			for deadline := time.Now().Add(caseWait); ; time.Sleep(200 * time.Millisecond) {
				err := run.refusalError()
				if err != nil && strings.Contains(err.Error(), "\n"+control.wantRefused) && strings.Contains(err.Error(), control.file) {
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("no refusal %q was reported: %v", control.wantRefused, err)
				}
			}
		})
	}

	checks := func() []permissionScenario {
		return []permissionScenario{
			everyAdapterScenario(), healthCheckScenario(), clusterHealthScenario(), retentionScenario(), sweeperScenario(),
		}
	}
	dns := []permissionScenario{dnsCheckScenario(permissionNamespace), dnsCheckScenario(tenantNamespace)}
	nodeCertificates := []permissionScenario{nodeCertificateScenario(permissionNamespace), nodeCertificateScenario(tenantNamespace)}
	nodeHealth := []permissionScenario{nodeHealthScenario(permissionNamespace), nodeHealthScenario(tenantNamespace)}
	// The manager roles are the union of the cases' markers, and so are the
	// excuses.
	excused := map[string]string{}
	for _, tc := range permissionCases() {
		maps.Copy(excused, tc.excused)
	}

	// Without runtime loading, the default, the operator uses controller-runtime's
	// leader-election lock, which records core events. The lock that runtime
	// loading installs records none, so only this run shows that the
	// leader-election Role covers them. No manager role does.
	t.Run("default-options", func(t *testing.T) {
		run := env.newRun(t, "default-options", nil)
		opts := run.options()
		opts.LeaderElect = true
		run.start(opts, nil, false, slices.Concat(checks(), dns, nodeCertificates, nodeHealth))
		run.requireRequested(
			run.auditStart,
			auditRequest{grant: grant{"create", "coordination.k8s.io", "leases"}, namespace: permissionNamespace, name: run.name},
			auditRequest{grant: grant{"update", "coordination.k8s.io", "leases"}, namespace: permissionNamespace, name: run.name},
			auditRequest{grant: grant{"create", "", "events"}, namespace: permissionNamespace, name: run.name + ".*"},
		)
		run.stop()
		run.requireNoneRefused()
	})

	// The chart leaves the leader-election Role out with leaderElect=false. Nothing
	// then writes core events, and nothing else may need that Role.
	t.Run("without-leader-election", func(t *testing.T) {
		run := env.newRun(t, "no-leader", nil, leaderElectionRole)
		run.start(run.options(), nil, false, slices.Concat(checks(), dns[:1], nodeCertificates[:1], nodeHealth[:1]))
		run.requireRequested(run.auditStart, auditRequest{grant: grant{"create", "events.k8s.io", "events"}, namespace: permissionNamespace})
		run.stop()
		run.requireNoneRefused()
		for g := range run.audit().requested {
			if g.group == "coordination.k8s.io" || g.group == "" && g.resource == "events" {
				t.Errorf("the operator requested %s without leader election", g)
			}
		}
	})

	t.Run("shipped-roles", func(t *testing.T) {
		run := env.newRun(t, "shipped", nil)
		run.wait = wholeWait
		opts := run.options()
		opts.LeaderElect = true
		opts.RuntimeLoading.Enabled = true
		opts.Metrics.BindAddress = freeAddress(t)
		// No components: Run builds its own controllers, as in production.
		run.start(opts, nil, false, slices.Concat(checks(), dns, nodeCertificates, nodeHealth, []permissionScenario{
			definitionScenario(definitionSteps{publish: true, evaluate: true, bind: true}),
			metricsScenario(opts.Metrics.BindAddress),
		}))
		run.requireComplete(run.granted, excused)
	})

	// Each capability's controller needs its own role, and no other controller
	// may lean on it. These runs hold the roles of everything else.
	for _, without := range []struct {
		name string
		// run is a short name: the operator shortens long object names, and the
		// scenarios expect whole ones.
		run string
		// controllers do not run, and the operator does not hold their roles.
		controllers map[string]string
		scenarios   []permissionScenario
	}{
		{
			name:        "dns-check",
			run:         "no-dns",
			controllers: map[string]string{"DNSCheck": capability.DNSCheck},
			scenarios:   slices.Concat(nodeCertificates, nodeHealth),
		},
		{
			name:        "node-certificate-check",
			run:         "no-cert",
			controllers: map[string]string{"NodeCertificateCheck": capability.NodeCertificateCheck},
			scenarios:   slices.Concat(dns, nodeHealth),
		},
		{
			name:        "node-health-check",
			run:         "no-health",
			controllers: map[string]string{"NodeHealthCheck": capability.NodeHealthCheck},
			scenarios:   slices.Concat(dns, nodeCertificates),
		},
		{
			name: "node-checks",
			run:  "no-node",
			controllers: map[string]string{
				"NodeCertificateCheck": capability.NodeCertificateCheck, "NodeHealthCheck": capability.NodeHealthCheck,
			},
			scenarios: dns,
		},
	} {
		t.Run("without/"+without.name, func(t *testing.T) {
			components := append(wiredControllers(t), "Sweeper")
			var withheld []string
			excused := maps.Clone(excused)
			for controller, id := range without.controllers {
				if !slices.Contains(components, controller) {
					t.Fatalf("no controller named %s", controller)
				}
				components = slices.DeleteFunc(components, func(c string) bool { return c == controller })
				withheld = append(withheld, operatorRolePrefix+id)
				status := grant{"update", fathomv1.GroupVersion.Group, strings.ToLower(controller) + "s/status"}
				excused[status.String()] = "the core holds the status of every check kind; only this kind's controller writes it"
			}
			run := env.newRun(t, without.run, nil, withheld...)
			run.start(run.options(), components, true, slices.Concat(checks(), without.scenarios, []permissionScenario{
				definitionScenario(definitionSteps{publish: true, evaluate: true, bind: true}),
			}))
			run.requireComplete(run.granted, excused)
		})
	}
}

// TestPermissionCasesCoverEveryMarkerAndController keeps the list above honest:
// a new controller or a marker in a new file needs a case.
func TestPermissionCasesCoverEveryMarkerAndController(t *testing.T) {
	covered := map[string]bool{}
	components := map[string]bool{}
	for _, tc := range permissionCases() {
		for _, f := range tc.files {
			covered[f] = true
		}
		for _, c := range tc.components {
			components[c] = true
		}
	}
	declared := map[string]permissions{}
	for _, dir := range []string{"internal", "pkg", "cmd", "api"} {
		root := filepath.Join("..", "..", dir)
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, err := filepath.Rel(filepath.Join("..", "..", "internal"), path)
			if err != nil {
				return err
			}
			grants := parseMarkers(t, path)
			if len(grants) > 0 && !covered[filepath.ToSlash(rel)] {
				t.Errorf("%s declares permissions but no permission case runs on them", path)
			}
			for role, p := range grants {
				if _, ok := declared[role]; !ok {
					declared[role] = noPermissions()
				}
				declared[role].add(p)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// The sweeper's role is written once for each adapter that launches probe pods.
	const sweeping = operatorRolePrefix + capability.ActiveProbes
	for _, adapter := range []string{"coredns", "node-local-dns", "kube-state-metrics"} {
		declared[sweeping+"-"+adapter] = declared[sweeping]
	}
	delete(declared, sweeping)
	if shipped := shippedOperatorRoles(t); !maps.EqualFunc(declared, shipped, permissions.equal) {
		t.Errorf("markers and the manager roles in config/rbac differ; run `task manifests`\nmarkers: %v\nroles: %v", declared, shipped)
	}

	wired := wiredControllers(t)
	for _, name := range []string{"AddonCheck", "AddonDefinition"} {
		if !slices.Contains(wired, name) {
			t.Errorf("controller %s is not in the wired set %v; the inventory is incomplete", name, wired)
		}
	}
	for _, name := range wired {
		if !components[name] {
			t.Errorf("controller %s has no permission case", name)
		}
	}
}

// wiredControllers names every controller the operator builds, with runtime
// loading on. Building them needs no API server: this one refuses connections,
// which only leaves the runtime startup inventory unresolved.
func wiredControllers(t *testing.T) []string {
	t.Helper()
	writeManagerToken(t, impersonation.SAUsername(permissionNamespace, operatorAccount))
	opts := DefaultOptions()
	opts.Namespace = permissionNamespace
	opts.RuntimeLoading.Enabled = true
	// The manager opens its probe listener when it is built, and this one is
	// never started, so nothing would close it.
	opts.HealthProbeBindAddress = "0"
	wiring, reason := newRuntimeWiring(opts)
	if wiring == nil {
		t.Fatalf("runtime wiring unavailable: %s", reason)
	}
	scheme, err := NewScheme()
	if err != nil {
		t.Fatal(err)
	}
	mgrOpts, _, err := BuildManagerOptions(opts, scheme)
	if err != nil {
		t.Fatal(err)
	}
	mgrOpts.LeaderElection = false
	mgrOpts.MapperProvider = func(*rest.Config, *http.Client) (meta.RESTMapper, error) {
		return testrestmapper.TestOnlyStaticRESTMapper(scheme), nil
	}
	mgr, err := ctrl.NewManager(&rest.Config{Host: "http://127.0.0.1:1"}, mgrOpts)
	if err != nil {
		t.Fatal(err)
	}
	controllers, err := defaultControllers(mgr, opts, wiring)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(controllers))
	for _, c := range controllers {
		names = append(names, componentName(c))
	}
	return names
}

// componentName names a controller by its reconciler.
func componentName(s Setupper) string {
	var reconciler any = s
	if wrapped, ok := s.(contextSetupper); ok {
		reconciler = wrapped.reconciler
	}
	name := strings.TrimPrefix(fmt.Sprintf("%T", reconciler), "*controller.")
	return strings.TrimSuffix(name, "Reconciler")
}

// --- environment ------------------------------------------------------------

// permissionEnv is an API server of its own: it needs an audit log, and the
// other tests' objects would otherwise reach these managers.
type permissionEnv struct {
	cfg       *rest.Config
	admin     client.Client
	auditPath string
	shipped   []*unstructured.Unstructured
}

func startPermissionEnv(t *testing.T) *permissionEnv {
	t.Helper()
	if envtestCfg == nil {
		t.Skip("envtest unavailable; run via `task test` for full coverage")
	}
	dir := t.TempDir()
	policy := filepath.Join(dir, "policy.yaml")
	if err := os.WriteFile(policy, []byte(`apiVersion: audit.k8s.io/v1
kind: Policy
omitStages: [RequestReceived]
rules:
- level: Metadata
  userGroups: ["system:serviceaccounts"]
- level: None
`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := &permissionEnv{auditPath: filepath.Join(dir, "audit.log")}
	control := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
		// Explicit, so USE_EXISTING_CLUSTER in the caller's environment cannot
		// point this suite, which installs namespaces and cluster-wide RBAC, at
		// a real cluster. envtest reads the variable only while this is nil.
		UseExistingCluster: ptr.To(false),
	}
	if dir := firstEnvtestBinaryDir(); dir != "" {
		control.BinaryAssetsDirectory = dir
	}
	// The audit positions this suite keeps need a log that is never rotated. The
	// default rotates it at 100 MB; one run of the suite writes a few.
	//
	// The owner reference plugin is on in OpenShift. It makes the operator need
	// update on /finalizers and delete on report ConfigMaps (#397).
	control.ControlPlane.GetAPIServer().Configure().
		Append("audit-policy-file", policy).
		Append("audit-log-path", env.auditPath).
		Append("audit-log-maxsize", "0").
		Append("enable-admission-plugins", "OwnerReferencesPermissionEnforcement")
	// Registered first: a partly started control plane must stop as well.
	t.Cleanup(func() {
		if err := control.Stop(); err != nil {
			t.Errorf("stop envtest: %v", err)
		}
	})
	cfg, err := control.Start()
	if err != nil {
		t.Fatalf("start envtest: %v", err)
	}
	env.cfg = cfg
	scheme, err := NewScheme()
	if err != nil {
		t.Fatal(err)
	}
	env.admin, err = client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	env.installShippedRBAC(t)
	return env
}

func (e *permissionEnv) installShippedRBAC(t *testing.T) {
	t.Helper()
	for _, name := range []string{permissionNamespace, tenantNamespace} {
		e.create(t, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}})
	}
	e.shipped = shippedRBAC(t)
	for _, obj := range e.shipped {
		e.create(t, obj.DeepCopy())
	}
}

// shippedRBAC reads everything config/default takes from config/rbac, moving its
// placeholder namespace to the operator namespace as kustomize does.
func shippedRBAC(t *testing.T) []*unstructured.Unstructured {
	t.Helper()
	var shipped []*unstructured.Unstructured
	var walk func(dir string)
	walk = func(dir string) {
		raw, err := os.ReadFile(filepath.Join(dir, "kustomization.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		var k struct{ Resources []string }
		if err := yaml.Unmarshal(raw, &k); err != nil {
			t.Fatal(err)
		}
		for _, resource := range k.Resources {
			path := filepath.Join(dir, resource)
			if info, err := os.Stat(path); err != nil {
				t.Fatal(err)
			} else if info.IsDir() {
				walk(path)
				continue
			}
			raw, err := os.ReadFile(filepath.Clean(path))
			if err != nil {
				t.Fatal(err)
			}
			for _, obj := range decodeObjects(t, raw) {
				moveToOperatorNamespace(obj)
				shipped = append(shipped, obj)
			}
		}
	}
	root := filepath.Join("..", "..", "config", "rbac")
	walk(root)
	return shipped
}

func moveToOperatorNamespace(obj *unstructured.Unstructured) {
	if !strings.HasPrefix(obj.GetKind(), "ClusterRole") {
		obj.SetNamespace(permissionNamespace)
	}
	subjects, _, _ := unstructured.NestedSlice(obj.Object, "subjects")
	for _, s := range subjects {
		s.(map[string]any)["namespace"] = permissionNamespace
	}
	if len(subjects) > 0 {
		_ = unstructured.SetNestedSlice(obj.Object, subjects, "subjects")
	}
}

func decodeObjects(t *testing.T, raw []byte) []*unstructured.Unstructured {
	t.Helper()
	var out []*unstructured.Unstructured
	reader := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(raw)))
	for {
		doc, err := reader.Read()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		obj := &unstructured.Unstructured{}
		if err := yaml.Unmarshal(doc, &obj.Object); err != nil {
			t.Fatal(err)
		}
		if len(obj.Object) > 0 {
			out = append(out, obj)
		}
	}
}

func (e *permissionEnv) create(t *testing.T, obj client.Object) {
	t.Helper()
	if err := e.admin.Create(context.Background(), obj); err != nil {
		t.Fatalf("create %T %s: %v", obj, obj.GetName(), err)
	}
}

// --- one run ------------------------------------------------------------------

type permissionRun struct {
	*testing.T
	env     *permissionEnv
	name    string
	account string
	// files hold the markers the run was granted, for messages.
	files []string
	// granted is what the operator's own generated roles, or the markers in
	// their place, allow.
	granted permissions
	// publish lets an administrator publish runtime definitions, as the
	// operator's own reconciler would.
	publish bool
	// wirings receives the runtime wiring once Run has built the controllers.
	wirings chan *runtimeWiring
	// withheld are the operator's roles this run does not hold.
	withheld []string
	// expected are refusals the documentation describes, each for one object.
	expected []auditRequest
	ctx      context.Context
	cancel   context.CancelFunc
	cfg      *rest.Config
	token    string
	wait     time.Duration
	done     chan error
	stopped  bool
	// auditStart is where this run begins in the audit log.
	auditStart int64
	// logged are this account's requests in the log, which is read up to logEnd.
	logged []loggedRequest
	logEnd int64
}

// newRun creates the identity the operator runs as. With nil markers that is the
// shipped ServiceAccount with the shipped bindings, or, when roles are withheld, a
// new one with every other binding. With markers it is a new one with those grants
// in place of every role that is generated from markers; the other roles bound to
// the operator are written by hand or generated from the adapters, so it gets them
// unchanged, apart from the ones named in withheld.
//
// The operator authenticates with its own token. An administrator impersonating
// the account would not do: the reader clients replace the impersonated user, so
// the administrator's permission would authorize the switch to a reader.
func (e *permissionEnv) newRun(t *testing.T, name string, markers *permissions, withheld ...string) *permissionRun {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	r := &permissionRun{T: t, env: e, name: "perm-" + name, account: operatorAccount, ctx: ctx, cancel: cancel, wait: caseWait, withheld: withheld, wirings: make(chan *runtimeWiring, 1)}
	if markers != nil || len(withheld) > 0 {
		r.account = r.name
		e.create(t, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: r.account, Namespace: permissionNamespace}})
	}
	if markers != nil {
		r.granted = *markers
		r.grant(r.account, r.granted)
		r.copyBindings(func(role string) bool { return !strings.HasPrefix(role, operatorRolePrefix) })
	} else {
		roles := shippedOperatorRoles(t)
		for _, role := range withheld {
			if role == leaderElectionRole {
				continue // Written by hand, so it is not among these.
			}
			if _, ok := roles[role]; !ok {
				t.Fatalf("there is no role %s to withhold", role)
			}
			delete(roles, role)
		}
		r.granted = sum(roles)
		if len(withheld) > 0 {
			r.copyBindings(func(string) bool { return true })
		}
	}
	r.token = r.tokenFor(permissionNamespace, r.account, nil)
	r.cfg = &rest.Config{
		Host:            e.cfg.Host,
		BearerToken:     r.token,
		TLSClientConfig: rest.TLSClientConfig{CAData: e.cfg.CAData},
		// As ctrl.GetConfig sets it: no limit on the client's side.
		QPS: -1,
	}
	return r
}

// grant gives this run's account the permissions, in roles called name.
func (r *permissionRun) grant(name string, p permissions) {
	r.Helper()
	subjects := []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: r.account, Namespace: permissionNamespace}}
	cluster := metav1.ObjectMeta{Name: name}
	r.env.create(r.T, &rbacv1.ClusterRole{ObjectMeta: cluster, Rules: grantRules(p.cluster)})
	r.env.create(r.T, &rbacv1.ClusterRoleBinding{
		ObjectMeta: cluster, Subjects: subjects,
		RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: name},
	})
	if len(p.operatorNamespace) == 0 {
		return
	}
	namespaced := metav1.ObjectMeta{Name: name, Namespace: permissionNamespace}
	r.env.create(r.T, &rbacv1.Role{ObjectMeta: namespaced, Rules: grantRules(p.operatorNamespace)})
	r.env.create(r.T, &rbacv1.RoleBinding{
		ObjectMeta: namespaced, Subjects: subjects,
		RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: name},
	})
}

// unusedAlone names the handwritten roles that a controller running alone does
// without, so that they cannot stand in for a marker it lacks. Runtime loading
// needs leader election.
func unusedAlone(withRuntime bool) []string {
	if withRuntime {
		return []string{metricsRole}
	}
	return []string{metricsRole, leaderElectionRole}
}

// copyBindings gives this run's account the operator's shipped roles that want
// accepts, apart from the withheld ones.
func (r *permissionRun) copyBindings(want func(role string) bool) {
	r.Helper()
	copied := 0
	for _, obj := range r.env.shipped {
		if !strings.HasSuffix(obj.GetKind(), "RoleBinding") {
			continue
		}
		subjects, _, _ := unstructured.NestedSlice(obj.Object, "subjects")
		role, _, _ := unstructured.NestedString(obj.Object, "roleRef", "name")
		if len(subjects) != 1 || subjects[0].(map[string]any)["name"] != operatorAccount || !want(role) || slices.Contains(r.withheld, role) {
			continue
		}
		binding := obj.DeepCopy()
		binding.SetName(r.account + "-" + obj.GetName())
		subjects[0].(map[string]any)["name"] = r.account
		if err := unstructured.SetNestedSlice(binding.Object, subjects, "subjects"); err != nil {
			r.Fatal(err)
		}
		r.env.create(r.T, binding)
		copied++
	}
	if copied == 0 {
		r.Fatal("found no operator bindings in config/rbac")
	}
}

// tokenFor returns a real token for an account, bound to pod if given.
func (r *permissionRun) tokenFor(namespace, account string, pod *corev1.Pod) string {
	r.Helper()
	request := &authenticationv1.TokenRequest{}
	if pod != nil {
		request.Spec.BoundObjectRef = &authenticationv1.BoundObjectReference{APIVersion: "v1", Kind: "Pod", Name: pod.Name, UID: pod.UID}
	}
	sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: account, Namespace: namespace}}
	if err := r.env.admin.SubResource("token").Create(r.ctx, sa, request); err != nil {
		r.Fatalf("request a token for %s: %v", account, err)
	}
	return request.Status.Token
}

func (r *permissionRun) options() Options {
	opts := DefaultOptions()
	opts.Namespace = permissionNamespace
	opts.LeaderElect = false
	opts.LeaderElectionID = r.name
	opts.HealthProbeBindAddress = "0"
	return opts
}

// start runs the operator through Run. With components it starts only those,
// wired by the production constructors; without, Run builds everything itself.
func (r *permissionRun) start(opts Options, components []string, withRuntime bool, scenarios []permissionScenario) {
	r.Helper()
	tokenPath := filepath.Join(r.TempDir(), "token")
	if err := os.WriteFile(tokenPath, []byte(r.token), 0o600); err != nil {
		r.Fatal(err)
	}
	// These package variables are why the runs cannot use t.Parallel. Two
	// operators on one API server would also act on each other's checks.
	previousPath, previousFactory := managerTokenPath, managerFactory
	r.Cleanup(func() { managerTokenPath, managerFactory = previousPath, previousFactory })
	managerTokenPath = tokenPath

	var wiring *runtimeWiring
	if withRuntime {
		opts.LeaderElect, opts.RuntimeLoading.Enabled = true, true
		var reason string
		if wiring, reason = newRuntimeWiring(opts); wiring == nil {
			r.Fatalf("runtime wiring unavailable: %s", reason)
		}
		wiring.session.grace = time.Second
	}
	managerFactory = func(cfg *rest.Config, o ctrl.Options) (ctrl.Manager, error) {
		// Controller names are unique per process, and every run reuses them.
		skip := true
		o.Controller.SkipNameValidation = &skip
		if wiring != nil {
			lock, err := wiring.leaderElectionLock(cfg)
			if err != nil {
				return nil, err
			}
			o.LeaderElectionResourceLockInterface = lock
		}
		mgr, err := previousFactory(cfg, o)
		if err != nil || components == nil || slices.Contains(components, "Sweeper") {
			return mgr, err
		}
		return withoutSweeper{mgr}, nil
	}

	var controllersFor func(ctrl.Manager) ([]Setupper, error)
	if components != nil {
		controllersFor = func(mgr ctrl.Manager) ([]Setupper, error) {
			all, err := defaultControllers(mgr, opts, wiring)
			if err != nil {
				return nil, err
			}
			named := map[string]Setupper{}
			for _, c := range all {
				named[componentName(c)] = c
			}
			if wiring != nil {
				r.wirings <- wiring
			}
			var kept []Setupper
			for _, name := range components {
				if name == "Sweeper" {
					continue
				}
				if named[name] == nil {
					return nil, fmt.Errorf("no controller named %s", name)
				}
				kept = append(kept, named[name])
			}
			return kept, nil
		}
	}
	for _, s := range scenarios {
		if s.seed != nil {
			s.seed(r)
		}
	}
	r.waitForRoles()
	r.auditStart = r.auditEnd()
	r.done = make(chan error, 1)
	go func() { r.done <- Run(r.ctx, r.cfg, opts, controllersFor) }()
	r.Cleanup(r.stop)
	go r.completeProbePods()
	for _, s := range scenarios {
		if s.drive != nil {
			s.drive(r)
		}
	}
}

// waitForRoles waits until the API server's authorizer has seen this run's
// bindings. It reads them through a watch, so a request made right after they
// are created can be refused.
func (r *permissionRun) waitForRoles() {
	r.Helper()
	var checks []authorizationv1.ResourceAttributes
	if !slices.Contains(r.withheld, metricsRole) {
		checks = append(checks, authorizationv1.ResourceAttributes{Verb: "create", Group: "authentication.k8s.io", Resource: "tokenreviews"})
	}
	if !slices.Contains(r.withheld, leaderElectionRole) {
		checks = append(checks, authorizationv1.ResourceAttributes{
			Verb: "get", Group: "coordination.k8s.io", Resource: "leases", Namespace: permissionNamespace,
		})
	}
	add := func(grants map[grant]bool, namespace string) {
		for g := range grants {
			resource, subresource, _ := strings.Cut(g.resource, "/")
			checks = append(checks, authorizationv1.ResourceAttributes{
				Verb: g.verb, Group: g.group, Resource: resource, Subresource: subresource, Namespace: namespace,
			})
		}
	}
	add(r.granted.cluster, "")
	add(r.granted.operatorNamespace, permissionNamespace)
	impersonators := 0
	for _, obj := range r.env.shipped {
		reader, ok := strings.CutPrefix(obj.GetName(), "addon-impersonator-")
		if !ok || obj.GetKind() != "Role" {
			continue
		}
		impersonators++
		if !slices.Contains(r.withheld, obj.GetName()) {
			checks = append(checks, authorizationv1.ResourceAttributes{
				Verb: "impersonate", Resource: "serviceaccounts", Name: "addon-" + reader, Namespace: permissionNamespace,
			})
		}
	}
	if want := len(BuiltInAdapters()); impersonators != want {
		r.Fatalf("found %d impersonation Roles, want %d", impersonators, want)
	}
	for _, check := range checks {
		r.waitAllowed(check)
	}
}

func (r *permissionRun) waitAllowed(check authorizationv1.ResourceAttributes) {
	r.Helper()
	self, err := client.New(r.cfg, client.Options{Scheme: r.env.admin.Scheme(), Mapper: r.env.admin.RESTMapper()})
	if err != nil {
		r.Fatal(err)
	}
	for deadline := time.Now().Add(caseWait); ; time.Sleep(50 * time.Millisecond) {
		review := &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &check}}
		if err := self.Create(r.ctx, review); err != nil {
			r.Fatalf("review own access: %v", err)
		}
		if review.Status.Allowed {
			return
		}
		if time.Now().After(deadline) {
			r.Fatalf("%s may not %s %s: %s", r.account, check.Verb, check.Resource, review.Status.Reason)
		}
	}
}

// withoutSweeper drops the probe-pod sweeper, which Run always adds and which
// has markers of its own.
type withoutSweeper struct{ ctrl.Manager }

func (m withoutSweeper) Add(runnable manager.Runnable) error {
	if _, ok := runnable.(*probe.Sweeper); ok {
		return nil
	}
	return m.Manager.Add(runnable)
}

// stop ends the run and reports whether the operator itself failed.
func (r *permissionRun) stop() {
	if r.stopped {
		return
	}
	r.stopped = true
	r.cancel()
	select {
	case err := <-r.done:
		if err != nil {
			r.Errorf("operator exited: %v", err)
		}
	case <-time.After(r.wait):
		r.Error("operator did not stop")
	}
}

// eventually polls until ok. It fails at once when a request is refused or the
// operator exits, because neither recovers.
func (r *permissionRun) eventually(what string, ok func() bool) {
	r.Helper()
	for deadline := time.Now().Add(r.wait); !ok(); time.Sleep(200 * time.Millisecond) {
		r.requireNoneRefused()
		select {
		case err := <-r.done:
			r.done <- err
			r.Fatalf("operator exited while waiting for %s: %v", what, err)
		default:
		}
		if time.Now().After(deadline) {
			r.Fatalf("timed out waiting for %s", what)
		}
	}
}

func (r *permissionRun) requireNoneRefused() {
	r.Helper()
	if r.refusalError() == nil {
		return
	}
	// Other controllers are about to be refused as well; report them together.
	time.Sleep(3 * time.Second)
	r.Fatal(r.refusalError())
}

// refusalError describes every refused request and how to allow it, or returns
// nil when there is none.
func (r *permissionRun) refusalError() error {
	r.Helper()
	refused := r.audit().refused
	if len(refused) == 0 {
		return nil
	}
	where := "the source file that makes the request"
	if len(r.files) > 0 {
		where = "one of internal/" + strings.Join(r.files, ", internal/")
	}
	return fmt.Errorf(`the API server refused requests these permissions do not cover:
%s
For a request the controller needs, add a +kubebuilder:rbac marker to %s, then run "task manifests".
For a request made as a reader account, extend RBACRules in its adapter, then run "task gen:addon-rbac"`,
		strings.Join(refused, "\n"), where)
}

// requireComplete waits until every grant was requested, apart from the excused
// ones, then stops the operator and requires that nothing was refused.
func (r *permissionRun) requireComplete(grants permissions, excused map[string]string) {
	r.Helper()
	missing := func() []string { return unexplained(grants, r.audit().requested, excused) }
	for deadline := time.Now().Add(r.wait); len(missing()) > 0 && time.Now().Before(deadline); {
		r.requireNoneRefused()
		time.Sleep(200 * time.Millisecond)
	}
	if m := missing(); len(m) > 0 {
		r.Errorf("declared but never requested; extend the scenario, or explain it in the case's excused:\n%s", strings.Join(m, "\n"))
	}
	// Stopping makes requests too.
	r.stop()
	r.requireNoneRefused()
}

// requireRequested waits for requests a scenario must cause after the log
// position from. requireComplete sees only that a grant was used at all: in the
// whole-operator run another scenario can use it, so these name the object.
func (r *permissionRun) requireRequested(from int64, wants ...auditRequest) {
	r.Helper()
	for _, want := range wants {
		r.eventually("the request "+want.String(), func() bool { return r.auditFrom(from).has(want) })
	}
}
