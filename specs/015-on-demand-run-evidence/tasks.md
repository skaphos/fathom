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
with no change to what the default install does. The CRD ships from PR 1, and until
PR 7 requests are accepted and nobody answers them. **Phases 1 to 6 do not need spec
016. Only Phase 7 does.** Phase 1 can start now.

| Story | Delivered by |
| --- | --- |
| US1 evidence for this run | PR 3, 4, 5, reachable in PR 7 |
| US2 delegation | PR 1, complete without the operator |
| US3 coverage | PR 2 |
| US4 pipeline use | PR 6, reachable in PR 7 |
| US5 operate and remove | PR 1 and 7 |

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can run in parallel (different files, no dependency on an unfinished task)
- **[Story]**: US1 to US5 as in spec.md. Shared and polish tasks have none
- Paths are repository-relative. "Run the gates" means `go -C tools tool task ci`, `crd-compat` and `verify-generated`, and the full `kind e2e` workflow on the pull request. For PR 6 the core shard is enough

---

## Phase 1: Foundational and User Story 2 - The kind and its boundary (PR 1, P1)

**Goal**: The CRD exists everywhere, a delegate can create exactly the requests it was granted, and the kind can be removed. The API server accepts requests; nothing processes them.

**Independent Test**: envtest with an impersonated delegate and no operator.

**Waits for**: nothing to start. Merges after #456, which makes Kubernetes 1.35 the enforced minimum. Before that, the chart would put this CRD on versions that T003 and T004 do not cover.

**Releasable because**: an unused CRD changes no behaviour and no permission of the operator.

- [ ] T001 Define `CheckRun` in `api/v1alpha1/checkrun_types.go` with every field in data-model.md. Spec: `checkRef.kind` enum `AddonCheck`; `checkRef.name` required, 1 to 253; `checkRef.uid` required, 1 to 128; `checkGeneration` optional, at least 1; `slot` required, 1 to 40, `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`; `requestID` required, 16 to 64, `^[A-Za-z0-9-]+$`; `timeout` default `1h`, `10s` to `24h`. Status: `families` at most 64; `targets` at most 1000; in coverage, `totalTargets`, `omittedTargets`, all six family counts, and a target's `checks` and `skipped` required; strings bounded as listed. The four rules in data-model.md, "State transitions". Printer columns check, slot, outcome, verdict, age. Register it in the scheme and in `PROJECT`
- [ ] T002 Generate deepcopy, CRD, the chart's CRD copy and the API reference with `go -C tools tool task manifests generate helm:sync docs:api-ref`. Add the CRD to `config/crd/kustomization.yaml`, and as an owned kind to `config/manifests/bases/fathom.clusterserviceversion.yaml`
- [ ] T003 [P] Test the schema on a real API server in `internal/controller/checkrun_schema_test.go`: a name that does not match check and slot is refused, including for check names with dots; slots with dots, other kinds and a missing UID or `requestID` are refused; a `requestID` of 15 characters is refused; timeouts of `9s` and `25h` are refused; `spec` cannot change; the content of a finished status cannot be changed, cleared or removed; `verdict` or `coverage` is refused with no `outcome` and with each of `Failed`, `TimedOut`, `Superseded` and `Rejected`, and accepted with `Completed`; a 1000-target record is accepted; a check name of 201 characters fits with a 40-character slot, and one of 202 is refused. Write it as Ginkgo specs labelled `min-k8s`, so that #456's `test:min-k8s` runs it on 1.35 as well as on the pinned version
- [ ] T004 [P] [US2] Test delegation on a real API server, without the operator, in `internal/controller/checkrun_delegation_test.go`, with the role from contracts/authorization.md. Allowed: apply under the granted name, get, delete, apply again. Refused: another check; another slot; the granted name with another check or a dotted check in `spec`; an ordinary create; a second `requestID` while the name is taken; a write to a record's status; patches to the check's spec, annotations, labels, owner references, finalizers and status; listing all requests; an apply after the grant is removed; `generateName`; `PUT` and a merge patch of an object that does not exist; a name in the body that differs from the URL; and `deletecollection`. A status sent with the apply is dropped. Adding an owner reference to its own finished record: allowed with `delete`; refused without it, because envtest runs the admission plugin described in research R5. The test must run on every supported minor, today 1.35, 1.36 and 1.37. #456 covers the minimum and the pinned version, not the one between. So label these specs `checkrun-boundary`, add a task `test:checkrun-boundary` to `Taskfile.yml` that runs only them on each version in a list, run it in CI, and extend `scripts/kubernetes_floor_gate_test.go` to fail unless the list has every minor from `ENVTEST_MIN_K8S_VERSION` to `ENVTEST_K8S_VERSION`. Name it in `AGENTS.md` beside `test:min-k8s` (SC-003)
- [ ] T005 [US5] Write tests first in `internal/cli/lifecycle_cleanup_test.go` and `internal/cli/uninstall_test.go`: `--purge-crds` counts and deletes `CheckRun`s, and its plan says that nothing is saved; with `--export <file>` they are written complete, with status, to `<file>.checkruns.json` before anything is deleted, and are not in `<file>`; if that file cannot be written, nothing is deleted; a request held by a finalizer is named in the error
- [ ] T006 [US5] Add `CheckRun` to `purgeKinds` in `internal/cli/lifecycle_cleanup.go`, and the separate archive to the export in `internal/cli/lifecycle_cleanup.go` and `internal/cli/uninstall.go`. Extend the permission pre-check and `docs/reference/fathomctl.md`
- [ ] T007 [P] Write the ADR `docs/adr/NNNN-checkrun-request-object.md` (next free number): one object per request, and delegation by object name instead of an admission policy, with the reasons from research R4 and R5. Explain that RBAC restricts `create` by name for server-side apply, because the name is in the URL, although the Kubernetes documentation speaks only of ordinary creates; point to `createAuthorizerAttributes` in the API server and to T004. Note that the status shape may change until PR 7 ships
- [ ] T008 State in `docs/reference/api-versioning.md` that `CheckRun` is alpha, and say there and in `RELEASE.md` that the CRD is installed, that requests are accepted but nothing answers them yet, and that no shipped role can create one. PR 7 removes the note. Run the gates

