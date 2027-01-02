<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Authoring an Adapter

This guide is for **contributors adding a new add-on to Fathom** — a new value
for `AddonCheck.spec.addonType` that validates some platform component
(external-dns, metrics-server, Argo CD, …). It covers the two ways to write an
adapter, the checks you can express, how to declare least-privilege RBAC, and
the versioning and release expectations your PR must meet.

If instead you *run* Fathom and want to configure existing adapters, you want
[Add-on checks](guides/addon-checks.md), not this page. For the runtime shape —
reconcilers, the AddonCheck → HealthCheck → ClusterHealth chain, the probe-pod
model — see [architecture.md](architecture.md).

> **Packaging today.** Adapters are **compiled into the operator**: a definition
> is a Go literal, registered in [`BuiltInAdapters()`](../internal/app/run.go).
> A runtime `AddonDefinition` CRD / ConfigMap catalog is a later phase (see the
> [implementation plan](design/addon-adapters-implementation-plan.md) §2.1). So
> "authoring an adapter" means opening a PR against this repo, not shipping a
> sidecar. The contract in [`pkg/adapter`](../pkg/adapter) is nonetheless
> versioned as if adapters were external, so the seam stays honest.

## Two ways to add an adapter

| Path | Use it when | Cost |
| --- | --- | --- |
| **A — declarative `AddonDefinition`** *(default, start here)* | The add-on's health is "operator workloads healthy + CRDs established + managed-CR `status.conditions` in the expected state." | A data literal + an e2e spec. No new Go check logic. |
| **B — Go adapter** *(escape hatch)* | You need something the evaluators can't express: an **active probe** (create a pod / issue a dry-run request) or a **bespoke API call**. Present-or-absent topology (istio ambient-vs-sidecar) and webhook wiring are declarative now — `Absence: Optional` and `WebhookCheck`. | A full Go type implementing the [`Adapter`](../pkg/adapter/adapter.go) interface. |

This is an **authoring-time choice, not a runtime fallback**: each `addonType`
is served by exactly one registered adapter. The reconciler just looks the
adapter up by `addonType`, and the registry rejects two adapters that claim the
same type — a declarative `Engine` and a Go adapter can't both answer for one
add-on. Whether that single adapter is a declarative `Engine` or a Go type is
your call. Of the eighteen built-ins, **CoreDNS** (DNS-resolution probe pod),
**NodeLocal DNSCache** (`node-local-dns`; per-node coverage + a probe pod
pinned to the cache's resolver), **kube-state-metrics** (metrics-scrape probe
pod), and **cert-manager** (admission dry-run `create`) are Go;
**External Secrets**,
**Cilium**, **external-dns**, **metrics-server**, **Envoy Gateway**, **Istio**,
**KEDA**, **VPA**, **descheduler**, **kured**, **Argo CD**,
**azure-workload-identity**, **Velero**, and **Prometheus Operator** are
declarative. Default to Path A and only reach for Go when a check genuinely
can't be a read-and-compare.

---

## Path A — write an `AddonDefinition`

An [`AddonDefinition`](../internal/adapter/declarative/definition.go) is the
complete description of one adapter as data. `declarative.MustEngine(def)`
turns it into an `adapter.Adapter`; the engine reproduces the hand-written
adapters' behavior check-for-check.

### Top-level shape

```go
declarative.AddonDefinition{
    AddonType:         "external-dns",         // identity + spec.addonType match key
    AdapterVersion:    "0.1.0",                // this adapter's own SemVer
    Optional:          false,                  // absent add-on -> Fail (default) vs Skipped
    VersionSource:     &declarative.VersionSource{ /* … */ }, // optional release-version detection (references a WorkloadCheck)
    SupportedVersions: "",                     // optional semver RANGE to gate the detected version
    Families:          []declarative.FamilyDefinition{ /* … */ },
    RBAC:              []adapter.PolicyRule{ /* least-privilege reads — see below */ },
}
```

| Field | Meaning |
| --- | --- |
| `AddonType` | The adapter's `Name()`, its single capability, and the `AddonCheck.spec.addonType` match key. Required. |
| `AdapterVersion` | The adapter's own SemVer, surfaced as `Version()`. Bump it when you change what the adapter checks. |
| `Optional` | Makes every component default to the `Optional` posture (a not-installed target → `Skipped`, not `Fail`). Set it for add-ons that may legitimately be absent on a cluster (Cilium on a non-Cilium cluster). A component's own `Absence` always overrides this. |
| `VersionSource` | References the `WorkloadCheck` whose version reports the installed add-on release, via `FromFamily` (+ `FromComponent` when that family has more than one workload). Detection reuses that check's resolved address, so it follows the same `policy.namespaces` and name-threshold overrides. `nil` disables detection. |
| `SupportedVersions` | A Masterminds/Helm semver **range** (`">=1.14 <2.0"`) the detected release version is gated against. Empty = detect-and-surface only, never `Warn`. This is the add-on *release* version — **not** the per-CRD served-API versions below. |
| `Families` | The check families, evaluated in slice order. `Families[0]` is the "primary" family (where the all-disabled sentinel is emitted). |
| `RBAC` | The least-privilege grants the engine's reads need. This is the **enforced blast radius**, not documentation — see [Declare your RBAC](#declare-your-rbac). |

