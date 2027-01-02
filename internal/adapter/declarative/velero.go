/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package declarative

import (
	"time"

	"github.com/skaphos/fathom/pkg/adapter"
)

// VeleroDefinition is the declarative Velero adapter (skaphos/fathom#211).
// Field names and phases were read from the Velero v1.18.5 source and are
// unchanged in v1.19.0.
//
//   - system_health — the velero Deployment and its pods, and the CRDs the
//     server looks for when it starts are Established and serve the version it
//     asks for. It exits if any of them is missing, also those for features the
//     install does not use. The list is the same from v1.12.
//   - storage_health — every BackupStorageLocation reports status.phase
//     Available. Unavailable is a Fail: Velero can neither write nor read
//     backups there.
//   - backup_health — one result per Schedule: Velero accepted it, and the
//     Backups it submitted are usable.
//
// Schedule.status.lastBackup only says that a Backup was submitted, whatever
// became of it. Success is read from the Backup objects that carry the schedule's
// label.
//
// One bad workload must not fail the addon. Velero marks a Backup PartiallyFailed
// when individual items or hooks fail, so that phase counts as usable and is at
// most a Warn however long it lasts. On-demand Backups, and failures a later run
// replaced, are not scored at all. See ScheduledRunCheck for the rest.
//
// Velero syncs Backup objects out of object storage. Clusters that share a
// location and name their schedules alike therefore see each other's Backups,
// and one cluster's can hide another's failures.
//
// Not covered: Restores, which are one-off user operations, and the readiness of
// the node-agent DaemonSet as a whole. Its pods are not invisible, though: the
// Helm chart gives them the two labels the velero Deployment selects on, so the
// pod check grades them as if they were server pods.
var VeleroDefinition = AddonDefinition{
	AddonType:      "velero",
	AdapterVersion: "0.1.0",
	// Detection-only: SupportedVersions is left empty so Velero never Warns on a
	// version (SKA-527).
	VersionSource: &VersionSource{FromFamily: adapter.Family("system_health"), FromComponent: "velero"},
	RBAC: []adapter.PolicyRule{
		{APIGroups: []string{"apps"}, Resources: []string{"deployments"}, Verbs: []string{"get"},
			Justification: "Get the velero Deployment by name to score readiness and detect the installed version. get only — a policy-overridable name still resolves to one named Get; read-only."},
		{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"list"},
			Justification: "List the Pods the velero Deployment selects for restart counts and readiness behind the Deployment. list (not get) because Pod names are dynamic; read-only."},
		{APIGroups: []string{"apiextensions.k8s.io"}, Resources: []string{"customresourcedefinitions"}, Verbs: []string{"get"},
			Justification: "Get the 13 Velero CRDs by name to verify they are Established and serve a supported version. Velero refuses to start if any of them is missing. get only — each CRD is fetched individually by name, never listed; read-only."},
		{APIGroups: []string{"velero.io"}, Resources: []string{"backupstoragelocations", "schedules", "backups"}, Verbs: []string{"list"},
			Justification: "List BackupStorageLocations to score status.phase, Schedules to read spec.paused, status.phase, and status.lastBackup, and Backups to read the schedule label, status.phase, and status.startTimestamp. Backups are needed because Schedule status records only that a Backup was submitted, not whether it succeeded. list only, because these objects have no fixed names. Kubernetes cannot grant single fields, so list returns whole objects, and a Backup or Schedule can hold commands users wrote as hooks. Velero's own credential fields are references to Secrets, which this role cannot read. The adapter reads only the fields named here, plus object metadata, and never reports the rest. Read-only."},
	},
	Families: []FamilyDefinition{
		{
			Name:           adapter.Family("system_health"),
			DefaultEnabled: true,
			Workloads: []WorkloadCheck{{
				Kind:                    KindDeployment,
				DefaultNamespace:        "velero",
				NameThresholdKey:        "deploymentName",
				DefaultName:             "velero",
				Component:               "velero",
				Absence:                 Required,
				CheckPods:               true,
				RestartWarnThresholdKey: "restartWarnCount",
				DefaultRestartWarn:      3,
			}},
			CRDs: []CRDCheck{{
				Names: []string{
					"backuprepositories.velero.io",
					"backups.velero.io",
					"backupstoragelocations.velero.io",
					"deletebackuprequests.velero.io",
					"downloadrequests.velero.io",
					"podvolumebackups.velero.io",
					"podvolumerestores.velero.io",
					"restores.velero.io",
					"schedules.velero.io",
					"serverstatusrequests.velero.io",
					"volumesnapshotlocations.velero.io",
				},
				SupportedVersions:         []string{"v1"},
				Absence:                   Required,
				UnsupportedVersionOutcome: adapter.OutcomeWarn,
			}, {
				Names: []string{
					"datadownloads.velero.io",
					"datauploads.velero.io",
				},
				SupportedVersions:         []string{"v2alpha1"},
				Absence:                   Required,
				UnsupportedVersionOutcome: adapter.OutcomeWarn,
			}},
		},
		{
			Name:           adapter.Family("storage_health"),
			DefaultEnabled: true,
			Fields: []FieldCheck{{
				APIVersion:    "velero.io/v1",
				Kind:          "BackupStorageLocation",
				ListKind:      "BackupStorageLocationList",
				ListName:      "backupstoragelocations",
				FieldPath:     []string{"status", "phase"},
				ExpectedValue: "Available",
				ValueOutcomes: map[string]adapter.Outcome{
					"Unavailable": adapter.OutcomeFail,
				},
			}},
		},
		{
			Name:           adapter.Family("backup_health"),
			DefaultEnabled: true,
			ScheduledRuns: []ScheduledRunCheck{{
				APIVersion:        "velero.io/v1",
				Kind:              "Schedule",
				ListKind:          "ScheduleList",
				ListName:          "schedules",
				PausedPath:        []string{"spec", "paused"},
				PhasePath:         []string{"status", "phase"},
				RejectedPhases:    []string{"FailedValidation"},
				LastSubmittedPath: []string{"status", "lastBackup"},
				RunKind:           "Backup",
				RunListKind:       "BackupList",
				RunScheduleLabel:  "velero.io/schedule-name",
				RunPhasePath:      []string{"status", "phase"},
				RunStartedPath:    []string{"status", "startTimestamp"},
				RunPhases: map[string]adapter.Outcome{
					"Completed":        adapter.OutcomePass,
					"PartiallyFailed":  adapter.OutcomeWarn,
					"Failed":           adapter.OutcomeFail,
					"FailedValidation": adapter.OutcomeFail,
				},
				IgnoredRunPhases:  []string{"Deleting"},
				GraceThresholdKey: "backupGrace",
				// Velero's default timeout for each of its long backup stages.
				DefaultGrace: 4 * time.Hour,
				// A monthly schedule waits up to 31 days for its first run.
				FirstRunGrace:      32 * 24 * time.Hour,
				MaxAgeThresholdKey: "maxBackupAge",
			}},
		},
	},
}

// NewVeleroEngine returns the declarative Velero adapter. Its RBAC lives on the
// definition; see the package doc in definition.go.
func NewVeleroEngine() *Engine {
	return MustEngine(VeleroDefinition)
}
