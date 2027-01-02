<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Add-on Checks

An `AddonCheck` validates one platform add-on. It picks a built-in **adapter**
with `spec.addonType` and enables one or more **check families** under
`spec.policy`. This guide is the working reference for the eighteen built-in
adapters, their families, and the threshold knobs you'll actually set.

New to the model? Start with [Concepts](concepts.md) and
[Getting started](getting-started.md).

## The shape of an AddonCheck

```yaml
apiVersion: fathom.skaphos.io/v1
kind: AddonCheck
metadata:
  name: <name>
  namespace: <where you keep your checks, e.g. fathom-system>
spec:
  addonType: <cert-manager | coredns | node-local-dns | external-secrets | cilium | external-dns | metrics-server | kube-state-metrics | envoy-gateway | istio | keda | vpa | descheduler | kured | argocd | azure-workload-identity | velero | prometheus-operator>
  interval: 5m          # periodic adapter run cadence; defaults to 5m
  timeout: 30s          # per-run bound; defaults to 30s
  historyLimit: 10      # HealthReports kept per check (min 1)
  policy:
    <family>:
      enabled: true
      namespaces:        # optional; where the add-on's workloads live
        - kube-system
      thresholds:        # string-keyed knobs, family-specific
        someKey: "someValue"
```

Key rules that apply to every adapter:

- **Enable only the families you want.** A disabled or omitted family
  contributes nothing.
- **Thresholds are strings.** Even numeric knobs (`restartWarnCount: "3"`,
  `warnDays: "30"`) are quoted strings — that is the threshold map's type.
