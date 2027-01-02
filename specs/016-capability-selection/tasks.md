<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Tasks: Capability Selection

**Input**: Design documents from `specs/016-capability-selection/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/

**Tests**: Included. The constitution requires direct coverage, and the plan lists the
required proofs.

**Organization**: One phase per pull request in the plan, instead of one per user story.
Every phase can be merged by itself and leaves `main` working. All ship in 1.0.0. Story labels show what each task serves;
tasks in PRs 1 and 2 that serve every story have none.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can run in parallel with other tasks of its phase (different files, nothing
  unfinished it depends on)
- **[Story]**: US1 no write access, US2 one capability off, US3 explain a check that does
  not run, US4 withdraw, US5 upgrade unnoticed

T064 (PR 2) and T065 (PR 4) were added last; existing numbers were kept. `task` means
`go -C tools tool task`. Chart paths are under `deploy/helm/fathom-operator/`. Role
names are base names; `contracts/permissions.md` says what each install method makes of them.

---

## Phase 1: Declare what the code uses (PR 1)

**Goal**: The markers name every permission the code uses. Nothing is selectable and no
effective permission changes.

**Mergeable because**: the merged operator role grants the same as before.

- [ ] T001 Add an envtest suite in `internal/app/permissions_envtest_test.go`, with its scenarios in `internal/app/permissions_scenarios_test.go`, that starts the manager through `Run` and reads the API server's audit log. Authenticate the operator with a ServiceAccount token of its own, not by impersonation from the admin configuration: `ClientFor` replaces an impersonated user, and the admin would then authorize the reader requests. Install everything `config/rbac/` ships in the operator namespace, including the reader accounts. Add a helper that builds the rules from the `+kubebuilder:rbac` markers of a given list of source files
- [ ] T002 In that suite, run each controller alone, through the `controllersFor` argument, on only the markers of its own source files, and fail on any refused request. `Run` always adds the leftover-pod cleanup (`probe.Sweeper`), which has markers of its own: wrap the manager so that these runs drop it, give it a case that runs it alone, and keep it in the whole-operator run. Leave leader election and metrics off in these runs; only the runtime definition cases turn leader election on, because runtime loading needs it. The hand-written and adapter roles (leader election, impersonation, metrics) go to every test identity unchanged, since no marker declares them Add two controls on `AddonCheck` that must be refused: without the ServiceAccount marker, and without the binding to `addon-impersonator`. Add a test that every marker file and every built-in controller has a case
- [ ] T003 Add the ServiceAccount `get;list;watch` marker to `internal/controller/addoncheck_controller.go`, with a comment naming `adapterClient`, and to the two runtime definition controllers, which watch ServiceAccounts. Run `task manifests` and `task helm:sync`; `config/rbac/role.yaml` must not change
- [ ] T004 [P] Remove pod `get` from the markers in `internal/controller/nodecertificatecheck_controller.go` and `internal/controller/nodehealthcheck_controller.go`, keeping `list`
- [ ] T005 In the suite, also run the whole operator on the shipped roles, with every check kind and runtime definitions. Fail on any refused request, and on any grant that no scenario requests and no written reason excuses. Declare whatever T002 and this find missing in the files of the controller that uses it, and record it in `specs/016-capability-selection/research.md` under R1. State the rule in `AGENTS.md`: each controller declares everything it uses itself
- [ ] T006 Update the ServiceAccount and pod rows in `docs/reference/operator-rbac.md` with the new users; `internal/controller/operator_rbac_doc_test.go` must pass
- [ ] T007 Run `task ci` and `task verify-generated`; let CI run e2e. Commit as `fix(rbac):`

**Checkpoint**: an `AddonCheck` runs without the node checks' markers.

---

## Phase 2: Split the roles (PR 2)

**Goal**: One role per capability, generated for Helm and kustomize, with a reference table.
Everything is still installed. Starts after #436 and #440.

**Mergeable because**: the sum of the new roles equals the old ones for every account, apart
from the grants T064 proves unused and the one addition T013 makes, and the
upgrade note for 1.0.0 covers the three things an administrator may have to do.

### Tests first

- [ ] T008 [P] [US5] Record the effective permissions per account of the default install, for Helm and kustomize, at the commit this pull request starts from, in `scripts/testdata/rbac-baseline/`. Store the roles of the published 0.7.x chart in `scripts/testdata/rbac-0.7/` for T048
- [ ] T009 [US5] Add `scripts/capability_rbac_test.go`: render the default install with Helm and with kustomize, add up the rules per account and scope, and compare with T008. Accept only redundant grants that another rule of the same account covers, and what T064 removes. T013 tests its one addition, which the default install does not show, by itself
- [ ] T010 [P] Change `loadOperatorClusterRole` in `internal/controller/operator_rbac_doc_test.go` to return the rules of `config/rbac/role.yaml` and of every operator role under `config/rbac/capabilities/`, and to fail if the role of any capability is missing. Move `internal/controller/operator_rbac_leastprivilege_test.go`, `internal/controller/runtime_rbac_guard_test.go` and `internal/controller/owner_reference_permission_test.go` to it. Point `TestHelmManagerRulesMatchGeneratedClusterRole`, now `TestHelmOperatorRulesMatchGeneratedRoles`, at the chart's `files/capability-rbac.yaml` instead of `files/manager-rules.yaml`, and load the node checks' ConfigMap `delete` Role in `owner_reference_permission_test.go` next to the leader-election Role

### Implementation

- [ ] T011 Create `internal/capability/capability.go` with the 21 capabilities: `ID`, `Kind` or `Adapter`, and `DefaultOn` ("true for all 21. A later capability may ship as false"). Import nothing from `internal/app`, `internal/adapter` or `internal/controller`. Add `internal/capability/capability_test.go`, and a test in `internal/app/run_test.go` that ties its adapters to `BuiltInAdapters()`
- [ ] T012 Add `roleName=manager-<capability>` to the markers in `internal/controller/dnscheck_controller.go`, `nodecertificatecheck_controller.go` and `nodehealthcheck_controller.go`, following `contracts/permissions.md`. Every marker on a check kind itself and on its `/status`, and on `healthreports`, keeps the default role: the core needs them while the kind is off, and the `/status` ones are declared nowhere else. So do the `events` markers, which every controller now declares. Only `/finalizers`, `nodes`, `pods` and the objects the node checks manage move; that includes the pod `delete` `DNSCheck` declares itself. Give `internal/probe/sweeper.go` one marker for `manager-dns-check` and one for `manager-active-probes`; T016 turns the second into per-adapter roles
- [ ] T013 Keep the core's ServiceAccount read cluster-wide in the four files that declare it: the cache reads every namespace until T035 limits it. Move ConfigMap `delete` from `config/rbac/leader_election_role.yaml` to a Role of each node check, and update `TestLeaderElectionRoleGrantsExactVerbs`. In the chart, render it with the node checks and not with `leaderElect`, and correct the comments on `leaderElect` in `values.yaml`, `templates/leader-election-role.yaml` and `docs/reference/operator-rbac.md`. In `scripts/helm_leader_election_test.go`, test `leaderElect=false`: the Role with ConfigMap `delete` is there and the Lease Role is not. This is the one addition FR-013 allows. `internal/controller/owner_reference_permission_test.go` proves that the new Role is enough to set the owner of a report.
- [ ] T014 [P] Add a capability tag to `PolicyRule` in `pkg/adapter/rbac.go`. In `RBACRules()` of `internal/adapter/coredns/adapter.go`, `internal/adapter/nodelocaldns/adapter.go`, `internal/adapter/kubestatemetrics/adapter.go` and `internal/adapter/certmanager/adapter.go`, tag the rules listed in `contracts/permissions.md` under "Reader accounts", and split mixed rules so that pod `get` and the kube-state-metrics Service `get` are only in tagged ones. CoreDNS has one rule for pods and Services: split it by resource first. Every other verb stays on the passive side, so T009 still holds. The `rbac_test.go` beside each adapter pins its write rule and must keep passing; extend it to check the tag
- [ ] T015 [P] In `internal/adapter/rbacgen/guard_test.go`, fail on a built-in rule with a write verb and no capability tag
- [ ] T016 Extend `internal/adapter/rbacgen/rbacgen.go` to write `config/rbac/capabilities/<id>/`, `config/rbac/capabilities/kustomization.yaml` and the chart's `files/capability-rbac.yaml`, taking the capability list as an argument. Split the controller-gen output by role in a step that does not import `internal/app`, because `manifests` runs before the other generators: the core roles stay in `config/rbac/role.yaml`, which keeps its path, and the rest go to their capability. Follow the rendering rules in `contracts/permissions.md`: names, both labels (`fathom.skaphos.io/addon` on every per-adapter object, including `-active`, `manager-active-probes-<name>` and the impersonation Role), and one `resourceNames` entry per impersonation Role. Copy the rules of `manager-active-probes` into `manager-active-probes-<name>` for coredns, node-local-dns and kube-state-metrics, and do not write the original. The roles of `active-probes` go to `config/rbac/capabilities/active-probes/addon-<name>/`, one directory per adapter, so that a component can add one adapter's. Write each capability's `DefaultOn` into the chart data. Remove `config/rbac/addons/`, `files/manager-rules.yaml` and `files/addon-rbac.yaml`, and migrate what reads them, here: `internal/adapter/rbacgen/files_test.go`, `write_test.go` (pruning a stale adapter directory), `guard_test.go` (`TestCommittedAddonRolesAreReadOnly`) and `cmd/main_test.go`; and `internal/app/permissions_envtest_test.go` from PR 1, in these places. It installs what `config/rbac/kustomization.yaml` lists: add `config/rbac/capabilities/`. It copies every operator binding except the one to `manager-role` to its test identities: leave out the bindings to all `manager-<capability>` roles too, or every controller gets every permission and the suite proves nothing. It compares the markers with `role.yaml`: compare with the sum of all operator roles. Its impersonation control withholds `addon-impersonator`: withhold `addon-impersonator-<name>` of the adapter in the scenario. Its marker parser refuses `roleName` and `namespace`: accept both, and grant a `namespace=system` rule in the operator namespace only. The suite adds nothing to the markers or the shipped roles
- [ ] T017 Replace `addons` with `capabilities` in `config/rbac/kustomization.yaml`, so that an overlay that builds `config/rbac` alone, which 0.7.x allowed, keeps every account; test that shape. The generated `config/rbac/capabilities/kustomization.yaml` lists the capabilities that are on by default and keeps the name-reference configuration for `resourceNames`. In `Taskfile.yml`, add the split to `manifests`, stop `helm:sync` from writing `files/manager-rules.yaml`, update `gen:addon-rbac`, and replace the removed paths in `verify-generated` with the new chart file and `docs/reference/capabilities.md`
- [ ] T018 Render the roles in the chart's `templates/clusterrole.yaml` and `templates/addon-rbac.yaml` from `files/capability-rbac.yaml`, rendering those whose default in that file is on, still behind `rbac.create`
- [ ] T019 [P] Generate `docs/reference/capabilities.md` from the same data, with the note on when the operator token's power drops. Link it from `docs/README.md`, `docs/reference/rbac.md` and `docs/reference/operator-rbac.md`. Regroup the rule table in `operator-rbac.md` to match the split rules, including the rows changed in T006: `TestOperatorClusterRoleRulesAreJustifiedInDoc` compares them one to one, and must accept a rule that several roles repeat
- [ ] T020 [P] Move the `config/rbac/addons/*` cases in `scripts/e2e-shards.sh` to the new paths, and extend `scripts/e2e_shards_gate_test.go` so that every adapter's directory maps to a shard
- [ ] T021 [P] Write the ADR in `docs/adr/`, with the next free number: one role per capability, markers as the source, shared permissions repeated
- [ ] T022 [P] Add name tests to `scripts/capability_rbac_test.go`: the names table in `contracts/permissions.md` for each install method, another kustomize prefix and namespace, and Helm's `fullnameOverride` at 63 characters. Names stay unique, and each impersonation entry names a rendered ServiceAccount
- [ ] T023 [P] Test the generator with a fake capability that ships off, in `internal/adapter/rbacgen/files_test.go`: its roles are generated, `config/rbac/capabilities/kustomization.yaml` does not list them, and the chart data marks it off. In `scripts/capability_rbac_test.go`, render a temporary copy of the chart with that data and find none of its roles
- [ ] T024 [US5] Rewrite "Restricted installs" in `docs/reference/operator-rbac.md` for `manager-node-certificate-check` and `manager-node-health-check`, as an overlay a reader can copy. Build that overlay in `scripts/capability_rbac_test.go` and assert that no ClusterRole bound to the operator grants a node-check write
- [ ] T025 [US5] In `internal/cli`, have `upgrade` check `delete` on each object that the installed release has and the new chart does not render, and with `--rollback-on-failure` on each object the upgrade adds. Cover it in `internal/cli/upgrade_test.go` and update "Permissions" in `docs/reference/fathomctl.md`
- [ ] T026 [US5] Write the 0.7.x to 1.0.0 upgrade note in `RELEASE.md`. First and prominent: overlays that patch node-check writes out of `fathom-manager-role` must move to the new roles **before** upgrading, or they grant them cluster-wide again. Then: the running manager may report permission errors for a few seconds while the roles are replaced. Then: plain `kubectl apply` leaves the Role and RoleBinding `fathom-addon-impersonator` behind, which can be deleted once the new manager runs
- [ ] T027 Run `task bundle` and compare the bundle's permissions per ServiceAccount with a bundle built from the commit this pull request starts from. Record the result in the pull request and in `specs/016-capability-selection/research.md` under R5
- [ ] T064 [US5] Decide two grants that no scenario in PR 1's suite requests: cluster-wide `create` and `patch` on core-group events (only leader election writes core events, and it has its own namespaced Role; `docs/reference/operator-rbac.md` says both groups are needed, #243), and `get` and `patch` on every `/status` (status is written with `update`). First close the blind spot: the whole-operator run has runtime loading on, where the leader-election lock records no events, so add a run with it off. Then remove the markers and their entries in `notRequested`. If nothing is refused, keep them removed, and list them in T009 as accepted differences. Otherwise restore what was refused and record why in `docs/reference/operator-rbac.md`. Update `contracts/permissions.md` and `research.md` R1 with the result
- [ ] T028 Update `AGENTS.md`, `docs/authoring-adapters.md` and `docs/code-map.md` for the new layout and the rule tag. Run `task ci`; let CI run the full e2e suite. Commit as `feat(rbac)!:` with a `BREAKING CHANGE:` footer, because of T064 and the overlays T026 describes

**Checkpoint**: same permissions apart from T064 and T013, one role per capability, a generated table.

---

## Phase 3: Selection with Helm (PR 3) 🎯 MVP

**Goal**: The manager and the chart follow one selection, and affected checks explain
themselves.

**Mergeable because**: nothing changes without a selection. Helm users get the whole
feature, with the withdrawal order in the chart notes.

**Independent Test**: install Envoy Gateway only in kind. Its check reaches a verdict, and a
`DNSCheck` reports `CapabilityDisabled`.

### Tests first

- [ ] T029 [P] [US2] Table tests in `internal/capability/selection_test.go` and `internal/app/options_test.go` for every row under "Manager" and all 22 rows under "Names" in `contracts/configuration.md`, each of them set through its flag, its key and its variable alone: flag over environment over file, including an empty flag over both; unknown keys and variables; invalid states; `active-probes` listed as enabled without an adapter that can use it; `unlisted: enabled` rejected with a message that explains `default` and `disabled`; and a fake capability with `DefaultOn` false, which only listing it turns on
- [ ] T030 [P] [US3] Write an envtest in `internal/controller/capability_reporter_test.go` for the status table in `contracts/runtime-behavior.md`, for all three kinds: a former `Pass`, kept history fields, `AgentReady`, `CoverageComplete` and `ReportsAuthentic` going from `True` to `Unknown` on both node kinds, `AgentPrivileged` on `NodeHealthCheck`, the message when agents had been scheduled, the message in `DNSCheck.status.summary` and an empty `NodeHealthCheck.status.summary`, one event per transition, and the result in `HealthCheck` and `ClusterHealth`
- [ ] T031 [P] [US3] Adapter tests in the `adapter_test.go` of `internal/adapter/coredns`, `nodelocaldns`, `kubestatemetrics` and `certmanager`: with active probes off the client sees no call from the active part, while cert-manager's webhook reads still run; `Skipped` when the check does not mention it, `Unknown` when it does
- [ ] T032 [P] [US1] Render tests in `scripts/helm_capabilities_test.go`: each capability off alone, all off through `unlisted: disabled`, Envoy Gateway only, and the read-only example, each compared with the generated table, and no ServiceAccount for an adapter that is off; no impersonation Role without adapters; no `-active` or `manager-active-probes-<name>` role when either `active-probes` or that adapter is off; ConfigMap `delete` in the operator namespace following the node checks for both values of `leaderElect`; rejected typos, `unlisted: enabled`, `active-probes` listed as enabled without a usable adapter, and selections in `config.data`, `extraArgs` and `extraEnv`; turning off all four probing adapters with `active-probes` not listed renders, and the manager accepts the flags; with the shipped values, every capability flag and `--capability-unlisted` are rendered; with `extraArgs: [--config=/custom/config.yaml]`, feeding the rendered flags and a config file that disables a capability to `Load` leaves it on; `rbac.create=false` renders flags and no role

### Implementation: manager

- [ ] T033 [US2] Implement the selection in `internal/capability/selection.go` as in `data-model.md`: "A listed state wins. Otherwise `Unlisted: disabled` means off, and `Unlisted: default` means the capability's own `DefaultOn`." An empty `Unlisted` means `default`, so existing tests that build `Options` by hand keep all controllers
- [ ] T034 [US2] Add `Capabilities` to `Options`, one `bindings()` row per capability plus `capabilities.unlisted`, and validation, in `internal/app/options.go`. Derive every name from the ID by the rule in `contracts/configuration.md`, in one function of `internal/capability`. Log a warning when nothing will be checked. Copy the names table to `docs/reference/configuration.md`, and test that it lists exactly the names the function gives
- [ ] T035 [US2] In `internal/app/run.go`, build only the selected controllers and adapters, and add the leftover-pod cleanup only when `dns-check` is on, or `active-probes` together with coredns, node-local-dns or kube-state-metrics. Test cert-manager with active probes alone: no cleanup. In `scopedCacheOptions`, limit ServiceAccounts to the operator namespace when both node checks are off and the namespace is set; leave the check kinds cached for all namespaces. Update the call to `scopedCacheOptions` in `internal/app/runtime_wiring_test.go`, whose counts of seven and nine controllers must still hold by default. Cover it in `internal/app/run_test.go` With the cache limited, the core needs the ServiceAccount read in the operator namespace only. In the same change, declare it with `namespace=system` in `internal/controller/addoncheck_controller.go`, `addoncheck_runtime.go`, `addondefinition_controller.go` and `addondefinitionbinding_controller.go`, and add the binding of the new Role to `config/rbac/role_binding.yaml`. It is safe with a node check on, because that role has the cluster-wide read. The `without/node-checks` run must pass on the shipped roles with nothing added
- [ ] T036 [US3] Add `internal/controller/capability_reporter.go`: one reporter used for the three kinds that writes the status from `contracts/runtime-behavior.md`, makes no other write, and has no `Owns`. Register it in `internal/app/run.go` in place of a disabled controller. Declare its own markers (the three kinds `get;list;watch`, their `/status`, events) and give it a case in `internal/app/permissions_envtest_test.go`
- [ ] T037 [US3] Report `CapabilityDisabled` for a disabled adapter in `internal/controller/addoncheck_controller.go`, before `runtimeBacked`, and keep its name reserved in `internal/adapter/registry/registry.go` and in `attach` in `internal/app/runtime_wiring.go`, which today reserves only the names of registered adapters; take them from the capability list. Cover both with runtime loading on and off in `internal/controller/addoncheck_controller_test.go`
- [ ] T038 [US3] Treat a check whose `Ready` reason is `CapabilityDisabled` as due at once in the `AddonCheck`, `DNSCheck`, `NodeCertificateCheck` and `NodeHealthCheck` controllers under `internal/controller/`, with a test for each. In the `AddonCheck` controller, also maintain the `ActiveProbes` condition from `contracts/runtime-behavior.md` and treat a check whose condition does not match the setting as due. Test both directions with a long interval, and that a default install never gets the condition
- [ ] T039 [US3] Add the active-probes field to `Request` and `OutcomeUnknown` in `pkg/adapter/adapter.go`, accept the outcome in `Outcome.Valid`, rank it between `Warn` and `Fail` in `FamilyOutcome`, and in `FamilyRatioVerdict` in `pkg/adapter/ratio.go` keep it out of the population but let it win over `Warn` and `Pass`. Test a family with passing checks, one `Unknown` and ratio thresholds. Map the outcome to `Unknown` in `internal/controller/addoncheck_controller.go`, set `ContractVersion` to 1.2.0 in `pkg/adapter/version.go` (its notes also cover `PolicyRule.Capability`, which T014 added under 1.1.0), and update `docs/authoring-adapters.md`, `docs/architecture.md` and `docs/reference/api-versioning.md`. Two existing tests pin the old contract and change here: `TestOutcomeValid` in `pkg/adapter/adapter_test.go` expects `Unknown` to be invalid, and `pkg/adapter/version_test.go` expects 1.2.0 to be rejected as newer
- [ ] T040 [US3] Honor the field in `internal/adapter/coredns/adapter.go`, `internal/adapter/nodelocaldns/adapter.go`, `internal/adapter/kubestatemetrics/adapter.go` and `internal/adapter/certmanager/adapter.go` until T031 passes
- [ ] T041 [US4] Add `fathom_capability_enabled` and `fathom_capability_blocked_checks` to `internal/metrics/metrics.go`. Set the first for every capability in `internal/app/run.go` when the manager starts, before leader election, and test it with no checks and without leadership. Set the second from the reporter and the `AddonCheck` controller. It counts only checks that report `CapabilityDisabled` or have an explicitly requested part that is `Unknown`, is reported by the leader only, and drops checks that are deleted. Test a `Skipped` part, which does not count, and a deletion. Document them in `docs/guides/monitoring.md`
- [ ] T042 [P] [US3] Add `CapabilityDisabled` to `blockingReasons` in `internal/cli/wait.go`, with a case in `internal/cli/wait_test.go`. In `internal/cli/snapshot_test.go`, check that all four check kinds show the disabled-capability message

### Implementation: chart

- [ ] T043 [US1] Add `capabilities` to the chart's `values.yaml`, flat, with `unlisted` and the 21 IDs as keys, and a closed schema to `values.schema.json`. In `scripts/helm_capabilities_test.go`, test that values, schema and capability list have the same keys, and that setting each of the 20 renders its flag with that value. The comments on the two node-check values give the "delete the checks first" order
- [ ] T044 [US1] Add one helper for the effective state to `templates/_helpers.tpl`. It reads the defaults from `files/capability-rbac.yaml`. It rejects `unlisted: enabled` with the explanation; the schema must let that value through, because its own error would not explain it. Use the effective state for every role in `templates/clusterrole.yaml` and `templates/addon-rbac.yaml`, and the declared values, empty for unlisted ones, for the flags in `templates/deployment.yaml`, which are always rendered. Fail on the rejected settings from T032
- [ ] T045 [P] [US4] In `templates/NOTES.txt`, while a node check is off, print the note from `contracts/configuration.md`, with a command that lists the remaining agents of that kind in all namespaces by the labels in `contracts/runtime-behavior.md`
- [ ] T046 [P] [US1] Ship the read-only example as `examples/read-only-values.yaml` in the chart, rendered by T032

### Proofs

- [ ] T047 [US2] In `internal/app/permissions_envtest_test.go`, run the enabled checks on only the rendered roles for each writing capability off alone and for the read-only example. The `without/*` runs already do this for `dns-check` and the node checks, by leaving out the controllers: make them use the selection, and add `active-probes` and the example. Add a run with every capability off: a check of each kind gets its status, its `HealthCheck` mirrors it, and its reports are pruned after it is deleted. Keep the runs of single controllers on their markers. Run the `AddonCheck` and runtime definition ones with both node checks off, so that the cache is limited to the operator namespace and the `namespace=system` rule is enough
- [ ] T048 [US5] In the same suite, run with a copy of the 0.7.x roles from T008 as an `rbac.create=false` install, with and without a selection
- [ ] T049 [US1] Add `test/e2e/capability_selection_test.go`: install the chart with Envoy Gateway only. Assert a verdict, a held leader Lease, a pruned report after deleting a check with a short `retention.report_window`, `CapabilityDisabled` on a `DNSCheck`, and `no` from `kubectl auth can-i` for impersonating the cilium account and for creating pods
- [ ] T050 [US4] In the same file, turn a node check off with Helm in the right order and then in the wrong one. Put the checks in a namespace other than the operator's. After deleting the check in the second case, its DaemonSet, ServiceAccount, Role, RoleBinding and NetworkPolicy are gone, and a report ConfigMap whose owner reference the test removed beforehand is found and deleted by name, while the reports of another check in the same namespace survive. Also leave an unscheduled probe pod (a node selector that matches nothing) and a finished one, turn both probe capabilities off, and check that both are found by label and deleted by name
- [ ] T051 [US5] In the same file, upgrade the published 0.7.x chart to a narrow selection in one step and assert that none of the old objects remain. Skip with a clear message when the registry cannot be reached
- [ ] T052 Give the new specs a standalone shard `capabilities`, because they install Fathom themselves. Follow the `lifecycle` shard in each place: `STANDALONE_SHARDS` and the spec's path in `scripts/e2e-shards.sh`; a label in `test/utils/utils.go` that `ParseAddonSelection` accepts only alone, that the full-stack `LabelFilter` excludes, and for which `HelmfileSelectors` returns `tier=core` and `addon=envoy-gateway`; the same selector in `e2e:cluster:addons` and no `install` or `deploy` in `e2e:cluster:fathom` in `Taskfile.yml`, while the images are still loaded; `.github/workflows/e2e.yml`; and `test/e2e/fixtures/README.md`. Cover it in `scripts/e2e_shards_gate_test.go` and `test/utils/utils_test.go`
- [ ] T053 [US3] Add `CapabilityDisabled` and the `ActiveProbes` condition to `docs/reference/status-conditions.md`, and a short Helm section with the withdrawal order to `docs/reference/configuration.md`.
- [ ] T054 Run `task ci`; let CI run the full e2e suite. Commit as `feat:`

**Checkpoint**: #422's original request works with Helm.

---

## Phase 4: Kustomize, OLM and the guide (PR 4)

**Goal**: Kustomize users build a selected install from parts. Everyone has one withdrawal
guide.

**Mergeable because**: `config/default` renders what it did; everything else is new.

**Independent Test**: build an overlay with `config/selective` and the Envoy Gateway
component, and get the permissions the chart gives for the same selection.

- [ ] T055 [P] [US1] Render tests in `scripts/kustomize_capabilities_test.go`: each component alone, and all but one in turn, match the generated table; each component's directory and variable follow the names rule; the base plus the components that are on by default equals `config/default`; a fake capability that ships off is not in `config/default` and works when its component is added to it with `namespace` and without `namePrefix`: every binding names `fathom-controller-manager` in the operator namespace, and the impersonation Role names its own account; the Envoy Gateway and read-only selections equal the chart's permissions; another prefix and namespace; the objects of `config/default` that a narrow selection lacks are exactly those in the table under "Removing old objects" in `contracts/runtime-behavior.md`; the environment variables of each component, including `FATHOM_CAPABILITIES_ACTIVE_PROBES=enabled` from every `-active` variant; both variants of one adapter, and a read-only and an active variant of different adapters in either order, fail the build
- [ ] T056 [US1] Generate `config/components/capabilities/<id>/` in `internal/adapter/rbacgen/rbacgen.go`: a Component with the capability's directory and its environment variable. Give coredns, node-local-dns, kube-state-metrics and cert-manager a second `addon-<name>-active` variant that also sets `FATHOM_CAPABILITIES_ACTIVE_PROBES=enabled` and includes the adapter's role directory, not its read-only component. Give the variants of these four the annotation patches that refuse a mix (`research.md`, R3). `verify-generated` already covers `config/`
- [ ] T057 [US1] Add `config/selective/kustomization.yaml`: the core of `config/rbac` (`manager-role`, leader election and metrics review), the manager, and metrics as in `config/default`, and `FATHOM_CAPABILITIES_UNLISTED=disabled`, and the two annotations that T056 tests, with no prefix or namespace. Kustomize refuses files outside its own directory. So move the core's files into `config/rbac/core`, which `config/rbac` then lists next to `capabilities` and `config/selective` uses alone, and move `metrics_service.yaml` and `manager_metrics_patch.yaml` from `config/default/` into a component, `config/components/metrics/`, that both use, and follow every reference to them; T055 proves that `config/default` renders the same
- [ ] T058 [P] [US1] Add a read-only example overlay in `config/samples/capabilities/read-only/kustomization.yaml`, built by T055 and left out of `config/samples/kustomization.yaml`
- [ ] T059 [US4] Write `docs/guides/turning-off-capabilities.md` from `contracts/runtime-behavior.md`, with the commands that T050 and T061 run. Every cleanup lists first and deletes by exact name. Cover: what it is worth, the order per capability, what happens if it is skipped, removing old objects by exact name, leftover report ConfigMaps and probe pods in every state, and 0.7.x to a narrow selection, including the admission policy when both node checks go off. Link it from `docs/guides/README.md`, `RELEASE.md` and the chart's `templates/NOTES.txt`
- [ ] T060 [P] [US2] Document kustomize and OLM in `docs/reference/configuration.md`, including that OLM keeps the bundle's permissions and cannot turn on a capability that ships off, that an overlay on `config/default` must set `namespace` and must not set `namePrefix`, and why a mix of adapter variants fails to build.
- [ ] T065 [US2] Prove the OLM side as far as this repository can, in `scripts/olm_capabilities_test.go`: build `config/manifests`, which is what `operator-sdk generate bundle` reads, and assert that the manager's Deployment has no `--capability-` flag and no `FATHOM_CAPABILITIES_` variable, and that a fake capability that ships off brings no role. T029 covers that the manager honors each variable. That OLM puts `spec.config.env` on the Deployment is OLM's own documented behavior and is not tested here; CI has no OLM and builds the bundle only on release
- [ ] T061 [US4] In `test/e2e/capability_selection_test.go`, apply the published 0.7.x `install.yaml` with `kubectl` and run a node check, so that the admission policy exists. Delete the check, apply a narrow overlay, then run the guide's deletions. Assert that the Role and RoleBinding `fathom-addon-impersonator` are gone and that the operator can no longer impersonate the account of an adapter that is off. Assert that no role, binding or reader account of an unselected capability and no admission policy remains, and that the enabled check still runs. Before the deletions, apply the roles and reader accounts of a second install with another prefix and namespace, and assert that they survive
- [ ] T062 After 1.0.0 is released, build an overlay from the tagged GitHub URLs shown in `docs/reference/configuration.md` and record the result on #422
- [ ] T063 Run `task ci`; let CI run the full e2e suite. Commit as `feat(kustomize):`

**Checkpoint**: all install methods are covered. Check #422's criteria one by one, with a
link to the proof for each, before closing it.

---

## Dependencies

- PR 1 → PR 2 → PR 3 → PR 4. PR 2 also waits for #436 and #440.
- Spec 015 adds its capability after PR 3, and its kustomize component after PR 4.

| Phase | Order inside it |
|---|---|
| 1 | T001 → T002 → T003 → T005 → T006 → T007. T004 before T005 |
| 2 | T008 before T009 and T016. T011 to T015 before T016. T016 → T017, T018 → T009 passes → T064 → T023 to T025, T027, T028 |
| 3 | T033 → T034 → T035 → T036, T037 → T038. T039 → T040. T036 to T040 → T041. T043 → T044 → T047 to T051 |
| 4 | T056 and T057 → T055 passes → T059 → T061. T065 after PR 3 |

| Story | Complete after |
|---|---|
| US1 | PR 3 for Helm, PR 4 for kustomize |
| US2 | PR 3 for Helm, PR 4 for kustomize |
| US3 | PR 3 |
| US4 | PR 3 for Helm, PR 4 for plain `kubectl` |
| US5 | PR 2, proved again in PR 3 |

## Parallel work

- PR 2: T008, T010, T014, T015 before the generator; T019 to T022 and T023 after it.
- PR 3: the four test tasks T029 to T032; then manager (T033 to T040) and chart (T043 to
  T046) side by side.
- PR 4: T055, T058, T060 and T065.

## Implementation strategy

The MVP is PR 3: it is the first one a user notices, and covers #422's original request.
PRs 1 and 2 come first because they make the permissions accurate and reviewable. Before
implementing, run `/speckit-analyze`; after PR 4, the mandatory adversarial review.
