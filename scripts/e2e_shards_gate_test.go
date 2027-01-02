/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package scripts

import (
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/skaphos/fathom/test/utils"
)

// TestE2EShardPlannerKnowsEveryOptInAddon pins scripts/e2e-shards.sh's
// OPT_IN_SHARDS list to OptInAddons() in test/utils (skaphos/fathom#178).
// The suite's E2E_ADDONS contract and the CI shard planner must agree on the
// opt-in addon set: an addon known only to Go would never get a CI shard (its
// e2e specs would silently stop running on PRs), and a shard known only to
// the script would spin up a kind cluster whose E2E_ADDONS value the suite
// rejects. Adding an opt-in adapter therefore has to touch both lists — this
// guard turns forgetting one of them into a unit-test failure.
func TestE2EShardPlannerKnowsEveryOptInAddon(t *testing.T) {
	const script = "e2e-shards.sh"
	data, err := os.ReadFile(script)
	if err != nil {
		t.Fatalf("read %s: %v", script, err)
	}

	m := regexp.MustCompile(`(?m)^OPT_IN_SHARDS="([^"]*)"$`).FindStringSubmatch(string(data))
	if m == nil {
		t.Fatalf("%s: OPT_IN_SHARDS=\"...\" assignment not found", script)
	}
	got := strings.Fields(m[1])
	want := utils.OptInAddons()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s OPT_IN_SHARDS = %v, test/utils OptInAddons() = %v; keep them identical",
			script, got, want)
	}
}

// TestE2EShardPlannerClassifiesPaths pins the planner's per-path routing for
// the paths whose shard is a deliberate choice rather than the fail-open
// default. A typo in one of these case patterns would not fail loudly: the
// path would fall through to the full matrix (expensive) or, worse, to a
// shard that never runs its specs. Each row is one `--classify` invocation.
// The full matrix includes the lifecycle shard, and the suite accepts its
// name as an E2E_ADDONS value.
func TestE2EShardPlannerIncludesTheLifecycleShard(t *testing.T) {
	out, err := exec.Command("bash", "e2e-shards.sh").Output()
	if err != nil {
		t.Fatalf("e2e-shards.sh: %v", err)
	}
	if !strings.Contains(string(out), `"lifecycle"`) {
		t.Errorf("full matrix %s lacks the lifecycle shard", out)
	}
	sel, err := utils.ParseAddonSelection("lifecycle")
	if err != nil || !sel.Lifecycle() {
		t.Errorf("E2E_ADDONS=lifecycle: %v (lifecycle=%v)", err, sel.Lifecycle())
	}
}

func TestE2EShardPlannerClassifiesPaths(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		// DNSCheck is core-tier: its specs and sample route to the core shard.
		{path: "test/e2e/dnscheck_test.go", want: "core"},
		{path: "test/e2e/dnscheck_resolution_test.go", want: "core"},
		{path: "test/e2e/dnscheck_aggregation_test.go", want: "core"},
		{path: "test/e2e/dnscheck_restricted_test.go", want: "core"},
		{path: "config/samples/fathom_v1_dnscheck.yaml", want: "core"},
		// Its reconciler is shared surface and must still fan out.
		{path: "internal/controller/dnscheck_controller.go", want: "all"},
		// Anchors on either side of the DNSCheck rows.
		{path: "test/e2e/externaldns_test.go", want: "external-dns"},
		{path: "test/e2e/coredns_test.go", want: "core"},
		{path: "internal/adapter/declarative/velero.go", want: "velero"},
		{path: "test/e2e/velero_test.go", want: "velero"},
		{path: "config/samples/fathom_v1_addoncheck_velero.yaml", want: "velero"},
		{path: "config/rbac/addons/addon-velero.yaml", want: "velero"},
		// Evaluators are shared surface even when one adapter uses them.
		{path: "internal/adapter/declarative/scheduledrun.go", want: "all"},
		// The Prometheus Operator adapter is not the kube-state-metrics adapter,
		// nor the chart's own ServiceMonitor and PrometheusRule support.
		{path: "internal/adapter/declarative/prometheusoperator.go", want: "prometheus-operator"},
		{path: "test/e2e/prometheusoperator_test.go", want: "prometheus-operator"},
		{path: "config/samples/fathom_v1_addoncheck_prometheus_operator.yaml", want: "prometheus-operator"},
		{path: "internal/adapter/kubestatemetrics/adapter.go", want: "kube-state-metrics"},
		{path: "config/components/prometheus-rule/prometheusrule.yaml", want: "all"},
		{path: "docs/guides/dns-checks.md", want: ""},
		{path: "scripts/e2e-shards.sh", want: "all"},
		// The fathomctl lifecycle shard owns its spec and fixtures; the verbs
		// and the embedded chart are shared surface.
		{path: "test/e2e/fathomctl_lifecycle_test.go", want: "lifecycle"},
		{path: "test/e2e/fixtures/lifecycle/older-crds/fathom.skaphos.io_dnschecks.yaml", want: "lifecycle"},
		{path: "internal/cli/install.go", want: "all"},
		{path: "deploy/helm/fathom-operator/upgrade-path.yaml", want: "all"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			out, err := exec.Command("bash", "e2e-shards.sh", "--classify", tc.path).Output()
			if err != nil {
				t.Fatalf("e2e-shards.sh --classify %s: %v", tc.path, err)
			}
			if got := strings.TrimSpace(string(out)); got != tc.want {
				t.Errorf("shard for %s = %q, want %q", tc.path, got, tc.want)
			}
		})
	}
}
