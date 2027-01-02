<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Implementation Plan: Capability Selection

**Branch**: `docs/422-capability-profile-spec` (spec only) | **Date**: 2027-01-01 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/016-capability-selection/spec.md`

## Summary

Give Fathom 20 switches and a rule for unlisted ones. Name a role per capability in the existing markers,
tag adapter rules with their capability, and render only the roles that are selected. Helm
computes flags and roles from one setting; kustomize adds components to a minimal base. The
manager starts what is selected, and a reporter explains checks that cannot run. The
[decisions](spec.md#decisions) were accepted on 2027-01-01; [tasks.md](tasks.md) follows
the four pull requests below.

## Technical Context

**Language/Version**: Go, per `go.mod`

**Primary Dependencies**: existing only (controller-runtime, cobra, viper, controller-gen
v0.23.0, kustomize v5.8.3, Helm)

**Storage**: none

**Testing**: stdlib, envtest with RBAC, render tests in `scripts/`, Ginkgo on kind

**Target Platform**: Helm, kustomize and OLM installs, on the Kubernetes versions of the
[Skaphos support rule](https://github.com/skaphos/skaphos-resources/blob/main/standards/kubernetes-version-support.md):
the current minor and the two before it. #445 adopts it here; the generated roles are among
the objects CI then installs on the oldest version

**Project Type**: Go operator, CLI, chart and manifests

**Performance Goals**: no change by default; fewer caches when narrowed

**Constraints**: default permissions and `v1` unchanged; generated files only from tasks

**Scale/Scope**: 20 capabilities, one new package, one generator extended, four adapters
touched, two metrics, four pull requests

## Constitution Check

| Principle or constraint | Result |
|---|---|
| I, II, III. Explicit, in Git, deterministic | Pass: the selection is declared configuration; the same selection renders the same manifests |
| IV, V. Kubernetes-native, composable | Pass: plain RBAC, conditions and ownership; no Fathom CLI needed |
| VI, VII. Explainable, readable when degraded | Pass: the check names the capability; history stays |
| IX. Honest scope | Pass: the docs state when the token's power drops, and what OLM cannot do |
| `ClusterHealth` contract, CRD versioning | Pass: unchanged |
| Minimal RBAC | Pass: every rule still comes from a marker or `RBACRules()`; the default does not grow |
| Configuration model | Pass: rows in `bindings()` |
| Documentation | Pass: generated reference; one ADR |

No deviations.

## Project Structure

```text
internal/capability/       # NEW: identifiers, defaults, selection
internal/app/              # options, selected controllers, adapters, cache, cleanup
internal/controller/       # roleName on markers; capability_reporter.go; AddonCheck reason
internal/adapter/          # rbacgen; active probes in four adapters
pkg/adapter/               # PolicyRule tag, Request field, OutcomeUnknown, 1.2.0
internal/cli/wait.go       # CapabilityDisabled is final
config/{rbac/capabilities,components/capabilities,components/metrics,selective}/
deploy/helm/fathom-operator/   # values, schema, helper, templates, notes, example
docs/, test/e2e/
```

**Structure Decision**: one small package, because the manager and the generator both need
the list. The rest extends what exists.

## Delivery

| PR | Content | Done when |
|---|---|---|
| 1. Declare what the code uses | every controller declares what it uses in its own files; drop the unused pod `get`; test that runs each controller on only its own markers, and the operator on the shipped roles | the test refuses nothing and leaves no grant unexplained; the merged role is unchanged |
| 2. Split the roles | `roleName`, rule tags, per-capability generation, reference table, ADR. ConfigMap `delete` moves to the node checks. `fathomctl upgrade` checks the deletes Helm now needs. Restricted-install section rewritten, with an upgrade note | effective permissions equal the commit it starts from, for Helm and kustomize; so do those of a bundle built with operator-sdk; the restricted overlay renders no cluster-wide node-check write |
| 3. Selection with Helm | manager options, selected start, reporter, active probes, metrics, `run --wait`, Helm values, schema, notes, read-only example | the Helm proofs below |
| 4. Kustomize, OLM docs, guide | `config/selective`, components, OLM documentation and bundle proof, withdrawal guide | the kustomize and OLM proofs below |

PR 2 moves every grant and needs the closest review. PRs 1 to 4 need e2e. All four ship
together in 1.0.0, the next release, so an upgrade goes from 0.7.x straight to the whole
feature.

### Required proofs

| Proof | Where | PR |
|---|---|---|
| Each capability off alone, all off, and the read-only example match the table | render tests | 3, 4 |
| The enabled checks run on only the rendered roles, for each writing capability off alone and for the read-only example | envtest | 3 |
| Envoy Gateway only: a verdict, **leader election** held, **report retention** prunes, another account cannot be impersonated | kind | 3 |
| **`rbac.create=false`**: no role is rendered; with a copy of 0.7.x's roles the manager starts and checks run, with and without a selection | render test, envtest | 3 |
| ConfigMap `delete` in the operator namespace: present with a node check on and `leaderElect=false`, absent with both node checks off and `leaderElect=true` | render test; envtest for setting the owner | 2, 3 |
| With all capabilities off, `HealthCheck`, retention and the reporter still work for all four check kinds | envtest | 3 |
| **Custom name prefix and namespace**: kustomize prefix and Helm's `fullnameOverride`; impersonation targets the renamed accounts; names stay unique at Helm's 63-character limit | render tests | 2, 4 |
| **0.7.x to a narrow selection in one step**: Helm removes the old objects; with `kubectl apply`, following the guide leaves none | kind, from the published 0.7.x | 3, 4 |
| Node checks withdrawn in the right and the wrong order, in a namespace other than the operator's | kind | 3 |
| The guide's deletions leave a second install's objects alone | kind | 4 |
| Active probes off: no API call from the active part | adapter tests | 3 |
| A fake capability that ships off: absent from `config/default`, the bundle input and default chart output; on only when listed | generator, render and option tests | 2, 3, 4 |
| The OLM bundle input sets no capability flag, so a Subscription's variables decide; the manager honors all 21 of them | render and option tests | 3, 4 |
| All forms of all 20 names follow the stated rule | option, schema and component tests | 3, 4 |
| The restricted overlay from `operator-rbac.md` grants no node-check write cluster-wide | render test | 2 |

## Risks

- **Checkpoints that depend on moved files.** PR 2 deletes `config/rbac/addons/` and two chart
  files that tests read, including PR 1's. Each pull request migrates every reader of what it
  moves.
- **Guards that go blind.** `operator_rbac_doc_test.go`,
  `operator_rbac_leastprivilege_test.go`, `runtime_rbac_guard_test.go` and
  `owner_reference_permission_test.go` read one role file, and several only assert that
  something is absent. PR 2 makes them read all roles and fail if any capability's role is
  missing. `scripts/e2e-shards.sh` maps `config/rbac/addons/*` and must follow the move.
- **Restricted installs silently widened.** An overlay that patches only `manager-role` stops
  doing its job after PR 2
  ([contract](contracts/runtime-behavior.md#restricted-installs)).
- **A short permission gap.** When PR 2's manifests are applied, `manager-role` narrows before
  the new roles are bound. The running 0.7.x manager can report permission errors for a few
  seconds. The release note says so.
- **More undeclared permissions.** PR 1's test found eight sets ([R1](research.md)). PR 2 must
  keep it honest: its identities may receive only the roles under test.

## Order against other work

PR 2 starts after #436, whose restricted-install section it rewrites, and after #440, which is
trimming the adapter verbs it splits. #432 is easier before PR 2. #430 and #431 concern the
ConfigMap `delete`, which PR 2 ties to the node checks and otherwise keeps as it is. Spec 015's capability lands after PR 3,
which brings the switch, and its kustomize component after PR 4.
