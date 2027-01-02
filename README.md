# Fathom

**Kubernetes platform-integrity validation operator and CLI.**

Fathom is a Kubernetes operator (`fathom.skaphos.io`) that continuously
validates the integrity of your platform — the add-ons and node-level material
your workloads depend on — and rolls the results into a single, machine-readable
cluster-wide verdict.

It answers questions like *"is cert-manager actually healthy, and are its
certificates going to expire on me?"* or *"is CoreDNS resolving, and are any
node certificates about to lapse?"* — and gives you one object your dashboards,
alerts, and deployment gates can read to know whether the platform is sound.

Fathom **validates** existing add-ons; it does not install or manage them.

## What it checks

- **Add-on health** — built-in adapters for cert-manager, CoreDNS, External
  Secrets Operator, Cilium, external-dns, metrics-server, kube-state-metrics,
  Envoy Gateway, istio, and more. Each adapter runs targeted check families
  (deployment/pod health, DNS resolution, metrics-endpoint scrapes, certificate
  expiry, secret sync, CRD readiness, …).
- **Node health** — the same node-agent, in health mode, measures filesystem
  headroom and probes the kubelet and container runtime on every node, and the
  operator grades each node's own conditions
  (`NodeHealthCheck`, [guide](docs/guides/node-health-checks.md)).
- **Node certificates** — a hardened node-agent DaemonSet scans on-disk X.509
  certificates on every node and warns before an expiring cert can take the
  cluster down.
- **DNS resolution** — short-lived hardened probe Pods verify that names resolve
  (or deliberately do not) through cluster, node, or explicit resolvers.
- **One cluster-wide verdict** — per-check results roll up through
  `HealthCheck` into a cluster-scoped `ClusterHealth` object, with immutable
  `HealthReport` run history for auditing and trend analysis.

## Quick start

Fathom ships an OCI-only Helm chart published to GHCR. Install the operator,
its CRDs, and RBAC with:

```sh
helm install fathom oci://ghcr.io/skaphos/charts/fathom-operator \
  --version X.Y.Z \
  -n fathom-system --create-namespace
```

Replace `X.Y.Z` with a released chart version (plain semver, no leading `v`).
Equivalently, `fathomctl install --create-namespace` with that release's
[`fathomctl`](docs/guides/fathomctl.md) installs the same chart, which it
embeds, and later handles CRD-first upgrades and a complete uninstall.

> **New here?** The [Getting started guide](docs/guides/getting-started.md)
> walks a platform team from an empty cluster to one cluster-wide verdict in
> about fifteen minutes, with full explanation at each step. Start there.

A minimal `AddonCheck` that watches cert-manager's core system health:

```yaml
apiVersion: fathom.skaphos.io/v1
kind: AddonCheck
metadata:
  name: cert-manager-system-health
spec:
  addonType: cert-manager
  interval: 5m
  timeout: 30s
  policy:
    system_health:
      enabled: true
    issuer_health:
      enabled: true
    certificate_health:
      enabled: true
      thresholds:
        warnDays: "30"
        failDays: "7"
```

To turn an `AddonCheck`, `DNSCheck`, `NodeCertificateCheck`, or `NodeHealthCheck` into a
cluster-wide signal, wrap it in a `HealthCheck` and select it from a
`ClusterHealth`. See
[Add-on checks](docs/guides/addon-checks.md) for every adapter, its check
families, and thresholds, [DNS checks](docs/guides/dns-checks.md) for DNS
authoring and troubleshooting, and [Concepts](docs/guides/concepts.md) for how
the specialized-check → `HealthCheck` → `ClusterHealth` chain fits together.

## Documentation

Full documentation lives in [`docs/`](docs/README.md).

**Platform teams — start with the guides:**

- [Getting started](docs/guides/getting-started.md) — install the operator and
  reach one cluster-wide verdict in ~15 minutes.
- [Concepts](docs/guides/concepts.md) — the mental model for using Fathom.
- [Add-on checks](docs/guides/addon-checks.md) — configure checks for
  cert-manager, CoreDNS, External Secrets, Cilium, external-dns, metrics-server,
  kube-state-metrics, Envoy Gateway, istio, and more.
- [DNS checks](docs/guides/dns-checks.md) — author DNS expectations, choose a
  resolver, aggregate the verdict, and diagnose failures.