### Families and check types

A `FamilyDefinition` is one policy-keyed family (`spec.policy.<name>`). It holds
typed slices of checks, evaluated in a **fixed within-family order: Workloads →
CRDs → ManagedResources → Fields → APIServices → Webhooks → CronJobs →
ConfigMaps → Annotations**.

```go
declarative.FamilyDefinition{
    Name:           adapter.Family("system_health"),
    DefaultEnabled: true,   // runs when the AddonCheck policy names no families
    Workloads:      []declarative.WorkloadCheck{ /* … */ },
    CRDs:           []declarative.CRDCheck{ /* … */ },
    ManagedResources: []declarative.ConditionCheck{ /* … */ },
    Fields:         []declarative.FieldCheck{ /* … */ },
    APIServices:    []declarative.ConditionCheck{ /* … */ },
    Webhooks:       []declarative.WebhookCheck{ /* … */ },
    CronJobs:       []declarative.CronJobCheck{ /* … */ },
    ConfigMaps:     []declarative.ConfigMapCheck{ /* … */ },
    Annotations:    []declarative.AnnotationStalenessCheck{ /* … */ },
    PodProjections: []declarative.PodProjectionCheck{ /* … */ },
}
```

Family gating: a `nil` policy enables every `DefaultEnabled` family; a non-nil
policy that omits the family key disables it; a present entry is gated by its
`enabled`, which defaults to `true` when omitted. For collection checks, an
empty `policy.namespaces` scans every namespace the adapter can read; explicit
entries narrow that scope. Named singleton checks continue to use their
`DefaultNamespace` when no namespace is supplied.

#### `WorkloadCheck` — a controller singleton (+ its pods)

Verifies one `Deployment` / `DaemonSet` / `StatefulSet` and, optionally, its
pods (readiness + restart-warn). Generalizes the `checkDeployment` / `checkPods`
logic across all three kinds.

| Field | Purpose |
| --- | --- |
| `Kind` | `KindDeployment` / `KindDaemonSet` / `KindStatefulSet`. |
| `DefaultNamespace` | Used when `policy.namespaces` is empty. |
| `NameThresholdKey` / `DefaultName` | Let operators point the check at a renamed workload (RKE2/k3s) via a threshold; `DefaultName` is the fallback. |
| `Component` | Recorded in `Details["component"]`. |
| `Absence` | `Required` (→ `Fail`) or `Optional` (→ `Skipped`) when the workload is not found. Overrides the addon-wide `Optional`. |
| `CheckPods` | Enables the selector → ready → restart-warn sub-check (uses the workload's own selector; `policy.labelSelector` is intentionally ignored). |
| `RestartWarnThresholdKey` / `DefaultRestartWarn` | Restart count above which a pod is `Warn`. |

Outcomes: `0` desired replicas → `Warn` ("scaled to zero"); unavailable/short of
desired → `Fail`; a rollout in progress (DaemonSet) → `Warn`; otherwise `Pass`.

#### `CRDCheck` — CRDs established at a supported version

Cluster-scoped; one `CheckResult` per name.

```go
declarative.CRDCheck{
    Names:                     []string{"dnsendpoints.externaldns.k8s.io"},
    SupportedVersions:         []string{"v1alpha1"}, // descending preference; MUST be non-empty
    Absence:                   declarative.Optional, // the CRD source is an opt-in external-dns feature
    UnsupportedVersionOutcome: adapter.OutcomeWarn,  // default when empty
}
```

Verifies each CRD is found (else the `Absence` outcome + an absent marker),
`Established`, and serving one of `SupportedVersions` (via
`crdutil.PreferredServedVersion`; else `UnsupportedVersionOutcome`). **Leave
`SupportedVersions` non-empty** — an empty slice matches nothing and silently
fails every CRD, so the engine rejects it at construction. Each CRD carries its
own version slice, so a heterogeneous CRD is a separate entry.

If a CRD matters only when another one is installed, keep `Absence: Optional` and
list the other in `RequiredWith`: a CRD that is missing, or serves none of
`SupportedVersions`, is then a `Fail` when any of those exists, with its name in
the `requiredBy` detail. This is for built-in adapters
only; the `AddonDefinition` API does not have it.

#### `ConditionCheck` — a `status.conditions` predicate (ManagedResources & APIServices)

Lists managed CRs (or `APIService`s) across namespaces and scores
`status.conditions[ConditionType] == ExpectedStatus`.

```go
declarative.ConditionCheck{
    APIVersion:        "gateway.networking.k8s.io/v1",
    VersionCRD:        "gateways.gateway.networking.k8s.io", // resolve served version before listing
    SupportedVersions: []string{"v1", "v1beta1"},
    Kind:              "Gateway",
    ListKind:          "GatewayList",
    ListName:          "gateways",       // stable name on list-level results
    DefaultNamespace:  "envoy-gateway-system",
    ConditionType:     "Programmed",
    ExpectedStatus:    "True",
    // AbsentCondition / Mismatch default to OutcomeFail. StatusOutcomes scores
    // specific statuses ahead of Mismatch (see the KEDA definition).
}
```

To score several conditions of one kind, list them in `ConditionTypes` instead
of adding a second check: the kind is then listed once.

Two optional fields refine the scoring. `StatusOutcomes` gives specific
unexpected statuses their own outcome, for example `"Unknown"` as a Warn; the
rest keep `Mismatch`. `WarnOnStaleGeneration` turns a Pass into a Warn when the
condition's `observedGeneration` is set and lower than `metadata.generation`;
the result carries `staleness=StaleObservedGeneration`, and `reason` stays the
condition's own reason.
All three are for built-in adapters only; the `AddonDefinition` API does not have
them.

Check that the target kind actually carries top-level `status.conditions`
before reaching for this — some kinds don't (`DNSEndpoint` has no conditions
at all; `HTTPRoute` nests its conditions per-parent under `status.parents`),
and those can't be expressed as a `ConditionCheck`.

