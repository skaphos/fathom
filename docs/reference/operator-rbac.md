<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Operator RBAC

The operator has one role for its core and one for each capability it runs itself.
They are generated from the `+kubebuilder:rbac` markers into `config/rbac/role.yaml`
and `config/rbac/capabilities/`. Which role grants what is listed in
[Permissions by capability](capabilities.md). This page justifies every rule, under
the same doctrine that governs [addon adapter RBAC](rbac.md): **every grant
carries a defensive justification** — why it is needed and why a narrower grant
would not suffice. A guard test
(`internal/controller/operator_rbac_doc_test.go`) fails when a rule is added,
widened, or removed without updating the table below, so this page cannot
silently drift from the manifests.

The operator ServiceAccount is `fathom-controller-manager` (namespace
`fathom-system`). It deliberately holds **no addon-specific read rule and no
Secret rule**: addon checks run through per-addon impersonated ServiceAccounts
(see [Addon adapter RBAC](rbac.md)), so an adapter's requests are limited to its
own declared rules. These rules do not limit what someone holding the operator's
token can reach. See [Trust boundary](#trust-boundary).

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

## Operator role rules

API group `core` is the empty group (`""`). Each row is one rule, in every role it
names: a permission that two capabilities need is in the role of each. Role names
are base names; `config/default` puts `fathom-` in front. The scope is the whole
cluster (a ClusterRole), or the operator namespace (a Role).

<!-- operator-clusterrole-table:begin -->

| Role | Scope | API group | Resources | Verbs | Justification (why this, and why not less) |
| --- | --- | --- | --- | --- | --- |
| manager-role | cluster | core | namespaces | get | **Namespaces:** the HealthReport retention sweep (ADR-0010) reads one Namespace by name, through an uncached reader, only when a namespace it sweeps holds no reports, to learn whether the namespace is gone; only then does it drop that namespace's `fathom_healthreports_pruned_total` series, which would otherwise accumulate for every namespace ever pruned. No `list` and no `watch`: the operator never enumerates namespaces and keeps no Namespace informer. |
| manager-role | cluster | core | serviceaccounts | get, list, watch | AddonCheck reconciliation finds an adapter's reader ServiceAccount by label, and the runtime addon definition controllers read and watch the reader accounts that bindings name. **Why not less:** every reader account lives in the operator namespace, but these reads go through the shared cache, which lists and watches ServiceAccounts in every namespace because the node checks manage some there. A Role in the operator namespace would fail every AddonCheck as soon as no node-check role covered the rest. It can be narrowed once the cache is limited in an install without node checks (#422). |
| manager-role | cluster | events.k8s.io | events | create, patch | The Kubernetes Events contract (#154): check-result transitions and operational failures are recorded as Events on the check resources. `patch` is how the recorder folds repeats into an EventSeries instead of minting a new object per occurrence. The operator's own events all go to `events.k8s.io`, with no fallback to the core group: before #243 granted `events.k8s.io`, every one of them was refused although the core grant was there. #243 kept the core grant for older recorders. The only one left is in controller-runtime's leader-election lock, which writes core events next to its Lease; the leader-election Role grants that in the operator namespace. Without leader election, or with runtime loading, nothing writes core events. The cluster-wide core grant is therefore gone (#422); [RELEASE.md](../../RELEASE.md#removed-permissions) says how to restore it. |
| manager-role | cluster | fathom.skaphos.io | addonchecks, addondefinitionbindings, addondefinitions, clusterhealths, dnschecks, healthchecks, nodecertificatechecks, nodehealthchecks | get, list, watch | The operator's own primary resources. The reconcilers read these objects and write only their `/status` subresource (granted separately below); they never create, update, patch, or delete the objects themselves (checks and ClusterHealths are authored by users/GitOps, not materialized by the operator). Owner references are written on the dependents, not on the check, and no finalizer is set, so no metadata write is needed either. Read-only access plus the status grant is the full set the controllers exercise. **AddonDefinitions and AddonDefinitionBindings** (runtime addon definitions, default-off) are read-only here by design and that is the security property, not an implementation detail: a binding is the administrator's authorization that a definition may borrow a dedicated ServiceAccount, so the operator must never be able to author or amend one. Deliberately **no `create`/`update`/`patch`/`delete` on either kind** — the operator cannot enable a disabled binding, retarget it at another identity, or widen its namespace scope, which is what keeps `enabled=false` a decision only a human or GitOps can reverse. The binding is namespaced to the operator namespace and only that namespace carries authority, so the cluster-wide `list`/`watch` is wider than strictly required; it comes from the shared controller-gen marker rather than from a read the code performs, and the reconciler refuses any binding outside the configured operator namespace. AddonDefinition is cluster-scoped and genuinely requires the ClusterRole. **Not granted:** no Lease access is added for this feature — the drain path's Lease read is namespaced and rides the existing leader-election Role — and no SubjectAccessReview grant, because `requestedReads` is a bounded manifest and diagnostic, never an effective-permission oracle. The core holds this for every check kind: `HealthCheck` mirrors them and retention watches them, also where a kind's own controller does not run. |
| manager-role | cluster | fathom.skaphos.io | addonchecks/status, addondefinitionbindings/status, addondefinitions/status, clusterhealths/status, dnschecks/status, healthchecks/status, nodecertificatechecks/status, nodehealthchecks/status | update | Status subresource writes for the operator's own kinds — conditions, observedGeneration, and roll-up state. Status is written through the dedicated subresource so spec and status authority stay separate. For AddonDefinitionBindings that separation is load-bearing rather than stylistic: the operator publishes `Drained`, `Ready`, `activeRuns` and the observed `leaderEpoch` here, and **status never confers authority** — a status write cannot enable a binding, and the reconciler re-reads the spec through an uncached control-plane read before acting on it, so a status write can never be mistaken for a grant. `update` is the only verb: the reconcilers read status with the object and never patch it. The grant covers every check kind whatever else is installed, because nothing else declares it. |
| manager-role | cluster | fathom.skaphos.io | healthreports | create, delete, get, list, patch, watch | HealthReport history (ADR-0002, ADR-0010): reports are created on result transitions and deleted only by retention pruning (`historyLimit`, the retention window, the per-kind cap). `patch` exists for exactly one write — the retention sweep stamps `fathom.skaphos.io/source-deleted-at` on a report whose check is gone — and cannot touch evidence: `spec` is immutable by CRD validation (`self == oldSelf`), so the API server rejects any patch that changes it. No `update`. |
| manager-dns-check | cluster | core | pods | create, delete, get, list | **`DNSCheck` resolution** (#266) needs `create`, `get` and `delete`; `list` is for the sweeper (next row), which also cleans up after `DNSCheck`. A `DNSCheck` resolves from its own namespace so that a check author's reach is exactly their existing reach and the namespace's own NetworkPolicy governs the query — running it from the operator's namespace would let the author borrow that namespace's egress posture. The operator must therefore place a pod in a namespace it does not own, and `get` is required because the launcher polls the pod it created, and `delete` because it removes that pod afterwards. **Why nothing narrower:** the grant cannot be namespaced — a `DNSCheck` may be created in any namespace and the set is unknown when this manifest is rendered. Distributing narrower Roles would require provisioning and binding access in every unknown target namespace while preserving equivalent lifecycle cleanup. The AddonCheck impersonation pattern does not transfer either: it needs a ServiceAccount in the target namespace, which the operator would also have to create. This cost is **inherited, not introduced**: the planned reachability checks (#181, #208) require the identical grant with neither endpoint in the operator's namespace; DNSCheck is the first consumer, not the reason. Adapter probe pods are unchanged and still created by the impersonated per-addon ServiceAccounts, never by the operator. **Not granted:** no `watch` (the launcher polls, and a cluster-wide Pod watch would expose far more than placement requires — it is also why the manager's informer cache carries no Pod, see #164), no `update`/`patch`, and none of the `pods/exec`, `pods/log`, or `pods/portforward` subresources. |
| manager-active-probes-<adapter> | cluster | core | pods | delete, list | **The leader-elected probe sweeper** (ADR-0003, #163) lists pods cluster-wide by the reserved probe labels and deletes only pods that also match the probe pod shape (single `probe` container). It reaps what a crashed operator left behind. Adapter probe pods are created through the reader accounts, so the operator needs nothing more here. The role exists once per adapter that launches probe pods. **Why not less:** `list` cannot be namespaced because probes run in the check's own namespace by default, and a check can be in any namespace; RBAC cannot filter by label or pod shape. |
| manager-dns-check | cluster | fathom.skaphos.io | dnschecks/finalizers | update | `DNSCheck` is the controller owner of its probe pods. The owner reference sets `blockOwnerDeletion: true`, and on clusters running the `OwnerReferencesPermissionEnforcement` admission plugin (OpenShift does) the API server refuses to create such a dependent unless the writer may `update` the owner's `/finalizers`. Fathom sets no finalizer of its own. **Why not less:** dropping the grant would leave these checks unable to start a probe on those clusters. **Why not more:** AddonCheck, HealthCheck and ClusterHealth own nothing (HealthReports carry no owner reference, ADR-0010), so they have no such grant. |
| manager-node-certificate-check, manager-node-health-check | cluster | core | configmaps, serviceaccounts | create, get, list, update, watch | ConfigMaps: node-agents publish one report ConfigMap per node in the check's namespace; the controller lists and watches them **by Fathom labels only** to roll reports up into a HealthReport, and updates them to stamp the owner reference that garbage-collects them with the check. On clusters running the `OwnerReferencesPermissionEnforcement` admission plugin (OpenShift does), that stamp also needs `delete` on the ConfigMap. This rule deliberately does not grant it; see the last row. The operator never creates a report ConfigMap itself, but `create` is required by RBAC escalation prevention because it creates each check's Role granting the agent `create`, `get`, and `update`; the API server requires a grantor to hold every verb it confers. ServiceAccounts: the per-check node-agent ServiceAccount is created, and afterwards updated only while the check is its controller owner (owner-referenced; deletion rides garbage collection). A ServiceAccount of that name which the check does not control is never written and stops provisioning with `NameCollision`. No `patch`, no `delete` on either kind in this rule; the shared informer only caches objects labeled `fathom.skaphos.io/managed-by=fathom`, so foreign ConfigMaps are never cached or read in practice. ConfigMaps are not Secrets — the operator holds no Secret grant anywhere. |
| manager-node-certificate-check, manager-node-health-check | cluster | core | pods | list | The node checks list their own agent pods, in the check's namespace, to find the nodes in scope. `list` cannot be namespaced because a check can be in any namespace. No `get` and no `watch`: one list per reconcile is enough. |
| manager-node-health-check | cluster | core | nodes | get | **Nodes:** `NodeHealthCheck` `NodeCondition` items (#206) grade a node's own status conditions (Ready, MemoryPressure, DiskPressure, PIDPressure, …), which live only on the cluster-scoped Node object. The operator reads **one node at a time, by name, through an uncached reader**, and only the nodes its agent pods are actually scheduled on — so the read surface is exactly the fleet a check already covers. **Why not less:** the condition values exist nowhere else, and the node-agent must not carry a Node grant of its own (it runs on every node with a ServiceAccount token; a per-agent read would be a cluster-wide read from the least-trusted process). **Why not more:** no `list` and no `watch` — the operator never enumerates nodes and never starts a Node informer, so a compromised operator token gains no fleet reconnaissance through this grant (compare the deliberate refusal of a node read for `NodeCertificateCheck` coverage, which uses agent pods instead). A `Forbidden` read produces `Ready=False / EvaluationFailed` and `CoverageComplete=Unknown / EvaluationFailed`; the last complete verdict remains frozen until evaluation succeeds. |
| manager-node-certificate-check, manager-node-health-check | cluster | admissionregistration.k8s.io | validatingadmissionpolicies, validatingadmissionpolicybindings | create, get, list, update, watch | The report-authenticity policy (#155): a cluster-scoped CEL policy requires the exact ServiceAccount derived from each report's immutable source kind/name labels and binds the report's node annotation to that writer's ServiceAccount-token node claim. A principal that cannot obtain that ServiceAccount's token cannot impersonate a check, and a compromised node cannot forge or suppress another node's verdict. Created at runtime (not shipped statically) so kustomize namePrefix and OLM transforms cannot rename the policy out from under its binding. Creating a VAP confers no privilege of its own, so this does not trip the RBAC escalation check. No `delete`: the policy is a stable singleton that stays correct across check churn. |
| manager-node-certificate-check, manager-node-health-check | cluster | apps | daemonsets | create, delete, get, list, update, watch | The per-check node-agent DaemonSet is provisioned and converged at runtime in the check's namespace. `delete` is used exactly once: when the agent's report-authenticity policy or RBAC cannot be provisioned for a generation, the existing DaemonSet is revoked (`revokeNodeCertAgent`) so no agent runs without those guarantees, while RBAC and reports stay in place. `watch` (via Owns) repairs drift and deletion; no `patch` — every write is a create or an update, and only a DaemonSet the check controls is updated or deleted. The informer cache is label-scoped to `fathom.skaphos.io/managed-by=fathom`, so only Fathom's own DaemonSets are cached. |
| manager-node-certificate-check | cluster | fathom.skaphos.io | nodecertificatechecks/finalizers | update | `NodeCertificateCheck` is the controller owner of the node-agent ServiceAccount, Role, RoleBinding, NetworkPolicy and DaemonSet, and of the report ConfigMaps the operator adopts. As for `dnschecks/finalizers`, the admission plugin refuses a blocking owner reference unless the writer may `update` the owner's `/finalizers`. Each node check holds only its own kind's. |
| manager-node-health-check | cluster | fathom.skaphos.io | nodehealthchecks/finalizers | update | `NodeHealthCheck` is the controller owner of the node-agent ServiceAccount, Role, RoleBinding, NetworkPolicy and DaemonSet, and of the report ConfigMaps the operator adopts. As for `dnschecks/finalizers`, the admission plugin refuses a blocking owner reference unless the writer may `update` the owner's `/finalizers`. Each node check holds only its own kind's. |
| manager-node-certificate-check, manager-node-health-check | cluster | networking.k8s.io | networkpolicies | create, get, list, update, watch | The per-check NetworkPolicy for node-agent pods (#153): metrics ingress only from namespaces labeled `metrics: enabled`, and egress limited to destination ports TCP 443 and 6443. The egress rule is deliberately port-only; it does not restrict destination addresses, so an enforcing CNI still permits any destination reachable on either port. It must be authored at runtime because it lives in the check's namespace, which is known only when the check is created. The policy's pod selector is fixed by the controller to the agent labels, so the operator only ever isolates its own pods. No `delete` — the policy is owner-referenced and garbage-collected with the check. |
| manager-node-certificate-check, manager-node-health-check | cluster | rbac.authorization.k8s.io | roles, rolebindings | create, get, list, update, watch | Node-agent provisioning: each check owns a `<service-account>-report-access` Role and RoleBinding in its namespace. The Role grants ConfigMap `create` (which Kubernetes cannot constrain by `resourceNames`) plus `get`/`update` only on canonical report names derived from scheduled, nonterminating pods owned by that check's DaemonSet; an empty fleet leaves the Role at `create` only, and departed names are revoked. Escalation prevention holds because the operator possesses every verb it confers. **No ClusterRole or ClusterRoleBinding grant, no `bind`, no `escalate`, no `delete`** — namespaced objects are owner-referenced. During migration, a RoleBinding under the earlier binding name that the check controls has its subjects cleared; the operator does not change its immutable RoleRef or delete that binding or the old ClusterRole. One that the check does not control is never written: if it names the agent's ServiceAccount it stops provisioning with `NameCollision`, otherwise it is left alone. |
| manager-node-certificate-check, manager-node-health-check | operator namespace | core | configmaps | delete | Clusters running the `OwnerReferencesPermissionEnforcement` admission plugin let the operator add an owner reference to an existing report ConfigMap only if it may delete that ConfigMap. The operator never deletes one itself. RBAC cannot name the reports in advance, so the grant covers every ConfigMap in the operator namespace. **Why not more:** cluster-wide it would let the operator delete any ConfigMap in any namespace. In every other namespace those clusters therefore refuse the adoption: the failure is non-fatal and logged at V(1), the verdict is unaffected, and the report ConfigMap is not garbage-collected with its check. It follows the node checks and not leader election, so an install with `leaderElect=false` has it too. |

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
reconcile time. The `pods` grant follows probe pods into the check's own
namespace: by default for adapter probes (ADR-0003), and always for `DNSCheck`
(#266). That keeps the signal representative: a probe answers from the namespace
the check was created in, not from where the operator lives.

For `DNSCheck` it is also a security property rather than only a fidelity one.
Resolving from the check's own namespace makes a check author's reach exactly
equal to their existing reach, so the namespace's own NetworkPolicy governs the
query and no separate allowlist of permitted resolver addresses is needed. The
alternative — resolving from `fathom-system` — would let any author of a check
borrow the operator namespace's egress posture.

**What bounds the blast radius instead:**

- **Verb minimalism.** No `patch`/`delete` on ServiceAccounts, RoleBindings,
  or NetworkPolicies; no ClusterRole grant at all; no write verb on user checks
  beyond `/status`, plus `update` on `/finalizers` for the three kinds that own
  dependents; no Secret rule (but see [Trust boundary](#trust-boundary)). On pods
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

### Restricted installs

If your node-scoped checks all live in one dedicated namespace, you can limit the
provisioning writes to it with a kustomize overlay. The overlay replaces the rules
of the two node-check ClusterRoles with their reads, and grants the writes in a Role
in that namespace.

Save this as `kustomization.yaml`, with your release in place of `vX.Y.Z` and your
namespace in place of `node-checks`:

<!-- restricted-install:kustomization:begin -->

```yaml
resources:
  - https://github.com/skaphos/fathom//config/default?ref=vX.Y.Z
  - node-checks.yaml
patches:
  - patch: |-
      apiVersion: rbac.authorization.k8s.io/v1
      kind: ClusterRole
      metadata:
        name: fathom-manager-node-certificate-check
      rules:
        - apiGroups: [""]
          resources: [configmaps, serviceaccounts]
          verbs: [get, list, watch]
        - apiGroups: [""]
          resources: [pods]
          verbs: [list]
        - apiGroups: [admissionregistration.k8s.io]
          resources: [validatingadmissionpolicies, validatingadmissionpolicybindings]
          verbs: [create, get, list, update, watch]
        - apiGroups: [apps]
          resources: [daemonsets]
          verbs: [get, list, watch]
        - apiGroups: [fathom.skaphos.io]
          resources: [nodecertificatechecks/finalizers]
          verbs: [update]
        - apiGroups: [networking.k8s.io]
          resources: [networkpolicies]
          verbs: [get, list, watch]
        - apiGroups: [rbac.authorization.k8s.io]
          resources: [roles, rolebindings]
          verbs: [get, list, watch]
  - patch: |-
      apiVersion: rbac.authorization.k8s.io/v1
      kind: ClusterRole
      metadata:
        name: fathom-manager-node-health-check
      rules:
        - apiGroups: [""]
          resources: [configmaps, serviceaccounts]
          verbs: [get, list, watch]
        - apiGroups: [""]
          resources: [nodes]
          verbs: [get]
        - apiGroups: [""]
          resources: [pods]
          verbs: [list]
        - apiGroups: [admissionregistration.k8s.io]
          resources: [validatingadmissionpolicies, validatingadmissionpolicybindings]
          verbs: [create, get, list, update, watch]
        - apiGroups: [apps]
          resources: [daemonsets]
          verbs: [get, list, watch]
        - apiGroups: [fathom.skaphos.io]
          resources: [nodehealthchecks/finalizers]
          verbs: [update]
        - apiGroups: [networking.k8s.io]
          resources: [networkpolicies]
          verbs: [get, list, watch]
        - apiGroups: [rbac.authorization.k8s.io]
          resources: [roles, rolebindings]
          verbs: [get, list, watch]
```

<!-- restricted-install:kustomization:end -->

Save this next to it as `node-checks.yaml`:

<!-- restricted-install:node-checks:begin -->

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: fathom-node-checks
  namespace: node-checks
rules:
  - apiGroups: [""]
    resources: [configmaps]
    # delete is for clusters with the OwnerReferencesPermissionEnforcement plugin.
    verbs: [create, update, delete]
  - apiGroups: [""]
    resources: [serviceaccounts]
    verbs: [create, update]
  - apiGroups: [apps]
    resources: [daemonsets]
    verbs: [create, update, delete]
  - apiGroups: [networking.k8s.io]
    resources: [networkpolicies]
    verbs: [create, update]
  - apiGroups: [rbac.authorization.k8s.io]
    resources: [roles, rolebindings]
    verbs: [create, update]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: fathom-node-checks
  namespace: node-checks
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: fathom-node-checks
subjects:
  - kind: ServiceAccount
    name: fathom-controller-manager
    namespace: fathom-system
```

<!-- restricted-install:node-checks:end -->

The reads stay cluster-wide because the operator's caches watch these kinds in every
namespace. Writes on the admission policy and its binding stay as well: those objects
are cluster-scoped. The namespace itself must exist; the overlay does not create it.

Before you apply the overlay, move every node-scoped check into that namespace:
delete each check elsewhere, confirm its DaemonSet is gone, and recreate the
check. A new node-scoped check in any other namespace fails with `Forbidden`
errors in its `Ready` condition. A check that was already provisioned elsewhere
can look healthy until its next write, and the operator can no longer update or
remove its agents.

A test builds this overlay, but no cluster test runs it. If you want it as a
supported variant, please open an issue. It does not change the
[trust boundary](#trust-boundary), because `pods` stays cluster-wide.

An overlay written for 0.7.x, which patched `fathom-manager-role`, must be replaced
with this one **before** you upgrade. The node-check writes are no longer in that
role. See [RELEASE.md](../../RELEASE.md#roles-by-capability).

## Trust boundary

Each rule above is justified on its own. This section covers the rules
combined. **Treat the operator ServiceAccount as equivalent to cluster-admin**,
and protect its namespace accordingly.

### What a holder of the operator's token can do

- **Run pods in any namespace.** The `pods` and `daemonsets` rules are
  cluster-wide. Whoever can create a pod in a namespace can run it as any
  ServiceAccount there and mount any Secret there
  ([workload creation](https://kubernetes.io/docs/concepts/security/rbac-good-practices/#workload-creation)).
- **Get root on nodes.** This works wherever Pod Security allows privileged or
  `hostPath` pods, which is the Kubernetes default for an unlabelled namespace.
  It can include control-plane nodes. Root on a node also exposes the tokens of
  the pods running there.
- **Change or delete any DaemonSet, and read or delete any pod.** This includes
  networking and other system components.
- **Create or change any ConfigMap or ServiceAccount.** Some ConfigMaps
  configure cluster DNS or authentication. ServiceAccount annotations can map to
  cloud identities. The token can also delete any ConfigMap in the operator
  namespace. The `managed-by=fathom` label filter limits what the operator
  caches, not what RBAC allows.
- **Change admission and network controls.** A changed or added
  ValidatingAdmissionPolicy can weaken other controls or block writes
  cluster-wide. Any NetworkPolicy can be changed too.
- **Falsify Fathom's results.** The token can write check status and create or
  delete HealthReports.
- **Act as the addon reader ServiceAccounts.** This adds their reads, and
  `create` on cert-manager `Certificate` and `Issuer` objects. No shipped reader
  has a Secret rule, but three can create pods in any namespace, with the same
  consequence as above. Readers you add for runtime definitions count as well.

The operator has no rule for Secrets, ClusterRoles, ClusterRoleBindings or
`pods/exec`, and it cannot edit Namespaces. Those are limits on direct API calls
only. The paths above go around them.

### Why the grants stay broad

The [rule table](#operator-role-rules) justifies each grant. These limits
apply to all of them:

- Checks can be created in any namespace, so the target namespaces are not known
  at install time.
- RBAC cannot filter by label or pod shape, and it cannot restrict `create` by
  object name.
- Escalation prevention means the operator must itself hold every permission it
  grants to a node-agent. It also stops the operator granting permissions it does
  not hold.

One grant could be narrower: `update` on admission policies and bindings can be
limited to Fathom's own objects.
[#432](https://github.com/skaphos/fathom/issues/432) tracks that.

### How to protect the operator

- **Give the operator its own namespace.** Do not run other workloads in it. Put
  node-scoped checks in
  [a separate namespace](../guides/node-certificate-checks.md#protect-the-checks-namespace).
- **Let only cluster administrators act in that namespace.** Each of these leads
  to the operator's identity: creating or changing pods or workloads, using
  `pods/exec` or `pods/ephemeralcontainers`, creating ServiceAccount tokens,
  impersonating ServiceAccounts, and creating a token Secret and reading it
  back. The built-in `edit` and `admin` ClusterRoles allow most of these, so do
  not bind them there. Check for ClusterRoleBindings that grant them everywhere.
- **Enforce the `restricted` Pod Security Standard on the operator namespace.**
  The operator pod meets it.
- **Enforce Pod Security on other namespaces where you can.** This raises the
  cost of host access, but it does not contain a token holder. Namespaces that
  must allow privileged pods stay open to one.
- **Keep the operator on trusted nodes.** Root on its node can read its token.
  The chart has `nodeSelector`, `tolerations` and `affinity` values.
- **Audit the operator's writes.** See below.

### What to alert on

Take the operator's identity from the `serviceAccountName` of its Deployment. It
is `fathom-controller-manager` in the kustomize install. In the Helm install it
follows the release name, for example `fathom-fathom-operator` for a release
named `fathom`. Requests made through a reader log the operator as `user` and
the reader as `impersonatedUser`, so match on `user`.

Log request bodies for these writes, and alert on:

- Any pod the operator creates that does not look like a Fathom probe. Probe pods
  always set `automountServiceAccountToken: false`, have no volumes, run as
  non-root, and use no host namespaces or privileged settings.
- Any DaemonSet it writes that is not a Fathom node-agent. Those are named
  `<check>-node-agent` or `<check>-node-health-agent` and run your configured
  node-agent image.
- Any Role, RoleBinding or admission policy write outside Fathom's own. Those are
  the [per-check report-access objects](#runtime-created-rbac) and the
  `fathom-node-report-authenticity` policy and binding. Upgrading from an old
  version also clears the legacy per-check RoleBindings, so this alert fires once
  per check.
- Any ConfigMap, ServiceAccount or NetworkPolicy it writes outside the namespaces
  that hold your node-scoped checks.

## Auxiliary roles shipped alongside the operator

These are static manifests under `config/rbac/`, separate from the operator's own
roles:

- **`leader-election-role`** (namespaced Role in `fathom-system`): `get`,
  `create` and `update` on Leases, and `create` and `patch` on Events. Leader
  election locks on a Lease in every mode, and the lock uses no other Lease verb.
  The Events record leadership changes in the default mode; with runtime loading
  enabled the lock has no recorder. Namespaced, so neither leaves `fathom-system`.
  The Helm chart does not render this Role when `leaderElect=false`. Until 0.7.x it
  also held the ConfigMap `delete` that the node checks need; that is now in their
  own Roles (see the last row of the [rule table](#operator-role-rules)).
- **`metrics-auth-role`** (ClusterRole): `create` on TokenReviews and
  SubjectAccessReviews — the operator's metrics endpoint authenticates and
  authorizes scrapers in-process (`filters.WithAuthenticationAndAuthorization`).
  These are ephemeral review APIs; the role reads no cluster state.
- **`metrics-reader`** (ClusterRole): `get` on the `/metrics` non-resource URL.
  Not bound by default; bind it to your monitoring ServiceAccount to authorize
  scrapes.
- **`fathom-addon-impersonator-<adapter>`** (one namespaced Role per adapter in
  `fathom-system`): `impersonate` on that adapter's ServiceAccount only — see
  [Addon adapter RBAC](rbac.md#operator-impersonation-grant).
- **Administrator-installed runtime definition grants**: the offline
  [`fathomctl definition render`](../guides/addon-definitions.md) output proposes
  a dedicated reader ServiceAccount, target read Roles/ClusterRoles and bindings,
  plus an operator-namespace Role granting the actual operator ServiceAccount
  `impersonate` on `serviceaccounts` with only the named reader account in
  `resourceNames`. These are reviewed and installed by an administrator; the
  operator does not create them. Custom-resource mappings and helper reads may
  need manually completed narrow grants. The operator's own roles gain
  no add-on target read rules from runtime definitions.
- **Per-addon ServiceAccounts and roles** (`config/rbac/capabilities/`): generated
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
  by the operator, and the operator's own roles are unchanged by the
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

The operator writes these objects, the per-check ServiceAccount, NetworkPolicy
and DaemonSet only when the check controls them, which it recognises by the
controller owner reference to the check. An object that already holds one of
those names without it is left as found, nothing is bound to it, and the check
reports `Ready=False / NameCollision`.

The old shared `fathom-node-agent-role` ClusterRole remains in clusters for
upgrade compatibility, but the operator no longer reads, updates, creates, or
deletes it, and it creates no legacy `<check>-node-agent` or
`<check>-node-health-agent` RoleBinding. On upgrade, a RoleBinding under that earlier
binding name that the check controls has its Subjects cleared while its
immutable RoleRef is left untouched. A RoleBinding under the earlier binding name that
the check does not control and that names the agent's ServiceAccount stops
provisioning and is reported as `NameCollision`; one that does not name it is
left alone. After every check has migrated and administrators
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

### Who can act as a node-agent

Admission proves which ServiceAccount token wrote a report, not that Fathom's
agent image did. Any principal that can create pods using the node-agent
ServiceAccount, or mint tokens for it that carry a node claim, can obtain that
identity. RBAC cannot prevent this, and Fathom does not add an admission policy
that does. **The check's namespace is part of the trust boundary.** See
[Protect the check's namespace](../guides/node-certificate-checks.md#protect-the-checks-namespace).
