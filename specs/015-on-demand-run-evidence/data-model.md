<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Data Model: On-Demand Run Evidence and Delegated Run Requests

**Feature**: [spec.md](spec.md) | **Research**: [research.md](research.md)

One new kind. No field is added to any `v1` kind.

## CheckRun

`fathom.skaphos.io/v1alpha1`, namespaced, status subresource, not in the
`fathom` category. Printer columns: check, slot, outcome, verdict, age.

`metadata.uid` identifies the request and replaces the trigger token.
`metadata.creationTimestamp` is when it was made.

### Name

`addoncheck.<checkRef.name>.<slot>`, at most 253 characters, enforced by the
schema. A slot has no dots, so the name stands for exactly one check and slot. With
a slot of 40 characters, the check's name can have at most 201.

### Spec (immutable)

| Field | Type | Rules |
| --- | --- | --- |
| `checkRef.kind` | enum | Required. `AddonCheck` |
| `checkRef.name` | string | Required, 1 to 253. Same namespace as the request |
| `checkRef.uid` | string | Required, 1 to 128. The check this request is for |
| `checkGeneration` | int64 | Optional, at least 1. End `Superseded` if the check has moved on |
| `slot` | string | Required, 1 to 40, `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` |
| `requestID` | string | Required, 8 to 64, `^[A-Za-z0-9-]+$`. Made up by the caller for each request, so that applying a new request over an old one is refused instead of ignored |
| `timeout` | duration | Optional, default `1h`, `10s` to `24h`. Runs from creation and includes waiting |

### Status (operator only)

| Field | Type | Present |
| --- | --- | --- |
| `runID` | string, at most 63 | Once started. Shared by the requests the evaluation served |
| `checkGeneration` | int64 | Once started. The generation evaluated |
| `attempts` | int32, at most 5 | Once started |
| `startedAt` | time | Once started. Start of the last attempt |
| `revision`, `authority` | `v1.AddonCheckEvidenceRevision`, `v1.AddonCheckEvidenceAuthority` | Once started, runtime-backed only, whatever the outcome |
| `finishedAt` | time | Finished |
| `outcome`, `reason` | enum; string, at most 128 | Finished |
| `message` | string, at most 1024 | Optional |
| `verdict` | `HealthReportResult` | `Completed` only. Computed as the check's `lastResult` is |
| `coverage` | object | `Completed` only |
| `adapterName`, `adapterVersion`, `detectedVersion` | string, at most 253 | `Completed`, when known |
| `reportName` | string, at most 253 | Only if this run created a transition report |
| `conditions` | list, at most 8 | `Finished`. `True` with the outcome. While `False`, its reason says what the request waits for, such as `MinimumGap` or `NoWorkerAvailable`, and is written only when a request cannot start at once |

### Outcomes

| Outcome | Meaning | Reasons |
| --- | --- | --- |
| `Completed` | The evaluation ended and was accepted. The verdict may be any result, including `Error` | `RunCompleted` |
| `Failed` | An evaluation started and gave no verdict | The check's own reason, such as `AdapterRunFailed`, `ProbeLaunchFailed` or `IncompleteEvaluation`; `PublicationConflict` after five attempts; `InvalidCoverage` |
| `TimedOut` | The request's deadline passed. Takes precedence over every other outcome | `DeadlineBeforeStart`, `DeadlineDuringRun` |
| `Superseded` | What was asked about is gone or has changed | `CheckRecreated`, `CheckDeleted`, `GenerationChanged`, `DefinitionChanged` |
| `Rejected` | It will never run | `CheckNotFound`, `InvalidPolicy`, `MissingAdapter`, `AdapterLookupFailed`, `UnknownAddonType`, `CapabilityDisabled` |

- `CheckNotFound`: no check of that name. `CheckRecreated`: one exists with
  another UID. `CheckDeleted`: it went after the request had started. All
  three, and `GenerationChanged`, follow a live read.
- `CapabilityDisabled`: check runs are on, but the add-on's own capability is off.
- An adapter error still sets a built-in check's `lastResult=Error`, as today.
  The record says `Failed`.
- An evaluation that outlives the deadline completes and updates the check. The
  record stays `TimedOut`.

### State transitions

```text
created --> waiting --> running --> Completed | Failed | Superseded | TimedOut
               |          |  ^
               |          +--+  status write lost: attempts + 1
               +--> Rejected | Superseded | TimedOut
```

*Waiting* has no `startedAt`. *Running* has `startedAt` and no `outcome`. There
is no phase field. Refusals that pass on their own, such as no leader yet or the
gap, keep the request waiting. Refusals that need a person end it.

Schema rules at the object root, so that removing `status` is covered too:

```text
self.metadata.name == 'addoncheck.' + self.spec.checkRef.name + '.' + self.spec.slot
self.spec == oldSelf.spec
!has(oldSelf.status) || !has(oldSelf.status.outcome) ||
  (has(self.status) && self.status == oldSelf.status)
```

### Coverage

| Field | Rules |
| --- | --- |
| `families` | At most 64. Never shortened. Sorted by name |
| `targets` | At most 1000. Worst result first, then family, kind, namespace, name, `aggregate` |
| `totalTargets` | Required. Distinct entries the run produced |
| `omittedTargets` | Required. Entries left out to stay within bounds |

**Family**: `name`, at most 63 characters, as in `HealthReport`; `state`; `result`,
absent for `NotReported`; `counts` of `pass`, `warn`, `fail`, `error`, `skipped`, `unknown`. Counts cover every
result, including those of omitted targets.

| State | Meaning |
| --- | --- |
| `Evaluated` | At least one result was not `Skipped` |
| `Skipped` | There were results, and all were `Skipped` |
| `NotReported` | The check can report this family and did not. It may be disabled or have matched nothing |

**Target**: `family`; `targetRef` (`v1.HealthReportTargetRef`); `result`;
`aggregate`, `true` when the result stands for several objects that are not
listed, in which case `targetRef` names the group and not an object; `checks`, the
number of results folded into the entry; `message`, at most 256 characters,
absent for `Pass`. An entry is unique by family, `targetRef` and
`aggregate`, so a group never merges with an object of the same name.

Ratio rollups decide a family's `result` and are not targets.

If the encoded status exceeds 256 KiB, messages are dropped first, then targets
from the end of the order. A run with more than 64 families, or a longer family
name, ends `Failed` with `InvalidCoverage`.

## Retention

- A finished record is deleted after `finishedAt` plus the window. Nothing else
  makes the operator delete one.
- Its requester can remove it earlier, with or without `delete` (research R5).
- Unfinished requests are ended by their deadline, never pruned.
- The operator deletes with the record's UID and resource version as
  preconditions, so a name that was used again is never hit.
- There is no owner reference to the check. Each prune pass has a write budget.

## Options

| Key | Default | Meaning |
| --- | --- | --- |
| `capabilities.check_runs` (Helm: `capabilities.check-runs`) | off, also with `unlisted: default` | Serve requests (spec 016) |
| `check_runs.retention_window` | `24h`, at least `1h` | How long a finished record is kept |

## Existing objects

| Object | Change |
| --- | --- |
| `status.lastRunTrigger` | None. It holds only annotation values |
| `HealthReport`, `HealthCheck`, `ClusterHealth` | None |
| Adapter contract | New well-known detail key `aggregate`, additive |