**Checkpoint**: the security boundary of #426 is complete and tested before anything can run.

---

## Phase 2: User Story 3 - Coverage (PR 2, P2)

**Goal**: Turn adapter results into bounded coverage that hides nothing.

**Independent Test**: unit and fuzz tests, no cluster.

**Waits for**: PR 1 to merge. Can be written beside it.

**Releasable because**: nothing calls the fold, and the detail key only adds information to reports.

- [ ] T009 [P] [US3] Write tests first in `internal/checkrun/coverage_test.go`: family states `Evaluated`, `Skipped`, `NotReported`; counts include omitted results; results for one family and object fold with `WorstResult` and keep `checks` and `skipped`, also for `Warn` with `Skipped` and `Pass` with `Skipped`; an aggregate stays marked and is never merged with an object of the same name; rollups set the family result and are no targets; the order is the one in data-model.md, whatever the input order, also for targets that differ only in API version, at the 1000-target limit; a 65th family or a name of 64 characters is an error
- [ ] T010 [US3] Add a fuzz test in `internal/checkrun/coverage_test.go`: for any input, family names, the longest `message` and the longest condition included, the encoded status is at most 256 KiB, there are at most 1000 targets, listed plus omitted equals total, `skipped` is at most `checks`, and a `NotReported` family has no `result` (SC-005)
- [ ] T011 [US3] Add the well-known detail key `aggregate` with `MarkAggregate` and `IsAggregate` to `pkg/adapter/adapter.go`, beside `absent`. Set it on results whose target names a group of observed objects, also when the group has one: the scan in `internal/adapter/declarative/podprojection.go`, and the EndpointSlice results in `internal/adapter/declarative/webhook.go` and `internal/adapter/coredns/adapter.go`. Look for others in the built-in adapters. Leave placeholders for a failed list, an absent API or an empty selection unmarked. Test a group of one, a larger group and the placeholders, and document the key in `docs/authoring-adapters.md`
- [ ] T012 [US3] Implement the fold in `internal/checkrun/coverage.go`: messages at most 256 characters and absent for `Pass`; above 256 KiB drop messages first, then targets from the end. Keep the package free of Kubernetes clients with a test in `scripts/checkrun_import_boundary_test.go`. Run the gates

**Checkpoint**: coverage is final and tested.

---

## Phase 3: User Story 1 - The request reconciler (PR 3, P1)

**Goal**: End every request that needs no evaluation, and delete old records.

**Independent Test**: envtest with the reconciler started by the test.

**Waits for**: PR 1.

**Releasable because**: the manager does not start it.