- [Node certificate checks](docs/guides/node-certificate-checks.md) — scan
  on-disk certificates on every node.
- [Monitoring & alerting](docs/guides/monitoring.md) — metrics, tracing,
  alerts, and deployment gates. Every check exports a current-result gauge
  (`fathom_check_result`) and a staleness timestamp, records Kubernetes Events
  on result transitions and failures (`kubectl describe` shows the story). The
  metric names and labels are the contract; failing/stale alert rules are
  provided as an opt-in **sample** `PrometheusRule` to adapt, not as policy
  (`metrics.prometheusRule.enabled` in the Helm chart, which also has
  Dynatrace and Sumo Logic scrape presets).

**Reference and internals:**

- [Architecture](docs/architecture.md) — CRD model, the
  specialized-check → HealthCheck → ClusterHealth aggregation chain,
  reconcilers, adapter contract, probe-pod model.
- [API reference](docs/reference/api.md) — generated CRD reference for the
  stable `fathom.skaphos.io/v1` check kinds and the alpha runtime definition
  kinds.
- [Status and conditions](docs/reference/status-conditions.md) — operational
  meaning of status fields and condition reasons.
- [Configuration reference](docs/reference/configuration.md) — every flag, env
  var, and config-file key.
- [Permissions by capability](docs/reference/capabilities.md) — every role a
  default install has, and what it grants.
- [RBAC reference](docs/reference/rbac.md) — generated least-privilege adapter
  permission matrix.
- [Operator RBAC](docs/reference/operator-rbac.md) — per-rule justification of
  the operator's own roles, the namespace-scoping analysis, and the trust
  boundary.
- [Network policies](docs/reference/network-policies.md) — operator, node-agent,
  and probe-pod NetworkPolicy posture, and the `metrics: enabled` label
  contract.
- [Code map](docs/code-map.md) — internal package tour for contributors.
- [Architecture Decision Records](docs/adr/) — ADR-0001 … ADR-0011.

**Automating Fathom?** If you are pointing an AI agent or automation at a
cluster to install or operate Fathom, see the prescriptive
[agent operations runbook](docs/guides/agent-operations.md).

## Installation details