`VersionCRD` + `SupportedVersions` let the check keep working on clusters that
serve only a legacy API version. An **empty result set** across all namespaces
is `Skipped` (`skipReason=NoMatchingObjects`) — so a check for an add-on with no
CRs yet stays quiet.

**Named mode.** Setting `Names` switches the check from list-and-score to
get-by-name: each named object is fetched and scored individually, and a
NotFound name is scored by `Absence` (`Required`, the default → `Fail`;
`Optional` → `Skipped`) with the absent marker — never the list mode's
quiet skip. Use it when a singleton's *existence* is itself the check, e.g.
metrics-server's aggregated APIService:

```go
declarative.ConditionCheck{
    APIVersion:     "apiregistration.k8s.io/v1",
    Kind:           "APIService",
    ListKind:       "APIServiceList",
    ListName:       "apiservices",
    ClusterScoped:  true,
    Names:          []string{"v1beta1.metrics.k8s.io"},
    Absence:        declarative.Required,
    ConditionType:  "Available",
    ExpectedStatus: "True",
}
```

`policy.labelSelector` does not apply to named gets; a namespaced kind
resolves its namespace like a `WorkloadCheck` singleton (first policy
namespace, else `DefaultNamespace`). Use this same type for `APIServices`
(as above — see the metrics-server definition).

#### `FieldCheck` — a scalar status field's value

Lists CRs across namespaces and scores a nested scalar status field against an
expected value, with a per-value outcome map. Reach for this when a kind
reports state **outside** `status.conditions` — the Argo CD `Application`,
whose `status.sync.status` / `status.health.status` have no conditions
equivalent:

```go
declarative.FieldCheck{
    APIVersion:    "argoproj.io/v1alpha1",
    Kind:          "Application",
    ListKind:      "ApplicationList",
    ListName:      "applications-health", // stable name on list-level results
    FieldPath:     []string{"status", "health", "status"},
    ExpectedValue: "Healthy",             // -> Pass
    ValueOutcomes: map[string]adapter.Outcome{
        "Degraded":    adapter.OutcomeFail,
        "Progressing": adapter.OutcomeWarn,
    },
    // AbsentOutcome (field missing/empty) and OtherOutcome (an unmapped
    // value, e.g. from a newer addon release) both default to OutcomeWarn —
    // surfaced, never silently passed or failed.
}
```

List mode only: an empty result set is `Skipped`
(`skipReason=NoMatchingObjects`), and an uninstalled resource API is scored by
`Absence` with the absent marker. Two `FieldCheck`s over the same kind (sync
vs health) stay distinguishable via `ListName` and the `Details["field"]`
entry.

#### `WebhookCheck` — admission webhook wiring

