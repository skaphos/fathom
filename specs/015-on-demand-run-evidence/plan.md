<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Implementation Plan: On-Demand Run Evidence and Delegated Run Requests

**Branch**: `docs/423-on-demand-run-spec` | **Date**: 2027-01-01 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/015-on-demand-run-evidence/spec.md`,
with decisions D1 to D7 accepted on 2027-01-01. D2 and D7 were changed after the
pull request review, and the change was accepted the same day.

## Summary

Add `CheckRun`, a namespaced `v1alpha1` kind. Creating one requests a run of one
`AddonCheck`. Its name states the check and a slot, so an RBAC rule with
`resourceNames` grants exactly that and nothing else. The check's reconciler or
runtime worker serves pending requests and writes their final records. `fathomctl
run --evidence` creates requests and prints the records. The feature is a spec 016
capability, off unless listed.

## Technical Context

**Language/Version**: Go, as in `go.mod`

**Primary Dependencies**: existing only. No new module

**Storage**: one CRD, `fathom.skaphos.io/v1alpha1` `CheckRun`

**Testing**: stdlib tests for the pure parts and the CLI; envtest with
impersonated users for delegation, and for controllers; e2e in kind

**Target Platform**: the operator image and the `fathomctl` archives.
Kubernetes 1.35 or later (#456)

**Performance Goals**: four API writes per request beyond the run itself; half
of the workers never do on-demand work (FR-008)

**Constraints**: no `v1` schema change, no webhook, no admission policy, no
finalizer, off by default, `internal/cli` import boundary unchanged

**Scale/Scope**: one kind, one reconciler, hooks in the `AddonCheck` reconciler and
runtime worker, one adapter detail key, one CLI flag, one option, one capability

## Constitution Check

*GATE: passed before Phase 0 and re-checked after Phase 1.*

| Principle or constraint | Evidence | Result |
| --- | --- | --- |
| I. Explicit state | Request and result are an object. What a name means is enforced by the schema | Pass |
| II. Git as desired state | A request is an action. Delegation is RBAC, which is committed | Pass |
| III. Deterministic | Coverage order, folding and truncation are defined. Artifacts are generated | Pass |
| IV. Kubernetes-native | CRD, status, RBAC, server-side apply | Pass |
| V. Compose | Works with `kubectl` alone. Archiving and signing stay outside | Pass |
| VI. Evidence-grade audit | Target, generation, outcome, reason and gaps are in the record. The actor is in the API server's audit log, and the slot names the delegate | Pass |
| VII. Read-only degradation | Records stay readable with the operator down. Requests wait rather than return old data | Pass |
| IX. Honest scope | Left-out targets are counted and aggregates marked. `NotReported` does not guess. Limits and assumptions are stated | Pass |
| `ClusterHealth` contract | Untouched | Pass |
| Bounded reconciliation | One evaluation per check, half the workers, 50 requests per evaluation, prune budget | Pass |
| Minimal RBAC | Permissions exist only with the capability, and cover only `checkruns` | Pass |
| API versioning standard | New kind at `v1alpha1`, `v1` unchanged | Pass |

No violations, so there is no Complexity Tracking table.

## Project Structure

### Documentation (this feature)

```text
specs/015-on-demand-run-evidence/
├── spec.md, research.md, data-model.md, plan.md, quickstart.md, tasks.md
├── contracts/
│   ├── checkrun-api.md       # guarantees, kubectl procedure, archiving
│   ├── authorization.md      # permissions, roles, revocation, audit
│   ├── operations.md         # enable, disable, downgrade, uninstall
│   └── cli-evidence.md       # flag, envelope, what #424 reads
└── checklists/requirements.md
```

### Source Code (repository root)

```text
api/v1alpha1/checkrun_types.go             # NEW kind
pkg/adapter/adapter.go                     # new detail key for aggregates
internal/adapter/declarative/              # set it where one result stands for many objects
internal/checkrun/coverage.go              # NEW, pure: fold, order, bound
internal/controller/
├── checkrun_controller.go                 # NEW: refuse, deadline, prune
├── checkrun_evidence.go                   # NEW: pending set, start and final records, gap
├── addoncheck_controller.go               # serve requests in the built-in path
└── addoncheck_runtime.go                  # serve requests in the runtime path
internal/capability/                       # check-runs entry (package from spec 016)
internal/app/options.go, run.go            # window option, start probe, cache entry, setup
internal/cli/run_evidence.go               # NEW: --evidence
internal/cli/lifecycle_cleanup.go, uninstall.go   # CheckRun in purge, separate archive
config/, deploy/helm/                      # CRD, capability roles, kustomize component
docs/adr/, docs/reference/, docs/guides/
test/e2e/checkrun_test.go                  # NEW
```

**Structure Decision**: the request reconciler ends requests that need no
evaluation. The check's reconciler or worker is the only writer of start records
and of results. One helper writes every outcome, checks the deadline first, and
keeps the order of research R7 in one place.

## Design notes

- **Waking the check**: the `AddonCheck` controller watches `CheckRun`, only when
  the evidence helper is set, and maps only waiting requests to their check, so the
  operator's own status writes do not cause reconciles.
- **Pending requests may come from the cache**: one the cache has not seen waits
  for the next evaluation, which is always safe.
- **Status writes** are patches that carry the resource version. The cached copy is
  reduced (research R6) and is never written back.
- **Worker share**: a non-blocking semaphore of two. An evaluation needs a slot to
  serve requests, scheduled ones too. Without a slot the requests wait, and a scheduled
  run goes ahead without them.
- **Shared with the annotation**: one evaluation may consume a due token and
  serve requests. The token's own rules do not change.

## Delivery

Seven pull requests, in [tasks.md](tasks.md). Each leaves `main` releasable. Only the
last one depends on spec 016.

The CRD ships from PR 1, because every install method takes all generated CRDs. Until
PR 7 the API server accepts a `CheckRun` and nothing answers it. No shipped role can
create one, and the release notes say so.

| PR | Content | Can start | Merges after |
| --- | --- | --- | --- |
| 1 | Kind, CRD, delegation tests, uninstall support, ADR | **Now** | #456, which makes 1.35 the minimum |
| 2 | Coverage and the aggregate mark | **Now**, types from PR 1 | 1 |
| 3 | Request reconciler, not wired | After PR 1 | 1 |
| 4 | Built-in evaluation, not wired | After PR 3 | 2, 3, #444 |
| 5 | Runtime-backed evaluation, not wired | After PR 4 | 4, #460 |
| 6 | `fathomctl run --evidence`, not registered | After PR 1 | 1 |
| 7 | Enable: capability, permissions, wiring, docs, e2e, flag registered | After PR 5 | 5, 6, 016 PR 3 (switch and Helm) and 016 PR 4 (kustomize) |

PRs 1 to 5 and 7 touch API types, controllers or `internal/app/run.go` and need a
full `kind e2e` run. PR 6 needs the core shard.

## Risks

| Risk | Mitigation |
| --- | --- |
| Spec 016 slips | PRs 1 to 6 do not need it. Only PR 7 waits |
| Kubernetes changes how it authorizes an apply that creates | T004 runs on every supported minor, and a test keeps that list complete. The failure mode is refusal |
| A grant is given without `resourceNames` | The documentation leads with the named grant and warns against the other. Fathom ships no such role |
| Changes to the check reconciler alter scheduled runs | No helper, no new behaviour. Existing tests run with the capability on |
| The record does not fit #424 | PR 6 is reviewed against the table in `contracts/cli-evidence.md`. The kind is alpha |
