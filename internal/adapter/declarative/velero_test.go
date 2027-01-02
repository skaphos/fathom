/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package declarative

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/skaphos/fathom/pkg/adapter"
)

// veleroCRDs maps each CRD Velero v1.18.5 requires at startup to its version.
var veleroCRDs = map[string]string{
	"backuprepositories.velero.io":      "v1",
	"backups.velero.io":                 "v1",
	"backupstoragelocations.velero.io":  "v1",
	"datadownloads.velero.io":           "v2alpha1",
	"datauploads.velero.io":             "v2alpha1",
	"deletebackuprequests.velero.io":    "v1",
	"downloadrequests.velero.io":        "v1",
	"podvolumebackups.velero.io":        "v1",
	"podvolumerestores.velero.io":       "v1",
	"restores.velero.io":                "v1",
	"schedules.velero.io":               "v1",
	"serverstatusrequests.velero.io":    "v1",
	"volumesnapshotlocations.velero.io": "v1",
}

func veleroObject(kind, name string, fields map[string]any) *unstructured.Unstructured {
	fields["apiVersion"] = "velero.io/v1"
	fields["kind"] = kind
	fields["metadata"] = map[string]any{"name": name, "namespace": "velero"}
	return &unstructured.Unstructured{Object: fields}
}

func veleroLocation(name, phase string) *unstructured.Unstructured {
	status := map[string]any{}
	if phase != "" {
		status["phase"] = phase
	}
	return veleroObject("BackupStorageLocation", name, map[string]any{"status": status})
}

// veleroSchedule builds a Schedule created 100 days ago that Velero last
// submitted a Backup for just now, which is never evidence that it succeeded.
func veleroSchedule(name, phase string, paused bool) *unstructured.Unstructured {
	obj := veleroObject("Schedule", name, map[string]any{
		"spec":   map[string]any{"schedule": "0 2 1-7 * 7", "paused": paused},
		"status": map[string]any{"phase": phase, "lastBackup": time.Now().UTC().Format(time.RFC3339)},
	})
	created := time.Now().Add(-2400 * time.Hour).UTC().Format(time.RFC3339)
	_ = unstructured.SetNestedField(obj.Object, created, "metadata", "creationTimestamp")
	return obj
}

// veleroBackup builds a Backup that started age ago. An empty schedule makes it
// on-demand.
func veleroBackup(name, schedule, phase string, age time.Duration) *unstructured.Unstructured {
	obj := veleroObject("Backup", name, map[string]any{
		"status": map[string]any{"phase": phase, "startTimestamp": time.Now().Add(-age).UTC().Format(time.RFC3339)},
	})
	if schedule != "" {
		obj.SetLabels(map[string]string{"velero.io/schedule-name": schedule})
	}
	return obj
}

func veleroInstall() []clientObject {
	objs := []clientObject{
		deploymentInNamespace("velero", "velero"),
		podInNamespace("velero-abc", "velero", "velero"),
	}
	for name, version := range veleroCRDs {
		objs = append(objs, establishedCRD(name, version, true, true))
	}
	return objs
}