Verifies one named `MutatingWebhookConfiguration` or
`ValidatingWebhookConfiguration` (a cluster-scoped singleton) is present and
wired: at least one `webhooks[]` entry, every *service-based* entry's
`clientConfig.caBundle` populated, and — when `ExpectedService` is set —
every entry pointing at the expected in-cluster backing service. An
unpopulated `caBundle` is the classic silent failure of CA-injecting addons
(istiod, cert-manager's cainjector): admission either errors or, with
`failurePolicy: Ignore`, silently stops being enforced. URL-based entries
are exempt from the caBundle score — the API allows omitting it, in which
case the API server verifies the webhook against its system trust roots.

```go
declarative.WebhookCheck{
    Kind:             declarative.KindMutatingWebhookConfiguration,
    Name:             "istio-sidecar-injector",
    NameThresholdKey: "injectorWebhookName", // policy override for renamed configs
    ExpectedService:  "istiod",        // "" disables the service assertion
    ServiceNamespace: "istio-system",  // set together with ExpectedService
    // policy override for a renamed service; always wins
    ExpectedServiceThresholdKey: "webhookServiceName",
    // the service shares its workload's name, so follow that override when the
    // webhook configuration is renamed too
    WorkloadNameThresholdKey: "deploymentName",
    Absence:          declarative.Required,
}
```

A NotFound configuration is scored by the effective `Absence` posture with
the absent marker. The expected backing-service namespace follows the
family's resolved namespace (first policy namespace, else
`ServiceNamespace`) — the backing service lives wherever the addon was
installed. Backing-service *endpoint* readiness is not checked by default —
the serving workload is usually the same one a `WorkloadCheck` in the family
already scores (see the istio definition). Opt in with
`VerifyEndpoints: true` (requires `ExpectedService`) when the webhook family
stands apart from the workload family: it emits a second `CheckResult` that
fails when the backing service has no ready endpoint (see the
azure-workload-identity definition).

#### `ScheduledRunCheck` — a schedule keeps producing good runs

For add-ons that schedule work through their own custom resources, where each run
is a separate object labeled with its schedule's name (a Velero `Schedule` and its
`Backup`s). Each schedule gets one result, judged from the runs it submitted:
`Warn` after one failed run, `Fail` after two with nothing usable since, and
`Warn` then `Fail` for a run that never finishes. Runs without a listed schedule
are ignored.

```go
declarative.ScheduledRunCheck{
    APIVersion: "velero.io/v1",
    Kind:       "Schedule", ListKind: "ScheduleList", ListName: "schedules",
    PausedPath:        []string{"spec", "paused"}, // paused -> Warn
    PhasePath:         []string{"status", "phase"},
    RejectedPhases:    []string{"FailedValidation"}, // -> Fail
    LastSubmittedPath: []string{"status", "lastBackup"},
    RunKind:           "Backup", RunListKind: "BackupList",
    RunScheduleLabel:  "velero.io/schedule-name",
    RunPhasePath:      []string{"status", "phase"},
    RunStartedPath:    []string{"status", "startTimestamp"},
    RunPhases: map[string]adapter.Outcome{
        "Completed":       adapter.OutcomePass, // complete
        "PartiallyFailed": adapter.OutcomeWarn, // incomplete but usable
        "Failed":          adapter.OutcomeFail, // nothing usable
        // any other phase is unfinished, unless it is ignored
    },
    IgnoredRunPhases:   []string{"Deleting"},
    GraceThresholdKey:  "backupGrace",       // policy override (a Go duration)
    DefaultGrace:       4 * time.Hour,       // unfinished: Warn after 1x, Fail after 6x
    FirstRunGrace:      32 * 24 * time.Hour, // never submitted a run -> Warn
    MaxAgeThresholdKey: "maxBackupAge",      // optional limit, off by default
}
```

It does not read cron expressions. Working out when a run was due means matching
the add-on's own parser, and parsers disagree: Velero changed libraries in 1.18.3.
Also check what an add-on's timestamps record before trusting them. Velero's
`Schedule.status.lastBackup` is the last *submission*, not the last success. This
evaluator is for built-in adapters; `AddonDefinition` resources cannot use it.

#### `CronJobCheck` — a scheduled Job's health and recency

Verifies one `batch/v1` CronJob is present, not suspended, and — when
`DefaultSuccessMaxAge` (or its policy override) is positive — that its last
successful run is recent. A CronJob that has never fired is healthy; one that
scheduled a run but never completed successfully, or whose last success is older
than the window, scores `StaleOutcome` (default `Warn`). It reads no pods.

```go
declarative.CronJobCheck{
    DefaultNamespace:          "kube-system",
    NameThresholdKey:          "cronJobName",
    DefaultName:               "descheduler",
    Component:                 "descheduler",
    SuccessMaxAgeThresholdKey: "successMaxAge", // policy override (a Go duration)
    DefaultSuccessMaxAge:      24 * time.Hour,  // 0 = existence + suspend only
    StaleOutcome:              adapter.OutcomeWarn,
}
```

Leave `DefaultSuccessMaxAge` zero for a system_health-style existence check; set
it for a last-run recency check. Both can target the same CronJob from different
families (see the descheduler definition).

#### `ConfigMapCheck` — a policy document is well-formed

