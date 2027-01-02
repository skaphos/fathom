/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package cli

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	"github.com/skaphos/fathom/internal/healthreport"
)

func report(ns, source, name string, age time.Duration, result fathomv1.HealthReportResult, checks ...fathomv1.HealthReportCheck) *fathomv1.HealthReport {
	return &fathomv1.HealthReport{
		ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: ns,
			Labels: map[string]string{fathomv1.LabelHealthReportSourceKind: "AddonCheck", fathomv1.LabelHealthReportSourceName: source},
		},
		Spec: fathomv1.HealthReportSpec{
			SourceRef:   fathomv1.HealthReportTargetRef{Kind: "AddonCheck", Name: source},
			Result:      result,
			ObservedAt:  metav1.NewTime(time.Now().Add(-age)),
			Checks:      checks,
			AdapterName: "coredns", AdapterVersion: "1.0.0",
		},
	}
}

func check(family, target string, result fathomv1.HealthReportResult, summary string) fathomv1.HealthReportCheck {
	return fathomv1.HealthReportCheck{Family: family, Result: result, Summary: summary,
		TargetRef: fathomv1.HealthReportTargetRef{Kind: "Deployment", Namespace: "kube-system", Name: target}}
}

// reportFixtures is five reports for coredns in shuffled creation order, one
// for another check, so ordering and label filtering are both exercised.
func reportFixtures() []client.Object {
	pass := check("system_health", "coredns", "Pass", "available")
	fail := check("system_health", "coredns", "Fail", "0 of 2 replicas available")
	dnsPass := check("dns_resolution", "kubernetes.default", "Pass", "resolved")
	return []client.Object{
		report("team-a", "coredns", "r3", 3*time.Hour, "Fail", fail, dnsPass),
		report("team-a", "coredns", "r1", 30*24*time.Hour, "Pass", pass, dnsPass),
		report("team-a", "coredns", "r5", 10*time.Minute, "Pass", pass, dnsPass),
		report("team-a", "coredns", "r2", 5*24*time.Hour, "Pass", pass, check("dns_resolution", "kubernetes.default", "Warn", "slow")),
		report("team-a", "coredns", "r4", 2*time.Hour, "Fail", fail, dnsPass),
		report("team-a", "other", "o1", time.Hour, "Pass", pass),
	}
}

