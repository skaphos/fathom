<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Status and Conditions Reference

This page explains the runtime status contract for Fathom's CRDs: which fields
are authoritative, what each condition means, and what an operator should check
next. The generated [API reference](api.md) is still the field-level schema
source; this page is the operational interpretation of those fields.

Implementation anchors:

- API types: `api/v1/*_types.go` (check kinds) and `api/v1alpha1/*_types.go` (runtime definition kinds)
- Reconcilers: `internal/controller/*_controller.go`
- Generated CRDs: `config/crd/bases/fathom.skaphos.io_*.yaml`

## How to Read Conditions

All Fathom status conditions follow Kubernetes `metav1.Condition` conventions.

| Field | How to use it |
| --- | --- |
| `type` | Stable category such as `Accepted`, `Ready`, or `AgentReady`. |
| `status` | `True` means that condition currently applies; `False` means it currently does not. |
| `reason` | Machine-readable cause within the condition type. Alerting and automation should key on this rather than free-form `message`. |
| `message` | Human-readable context. Validation failures and API errors appear here. At most 1,024 bytes; a longer one ends in `... (shortened)`. |
| `observedGeneration` | The `.metadata.generation` the controller evaluated when it wrote the condition. If it is lower than the object's current generation, the status is stale for the current spec. |
| `lastTransitionTime` | When the condition last changed status/reason/message. Use it for "stuck" diagnostics, not as the source check's observation time. |

Quick freshness check:

```sh
kubectl -n fathom-system get addoncheck cert-manager-system-health \
  -o jsonpath='{.metadata.generation}{" observed="}{.status.observedGeneration}{"\n"}'
```

If `observedGeneration` lags, the controller has not reconciled the latest spec
yet or failed before persisting status. Check the controller logs and reconcile
metrics.

## Result Fields

Fathom uses one result vocabulary everywhere:

```
Pass < Skipped < Warn < Unknown < Fail < Error
```

`Skipped` is non-fatal and rolls up green. Empty results are not included in
worst-case aggregation.

| Resource | Current verdict field | Freshness field | Detail/history field |
| --- | --- | --- | --- |
| `AddonCheck` | `status.lastResult` | `status.lastRunTime` | `status.lastReportName` |
| `HealthCheck` | `status.result` | `status.sourceObservedAt` | `status.lastReportName` |
| `ClusterHealth` | `status.result` | `status.observedAt` | `status.children` |
| `NodeCertificateCheck` | `status.lastResult` | `status.lastRunTime` | `status.lastReportName` |
| `NodeHealthCheck` | `status.lastResult` | `status.lastRunTime` | `status.lastReportName`, `status.nodeResults` |
| `HealthReport` | `spec.result` | `spec.observedAt` | `spec.checks` |

`ClusterHealth.status.observedAt` is the newest input observation time from its
selected `HealthCheck`s, not wall-clock time. It intentionally does not read
`HealthReport` history.

## On-demand runs

Every executable kind (`AddonCheck`, `DNSCheck`, `NodeCertificateCheck`,
`NodeHealthCheck`) honours the same on-demand trigger. Write a fresh, non-empty value to the
`fathom.skaphos.io/run-now` annotation and the controller runs the check
regardless of `spec.interval`; when that run completes it records the value in
`status.lastRunTrigger`. The rules are identical across kinds:

- A value that differs from `status.lastRunTrigger` forces a run. The same
  value never fires twice, so write a timestamp or nonce each time, not a
  constant (`fathomctl run` writes a UTC timestamp plus a random suffix).
- The consumed value is written in the same status update as the run's
  verdict, so `status.lastRunTrigger == <value>` means "that run finished".
  `fathomctl run --wait` and automation should match on it rather than on
  `lastRunTime` moving.
- A run answers only the value it saw when it started. A value written while a
  run is in progress stays due and gets its own run.
- An `AddonCheck` backed by a runtime `AddonDefinition` runs from a queue. The
  value stays pending while the run is queued. It also stays pending when an
  attempt fails or is refused: `status.latestAttemptReason` and `Ready=False`
  say why, `lastResult` keeps the previous verdict, and the operator retries
  with backoff. An operator restart does not lose the request.
- A run with no annotation, or with the already-consumed value, never clears
  `status.lastRunTrigger`; re-applying a spent value does nothing, and
  removing the annotation after consumption is not itself a change (for
  `NodeCertificateCheck` it does not roll the agents).
- A value longer than 253 characters, the bound on `status.lastRunTrigger`,
  is ignored rather than recorded: recording it would make every status
  update fail validation. No supported writer produces one.
- `NodeCertificateCheck` and `NodeHealthCheck` complete the trigger
  differently from the other two: the operator stamps the value onto the
  node-agent DaemonSet's pod
  template, which restarts every agent, each agent scans on start and
  reports the value it started with, and the operator records the value only
  once every desired node's fresh report carries it. Until then the previous
  verdict and `lastRunTrigger` are retained. Budget one agent pod restart per
  node for a forced scan.
