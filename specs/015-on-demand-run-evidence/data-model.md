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

`addoncheck.<checkRef.name>.<slot>`, enforced by the schema. A slot has no dots, so
the name stands for exactly one check and slot. Kubernetes allows 253 characters in
all, so with a slot of 40 the check's name can have at most 201.

### Spec (immutable)

| Field | Type | Rules |
| --- | --- | --- |
| `checkRef.kind` | enum | Required. `AddonCheck` |
| `checkRef.name` | string | Required, 1 to 253. Same namespace as the request |
| `checkRef.uid` | string | Required, 1 to 128. The check this request is for |
| `checkGeneration` | int64 | Optional, at least 1. End `Superseded` if the check has moved on |
| `slot` | string | Required, 1 to 40, `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` |
| `requestID` | string | Required, 16 to 64, `^[A-Za-z0-9-]+$`. Random, made up by the caller for each request, so that applying a new request over an old one is refused instead of ignored |
| `timeout` | duration | Optional, default `1h`, `10s` to `24h`. Runs from creation and includes waiting |

### Status (operator only)

| Field | Type | Present |
| --- | --- | --- |
| `runID` | string, at most 63 | Once started. Shared by the requests the evaluation served |
| `checkGeneration` | int64, at least 1 | Once started. The generation evaluated |
| `attempts` | int32, 1 to 5 | Once started |
| `startedAt` | time | Once started. Start of the last attempt |
| `revision`, `authority` | `v1.AddonCheckEvidenceRevision`, `v1.AddonCheckEvidenceAuthority` | Once started, runtime-backed only, whatever the outcome |
| `finishedAt` | time | Finished. When the outcome was decided, which is before it was written |
| `outcome`, `reason` | enum; string, at most 128 | Finished |
| `message` | string, at most 1024 | Optional |
| `verdict` | `v1.HealthReportResult` | `Completed` only. Computed as the check's `lastResult` is |
| `coverage` | object | `Completed` only |
| `adapterName`, `adapterVersion`, `detectedVersion` | string, at most 253 | `Completed`, when known |
| `conditions` | list by type, at most 8 | `Finished`. `True`, with the outcome as its reason, when finished. While `False`, its reason says what the request waits for, such as `MinimumGap` or `NoWorkerAvailable`, and is written only when a request cannot start at once. The operator writes no other condition, and its message has at most 1024 characters |

### Outcomes

| Outcome | Meaning | Reasons |
| --- | --- | --- |
| `Completed` | The evaluation ended and was accepted. The verdict may be any result, including `Error` | `RunCompleted` |
| `Failed` | An evaluation started and gave no verdict | The check's own reason, such as `AdapterRunFailed`, `ProbeLaunchFailed` or `IncompleteEvaluation`; `PublicationConflict` after five attempts; `InvalidCoverage` |
| `TimedOut` | The deadline had passed when the outcome was decided. Checked before any other outcome | `DeadlineBeforeStart`, `DeadlineDuringRun` |
| `Superseded` | What was asked about is gone or has changed | `CheckRecreated`, `CheckDeleted`, `GenerationChanged`, `DefinitionChanged` |
| `Rejected` | It will never run | `CheckNotFound`, `InvalidPolicy`, `MissingAdapter`, `AdapterLookupFailed`, `CapabilityDisabled` |

- `CheckNotFound`: no check of that name. `CheckRecreated`: one exists with
  another UID. `CheckDeleted`: it went after the request had started. All
  three, and `GenerationChanged`, follow a live read.
- `InvalidPolicy`, `MissingAdapter` and `AdapterLookupFailed` come from the check's
  own conditions, and only from one whose `observedGeneration` is the check's
  generation. With an older one the request waits.
- A runtime-backed check that cannot start for any other reason, such as
  `UnknownAddonType`, `BindingMismatch`, `AuthorizationRevoked` or no leader, keeps the
  request waiting with that reason. Another object can change that without the check
  changing. The deadline ends the wait. Once started, the same reasons end it `Failed`,
  except lost leadership, after which the next leader runs it again.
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
is no phase field. If two outcomes are written at the same time, the first one the
API server accepts stands. A run that finished in time can therefore end `TimedOut`,
but a run that did not can never end `Completed`.

Besides the field rules, the schema has four rules. The first three are at the object
root, so that removing `status` is covered too. The last is on `status`:

```text
self.metadata.name == 'addoncheck.' + self.spec.checkRef.name + '.' + self.spec.slot
self.spec == oldSelf.spec
!has(oldSelf.status) || !has(oldSelf.status.outcome) ||
  (has(self.status) && self.status == oldSelf.status)
(!has(self.verdict) && !has(self.coverage)) ||
  (has(self.outcome) && self.outcome == 'Completed')
```

The content of a finished status cannot change. The order of `families` and
`conditions` can, because they are lists keyed by name and type.

**Not enforced by the schema**, but kept by the operator and tested in the pull
request that writes them: `outcome`, `reason` and `finishedAt` come together (T013);
a `NotReported` family has no `result`, `omittedTargets` is at most `totalTargets`,
and a target's `skipped` is at most its `checks` (T010).

### Coverage

| Field | Rules |
| --- | --- |
| `families` | At most 64, a list keyed by `name`. Never shortened. Sorted by name |
| `targets` | At most 1000. By `result` in the order `Error`, `Fail`, `Unknown`, `Warn`, `Skipped`, `Pass`; then family, kind, namespace, name, API version, `aggregate` |
| `totalTargets` | Required, at least 0. Distinct entries the run produced |
| `omittedTargets` | Required, at least 0. Entries left out to stay within bounds |

**Family**: `name`, 1 to 63 characters, as in `HealthReport`; `state`; `result`,
absent for `NotReported`; `counts`, with `pass`, `warn`, `fail`, `error`, `skipped`
and `unknown` all required, each at least 0. Counts cover every result, including those of omitted
targets.

| State | Meaning |
| --- | --- |
| `Evaluated` | At least one result was not `Skipped` |
| `Skipped` | There were results, and all were `Skipped` |
| `NotReported` | The check can report this family and did not. It may be disabled or have matched nothing |

**Target**: `family`, 1 to 63 characters; `targetRef` (`v1.HealthReportTargetRef`); `result`;
`aggregate`, `true` when `targetRef` names a group and not one object, however many
objects were in it; `checks`, the
number of results folded into the entry, at least 1; `skipped`, how many of them
were `Skipped`, always written; `message`, at most 256 characters,
absent for `Pass`. An entry is unique by family, `targetRef` and
`aggregate`, so a group never merges with an object of the same name.

Results fold with `WorstResult`, as everywhere in Fathom. It lets `Skipped` lose to
any other result, which is why `skipped` is counted.

Ratio rollups decide a family's `result` and are not targets.

If the encoded status exceeds 256 KiB, messages are dropped first, then targets
from the end of the order. A run with more than 64 families, or a longer family
name, ends `Failed` with `InvalidCoverage`.

## Retention

- A finished record is deleted after `finishedAt` plus the window. Nothing else
  makes the operator delete one.
- Its requester can remove it earlier if it holds `delete`, and on some clusters
  without it (research R5).
- Unfinished requests are ended by their deadline, never pruned.
- The operator deletes with the record's UID as a precondition, so a name that was
  used again is never hit. It skips records that are already being deleted, such as
  one held by a finalizer.
- There is no owner reference to the check. Each prune pass has a budget that every
  attempt counts against.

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