func TestReports_ListsNewestFirstWithChanges(t *testing.T) {
	f, _ := fakeFactory(t, append(reportFixtures(), addonCheck("team-a", "coredns"))...)
	out, _, err := execVerb(f, "reports", "addoncheck/coredns")
	if err != nil {
		t.Fatalf("reports: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 6 {
		t.Fatalf("expected header + 5 rows, got:\n%s", out)
	}
	wantOrder := []string{"r5", "r4", "r3", "r2", "r1"}
	wantChange := []string{"Fail→Pass", "unchanged", "Pass→Fail", "1 check(s) changed", "first"}
	for i, name := range wantOrder {
		if !strings.HasPrefix(lines[i+1], name+" ") {
			t.Errorf("row %d = %q, want %s", i+1, lines[i+1], name)
		}
		if !strings.Contains(lines[i+1], wantChange[i]) {
			t.Errorf("row %s should say %q: %q", name, wantChange[i], lines[i+1])
		}
	}
	if strings.Contains(out, "o1") {
		t.Errorf("reports for another check leaked in:\n%s", out)
	}
	if !strings.Contains(out, "system_health: 0 of 2 replicas available") || !strings.Contains(out, "2 check(s) Pass") {
		t.Errorf("derived summaries missing:\n%s", out)
	}
}

func TestReports_LimitSinceAndReport(t *testing.T) {
	f, _ := fakeFactory(t, append(reportFixtures(), addonCheck("team-a", "coredns"))...)

	out, _, err := execVerb(f, "reports", "addoncheck/coredns", "--limit", "2")
	if err != nil || strings.Count(out, "\n") != 3 || !strings.Contains(out, "r5") || !strings.Contains(out, "r4") || strings.Contains(out, "r3") {
		t.Fatalf("--limit 2: err=%v\n%s", err, out)
	}
	// The change column is computed over the full history, so the last shown
	// row still compares to the older, hidden report.
	if !strings.Contains(out, "unchanged") {
		t.Fatalf("change column must see beyond --limit:\n%s", out)
	}

	out, _, err = execVerb(f, "reports", "addoncheck/coredns", "--since", "4h")
	if err != nil || strings.Contains(out, "r2") || !strings.Contains(out, "r3") {
		t.Fatalf("--since 4h: err=%v\n%s", err, out)
	}
	out, _, err = execVerb(f, "reports", "addoncheck/coredns", "--since", "1m")
	if err != nil || !strings.Contains(out, "No reports for addoncheck/team-a/coredns within the last 1m0s (5 older).") {
		t.Fatalf("--since with nothing recent: err=%v\n%s", err, out)
	}
	if _, _, err := execVerb(f, "reports", "addoncheck/coredns", "--limit", "0"); err == nil || !strings.Contains(err.Error(), "--limit must be at least 1") {
		t.Fatalf("limit 0 error = %v", err)
	}

	out, _, err = execVerb(f, "reports", "addoncheck/coredns", "--report", "r3")
	if err != nil {
		t.Fatalf("--report: %v", err)
	}
	for _, want := range []string{"Name: r3", "Source: AddonCheck/coredns", "Result: Fail", "Adapter: coredns 1.0.0", "Checks:", "system_health", "Deployment/coredns", "0 of 2 replicas available", "dns_resolution"} {
		if !strings.Contains(squash(out), want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if _, _, err := execVerb(f, "reports", "addoncheck/coredns", "--report", "nope"); err == nil || !strings.Contains(err.Error(), `HealthReport "nope" not found in namespace team-a`) {
		t.Fatalf("--report not found error = %v", err)
	}
	// o1 exists in the namespace but belongs to another check.
	if _, _, err := execVerb(f, "reports", "addoncheck/coredns", "--report", "o1"); err == nil || !strings.Contains(err.Error(), `belongs to addoncheck/other, not addoncheck/team-a/coredns`) {
		t.Fatalf("--report of another check's report must be refused: %v", err)
	}
	// -A cannot address a single namespaced check unless the namespace is inline.
	if _, _, err := execVerb(f, "reports", "addoncheck/coredns", "-A"); err == nil || !strings.Contains(err.Error(), "needs a namespace") {
		t.Fatalf("-A with a bare target must ask for a namespace: %v", err)
	}
	out, _, err = execVerb(f, "reports", "addoncheck/team-a/coredns", "-A", "--limit", "1")
	if err != nil || !strings.Contains(out, "r5") {
		t.Fatalf("inline namespace under -A: err=%v\n%s", err, out)
	}
}

func TestReports_DerivedKindsAndEmpty(t *testing.T) {
	ch := &fathomv1.ClusterHealth{
		ObjectMeta: metav1.ObjectMeta{Name: "prod"},
		Status:     fathomv1.ClusterHealthStatus{Children: []fathomv1.ClusterHealthChildSummary{{Namespace: "team-a", Name: "web"}}},
	}
	orphan := healthCheckFor("team-a", "orphan", "Pod", "x")
	f, _ := fakeFactory(t, append(reportFixtures(), addonCheck("team-a", "coredns"), addonCheck("team-a", "quiet"),
		healthCheckFor("team-a", "web", "AddonCheck", "coredns"), orphan, ch)...)

	out, errOut, err := execVerb(f, "reports", "hc/web")
	if err != nil {
		t.Fatalf("reports hc: %v", err)
	}
	if !strings.Contains(errOut, "Showing reports for addoncheck/team-a/coredns (the source behind healthcheck/team-a/web)") {
		t.Fatalf("redirect notice missing:\n%s", errOut)
	}
	if !strings.Contains(out, "r5") {
		t.Fatalf("source history not shown:\n%s", out)
	}
	if _, _, err := execVerb(f, "reports", "hc/orphan"); err == nil || !strings.Contains(err.Error(), "unsupported kind") {
		t.Fatalf("unsupported source error = %v", err)
	}
	if _, _, err := execVerb(f, "reports", "clusterhealth/prod"); err == nil || !strings.Contains(err.Error(), "has no reports of its own") || !strings.Contains(err.Error(), "addoncheck/team-a/coredns") {
		t.Fatalf("clusterhealth error = %v", err)
	}

	out, _, err = execVerb(f, "reports", "addoncheck/quiet")
	if err != nil || strings.TrimSpace(out) != "No reports yet for addoncheck/team-a/quiet." {
		t.Fatalf("empty history: err=%v\n%s", err, out)
	}
}

func TestReports_HelpAndStructured(t *testing.T) {
	f, _ := fakeFactory(t, append(reportFixtures(), addonCheck("team-a", "coredns"))...)
	out, _, err := execVerb(f, "reports", "--help")
	if err != nil || !strings.Contains(out, "written when a verdict changes, not on every interval") {
		t.Fatalf("help must explain change-only persistence: err=%v\n%s", err, out)
	}

	out, _, err = execVerb(f, "reports", "addoncheck/coredns", "-o", "json", "--limit", "3")
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Kind  string `json:"kind"`
		Items []struct {
			Kind     string `json:"kind"`
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if list.Kind != "List" || len(list.Items) != 3 || list.Items[0].Kind != "HealthReport" || list.Items[0].Metadata.Name != "r5" {
		t.Fatalf("unexpected list: %+v", list)
	}
	out, _, err = execVerb(f, "reports", "addoncheck/coredns", "--report", "r1", "-o", "yaml")
	if err != nil || !strings.Contains(out, "kind: HealthReport") || !strings.Contains(out, "name: r1") {
		t.Fatalf("yaml report: err=%v\n%s", err, out)
	}
}

func TestReportChange(t *testing.T) {
	a := report("ns", "s", "a", 0, "Pass", check("f", "t1", "Pass", ""), check("f", "t2", "Pass", ""))
	b := report("ns", "s", "b", 0, "Pass", check("f", "t1", "Pass", ""), check("f", "t2", "Warn", ""))
	c := report("ns", "s", "c", 0, "Pass", check("f", "t1", "Pass", ""))
	d := report("ns", "s", "d", 0, "Fail", check("f", "t1", "Fail", ""))
	tests := []struct {
		newer, older *fathomv1.HealthReport
		want         string
	}{
		{a, nil, "first"}, {a, a, "unchanged"}, {b, a, "1 check(s) changed"}, {c, a, "1 check(s) changed"}, {a, c, "1 check(s) changed"}, {d, a, "Pass→Fail"},
	}
	for i, tt := range tests {
		if got := reportChange(tt.newer, tt.older); got != tt.want {
			t.Errorf("case %d: %q, want %q", i, got, tt.want)
		}
	}
	if got := reportSummary(report("ns", "s", "e", 0, "Warn", check("f", "t", "Warn", ""))); got != "f: Warn" {
		t.Errorf("summary without check summary = %q", got)
	}
	if got := reportSummary(&fathomv1.HealthReport{Spec: fathomv1.HealthReportSpec{Result: "Fail"}}); got != fmt.Sprintf("0 check(s) %s", "Fail") {
		t.Errorf("summary with no checks = %q", got)
	}
}

// TestChangedCheckCountKeysPerItem pins that report history compares the
// node-scoped kinds per item: two checks for one node share family and target
// and differ only in their type/path details, and a change in the first must
// not be masked by an unchanged second.
func TestChangedCheckCountKeysPerItem(t *testing.T) {
	t.Parallel()
	node := fathomv1.HealthReportTargetRef{APIVersion: "v1", Kind: "Node", Name: "node-a"}
	mk := func(disk, inode fathomv1.HealthReportResult) *fathomv1.HealthReport {
		return &fathomv1.HealthReport{Spec: fathomv1.HealthReportSpec{Checks: []fathomv1.HealthReportCheck{
			{Family: "node_health", TargetRef: node, Result: disk, Details: map[string]string{"type": "DiskHeadroom", "path": "/var/lib/kubelet"}},
			{Family: "node_health", TargetRef: node, Result: inode, Details: map[string]string{"type": "InodeHeadroom", "path": "/var/lib/kubelet"}},
		}}}
	}
	older := mk(fathomv1.HealthReportResultPass, fathomv1.HealthReportResultPass)
	newer := mk(fathomv1.HealthReportResultFail, fathomv1.HealthReportResultPass)
	if got := changedCheckCount(newer, older); got != 1 {
		t.Fatalf("changed checks = %d, want 1 (DiskHeadroom changed, InodeHeadroom did not)", got)
	}
	if got := changedCheckCount(older, older); got != 0 {
		t.Fatalf("identical reports = %d changes, want 0", got)
	}
}

// Results about one target that differ only in what was checked are counted
// separately: the first of each pair changes and the last does not.
func TestChangedCheckCount_DistinguishesResultsOnOneTarget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, family, kind, detail, changed, unchanged string
		// shared details are the same on both results.
		shared map[string]string
	}{
		{name: "Gateway conditions", family: "gateway_status", kind: "Gateway",
			detail: "conditionType", changed: "Accepted", unchanged: "Programmed"},
		{name: "Application fields", family: "sync_health", kind: "Application",
			detail: "field", changed: "status.sync.status", unchanged: "status.health.status"},
		{name: "DNS record types", family: "dns", kind: "DNSName", shared: map[string]string{"resolver": "cluster"},
			detail: "recordType", changed: "AAAA", unchanged: "A"},
		{name: "DNS vantage points", family: "dns", kind: "DNSName", shared: map[string]string{"recordType": "A"},
			detail: "resolver", changed: "corporate", unchanged: "cluster"},
		{name: "certificates in one kubeconfig", family: "node_certificates", kind: "Node", shared: map[string]string{"path": "/etc/kubernetes/admin.conf"},
			detail: "source", changed: "kubeconfig:client:admin", unchanged: "kubeconfig:ca:kubernetes"},
		{name: "annotations of one object", family: "reboot_state", kind: "DaemonSet",
			detail: "annotation", changed: "example.com/lock", unchanged: "example.com/pending"},
		{name: "keys of one ConfigMap", family: "policy_validity", kind: "ConfigMap",
			detail: "key", changed: "policy.yaml", unchanged: "overrides.yaml"},
		{name: "pod projections", family: "projection_sanity", kind: "Pod",
			detail: "selector", changed: "a=true", unchanged: "b=true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mk := func(first fathomv1.HealthReportResult) *fathomv1.HealthReport {
				one := func(result fathomv1.HealthReportResult, value string) fathomv1.HealthReportCheck {
					details := map[string]string{tc.detail: value}
					maps.Copy(details, tc.shared)
					return fathomv1.HealthReportCheck{Family: tc.family, Result: result, Details: details,
						TargetRef: fathomv1.HealthReportTargetRef{Kind: tc.kind, Namespace: "apps", Name: "public"}}
				}
				return &fathomv1.HealthReport{Spec: fathomv1.HealthReportSpec{Checks: []fathomv1.HealthReportCheck{
					one(first, tc.changed), one(fathomv1.HealthReportResultFail, tc.unchanged),
				}}}
			}
			older, newer := mk(fathomv1.HealthReportResultPass), mk(fathomv1.HealthReportResultFail)
			if got := changedCheckCount(newer, older); got != 1 {
				t.Fatalf("changed checks = %d, want 1 (%s changed, %s did not)", got, tc.changed, tc.unchanged)
			}
			if got := changedCheckCount(older, older); got != 0 {
				t.Fatalf("identical reports = %d changes, want 0", got)
			}
		})
	}
}

