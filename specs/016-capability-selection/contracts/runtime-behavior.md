<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Contract: what a turned-off capability looks like

## What does not start

| Off | Not started |
|---|---|
| `dns-check` | the `DNSCheck` controller |
| `dns-check` and `active-probes` | the leftover-pod cleanup |
| a node check | that kind's controller. With both off, there is no cache for the kinds they manage, and the ServiceAccount cache covers the operator namespace only |
| `addon-<name>` | the adapter is not registered |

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
| `NodeHealthCheck` `summary` | cleared, so its wrapper shows the message |
| `AgentReady`, `CoverageComplete`, `ReportsAuthentic`, and `AgentPrivileged` on `NodeHealthCheck` | `Unknown / CapabilityDisabled`: nobody is watching the agents |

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

**Check run requests** (spec 015): a request for a check whose capability is off is
rejected with `CapabilityDisabled`. It is not accepted and left to time out.

## Metrics

| Metric | Value |
|---|---|
| `fathom_capability_enabled{capability}` | `1` or `0`, from every replica |
| `fathom_capability_blocked_checks{capability}` | existing checks that report `CapabilityDisabled`, or whose explicitly requested active part is `Unknown`, because it is off |

The second is reported by the leader only, which is the replica that writes these statuses.
A part that is merely `Skipped` does not count: nobody asked for it. Deleted checks leave the
count. Above zero means checks to delete or change, or a capability to turn back on.

## Withdrawal order

**Node checks.** The operator creates agents; Kubernetes removes them when the check is
deleted.

1. Delete the checks of that kind, in Git first if they live there. Do not use
   `--cascade=orphan`.
2. Wait until this lists nothing (for certificate checks, use
   `source-kind=NodeCertificateCheck`):

   ```sh
   kubectl get daemonsets,pods,serviceaccounts,roles,rolebindings,networkpolicies -A \
     -l fathom.skaphos.io/managed-by=fathom,fathom.skaphos.io/source-kind=NodeHealthCheck
   ```

3. Turn the capability off.
4. Once no enabled capability uses it, delete the policy that protected the reports.
   Today that means both node checks are off:

   ```sh
   kubectl delete validatingadmissionpolicybinding,validatingadmissionpolicy \
     fathom-node-report-authenticity
   ```

**If you skip steps 1 and 2**, the agents keep running, with their host mounts, root or
host network if the check used them, and a token that can write their reports. Nothing
reads the reports, repairs the agents or updates their image. The check and
`fathom_capability_blocked_checks` show it. Deleting the checks still removes everything,
because Kubernetes does it, not the operator. If a check was already deleted with
`--cascade=orphan`, delete what the command in step 2 lists.

**Probes.** Turn the capability off. If both probe capabilities are off, delete finished
pods the old manager could not:

```sh
kubectl get pods -A -l fathom.skaphos.io/managed-by=fathom,fathom.skaphos.io/probe
```

**Adapters.** Turn it off. Nothing runs for them.

## Removing old objects

Helm, and Argo CD or Flux with pruning on, delete what is no longer rendered, including on
the way from 0.7.x. Helm deletes it right after it updates the Deployment, so the old
manager can miss a permission for the last seconds of its life.

Plain `kubectl apply` deletes nothing. After applying the new overlay, delete by label. For
an adapter that was turned off, this includes its active-probe roles:

```sh
kubectl delete clusterrole,clusterrolebinding,role,rolebinding,serviceaccount -A \
  -l fathom.skaphos.io/addon=cilium
```

For any other capability, `active-probes` included:

```sh
kubectl delete clusterrole,clusterrolebinding,role,rolebinding -A \
  -l fathom.skaphos.io/capability=node-health-check
```

To go from **0.7.x** straight to a narrow selection:

1. If a node check will be off, delete its checks and wait, as above, while 0.7.x still
   runs.
2. Apply the new overlay with the prefix and namespace of the old install. This narrows
   `fathom-manager-role` and `fathom-leader-election-role` in place.
3. Delete what 0.7.x had and the overlay does not. Names assume the prefix `fathom-`;
   replace it if yours differs.

   | Object | When | How |
   |---|---|---|
   | Role and RoleBinding `fathom-addon-impersonator` | always: it allows impersonating all 16 reader accounts | by name; it has neither label |
   | ServiceAccount, ClusterRole and ClusterRoleBinding `fathom-addon-<name>` | for every adapter that is off | by the `addon` label, which 0.7.x already sets on these three |
   | ValidatingAdmissionPolicy and ValidatingAdmissionPolicyBinding `fathom-node-report-authenticity` | when both node checks are off and no agent is left | by name, as in the withdrawal order |

   The adapter names are `argocd`, `azure-workload-identity`, `cert-manager`, `cilium`,
   `coredns`, `descheduler`, `envoy-gateway`, `external-dns`, `external-secrets`, `istio`,
   `keda`, `kube-state-metrics`, `kured`, `metrics-server`, `node-local-dns` and `vpa`.

4. Confirm with `kubectl auth can-i --list -n fathom-system --as
   system:serviceaccount:fathom-system:fathom-controller-manager`.

Helm users need only step 1, and the admission policy from step 3: the operator creates it,
so Helm does not know it.

Upgrading without a selection leaves `fathom-addon-impersonator` behind too. It grants
nothing new then, and can be deleted once the new manager runs.

## Restricted installs

`docs/reference/operator-rbac.md` (added by #436) describes an overlay that moves the
node-check writes from `manager-role` into one namespace. After the split those writes are in
`manager-node-certificate-check` and `manager-node-health-check`. An old overlay that only
patches `manager-role` would either fail to build or **grant the writes cluster-wide again**.
PR 2 rewrites the section for the new roles, tests the overlay, and puts the warning first in
the release note.
