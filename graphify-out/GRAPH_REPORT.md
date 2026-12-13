# Graph Report - fathom-379  (2026-12-13)

## Corpus Check
- 826 files · ~951,959 words
- Verdict: corpus is large enough that graph structure adds value.
- Unclassified: 15 file(s) not represented in the graph (top: (none) 10, .node-agent 1, .probe 1)

## Summary
- 10431 nodes · 29346 edges · 599 communities (487 shown, 112 thin omitted)
- Extraction: 85% EXTRACTED · 15% INFERRED · 0% AMBIGUOUS · INFERRED: 4443 edges (avg confidence: 0.84)
- Token cost: 0 input · 0 output

## Graph Freshness
- Built from commit: `d9a98045`
- Run `git rev-parse HEAD` and compare to check if the graph is stale.
- Run `graphify update .` after code changes (no API cost).

## Community Hubs (Navigation)
- addoncheck_runtime_test.go
- quorum-ratio-rollups/cmd/probe/main_test.go
- NodeCertificateCheck
- v1alpha1/deepcopy_test.go
- cmd/node-agent/main.go
- budget_test.go
- runUninstall
- hostile_input_test.go
- Fathom Documentation Index
- fathom_check_result Gauge (one-hot current result)
- NodeHealthCheck
- observeCheck
- addondefinition_lifecycle_test.go
- deploymentInNamespace
- fakeFactory
- quorum-ratio-rollups/internal/adapter/certmanager/adapter_test.go
- HealthReportResult
- quorum-ratio-rollups/internal/adapter/declarative/engine_test.go
- assertHasOutcome
- NewRootCommand
- newFakeClient
- newLifecycleEnv
- quorum-ratio-rollups/internal/probe/pod_test.go
- Init
- Probe/Node-Agent Version Lockstep Gate
- quorum-ratio-rollups/internal/controller/healthreport_idempotency.go
- quorum-ratio-rollups/scripts/version_lockstep_gate_test.go
- k8s.io/apimachinery/pkg/apis/meta/v1/unstructured.Unstructured
- internal/adapter/certmanager/adapter_test.go
- cmd/probe/main_test.go
- DefaultOptions
- AddonCheck
- installedEnv
- DNSCheck
- assertHasDetail
- Execute
- api/v1alpha1/deepcopy_test.go
- newFakeClient
- assertHasDetail
- Tasks: DNSCheck Reconciler
- properties
- Tasks: fathomctl CLI
- HealthCheck
- deploymentInNamespace
- k8s.io/client-go/rest.Config
- versions
- quorum-ratio-rollups/test/utils/utils.go
- main
- sigs.k8s.io/controller-runtime.Manager
- common.sh
- Implementation Plan: Pre-1.0 CRD Validation Hardening
- Outcome
- newScheme
- Implementation Plan: Quorum/Ratio Semantics for Managed-Resource Rollups
- Adversarial Review Findings — v0.5.0 Release Gate (#217)
- HealthReport
- Scan
- Tasks: [FEATURE NAME]
- .claude/skills/speckit-analyze/SKILL.md
- .Run
- github.com/spf13/cobra.Command
- Quickstart Validation: Quorum/Ratio Rollups
- Tasks: DNSCheck Completion
- exportFactory
- fakeAdapter
- Guard
- versions
- .agents/skills/speckit-analyze/SKILL.md
- join
- runtimeDefinition
- pruneHealthReports
- Tasks: Adversarial Codebase Review for the v0.5.0 Release Gate
- Tasks: Cadence-Aware Staleness Semantics for ClusterHealth
- Feature Specification: Cadence-Aware Staleness Semantics for ClusterHealth
- RuntimeLeadership
- Execution Steps
- ObserveCheck
- dnscheck_validation_test.go
- execVerb
- properties
- options.go
- drainFixtures
- k8s.io/api/core/v1.Pod
- assertFamily
- go_pkg_errors
- PolicyRule
- context.Context
- CompileRuntime
- Feature Specification: DNSCheck Resource Contract
- Implementation Plan: Cadence-Aware Staleness Semantics for ClusterHealth
- printInstalled
- NewEngine
- properties
- spec
- runProjection
- quorum-ratio-rollups/internal/adapter/declarative/evaluator.go
- Core Principles
- .Evaluate
- 5. ClusterHealth staleness is the stalest child, and is a signal not a verdict
- NewRootCommand
- Execution Steps
- ClusterHealth
- Contract: `ClusterHealth.Status`
- Registry
- observeCheck
- quorum-ratio-rollups/internal/controller/nodecertificatecheck_helpers.go
- Tasks: Pre-1.0 CRD Validation Hardening
- lifecycle.go
- renderRuntimeChart
- install
- versions
- deepCopyContract
- runReports
- quorum-ratio-rollups/internal/nodecert/paths.go
- Tasks: DNSCheck Resource Contract
- Implementation Plan: DNSCheck Completion
- Research: fathomctl CLI
- annotations
- enabled
- NewBudget
- EnsureCompatible
- MustEngine
- NewMetricsServerEngine
- newTestLeadership
- .agents/skills/speckit-plan/SKILL.md
- app/run.go
- Entity: `DNSCheck`
- k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1.CustomResourceDefinition
- .agents/skills/speckit-specify/SKILL.md
- NodeReportConfigMapName
- values.schema.json
- properties
- .agents/skills/speckit-tasks/SKILL.md
- Feature Specification: [FEATURE NAME]
- runtimeCheckFixture
- Tasks: fathomctl Lifecycle Verbs
- .IsReadOnly
- .Run
- options.go
- Feature Specification: Node-agent metrics security
- Tasks: Quorum/Ratio Semantics for Managed-Resource Rollups
- Feature Specification: Adversarial Codebase Review for the v0.5.0 Release Gate
- .claude/skills/speckit-plan/SKILL.md
- .claude/skills/speckit-specify/SKILL.md
- .claude/skills/speckit-tasks/SKILL.md
- registry/runtime_test.go
- SetRunningInClusterForTest
- Tasks: Node-agent metrics security
- Core Principles
- Changed: AddonCheck (`fathom.skaphos.io/v1alpha1`, namespaced)
- Research: Pre-1.0 CRD Validation Hardening
- API / CRD Contract-Stability Candidates — commit cb845dd
- Correctness / Reconcile-Time Review — Candidates
- Implementation Plan: DNSCheck Resource Contract
- Phase 0 Research: DNSCheck Resource Contract
- Feature Specification: DNSCheck Completion
- RBAC / Least-Privilege Review — Fathom operator (commit cb845dd)
- Quickstart: Validating Cadence-Aware Staleness
- newFakeClient
- Validate
- nodehealth/paths.go
- .Reconcile
- internal/adapter/coredns/adapter_test.go
- Implementation Plan: [FEATURE]
- Entities
- Phase 0 Research: Adversarial Codebase Review for the v0.5.0 Release Gate
- Quickstart: Validating the DNSCheck Resource Contract
- .claude/skills/speckit-checklist/SKILL.md
- Phase 0 Research: Cadence-Aware Staleness Semantics for ClusterHealth
- upgrade_path_gate_test.go
- Quickstart Validation: fathomctl CLI
- assertHasOutcome
- .agents/skills/speckit-checklist/SKILL.md
- quorum-ratio-rollups/internal/adapter/rbacgen/rbacgen.go
- versions
- Research: Quorum/Ratio Semantics for Managed-Resource Rollups
- Quickstart Validation: Pre-1.0 CRD Validation Hardening
- Implementation Plan: Adversarial Codebase Review for the v0.5.0 Release Gate
- Quickstart: Validating the v0.5.0 Adversarial Review Release Gate
- Supply-Chain / CI-Integrity Review — Fathom @ cb845dd
- Phase 1 Data Model: Cadence-Aware Staleness Semantics
- Data Model: DNSCheck Completion
- .claude/skills/speckit-clarify/SKILL.md
- .claude/skills/speckit-implement/SKILL.md
- Research: DNSCheck Completion
- .agents/skills/speckit-clarify/SKILL.md
- MustEngine
- Phase 1 Data Model: DNSCheck Reconciler
- .agents/skills/speckit-implement/SKILL.md
- Implementation Plan: fathomctl CLI
- k8s.io/apimachinery/pkg/runtime.Object
- Specification Quality Checklist: Cadence-Aware Staleness Semantics for ClusterHealth
- payloads.go
- newHealthCheckTargetRegistry
- Specification Quality Checklist: Adversarial Codebase Review for the v0.5.0 Release Gate
- Specification Quality Checklist: DNSCheck Resource Contract
- Contract: Probe `dns` Mode CLI
- .claude/skills/speckit-constitution/SKILL.md
- Contract: HealthReport retention and the per-kind cap
- Contract: CRD Schema-Compatibility Gate
- Deliverable Contracts: Findings Report, Refuted Record, Coverage Statement
- Security review candidates — Fathom (commit cb845dd)
- Specification Quality Checklist: DNSCheck Completion
- CheckResult
- Feature Specification: fathomctl CLI
- Contract: HealthCheck Target Projection
- versions
- Research: fathomctl Lifecycle Verbs
- Research: Node-agent metrics security
- versions
- .claude/skills/speckit-taskstoissues/SKILL.md
- Quickstart Validation: DNSCheck Completion
- Feature Specification: DNSCheck Reconciler
- bindAddress
- thresholds
- check-version-lockstep.sh
- scripts/coverage_gate_test.go
- .agents/skills/speckit-constitution/SKILL.md
- Security Policy
- [CHECKLIST TYPE] Checklist: [FEATURE NAME]
- Contract: Runtime Clamp Signal
- Contract: DNSCheck Admission Validation
- Phase 3: User Story 1 — Declare DNS intent and have it validated (P1)
- Phase 0 Research: DNSCheck Reconciler
- Feature Specification: fathomctl Lifecycle Verbs
- definitionE2EAPIFixture
- Implementation Plan: Runtime Addon Definitions
- ClusterHealthChildSummary
- recordingManager
- versions
- RFC 1. AddonDefinition as a CRD — make adapters installable, not compiled in
- Contract: DNSCheck Metrics, Events, and RBAC
- DNSCheckSpec
- time.Time
- spec
- AddonCheckList
- liveness
- projectedLabels
- Contract: DNSCheck Reconcile Loop
- User Scenarios & Testing *(mandatory)*
- check-coverage.sh
- e2e-shards.sh
- Contract: CRD Admission Validation
- Implementation Strategy
- .agents/skills/speckit-taskstoissues/SKILL.md
- serviceAccountToken
- Problem
- post-install.sh
- check-crd-compat.sh
- spec
- BuildAdapterRegistry
- quorum-ratio-rollups/internal/adapter/declarative/podprojection_test.go
- spec
- spec
- versions
- github.com/skaphos/fathom
- github.com/skaphos/fathom/tools
- thresholds
- NewCache
- 014-api-v1-promotion/spec.md
- spec
- spec
- versions
- versions
- Tasks: Stable `v1` API for the Established Check Kinds
- spec
- rules
- spec
- spec
- spec
- go_pkg_time
- versions
- kedaHealthyObjects
- status.go
- kedaHealthyObjects
- Implementation Plan: DNSCheck Reconciler
- addondefinition_payloads.go
- Quickstart Validation: DNSCheck Reconciler
- User Scenarios & Testing *(mandatory)*
- defaultControllers
- quorum-ratio-rollups/internal/nodecert/scan_test.go
- BuiltInAdapters
- Specification Quality Checklist: DNSCheck Reconciler
- Rationale: in-process interface over gRPC/OCI/plugin loaders
- versions
- spec
- properties
- Implementation Strategy
- spec
- spec
- MustEngine
- CLI-side types (`internal/cli`, unexported)
- fathomctl_lifecycle_test.go
- Contract: fathomctl command surface
- Data Model: fathomctl CLI
- internal/adapter/rbacgen/rbacgen.go
- Specification Quality Checklist: fathomctl CLI
- Contract: on-demand run trigger (operator side)
- User Scenarios & Testing *(mandatory)*
- 8. Drive the Fathom lifecycle from fathomctl through the Helm library
- internal/adapter/declarative/field_test.go
- TestEnvoyGateway_HealthyAndNoGatewaysSkipped
- Adversarial Review: fathomctl Lifecycle Verbs (spec 013)
- internal/adapter/declarative/annotation_test.go
- Research: Stable `v1` API for the Established Check Kinds
- DefinitionDNSLabel
- Implementation Plan: fathomctl Lifecycle Verbs
- .Evaluate
- fathomctl-dist.sh
- versions
- runtime_compile.go
- with
- task
- Feature Specification: Complete AddonDefinition Design RFC
- .agents/skills/speckit-adversarial-review/SKILL.md
- .claude/skills/speckit-adversarial-review/SKILL.md
- runtime.md
- Feature Specification: Runtime Addon Definitions
- subjects
- 010-node-agent-metrics-security/data-model.md
- Proposed PR shape
- check_crd_compat_test.go
- Scheduler
- 0001-addondefinition-crd.md
- Typed definition wire contract
- lifecycleEnv
- properties
- Design Entities
- RFC execution evidence
- Implementation Plan: Complete AddonDefinition Design RFC
- ReportConfigMapName
- TestHealthCheckReconcile_EmitsSpan
- Runtime qualification evidence
- Adversarial review — spec 014, api/v1 promotion
- Result
- properties
- Research: Complete AddonDefinition Design RFC
- Tasks: Complete AddonDefinition Design RFC
- Final checkpoint checks and development-cluster validation
- Research and decisions
- Tasks: Runtime Addon Definitions
- properties
- properties
- TestAnnotationStaleness_NamedLock
- assertFamily
- 7. Load typed addon definitions under explicit administrator authority
- versions
- RFC Review Contract: AddonDefinition
- image
- versions
- walk
- Runtime acceptance contract
- k8s.io/api/core/v1.Pod
- Quickstart: Validating fathomctl Lifecycle Verbs
- Specification Quality Checklist: Runtime Addon Definitions
- Data model
- with
- spec
- Adversarial review — implementation checkpoint
- versions
- .Name
- versions
- spec
- ClusterHealthList
- spec
- New
- operator_rbac_doc_test.go
- vars
- nodeagent_metrics_test.go
- internal/nodecert/scan_test.go
- ClusterHealthStatus
- tasks
- upgrade.go
- GitHub Copilot Instructions for Fathom
- AddonDefinitionBindingSpec
- runArgoCD
- main
- CheckTargetRef
- runtime_wiring_test.go
- HealthCheckStatus
- normalizeShell
- spec
- spec
- SetRunningInClusterForTest
- fathom_v1_healthcheck.yaml
- check-ghcr-public.sh
- DefinitionVersionSource
- spec
- Budget
- port
- internal/adapter/declarative/versiondetect_test.go
- healthcheck.yaml
- with
- values
- requireAPIServer
- spec
- lifecycle_path_test.go
- env
- sync.Mutex
- spec
- release
- msHealthyObjects
- fakeGHCRTokenEndpoint
- Chart.yaml
- jobs
- with
- requests
- TestMain
- name
- with
- ConfigureCheckLabels
- releases
- shard
- cli/version_test.go
- Implementation execution evidence
- NewExternalDNSEngine
- env
- fathom_v1_clusterhealth.yaml
- quorum-ratio-rollups/internal/controller/tracing_test.go
- e2e
- e2e.yml
- steps
- env
- sanctioned
- clusterhealth.yaml
- fathomctl-build
- runLs
- VerifyReportBinding
- build
- role.yaml
- env
- plan
- steps
- time.Duration
- AddonCheck
- HealthReportList
- steps
- steps
- Authoring an Adapter Guide
- reuse
- on
- on
- checkGauges
- Opt-in preview qualification guide
- cmds
- test-e2e
- fathomctl-dist
- repositories
- AddonCheckStatus
- HealthReportStatus
- HealthReportTargetRef
- NodeCertificateCheckList
- Runtime add-on definitions (qualification preview)
- .Update
- bundle-build
- config
- pilot
- alert_rules_gate_test.go
- quorum-ratio-rollups/internal/controller/policy_validation_test.go
- DefinitionTarget
- lockedBuffer
- release.yml
- bundle-push
- catalog-build
- catalog-push
- clean
- crd-compat
- default
- docker-build
- docker-buildx-push
- docker-push
- e2e:cluster:addons
- e2e:cluster:down
- e2e:cluster:samples
- fmt
- gen:addon-rbac
- generate
- helm:sync
- readyzCheck
- manifests
- node-agent-build
- node-agent-docker-build
- node-agent-docker-buildx-push
- node-agent-docker-push
- probe-build
- probe-docker-build
- probe-docker-buildx-push
- probe-docker-push
- test
- verify-alert-rules
- verify-generated
- verify-version-lockstep
- vet
- vuln
- image
- webhook
- global
- SAUsername
- selfMonitor
- processor
- dco
- quality
- version-lockstep
- webhookEntry
- Network policies
- prometheus-rule/kustomization.yaml
- Specification Quality Checklist: fathomctl Lifecycle Verbs
- Implementation Strategy
- Contract: fathomctl Lifecycle Verbs
- lint-fix
- AddonDefinitionSpec
- AddonDefinitionStatus
- DefinitionAnnotationStaleness
- DefinitionCheck
- DefinitionCondition
- DefinitionConfigMap
- DefinitionCRD
- DefinitionCronJob
- DefinitionFamily
- DefinitionField
- DefinitionPodProjection
- DefinitionReadRule
- DefinitionStatusCondition
- DefinitionWebhook
- DefinitionWorkload
- samples/kustomization.yaml
- certController
- Rationale: CRD history without external storage dependency
- AddonCheckFamilyPolicy
- AddonCheckSpec
- ClusterHealth
- ClusterHealthSpec
- HealthCheck
- HealthCheckList
- HealthCheckSpec
- HealthReport
- HealthReportCheck
- HealthReportSpec
- NodeCertificateCheck
- NodeCertificateCheckSpec
- NodeCertificateCheckStatus
- refuseUnknownKinds
- clusterHealthSelectsHealthCheck
- crd_kustomization_test.go
- runLockstep
- AddonDefinition
- DispatchBarrier

## God Nodes (most connected - your core abstractions)
1. `assertHasOutcome()` - 142 edges
2. `assertHasOutcome()` - 122 edges
3. `execVerb()` - 117 edges
4. `CheckResult` - 109 edges
5. `newRuntimeCheckFixture()` - 87 edges
6. `newFakeClient()` - 80 edges
7. `NodeHealthCheck` - 78 edges
8. `newFakeClient()` - 77 edges
9. `Family` - 76 edges
10. `HealthReport` - 75 edges

## Surprising Connections (you probably didn't know these)
- `EnsureCompatible()` --semantically_similar_to--> `CRD Maturity Ladder (alpha/beta/GA)`  [INFERRED] [semantically similar]
  pkg/adapter/version.go → docs/reference/api-versioning.md
- `Shared type relocation` --references--> `DefinitionLeaderEpoch`  [INFERRED]
  specs/014-api-v1-promotion/data-model.md → api/v1/leaderepoch.go
- `R16. Delivery sequencing` --references--> `DefinitionLeaderEpoch`  [INFERRED]
  specs/014-api-v1-promotion/research.md → api/v1/leaderepoch.go
- `3. Upgrade from the previous release` --references--> `ClusterHealth`  [INFERRED]
  specs/014-api-v1-promotion/quickstart.md → api/v1/clusterhealth_types.go
- `Stopping a check` --references--> `HealthReport`  [INFERRED]
  docs/guides/dns-checks.md → api/v1/healthreport_types.go

## Import Cycles
- 2-file cycle: `api/v1/dnscheck_validation_test.go -> api/v1/validation_test.go -> api/v1/dnscheck_validation_test.go`
- 2-file cycle: `api/v1/dnscheck_validation_test.go -> api/v1/nodehealthcheck_validation_test.go -> api/v1/dnscheck_validation_test.go`
- 2-file cycle: `api/v1/nodehealthcheck_validation_test.go -> api/v1/validation_test.go -> api/v1/nodehealthcheck_validation_test.go`
- 2-file cycle: `internal/adapter/impersonation/runtime_control_test.go -> internal/adapter/impersonation/runtime_test.go -> internal/adapter/impersonation/runtime_control_test.go`
- 3-file cycle: `api/v1/dnscheck_validation_test.go -> api/v1/validation_test.go -> api/v1/nodehealthcheck_validation_test.go -> api/v1/dnscheck_validation_test.go`
- 3-file cycle: `api/v1/dnscheck_validation_test.go -> api/v1/nodehealthcheck_validation_test.go -> api/v1/validation_test.go -> api/v1/dnscheck_validation_test.go`

## Hyperedges (group relationships)
- **AddonCheck → HealthCheck → ClusterHealth chain with HealthReport history** — readme_addoncheck, readme_healthcheck, readme_clusterhealth, readme_healthreport, readme_aggregation_chain [EXTRACTED 1.00]
- **Alerting-grade observability contract surface (gauges, events, alert rules)** — specs_001_alerting_observability_contracts_metrics_fathom_check_result, specs_001_alerting_observability_contracts_metrics_fathom_check_last_run_timestamp_seconds, specs_001_alerting_observability_contracts_metrics_alert_rules, specs_001_alerting_observability_contracts_events_resultchanged, specs_001_alerting_observability_contracts_events_failure_reasons [EXTRACTED 1.00]
- **Probe-pod lifecycle: build, launch, parse, sweep orphans** — internal_probe_pod_pod, internal_probe_launcher_launcher, internal_probe_sweeper_sweeper, docs_architecture_probe_pod_model [EXTRACTED 1.00]
- **Speckit artifact pipeline for feature 001 (spec → plan → tasks → quickstart)** — specs_001_alerting_observability_spec_alerting_observability, specs_001_alerting_observability_plan_alerting_observability_plan, specs_001_alerting_observability_tasks_alerting_observability_tasks, specs_001_alerting_observability_quickstart_validation [EXTRACTED 1.00]

## Communities (599 total, 112 thin omitted)

### Community 0 - "addoncheck_runtime_test.go"
Cohesion: 0.03
Nodes (145): TestAddToScheme(), TestGroupVersion(), TestHealthReportResultSeverity_OrderingAcrossEnumValues(), TestHealthReportResultSeverity_PassIsLowestNonZero(), TestNodeHealthNodeResultsCapMatchesSchema(), specValidationRules(), TestEveryGeneratedCRDIsCategorised(), TestGeneratedCRDEmbedsChildCap() (+137 more)

### Community 1 - "quorum-ratio-rollups/cmd/probe/main_test.go"
Cohesion: 0.11
Nodes (34): runDNS(), runHTTPGet(), runTCPConnect(), runTCPListen(), scanMetricFamilies(), splitComma(), captureResult(), claimAndReleasePort() (+26 more)

### Community 2 - "NodeCertificateCheck"
Cohesion: 0.05
Nodes (59): NodeCertificateCheckReconciler, nodeCertRollupDecision, reportRejection, Auxiliary roles shipped alongside the operator, Operator ClusterRole rules, Operator RBAC, Runtime-created RBAC, Why these grants are cluster-scoped (+51 more)

### Community 3 - "v1alpha1/deepcopy_test.go"
Cohesion: 0.31
Nodes (18): deepCopyContract(), fullyPopulatedAddonCheck(), fullyPopulatedClusterHealth(), fullyPopulatedHealthCheck(), fullyPopulatedHealthReport(), fullyPopulatedNodeCertificateCheck(), runtimeObjectContract(), TestDeepCopy_AddonCheck() (+10 more)

### Community 4 - "cmd/node-agent/main.go"
Cohesion: 0.30
Nodes (19): boundedContext(), certificatePass(), certificatePassWithClock(), TestProbeHealthz(), healthPass(), healthPassWithClock(), main(), pendingReportFresh() (+11 more)

### Community 5 - "budget_test.go"
Cohesion: 0.09
Nodes (47): helperDBudget(), helperDCacheRecompiles(), helperDChecks(), helperDContractRows(), helperDDrain(), helperDEnqueue(), helperDEvidence(), helperDGrants() (+39 more)

### Community 6 - "runUninstall"
Cohesion: 0.15
Nodes (21): namespaceEntry, namespaceInventory, uninstallOptions, deleteAndWait(), deleteOperatorCreated(), fathomOwned(), inventoryNamespace(), leaderElectionID() (+13 more)

### Community 7 - "hostile_input_test.go"
Cohesion: 0.11
Nodes (35): AddonDefinition, runtimeAdapter, compileRuntime(), CompileRuntimeScoped(), lowerRuntime(), Guard, unresolvedReads(), DiscoveryExpectations() (+27 more)

### Community 8 - "Fathom Documentation Index"
Cohesion: 0.17
Nodes (31): ADR-0001 In-process Adapter Contract, ADR-0002 HealthReport as First-class CRD, ADR-0003 Probe-pod Model, Rationale: representative network topology without a DaemonSet, ADR-0004 HealthCheck as Thin Wrapper, Rationale: uniform wrapper preserves aggregator contract, Aggregation / Status-Mirror Chain, ClusterHealth-from-HealthCheck.status-only Invariant (+23 more)

### Community 9 - "fathom_check_result Gauge (one-hot current result)"
Cohesion: 0.06
Nodes (49): ClusterHealth External Contract (derived only from HealthCheck.status), Cobra+Viper Configuration Model (flag → env → file → default), Run e2e After Major Changes Policy, AGENTS.md Repository Guidelines (CLAUDE.md symlink), SPDX Boilerplate Header, Breaking Change: ClusterHealth Made Cluster-Scoped (0.4.0), DCO Sign-Off Requirement, Contributor Safety Expectations (Bounded Work, Minimal RBAC) (+41 more)

### Community 10 - "NodeHealthCheck"
Cohesion: 0.03
Nodes (115): TestDeepCopy_NodeHealthCheckTolerationsEmptyIsPreserved(), DefaultNodeHealthConditions(), items(), NodeHealthCheckReconciler, TestNodeDetailMetricsWithdrawAtReconcileEntryWithoutAffectingSiblingCheck(), TestEnsureAgentRBACDrainsLegacyBindingsWithoutClusterRoleRequests(), admissionPolicyUnsupported(), ensureReportAuthenticityPolicy() (+107 more)

### Community 11 - "observeCheck"
Cohesion: 0.11
Nodes (27): ctrlRegistryGather(), gatherCheckSeries(), gatherOneHot(), TestDeleteCheckSeries(), TestObserveCheckFlipsResult(), TestObserveCheckOneHotInvariant(), TestObserveCheckSentinels(), checkGaugeValue() (+19 more)

### Community 12 - "addondefinition_lifecycle_test.go"
Cohesion: 0.11
Nodes (80): lifecycleFixture, TestBuiltInChecksStillRunInlineWhileRuntimeIsWired(), addonSA(), TestAdapterClient(), TestFinalFenceUsesTheValidatedBindingServiceAccount(), conditionByType(), lifecycleBinding(), lifecycleBindingNamed() (+72 more)

### Community 13 - "deploymentInNamespace"
Cohesion: 0.13
Nodes (40): assertNoOutcome(), establishedCRD(), NewArgoCDEngine(), argoApp(), argocdHealthyObjects(), runArgoCD(), TestArgoCD_AbsentClusterFails(), TestArgoCD_ApplicationStateRollup() (+32 more)

### Community 14 - "fakeFactory"
Cohesion: 0.09
Nodes (47): TestDefinitionBindReviewedUIDs(), squash(), TestDescribe_NeverRunAndNotFound(), TestDescribe_PerKind(), TestDescribe_StructuredIsUnmodified(), lsFixtures(), TestLs_AllNamespacesAndNeverRun(), TestLs_EmptyMessages() (+39 more)

### Community 15 - "quorum-ratio-rollups/internal/adapter/certmanager/adapter_test.go"
Cohesion: 0.19
Nodes (40): adapterWithLauncher(), assertNoTarget(), daemonSetWithStatus(), dnsEndpointSlice(), dnsEndpointSliceNamed(), dnsService(), dnsServiceNamed(), healthyDeploymentNamed() (+32 more)

### Community 16 - "HealthReportResult"
Cohesion: 0.03
Nodes (88): TestWorstResult(), WorstResult(), TestHealthReportResultSeverity_EmptyAndUnrecognizedReturnZero(), familyRatioRollup, healthCheckTargetSnapshot, nodeHealthEvaluation, aggregateHealthReportResult(), aggregateWithRatioRollups() (+80 more)

### Community 17 - "quorum-ratio-rollups/internal/adapter/declarative/engine_test.go"
Cohesion: 0.23
Nodes (22): NewCiliumEngine(), assertFamily(), assertHasDetail(), assertHasOutcome(), assertNoKind(), assertNoOutcome(), ciliumCRDNames(), daemonSetInNamespace() (+14 more)

### Community 18 - "assertHasOutcome"
Cohesion: 0.19
Nodes (29): assertHasOutcome(), runManaged(), TestCondition_ClusterScopedListsWithoutNamespace(), TestCondition_ConditionStatus(), TestCondition_InvalidAPIVersionErrors(), TestCondition_InvalidSelectorErrors(), TestCondition_ListErrorDescribesNamespaceScope(), TestCondition_ListNameFallsBackToKind() (+21 more)

### Community 19 - "NewRootCommand"
Cohesion: 0.23
Nodes (11): NewRootCommand(), signalContext(), TestSignalContext_PropagatesParentCancellation(), TestSignalContext_SIGINTCancels(), TestSignalContext_SIGTERMCancels(), TestSignalContext_StopReleasesContext(), TestNewRootCommand_BasicWiring(), TestNewRootCommand_HelpDoesNotErrorWithoutKubeconfig() (+3 more)

### Community 20 - "newFakeClient"
Cohesion: 0.17
Nodes (27): dnsRequest(), newFakeClient(), simulateKubelet(), TestLauncherRun_ConcurrentRunsAreIndependent(), TestLauncherRun_DeletesPodAfterRun(), TestLauncherRun_EmptyTerminationMessageIsError(), TestLauncherRun_FailedPhasePropagatesProbeJSON(), TestLauncherRun_InvalidRequestReturnsError() (+19 more)

### Community 21 - "newLifecycleEnv"
Cohesion: 0.14
Nodes (37): seedRelease(), TestImageRepositoriesMatchTheChart(), TestInstallDevelopmentBuildPinsByTag(), TestInstallFreshCluster(), TestInstallOntoCompatibleLeftoverCRDsKeepsResources(), TestInstallRefusals(), TestInstallRefusalsWriteNothing(), TestInstallRolloutTimeout() (+29 more)

### Community 22 - "quorum-ratio-rollups/internal/probe/pod_test.go"
Cohesion: 0.25
Nodes (4): assertArgs(), TestPodBuildsHardenedDNSProbe(), TestPodBuildsHTTPGetArgs(), TestPodRejectsInvalidRequests()

### Community 23 - "Init"
Cohesion: 0.24
Nodes (10): Init(), restoreGlobalProvider(), TestInit_DisabledInstallsNoopProvider(), TestInit_EnabledInstallsRecordingProvider(), Config, Init(), ShutdownFunc, restoreGlobalProvider() (+2 more)

### Community 24 - "Probe/Node-Agent Version Lockstep Gate"
Cohesion: 0.40
Nodes (6): Kubernetes Test-Version Lockstep (envtest / kind / crd-ref-docs), Fathom Release History (Changelog), Conventional Commits Policy, Why Lockstep Is Automated: Human-Gated Contract Failed for 0.3.0/0.3.1 (SKA-579), Release Please Flow, Probe/Node-Agent Version Lockstep Gate

### Community 25 - "quorum-ratio-rollups/internal/controller/healthreport_idempotency.go"
Cohesion: 0.60
Nodes (4): createOrReuseHealthReport(), deterministicHealthReportName(), useDeterministicHealthReportName(), validateReusableHealthReport()

### Community 26 - "quorum-ratio-rollups/scripts/version_lockstep_gate_test.go"
Cohesion: 0.83
Nodes (3): runLockstep(), TestVersionLockstepDetectsDrift(), TestVersionLockstepInSync()

### Community 51 - "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured.Unstructured"
Cohesion: 0.06
Nodes (59): certificateCheck(), certificateDetails(), certManagerComponents(), check(), conditionDetails(), conditionStatus(), conditionType(), daysRemaining() (+51 more)

### Community 52 - "internal/adapter/certmanager/adapter_test.go"
Cohesion: 0.10
Nodes (50): clientObject, assertFamily(), assertHasDetail(), assertHasOutcome(), assertNoKind(), assertNoOutcome(), certManagerResource(), establishedCRD() (+42 more)

### Community 53 - "cmd/probe/main_test.go"
Cohesion: 0.08
Nodes (61): absoluteDNSName(), result, join(), lookupCNAME(), lookupIPs(), lookupSRV(), main(), missingAnswers() (+53 more)

### Community 54 - "DefaultOptions"
Cohesion: 0.16
Nodes (21): appFakeAdapter, DefaultOptions(), TestValidate_Retention(), BuildManagerOptions(), NewScheme(), TestBuildManagerOptions_CertWatchers(), TestBuildManagerOptions_DefaultsHaveNoCertWatchers(), TestBuildManagerOptions_InsecureMetricsHasNoFilter() (+13 more)

### Community 55 - "AddonCheck"
Cohesion: 0.04
Nodes (63): AddonCheckReconciler, AddonCheckRuntimeRunner, publicationCandidate, publicationRank, RuntimeAttempt, RuntimeDispatchResolver, RuntimeFence, RuntimeRunClients (+55 more)

### Community 56 - "installedEnv"
Cohesion: 0.19
Nodes (19): describeObject(), reportOwnedBy(), TestPurgeExportCoversResourcesWrittenDuringUninstall(), TestPurgeExportFailureDeletesNothing(), TestPurgeExportIsWrittenFirstAndStripped(), TestPurgePromptListsEveryKindAndMentionsExport(), TestPurgeWithoutTerminalOrYesRefuses(), TestPurgeWithYesDeletesResourcesThenCRDs() (+11 more)

### Community 57 - "DNSCheck"
Cohesion: 0.05
Nodes (48): Project Structure & Module Organization, ClusterHealthReconciler, DNSCheckReconciler, dnsPairOutcome, dnsProbeRunner, HealthCheckReconciler, namespaceScope(), TestListSelectedHealthChecks_ErrorNamesScope() (+40 more)

### Community 58 - "assertHasDetail"
Cohesion: 0.15
Nodes (33): assertHasDetail(), NewAzureWorkloadIdentityEngine(), healthyAzureWIObjects(), TestAzureWorkloadIdentity_AbsentWebhookFails(), TestAzureWorkloadIdentity_Capabilities(), TestAzureWorkloadIdentity_HealthyClusterAllPass(), TestAzureWorkloadIdentity_NoOptedInPodsProjectionSkipped(), TestAzureWorkloadIdentity_UnpopulatedCABundleFails() (+25 more)

### Community 59 - "Execute"
Cohesion: 0.15
Nodes (24): FailureSummary(), Budget, SealResult(), checkResult(), resultBudget(), TestCompletedVerdictsAreEvidenceButEmptyRunIsNot(), TestEvidenceStringBudgetRejectsBeforeMarshal(), TestResultBoundaries() (+16 more)

### Community 60 - "api/v1alpha1/deepcopy_test.go"
Cohesion: 0.12
Nodes (29): DefinitionCheck, deepCopyContract(), fullyPopulatedAddonDefinition(), fullyPopulatedAddonDefinitionBinding(), fullyPopulatedAnnotationStaleness(), fullyPopulatedCheck(), fullyPopulatedCondition(), fullyPopulatedConfigMap() (+21 more)

### Community 61 - "newFakeClient"
Cohesion: 0.14
Nodes (27): clientObject, NewCiliumEngine(), TestCondition_ResolveVersion(), assertNoKind(), ciliumCRDNames(), daemonSetInNamespace(), establishedCRD(), healthyObjects() (+19 more)

### Community 62 - "assertHasDetail"
Cohesion: 0.16
Nodes (30): NewAzureWorkloadIdentityEngine(), healthyAzureWIObjects(), TestAzureWorkloadIdentity_AbsentWebhookFails(), TestAzureWorkloadIdentity_Capabilities(), TestAzureWorkloadIdentity_HealthyClusterAllPass(), TestAzureWorkloadIdentity_NoOptedInPodsProjectionSkipped(), TestAzureWorkloadIdentity_UnpopulatedCABundleFails(), assertHasDetail() (+22 more)

### Community 63 - "Tasks: DNSCheck Reconciler"
Cohesion: 0.08
Nodes (26): Analysis remediation, Critical Path, Dependencies & Execution Order, Format: `[ID] [P?] [Story] Description`, Implementation for User Story 1, Implementation for User Story 2, Implementation for User Story 3, Implementation for User Story 4 (+18 more)

### Community 64 - "properties"
Cohesion: 0.05
Nodes (39): type, type, type, type, type, type, type, type (+31 more)

### Community 65 - "Tasks: fathomctl CLI"
Cohesion: 0.08
Nodes (23): CLI: `run` and `--wait` (#263, contracts/cli-commands.md), Dependencies & Execution Order, Engine: generalise the trigger (#264, contracts/run-trigger.md), Format: `[ID] [P?] [Story] Description`, Implementation Strategy, Incremental Delivery (recommended PR sequence), MVP First (US1 only), Notes (+15 more)

### Community 66 - "HealthCheck"
Cohesion: 0.08
Nodes (29): TestDeepCopyIntoExercise(), checkRef, healthCheckTargetIdentity, ADR 0009: The check kinds ship a stable `v1` as their only served version, Alternatives considered, Consequences, Context, Decision (+21 more)

### Community 67 - "deploymentInNamespace"
Cohesion: 0.18
Nodes (30): TestArgoCD_PolicyOverridesWorkloadNames(), TestArgoCD_UnavailableRepoServerFails(), assertNoOutcome(), deploymentInNamespace(), podInNamespace(), absenceEngine(), deployEngine(), failedPod() (+22 more)

### Community 68 - "k8s.io/client-go/rest.Config"
Cohesion: 0.08
Nodes (10): stubClientConfig, RuntimeEvaluatorFactory, SAUsername(), TestClientForSetsImpersonationAndMemoizes(), TestSAUsername(), factory, RuntimeFactory, RuntimeAuthority (+2 more)

### Community 69 - "versions"
Cohesion: 0.05
Nodes (37): jsonPath, name, type, controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations (+29 more)

### Community 70 - "quorum-ratio-rollups/test/utils/utils.go"
Cohesion: 0.12
Nodes (23): TestE2EShardPlannerKnowsEveryOptInAddon(), TestE2E(), AddonSelection, CoreAddons(), GetNonEmptyLines(), GetProjectDir(), InstallPrometheusOperator(), IsPrometheusCRDsInstalled() (+15 more)

### Community 71 - "main"
Cohesion: 0.13
Nodes (21): main(), metricsMux(), parseConfig(), publishGauges(), run(), sanitizeLabelValue(), scanAndPublish(), splitCSV() (+13 more)

### Community 73 - "sigs.k8s.io/controller-runtime.Manager"
Cohesion: 0.16
Nodes (7): runtimeWiring, setupperFunc, RuntimeRunFactory, ClientFactory, New(), newUncachedProbeClient(), setupWithContext()

### Community 74 - "common.sh"
Cohesion: 0.13
Nodes (29): check-prerequisites.sh script, check_dir(), check_file(), find_specify_root(), format_speckit_command(), get_current_branch(), get_feature_paths(), get_invoke_separator() (+21 more)

### Community 75 - "Implementation Plan: Pre-1.0 CRD Validation Hardening"
Cohesion: 0.07
Nodes (27): Content Quality, Feature Readiness, Notes, Requirement Completeness, Specification Quality Checklist: Pre-1.0 CRD Validation Hardening, Complexity Tracking, Constitution Check, Documentation (this feature) (+19 more)

### Community 76 - "Outcome"
Cohesion: 0.07
Nodes (26): AddonDefinition, Evaluator, FamilyDefinition, Posture, runtimeStep, VersionSource, WorkloadKind, adapterOutcome() (+18 more)

### Community 77 - "newScheme"
Cohesion: 0.10
Nodes (22): addonSA(), TestAdapterClient(), TestRunAddonCheckFailsClosedWhenNamespaceEmptyInCluster(), TestRunAddonCheckFailsClosedWithoutScopedClient(), fakeClientFactory, TestAddToScheme(), TestDeepCopyRoundTrip(), TestSchemeBuilderRegisterReturnsSelf() (+14 more)

### Community 78 - "Implementation Plan: Quorum/Ratio Semantics for Managed-Resource Rollups"
Cohesion: 0.07
Nodes (25): Content Quality, Feature Readiness, Notes, Requirement Completeness, Specification Quality Checklist: Quorum/Ratio Semantics for Managed-Resource Rollups, Complexity Tracking, Constitution Check, Documentation (this feature) (+17 more)

### Community 79 - "Adversarial Review Findings — v0.5.0 Release Gate (#217)"
Cohesion: 0.07
Nodes (24): Coverage Statement — v0.5.0 Release Gate (#217), Intentionally excluded, Perspective results (SC-001), Post-anchor deltas, Reviewed, Scope notes, Adversarial Review Findings — v0.5.0 Release Gate (#217), API-1: HealthCheck status.summary MaxLength=1024 wedges mirroring on long condition messages (high) (+16 more)

### Community 80 - "HealthReport"
Cohesion: 0.08
Nodes (27): ADR 0010: HealthReports outlive their check for a bounded window, Alternatives considered, Consequences, Context, Decision, A minimal check, Cadence and freshness, Coverage, freezing, and what the conditions mean (+19 more)

### Community 81 - "Scan"
Cohesion: 0.14
Nodes (25): containerRuntime(), StatfsGuard, headroom(), kubeletHealthz(), NewStatfsGuard(), probeTimedOut(), Scan(), fakeStatfs() (+17 more)

### Community 82 - "Tasks: [FEATURE NAME]"
Cohesion: 0.07
Nodes (26): Dependencies & Execution Order, Format: `[ID] [P?] [Story] Description`, Implementation for User Story 1, Implementation for User Story 2, Implementation for User Story 3, Implementation Strategy, Incremental Delivery, MVP First (User Story 1 Only) (+18 more)

### Community 83 - ".claude/skills/speckit-analyze/SKILL.md"
Cohesion: 0.08
Nodes (25): 1. Initialize Analysis Context, 2. Load Artifacts (Progressive Disclosure), 3. Build Semantic Models, 4. Detection Passes (Token-Efficient Analysis), 5. Severity Assignment, 6. Produce Compact Analysis Report, 7. Provide Next Actions, 8. Offer Remediation (+17 more)

### Community 84 - ".Run"
Cohesion: 0.07
Nodes (88): assertCheck(), findCheck(), healthyDeployment(), ksmService(), passingLauncher(), readyPod(), runRequest(), TestRun_AllFamiliesDisabledEmitsSentinelSkip() (+80 more)

### Community 85 - "github.com/spf13/cobra.Command"
Cohesion: 0.07
Nodes (31): exportOptions, newFactory(), newScheme(), newDefinitionBindCommand(), newDefinitionCollisionsCommand(), newDefinitionDrainCommand(), newDefinitionCommand(), newDefinitionRenderCommand() (+23 more)

### Community 86 - "Quickstart Validation: Quorum/Ratio Rollups"
Cohesion: 0.08
Nodes (22): Configuration surface (AddonCheck), Contract: Ratio Rollup Thresholds and Report Entries, Explicit non-changes, Metrics interplay (informative), Rejection (Accepted condition), Report surface (HealthReport), Verdict semantics, Data Model: Quorum/Ratio Semantics for Managed-Resource Rollups (+14 more)

### Community 87 - "Tasks: DNSCheck Completion"
Cohesion: 0.07
Nodes (27): Dependencies and Execution Order, Documentation for User Story 4, Format: `[ID] [P?] [Story] Description`, Implementation for User Story 1, Implementation for User Story 2, Implementation for User Story 3, Implementation Strategy, Incremental Delivery (+19 more)

### Community 88 - "exportFactory"
Cohesion: 0.30
Nodes (13): alphaServedKinds(), alphaCRD(), alphaObject(), documents(), execExport(), exportFactory(), TestExportGivesASpeclessObjectAnEmptySpec(), TestExportNamespaceFilterKeepsClusterScopedKinds() (+5 more)

### Community 89 - "fakeAdapter"
Cohesion: 0.23
Nodes (10): fakeAdapter, gatedAdapter, newFake(), TestCapabilities(), TestConcurrentAccess(), TestLookup(), TestRegister(), TestRegister_DuplicateAddonType() (+2 more)

### Community 90 - "Guard"
Cohesion: 0.09
Nodes (13): injectedHeaders, runtimeIdentityTransport, helperDScope(), urlQuery(), apiVersionToken(), Guard, NewGuard(), helperCGuard() (+5 more)

### Community 91 - "versions"
Cohesion: 0.05
Nodes (37): jsonPath, name, type, controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations (+29 more)

### Community 92 - ".agents/skills/speckit-analyze/SKILL.md"
Cohesion: 0.08
Nodes (25): 1. Initialize Analysis Context, 2. Load Artifacts (Progressive Disclosure), 3. Build Semantic Models, 4. Detection Passes (Token-Efficient Analysis), 5. Severity Assignment, 6. Produce Compact Analysis Report, 7. Provide Next Actions, 8. Offer Remediation (+17 more)

### Community 93 - "join"
Cohesion: 0.10
Nodes (33): serviceAccountToken(), join(), runMain(), TestMain_BadFlagExitsNonZero(), TestMain_ExitsNonZeroOnWriteError(), TestMain_HelpExitsZero(), TestMain_RunsAsMainOnDemand(), TestMain_WritesArtifacts() (+25 more)

### Community 94 - "runtimeDefinition"
Cohesion: 0.25
Nodes (10): runtimeSchema(), TestDefinitionMaximumCheckAdmissionCost(), TestDefinitionSchemaLimitParity(), TestAddonDefinitionAllPayloadAdmission(), TestPayloadStructuralContractRejection(), firstRuntimeCheck(), runtimeDefinition(), TestAddonDefinitionAdmission() (+2 more)

### Community 95 - "pruneHealthReports"
Cohesion: 0.35
Nodes (13): healthReportForPruneTest(), movePruneTestReport(), TestPruneHealthReportHistoryProtectsCreatedReportAndOrdersTies(), pruneHealthReports(), observedPruneTestReport(), pruneTestClient(), remainingPruneTestReports(), TestPruneHealthReportsHonoursTheLabelSelector() (+5 more)

### Community 96 - "Tasks: Adversarial Codebase Review for the v0.5.0 Release Gate"
Cohesion: 0.09
Nodes (21): Consolidation and refutation, Dependencies & Execution Order, Format: `[ID] [P?] [Story] Description`, Implementation Strategy, Incremental Delivery, MVP First (US1 only), Notes, Parallel Example: User Story 1 (+13 more)

### Community 97 - "Tasks: Cadence-Aware Staleness Semantics for ClusterHealth"
Cohesion: 0.08
Nodes (24): Dependencies & Execution Order, Format: `[ID] [P?] [Story] Description`, Implementation, Implementation for User Story 1, Implementation for User Story 2, Implementation for User Story 3, Notes, Parallel Example: User Story 1 (+16 more)

### Community 99 - "Feature Specification: Cadence-Aware Staleness Semantics for ClusterHealth"
Cohesion: 0.10
Nodes (20): Assumptions, Clarifications, D1 — Staleness is a signal, never a verdict change, D2 — Cadence is published for self-scheduling kinds; the aggregate is fixed at its derivation, D3 — "Staleness" is the canonical term; "freshness" is not used, Dependencies and Constraints, Edge Cases, Feature Specification: Cadence-Aware Staleness Semantics for ClusterHealth (+12 more)

### Community 100 - "RuntimeLeadership"
Cohesion: 0.04
Nodes (17): DrainAcknowledgement, drainSession, recordingClient, runtimeDispatchGate, runtimeGateFixture, RuntimeLeadership, DrainEvidence, fakeLeadershipSession (+9 more)

### Community 101 - "Execution Steps"
Cohesion: 0.12
Nodes (15): 1. Initialize Convergence Context, 2. Load Artifacts (Progressive Disclosure), 3. Build the Intent Inventory, 4. Assess the Codebase and Classify Findings, 5. Assign Severity, 6. Present the In-Session Findings Summary, 7. Append Convergence Tasks (or report converged), 8. Provide Next Actions (Handoff) (+7 more)

### Community 102 - "ObserveCheck"
Cohesion: 0.14
Nodes (27): ctrlRegistryGather(), gatherCheckSeries(), gatherDNSTargetSeries(), gatherOneHot(), TestCheckIntervalSeries(), TestCheckIntervalWithdrawnWhenUnresolvable(), TestDeleteCheckSeries(), TestDeleteDNSCheckTargetSeries() (+19 more)

### Community 103 - "dnscheck_validation_test.go"
Cohesion: 0.26
Nodes (6): createDNSCheck(), newDNSNamespace(), reloadDNSCheck(), dnsNameserverAddress(), TestDNSNameserverAddress(), validateReusableHealthReport()

### Community 104 - "execVerb"
Cohesion: 0.10
Nodes (50): alphaAddonCheck(), replaceEnv(), TestPlanDetectsAStoredVersionReplacement(), TestStatusDoesNotListTheReplaceInventory(), TestStatusNamesTheUpgradeRequiredForAlphaCRDs(), TestUpgradeAtTheSameVersionDoesNotSanctionAPropertyWithTheSwapEntry(), TestUpgradeAtTheSameVersionStillSanctionsTheReplace(), TestUpgradeRefusesCRDsRecordedByANewerRelease() (+42 more)

### Community 105 - "properties"
Cohesion: 0.14
Nodes (16): pattern, type, properties, properties, required, type, digest, probeImage (+8 more)

### Community 106 - "options.go"
Cohesion: 0.14
Nodes (27): TestDurationBindingPrecedenceAndParsing(), TestDurationBindingRegistersADurationFlag(), Load(), registerFlag(), RegisterFlags(), TestLoad_RetentionPrecedence(), newTestFlags(), TestDefaultOptions_MatchFlagDefaults() (+19 more)

### Community 107 - "drainFixtures"
Cohesion: 0.09
Nodes (29): writeRecorder, main(), runMain(), TestMain_BadFlagExitsNonZero(), TestMain_HelpExitsZero(), TestMain_RunsAsMainOnDemand(), ExitCode(), TestDefinitionCollisions() (+21 more)

### Community 108 - "k8s.io/api/core/v1.Pod"
Cohesion: 0.06
Nodes (60): adapterOutcome(), csvThreshold(), dnsProbePodName(), dnsTargets(), endAdapterRunSpan(), endpointTarget(), familyForTarget(), int32Threshold() (+52 more)

### Community 109 - "assertFamily"
Cohesion: 0.19
Nodes (17): fakeAdvertisingAdapter, legacyAdvertisingAdapter, assertFamily(), NewIstioEngine(), istioAmbientObjects(), istioCRDObjects(), istiodControlPlane(), istioHealthyObjects() (+9 more)

### Community 111 - "PolicyRule"
Cohesion: 0.18
Nodes (14): RBACDeclarer, hasResource(), hasVerb(), TestRBACRulesDeclaresDryRunException(), hasResource(), hasVerb(), TestRBACRulesDeclaresProbeException(), hasResource() (+6 more)

### Community 112 - "context.Context"
Cohesion: 0.03
Nodes (60): recordingIndexer, selectiveStartupReader, fakeReleaseClient, helmRelease, helmReleaseClient, recordingLister, releaseClient, releaseRequest (+52 more)

### Community 113 - "CompileRuntime"
Cohesion: 0.14
Nodes (20): collectionPageClient, TestRuntimeCollectionPayloadsFollowContinuation(), CompileRuntime(), runtimeTestContext(), runtimeVersionDefinition(), TestRuntimeCompilationPreservesOrderAndSnapshot(), TestRuntimeCompilerRejectsUnsupportedAndCancelledInput(), TestRuntimeExecutionRequiresSharedBudget() (+12 more)

### Community 114 - "Feature Specification: DNSCheck Resource Contract"
Cohesion: 0.11
Nodes (18): Assumptions, Clarifications, Dependencies, Edge Cases, Feature Specification: DNSCheck Resource Contract, Functional Requirements, Key Entities, Measurable Outcomes (+10 more)

### Community 115 - "Implementation Plan: Cadence-Aware Staleness Semantics for ClusterHealth"
Cohesion: 0.13
Nodes (15): Complexity Tracking, Constitution Check, Documentation (this feature), Implementation Phases, Implementation Plan: Cadence-Aware Staleness Semantics for ClusterHealth, Phase A — Staleness derivation (the reported defect), Phase B — Cadence publication, Phase C — Shipped alerting rules (+7 more)

### Community 116 - "printInstalled"
Cohesion: 0.11
Nodes (24): imagePinning, installResult, lifecycleClients, lifecycleOptions, refusalList, usageError, imageReferences(), imageValues() (+16 more)

### Community 117 - "NewEngine"
Cohesion: 0.20
Nodes (9): Engine, Engine, NewEngine(), TestNewEngine_Validation(), validVersionSource(), validWorkloadKind(), TestNewEngine_PodProjectionValidation(), TestNewEngine_VersionValidation() (+1 more)

### Community 118 - "properties"
Cohesion: 0.12
Nodes (17): type, type, type, type, type, allOf, $comment, properties (+9 more)

### Community 119 - "spec"
Cohesion: 0.05
Nodes (41): alm-examples, capabilities, apiVersion, owned, base64data, mediatype, spec, strategy (+33 more)

### Community 120 - "runProjection"
Cohesion: 0.38
Nodes (11): capNames(), optedInPod(), runProjection(), TestPodProjection_AllInjectedPasses(), TestPodProjection_CapNames(), TestPodProjection_InactivePodsSkipped(), TestPodProjection_MissingEnvOnlyFails(), TestPodProjection_MissingVolumeFails() (+3 more)

### Community 121 - "quorum-ratio-rollups/internal/adapter/declarative/evaluator.go"
Cohesion: 0.12
Nodes (7): AnnotationStalenessCheck, durationThreshold(), isFutureTimestamp(), namespaceScope(), AnnotationStalenessCheck, builder, builder

### Community 122 - "Core Principles"
Cohesion: 0.12
Nodes (16): Core Principles, Development Workflow & Quality Gates, Engineering Constraints, Fathom Constitution, Fathom-Specific Constraints, Governance, I. Explicit State Over Implicit Behavior, II. Git Is the Durable Desired-State Boundary (+8 more)

### Community 123 - ".Evaluate"
Cohesion: 0.13
Nodes (16): PodProjectionCheck, versionAddress, containerHasEnv(), formatSelector(), PodProjectionCheck, hasProjectedTokenVolume(), detectAddonVersion(), imageTag() (+8 more)

### Community 124 - "5. ClusterHealth staleness is the stalest child, and is a signal not a verdict"
Cohesion: 0.15
Nodes (13): 5. ClusterHealth staleness is the stalest child, and is a signal not a verdict, Accepted tradeoff: detection latency in mixed aggregates, Alternative rejected: add a parallel field, Consequences, Context and Problem Statement, Decision, Rationale, References (+5 more)

### Community 125 - "NewRootCommand"
Cohesion: 0.14
Nodes (16): main(), runMain(), TestMain_BadFlagExitsNonZero(), TestMain_HelpExitsZero(), TestMain_RunsAsMainOnDemand(), NewRootCommand(), signalContext(), TestSignalContext_PropagatesParentCancellation() (+8 more)

### Community 126 - "Execution Steps"
Cohesion: 0.12
Nodes (15): 1. Initialize Convergence Context, 2. Load Artifacts (Progressive Disclosure), 3. Build the Intent Inventory, 4. Assess the Codebase and Classify Findings, 5. Assign Severity, 6. Present the In-Session Findings Summary, 7. Append Convergence Tasks (or report converged), 8. Provide Next Actions (Handoff) (+7 more)

### Community 127 - "ClusterHealth"
Cohesion: 0.05
Nodes (38): Build, Test, and Development Commands, Coding Style & Naming Conventions, Commit & Pull Request Guidelines, Documentation Expectations, Engineering Guardrails, Graphify, Repository Guidelines, Run e2e after major changes (+30 more)

### Community 128 - "Contract: `ClusterHealth.Status`"
Cohesion: 0.14
Nodes (12): Contract: `ClusterHealth.Status`, New guarantees, `status.children[]` — bounded and ordered, `status.matchedCount` — contract strengthened, `status.observedAt` — meaning inverted, `status.result` — explicitly unchanged, Unchanged, Alerting contract (+4 more)

### Community 129 - "Registry"
Cohesion: 0.11
Nodes (16): addonAdapterLookup, buildRuntimeSnapshot(), Registry, Resolution, RuntimeEntry, RuntimeProvenance, publishGateSnapshot(), builtinAdapterFor() (+8 more)

### Community 130 - "observeCheck"
Cohesion: 0.17
Nodes (19): blockedBy(), acceptedCondition(), findCondition(), TestObserveCheckEmitsCadenceClampedOncePerEpisode(), TestSetAddonCheckAcceptedClamped(), checkGaugeValue(), drainEvents(), gatherGaugeValue() (+11 more)

### Community 131 - "quorum-ratio-rollups/internal/controller/nodecertificatecheck_helpers.go"
Cohesion: 0.14
Nodes (10): TestWorstResult(), WorstResult(), aggregateNodeReports(), controlPlaneTolerations(), healthReportForNodeCert(), joinPaths(), nodeOutcomeToResult(), pruneNodeCertHealthReports() (+2 more)

### Community 132 - "Tasks: Pre-1.0 CRD Validation Hardening"
Cohesion: 0.12
Nodes (16): Dependencies & Execution Order, Format: `[ID] [P?] [Story] Description`, Implementation for User Story 1, Implementation for User Story 2, Implementation for User Story 3, Parallel Example: User Story 1, Parallel Opportunities, Phase 1: Setup (+8 more)

### Community 133 - "lifecycle.go"
Cohesion: 0.11
Nodes (34): permission, permissionScope, deploymentAvailable(), deploymentAvailable(), deploymentAvailable(), cliChartVersion(), deploymentAvailable(), describeManager() (+26 more)

### Community 134 - "renderRuntimeChart"
Cohesion: 0.12
Nodes (36): chartAppVersion(), managerImages(), TestHelmDigestsReplaceTags(), TestHelmImagesDefaultToTheAppVersionTag(), TestHelmRejectsMalformedDigests(), helmAnnotations(), helmObjectNamed(), TestHelmDynatracePresetExplicitInsecureSkipVerify() (+28 more)

### Community 135 - "install"
Cohesion: 0.06
Nodes (45): install, managedBy, Air-gapped clusters, Check again, right now, fathomctl, Install, Install, upgrade and remove Fathom, Mixing fathomctl and Helm (+37 more)

### Community 136 - "versions"
Cohesion: 0.05
Nodes (36): jsonPath, name, type, controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations (+28 more)

### Community 137 - "deepCopyContract"
Cohesion: 0.15
Nodes (25): deepCopyContract(), fullyPopulatedAddonCheck(), fullyPopulatedClusterHealth(), fullyPopulatedDNSCheck(), fullyPopulatedHealthCheck(), fullyPopulatedHealthReport(), fullyPopulatedNodeCertificateCheck(), fullyPopulatedNodeHealthCheck() (+17 more)

### Community 138 - "runReports"
Cohesion: 0.08
Nodes (29): describer, outputFormat, reportsOptions, table, formatMap(), int32PtrString(), runDescribe(), timestamp() (+21 more)

### Community 139 - "quorum-ratio-rollups/internal/nodecert/paths.go"
Cohesion: 0.19
Nodes (14): resolveCertPaths(), TestResolveCertPathsFiltersDisallowed(), AllowedPathPrefixes(), DefaultCertPaths(), FilterAllowedPaths(), isCertFile(), isKubeconfigFile(), MinimalMountDirs() (+6 more)

### Community 140 - "Tasks: DNSCheck Resource Contract"
Cohesion: 0.13
Nodes (15): Dependencies, Format: `[ID] [P?] [Story] Description`, Implementation strategy, Parallel opportunities, Path Conventions, Phase 1: Setup, Phase 2: Foundational (Blocking Prerequisites), Phase 4: User Story 2 — Every declared expectation is evaluated (P1) (+7 more)

### Community 141 - "Implementation Plan: DNSCheck Completion"
Cohesion: 0.17
Nodes (12): Complexity Tracking, Constitution Check, Documentation (this feature), Implementation Plan: DNSCheck Completion, Implementation Strategy, Phase 0: Research Outcome, Phase 1: Design Outcome, Project Structure (+4 more)

### Community 142 - "Research: fathomctl CLI"
Cohesion: 0.14
Nodes (14): R10: Operator version discovery, R11: Distribution, R12: RBAC for CLI users, R13: End-to-end coverage, R1: Binary and package layout, R2: Cluster client, R3: Kind addressing and aliases, R4: Verdict normalisation per kind (+6 more)

### Community 143 - "annotations"
Cohesion: 0.14
Nodes (14): additionalProperties, type, type, type, annotations, create, name, rbac (+6 more)

### Community 144 - "enabled"
Cohesion: 0.18
Nodes (11): properties, type, type, type, config, data, enabled, runtimeLoading (+3 more)

### Community 145 - "NewBudget"
Cohesion: 0.16
Nodes (46): NewBudget(), NewControlGuard(), serviceAccountControlTargets(), TestControlAndDelegatedRequestsShareBudget(), TestControlAndDelegatedRequestsShareResponseBytes(), TestControlGuardAllowsOnlyTheResolvedServiceAccount(), TestControlGuardClampsRequestToMaxRequestDuration(), TestControlGuardRestrictsManagerReads() (+38 more)

### Community 146 - "EnsureCompatible"
Cohesion: 0.22
Nodes (12): version, CRD Maturity Ladder (alpha/beta/GA), SupportsRatioThresholds(), TestSupportsRatioThresholds(), contractVersionAtLeast(), EnsureCompatible(), ensureCompatible(), parseVersion() (+4 more)

### Community 147 - "MustEngine"
Cohesion: 0.15
Nodes (20): TestMustEngine_PanicsOnInvalid(), configMap(), runConfigMap(), TestConfigMapCheck(), TestConfigMapCheck_AbsentInheritsOptional(), TestConfigMapCheck_NoAPIVersionAssertionPassesAnyYAML(), crdAbsenceEngine(), TestCRD_AbsenceResolution() (+12 more)

### Community 148 - "NewMetricsServerEngine"
Cohesion: 0.32
Nodes (8): NewMetricsServerEngine(), apiService(), msHealthyObjects(), TestMetricsServer_AdapterMetadata(), TestMetricsServer_HealthyPassesAllFamilies(), TestMetricsServer_MissingAPIServiceFails(), TestMetricsServer_MissingDeploymentFails(), TestMetricsServer_UnavailableAPIServiceFails()

### Community 149 - "newTestLeadership"
Cohesion: 0.15
Nodes (26): beginSyncedSession(), epochOf(), heldLease(), newFakeClock(), newTestLeadership(), TestAdmissionClosesAsSoonAsTheSessionContextIsCancelled(), TestAdoptLeaseRefusesOutsideALiveSession(), TestDrainAcknowledgementRequiresRevokedAdmissionAndZeroActiveRuns() (+18 more)

### Community 150 - ".agents/skills/speckit-plan/SKILL.md"
Cohesion: 0.18
Nodes (10): Completion Report, Done When, Key rules, Mandatory Post-Execution Hooks, Outline, Phase 0: Outline & Research, Phase 1: Design & Contracts, Phases (+2 more)

### Community 151 - "app/run.go"
Cohesion: 0.08
Nodes (10): conventionalAgentNodes(), newNodeCertReconciler(), scheduleAgentPods(), setNodeAgentDaemonSetStatus(), setNodeAgentDaemonSetStatusFull(), ensureNode(), healthyNodeConditions(), init() (+2 more)

### Community 152 - "Entity: `DNSCheck`"
Cohesion: 0.14
Nodes (14): Changes to existing types, `cmd/probe` — dns mode flags, `DNSCheckSpec`, `DNSCheckStatus`, `DNSResolver`, `DNSTarget`, `DNSTargetResult`, Entity: `DNSCheck` (+6 more)

### Community 153 - "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1.CustomResourceDefinition"
Cohesion: 0.06
Nodes (48): crdFinding, inventoryMode, objectRef, Established(), PreferredServedVersion(), crd(), crdWithServed(), TestEstablished() (+40 more)

### Community 154 - ".agents/skills/speckit-specify/SKILL.md"
Cohesion: 0.18
Nodes (10): Completion Report, Done When, For AI Generation, Mandatory Post-Execution Hooks, Outline, Pre-Execution Checks, Quick Guidelines, Section Requirements (+2 more)

### Community 155 - "NodeReportConfigMapName"
Cohesion: 0.15
Nodes (20): TestParseConfigHealthMode(), parseConfig(), splitCSV(), TestCertificatePassRescansWhenPendingReportExpires(), TestCertificatePassRetriesPublishWithoutRescanning(), TestParseConfig(), TestSanitizeLabelValue(), TestScanAndPublishCreatesAndUpdatesConfigMap() (+12 more)

### Community 156 - "values.schema.json"
Cohesion: 0.40
Nodes (4): required, $schema, title, type

### Community 157 - "properties"
Cohesion: 0.10
Nodes (21): $comment, items, type, type, additionalProperties, type, type, properties (+13 more)

### Community 158 - ".agents/skills/speckit-tasks/SKILL.md"
Cohesion: 0.18
Nodes (10): Checklist Format (REQUIRED), Completion Report, Done When, Mandatory Post-Execution Hooks, Outline, Phase Structure, Pre-Execution Checks, Task Generation Rules (+2 more)

### Community 159 - "Feature Specification: [FEATURE NAME]"
Cohesion: 0.15
Nodes (12): Assumptions, Edge Cases, Feature Specification: [FEATURE NAME], Functional Requirements, Key Entities *(include if feature involves data)*, Measurable Outcomes, Requirements *(mandatory)*, Success Criteria *(mandatory)* (+4 more)

### Community 160 - "runtimeCheckFixture"
Cohesion: 0.15
Nodes (11): fakeEvaluatorFactory, runtimeCheckFixture, TestRunGeneratesInventoryAndSamples(), TestRunReportsInventoryWriteFailure(), TestRunReportsSampleWriteFailure(), RuntimeRevision, builtinReconciler(), TestRuntimeBackedRouting() (+3 more)

### Community 161 - "Tasks: fathomctl Lifecycle Verbs"
Cohesion: 0.06
Nodes (32): Chart digests and embedding, CRD comparison and application, Dependencies & Execution Order, Format: `[ID] [P?] [Story] Description`, Implementation for User Story 1, Implementation for User Story 2, Implementation for User Story 3, Implementation for User Story 4 (+24 more)

### Community 162 - ".IsReadOnly"
Cohesion: 0.15
Nodes (15): allowedWrites(), repoRoot(), TestCommittedAddonRolesAreReadOnly(), TestModelGrantsAreJustified(), TestUnjustifiedGrantsCatchesViolations(), AddonServiceAccountName(), IsReadVerb(), hasResource() (+7 more)

### Community 163 - ".Run"
Cohesion: 0.05
Nodes (55): TestCountAbsent(), assertNoKind(), certManagerResource(), establishedCRDServing(), evictedPodNamed(), mutatingWebhookConfiguration(), mutatingWebhookConfigurationNamed(), notReadyCertificate() (+47 more)

### Community 164 - "options.go"
Cohesion: 0.13
Nodes (17): DNSCheckOptions, flagBinding, MetricsOptions, Options, RetentionOptions, RuntimeLoadingOptions, TracingOptions, WebhookOptions (+9 more)

### Community 165 - "Feature Specification: Node-agent metrics security"
Cohesion: 0.18
Nodes (11): Assumptions, Edge Cases, Feature Specification: Node-agent metrics security, Functional Requirements, Key Entities, Measurable Outcomes, Requirements, Success Criteria (+3 more)

### Community 166 - "Tasks: Quorum/Ratio Semantics for Managed-Resource Rollups"
Cohesion: 0.17
Nodes (11): Dependencies, Format: `[ID] [P?] [Story] Description`, Implementation strategy, Parallel execution examples, Phase 1: Setup, Phase 2: Foundational (blocking prerequisites), Phase 3: User Story 1 — Isolated failures stop redding the fleet verdict (P1) 🎯 MVP, Phase 4: User Story 2 — Graduated escalation between Warn and Fail (P2) (+3 more)

### Community 167 - "Feature Specification: Adversarial Codebase Review for the v0.5.0 Release Gate"
Cohesion: 0.17
Nodes (12): Assumptions, Edge Cases, Feature Specification: Adversarial Codebase Review for the v0.5.0 Release Gate, Functional Requirements, Key Entities, Measurable Outcomes, Requirements *(mandatory)*, Success Criteria *(mandatory)* (+4 more)

### Community 168 - ".claude/skills/speckit-plan/SKILL.md"
Cohesion: 0.18
Nodes (10): Completion Report, Done When, Key rules, Mandatory Post-Execution Hooks, Outline, Phase 0: Outline & Research, Phase 1: Design & Contracts, Phases (+2 more)

### Community 169 - ".claude/skills/speckit-specify/SKILL.md"
Cohesion: 0.18
Nodes (10): Completion Report, Done When, For AI Generation, Mandatory Post-Execution Hooks, Outline, Pre-Execution Checks, Quick Guidelines, Section Requirements (+2 more)

### Community 170 - ".claude/skills/speckit-tasks/SKILL.md"
Cohesion: 0.18
Nodes (10): Checklist Format (REQUIRED), Completion Report, Done When, Mandatory Post-Execution Hooks, Outline, Phase Structure, Pre-Execution Checks, Task Generation Rules (+2 more)

### Community 171 - "registry/runtime_test.go"
Cohesion: 0.26
Nodes (24): admittedRegistry(), generationVersion(), mustBarred(), mustSetRuntime(), runtimeEntry(), TestAdmittedDispatchIsAttributableToItsDriver(), TestBuiltinSemanticsUnchangedByRuntimeEntries(), TestCollisionClaimantsAreOrderedAndNameTheBuiltin() (+16 more)

### Community 172 - "SetRunningInClusterForTest"
Cohesion: 0.20
Nodes (8): defaultRunningInCluster(), inClusterFromConfigErr(), TestInClusterFromConfigErr(), RunningInCluster(), SetRunningInClusterForTest(), TestRunningInCluster_TestOverride(), TestDefaultControllers_InClusterRequiresNamespace(), TestRunAddonCheckFailsClosedWhenNamespaceEmptyInCluster()

### Community 173 - "Tasks: Node-agent metrics security"
Cohesion: 0.06
Nodes (26): 6. Serve node metrics through the authenticated operator endpoint, Consequences, Considered Options, Context and Problem Statement, Decision Outcome, Links, Specification Quality Checklist: Node-agent metrics security, Access (+18 more)

### Community 174 - "Core Principles"
Cohesion: 0.18
Nodes (10): Core Principles, Governance, [PRINCIPLE_1_NAME], [PRINCIPLE_2_NAME], [PRINCIPLE_3_NAME], [PRINCIPLE_4_NAME], [PRINCIPLE_5_NAME], [PROJECT_NAME] Constitution (+2 more)

### Community 175 - "Changed: AddonCheck (`fathom.skaphos.io/v1alpha1`, namespaced)"
Cohesion: 0.18
Nodes (11): Changed: AddonCheck (`fathom.skaphos.io/v1alpha1`, namespaced), Changed: NodeCertificateCheck (`fathom.skaphos.io/v1alpha1`, cluster-scoped), Changed: status semantics (no schema change), Data Model: Pre-1.0 CRD Validation Hardening, New: API constants (`api/v1alpha1`), New: `.crd-compat-allowlist.yaml` (repo root, committed), `spec.policy[*].labelSelector` (`*metav1.LabelSelector`), `spec.policy` (`map[string]AddonCheckFamilyPolicy`) (+3 more)

### Community 176 - "Research: Pre-1.0 CRD Validation Hardening"
Cohesion: 0.18
Nodes (11): R10. Documentation deltas, R1. Admission mechanism: CRD-embedded CEL, no VAP, no webhook, R2. Floor rules and where the constants live, R3. Runtime clamp and its observability, R4. Policy map bounds and family-key format, R5. Numeric threshold validation in CEL, R6. Label-selector structural CEL, with controller backstop, R7. Schema-compat gate: crdify, pinned, against the latest release tag (+3 more)

### Community 177 - "API / CRD Contract-Stability Candidates — commit cb845dd"
Cohesion: 0.18
Nodes (10): API-1: HealthCheck.status.summary MaxLength=1024 can wedge mirroring on long condition messages (high), API-2: #241 retroactively reserves `warnRatio`/`failRatio` from the adapter-owned thresholds namespace without a ContractVersion bump (high), API-3: Top-level `spec` is optional on every CRD, so the CEL immutability contracts are bypassable via remove-then-re-add (medium), API-4: AddonCheck `status.conditions` is an atomic list — missing `listType=map` / patch-merge markers, inconsistent with every sibling kind (medium), API-5: CheckTargetRef schema docs advertise target kinds the controller rejects — including NodeCertificateCheck, which therefore cannot reach ClusterHealth (medium), API-6: `checkRef.apiVersion` is unbounded and silently ignored by the controller (medium), API-7: `timeout <= interval` CEL invariant silently unenforced when interval is unset (low), API-8: Ratio-threshold field doc misattributes range validation to the adapter; out-of-range value disables the entire check (low) (+2 more)

### Community 178 - "Correctness / Reconcile-Time Review — Candidates"
Cohesion: 0.18
Nodes (10): COR-1: Declarative engine silently truncates a Run on ctx expiry between families, persisting a wrong verdict from partial data (high), COR-2: NodeCertificateCheck ensure-failure paths set Ready=False in memory but never persist it — persistent provisioning failure leaves stale Ready=True in status forever (medium), COR-3: Any incomplete report window (DaemonSet rollout, node join, agent restart) wipes the NodeCertificateCheck's last-known verdict instead of preserving it (medium), COR-4: nodeCertReportsComplete lets a departed node's leftover report stand in for a new node's missing one — rollup claims complete coverage while a live node was never scanned (medium), COR-5: Status-update conflict after an adapter run causes a full re-run (including probe pods) on the immediate retry (low), COR-6: History pruning can delete the just-created report on same-second CreationTimestamp ties, dangling Status.LastReportName (low), COR-7: nodeCertReportFresh accepts reports timestamped up to maxAge in the future — a clock-skewed node's report stays "fresh" for 2×maxAge (low), COR-8: HealthCheck watch mapping swallows List errors silently — a mirrored status can go stale with zero trace (low) (+2 more)

### Community 179 - "Implementation Plan: DNSCheck Resource Contract"
Cohesion: 0.18
Nodes (11): Complexity Tracking, Constitution Check, Decisions resolved during planning, Documentation (this feature), Implementation Plan: DNSCheck Resource Contract, Implementation sequence, Project Structure, Risks (+3 more)

### Community 180 - "Phase 0 Research: DNSCheck Resource Contract"
Cohesion: 0.18
Nodes (10): Phase 0 Research: DNSCheck Resource Contract, R1 — How to evaluate the record kinds, R2 — How the three resolver vantage points are realized, R3 — Outcome mapping, including negative assertions, R4 — Keeping CEL inside the cost budget, R5 — Subject syntax validation, R6 — How many probe pods a run costs, and the bounds that follow, R7 — Where answer-matching and polarity are evaluated (+2 more)

### Community 181 - "Feature Specification: DNSCheck Completion"
Cohesion: 0.18
Nodes (11): Assumptions and Dependencies, Decisions and Tradeoffs, Feature Specification: DNSCheck Completion, Functional Requirements, Key Entities, Measurable Outcomes, Out of Scope, Overview (+3 more)

### Community 182 - "RBAC / Least-Privilege Review — Fathom operator (commit cb845dd)"
Cohesion: 0.20
Nodes (9): Positive observations (examined, no defect), RBAC-1: Operator ClusterRole grants create/update/patch/delete on the three primary CRDs the reconcilers never write (medium), RBAC-2: Runtime node-agent ClusterRole allows get/update of ANY ConfigMap in the operator namespace, though the agent writes exactly one (medium), RBAC-3: Node-agent NetworkPolicy egress permits TCP/443 + TCP/6443 to ANY destination, not just the API server (medium), RBAC-4: Operator holds cluster-wide create/get/list/update/watch on ClusterRoles and RoleBindings with no resourceNames (high), RBAC-5: Operator holds cluster-wide apps/daemonsets create/update/delete — a DaemonSet-on-every-node takeover primitive (high), RBAC-6: Impersonated addon ServiceAccounts hold cluster-wide pods create/delete, granting the operator (via impersonation) a pod-create capability its own role lacks (medium), RBAC-7: Unused finalizer subresource grants across all four reconcilers (low) (+1 more)

### Community 183 - "Quickstart: Validating Cadence-Aware Staleness"
Cohesion: 0.20
Nodes (9): Documentation checks, Full gate, Prerequisites, Quickstart: Validating Cadence-Aware Staleness, Scenario 1 — A frozen child cannot hide behind a healthy sibling (US1), Scenario 2 — A healthy slow child does not poison its aggregate (US2), Scenario 3 — One rule is correct at every cadence (US3), Scenario 4 — Never-observed and clock skew (+1 more)

### Community 184 - "newFakeClient"
Cohesion: 0.09
Nodes (48): TestNewScheme(), TestEncode_ListEnvelopeRoundTrips(), TestWaitForRun_ExplicitDeadlineDoesNotGrow(), TestWaitForRun_UnchangedFleetDoesNotResetDeadline(), dnsRequest(), newFakeClient(), simulateKubelet(), TestLauncherRun_ConcurrentRunsAreIndependent() (+40 more)

### Community 185 - "Validate"
Cohesion: 0.10
Nodes (34): GrantPlan, RenderOptions, ScopedGrant, TestDefinitionCanonicalByteCapAfterAdmissionDefaults(), TestRuntimePayloadWireMappings(), TestRuntimeResolvedPolicyIsRevalidated(), TestCanonicalDefinitionByteBoundary(), TestDefinitionResourceSegmentAndIdentifierBoundaries() (+26 more)

### Community 186 - "nodehealth/paths.go"
Cohesion: 0.18
Nodes (13): AllowedPathPrefixes(), AllowedSocketDirs(), AllowedSocketFiles(), Canonical(), MountDirs(), PathAllowed(), SocketPathAllowed(), TestAllowlistsMirrorCRDRules() (+5 more)

### Community 187 - ".Reconcile"
Cohesion: 0.09
Nodes (20): budget, HealthReportRetentionReconciler, reportSource, retentionMemory, retentionPass, sourceInfo, sourceState, olderHealthReport() (+12 more)

### Community 188 - "internal/adapter/coredns/adapter_test.go"
Cohesion: 0.13
Nodes (43): clientObject, fakeLauncher, dnsProbePodName(), New(), adapterWithLauncher(), assertHasDetail(), assertHasOutcome(), assertNoOutcome() (+35 more)

### Community 189 - "Implementation Plan: [FEATURE]"
Cohesion: 0.22
Nodes (8): Complexity Tracking, Constitution Check, Documentation (this feature), Implementation Plan: [FEATURE], Project Structure, Source Code (repository root), Summary, Technical Context

### Community 190 - "Entities"
Cohesion: 0.22
Nodes (9): CandidateFinding, ConfirmedFinding, CoverageStatement, Data Model: Adversarial Codebase Review for the v0.5.0 Release Gate, Disposition, Entities, Perspective, Relationships (+1 more)

### Community 191 - "Phase 0 Research: Adversarial Codebase Review for the v0.5.0 Release Gate"
Cohesion: 0.22
Nodes (9): Phase 0 Research: Adversarial Codebase Review for the v0.5.0 Release Gate, R1. Review perspective set and surface assignment, R2. Independence and refutation protocol, R3. Severity rubric, R4. Anchoring and drift handling, R5. Tool-assisted evidence, R6. Disposition workflow for confirmed findings, R7. e2e evidence for runtime-behavior fixes (+1 more)

### Community 192 - "Quickstart: Validating the DNSCheck Resource Contract"
Cohesion: 0.22
Nodes (9): 1. Regenerate and verify the generated surface, 2. Prove the CEL rules fit the cost budget — do this early, 3. Validate the admission contract (User Story 1), 4. Validate the resolution capability (User Story 2), 5. Prove the shared path did not move (FR-030), 6. Full local CI, Prerequisites, Quickstart: Validating the DNSCheck Resource Contract (+1 more)

### Community 193 - ".claude/skills/speckit-checklist/SKILL.md"
Cohesion: 0.25
Nodes (7): Anti-Examples: What NOT To Do, Checklist Purpose: "Unit Tests for English", Example Checklist Types & Sample Items, Execution Steps, Post-Execution Checks, Pre-Execution Checks, User Input

### Community 194 - "Phase 0 Research: Cadence-Aware Staleness Semantics for ClusterHealth"
Cohesion: 0.20
Nodes (10): Phase 0 Research: Cadence-Aware Staleness Semantics for ClusterHealth, R1 — Effective cadence already exists as three parallel resolvers, R2 — `observeCheck` is a single seam; series deletion is a matching obligation, R3 — The stalest timestamp needs no timer, which is what makes D1 implementable, R4 — C1: the aggregate cannot be cadence-aware without `HealthCheck`, R5 — C2: the overdue multiplier does not belong in operator config, R6 — Staleness derivation and the never-observed case, R7 — Bounding `Children[]` is an incompatible narrowing (+2 more)

### Community 195 - "upgrade_path_gate_test.go"
Cohesion: 0.29
Nodes (15): latestReleaseTag(), parseSanctioned(), parseUpgradePathDoc(), readUpgradePath(), releasedHistoryViolations(), sanctionedFindings(), TestParseSanctionedReadsTheGateReport(), TestReleasedHistoryViolations() (+7 more)

### Community 196 - "Quickstart Validation: fathomctl CLI"
Cohesion: 0.17
Nodes (8): 1. Build and generated artifacts, 2. Unit coverage without a cluster, 3. Distribution script, 4. Real cluster (required: controllers and CRD types change), 5. Release verification (after the first tagged release), 6. Documentation gates, Prerequisites, Quickstart Validation: fathomctl CLI

### Community 197 - "assertHasOutcome"
Cohesion: 0.30
Nodes (19): runManaged(), TestCondition_ClusterScopedListsWithoutNamespace(), TestCondition_ConditionStatus(), TestCondition_InvalidAPIVersionErrors(), TestCondition_InvalidSelectorErrors(), TestCondition_ListErrorDescribesNamespaceScope(), TestCondition_ListNameFallsBackToKind(), TestCondition_NamedClusterScopedGet() (+11 more)

### Community 198 - ".agents/skills/speckit-checklist/SKILL.md"
Cohesion: 0.25
Nodes (7): Anti-Examples: What NOT To Do, Checklist Purpose: "Unit Tests for English", Example Checklist Types & Sample Items, Execution Steps, Post-Execution Checks, Pre-Execution Checks, User Input

### Community 199 - "quorum-ratio-rollups/internal/adapter/rbacgen/rbacgen.go"
Cohesion: 0.29
Nodes (11): TestFilesRejectsIncompleteRule(), clusterRules(), Files(), groupsCell(), marshalDocs(), renderAddon(), renderDocs(), renderHelmData() (+3 more)

### Community 200 - "versions"
Cohesion: 0.05
Nodes (36): jsonPath, name, type, controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations (+28 more)

### Community 201 - "Research: Quorum/Ratio Semantics for Managed-Resource Rollups"
Cohesion: 0.25
Nodes (7): R1: Evaluation locus — controller aggregation, helpers in `pkg/adapter`, R2: Threshold surface — reserved keys `warnRatio` / `failRatio`, R3: Verdict semantics, R4: Explainability — synthetic rollup entry in HealthReport, R5: Metrics interplay, R6: Test & e2e strategy, Research: Quorum/Ratio Semantics for Managed-Resource Rollups

### Community 202 - "Quickstart Validation: Pre-1.0 CRD Validation Hardening"
Cohesion: 0.25
Nodes (8): 1. Regenerate and verify no drift, 2. Admission floors (live cluster), 3. Policy validation (live cluster), 4. Runtime clamp (envtest-covered; live check optional), 5. Schema-compat gate, 6. Full e2e (required before PR is ready — CRD types changed), Prerequisites, Quickstart Validation: Pre-1.0 CRD Validation Hardening

### Community 203 - "Implementation Plan: Adversarial Codebase Review for the v0.5.0 Release Gate"
Cohesion: 0.25
Nodes (8): Complexity Tracking, Constitution Check, Documentation (this feature), Implementation Plan: Adversarial Codebase Review for the v0.5.0 Release Gate, Project Structure, Source Code (repository root), Summary, Technical Context

### Community 204 - "Quickstart: Validating the v0.5.0 Adversarial Review Release Gate"
Cohesion: 0.25
Nodes (8): 1. Milestone precondition (FR-001), 2. Deliverables exist and follow the contract (FR-004, FR-009), 3. Every critical/high finding is dispositioned (FR-005, SC-002), 4. Fix quality gates (FR-006, SC-003), 5. Refutation record (FR-003), 6. Gate closure (FR-010, SC-005), Prerequisites, Quickstart: Validating the v0.5.0 Adversarial Review Release Gate

### Community 205 - "Supply-Chain / CI-Integrity Review — Fathom @ cb845dd"
Cohesion: 0.25
Nodes (7): Checked and clean (no candidate), SCM-1: SBOMs are published as release assets only — not attached to images as OCI referrers nor signed (medium), SCM-2: `release.yml` publishes a fully-signed, provenanced release from *any* `v*` tag with no guard that the commit is on `main` / came from the release flow (medium), SCM-3: release/e2e tool binaries are verified only against a checksums file fetched from the same release URL — no signature/provenance check (low), SCM-4: `checkout` never sets `persist-credentials: false`; the write-scoped token/app token stays in `.git/config` across later tool steps (low), SCM-5: coverage gate silently excludes any package whose import path contains `/e2e` as a substring, not just `test/e2e` (low), Supply-Chain / CI-Integrity Review — Fathom @ cb845dd

### Community 206 - "Phase 1 Data Model: Cadence-Aware Staleness Semantics"
Cohesion: 0.25
Nodes (7): `children[]` truncation, Derived quantity: effective cadence, Entity: `ClusterHealth.Status`, Entity: `HealthCheck` (read-only in this feature), `observedAt` derivation, Phase 1 Data Model: Cadence-Aware Staleness Semantics, State transitions

### Community 207 - "Data Model: DNSCheck Completion"
Cohesion: 0.25
Nodes (7): CheckTargetRef, Data Model: DNSCheck Completion, Normalized target snapshot, Source relationships, State transitions, Target handler, Target identity

### Community 208 - ".claude/skills/speckit-clarify/SKILL.md"
Cohesion: 0.29
Nodes (6): Completion Report, Done When, Mandatory Post-Execution Hooks, Outline, Pre-Execution Checks, User Input

### Community 209 - ".claude/skills/speckit-implement/SKILL.md"
Cohesion: 0.29
Nodes (6): Completion Report, Done When, Mandatory Post-Execution Hooks, Outline, Pre-Execution Checks, User Input

### Community 210 - "Research: DNSCheck Completion"
Cohesion: 0.25
Nodes (8): R1: Projection architecture, R2: API-version identity, R3: Snapshot and failure semantics, R4: Source status normalization, R5: Watch wiring, R6: RBAC and generated artifacts, R7: Validation scope, Research: DNSCheck Completion

### Community 211 - ".agents/skills/speckit-clarify/SKILL.md"
Cohesion: 0.29
Nodes (6): Completion Report, Done When, Mandatory Post-Execution Hooks, Outline, Pre-Execution Checks, User Input

### Community 212 - "MustEngine"
Cohesion: 0.11
Nodes (20): TestMustEngine_PanicsOnInvalid(), configMap(), runConfigMap(), TestConfigMapCheck(), TestConfigMapCheck_AbsentInheritsOptional(), TestConfigMapCheck_NoAPIVersionAssertionPassesAnyYAML(), crdAbsenceEngine(), TestCRD_AbsenceResolution() (+12 more)

### Community 213 - "Phase 1 Data Model: DNSCheck Reconciler"
Cohesion: 0.15
Nodes (13): 1. In-memory entities, 2. Mapping onto the frozen schema, 3. Metric series, 4. Lifecycle and ownership, 5. State transitions, Conditions, Existing, reused unchanged (FR-032), New (FR-033) (+5 more)

### Community 214 - ".agents/skills/speckit-implement/SKILL.md"
Cohesion: 0.29
Nodes (6): Completion Report, Done When, Mandatory Post-Execution Hooks, Outline, Pre-Execution Checks, User Input

### Community 215 - "Implementation Plan: fathomctl CLI"
Cohesion: 0.15
Nodes (13): Complexity Tracking, Constitution Check, Documentation (this feature), Implementation Plan: fathomctl CLI, Implementation Strategy, Phase 0: Research Outcome, Phase 1: Design Outcome, Project Structure (+5 more)

### Community 216 - "k8s.io/apimachinery/pkg/runtime.Object"
Cohesion: 0.08
Nodes (12): TestSchemeBuilderRegisterReturnsSelf(), AddonDefinitionList, TestSchemeBuilderRegisterReturnsSelf(), AddonCheckList, ClusterHealthList, DNSCheckList, HealthCheckList, HealthReportList (+4 more)

### Community 217 - "Specification Quality Checklist: Cadence-Aware Staleness Semantics for ClusterHealth"
Cohesion: 0.29
Nodes (6): Content Quality, Feature Readiness, Notes, Requirement Completeness, Specification Quality Checklist: Cadence-Aware Staleness Semantics for ClusterHealth, Validation Notes

### Community 218 - "payloads.go"
Cohesion: 0.19
Nodes (35): firstError(), labelName(), requiredName(), resourceType(), selectorLabels(), validateAnnotation(), validateCheck(), validateCondition() (+27 more)

### Community 219 - "newHealthCheckTargetRegistry"
Cohesion: 0.14
Nodes (15): healthCheckTargetHandler, healthCheckTargetReader, healthCheckTargetRegistry, newHealthCheckTargetRegistry(), TestAddonCheckTargetHandlerBoundsSummary(), TestNodeCertificateCheckTargetHandlerProjection(), TestNodeHealthCheckTargetHandlerProjection(), TestNodeHealthCheckTargetIntervalIsTheAgentCadence() (+7 more)

### Community 221 - "Specification Quality Checklist: Adversarial Codebase Review for the v0.5.0 Release Gate"
Cohesion: 0.29
Nodes (5): Content Quality, Feature Readiness, Notes, Requirement Completeness, Specification Quality Checklist: Adversarial Codebase Review for the v0.5.0 Release Gate

### Community 222 - "Specification Quality Checklist: DNSCheck Resource Contract"
Cohesion: 0.29
Nodes (6): Content Quality, Feature Readiness, Notes, Requirement Completeness, Specification Quality Checklist: DNSCheck Resource Contract, Validation Notes

### Community 224 - "Contract: Probe `dns` Mode CLI"
Cohesion: 0.29
Nodes (7): Answer matching, Contract: Probe `dns` Mode CLI, Flags, Invariants, Outcome mapping, Per-record-kind behavior, Vantage point is not a probe flag

### Community 225 - ".claude/skills/speckit-constitution/SKILL.md"
Cohesion: 0.33
Nodes (5): Outline, Post-Execution Checks, Pre-Execution Checks, Scope Guard, User Input

### Community 226 - "Contract: HealthReport retention and the per-kind cap"
Cohesion: 0.06
Nodes (33): Admission behaviour added at `v1`, Contract: `fathom.skaphos.io/v1`, Default list columns, Labels and annotations the operator writes on HealthReport, Promises, Removed surface, Version axes, Contract: `fathomctl export` and the `replace` CRD action (+25 more)

### Community 227 - "Contract: CRD Schema-Compatibility Gate"
Cohesion: 0.33
Nodes (6): Algorithm (normative), Contract: CRD Schema-Compatibility Gate, Exit codes / output, Initial state, Invocation, Pass/fail matrix (asserted by the fixture shell test)

### Community 228 - "Deliverable Contracts: Findings Report, Refuted Record, Coverage Statement"
Cohesion: 0.33
Nodes (6): 1. `review/findings.md` — ranked confirmed findings (deliverable 1), 2. `review/refuted.md` — refuted candidates (working record, FR-003), 3. `review/coverage.md` — coverage statement (deliverable 3), 4. Deferral follow-up issues, 5. Closing comment on #217, Deliverable Contracts: Findings Report, Refuted Record, Coverage Statement

### Community 229 - "Security review candidates — Fathom (commit cb845dd)"
Cohesion: 0.33
Nodes (5): SEC-1: Report-authenticity ValidatingAdmissionPolicy exempts every non-`*-node-agent` writer (medium), SEC-2: node-agent `/metrics` endpoint is unauthenticated and leaks per-node certificate inventory (medium), SEC-3: node-agent hostPath mounts use `DirectoryOrCreate`, letting a check seed root-owned dirs on every node (low), SEC-4: User-controlled DNS targets and resolver address drive arbitrary DNS egress from probe pods (low), Security review candidates — Fathom (commit cb845dd)

### Community 230 - "Specification Quality Checklist: DNSCheck Completion"
Cohesion: 0.29
Nodes (5): Content Quality, Decision Depth, Notes, Requirement Completeness, Specification Quality Checklist: DNSCheck Completion

### Community 231 - "CheckResult"
Cohesion: 0.09
Nodes (39): deploymentAvailable(), firstNamespace(), containsString(), Established(), ConfigMapCheck, CRDCheck, CronJobCheck, WebhookCheck (+31 more)

### Community 232 - "Feature Specification: fathomctl CLI"
Cohesion: 0.15
Nodes (13): Assumptions and Dependencies, Clarifications, Decisions and Tradeoffs, Feature Specification: fathomctl CLI, Functional Requirements, Key Entities, Measurable Outcomes, Out of Scope (+5 more)

### Community 233 - "Contract: HealthCheck Target Projection"
Cohesion: 0.29
Nodes (7): Aggregation boundary, Compatibility, Contract: HealthCheck Target Projection, Reference failures, Successful projection, Supported references, Watch contract

### Community 235 - "versions"
Cohesion: 0.05
Nodes (36): jsonPath, name, type, controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations (+28 more)

### Community 236 - "Research: fathomctl Lifecycle Verbs"
Cohesion: 0.10
Nodes (18): Contract: Upgrade-Path Declaration, Gates, Path algorithm, R10. Export format for `--purge-crds --export`, R11. Namespace deletion check, R12. Enforcing the CLI import boundary, R13. End-to-end testing, R14. Cost: binary size and dependency surface (+10 more)

### Community 237 - "Research: Node-agent metrics security"
Cohesion: 0.29
Nodes (6): Boundary and prior art, Decision: reduce certificate inventory, Decision: serve node metrics through the operator, Decision: use existing metric projection lifecycle, Research: Node-agent metrics security, Verification

### Community 238 - "versions"
Cohesion: 0.05
Nodes (36): jsonPath, name, type, controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations (+28 more)

### Community 239 - ".claude/skills/speckit-taskstoissues/SKILL.md"
Cohesion: 0.40
Nodes (4): Outline, Post-Execution Checks, Pre-Execution Checks, User Input

### Community 240 - "Quickstart Validation: DNSCheck Completion"
Cohesion: 0.29
Nodes (7): 1. Verify generated contracts, 2. Verify projection and watch behavior, 3. Verify the real DNS aggregation chain, 4. Verify documentation and licensing, Expected completion signal, Prerequisites, Quickstart Validation: DNSCheck Completion

### Community 241 - "Feature Specification: DNSCheck Reconciler"
Cohesion: 0.15
Nodes (13): Assumptions, Clarifications, Feature Specification: DNSCheck Reconciler, Functional Requirements, Inherited Requirements, Key Entities, Measurable Outcomes, Numbering (+5 more)

### Community 242 - "bindAddress"
Cohesion: 0.40
Nodes (5): type, properties, type, bindAddress, healthProbe

### Community 243 - "thresholds"
Cohesion: 0.06
Nodes (31): apiVersion, enabled, thresholds, enabled, thresholds, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name (+23 more)

### Community 245 - "scripts/coverage_gate_test.go"
Cohesion: 0.83
Nodes (3): normalizeShell(), stripShellComment(), TestCoverageGateSkipsNoPackages()

### Community 246 - ".agents/skills/speckit-constitution/SKILL.md"
Cohesion: 0.33
Nodes (5): Outline, Post-Execution Checks, Pre-Execution Checks, Scope Guard, User Input

### Community 247 - "Security Policy"
Cohesion: 0.40
Nodes (4): Reporting a vulnerability, Security Policy, Supported versions, What to expect

### Community 248 - "[CHECKLIST TYPE] Checklist: [FEATURE NAME]"
Cohesion: 0.40
Nodes (4): [Category 1], [Category 2], [CHECKLIST TYPE] Checklist: [FEATURE NAME], Notes

### Community 249 - "Contract: Runtime Clamp Signal"
Cohesion: 0.40
Nodes (5): Behavior, Condition, Contract: Runtime Clamp Signal, Event, Idempotence

### Community 251 - "Contract: DNSCheck Admission Validation"
Cohesion: 0.40
Nodes (5): Accept / reject matrix, Contract: DNSCheck Admission Validation, Fully populated object, Minimal accepted object, Non-guarantees

### Community 252 - "Phase 3: User Story 1 — Declare DNS intent and have it validated (P1)"
Cohesion: 0.40
Nodes (5): Generation and the cost gate, Phase 3: User Story 1 — Declare DNS intent and have it validated (P1), Tests, Types, Validation rules

### Community 253 - "Phase 0 Research: DNSCheck Reconciler"
Cohesion: 0.17
Nodes (12): D10 — Configuration needs an integer binding, which does not exist yet, D1 — Probe pods carry no ownerReference today, and DNSCheck is the first kind that can give them one, D2 — Probe pod reads must not go through the manager cache, D3 — Fan-out is bounded-concurrency goroutines, not sequential iteration, D4 — One run deadline, derived per-pair bounds, D5 — Cadence is anchored to run start, with a floor, D6 — Unreached pairs are `Unknown`; truncation is also a condition, D7 — A new per-target gauge, rebuilt by delete-then-set (+4 more)

### Community 254 - "Feature Specification: fathomctl Lifecycle Verbs"
Cohesion: 0.10
Nodes (20): Analysis remediation 2026-10-11, Assumptions, Clarifications, Decisions and Tradeoffs, Edge Cases, Feature Specification: fathomctl Lifecycle Verbs, Functional Requirements, Key Entities (+12 more)

### Community 255 - "definitionE2EAPIFixture"
Cohesion: 0.11
Nodes (10): definitionE2EAPIFixture, definitionE2EHeldRead, TestDefinitionE2EFirstIPv4(), definitionE2EAPICertificate(), definitionE2EAPIDefinition(), definitionE2EAPIReaderGrant(), definitionE2EFirstIPv4(), definitionE2EHostGateway() (+2 more)

### Community 256 - "Implementation Plan: Runtime Addon Definitions"
Cohesion: 0.09
Nodes (22): Acceptance Criteria, Assumptions and Unknowns, Complexity Tracking, Constitution Check, Delivery shape (2026-09-22), Done When, Goal, Implementation Plan: Runtime Addon Definitions (+14 more)

### Community 258 - "recordingManager"
Cohesion: 0.23
Nodes (3): recordingCache, recordingManager, runtimeRunnables()

### Community 259 - "versions"
Cohesion: 0.05
Nodes (36): jsonPath, name, type, controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations (+28 more)

### Community 260 - "RFC 1. AddonDefinition as a CRD — make adapters installable, not compiled in"
Cohesion: 0.10
Nodes (20): 1. Schema — Accepted, 2. Authority — Accepted, 3. Versions — Accepted, 4. Identity and precedence — Accepted, 5. Loading, lifecycle and evidence — Accepted, 6. Bounds and failure isolation — Accepted, Acceptance record, All evaluation paths (+12 more)

### Community 261 - "Contract: DNSCheck Metrics, Events, and RBAC"
Cohesion: 0.20
Nodes (10): 1. Check-level metrics (inherited, FR-032), 2. Per-target metric (new, FR-033), 3. Events (inherited, FR-112), 4. Conditions, 5. RBAC (FR-115 / inherited FR-037), Contract: DNSCheck Metrics, Events, and RBAC, Current state, Required (+2 more)

### Community 262 - "DNSCheckSpec"
Cohesion: 0.15
Nodes (16): dnsPair, dnsVantagePoint, dnsProbePodName(), dnsVantagePoints(), expandDNSPairs(), implicitDNSVantagePoint(), namedDNSVantagePoint(), pairKey() (+8 more)

### Community 263 - "time.Time"
Cohesion: 0.13
Nodes (32): TestHealthReportResultSeverity_EmptyAndUnrecognizedReturnZero(), TestHealthReportResultSeverity_OrderingAcrossEnumValues(), TestHealthReportResultSeverity_PassIsLowestNonZero(), minTime(), ptrTime(), samePtrTime(), sameTime(), TestSnapshot_PerKind() (+24 more)

### Community 264 - "spec"
Cohesion: 0.07
Nodes (29): apiVersion, family, observedAt, result, summary, targetRef, kind, app.kubernetes.io/managed-by (+21 more)

### Community 266 - "liveness"
Cohesion: 0.31
Nodes (4): metricsMux(), runPassLoop(), TestRunPassLoopRetriesPromptlyThenUsesNormalCadence(), liveness

### Community 267 - "projectedLabels"
Cohesion: 0.17
Nodes (12): items, type, maxLength, minLength, type, $comment, items, maxItems (+4 more)

### Community 268 - "Contract: DNSCheck Reconcile Loop"
Cohesion: 0.20
Nodes (9): Contract: DNSCheck Reconcile Loop, Explicitly out of contract, Failure handling, Invocation, Ordered sequence, Outcome classification, Ownership, Status write discipline (+1 more)

### Community 269 - "User Scenarios & Testing *(mandatory)*"
Cohesion: 0.33
Nodes (6): Edge Cases, User Scenarios & Testing *(mandatory)*, User Story 1 - DNS contributes to cluster health (Priority: P1), User Story 2 - Every advertised target kind works (Priority: P1), User Story 3 - Invalid references fail explicitly and safely (Priority: P2), User Story 4 - DNSCheck is straightforward to author and diagnose (Priority: P2)

### Community 270 - "check-coverage.sh"
Cohesion: 0.83
Nodes (3): check-coverage.sh script, skip_pkg(), threshold_for_pkg()

### Community 271 - "e2e-shards.sh"
Cohesion: 0.83
Nodes (3): emit_all(), e2e-shards.sh script, shard_for_file()

### Community 272 - "Contract: CRD Admission Validation"
Cohesion: 0.50
Nodes (4): AddonCheck `spec.policy`, Cadence floors (both kinds), Compatibility guarantee (FR-008), Contract: CRD Admission Validation

### Community 273 - "Implementation Strategy"
Cohesion: 0.50
Nodes (4): Implementation Strategy, Incremental Delivery, MVP First (User Story 1 Only), Single-Branch Note

### Community 274 - ".agents/skills/speckit-taskstoissues/SKILL.md"
Cohesion: 0.40
Nodes (4): Outline, Post-Execution Checks, Pre-Execution Checks, User Input

### Community 275 - "serviceAccountToken"
Cohesion: 0.33
Nodes (4): getMetricsOutput(), tokenRequest, getMetricsOutput(), serviceAccountToken()

### Community 276 - "Problem"
Cohesion: 0.40
Nodes (5): A naive fix is wrong, Four sources currently disagree, Problem, The cadence gap is already causing a second, live problem, The metric is wrong too, not just the status

### Community 279 - "spec"
Cohesion: 0.07
Nodes (26): apiVersion, enabled, thresholds, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata, labels (+18 more)

### Community 280 - "BuildAdapterRegistry"
Cohesion: 0.12
Nodes (17): adapterName(), BuildAdapterRegistry(), disableHTTP2(), firstEnvtestBinaryDir(), TestAdapterName_NilReturnsPlaceholder(), TestAdapterName_NonNilReturnsName(), TestDisableHTTP2(), TestMain() (+9 more)

### Community 284 - "quorum-ratio-rollups/internal/adapter/declarative/podprojection_test.go"
Cohesion: 0.22
Nodes (17): endRunSpan(), NewEngine(), TestNewEngine_Validation(), validVersionSource(), validWorkloadKind(), optedInPod(), runProjection(), TestNewEngine_PodProjectionValidation() (+9 more)

### Community 285 - "spec"
Cohesion: 0.08
Nodes (25): apiVersion, enabled, thresholds, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata, labels (+17 more)

### Community 286 - "spec"
Cohesion: 0.08
Nodes (25): apiVersion, enabled, enabled, namespaces, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata (+17 more)

### Community 288 - "versions"
Cohesion: 0.05
Nodes (36): jsonPath, name, type, controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations (+28 more)

### Community 292 - "thresholds"
Cohesion: 0.08
Nodes (25): apiVersion, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata, labels, name, enabled (+17 more)

### Community 293 - "NewCache"
Cohesion: 0.23
Nodes (12): NewCache(), revision(), TestCacheCanceledCompilationIsNotCachedOrPinned(), TestCacheIdleLRUAndActiveBounds(), TestCachePinsSurviveIdleEvictionAndCompileOutsideLock(), TestCacheRejectsIncompleteRevisionKey(), TestCacheRevisionIsolationAndPanicCleanup(), successfulCompiler() (+4 more)

### Community 294 - "014-api-v1-promotion/spec.md"
Cohesion: 0.09
Nodes (19): Baseline: toolchain and gates before implementation, Gate results at the base, Notes, Content Quality, Feature Readiness, Notes, Requirement Completeness, Specification Quality Checklist: Stable `v1` API for the Established Check Kinds (+11 more)

### Community 295 - "spec"
Cohesion: 0.09
Nodes (23): enabled, namespaces, thresholds, apiVersion, enabled, namespaces, thresholds, enabled (+15 more)

### Community 296 - "spec"
Cohesion: 0.08
Nodes (23): apiVersion, enabled, thresholds, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata, labels (+15 more)

### Community 297 - "versions"
Cohesion: 0.08
Nodes (23): apiVersion, kind, metadata, name, kind, listKind, plural, singular (+15 more)

### Community 298 - "versions"
Cohesion: 0.08
Nodes (23): apiVersion, kind, metadata, name, kind, listKind, plural, singular (+15 more)

### Community 299 - "Tasks: Stable `v1` API for the Established Check Kinds"
Cohesion: 0.08
Nodes (25): Dependencies & Execution Order, Format: `[ID] [P?] [Story] Description`, Implementation for User Story 3 (pause removal, ships in PR 2), Implementation for User Story 4, Implementation Strategy, MVP first, Parallel Example: User Story 3 retention, Parallel opportunities (+17 more)

### Community 300 - "spec"
Cohesion: 0.09
Nodes (22): apiVersion, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata, labels, name, projection_sanity (+14 more)

### Community 301 - "rules"
Cohesion: 0.09
Nodes (21): description, summary, apiVersion, name, rules, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name (+13 more)

### Community 303 - "spec"
Cohesion: 0.09
Nodes (21): apiVersion, enabled, enabled, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata, labels (+13 more)

### Community 304 - "spec"
Cohesion: 0.09
Nodes (21): apiVersion, kind, metadata, name, kind, listKind, plural, singular (+13 more)

### Community 305 - "spec"
Cohesion: 0.09
Nodes (21): apiVersion, kind, metadata, name, kind, listKind, plural, singular (+13 more)

### Community 306 - "go_pkg_time"
Cohesion: 0.08
Nodes (40): dnsCheckPod, dnsCheckPodList, fathomctlRunOutcome, rbacRoleBinding, rbacSubject, definitionE2EAttributedTo(), definitionE2EBinding(), definitionE2EBindingFor() (+32 more)

### Community 307 - "versions"
Cohesion: 0.05
Nodes (36): jsonPath, name, type, controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations (+28 more)

### Community 308 - "kedaHealthyObjects"
Cohesion: 0.13
Nodes (14): kedaDeployment(), NewKedaEngine(), conditionCR(), kedaHealthyObjects(), TestKeda_AbsentClusterAllSkipped(), TestKeda_HealthyWithReadyScaledObject(), TestKeda_PausedScaledObjectWarns(), TestKeda_UnreadyScaledObjectFails() (+6 more)

### Community 309 - "status.go"
Cohesion: 0.09
Nodes (22): commandError, crdStatus, operatorVersion, statusReport, versionInfo, NormalizeVersion(), releaseInfo(), installOverExisting() (+14 more)

### Community 310 - "kedaHealthyObjects"
Cohesion: 0.20
Nodes (12): NewKedaEngine(), conditionCR(), kedaHealthyObjects(), TestKeda_AbsentClusterAllSkipped(), TestKeda_HealthyWithReadyScaledObject(), TestKeda_PausedScaledObjectWarns(), TestKeda_UnreadyScaledObjectFails(), NewVpaEngine() (+4 more)

### Community 312 - "Implementation Plan: DNSCheck Reconciler"
Cohesion: 0.25
Nodes (8): Complexity Tracking, Constitution Check, Documentation (this feature), Implementation Plan: DNSCheck Reconciler, Project Structure, Source Code (repository root), Summary, Technical Context

### Community 313 - "addondefinition_payloads.go"
Cohesion: 0.23
Nodes (26): DefinitionAnnotationStaleness, DefinitionCondition, DefinitionConfigMap, DefinitionCRD, DefinitionCronJob, DefinitionField, DefinitionPodProjection, DefinitionReadRule (+18 more)

### Community 315 - "Quickstart Validation: DNSCheck Reconciler"
Cohesion: 0.29
Nodes (7): Level 1 — unit, no cluster, Level 2 — envtest, real API server, faked launcher, Level 3 — e2e on Kind, Level 4 — gates before the PR is ready, Manual review items no gate catches, Prerequisites, Quickstart Validation: DNSCheck Reconciler

### Community 316 - "User Scenarios & Testing *(mandatory)*"
Cohesion: 0.33
Nodes (6): Edge Cases, User Scenarios & Testing *(mandatory)*, User Story 1 - A declared check produces a verdict on its cadence (Priority: P1), User Story 2 - An operator sees which name failed, not just that the check failed (Priority: P2), User Story 3 - Result history is recorded without noise (Priority: P3), User Story 4 - Evaluation workloads never outlive their check (Priority: P3)

### Community 317 - "defaultControllers"
Cohesion: 0.24
Nodes (19): Setupper, Namespace-scoping analysis, DefaultControllers(), defaultControllers(), operatorVersion(), Run(), scopedCacheOptions(), newRuntimeWiring() (+11 more)

### Community 318 - "quorum-ratio-rollups/internal/nodecert/scan_test.go"
Cohesion: 0.16
Nodes (26): minimalKubeconfig, classify(), classifyAll(), daysFromDuration(), errorResult(), parsePEMCertificates(), Scan(), scanCertFile() (+18 more)

### Community 319 - "BuiltInAdapters"
Cohesion: 0.27
Nodes (5): esoDeployment(), NewExternalSecretsEngine(), esoHealthyObjects(), TestExternalSecrets_HealthyAndEmptySyncSkipped(), TestExternalSecrets_MissingDeploymentFails()

### Community 321 - "Specification Quality Checklist: DNSCheck Reconciler"
Cohesion: 0.40
Nodes (5): Content Quality, Feature Readiness, Notes, Requirement Completeness, Specification Quality Checklist: DNSCheck Reconciler

### Community 323 - "versions"
Cohesion: 0.05
Nodes (36): jsonPath, name, type, controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations (+28 more)

### Community 324 - "spec"
Cohesion: 0.10
Nodes (19): apiVersion, enabled, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata, labels, name (+11 more)

### Community 325 - "properties"
Cohesion: 0.22
Nodes (9): properties, type, properties, type, dynatrace, integrations, sumologic, properties (+1 more)

### Community 326 - "Implementation Strategy"
Cohesion: 0.50
Nodes (4): Implementation Strategy, Incremental Delivery, MVP First, Suggested PR Scope

### Community 327 - "spec"
Cohesion: 0.10
Nodes (19): enabled, apiVersion, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata, labels, name (+11 more)

### Community 328 - "spec"
Cohesion: 0.11
Nodes (18): apiVersion, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata, labels, name, sync_health (+10 more)

### Community 329 - "MustEngine"
Cohesion: 0.23
Nodes (14): detectAddonVersion(), imageTag(), pickImage(), deploymentWithImage(), deploymentWithMetaVersion(), deploymentWithTemplateVersion(), TestDetectAddonVersion(), TestDetectAndGateVersion() (+6 more)

### Community 330 - "CLI-side types (`internal/cli`, unexported)"
Cohesion: 0.22
Nodes (9): checkRef, CLI-side types (`internal/cli`, unexported), GlobalOptions, kindDescriptor, reportRow, runTarget and runOutcome, snapshot, trigger token (+1 more)

### Community 331 - "fathomctl_lifecycle_test.go"
Cohesion: 0.09
Nodes (37): lifecycleCLI, TestE2EShardPlannerIncludesTheLifecycleShard(), TestE2EShardPlannerKnowsEveryOptInAddon(), TestE2E(), agentDaemonSets(), applySampleChecks(), buildLifecycleCLI(), checksPresent() (+29 more)

### Community 332 - "Contract: fathomctl command surface"
Cohesion: 0.25
Nodes (8): Contract: fathomctl command surface, `fathomctl describe <kind>/<name>`, `fathomctl ls [kind] [-l selector]`, `fathomctl reports <kind>/<name> [--limit N] [--since <duration>] [--report <name>]`, `fathomctl run (<kind>/<name> | --all | -l selector) [--wait] [--timeout <duration>] [--yes] [--dry-run]`, `fathomctl version [--client]`, Global flags, Help and completion

### Community 333 - "Data Model: fathomctl CLI"
Cohesion: 0.25
Nodes (7): API changes (`api/v1alpha1`), CLI wait loop, Data Model: fathomctl CLI, Executable checks (all three kinds), Operator state transitions, Release artifacts, Wire contract change (`internal/nodecert`)

### Community 334 - "internal/adapter/rbacgen/rbacgen.go"
Cohesion: 0.13
Nodes (28): TestFilesRejectsIncompleteRule(), allowedWrites(), repoRoot(), TestCommittedAddonRolesAreReadOnly(), TestModelGrantsAreJustified(), TestUnjustifiedGrantsCatchesViolations(), clusterRules(), Collect() (+20 more)

### Community 335 - "Specification Quality Checklist: fathomctl CLI"
Cohesion: 0.29
Nodes (5): Content Quality, Feature Readiness, Notes, Requirement Completeness, Specification Quality Checklist: fathomctl CLI

### Community 336 - "Contract: on-demand run trigger (operator side)"
Cohesion: 0.29
Nodes (7): Annotation, Consumption, Contract: on-demand run trigger (operator side), Derived kinds, Kind-specific behaviour, Status field, Test obligations

### Community 337 - "User Scenarios & Testing *(mandatory)*"
Cohesion: 0.29
Nodes (7): Edge Cases, User Scenarios & Testing *(mandatory)*, User Story 1 - Ask Fathom to validate now and get the answer (Priority: P1), User Story 2 - See every verdict in the cluster at a glance (Priority: P1), User Story 3 - Understand why a check has the verdict it has (Priority: P2), User Story 4 - See how a check's verdict has changed over time (Priority: P2), User Story 5 - Install the CLI, trust it, and know what I am talking to (Priority: P3)

### Community 338 - "8. Drive the Fathom lifecycle from fathomctl through the Helm library"
Cohesion: 0.25
Nodes (8): 8. Drive the Fathom lifecycle from fathomctl through the Helm library, Consequences, Considered Options, Context and Problem Statement, Decision Drivers, Decision Outcome, Links, Pros and Cons of the Options

### Community 339 - "internal/adapter/declarative/field_test.go"
Cohesion: 0.38
Nodes (10): gauge(), gaugeCheck(), runFields(), TestField_InvalidSelectorErrors(), TestField_ListedObjectsScored(), TestField_NoMatchingObjectsSkipped(), TestField_NoMatchUsesAddonAbsencePosture(), TestField_ScoreObject() (+2 more)

### Community 340 - "TestEnvoyGateway_HealthyAndNoGatewaysSkipped"
Cohesion: 0.27
Nodes (7): NewEnvoyGatewayEngine(), egHealthyObjects(), gatewayObject(), TestEnvoyGateway_AdapterMetadata(), TestEnvoyGateway_GatewayConditionScoring(), TestEnvoyGateway_HealthyAndNoGatewaysSkipped(), TestEnvoyGateway_MissingDeploymentFails()

### Community 341 - "Adversarial Review: fathomctl Lifecycle Verbs (spec 013)"
Cohesion: 0.25
Nodes (7): Adversarial Review: fathomctl Lifecycle Verbs (spec 013), Base and scope, Findings and dispositions, Limitations, Re-review history, Reviewer independence, Verification

### Community 342 - "internal/adapter/declarative/annotation_test.go"
Cohesion: 0.40
Nodes (8): daemonSetWithAnnotations(), lockCheck(), lockJSON(), nodeRebootCheck(), nodeWithAnnotations(), runAnnotation(), TestAnnotationStaleness_NamedLock(), TestAnnotationStaleness_NodeList()

### Community 343 - "Research: Stable `v1` API for the Established Check Kinds"
Cohesion: 0.12
Nodes (15): R11. Observability of pruning, R12. Generation, docs and packaging switches, R13. The adapter contract axis, R14. e2e: a real upgrade from the previous release, R15. Decision records, R16. Delivery sequencing, R1. Package layout: `api/v1` owns the seven kinds and their helpers, R3. Upgrade mechanics: version replacement is delete-and-recreate (+7 more)

### Community 344 - "DefinitionDNSLabel"
Cohesion: 0.12
Nodes (24): helperBUrequest, NewRuntimeFactory(), ResolveRuntimeAuthority(), authorityFixture(), helperBUdelegatedServer(), TestRuntimeAuthorityInventoryStaysInsideRunBudget(), TestRuntimeAuthorityRejectsIdentityConfusion(), TestRuntimeClientConstructionFailsClosed() (+16 more)

### Community 345 - "Implementation Plan: fathomctl Lifecycle Verbs"
Cohesion: 0.25
Nodes (8): Complexity Tracking, Constitution Check, Documentation (this feature), Implementation Plan: fathomctl Lifecycle Verbs, Project Structure, Source Code (repository root), Summary, Technical Context

### Community 346 - ".Evaluate"
Cohesion: 0.09
Nodes (22): conditionStatus(), policySelector(), resourceAbsent(), TestResourceAbsent_DoesNotTreatMissingNamespaceAsMissingAPI(), PreferredServedVersion(), crd(), crdWithServed(), TestEstablished() (+14 more)

### Community 348 - "versions"
Cohesion: 0.05
Nodes (36): jsonPath, name, type, controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations (+28 more)

### Community 349 - "runtime_compile.go"
Cohesion: 0.38
Nodes (8): firstRuntimeNamespace(), lowerCheck(), runtimeDuration(), runtimeLabel(), runtimeNamespaces(), runtimeOutcomes(), runtimeSelector(), runtimeStrings()

### Community 351 - "with"
Cohesion: 0.06
Nodes (34): concurrency, cancel-in-progress, group, GH_REPO, GH_TOKEN, jobs, release-please, name (+26 more)

### Community 352 - "task"
Cohesion: 0.06
Nodes (34): cmds, desc, cmds, desc, cmds, desc, cmds, desc (+26 more)

### Community 353 - "Feature Specification: Complete AddonDefinition Design RFC"
Cohesion: 0.13
Nodes (15): Assumptions, Clarifications, Context and Scope, Edge Cases, Feature Specification: Complete AddonDefinition Design RFC, Functional Requirements, Key Entities *(include if feature involves data)*, Measurable Outcomes (+7 more)

### Community 354 - ".agents/skills/speckit-adversarial-review/SKILL.md"
Cohesion: 0.29
Nodes (6): Establish the Review Contract, Findings, Independent Review, Purpose and Boundaries, Result and Re-review, User Input

### Community 355 - ".claude/skills/speckit-adversarial-review/SKILL.md"
Cohesion: 0.29
Nodes (6): Establish the Review Contract, Findings, Independent Review, Purpose and Boundaries, Result and Re-review, User Input

### Community 356 - "runtime.md"
Cohesion: 0.18
Nodes (9): Accepted implementation clarifications — 2026-09-20, Offline renderer clarification — option A, Test contract clarification (2026-09-22), Activation and identity, Drain acknowledgement, Independent CLI verification, Leader election and drain verification, Required tests (+1 more)

### Community 357 - "Feature Specification: Runtime Addon Definitions"
Cohesion: 0.12
Nodes (16): Assumptions, Clarifications, Edge Cases, Feature Specification: Runtime Addon Definitions, Functional Requirements, Key Entities, Measurable Outcomes, Requirements (+8 more)

### Community 358 - "subjects"
Cohesion: 0.29
Nodes (7): reader, subjects, properties, type, $comment, items, type

### Community 360 - "Proposed PR shape"
Cohesion: 0.29
Nodes (7): Delivery preparation, Milestone 1 description, Milestone 2 description, Milestone 3 description, Milestone 4 description, Proposed PR shape, Validation and release dependencies

### Community 361 - "check_crd_compat_test.go"
Cohesion: 0.20
Nodes (27): absPath(), fixtureAllowlist(), runCompatGate(), runCompatGateDirs(), TestCompatGatePassesWhenEverySwapIsSanctioned(), TestCompatGateReadsServedVersionsAtAnyIndent(), TestCompatGateRefusesACRDWhoseVersionsItCannotRead(), TestCompatGateRefusesAnUnrecognisedServedValue() (+19 more)

### Community 362 - "Scheduler"
Cohesion: 0.11
Nodes (25): runtimeWorkerPool, fakeRuntimeQueue, RuntimeWorkQueue, Scheduler, TestRuntimePoolRecoversHandlerPanicAndPreservesPeer(), TestRuntimePoolStopsAndReleasesAllWorkers(), Scheduler, NewScheduler() (+17 more)

### Community 363 - "0001-addondefinition-crd.md"
Cohesion: 0.18
Nodes (9): Content Quality, Feature Readiness, Notes, Requirement Completeness, Specification Quality Checklist: Complete AddonDefinition Design RFC, AddonDefinition RFC quickstart, Eventual review and handoff checks, Local checks (+1 more)

### Community 364 - "Typed definition wire contract"
Cohesion: 0.15
Nodes (13): AnnotationStaleness → AnnotationStalenessCheck, Common target and conversion rules, Condition → ConditionCheck, ConfigMap → ConfigMapCheck, CRD → CRDCheck, CronJob → CronJobCheck, Declared reads and validation split, Envelope, family and check (+5 more)

### Community 365 - "lifecycleEnv"
Cohesion: 0.17
Nodes (10): eventLog, lifecycleEnv, newFakeReleaseClient(), TestDeleteNamespaceListsDependentsWithoutAListedOwner(), helmObject(), nsEnv(), TestDeleteNamespaceRefusesWhenAKindCannotBeListed(), TestDeleteNamespaceWithForeignObjectsNeedsConfirmation() (+2 more)

### Community 366 - "properties"
Cohesion: 0.06
Nodes (32): controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations, name, kind, listKind (+24 more)

### Community 367 - "Design Entities"
Cohesion: 0.17
Nodes (12): Addon definition, Built-in definition, Conceptual Data Model: AddonDefinition RFC, Definition revision, Design Entities, Evaluation evidence, Evaluation identity, Governance Entities (+4 more)

### Community 368 - "RFC execution evidence"
Cohesion: 0.17
Nodes (12): Acceptance — 2026-09-20, Additional Copilot contract clarifications, Copilot review clarifications, Draft delivery and review, Final publication-fence correction, Governance, Merge and handoff — 2026-09-20, Review publication (+4 more)

### Community 369 - "Implementation Plan: Complete AddonDefinition Design RFC"
Cohesion: 0.17
Nodes (12): Complexity Tracking, Constitution Check, Documentation (this feature), Execution Sequence After Planning, Implementation Plan: Complete AddonDefinition Design RFC, Phase 0: Research, Phase 1: Design Artifacts, Project Structure (+4 more)

### Community 370 - "ReportConfigMapName"
Cohesion: 0.25
Nodes (13): TestHealthzReflectsProgress(), TestLivenessFollowsPublication(), TestMetricsEndpointIsNotServed(), TestOnceFailsWhenThePassDoesNotPublish(), TestRunFailsWhenMetricsPortIsTaken(), TestScanAndPublishHealth(), TestScanAndPublishHealthFailsOpenOnKubeletDown(), TestScanAndPublishHealthPersistsTimeoutFailures() (+5 more)

### Community 371 - "TestHealthCheckReconcile_EmitsSpan"
Cohesion: 0.31
Nodes (6): attrValue(), installInMemoryTracer(), newControllerScheme(), spanByName(), TestClusterHealthReconcile_EmitsSpan(), TestHealthCheckReconcile_EmitsSpan()

### Community 372 - "Runtime qualification evidence"
Cohesion: 0.33
Nodes (6): Current qualification state, Focused security review, Functional requirements, Lifecycle contract rows, Numeric contract rows, Runtime qualification evidence

### Community 373 - "Adversarial review — spec 014, api/v1 promotion"
Cohesion: 0.17
Nodes (11): Adversarial review — spec 014, api/v1 promotion, Base evidence, Commits merge-base..HEAD, Fingerprints of dirty tracked and untracked files (sha256), Fingerprints of dirty tracked and untracked files (sha256), Limitations, Re-review, Re-review history (+3 more)

### Community 374 - "Result"
Cohesion: 0.04
Nodes (29): ThresholdAdvertiser, healthReportCount(), gateAdapter, absentReportingAdapter, fakeAddonAdapter, legacyRatioAdapter, lifecycleStubAdapter, programmableAdapter (+21 more)

### Community 375 - "properties"
Cohesion: 0.06
Nodes (32): controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations, name, kind, listKind (+24 more)

### Community 376 - "Research: Complete AddonDefinition Design RFC"
Cohesion: 0.20
Nodes (10): Execution refresh — 2026-09-20, R1. Finish the existing RFC through an evidenced decision, R2. Treat the permission boundary as a design obligation, R3. Separate requested permissions, effective access and diagnostics, R4. Make lifecycle and evidence coherence explicit, R5. Separate local validation from global identity arbitration, R6. Bound evaluated work, not just definition size, R7. Keep version tracks and follow-on scope separate (+2 more)

### Community 377 - "Tasks: Complete AddonDefinition Design RFC"
Cohesion: 0.20
Nodes (10): Dependencies and execution order, Implementation strategy, Parallel opportunities, Phase 1: Setup, Phase 2: Foundational evidence, Phase 3: US1 — Review a Complete Safety Boundary (P1), Phase 4: US2 — Predict Definition Lifecycle Outcomes (P1), Phase 5: US3 — Implement from an Unambiguous Contract (P2) (+2 more)

### Community 378 - "Final checkpoint checks and development-cluster validation"
Cohesion: 0.06
Nodes (33): Actual prior-binary operations qualification, Authoring CLI and generated inventory — T021/T022, Combined ContractVersion 1.1 qualification result — 2026-09-22, ContractVersion 1.1 integration status — 2026-09-22 (historical in-progress snapshot), Delivery decision and separate #256 compatibility proof, Dependency-watch fix and renewed verification, Feature PR publication — 2026-09-22, Final checkpoint checks and development-cluster validation (+25 more)

### Community 379 - "Research and decisions"
Cohesion: 0.20
Nodes (10): Clarification research — 2026-09-20, CLI layering, Compatibility and remaining measurements, Evidence and history, Existing verification and generators, Immutable ownership and publication, Pinned lifecycle verification — implementation T006, Research and decisions (+2 more)

### Community 380 - "Tasks: Runtime Addon Definitions"
Cohesion: 0.18
Nodes (11): Dependencies and parallel opportunities, Implementation strategy, Phase 1: Setup, Phase 2: Foundation, Phase 3: US1 — Author installable coverage (P1), Phase 4: US2 — Delegate bounded execution (P1), Phase 5: US3 — Preserve evidence across change (P1), Phase 6: US4 — Install and operate safely (P2) (+3 more)

### Community 381 - "properties"
Cohesion: 0.06
Nodes (32): controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations, name, kind, listKind (+24 more)

### Community 382 - "properties"
Cohesion: 0.06
Nodes (32): controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations, name, kind, listKind (+24 more)

### Community 383 - "TestAnnotationStaleness_NamedLock"
Cohesion: 0.23
Nodes (13): daemonSetWithAnnotations(), lockCheck(), lockJSON(), nodeRebootCheck(), nodeWithAnnotations(), runAnnotation(), TestAnnotationStaleness_NamedLock(), TestAnnotationStaleness_NodeList() (+5 more)

### Community 384 - "assertFamily"
Cohesion: 0.30
Nodes (13): assertFamily(), NewIstioEngine(), istioAmbientObjects(), istioCRDObjects(), istiodControlPlane(), istioHealthyObjects(), istioInjectorConfig(), istioValidatorConfig() (+5 more)

### Community 385 - "7. Load typed addon definitions under explicit administrator authority"
Cohesion: 0.22
Nodes (8): 7. Load typed addon definitions under explicit administrator authority, Consequences, Considered Options, Context and Problem Statement, Decision Drivers, Decision Outcome, Links, Pros and Cons of the Options

### Community 386 - "versions"
Cohesion: 0.05
Nodes (36): jsonPath, name, type, controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations (+28 more)

### Community 387 - "RFC Review Contract: AddonDefinition"
Cohesion: 0.25
Nodes (8): Accepted decision and handoff evidence, Completion and Handoff Evidence, Draft walkthrough — 2026-09-20, Requirement Traceability, Review and Approval Lifecycle, RFC Review Contract: AddonDefinition, Scenario Review Matrix, Six Principal Decision Topics

### Community 388 - "image"
Cohesion: 0.29
Nodes (7): required, type, properties, required, type, image, nodeAgent

### Community 389 - "versions"
Cohesion: 0.05
Nodes (36): jsonPath, name, type, controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations (+28 more)

### Community 390 - "walk"
Cohesion: 0.27
Nodes (4): EvalContext, Guard, boundedString(), walk()

### Community 391 - "Runtime acceptance contract"
Cohesion: 0.25
Nodes (8): Authoring interface, Clarification additions — 2026-09-20, Coverage ledger, Enforcement obligations, Lifecycle matrix, Numeric inventory, Runtime acceptance contract, Test-layer clarification — 2026-09-22

### Community 392 - "k8s.io/api/core/v1.Pod"
Cohesion: 0.06
Nodes (34): boundedNodeList(), failingHealthCheckListClient, noMatchListClient, maxRestartCount(), podReady(), podTarget(), maxRestartCount(), podReady() (+26 more)

### Community 393 - "Quickstart: Validating fathomctl Lifecycle Verbs"
Cohesion: 0.12
Nodes (15): CRD set, Data Model: fathomctl Lifecycle Verbs, Install, Operator-created objects, Purge export, Upgrade path declaration (`upgrade-path.yaml`), Upgrade plan, 1. Install, then confirm idempotency (+7 more)

### Community 394 - "Specification Quality Checklist: Runtime Addon Definitions"
Cohesion: 0.33
Nodes (5): Content Quality, Feature Readiness, Notes, Requirement Completeness, Specification Quality Checklist: Runtime Addon Definitions

### Community 395 - "Data model"
Cohesion: 0.33
Nodes (6): AddonDefinition, AddonDefinitionBinding, Data model, Evidence and attempts, Snapshot and publication context, Transitions and bounds

### Community 396 - "with"
Cohesion: 0.07
Nodes (31): needs, permissions, runs-on, steps, jobs, install, lint, permissions (+23 more)

### Community 397 - "spec"
Cohesion: 0.12
Nodes (16): apiVersion, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata, labels, name, from (+8 more)

### Community 398 - "Adversarial review — implementation checkpoint"
Cohesion: 0.50
Nodes (4): Adversarial review — implementation checkpoint, Reproduced and fixed findings, Resolved design decision, Verified boundaries and limitations

### Community 399 - "versions"
Cohesion: 0.06
Nodes (35): jsonPath, name, type, controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations (+27 more)

### Community 400 - ".Name"
Cohesion: 0.13
Nodes (20): TestAdapterMetadata(), fakePolicyAdapter, TestEngine_Metadata(), NewEnvoyGatewayEngine(), egHealthyObjects(), gatewayObject(), TestEnvoyGateway_AdapterMetadata(), TestEnvoyGateway_GatewayConditionScoring() (+12 more)

### Community 401 - "versions"
Cohesion: 0.06
Nodes (35): jsonPath, name, type, controller-gen.kubebuilder.io/version, apiVersion, kind, metadata, annotations (+27 more)

### Community 402 - "spec"
Cohesion: 0.12
Nodes (16): apiVersion, criticalPercentFree, path, type, warnPercentFree, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name (+8 more)

### Community 404 - "spec"
Cohesion: 0.12
Nodes (16): apiVersion, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata, labels, name, from (+8 more)

### Community 405 - "New"
Cohesion: 0.30
Nodes (14): New(), newFake(), TestBuiltinClaimsIsIndependentOfDispatchAndStartupClaimState(), TestCapabilities(), TestConcurrentAccess(), TestLookup(), TestRegister(), TestRegister_DuplicateAddonType() (+6 more)

### Community 406 - "operator_rbac_doc_test.go"
Cohesion: 0.16
Nodes (16): docRow, equalStrings(), loadJustificationRows(), loadOperatorClusterRole(), normalizeSet(), ruleKey(), splitList(), splitTableRow() (+8 more)

### Community 407 - "vars"
Cohesion: 0.07
Nodes (31): vars, sh, vars, BUNDLE_IMG, CATALOG_IMG, CONTROLLER_GEN, CRD_REF_DOCS, E2E_ADDONS (+23 more)

### Community 408 - "nodeagent_metrics_test.go"
Cohesion: 0.06
Nodes (37): agentEndpoint, checkResult, dsRollout, eventList, healthReport, healthReportList, nodeCertStatusView, nodeHealthStatusView (+29 more)

### Community 409 - "internal/nodecert/scan_test.go"
Cohesion: 0.08
Nodes (29): resolveCertPaths(), TestResolveCertPathsFiltersDisallowed(), AllowedPathPrefixes(), DefaultCertPaths(), FilterAllowedPaths(), isCertFile(), isKubeconfigFile(), MinimalMountDirs() (+21 more)

### Community 411 - "tasks"
Cohesion: 0.08
Nodes (23): cmds, desc, cmds, desc, cmds, desc, cmds, desc (+15 more)

### Community 412 - "upgrade.go"
Cohesion: 0.10
Nodes (34): crdPlan, operatorChange, pathReleaseEntry, pathResult, planRequest, refusal, sanctionedChange, upgradeOptions (+26 more)

### Community 413 - "GitHub Copilot Instructions for Fathom"
Cohesion: 0.17
Nodes (11): Codebase Shape, Commit and Branch Guidance, Documentation Expectations, GitHub Copilot Instructions for Fathom, Go and Repository Conventions, Knowledge Graph (`graphify-out/`), Pull Request Instructions, Safety Rules (+3 more)

### Community 414 - "AddonDefinitionBindingSpec"
Cohesion: 0.24
Nodes (4): AddonDefinitionBindingSpec, DefinitionBindingScope, DefinitionObjectReference, DefinitionReference

### Community 415 - "runArgoCD"
Cohesion: 0.22
Nodes (10): argocdDeployment(), NewArgoCDEngine(), argoApp(), argocdHealthyObjects(), runArgoCD(), TestArgoCD_AbsentClusterFails(), TestArgoCD_ApplicationStateRollup(), TestArgoCD_HealthyWithSyncedApplication() (+2 more)

### Community 416 - "main"
Cohesion: 0.38
Nodes (5): main(), runMain(), TestMain_ExitsNonZeroOnWriteError(), TestMain_RunsAsMainOnDemand(), TestMain_WritesArtifacts()

### Community 418 - "runtime_wiring_test.go"
Cohesion: 0.12
Nodes (12): RuntimeLeadershipSession, managerServiceAccountName(), serviceAccountFromToken(), TestServiceAccountFromToken(), TestDrainPollPacesAtMostOnePerSecond(), waitDrainPoll(), addonCheckDueForRun(), knownRuntimeFailureReason() (+4 more)

### Community 420 - "normalizeShell"
Cohesion: 0.83
Nodes (3): normalizeShell(), stripShellComment(), TestCoverageGateSkipsNoPackages()

### Community 421 - "spec"
Cohesion: 0.13
Nodes (14): apiVersion, criticalPercentFree, path, type, warnPercentFree, kind, metadata, name (+6 more)

### Community 422 - "spec"
Cohesion: 0.13
Nodes (14): apiVersion, criticalPercentFree, path, type, warnPercentFree, kind, metadata, name (+6 more)

### Community 424 - "SetRunningInClusterForTest"
Cohesion: 0.22
Nodes (7): TestDefaultControllers_InClusterRequiresNamespace(), defaultRunningInCluster(), inClusterFromConfigErr(), TestInClusterFromConfigErr(), RunningInCluster(), SetRunningInClusterForTest(), TestRunningInCluster_TestOverride()

### Community 425 - "fathom_v1_healthcheck.yaml"
Cohesion: 0.14
Nodes (13): apiVersion, apiVersion, kind, name, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata (+5 more)

### Community 426 - "check-ghcr-public.sh"
Cohesion: 0.83
Nodes (3): anon_status(), check_package(), check-ghcr-public.sh script

### Community 428 - "spec"
Cohesion: 0.14
Nodes (13): apiVersion, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata, labels, name, spec (+5 more)

### Community 429 - "Budget"
Cohesion: 0.15
Nodes (8): NewRuntimeControlReader(), newRuntimeControlReader(), TestRuntimeControlReaderRequiresExplicitBoundary(), TestRuntimeControlReaderSharesBudgetWithoutSharingIdentity(), Budget, controlTargets(), ControlTargets, guardedTransport

### Community 430 - "port"
Cohesion: 0.29
Nodes (7): maximum, minimum, type, port, service, properties, type

### Community 431 - "internal/adapter/declarative/versiondetect_test.go"
Cohesion: 0.35
Nodes (9): deploymentWithImage(), deploymentWithMetaVersion(), deploymentWithTemplateVersion(), TestDetectAddonVersion(), TestDetectAndGateVersion(), TestDetectAndGateVersion_FollowsPolicyOverrides(), TestDetectAndGateVersion_GateTargetsResolvedAddress(), TestEngine_SurfacesDetectedVersion() (+1 more)

### Community 432 - "healthcheck.yaml"
Cohesion: 0.14
Nodes (13): apiVersion, apiVersion, kind, name, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata (+5 more)

### Community 433 - "with"
Cohesion: 0.10
Nodes (20): with, cosign-release, fetch-depth, files, format, generate_release_notes, go-version-file, image (+12 more)

### Community 434 - "values"
Cohesion: 0.10
Nodes (20): enabled, replicas, enabled, mode, enabled, replicas, name, values (+12 more)

### Community 435 - "requireAPIServer"
Cohesion: 0.24
Nodes (11): requireAPIServer(), targets(), TestDNSCheckAdmission(), TestDNSCheckDefaults(), TestDNSCheckHasNoPauseField(), validDNSCheck(), TestNodeHealthCheckAdmission(), TestNodeHealthCheckAdmissionRejectsExplicitEmptySocketPath() (+3 more)

### Community 436 - "spec"
Cohesion: 0.14
Nodes (13): apiVersion, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata, labels, name, spec (+5 more)

### Community 437 - "lifecycle_path_test.go"
Cohesion: 0.13
Nodes (20): bufferedFiles(), Files(), helmIgnoreRules(), Load(), ReadFile(), TestLoadAcceptsGitDescribeVersions(), TestLoadAppliesHelmIgnore(), TestLoadCarriesAllNineCRDs() (+12 more)

### Community 438 - "env"
Cohesion: 0.11
Nodes (18): BUNDLE_IMG, BUNDLE_REF, CATALOG_IMG, CATALOG_REF, CHART_REF, COSIGN_YES, FATHOM_NODE_AGENT_DIGEST, FATHOM_OPERATOR_DIGEST (+10 more)

### Community 439 - "sync.Mutex"
Cohesion: 0.19
Nodes (4): exitRecorder, checkID, projection, cRecordingContext

### Community 440 - "spec"
Cohesion: 0.15
Nodes (12): apiVersion, kind, metadata, name, namespace, spec, criticalDays, includeControlPlaneNodes (+4 more)

### Community 441 - "release"
Cohesion: 0.22
Nodes (10): release, permissions, attestations, contents, id-token, packages, name, permissions (+2 more)

### Community 442 - "msHealthyObjects"
Cohesion: 0.47
Nodes (7): NewMetricsServerEngine(), apiService(), msHealthyObjects(), TestMetricsServer_HealthyPassesAllFamilies(), TestMetricsServer_MissingAPIServiceFails(), TestMetricsServer_MissingDeploymentFails(), TestMetricsServer_UnavailableAPIServiceFails()

### Community 443 - "fakeGHCRTokenEndpoint"
Cohesion: 0.54
Nodes (6): fakeGHCRTokenEndpoint(), runGHCRPublicCheck(), TestGHCRPublicCheckFailsForPrivatePackage(), TestGHCRPublicCheckPassesForPublicPackages(), TestGHCRPublicCheckRejectsIncompleteSuccess(), TestGHCRPublicCheckRequiresPackages()

### Community 444 - "Chart.yaml"
Cohesion: 0.14
Nodes (13): apiVersion, appVersion, description, home, keywords, kubeVersion, maintainers, name (+5 more)

### Community 445 - "jobs"
Cohesion: 0.15
Nodes (14): jobs, summary, test, name, permissions, contents, if, name (+6 more)

### Community 446 - "with"
Cohesion: 0.22
Nodes (9): with, cache-dependency-path, fetch-depth, go-version-file, if-no-files-found, name, path, python-version (+1 more)

### Community 447 - "requests"
Cohesion: 0.14
Nodes (14): resources, resources, resources, resources, cpu, memory, requests, resources (+6 more)

### Community 448 - "TestMain"
Cohesion: 0.38
Nodes (6): envTestAssetsAvailable(), firstEnvTestBinaryDir(), TestMain(), envTestAssetsAvailable(), firstEnvTestBinaryDir(), TestMain()

### Community 449 - "name"
Cohesion: 0.24
Nodes (13): steps, steps, lint, name, permissions, runs-on, steps, if (+5 more)

### Community 450 - "with"
Cohesion: 0.17
Nodes (12): with, cluster_name, config, fetch-depth, go-version-file, if-no-files-found, kubectl_version, name (+4 more)

### Community 451 - "ConfigureCheckLabels"
Cohesion: 0.40
Nodes (5): ConfigureCheckLabels(), ProjectedLabelName(), TestProjectedLabelName(), TestValidateProjectedLabels(), ValidateProjectedLabels()

### Community 452 - "releases"
Cohesion: 0.17
Nodes (12): addon, tier, releases, chart, createNamespace, labels, name, namespace (+4 more)

### Community 454 - "shard"
Cohesion: 0.18
Nodes (11): E2E_ADDONS, shard, shard, env, if, name, needs, runs-on (+3 more)

### Community 455 - "cli/version_test.go"
Cohesion: 0.40
Nodes (5): deployment(), TestVersion_ClientOnlyNeverContactsCluster(), TestVersion_FindsOperator(), TestVersion_UnreachableIsNotAnError(), TestVersionFromImage()

### Community 456 - "Implementation execution evidence"
Cohesion: 0.18
Nodes (11): Adversarial review and integration progress, Baseline verification, Foundation progress, Implementation execution evidence, Lifecycle cases, Numeric boundaries, Payload field coverage, Requirement coverage ledger (+3 more)

### Community 458 - "NewExternalDNSEngine"
Cohesion: 0.31
Nodes (7): NewExternalDNSEngine(), extdnsHealthyObjects(), TestExternalDNS_AdapterMetadata(), TestExternalDNS_DeploymentNameThresholdOverride(), TestExternalDNS_HealthyPassesAllFamilies(), TestExternalDNS_MissingCRDSkippedOptional(), TestExternalDNS_MissingDeploymentFails()

### Community 459 - "env"
Cohesion: 0.20
Nodes (10): BASE_REF, BUILD_RESULT, DCO_RESULT, GENERATED_RESULT, LINT_RESULT, QUALITY_RESULT, REUSE_RESULT, TEST_RESULT (+2 more)

### Community 460 - "fathom_v1_clusterhealth.yaml"
Cohesion: 0.20
Nodes (9): apiVersion, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata, labels, name, spec (+1 more)

### Community 461 - "quorum-ratio-rollups/internal/controller/tracing_test.go"
Cohesion: 0.42
Nodes (7): TestListSelectedHealthChecks_ErrorNamesScope(), attrValue(), installInMemoryTracer(), newControllerScheme(), spanByName(), TestClusterHealthReconcile_EmitsSpan(), TestHealthCheckReconcile_EmitsSpan()

### Community 462 - "e2e"
Cohesion: 0.22
Nodes (9): if, name, needs, permissions, runs-on, e2e, permissions, contents (+1 more)

### Community 463 - "e2e.yml"
Cohesion: 0.25
Nodes (7): concurrency, cancel-in-progress, group, env, HELMFILE_VERSION, jobs, name

### Community 464 - "steps"
Cohesion: 0.36
Nodes (8): steps, steps, steps, id, if, name, run, uses

### Community 465 - "env"
Cohesion: 0.25
Nodes (8): env, BUNDLE_NAME, CATALOG_NAME, IMAGE_NAME, IMAGE_NAMESPACE, NODE_AGENT_NAME, PROBE_NAME, REGISTRY

### Community 466 - "sanctioned"
Cohesion: 0.20
Nodes (9): floor, releases, sanctioned, stop, version, crd, issue, path (+1 more)

### Community 467 - "clusterhealth.yaml"
Cohesion: 0.20
Nodes (9): apiVersion, kind, app.kubernetes.io/managed-by, app.kubernetes.io/name, metadata, labels, name, spec (+1 more)

### Community 468 - "fathomctl-build"
Cohesion: 0.25
Nodes (8): cmds, desc, vars, sh, sh, fathomctl-build, FATHOMCTL_REVISION, FATHOMCTL_VERSION

### Community 469 - "runLs"
Cohesion: 0.31
Nodes (8): lsOptions, kindNamesForHelp(), parseKind(), TestParseKind_AcceptedSpellings(), emptyListMessage(), newLsCommand(), runLs(), selectorListOption()

### Community 470 - "VerifyReportBinding"
Cohesion: 0.40
Nodes (4): ReportRejection, TestVerifyReportBinding(), VerifyReportBinding(), VerifyReportIdentity()

### Community 471 - "build"
Cohesion: 0.33
Nodes (6): if, name, needs, permissions, runs-on, build

### Community 472 - "role.yaml"
Cohesion: 0.22
Nodes (8): apiVersion, kind, metadata, name, rules, apiGroups, resources, verbs

### Community 473 - "env"
Cohesion: 0.33
Nodes (6): BASE_REF, EVENT_NAME, PLAN_RESULT, SHARD_RESULT, SHARDS, env

### Community 474 - "plan"
Cohesion: 0.33
Nodes (6): plan, shards, name, outputs, permissions, runs-on

### Community 475 - "steps"
Cohesion: 0.47
Nodes (6): steps, id, name, run, uses, steps

### Community 476 - "time.Duration"
Cohesion: 0.04
Nodes (89): duration(), fakeClock, factory, globalOptions, kindDescriptor, lsRow, objectList, runOptions (+81 more)

### Community 479 - "steps"
Cohesion: 0.40
Nodes (5): name, permissions, runs-on, steps, crd-compat

### Community 480 - "steps"
Cohesion: 0.40
Nodes (5): name, permissions, runs-on, steps, generated

### Community 481 - "Authoring an Adapter Guide"
Cohesion: 0.42
Nodes (11): Absence Semantics (Required/Optional, MarkAbsent), Declarative Adapter Engine (MustEngine), Authoring an Adapter Guide, Version Detection and SupportedVersions Gating, Rationale: five shaping decisions (declarative-first epic), Addon Adapters Implementation Plan (v2), CRD API Versioning Standard, Per-addon Least-Privilege ServiceAccount Impersonation (+3 more)

### Community 482 - "reuse"
Cohesion: 0.40
Nodes (5): reuse, name, permissions, runs-on, steps

### Community 483 - "on"
Cohesion: 0.40
Nodes (5): on, pull_request, push, branches, branches

### Community 484 - "on"
Cohesion: 0.40
Nodes (5): on, pull_request, push, branches, branches

### Community 486 - "Opt-in preview qualification guide"
Cohesion: 0.40
Nodes (5): Component and repository checks, Opt-in preview qualification guide, Real-cluster scenarios, Release evidence, Repository checks

### Community 487 - "cmds"
Cohesion: 0.40
Nodes (5): cmd, if, cmds, desc, e2e:cluster:fathom

### Community 488 - "test-e2e"
Cohesion: 0.40
Nodes (5): defer, task, test-e2e, cmds, desc

### Community 489 - "fathomctl-dist"
Cohesion: 0.40
Nodes (5): cmds, desc, vars, fathomctl-dist, FATHOMCTL_DIST_DIR

### Community 490 - "repositories"
Cohesion: 0.40
Nodes (4): repositories, name, oci, url

### Community 495 - "Runtime add-on definitions (qualification preview)"
Cohesion: 0.50
Nodes (4): Changes, drain and rollback, Runtime add-on definitions (qualification preview), Stage 1: review and install prerequisites, Stage 2: capture live identity and opt in

### Community 496 - ".Update"
Cohesion: 0.13
Nodes (12): createAddonCheckWithStatusForObservability(), conflictOnceStatusClient, conflictOnceStatusWriter, countingStatusClient, countingStatusWriter, nodeCertHealthReportCount(), setNodeAgentDaemonSetStatus(), setNodeAgentDaemonSetStatusFull() (+4 more)

### Community 497 - "bundle-build"
Cohesion: 0.50
Nodes (4): cmds, deps, desc, bundle-build

### Community 498 - "config"
Cohesion: 0.50
Nodes (4): dnsDomain, dnsServer, localDns, config

### Community 499 - "pilot"
Cohesion: 0.50
Nodes (4): autoscaleEnabled, replicaCount, resources, pilot

### Community 500 - "alert_rules_gate_test.go"
Cohesion: 0.60
Nodes (4): bareStalenessThreshold(), TestDocumentedStalenessRuleMatchesSample(), TestSampleStalenessRuleIsCadenceRelative(), TestStalenessRuleStillCatchesNeverRan()

### Community 501 - "quorum-ratio-rollups/internal/controller/policy_validation_test.go"
Cohesion: 0.48
Nodes (5): badSelector(), checkWithPolicy(), TestValidateAddonCheckPolicy(), TestValidateAddonCheckPolicy_DeterministicOrder(), TestValidateAddonCheckPolicy_ThresholdKeys()

### Community 504 - "release.yml"
Cohesion: 0.20
Nodes (9): jobs, verify-public, name, on, push, tags, name, needs (+1 more)

### Community 505 - "bundle-push"
Cohesion: 0.67
Nodes (3): cmds, desc, bundle-push

### Community 506 - "catalog-build"
Cohesion: 0.67
Nodes (3): cmds, desc, catalog-build

### Community 507 - "catalog-push"
Cohesion: 0.67
Nodes (3): cmds, desc, catalog-push

### Community 508 - "clean"
Cohesion: 0.67
Nodes (3): cmds, desc, clean

### Community 509 - "crd-compat"
Cohesion: 0.67
Nodes (3): cmds, desc, crd-compat

### Community 510 - "default"
Cohesion: 0.67
Nodes (3): cmds, desc, default

### Community 511 - "docker-build"
Cohesion: 0.67
Nodes (3): cmds, desc, docker-build

### Community 512 - "docker-buildx-push"
Cohesion: 0.67
Nodes (3): cmds, desc, docker-buildx-push

### Community 513 - "docker-push"
Cohesion: 0.67
Nodes (3): cmds, desc, docker-push

### Community 514 - "e2e:cluster:addons"
Cohesion: 0.67
Nodes (3): cmds, desc, e2e:cluster:addons

### Community 515 - "e2e:cluster:down"
Cohesion: 0.67
Nodes (3): cmds, desc, e2e:cluster:down

### Community 516 - "e2e:cluster:samples"
Cohesion: 0.67
Nodes (3): cmds, desc, e2e:cluster:samples

### Community 517 - "fmt"
Cohesion: 0.67
Nodes (3): cmds, desc, fmt

### Community 518 - "gen:addon-rbac"
Cohesion: 0.67
Nodes (3): cmds, desc, gen:addon-rbac

### Community 519 - "generate"
Cohesion: 0.67
Nodes (3): cmds, desc, generate

### Community 520 - "helm:sync"
Cohesion: 0.67
Nodes (3): cmds, desc, helm:sync

### Community 522 - "manifests"
Cohesion: 0.67
Nodes (3): cmds, desc, manifests

### Community 523 - "node-agent-build"
Cohesion: 0.67
Nodes (3): cmds, desc, node-agent-build

### Community 524 - "node-agent-docker-build"
Cohesion: 0.67
Nodes (3): cmds, desc, node-agent-docker-build

### Community 525 - "node-agent-docker-buildx-push"
Cohesion: 0.67
Nodes (3): cmds, desc, node-agent-docker-buildx-push

### Community 526 - "node-agent-docker-push"
Cohesion: 0.67
Nodes (3): cmds, desc, node-agent-docker-push

### Community 527 - "probe-build"
Cohesion: 0.67
Nodes (3): cmds, desc, probe-build

### Community 528 - "probe-docker-build"
Cohesion: 0.67
Nodes (3): cmds, desc, probe-docker-build

### Community 529 - "probe-docker-buildx-push"
Cohesion: 0.67
Nodes (3): cmds, desc, probe-docker-buildx-push

### Community 530 - "probe-docker-push"
Cohesion: 0.67
Nodes (3): cmds, desc, probe-docker-push

### Community 531 - "test"
Cohesion: 0.67
Nodes (3): test, cmds, desc

### Community 532 - "verify-alert-rules"
Cohesion: 0.67
Nodes (3): verify-alert-rules, cmds, desc

### Community 533 - "verify-generated"
Cohesion: 0.67
Nodes (3): verify-generated, cmds, desc

### Community 534 - "verify-version-lockstep"
Cohesion: 0.67
Nodes (3): verify-version-lockstep, cmds, desc

### Community 535 - "vet"
Cohesion: 0.67
Nodes (3): vet, cmds, desc

### Community 536 - "vuln"
Cohesion: 0.67
Nodes (3): vuln, cmds, desc

### Community 537 - "image"
Cohesion: 0.67
Nodes (3): pullPolicy, tag, image

### Community 538 - "webhook"
Cohesion: 0.67
Nodes (3): webhook, create, resources

### Community 540 - "SAUsername"
Cohesion: 0.67
Nodes (3): SAUsername(), TestClientForSetsImpersonationAndMemoizes(), TestSAUsername()

### Community 542 - "processor"
Cohesion: 0.33
Nodes (5): processor, ignoreFields, ignoreGroupVersions, render, kubernetesVersion

### Community 543 - "dco"
Cohesion: 0.40
Nodes (5): if, name, permissions, runs-on, dco

### Community 544 - "quality"
Cohesion: 0.40
Nodes (5): quality, name, permissions, runs-on, steps

### Community 545 - "version-lockstep"
Cohesion: 0.40
Nodes (5): version-lockstep, name, permissions, runs-on, steps

### Community 546 - "webhookEntry"
Cohesion: 0.40
Nodes (3): webhookEntry, appendEntry(), appendEntry()

### Community 547 - "Network policies"
Cohesion: 0.33
Nodes (5): Network policies, Node-agent DaemonSet (runtime-managed, always on), Operator (static, opt-in), Probe pods (deliberately no Fathom-shipped policy), The `metrics: enabled` label contract

### Community 548 - "prometheus-rule/kustomization.yaml"
Cohesion: 0.50
Nodes (3): apiVersion, kind, resources

### Community 549 - "Specification Quality Checklist: fathomctl Lifecycle Verbs"
Cohesion: 0.33
Nodes (5): Content Quality, Feature Readiness, Notes, Requirement Completeness, Specification Quality Checklist: fathomctl Lifecycle Verbs

### Community 550 - "Implementation Strategy"
Cohesion: 0.50
Nodes (4): If the #149 deadline gets tight, Implementation Strategy, Incremental Delivery, MVP — User Story 1 only (T001–T016)

### Community 551 - "Contract: fathomctl Lifecycle Verbs"
Cohesion: 0.33
Nodes (6): Contract: fathomctl Lifecycle Verbs, `fathomctl install`, `fathomctl status`, `fathomctl uninstall`, `fathomctl upgrade`, Shared flags (install, upgrade)

### Community 552 - "lint-fix"
Cohesion: 0.67
Nodes (3): cmds, desc, lint-fix

### Community 592 - "refuseUnknownKinds"
Cohesion: 0.83
Nodes (4): fathomResources(), refuseUnknownKinds(), R10. CLI version handling after promotion, Phase 2: Foundational (behaviour-neutral preparation, PR 1)

### Community 593 - "clusterHealthSelectsHealthCheck"
Cohesion: 0.50
Nodes (4): clusterHealthCoversNamespace(), clusterHealthSelectsHealthCheck(), TestClusterHealthCoversNamespace(), TestClusterHealthSelectsHealthCheck()

### Community 594 - "crd_kustomization_test.go"
Cohesion: 0.83
Nodes (3): crdKustomizationDrift(), TestCRDKustomizationDriftDetection(), TestCRDKustomizationListsEveryBase()

### Community 595 - "runLockstep"
Cohesion: 0.83
Nodes (3): runLockstep(), TestVersionLockstepDetectsDrift(), TestVersionLockstepInSync()

### Community 596 - "AddonDefinition"
Cohesion: 0.05
Nodes (33): AddonDefinitionStatus, DefinitionStatusCondition, drainReader, AddonDefinitionBindingReconciler, authorityFailure, bindingAuthority, conditionSpec, drainFixture (+25 more)

## Knowledge Gaps
- **54 isolated node(s):** `Engine`, `ConfigMapCheck`, `CRDCheck`, `CronJobCheck`, `ConfigMapCheck` (+49 more)
  These have ≤1 connection - possible missing edges or undocumented components. (Counts symbols only; 3374 node(s) total have ≤1 connection when file, concept and rationale nodes are included.)
- **112 thin communities (<3 nodes) omitted from report** — run `graphify query` to explore isolated nodes.

## Suggested Questions
_Questions this graph is uniquely positioned to answer:_

- **Why does `Fathom Documentation Index` connect `Fathom Documentation Index` to `Authoring an Adapter Guide`, `7. Load typed addon definitions under explicit administrator authority`, `Network policies`, `0001-addondefinition-crd.md`, `Research: fathomctl Lifecycle Verbs`, `Tasks: Node-agent metrics security`?**
  _High betweenness centrality (0.054) - this node is a cross-community bridge._
- **Are the 108 inferred relationships involving `assertHasOutcome()` (e.g. with `TestAnnotationStaleness_NamedLock()` and `TestAnnotationStaleness_NodeList()`) actually correct?**
  _`assertHasOutcome()` has 108 INFERRED edges - model-reasoned connections that need verification._
- **What connects `Engine`, `ConfigMapCheck`, `CRDCheck` to the rest of the system?**
  _54 weakly-connected nodes found - possible documentation gaps or missing edges._
- **Should `addoncheck_runtime_test.go` be split into smaller, more focused modules?**
  _Cohesion score 0.032009925558312655 - nodes in this community are weakly interconnected._
- **Why does `Fathom Architecture` connect `Fathom Documentation Index` to `NodeCertificateCheck`, `EnsureCompatible`, `DefaultOptions`, `newFakeClient`, `DNSCheck`, `runArgoCD`?**
  _High betweenness centrality (0.036) - this node is a cross-community bridge._
- **Should `quorum-ratio-rollups/cmd/probe/main_test.go` be split into smaller, more focused modules?**
  _Cohesion score 0.1126984126984127 - nodes in this community are weakly interconnected._
- **Why does `BuiltInAdapters()` connect `runArgoCD` to `Registry`, `Fathom Documentation Index`, `k8s.io/api/core/v1.Pod`, `NewMetricsServerEngine`, `app/run.go`, `BuildAdapterRegistry`, `main`, `k8s.io/apimachinery/pkg/apis/meta/v1/unstructured.Unstructured`, `kedaHealthyObjects`, `DefaultOptions`, `internal/adapter/coredns/adapter_test.go`, `newFakeClient`, `assertHasDetail`, `BuiltInAdapters`, `defaultControllers`, `NewExternalDNSEngine`, `internal/adapter/rbacgen/rbacgen.go`, `MustEngine`, `TestEnvoyGateway_HealthyAndNoGatewaysSkipped`, `.Run`, `DefinitionDNSLabel`, `Authoring an Adapter Guide`, `assertFamily`?**
  _High betweenness centrality (0.013) - this node is a cross-community bridge._