<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Research: Capability Selection

Read at `2de0fda`. "Tested" means tried in a throwaway directory for this spec.

## R1. Permissions cannot be split by reading the markers

- **Missing**: `AddonCheckReconciler.adapterClient` lists ServiceAccounts through the
  cache, and the runtime definition controllers watch them. Only the two node controllers
  declare it. Dropping their markers would fail every `AddonCheck`. Reader accounts live
  in the operator namespace, so the core needs only a Role there, with the cache limited
  to match when no node check is on.
- **Misplaced**: ConfigMap `delete` sits in the leader-election Role and its chart copy,
  but serves node reports. The chart renders it only with `leaderElect`, so an install with
  node checks and no leader election lacks it. It moves to the node checks.
- **Unused**: the node controllers declare pod `get` and only list.
- **Mixed in adapters**: coredns, node-local-dns and kube-state-metrics `get` pods only
  through `probe.Launcher`, and kube-state-metrics reads its Service only in
  `metrics_endpoint`. Their passive rules grant these today. CoreDNS's Service read is
  passive.
- **Passive although it looks active**: cert-manager reads its webhook Service and webhook
  configurations only when `webhookProbe` is on. They are plain reads with their own results,
  so they keep running without active probes and stay with the adapter.

So the split must be proved by running it. `owner_reference_permission_test.go` already
impersonates an identity holding exactly the shipped roles in envtest. PR 1 extends that
to the manager.

## R2. Source of truth

Markers stay the source and gain `roleName=manager-<capability>`. The pinned
controller-gen v0.23.0 writes one role per name (tested, also for a namespaced Role). A
permission with two users is declared twice. RBAC adds roles up, so omitting one role
removes exactly what nothing else grants, and no code computes shared rules.

Adapter rules gain a capability tag in `RBACRules()`. Splitting on write verbs instead
would leave the active-only reads in R1 behind. The write check stays as a guard: a
built-in write rule without the tag fails the test.

`internal/capability` lists the identifiers and their defaults for the manager and the
generator.

*Rejected*: a Go table replacing the markers (the constitution requires markers);
ClusterRole aggregation (the grant would depend on labels elsewhere).

## R3. Kustomize

Kustomize cannot remove one rule or one `resourceNames` entry by meaning, but it adds
whole objects reliably. Hence a minimal base with components, one impersonation Role per
adapter, and one environment variable per capability. Tested with v5.8.3: variables from
several components merge, prefix and namespace reach component objects, `resourceNames`
follows the renamed account, and listing both variants of an adapter fails.

*Rejected*: components that remove things from `config/default` (about 18 for an
add-on-only install, and later capabilities would be on by surprise).

Adding a component to an overlay on a base that already has a prefix also works (tested): the
environment variable lands on the prefixed Deployment and the binding names the prefixed
ServiceAccount. With a second `namePrefix` the base's objects are renamed again, for example
to `fathom-fathom-controller-manager`.

A mix of read-only and active variants can be refused at build time (tested, in both orders):
each variant's JSON patch tests an annotation that the other kind sets. Two of the same kind
pass. An `-active` variant must therefore include the adapter's role directory, not its
read-only component.

The cost is more objects in the default install, and the old impersonation Role left
behind by plain `kubectl apply`.

## R4. Helm

Unknown values are accepted silently today (tested), so the new block needs a closed
schema. Helm v4.3.3 creates and updates everything, then deletes dropped objects, then
waits (read: `pkg/kube/client.go`, `pkg/action/upgrade.go`). New roles therefore exist
before the new manager, and dropped ones go shortly after its rollout starts.

## R5. OLM

A Subscription can set environment variables; permissions come from the bundle (read:
OLM's `subscription-config.md`). operator-sdk v1.42.3 collects the rules of every
ClusterRole bound to the Deployment's ServiceAccount into one `clusterPermissions` entry,
and Roles likewise (read: `applyClusterRoles`, `applyRoles`), so the split should give the
same CSV permissions. PR 2 confirms it by building a bundle.

## R6. No permission check at start

Considered and dropped. Admission policies are read through an informer that starts on
first use, so a role copy without those rules runs today and would exit after an upgrade.
Under Helm, dropped roles can still exist when the new manager starts. Access reviews for
reader accounts need names that are gone once the accounts are. On OLM the metric would
always be set. A missing watch permission keeps failing as it does today.

## R7. Status of affected checks

Without a reporter an old `Pass` would flow into `ClusterHealth` with nothing evaluating
it. The reporter needs only core permissions, because `HealthCheck` and retention already
watch those kinds. `Unknown` is the API's word for no evidence, and every `lastResult`
accepts it, so `v1` does not change.

Adapters must know not to probe. `adapter.Request` gains a field, `PolicyRule` the tag,
and outcomes gain `Unknown`: additive, contract 1.2.0. `Outcome.Valid`, `FamilyOutcome` and
`FamilyRatioVerdict` must all know it: today each of the last two ignores unknown outcomes, so a
family's `Pass` would hide it. Letting the create call fail would
show the permission error the issue rules out.

## R8. Turning off node checks

Each check owns its ServiceAccount, Role, RoleBinding, NetworkPolicy and DaemonSet, so
deleting it removes them without the operator, before or after the switch. Report ConfigMaps
are the exception: they are created without an owner and adopted later, which can be refused
(#430). The guide says how to remove them; fixing it belongs to #430. Of these, the
operator itself may delete only the DaemonSet. The admission policy has no owner and the
operator cannot delete it; a cluster-wide delete grant to support giving up grants would
be backwards.

## Not verified

- OLM and the bundle build on a real run.
- Components loaded from a tagged GitHub URL.
- Whether more permissions are undeclared; PR 1's test decides.
