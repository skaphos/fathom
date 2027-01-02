<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Contract: what a turned-off capability looks like

## What does not start

| Off | Not started |
|---|---|
| `dns-check` | the `DNSCheck` controller |
| `dns-check`, and either `active-probes` or all of coredns, node-local-dns and kube-state-metrics | the leftover-pod cleanup |
| a node check | that kind's controller. With both off, also the caches for what the two controllers create: DaemonSets, Roles, RoleBindings, NetworkPolicies, ConfigMaps and admission policies. The ServiceAccount cache then covers the operator namespace only |
| `addon-<name>` | the adapter is not registered |

The checks themselves are **always** watched, for every kind and whatever is off.
`HealthCheck` mirrors them, retention reacts to their deletion, and the reporter writes their
status. The permissions for that are in the core.

A small reporter replaces a disabled kind's controller. It only writes status and counts
checks. The `AddonCheck` controller reports disabled adapters itself, before the
runtime-definition path that would otherwise claim the name.

## Status

| Field | Value |
|---|---|
| `Ready` | `False / CapabilityDisabled` |
| message | `Capability node-health-check is turned off for this Fathom installation, so this check does not run. Ask whoever manages Fathom to enable it, or delete this check.` |
| `lastResult` | `Unknown` |
| `lastRunTime`, `lastReportName`, `lastRunTrigger` | unchanged |
| `summary` on `DNSCheck` | the same message. `fathomctl` shows this field as it is |
| `summary` on `NodeHealthCheck` | cleared. `fathomctl` and the wrapper then show the `Ready` message, as they always do for `NodeCertificateCheck` and `AddonCheck` |
| `AgentReady`, `CoverageComplete`, `ReportsAuthentic`, on both node kinds | `Unknown / CapabilityDisabled`: nobody is watching the agents |
| `AgentPrivileged`, which only `NodeHealthCheck` has | the same |

If the status shows that agents had been scheduled, the message adds `Its node agents may
still be running. Deleting this check removes them.`

No `HealthReport` is written. Existing ones stay and expire normally. One Warning event
marks the transition. `HealthCheck` and `ClusterHealth` need no change: they mirror and
count `Unknown`. When the capability returns, the check is due at once.

With `active-probes` off, an adapter's active part makes no API call:

| The check | Active part |
|---|---|
| does not mention it | `Skipped`, naming the capability |
| enables the family, or sets cert-manager's `webhookProbe` to `true` | `Unknown`, naming the capability |

For cert-manager the active part is the dry run only. The webhook checks that
`webhookProbe` also enables are reads, and still run.

Within a family, `Unknown` ranks below `Fail` and above `Warn`, as it does in the API. With
ratio thresholds it is left out of the population, like `Error`, and a family that would
otherwise be `Warn` or `Pass` becomes `Unknown`.

While active probes are off, every `AddonCheck` whose adapter can use them carries a condition
`ActiveProbes`, `False / CapabilityDisabled`. It is removed when they are back. A check whose
condition does not match the current setting is due at the next reconcile. The first run that
completes after the switch replaces an old `Pass` or `Unknown`. An install that never turns them off never
has the condition.

**Check run requests** (spec 015): a request for a check whose capability is off is
rejected with `CapabilityDisabled`. It is not accepted and left to time out.

## Metrics

| Metric | Value |
|---|---|
| `fathom_capability_enabled{capability}` | `1` or `0` for every capability. Set from the selection when the manager starts, on every replica, whether or not any check exists |
| `fathom_capability_blocked_checks{capability}` | existing checks that report `CapabilityDisabled`, or whose explicitly requested active part is `Unknown`, because it is off |

The second is reported by the replica that writes these statuses: the leader, or the only manager
when leader election is off.
A part that is merely `Skipped` does not count: nobody asked for it. Deleted checks leave the
count. Above zero means checks to delete or change, or a capability to turn back on.

## Withdrawal order

**Node checks.** The operator creates agents; Kubernetes removes them when the check is
deleted.

1. Delete the checks of that kind, in Git first if they live there. Do not use
   `--cascade=orphan`.
2. For each check you deleted, wait until this finds nothing. `<kind>` is `NodeHealthCheck` or
   `NodeCertificateCheck`:

   ```sh
   kubectl -n <check-namespace> get \
     daemonsets,pods,serviceaccounts,roles,rolebindings,networkpolicies \
     -l fathom.skaphos.io/managed-by=fathom,fathom.skaphos.io/source-kind=<kind>,fathom.skaphos.io/source-name=<check-name>
   ```

   Before you turn the kind off, use `-A` and leave out `source-name` to see the agents of every
   check of that kind. There should be none.

3. Turn the capability off.
4. Once both node checks are off, delete the policy that protected the reports. Skip this if another Fathom install in the
   cluster still runs node checks; its name is the same everywhere:

   ```sh
   kubectl delete validatingadmissionpolicybinding,validatingadmissionpolicy \
     fathom-node-report-authenticity
   ```