Verifies a named ConfigMap holds a `Key` whose value parses as YAML, and — when
`RecognizedAPIVersions` is set — declares a recognized top-level `apiVersion`. It
catches the silent no-op where an addon runs against a policy it can never load.
It is deliberately shape-level: it does not validate individual field values
against a specific addon release.

```go
declarative.ConfigMapCheck{
    DefaultNamespace:      "kube-system",
    DefaultName:           "descheduler",
    Component:             "descheduler",
    Key:                   "policy.yaml",
    RecognizedAPIVersions: []string{"descheduler/v1alpha1", "descheduler/v1alpha2"},
    UnrecognizedOutcome:   adapter.OutcomeWarn, // apiVersion not in the set
    InvalidOutcome:        adapter.OutcomeFail, // missing key / unparseable YAML
}
```

#### `AnnotationStalenessCheck` — a timestamp annotation's age

Scores the age of a timestamp carried in an object's metadata annotation — the
"how long has this been held / waiting" question with no `status.conditions` to
read. In **named mode** it Gets one object (an absent annotation is a `Pass`;
a timestamp older than the window is `StaleOutcome`); in **list mode**
(`ListKind` set) it lists a kind and scores only the objects that carry the
annotation, skipping the rest. `TimestampJSONField` extracts the timestamp from a
JSON-object annotation (e.g. kured's lock); otherwise the whole value is parsed
as RFC3339.

```go
declarative.AnnotationStalenessCheck{
    APIVersion:         "apps/v1",
    Kind:               "DaemonSet",
    DefaultName:        "kured",
    Component:          "kured",
    AnnotationKey:      "weave.works/kured-node-lock",
    TimestampJSONField: "created",     // "" = parse the whole value as RFC3339
    MaxAgeThresholdKey: "lockMaxAge",  // policy override (a Go duration)
    DefaultMaxAge:      time.Hour,
    StaleOutcome:       adapter.OutcomeWarn,
}
```

#### `PodProjectionCheck` — a mutating webhook's injection actually landed

Verifies that pods opted in to a mutating admission webhook (by label — the
webhook's own `objectSelector`) actually carry the projection the webhook
injects at admission: a named projected `serviceAccountToken` volume and,
optionally, an env var in every non-init container (init containers are not
inspected). This catches the silent-failure
mode where the webhook configuration is deleted or admission stops mutating:
labeled pods are then created *without* their injection and nothing else in
the cluster ever flags them. The scan lists pods across the family's
namespaces (all namespaces when the policy names none), filters to live pods
(`podutil.Active`), and folds into one bounded `CheckResult` — offending pod
names are capped in `Details`. No opted-in pods anywhere is `Skipped`, quiet
by design. The check's `Selector` is authoritative; `policy.labelSelector` is
deliberately not merged in, because narrowing it could silently exempt
uninjected pods.

```go
declarative.PodProjectionCheck{
    Selector:   map[string]string{"azure.workload.identity/use": "true"},
    ListName:   "workload-pods",          // stable Name on the aggregated result
    Component:  "azure-wi-webhook",
    VolumeName: "azure-identity-token",   // projected serviceAccountToken volume
    EnvVar:     "AZURE_FEDERATED_TOKEN_FILE", // "" skips the env assertion
    // MissingOutcome defaults to Fail.
}
```

### Absence semantics

"Not installed" is tracked independently of the verdict. A not-found target
carries `Details["absent"]="true"` (via `adapter.MarkAbsent`) whether it scored
`Fail` (Required) or `Skipped` (Optional), and the count rolls up to
`AddonCheck.status.absent`. Precedence: a component's own `Absence` wins, then
the addon-wide `Optional`, else `Required` (SKA-526).

### Version detection and gating

Set `VersionSource` to detect the installed **release** version (from the
workload's `app.kubernetes.io/version` label, falling back to the container
image tag); it surfaces as `Result.DetectedVersion` →
`AddonCheck.status.detectedVersion`.

`VersionSource` carries no addressing of its own — it *references* a
`WorkloadCheck` you already declared:

```go
// Single-workload family: the reference is unambiguous.
VersionSource: &declarative.VersionSource{FromFamily: adapter.Family("system_health")},

// Multi-workload family: name which component reports the version.
VersionSource: &declarative.VersionSource{
    FromFamily:    adapter.Family("system_health"),
    FromComponent: "keda-operator",
},
```

Detection then resolves through that check's policy surface — `policy.namespaces`
and its `NameThresholdKey` — so a renamed or relocated add-on (a revisioned
istiod, a Helm-fullname rename) keeps reporting its version. `NewEngine` rejects
a reference to an unknown family, a family with no workloads, or an ambiguous
multi-workload family with no `FromComponent`.

Add a `SupportedVersions` range to gate it:

| `SupportedVersions` | Detected version | Result |
| --- | --- | --- |
| empty | any | detected + surfaced, **never** `Warn` |
| set | in range | no gate |
| set | out of range | `Warn` (`reason=UnsupportedAddonVersion`) |
| set | undetectable/unparseable | `Warn` (`reason=VersionUnknown`) |

Gating compares the base `major.minor.patch`, so a supported release's RC/build
metadata doesn't falsely `Warn`. The gate emits under a synthetic
`addon_version` family that is not policy-selectable. This is orthogonal to the
per-CRD served-API `SupportedVersions` on `CRDCheck`/`ConditionCheck`.

### Worked example — External Secrets

The full definition lives at
[`internal/adapter/declarative/externalsecrets.go`](../internal/adapter/declarative/externalsecrets.go).
Its shape:

- `AddonType: "external-secrets"`, `AdapterVersion: "0.3.0"`, **not** `Optional`
  (a missing ESO is a `Fail`).
- `VersionSource` on the `external-secrets` Deployment with an empty
  `SupportedVersions` (detect-only; ESO is pre-1.0).
- **RBAC:** reads on `apps/deployments`, `core/pods`,
  `apiextensions/customresourcedefinitions`, and the adapter-unique
  `external-secrets.io/externalsecrets` — whose justification spells out that it
  is *deliberately not* `SecretStores` or the synced `Secret`s, so the addon SA
  can never read secret material.
- `system_health` family: three ESO Deployment `WorkloadCheck`s + a `CRDCheck`
  over the four core ESO CRDs (`{"v1","v1beta1"}`).
- `secret_sync` family: one `ConditionCheck` over `ExternalSecret` `Ready=True`,
  version-resolved through the `externalsecrets.external-secrets.io` CRD.

For the `Optional` pattern (absent add-on → `Skipped`), see
[`cilium.go`](../internal/adapter/declarative/cilium.go).

### Register it

Add a constructor next to the definition and wire it into `BuiltInAdapters()`:

```go
// internal/adapter/declarative/externaldns.go
func NewExternalDNSEngine() *Engine { return MustEngine(ExternalDNSDefinition) }

// internal/app/run.go — BuiltInAdapters()
return []adapter.Adapter{
    certmanager.New(), coredns.New(),
    declarative.NewExternalSecretsEngine(), declarative.NewCiliumEngine(),
    declarative.NewExternalDNSEngine(), // <- new
}
```

`MustEngine` validates the definition at construction (non-empty `AddonType`
and `Families`, valid version range and `VersionSource`, unique family names,
known workload kinds, each `CRDCheck` has ≥1 name and a non-empty
`SupportedVersions`) and panics on a malformed literal — so a bad definition
fails the build, not a reconcile. `BuiltInAdapters()` is the single source of
truth consumed by both startup registration and the RBAC generator.

---

## Path B — write a Go adapter (escape hatch)

Reach for Go only when a check can't be a read-and-compare: an active probe,
conditional topology, or a bespoke API call. Implement the five-method
[`Adapter`](../pkg/adapter/adapter.go) interface (the package doc in
[`pkg/adapter/doc.go`](../pkg/adapter/doc.go) has the canonical skeleton):

```go
func (MyAdapter) Name() string            { return "my-addon" }        // == addonType
func (MyAdapter) Version() string         { return "0.1.0" }           // adapter SemVer
func (MyAdapter) ContractVersion() string { return adapter.ContractVersion }
func (MyAdapter) Capabilities() adapter.Capabilities {
    return adapter.Capabilities{AddonTypes: []string{"my-addon"}, Families: []adapter.Family{"system_health"}}
}
func (MyAdapter) Run(ctx context.Context, req adapter.Request) (adapter.Result, error) { /* … */ }
```

Contract rules that matter while writing `Run`:

- **`Run`'s `error` is for adapter-level aborts only** (a failure that prevents
  producing any verdict). Per-check problems are `CheckResult`s, never a
  returned error.
- **`Fail` vs `Error`.** `OutcomeFail` = the target exists but is unhealthy;
  `OutcomeError` = the adapter *couldn't determine* health (transport error, bad
  selector). Keep them distinct — dashboards and roll-ups rely on it.
