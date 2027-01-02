<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Contract: permissions per capability

Built at `2de0fda` from the markers, the adapters' `RBACRules()`, the hand-written
Roles and the client calls. PR 2 generates this table as
`docs/reference/capabilities.md`.

Verbs: `c` create, `d` delete, `g` get, `l` list, `p` patch, `u` update, `w` watch.

> The operator token's power drops materially once nothing below lets it run pods: no
> `dns-check`, no node check, and no `active-probes` together with coredns, node-local-dns
> or kube-state-metrics. Turning `dns-check`, `active-probes` and both node checks off is the
> simple way to get there. The generated page carries this note too.

## Core

| Resource | Verbs | Used by |
|---|---|---|
| `addonchecks`, `dnschecks`, `nodecertificatechecks`, `nodehealthchecks`, `healthchecks`, `clusterhealths` | `g l w`; `/status` `g p u` | their controllers. Also needed while a kind is off: `HealthCheck` and retention read and watch all four check kinds, and the reporter writes their `/status`. Only `update` on `/status` is known to be used; T064 decides the other two |
| `addondefinitions`, `addondefinitionbindings` | `g l w`; `/status` `g p u` | runtime addon loading |
| `healthreports` | `c d g l p w` | checks, history, retention |
| `namespaces` | `g` | retention |
| `events` (`events.k8s.io`) | `c p` | every controller that records events; each declares it itself |
| `events` (core group), all namespaces | `c p` | no request seen; T064 decides |
| `serviceaccounts`, operator namespace | `g l w` | finding reader accounts; runtime addon loading. Declared cluster-wide until PR 2 |
| `leases`, operator namespace | `c g u` | leader election |
| `events`, operator namespace | `c p` | leader election |
| `tokenreviews`, `subjectaccessreviews` | `c` | metrics endpoint |

## Operator, per capability

A row disappears with the last enabled capability marked in it.

| Resource | Verbs | `dns-check` | `active-probes` | `node-certificate-check` | `node-health-check` |
|---|---|:-:|:-:|:-:|:-:|
| `dnschecks/finalizers` | `u` | x | | | |
| `nodecertificatechecks/finalizers` | `u` | | | x | |
| `nodehealthchecks/finalizers` | `u` | | | | x |
| `nodes` | `g` | | | | x |
| `pods` | `c g` | x | | | |
| `pods` | `d` | x | x | | |
| `pods` | `l` | x | x | x | x |
| `daemonsets` | `c d g l u w` | | | x | x |
| `serviceaccounts`, all namespaces | `c g l u w` | | | x | x |
| `configmaps` | `c g l u w` | | | x | x |
| `configmaps`, operator namespace | `d` | | | x | x |
| `roles`, `rolebindings`, `networkpolicies` | `c g l u w` | | | x | x |
| `validatingadmissionpolicies`, `validatingadmissionpolicybindings` | `c g l u w` | | | x | x |

`active-probes` creates pods through the reader accounts; the operator needs only
`list` and `delete`, for the leftover-pod cleanup, and only while coredns, node-local-dns or
kube-state-metrics is on. cert-manager starts no pods. `DNSCheck` deletes its own pods and
declares that itself; its `list` is for the cleanup.

ConfigMap `delete` is what clusters that enforce owner-reference permissions require before
the operator may adopt a report. It follows the node checks, not `leaderElect`: today the
chart drops it when leader election is off, and adoption in the operator namespace then fails.

## Reader accounts

Each `addon-<name>` owns one ServiceAccount, its ClusterRole, and `impersonate` on that
one account. Reads are listed in
[docs/reference/rbac.md](../../../docs/reference/rbac.md). Accounts are not shared.

These rules belong to `active-probes`, and need the adapter as well:

| Account | Resource | Verbs | Used for |
|---|---|---|---|
| `coredns`, `node-local-dns` | `pods` | `c d g` | `dns_resolution` |
| `kube-state-metrics` | `pods` | `c d g` | `metrics_endpoint` |
| `kube-state-metrics` | `services` | `g` | `metrics_endpoint` |
| `cert-manager` | `certificates`, `issuers` | `c` | admission dry run; RBAC cannot limit `create` to dry runs |