func runVelero(t *testing.T, objs ...clientObject) adapter.Result {
	t.Helper()
	res, err := NewVeleroEngine().Run(context.Background(), adapter.Request{
		Client: newFakeClient(t, objs...),
		Logger: logr.Discard(),
		Target: adapter.TargetRef{Kind: "AddonCheck", Namespace: "default", Name: "velero"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return res
}

func countOutcome(checks []adapter.CheckResult, o adapter.Outcome) int {
	n := 0
	for _, c := range checks {
		if c.Outcome == o {
			n++
		}
	}
	return n
}

func TestVelero_Healthy(t *testing.T) {
	res := runVelero(t, append(veleroInstall(),
		veleroLocation("default", "Available"),
		veleroSchedule("daily", "Enabled", false),
		veleroBackup("daily-1", "daily", "Completed", time.Hour))...)
	for _, c := range res.Checks {
		if c.Outcome != adapter.OutcomePass {
			t.Errorf("%s %s/%s = %s %q, want Pass", c.Family, c.TargetRef.Kind, c.TargetRef.Name, c.Outcome, c.Summary)
		}
	}
	assertFamily(t, res.Checks, "Deployment", "velero", "system_health")
	assertFamily(t, res.Checks, "BackupStorageLocation", "default", "storage_health")
	assertFamily(t, res.Checks, "Schedule", "daily", "backup_health")
}

func TestVelero_StorageLocationPhase(t *testing.T) {
	for phase, want := range map[string]adapter.Outcome{
		"Available":   adapter.OutcomePass,
		"Unavailable": adapter.OutcomeFail,
		"":            adapter.OutcomeWarn,
	} {
		res := runVelero(t, append(veleroInstall(), veleroLocation("default", phase))...)
		assertHasOutcome(t, res.Checks, "BackupStorageLocation", "default", want, "status.phase")
	}
}

// Every phase Velero v1.18.5 and v1.19.0 define for a Backup, as the newest run
// after a good one. ScheduledRunCheck's own tests cover the rest of the verdicts.
func TestVelero_BackupPhases(t *testing.T) {
	const day = 24 * time.Hour
	unfinished := []string{"", "New", "Queued", "ReadyToStart", "InProgress", "WaitingForPluginOperations",
		"WaitingForPluginOperationsPartiallyFailed", "Finalizing", "FinalizingPartiallyFailed"}
	type want struct {
		recent, old adapter.Outcome // started one hour ago, and 25 hours ago
	}
	cases := map[string]want{
		"Completed":        {adapter.OutcomePass, adapter.OutcomePass},
		"PartiallyFailed":  {adapter.OutcomeWarn, adapter.OutcomeWarn},
		"Failed":           {adapter.OutcomeWarn, adapter.OutcomeWarn},
		"FailedValidation": {adapter.OutcomeWarn, adapter.OutcomeWarn},
		"Deleting":         {adapter.OutcomePass, adapter.OutcomePass},
	}
	for _, p := range unfinished {
		cases[p] = want{adapter.OutcomePass, adapter.OutcomeFail}
	}
	for phase, w := range cases {
		for age, outcome := range map[time.Duration]adapter.Outcome{time.Hour: w.recent, day + time.Hour: w.old} {
			res := runVelero(t, append(veleroInstall(), veleroSchedule("s", "Enabled", false),
				veleroBackup("good", "s", "Completed", 2*day), veleroBackup("new", "s", phase, age))...)
			for _, c := range res.Checks {
				if c.TargetRef.Kind == "Schedule" && c.Outcome != outcome {
					t.Errorf("phase %q started %s ago = %s %q, want %s", phase, age, c.Outcome, c.Summary, outcome)
				}
			}
		}
	}
}

func TestVelero_ScheduleOutcomes(t *testing.T) {
	cases := []struct {
		name     string
		schedule *unstructured.Unstructured
		backups  []clientObject
		want     adapter.Outcome
		summary  string
	}{
		{"nothing but failures", veleroSchedule("s", "Enabled", false), []clientObject{
			veleroBackup("b1", "s", "Failed", 25*time.Hour), veleroBackup("b2", "s", "Failed", time.Minute),
		}, adapter.OutcomeFail, "two or more failed"},
		{"submitted, but no backup exists", veleroSchedule("s", "Enabled", false), nil, adapter.OutcomeWarn, "Its latest Backup no longer exists, and none is usable"},
		{"paused", veleroSchedule("s", "Enabled", true), nil, adapter.OutcomeWarn, "is paused"},
		{"invalid schedule", veleroSchedule("s", "FailedValidation", false), []clientObject{
			veleroBackup("b1", "s", "Completed", time.Hour),
		}, adapter.OutcomeFail, "FailedValidation and will not run"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := runVelero(t, append(append(veleroInstall(), tc.schedule), tc.backups...)...)
			assertHasOutcome(t, res.Checks, "Schedule", "s", tc.want, tc.summary)
		})
	}
}

// The 32-day window lets failures of a monthly schedule add up, before, during,
// and after a run, but only if the TTL keeps two of them. Velero's default of 30
// days does not. Failures of a quarterly schedule never add up.
func TestVelero_AlwaysFailingSlowSchedules(t *testing.T) {
	const day = 24 * time.Hour
	for name, tc := range map[string]struct {
		interval, ttl time.Duration
		want          adapter.Outcome
	}{
		"monthly, 90-day TTL":    {31 * day, 90 * day, adapter.OutcomeFail},
		"monthly, 30-day TTL":    {31 * day, 30 * day, adapter.OutcomeWarn},
		"quarterly, 365-day TTL": {91 * day, 365 * day, adapter.OutcomeWarn},
	} {
		for _, next := range []string{"", "InProgress", "Failed"} {
			s := veleroSchedule("s", "Enabled", false)
			objs := append(veleroInstall(), s)
			for i, age := range []time.Duration{2 * tc.interval, tc.interval} {
				if age < tc.ttl {
					objs = append(objs, veleroBackup(strconv.Itoa(i), "s", "Failed", age))
				}
			}
			if next != "" {
				objs = append(objs, veleroBackup("c", "s", next, time.Minute))
			} else {
				last := time.Now().Add(-tc.interval).UTC().Format(time.RFC3339)
				_ = unstructured.SetNestedField(s.Object, last, "status", "lastBackup")
			}
			for _, c := range runVelero(t, objs...).Checks {
				if c.TargetRef.Kind == "Schedule" && c.Outcome != tc.want {
					t.Errorf("%s, next run %q: %s %q, want %s", name, next, c.Outcome, c.Summary, tc.want)
				}
			}
		}
	}
}

// Operator actions that made a cron-based check report a false Fail. Each leaves
// a healthy schedule whose last good Backup is old for its new situation.
func TestVelero_ScheduleOperationsDoNotFail(t *testing.T) {
	now := time.Now().UTC().Format(time.RFC3339)
	for name, mutate := range map[string]func(*unstructured.Unstructured){
		"cadence changed from monthly to hourly": func(s *unstructured.Unstructured) {
			_ = unstructured.SetNestedField(s.Object, "0 * * * *", "spec", "schedule")
		},
		"expression only newer Velero parsers accept": func(s *unstructured.Unstructured) {
			_ = unstructured.SetNestedField(s.Object, "0 2 L * *", "spec", "schedule")
		},
		"unpaused with skipImmediately": func(s *unstructured.Unstructured) {
			_ = unstructured.SetNestedField(s.Object, now, "status", "lastSkipped")
		},
		"recreated or restored": func(s *unstructured.Unstructured) {
			_ = unstructured.SetNestedField(s.Object, now, "metadata", "creationTimestamp")
			unstructured.RemoveNestedField(s.Object, "status")
		},
	} {
		s := veleroSchedule("s", "Enabled", false)
		mutate(s)
		res := runVelero(t, append(veleroInstall(), s, veleroBackup("b", "s", "Completed", 600*time.Hour))...)
		for _, c := range res.Checks {
			if c.TargetRef.Kind == "Schedule" && c.Outcome != adapter.OutcomePass {
				t.Errorf("%s: %s %q, want Pass", name, c.Outcome, c.Summary)
			}
		}
	}
}

// The Helm chart labels node-agent pods so that the server Deployment's selector
// matches them too. This pins what users see because of it.
func TestVelero_NodeAgentPodsMatchServerSelector(t *testing.T) {
	chartLabels := map[string]string{"app.kubernetes.io/name": "velero", "app.kubernetes.io/instance": "velero"}
	server := deploymentInNamespace("velero", "velero")
	server.Spec.Selector.MatchLabels = chartLabels
	serverPod := podInNamespace("velero-abc", "velero", "velero")
	serverPod.Labels = chartLabels
	nodeAgent := podInNamespace("node-agent-xyz", "velero", "velero")
	nodeAgent.Labels = map[string]string{"name": "node-agent", "role": "node-agent"}
	for k, v := range chartLabels {
		nodeAgent.Labels[k] = v
	}
	nodeAgent.Status.ContainerStatuses[0].RestartCount = 9

	res := runVelero(t, server, serverPod, nodeAgent)
	assertHasOutcome(t, res.Checks, "Pod", "velero-abc", adapter.OutcomePass, "ready")
	assertHasOutcome(t, res.Checks, "Pod", "node-agent-xyz", adapter.OutcomeWarn, "restart count")

	nodeAgent.Status.Conditions = nil
	res = runVelero(t, server, nodeAgent)
	assertHasOutcome(t, res.Checks, "Pod", "node-agent-xyz", adapter.OutcomeWarn, "not ready")
	for _, c := range res.Checks {
		if strings.Contains(c.Summary, "no matching pods") {
			t.Errorf("unexpected %q: the node-agent pod matches", c.Summary)
		}
	}
}

// TestVelero_BadWorkloadDoesNotFailAddon is the noise guard from the adapter
// plan: a workload whose items or hooks always fail makes every scheduled Backup
// PartiallyFailed, and leaves failed on-demand Backups behind. Neither may fail
// the addon.
func TestVelero_BadWorkloadDoesNotFailAddon(t *testing.T) {
	objs := append(veleroInstall(), veleroLocation("default", "Available"), veleroSchedule("daily", "Enabled", false),
		veleroBackup("manual", "", "Failed", time.Minute))
	for i := range 9 {
		objs = append(objs, veleroBackup("daily-"+string(rune('a'+i)), "daily", "PartiallyFailed", time.Duration(i*24+1)*time.Hour))
	}
	res := runVelero(t, objs...)
	if n := countOutcome(res.Checks, adapter.OutcomeFail); n != 0 {
		t.Errorf("got %d Fail results, want none: %#v", n, res.Checks)
	}
	if n := countOutcome(res.Checks, adapter.OutcomeWarn); n != 1 {
		t.Errorf("got %d Warn results, want exactly the schedule's: %#v", n, res.Checks)
	}
	assertNoKind(t, res.Checks, "backup_health", "Backup")
}

func TestVelero_NothingConfiguredIsSkipped(t *testing.T) {
	res := runVelero(t, veleroInstall()...)
	assertHasOutcome(t, res.Checks, "BackupStorageLocation", "backupstoragelocations", adapter.OutcomeSkipped, "no BackupStorageLocation")
	assertHasOutcome(t, res.Checks, "Schedule", "schedules", adapter.OutcomeSkipped, "no Schedule")
}

func TestVelero_AbsentInstallFails(t *testing.T) {
	res := runVelero(t)
	assertHasOutcome(t, res.Checks, "Deployment", "velero", adapter.OutcomeFail, "not found")
	assertHasDetail(t, res.Checks, "Deployment", "velero", adapter.DetailAbsent, "true")
	for name := range veleroCRDs {
		assertHasOutcome(t, res.Checks, "CustomResourceDefinition", name, adapter.OutcomeFail, "not found")
	}
}

// The storage check must name the field it read on every outcome, so that a change
// between two outcomes is one change. Schedules are covered by runPlans.
func TestVelero_StorageOutcomesShareIdentity(t *testing.T) {
	failing := func(err error) client.Client {
		return interceptor.NewClient(newFakeClient(t).(client.WithWatch), interceptor.Funcs{
			List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error { return err },
		})
	}
	outcomes := map[adapter.Outcome]bool{}
	for name, c := range map[string]client.Client{
		"available":   newFakeClient(t, veleroLocation("l", "Available")),
		"unavailable": newFakeClient(t, veleroLocation("l", "Unavailable")),
		"unknown":     newFakeClient(t, veleroLocation("l", "Odd")),
		"no phase":    newFakeClient(t, veleroLocation("l", "")),
		"none":        newFakeClient(t),
		"list error":  failing(errors.New("forbidden")),
		"no API":      failing(&apimeta.NoKindMatchError{}),
	} {
		res, err := NewVeleroEngine().Run(context.Background(), adapter.Request{
			Client: c, Logger: logr.Discard(),
			Policy: map[adapter.Family]adapter.FamilyPolicy{"storage_health": {Enabled: true}},
		})
		if err != nil || len(res.Checks) != 1 {
			t.Fatalf("%s: %#v, %v; want one result", name, res.Checks, err)
		}
		outcomes[res.Checks[0].Outcome] = true
		if got := identity(res.Checks[0]); !maps.Equal(got, map[string]string{"field": "status.phase"}) {
			t.Errorf("%s: identifying details = %v", name, got)
		}
	}
	if len(outcomes) != 5 {
		t.Errorf("covered outcomes %v, want all five", outcomes)
	}
}

func TestVelero_RBACIsReadOnlyWithoutSecrets(t *testing.T) {
	for _, r := range NewVeleroEngine().RBACRules() {
		if slices.Contains(r.Resources, "secrets") || slices.Contains(r.Resources, "*") {
			t.Errorf("rule grants Secret access: %+v", r)
		}
		for _, v := range r.Verbs {
			if v != "get" && v != "list" {
				t.Errorf("rule grants %q: %+v", v, r)
			}
		}
	}
}

func TestVelero_LongestBackupGrace(t *testing.T) {
	for grace, want := range map[string]adapter.Outcome{"128h": adapter.OutcomePass, "144h": adapter.OutcomeError} {
		res, err := NewVeleroEngine().Run(context.Background(), adapter.Request{
			Client: newFakeClient(t, veleroSchedule("s", "Enabled", false), veleroBackup("b", "s", "Completed", time.Hour)),
			Logger: logr.Discard(),
			Policy: map[adapter.Family]adapter.FamilyPolicy{"backup_health": {Enabled: true, Thresholds: map[string]string{"backupGrace": grace}}},
		})
		if err != nil || len(res.Checks) != 1 || res.Checks[0].Outcome != want {
			t.Errorf("backupGrace %s: %#v, %v; want %s", grace, res.Checks, err, want)
		} else if want == adapter.OutcomeError && !strings.Contains(res.Checks[0].Summary, "backupGrace must be at most 128h") {
			t.Errorf("backupGrace %s: %q does not name the limit", grace, res.Checks[0].Summary)
		}
	}
}