- **Every non-`Pass` `CheckResult` needs a `Summary`.** Set `Family` and a
  `TargetRef` on every result.
- **Use the markers**, don't reinvent them: `adapter.MarkAbsent(details)` for
  not-installed, `adapter.MarkVersionGate(...)` for version gating. `Details`
  values are strings (encode structure as JSON in one key).
- **Honor `ctx` and `req.Timeout`;** read only through `req.Client` (a
  least-privilege client that impersonates your addon SA — see below).
- **Reuse the primitives:** `internal/adapter/crdutil` (`Established`,
  `PreferredServedVersion`) and, for probe pods, `internal/probe`
  (`probe.Launcher`, [ADR-0003](adr/0003-probe-pod-model.md)).

The Go built-ins are the reference implementations:
[cert-manager](../internal/adapter/certmanager/adapter.go) (admission dry-run
`create`), [CoreDNS](../internal/adapter/coredns/adapter.go) (DNS-resolution
probe pod), [NodeLocal DNSCache](../internal/adapter/nodelocaldns/adapter.go)
(per-node coverage + a resolver-pinned probe pod), and
[kube-state-metrics](../internal/adapter/kubestatemetrics/adapter.go)
(metrics-scrape probe pod). Register a Go adapter the
same way — its `New()` in `BuiltInAdapters()`.

