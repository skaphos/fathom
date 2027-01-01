<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Operator RBAC

This page justifies every rule in the operator's own ClusterRole
(`config/rbac/role.yaml`, generated from the `+kubebuilder:rbac` markers), under
the same doctrine that governs [addon adapter RBAC](rbac.md): **every grant
carries a defensive justification** — why it is needed and why a narrower grant
would not suffice. A guard test
(`internal/controller/operator_rbac_doc_test.go`) fails when a rule is added,
widened, or removed without updating the table below, so this page cannot
silently drift from the manifest.

The operator ServiceAccount is `fathom-controller-manager` (namespace
`fathom-system`). It deliberately holds **no read access to addon workloads and
no Secret access of any kind**: addon checks run through per-addon impersonated
ServiceAccounts (see [Addon adapter RBAC](rbac.md)), so each addon's blast
radius is its own declared rules, not the operator's.

## Why these grants are cluster-scoped

Fathom's check resources (`HealthCheck`, `AddonCheck`, `NodeCertificateCheck`,
`NodeHealthCheck`, `ClusterHealth`, `HealthReport`) are **namespaced CRDs that
may be created in any namespace**. Everything the operator provisions at runtime follows the
check into its namespace: the node-agent DaemonSet, its ServiceAccount and
report-access Roles and RoleBindings, its NetworkPolicy, and the per-node report
ConfigMaps the agents
publish. A namespaced Role in `fathom-system` would silently break every check
created outside `fathom-system`, so the grants on those kinds must be
cluster-scoped. The [namespace-scoping analysis](#namespace-scoping-analysis)
below covers what bounds the blast radius in practice and what a restricted
install can do.

## Operator ClusterRole rules

API group `core` is the empty group (`""`). Each row corresponds to exactly one
rule in `config/rbac/role.yaml`.

<!-- operator-clusterrole-table:begin -->

| API group | Resources | Verbs | Justification (why this, and why not less) |
| --- | --- | --- | --- |
| core | configmaps, serviceaccounts | create, get, list, update, watch | ConfigMaps: node-agents publish one report ConfigMap per node in the check's namespace; the controller lists and watches them **by Fathom labels only** to roll reports up into a HealthReport, and updates them to stamp the owner reference that garbage-collects them with the check. On clusters running the `OwnerReferencesPermissionEnforcement` admission plugin (OpenShift does), that stamp also needs `delete` on the ConfigMap. This rule deliberately does not grant it, because cluster-wide it would let the operator delete any ConfigMap in any namespace; the namespaced `leader-election-role` grants it in the operator namespace only. In every other namespace those clusters refuse the adoption: the failure is non-fatal and logged at V(1), the verdict is unaffected, and the report ConfigMap is not garbage-collected with its check. The Helm chart renders that Role only when `leaderElect` is true, so with `leaderElect=false` those clusters refuse adoption in the operator namespace as well. The operator never creates a report ConfigMap itself, but `create` is required by RBAC escalation prevention because it creates each check's Role granting the agent `create`, `get`, and `update`; the API server requires a grantor to hold every verb it confers. ServiceAccounts: the per-check node-agent ServiceAccount is created/converged via CreateOrUpdate (owner-referenced; deletion rides garbage collection), and AddonCheck reconciliation lists the static per-addon impersonation ServiceAccounts by label. No `patch`, no `delete` on either kind in this rule; the shared informer only caches objects labeled `fathom.skaphos.io/managed-by=fathom`, so foreign ConfigMaps are never cached or read in practice. ConfigMaps are not Secrets — the operator holds no Secret grant anywhere. |
| core | pods | create, delete, get, list | Two distinct consumers. **The leader-elected probe sweeper** (ADR-0003, #163) lists pods cluster-wide by the reserved probe labels and deletes only pods that also match the probe pod shape (single `probe` container); `list` cannot be namespaced because probes follow the addon under check. **`DNSCheck` resolution** (#266) needs `create` and `get`: a `DNSCheck` resolves from its own namespace so that a check author's reach is exactly their existing reach and the namespace's own NetworkPolicy governs the query — running it from the operator's namespace would let the author borrow that namespace's egress posture. The operator must therefore place a pod in a namespace it does not own, and `get` is required because the launcher polls the pod it created. **Why nothing narrower:** the grant cannot be namespaced — a `DNSCheck` may be created in any namespace and the set is unknown when this manifest is rendered. Distributing narrower Roles would require provisioning and binding access in every unknown target namespace while preserving equivalent lifecycle cleanup. The AddonCheck impersonation pattern does not transfer either: it needs a ServiceAccount in the target namespace, which the operator would also have to create. This cost is **inherited, not introduced**: the planned reachability checks (#181, #208) require the identical grant with neither endpoint in the operator's namespace; DNSCheck is the first consumer, not the reason. Adapter probe pods are unchanged and still created by the impersonated per-addon ServiceAccounts, never by the operator. **Not granted:** no `watch` (the launcher polls, and a cluster-wide Pod watch would expose far more than placement requires — it is also why the manager's informer cache carries no Pod, see #164), no `update`/`patch`, and none of the `pods/exec`, `pods/log`, or `pods/portforward` subresources. |
| core | namespaces, nodes | get | **Namespaces:** the HealthReport retention sweep (ADR-0010) reads one Namespace by name, through an uncached reader, only when a namespace it sweeps holds no reports, to learn whether the namespace is gone; only then does it drop that namespace's `fathom_healthreports_pruned_total` series, which would otherwise accumulate for every namespace ever pruned. No `list` and no `watch`: the operator never enumerates namespaces and keeps no Namespace informer. **Nodes:** `NodeHealthCheck` `NodeCondition` items (#206) grade a node's own status conditions (Ready, MemoryPressure, DiskPressure, PIDPressure, …), which live only on the cluster-scoped Node object. The operator reads **one node at a time, by name, through an uncached reader**, and only the nodes its agent pods are actually scheduled on — so the read surface is exactly the fleet a check already covers. **Why not less:** the condition values exist nowhere else, and the node-agent must not carry a Node grant of its own (it runs on every node with a ServiceAccount token; a per-agent read would be a cluster-wide read from the least-trusted process). **Why not more:** no `list` and no `watch` — the operator never enumerates nodes and never starts a Node informer, so a compromised operator token gains no fleet reconnaissance through this grant (compare the deliberate refusal of a node read for `NodeCertificateCheck` coverage, which uses agent pods instead). A `Forbidden` read produces `Ready=False / EvaluationFailed` and `CoverageComplete=Unknown / EvaluationFailed`; the last complete verdict remains frozen until evaluation succeeds. |
| core, events.k8s.io | events | create, patch | The Kubernetes Events contract (#154): check-result transitions and operational failures are recorded as Events on the check resources. `patch` is how the recorder folds repeats into an EventSeries instead of minting a new object per occurrence. Both API groups are required because the events.k8s.io recorder resolves through either depending on cluster version (#243). |
| admissionregistration.k8s.io | validatingadmissionpolicies, validatingadmissionpolicybindings | create, get, list, update, watch | The report-authenticity policy (#155): a cluster-scoped CEL policy requires the exact ServiceAccount derived from each report's immutable source kind/name labels and binds the report's node annotation to that writer's ServiceAccount-token node claim. A different principal cannot impersonate a check, and a compromised node cannot forge or suppress another node's verdict. Created at runtime (not shipped statically) so kustomize namePrefix and OLM transforms cannot rename the policy out from under its binding. Creating a VAP confers no privilege of its own, so this does not trip the RBAC escalation check. No `delete`: the policy is a stable singleton that stays correct across check churn. |
| apps | daemonsets | create, delete, get, list, update, watch | The per-check node-agent DaemonSet is provisioned and converged at runtime in the check's namespace. `delete` is used exactly once: when the agent's report-authenticity policy or RBAC cannot be provisioned for a generation, the existing DaemonSet is revoked (`revokeNodeCertAgent`) so no agent runs without those guarantees, while RBAC and reports stay in place. `watch` (via Owns) repairs drift and deletion; no `patch` — all writes are CreateOrUpdate. The informer cache is label-scoped to `fathom.skaphos.io/managed-by=fathom`, so only Fathom's own DaemonSets are cached. |
| fathom.skaphos.io | addonchecks, addondefinitionbindings, addondefinitions, clusterhealths, dnschecks, healthchecks, nodecertificatechecks, nodehealthchecks | get, list, watch | The operator's own primary resources. The reconcilers read these objects and write only their `/status` subresource (granted separately below); they never create, update, patch, or delete the objects themselves (checks and ClusterHealths are authored by users/GitOps, not materialized by the operator). Owner references are written on the dependents, not on the check, and no finalizer is set, so no metadata write is needed either. Read-only access plus the status grant is the full set the controllers exercise. **AddonDefinitions and AddonDefinitionBindings** (runtime addon definitions, default-off) are read-only here by design and that is the security property, not an implementation detail: a binding is the administrator's authorization that a definition may borrow a dedicated ServiceAccount, so the operator must never be able to author or amend one. Deliberately **no `create`/`update`/`patch`/`delete` on either kind** — the operator cannot enable a disabled binding, retarget it at another identity, or widen its namespace scope, which is what keeps `enabled=false` a decision only a human or GitOps can reverse. The binding is namespaced to the operator namespace and only that namespace carries authority, so the cluster-wide `list`/`watch` is wider than strictly required; it comes from the shared controller-gen marker rather than from a read the code performs, and the reconciler refuses any binding outside the configured operator namespace. AddonDefinition is cluster-scoped and genuinely requires the ClusterRole. **Not granted:** no Lease access is added for this feature — the drain path's Lease read is namespaced and rides the existing leader-election Role — and no SubjectAccessReview grant, because `requestedReads` is a bounded manifest and diagnostic, never an effective-permission oracle. |
| fathom.skaphos.io | dnschecks/finalizers, nodecertificatechecks/finalizers, nodehealthchecks/finalizers | update | These three kinds are controller owners of objects the operator creates: probe pods for DNSCheck; the node-agent ServiceAccount, Role, RoleBinding, NetworkPolicy and DaemonSet for the two node-scoped kinds, which also own the report ConfigMaps the operator adopts. Each owner reference sets `blockOwnerDeletion: true`, and on clusters running the `OwnerReferencesPermissionEnforcement` admission plugin (OpenShift does) the API server refuses to create such a dependent unless the writer may `update` the owner's `/finalizers`. Fathom sets no finalizer of its own. **Why not less:** dropping the grant would leave these checks unable to provision anything on those clusters. **Why not more:** AddonCheck, HealthCheck and ClusterHealth own nothing (HealthReports carry no owner reference, ADR-0010), so they have no such grant. The plugin has a second check, which this rule does not satisfy: changing the owner references of an **existing** object also needs `delete` on that object. Report adoption is such a write; see the ConfigMap row above for where it is refused. |
| fathom.skaphos.io | addonchecks/status, addondefinitionbindings/status, addondefinitions/status, clusterhealths/status, dnschecks/status, healthchecks/status, nodecertificatechecks/status, nodehealthchecks/status | get, patch, update | Status subresource writes for the operator's own kinds — conditions, observedGeneration, and roll-up state. Status is written through the dedicated subresource so spec and status authority stay separate. For AddonDefinitionBindings that separation is load-bearing rather than stylistic: the operator publishes `Drained`, `Ready`, `activeRuns` and the observed `leaderEpoch` here, and **status never confers authority** — a status write cannot enable a binding, and the reconciler re-reads the spec through an uncached control-plane read before acting on it, so a status write can never be mistaken for a grant. |
| fathom.skaphos.io | healthreports | create, delete, get, list, watch, patch | HealthReport history (ADR-0002, ADR-0010): reports are created on result transitions and deleted only by retention pruning (`historyLimit`, the retention window, the per-kind cap). `patch` exists for exactly one write — the retention sweep stamps `fathom.skaphos.io/source-deleted-at` on a report whose check is gone — and cannot touch evidence: `spec` is immutable by CRD validation (`self == oldSelf`), so the API server rejects any patch that changes it. No `update`. |
| networking.k8s.io | networkpolicies | create, get, list, update, watch | The per-check NetworkPolicy for node-agent pods (#153): metrics ingress only from namespaces labeled `metrics: enabled`, and egress limited to destination ports TCP 443 and 6443. The egress rule is deliberately port-only; it does not restrict destination addresses, so an enforcing CNI still permits any destination reachable on either port. It must be authored at runtime because it lives in the check's namespace, which is known only when the check is created. The policy's pod selector is fixed by the controller to the agent labels, so the operator only ever isolates its own pods. No `delete` — the policy is owner-referenced and garbage-collected with the check. |
| rbac.authorization.k8s.io | roles, rolebindings | create, get, list, update, watch | Node-agent provisioning: each check owns a `<service-account>-report-access` Role and RoleBinding in its namespace. The Role grants ConfigMap `create` (which Kubernetes cannot constrain by `resourceNames`) plus `get`/`update` only on canonical report names derived from scheduled, nonterminating pods owned by that check's DaemonSet; an empty fleet leaves the Role at `create` only, and departed names are revoked. Escalation prevention holds because the operator possesses every verb it confers. **No ClusterRole or ClusterRoleBinding grant, no `bind`, no `escalate`, no `delete`** — namespaced objects are owner-referenced. During migration, an owner-controlled legacy node-agent RoleBinding is recognized by its immutable `fathom-node-agent-role` reference and has its subjects cleared; the operator does not change its immutable RoleRef or delete that binding or the old ClusterRole. |

<!-- operator-clusterrole-table:end -->

## Namespace-scoping analysis

This is the "hard look" the 1.0 security review asked for (#153): which of the
cluster-wide grants could be replaced by a namespaced Role in `fathom-system`,
and what bounds the ones that cannot.

**Why not a namespaced Role.** The ConfigMap, ServiceAccount, RoleBinding,
DaemonSet, and NetworkPolicy grants exist for `NodeCertificateCheck` and
`NodeHealthCheck` provisioning, and those CRDs are namespaced by design — the managed resources are
created in `check.Namespace` so they are garbage-collected with the check and
so multiple teams can own their own checks. Scoping those grants to
`fathom-system` would make every check outside `fathom-system` fail RBAC at
reconcile time. The `pods` grant follows probe pods into whatever namespace the
question is being asked about — the addon under check for adapter probes
(ADR-0003), and the check's own namespace for `DNSCheck` (#266). That is
precisely the property that makes the signal representative: a probe answers
from where the workload lives, not from where the operator lives.

For `DNSCheck` it is also a security property rather than only a fidelity one.
Resolving from the check's own namespace makes a check author's reach exactly
equal to their existing reach, so the namespace's own NetworkPolicy governs the
query and no separate allowlist of permitted resolver addresses is needed. The
alternative — resolving from `fathom-system` — would let any author of a check
borrow the operator namespace's egress posture.

**What bounds the blast radius instead:**

- **Verb minimalism.** No `patch`/`delete` on ServiceAccounts, RoleBindings,
  or NetworkPolicies; no ClusterRole grant at all; no
  write verb on user checks beyond `/status`, plus `update` on `/finalizers` for
  the three kinds that own dependents; no Secret access at all. On pods
  specifically: no `watch` (probe pods are polled, so nothing needs one), no
  `update`/`patch`, and none of the `pods/exec`, `pods/log`, or
  `pods/portforward` subresources.
- **Cache label-scoping.** The shared informer caches ConfigMaps, DaemonSets,
  RoleBindings, and NetworkPolicies only when labeled
  `fathom.skaphos.io/managed-by=fathom` (`internal/app/run.go`,
  `scopedCacheOptions`), so the operator neither holds foreign objects in
  memory nor reads them on its cached paths (SKA-581 / #164).
- **Report authenticity.** The namespace-scoped ConfigMap creation surface for
  node-agents is policed by the report-authenticity
  ValidatingAdmissionPolicy (#155, #272): a writer can only publish a report
  attributed to the node its own ServiceAccount-token claim names, and its
  username must be the exact ServiceAccount derived from the immutable source
  kind and source name labels; principals
  without a node claim are denied when creating or mutating the report payload or node-name annotation. The policy selects node-report ConfigMaps by
  `fathom.skaphos.io/managed-by` alone and carries no writer-name match
  condition, so it covers every principal and every node-scoped kind rather than
  exempting the writers it does not recognise.
- **Impersonation for addon reads.** Addon state is read through per-addon
  ServiceAccounts the operator may only `impersonate`
  ([Addon adapter RBAC](rbac.md)), never through the operator's own role.

**Restricted installs.** A cluster that runs checks only in `fathom-system`
can tighten further by replacing the ClusterRole rules for
`configmaps`/`serviceaccounts`/`daemonsets`/`rolebindings`/`networkpolicies`
with an equivalent Role + RoleBinding in `fathom-system` via a kustomize
overlay. The operator degrades loudly, not silently: a check in another
namespace surfaces `Forbidden` errors in its `Ready` condition. This overlay is
deliberately not the default because it changes the CRD's documented contract;
if you want it shipped as a supported variant, please open an issue.

## Auxiliary roles shipped alongside the operator

These are static manifests under `config/rbac/`, separate from the manager
ClusterRole:

- **`leader-election-role`** (namespaced Role in `fathom-system`): `get`,
  `create` and `update` on Leases, `create` and `patch` on Events, and `delete`
  on ConfigMaps. Leader election locks on a Lease in every mode, and the lock
  uses no other Lease verb. The Events record leadership changes in the default
  mode; with runtime loading enabled the lock has no recorder. The ConfigMap
  `delete` is **not** for leader election: on clusters running the
  `OwnerReferencesPermissionEnforcement` admission plugin, the operator may add
  an owner reference to an existing node-agent report ConfigMap only if it may
  delete that ConfigMap. The operator never deletes one itself. RBAC cannot
  name the reports in advance, so the grant covers every ConfigMap in
  `fathom-system`; it stays in this namespaced Role because a ClusterRole rule
  would extend it to every namespace. Checks in other namespaces therefore have
  no adoption on those clusters. The Helm chart does not render this Role when
  `leaderElect=false`, so adoption is then refused there in the operator
  namespace as well. Namespaced, so neither the Lease nor the
  `delete` surface leaves `fathom-system`.
- **`metrics-auth-role`** (ClusterRole): `create` on TokenReviews and
  SubjectAccessReviews — the operator's metrics endpoint authenticates and
  authorizes scrapers in-process (`filters.WithAuthenticationAndAuthorization`).
  These are ephemeral review APIs; the role reads no cluster state.
- **`metrics-reader`** (ClusterRole): `get` on the `/metrics` non-resource URL.
  Not bound by default; bind it to your monitoring ServiceAccount to authorize
  scrapes.
- **`fathom-addon-impersonator`** (namespaced Role in `fathom-system`):
  `impersonate` on the per-addon ServiceAccounts only — see
  [Addon adapter RBAC](rbac.md#operator-impersonation-grant).
- **Administrator-installed runtime definition grants**: the offline
  [`fathomctl definition render`](../guides/addon-definitions.md) output proposes
  a dedicated reader ServiceAccount, target read Roles/ClusterRoles and bindings,
  plus an operator-namespace Role granting the actual operator ServiceAccount
  `impersonate` on `serviceaccounts` with only the named reader account in
  `resourceNames`. These are reviewed and installed by an administrator; the
  operator does not create them. Custom-resource mappings and helper reads may
  need manually completed narrow grants. The operator's own ClusterRole gains
  no add-on target read rules from runtime definitions.
- **Per-addon ServiceAccounts and roles** (`config/rbac/addons/`): generated
  from adapter declarations; every grant is justified in
  [Addon adapter RBAC](rbac.md).
- **`{clusterhealth,healthcheck,healthreport,nodecertificatecheck,nodehealthcheck}-{admin,editor,viewer}`**
  ClusterRoles: aggregation-label convenience roles for cluster admins to hand
  out. Not bound by default and not used by the operator.
- **`fathomctl-viewer-role`** and **`fathomctl-runner-role`** (ClusterRoles):
  what a person or CI job needs to use the `fathomctl` CLI. The viewer grants
  `get`/`list`/`watch` on the six check kinds and `healthreports` (plus
  `/status`) and `get`/`list` on `apps/deployments`, the last only so
  `fathomctl version` can read the operator's version from its Deployment.
  The runner adds `patch` on `addonchecks`, `dnschecks`,
  `nodecertificatechecks`, and `nodehealthchecks`, which is how `fathomctl run` writes the
  `fathom.skaphos.io/run-now` trigger; RBAC cannot scope `patch` to metadata,
  so the runner also permits spec edits and should be bound only to subjects
  trusted to trigger runs. Neither role is bound by default, neither is used
  by the operator, and the operator's own ClusterRole is unchanged by the
  CLI. See [fathomctl](fathomctl.md#rbac-for-fathomctl-users).

`fathomctl definition drain` uses a caller-supplied CLI identity. Give that
identity `get` on the exact binding and exact leader-election Lease in the
operator namespace through separately reviewed grants. It does not need
cluster-wide Lease reads, list/watch, status writes or grant writes. The
operator's existing namespaced leader-election Role already covers its own
Lease access; it does not automatically authorize the CLI caller.

## Runtime-created RBAC

The operator creates the following RBAC objects at runtime for node-agents:

- **`<service-account>-report-access`** (Role and RoleBinding, per check):
  grants that ServiceAccount ConfigMap `create`, plus `get` and `update` only
  on canonical report names for scheduled, nonterminating pods owned by its
  DaemonSet. An empty fleet leaves the Role at `create` only; once pods are
  observed, it adds the named `get`/`update` rule and drops departed names.
  Very long names use a deterministic
  `fathom-report-access-<hash>` fallback so the RBAC object name remains valid.

The old shared `fathom-node-agent-role` ClusterRole remains in clusters for
upgrade compatibility, but the operator no longer reads, updates, creates, or
deletes it, and it creates no legacy `<check>-node-agent` or
`<check>-node-health-agent` RoleBinding. On upgrade, an owner-controlled legacy
binding to that exact ClusterRole has its Subjects cleared while its immutable
RoleRef is left untouched. After every check has migrated and administrators
have verified that no external binding relies on the shared role, the old
ClusterRole may be removed by an administrator.

`NodeHealthCheck` and `NodeCertificateCheck` share this model. Admission derives
the only accepted writer from the report's immutable source labels:
`<source-name>-node-health-agent` or `<source-name>-node-agent`, respectively,
in the report namespace, and also requires the writer's node-bound token claim
to match the report's node annotation.

`NodeHealthCheck` agents can additionally run with **host network**
(`KubeletHealthz`) or **as root with the CRI socket mounted**
(`ContainerRuntime`). Neither is an RBAC grant — they are pod-spec privileges
the operator applies only when a check of that type is present, and the check's
`AgentPrivileged` condition reports exactly which are in effect. See
[Node health checks](../guides/node-health-checks.md#what-each-check-costs).
