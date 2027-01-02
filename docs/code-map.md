<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Code Map

A tour of the repository for new contributors: what each module is responsible
for and the key entrypoints to start reading from. For the design rationale see
[architecture.md](architecture.md); for the CRD field reference see
[reference/api.md](reference/api.md).

## Top-level layout

| Path | Responsibility |
| --- | --- |
| `cmd/` | Binary entrypoints (`main.go` operator, `probe/` probe binary, `node-agent/` node-scoped agent for `NodeCertificateCheck` and `NodeHealthCheck`, `fathomctl/` CLI). |
| `api/v1/` | The stable check-kind CRD Go types and generated deepcopy. |
| `api/v1alpha1/` | The alpha runtime definition CRD Go types and generated deepcopy. |
| `internal/app/` | cobra/viper wiring, options, scheme, manager construction. |
| `internal/cli/` | The `fathomctl` command tree, client factory, kind table, and verdict normalisation. |
| `internal/controller/` | The six reconcilers. |
| `internal/adapter/` | Adapter registry and built-in adapters. |
| `internal/capability/` | The list of capabilities, which the roles are generated from. |
| `internal/probe/` | Probe-pod manifest builder and launcher. |
| `pkg/adapter/` | The public, in-process adapter contract. |
| `config/` | kustomize bases/overlays, RBAC, CRDs, OLM, samples. |
| `test/` | Ginkgo e2e suite and shared helpers. |
| `tools/` | Pinned tooling, launched via `go -C tools tool task …`. |
| `docs/` | This documentation set, the ADRs, and the generated API ref. |

## `cmd/` — entrypoints

- `cmd/main.go` — thin operator entrypoint. Builds the cobra root via
  `app.NewRootCommand().Execute()` and exits non-zero on error. All real logic
  is in `internal/app`.
- `cmd/probe/main.go` — the standalone probe binary. Parses `-mode`
  (`dns`/`tcp-connect`/`tcp-listen`), runs the check, writes a JSON result to
  `/dev/termination-log`, and exits. Built into the probe image
  (`Dockerfile.probe`, `scratch` base). Key funcs: `run`, `runDNS`,
  `runTCPConnect`, `runTCPListen`.
- `cmd/node-agent/main.go` — the node-local agent run by the
  `NodeCertificateCheck` and `NodeHealthCheck` DaemonSets, selected by
  `--mode certificates|health`. In certificates mode it scans host-mounted
  certificate paths,
  publishes one ConfigMap report per node, and exposes node-certificate metrics.
  Built into the dedicated node-agent image (`Dockerfile.node-agent`).
- `cmd/fathomctl/main.go` — thin CLI entrypoint. Imports the client auth
  plugins, calls `cli.NewRootCommand().Execute()`, exits 1 on error (kubectl
  convention). All real logic is in `internal/cli`. Ships as per-platform
  archives (`scripts/fathomctl-dist.sh`), not as an image.

## `api/v1/` and `api/v1alpha1/` — CRD types

`api/v1` defines the seven stable check kinds at `fathom.skaphos.io/v1`;
`api/v1alpha1` defines the two runtime definition kinds. One file per kind
(`addoncheck_types.go`, `dnscheck_types.go`, `healthcheck_types.go`,
`clusterhealth_types.go`, `healthreport_types.go`,
`nodecertificatecheck_types.go`, `nodehealthcheck_types.go`,
`addondefinition_types.go`, `addondefinitionbinding_types.go`), plus
`groupversion_info.go` (scheme registration) and the generated
`zz_generated.deepcopy.go` (**never hand-edit**).

Key types: `AddonCheckSpec/Status`, `HealthCheckSpec/Status`,
`ClusterHealthSpec/Status`, `NodeCertificateCheckSpec/Status`,
`HealthReportSpec`, and the `HealthReportResult` enum with its `Severity()`
ordering used by worst-case aggregation. The kubebuilder markers on these types
drive both the generated CRDs in `config/crd/bases/` and the field descriptions
in [reference/api.md](reference/api.md), so doc comments here are load-bearing.

## `internal/cli/` — the fathomctl command tree

The unit-testable seam between `cmd/fathomctl/main.go` and the Kubernetes
API, deliberately free of `internal/app`, `internal/adapter`, and
`internal/controller` so the client binary links only the API types.

- `root.go` — `NewRootCommand`, the global flags (`--kubeconfig`,
  `--context`, `-n`, `-A`, `-o`, `--request-timeout`), and verb registration.
- `client.go` — `factory`: kubeconfig discovery via `clientcmd`, a cache-less
  controller-runtime client over the Fathom scheme, namespace resolution, and
  the injectable seams (loader, client constructor, stdin, terminal check,
  poll interval) the tests use instead of a cluster.