- [ ] T013 [P] [US1] Write deadline tests first in `internal/controller/checkrun_controller_test.go` for FR-004: a request past its deadline ends `TimedOut`, waiting and running, with the matching reason; every outcome comes with `reason` and `finishedAt`; with the timeout reconciler paused, a result decided after the deadline still ends `TimedOut`; one decided before it and delayed on the way keeps its outcome, with `finishedAt` before the deadline; when it races with `TimedOut`, the first accepted write stands, tested in both orders; the default, `10s` and `24h` apply
- [ ] T014 [P] [US1] Write retention tests first in `internal/controller/checkrun_retention_test.go` for FR-025 and FR-026: nothing is deleted before the window ends; records go after it; deleting the check leaves its records; unfinished requests are never deleted; a name that was used again between the decision and the delete is not hit (UID precondition); a record held by a finalizer is not deleted again on each pass; a record whose metadata changed is deleted; every attempt counts against the budget, and a failed one does not stop the pass
- [ ] T015 [P] [US1] Write stale-cache tests first in `internal/controller/checkrun_target_test.go` for FR-011: cached check missing, older, or with another UID while the live one matches: the request waits. Live check missing, recreated or newer: `CheckNotFound`, `CheckDeleted`, `CheckRecreated`, `GenerationChanged`. Add a case for each reason taken from the check, one where that condition describes an older generation and the request waits, and for `CapabilityDisabled`. For a runtime-backed check that cannot start (`UnknownAddonType`, `BindingMismatch`, `AuthorizationRevoked`, no leader), the request waits with that reason until the deadline
- [ ] T016 [US1] Implement the one helper that writes an outcome in `internal/controller/checkrun_evidence.go`: deadline first, then a status patch with the resource version. Define `fathom_check_runs_total` in `internal/metrics/metrics.go`, document it in `docs/guides/monitoring.md`, and count an outcome once, when its write was accepted. Test that a repeated write is not counted again
- [ ] T017 [US1] Implement the reconciler in `internal/controller/checkrun_controller.go`: target resolution with the live read, blocking reasons taken from the check, `CapabilityDisabled` from an injected function that says whether an add-on is enabled and answers yes until T028 wires it, deadlines, waiting reasons, prune pass. Run the gates

**Checkpoint**: everything except running works in envtest.

---

## Phase 4: User Story 1 - Built-in evaluation (PR 4, P1)

**Goal**: A pending request makes the check run, and its record is written in the safe order.

**Independent Test**: envtest with the reconcilers started by the test.

**Waits for**: PR 2, PR 3 and #444.

**Releasable because**: the manager passes no evidence helper, and without one the reconciler behaves as before.

- [ ] T018 [US1] Write evaluation tests first in `internal/controller/checkrun_evidence_test.go`: 20 consecutive `Pass` runs give 20 records with different run identities and no report (SC-001); a scheduled run, or a new annotation token, after the outcome changes nothing in the record; a request during a run waits for the next; ten requests seen during a scheduled run share one evaluation (SC-004); a request that is deleted or changed before its start record leaves the others unaffected; one evaluation serves a request and a due run-now token, also when the token is replaced or removed meanwhile; status, metrics and history change as in a scheduled run (FR-009); a status written by someone else between evaluation and publication, with the same UID and generation, repeats the evaluation, also when this run's status is identical; at most five attempts; changed generation and recreation end `Superseded`; a failed record write is repeated unchanged; a restart between each pair of steps in research R7
- [ ] T019 [US1] Implement the pending set, at most 50, and the start and final records in `internal/controller/checkrun_evidence.go`, in the order of research R7
- [ ] T020 [US1] Call it from `Reconcile` and `runAddonCheck` in `internal/controller/addoncheck_controller.go`: pending requests make the check due; only when the helper is set, watch `CheckRun` and map waiting requests; always send the status write for an evaluation that serves requests; fill coverage and adapter fields
- [ ] T021 [US1] Add the gap and the two-slot share to `internal/controller/addoncheck_controller.go`, with tests in `internal/controller/checkrun_load_test.go` for FR-008 and SC-006: the gap is never below 10 seconds or the last duration, and is 10 seconds after a restart, also when the last record was deleted; with requests pending on many checks, at most two workers do on-demand work at any moment, also when four scheduled runs are due and have requests. Run the gates

**Checkpoint**: built-in checks produce evidence in envtest.

---

## Phase 5: User Story 1 - Runtime-backed evaluation (PR 5, P1)

**Goal**: The same evidence for checks served by an `AddonDefinition`.

**Independent Test**: envtest and the runtime fixtures, with the helper set by the test.

**Waits for**: PR 4 and #460.

**Releasable because**: as for PR 4.