Fathom supports Kubernetes 1.35 to 1.37: the version it is built and tested
against and the two before it
([ADR 0011](docs/adr/0011-supported-kubernetes-versions.md)). The chart and
`fathomctl` refuse older clusters; see
[Kubernetes version](docs/guides/getting-started.md#kubernetes-version).

The chart carries the nine `fathom.skaphos.io` CRDs in its native `crds/`
directory. Helm installs CRDs on first install only and never upgrades or
removes them, so with plain Helm, apply new CRDs with `kubectl` before a
breaking `helm upgrade`. Releases after 0.7.0 attach them to the GitHub Release
as `crds.yaml`; see
[Verify and apply crds.yaml](RELEASE.md#verify-and-apply-crdsyaml).

`fathomctl install`, `upgrade`, `uninstall` and `status` manage the same chart,
embedded in each `fathomctl` at its own version, as a Helm release that `helm`
can read. `install` and `upgrade` apply every CRD and wait for it to be
Established before rolling out the operator, refusing incompatible CRD changes
the release does not sanction and upgrades that skip a required intermediate
release. `uninstall` also removes the objects the operator created at run
time, keeping CRDs and resources unless `--purge-crds` is given. See
[Install, upgrade and remove Fathom](docs/guides/fathomctl.md#install-upgrade-and-remove-fathom).

The probe is not a separate Deployment; the operator launches it as short-lived
pods. With Helm, point at a specific probe build with
`--set probeImage.tag=vX.Y.Z` (defaults to the chart's appVersion);
`fathomctl` sets every image value from its own release and refuses
overrides. Metrics are served over HTTPS on `:8443`
using controller-runtime's built-in authn/authz filter; see
`deploy/helm/fathom-operator/values.yaml` for the full value reference.

The chart's CRDs come from `config/` (kustomize stays the source of truth), and
its roles from the same source as the ones there: the operator's RBAC markers and
the adapters' declared rules. Regenerate the derived bits with
`go -C tools tool task helm:sync`.

Each addon adapter runs under its **own least-privilege ServiceAccount**: the
operator holds no addon read permissions and instead impersonates a per-addon
ServiceAccount for each check, so an adapter reads exactly what it declares. The
per-addon ServiceAccounts, their ClusterRoles, and the operator's `impersonate`
Roles, one per adapter, are generated from the adapters (`task gen:addon-rbac`); the
full permission matrix is [`docs/reference/rbac.md`](docs/reference/rbac.md).

## Spec validation

Check specs are validated at two layers; mistakes are rejected as early as
they can be expressed.

**At admission** (`kubectl apply` fails immediately):

- `spec.interval` must be at least **10s** and `spec.timeout` at least **1s**
  on `AddonCheck`, `DNSCheck`, `NodeCertificateCheck`, and `NodeHealthCheck`
  (and `timeout` may not exceed `interval`; for `NodeHealthCheck` an omitted
  `interval` counts as its 5m default in that comparison). This stops a `1m` → `1ms` typo from hot-looping the operator.
  Objects stored before these floors existed keep running — the operator
  clamps their effective cadence up to the floors and says so with a Warning
  `CadenceClamped` event and an `Accepted=True/SpecClamped` condition naming
  the configured and effective values.
- `AddonCheck.spec.policy` structure: at most 32 families, family keys are
  1–63 lowercase alphanumerics with interior `-`/`_`; at most 64 `namespaces`
  entries, each a valid namespace name; at most 16 `thresholds` keys (values
  up to 64 characters), with `warnDays`/`failDays` requiring whole numbers and
  `warnRatio`/`failRatio` requiring percentage-shaped values — at most three
  integer digits, up to two decimals, optional trailing `%` (e.g. `"99.5"` or
  `"99.5%"`). Threshold keys the schema does not know are **not** rejected at
  admission — they belong to the adapter.

**At reconcile time** (the check's `Accepted` condition turns `False` with
reason `InvalidPolicy` before anything runs):

- Family names the selected adapter does not support, and threshold keys it
  does not advertise.
- Label selector structure and label syntax (`policy.<family>.labelSelector`)
  — a CEL admission rule for this exceeds the API server's validation cost
  budget, so it is enforced here instead.
- Threshold semantics: the 0–100 range of `warnRatio`/`failRatio` and
  cross-key rules.
- Adapter contract coordination: either ratio key requires adapter contract
  `1.1.0` or newer. An older 1.0 adapter still loads and runs policies without
  these keys, but a ratio-bearing policy is rejected before the adapter runs so
  a formerly private threshold meaning cannot be reinterpreted by the engine.

## DNS checks

A `DNSCheck` asserts that names **resolve** — or deliberately **do not** — from
one or more vantage points. A healthy CoreDNS Deployment and a cluster that can
actually resolve names are different claims; this checks the second.

Resolution runs in a short-lived, hardened probe Pod **inside the check's own
namespace**. That is deliberate: it makes a check author's reach exactly their
existing reach, so the namespace's own NetworkPolicy governs the query and no
separate allowlist of permitted resolver addresses is needed.

```yaml
apiVersion: fathom.skaphos.io/v1
kind: DNSCheck
metadata:
  name: cluster-dns
spec:
  interval: 1m
  timeout: 30s
  targets:
    - name: kubernetes.default.svc.cluster.local   # recordType defaults to Host
    - name: decommissioned.example.com.
      absent: true                                  # assert it is really gone
```

- **Record kinds**: `Host` (either address family), `A`, `AAAA`, `CNAME`, `SRV`,
  `PTR`. Expected answers match by *containment*, so round-robin records that
  return supersets do not fail the check.
- **Vantage points**: cluster DNS, the node's own resolver, or an explicitly
  addressed upstream. A target naming none is evaluated against *every* declared
  vantage point, so the unit of everything — results, metrics, cost — is the
  **(target, vantage point) pair**.
- **A resolution failure is a `Fail`, not an `Error`**, and an unreachable
  resolver never satisfies `absent: true` — that is a network fault, not proof a
  name was retired.
- **Per-target metrics**: `fathom_dnscheck_target_result` lets you alert on the
  single name that broke rather than on the check as a whole.

Sizing matters once a check covers many names: `spec.timeout` bounds the *whole
run*, and pairs are evaluated in bounded batches. See
[DNSCheck fan-out](docs/reference/configuration.md#dnscheck-fan-out) for measured
per-batch costs and the resulting timeout guidance. For complete authoring,
resolver, aggregation, evidence, and troubleshooting examples, see the
[DNS checks guide](docs/guides/dns-checks.md).

## Node certificate checks

A `NodeCertificateCheck` continuously scans **on-disk X.509 certificates on each
node** and reports time-to-expiry before an expiring certificate can take the
cluster down. The operator runs the scan via a dedicated, hardened node-agent
DaemonSet (`cmd/node-agent`, built from `Dockerfile.node-agent` — its own image,
distinct from the operator and probe images). Each agent reads the configured
paths over **read-only `hostPath` mounts** and publishes a per-node result.
The operator rolls accepted reports up into a `HealthReport` and exports the
minimum known expiry per check and node as
`fathom_node_certificate_expiry_days` through its authenticated metrics
endpoint. Certificate paths, subjects, and issuers are not metric labels.

```yaml
apiVersion: fathom.skaphos.io/v1
kind: NodeCertificateCheck
metadata:
  name: node-certificates
spec:
  # Omit paths to use the built-in, distribution-agnostic default set
  # (kubeadm/k3s/RKE2/etcd/kubelet locations); paths absent on a node are
  # skipped, never failed. Or pin explicit files/directories:
  paths:
    - /etc/kubernetes/pki
    - /etc/kubernetes/admin.conf
    - /var/lib/kubelet/pki
  warnDays: 30      # <= this many days to expiry -> Warn
  criticalDays: 7   # <= this many days (or expired) -> Fail
  interval: 1h
  # includeControlPlaneNodes: true   # opt in to scan control-plane certs
```

Paths are restricted to an operator-approved allowlist (`/etc/kubernetes`,
`/var/lib/kubelet`, `/etc/etcd`, `/var/lib/etcd`, `/var/lib/rancher`), and the
agent schedules on control-plane nodes only when `includeControlPlaneNodes: true`
is set — where the kubeadm apiserver/etcd certificates live.

The agent defaults to non-root (uid 65532); it reads world-readable certificate
files (e.g. kubeadm's `*.crt`, mode `0644`) and silently skips root-only
material it cannot read (e.g. `etcd` keys). Configure the DaemonSet image once,
cluster-wide, via `--node-agent-image` / `FATHOM_NODE_AGENT_IMAGE`. See the
[Node certificate checks guide](docs/guides/node-certificate-checks.md) for the
full walkthrough.

## Node health checks

A `NodeHealthCheck` asserts **node-local health signals on each node**:
filesystem headroom (bytes and inodes) against thresholds, the node's own
status conditions, kubelet health, and container-runtime liveness. It reuses
the node-agent DaemonSet in health mode; the operator grades the node
conditions itself and rolls every node into one `HealthReport` with a
per-node result list in `status`.

`metadata.name` is limited to 63 characters because the check name is carried
in resource labels. If the shared report-authenticity admission policy cannot
be used, both node-scoped checks stop before provisioning or consuming reports
and retain their last complete verdict (`Ready=False /
AdmissionPolicyProvisioningFailed`, `ReportsAuthentic=Unknown /
EnforcementUnavailable`). The controller attempts to clear scoped report
permissions and delete any existing agent before returning the policy error.
If either revocation step fails, `Ready=False / AgentRevocationFailed` reports
that failure alongside the admission error; reports are not consumed until
enforcement recovers.

Node-agents receive namespace-scoped ConfigMap creation plus `get`/`update`
only on canonical report names for their current DaemonSet pods. Admission
also requires the exact ServiceAccount derived from each report's immutable
source labels and a matching node-bound token claim.

Each node-scoped check owns that report Role and RoleBinding in its namespace;
the operator no longer provisions the legacy shared node-agent ClusterRole or
its per-check bindings. Existing installations retain the old ClusterRole while
the controller migrates owner-controlled bindings; administrators may clean it
up after all checks have migrated and external RoleBindings and
ClusterRoleBindings have been checked.

```yaml
apiVersion: fathom.skaphos.io/v1
kind: NodeHealthCheck
metadata:
  name: node-health
spec:
  interval: 5m
  checks:
    - type: DiskHeadroom
      path: /var/lib/kubelet
      warnPercentFree: 20      # <= this -> Warn
      criticalPercentFree: 10  # <= this -> Fail
    - type: InodeHeadroom
      path: /var/lib/kubelet
    - type: NodeCondition      # Ready=True; Memory/Disk/PIDPressure=False
    # - type: KubeletHealthz   # needs hostNetwork on the agent
    # - type: ContainerRuntime # needs the CRI socket mounted + root
```

The five check types are **not equal in what they cost**: headroom checks keep
the agent's hardened profile, `NodeCondition` needs a cluster-scoped `get` on
nodes for the operator, `KubeletHealthz` puts the agent on the host network,
and `ContainerRuntime` runs it as root with the socket mounted. The operator
grants each privilege only when a check of that type is present and reports
the posture in effect on the check's `AgentPrivileged` condition. Node-detail
health metrics are also served by the authenticated operator endpoint. See the
[Node health checks guide](docs/guides/node-health-checks.md).

## Probe pods

Fathom has a shared lightweight probe-pod path under `internal/probe` plus a
tiny Go probe binary in `cmd/probe`. The probe image is built from
`Dockerfile.probe` and runs on `scratch` as a static binary with no shell or
package manager. Supported probe modes:

- `dns` — resolve a DNS name from inside the probe Pod
- `tcp-connect` — attempt a TCP connection to a target/port
- `tcp-listen` — run a TCP listener for peer connectivity tests

The shared pod builder applies a default hardening profile (no service account
token, non-root UID, read-only root filesystem, all capabilities dropped, no
privilege escalation, runtime-default seccomp, small CPU/memory requests) and
supports pod anti-affinity so network checks can place client/server probe Pods
on different nodes.

## fathomctl

`fathomctl` is the command-line client: one consistent view of every check's
verdict, an explanation of why, the report history, and a `run --wait` that
asks the operator to validate a check right now and exits by the verdict, so
it works as a pipeline gate.

```sh
fathomctl ls -A                                  # every kind, every verdict
fathomctl describe dnscheck/cluster-dns          # why it has that verdict
fathomctl reports addoncheck/coredns --since 24h # what changed, when
fathomctl run healthcheck/coredns --wait         # check again now; exit 1 on Fail
fathomctl install --create-namespace             # install this release into fathom-system
fathomctl upgrade --dry-run                      # plan an upgrade to this release; change nothing
fathomctl status                                 # installed version, readiness, CRD currency
```

Each release attaches signed, attested archives for Linux, macOS, and Windows
on amd64 and arm64; the CLI is never published as an image. Install and
verification steps are in the [fathomctl guide](docs/guides/fathomctl.md);
the flag-level contract is in the
[fathomctl reference](docs/reference/fathomctl.md).

### Runtime add-on definitions (qualification preview)

`AddonDefinition` supplies ordered, typed checks under a dedicated reader
ServiceAccount. `fathomctl definition render` prepares offline manifests with
reviewable grants and an incomplete binding template; after installing the
definition and ServiceAccount, `definition bind` captures their live UIDs and
prints a disabled binding. Neither command applies resources. Runtime loading is
off by default; opt-in uses `--runtime-loading-enabled` and requires leader
election and the operator namespace. Helm exposes `runtimeLoading.enabled`,
which defaults to false. Use the [runtime definition operations guide](docs/guides/addon-definitions.md)
for the staged install, target-release collision preflight, independent Lease
drain verification and rollback. Full real-cluster qualification and the
separate [#256 ratio-contract decision](https://github.com/skaphos/fathom/issues/256)
remain release blockers.

## Contributing & development

Contributor and AI-agent build/test/coding guardrails live in
[`AGENTS.md`](AGENTS.md) (symlinked as `CLAUDE.md`). The contributor workflow —
branch naming, DCO sign-off, and PR expectations — is in
[`CONTRIBUTING.md`](CONTRIBUTING.md). New to the source tree? Start with the
[code map](docs/code-map.md).

## License

Fathom is licensed under the terms in [`LICENSE`](LICENSE); the repository is
[REUSE](https://reuse.software/)-compliant (see [`LICENSES/`](LICENSES/)).

---

Skaphos is a project of [Rillan AI LLC](https://skaphos.io), a Missouri
limited liability company. © 2026 Rillan AI LLC. Released under
the [MIT License](LICENSE).