- `kinds.go` — the descriptor table: every kind's spellings and CLI alias,
  scope, whether it runs itself, `Snapshot`, `DefaultTimeout`, and
  `Sources` (how a derived kind resolves to executable checks).
- `snapshot.go` — one verdict normalisation per kind, shared by `ls`,
  `describe`, and `run --wait`.
- `output.go` — table writer, `json`/`yaml` encoding, the `kind: List`
  envelope, age/truncate helpers.
- `ls.go`, `describe.go`, `reports.go`, `run.go`, `wait.go`, `version.go` —
  one file per verb; `wait.go` is the `run --wait` poll loop.

## `internal/app/` — process plumbing

The unit-testable seam between `cmd/main.go` and controller-runtime.

- `root.go` — `NewRootCommand` builds the cobra command, registers flags
  (`RegisterFlags`), resolves options (`Load`), wires signal-aware context
  (`signalContext`), and calls `Run`.
- `options.go` — `Options`, `DefaultOptions`, the `bindings()` flag/viper table,
  `RegisterFlags`, `Load` (viper precedence), and `Validate`.
  `DefaultProbeImage`, `DefaultNodeAgentImage`, and `DefaultConfigPath` live
  here. See
  [reference/configuration.md](reference/configuration.md).
- `run.go` — `NewScheme` (registers client-go, fathom v1 and v1alpha1, and
  apiextensions/v1), `BuildManagerOptions` (Options → `ctrl.Options` + cert
  watchers), `DefaultControllers` (constructs the six reconcilers),
  `BuildAdapterRegistry` / `builtInAdapters` (registry assembly), and `Run`
  (starts the manager, gates `/readyz` on cache sync). `managerFactory` is a
  package var so tests can swap in a fake manager.

## `internal/controller/` — reconcilers