**What can stay behind: report ConfigMaps.** Agents create them without an owner and the
operator adds one afterwards. Clusters that enforce owner-reference permissions, such as
OpenShift, refuse that outside the operator's namespace
([#430](https://github.com/skaphos/fathom/issues/430)), and a report written just before the
check was deleted may not have one yet. They hold the last results and grant nothing. Once the
agents are gone, for each check you deleted:

```sh
kubectl -n <check-namespace> delete configmap \
  -l fathom.skaphos.io/managed-by=fathom,fathom.skaphos.io/source-kind=<kind>,fathom.skaphos.io/source-name=<check-name>
```

**If you skip steps 1 and 2**, the agents keep running, with their host mounts, root or
host network if the check used them, and a token that can write their reports. Fathom no
longer reads their reports, restores their objects or updates their image, while Kubernetes keeps
restarting their pods. The check and
`fathom_capability_blocked_checks` show it. Deleting the checks still removes the agents and
their permissions, because Kubernetes does it, not the operator. If a check was already
deleted with `--cascade=orphan`, delete the objects that the first command in step 2 finds for it.

**Probes.** Turn the capability off. The old manager tries to delete its pods as it stops. What it
leaves depends on the pod:

| Leftover pod | What happens to it |
|---|---|
| on a node, started or not | the kubelet ends it at its deadline, a few seconds after the probe's timeout |
| never scheduled (`Pending`, no node) | nothing enforces the deadline. It does no work, but stays, and would run once if a node took it later |
| finished | the cleanup deletes it, if the cleanup still runs. It does not touch the two above |

A `DNSCheck` owns its pods, so deleting the check deletes them in any state. Adapter probe pods have
no owner. List everything that is left, with its state and node:

```sh
kubectl get pods -A -l fathom.skaphos.io/managed-by=fathom,fathom.skaphos.io/probe -o wide
```

The labels do not name the check or the capability; the pod's name does:

| Name starts with | From |
|---|---|
| `fathom-dnscheck-<check>-` | `dns-check` |
| `fathom-dns-`, `fathom-nldns-`, `fathom-ksm-` | `active-probes` with coredns, node-local-dns, kube-state-metrics |

Delete the ones from a capability you turned off, whatever their state, by exact name. Pods of a
capability that is still on may be in use:

```sh
kubectl -n <pod-namespace> delete pod <pod-name>
```

**Adapters.** Turn it off. Only a probe pod, as above, can be left.

## Removing old objects

Helm, and Argo CD or Flux with pruning on, delete what is no longer rendered, including on
the way from 0.7.x. Helm deletes it right after it updates the Deployment, so the old
manager can miss a permission for the last seconds of its life.

Plain `kubectl apply` deletes nothing. After applying the new overlay, delete by **exact
name**. Labels and adapter names are the same in every install, so a deletion by label could
remove another install's roles and accounts. (Fathom supports one install per cluster, and
`fathomctl` refuses a second, but these commands must be safe anyway.)

`<p>` is your name prefix, `fathom-` by default, and `<ns>` the operator namespace
([names per install method](permissions.md#object-names)).

| Turned off | ClusterRole and ClusterRoleBinding | In `<ns>` |
|---|---|---|
| an adapter | `<p>addon-<name>` | ServiceAccount `<p>addon-<name>`; Role and RoleBinding `<p>addon-impersonator-<name>` |
| active probes, or an adapter that used them | `<p>addon-<name>-active`, `<p>manager-active-probes-<name>` | |
| `dns-check` | `<p>manager-dns-check` | |
| a node check | `<p>manager-<capability>` | Role and RoleBinding `<p>manager-<capability>` |

For example, cilium with the default prefix and namespace:

```sh
kubectl delete clusterrole,clusterrolebinding fathom-addon-cilium
kubectl -n fathom-system delete serviceaccount fathom-addon-cilium
kubectl -n fathom-system delete role,rolebinding fathom-addon-impersonator-cilium
```

To go from **0.7.x** straight to a narrow selection:

1. If a node check will be off, delete its checks and wait, as above, while 0.7.x still
   runs.
2. Apply the new overlay with the prefix and namespace of the old install. This narrows
   `fathom-manager-role` and `fathom-leader-election-role` in place.
3. Delete what 0.7.x had and the overlay does not. Names assume the prefix `fathom-`;
   replace it if yours differs.

   | Object | When |
   |---|---|
   | Role and RoleBinding `fathom-addon-impersonator` | always: it allows impersonating all 16 reader accounts |
   | ServiceAccount, ClusterRole and ClusterRoleBinding `fathom-addon-<name>` | for every adapter that is off |
   | ValidatingAdmissionPolicy and ValidatingAdmissionPolicyBinding `fathom-node-report-authenticity` | when both node checks are off and no agent is left, in any install |

   The adapter names are `argocd`, `azure-workload-identity`, `cert-manager`, `cilium`,
   `coredns`, `descheduler`, `envoy-gateway`, `external-dns`, `external-secrets`, `istio`,
   `keda`, `kube-state-metrics`, `kured`, `metrics-server`, `node-local-dns` and `vpa`.

4. Confirm what the operator may still do. You need permission to impersonate it:

   ```sh
   kubectl auth can-i --list -n fathom-system \
     --as system:serviceaccount:fathom-system:fathom-controller-manager
   ```

   `impersonate` must be listed only for the reader accounts of adapters that are on and for any you
   added for runtime definitions, and no
   write may be left that only a turned-off capability has in the
   [permission table](permissions.md).

Helm users need only step 1, and the admission policy from step 3: the operator creates it,
so Helm does not know it.

Upgrading without a selection leaves `fathom-addon-impersonator` behind too. It grants
nothing new then, and can be deleted once the new manager runs.

## Restricted installs

`docs/reference/operator-rbac.md` (added by #436) describes an overlay that moves the
node-check writes from `fathom-manager-role` into one namespace. After the split those writes are in
`fathom-manager-node-certificate-check` and `fathom-manager-node-health-check`. An old overlay
that only patches `fathom-manager-role` would either fail to build or **grant the writes cluster-wide again**.
PR 2 rewrites the section for the new roles, tests the overlay, and puts the warning first in
the release note.
