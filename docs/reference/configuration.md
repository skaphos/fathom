<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Configuration Reference

Fathom's operator process resolves its runtime configuration with
[cobra](https://github.com/spf13/cobra) + [viper](https://github.com/spf13/viper).
This page documents every option, where it can be set, and its default. The
authoritative source is the `bindings()` table in
[`internal/app/options.go`](../../internal/app/options.go); this page is kept in
sync with it.

## Precedence

For any single option, the highest-priority source that sets it wins:

```
command-line flag  >  environment variable  >  config file  >  built-in default
```

- Flags keep their kubebuilder names (e.g. `--metrics-bind-address`) for
  backwards compatibility with existing deployment manifests.
- A flag only overrides lower-priority sources when it is actually set on the
  command line — viper binds via each flag's `Changed` state, so an unset flag
  falls through to env / config / default.

## Environment Variables

Environment variables are read with the prefix `FATHOM` and the viper key's
dots replaced by underscores, then upper-cased. The rule is:

```
FATHOM_<VIPER_KEY with "." replaced by "_", upper-cased>
```

For example the viper key `metrics.bind_address` is read from
`FATHOM_METRICS_BIND_ADDRESS`. This is configured in `Load` via
`SetEnvPrefix("FATHOM")` and `SetEnvKeyReplacer(".", "_")` with `AutomaticEnv`.

## Config File

- Default path: `/etc/fathom/config.yaml` (`DefaultConfigPath`). Operators
  typically mount this as a ConfigMap.
- Format: any format viper understands (YAML/JSON/TOML); keys mirror the viper
  keys below, nested by the `.` separators (e.g. `metrics.bind_address` becomes
  a `bind_address` key under a `metrics` map).
- **Missing-file behavior:** a missing file at the *default* path is treated as
  "no config" and ignored. A missing file at a path passed explicitly via
  `--config` is a **hard error** — the operator refuses to start. This is
  enforced in `Load` (the `configExplicit` branch).

Example `config.yaml`:

```yaml
metrics:
  bind_address: ":8443"
  secure: true
leader_elect: true
probe_image: "ghcr.io/skaphos/fathom-probe:v0.7.0" # x-release-please-version
node_agent_image: "ghcr.io/skaphos/fathom-node-agent:v0.7.0" # x-release-please-version
```

### Changing the config file

The operator reads the config file once, at startup. Editing it has no effect
until the operator restarts.

- **Helm** restarts it for you: the pod template carries a checksum of
  `config.data`, so a `helm upgrade` that changes `config.data` rolls the
  Deployment. Editing the rendered ConfigMap with `kubectl` does not change the
  checksum, so restart by hand as below (use your release's Deployment name).
- **Kustomize** does not restart it. `config/default` ships no config file; if
  your overlay mounts one from a plain ConfigMap, restart the operator after
  each change:

  ```bash
  kubectl -n fathom-system rollout restart deployment/fathom-controller-manager
  kubectl -n fathom-system rollout status deployment/fathom-controller-manager
  ```

An unknown key in the config file, or an unknown `FATHOM_*` variable, is ignored
without a warning. An unknown flag stops the operator at startup. The metrics
certificate files are the exception to the restart rule: the operator reloads
them when they change.

## Options

Every row below is one entry in `bindings()`. The env var column is derived from
the viper key by the rule above.

| Flag | Viper key | Env var | Default | Meaning |
| --- | --- | --- | --- | --- |
| `--metrics-bind-address` | `metrics.bind_address` | `FATHOM_METRICS_BIND_ADDRESS` | `0` | Address the metrics endpoint binds to (`:8443` HTTPS, `:8080` HTTP). `0` disables the metrics server entirely. |
| `--metrics-secure` | `metrics.secure` | `FATHOM_METRICS_SECURE` | `true` | Serve metrics over HTTPS with the authn/authz filter. `--metrics-secure=false` serves plaintext HTTP. |
| `--metrics-allow-insecure` | `metrics.allow_insecure` | `FATHOM_METRICS_ALLOW_INSECURE` | `false` | Explicit opt-in to expose plaintext metrics on a cluster-routable port (i.e. `--metrics-secure=false` with a non-`0` bind address). Intended for service-mesh-fronted deployments; `Validate` rejects insecure-on-network otherwise. |
| `--metrics-projected-labels` | `metrics.projected_labels` | `FATHOM_METRICS_PROJECTED_LABELS` | empty | Comma-separated (or, in the config file, a list of) check-resource label keys copied onto the `fathom_check_*` gauges as `label_<sanitized key>` — e.g. `app.kubernetes.io/team` becomes `label_app_kubernetes_io_team`. At most 10. A check without the label projects an empty value. See [Monitoring → Projected labels](../guides/monitoring.md#projected-labels). |
| `--metrics-cert-path` | `metrics.cert_path` | `FATHOM_METRICS_CERT_PATH` | _(empty)_ | Directory containing the metrics server certificate. |
| `--metrics-cert-name` | `metrics.cert_name` | `FATHOM_METRICS_CERT_NAME` | `tls.crt` | Metrics server certificate file name. |
| `--metrics-cert-key` | `metrics.cert_key` | `FATHOM_METRICS_CERT_KEY` | `tls.key` | Metrics server key file name. |
| `--health-probe-bind-address` | `health_probe_bind_address` | `FATHOM_HEALTH_PROBE_BIND_ADDRESS` | `:8081` | Address the health probe endpoint (`/healthz`, `/readyz`) binds to. `0` disables it. |
| `--leader-elect` | `leader_elect` | `FATHOM_LEADER_ELECT` | `true` | Enable leader election so only one manager replica is active. On by default; set `--leader-elect=false` for single-process local runs. |
| `--leader-election-id` | `leader_election_id` | `FATHOM_LEADER_ELECTION_ID` | `2d3dbc4f.skaphos.io` | Name of the lease resource used for leader election (must be a DNS-1123 subdomain). |
| `--enable-http2` | `enable_http2` | `FATHOM_ENABLE_HTTP2` | `false` | Enable HTTP/2 for the metrics server. Off by default to mitigate CVE-2023-44487 / CVE-2023-39325. |
| `--probe-image` | `probe_image` | `FATHOM_PROBE_IMAGE` | `ghcr.io/skaphos/fathom-probe:v0.7.0` <!-- x-release-please-version --> | Container image used by adapters that launch probe pods. See [Probe image default](#probe-image-default). |
| `--node-agent-image` | `node_agent_image` | `FATHOM_NODE_AGENT_IMAGE` | `ghcr.io/skaphos/fathom-node-agent:v0.7.0` <!-- x-release-please-version --> | Container image used by the `NodeCertificateCheck` controller for the managed node-agent DaemonSet. See [Node-agent image default](#node-agent-image-default). |
| `--namespace` | `namespace` | `FATHOM_NAMESPACE` | _(empty)_ | Operator namespace where per-addon ServiceAccounts live for adapter impersonation. In-cluster deployments set it from the pod namespace via downward API; empty disables impersonation for local out-of-cluster runs. |
| `--retention-report-window` | `retention.report_window` | `FATHOM_RETENTION_REPORT_WINDOW` | `720h` | How long a deleted check's `HealthReport`s are kept before the operator prunes them (Go duration). `0` prunes them on the first sweep that finds the check gone. See [Report retention](#report-retention). |
| `--retention-report-cap-per-kind` | `retention.report_cap_per_kind` | `FATHOM_RETENTION_REPORT_CAP_PER_KIND` | `500` | Most `HealthReport`s of one check kind a namespace keeps, counting live and deleted checks alike; the oldest are pruned first. Minimum `1`. |
| `--dnscheck-max-concurrent-probes` | `dnscheck.max_concurrent_probes` | `FATHOM_DNSCHECK_MAX_CONCURRENT_PROBES` | `4` | Maximum probe pods a single `DNSCheck` may run at once. See [DNSCheck fan-out](#dnscheck-fan-out). |
| `--tracing-enabled` | `tracing.enabled` | `FATHOM_TRACING_ENABLED` | `false` | Enable OpenTelemetry tracing of reconciles and adapter runs, exported via OTLP/gRPC. Off by default (no-op tracer, ~zero overhead). See [Tracing](#tracing). |
| `--tracing-otlp-endpoint` | `tracing.otlp_endpoint` | `FATHOM_TRACING_OTLP_ENDPOINT` | _(empty)_ | OTLP/gRPC collector endpoint (`host:port`). Empty uses the OTel SDK default (`localhost:4317`) and the standard `OTEL_EXPORTER_OTLP_*` env vars. |
| `--tracing-sampling-ratio` | `tracing.sampling_ratio` | `FATHOM_TRACING_SAMPLING_RATIO` | `1.0` | Head-based trace sampling probability in `[0,1]` for a parent-based ratio sampler. `1.0` samples every root span. |
| `--tracing-insecure` | `tracing.insecure` | `FATHOM_TRACING_INSECURE` | `false` | Disable transport security (plaintext gRPC) to the OTLP collector. Intended for in-cluster collectors fronted by a service mesh. |

> Note: the zap logging flags (e.g. `--zap-log-level`, `--zap-devel`) are also
> registered, but they are bound directly to `zap.Options` via the stdlib `flag`
> package and are **not** routed through viper — they have no env var or config
> key. See the `Zap` field comment in `options.go`.

> The `--webhook-cert-*` flags are deprecated and ignored. See
> [Webhook options removal](../../RELEASE.md#webhook-options-removal).

## Validation

`Options.Validate` runs before the manager starts and rejects internally
inconsistent configuration, including:

- Insecure metrics on a cluster-routable port without `metrics.allow_insecure`
  (SKA-287).
- A `metrics.projected_labels` allowlist with more than 10 keys, a key that is
  not a valid Kubernetes label key, or two keys that sanitize to the same
  metric label (`a.b` and `a_b` are both `label_a_b`).
- A `metrics.cert_path` set without `metrics.cert_name` / `metrics.cert_key`.
- A `metrics.bind_address` or `health_probe_bind_address` that is not a valid
  `host:port` (use `0` to disable; SKA-299).
- A `leader_election_id` that is not a valid DNS-1123 subdomain.
- A `tracing.sampling_ratio` outside the range `[0,1]` (SKA-293).

## Probe Image Default

`--probe-image` (default `ghcr.io/skaphos/fathom-probe:v0.7.0` <!-- x-release-please-version -->,
`DefaultProbeImage` in `options.go`) is the cluster-wide default container image
for adapter probe pods. It is forwarded into each adapter run as
`adapter.Request.ProbeImage`. Adapters resolve the actual image with this
precedence:

```
per-AddonCheck probeImage threshold  >  --probe-image (Request.ProbeImage)  >  adapter-hardcoded fallback
```

The hardcoded fallback (also `ghcr.io/skaphos/fathom-probe:v0.7.0`) lives in the <!-- x-release-please-version -->
CoreDNS adapter so a probe-using check still has an image when neither the
operator default nor a per-check override is set. Operators running a private
GHCR mirror set `--probe-image` once instead of on every `AddonCheck`.

## Node-agent Image Default

`--node-agent-image` (default `ghcr.io/skaphos/fathom-node-agent:v0.7.0`, <!-- x-release-please-version -->
`DefaultNodeAgentImage` in `options.go`) is the cluster-wide image used by the
`NodeCertificateCheck` and `NodeHealthCheck` controllers when they create their
managed node-agent DaemonSets. The one binary serves both kinds, selected per
DaemonSet by `--mode certificates|health`; it is not the operator image and not
the probe image.

With Helm, set `nodeAgent.image.repository` / `nodeAgent.image.tag`. The chart
passes the rendered image to the operator as `--node-agent-image`; it does not
template the node-agent DaemonSet itself.

## DNSCheck Fan-out

A `DNSCheck` evaluates one probe pod per **(target, resolver) pair**. A target
that names a resolver produces one pair; a target that names none is evaluated
against every resolver the check declares. The schema caps this at 16 targets ×
3 resolvers, so a single check can imply up to **48 pairs** — and the pair count
is derivable from the check's own spec, before it ever runs.

`--dnscheck-max-concurrent-probes` (default `4`) bounds how many of those pods
are in flight at once for one check. The cluster-wide ceiling is:

```text
--dnscheck-max-concurrent-probes  ×  the DNSCheck controller's reconcile concurrency
```

Both numbers come from configuration, so the maximum number of probe pods Fathom
can create at any moment is computable without observing a running system.

Lower it where tenant namespaces enforce tight pod quotas; raise it to shorten
runs for checks with many targets. Zero or negative is rejected at startup — it
would stall every check rather than slow it down, since no pair could ever be
launched and every run would report all-`Unknown`.

### Sizing `spec.timeout` against the pair count

`spec.timeout` bounds the **whole run**, not each pair, and the schema requires
it not to exceed `spec.interval`. Pairs are evaluated in batches of at most
`--dnscheck-max-concurrent-probes`, so:

```text
run duration  ≈  fixed overhead  +  ceil(pairs ÷ maxConcurrentProbes) × per-batch cost
```

**Measured** on a single-node kind cluster (Kubernetes 1.36, probe image already
present on the node, default concurrency of 4), resolving in-cluster names
through cluster DNS:

| Pairs | Batches | Run duration |
| --- | --- | --- |
| 4 | 1 | ~6.2s |
| 12 | 3 | ~15.5–18.8s |

That is roughly **6 seconds per batch**, with about 0.7s of fixed overhead paid
once. The cost is dominated by Pod scheduling and startup, not by the DNS query
— which is why it scales with *batches*, not with pairs.

Treat 6s/batch as a **floor, not a budget**. It assumes the probe image is
already on the node; a cluster pulling from a remote registry, a busy scheduler,
or a namespace with admission webhooks will all be slower. Size with headroom:

```text
spec.timeout  ≥  2 × ceil(pairs ÷ maxConcurrentProbes) × 6s
```

Worked examples at the default concurrency of 4:

| Pairs | Batches | Measured floor | Suggested `spec.timeout` |
| --- | --- | --- | --- |
| 1–4 | 1 | ~6s | `30s` |
| 12 | 3 | ~18s | `1m` |
| 24 | 6 | ~36s | `2m` |
| **48** (schema maximum) | 12 | **~72s** | **`3m`** (with `interval ≥ 3m`) |

**A check at the schema's maximum pair count will not complete at the default
`spec.timeout` of 10s.** It truncates: the pairs it never reached report
`Unknown`, the verdict degrades accordingly, and the `Complete` condition goes
`False` naming the count. That is deliberate — a truncated run says so rather
than silently overrunning its bound. Raise `spec.timeout` and `spec.interval`
together, raise `--dnscheck-max-concurrent-probes`, or declare fewer targets.

## Report retention

Deleting a check is the only way to stop it (there is no `spec.paused`), and
a stop must not erase the history an incident review needs. `HealthReport`s
therefore carry no owner reference; the operator keeps a deleted check's
reports for `retention.report_window` (30 days by default), stamping each
with `fathom.skaphos.io/source-deleted-at` the first time it finds the check
gone and pruning them once that stamp is older than the window. A check
recreated under the same name gets a new UID and never inherits, counts or
prunes its predecessor's reports (`fathom.skaphos.io/source-uid`).

Independently of the window, `retention.report_cap_per_kind` (500 by
default) bounds how many reports of one kind a namespace holds, live and
deleted checks together, so a pipeline that creates and deletes a check per
run cannot grow history without bound; the oldest go first, except the
report a live check's `status.lastReportName` names and each live check's
newest report, so a namespace with more live checks of a kind than the cap
holds at most two per live check (more only while several of a check's
reports tie for newest, or while the operator's cache lags the check's
status). Each sweep performs at
most 50 writes and continues a second later if more remain; a namespace
is swept on every check deletion, when the earliest retained report's
window elapses, and hourly otherwise.

Every pass that removes anything increments
`fathom_healthreports_pruned_total{reason="window"|"cap"}` and records one
`ReportsPruned` Event in the namespace; `fathom_healthreports_retained` is the
count still held per namespace and kind. `fathomctl reports <kind>/<name>`
lists a deleted check's reports with a `retained (check deleted …)` marker.
With the Helm chart, set the options through the free-form config file:

```yaml
config:
  enabled: true
  data:
    retention:
      report_window: 168h
      report_cap_per_kind: 200
```

## Operator Namespace and Adapter Impersonation

`--namespace` / `FATHOM_NAMESPACE` tells the operator where its own per-adapter
ServiceAccounts live. In the in-cluster manifests this is injected from the
manager pod namespace with the downward API. When set, `AddonCheck` adapter runs
use an impersonating client for `fathom-addon-<addon>` so each adapter reads
only the resources declared in [RBAC reference](rbac.md).

Leave it empty only for local out-of-cluster runs against a privileged
kubeconfig; empty disables adapter impersonation, and adapters read the API server
directly as the kubeconfig's user. That user needs the grants in the
[RBAC reference](rbac.md) for every add-on you check.

## Tracing

When `--tracing-enabled` is set, the operator installs an OpenTelemetry
TracerProvider and exports spans over OTLP/gRPC (SKA-293). It emits:

- one span per reconcile (`healthcheck.reconcile`, `clusterhealth.reconcile`,
  `addoncheck.reconcile`), tagged with `fathom.kind`, `fathom.namespace`, and
  `fathom.name`, and the `Error` status when the reconcile returns an error; and
- one span per adapter run (`<adapter>.run`, e.g. `coredns.run`), tagged with
  `fathom.adapter`, the aggregate `fathom.outcome`, and
  `fathom.adapter.check_count`. Adapter-run spans nest under the AddonCheck
  reconcile span via context propagation.

Sampling is parent-based on top of a `TraceIDRatioBased` head sampler
(`--tracing-sampling-ratio`), so child spans follow their root's sampling
decision. When tracing is **disabled** (the default) a no-op provider is
installed and no exporter is created, so span creation on the reconcile and
adapter-run hot paths costs effectively nothing.

The `service.name` resource attribute is always `fathom`; `service.version`
reflects the operator's build version. The exporter dials the collector lazily,
so enabling tracing without a reachable collector does not block startup — spans
are buffered and dropped if export keeps failing. On shutdown the provider is
flushed with a bounded timeout so a slow collector cannot stall process exit.

### Collector TLS and headers

Fathom has no options of its own for the collector's CA, a client certificate or
request headers. Set the standard OpenTelemetry variables on the operator
container; the exporter reads them when tracing is enabled. With Helm:

```yaml
config:
  enabled: true
  data:
    tracing:
      enabled: true
      otlp_endpoint: otel-collector.observability.svc:4317
extraEnv:
  # CA bundle that signed the collector's certificate.
  - name: OTEL_EXPORTER_OTLP_CERTIFICATE
    value: /etc/otel-tls/ca.crt
  # Client certificate for mTLS. Set both or neither.
  - name: OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE
    value: /etc/otel-tls/tls.crt
  - name: OTEL_EXPORTER_OTLP_CLIENT_KEY
    value: /etc/otel-tls/tls.key
  # Comma-separated key=value pairs, values percent-encoded,
  # e.g. authorization=Bearer%20<token>
  - name: OTEL_EXPORTER_OTLP_HEADERS
    valueFrom:
      secretKeyRef:
        name: otel-headers
        key: headers
extraVolumes:
  - name: otel-tls
    secret:
      secretName: otel-client-tls
extraVolumeMounts:
  - name: otel-tls
    mountPath: /etc/otel-tls
    readOnly: true
```

With kustomize, patch the same `env`, `volumes` and `volumeMounts` onto the
`manager` container. Use only the variables you need, and keep these points in
mind:

- The files are read once at startup. Restart the operator after rotating them.
- A Secret that does not exist keeps the pod from starting. A certificate file
  that is missing or cannot be parsed does not stop the operator: it is logged
  and skipped.
- A CA or client certificate that loads keeps TLS on even with
  `--tracing-insecure`. If none loads, the connection uses TLS with the system
  roots, or plaintext when insecure is set. Don't set insecure when you send
  credentials.
- A client certificate without its key, or the reverse, is ignored without a log
  message.
- `OTEL_EXPORTER_OTLP_TRACES_*` forms of these variables also work and win over
  the general ones. Set a certificate and its key in the same form; a pair split
  across the two is ignored. `OTEL_EXPORTER_OTLP_TRACES_HEADERS` replaces the
  general headers rather than adding to them.

## Adding a New Option

Extend the `Options` struct and add one row to the `bindings()` table in
`internal/app/options.go`. The flag, viper key, env var, and config-file key are
derived from that single entry, so they stay in sync automatically. Add a
default in `DefaultOptions()` and, if the option can be invalid, a check in
`Validate()`. Document the new row in the table above.
