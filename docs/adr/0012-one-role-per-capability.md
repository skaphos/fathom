<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# ADR 0012: One role per capability, generated from the markers

- **Status:** Accepted
- **Date:** 2027-01-01
- **Deciders:** Shawn Stratton
- **Tracking:** skaphos/fathom#422; spec `specs/016-capability-selection/`

## Context

The operator had one ClusterRole. It held what every check kind and every adapter
might need, so an install that never ran a node check still let the operator create
DaemonSets and Roles in every namespace. Users who wanted less had to patch rules
out of a generated role by their position in a list.

Selecting capabilities at install time (#422) only reduces permissions if each
capability's permissions can be left out without breaking another's. Merging
markers hides that: a controller can rely on a permission that only another one
declares.

## Decision

1. **A capability is the unit.** `internal/capability` lists them: `dns-check`,
   `active-probes`, `node-certificate-check`, `node-health-check`, and one per
   adapter. Everything else is the core and always installed.
2. **One complete role per capability.** The operator's are called
   `manager-<capability>`. A permission that two capabilities need is repeated in
   both roles, so neither depends on the other. The core keeps `manager-role`.
3. **The markers stay the source.** A marker names its role with `roleName`, and
   one for the operator namespace has `namespace=system`. An adapter's rule names
   its capability with a tag. controller-gen and `rbacgen` write the kustomize
   files, the chart's data and the reference from these. Nobody edits a role.
4. **Adapters that probe have two roles.** What only active probes need is in
   `addon-<name>-active`, and the operator's cleanup permission is in
   `manager-active-probes-<name>`, one per adapter that launches pods. Both depend
   on two capabilities, so they are separate objects.
5. **One impersonation Role per adapter**, which names one ServiceAccount.
6. **Tests carry the claim.** `internal/app` runs each controller on only its own
   markers, and the operator without each capability's role.
   `scripts/capability_rbac_test.go` compares what every account of a default
   install may do with a recorded baseline, for each install method.

## Consequences

- A default install may do what it could before, apart from two grants (18
  permissions) that nothing used.
- There are more objects: the chart renders 117 RBAC objects by default, where
  0.7.0 rendered 58. Their names and labels say what each is for.
- Overlays that patched `manager-role` by rule position have to change. `RELEASE.md`
  covers it.
- A change of any permission fails the baseline test until the difference is
  reviewed and recorded.

## Alternatives considered

- **Aggregated ClusterRoles**: one binding, and capabilities add rules by label. Any
  ClusterRole with the label would widen the operator, and namespaced Roles cannot
  aggregate.
- **Shared roles for shared permissions**: fewer repeated rules, but each shared role
  then depends on a combination of capabilities, in kustomize, in Helm and in the
  reader's head.
- **Conditions in hand-written templates**: the chart and kustomize would drift from
  the markers and from each other.
- **Patches that remove rules**: these break whenever the order of the rules changes,
  and fail open when they no longer match.
