<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Fathom Documentation

Fathom is a Kubernetes operator (API group `fathom.skaphos.io`) that validates
the integrity of platform add-ons — cert-manager, CoreDNS, External Secrets
Operator, and others reachable through an adapter. It reconciles `AddonCheck`
resources, runs adapter-defined checks against the cluster, records each run as
an immutable `HealthReport`, mirrors per-check status through `HealthCheck`, and
rolls everything up into a single cluster-wide verdict on `ClusterHealth`.

## Guides — for platform teams

Task-oriented guides for installing and using Fathom live in
[guides/](guides/README.md):

| Guide | What it covers |
| --- | --- |
| [Getting started](guides/getting-started.md) | Install the operator and go from an empty cluster to one cluster-wide verdict in ~15 minutes. |
| [Concepts](guides/concepts.md) | The platform-team mental model: the resource kinds, what drives work vs. aggregates, and result severity. |
| [Add-on checks](guides/addon-checks.md) | Configure `AddonCheck`s for the seventeen built-in adapters — families, thresholds, roll-up, troubleshooting. |
| [Node certificate checks](guides/node-certificate-checks.md) | Scan on-disk X.509 certificates on every node and catch expiry before an outage. *(Newer kind — included in recent builds; not in older ones.)* |
| [Node health checks](guides/node-health-checks.md) | Filesystem headroom, node conditions, kubelet and container-runtime liveness on every node, with an explicit privilege posture per check type. *(Ships from v0.6.0.)* |
| [Monitoring & alerting](guides/monitoring.md) | Consume results via `kubectl`, Prometheus metrics, and tracing; wire alerts and gates. |
| [fathomctl](guides/fathomctl.md) | Install the CLI, install/upgrade/uninstall Fathom itself, list and explain verdicts, walk report history, and trigger a check right now with `run --wait`. |
| [Agent operations](guides/agent-operations.md) | Point an AI agent or automation at a cluster to install and operate Fathom safely — the prescriptive, approval-gated runbook. |

## Reference & internals

| Document | What it covers |
| --- | --- |
| [architecture.md](architecture.md) | The CRD model, the AddonCheck → HealthCheck → ClusterHealth aggregation chain, what each reconciler owns and watches, the adapter contract, the probe-pod model, and the runtime shape. |
| [code-map.md](code-map.md) | A module-by-module tour of the source tree for new contributors. |
| [authoring-adapters.md](authoring-adapters.md) | How to add a new add-on adapter — the declarative `AddonDefinition` path, the Go escape hatch, RBAC declaration, versioning, and a ship-it checklist. |
| [reference/configuration.md](reference/configuration.md) | Every operator option (flag / env var / config file / default) and the precedence rules. |
| [reference/fathomctl.md](reference/fathomctl.md) | The `fathomctl` CLI: global flags, kind aliases, exit codes, `run` propagation and bulk confirmation, the lifecycle verbs (`install`, `upgrade`, `uninstall`, `status`) with their refusals and permissions, and the RBAC roles for CLI users. |
| [reference/api.md](reference/api.md) | Generated CRD API reference for the stable `fathom.skaphos.io/v1` check kinds and the `v1alpha1` runtime definition kinds. |
| [reference/status-conditions.md](reference/status-conditions.md) | Operational status and condition reference: result fields, reasons, freshness, and troubleshooting actions. |
| [reference/capabilities.md](reference/capabilities.md) | Generated list of what each capability is, and every permission it needs. |
| [reference/rbac.md](reference/rbac.md) | Generated per-adapter RBAC matrix and least-privilege impersonation model. |
| [reference/operator-rbac.md](reference/operator-rbac.md) | Per-rule justification of the operator's own roles, an overlay for restricted installs, the namespace-scoping analysis, the trust boundary, and the auxiliary/runtime-created roles. |
| [reference/network-policies.md](reference/network-policies.md) | NetworkPolicy posture for the operator, the node-agent DaemonSet (runtime-managed policy), and probe pods; the `metrics: enabled` label contract. |
| [reference/api-versioning.md](reference/api-versioning.md) | CRD API versioning policy — the maturity ladder (alpha/beta/GA), compatible vs. breaking schema changes, storage/served versions, and deprecation windows. Mirror of the org standard. |

## Architecture Decision Records

The architecturally significant decisions are recorded as ADRs:

- [ADR-0001 — In-process adapter contract](adr/0001-in-process-adapter-contract.md)
- [ADR-0002 — HealthReport as a first-class CRD](adr/0002-healthreport-as-first-class-crd.md)
- [ADR-0003 — Probe-pod model for active in-cluster checks](adr/0003-probe-pod-model.md)
- [ADR-0004 — HealthCheck as a thin wrapper](adr/0004-healthcheck-as-wrapper.md)
- [ADR-0005 — ClusterHealth staleness semantics](adr/0005-clusterhealth-staleness-semantics.md)
- [ADR-0006 — Node metrics through the operator endpoint](adr/0006-node-metrics-through-operator.md)
- [ADR-0007 — Runtime addon-definition loading](adr/0007-runtime-addon-definition-loading.md)
- [ADR-0008 — fathomctl lifecycle through the Helm library](adr/0008-fathomctl-lifecycle-via-helm-library.md)
- [ADR-0009 — Stable v1 with a single served version](adr/0009-stable-v1-single-served-version.md)
- [ADR-0010 — HealthReport retention](adr/0010-healthreport-retention.md)
- [ADR-0011 — Kubernetes version support window](adr/0011-supported-kubernetes-versions.md)

## RFCs

Proposals under discussion, upstream of an ADR. An RFC is a decision being made;
an ADR is one that has been made.

- [RFC-0001 — AddonDefinition as a CRD](rfc/0001-addondefinition-crd.md)
  — make adapters installable rather than compiled in: CRD schema, the RBAC
  escalation analysis, precedence, and runtime loading lifecycle.

## Design & planning

Living planning docs for in-flight epics (draft; not stable references):

- [design/addon-adapters-implementation-plan.md](design/addon-adapters-implementation-plan.md)
  — implementation plan for the Addon Adapters epic (Waves 2–4): a declarative-first
  adapter engine with a Go escape hatch, periodic + on-demand execution, explicit
  absence semantics, per-addon least-privilege clients, version detection, and the
  reframed enabler/sequencing plan.

## Other repository docs

- [`../README.md`](../README.md) — project overview, quick-start install, and
  pointers into these docs.
- [`../AGENTS.md`](../AGENTS.md) — contributor and AI-agent briefing for working
  *on the codebase* (build, test, guardrails). `CLAUDE.md` is a symlink to it.
  For pointing an agent at a cluster to *operate* Fathom, see
  [Agent operations](guides/agent-operations.md).

> The CRD API reference ([reference/api.md](reference/api.md)) is generated.
> Regenerate it with `go -C tools tool task docs:api-ref`; do not hand-edit it.