// storedCheck is one check as a report stores it.
func storedCheck(family, kind, name string, result fathomv1.HealthReportResult, details map[string]string) fathomv1.HealthReportCheck {
	return fathomv1.HealthReportCheck{Family: family, Result: result, Details: details,
		TargetRef: fathomv1.HealthReportTargetRef{Kind: kind, Name: name}}
}

// One check must be recognised as itself although the two reports describe it
// differently: because a certificate file gained or lost a certificate, because
// several definition checks score one thing, or because the older report was
// written by a release that left a detail out. Every case is compared in both
// directions.
func TestChangedCheckCount_RecognisesTheSameCheck(t *testing.T) {
	t.Parallel()
	const pass, fail, errored = fathomv1.HealthReportResultPass, fathomv1.HealthReportResultFail, fathomv1.HealthReportResultError
	cert := func(path, source string, result fathomv1.HealthReportResult) fathomv1.HealthReportCheck {
		return storedCheck("node_certificates", "Node", "n", result, map[string]string{"path": path, "source": source})
	}
	lookup := func(result fathomv1.HealthReportResult, details map[string]string) fathomv1.HealthReportCheck {
		return storedCheck("dns_resolution", "DNSName", "kubernetes.default", result, details)
	}
	condition := func(result fathomv1.HealthReportResult, conditionType string) fathomv1.HealthReportCheck {
		c := storedCheck("api_availability", "APIService", "v1beta1.metrics.k8s.io", result, map[string]string{"conditionType": conditionType})
		if conditionType == "" {
			c.Details, c.Summary = nil, "failed to read APIService v1beta1.metrics.k8s.io: unavailable"
		}
		return c
	}
	workload := func(result fathomv1.HealthReportResult) fathomv1.HealthReportCheck {
		return storedCheck("api_availability", "APIService", "v1beta1.metrics.k8s.io", result, map[string]string{"component": "metrics"})
	}
	inGroup := func(apiVersion string, result fathomv1.HealthReportResult) fathomv1.HealthReportCheck {
		c := storedCheck("health", "Widget", "w", result, nil)
		c.TargetRef.APIVersion = apiVersion
		return c
	}
	type rows = []fathomv1.HealthReportCheck

	for _, tc := range []struct {
		name string
		a, b rows
		want int
	}{
		{"bundle grows from one certificate",
			rows{cert("/a.crt", "file", pass)}, rows{cert("/a.crt", "file#0", pass), cert("/a.crt", "file#1", pass)}, 1},
		{"bundle grows from two certificates",
			rows{cert("/a.crt", "file#0", pass), cert("/a.crt", "file#1", pass)},
			rows{cert("/a.crt", "file#0", pass), cert("/a.crt", "file#1", pass), cert("/a.crt", "file#2", pass)}, 1},
		{"bundle in a directory grows",
			rows{cert("/d/a.crt", "dir:a.crt", pass)}, rows{cert("/d/a.crt", "dir:a.crt#0", pass), cert("/d/a.crt", "dir:a.crt#1", pass)}, 1},
		{"kubeconfig chain grows beside an unchanged CA",
			rows{cert("/k.conf", "kubeconfig:client:a", pass), cert("/k.conf", "kubeconfig:ca:a", pass)},
			rows{cert("/k.conf", "kubeconfig:client:a#0", pass), cert("/k.conf", "kubeconfig:client:a#1", pass), cert("/k.conf", "kubeconfig:ca:a", pass)}, 1},
		{"first certificate of a grown bundle also changed",
			rows{cert("/a.crt", "file", pass)}, rows{cert("/a.crt", "file#0", fail), cert("/a.crt", "file#1", pass)}, 2},

		{"two definition checks on one condition, second changes",
			rows{condition(pass, "Ready"), condition(fail, "Ready")}, rows{condition(pass, "Ready"), condition(pass, "Ready")}, 1},
		{"two definition checks on one condition, first changes",
			rows{condition(pass, "Ready"), condition(fail, "Ready")}, rows{condition(fail, "Ready"), condition(fail, "Ready")}, 1},
		{"two definition checks on one condition, both change",
			rows{condition(pass, "Ready"), condition(fail, "Ready")}, rows{condition(fail, "Ready"), condition(pass, "Ready")}, 2},
		{"one of two definition checks is removed",
			rows{condition(pass, "Ready"), condition(pass, "Ready")}, rows{condition(pass, "Ready")}, 1},

		{"stored lookup without a record type, changed",
			rows{lookup(errored, map[string]string{"target": "kubernetes.default"})}, rows{lookup(pass, map[string]string{"recordType": "Host"})}, 1},
		{"stored lookup without a record type, unchanged",
			rows{lookup(errored, nil)}, rows{lookup(errored, map[string]string{"recordType": "Host"})}, 0},
		{"stored condition without its type, changed", rows{condition(errored, "")}, rows{condition(pass, "Available")}, 1},
		{"stored condition without its type, unchanged", rows{condition(errored, "")}, rows{condition(errored, "Available")}, 0},
		{"stored condition without its type beside another",
			rows{condition(pass, "Available"), condition(errored, "")}, rows{condition(pass, "Available"), condition(errored, "Ready")}, 0},
		{"stored unreachable kubeconfig", rows{cert("/k.conf", "file", errored)}, rows{cert("/k.conf", "kubeconfig", errored)}, 0},

		{"kubeconfig user named like an index gains a certificate",
			rows{cert("/k.conf", "kubeconfig:client:admin#0", pass)},
			rows{cert("/k.conf", "kubeconfig:client:admin#0#0", pass), cert("/k.conf", "kubeconfig:client:admin#0#1", pass)}, 1},
		{"stored condition beside a workload on the same target, both change",
			rows{condition(errored, ""), workload(pass)}, rows{condition(pass, "Available"), workload(errored)}, 2},
		{"stored condition beside a workload on the same target, neither changes",
			rows{condition(errored, ""), workload(pass)}, rows{condition(errored, "Available"), workload(pass)}, 0},
		{"stored condition beside a failing workload on the same target",
			rows{condition(errored, ""), workload(errored)}, rows{condition(pass, "Available"), workload(errored)}, 1},
		{"two stored conditions, one recovers",
			rows{condition(errored, ""), condition(errored, "")}, rows{condition(errored, "Ready"), condition(pass, "Available")}, 1},
		{"one of two checks on one condition lost its type, both change",
			rows{condition(errored, ""), condition(pass, "Ready")}, rows{condition(pass, "Ready"), condition(errored, "Ready")}, 2},
		{"more conditions than stored ones cannot be matched",
			rows{condition(errored, "")}, rows{condition(errored, "Ready"), condition(errored, "Available")}, 3},
		{"a detail containing the separator", rows{cert("a|b", "c", pass)}, rows{cert("a", "b|c", pass)}, 2},
		{"a detail containing quotes and commas", rows{cert(`a","b`, "c", pass)}, rows{cert("a", `b","c`, pass)}, 2},
		{"same kind and name in another API group",
			rows{inGroup("one.example/v1", pass), inGroup("two.example/v1", fail)}, rows{inGroup("two.example/v1", fail)}, 1},
		{"same object at another API version", rows{inGroup("one.example/v1beta1", pass)}, rows{inGroup("one.example/v1", pass)}, 0},

		{"different record types are different checks",
			rows{lookup(pass, map[string]string{"recordType": "A", "resolver": "cluster"})},
			rows{lookup(pass, map[string]string{"recordType": "AAAA", "resolver": "cluster"})}, 2},
		{"different conditions are different checks", rows{condition(pass, "Ready")}, rows{condition(pass, "Available")}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a := &fathomv1.HealthReport{Spec: fathomv1.HealthReportSpec{Checks: tc.a}}
			b := &fathomv1.HealthReport{Spec: fathomv1.HealthReportSpec{Checks: tc.b}}
			if got := changedCheckCount(b, a); got != tc.want {
				t.Errorf("a to b: changed checks = %d, want %d", got, tc.want)
			}
			if got := changedCheckCount(a, b); got != tc.want {
				t.Errorf("b to a: changed checks = %d, want %d", got, tc.want)
			}
		})
	}
}