- [ ] T022 [US1] Write tests first in `internal/controller/checkrun_runtime_test.go`: queued shows no verdict; a request during a run is served by the queued wake; a failed attempt is `Failed`; a request that waits for a definition or a binding runs when it appears; a binding revoked during the run ends it `Failed`; a replaced definition is `Superseded` with `DefinitionChanged`; lost leadership repeats the run; `revision` and `authority` are present from the start and survive in `Failed`, `TimedOut` and `Superseded` records (FR-019); a status write between evaluation and the final fence is kept, and one after the fence repeats the run; an identical status is still written
- [ ] T023 [US1] Read the pending set and write start records at the pre-run fence, and write final records after `publish`, which always sends its status write when the run serves requests, in `internal/controller/addoncheck_runtime.go`. In `internal/controller/addoncheck_controller.go`, enqueue on a pending request, and count one as due where #460's worker decides whether to run
- [ ] T024 [US1] Limit on-demand work to two of the four runtime slots in `internal/adapter/runtime/scheduler.go`. An evaluation needs a slot to serve requests, scheduled ones too. Test that the other two never take it. Run the gates

**Checkpoint**: #423's controller criteria are met on both paths.

---

## Phase 6: User Story 4 - fathomctl run --evidence (PR 6, P2)

**Goal**: One command, one document to archive and judge.

**Independent Test**: stdlib tests with the fake client; existing `run` tests unmodified.

**Waits for**: PR 1. Can be written beside PRs 2 to 5.

**Releasable because**: the flags are not registered until PR 7.

- [ ] T025 [US4] Write tests first in `internal/cli/run_evidence_test.go`. Selection: a `ClusterHealth` is refused before anything is created; a `HealthCheck` resolves to its source; unsupported kinds; an empty selection prints `results: []` and exits `1`. `requestID` is random. Requests: explicit timeouts of `9s` and `25h` are refused before anything is created; the default is three times `run --wait`'s estimate plus 30 seconds, and at most `24h`; slot in use; a slot freed, with a UID precondition, when its request is finished or more than 30 seconds past its deadline, and not before; `delete` not granted; a name that does not fit. Waiting: every `state`; request deleted and recreated under the same name is `Unreadable`; read error; no status after 90 seconds; deadline; exit codes; no annotation is written and no check status is read; `--dry-run` creates nothing and frees no slot; a random slot uses an ordinary create and `--slot` an apply
- [ ] T026 [US4] Implement `--evidence` and `--slot` in `internal/cli/run_evidence.go` as contracts/cli-evidence.md defines, without registering them. Test that `fathomctl run --evidence` is an unknown flag
- [ ] T027 [P] [US4] Add golden files for the envelope in `internal/cli/testdata/` and a test that maps each row of the #424 table to a field (SC-008). Run the gates

**Checkpoint**: #424 can start against the golden files.

---

## Phase 7: User Stories 1, 2, 4 and 5 - Enable it (PR 7, P1) 🎯 Feature complete

**Goal**: An administrator can turn the feature on, and a delegate can use it with `kubectl` or `fathomctl`.

**Independent Test**: all quickstart scenarios.

**Waits for**: PR 5, PR 6, and **spec 016**: PR 2 for the role generator, PR 3 for the switch and Helm, PR 4 for the kustomize component. T028 to T032 need 016 PR 3. T033 needs 016 PR 4.

**Releasable because**: the capability is off unless listed.