---

## Declare your RBAC

Both paths declare their reads as
[`adapter.PolicyRule`](../pkg/adapter/rbac.go)s — declarative adapters via
`AddonDefinition.RBAC`, Go adapters by implementing `RBACDeclarer.RBACRules()`.
These grants are **real and enforced**: the operator ServiceAccount holds *no*
add-on reads; the generator emits a per-addon read-only `ClusterRole` bound to a
per-addon ServiceAccount, and the reconciler **impersonates that ServiceAccount**
(via a direct, uncached client) when it runs your adapter (SKA-58). An adapter
with no rules gets no read access and fails the guard.

```go
{APIGroups: []string{"apps"}, Resources: []string{"deployments"}, Verbs: []string{"get"},
    Justification: "Get the add-on's controller Deployment by name to score workload health. get only — one named Get; read-only."},
```

Rules for every grant:

- **A `Justification` is required** on every rule — say *why* the grant is
  needed and *why less won't do*. The read-only guard fails any empty
  justification.
- **Declare only the verbs your adapter calls.** The client is uncached, so a
  read by name needs only `get`, an enumeration needs only `list`, and nothing
  needs `watch`. `TestAdapterVerbsMatchCalls` runs every built-in adapter against
  a recording client and fails on a verb no call uses, or a call no rule grants.
  If your adapter makes a read only when a threshold turns it on, set that
  threshold in the test's `observedGrants`; otherwise a missing grant goes
  unnoticed.
- **Default to read-only** (`get`/`list`). Any write verb must prefix
  its `Justification` with **`WRITE EXCEPTION`** and explain why the write is
  unavoidable (e.g. cert-manager's admission dry-run `create`, CoreDNS's probe
  pod `create`/`delete`). The guard rejects an unmarked write.
- **Tag what only an active probe needs** with
  `Capability: adapter.CapabilityActiveProbes`. Active probes start a pod or
  create an object, even as a dry run. A tagged rule goes to a role of its own,
  `addon-<addonType>-active`. Every write needs the tag, and so does a read that
  only the probe makes. If one resource needs verbs of both sorts, write two rules.
- The addon's ServiceAccount is named `addon-<addonType>` and labeled
  `fathom.skaphos.io/addon: <addonType>` (the reconciler resolves it by the
  label, so a `namePrefix` rename is fine).

A new adapter also needs an entry in
[`internal/capability/capability.go`](../internal/capability/capability.go), in
`All()`. The roles are generated from that list.

After changing rules, **regenerate** and commit the output:

```console
$ go -C tools tool task gen:addon-rbac
```