// A report whose check was deleted stays listable under the check's name and
// is marked as retained with the deletion time; the full view prints the
// source UID (spec 014, contracts/retention.md).
func TestReports_MarksRetainedReports(t *testing.T) {
	retained := report("team-a", "coredns", "coredns-old", 3*time.Hour, fathomv1.HealthReportResultPass)
	retained.Labels[fathomv1.LabelHealthReportSourceUID] = "old-uid"
	retained.Annotations = map[string]string{fathomv1.AnnotationHealthReportSourceDeletedAt: time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)}
	live := report("team-a", "coredns", "coredns-new", time.Hour, fathomv1.HealthReportResultPass)
	live.Labels[fathomv1.LabelHealthReportSourceUID] = "new-uid"
	f, _ := fakeFactory(t, addonCheck("team-a", "coredns"), retained, live)

	out, _, err := execVerb(f, "reports", "addoncheck/coredns")
	if err != nil {
		t.Fatalf("reports: %v", err)
	}
	if !strings.Contains(out, "RETENTION") {
		t.Fatalf("table lacks the retention column:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "coredns-old"):
			if !strings.Contains(line, "retained (check deleted") {
				t.Errorf("retained report not marked: %q", line)
			}
		case strings.HasPrefix(line, "coredns-new"):
			if strings.Contains(line, "retained") {
				t.Errorf("live report marked as retained: %q", line)
			}
		}
	}

	out, _, err = execVerb(f, "reports", "addoncheck/coredns", "--report", "coredns-old")
	if err != nil {
		t.Fatalf("reports --report: %v", err)
	}
	for _, want := range []string{"Source UID", "old-uid", "Retention", "retained (check deleted"} {
		if !strings.Contains(out, want) {
			t.Errorf("full view lacks %q:\n%s", want, out)
		}
	}
}

