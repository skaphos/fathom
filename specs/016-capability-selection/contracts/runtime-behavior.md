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

Proved by T030, T031, T037, T038 and T047.

**Check run requests** belong to spec 015, which must reject a request for a check whose
capability is off with `CapabilityDisabled` and prove it there.

## Metrics

| Metric | Value |
|---|---|
| `fathom_capability_enabled{capability}` | `1` or `0` for every capability. Set from the selection when the manager starts, on every replica, whether or not any check exists |
| `fathom_capability_blocked_checks{capability}` | existing checks that report `CapabilityDisabled`, or whose explicitly requested active part is `Unknown`, because it is off |

The second is reported by the replica that writes these statuses: the leader, or the only manager
when leader election is off.
A part that is merely `Skipped` does not count: nobody asked for it. Deleted checks leave the
count. Above zero means checks to delete or change, or a capability to turn back on. Proved by
T041.

## Withdrawal order

This says what must be true. The commands are in the guide that T059 writes. Each one lists first
and deletes by exact name, never by label: labels are the same in every install.

**Node checks.** Delete the checks, wait until their agents are gone, then turn the capability off.

- Kubernetes, not the operator, removes an agent's DaemonSet, ServiceAccount, Role, RoleBinding and
  NetworkPolicy when its check is deleted. So it also works after the switch, but not with
  `--cascade=orphan`; then they are deleted by name.
- All of them, and the pods, carry the labels `managed-by=fathom`, `source-kind` and `source-name`
  (prefix `fathom.skaphos.io/`), which is how to find them.
- Until the checks are deleted, the agents keep running with their host access and their token.
  Kubernetes restarts their pods; Fathom no longer reads their reports or updates them. The check's
  status and `fathom_capability_blocked_checks` show it.
- **Report ConfigMaps can stay behind.** They are created without an owner, and the operator cannot
  always add one (#430). Delete one only when it has no owner and no check of its `source-kind` and
  `source-name` exists in its namespace, and delete it by exact name. Leftovers hold old results and
  grant nothing.
- The admission policy and its binding, `fathom-node-report-authenticity`, are shared by both node
  checks and by every install. They go last, and only if no node check runs anywhere in the cluster.

Proved by T050 and T061.

**Probes.** Turn the capability off. The old manager tries to delete its pods as it stops. What can
be left:

| Leftover pod | What happens to it |
|---|---|
| on a node | the kubelet ends it at its deadline; then it counts as finished |
| never scheduled | no deadline is enforced. It does no work, stays, and would run once if a node took it later |
| finished | the cleanup deletes it while it runs, and nothing else |

A `DNSCheck` owns its pods, so they go with the check. Pods of adapters have no owner and are deleted
by name, in any state. The name tells where a pod is from: `fathom-dnscheck-` is `dns-check`;
`fathom-dns-`, `fathom-nldns-` and `fathom-ksm-` are `active-probes`. Proved by T050.

**Adapters.** Turn it off. Only a probe pod can be left.

## Removing old objects

Helm, and Argo CD or Flux with pruning on, delete what is no longer rendered. Helm does it right
after it updates the Deployment, so the old manager can miss a permission for the last seconds of its
life. Proved by T051.

Plain `kubectl apply` deletes nothing. These objects must then be deleted by name (`<p>` is the name
prefix; [names per install method](permissions.md#object-names)):

| Turned off | ClusterRole and ClusterRoleBinding | In the operator namespace |
|---|---|---|
| an adapter | `<p>addon-<name>` | ServiceAccount `<p>addon-<name>`; Role and RoleBinding `<p>addon-impersonator-<name>` |
| active probes, or an adapter that used them | `<p>addon-<name>-active`, `<p>manager-active-probes-<name>` | |
| `dns-check` | `<p>manager-dns-check` | |
| a node check | `<p>manager-<capability>` | Role and RoleBinding `<p>manager-<capability>` |

Coming **from 0.7.x**, one step to a narrow selection is enough:

- Delete the node checks that will be off while 0.7.x still runs.
- Apply the overlay with the old prefix and namespace. `<p>manager-role` and
  `<p>leader-election-role` are narrowed in place.
- Delete the Role and RoleBinding `<p>addon-impersonator`, **always**: 0.7.x installed them, and
  they allow impersonating every reader account that 0.7.x had. Delete the `<p>addon-<name>` objects of every adapter that is off.

Without a selection, `<p>addon-impersonator` is left too. It grants nothing new then, and can be
deleted once the new manager runs. Proved by T055 and T061.

## Restricted installs

`docs/reference/operator-rbac.md` (added by #436) describes an overlay that moves the
node-check writes from `fathom-manager-role` into one namespace. After the split those writes are in
`fathom-manager-node-certificate-check` and `fathom-manager-node-health-check`. An old overlay
that only patches `fathom-manager-role` would either fail to build or **grant the writes cluster-wide again**.
PR 2 rewrites the section for the new roles, tests the overlay, and puts the warning first in
the release note.
