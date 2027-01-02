<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Node Certificate Checks

A `NodeCertificateCheck` scans on-disk X.509 certificates on every selected
node and reports their time-to-expiry — so you find out a kubelet, etcd, or API
server certificate is about to expire *before* it takes the cluster down,
instead of during the outage.

This is the one check that has to run **on each node**: the certificates it
cares about live on node filesystems, not in the Kubernetes API. Fathom handles
that for you with a hardened, read-only **node-agent DaemonSet** that the
operator manages.

> ## Availability
>
> `NodeCertificateCheck` ships with the node-certificate feature. If
> `kubectl get crd | grep nodecertificatechecks` returns nothing, your
> installed build predates it — upgrade the operator (and apply the new CRD;
> Helm does not upgrade CRDs automatically) before using this guide.

## What it does

For each node it targets, the agent:

1. scans the configured certificate **paths** over read-only `hostPath` mounts,
2. computes each certificate's days-to-expiry and classifies it against your
   thresholds, and
3. publishes a per-node result that the operator reads.

The operator then rolls all the per-node results into a single `HealthReport`
(one entry per `(node, certificate)`, worst-case aggregate) and mirrors the
aggregate into the check's `status`. On a large fleet the report
[may not hold every entry](monitoring.md#reports-of-very-large-checks); the worst
ones are kept. From accepted reports, the operator also
exports the earliest known expiry per check and node as
`fathom_node_certificate_expiry_days` through its authenticated metrics
endpoint (see [Monitoring](monitoring.md)). Paths, subjects, and issuers remain
in report detail and never become metric labels.

## A minimal check

```yaml
apiVersion: fathom.skaphos.io/v1
kind: NodeCertificateCheck
metadata:
  name: node-certificates
  namespace: fathom-system
spec:
  warnDays: 30
  criticalDays: 7
  interval: 1h
  timeout: 30s
  historyLimit: 10
  # paths omitted -> use the built-in default set (see "What gets scanned")
```

```sh
kubectl apply -f node-certificates.yaml
kubectl -n fathom-system get nodecertificatecheck node-certificates
```

The printed columns tell you the verdict and coverage at a glance:

```
NAME                RESULT   REPORTING   DESIRED   AGE
node-certificates   Pass     3           3         2m
```

- **RESULT** — worst-case across every reporting node.
- **REPORTING / DESIRED** — how many node-agents have published a result vs.
  how many nodes the DaemonSet targets. A gap usually means an agent hasn't
  scheduled or reported yet.

## What gets scanned

When `spec.paths` is empty, the agent uses a **distribution-agnostic default
set** covering the common control-plane and node certificate locations across
kubeadm, k3s, RKE2, AKS, standalone etcd, and the kubelet:

```
/etc/kubernetes/pki              # apiserver, kubelet-client, front-proxy, ca, etcd/
/etc/kubernetes/admin.conf       # kubeconfigs with embedded client certs
/etc/kubernetes/controller-manager.conf
/etc/kubernetes/scheduler.conf
/etc/kubernetes/super-admin.conf
/etc/kubernetes/kubelet.conf
/etc/kubernetes/certs            # AKS node certs (apiserver, ca, client, kubeletserver)
/var/lib/kubelet/pki             # kubelet client/serving certs
/etc/etcd/pki                    # standalone etcd
/var/lib/rancher/k3s/server/tls  # k3s server TLS
/var/lib/rancher/rke2/server/tls # RKE2 server TLS
```

How paths are interpreted:

- A **directory** is scanned recursively, to a bounded depth, for `*.crt`,
  `*.pem`, and `*.cert` files.
- A **certificate file** (`.crt` / `.pem` / `.cert`) is read directly.
- A **kubeconfig** (`.conf` / `.kubeconfig`) is parsed and its embedded
  client/CA certificates are extracted.
- A path the non-root agent cannot read is `Skipped`, never `Fail` or `Error`.
- A path that **doesn't exist on a node is omitted from that node's report.**
  That's why listing a superset across distributions is safe — each node only
  reports on the paths it actually has. For explicitly configured directories,
  Kubernetes may create an empty hostPath on the node; narrow `paths` on
  immutable-OS distributions where that side effect matters.

### Platform coverage and root-only certificates

The agent runs as a non-root user (UID 65532) with every capability dropped, so
it reads only files that are readable by any user. **Root-only material is out of
scope by design.** The agent is not granted `CAP_DAC_READ_SEARCH` or root to
reach it, because that would turn a read-only scanner into a reader of every
private key on the node. The kubelet PKI directory is the main case: it holds
the kubelet's private keys, so distributions make it root-only. For kubelet
certificate health, use the kubelet's own client-certificate rotation
(`rotateCertificates`, which kubeadm and most managed platforms enable) and its
metrics, such as
`kubelet_certificate_manager_client_ttl_seconds`.

What the default scan set reaches on each platform:

| Platform | Default paths present on nodes | Expected readability for the non-root agent |
| --- | --- | --- |
| kubeadm (incl. kind) | `/etc/kubernetes/pki`, the `*.conf` kubeconfigs (control-plane nodes); `/var/lib/kubelet/pki` | `pki/*.crt` are usually world-readable and are scanned. The kubeconfigs and the kubelet PKI are root-only and report `Skipped`. |
| k3s | `/var/lib/rancher/k3s/server/tls` (server nodes); `/var/lib/kubelet/pki` if present | Depends on the k3s version's directory modes. If the TLS directory is root-only, the check reports `NoReadableCertificates` (below). |
| RKE2 | `/var/lib/rancher/rke2/server/tls` (server nodes) | As for k3s. |
| AKS | `/etc/kubernetes/certs`; `/var/lib/kubelet/pki` | The kubelet PKI is root-only (observed on AKS 1.36 / Ubuntu 24.04). Whether `/etc/kubernetes/certs` is world-readable is **not yet verified**. If it is not, an AKS default install reports `NoReadableCertificates`. |
| EKS | `/etc/kubernetes/pki/ca.crt` (EKS AMIs); `/var/lib/kubelet/pki` | The managed control plane is not on your nodes. The cluster CA is usually readable; the kubelet PKI is root-only. |
| GKE | `/var/lib/kubelet/pki` | The managed control plane is not on your nodes, and the kubelet PKI is root-only, so the default set observes nothing. Expect `NoReadableCertificates`. |

When a full roll-up observes no certificates at all, `Ready` stays `True` (the
agents are reporting) but its reason tells you why the `Skipped` verdict is
empty:

- `NoReadableCertificates` — certificates were found, but every one was
  unreadable by the non-root agent.
- `NoCertificatesFound` — none of the configured paths held a certificate.

In both cases the check is not watching anything. Point `spec.paths` at
world-readable certificates under the allowlist, or rely on your platform's
own certificate monitoring.

To pin an explicit set instead of the defaults:

```yaml
spec:
  paths:
    - /etc/kubernetes/pki
    - /etc/kubernetes/admin.conf
    - /var/lib/kubelet/pki
```

Up to 64 paths are allowed. The operator mounts only the **minimal set of host
directories** needed to read your paths (collapsing descendants and refusing to
mount the host root), so a narrower `paths` list means a smaller hostPath
surface on the DaemonSet.

**Paths are restricted to an operator-approved allowlist.** Because the agent
mounts host directories, an unconstrained `spec.paths` would let anyone who can
create a `NodeCertificateCheck` turn the privileged agent into a confused deputy
that reads arbitrary host files. Every entry must therefore be a traversal-free
absolute path (no `..`, never the host root `/`) under one of these prefixes:

| Allowed prefix | Covers |
| --- | --- |
| `/etc/kubernetes` | kubeadm PKI (`pki/`), AKS node certificates (`certs/`), and the embedded-cert kubeconfigs (`*.conf`) |
| `/var/lib/kubelet` | kubelet client/serving certificates |
| `/etc/etcd` | standalone etcd PKI |
| `/var/lib/etcd` | etcd data-dir PKI on some distributions |
| `/var/lib/rancher` | k3s / RKE2 server TLS material |

A path outside the allowlist is **rejected at admission**. The whole default
scan set already lives under these prefixes, so leaving `paths` empty always
validates.

## Thresholds

| Field | Default | Meaning |
| --- | --- | --- |
| `warnDays` | `30` | A certificate within this many days of expiry is `Warn`. Must be ≥ `criticalDays`. |
| `criticalDays` | `7` | A certificate within this many days of expiry is `Fail`. An already-expired certificate is always `Fail`, regardless of this value. |

## Choosing which nodes run the agent

```yaml
spec:
  includeControlPlaneNodes: true   # opt in to scanning control-plane certs
  nodeSelector:
    node-role.kubernetes.io/control-plane: ""
  tolerations:
    - key: dedicated
      operator: Equal
      value: certs
      effect: NoSchedule
```

- **`nodeSelector`** restricts the DaemonSet to matching nodes. Empty targets
  every schedulable node.
- **`includeControlPlaneNodes`** (default `false`) opts the agent into scheduling
  on **control-plane nodes** by adding tolerations for the standard
  `node-role.kubernetes.io/control-plane` and legacy `.../master` taints. The
  kubeadm apiserver, etcd, and front-proxy certificates live on control-plane
  nodes, so **set this to `true` to scan them**.
- **`tolerations`** let the agent schedule onto nodes with *other* taints. They
  are applied verbatim (empty means none) and are independent of
  `includeControlPlaneNodes`.

> **Behavior change (v0.5.0).** Earlier builds tolerated control-plane taints by
> default, so a `NodeCertificateCheck` silently placed the privileged agent on
> control-plane nodes. Scheduling there — and mounting control-plane host paths —
> is now an explicit, auditable opt-in via `includeControlPlaneNodes: true`. If
> you relied on the old default to scan kubeadm control-plane certificates, add
> that field to your spec.

## Cadence and history

- **`interval`** (default `1h`) — unlike `AddonCheck`, `NodeCertificateCheck`
  **honors** `interval`: each agent re-scans and the operator refreshes the
  rolled-up report on this cadence, in addition to reacting to fresh per-node
  reports.
- **`timeout`** (default `30s`) — bounds a single scan-and-publish pass.
- **No `paused`** — to stop the scan, delete the check; the agent DaemonSet,
  its RBAC and its NetworkPolicy are owner-referenced and removed with it
  (#262). Its `HealthReport`s are not: they stay for the retention window
  (30 days by default; see
  [Report retention](../reference/configuration.md#report-retention)).
  Recreate the check to resume; it starts its own history.
- **`historyLimit`** (default `10`, min `1`) — `HealthReport`s retained for this
  check; older ones are pruned.

## Forcing a scan

To scan every node now instead of waiting for `interval`, write a fresh value
to the `fathom.skaphos.io/run-now` annotation (or run
`fathomctl run nodecertificatecheck/<name> --wait`):

```sh
kubectl -n fathom-system annotate nodecertificatecheck node-certificates \
  fathom.skaphos.io/run-now="$(date -u +%Y-%m-%dT%H:%M:%SZ)" --overwrite
```

What happens, and what it costs:

1. The operator stamps the value onto the node-agent DaemonSet's pod
   template. That changes the template, so the DaemonSet performs a rolling
   restart: **one agent pod restart per selected node**.
2. Each agent scans on start and stamps the value it started with into its
   report.
3. The operator records the value in `status.lastRunTrigger` only once every
   desired node's fresh report carries it. Until then the previous verdict is
   retained and `AgentReady` reports the rollout.

The same value never triggers a second restart: once consumed it stays on the
template, and a run with no annotation never clears it. On a large cluster the
rollout is the slow part, so give `fathomctl run --wait` a `--timeout` that
covers it; the CLI's default is the check's `timeout` plus 30 seconds. See
[Status and conditions](../reference/status-conditions.md#on-demand-runs) for
the contract shared by every check kind.

## Reading results

The check's `status` carries the summary:

```sh
kubectl -n fathom-system describe nodecertificatecheck node-certificates
```

- `lastResult` — aggregate result across all reporting nodes.
- `reportingNodes` / `desiredNodes` — coverage.
- `lastReportName` — the `HealthReport` for the most recent roll-up.
- `lastRunTrigger` — the last forced scan every node completed (see
  [Forcing a scan](#forcing-a-scan)).
- `conditions` — whether the spec was accepted and the DaemonSet is rolled out
  and reporting. See
  [Status and conditions](../reference/status-conditions.md#nodecertificatecheck)
  for every `AgentReady` / `Ready` reason and the next action.

The detail (which certificate on which node, and its days-to-expiry) lives in
the `HealthReport`:

```sh
kubectl -n fathom-system get healthreport \
  -l 'fathom.skaphos.io/source-kind=NodeCertificateCheck,fathom.skaphos.io/source-name=node-certificates'
```

> `NodeCertificateCheck` reports its own status and history directly. To include
> that verdict in a cluster roll-up, create a `HealthCheck` whose
> `spec.checkRef.kind` is `NodeCertificateCheck`, then select the wrapper from a
> `ClusterHealth`.

## The node-agent image

The node-agent is a **dedicated, purpose-built image** — never the operator or
probe image. The operator passes it to the DaemonSet via `--node-agent-image`
(default `ghcr.io/skaphos/fathom-node-agent:v0.7.0`). <!-- x-release-please-version -->

- **Helm:** set `nodeAgent.image.repository` / `nodeAgent.image.tag` (tag
  defaults to the chart's appVersion). Teams mirroring images privately set
  this once.
- The agent is **not** templated as a standalone workload in the chart — the
  controller creates the DaemonSet, a per-check `ServiceAccount`, and the
  `<service-account>-report-access` Role and RoleBinding at runtime. The
  namespaced objects are owner-referenced for cascading cleanup. Existing
  clusters may still contain the legacy `fathom-node-agent-role` ClusterRole;
  it is left untouched for administrators to remove after checking for
  external bindings.

### Names the agent uses

A check named `<check>` needs these names in its own namespace:

| Object | Name |
| --- | --- |
| ServiceAccount, DaemonSet, NetworkPolicy | `<check>-node-agent` |
| Role, RoleBinding | `<check>-node-agent-report-access` |

The operator only changes an object that this check controls, which means
the object carries a controller owner reference to the check. If one of these
names is already taken by an object the check does not control, the operator
leaves that object exactly as it is, binds nothing to it, runs no agent, and
reports `Ready=False / NameCollision` with the object's kind and name. Delete
that object, or recreate the check under another name. The operator looks
again every minute, so the check recovers within about a minute of the object
going.

A RoleBinding under the earlier binding name (`<check>-node-agent`) that the
check does not control and that names the agent's ServiceAccount stops
provisioning and is reported in the same way. Delete the RoleBinding, or remove
the agent's ServiceAccount from its subjects, and the check recovers within
about a minute. One that does not name the agent's ServiceAccount is left
alone. One that the check controls has its subjects cleared.

## Security posture

The agent is built for least privilege:

- **Read-only host access.** Certificate directories are mounted read-only, and
  only the minimal set of directories needed for your `paths` is mounted.
- **Writes exactly one object** — its own per-node report ConfigMap. The
  per-check Role grants ConfigMap creation in the check namespace because
  Kubernetes cannot restrict `create` by object name. After the operator
  observes an agent pod, that same Role grants `get` and `update` only on the
  canonical report names for current pods; it cannot read or change other
  ConfigMaps. It needs no read access to the `NodeCertificateCheck` API; all
  scan configuration is passed in by the operator.
- **Reports are bound to the source check and writing node.** Creation cannot
  be name-scoped with RBAC, so admission requires the exact ServiceAccount
  derived from the immutable source labels (`<source-name>-node-agent` for this
  kind), as well as the writer's node-bound token claim. One compromised node
  cannot forge another node's verdict, and a principal that cannot obtain the
  agent's identity cannot create a report or change its content. See
  [Protect the check's namespace](#protect-the-checks-namespace) for who can
  obtain it. Each report carries a
  `fathom.skaphos.io/node-name` annotation, and the
  operator provisions a cluster-scoped **`ValidatingAdmissionPolicy`**
  (`fathom-node-report-authenticity`) that requires this annotation to equal the
  writing identity's ServiceAccount-token node claim
  (`authentication.kubernetes.io/node-name`).

  **The policy applies to every writer**, not only to ServiceAccounts named
  `*-node-agent`. It previously carried a name-pattern match condition, which
  meant any *other* principal with ConfigMap write in the namespace was never
  matched by the policy at all and could fabricate a node's verdict — a match
  condition that evaluates false makes the API server skip the policy entirely.
  A writer that holds no node claim is refused from creating or modifying a node report (payload or node-name annotation). The one identity
  that legitimately has no node claim, the operator itself, is accommodated
  without an exemption: updates that leave the report payload and its node-name
  annotation byte-identical (all the operator's owner-reference adoption does)
  are permitted, and nothing that *writes* or *mutates* a report can take that path.

  The operator additionally re-checks each report at collection time against the
  bindings a genuine report always satisfies — payload node equals the annotated
  node, and the ConfigMap sits at the deterministic name the agent for that
  (check, node) writes to. Those are corroboration rather than authentication:
  Kubernetes does not record the writer on the stored object, so admission is
  the boundary. They also close the one vector admission alone does not — a
  *second*, off-name ConfigMap competing with a node's real report.
  A rejected report is surfaced on the `ReportsAuthentic` condition and a
  Warning event, never silently skipped.

  If the `ValidatingAdmissionPolicy` or its binding API is unavailable or
  cannot be provisioned, the check fails closed before new agent provisioning,
  report collection, or roll-up: `Ready=False / AdmissionPolicyProvisioningFailed`
  and `ReportsAuthentic=Unknown / EnforcementUnavailable`. The last complete
  verdict and time remain frozen. The operator clears an existing agent's
  report Role rules and drains any owner-controlled legacy RoleBinding, then
  removes its DaemonSet. If any revocation step fails,
  `Ready=False / AgentRevocationFailed` records the failure while report
  collection remains stopped.

  The policy also makes the managed-by, source-kind, and source-name labels and
  the node-name annotation immutable on update. Owner-reference-only adoption
  by the operator and a legitimate same-node report refresh remain allowed.

  This relies on the node claim in ServiceAccount tokens and on
  `ValidatingAdmissionPolicy`. Every Kubernetes version Fathom supports has
  both on by default.
- **Hardened and dedicated.** It runs from its own image. Its existing listener
  and port remain for compatibility and `/healthz`; `/metrics` returns 404.
- **Network-isolated.** The operator creates a NetworkPolicy with each
  DaemonSet: listener ingress only from namespaces labeled `metrics: enabled`,
  egress limited to TCP destination ports 443 and 6443. This is a port-only
  filter and does not restrict destination addresses. See
  [Network policies](../reference/network-policies.md) for the label contract
  and CNI caveats.

When you `delete` a `NodeCertificateCheck`, its DaemonSet, ServiceAccount,
Roles, RoleBindings and NetworkPolicy are garbage-collected via their owner
references; its reports stay for the retention window (see above).

### Protect the check's namespace

A report is trusted because of the ServiceAccount token that wrote it. The token
must belong to the check's node-agent ServiceAccount (`<check>-node-agent`, or
`<check>-node-health-agent` for a `NodeHealthCheck`) and carry a claim for the
node being reported.

Any principal that can create pods using that ServiceAccount, or mint tokens for
it that carry a node claim, can obtain that identity and set the check's verdict.
The verdict also reaches any `HealthCheck` and `ClusterHealth` built on it. **The
check's namespace is therefore part of the trust boundary.** Agents also mount
`hostPath` volumes, so the namespace must usually allow the `privileged` Pod
Security Standard, and anyone who can create pods there can mount host paths too.

Restrict the namespace:

- **Use a dedicated namespace for node-scoped checks**, not an application or
  tenant namespace and not the operator's. The examples here use `fathom-system`
  for brevity. Keeping checks out of it lets you enforce the `restricted` Pod
  Security Standard there.
- **Do not bind the built-in `edit` or `admin` ClusterRole in it.** Both allow
  creating pods and ServiceAccount tokens. Check for ClusterRoleBindings that
  grant the same permissions everywhere.
- **Keep these permissions with cluster administrators:**
  - `create`, `update` or `patch` on pods, and on workloads such as Deployments,
    DaemonSets and Jobs
  - `create` on `serviceaccounts/token`
  - `impersonate` on ServiceAccounts
  - `pods/exec` and `pods/ephemeralcontainers`
  - write access to ConfigMaps, where reports are stored
  - write access to Roles and RoleBindings
- **If you enforce this with an admission policy**, exempt each of these only for
  what it does:
  - the operator: ServiceAccounts, ConfigMaps, DaemonSets, Roles and RoleBindings
  - the node-agents: creating and updating ConfigMaps
  - the Kubernetes controllers: pods and ConfigMaps, and deleting everything the
    check owns. Garbage collection removes the agent's DaemonSet, ServiceAccount,
    Role, RoleBinding and NetworkPolicy after the check is deleted, so blocking it
    would leave the agent's permissions behind.
  - the kubelets: ServiceAccount tokens

Writing a check is a privileged action too. Its author chooses which host paths
are mounted, from a fixed allowlist for each kind
([certificate checks](#platform-coverage-and-root-only-certificates),
[health checks](node-health-checks.md#which-path-to-measure)), and whether agents
run on control-plane nodes. For a `NodeHealthCheck`, the author can also turn on host
networking and root with the CRI socket
([what each check costs](node-health-checks.md#what-each-check-costs)). Give
check access only to people you trust with that.

The kustomize install ships the ClusterRoles
`fathom-nodecertificatecheck-editor-role` and
`fathom-nodehealthcheck-editor-role`. Bind them with a RoleBinding in the check's
namespace; a ClusterRoleBinding would allow checks in every namespace. The Helm
chart does not ship them, so create a Role like this one and bind it the same
way:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: node-check-editor
  namespace: node-checks   # your dedicated namespace
rules:
  - apiGroups: ["fathom.skaphos.io"]
    resources: ["nodecertificatechecks", "nodehealthchecks"]
    verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
```

See [Operator RBAC](../reference/operator-rbac.md#trust-boundary) for the
operator's own trust boundary.

## Reference

- [Monitoring & alerting](monitoring.md) — the `fathom_node_certificate_expiry_days`
  gauge and example alert rules.
- [Configuration reference](../reference/configuration.md) — operator flags.
- [API reference](../reference/api.md) — generated, field-level CRD reference.
- [Architecture → NodeCertificateCheckReconciler](../architecture.md) — the
  reconciler and DaemonSet lifecycle in depth.