// A recreated check's history is listed alongside its predecessor's, but its
// first report is "first", not a transition from the predecessor's verdict.
func TestReports_ChangeStaysWithinOneCheckInstance(t *testing.T) {
	withUID := func(r *fathomv1.HealthReport, uid string) *fathomv1.HealthReport {
		r.Labels[fathomv1.LabelHealthReportSourceUID] = uid
		return r
	}
	pass := check("system_health", "coredns", "Pass", "available")
	fail := check("system_health", "coredns", "Fail", "0 of 2 replicas available")
	f, _ := fakeFactory(t, addonCheck("team-a", "coredns"),
		withUID(report("team-a", "coredns", "old-1", 4*time.Hour, "Pass", pass), "old-uid"),
		withUID(report("team-a", "coredns", "old-2", 3*time.Hour, "Pass", pass), "old-uid"),
		withUID(report("team-a", "coredns", "new-1", 2*time.Hour, "Fail", fail), "new-uid"),
		withUID(report("team-a", "coredns", "new-2", time.Hour, "Pass", pass), "new-uid"),
	)
	out, _, err := execVerb(f, "reports", "addoncheck/coredns")
	if err != nil {
		t.Fatalf("reports: %v", err)
	}
	want := map[string]string{"new-2": "Fail→Pass", "new-1": "first", "old-2": "unchanged", "old-1": "first"}
	seen := 0
	for _, line := range strings.Split(out, "\n") {
		name, _, _ := strings.Cut(line, " ")
		change, ok := want[name]
		if !ok {
			continue
		}
		seen++
		if !strings.Contains(line, change) || (change == "first" && strings.Contains(line, "→")) {
			t.Errorf("row %s should say %q: %q", name, change, line)
		}
	}
	if seen != len(want) {
		t.Fatalf("expected %d rows, saw %d:\n%s", len(want), seen, out)
	}
}