One reconciler per file; see [architecture.md](architecture.md#reconcilers) for
ownership and watch wiring. Each implements `Reconcile` and `SetupWithManager`.

| File | Type | Notes |
| --- | --- | --- |
| `addoncheck_controller.go` | `AddonCheckReconciler` | Dispatches to adapters, creates + prunes `HealthReport`s. |
| `dnscheck_controller.go` | `DNSCheckReconciler` | Runs one probe Pod per (target, resolver) pair in the check's namespace, folds the pair outcomes into one verdict, persists change-only `HealthReport`s. `dnscheck_plan.go` expands the pairs and budgets the run so the fan-out stays bounded. |
| `healthcheck_controller.go` | `HealthCheckReconciler` | Mirrors `AddonCheck`, `DNSCheck`, `NodeCertificateCheck`, and `NodeHealthCheck` status via `CheckTargetRef`; watches all four. |
| `clusterhealth_controller.go` | `ClusterHealthReconciler` | Worst-case roll-up of `HealthCheck.status`; watches `HealthCheck`. |
| `nodecertificatecheck_controller.go` | `NodeCertificateCheckReconciler` | Manages the node-agent DaemonSet and per-check namespaced report RBAC, and rolls up per-node certificate reports. Hosts the shared report-authenticity policy helper that both node-scoped kinds converge. |
| `nodehealthcheck_controller.go` | `NodeHealthCheckReconciler` | Manages the node-agent DaemonSet in health mode (granting hostNetwork/root only for the check types that need them), grades node conditions from the Node object, merges them with the agent reports, and rolls up per-node health. `nodehealthcheck_helpers.go` holds item resolution, condition grading, the fold, and the HealthReport builder. |
| `suite_test.go` | — | envtest bootstrap for the Ginkgo controller tests. |

`+kubebuilder:rbac` markers on the reconcilers are the source of the operator's
RBAC; regenerate with `task manifests` when they change. A marker with
`roleName=manager-<capability>` goes to the role of that capability, and one
without goes to the core role.

## `pkg/adapter/` — the adapter contract

The public, importable contract (see
[ADR-0001](adr/0001-in-process-adapter-contract.md) and
[architecture.md](architecture.md#the-in-process-adapter-contract)).

- `adapter.go` — the `Adapter` interface and its data types: `Capabilities`,
  `Family`, `Request`, `FamilyPolicy`, `Result`, `CheckResult`, `Outcome`,
  `TargetRef`.
- `version.go` — `ContractVersion` constant and `EnsureCompatible`, the SemVer
  handshake checked at registration.
- `doc.go` — package overview and an adapter-authoring example.

## `internal/adapter/` — registry and built-in adapters

- `registry/registry.go` — `Registry` keyed by add-on type. `New`, `Register`
  (runs `EnsureCompatible`, rejects nil/empty/conflicting adapters, idempotent
  re-registration), `Lookup` (`ErrNotFound`), `Capabilities`.
- `certmanager/`, `coredns/`, `nodelocaldns/`, `kubestatemetrics/`, and
  declarative definitions for `external-secrets`, `cilium`, `external-dns`,
  `metrics-server`, `envoy-gateway`, `istio`, `keda`, `vpa`, `descheduler`,
  `kured`, `argocd`, `azure-workload-identity`, `velero`, and
  `prometheus-operator` — built-in adapters. Each exposes or is wrapped by
  `New()` and implements the contract; families are listed in
  [architecture.md](architecture.md#built-in-adapters). The CoreDNS and
  node-local-dns (`dns_resolution`) and kube-state-metrics
  (`metrics_endpoint`) adapters are the ones that launch probe pods; each owns
  a `resolveProbeImage`.
- `crdutil/` — shared helper for adapters that verify an add-on's CRDs are
  installed and served.

## `internal/nodehealth/` — node-local health engine

The `NodeHealthCheck` twin of `internal/nodecert`, with the same discipline:
no Kubernetes client or controller-runtime dependencies, so the node-agent
binary stays small.

- `types.go` — the wire contract: `Item` (a resolved check the agent
  evaluates), `CheckResult`, `NodeReport`, the `Type*` string constants
  mirroring the API enum, and `WorstOutcome` (Skipped is informational, matching
  `api/v1.WorstResult`).
- `wire.go` — kind-qualified report ConfigMap names (`nodehealth-<check>-…`,
  so a `NodeHealthCheck` and a `NodeCertificateCheck` sharing a name never
  collide), JSON encoding for reports and items, and `VerifyReportBinding`,
  which applies nodecert's SEC-1 bindings through the shared
  `nodecert.VerifyReportIdentity`.
- `paths.go` — the headroom-path and CRI-socket allowlists (mirrored in the
  CRD CEL rules; a lockstep test enforces it) and `MountDirs`.
- `scan.go` — `Scan`: `statfs` headroom, kubelet `/healthz`, and the CRI
  socket dial, with injectable seams for tests. `NodeCondition` items are
  ignored here — the operator grades them.

## `internal/probe/` — probe-pod plumbing

Shared by adapters that run active in-cluster checks (see
[ADR-0003](adr/0003-probe-pod-model.md)).

- `pod.go` — `Pod(Request)` builds the hardened pod manifest; `Mode` constants
  (`ModeDNS`, `ModeTCPConnect`, `ModeTCPListen`); `Result` / `ParseResult`.
- `launcher.go` — `Launcher.Run` creates the pod, waits for terminal phase,
  parses the result, and always deletes the pod (best-effort, NotFound-tolerant).

## `config/` — manifests and packaging

kustomize is the source of truth for all deployable YAML.

| Subdir | Contents |
| --- | --- |
| `config/crd/bases/` | Generated CRDs (`task manifests`). |
| `config/rbac/` | The core: `role.yaml` is generated from the `+kubebuilder:rbac` markers; the rest is written by hand. |
| `config/rbac/capabilities/` | Generated: one directory of roles and bindings per capability, from the markers and the adapters' `RBACRules()`. |
| `config/manager/` | Operator Deployment base. |
| `config/default/` | Top-level kustomization composing the others. |
| `config/components/` | Opt-in overlays (e.g. Prometheus ServiceMonitor). |
| `config/network-policy/` | NetworkPolicy for metrics traffic. |
| `config/manifests/`, `config/scorecard/` | OLM bundle + scorecard scaffolding. |
| `config/samples/` | Example CRs for every Fathom kind, including AddonCheck samples for all built-in adapters. |

## `test/`

- `test/e2e/` — Ginkgo suites that run against a Kind cluster
  (`task test-e2e`), plus `fixtures/` (kind config, helmfile add-on stack).
- `test/utils/` — shared helpers used by the e2e suite.

Unit tests live next to their source as `*_test.go`; the controller suite uses
envtest (`task test`).

## Build and codegen

All workflows are wrapped as tasks (`go -C tools tool task --list`). The ones
that touch this documentation:

- `task docs:api-ref` — regenerates [reference/api.md](reference/api.md) from the
  `api/` doc comments (both group versions) via `crd-ref-docs` (config in
  `docs/.crd-ref-docs.yaml`).
- `task verify-generated` — re-runs all generators (manifests, deepcopy,
  helm:sync, docs:api-ref) and fails if anything drifted from what's committed.
