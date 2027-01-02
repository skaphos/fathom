<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Node Health Checks

A `NodeHealthCheck` asserts node-local health signals on every selected node —
filesystem headroom, the node's own conditions, kubelet health, and
container-runtime liveness — and reports one verdict per node plus a single
folded verdict for the check. It reuses the hardened **node-agent DaemonSet**
that `NodeCertificateCheck` established, running it in health mode, and the
operator grades the node conditions itself.

Use this guide to author the check and understand what each check type costs.
For every field and validation rule, see the generated
[API reference](../reference/api.md).

> ## Availability
>
> `NodeHealthCheck` ships from v0.6.0. If
> `kubectl get crd | grep nodehealthchecks` returns nothing, your installed
> build predates it — upgrade the operator (and apply the new CRD; Helm does not
> upgrade CRDs automatically) before using this guide.

## What it does

For each node it targets, the agent:

1. measures free bytes and inodes on the filesystem behind each configured
   **path** (over a read-only `hostPath` mount),
2. optionally probes the kubelet's localhost `/healthz` and dials the CRI
   socket, and
3. publishes a per-node result that the operator reads.

The operator merges each node's report with the node's **status conditions**
(read from the Node object — the agent never carries a Node grant), rolls every
node into a single `HealthReport` (one entry per `(node, check item)` — each
headroom path, each socket, and each graded node condition is its own entry —
folded to a worst-case aggregate), and mirrors the aggregate plus a per-node
result list into the
check's `status`. The operator projects accepted agent results into per-check
gauges on its authenticated endpoint (see
[Monitoring](monitoring.md#node-health-metrics)); the agent itself serves only
`/healthz` and returns 404 for `/metrics`.

On a large fleet the report
[may not hold every entry](monitoring.md#reports-of-very-large-checks); the worst ones
are kept, and the aggregate always covers all of them.

## A minimal check

```yaml
apiVersion: fathom.skaphos.io/v1
kind: NodeHealthCheck
metadata:
  name: node-health # max 63 characters; the name is used in resource labels
  namespace: fathom-system
spec:
  interval: 5m
  timeout: 30s
  historyLimit: 10
  checks:
    - type: DiskHeadroom
      path: /var/lib/kubelet
      warnPercentFree: 20
      criticalPercentFree: 10
    - type: InodeHeadroom
      path: /var/lib/kubelet
    - type: NodeCondition
```

```sh
kubectl apply -f node-health.yaml
kubectl -n fathom-system get nodehealthcheck node-health
```

```
NAME          RESULT   REPORTING   DESIRED   LAST RUN   AGE
node-health   Pass     3           3         42s        2m
```

- **RESULT** — worst-case across every node in scope.
- **REPORTING / DESIRED** — how many fresh reports the operator found at its
  latest reconcile (a liveness count: it includes surplus reports from nodes
  that have since left scope and can change while the verdict is frozen) vs.
  how many nodes the DaemonSet targets. Coverage is the `CoverageComplete`
  condition, not this pair — `REPORTING == DESIRED` alone does not mean every
  node in scope reported.
- `status.summary` says how many nodes passed and, when some did not, names
  the worst node and check: `2 of 3 node(s) passed; worst: node-b DiskHeadroom
  /var/lib/kubelet: 8.2% of bytes free (at or below criticalPercentFree 10)`.
- `status.nodeResults` lists each node's verdict and message as bounded
  detail (capped at 100 entries; the verdict is folded across every node
  before the cap applies). In a fleet larger than the cap a node can be
  absent here although it reported — the fleet-wide coverage signal is the
  `CoverageComplete` condition, which names the nodes that have not.

`fathomctl describe nhc node-health` renders the same, with a per-node table.

## The check types

`spec.checks` is a list of typed items. Which fields are legal depends on the
type, and the API server rejects a field on a type that does not use it, so a
misapplied threshold is a write-time error rather than a silently ignored one.

| Type | Measures | Fields | Verdict |
| --- | --- | --- | --- |
| `DiskHeadroom` | Percentage of free **bytes** on the filesystem holding `path` (`statfs`; blocks available to an unprivileged caller, so ext4's root reservation is not counted). | `path` (required), `warnPercentFree`, `criticalPercentFree` | `<= criticalPercentFree` → Fail, `<= warnPercentFree` → Warn, else Pass. See [Which path to measure](#which-path-to-measure) for what happens when a path does not exist on a node. |
| `InodeHeadroom` | Percentage of free **inodes** on the filesystem holding `path`. | same as `DiskHeadroom` | same |
| `NodeCondition` | The node's `status.conditions`, graded by the operator. `Ready` must be `True`; every other listed condition must be `False` — the healthy value for every pressure and unavailability condition Kubernetes and the cloud providers define. | `conditions` (defaults to `Ready`, `MemoryPressure`, `DiskPressure`, `PIDPressure`) | A condition with its expected value → Pass; otherwise Fail, with the condition's reason and message in the summary. A condition the node does not report is Skipped. |
| `KubeletHealthz` | `GET http://127.0.0.1:10248/healthz` from the node. | none | 2xx → Pass; any other response, or an unreachable kubelet, → Fail. |
| `ContainerRuntime` | A connection to the CRI socket (dial + close; the agent speaks no CRI). | `socketPath` (defaults to `/run/containerd/containerd.sock`; k3s/RKE2 use `/run/k3s/containerd/containerd.sock`, CRI-O `/run/crio/crio.sock`, cri-dockerd `/var/run/cri-dockerd.sock`) | Accepts a connection → Pass; refuses → Fail. A socket that disappears while the agent runs → Fail. A socket absent when the agent *starts* keeps the pod from starting at all (`hostPath` type `Socket`), which shows as `AgentReady=False` and incomplete coverage rather than a verdict — see [Troubleshooting](#troubleshooting). |

Thresholds default to **20 / 10** when unset, and the API server checks
`warnPercentFree >= criticalPercentFree` on the *effective* values — an
omitted field counts as its default — so `criticalPercentFree: 30` on its own
is rejected (effective warn is 20). Zero is legal (`warnPercentFree: 0` means
"never warn"), but it then needs an explicit `criticalPercentFree: 0` too. The
defaults are applied at runtime rather than by the schema because a schema
default on one type's field would break the type rules for every other item.

Items must be unique by what they measure — `(type, path)` for the headroom
types, `(type, socketPath)` for `ContainerRuntime` (an omitted socket counts
as the default, so an explicit default duplicates an omitted one), and a
single item for each of the pathless types — and the list is capped at 16.
Two `ContainerRuntime` items with different sockets are distinct.

### Which path to measure

`path` must name an existing directory on every selected node. Regular files
are not supported. Admission validates the path's canonical form and allowed
prefix, but the API server cannot inspect each node's host filesystem.

On most nodes `/var/lib/kubelet` sits on the root filesystem, so a headroom
check there doubles as a root-filesystem check. Nodes with a dedicated
container or log volume should add `/var/lib/containerd` (or `/var/lib/docker`)
and `/var/log`. The host root `/` is never allowed: the operator mounts the
measured path read-only into the agent, and mounting `/` is the opposite of
least privilege.

**A path that does not exist on a node is never created.** The operator mounts
each measured directory with `hostPath` type `Directory`. If the required path
is absent or is not a directory, Kubernetes cannot start that node's agent
pod; `AgentReady=False` and incomplete coverage make the missing measurement
visible while the last complete verdict remains frozen. This avoids mutating
the host or silently measuring the filesystem that would have held a newly
created directory.
Prefer paths that exist on every node in scope, and narrow
`spec.nodeSelector` on mixed fleets. Every requested directory is mounted in
its own right, even one nested under another requested directory.

Paths are restricted to an operator-approved allowlist — `/var/lib/kubelet`,
`/var/lib/containerd`, `/var/lib/docker`, `/var/lib/etcd`, `/var/log`,
`/var/lib/rancher`, `/etc/kubernetes`, `/run/containerd` — mirrored in the CRD
schema and re-checked by the operator.

## What each check costs

The five types are **not equal in what they cost the agent**. The operator
grants each privilege only when an item of that type is present, so a spec
with only headroom checks keeps exactly the hardened profile the certificate
agent runs with: non-root (uid 65532), every capability dropped, read-only root
filesystem, no host network, read-only `hostPath` mounts for the measured
paths only.

| Type | Privilege | Why |
| --- | --- | --- |
| `DiskHeadroom`, `InodeHeadroom` | none beyond a read-only `hostPath` of the measured directory | `statfs` needs a path on the filesystem, nothing more. |
| `NodeCondition` | a cluster-scoped `get` on **nodes** for the **operator** (not the agent) | The conditions live only on the Node object. The operator reads one node at a time, by name, only for the nodes agent pods landed on — never a `list` or `watch` — so it starts no Node informer and can enumerate nothing through this grant. See [Operator RBAC](../reference/operator-rbac.md). |
| `KubeletHealthz` | `hostNetwork: true` on the agent pod | The kubelet's health endpoint binds to `127.0.0.1`. **A host-network pod is not isolated by the per-check NetworkPolicy**. The agent's liveness listener binds on a per-check host port in 20000–22767 derived from the check's name, or `spec.metricsHostPort` when set; `/metrics` is not served. |
| `ContainerRuntime` | the CRI socket mounted (`hostPath` type `Socket`) and the agent running **as root** (`runAsUser: 0`), still with every capability dropped and a read-only root filesystem | The socket is root-owned on every mainstream runtime. The agent only dials and closes — it carries no CRI client — but a compromised agent process would hold the socket. |

The check reports which of these are in effect on its own object: the
`AgentPrivileged` condition is `False/Hardened` for a headroom-only spec and
`True/HostNetwork`, `True/RunAsRoot`, or `True/HostNetworkAndRoot` otherwise,
with a message naming the socket and host port. A namespace enforcing the
`restricted` Pod Security Standard rejects host-network and root pods: the
DaemonSet is created but its pods are not admitted, which surfaces as
`AgentReady=False` and `CoverageComplete=False`.

For host-network checks, the derived listener host port is in `20000–22767`,
below Kubernetes' default NodePort range (`30000–32767`). Set
`spec.metricsHostPort` explicitly when needed; explicit values from `1024` to
`65535` are accepted. Choose a free port for the node and account for any
custom NodePort range and other host-network listeners.

Opt into the two privileged types deliberately, in namespaces you control:

```yaml
spec:
  checks:
    - type: DiskHeadroom
      path: /var/lib/kubelet
    - type: KubeletHealthz        # hostNetwork
    - type: ContainerRuntime      # root + socket
      socketPath: /run/crio/crio.sock
```

## Node scope and control-plane nodes

`spec.nodeSelector` and `spec.tolerations` scope the DaemonSet exactly as they
would on any other one. Control-plane nodes are an explicit opt-in:

```yaml
spec:
  includeControlPlaneNodes: true
```

adds tolerations for the standard control-plane and legacy master taints. It
defaults to false — with the two privileged types available, landing the agent
on a control-plane node is a decision the author makes, not a default.

## Cadence and freshness

`spec.interval` (default `5m`, floor `10s`) sets the check's cadence, capped at
`5m` at runtime: the **agent** re-evaluates at `min(interval, 5m)`, the operator
refreshes `status.lastRunTime` on that same cadence (a healthy check never
reads as stale), and a new `HealthReport` is written only when the verdict
transitions, whatever the interval. A value above `5m` has no further
runtime effect. A report counts as fresh for one full cycle: that
agent cadence plus three times the agent's *effective* timeout,
`min(spec.timeout, agent cadence)` — this pass's publication, then the next
pass's evaluation and publication — never for the full interval. A `24h`
interval with a `24h` timeout therefore accepts a report for at most 20
minutes, not 48 hours. Headroom, kubelet, and
runtime liveness change on the order of minutes, so a long interval must not
accept a measurement that old: a `24h` interval still detects a disk filling
up within minutes (the fold transitions immediately, and a new `HealthReport`
is written), and simply refreshes on its own cadence when nothing changed.

`spec.timeout` (default `30s`, floor `1s`, at most `interval`) bounds one agent
pass's evaluation, including the kubelet and socket probes — capped at the
agent cadence, since a pass can never usefully outlast the cadence it runs on.
With a `24h` interval and timeout the agent still stops an evaluation at
`5m`. Publishing the report is bounded separately by the same effective
timeout, so a whole pass takes at most twice it; `fathomctl run --wait`
budgets for that whole pass.

## Coverage, freezing, and what the conditions mean

The operator rolls up only when **every node in scope** has a fresh report —
per node identity, not by count, so a node that left cannot stand in for one
that joined. An incomplete window (a rollout, a node joining, an agent restart,
a report ageing out) **freezes** `lastResult`, `lastReportName`,
`lastRunTime`, and `nodeResults` at their last complete values rather than
clearing them; the `CoverageComplete` condition carries the gap and names the
missing nodes. See [Status conditions](../reference/status-conditions.md#nodehealthcheck)
for the full table.

Report authenticity is enforced the same way as for `NodeCertificateCheck`:
the shared report-authenticity `ValidatingAdmissionPolicy` binds each report to
the writing agent's node identity, and the `ReportsAuthentic` condition (plus a
Warning event) surfaces any report that failed its bindings.

That policy requires the `ValidatingAdmissionPolicy` API, which every
Kubernetes version Fathom supports has on by default. If the API or policy
binding cannot be used, reconciliation fails closed before provisioning agents,
collecting reports, or rolling up a verdict:
`Ready=False / AdmissionPolicyProvisioningFailed` and
`ReportsAuthentic=Unknown / EnforcementUnavailable`. The last complete
`lastResult`, `lastRunTime`, `lastReportName`, and `nodeResults` remain frozen.
The controller clears the existing agent's report Role rules and drains any
owner-controlled legacy RoleBinding, then deletes its DaemonSet. If either step fails,
`Ready=False / AgentRevocationFailed` reports the cleanup failure alongside
the admission error. Reports are not consumed until enforcement recovers. See
the same requirement in the
[node certificate guide](node-certificate-checks.md).

After the policy is available, it also makes the managed-by, source-kind, and
source-name labels and the node-name annotation immutable on update. The
operator's owner-reference-only adoption and a legitimate same-node report
refresh remain allowed.

### Protect the check's namespace

Any principal that can obtain the node-agent ServiceAccount's identity can write
the check's reports, so the check's namespace is part of the trust boundary. Run
node checks in a dedicated namespace, and let only people you trust with host
access write checks or create pods there. See
[Protect the check's namespace](node-certificate-checks.md#protect-the-checks-namespace)
in the node certificate guide for the permissions to withhold.

## Projecting into cluster health

Wrap the check in a `HealthCheck` and select it from a `ClusterHealth` exactly
as for any other executable kind:

```yaml
apiVersion: fathom.skaphos.io/v1
kind: HealthCheck
metadata:
  name: node-health
  namespace: fathom-system
  labels:
    tier: platform
spec:
  checkRef:
    kind: NodeHealthCheck
    name: node-health
```

The `HealthCheck` mirrors `status.summary`, so the cluster-level view names
the worst node without opening the `HealthReport`.

## On-demand runs

`fathomctl run nhc node-health --wait` (or the `fathom.skaphos.io/run-now`
annotation) restarts one agent pod per node and records the token in
`status.lastRunTrigger` once every node in scope has reported with it. Budget
one pod restart per node; see
[On-demand runs](../reference/status-conditions.md#on-demand-runs).

## Troubleshooting

```sh
# Agent pods, per node
kubectl -n fathom-system get pods -l fathom.skaphos.io/source-kind=NodeHealthCheck,fathom.skaphos.io/source-name=node-health -o wide

# Per-node report ConfigMaps
kubectl -n fathom-system get configmap -l fathom.skaphos.io/managed-by=fathom,fathom.skaphos.io/source-kind=NodeHealthCheck,fathom.skaphos.io/source-name=node-health

# History
fathomctl reports nhc node-health
```

- **`AgentReady=False` and no agent pods**: check the namespace's Pod
  Security labels. **Every** agent mounts read-only `hostPath` volumes for
  its headroom paths, and both the `restricted` and `baseline` Pod Security
  Standards forbid `hostPath` — so a headroom-only check is rejected there
  too, not only the host-network and root types. Run the check in a
  namespace enforcing `privileged` (label
  `pod-security.kubernetes.io/enforce: privileged`, as for
  `NodeCertificateCheck`), or exempt the agent's ServiceAccount in your
  admission configuration.
- **`ContainerRuntime` pods stuck `ContainerCreating`**: the socket is mounted
  with `hostPath` type `Socket`, so a wrong `socketPath` prevents the pod from
  starting at all (rather than reporting a misleading verdict). Set
  `socketPath` for your runtime — `/run/crio/crio.sock` for CRI-O.
- **`NodeCondition` items grade `Error: cannot read node`**: the operator's
  `nodes` `get` grant was removed (a restricted install). Restore it or drop
  the item; the rest of the check is unaffected.
- **`Ready=False / NameCollision`**: an object the agent needs a name for
  already exists and this check does not control it. The names are
  `<check>-node-health-agent` (ServiceAccount, DaemonSet, NetworkPolicy) and
  `<check>-node-health-agent-report-access` (Role, RoleBinding). The operator
  does not modify, use or delete that object and runs no agent. The message
  names it: delete it, or recreate the check under another name. The check
  recovers within about a minute. A RoleBinding named
  `<check>-node-health-agent`, the earlier binding name, that the check does
  not control and that names the agent's ServiceAccount is reported the same
  way; removing the ServiceAccount from its subjects is enough. See
  [Names the agent uses](node-certificate-checks.md#names-the-agent-uses).
- **Two host-network checks on one node, second agent in `CrashLoopBackOff`**:
  a listener host-port collision (the `AgentPrivileged` condition names each
  check's port). Set `spec.metricsHostPort` on one of them to a free port.
- **`Ready=False / EvaluationFailed`**: a ConfigMap or Pod list, Node read, or
  HealthReport write failed while evaluating the check. `CoverageComplete` is
  `Unknown / EvaluationFailed`; the historical result, timestamp, report name,
  and node results remain frozen. `AgentReady` does not indicate an agent
  failure for this condition. Fix the API or RBAC problem and retry.

## Stopping a check

There is no pause. To stop a check, delete it; to resume, recreate it (from
Git, which is where it came from). Fathom emits signal and does not own alert
suppression: silence the alert in the alerting stack instead (#262).

Deleting a check does not delete its history: its `HealthReport`s stay for
the retention window (30 days by default, `retention.report_window`), marked
as retained, and `fathomctl reports <kind>/<name>` still lists them. A check
recreated under the same name starts its own history. See
[Report retention](../reference/configuration.md#report-retention).