- **The overall result is worst-case** across the enabled families, using the
  severity ordering `Pass < Skipped < Warn < Unknown < Fail < Error`. Families
  with [ratio thresholds](#ratio-rollups-tolerating-isolated-failures)
  contribute their ratio verdict to that fold instead of their single worst
  check.
- **Set the name thresholds for renamed installs.** Distributions like RKE2 or
  k3s rename the standard workloads; the thresholds let you point the check at
  the real object names.

## Ratio rollups: tolerating isolated failures

By default one failing resource fails its whole family — worst-of. On a fleet
of hundreds of certificates, external secrets, or Argo CD applications, one
permanently-broken resource then pins the addon verdict at `Fail`. Two
**reserved threshold keys**, valid on any family of any adapter, switch that
family to a ratio rollup:

```yaml
spec:
  addonType: cert-manager
  policy:
    certificates:
      thresholds:
        warnRatio: "1"   # Warn when degraded (Warn+Fail) fraction is above 1%
        failRatio: "5"   # Fail when unhealthy (Fail) fraction is above 5%
```

Semantics, evaluated per family per run:

- Values are percentages in `[0, 100]` — `"5"`, `"5%"`, and `"2.5"` are all
  valid — compared **strictly** ("above"): a fraction exactly at the
  threshold does not escalate, so `"0"` reproduces worst-of exactly.
- `failRatio` compares the **unhealthy** (Fail) fraction; `warnRatio`
  compares the **degraded** (Warn + Fail) fraction. A fleet of warnings can
  reach `Warn` but never `Fail` through ratios.
- Either key alone works; the omitted level keeps worst-of for its outcomes.
- `Skipped` checks are excluded from the population. Any `Error` in the
  family short-circuits to an `Error` verdict — the operator being unable to
  observe resources is never averaged away.
- Only the family and overall rollups change: every per-resource check entry
  still appears in the `HealthReport` unchanged, so the broken resource stays
  findable. Only a
  [very large report](monitoring.md#reports-of-very-large-checks) leaves some out.

Each ratio-evaluated family adds one synthetic entry to the report explaining
its verdict (`details.rollup: "ratio"`, with `population`, `unhealthy`,
`degraded` counts and the configured thresholds):

```yaml
- family: certificates
  result: Pass
  summary: 'ratio rollup: 1 unhealthy, 3 degraded of 200 evaluated, failRatio 5, warnRatio 1 -> Pass'
  details: { rollup: "ratio", population: "200", unhealthy: "1", degraded: "3", failRatio: "5", warnRatio: "1" }
```

Without these keys nothing changes — no defaults ship, and existing checks
keep exact worst-of behavior. An unparsable or out-of-range value is rejected
on the `Accepted` condition (`InvalidPolicy`), never silently ignored. Ratio
rollups are aimed at large fleets; on a family of two resources, one failure
is 50% and will exceed any practical threshold.

## Run cadence

The operator runs an adapter when:

1. the check is first created (`status.lastRunTime` is empty),
2. the check's spec changes (its generation increments),
3. `spec.interval` has elapsed since the last run, or
4. the `fathom.skaphos.io/run-now` annotation changes to a fresh non-empty
   value.

`spec.interval` defaults to `5m` when omitted. A ready check is requeued after
the interval so results keep tracking live cluster state. To force an out-of-band
run, write a new run-now annotation value each time, such as an RFC3339
timestamp or nonce:

```sh
kubectl -n fathom-system annotate addoncheck cert-manager \
  fathom.skaphos.io/run-now="$(date -Iseconds)" --overwrite
```

Periodic runs update `status.lastRunTime`. `HealthReport` history is still a
transition log: the controller creates a new report on the first run or when the
aggregate result changes, and reuses status refreshes for same-result periodic
runs.

## Adapter catalog

| `addonType` | Families | What it validates |
| --- | --- | --- |
| [`cert-manager`](#cert-manager) | `system_health`, `issuer_health`, `certificate_health` | cert-manager workloads, issuers, and certificate expiry/issuance |
| [`coredns`](#coredns) | `system_health`, `dns_resolution` | CoreDNS workloads + real DNS resolution from a workload's vantage point |
| [`node-local-dns`](#nodelocal-dnscache-node-local-dns) | `system_health`, `dns_resolution` | The NodeLocal DNSCache DaemonSet on every schedulable node (per-node gap detection) + resolution through the node-local cache itself |
| [`external-secrets`](#external-secrets) | `system_health`, `secret_sync` | External Secrets Operator workloads + ExternalSecret sync state |
| [`cilium`](#cilium) | `control_plane_health`, `agent_health`, `crd_health` | Cilium operator, per-node agent, and CRDs |
| [`external-dns`](#external-dns) | `system_health`, `crd_health` | external-dns controller workloads + the opt-in DNSEndpoint CRD |
| [`metrics-server`](#metrics-server) | `system_health`, `api_availability` | metrics-server workloads + the aggregated resource-metrics APIService |
| [`kube-state-metrics`](#kube-state-metrics) | `system_health`, `metrics_endpoint` | the KSM exporter workload (every shard, if sharded) + a real scrape of its `/metrics` and self-telemetry endpoints |
| [`envoy-gateway`](#envoy-gateway) | `system_health`, `crd_health`, `gateway_status` | Envoy Gateway controller, Gateway API CRDs, and Gateway conditions |
| [`istio`](#istio) | `system_health`, `ztunnel_health`, `istio_cni_health`, `crd_health` | istiod + its admission webhooks, the ambient data plane, and core mesh CRDs |
| [`keda`](#keda) | `system_health`, `crd_health`, `scaling_health` | KEDA operator/metrics-apiserver/webhook workloads, CRDs, and ScaledObject Ready/Paused state |
| [`vpa`](#vpa) | `system_health`, `crd_health`, `recommendation_health` | VPA recommender/updater/admission workloads, CRDs, and whether VPAs are producing recommendations |
| [`descheduler`](#descheduler) | `system_health`, `policy_validity`, `last_run` | descheduler Deployment or CronJob, DeschedulerPolicy well-formedness, and last-run recency |
| [`kured`](#kured) | `system_health`, `reboot_state` | kured DaemonSet, and whether the reboot lock is wedged or a node has waited too long for a reboot |
| [`argocd`](#argocd) | `system_health`, `sync_health` | Argo CD control-plane workloads and CRDs, and every Application's sync/health state |
| [`azure-workload-identity`](#azure-workload-identity) | `system_health`, `webhook_wiring`, `projection_sanity` | Azure Workload Identity webhook Deployment, its mutating-admission wiring, and whether opted-in pods actually carry the injected federated-token projection |
| [`velero`](#velero) | `system_health`, `storage_health`, `backup_health` | Velero server and CRDs, backup storage availability, and whether every Schedule keeps producing usable backups |
| [`prometheus-operator`](#prometheus-operator) | `system_health`, `crd_health`, `instance_health` | The Prometheus Operator, its optional admission webhook, its CRDs, and the state of every Prometheus, Alertmanager, PrometheusAgent, and ThanosRuler |

### cert-manager

```yaml
spec:
  addonType: cert-manager
  policy:
    system_health:
      enabled: true
      thresholds:
        controllerName: "cert-manager"
        webhookName: "cert-manager-webhook"
        cainjectorName: "cert-manager-cainjector"
        webhookServiceName: "cert-manager-webhook"
        webhookConfigName: "cert-manager-webhook"
        restartWarnCount: "3"
        webhookProbe: "true"
    issuer_health:
      enabled: true
      thresholds:
        kinds: "Issuer,ClusterIssuer"
    certificate_health:
      enabled: true
      thresholds:
        warnDays: "30"
        failDays: "7"
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `system_health` | Core cert-manager Deployments and their pods, required cert-manager CRDs, and (optionally) the webhook Service plus the admission webhook configuration. | `controllerName`, `webhookName`, `cainjectorName`, `webhookServiceName`, `webhookConfigName`, `restartWarnCount`, `webhookProbe` (`"true"` to also probe the webhook; see below) |
| `issuer_health` | `Issuer` and `ClusterIssuer` readiness. | `kinds` (comma-separated, e.g. `"Issuer,ClusterIssuer"`) |
| `certificate_health` | `Certificate` readiness, renewal timing, expiry, issuer references, and secret linkage. | `warnDays` (Warn window), `failDays` (Fail window) |

`webhookProbe: "true"` also creates an `Issuer` and a `Certificate` with a
server-side dry run, which exercises cert-manager's admission webhook without
storing anything. A failed dry run is one of two results:

| Result | Meaning | Causes |
| --- | --- | --- |
| `Fail` | cert-manager is unhealthy. | The API server cannot call cert-manager's webhook (no endpoints, refused connection, TLS error, timeout), the webhook rejects the valid probe object, or the cert-manager CRDs or install namespace are missing. A webhook that hangs counts only if its own timeout (30 seconds by default) expires before `spec.timeout`. |
| `Error` | The probe could not run, so it says nothing about cert-manager. | RBAC or quota refuses the create, another admission webhook or policy rejects the probe object, the API server is throttling or failing, or `spec.timeout` expires first, as it does on a hanging webhook unless it is set above 30 seconds. |

When a webhook or admission policy refuses the probe object, the summary says so
but leaves out its message.

Some of these were `Error` in 0.7.0; see
[RELEASE.md → Add-on result changes in 1.0.0](../../RELEASE.md#add-on-result-changes-in-100).

### CoreDNS

```yaml
spec:
  addonType: coredns
  policy:
    system_health:
      enabled: true
      namespaces:
        - kube-system
      thresholds:
        deploymentName: "coredns"
        serviceName: "kube-dns"
        restartWarnCount: "3"
        autoscalerName: ""        # set if you run a CoreDNS autoscaler
    dns_resolution:
      enabled: true
      thresholds:
        targets: "kubernetes.default.svc.cluster.local"
        probeImage: "ghcr.io/skaphos/fathom-probe:v0.7.0" # x-release-please-version
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `system_health` | CoreDNS Deployment and pods, the `kube-dns` Service and its EndpointSlices, and (optionally) a node-count autoscaler Deployment. | `deploymentName`, `serviceName`, `autoscalerName` (empty disables the autoscaler check), `restartWarnCount` |
| `dns_resolution` | Launches a short-lived **probe pod** per target *in the AddonCheck's namespace* and records each target's outcome plus resolver latency — so DNS is resolved with workload topology, not the operator's. | `targets` (comma-separated names), `probeImage` (per-check override) |

`dns_resolution` runs out-of-process (as do node-local-dns's
`dns_resolution` and kube-state-metrics' `metrics_endpoint`). See
[Probe image](#probe-image) for how the image is resolved, and
[the probe-pod model](../architecture.md#probe-pod-model) for the why.

### NodeLocal DNSCache (node-local-dns)

```yaml
spec:
  addonType: node-local-dns
  policy:
    system_health:
      enabled: true
      namespaces:
        - kube-system
      thresholds:
        daemonSetName: "node-local-dns"
        restartWarnCount: "3"
    dns_resolution:
      enabled: true
      thresholds:
        targets: "kubernetes.default.svc.cluster.local"
        listenAddress: "169.254.20.10"
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `system_health` | The node-local-dns DaemonSet and its pods, plus **per-node gap detection**: every schedulable (uncordoned) node must host a ready cache pod, and the check names the nodes that lack one (`missingNodes`, bounded to 10 names) instead of reporting a bare count mismatch. | `daemonSetName`, `restartWarnCount` |
| `dns_resolution` | Launches a short-lived **probe pod** per target in the AddonCheck's namespace with its resolver pinned to the cache's listen address (`dnsPolicy: None`), so the query is answered by the node-local cache — not by whatever the cluster's default resolver path happens to be. | `targets` (comma-separated **fully qualified** names — no cluster search domains apply under the pinned resolver), `listenAddress` (defaults to the upstream convention `169.254.20.10`), `probeImage`, `probeNamespace` |

This closes the blind spot cluster-level CoreDNS checks cannot see: once
kubelet points pod `resolv.conf` at the node-local cache, a node whose cache
pod is down loses DNS for every workload on that node even while CoreDNS
itself is fully healthy. For the same reason a missing DaemonSet scores
`Fail` (with the absent marker), not `Skipped`. See
[Probe image](#probe-image) for how the probe image is resolved.

### External Secrets

```yaml
spec:
  addonType: external-secrets
  policy:
    system_health:
      enabled: true
      thresholds:
        restartWarnCount: "3"
    secret_sync:
      enabled: true
      thresholds:
        staleMinutes: "60"
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `system_health` | External Secrets Operator controller Deployments and pods, plus the required ESO CRDs. | `restartWarnCount` |
| `secret_sync` | `ExternalSecret` readiness, stale-refresh state, failure reasons, store references, and target-secret linkage. | `staleMinutes` (how long since last successful refresh before a synced secret is considered stale) |

### Cilium

```yaml
spec:
  addonType: cilium
  policy:
    control_plane_health:
      enabled: true
      namespaces:
        - kube-system
      thresholds:
        operatorDeploymentName: "cilium-operator"
        restartWarnCount: "3"
    agent_health:
      enabled: true
      namespaces:
        - kube-system
      thresholds:
        agentDaemonSetName: "cilium"
        restartWarnCount: "3"
    crd_health:
      enabled: true
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `control_plane_health` | The `cilium-operator` Deployment and its pods. | `operatorDeploymentName`, `restartWarnCount` |
| `agent_health` | The `cilium` agent DaemonSet and its pods. | `agentDaemonSetName`, `restartWarnCount` |
| `crd_health` | The core Cilium CRDs are established and serve a supported version (`v2` / `v2alpha1`). | — |

**Cilium treats "not installed" differently.** The cert-manager and External
Secrets adapters `Fail` when a required component is missing. The Cilium adapter
reports `Skipped` (which rolls up green) when Cilium is absent entirely — the
operator Deployment, agent DaemonSet, and CRDs are all missing — so a `cilium`
`AddonCheck` stays quiet on clusters that may or may not run Cilium. A workload
that *exists but is unhealthy* still reports `Fail`. This makes a single Cilium
check safe to ship to a mixed fleet.

### external-dns

```yaml
spec:
  addonType: external-dns
  policy:
    system_health:
      enabled: true
      namespaces:
        - external-dns
      thresholds:
        deploymentName: "external-dns"
        restartWarnCount: "3"
    crd_health:
      enabled: true
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `system_health` | The external-dns controller Deployment and its pods. | `deploymentName` (the Deployment follows the Helm release fullname), `restartWarnCount` |
| `crd_health` | The `dnsendpoints.externaldns.k8s.io` CRD is established and serves `v1alpha1`. | — |

The controller Deployment is required (absent → `Fail`), but the DNSEndpoint
CRD is **optional**: the CRD source is an opt-in external-dns feature, so an
install without it reports `Skipped` with the `absent` detail instead of
failing. DNS record reconciliation outcomes are not checked — `DNSEndpoint`
status carries no conditions, so per-record health is only observable through
external-dns's own metrics and logs.

### metrics-server

```yaml
spec:
  addonType: metrics-server
  policy:
    system_health:
      enabled: true
      namespaces:
        - kube-system
      thresholds:
        deploymentName: "metrics-server"
        restartWarnCount: "3"
    api_availability:
      enabled: true
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `system_health` | The metrics-server Deployment and its pods. | `deploymentName` (the Deployment follows the Helm release fullname), `restartWarnCount` |
| `api_availability` | The aggregated `v1beta1.metrics.k8s.io` APIService exists and reports `Available=True`. | — |

`api_availability` is the check that matters: a TLS-misconfigured or
unreachable metrics-server keeps its pods `Ready` while the APIService goes
`Unavailable` — taking `kubectl top` and HPA scaling with it. Both the
Deployment and the APIService are required; a missing APIService object is a
`Fail` with the `absent` detail.

### kube-state-metrics

```yaml
spec:
  addonType: kube-state-metrics
  policy:
    system_health:
      enabled: true
      namespaces:
        - kube-system
      thresholds:
        workloadName: "kube-state-metrics"
        restartWarnCount: "3"
    metrics_endpoint:
      enabled: true
      thresholds:
        serviceName: "kube-state-metrics"
        metricsPort: "8080"
        telemetryPort: "8081"      # "0" disables the self-telemetry check
        expectedFamilies: "kube_node_info,kube_pod_info"
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `system_health` | The kube-state-metrics workload and its pods. Standard installs run a Deployment; the Helm chart's autosharding mode runs a same-named StatefulSet, which the adapter falls back to — and **every shard** must be ready (a not-ready shard silently drops its slice of every `kube_*` series). | `workloadName` (follows the Helm release fullname), `restartWarnCount` |
| `metrics_endpoint` | Launches a short-lived **probe pod** per endpoint *in the AddonCheck's namespace* to scrape the Service: the main `/metrics` port must return `200` with the `expectedFamilies` metric families present, and the self-telemetry port must serve KSM's own metrics (`telemetryFamilies`, default `kube_state_metrics_build_info`). | `serviceName`, `metricsPort`, `telemetryPort` (`"0"` disables), `expectedFamilies`, `telemetryFamilies` (comma-separated), `probeImage`, `probeNamespace` |

`metrics_endpoint` is the check that matters: a KSM whose pods are `Ready` but
whose endpoint serves an empty or partial body silently breaks every alert
built on `kube_*` series. The workload and Service are required (`Fail` with
the `absent` detail when missing). The self-telemetry scrape is `Skipped` —
not failed — when the Service does not expose the telemetry port (the Helm
chart only exposes it with `selfMonitor.enabled`); on sharded installs,
consider relaxing `expectedFamilies`, since the Service round-robins to a
single shard that serves only its object slice.

### Envoy Gateway

```yaml
spec:
  addonType: envoy-gateway
  policy:
    system_health:
      enabled: true
      namespaces:
        - envoy-gateway-system
      thresholds:
        deploymentName: "envoy-gateway"
        restartWarnCount: "3"
    crd_health:
      enabled: true
    gateway_status:
      enabled: true
      namespaces:
        - edge
        - apps
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `system_health` | The `envoy-gateway` controller Deployment and its pods. | `deploymentName`, `restartWarnCount` |
| `crd_health` | The Gateway API core CRDs (`GatewayClass`, `Gateway`, `HTTPRoute`; `v1`/`v1beta1`) and Envoy Gateway's `EnvoyProxy` CRD (`v1alpha1`) are established. | — |
| `gateway_status` | Every `Gateway` in the policy namespaces reports `Accepted=True` and `Programmed=True`. | — |

Set `gateway_status.namespaces` to wherever your `Gateway` objects live — they
are usually declared outside `envoy-gateway-system` (the default when no
namespaces are given). A cluster with no Gateways yet reports `Skipped`.
Not covered (yet): the dynamically-named per-Gateway proxy Deployments
(`envoy-<ns>-<gateway>-<hash>`) — observe them indirectly through `Programmed`
— and `HTTPRoute` conditions, which live per-parent under `status.parents`
rather than in `status.conditions`.

### istio

```yaml
spec:
  addonType: istio
  policy:
    system_health:
      enabled: true
      namespaces:
        - istio-system
      thresholds:
        restartWarnCount: "3"
        # A revisioned control plane renames all three; override them together:
        # deploymentName: "istiod-1-30"
        # injectorWebhookName: "istio-sidecar-injector-1-30"
        # validatorWebhookName: "istio-validator-1-30-istio-system"
    ztunnel_health:
      enabled: true
      namespaces:
        - istio-system
    istio_cni_health:
      enabled: true
      namespaces:
        - istio-system
    crd_health:
      enabled: true
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `system_health` | The `istiod` Deployment and its pods, plus istiod's admission wiring: the `istio-sidecar-injector` `MutatingWebhookConfiguration` and the `istio-validator-istio-system` `ValidatingWebhookConfiguration` must exist, carry a populated `caBundle`, and point at the `istiod` Service in the family's namespace. | `deploymentName`, `injectorWebhookName`, `validatorWebhookName`, `webhookServiceName`, `restartWarnCount` |
| `ztunnel_health` | The `ztunnel` DaemonSet (ambient L4 node proxy) and its pods. **Optional**: a sidecar-mode mesh reports `Skipped` with the absent marker. | `daemonSetName`, `restartWarnCount` |
| `istio_cni_health` | The `istio-cni-node` DaemonSet and its pods. **Optional**: required for ambient, opt-in for sidecar mode. | `daemonSetName`, `restartWarnCount` |
| `crd_health` | The core `networking.istio.io` (`v1`/`v1beta1`/`v1alpha3`) and `security.istio.io` (`v1`/`v1beta1`) CRDs are established. | — |

The webhook checks are the ones that distinguish "istiod pods Ready" from
"injection and validation actually admit": an unpopulated `caBundle` means
istiod has not patched (or cannot patch) the bundle, so sidecar injection
silently stops. Names assume the default revision in `istio-system`; a
revisioned or relocated control plane is reachable entirely through policy —
`namespaces` redirects the workload and the expected backing service, and
`deploymentName` / `injectorWebhookName` / `validatorWebhookName` override
the renamed objects (`istiod-<rev>`, `istio-sidecar-injector-<rev>`,
`istio-validator-<rev>-<ns>`). Override all three together: with only
`deploymentName` set, the check still reads the default revision's webhooks.
Istio gives the Service the same name as the Deployment, so a webhook whose name
you override is expected to point at `deploymentName`. Set `webhookServiceName`
if your install names the Service differently; it applies to both webhooks.
Version detection follows the same overrides: it resolves through the
`system_health` workload check rather than a fixed address, so a revisioned or
relocated control plane still reports its detected version. Some results differ
from 0.7.0; see
[RELEASE.md → Add-on result changes in 1.0.0](../../RELEASE.md#add-on-result-changes-in-100).
Not covered (yet):
`mesh_status` — proxy-sync / config-distribution anomalies are observable
only through istiod's XDS and metrics endpoints, not the Kubernetes API,
and `PeerAuthentication` carries no status conditions to score.

Either way, **`status.absent`** records how many checks in the most recent run found
their target not installed — the required-absent Fails and the optional-absent Skips
alike. It makes "not installed" queryable and distinct from "unhealthy" (a `Fail`
whose target exists) and "disabled" (a `Skipped` family), so a dashboard can tell an
absent Cilium apart from a broken one without parsing per-check details (SKA-526).

### keda

```yaml
spec:
  addonType: keda
  policy:
    system_health:
      enabled: true
      namespaces:
        - keda
      thresholds:
        webhookConfigurationName: "keda-admission"
        restartWarnCount: "3"
    crd_health:
      enabled: true
    scaling_health:
      enabled: true
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `system_health` | The `keda-operator`, `keda-operator-metrics-apiserver`, and `keda-admission-webhooks` Deployments and their pods, plus the `keda-admission` ValidatingWebhookConfiguration is present and its `caBundle` is populated. | `restartWarnCount`, `webhookConfigurationName` |
| `crd_health` | The `ScaledObject`, `ScaledJob`, `TriggerAuthentication`, and `ClusterTriggerAuthentication` CRDs are Established and serve a supported version. | — |
| `scaling_health` | Every `ScaledObject` (cluster-wide) reports `Ready=True`; a `Ready=False` object is a `Fail` (it is not autoscaling its workload), and a `Paused=True` object is surfaced as a `Warn`. | — |

An `Unknown` `Paused` condition passes: KEDA up to 2.17 reports it on objects
that were never paused. For what changed since 0.7.0, see
[RELEASE.md → Add-on result changes in 1.0.0](../../RELEASE.md#add-on-result-changes-in-100).

KEDA is **Optional**: on a cluster that does not run KEDA every target is
`Skipped` with the `absent` detail rather than a `Fail`, and an empty cluster
yields a `Skipped` `scaling_health`.

### vpa

```yaml
spec:
  addonType: vpa
  policy:
    system_health:
      enabled: true
      namespaces:
        - kube-system
      thresholds:
        restartWarnCount: "3"
    crd_health:
      enabled: true
    recommendation_health:
      enabled: true
      thresholds:
        webhookConfigurationName: "vpa-webhook-config"
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `system_health` | The `vpa-recommender`, `vpa-updater`, and `vpa-admission-controller` Deployments and their pods. | `restartWarnCount` |
| `crd_health` | The `VerticalPodAutoscaler` and `VerticalPodAutoscalerCheckpoint` CRDs are Established and serve a supported version. | — |
| `recommendation_health` | Every `VerticalPodAutoscaler` (cluster-wide) reports `RecommendationProvided=True`, and the `vpa-webhook-config` MutatingWebhookConfiguration is present and wired. A VPA not yet producing a recommendation is a `Warn`, not a `Fail`. | `webhookConfigurationName` |

The recommender is blind without metrics-server; pair this adapter with a
`metrics-server` AddonCheck. VPA is **Optional**: absent targets are `Skipped`
with the `absent` detail.

### descheduler

```yaml
spec:
  addonType: descheduler
  policy:
    system_health:
      enabled: true
      namespaces:
        - kube-system
      thresholds:
        deploymentName: "descheduler"
        cronJobName: "descheduler"
        restartWarnCount: "3"
    policy_validity:
      enabled: true
      thresholds:
        configMapName: "descheduler"
    last_run:
      enabled: true
      thresholds:
        successMaxAge: "24h"
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `system_health` | The descheduler Deployment (loop mode) or CronJob (scheduled mode) is healthy. A real install is one mode or the other, so the mode not in use is `Skipped`. | `deploymentName`, `cronJobName`, `restartWarnCount` |
| `policy_validity` | The DeschedulerPolicy ConfigMap holds a `policy.yaml` that parses as YAML and declares a recognized descheduler apiVersion. Catches the silent no-op where an unparseable policy means nothing is ever descheduled. | `configMapName` |
| `last_run` | The CronJob's last scheduled run completed successfully and is recent. `Skipped` on a Deployment-mode install. | `cronJobName`, `successMaxAge` (a Go duration) |

The policy check is shape-level (valid YAML + recognized apiVersion); it does
not validate individual strategy/plugin names against the running descheduler
release. descheduler is **Optional**: absent targets are `Skipped` with the
`absent` detail.

### kured

```yaml
spec:
  addonType: kured
  policy:
    system_health:
      enabled: true
      namespaces:
        - kube-system
      thresholds:
        daemonSetName: "kured"
        restartWarnCount: "3"
    reboot_state:
      enabled: true
      thresholds:
        lockMaxAge: "1h"
        rebootPendingMaxAge: "24h"
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `system_health` | The `kured` DaemonSet and its pods are Ready. | `daemonSetName`, `restartWarnCount` |
| `reboot_state` | The reboot lock (the `weave.works/kured-node-lock` annotation on the DaemonSet) has not been held past `lockMaxAge` — a wedged lock means reboots have stopped progressing. With `--annotate-nodes` enabled, a node carrying `weave.works/kured-most-recent-reboot-needed` past `rebootPendingMaxAge` has waited too long. | `lockMaxAge`, `rebootPendingMaxAge` (Go durations) |

An idle cluster with no lock held and no node awaiting a reboot yields a quiet
`reboot_state` (the lock check passes; the node scan is `Skipped`). Node-level
reboot detection requires kured's `--annotate-nodes`; without it the node scan
is `Skipped` — the honest signal that the data is not published, not a false
all-clear. kured is **Optional**: absent targets are `Skipped` with the
`absent` detail.

### argocd

```yaml
spec:
  addonType: argocd
  policy:
    system_health:
      enabled: true
      namespaces:
        - argocd
      thresholds:
        restartWarnCount: "3"
    sync_health:
      enabled: true
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `system_health` | The `argocd-application-controller` StatefulSet plus the `argocd-repo-server`, `argocd-server`, and `argocd-redis` Deployments and their pods, and the `Application`, `ApplicationSet`, and `AppProject` CRDs are Established and serve `v1alpha1`. | `applicationControllerName`, `repoServerName`, `serverName`, `redisName`, `restartWarnCount` |
| `sync_health` | Every `Application` (all namespaces unless `policy.sync_health.namespaces` narrows the scan) reports `status.sync.status: Synced` and `status.health.status: Healthy`. `Degraded` and `Missing` are `Fail`s; `OutOfSync`, `Progressing`, `Suspended`, and `Unknown` are surfaced as `Warn`s. | — |

The adapter is **strictly read-only**: it lists Applications through the
Kubernetes API and never annotates, syncs, or refreshes anything, so it can
never trigger reconciliation work. A cluster with Argo CD installed but no
Applications yields a quiet `Skipped` `sync_health`. Names assume a default
install in the `argocd` namespace; a renamed install is reachable through
`policy.namespaces` and the per-component name thresholds. Not covered: the
HA variant's `redis-ha` topology (point `redisName` at
`argocd-redis-ha-haproxy` to cover its proxy Deployment) and the optional
dex/applicationset/notifications controllers.

### azure-workload-identity

```yaml
spec:
  addonType: azure-workload-identity
  policy:
    system_health:
      enabled: true
      namespaces:
        - azure-workload-identity-system
      thresholds:
        restartWarnCount: "3"
        # A repackaged install renames the Deployment:
        # deploymentName: "workload-identity-webhook"
    webhook_wiring:
      enabled: true
      namespaces:
        - azure-workload-identity-system
      # thresholds:
      #   webhookName: "azure-wi-webhook-mutating-webhook-configuration"
    projection_sanity:
      enabled: true
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `system_health` | The `azure-wi-webhook-controller-manager` Deployment and its pods. | `deploymentName`, `restartWarnCount` |
| `webhook_wiring` | The `azure-wi-webhook-mutating-webhook-configuration` `MutatingWebhookConfiguration` exists, every entry carries a populated `caBundle` and points at the `azure-wi-webhook-webhook-service` Service in the family's namespace, and that service has at least one ready endpoint. | `webhookName` |
| `projection_sanity` | Pods labeled `azure.workload.identity/use: "true"` (the webhook's own opt-in `objectSelector`) actually carry the injection the webhook performs at admission: the `azure-identity-token` projected serviceAccountToken volume and the `AZURE_FEDERATED_TOKEN_FILE` env var in every non-init container (init containers are not inspected). Scans the family's namespaces (all namespaces when none are listed) and folds into one bounded result; a cluster with no opted-in pods is `Skipped`. | — |

The projection check is what catches the silent-failure mode the adapter
exists for: the webhook's `objectSelector` only matches labeled pods, so if
the configuration is deleted — or admission stops mutating — labeled pods are
created *without* their federated identity and nothing else in the cluster
ever flags them. Everything here is read-only against the Kubernetes API;
whether the projected token actually exchanges for an Entra ID credential is
a cloud-side concern the adapter deliberately does not claim to verify.

### velero

```yaml
spec:
  addonType: velero
  policy:
    system_health:
      enabled: true
      namespaces:
        - velero
      thresholds:
        restartWarnCount: "3"
    storage_health:
      enabled: true
    backup_health:
      enabled: true
      thresholds:
        backupGrace: "4h"
        # maxBackupAge: "3h"   # off by default; see below
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `system_health` | The `velero` Deployment and its pods, and the 13 CRDs Velero 1.12 and later needs to start are Established and serve the version it uses (`v2alpha1` for `DataUpload` and `DataDownload`, `v1` for the rest). The Helm chart gives node-agent pods the labels the `velero` Deployment selects on. So an unready or restarting node-agent pod is also a `Warn` here, `restartWarnCount` applies to it, and a missing server pod is reported by the Deployment check rather than as "no matching pods". | `deploymentName`, `restartWarnCount` |
| `storage_health` | Every `BackupStorageLocation` is available. | — |
| `backup_health` | Every `Schedule` was accepted by Velero, and the backups it submitted are usable. One result per schedule. | `backupGrace`, `maxBackupAge` |

This check supports Velero 1.12 and later. Velero 1.11 and older do not have
the `DataUpload` and `DataDownload` CRDs, so `system_health` reports `Fail` for
both on those versions.

Storage locations:

| Situation | Result |
| --- | --- |
| `status.phase` is `Available` | `Pass` |
| `status.phase` is `Unavailable` | `Fail` |
| No phase yet, or a phase this version does not know | `Warn` |
| No storage locations | `Skipped` |

Schedules, where the first row that applies decides. "Since" means since the last
usable backup, and a usable backup is `Completed` or `PartiallyFailed`. If no usable backup
is left, failures add up only while backups are at most 32 days apart, because good
backups may have expired in between:

| Situation | Result |
| --- | --- |
| Schedule paused | `Warn` |
| Velero rejected the schedule (`FailedValidation`) | `Fail` |
| `maxBackupAge` is set, and the last usable backup was submitted longer ago than that, or none exists and the schedule is older than that | `Fail` |
| No usable backup exists, and the last one Velero submitted is gone too (expired or deleted) | `Warn` |
| Two or more backups `Failed` or `FailedValidation` since | `Fail` |
| A backup since is still unfinished after six times `backupGrace` (24h by default) | `Fail` |
| A backup since is still unfinished after `backupGrace` | `Warn` |
| One backup `Failed` or `FailedValidation` since | `Warn` |
| Last finished backup `PartiallyFailed` | `Warn` |
| Last finished backup `Completed`, whether or not the next one is in progress | `Pass` |
| No usable backup, one in progress, schedule at most 32 days old | `Pass` |
| No usable backup, one in progress, schedule older than that | `Warn` |
| Velero has not processed the schedule within `backupGrace` of its creation | `Warn` |
| Nothing submitted within 32 days of creation | `Warn` |
| New schedule, nothing submitted yet | `Pass` |
| No schedules | `Skipped` |

If Fathom cannot list an object kind, `maxBackupAge` is empty or not a
duration, or `backupGrace` is longer than `128h`, the family reports `Error`.

Velero reports `PartiallyFailed` when single items or hooks fail, so one broken
workload is a `Warn` and never fails the add-on. On-demand backups are not scored,
and neither are backups being deleted or dated in the future. To stop one broken
schedule among many from failing the family, use
[ratio thresholds](#ratio-rollups-tolerating-isolated-failures).

**Set `maxBackupAge` if you need to know that backups stopped.** Without it,
Fathom judges only what Velero submitted. If Velero runs but submits nothing, an
old good backup still passes. There is no default because none fits every
schedule. The age counts from when Velero submitted the backup, so allow the
interval, plus the time a backup takes including its time in the queue, plus one
missed run if you can tolerate it:

- Hourly backups that take 10 minutes: `maxBackupAge: "3h"`.
- Weekly backups that take up to 12 hours: `maxBackupAge: "192h"` (8 days). Go
  durations have no unit for days.

After a long pause or a restore the newest backup can already be older than the
limit. Expect a `Fail` then, until the next backup finishes.

The value applies to every schedule the check covers. For a mix of cadences, create
one AddonCheck per cadence and pick the schedules with `labelSelector`. Each check
then reads only the backups of the schedules it picks.

- **Retention:** a backup's TTL must outlast the gap to the next backup. A monthly
  schedule with Velero's default 30-day TTL has no backup at all for part of some
  months, which is the "last one is gone too" `Warn`. Failed backups expire too.
  Unless the TTL covers at least two intervals plus the time a backup takes, a
  schedule that always fails can stay at `Warn`. Use a longer TTL or set
  `maxBackupAge`.
- **First run:** without `maxBackupAge`, a schedule that never submits a backup
  passes for its first 32 days, even a daily one. That leaves room for a monthly
  schedule to reach its first run. A quarterly or yearly schedule warns from day
  32 until its first run.
- **Slow schedules:** a quarterly or yearly schedule that always fails is a `Warn`,
  not a `Fail`, once it has no usable backup left. Set `maxBackupAge` to get a
  `Fail`.
- **Long backups:** `backupGrace` also counts from submission. Raise it if a backup,
  with its time in the queue, normally takes longer than 4 hours. A zero or
  unreadable value silently means `4h`, while a bad `maxBackupAge` is an `Error`,
  because that limit is off by default and ignoring it would hide the mistake. The
  longest `backupGrace` is `128h` (six times that is the 32-day window); a longer
  one is an `Error`.
- **Shared storage:** clusters that share a storage location see each other's
  `Backup` objects. Give their schedules different names, or one cluster's backups
  can hide another's failures.
- **Report size:** a run writes one result per CRD (13), per storage location, and
  per schedule, and one for the Deployment and each of its pods. Backups are read
  but never listed. A schedule's result takes about 330 to 530 bytes, so beyond
  about 1,000 failing schedules the report
  [no longer holds every result](monitoring.md#reports-of-very-large-checks). Split
  the check with `labelSelector` to see them all.
- **Scope:** the check is read-only and has no access to Secrets. It does not check
  that the node-agent DaemonSet is fully ready, or look at `Restore` results.

### prometheus-operator

```yaml
spec:
  addonType: prometheus-operator
  policy:
    system_health:
      enabled: true
      namespaces:
        - monitoring
      thresholds:
        # Names for a kube-prometheus-stack release called "kube-prometheus-stack".
        deploymentName: "kube-prometheus-stack-operator"
        webhookConfigurationName: "kube-prometheus-stack-admission"
        restartWarnCount: "3"
    crd_health:
      enabled: true
    instance_health:
      enabled: true
```

| Family | Checks | Key thresholds |
| --- | --- | --- |
| `system_health` | The operator Deployment (`prometheus-operator` in `monitoring` by default) and its pods. When present: the standalone webhook Deployment and its pods, and a populated `caBundle` in the validating and mutating webhook configurations. | `deploymentName`, `webhookDeploymentName`, `webhookConfigurationName`, `restartWarnCount` |
| `crd_health` | The `monitoring.coreos.com` CRDs are Established. A missing one is `Skipped`, and one that does not serve the version the operator uses is a `Warn`; either is a `Fail` when an installed kind needs it (see below). | — |
| `instance_health` | Every `Prometheus`, `Alertmanager`, `PrometheusAgent`, and `ThanosRuler` (all namespaces unless `namespaces` narrows the scan) reports `Reconciled=True` and `Available=True`. | — |

**Set the names for your install.** The default Deployment name fits the upstream
bundle and kube-prometheus; the bundle installs into `default`, so set
`namespaces` for it. kube-prometheus-stack builds its names from the Helm
release. A release called `prometheus`, for example, gets
`prometheus-kube-prometheus-operator` and `prometheus-kube-prometheus-admission`.
A wrong `deploymentName` is a `Fail`.

**The webhook is optional**, so a wrong webhook name is only `Skipped`: Fathom
cannot tell it from a webhook that is not installed. Check the report after you
set one.

- `webhookConfigurationName` (default `kube-prometheus-stack-admission`) is used
  for both the validating and the mutating configuration, which
  kube-prometheus-stack names alike. The upstream examples use three names:
  `prometheus-operator-rulesvalidation`, `prometheus-operator-rulesmutation`, and
  `prometheus-operator-alertmanager-config-validation`. One check covers one of
  them; add another `AddonCheck` with only `system_health` enabled for each of
  the others.
- `webhookDeploymentName` (default `prometheus-operator-admission-webhook`, the
  upstream name) is for a webhook that runs apart from the operator. With
  `admissionWebhooks.deployment.enabled`, kube-prometheus-stack names it after
  the operator Deployment plus `-webhook`.

**CRDs follow the operator.** It starts one controller for each workload kind that
is installed, so an install with only Alertmanager, or only agents, is not a
`Fail`. A controller that starts also needs the kinds it reads, and the operator
cannot run without them:

| Installed CRD | A `Fail` when missing or not serving the needed version |
| --- | --- |
| `Prometheus` | `ServiceMonitor`, `PodMonitor`, `Probe`, `PrometheusRule` (`v1`) |
| `PrometheusAgent` | `ServiceMonitor`, `PodMonitor`, `Probe` (`v1`) |
| `Alertmanager` | `AlertmanagerConfig` (`v1alpha1`) |
| `ThanosRuler` | `PrometheusRule` (`v1`) |

Any other missing CRD is `Skipped`, including a workload kind you use but lost,
because Fathom cannot tell that from a kind you never installed. Look for the
`Skipped` CRD entry in the report, or for a rise in `status.absent`. The count is
rarely zero: a normal kube-prometheus-stack install already has 1, for the
standalone webhook Deployment it does not use.

How `instance_health` scores a condition:

| Condition | Result |
| --- | --- |
| `True` for the current generation | `Pass` |
| `True`, but for an older generation (`details.staleness: StaleObservedGeneration`) | `Warn`: the operator has not evaluated the latest spec |
| `Reconciled=False` | `Fail`: the last reconciliation returned an error |
| `Available=False` | `Fail`: in at least one shard no pod is ready, or its StatefulSet is missing or being deleted |
| `Available=Degraded` | `Warn`: some pods are not ready, as in any rolling update or node drain of a replicated instance |
| Either is `Unknown` | `Warn`: normal after an operator restart, until the first sync |
| The condition is missing | `Warn`: the operator has not processed the object, does not watch its namespace, or is too old to report it (before 0.65 for some kinds) |

The observed status is in the report entry's `details.status`. A kind with no
objects, or whose API is not installed, is `Skipped`.

**Single-replica instances report `Fail` while their pod is replaced**, until the
new pod is ready, because nothing is serving in that time.

To tolerate a few broken instances in a large fleet, set
[`failRatio`](#ratio-rollups-tolerating-isolated-failures) on `instance_health`.
Each instance counts twice, once per condition, so one unavailable instance out
of ten is 1 of 20 checks, or 5%.

Limits to know about:

- **Report size:** each instance adds two results, about 700 bytes together, so
  beyond about 700 instances the report
  [no longer holds every result](monitoring.md#reports-of-very-large-checks). The
  worst are kept, and the verdict and `failRatio` still cover all of them. To see
  every result, split the scan across several `AddonCheck`s with `namespaces` on
  `instance_health`.
- **Paused resources are not flagged.** The operator reports `Reconciled=True`
  for a resource with `spec.paused: true` but does not apply its spec changes.
  `Available` still reflects the running pods.
- **`PrometheusAgent` in DaemonSet mode** (an upstream feature gate) reports
  `Available=False` in operator v0.96.0, because the operator only looks for
  StatefulSets. Put a label of your choice on those agents and exclude it:

  ```yaml
  instance_health:
    enabled: true
    labelSelector:
      matchExpressions:
        - key: example.com/daemonset-agent
          operator: DoesNotExist
  ```

  The selector filters all four kinds, not only agents.
- **No detected version.** kube-prometheus-stack labels the Deployment with the
  chart version, so Fathom leaves `status.detectedVersion` empty rather than
  report the wrong number.

This adapter reads only the Kubernetes API. It does not query Prometheus, and it
cannot read the Secrets these resources refer to. It is separate from the
[`kube-state-metrics`](#kube-state-metrics) adapter and from the chart's
`ServiceMonitor` and `PrometheusRule` options, which expose
[Fathom's own metrics](monitoring.md).

## Probe image

The CoreDNS `dns_resolution` family launches probe pods. The image is resolved
per check with this precedence (highest wins):

```
per-AddonCheck probeImage threshold  >  operator --probe-image  >  adapter fallback
```

So you can:

- set `policy.dns_resolution.thresholds.probeImage` on a single check, or
- set the operator-wide default once with `--probe-image` (Helm:
  `--set probeImage.tag=...`), which is what most teams running a private GHCR
  mirror do.

See [Configuration → Probe image default](../reference/configuration.md#probe-image-default).

## Rolling checks up into ClusterHealth

`AddonCheck.status` is the per-check truth. To get one verdict across many
checks, wrap each in a `HealthCheck` and let a `ClusterHealth` aggregate them:

```yaml
apiVersion: fathom.skaphos.io/v1
kind: HealthCheck
metadata:
  name: cert-manager
  namespace: fathom-system
spec:
  checkRef:
    apiVersion: fathom.skaphos.io/v1
    kind: AddonCheck
    name: cert-manager-system-health
---
apiVersion: fathom.skaphos.io/v1
kind: ClusterHealth
metadata:
  name: platform
spec: {}   # empty spec matches all HealthChecks in all namespaces
```

- One `HealthCheck` per `AddonCheck` you want in the roll-up.
- `ClusterHealth` is cluster-scoped. An empty spec folds in **every**
  `HealthCheck` in the cluster; use `spec.selector` (label selector) and/or
  the namespace filter to scope it:
  - `spec.namespaces` — allowlist (definitive when set)
  - else `spec.excludedNamespaces` — denylist
  - else open (all namespaces)
- Any `HealthCheck` the scope covers contributes to the aggregate, and a
  wrapper may explicitly set `checkRef.namespace` to mirror an `AddonCheck` in
  another namespace — so use RBAC on `HealthCheck` creation plus the aggregate
  namespace filter to control which teams can surface status into a
  cluster-wide aggregate.

> `HealthCheck` can only wrap `AddonCheck` (`checkRef.kind: AddonCheck`). The
> newer `NodeCertificateCheck` kind, where present, reports its own
> status directly and is not aggregated through `HealthCheck`/`ClusterHealth`.

> **Upgrading from a release where `ClusterHealth` was namespaced:** Kubernetes
> cannot change a CRD's scope in place. Delete the old CRD first — this removes
> existing `ClusterHealth` objects — then install the new manifests and
> recreate your aggregates as cluster-scoped objects:
> `kubectl delete crd clusterhealths.fathom.skaphos.io`.

## Troubleshooting

Read the conditions: `kubectl describe addoncheck <name>` shows `Accepted`
and `Ready`. `Accepted=False` means the spec/policy was
rejected and no adapter run happens until it is corrected — the exact problems
are in the `Accepted` condition message. The full status contract is in
[Status and conditions](../reference/status-conditions.md). Common
`Ready=False` reasons:

| Condition reason | Meaning | Fix |
| --- | --- | --- |
| `MissingAdapter` | `spec.addonType` doesn't match a built-in adapter. | Check the spelling; valid values are the `addonType`s in the [adapter catalog](#adapter-catalog). |
| `AdapterLookupFailed` | The registry could not resolve the adapter. | Inspect operator logs; usually a startup/registration issue. |
| `InvalidPolicy` | A `spec.policy` key names a family the adapter doesn't advertise, or a family carries an invalid `labelSelector`. Also sets `Accepted=False`. | Use a family the adapter exposes and a valid selector; the `Accepted` message lists each problem. Editing the spec re-runs the check. |

On the wrapper side, `kubectl describe healthcheck <name>`:

| Condition reason | Meaning |
| --- | --- |
| `TargetNotFound` | `checkRef` points at an `AddonCheck` that doesn't exist in the wrapper namespace, or in the explicit `checkRef.namespace` when one is set. |
| `UnsupportedKind` | `checkRef.kind` is not `AddonCheck`. |

If a check is stuck on a stale result, compare `status.lastRunTime` with
`spec.interval` and the controller logs. To force an immediate run, set a fresh
`fathom.skaphos.io/run-now` annotation value.

## Reference

- [Configuration reference](../reference/configuration.md) — operator flags and
  env vars.
- [API reference](../reference/api.md) — generated, field-level CRD reference.
- [Architecture](../architecture.md) — adapter contract and reconciler detail.

## Stopping a check

There is no pause. To stop a check, delete it; to resume, recreate it (from
Git, which is where it came from). Fathom emits signal and does not own alert
suppression: silence the alert in the alerting stack instead (#262).

Deleting a check does not delete its history: its `HealthReport`s stay for
the retention window (30 days by default, `retention.report_window`), marked
as retained, and `fathomctl reports <kind>/<name>` still lists them. A check
recreated under the same name starts its own history. See
[Report retention](../reference/configuration.md#report-retention).
