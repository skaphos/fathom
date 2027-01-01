<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Tasks: On-Demand Run Evidence and Delegated Run Requests

**Input**: Design documents from `specs/015-on-demand-run-evidence/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md

**Tests**: Included. The constitution requires direct coverage for new
behaviour, and SC-003 requires refusals to be proven on a real API server.

**Organization**: One phase is one pull request. Each leaves `main` releasable
with the default install unchanged. Stories are spread over phases because the
request, the boundary around it and the evidence are only safe together.

| Story | Delivered by |
| --- | --- |
| US1 evidence for this run | PR 3, 4, 5; runtime-backed in PR 6 |
| US2 delegation | PR 2, enforced in PR 5 |
| US3 coverage | PR 4, visible in PR 5 |
| US4 pipeline use | PR 7 |
| US5 operate and remove | PR 1 and 5 |

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can run in parallel (different files, no dependency on an unfinished task)
- **[Story]**: US1 to US5 as in spec.md. Setup, foundational and polish tasks have none
- Paths are repository-relative. "Run the gates" means `go -C tools tool task ci`, `crd-compat` and `verify-generated`, and the full `kind e2e` workflow on the pull request. Every phase touches API types, controllers or `internal/app/run.go`, except PR 7, where the core shard is enough

---

## Phase 1: Setup

**Purpose**: Settle what other work decides.

- [ ] T001 Record in `specs/015-on-demand-run-evidence/checklists/baseline.md` the base commit, the gate results, the minimum Kubernetes version from #445, and the state of #443, #444 and spec 016
- [ ] T002 Confirm with `specs/016-capability-selection/` that a capability may ship off and stays off with `capabilities.unlisted=default`, that `check-runs` is its name, and that no permission check runs at start. Record any difference in `specs/015-on-demand-run-evidence/contracts/operations.md`

---

## Phase 2: Foundational, the kind (PR 1)

**Purpose**: The CRD exists everywhere and can be installed and removed. Nothing serves it.

**Releasable because**: an unused CRD changes no behaviour and no permission of the operator.

- [ ] T003 Define `CheckRun` in `api/v1alpha1/checkrun_types.go` with every field, bound and enum in data-model.md: `checkRef.kind` enum `AddonCheck`; `checkRef.name` 1 to 253; `checkRef.uid` required, 1 to 128; `checkGeneration` at least 1; `timeout` default `1h`, `10s` to `24h`; `targets` at most 1000; `families` at most 64; `totalTargets` and `omittedTargets` required; the two object-root rules; printer columns check, outcome, verdict, age. Register it in the scheme and in `PROJECT`
- [ ] T004 Generate CRD, deepcopy, Helm CRD copy and API reference (`go -C tools tool task manifests generate helm:sync docs:api-ref`); add the CRD to `config/crd/kustomization.yaml` and as an owned kind in `config/manifests/bases/fathom.clusterserviceversion.yaml`
- [ ] T005 [P] Test the schema in envtest in `internal/controller/checkrun_schema_test.go`: missing UID and other kinds refused; `spec` immutable; a finished status cannot be changed, cleared or removed; a 1000-target record is accepted. Run it on the minimum Kubernetes version and on the pinned one
- [ ] T006 [US5] Add `CheckRun` to `purgeKinds` and `fathom-checkrun-authorization` (policy and binding) to `operatorCreatedObjects` in `internal/cli/lifecycle_cleanup.go`. Write `CheckRun`s complete, with status, to a separate archive file, and leave them out of the re-appliable export. Extend the permission pre-check and plan output
- [ ] T007 [P] [US5] Test in `internal/cli/lifecycle_cleanup_test.go`: purge counts, archives and deletes `CheckRun`s; the re-appliable export has none; the policy and binding are deleted; both work when neither exists
- [ ] T008 [P] Write the ADR `docs/adr/NNNN-checkrun-request-object.md` (next free number) for D1 and D2, including the standing trigger alternative from research R4
- [ ] T009 State in `docs/reference/api-versioning.md` that `CheckRun` is alpha and not served yet. Run the gates

**Checkpoint**: `fathomctl install`, `upgrade` and `uninstall --purge-crds` handle the kind.

---

## Phase 3: User Story 2 - The admission policy (PR 2, P1)

**Goal**: Only holders of `run` can request, only the operator can write records, and the operator can prove the policy was in force.

**Independent Test**: envtest with impersonated users, calling the code directly.

**Releasable because**: no controller calls it, and the operator gets no permission.

- [ ] T010 [US2] Write refusal tests first in `internal/controller/checkrun_policy_test.go` on a real API server: another check; `run` removed; finalizers and owner references on create and on update; 17 labels, 9 annotations, a 1025-character annotation; a status write by an administrator; and, for the delegate, patches to the check's spec, annotations, labels, owner references, finalizers and status (SC-003)
- [ ] T011 [US2] Build the policy and binding in `internal/controller/checkrun_policy.go` as contracts/authorization.md defines them, with the operator's username from a self subject review and refusal messages that name the check, the verb and the namespace
- [ ] T012 [US2] Write verification tests first in `internal/controller/checkrun_policy_verify_test.go`. Each of these ends with the request created while the policy was not in force refused: policy or binding deleted; spec edited and reverted; restored from a backup that includes the mark; repaired by other tooling; changed during the wait; a refusal that fails once; a crash after each step of research R6; an operator upgrade that changes the policy. Without a mark, a finished record blocks serving and a `Rejected` one does not. A running operator that recreates a deleted binding keeps the old mark and does not block. A restart and a change of leader cause no new verification, on the minimum and the pinned Kubernetes version
- [ ] T013 [US2] Implement verification in `internal/controller/checkrun_policy.go` as in research R6: expected spec from a server-side dry-run update, compared as unstructured objects; repair; wait 30 seconds with the waiting reason `VerifyingPolicy`; refuse every unfinished request from a live list, repeating until all refusals succeeded, with a message that says to ask again; without a mark require that no record but `Rejected` exists; read both again; then write `fathom.skaphos.io/policy-verified` with both UIDs and generations. Use an uncached client and compare no timestamps
- [ ] T014 [US2] Add `InForce`, the live check made before each evaluation and on each prune pass, to `internal/controller/checkrun_policy.go`, with a test that it fails for every case in T012. Run the gates

**Checkpoint**: the boundary is proven before anything can use it.

---

## Phase 4: User Story 1 - Limits and the request reconciler (PR 3, P1)

**Goal**: End every request that needs no evaluation, and keep records within limits.

**Independent Test**: unit tests for limits; envtest with the reconciler started by the test.

**Releasable because**: the manager does not start it.

- [ ] T015 [P] [US1] Implement limits and gap with table tests in `internal/checkrun/limits.go` and `internal/checkrun/limits_test.go`: 10 unfinished per check, each counted as 256 KiB; 4 MiB and 500 records per check name; 20 `Rejected` per check name; 32 MiB per namespace; 256 MiB per cluster; gap at least 10 seconds and at least the last duration. Cover each boundary, a recreated check, and one check never exceeding an eighth of its namespace
- [ ] T016 [US1] Keep the package free of Kubernetes clients with an import test in `scripts/checkrun_import_boundary_test.go`
- [ ] T017 [P] [US1] Write lifecycle tests first in `internal/controller/checkrun_controller_test.go` for FR-004: a request past its deadline ends `TimedOut`, waiting and running, with the matching reason; the default, `10s` and `24h` apply; a late result does not change it
- [ ] T018 [P] [US1] Write retention tests first in `internal/controller/checkrun_retention_test.go` for FR-025 and FR-026: nothing is removed before the window ends, including while another identity floods requests; records go after it; at each limit new requests are `TooManyRequests` and earlier records are intact; deleting the check leaves its records; `Rejected` records go after 10 minutes and above 20 per check name, without touching another check's; each pass respects its write budget
- [ ] T019 [P] [US1] Write stale-cache tests first in `internal/controller/checkrun_target_test.go` for FR-011: cached check missing, older, or with another UID while the live one matches: the request waits. Live check missing, recreated or newer: `CheckNotFound`, `CheckDeleted`, `CheckRecreated`, `GenerationChanged`
- [ ] T020 [US1] Implement the reconciler in `internal/controller/checkrun_controller.go`: policy gate, limits, target resolution with the live read, blocking reasons from the check, `CapabilityDisabled`, `UnsupportedCheck` for runtime-backed checks, deadlines, waiting reasons, and a prune pass at least every 10 minutes that also checks the policy. Run the gates

**Checkpoint**: everything except running works in envtest.

---

## Phase 5: User Stories 1 and 3 - Coverage and built-in evaluation (PR 4, P1)

**Goal**: A pending request makes the check run, and its record, with bounded coverage, is written in the safe order.

**Independent Test**: unit and fuzz tests for coverage; envtest with the reconcilers started by the test.

**Releasable because**: the manager passes no evidence helper, and without one the reconciler behaves as before.

- [ ] T021 [P] [US3] Write tests first in `internal/checkrun/coverage_test.go`: family states `Evaluated`, `Skipped`, `NotReported`; counts include omitted results; results for one family and object fold to the worst with `checks`; rollups set the family result and are no targets; order is worst first, then family, kind, namespace, name
- [ ] T022 [US3] Add a fuzz test in `internal/checkrun/coverage_test.go`: for any input the encoded status is at most 256 KiB, there are at most 1000 targets, and listed plus omitted equals total (SC-005)
- [ ] T023 [US3] Implement the fold in `internal/checkrun/coverage.go`: messages at most 256 characters and absent for `Pass`; above 256 KiB drop messages first, then targets from the end
- [ ] T024 [US1] Write evaluation tests first in `internal/controller/checkrun_evidence_test.go`: two consecutive `Pass` runs give two records and no report; a request during a run waits for the next; ten requests share one evaluation; unrelated status conflict repeats at most five times; changed generation and recreation end `Superseded`; a failed record write is repeated unchanged; a restart between each pair of steps in research R7
- [ ] T025 [US1] Implement the helper in `internal/controller/checkrun_evidence.go` in the order of research R7, with the policy check after the pending set is read
- [ ] T026 [US1] Call it from `Reconcile` and `runAddonCheck` in `internal/controller/addoncheck_controller.go`: pending requests make the check due; only when the evidence helper is set, watch `CheckRun` and map waiting requests; fill coverage, adapter fields and `reportName`
- [ ] T027 [US1] Add the gap and the two-slot share to `internal/controller/addoncheck_controller.go`, with tests in `internal/controller/checkrun_load_test.go` for FR-008 and SC-006: the gap is never below 10 seconds or the last duration; a flood on two checks leaves scheduled checks on time. Run the gates

**Checkpoint**: both halves of the operator work together in envtest.

---

## Phase 6: User Stories 1, 2 and 5 - Enable it (PR 5, P1) 🎯 MVP

**Goal**: An administrator can turn the feature on, and a delegate can request a run with `kubectl` and read the evidence.

**Independent Test**: quickstart scenarios 1, 3 to 12, 14 and 15.

**Releasable because**: the capability is off unless listed.

- [ ] T028 [US5] Add `check_runs.retention_window` (default `24h`, at least `1h`) to `internal/app/options.go` and its tests.
- [ ] T029 [US5] Add `check-runs` to the capability list from spec 016 in `internal/capability/`, shipped off and off with `capabilities.unlisted=default`, and start the reconciler and the evaluation helper only when it is on and available
- [ ] T030 [US5] In `internal/app/run.go`, with the capability on, list one `CheckRun`, read the policy API and make the self subject review before the manager is built. If any fails, treat the feature as unavailable, log what was refused and the remedy, and set `fathom_check_runs_available` to `0`. Only if all succeed, add `CheckRun` to the cache options with a transform that drops `status.coverage` and managed fields and keeps `sizeBytes` (FR-027, FR-029)
- [ ] T031 [US5] Test in `internal/app/run_test.go` against a real API server without the CRD: the manager starts and serves other checks with the capability off and with it on; the same with the list refused and with the self subject review refused. Test that no code writes a cached `CheckRun` back
- [ ] T032 [US2] Add permission markers and the generated roles for the capability as contracts/authorization.md lists them: `config/components/capabilities/check-runs/` and Helm value `capabilities.checkRuns`. The OLM bundle does not get them. Test that they are complete with both node checks off and absent with the capability off
- [ ] T033 [P] [US2] Add `config/rbac/fathomctl_requester_role.yaml` and `checkruns` reads to `config/rbac/fathomctl_viewer_role.yaml`. Add a test in `internal/controller/operator_rbac_doc_test.go` that no shipped role grants `update`, `patch` or `*` on `checkruns` or its status, except the operator's
- [ ] T034 [P] [US5] Add the three metrics in contracts/operations.md to `internal/metrics/metrics.go` and `docs/guides/monitoring.md`
- [ ] T035 [US1] Add `test/e2e/checkrun_test.go` and assign it to the core shard in `scripts/e2e-shards.sh`: two passing runs, the delegate's limits, a status write refused to an administrator, the capability on with both node checks off, a start without the CRD with the capability off and on, and a restart that causes no new verification
- [ ] T036 [US5] Write the user documentation: delegation, polling with `get`, archive, audit, trust boundary and its limits in `docs/guides/delegated-runs.md`; enabling with old records present, switching off, upgrade, downgrade and uninstall per install method, and the hook Job for GitOps, in the same guide; `docs/reference/operator-rbac.md`, `configuration.md`, `status-conditions.md`, `RELEASE.md`
- [ ] T037 Run the gates, with the existing trigger and `fathomctl run` tests unmodified (SC-007)

**Checkpoint**: #426 is met for built-in add-on checks. #423 is met except for the CLI and runtime-backed checks.

---

## Phase 7: User Story 1 - Runtime-backed checks (PR 6, P1)

**Goal**: The same evidence for checks served by an `AddonDefinition`.

**Independent Test**: quickstart scenario 2.

**Releasable because**: before it, these requests are refused with `UnsupportedCheck`.

- [ ] T038 [US1] Write tests first in `internal/controller/checkrun_runtime_test.go`: queued shows no verdict; a request during a run is served by the queued wake; a failed attempt is `Failed`; a replaced definition is `Superseded` with `DefinitionChanged`; lost leadership repeats the run; `attribution` names revision and authority
- [ ] T039 [US1] Read the pending set at the pre-run fence and write records after `publish` in `internal/controller/addoncheck_runtime.go`. Enqueue on a pending request in `internal/controller/addoncheck_controller.go`
- [ ] T040 [US1] Limit on-demand work to two of the four runtime slots in `internal/adapter/runtime/scheduler.go`, with a test that scheduled work still gets a slot
- [ ] T041 [US1] Remove `UnsupportedCheck` for these checks, extend `test/e2e/addondefinition_test.go`, update `docs/guides/delegated-runs.md`, and run the gates

**Checkpoint**: #423's controller criteria are met on both paths.

---

## Phase 8: User Story 4 - fathomctl run --evidence (PR 7, P2)

**Goal**: One command, one document to archive and judge.

**Independent Test**: User Story 4 scenarios; existing `run` tests unmodified.

**Releasable because**: it is a new flag.

- [ ] T042 [US4] Write tests first in `internal/cli/run_evidence_test.go`: every `state`; exit codes; unsupported kinds; kind not served; refused request; no status after 60 seconds; waiting reasons; `AuthorizationNotEnforced` passed on without a retry; deadline; record deleted while waiting; `via`; empty selection; only `get` is used for polling; no annotation is written and no check status is read
- [ ] T043 [US4] Implement `--evidence` in `internal/cli/run_evidence.go` and register it in `internal/cli/run.go`, as contracts/cli-evidence.md defines
- [ ] T044 [P] [US4] Add golden files for the envelope in `internal/cli/testdata/` and a test that maps each row of the #424 table to a field (SC-008)
- [ ] T045 [US4] Add one run to `test/e2e/fathomctl_test.go`, document the flag in `docs/reference/fathomctl.md` and `docs/guides/fathomctl.md`, and run the gates

**Checkpoint**: #423 and #426 can close. #424 can start.

---

## Phase 9: Polish

- [ ] T046 Run every quickstart scenario and record the evidence in `specs/015-on-demand-run-evidence/checklists/validation.md`
- [ ] T047 Run the `speckit-adversarial-review` skill, fix what it finds, and open issues for the spec's "Later" list

---

## Dependencies & Execution Order

```text
Setup -> PR 1 -> PR 2 -> PR 3 -> PR 4 -> PR 5 -+-> PR 6
                                               +-> PR 7