- Derived kinds (`HealthCheck`, `ClusterHealth`) ignore the annotation. To
  re-check them, trigger their sources; `fathomctl run` does that for you.

```sh
kubectl -n fathom-system annotate dnscheck cluster-dns \
  fathom.skaphos.io/run-now="$(date -u +%Y-%m-%dT%H:%M:%SZ)" --overwrite
kubectl -n fathom-system get dnscheck cluster-dns \
  -o jsonpath='{.status.lastRunTrigger}{"\n"}'
```

## AddonCheck

`AddonCheck` is a sensor. It resolves the adapter named by `spec.addonType`,
validates the policy for that adapter, runs on create/generation change,
`spec.interval`, or a fresh `fathom.skaphos.io/run-now` annotation, and writes a
`HealthReport` on the first run or when the aggregate result changes.

Status fields to start with:

- `status.lastResult` - worst-case result from the most recent adapter run.
- `status.lastRunTime` - when the most recent adapter result was observed.
- `status.lastReportName` - latest retained `HealthReport` for the current
  result transition.
- `status.absent` - count of checks that reported an absent target marker.
- `status.detectedVersion` - add-on version detected by adapters that support
  version detection. At most 256 bytes; a longer one ends in `... (shortened)`.
- `status.lastRunTrigger` - last consumed non-empty `run-now` annotation value
  (see [On-demand runs](#on-demand-runs)).

| Condition | Status / reason | Meaning | Operator action |
| --- | --- | --- | --- |
| `Accepted` | `True / SpecAccepted` | The controller accepted the spec/policy it could validate. This does not prove the add-on is healthy. | Continue to `Ready` and `lastResult`. |
| `Accepted` | `False / InvalidPolicy` | A policy family name or label selector is invalid for the selected adapter. No adapter run occurs. | Fix `spec.policy`; the message lists deterministic validation errors. |
| `Ready` | `True / RunCompleted` | The adapter ran and status reflects the run. | Inspect `lastResult` and the referenced `HealthReport`. |
| `Ready` | `True / AdapterResolved` | The adapter and policy are valid, but this reconcile did not need to execute a run. | Check `lastRunTime` against `spec.interval` if freshness is in question. |
| `Ready` | `False / InvalidPolicy` | Policy validation failed. Also see `Accepted=False`. | Fix `spec.policy`. |
| `Ready` | `False / MissingAdapter` | No registry is configured or `spec.addonType` does not match a built-in adapter. | Check `spec.addonType`; valid values are listed in [Add-on checks](../guides/addon-checks.md). |
| `Ready` | `False / AdapterLookupFailed` | Adapter lookup failed for a reason other than "not found". | Inspect operator logs; this points to startup/registry wiring. |
| `Ready` | `False / AdapterRunFailed` | The adapter could not complete the run. The check result is `Error`. | Read the condition message and operator logs; verify adapter RBAC in [rbac.md](rbac.md). |
There is no `Paused` condition and no `spec.paused`: stopping a check means
deleting it (#262); its `HealthReport`s are kept for the retention window
([Report retention](configuration.md#report-retention)).

Force an immediate run:

```sh
kubectl -n fathom-system annotate addoncheck cert-manager-system-health \
  fathom.skaphos.io/run-now="$(date -Iseconds)" --overwrite
```

## HealthCheck

`HealthCheck` is a projection layer. It mirrors one `AddonCheck`, `DNSCheck`,
`NodeCertificateCheck`, or `NodeHealthCheck` into a uniform status shape for
`ClusterHealth`.
`spec.checkRef` is immutable — retargeting a wrapper would silently repoint its
mirrored status snapshot at a different check, so replace the wrapper instead.

Status fields to start with:

- `status.result` - mirrored specialized-check `status.lastResult`.
- `status.summary` - derived from the wrapped check's `Ready` condition.
- `status.sourceObservedAt` - mirrored specialized-check `status.lastRunTime`.
- `status.lastReportName` - mirrored specialized-check
  `status.lastReportName`.

| Condition | Status / reason | Meaning | Operator action |
| --- | --- | --- | --- |
| `Accepted` | `True / SpecAccepted` | The wrapper spec was accepted for reconciliation. | Continue to `Ready`. |
| `Ready` | `True / TargetMirrored` | The referenced specialized check was read and mirrored. | Check `status.result` and `sourceObservedAt`. |
| `Ready` | `False / UnsupportedAPIVersion` | A nonempty `spec.checkRef.apiVersion` is not the current `fathom.skaphos.io/v1` contract. Mirrored fields are cleared without reading a target. | Replace the immutable wrapper with the current API version, or omit `apiVersion` to use the current default. |
| `Ready` | `False / UnsupportedKind` | `spec.checkRef.kind` is not `AddonCheck`, `DNSCheck`, `NodeCertificateCheck`, or `NodeHealthCheck`. Mirrored fields are cleared. | Replace the immutable wrapper with one of the supported kinds. |
| `Ready` | `False / TargetNotFound` | The referenced target does not exist in the wrapper namespace, or in explicit `checkRef.namespace`. Mirrored fields are cleared. | Create the target, or replace the wrapper if the immutable reference is wrong. |
| `Ready` | `False / TargetLookupFailed` | Reading a supported target failed with a transient API error. The last readable mirrored snapshot is preserved and the controller returns the error for retry. | Check controller logs, API-server availability, and RBAC; do not treat the retained snapshot as new evidence. |
There is no `Paused` condition and no `spec.paused`: stopping a check means
deleting it (#262); its `HealthReport`s are kept for the retention window
([Report retention](configuration.md#report-retention)).

Namespace contract: `ClusterHealth` is cluster-scoped and selects `HealthCheck`
wrappers under the allowlist / denylist / open filter (`spec.namespaces`,
`spec.excludedNamespaces`). A wrapper may mirror a supported specialized check
in another namespace with `spec.checkRef.namespace`, so control who can create
wrappers and how the aggregate filters namespaces.

## ClusterHealth

`ClusterHealth` aggregates `HealthCheck.status` under the allowlist /
denylist / open namespace filter (`spec.namespaces` is definitive when set;
otherwise `spec.excludedNamespaces`; otherwise all namespaces). It never reads
`AddonCheck` directly and never reads `HealthReport` history.

Status fields to start with:

- `status.result` - worst-case result across selected children with non-empty
  results.
- `status.matchedCount` - number of selected `HealthCheck` objects.
- `status.children` - deterministic summary of selected children, sorted by
  namespace, then name.
- `status.observedAt` - newest `sourceObservedAt` among selected children.

| Condition | Status / reason | Meaning | Operator action |
| --- | --- | --- | --- |
| `Accepted` | `True / SpecAccepted` | The aggregate spec was accepted for reconciliation. | Continue to `Ready`. |
| `Ready` | `True / Aggregated` | Selected `HealthCheck`s were listed and aggregated. | Read `result`, `matchedCount`, and `children`. |
| `Ready` | `False / InvalidSelector` | `spec.selector` could not be parsed. Aggregate fields are cleared. | Fix the label selector. |
| `Ready` | `False / ListFailed` | The controller could not list selected `HealthCheck`s. Aggregate fields are cleared. | Check controller RBAC and API-server errors in logs. |

An empty or omitted selector matches all `HealthCheck`s in the `ClusterHealth`
namespace. If `matchedCount=0`, the result is empty because no child results are
available to aggregate.

## NodeCertificateCheck

`NodeCertificateCheck` manages a node-agent DaemonSet and rolls fresh per-node
reports into a `HealthReport`. A `HealthCheck` can project that status into
`ClusterHealth`.

The shared report-authenticity admission policy makes the managed-by,
source-kind, and source-name labels and the node-name annotation immutable on
update. It accepts report content only from the exact ServiceAccount derived
from those source labels and requires the writer's node-bound token claim to
match the node annotation. Owner-reference-only adoption by the operator and
legitimate same-node report refresh remain allowed.

Status fields to start with:

- `status.lastResult` - worst-case result across complete, fresh node reports.
- `status.lastRunTime` - `HealthReport.spec.observedAt` from the latest roll-up.
- `status.lastReportName` - latest retained node-certificate `HealthReport`.
- `status.desiredNodes` - DaemonSet desired scheduled count.
- `status.reportingNodes` - count of fresh node reports consumed in the latest
  reconcile.
- `status.lastRunTrigger` - last `run-now` value every desired node reported
  back after the forced scan (see [On-demand runs](#on-demand-runs)).

Freshness and coverage rules:

- A report is fresh when `report.observedAt` is no older than
  `spec.interval + spec.timeout` and not implausibly in the future.
- Reports are keyed by node; duplicate reports for a node collapse to the newest
  observed report.
- The operator rolls up only once the DaemonSet has fully converged to its
  current spec (`status.observedGeneration == metadata.generation`, every desired
  pod updated and ready) and every node in scope has a fresh report, so a
  roll-up is never computed from stale-template pods that are still rolling out.
- **Coverage is per-node-identity, not a count.** The nodes in scope are the
  nodes the agent pods are scheduled on; coverage is complete only when each of
  those node names has a fresh report. A count comparison would let a departed
  node's still-fresh report stand in for a newly joined node's missing one, so
  the roll-up could claim full coverage while a live node had never been scanned.
- Coverage still tolerates transient node-count churn: a report from a node that
  was removed or deselected survives (it is owner-referenced by the check) until
  it ages out. Surplus reports (`reportingNodes > desiredNodes`) are simply not
  consulted, so they neither complete nor block coverage.
- Incomplete coverage **freezes** the roll-up: `lastResult`, `lastRunTime`, and
  `lastReportName` keep their last known values, and `lastRunTime` never moves
  backward. A gap in reporting — a rollout, a node joining, an agent restart — is
  not evidence that the fleet became healthy or unhealthy, and clearing the
  verdict churned every mirroring `HealthCheck` and `ClusterHealth` through
  `Unknown`. The `CoverageComplete` condition carries the gap, so a frozen
  verdict is always distinguishable from a fresh one.
- A provisioning failure (RBAC, admission policy, NetworkPolicy, or DaemonSet)
  is persisted as `Ready=False` with the matching reason. It does not clear the
  verdict either — provisioning failing says nothing about what the last
  complete scan found.
- A report ConfigMap is adopted only after its decoded payload belongs to the
  current check (`report.checkName == metadata.name`), so mislabeled reports are
  ignored and not garbage-collected by the wrong check.
- A pending `run-now` value no longer needs a rule of its own: freezing is now
  the behavior for every incomplete window, so a forced scan cannot flap the
  mirroring `HealthCheck` or `ClusterHealth` either. Ordinary roll-ups continue
  from whatever fresh reports exist. The value is recorded in `lastRunTrigger`
  only when every node in scope has a fresh report carrying that value — the
  same per-node-identity rule as an ordinary roll-up, so a departed node cannot
  complete a trigger on a live node's behalf. Reports with an empty or different
  value never count toward it, and `lastRunTime` is refreshed on completion even
  when the aggregate did not change.

| Condition | Status / reason | Meaning | Operator action |
| --- | --- | --- | --- |
| `Accepted` | `True / SpecAccepted` | The spec was accepted. Structural invalid specs are normally rejected by the API server from CRD validation before reconciliation. | Continue to `AgentReady` and `Ready`. |
| `AgentReady` | `True / RolledOut` | The DaemonSet has fully converged: the current generation is observed and every desired pod is updated and ready. | Continue to `Ready`. |
| `AgentReady` | `False / RollingOut` | The DaemonSet exists but has not fully converged: the current generation is not yet observed, or not every desired pod is updated and ready. | Inspect DaemonSet pods, scheduling, image pulls, and tolerations. |
| `AgentReady` | `False / NoMatchingNodes` | The DaemonSet selects zero nodes. | Check `spec.nodeSelector` and cluster labels. |
| `Ready` | `True / Reporting` | Complete, fresh reports were rolled up into a `HealthReport`, and at least one path produced a verdict (`Pass`, `Warn`, `Fail` or `Error`). | Read `lastResult` and the referenced `HealthReport`. |
| `Ready` | `True / NoReadableCertificates` | Complete, fresh reports were rolled up, but every certificate path the agents found was unreadable by the non-root agent. The `Skipped` verdict observed nothing, which is typical on GKE, and on AKS if `/etc/kubernetes/certs` is root-only. | Root-only material, such as the kubelet PKI, is out of scope. Point `spec.paths` at world-readable certificates; see [Platform coverage](../guides/node-certificate-checks.md#platform-coverage-and-root-only-certificates). |
| `Ready` | `True / NoCertificatesFound` | Complete, fresh reports were rolled up, but no configured path held a certificate. The `Skipped` verdict observed nothing. | Check `spec.paths` against where your platform keeps its certificates. |
| `Ready` | `False / NoMatchingNodes` | No nodes match the DaemonSet. | Fix `spec.nodeSelector`, tolerations, or node labels. |
| `Ready` | `False / AwaitingReports` | No fresh reports have been consumed yet. | Check node-agent pods and ConfigMaps. |
| `Ready` | `False / PartialReports` | Some, but not all, nodes in scope have fresh reports. The previous verdict is frozen, not cleared. | Find missing/stale node-agent pods or report ConfigMaps; `CoverageComplete` names the missing nodes. |
| `Ready` | `False / AgentRollingOut` | Every node in scope has reported, but the DaemonSet has not fully converged (a pod is not ready or an update is still rolling). A surplus of reports from node churn is tolerated here, not flagged. | Wait for rollout or inspect pod scheduling/image pulls. |
| `CoverageComplete` | `True / AllNodesReporting` | Every node in scope published a fresh scan result, so `lastResult` reflects a complete scan. | None. |
| `CoverageComplete` | `False / PartialReports` | At least one node in scope has no fresh report. The message names the missing nodes (up to five). `lastResult` is the frozen previous verdict. | Inspect the named nodes' agent pods and report ConfigMaps. |
| `CoverageComplete` | `False / AgentRollingOut` | The DaemonSet has not fully converged, so no roll-up was computed. `lastResult` is frozen. | Wait for rollout or inspect pod scheduling/image pulls. |
| `CoverageComplete` | `False / NoMatchingNodes` | The DaemonSet selects zero nodes; there is nothing to scan. | Check `spec.nodeSelector` and cluster labels. |
| `ReportsAuthentic` | `True / AllReportsBound` | Every collected report is bound to the node it claims. | None. |
| `ReportsAuthentic` | `Unknown / EnforcementUnavailable` | The report-authenticity `ValidatingAdmissionPolicy` or binding could not be used. Reconciliation stops before provisioning agents, consuming reports, or rolling up a verdict. | Restore the admissionregistration API/RBAC and retry. |
| `ReportsAuthentic` | `False / ForgedReportRejected` | One or more reports failed a binding only a writer passing off another node's report can fail — a payload disagreeing with the node-name annotation, or a report at a non-canonical ConfigMap name. The message names the ConfigMaps (up to five) and the reason. The rejected reports are excluded from the aggregate. | Investigate: some principal with ConfigMap write in the namespace is attempting to steer a node's verdict. Check who holds `configmaps` write there, and confirm the report-authenticity `ValidatingAdmissionPolicy` is enforced. |
| `Ready` | `False / RBACProvisioningFailed` | Per-check ServiceAccount or namespaced report Role/RoleBinding provisioning failed. The Role grants the agent `create` on ConfigMaps plus `get`/`update` only on the names of its current node reports; a legacy owner-referenced binding is drained during migration. The historical verdict is retained. When the failure is during legacy RBAC migration, successful cleanup uses this reason; cleanup failure uses `AgentRevocationFailed`. | Check operator RBAC and admission failures. |
| `Ready` | `False / AgentRevocationFailed` | Admission enforcement or RBAC provisioning failed and cleanup also failed while revoking the previous agent. The message joins the original provisioning error with the cleanup error; the historical verdict is retained and agent state and coverage are unknown. | Restore Role/RoleBinding update and DaemonSet delete access, then retry. Remove the DaemonSet manually if urgent. |
| `Ready` | `False / NameCollision` | An object with a name the node-agent needs already exists in the check's namespace and this check does not control it: the `<check>-node-agent` ServiceAccount, NetworkPolicy or DaemonSet, or the `<check>-node-agent-report-access` Role or RoleBinding. A RoleBinding under the earlier binding name, `<check>-node-agent`, that the check does not control and that names the agent's ServiceAccount is reported the same way; one that does not name it is left alone. The operator recognises an object as the check's by its controller owner reference to the check. It leaves the other object as it found it, grants it nothing, and runs no agent; a DaemonSet and report access the check already had are withdrawn. `AgentReady` and `CoverageComplete` carry the same reason, and the historical verdict is retained. The message names each object and what controls it. A collision is not counted as a reconcile error, so `FathomReconcileErrors` does not fire for it; it shows as a `NameCollision` Warning event, this condition, and in time the stale-check alert. | Delete the named object, or recreate the check under another name. For the RoleBinding under the earlier binding name, removing the agent's ServiceAccount from its subjects is enough. The operator looks again every minute, so the check recovers within about a minute of the object going. An object left by a deleted check of the same name clears once garbage collection removes it; one left by `kubectl delete --cascade=orphan` has to be deleted by hand. |
| `Ready` | `False / DaemonSetProvisioningFailed` | Creating/updating the node-agent DaemonSet failed. | Check admission policies, security policies, and image settings. |
| `Ready` | `False / AdmissionPolicyProvisioningFailed` | Creating/updating the report-authenticity `ValidatingAdmissionPolicy` or its binding failed. | Check operator RBAC on `admissionregistration.k8s.io` and cluster API support. |
| `Ready` | `False / NetworkPolicyProvisioningFailed` | Creating/updating the per-check node-agent `NetworkPolicy` failed. | Check operator RBAC on `networking.k8s.io` and admission policies. |
There is no `Paused` condition and no `spec.paused`: stopping a check means
deleting it (#262); the agent DaemonSet, RBAC and NetworkPolicy are removed with it,
while its `HealthReport`s are kept for the retention window
([Report retention](configuration.md#report-retention)).

Useful report inspection:

```sh
kubectl -n fathom-system get configmap \
  -l 'fathom.skaphos.io/managed-by=fathom,fathom.skaphos.io/source-name=node-certificates'

kubectl -n fathom-system get healthreport \
  -l 'fathom.skaphos.io/source-kind=NodeCertificateCheck,fathom.skaphos.io/source-name=node-certificates'
```

## NodeHealthCheck

`NodeHealthCheck` manages a node-agent DaemonSet in health mode, merges each
node's fresh report with the node conditions the operator grades from the Node
object, and rolls them into a `HealthReport`. A `HealthCheck` can project that
status into `ClusterHealth`. There is no pause field.

Status fields to start with:

- `status.lastResult` - worst-case result across every node in scope, from the
  most recent complete evaluation.
- `status.summary` - `N of M node(s) passed`, plus the worst node and check
  when some did not.
- `status.nodeResults` - one entry per node (sorted, capped at 100; the verdict
  is folded across every node before the cap): result, message naming the
  worst check, observation time. Bounded detail, not the coverage signal: in
  a fleet larger than the cap a node can be absent here although it reported.
  `CoverageComplete` is the fleet-wide coverage result and names the nodes
  that have not reported.
- `status.lastRunTime`, `status.lastReportName`, `status.lastRunTrigger`,
  `status.desiredNodes`, `status.reportingNodes` - as for
  `NodeCertificateCheck`.

Freshness and coverage follow the `NodeCertificateCheck` rules above with one
deliberate difference: a report is fresh for one full agent cycle — the
**agent cadence** `min(spec.interval, 5m)` plus three times the agent's
effective timeout `min(spec.timeout, that cadence)` (this pass's publication,
the next pass's evaluation and publication), at most twenty minutes — and the reconciler
requeues and refreshes `lastRunTime` on the agent cadence rather than
`spec.interval`, so a silently dead agent is noticed within that bound and a
healthy check never reads as stale. A long roll-up interval therefore
never accepts an old measurement. Coverage is per
node identity, an incomplete window freezes `lastResult`, `lastReportName`,
`lastRunTime`, and `nodeResults`, and a provisioning failure persists
`Ready=False` without clearing the verdict.

| Condition | Status / reason | Meaning | Operator action |
| --- | --- | --- | --- |
| `Accepted` | `True / SpecAccepted` | The spec was accepted. | Continue to `AgentReady` and `Ready`. |
| `Accepted` | `True / SpecClamped` | A stored sub-floor `interval`/`timeout` is running clamped to the floors. | Raise the field to the floor. |
| `Accepted` | `False / ItemsRejected` | An item's `path` or `socketPath` is outside the operator's allowlist, or its `criticalPercentFree` is above the effective `warnPercentFree`. Only reachable for an object stored under an older CRD (admission rejects all of these today). The operator clears scoped report access before removing the node-agent DaemonSet, and retains the last complete verdict. `AgentReady`, `AgentPrivileged`, `CoverageComplete`, and `Ready` carry the same reason after successful revocation, and `fathomctl run --wait` fails fast. | Fix or remove the item; the message names it. The agent is re-provisioned on the next accepted generation. |
| `AgentReady` | `False / ItemsRejected` | The agent was revoked because the spec was rejected (see `Accepted`). | As above. |
| `AgentPrivileged` | `False / ItemsRejected` | No agent is running: the spec was rejected. | As above. |
| `AgentPrivileged` | `Unknown / AgentRevocationFailed` | The spec was rejected but scoped report access could not be cleared or the previous generation's DaemonSet could not be removed; both revocation steps are attempted independently, so that agent may still be running with its earlier privileges. `Ready` carries the joined cleanup error and the reconcile retries. | Fix Role/RoleBinding update or DaemonSet delete access and API availability; remove the DaemonSet by hand if urgent. |
| `AgentReady` | `False / <step>ProvisioningFailed` | Provisioning failed at `<step>` (RBAC, AdmissionPolicy, NetworkPolicy, DaemonSet) for this generation; the agent's state is unknown. `Ready` carries the error. | Read the `Ready` message; fix the cluster-side cause. |
| `CoverageComplete` | `False / ItemsRejected` or `False / <step>ProvisioningFailed` | Coverage cannot be evaluated for this generation because no agent was provisioned. The last complete verdict is retained. | As above. |
| `AgentPrivileged` | `False / Hardened` | The resolved items need no privilege beyond read-only `hostPath` mounts: the agent runs non-root with no host network. | None. |
| `AgentPrivileged` | `True / HostNetwork` | A `KubeletHealthz` item put the agent on the host network. The per-check NetworkPolicy does not isolate it; the message names the host liveness/listener port. | Confirm this is intended; drop the item to return to the hardened profile. |
| `AgentPrivileged` | `True / RunAsRoot` | A `ContainerRuntime` item runs the agent as root with the CRI socket mounted (capabilities still dropped). | Confirm this is intended. |
| `AgentPrivileged` | `True / HostNetworkAndRoot` | Both of the above. | Confirm this is intended. |
| `ReportsAuthentic` | `Unknown / ReportsNotCollected` | Reconciliation stopped before reports were collected, so an earlier generation's authenticity result is no longer current. | Read `Ready` for the provisioning or evaluation failure and retry after fixing it. |
| `ReportsAuthentic` | `Unknown / EnforcementUnavailable` | The report-authenticity `ValidatingAdmissionPolicy` or binding could not be used. Reconciliation stops before provisioning agents, consuming reports, or rolling up a verdict. | Restore the admissionregistration API/RBAC and retry. |
| `AgentReady` | `True / RolledOut` | The DaemonSet has fully converged. | Continue to `Ready`. |
| `AgentReady` | `False / RollingOut` | The DaemonSet has not fully converged. On a privileged spec, check that the namespace's Pod Security level admits host-network / root pods. | Inspect DaemonSet pods, scheduling, image pulls, Pod Security labels. |
| `AgentReady` | `False / NoMatchingNodes` | The DaemonSet selects zero nodes. | Check `spec.nodeSelector` and cluster labels. |
| `Ready` | `True / Reporting` | Complete, fresh evaluations were rolled up into a `HealthReport`. | Read `lastResult`, `summary`, `nodeResults`. |
| `Ready` | `False / NoMatchingNodes` / `AwaitingReports` / `PartialReports` / `AgentRollingOut` | As for `NodeCertificateCheck`; the previous verdict is frozen, not cleared. | As for `NodeCertificateCheck`. |
| `Ready` | `False / RBACProvisioningFailed` / `AdmissionPolicyProvisioningFailed` / `NetworkPolicyProvisioningFailed` / `DaemonSetProvisioningFailed` | Provisioning failed; the condition is persisted and the historical verdict is retained. Per-check report RBAC uses a namespaced Role granting the agent `create` on ConfigMaps and `get`/`update` only on current report names. During migration, any owned legacy binding to the shared ClusterRole is drained. Early ServiceAccount or legacy-binding RBAC migration failures, and admission-policy failures, attempt access revocation and DaemonSet deletion independently. | As for `NodeCertificateCheck`. |
| `Ready` | `False / AgentRevocationFailed` | Admission enforcement, item validation, or early ServiceAccount/legacy-binding RBAC migration failed and cleanup also failed. Both access revocation and DaemonSet deletion are attempted independently; the message includes the cleanup error and joins the original failure when applicable. The historical verdict remains retained. | Restore Role/RoleBinding update and DaemonSet delete access, then retry; remove the agent manually if urgent. |
| `Ready` | `False / NameCollision` | As for `NodeCertificateCheck`, for the names `<check>-node-health-agent` and `<check>-node-health-agent-report-access`. | As for `NodeCertificateCheck`. |
| `Ready` | `False / EvaluationFailed` | A ConfigMap/Pod list, Node read, or HealthReport write failed during evaluation. The historical result, time, report name, and node results are retained; `AgentReady` is unchanged. | Fix the API or RBAC failure and retry. |
| `CoverageComplete` | `Unknown / EvaluationFailed` | Current coverage could not be evaluated because an API operation failed; the last complete verdict, time, report name, and node results remain retained. | Fix the API or RBAC failure and retry. |
| `CoverageComplete` | `True / AllNodesReporting` | Every node in scope published a fresh evaluation. | None. |
| `CoverageComplete` | `False / PartialReports` / `AgentRollingOut` / `NoMatchingNodes` | As for `NodeCertificateCheck`; `lastResult` and `nodeResults` are the frozen previous values. | As for `NodeCertificateCheck`. |
| `ReportsAuthentic` | `True / AllReportsBound` / `False / ForgedReportRejected` | As for `NodeCertificateCheck` — the same authenticity policy and bindings apply. | As for `NodeCertificateCheck`. |

A `NodeCondition` item whose node the operator cannot read (the node left, or
the `nodes` `get` grant was removed) grades as `Error` on that node's condition
checks; the node's report still counts toward coverage.

```sh
kubectl -n fathom-system get configmap \
  -l 'fathom.skaphos.io/managed-by=fathom,fathom.skaphos.io/source-kind=NodeHealthCheck,fathom.skaphos.io/source-name=node-health'

kubectl -n fathom-system get healthreport \
  -l 'fathom.skaphos.io/source-kind=NodeHealthCheck,fathom.skaphos.io/source-name=node-health'
```

## DNSCheck

`DNSCheck` asserts that names resolve — or deliberately do not — from one or
more vantage points. Resolution runs in a probe Pod inside **the check's own
namespace**, so a check author's reach is exactly their existing reach and the
namespace's own NetworkPolicy governs the query.

The unit of everything here is the **(target, vantage point) pair**. A target
naming a resolver produces one pair; a target naming none is evaluated against
every declared vantage point, or against the implicit one named `cluster` when
the check declares none. The schema caps this at 16 targets × 3 vantage points,
so a check implies at most 48 pairs and that number is derivable from its spec
before it ever runs.

Status fields to start with:

- `status.lastResult` — the folded verdict across every pair, using the same
  vocabulary and precedence as every other kind.
- `status.summary` — one line. When a failure comes from a negative assertion it
  says so explicitly, so a deliberate "this name must be gone" failure is not
  triaged as a DNS outage.
- `status.targetResults` — one entry per pair, keyed by name, record type, and
  resolver, carrying the message, the answers returned, and latency as evidence. An
  answer longer than 253 bytes is cut and ends in `... (shortened)`.
- `status.observedTargets` — how many pairs the last run covered.
- `status.lastRunTime` / `status.lastReportName` — when it last ran, and the
  `HealthReport` capturing the current verdict.
- `status.lastRunTrigger` — last consumed `run-now` value (see
  [On-demand runs](#on-demand-runs)). A fresh value runs the check without
  waiting for `spec.interval`; this field is what makes that run observable.

Rules worth knowing:

- **Results are rebuilt, never accumulated.** A pair the spec no longer declares
  disappears from `targetResults` and its metric series is withdrawn on the next
  run — it does not freeze at its last verdict.
- **A history record is written only when the verdict changes.** `lastRunTime`
  still advances every run, so staleness alerting stays honest.
- **A resolution failure is a `Fail`, not an `Error`.** Error is reserved for
  faults that are not the resolver's answer, which keeps a real DNS outage from
  masking unrelated failures in the aggregate.
- **An unreachable resolver never satisfies `absent: true`.** That is a network
  fault, not evidence a name was retired, and it reports `Error`.
- **A check runs once per `spec.interval`.** It also runs when it is first
  seen, when its spec changes, and on a fresh `run-now` value. A label, another
  annotation, or a status write is not a trigger.
- **The next run is scheduled one cadence from when the previous run *started***,
  not from when it finished, so the effective cadence equals the declared one.
  A minimum gap of five seconds applies to interval-driven runs if a run
  consumes its whole cadence; a spec change or a fresh `run-now` value is not
  held back by it.
- **The schedule is read from `status.lastRunTime`.** A restarted operator, or a
  replica that takes over leadership, waits out the rest of the interval instead
  of running every check at once; a check that is overdue runs immediately. A
  stored start slightly ahead of the operator's clock delays the next run by
  that skew.
- **`spec.timeout` bounds the whole run, not each pair.** A check with many pairs
  and a small bound truncates: see `Complete` below.

There is no `Paused` condition and no `spec.paused` — stopping a `DNSCheck`
means deleting it.

| Condition | Status / reason | Meaning | Operator action |
| --- | --- | --- | --- |
| `Accepted` | `True / SpecAccepted` | The spec was accepted. Structural invalid specs are rejected by CRD validation before reconciliation. | Continue to `Ready`. |
| `Accepted` | `True / SpecClamped` | A stored `interval`/`timeout` below the schema floors is running clamped up. | Raise the values in the spec to match what is actually running. |
| `Ready` | `True / EvaluationSucceeded` | Fathom could evaluate the check. This says nothing about what it found — a check whose every name legitimately fails to resolve is `Ready=True` with a `Fail` verdict. | None. |
| `Ready` | `False / ProbeExecutionFailed` | One or more pairs could not be *performed*: quota, admission, image pull, or an unschedulable node. The message names how many. | Check probe Pod events in the check's namespace; confirm the namespace admits the hardened probe Pod and can pull the probe image. |
| `Complete` | `True / AllPairsEvaluated` | Every pair the spec implies was reached. | None. |
| `Complete` | `False / RunTruncated` | The run bound elapsed before every pair was reached. Unreached pairs report `Unknown`, which degrades the verdict without outranking a real `Fail`. The message names the count. | Raise `spec.timeout` (and `spec.interval`, which must not be lower) or declare fewer targets. See [DNSCheck fan-out](configuration.md#dnscheck-fan-out) for sizing. |

```bash
kubectl -n <namespace> get dnscheck <name> -o yaml

# Which pair failed, without reading controller logs:
kubectl -n <namespace> get dnscheck <name> \
  -o jsonpath='{range .status.targetResults[*]}{.name}{" "}{.recordType}{" "}{.resolver}{" -> "}{.result}{"\n"}{end}'

kubectl -n <namespace> get healthreport \
  -l 'fathom.skaphos.io/source-kind=DNSCheck,fathom.skaphos.io/source-name=<name>'
```

## HealthReport

`HealthReport` is an immutable history object created by the controllers; the
CRD schema rejects any `spec` update. It has no meaningful status conditions
today; read `spec`.

Important labels:

| Label | Meaning |
| --- | --- |
| `fathom.skaphos.io/source-kind` | Source kind, such as `AddonCheck` or `NodeCertificateCheck`. |
| `fathom.skaphos.io/source-name` | Source object name. |

Important spec fields:

- `spec.sourceRef` - source object reference.
- `spec.result` - aggregate result for this report.
- `spec.checks` - per-family/per-target details.
- `spec.observedAt` - source observation time.
- `spec.detectedVersion` - add-on version when the adapter reports one. At most 256
  bytes; a longer one ends in `... (shortened)`.

Controllers use deterministic names for replay-safe report creation around
status conflicts. If a deterministic name already exists, it is reused only when
the existing `HealthReport` has the same source reference, expected source
labels, and result.
