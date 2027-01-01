<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Feature Specification: On-Demand Run Evidence and Delegated Run Requests

**Feature Branch**: `docs/423-on-demand-run-spec`

**Created**: 2027-01-01

**Status**: Accepted. Reviewed adversarially, and the
[decisions](#decisions) were accepted on 2027-01-01 by Shawn Stratton.

**Input**: One specification for #423 (completion evidence for each on-demand
run) and #426 (let automation request a run without rights to edit the check),
so that #424 (strict qualification policy in the CLI) can be built on it.

**Tracks**: skaphos/fathom#423, #426. Enables #424. Depends on
`016-capability-selection` (#422). Related: #323, #443, #444, #445.

## Summary

Today a run is requested by annotating the check, and completion is inferred
from one status field. The caller needs `patch` on the check, so it can also
edit the spec. The check has one trigger slot and keeps no history of requests.
Nothing says what a run covered unless the verdict changed.

This feature adds a request object, `CheckRun`. One object is one request. Its
`spec` names the check. Its `status`, written only by the operator, is the
final record of what that request produced. The object's own UID identifies the
request and replaces the trigger token. The right to run a check is an RBAC
verb, `run`, on the named check. The annotation keeps working.

The first version serves `AddonCheck` only, built-in and runtime-backed.

## Decisions

Accepted on 2027-01-01 by Shawn Stratton.

| # | Decision | Accepted answer | What the alternative would have meant |
| --- | --- | --- | --- |
| D1 | Where the request and its evidence live | A namespaced `v1alpha1` `CheckRun`, one object per request | Status fields on the `v1` kinds freeze the format in a stable API and leave only a policy between a CI token and the spec. A standing trigger object is cheaper, but has one slot (research R4) |
| D2 | How "may run this check" is enforced | RBAC verb `run` on the named check, tested by an admission policy. Without the policy in force, nothing runs | `create` alone would let a delegate run every check in the namespace |
| D3 | Overlapping requests | May share one evaluation that starts after the operator saw all of them. Each gets its own record | One evaluation each: longer queues, no better evidence |
| D4 | CLI | Opt-in `fathomctl run --evidence`, no silent fallback | A new default would break identities bound to today's runner role and change the JSON |
| D5 | Kinds in the first version | `AddonCheck` only | More kinds would hold #423 behind #394 and #343 |
| D6 | On by default | No. A spec 016 capability, `check-runs`, that is off unless named | On by default, plain `helm upgrade` installs would be asked for a CRD they do not have |
| D7 | Retention | 24 hours. At a limit, new requests are refused; existing records are not evicted | Eviction would let one delegate remove another's evidence |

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

1. **Given** an identity allowed to run `coredns`, **When** it requests that
   check, **Then** the request is accepted and it can read its record.
2. **Given** the same identity, **When** it requests another check, **Then**
   the API server refuses.
3. **Given** the same identity, **When** it tries to change the check's spec,
   annotations, labels, owner references, finalizers or status, **Then** every
   attempt is refused.
4. **Given** any identity other than the operator, **When** it writes a
   record's status, **Then** the API server refuses.
5. **Given** the `run` right is removed, **When** the identity asks again,
   **Then** the request is refused.
6. **Given** the admission policy was missing, altered or replaced when a
   request was created, **Then** the operator does not run that request.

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
2. **Given** more targets than fit, **When** a run completes, **Then** the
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
3. **Given** `--evidence` where the feature is not served, **Then** the command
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
4. **Given** `fathomctl uninstall`, **Then** the admission policy is removed,
   and with `--purge-crds` the records are counted, saved and removed.

### Edge Cases

- **Requests during a run** wait for the next evaluation. They never join one
  that has started.
- **A scheduled run** serves a request only if the request was seen before it
  started.
- **The annotation** replaced, removed or due at the same time has no effect on
  a request.
- **The check's status write loses a race** to an unrelated change: nothing was
  published, so the evaluation is repeated, at most five times.
- **Writing the record fails**: the same record is written again. If the
  operator stops first, the next leader evaluates again.
- **The operator's cache is behind**: before deciding that a check is gone,
  recreated or changed, the operator reads it live. If its cached copy is older
  than the generation asked for, the request waits.
- **The check's own add-on capability is off**: `Rejected` with
  `CapabilityDisabled`.
- **The `check-runs` capability is off**: nobody answers. The request has no
  status, and the CLI says that no operator is serving requests.
- **A request restored from a backup** names the UID of a check that no longer
  exists, so it ends `Superseded` instead of running.
- **A deleted record** is not started. An evaluation already running completes
  and updates the check as usual.
- **The policy is being verified**, for about 30 seconds after the capability is
  first enabled, the policy was touched, or an operator upgrade changed it:
  requests show `VerifyingPolicy`, and are then refused with a message to ask
  again.
- **A limit is reached**: new requests end `Rejected` with `TooManyRequests`.
  Nothing else is affected.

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
  documented default and maximum. A request past it MUST end `TimedOut`.
- **FR-005**: A kind that is not supported yet MUST be refused at creation.

**Evaluation**

- **FR-006**: An evaluation MUST serve a request only if the operator had seen
  the request before the evaluation started.
- **FR-007**: At most one on-demand evaluation per check MUST be in progress.
  Requests pending when it starts MAY share it. Each MUST get its own record
  with the shared run identity.
- **FR-008**: The gap between two on-demand evaluations of one check MUST be at
  least 10 seconds and at least as long as the last one took. On-demand work
  MUST use at most half of the workers, so scheduled checks keep running.
- **FR-009**: An on-demand evaluation MUST update the check's status, metrics
  and report history as a scheduled run does. It MUST NOT add a `HealthReport`
  when the verdict is unchanged.
- **FR-010**: A result MUST be recorded only if the check still has the UID and
  generation that were evaluated, and only after the check's own status write
  was accepted.
- **FR-011**: The operator MUST read the check live before ending a request as
  `Superseded`, or `Rejected` because the check is missing.

**Evidence**

- **FR-012**: A finished record MUST hold one outcome, `Completed`, `Failed`,
  `TimedOut`, `Superseded` or `Rejected`, and a machine-readable reason.
  Waiting and running requests MUST be distinguishable from these.
- **FR-013**: The record of a run that started MUST hold the run identity, the
  evaluated generation, and start and finish times. A verdict and coverage MUST
  be present only when the outcome is `Completed`.
- **FR-014**: A finished record MUST never change. The API server MUST enforce
  this.
- **FR-015**: The API server MUST accept a write to a record's status only from
  the operator's own account. Fathom MUST NOT ship a role that lets anyone edit
  or administer `CheckRun`s.
- **FR-016**: Coverage MUST list every family the check can report, each with a
  state that separates evaluated, skipped and not reported, a result, and
  counts by result.
- **FR-017**: Coverage MUST list targets by family and object, with their
  results.
- **FR-018**: A record MUST be bounded in entries and bytes. The number of
  targets left out MUST be stated, including zero. The worst results MUST be
  kept first.
- **FR-019**: The record of a runtime-backed check MUST carry the definition
  revision and delegated authority that produced it.

**Delegation**

- **FR-020**: Permission to run MUST be grantable per named check, in RBAC,
  without any write permission on the check.
- **FR-021**: The API server MUST refuse a request whose creator lacks it,
  whether or not the operator is available. It MUST also refuse requests with
  finalizers, owner references or excessive metadata.
- **FR-022**: The operator MUST run a request only if it can show that the
  expected policy was in force when the request was created. It MUST detect a
  policy that was edited and reverted, deleted and restored, or repaired by
  other tooling, and MUST NOT compare clocks to do so. An unchanged policy MUST
  NOT delay requests after a restart or a change of leader. Before the policy was
  first confirmed, no record but a refusal may exist.
- **FR-023**: Removing the permission MUST stop new requests. The effect on
  accepted requests MUST be documented.

**Limits and lifecycle**

- **FR-024**: The number of records and their total size MUST be limited per
  check, per namespace and for the cluster. At a limit, new requests MUST be
  refused. One check's limit MUST be a small part of the namespace's. Refused
  requests MUST be limited per check, so that one check's refusals do not
  displace another's.
- **FR-025**: The record of a run MUST be kept for the whole retention window,
  whatever else is requested, and deleted after it.
- **FR-026**: Deleting a check MUST NOT delete its records.
- **FR-027**: The operator MUST NOT hold coverage in memory for records it is
  not writing.

**Operation**

- **FR-028**: The feature MUST be a capability that is off unless named, works
  with both node checks off, and brings its own permissions.
- **FR-029**: If the CRD, the admission policy API, a needed permission or the
  operator's own account name is not available, the feature MUST be unavailable
  with a clear message. It MUST NOT stop the operator.
- **FR-030**: Enabling, upgrading, disabling and uninstalling MUST be documented
  for Helm, kustomize, GitOps and `fathomctl`, including what happens to records
  and to unfinished requests. The documentation MUST say that OLM installs cannot
  turn it on.
- **FR-031**: The documentation MUST cover archiving a record, auditing the
  requester, and the trust boundary, with a minimal installation example.

**Compatibility and #424**

- **FR-032**: The annotation MUST keep working for existing callers, with the
  same rights and the same CLI behaviour and output.
- **FR-033**: The `v1` kinds MUST NOT gain fields for this feature.
- **FR-034**: The CLI output MUST let a policy tell, for each declared check,
  family and target: present and its result, skipped, not reported, or left out
  of the record. It MUST do so without reading a `HealthReport` or the check's
  status.
- **FR-035**: When current-run evidence is unavailable, the CLI MUST say so and
  MUST NOT substitute an older result.

### Key Entities

- **Run request (`CheckRun`)**: one request for one check, and its record.
- **Evaluation**: one execution of a check, with a run identity. It may satisfy
  several requests.
- **Coverage**: what an evaluation looked at, by family and target.
- **Run permission**: the RBAC verb `run` on a named check.

## Trust boundary

| Identity | May | May not |
| --- | --- | --- |
| Delegate | Create requests for checks it holds `run` on. Read records in the namespace | Change a check, run another, write or delete records |
| Configuration owner | Edit checks. Grant `run`, if they hold it | Write records |
| Anyone with RBAC on `checkruns/status` | Nothing more | Write records: the policy refuses everyone but the operator's account |
| Operator | Run accepted requests. Write records, and delete expired ones | Create requests. Change check specs |
| Cluster administrator | Everything, including changing the policy or acting as the operator | Not constrained by this design |

Limits to document:

- A delegate that can read `checkruns` can read every record in the namespace,
  including target names other people's runs found.
- Everyone who may run a check shares its limit. One noisy pipeline can fill it
  and block every other requester of that check for up to the retention window. A
  delegate of eight or more checks can do the same to its namespace. Neither can
  remove a record. A `ResourceQuota` does not prevent this; separate checks or
  namespaces, or removing the right, do.
- While the policy is absent, someone with RBAC on `checkruns/status` can write a
  false record, and it survives after the policy is back. The operator looks for
  this at least every 10 minutes and logs it. Only an administrator can remove
  the policy.
- Anyone who can patch a check can still trigger it with the annotation. Remove
  the old role when you move automation to `run`.
- A record is as trustworthy as the cluster's API server and RBAC. It is not
  signed.

## Success Criteria *(mandatory)*

- **SC-001**: 20 consecutive passing requests give 20 records, no two
  sequential ones share a run identity, and no new `HealthReport` exists.
- **SC-002**: In every confusion case in research R2, the record is unfinished
  or names the correct outcome.
- **SC-003**: Every refusal in User Story 2 is made by a real API server in an
  automated test.
- **SC-004**: Ten requests created during an evaluation are all served by one
  further evaluation.
- **SC-005**: No record exceeds 256 KiB, and no check exceeds 4 MiB, for any
  input.
- **SC-006**: A delegate that sends requests as fast as it can does not remove
  another identity's record, and does not delay another check's scheduled run
  beyond its interval.
- **SC-007**: Existing `fathomctl run` tests pass unmodified.
- **SC-008**: #424's questions about required checks, families and targets can
  be answered from one JSON document.

## Assumptions

- The cluster serves `ValidatingAdmissionPolicy` `v1`. The minimum Kubernetes
  version is the one #445 settles.
- One Fathom installation per cluster has the capability on. The policy is
  cluster-scoped and names one operator account.
- Spec 016 lets a capability ship off by default, and makes no permission check
  at start.
- #443 is fixed before runtime-backed checks are served.

## Later

- `DNSCheck`, after #394. It needs a target qualifier for the record type and
  resolver, and a count of targets the run did not reach.
- `NodeCertificateCheck` and `NodeHealthCheck`, after #343. A run restarts
  agents, so it needs its own gap, and the template must not change again when
  the run ends.
- A verified requester name in the record. Until then the API server's audit
  log says who asked.

## Out of scope

- The qualification policy (#424), approvals and audit storage.
- Signing records.
- Derived kinds and requests across namespaces.
- Removing the annotation.