// A report that did not fit in one object must never read as complete, or as
// unchanged from another one.
func TestReports_Truncated(t *testing.T) {
	truncated := func(r *fathomv1.HealthReport, observed, omitted int32) *fathomv1.HealthReport {
		r.Spec.Truncation = &fathomv1.HealthReportTruncation{ObservedChecks: observed, OmittedChecks: omitted, ShortenedChecks: 1,
			OmittedByResult: []fathomv1.HealthReportResultCount{{Result: "Warn", Count: 1}, {Result: "Pass", Count: omitted - 1}}}
		return r
	}
	a, b := check("f", "a", "Warn", "slow"), check("f", "b", "Warn", "slow")
	f, _ := fakeFactory(t, addonCheck("team-a", "coredns"),
		report("team-a", "coredns", "r1", 5*time.Hour, "Warn", a, b),
		truncated(report("team-a", "coredns", "r2", 4*time.Hour, "Warn", a), 5000, 4999),
		truncated(report("team-a", "coredns", "r3", 3*time.Hour, "Warn", check("f", "a", "Pass", "ok"), b), 5000, 4998),
		truncated(report("team-a", "coredns", "r4", 2*time.Hour, "Pass", check("f", "a", "Pass", "ok")), 5000, 4999),
		// Two results with one identity: which one is missing cannot be told.
		report("team-a", "coredns", "r5", 1*time.Hour, "Pass", check("f", "a", "Warn", "x"), check("f", "a", "Pass", "ok")))
	out, _, err := execVerb(f, "reports", "addoncheck/coredns")
	if err != nil {
		t.Fatalf("reports: %v", err)
	}
	for name, want := range map[string]string{
		"r1": "first",
		"r2": "unknown, results omitted",
		"r3": "at least 1 check(s) changed",
		"r4": "5000 check(s) Pass",
		"r5": "unknown, results omitted",
	} {
		found := false
		for _, line := range strings.Split(out, "\n") {
			found = found || strings.HasPrefix(line, name+" ") && strings.Contains(line, want)
		}
		if !found {
			t.Errorf("row %s should say %q:\n%s", name, want, out)
		}
	}

	out, _, err = execVerb(f, "reports", "addoncheck/coredns", "--report", "r2")
	if want := "1 of 5000 results stored, the report would be too large; left out: 1 Warn, 4998 Pass; 1 with shortened text"; err != nil || !strings.Contains(out, want) {
		t.Errorf("--report: %v, want %q in\n%s", err, want, out)
	}
	out, _, _ = execVerb(f, "reports", "addoncheck/coredns", "--report", "r1")
	if strings.Contains(out, "Incomplete") {
		t.Errorf("a complete report is marked incomplete:\n%s", out)
	}
}