- [ ] T028 [US5] Add `check-runs` to the capability list from spec 016 in `internal/capability/`, shipped off, and off with `unlisted: default`. Wire the function from T017 to the add-on capabilities. Add `check_runs.retention_window` (default `24h`, at least `1h`) to `internal/app/options.go`. Start the reconciler and pass the evidence helper only when the capability is on and available. Change the doc comment in `api/v1alpha1/checkrun_types.go` that says requests are not processed yet, and regenerate
- [ ] T029 [US5] In `internal/app/run.go`, with the capability on and before the manager is built, ask whether the kind is served, and with self subject access reviews whether every verb in contracts/authorization.md is held. Ask again for about 30 seconds while something is missing. Then treat the feature as unavailable and log everything that is missing. Define `fathom_check_runs_available` in `internal/metrics/metrics.go`, document it in `docs/guides/monitoring.md`, set it from the result, lower it when a status write is refused and raise it when one succeeds
- [ ] T030 [US5] Test in `internal/app/run_test.go` against a real API server: without the CRD the manager starts and serves other checks, with the capability off and with it on; the same with each verb missing in turn, including `watch`, `delete` and the status patch. A role applied 10 seconds after the start is picked up. Test that a refused status write lowers the metric, that no code writes a cached `CheckRun` back, and that a record with a large finalizer list is cached without it
- [ ] T031 [US5] Add the permission markers, the generated roles and the Helm value `capabilities.check-runs`. Test that the rules equal contracts/authorization.md, work with both node checks off, and are absent with the capability off. Add `checkruns` reads to `config/rbac/fathomctl_viewer_role.yaml` and `config/rbac/fathomctl_runner_role.yaml`, and a test in `internal/controller/operator_rbac_doc_test.go` that no shipped role but the operator's writes `checkruns/status`, and that none grants `create` on `checkruns`
- [ ] T032 [US5] In `internal/app/run.go`, only if T029 found everything, add `CheckRun` to the cache options with a transform that drops coverage, annotations, labels, owner references, finalizers and managed fields (FR-024)
- [ ] T033 [US5] Add the component `config/components/capabilities/check-runs/`, and the check-runs row to the capability reference that spec 016 generates
- [ ] T034 [US1] Add `test/e2e/checkrun_test.go` and assign it to the core shard in `scripts/e2e-shards.sh`: the guide's `kubectl` script as a delegate, twice; the delegate's refusals, also after its role binding is removed; both node checks off; a start without the CRD with the capability off and on, and one without `delete` on `checkruns`. Add `--purge-crds` with and without `--export` to `test/e2e/fathomctl_lifecycle_test.go` in the lifecycle shard. Extend `test/e2e/addondefinition_test.go` with one runtime-backed request and `test/e2e/fathomctl_test.go` with one `--evidence` run
- [ ] T035 [US5] Write `docs/guides/delegated-runs.md`: the named grant first and why it works, slots, name length, a script that follows the rules in contracts/checkrun-api.md, the hook Job for GitOps, archive, audit, the trust boundary and its limits, enabling, switching off, with cleanup commands that list first and delete by exact name, downgrade and uninstall per install method. Register `--evidence` and `--slot` and document them in `docs/reference/fathomctl.md`. Update `docs/reference/operator-rbac.md`, `configuration.md`, `status-conditions.md`, `api-versioning.md` and `RELEASE.md`
- [ ] T036 Run the gates, with the existing trigger and `fathomctl run` tests unmodified (SC-007)

**Checkpoint**: #423 and #426 can close. Both need the built-in and the runtime-backed path, so neither closes earlier.

---

## Phase 8: Polish

- [ ] T037 Run every quickstart scenario and record the evidence in `specs/015-on-demand-run-evidence/checklists/validation.md`
- [ ] T038 Run the `speckit-adversarial-review` skill, fix what it finds, and open issues for the spec's "Later" list

---

## Dependencies & Execution Order

```text
#456 -> PR 1 -+-> PR 2 -+
              +-> PR 3 -+-> PR 4 (#444) -> PR 5 (#460) -+
              +-> PR 6 ---------------------------------+-> PR 7 (spec 016: PR 2, 3, 4)
```

- Within a phase, test tasks come before the code they test. In PR 1, T003 and T004 test generated schema and follow T002.

### Parallel examples

- After PR 1: PR 2, PR 3 and PR 6, by three people.
- PR 1: T003, T004 and T007 after T002.
- PR 3: T013, T014 and T015 together.

## Implementation Strategy

- **Smallest useful set**: all seven. Before PR 7 nobody is offered a way to make requests: no shipped role can create them, and the CLI has no flag.
- **A release may be cut after any PR.** Until PR 7 the release notes carry the note from T008.

## Requirement coverage

| Requirement | Tasks |
| --- | --- |
| FR-001 to FR-003, FR-005 | T001, T003, T015 |
| FR-004 | T013, T016, T025 |
| FR-006, FR-007, FR-009, FR-010 | T018 to T020, T022, T023 |
| FR-008 | T021, T024 |
| FR-011 | T015, T017 |
| FR-012 to FR-014 | T001, T003, T018 |
| FR-015 | T004, T031 |
| FR-016 to FR-018 | T009 to T012 |
| FR-019 | T022, T023 |
| FR-020 to FR-023 | T003, T004, T034, T035 |
| FR-024 | T030, T032 |
| FR-025, FR-026 | T014, T017 |
| FR-027, FR-028 | T028 to T031 |
| FR-029, FR-030 | T005, T006, T035 |
| FR-031, FR-032 | T001, T036 |
| FR-033, FR-034 | T025 to T027 |

| Success criterion | Tasks |
| --- | --- |
| SC-001 | T018 |
| SC-002 | C1: T022. C2, C3, C5, C7, C9: T018. C4, C6: T015, T018. C8: T009 |
| SC-003 | T004 |
| SC-004 | T018 |
| SC-005 | T010 |
| SC-006 | T021, T024 |
| SC-007 | T036 |
| SC-008 | T027 |
