<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Fathom Architecture

This document describes how Fathom is put together: the custom resources it
reconciles, how their statuses flow into one another, what each controller
owns, and its extension surfaces (compiled adapters, runtime definitions and
probe pods). It is the design reference the repository previously pointed
at as `DESIGN.md`.

Architecturally significant decisions are recorded as ADRs and linked from the
relevant sections rather than restated here:

- [ADR-0001 — In-process adapter contract](adr/0001-in-process-adapter-contract.md)
- [ADR-0002 — HealthReport as a first-class CRD](adr/0002-healthreport-as-first-class-crd.md)
- [ADR-0003 — Probe-pod model](adr/0003-probe-pod-model.md)
- [ADR-0004 — HealthCheck as a thin wrapper](adr/0004-healthcheck-as-wrapper.md)

## What Fathom Is

Fathom is a Kubernetes operator (API group `fathom.skaphos.io`) that validates
the health of platform add-ons — cert-manager, CoreDNS, External Secrets
Operator, and others reachable through an adapter. It reconciles the custom
resources, runs adapter-defined checks against the cluster, persists the
results as history, and rolls those results up into a single cluster-wide
verdict that dashboards, alerting, and deployment gates can consume.

The operator binary is built from `cmd/main.go`, which constructs a cobra root
command in [`internal/app`](../internal/app) and runs it. A second, much
smaller binary (`cmd/probe`) ships as the probe image and is launched as
short-lived pods (see [Probe-pod model](#probe-pod-model)).

## What Fathom Is Not

- It is **not** a metrics/time-series system. Long-term trend storage is out of
  scope; `HealthReport` history is bounded per check (see
  [ADR-0002](adr/0002-healthreport-as-first-class-crd.md)).
- `ClusterHealth` is **not** derived from `HealthReport` history. It is derived
  *only* from `HealthCheck.status` (the `AGENTS.md` invariant; see
  [Aggregation chain](#the-aggregation--status-mirror-chain)).
- Built-in adapters are **not** out-of-process plugins, sidecars, or DaemonSets.
  They are compiled into the operator (see
  [ADR-0001](adr/0001-in-process-adapter-contract.md)). Runtime definitions
  supply typed coverage inside the same process.

## The CRD Model

The seven check kinds live in `api/v1`, the stable `fathom.skaphos.io/v1`; the
two runtime definition kinds live in `api/v1alpha1`. Both share the group. The
generated, field-level reference is in [reference/api.md](reference/api.md); this
section is the conceptual overview.

| Kind | File | Role | Executes checks? |
| --- | --- | --- | --- |
| `AddonCheck` | `api/v1/addoncheck_types.go` | Declares a check against one add-on; selects an adapter via `spec.addonType`. | Yes (via its adapter) |
| `AddonDefinition` | `api/v1alpha1/addondefinition_types.go` | Cluster-scoped typed coverage for one add-on identity and ordered families/checks. | No |
| `AddonDefinitionBinding` | `api/v1alpha1/addondefinitionbinding_types.go` | Namespaced authorization binding one definition UID to one dedicated reader ServiceAccount UID and target scope. | No |
| `NodeCertificateCheck` | `api/v1/nodecertificatecheck_types.go` | Declares an on-disk certificate-expiry scan; the operator runs it via a node-agent DaemonSet. | Yes (via the node-agent) |
| `NodeHealthCheck` | `api/v1/nodehealthcheck_types.go` | Declares node-local health assertions (filesystem headroom, node conditions, kubelet, container runtime); the operator runs the agent-side ones via the node-agent in health mode and grades node conditions itself. | Yes (via the node-agent + operator) |
| `DNSCheck` | `api/v1/dnscheck_types.go` | Declares that names resolve — or deliberately do not — from one or more vantage points; the operator runs it via short-lived probe Pods in the check's own namespace. See [DNS checks](guides/dns-checks.md). | Yes (via probe Pods) |
| `HealthCheck` | `api/v1/healthcheck_types.go` | Thin wrapper that mirrors a specialized check's status into a uniform shape. | No |
| `ClusterHealth` | `api/v1/clusterhealth_types.go` | Aggregates selected `HealthCheck` statuses into one worst-case result. | No |
| `HealthReport` | `api/v1/healthreport_types.go` | Immutable, first-class history record of one check run. | n/a |

`AddonCheck`, `NodeCertificateCheck`, `NodeHealthCheck`, and `DNSCheck` are the
kinds that drive work — `AddonCheck` in-process via an adapter,
`NodeCertificateCheck` and `NodeHealthCheck` on each node via the node-agent
DaemonSet, and `DNSCheck` from short-lived probe Pods in
the check's own namespace. `HealthCheck` and `ClusterHealth` are
projection/aggregation layers; `HealthReport` is the audit trail.

Runtime definitions are an opt-in extension of `AddonCheck` dispatch, as
decided in [ADR-0007](adr/0007-runtime-addon-definition-loading.md). Built-ins stay
compiled and their names remain reserved; a canonical name collision blocks
both candidates until an administrator explicitly resolves it. Definition and
binding controllers maintain eligibility and status; runtime compilation
creates immutable revision snapshots in `internal/adapter/declarative`, with
bounded scheduling and transport in `internal/adapter/runtime`.
`internal/adapter/impersonation` gives the evaluator only the dedicated reader
identity. The manager's own Lease gates admission and publication; an uncached
authority read validates the definition, binding and ServiceAccount again
before publishing. The [operations guide](guides/addon-definitions.md)
describes installation and rollback. Runtime release qualification is pending,
including the separate #256 contract decision.

Before controllers start, opt-in loading reserves built-in names and uses bounded
uncached exact-name GETs to establish provisional UID/generation claims for stored
definitions; nonconflicting names are released. Matching UID and generation at
terminal reconciliation plus direct observation clears provisional claims, while
API errors hold only the affected identity and retries recover. This is not a
permanent inventory reservation or an atomic revocation guarantee; default-off
behavior is unchanged.

`DNSCheck` is the one kind whose workloads carry an `ownerReference`. Its probe
Pods run in the *check's* namespace — which is what makes a check author's reach
exactly their existing reach, and puts the query under that namespace's own
NetworkPolicy — and a namespaced owner must share its dependent's namespace.
Adapter probe Pods also run in the check's own namespace by default, but they
carry no `ownerReference` and rely on the label-based orphan sweep instead.

### Result severity

Every result uses the `HealthReportResult` enum (`Pass`, `Warn`, `Fail`,
`Error`, `Skipped`, `Unknown`). Worst-case aggregation uses the ordering encoded
in `HealthReportResult.Severity()` (`api/v1/healthreport_types.go`):

```
Pass(1) < Skipped(2) < Warn(3) < Unknown(4) < Fail(5) < Error(6)
```

`Unknown` sits above `Warn` but below `Fail`: a known `Fail` is more actionable
than an `Unknown`, so when both appear in a set the aggregate reports `Fail`.
Empty/unrecognized values return severity `0`, meaning "exclude from worst-case
aggregation" (e.g. a `HealthCheck` not yet reconciled).

## The Aggregation / Status-Mirror Chain

Status flows in one direction:

```
AddonCheck.status ───────────┐
DNSCheck.status ─────────────┼──▶ HealthCheck.status ───▶ ClusterHealth.status
NodeCertificateCheck.status ─┘    (normalized snapshot)     (worst-case roll-up)
              │
              └── creates HealthReport history (not read by the chain)
```

ASCII view of the reconcile flow:

```
                         +---------------------------------+
  user applies           | specialized-check reconciler   |
  specialized check ───▶ | - adapter, DNS probe, or agent |
                         | - write status and history      |───▶ HealthReport history
                         +----------------+----------------+
                                        │ status change
                          watch re-enqueues wrappers
                                        ▼
                         +---------------------------------+
                         | HealthCheckReconciler           |
                         | - typed Get of referenced check |
                         | - normalize result/evidence     |
                         |   into HealthCheck.status        |
                         +----------------+----------------+
                                        │ status change
                          watch re-enqueues aggregates
                                        ▼
                         +-----------------------------+
                         |   ClusterHealthReconciler   |
                         | - List HealthChecks by      |
                         |   spec.selector (same ns)   |
                         | - worst-case Result + summary|
                         |   of children                |
                         +-----------------------------+
```

The key invariant: `ClusterHealthReconciler` deliberately never imports or reads
`HealthReport`. Its only input is `HealthCheck.Status`, which the
`HealthCheckReconciler` maintains. This keeps `ClusterHealth`'s external contract
stable regardless of how history is stored (see
[ADR-0004](adr/0004-healthcheck-as-wrapper.md) and the comment block on
`ClusterHealthReconciler` in `internal/controller/clusterhealth_controller.go`).

## Reconcilers

All reconcilers live in `internal/controller` and are registered with the
manager in `internal/app/run.go` (`DefaultControllers`). Each writes only its
own resource's `status` subresource and uses a `DeepEqual` no-op guard so a
reconcile with no status change issues no API write. The operational
condition/reason tables are in
[reference/status-conditions.md](reference/status-conditions.md); this section
focuses on controller ownership and data flow.

### AddonCheckReconciler

`internal/controller/addoncheck_controller.go`

- **Owns / produces:** `AddonCheck.status`; creates `HealthReport` objects
  (labelled with the check's kind, name and UID, not owner-referenced: a
  deleted check's reports are kept for the retention window, ADR 0010).
- **Watches:** `AddonCheck` only (`For(&AddonCheck{})`).
- **Adapter dispatch:** resolves the adapter for `spec.addonType` from the
  in-process registry. If it is missing or lookup fails, it records a
  `Ready=False` condition (`MissingAdapter` / `AdapterLookupFailed`) and does
  not run.
- **Scoped client (least privilege):** the adapter's `Request.Client`
  impersonates the addon's own ServiceAccount (`fathom-addon-<addonType>`,
  resolved by the `fathom.skaphos.io/addon` label), so an adapter reads exactly
  and only what it declares — the operator ServiceAccount holds no addon reads,
  just `impersonate` on those ServiceAccounts. The client is direct/uncached
  because impersonation is an API-server feature the manager cache does not
  honor. A missing addon ServiceAccount surfaces as an adapter-level `Error`
  rather than a fall-back to broader access. See
  [Adapter RBAC](reference/rbac.md).
- **Run trigger:** an adapter run happens when the adapter is ready **and** the
  check is first observed (`status.lastRunTime == nil`), the observed generation
  changed, `spec.interval` has elapsed, or the `fathom.skaphos.io/run-now`
  annotation carries a fresh non-empty value.
- **Timeout:** bounded by `spec.timeout` if set and positive, else a built-in
  default of `30s` (`defaultAddonCheckTimeout`). The run executes under a
  `context.WithTimeout`.
- **Report size:** every controller keeps its reports under 512 KiB through one
  function (`internal/controller/healthreport_size.go`), which records what it left
  out in `spec.truncation`. The verdict and status are computed from all results
  before that.
- **History retention:** after creating a `HealthReport`, it prunes the oldest
  reports for this `AddonCheck` down to `spec.historyLimit` (default `10`,
  minimum `1`). Reports are located by the labels
  `fathom.skaphos.io/source-kind=AddonCheck` and
  `fathom.skaphos.io/source-name=<name>`. Prune failures are logged, not
  returned — the user-facing write already succeeded and the next reconcile
  retries.
- **Status written:** `observedGeneration`, the `Accepted` / `Ready`
  conditions, `lastRunTime`, `lastResult`, `lastReportName`.

The aggregate `HealthReport.spec.result` is the worst-case over the adapter's
per-check outcomes (`aggregateHealthReportResult`); a run that errors at the
adapter level is forced to `Error`.

### HealthCheckReconciler

`internal/controller/healthcheck_controller.go`

- **Owns / produces:** `HealthCheck.status` only. It creates nothing.
- **Watches:** `HealthCheck` (`For`) plus typed `AddonCheck`, `DNSCheck`,
  `NodeCertificateCheck`, and `NodeHealthCheck` watches from the
  target-handler registry. A shared
  mapper enqueues only wrappers whose normalized API version, kind, effective
  namespace, and name exactly match the source. A
  `ResourceVersionChangedPredicate` filters no-op events.
- **Behavior:** mirrors the referenced check's status into the uniform
  `HealthCheck.status` shape (`result`, `summary`, `sourceObservedAt`,
  `lastReportName`, `sourceInterval`). An empty `checkRef.apiVersion` defaults
  to `fathom.skaphos.io/v1`, the only value the CRD schema admits; the
  controller still answers `Ready=False / UnsupportedAPIVersion` for anything
  else as defence in depth. Supported kinds are `AddonCheck`,
  `DNSCheck`, `NodeCertificateCheck`, and `NodeHealthCheck`; any other kind yields
  `Ready=False / UnsupportedKind`. Missing targets clear the snapshot with
  `TargetNotFound`; transient lookup failures preserve it with
  `TargetLookupFailed` and return the error for retry. An omitted
  `checkRef.namespace` uses the `HealthCheck` namespace; an explicit namespace
  is honored.
### ClusterHealthReconciler

`internal/controller/clusterhealth_controller.go`

- **Owns / produces:** `ClusterHealth.status` only.
- **Watches:** `ClusterHealth` (`For`) **and** `HealthCheck` (`Watches` with
  `clusterHealthsForHealthCheck`), so a member's status change re-enqueues every
  `ClusterHealth` whose selector matches it.
- **Selection:** `ClusterHealth` is cluster-scoped; it lists `HealthCheck`s
  matching `spec.selector` (nil/empty selector matches all) under namespace
  precedence: `spec.namespaces` allowlist (definitive when set) → else
  `spec.excludedNamespaces` denylist → else open (all namespaces).
- **Aggregation:** worst-case `Result` over children with a non-empty
  `Status.Result`; a deterministic `children` summary sorted by namespace,
  then name;
  `matchedCount`; and `observedAt` set to the latest child `SourceObservedAt`
  (input freshness, not wall-clock — wall-clock would defeat the no-op guard).

### NodeCertificateCheckReconciler

`internal/controller/nodecertificatecheck_controller.go`

- **Owns / produces:** the node-agent `DaemonSet`, a per-check `ServiceAccount`,
  report-access `Role` and `RoleBinding`s, and `NetworkPolicy` (listener-port
  ingress and TCP 443/6443
  egress by destination port — see
  [Network policies](reference/network-policies.md));
  the per-check report Role grants ConfigMap `create` separately and
  name-scoped `get`/`update` for current agent reports. The shared
  report-authenticity `ValidatingAdmissionPolicy` remains a runtime singleton.
  The reconciler also creates `HealthReport` objects and writes
  `NodeCertificateCheck.status`. The agent objects live in the check's
  namespace and are owner-referenced for cascading garbage collection;
  reports are not, so they outlive the check for the retention window.
- **Watches:** `NodeCertificateCheck` (`For`), the owned `DaemonSet` /
  `ServiceAccount` / `Role` / `RoleBinding` / `NetworkPolicy` (`Owns`), and per-node
  report `ConfigMap`s by label (`Watches`), so a fresh node report triggers a
  roll-up.
- **Execution model:** unlike the in-process adapters, on-disk certificate
  scanning must run **on each node**. The reconciler provisions a hardened,
  read-only node-agent `DaemonSet` (`cmd/node-agent`, its own dedicated image —
  see below). Each agent scans the configured certificate paths over read-only
  `hostPath` mounts and publishes a per-node report `ConfigMap`
  (`<check>-<node>`, labelled `source-kind=NodeCertificateCheck`). The operator
  reads those ConfigMaps, rolls them into one `HealthReport` (one check per
  `(node, certificate)`, worst-case aggregate), and mirrors the result into
  `status` (`lastResult`, `lastReportName`, `reportingNodes`/`desiredNodes`).
- **Thresholds:** a certificate within `spec.criticalDays` (default `7`) of
  expiry — or already expired — is `Fail`; within `spec.warnDays` (default `30`)
  is `Warn`. The operator projects the earliest known expiry from accepted,
  in-scope reports as `fathom_node_certificate_expiry_days`, keyed by
  namespace, check, and node. The agent listener serves `/healthz`; `/metrics`
  returns 404.
- **No pause field** (#262): stopping the scan means deleting the check. The
  agent `DaemonSet`, its RBAC and its `NetworkPolicy` are owner-referenced
  and removed with it.

### NodeHealthCheckReconciler

`internal/controller/nodehealthcheck_controller.go`

- **Owns / produces:** the same object shapes as `NodeCertificateCheckReconciler`
  — a node-agent `DaemonSet` (`<check>-node-health-agent`), a per-check
  `ServiceAccount`, report-access `Role` and `RoleBinding`s, and
  `NetworkPolicy` — plus `HealthReport`
  objects and `NodeHealthCheck.status`. It converges the same runtime singleton,
  the report-authenticity `ValidatingAdmissionPolicy`, through shared helpers
  rather than a second copy. Each per-check Role grants ConfigMap `create`
  separately and `get`/`update` only on canonical reports for current,
  nonterminating owned pods. The policy requires the exact ServiceAccount
  derived from immutable source labels and a matching node-bound token claim,
  while allowing
  owner-reference-only adoption and legitimate same-node report refresh.
- **Watches:** `NodeHealthCheck` (`For`), the owned objects (`Owns`), and
  per-node report `ConfigMap`s by label (`source-kind=NodeHealthCheck`).
- **Execution model:** the agent runs `cmd/node-agent --mode health` with the
  resolved check items in its arguments. `DiskHeadroom` / `InodeHeadroom` are a
  `statfs` over a read-only `hostPath` mount; `KubeletHealthz` probes
  `127.0.0.1:10248/healthz` and therefore needs `hostNetwork`;
  `ContainerRuntime` dials the CRI socket (mounted as `hostPath` type `Socket`)
  and therefore runs as root. **Each privilege is granted only when an item of
  that type is present** and reported on the `AgentPrivileged` condition.
  `NodeCondition` is graded by the **operator** from the Node object, read one
  node at a time through the uncached API reader (`get` only — no informer, no
  `list`/`watch`), so the agent never carries a Node grant.
- **Roll-up:** per node, the agent report is merged with the graded conditions
  and folded to one outcome; nodes fold into the check verdict via the shared
  `WorstResult`. `status.nodeResults` (capped at 100, folded before the cap)
  and `status.summary` name the worst node and check.
  If report-authenticity admission cannot be provisioned, reconciliation stops
  before agent provisioning or report collection with
  `Ready=False / AdmissionPolicyProvisioningFailed` and
  `ReportsAuthentic=Unknown / EnforcementUnavailable`; other failures before
  collection use `ReportsAuthentic=Unknown / ReportsNotCollected`. The last complete
  verdict and time remain frozen. API errors while evaluating reports, Pods,
  Nodes, or HealthReports produce `Ready=False / EvaluationFailed` and
  `CoverageComplete=Unknown / EvaluationFailed`, while historical roll-up
  fields remain unchanged and `AgentReady` is left unchanged.
- **Metrics projection:** accepted, fresh reports for expected nodes populate
  the node-health result and filesystem gauges in the operator registry.
  Reconciliation first removes only this check's detail series, then rebuilds
  them from the accepted subset. A partial fleet therefore yields partial
  detail metrics while the last complete aggregate status and history remain
  frozen; deletion, rejection, or removal withdraws obsolete series.
- **Correctness properties** (written against the v0.5.0 review findings, not
  inherited): provisioning failures persist `Ready=False` (COR-2), an
  incomplete window freezes the verdict (COR-3), coverage is per node identity
  (COR-4), and report freshness follows the agent's **capped** cadence rather
  than `spec.interval` — one full agent cycle, `min(interval, 5m)` plus three
  effective timeouts plus a 30s latency allowance, measured from the API
  server's write of the report — so a 24h interval never accepts a 24h-old
  measurement (#270).
- **Rejected specs:** before deleting the previous DaemonSet, the reconciler
  empties its scoped report Role. A failure in either step reports
  `Ready=False / AgentRevocationFailed`; the earlier agent may remain running.
- **No pause field** (#262): stopping the check means deleting it.

### Requeue / interval handling

`AddonCheckReconciler` and `NodeCertificateCheckReconciler` return
`RequeueAfter` based on their effective `spec.interval` (`5m` and `1h`
defaults). `AddonCheck` uses that cadence to re-run the adapter and refresh
`status.lastRunTime`; it creates a new `HealthReport` only for the first run or
an aggregate-result transition. `NodeCertificateCheck` uses the cadence to
refresh the rolled-up node-agent report, in addition to the ConfigMap-watch
events its agents generate.

`DNSCheckReconciler` decides each run from stored status: a reconcile launches
probe Pods only on first sight, a spec change, a fresh run-now value, or once
`spec.interval` has passed since `status.lastRunTime`, which records when the
previous run started. A reconcile that is not due requeues for the remainder,
so a restart resumes the schedule.

`NodeHealthCheckReconciler` deliberately requeues, refreshes
`status.lastRunTime`, and publishes its interval on the **capped agent
cadence**, `min(spec.interval, 5m)`, not on `spec.interval`: report freshness
is bounded by that cadence, a silently dead agent raises no watch event, so a
24h interval must not mean a daily look, and a healthy check must never read
as stale. `HealthReports` remain transition-only whatever the interval; a
`spec.interval` above `5m` has no further runtime effect.

`HealthCheckReconciler` and `ClusterHealthReconciler` are projection/
aggregation controllers with no timer; they are event-driven by spec edits and
cross-resource watches.

## The In-Process Adapter Contract

The adapter contract is defined in [`pkg/adapter`](../pkg/adapter) and is the
seam by which Fathom learns to check a new add-on. Adapters are compiled into
the operator; there is no out-of-process plugin boundary (see
[ADR-0001](adr/0001-in-process-adapter-contract.md)).

- **Interface (`pkg/adapter/adapter.go`):** an `Adapter` exposes `Name()`,
  `Version()`, `ContractVersion()`, `Capabilities()`, and
  `Run(ctx, Request) (Result, error)`. Implementations must be safe for
  concurrent use. The returned `error` is reserved for adapter-level failures;
  per-check problems are reported as `CheckResult` entries with `OutcomeFail` or
  `OutcomeError`.
- **Request:** carries a least-privilege controller-runtime `Client`, a logger,
  the driving `TargetRef`, the parsed per-family `Policy`, the run `Timeout`,
  and `ProbeImage` (the operator-level default probe image, added in contract
  `0.2.0`).
- **Result / CheckResult:** a `Result` is the aggregate of zero or more
  `CheckResult`s. Each `CheckResult` carries a `Family`, an `Outcome`, the
  observed `TargetRef`, a `Summary`, a string-keyed `Details` map, and timing.
- **Families:** adapter-defined check groupings keyed in `Request.Policy`. They
  are scoped to the declaring adapter; Fathom imposes no global namespace.

### Registry and version handshake

The in-process registry (`internal/adapter/registry/registry.go`) indexes
adapters by add-on type. `BuildAdapterRegistry` in `internal/app/run.go`
registers every built-in adapter at startup via `builtInAdapters()`.

At registration, `Registry.Register` calls
`adapter.EnsureCompatible(a.ContractVersion())` (`pkg/adapter/version.go`). The
host contract version is the constant `adapter.ContractVersion` (currently
`1.1.0`). Compatibility rules:

- `>= 1.0.0`: same major version, and the adapter's minor must not exceed the
  host's (a newer-minor adapter may rely on contract surface the host lacks).
- `0.x.y` (pre-stable): same major **and** same minor are required — a minor
  bump is treated as breaking.

An adapter that reports an incompatible contract version is rejected at
registration, so the operator fails fast at startup rather than at reconcile
time. Registration also rejects nil adapters and adapters advertising no add-on
types, and treats a fully-overlapping re-registration as an idempotent no-op.
Compatible older-minor adapters remain loadable, but feature-specific policy
validation can require a newer minor. In particular, the engine-reserved
`warnRatio` and `failRatio` keys require adapter contract 1.1.0 or newer; a
ratio-bearing policy for a 1.0 adapter is rejected before `Run`.

### Built-in adapters

Built-in adapters live under `internal/adapter/*`. Each declares one add-on type
and a set of families:

| Adapter (`addonType`) | Package | Families |
| --- | --- | --- |
| `cert-manager` | `internal/adapter/certmanager` | `system_health`, `issuer_health`, `certificate_health` |
| `coredns` | `internal/adapter/coredns` | `system_health`, `dns_resolution` |
| `node-local-dns` | `internal/adapter/nodelocaldns` | `system_health`, `dns_resolution` |
| `kube-state-metrics` | `internal/adapter/kubestatemetrics` | `system_health`, `metrics_endpoint` |
| `external-secrets` | `internal/adapter/declarative` (`externalsecrets.go`) | `system_health`, `secret_sync` |
| `cilium` | `internal/adapter/declarative` (`cilium.go`) | `control_plane_health`, `agent_health`, `crd_health` |
| `external-dns` | `internal/adapter/declarative` (`externaldns.go`) | `system_health`, `crd_health` |
| `metrics-server` | `internal/adapter/declarative` (`metricsserver.go`) | `system_health`, `api_availability` |
| `envoy-gateway` | `internal/adapter/declarative` (`envoygateway.go`) | `system_health`, `crd_health`, `gateway_status` |
| `istio` | `internal/adapter/declarative` (`istio.go`) | `system_health`, `ztunnel_health`, `istio_cni_health`, `crd_health` |
| `keda` | `internal/adapter/declarative` (`keda.go`) | `system_health`, `crd_health`, `scaling_health` |
| `vpa` | `internal/adapter/declarative` (`vpa.go`) | `system_health`, `crd_health`, `recommendation_health` |
| `descheduler` | `internal/adapter/declarative` (`descheduler.go`) | `system_health`, `policy_validity`, `last_run` |
| `kured` | `internal/adapter/declarative` (`kured.go`) | `system_health`, `reboot_state` |
| `argocd` | `internal/adapter/declarative` (`argocd.go`) | `system_health`, `sync_health` |
| `azure-workload-identity` | `internal/adapter/declarative` (`azureworkloadidentity.go`) | `system_health`, `webhook_wiring`, `projection_sanity` |
| `velero` | `internal/adapter/declarative` (`velero.go`) | `system_health`, `storage_health`, `backup_health` |
| `prometheus-operator` | `internal/adapter/declarative` (`prometheusoperator.go`) | `system_health`, `crd_health`, `instance_health` |

`internal/adapter/crdutil` is a shared helper used by the CRD-aware adapters to
confirm an add-on's CRDs are installed and served (this is why `NewScheme`
registers `apiextensions/v1`; see [Runtime shape](#runtime-shape)). Per-family
threshold keys are documented inline in each adapter and demonstrated in the
top-level `README.md` examples.

The `cilium` adapter differs from the others in how it treats a missing add-on:
when Cilium is not installed at all (the `cilium-operator` Deployment, the
`cilium` agent DaemonSet, and the core Cilium CRDs are all absent) it reports
`Skipped` (which rolls up green) rather than `Fail`, so a `cilium` AddonCheck
stays quiet on clusters that may or may not run Cilium. A workload that exists
but is unhealthy still reports `Fail`.

## Probe-Pod Model

Active in-cluster network checks (today: the CoreDNS and node-local-dns
`dns_resolution` families and kube-state-metrics' `metrics_endpoint`) do not run
inside the operator pod. Instead an adapter launches a single-shot, hardened
**probe pod** per check, in the check's own namespace by default, so the
resolver topology matches real workloads rather than the operator (see
[ADR-0003](adr/0003-probe-pod-model.md)).

- **Manifest builder (`internal/probe/pod.go`):** `Pod(Request)` builds the pod.
  The probe binary supports modes `dns`, `tcp-connect`, `tcp-listen`, and
  `http-get` (a bounded metrics scrape that can assert expected Prometheus
  metric families). The
  hardening profile is fixed: `AutomountServiceAccountToken=false`,
  `RunAsNonRoot` (UID `65532`), `ReadOnlyRootFilesystem`, drop **ALL**
  capabilities, no privilege escalation, `seccompProfile=RuntimeDefault`,
  `RestartPolicy=Never`, small CPU/memory requests and limits, and an
  `ActiveDeadlineSeconds` of `timeout + 5s`. Optional pod anti-affinity supports
  placing client/server probes on different nodes.
- **Launcher (`internal/probe/launcher.go`):** `Launcher.Run` creates the pod,
  polls it (default `500ms`) until it reaches a terminal phase, parses the JSON
  `Result` the probe wrote to its termination message, and always deletes the
  pod afterward (best-effort, even on context cancellation). It tolerates up to
  3 consecutive transient `NotFound` errors and promotes a previously-observed
  terminal result if the pod vanishes after completing (SKA-429).
- **Orphan sweeper (`internal/probe/sweeper.go`):** the launcher's delete is an
  in-process defer, so a probe pod orphans if the operator dies between pod
  create and cleanup — and the kubelet never garbage-collects terminated pods.
  `Sweeper` runs on the elected leader (once at startup, then hourly) and
  deletes probe pods — identified by the `fathom.skaphos.io/managed-by=fathom`
  and `fathom.skaphos.io/probe` labels — that are in a terminal phase and whose
  containers finished more than a 5-minute grace period ago. The grace is
  measured from container termination rather than pod creation: a probe with a
  long `spec.timeout` is already older than the grace period the moment it
  turns terminal, and sweeping on creation age could delete it out from under a
  launcher still polling for its result. Labels alone are not sufficient: because
  the operator holds cluster-wide pod `delete`, a pod must also match the
  immutable structural shape `Pod()` produces (`restartPolicy: Never`,
  `automountServiceAccountToken: false`, a single container named `probe`)
  before it is reaped. That prevents an actor who can patch labels — but not
  delete — from stamping the probe labels onto a victim pod and borrowing the
  operator's permission. It lists through the live API reader, never the
  manager cache, so no cluster-wide Pod informer is opened.
- **Probe binary (`cmd/probe/main.go`):** a tiny static binary that runs the
  requested mode, writes a JSON `{outcome, summary, details}` to
  `/dev/termination-log` (and stdout), and exits. It ships as the probe image
  built from `Dockerfile.probe` on `scratch`.

The probe image precedence chain (resolved per check by each probe-launching
adapter's `resolveProbeImage`) is: per-`AddonCheck` `probeImage` threshold → operator-level
`--probe-image` (`adapter.Request.ProbeImage`) → adapter-hardcoded fallback
(`ghcr.io/skaphos/fathom-probe:v0.7.0`). The operator default is <!-- x-release-please-version -->
`DefaultProbeImage` in `internal/app/options.go`.

## Runtime Shape

The manager is constructed in `internal/app/run.go`:

- **Scheme (`NewScheme`):** registers client-go's scheme, the Fathom `v1`
  and `v1alpha1` types, and `apiextensions/v1`. The last is required because the
  cert-manager and external-secrets adapters `Get` `CustomResourceDefinition`
  objects to verify an add-on's CRDs are installed; envtest auto-registers it
  but real clusters do not (SKA-422).
- **Manager options (`BuildManagerOptions`):** translates `Options` into
  `ctrl.Options` plus any cert watchers. Performs no cluster I/O, so it is
  unit-testable.
- **Metrics:** served by controller-runtime's metrics server. When
  `metrics.secure` is true (the default), the authn/authz filter
  (`filters.WithAuthenticationAndAuthorization`) is installed so scrapes require
  a valid token with RBAC. `Options.Validate` refuses to serve plaintext metrics
  on a cluster-routable port unless `metrics.allow_insecure` is set (SKA-287).
  Node certificate and health detail gauges are reconstructed here from
  accepted reports; node agents expose liveness but no metrics route.
- **Tracing:** optional OpenTelemetry spans around each reconcile and adapter
  run, exported via OTLP/gRPC (SKA-293). Off by default — `tracing.Init`
  installs a no-op provider when `tracing.enabled` is false, so the hot paths
  carry ~zero overhead. When enabled, a parent-based ratio sampler and a batch
  exporter are wired, and the provider is flushed with a bounded timeout on
  shutdown. See [reference/configuration.md](reference/configuration.md#tracing).
- **HTTP/2:** disabled by default to mitigate CVE-2023-44487 / CVE-2023-39325;
  re-enable with `--enable-http2`.
- **Leader election:** on by default (SKA-303); disable with
  `--leader-elect=false` for single-process local runs. The lease name is
  `leader_election_id` (default `2d3dbc4f.skaphos.io`).
- **Readiness:** `/readyz` is gated on informer cache sync (`readyzCheck`) so a
  not-yet-synced replica is not routed traffic during a rolling update;
  `/healthz` is a plain liveness ping.

The full configuration surface (flags, env vars, config file, defaults) is in
[reference/configuration.md](reference/configuration.md). The internal package
layout is in [code-map.md](code-map.md).

## Known Limitations

- **Compiled-in wrapper targets.** `HealthCheck` supports the four specialized
  resources in this release: `AddonCheck`, `DNSCheck`, `NodeCertificateCheck`,
  and `NodeHealthCheck`. It is not a runtime target-plugin API; other kinds
  are rejected with `Ready=False / UnsupportedKind`.
- **Cluster-wide wrapper selection.** `ClusterHealth` is cluster-scoped and
  selects `HealthCheck`s under the allowlist / denylist / open namespace filter
  (`spec.namespaces`, `spec.excludedNamespaces`). A selected `HealthCheck` can
  also mirror an explicit `checkRef.namespace`, so tenancy depends on who is
  allowed to create wrappers, the aggregate's namespace filter, and the
  operator's RBAC to read the referenced target.
