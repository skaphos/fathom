<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Data Model: On-Demand Run Evidence and Delegated Run Requests

**Feature**: [spec.md](spec.md) | **Research**: [research.md](research.md)

One new kind. No field is added to any `v1` kind.

## CheckRun

`fathom.skaphos.io/v1alpha1`, namespaced, status subresource, not in the
`fathom` category. Printer columns: check, outcome, verdict, age.

`metadata.uid` identifies the request and replaces the trigger token.
`metadata.creationTimestamp` is when it was made.

### Spec (immutable)

| Field | Type | Rules |
| --- | --- | --- |
| `checkRef.kind` | enum | Required. `AddonCheck` |
| `checkRef.name` | string | Required, 1 to 253. Same namespace as the request |
| `checkRef.uid` | string | Required, 1 to 128. The check this request is for |
| `checkGeneration` | int64 | Optional, at least 1. End `Superseded` if the check has moved on |
| `timeout` | duration | Optional, default `1h`, `10s` to `24h`. Runs from creation and includes waiting |

### Status (operator only)

| Field | Type | Present |
| --- | --- | --- |
| `runID` | string, at most 63 | Once started. Shared by the requests the evaluation served |
| `checkGeneration` | int64 | Once started. The generation evaluated |
| `attempts` | int32, at most 5 | Once started |
| `startedAt` | time | Once started. Start of the last attempt |
| `finishedAt` | time | Finished |
| `outcome`, `reason` | enum; string, at most 128 | Finished |
| `message` | string, at most 1024 | Optional |
| `verdict` | `HealthReportResult` | `Completed` only. Computed as the check's `lastResult` is |
| `coverage` | object | `Completed` only |
| `adapterName`, `adapterVersion`, `detectedVersion` | string, at most 253 | `Completed`, when known |
| `attribution` | `v1.HealthReportAttribution` | `Completed`, runtime-backed only |
| `reportName` | string, at most 253 | Only if this run created a transition report |
| `sizeBytes` | int32 | Finished. Encoded size of the status, for the limits |
| `conditions` | list, at most 8 | `Finished`. While `False`, its reason says what the request waits for, such as `VerifyingPolicy`, `MinimumGap` or `NoWorkerAvailable`. Written only when a request cannot start at once |

### Outcomes

| Outcome | Meaning | Reasons |
| --- | --- | --- |
| `Completed` | The evaluation ended and was accepted. The verdict may be any result, including `Error` | `RunCompleted` |
| `Failed` | An evaluation started and gave no verdict | The check's own reason, such as `AdapterRunFailed`, `ProbeLaunchFailed` or `IncompleteEvaluation`; `PublicationConflict` after five attempts |
| `TimedOut` | The request's deadline passed | `DeadlineBeforeStart`, `DeadlineDuringRun` |
| `Superseded` | What was asked about is gone or has changed | `CheckRecreated`, `CheckDeleted`, `GenerationChanged`, `DefinitionChanged` |
| `Rejected` | It will never run | `CheckNotFound`, `InvalidPolicy`, `MissingAdapter`, `AdapterLookupFailed`, `UnknownAddonType`, `CapabilityDisabled`, `UnsupportedCheck`, `AuthorizationNotEnforced`, `TooManyRequests` |

- `CheckNotFound`: no check of that name. `CheckRecreated`: one exists with
  another UID. `CheckDeleted`: it went after the request had started. All
  three, and `GenerationChanged`, follow a live read.
- `UnsupportedCheck`: a runtime-backed check, until that delivery ships.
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
self.spec == oldSelf.spec
!has(oldSelf.status) || !has(oldSelf.status.outcome) ||
  (has(self.status) && self.status == oldSelf.status)
```

### Coverage

| Field | Rules |
| --- | --- |
| `families` | At most 64. Never shortened. Sorted by name |
| `targets` | At most 1000. Worst result first, then family, kind, namespace, name |
| `totalTargets` | Required. Distinct entries the run produced |
| `omittedTargets` | Required. Entries left out to stay within bounds |

**Family**: `name`; `state`; `result`, absent for `NotReported`; `counts` of
`pass`, `warn`, `fail`, `error`, `skipped`, `unknown`. Counts cover every
result, including those of omitted targets.

| State | Meaning |
| --- | --- |
| `Evaluated` | At least one result was not `Skipped` |
| `Skipped` | There were results, and all were `Skipped` |
| `NotReported` | The check can report this family and did not. It may be disabled or have matched nothing |

**Target**: `family`; `targetRef` (`v1.HealthReportTargetRef`); `result`;
`checks`, the number of results folded into the entry; `message`, at most 256
characters, absent for `Pass`. An entry is unique by family and `targetRef`.

Ratio rollups decide a family's `result` and are not targets.

If the encoded status exceeds 256 KiB, messages are dropped first, then targets
from the end of the order.

## Limits and retention

Values and reasons are in [research.md](research.md) R8.

- At a limit a new request ends `Rejected` with `TooManyRequests`. No run's
  record is removed before `finishedAt` plus the window.
- Limits per check go by check name, so recreating a check does not reset them.
- `Rejected` records are removed after 10 minutes, and the oldest first above
  20 per check name.
- Unfinished requests are ended by their deadline, never pruned.
- There is no owner reference to the check.
- Each prune pass has a write budget.

## Options

| Key | Default | Meaning |
| --- | --- | --- |
| `capabilities.check_runs` | off, also with `capabilities.unlisted=default` | Serve requests (spec 016) |
| `check_runs.retention_window` | `24h`, at least `1h` | How long a run's record is kept |

## Existing objects

| Object | Change |
| --- | --- |
| `status.lastRunTrigger` | None. It holds only annotation values |
| `HealthReport`, `HealthCheck`, `ClusterHealth` | None |
| Policy binding | New object, annotated `fathom.skaphos.io/policy-verified` with both UIDs and generations |