```

- PR 4 also needs #444. PR 5 needs the capability switch from spec 016. PR 6 needs #443.
- PR 6 and PR 7 are independent after PR 5.
- Within a phase, test tasks come before the code they test.

### Parallel examples

- PR 1: T005, T007 and T008 after T003, T004 and T006.
- PR 3: T017, T018 and T019 together.
- PR 4: T021 to T023 beside T024 and T025.
- PR 5: T033 and T034 beside T029.

## Implementation Strategy

- **MVP**: PRs 1 to 5. Delegation and evidence for built-in checks, with `kubectl`.
- **PR 2 must land before PR 5.** Requests must never be served without the policy.
- **A release may be cut after any PR.** After PRs 1 to 4, release notes mention only that the CRD is present and not served.

## Requirement coverage

| Requirement | Tasks |
| --- | --- |
| FR-001 to FR-003, FR-005 | T003, T005, T019 |
| FR-004 | T017, T020 |
| FR-006, FR-007, FR-009, FR-010 | T024 to T026, T038, T039 |
| FR-008 | T015, T027, T040 |
| FR-011 | T019, T020 |
| FR-012 to FR-014 | T003, T005, T024 |
| FR-015 | T010, T011, T033 |
| FR-016 to FR-018 | T021 to T023 |
| FR-019 | T038, T039 |
| FR-020, FR-021, FR-023 | T010, T011, T035 |
| FR-022 | T012 to T014 |
| FR-024 to FR-026 | T015, T018, T020 |
| FR-027 | T030, T031 |
| FR-028, FR-029 | T030, T031, T029, T032, T035 |
| FR-030, FR-031 | T006, T007, T036 |
| FR-032, FR-033 | T037, T042 |
| FR-034, FR-035 | T042 to T044 |