This writes `config/rbac/capabilities/addon-<name>/` (SA + ClusterRole +
binding, and the operator's impersonate Role for that SA), the tagged rules under
`config/rbac/capabilities/active-probes/addon-<name>/`, the Helm data file, the
matrix at [`docs/reference/rbac.md`](reference/rbac.md) and
[`docs/reference/capabilities.md`](reference/capabilities.md). All of it is
generated; don't hand-edit it. `task verify-generated` (CI-gated) fails if the committed
output drifts from your rules.

---

## Versioning and release expectations

| Version | What it is | When to bump |
| --- | --- | --- |
| `AdapterVersion` / `Version()` | Your adapter's SemVer. | When you change what the adapter checks. |
| `ContractVersion` | The [`pkg/adapter`](../pkg/adapter/version.go) contract you target — currently **`1.1.0`**. Embed the constant; don't hard-code a string. | Never by you — it tracks the contract. |

Contract compatibility is enforced at registration by `EnsureCompatible`. At
`1.0.0` the contract is stable: an adapter is compatible when it shares the
host's major version and targets an **equal-or-older minor**. Adapters remain
load-compatible across minor/patch releases, and new Go surface (such as
`Request` fields and optional interfaces) can be ignored. Feature-specific
policy validation can still reject ambiguous keys introduced in a newer minor.
An adapter built against a *newer* minor than the host is rejected, since it may
rely on surface the host lacks. A major bump is a breaking rebuild. Because you
embed `adapter.ContractVersion`, a contract bump surfaces at build time.

Compatibility at registration does not authorize semantics introduced after
the adapter's minor. A 1.0 adapter still loads and runs ordinary policies on a
1.1 host, but any policy containing `warnRatio` or `failRatio` is rejected as
`Accepted=False / InvalidPolicy` before `Run`, even when the family is disabled
or the adapter advertises the name. `ThresholdAdvertiser` is optional and
cannot prove that old adapter code does not read a key.

Optional contract surfaces are plain Go interface upgrades: implement
`adapter.ThresholdAdvertiser` to declare the threshold keys each family
understands, and the host will reject unknown
`spec.policy.<family>.thresholds` keys on the `Accepted` condition instead of
silently ignoring them. Families you leave out of the map are not validated.

Two threshold keys are **reserved for the engine** and never yours to consume
or advertise: `warnRatio` and `failRatio` (the per-family ratio rollup,
#159). The host validates their values itself, exempts them from
`ThresholdAdvertiser` key checks on every family, and applies them during
report aggregation — your adapter just emits per-resource `CheckResult`s and
stays entirely unaware of them.

When migrating a 1.0 adapter, audit every threshold read before changing its
reported contract version. If either reserved name has private meaning, rename
the adapter knob and update existing `AddonCheck` policies first. Rebuild the
adapter against contract 1.1.0 only after it no longer consumes or advertises
the reserved names; then add `warnRatio` or `failRatio` where engine-level
rollups are desired. Removing the reserved key is the immediate rollback: the
1.0 adapter remains loadable and its other private thresholds keep working.

Repo expectations for the PR:

- **Conventional Commits** (`feat:` for a new adapter) so `release-please`
  infers the version bump.
- **Run e2e.** Adapter code (`internal/adapter/*/adapter.go`, `pkg/adapter/*`,
  the declarative engine) is on the CLAUDE.md "requires e2e" list — envtest can
  miss reconcile-time bugs. Add the add-on to the tiered e2e stack (helmfile
  release with an `addon: <name>` label, a `Label("<name>")` Ginkgo spec, and
  the opt-in/shard lists — see `test/e2e/fixtures/README.md`) and run its
  scoped slice with `go -C tools tool task test-e2e E2E_ADDONS=<name>`, or
  note in the PR why it couldn't run locally. CI shards the `kind e2e`
  workflow per addon, so your adapter's PR pays only for the core tier plus
  its own addon.
- **Unit coverage** for new logic; the per-package gate
  (`scripts/check-coverage.sh`) must stay green.

## Ship it — new-adapter PR checklist

Copy this into your PR description and tick it off:

```markdown
### New adapter checklist (SKA-68)
- [ ] Definition (`AddonDefinition` literal) or Go `Adapter` added under `internal/adapter/…`
- [ ] Constructor wired into `BuiltInAdapters()` in `internal/app/run.go`
- [ ] `AdapterVersion` set; `ContractVersion()` returns `adapter.ContractVersion`
- [ ] `Capabilities()` lists the real `addonType` and families
- [ ] Every check sets `Family`, `TargetRef`, and a `Summary` on non-Pass results
- [ ] Absence handled (`Required`/`Optional` posture; `MarkAbsent`)
- [ ] Version detection/gating set if applicable (`VersionSource` referencing a `WorkloadCheck` (+ `SupportedVersions`))
- [ ] Capability added to `All()` in `internal/capability/capability.go`
- [ ] RBAC declared with a `Justification` on every grant; writes marked `WRITE EXCEPTION`; rules only active probes need tagged `adapter.CapabilityActiveProbes`
- [ ] `task gen:addon-rbac` run; `config/rbac/capabilities/`, Helm data, `docs/reference/rbac.md` and `docs/reference/capabilities.md` committed
- [ ] Unit tests added; coverage gate green (`task test` + `scripts/check-coverage.sh`)
- [ ] Add-on added to the tiered e2e stack (helmfile `addon:` label, spec `Label`, opt-in/shard lists); `task test-e2e E2E_ADDONS=<name>` run (or a note why not)
- [ ] `task lint`, `task staticcheck`, `task verify-generated` clean
- [ ] Docs: new `addonType` + families added to `docs/guides/addon-checks.md`
- [ ] Conventional-commit title (`feat(adapter): …`); DCO sign-off on every commit
```

## Reference

- [`internal/adapter/declarative/definition.go`](../internal/adapter/declarative/definition.go) — the `AddonDefinition` schema (authoritative).
- [`pkg/adapter/adapter.go`](../pkg/adapter/adapter.go) / [`rbac.go`](../pkg/adapter/rbac.go) — the adapter contract and RBAC declaration surface.
- [Add-on checks](guides/addon-checks.md) — the operator-facing view of the adapters you ship.
- [RBAC reference](reference/rbac.md) — the generated per-addon RBAC matrix.
- [API versioning](reference/api-versioning.md) — CRD API-versioning policy (distinct from the adapter contract version).
- [Implementation plan](design/addon-adapters-implementation-plan.md) — the declarative-first design and the evaluator roadmap.