// Shortened texts do not make a report incomparable, unless they identify a result.
func TestReports_Shortened(t *testing.T) {
	typed := func(conditionType string, result fathomv1.HealthReportResult) fathomv1.HealthReportCheck {
		c := check("f", "a", result, "text"+healthreport.ShortenedMarker)
		c.Details = map[string]string{"conditionType": conditionType}
		return c
	}
	shortened := func(name string, age time.Duration, checks ...fathomv1.HealthReportCheck) *fathomv1.HealthReport {
		r := report("team-a", "coredns", name, age, "Warn", checks...)
		r.Spec.Truncation = &fathomv1.HealthReportTruncation{ObservedChecks: int32(len(checks)), ShortenedChecks: int32(len(checks))}
		return r
	}
	cut := "Ready" + healthreport.ShortenedDigestPrefix + "0011223344556677)"
	f, _ := fakeFactory(t, addonCheck("team-a", "coredns"),
		report("team-a", "coredns", "r1", 5*time.Hour, "Warn", typed("Ready", "Warn"), typed("Synced", "Warn")),
		shortened("r2", 4*time.Hour, typed("Ready", "Warn"), typed("Synced", "Warn")),
		shortened("r3", 3*time.Hour, typed("Ready", "Pass"), typed("Synced", "Warn"), typed("New", "Warn")),
		shortened("r4", 2*time.Hour, typed(cut, "Pass"), typed("Synced", "Warn"), typed("New", "Warn")))
	out, _, err := execVerb(f, "reports", "addoncheck/coredns")
	if err != nil {
		t.Fatalf("reports: %v", err)
	}
	for name, want := range map[string]string{"r2": " unchanged", "r3": " 2 check(s) changed", "r4": "unknown, results shortened"} {
		found := false
		for _, line := range strings.Split(out, "\n") {
			found = found || strings.HasPrefix(line, name+" ") && strings.Contains(line, want)
		}
		if !found {
			t.Errorf("row %s should say %q:\n%s", name, want, out)
		}
	}
	if strings.Contains(out, "at least") {
		t.Errorf("complete reports were compared as if results were missing:\n%s", out)
	}
	out, _, err = execVerb(f, "reports", "addoncheck/coredns", "--report", "r3")
	if want := "all 3 results stored, 3 with shortened text"; err != nil || !strings.Contains(out, want) || strings.Contains(out, "too large") {
		t.Errorf("--report: %v, want %q in\n%s", err, want, out)
	}
}

// A result whose details were all removed to make it fit is not one that an old
// release wrote without its condition type.
func TestReports_ShortenedReadErrorIsTheSameResult(t *testing.T) {
	failed := func(details map[string]string) fathomv1.HealthReportCheck {
		c := check("f", "a", "Error", "failed to read Deployment a: timeout")
		c.Details = details
		return c
	}
	shortened := report("team-a", "coredns", "r2", time.Hour, "Error", failed(nil))
	shortened.Spec.Truncation = &fathomv1.HealthReportTruncation{ObservedChecks: 1, ShortenedChecks: 1}
	f, _ := fakeFactory(t, addonCheck("team-a", "coredns"), shortened,
		report("team-a", "coredns", "r1", 2*time.Hour, "Error", failed(map[string]string{"component": "x"})))
	out, _, err := execVerb(f, "reports", "addoncheck/coredns")
	if err != nil || !strings.Contains(out, " unchanged") {
		t.Errorf("err %v, want r2 unchanged:\n%s", err, out)
	}
}