cert-manager's reads of its webhook Service and webhook configurations stay passive. The
`webhookProbe` threshold also turns on those plain read checks, and they keep running when
active probes are off; only the dry run stops.

Splitting a rule moves only the verbs above. All other verbs stay on the passive side, so
the split changes no account's total. CoreDNS has one rule for pods and Services today: its
pod `get` moves, and its pod `list` and Service reads stay passive. #440 trims verbs that no
adapter uses; this table assumes it has landed.

## Who can run pods

| Off | Directly | Through a DaemonSet |
|---|---|---|
| nothing | operator, three reader accounts | operator |
| `dns-check` | three reader accounts | operator |
| `dns-check`, `active-probes` | nobody | operator |
| both node checks | operator, three reader accounts | nobody |
| `dns-check`, both node checks, and the three adapters that probe with pods | nobody | nobody |
| all four writing capabilities (the read-only example) | nobody | nobody |

"Nobody" means none of the accounts Fathom installs. An account an administrator adds for a
runtime definition can do what its own roles say, and the operator can act as it.

## Object names

This contract and the tasks use **base names**, such as `manager-dns-check`. What is installed
depends on the method:

| Installed with | Base name `X` becomes | Operator ServiceAccount |
|---|---|---|
| `config/default`, `install.yaml`, OLM's input | `fathom-X` | `fathom-controller-manager` |
| an overlay on `config/selective` | its own `namePrefix`, then `X` | `controller-manager` with that prefix |
| a component added next to `config/default` | `X`, unchanged | as `config/default` |
| Helm | `<fullname>-X`; `<fullname>` comes from the release name | `<fullname>`, or `serviceAccount.name` |

Two core names differ in Helm today and stay: `manager-role` and `manager-rolebinding` are both
`<fullname>-manager`, and the leader-election Role and its binding are both
`<fullname>-leader-election`.

Objects the operator creates at run time get no install prefix. The operator chooses their
names: `fathom-node-report-authenticity` is the whole name of the policy and its binding, agent
objects are named after their check (or a hash, when that is too long), and the Lease is named by
`leader_election_id`.

## Rendering rules

- One ClusterRole and binding per operator capability, `manager-<capability>`. The core
  keeps `manager-role` and `manager-rolebinding`, so an upgrade narrows them in place.
  Each role is complete; shared permissions repeat. Namespaced permissions get a Role
  and RoleBinding.
- In the chart, every role depends on `rbac.create`, and besides that only on this:

  | Role | Rendered when |
  |---|---|
  | `manager-dns-check`, `manager-node-certificate-check`, `manager-node-health-check` | that one capability is on. Each node check has its own copy of the shared rules, ConfigMap `delete` included, so neither depends on the other |
  | `addon-<name>`, `addon-impersonator-<name>` | that one adapter is on |
  | `addon-<name>-active`, `manager-active-probes-<name>` | **both** `active-probes` and that adapter are on |
  | leader-election Role | `leaderElect` is on |
  | metrics review role | secure metrics are served |
  | `manager-role`, the core's ServiceAccount Role | always. This includes the runtime loading grants, whatever its switch and the adapters are set to |
- One impersonation Role per adapter, `addon-impersonator-<name>`, always with exactly
  one `resourceNames` entry.
- For `active-probes`, each of the four adapters gets a ClusterRole
  `addon-<name>-active`. The cleanup permission is `manager-active-probes-<name>`, one
  per adapter that needs probe pods, so that kustomize can add each on its own. The marker
  names a single `manager-active-probes`; the generator copies its rules into these three and
  does not write that one.
- Every object of a capability, ServiceAccounts included, carries the label
  `fathom.skaphos.io/capability`.
- Every object that exists for one adapter also carries `fathom.skaphos.io/addon: <name>`:
  its ServiceAccount, its ClusterRole and binding, its impersonation Role and binding, and
  its `-active` and `manager-active-probes-<name>` roles and bindings.
- The labels are for finding objects. They are the same in every install, so nothing may be
  deleted by label alone.
