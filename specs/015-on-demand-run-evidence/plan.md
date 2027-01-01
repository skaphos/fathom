<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Implementation Plan: On-Demand Run Evidence and Delegated Run Requests

**Branch**: `docs/423-on-demand-run-spec` | **Date**: 2027-01-01 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/015-on-demand-run-evidence/spec.md`,
with decisions D1 to D7 accepted on 2027-01-01.

## Summary

Add `CheckRun`, a namespaced `v1alpha1` kind. Creating one requests a run of one
`AddonCheck`. Creation is allowed only to identities that hold the verb `run` on
that check, and status writes only to the operator, both through an admission
policy whose continuity the operator can prove. The check's reconciler or runtime
worker serves pending requests and writes their final records. `fathomctl run
--evidence` creates requests and prints the records. The feature is a spec 016
capability, off unless named.

## Technical Context

**Language/Version**: Go, as in `go.mod`

**Primary Dependencies**: existing only. No new module

**Storage**: one CRD, `fathom.skaphos.io/v1alpha1` `CheckRun`

**Testing**: stdlib tests for the pure parts and the CLI; envtest with
impersonated users for the policy and controllers; e2e in kind

**Target Platform**: the operator image and the `fathomctl` archives. Minimum
Kubernetes version as settled by #445

**Performance Goals**: four API writes per request beyond the run itself; no
delay to scheduled checks (FR-008)

**Constraints**: no `v1` schema change, no webhook, no finalizer, off by default,
`internal/cli` import boundary unchanged

**Scale/Scope**: one kind, one reconciler, one policy, hooks in the `AddonCheck`
reconciler and runtime worker, one CLI flag, one option, one capability

## Constitution Check

*GATE: passed before Phase 0 and re-checked after Phase 1.*

| Principle or constraint | Evidence | Result |
| --- | --- | --- |
| I. Explicit state | Request and result are an object. The policy mark is an annotation, but it is provenance of a policy, not health | Pass |
| II. Git as desired state | A request is an action. Delegation is RBAC, which is committed | Pass |
| III. Deterministic | Coverage order, folding and truncation are defined. Artifacts are generated | Pass |
| IV. Kubernetes-native | CRD, status, RBAC, admission policy | Pass |
| V. Compose | Works with `kubectl` alone. Archiving and signing stay outside | Pass |
| VI. Evidence-grade audit | Target, generation, outcome, reason and gaps are in the record. The actor is in the API server's audit log | Pass |
| VII. Read-only degradation | Records stay readable with the operator down. Requests wait rather than return old data | Pass |
| IX. Honest scope | Left-out targets are counted. `NotReported` does not guess. Limits and assumptions are stated | Pass |
| `ClusterHealth` contract | Untouched | Pass |
| Bounded reconciliation | One evaluation per check, half the workers, size and count limits, prune budget | Pass |
| Minimal RBAC | Permissions exist only with the capability. Policy access is by name where RBAC allows it | Pass |
| API versioning standard | New kind at `v1alpha1`, `v1` unchanged | Pass |

No violations, so there is no Complexity Tracking table.

## Project Structure

### Documentation (this feature)

```text
specs/015-on-demand-run-evidence/
├── spec.md, research.md, data-model.md, plan.md, quickstart.md, tasks.md
├── contracts/
│   ├── checkrun-api.md       # guarantees, kubectl procedure, archiving
│   ├── authorization.md      # permissions, policy, revocation, audit
│   ├── operations.md         # enable, disable, downgrade, uninstall
│   └── cli-evidence.md       # flag, envelope, what #424 reads
└── checklists/requirements.md
```

### Source Code (repository root)

```text
api/v1alpha1/checkrun_types.go             # NEW kind
internal/checkrun/                         # NEW, pure, no Kubernetes client
├── coverage.go                            #   fold, order, bound
└── limits.go                              #   count and size limits, gap
internal/controller/
├── checkrun_policy.go                     # NEW: policy, verification, mark
├── checkrun_controller.go                 # NEW: refuse, deadline, limits, prune
├── checkrun_evidence.go                   # NEW: pending set, start and final records
├── addoncheck_controller.go               # serve requests in the built-in path
└── addoncheck_runtime.go                  # serve requests in the runtime path
internal/capability/                       # check-runs entry (package from spec 016)
internal/app/options.go, run.go            # window option, cache transform, CRD probe, setup
internal/cli/run_evidence.go               # NEW: --evidence
internal/cli/lifecycle_cleanup.go          # policy, CheckRun in purge, separate archive
config/rbac/, config/components/capabilities/check-runs/, deploy/helm/, config/manifests/
docs/adr/, docs/reference/, docs/guides/
test/e2e/checkrun_test.go                  # NEW
```

**Structure Decision**: the request reconciler ends requests that need no
evaluation. The check's reconciler or worker is the only writer of start and
final records for runs, through one helper, so the order in research R7 exists in
one place. If a deadline and a result race, the schema rule keeps the first.

## Design notes

- **Waking the check**: the `AddonCheck` controller watches `CheckRun` and maps
  only waiting requests to their check, so the operator's own status writes do
  not cause reconciles.
- **Pending requests may come from the cache**: one the cache has not seen waits
  for the next evaluation, which is always safe.
- **Policy reads** use an uncached client and happen once per evaluation and
  prune pass, not once per request. The dry run that yields the expected spec
  happens when leadership starts and when a comparison fails.
- **Cache options** name `CheckRun` only when the capability is on and a live
  list succeeded (research R8, R11). Otherwise the manager would not start.
- **Worker share**: a non-blocking semaphore of two. Without a slot the check is
  requeued. A scheduled run that is due anyway serves pending requests without a
  slot.
- **Shared with the annotation**: one evaluation may consume a due token and
  serve requests. The token's own rules do not change.

## Delivery

Seven pull requests, in [tasks.md](tasks.md). Each leaves `main` releasable: the
first four add code that nothing reaches, or a CRD that nothing serves, and the
default install does not change in any of them.

| PR | Content | Needs |
| --- | --- | --- |
| 1 | Kind, CRD, install and uninstall support, ADR | #445 for the version floor |
| 2 | Admission policy and verification, not wired | 1 |
| 3 | Limits and request reconciler, not wired | 2 |
| 4 | Coverage and built-in evaluation, not wired | 3, #444 |
| 5 | Capability, cache wiring, permissions, docs, e2e. **First usable release** | 4, spec 016's capability switch |
| 6 | Runtime-backed checks | 5, #443 |
| 7 | `fathomctl run --evidence`. #424 can start | 5 |

6 and 7 are independent of each other. Every PR that touches API types,
controllers or `internal/app/run.go` needs a full `kind e2e` run. That is PRs 1
to 6. PR 7 needs the core shard.

## Risks

| Risk | Mitigation |
| --- | --- |
| Spec 016 slips | PRs 1 to 4 do not need it. PR 5 waits. The capability is not replaced by a private switch |
| Other tooling keeps rewriting the policy | Requests are refused, never run unchecked. The metric and the log name the reason |
| Changes to the check reconciler alter scheduled runs | No pending request, no new behaviour. Existing tests run with the capability on |
| The record does not fit #424 | PR 7 is reviewed against the table in `contracts/cli-evidence.md`. The kind is alpha |
