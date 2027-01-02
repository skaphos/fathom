<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Feature Specification: On-Demand Run Evidence and Delegated Run Requests

**Feature Branch**: `docs/423-on-demand-run-spec`

**Created**: 2027-01-01

**Status**: Accepted on 2027-01-01 by Shawn Stratton. The pull request review then
led to a change of D2 and D7, which they accepted the same day.

**Input**: One specification for #423 (completion evidence for each on-demand
run) and #426 (let automation request a run without rights to edit the check),
so that #424 (strict qualification policy in the CLI) can be built on it.

**Tracks**: skaphos/fathom#423, #426. Enables #424. Depends on
`016-capability-selection` (#422). Related: #323, #443, #444, #456, #460.

## Summary

Today a run is requested by annotating the check, and completion is inferred
from one status field. The caller needs `patch` on the check, so it can also
edit the spec. The check has one trigger slot and keeps no history of requests.
Nothing says what a run covered unless the verdict changed.

This feature adds a request object, `CheckRun`. One object is one request. Its
`spec` names the check. Its `status` is the final record of what that request
produced. The object's own UID identifies the request and replaces the trigger
token.

A `CheckRun`'s name is fixed by what it asks for:
`addoncheck.<check>.<slot>`. RBAC can therefore grant "may run this check" by
naming the object the delegate may create, and refuses everything else by
default. No admission policy is needed. The annotation keeps working.

The first version serves `AddonCheck` only, built-in and runtime-backed.

## Decisions

| # | Decision | Answer | What the alternative would have meant |
| --- | --- | --- | --- |
| D1 | Where the request and its evidence live | A namespaced `v1alpha1` `CheckRun`, one object per request | Status fields on the `v1` kinds freeze the format in a stable API. A standing trigger object keeps one rewritten list instead of a final record per request (research R4) |
| D2 | How "may run this check" is enforced | By RBAC alone: a grant names the `CheckRun` objects a delegate may create | The accepted answer was a made-up verb `run`, tested by an admission policy. A policy only takes back what RBAC already allows, so it allows by default wherever it is not in effect (research R5) |
| D3 | Overlapping requests | May share one evaluation that starts after the operator saw all of them. Each gets its own record | One evaluation each: longer queues, no better evidence |
| D4 | CLI | Opt-in `fathomctl run --evidence`, no silent fallback | A new default would break identities bound to today's runner role and change the JSON |
| D5 | Kinds in the first version | `AddonCheck` only | More kinds would hold #423 behind #394 and #343 |
| D6 | On by default | No. A spec 016 capability, `check-runs`, that is off unless listed | On by default, plain `helm upgrade` installs would be asked for a CRD they do not have |
| D7 | Retention | 24 hours. While a name is taken, a new request under it is refused. No other delegate can remove a record earlier. Its own requester can if it holds `delete`, and on some clusters without it (research R5). An administrator with broader rights can too (see the trust boundary). Records that must outlive that need a collector | The accepted answer also had limits on count and bytes. With granted names the grant is the limit, and the API server enforces it |

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Know what this run concluded (Priority: P1)

A release pipeline asks for a run after deploying and needs the result of that
run: not an older one, not a later one, and not one for another version of the
check.

**Why this priority**: this is #423, and the other stories read the same
record.

**Independent Test**: as an administrator, request two runs of a check whose
verdict does not change. Compare the two records and the report history.

**Acceptance Scenarios**:

1. **Given** a check that keeps passing, **When** two runs are requested one
   after the other, **Then** there are two finished records with different run
   identities and times, and no new `HealthReport`.
2. **Given** a runtime-backed check with an old `Pass`, **When** a requested
   run is still queued, **Then** its record has no verdict.
3. **Given** a run in progress, **When** the check's spec changes before the
   result is accepted, **Then** the record ends `Superseded` with
   `GenerationChanged`.
4. **Given** a request, **When** the check is deleted and recreated under the
   same name, **Then** the record ends `Superseded` with `CheckRecreated`.
5. **Given** an evaluation that starts and cannot finish, **Then** the record
   ends `Failed` with the reason and no verdict.
6. **Given** a finished record, **When** later runs complete, **Then** it does
   not change.

### User Story 2 - Delegate running without delegating editing (Priority: P1)

A configuration owner lets a CI identity rerun one named check. It must not be
able to change the check or run any other.

**Why this priority**: this is #426, and it is a security boundary.

**Independent Test**: bind an identity to the example role for one check and
try each forbidden action.

**Acceptance Scenarios**:

1. **Given** an identity granted the slot `release` of `coredns`, **When** it
   requests that check in that slot, **Then** the request is accepted and it can
   read its record.
2. **Given** the same identity, **When** it requests another check, another slot,
   or its own name with another check in the spec, **Then** the API server
   refuses.
3. **Given** the same identity, **When** it tries to change the check's spec,
   annotations, labels, owner references, finalizers or status, or a record's
   status, **Then** every attempt is refused.
4. **Given** the grant is removed, **When** the identity asks again, **Then** the
   request is refused.
5. **Given** the operator is stopped, **Then** all of this still holds, and the
   delegate cannot create more objects than it has names.

### User Story 3 - See what the run covered (Priority: P2)

A reviewer needs to know which families and targets a `Pass` is based on, and
whether anything was left out.

**Why this priority**: a verdict alone cannot support #424.

**Independent Test**: run a check with one evaluated, one skipped and one
silent family, and another with more targets than a record holds.

**Acceptance Scenarios**:

1. **Given** several families, **When** a run completes, **Then** the record
   lists every family the check can report, with a state and counts, including
   one that reported nothing.
2. **Given** a result that stands for many objects, **When** a run completes,
   **Then** it is marked as an aggregate and cannot be taken for one target.
3. **Given** more targets than fit, **When** a run completes, **Then** the
   record says how many were left out, keeps the worst results, and the family
   counts still cover all of them.

### User Story 4 - Use it from a pipeline (Priority: P2)

A pipeline runs one command and gets a machine-readable record to archive and
for a later tool to judge.

**Why this priority**: #423 asks for it, and #424 consumes it.

**Independent Test**: run `--evidence --wait -o json` against checks that
pass, fail, time out and are superseded.

**Acceptance Scenarios**:

1. **Given** no new flag, **Then** requests, output, exit codes and required
   rights of `fathomctl run` are unchanged.
2. **Given** `--evidence`, **When** the run finishes, **Then** the JSON holds
   the complete record and nothing from an older result.
3. **Given** `--evidence` where the API server does not know the kind, **Then** the command
   fails and says so. It does not fall back to the annotation.

### User Story 5 - Turn it on, operate it, remove it (Priority: P3)

An administrator enables the feature, finds out who asked for a run, keeps
evidence that Fathom will delete, and later removes the feature cleanly.

**Why this priority**: it depends on the earlier stories.

**Independent Test**: follow the documented steps for one install method from
enabling to removal, and list what is left.

**Acceptance Scenarios**:

1. **Given** the capability is on and the CRD is missing, **When** the operator
   starts, **Then** check runs stay off, the log and a metric say why, and every
   other check works.
2. **Given** a finished record, **When** it is exported, **Then** it can be read
   without any other object.
3. **Given** a record, **When** its check is deleted, **Then** the record stays
   for the rest of its window.
4. **Given** `fathomctl uninstall --purge-crds`, **Then** the records are counted
   and removed, and saved first when `--export` was given.

### Edge Cases

- **Requests during a run** wait for the next evaluation. They never join one
  that has started.
- **A scheduled run** serves a request only if the request was seen before it
  started.
- **The annotation** replaced, removed or due at the same time has no effect on
  a request.
- **A slot is stuck**: with the operator off, nobody ends a request at its
  deadline. The caller may free a slot whose request is more than 30 seconds past
  its deadline.
- **The check's name is too long**: with a slot of 40 characters, names above 201
  characters do not fit. The API server refuses the request, and the CLI says why.
- **The name is taken**: a second request with the same name is refused, because
  a request cannot be changed. Two jobs that must overlap need two slots.
- **A request is deleted and its name reused**: the caller compares UIDs and does
  not take the new record for its own.
- **The check's status write loses a race** to an unrelated change: nothing was
  published, so the evaluation is repeated, at most five evaluations in all.
- **Writing the record fails**: the same record is written again. If the
  operator stops first, the next leader evaluates again.
- **The deadline passes while a result is being written**: whoever writes the
  outcome checks the deadline first, so the record says `TimedOut`.
- **The operator's cache is behind**: before deciding that a check is gone,
  recreated or changed, the operator reads it live. If its cached copy is older
  than the generation asked for, the request waits.
- **The check's own add-on capability is off**: `Rejected` with
  `CapabilityDisabled`.
- **The `check-runs` capability is off**: nobody answers. The request has no
  status, and the CLI says that no operator is serving requests.
- **A request restored from a backup**: if its check was recreated it ends
  `Superseded`; if there is no such check, `Rejected` with `CheckNotFound`.
  Only if the very same check still exists does it run again.
- **A deleted request** is not started. An evaluation already running completes
  and updates the check as usual.

## Requirements *(mandatory)*

### Functional Requirements

**Request**

- **FR-001**: A run MUST be requestable by creating one namespaced object that
  names one check in the same namespace by kind, name and UID.
- **FR-002**: A request MUST be immutable. Its own UID identifies it; there is
  no separate token.
- **FR-003**: A request MAY state the check's generation. If the check has
  moved past it, the request MUST end `Superseded` without running.
- **FR-004**: A request MUST have a deadline measured from its creation, with a
  documented default and maximum. Whoever decides an outcome MUST check it first,
  and MUST decide `TimedOut` once it has passed. The record states when it was
  decided. The first outcome the API server accepts stands.
- **FR-005**: The object's name MUST be determined by the kind, the check and a
  slot, without ambiguity, and the API server MUST enforce it. A kind that is not
  supported yet MUST be refused at creation.

**Evaluation**

- **FR-006**: An evaluation MUST serve a request only if the operator had seen
  the request before the evaluation started.
- **FR-007**: At most one on-demand evaluation per check MUST be in progress.
  Requests pending when it starts MAY share it. Each MUST get its own record
  with the shared run identity.
- **FR-008**: The gap between two on-demand evaluations of one check MUST be at
  least 10 seconds and at least as long as the last one took, as far as the operator
  remembers it: after a start or a change of leader, 10 seconds. At least two of the
  four built-in workers, and two of the four runtime slots, MUST never do
  on-demand work.
- **FR-009**: An on-demand evaluation MUST update the check's status, metrics
  and report history as a scheduled run does. It MUST NOT add a `HealthReport`
  when the verdict is unchanged.
- **FR-010**: A result MUST be recorded only after the API server accepted the
  check's own status write. That write MUST be guarded by the resource version of a
  read that showed the evaluated UID and generation, and MUST be sent even when the
  status is unchanged.
- **FR-011**: The operator MUST read the check live before ending a request as
  `Superseded`, or `Rejected` because the check is missing.

**Evidence**

- **FR-012**: A finished record MUST hold one outcome, `Completed`, `Failed`,
  `TimedOut`, `Superseded` or `Rejected`, and a machine-readable reason.
  Waiting and running requests MUST be distinguishable from these.
- **FR-013**: The record of a run that started MUST hold the run identity, the
  evaluated generation, and start and finish times. A verdict and coverage MUST
  be present only when the outcome is `Completed`. The API server MUST enforce that.
- **FR-014**: The content of a finished record MUST NOT change. The API server MUST enforce
  this.
- **FR-015**: Fathom MUST NOT ship a role that lets anyone but the operator write
  a `CheckRun`'s status.
- **FR-016**: Coverage MUST list every family the check can report, each with a
  state that separates evaluated, skipped and not reported, a result, and
  counts by result.
- **FR-017**: Coverage MUST list targets by family and object, with their
  results. A result that stands for several objects MUST be marked.
- **FR-018**: A record's status MUST be bounded in entries and bytes. The number
  of targets left out MUST be stated, including zero. The worst results MUST be
  kept first.
- **FR-019**: The record of a runtime-backed check MUST carry the definition
  revision and delegated authority from the moment the run starts, whatever its
  outcome.

**Delegation**

- **FR-020**: Permission to run MUST be grantable per named check and slot, by
  RBAC alone, without any write permission on the check.
- **FR-021**: Everything not granted MUST be refused by the API server, by
  default, whether or not the operator or any policy is present.
- **FR-022**: The number of requests a delegate can have stored MUST be limited at
  creation by its grant.
- **FR-023**: Removing the permission MUST stop new requests. The effect on
  accepted requests MUST be documented.

**Lifecycle and operation**

- **FR-024**: The operator's cache MUST NOT keep coverage or requester-supplied
  metadata.
- **FR-025**: The operator MUST keep a finished record for the whole retention
  window and delete it after.
- **FR-026**: Deleting a check MUST NOT delete its records. A delegate may be
  able to remove its own record early, and never another's. A missing record MUST be reported as
  missing evidence, which #424 blocks on.
- **FR-027**: The feature MUST be a capability that is off unless listed, works
  with every other capability off except the add-ons it runs, and brings its own
  permissions.
- **FR-028**: If the CRD or a permission it needs is still missing about 30 seconds
  after the operator starts, the feature MUST be unavailable with a clear message.
  It MUST NOT stop the operator.
- **FR-029**: Enabling, upgrading, disabling and uninstalling MUST be documented
  for Helm, kustomize, GitOps and `fathomctl`, including what happens to records.
  The documentation MUST say that OLM installs cannot turn it on.
- **FR-030**: The documentation MUST cover archiving a record, auditing the
  requester, and the trust boundary, with a minimal installation example.

**Compatibility and #424**

- **FR-031**: The annotation MUST keep working for existing callers, with the
  same rights and the same CLI behaviour and output.
- **FR-032**: The `v1` kinds MUST NOT gain fields for this feature.
- **FR-033**: The CLI output MUST let a policy tell, for each declared check,
  family and target: present and its result, skipped, not reported, aggregated,
  or left out of the record. It MUST do so without reading a `HealthReport` or
  the check's status.
- **FR-034**: When current-run evidence is unavailable, the CLI MUST say so, and
  MUST NOT substitute an older result. It MUST refuse a selection that it cannot
  prove complete.

### Key Entities

- **Run request (`CheckRun`)**: one request for one check, and its record.
- **Evaluation**: one execution of a check, with a run identity. It may satisfy
  several requests.
- **Coverage**: what an evaluation looked at, by family and target.
- **Slot**: the last part of a request's name. A grant names a check and a slot,
  and each slot holds one request at a time.

## Trust boundary

| Identity | May | May not |
| --- | --- | --- |
| Delegate | Create, read and remove requests and records under its own names | Change a check, run another, see or touch other names, write a record |
| Configuration owner | Edit checks. Grant names, if they hold `create` on `checkruns` | Write records |
| A person with `create` on all `checkruns` | Run any `AddonCheck` in the namespace, and take a delegate's free slot | Change a check, or remove another's record |
| Anyone with `patch`, `update` or `delete` on all `checkruns` | Remove or pin everyone's records | Change a record |
| Anyone with write access to `checkruns/status` | Write a false record. No role Fathom ships gives this | |
| Operator | Run requests. Write records, and delete expired ones | Create requests. Change check specs |
| Cluster administrator | Everything | Not constrained by this design |

Limits to document:

- RBAC protects records exactly as it protects every other status in the
  cluster, including the check's own. Roles with `*` on `fathom.skaphos.io`
  include `checkruns/status`. A record is not signed.
- A delegate that holds `delete` can remove its own record. Without `delete` it
  still can on some clusters ([research.md](research.md) R5). It cannot change a record
  or remove another's. If records must outlive the delegate's wishes, run a
  collector under another identity.
- A consumer of evidence trusts everyone who administers the namespace: they can
  grant rights on `checkruns/status`, or use the slot themselves. A pipeline that
  must not trust them needs its checks in a namespace of its own.
- A name can hold a different request tomorrow. Nothing, and #424 in particular,
  may look a record up by name alone. The UID returned at creation identifies it.
- OLM installs cannot enable the feature.
- A delegate can set metadata on its own request, such as a finalizer, which
  then has to be removed by hand before the object, its namespace or the CRD can
  go.
- Only named delegates are limited to their own records. What each verb allows with
  and without names is in
  [contracts/authorization.md](contracts/authorization.md#what-each-verb-allows).
- `create` without names is not limited in number, as for any other kind. Give it only
  to people, or add a `ResourceQuota`.
- Anyone who can patch a check can still trigger it with the annotation. Remove
  the old role when you move automation to named requests.

## Success Criteria *(mandatory)*

- **SC-001**: 20 consecutive passing requests give 20 records, no two
  sequential ones share a run identity, and no new `HealthReport` exists.
- **SC-002**: In every confusion case in research R2, the record is unfinished
  or names the correct outcome.
- **SC-003**: Every refusal in User Story 2 is made by a real API server in an
  automated test that runs without the operator.
- **SC-004**: Ten requests that the operator has seen during an evaluation that
  serves none of them are all served by one further evaluation.
- **SC-005**: No record's status exceeds 256 KiB, for any input.
- **SC-006**: While delegates request without pause, two built-in workers and two
  runtime slots never do on-demand work. No latency is promised.
- **SC-007**: Existing `fathomctl run` tests pass unmodified.
- **SC-008**: #424's questions about required checks, families and targets can
  be answered from one JSON document.

## Assumptions

- The cluster runs Kubernetes 1.35 or later, Fathom's minimum (#456).
- Spec 016 lets a capability ship off by default, and makes no permission check
  at start.
- #460 is merged before runtime-backed checks are served.

## Later

- `ClusterHealth` as a selection for evidence, once it can be resolved completely.
- `DNSCheck`, after #394. It needs a target qualifier for the record type and
  resolver, and a count of targets the run did not reach.
- `NodeCertificateCheck` and `NodeHealthCheck`, after #343. A run restarts
  agents, so it needs its own gap, and the template must not change again when
  the run ends.
- A verified requester name in the record. Until then the slot in the name and the
  API server's audit log say who asked.
- A wider role for people who may run every check in a namespace.

## Out of scope

- The qualification policy (#424), approvals and audit storage.
- Signing records.
- Derived kinds and requests across namespaces.
- Removing the annotation.
