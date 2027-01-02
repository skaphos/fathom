<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Feature Specification: Capability Selection

**Feature Branch**: `docs/422-capability-profile-spec`

**Created**: 2027-01-01, revised the same day after an adversarial review

**Status**: Accepted. The maintainer settled the [decisions](#decisions) on
2027-01-01. Not implemented yet; see [tasks.md](tasks.md).

**Input**: User description: "Let whoever runs Fathom turn capabilities on and
off, and have the matching permissions follow."

**Tracks**: skaphos/fathom#422 and its scope comments. Milestone v1.0.0. #400
documents why the default permissions are broad.

## What exists today

The manager always starts every controller and registers all 18 built-in adapters.
The operator has one ClusterRole holding the sum of what they need, and may
impersonate all 18 adapter reader accounts. Helm's `rbac.create` is all or nothing;
kustomize and OLM have no switch. Removing a grant by hand produces permission
errors that do not say the capability was turned off on purpose.

## Capabilities

There are 22. Each can be turned on or off on its own.

| Capability | What it does | Writes it needs |
|---|---|---|
| `dns-check` | Runs `DNSCheck` by starting probe pods in the check's namespace | create and delete pods, in any namespace |
| `active-probes` | Lets adapters do more than read: probe pods for coredns, node-local-dns and kube-state-metrics, and the cert-manager admission dry run | reader accounts create and delete pods, and create cert-manager `Certificate` and `Issuer`; the operator deletes leftover probe pods |
| `node-certificate-check` | Runs node agents for `NodeCertificateCheck` | DaemonSets, ServiceAccounts, Roles, RoleBindings, NetworkPolicies, ConfigMaps, admission policies |
| `node-health-check` | Runs node agents for `NodeHealthCheck` | the same set |
| `addon-<name>`, 18 of them | Runs one built-in adapter as its own reader account | none of its own; impersonation of that one account |

**What turning things off is worth.** The operator token's power drops materially once
it can no longer run pods, which #400 describes as equivalent to cluster-admin. Three
things let it: `dns-check`, either node check (through a DaemonSet), and `active-probes`
together with coredns, node-local-dns or kube-state-metrics (through their reader
accounts). While any of them is on, turning off the others reduces what Fathom does, not
what its token could be used for. Turning all four writing capabilities off is the simple
way to remove every one. It is not the only way: `active-probes` with cert-manager alone
runs no pods, though it can create cert-manager `Certificate` and `Issuer` objects. In
every case a token holder can still read through the enabled adapters' accounts and
falsify Fathom's own results. All this is about the accounts Fathom installs. Reader
accounts an administrator adds for runtime definitions count with whatever they were
given.

The rest is the **core** and is not a capability: `HealthCheck`, `ClusterHealth`,
`AddonCheck` reconciliation, report history and retention, events, leader election
and metrics. It cannot be turned off here; leader election and metrics keep the settings
they have. The core writes only Fathom's status and reports, events and its Lease, and
creates the access reviews that protect the metrics endpoint.

**Later capabilities.** Spec 015 plans on-demand check runs as a capability that is
off while it is alpha. A capability can therefore declare its own default. "On by
default" describes the 22 above.

Exact permissions: [contracts/permissions.md](contracts/permissions.md).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Install without write access to the cluster (Priority: P1)

A platform team wants add-on health on a shared cluster. Its reviewer must be able
to read the rendered manifests and see everything Fathom could do.

**Why this priority**: it is the request in #422, and the selection with a real
security benefit.

**Independent Test**: render the shipped read-only example and an Envoy Gateway
selection, inspect the grants, and run the latter in kind.

**Acceptance Scenarios**:

1. **Given** the shipped read-only example (the four writing capabilities off, all
   adapters on), **When** it is rendered, **Then** no account it installs can create pods,
   DaemonSets, Roles, RoleBindings or admission policies, and no reader account
   holds a write.
2. **Given** only `addon-envoy-gateway` on, **When** it runs in kind with leader
   election, **Then** its check reaches a verdict, reports are written, and old
   reports are pruned.
3. **Given** that install, **When** the operator's identity asks to impersonate
   another adapter's reader account, **Then** the API server refuses.

### User Story 2 - Turn off one capability (Priority: P1)

An administrator wants everything except one thing, such as workloads on nodes.

**Why this priority**: the scope comment requires each one to be switchable alone.

**Independent Test**: for each capability, render the install with only that one off
and compare it with the permission table.

**Acceptance Scenarios**:

1. **Given** one capability off, **When** the manifests are rendered, **Then**
   exactly the permissions only it needs are gone, and shared ones remain.
2. **Given** both node checks off, **When** they are rendered, **Then** no account they
   install can write DaemonSets, Roles, RoleBindings, NetworkPolicies or admission policies.
3. **Given** a capability off, **When** the manager starts, **Then** its controller, its
   background work and the watches on objects only it manages do not. The check kinds
   themselves are still watched: `HealthCheck`, retention and the report of a disabled
   check need that.

### User Story 3 - Understand why a check is not running (Priority: P1)

A developer applies a `DNSCheck` where DNS checks are turned off.

**Why this priority**: without this, checks silently never run or keep an old
`Pass`.

**Independent Test**: turn a capability off while a passing check exists; read the
check, its `HealthCheck` and the `ClusterHealth`.

**Acceptance Scenarios**:

1. **Given** the capability is off, **When** the check is reconciled, **Then**
   `Ready` is `False` with reason `CapabilityDisabled` and a message naming the
   capability; its result is `Unknown`, its history stays, and a `ClusterHealth` that
   counts it no longer shows `Pass`.
2. **Given** `active-probes` off, **When** a CoreDNS check runs, **Then** its
   read-only part is evaluated. DNS resolution is `Skipped` with the reason, or
   `Unknown` if the check asked for it explicitly.
3. **Given** a check that reports `CapabilityDisabled`, **When** someone runs `fathomctl run
   --wait` on it, **Then** the command stops at once with the reason.

### User Story 4 - Withdraw from a running cluster (Priority: P2)

An administrator has node checks running and decides to stop offering them.

**Why this priority**: once the capability is off, the operator can no longer clean
up node agents.

**Independent Test**: follow the procedure in kind, then in the wrong order.

**Acceptance Scenarios**:

1. **Given** node checks exist, **When** they are deleted, their agents are gone, and
   the capability is then turned off, **Then** nothing the agents used remains except
   the shared admission policy and any report ConfigMaps without an owner (#430), which
   the guide shows how to remove.
2. **Given** the capability was turned off first, **When** the administrator reads a
   remaining check or the metrics, **Then** both show that checks are affected. The
   check warns that agents may still run, and an ordinary delete of the check makes
   Kubernetes remove them.
3. **Given** a 0.7.x kustomize install applied with plain `kubectl`, **When** the
   administrator moves to a narrow selection in one step using the guide, **Then** no
   role, binding or reader account of an unselected capability remains.

### User Story 5 - Upgrade without noticing (Priority: P1)

An existing user upgrades and sets nothing.

**Why this priority**: the default must not change.

**Independent Test**: compare effective permissions before and after; run the
existing e2e suite.

**Acceptance Scenarios**:

1. **Given** no selection, **When** Fathom is upgraded, **Then** every capability that
   exists today is on and each account's effective permissions are unchanged, apart from
   the exceptions in FR-013.
2. **Given** roles managed by the administrator (`rbac.create=false`) and no
   selection, **When** Fathom is upgraded, **Then** it starts and works with the roles
   it had.
3. **Given** a selection that turns off everything unlisted, **When** a later release adds a
   capability, **Then** it stays off until it is listed.

### Edge Cases

- **No adapters selected**: no impersonation grant may be rendered. An empty
  `resourceNames` list means every ServiceAccount, not none.
- **A misspelled capability, or `active-probes` listed as enabled with no adapter that
  can use it**: rejected by the chart and by the manager. Turning off all adapters that
  can probe is fine while `active-probes` is not listed; it is then unused.
- **A kustomize overlay that lets one adapter probe and denies it to another**: the build
  fails. Active probes are one setting for the whole install.
- **A selection made outside the chart's `capabilities` values**: a separately mounted
  config file cannot change the selection. In `config.data`, `extraEnv` or `extraArgs`, the
  chart rejects it, because the roles would not follow.
- **A turned-off adapter's name** stays reserved; a runtime definition cannot take it.
- **A capability turned back on**: its checks run at the first reconcile, also those that
  had only run in part.
- **A probe pod left behind**: it has no API token. Once it is on a node, the kubelet ends
  it at its deadline. A pod that was never scheduled does no work, but has no deadline
  either: it stays, and would still run once if a node took it later. The cleanup deletes
  only finished pods, and only while it runs, so the rest is deleted by hand, or with the
  check in the case of `DNSCheck`.
- **During a rollout**, the old manager can lose a permission seconds before it is
  replaced, and may briefly report an error.

## Requirements *(mandatory)*

**Selection**

- **FR-001**: Each of the 22 capabilities MUST be switchable independently; the core
  MUST NOT be.
- **FR-002**: A selection MUST be able to turn off everything it does not list,
  including later capabilities. Otherwise an unlisted capability uses its own default,
  which is "on" for the 22 that exist today.
- **FR-003**: The selection MUST use the normal configuration model and take effect at
  manager start.
- **FR-004**: Unknown capabilities, invalid states and unusable combinations MUST be
  rejected by the chart and by the manager.

**Permissions**

- **FR-005**: Turning a capability off MUST remove every permission only it needs, in
  all roles and reader accounts. Shared permissions MUST stay while any enabled
  capability needs them.
- **FR-006**: Turning an adapter off MUST remove its ServiceAccount, its roles and the
  permission to impersonate it. Its name MUST stay reserved.
- **FR-007**: With `active-probes` off, built-in reader accounts MUST hold no write
  verb, and no read that only the active probes use.
- **FR-008**: The code that uses a permission MUST stay the single place that declares
  it. Manifests and a published reference table MUST be generated from there, and a
  test MUST fail when they disagree.

**Behavior**

- **FR-009**: The manager MUST NOT start anything belonging to a capability that is
  off, and MUST take the selection from configuration only.
- **FR-010**: A check that needs a capability that is off MUST report it as in User
  Story 3, never as a permission error, once the new manager runs. Its history MUST stay readable
  until it expires as usual. When the capability
  returns, the check MUST be evaluated at the first reconcile.
- **FR-011**: `HealthCheck`, `ClusterHealth` and retention MUST keep working for
  disabled kinds. All CRDs stay installed.
- **FR-012**: Metrics MUST show which capabilities are on, and how many existing checks
  cannot do what they were asked to because of each disabled one.
- **FR-013**: With no selection, permissions, controllers and results MUST equal those
  of the previous release. One exception: a Helm install with `leaderElect=false` gains
  `delete` on ConfigMaps in the operator namespace, which its node checks were missing.
  Grants proved to be unused may be removed.

**Install methods**

- **FR-014**: One Helm setting MUST drive both the manager and the rendered roles. With
  `rbac.create=false` it still drives the manager.
- **FR-015**: A kustomize part MUST switch a capability on and grant its permissions
  together, under any name prefix and namespace.
- **FR-016**: The OLM bundle MUST leave the selection to environment variables, which is
  how OLM users turn capabilities off. The documentation MUST
  say that the bundle's permissions stay, and that a capability that ships off cannot be
  turned on there, because the bundle lacks its permissions.
- **FR-017**: The documentation MUST give the withdrawal order, what happens to people
  who skip it, and the exact objects to delete when moving from 0.7.x.
- **FR-018**: One read-only example selection MUST be shipped and tested, for Helm and for
  kustomize.
- **FR-019**: What works around the roles today MUST keep working after the split: the
  permission check of `fathomctl upgrade` MUST cover what the upgrade now needs, and the
  documented restricted install MUST be rewritten for the new roles.

## Success Criteria *(mandatory)*

- **SC-001**: The read-only example grants no write outside Fathom's own resources,
  events, its Lease and access reviews.
- **SC-002**: For every capability, turning only it off changes the rendered
  permissions by exactly its exclusive rows in the table, in Helm and kustomize.
- **SC-003**: The enabled checks run using only the rendered permissions.
- **SC-004**: The check alone tells its reader which capability is off.
- **SC-005**: After the withdrawal guide, nothing from a withdrawn capability is left except
  reports, which expire as usual, and nothing of another install was touched.
- **SC-006**: An upgrade without a selection changes no effective permission, apart from
  the exceptions in FR-013.

## Assumptions

- Runtime addon loading keeps its own switch. Its grants are reads and status writes
  on Fathom's own kinds, and stay in the core.
- The withdrawal order relies on deleting the check. Cases where agents outlive their
  check belong to #396.

## Later

| Left out | Why |
|---|---|
| Permission check at manager start, with an exit | It could stop installs that work today, such as an administrator's role copy without the admission-policy reads, which are needed only once a node check runs |
| Detecting missing or leftover permissions, with a metric | At start, Helm has not yet deleted the old roles; reader accounts that are gone cannot be named; on OLM it would complain about every capability that is off |
| `fathomctl status` lines and a refusal in `fathomctl upgrade` | The check's status, the metric and the chart notes cover the first version |
| Namespace allowlist for probes | See D6 |
| Draining node agents before the switch | See D3 |
| Changes without a restart; switches per namespace or check family | Nobody has asked for them |

## Decisions

**Accepted on 2027-01-01 by Shawn Stratton**, all six as recommended, after an
adversarial review that agreed with them.

| # | Decision | Accepted | What the alternative would have meant |
|---|---|---|---|
| D1 | What is selected | One switch per capability, plus a rule for unlisted ones | Named profiles are shorter to document but cannot express "everything except node checks", and need a rule for new adapters |
| D2 | Shape of the roles | One role per capability, shared permissions repeated. Kustomize adds parts to a minimal base | One computed role keeps today's object count, but kustomize cannot compute it; its users would need a generator command |
| D3 | Node agents when a node check is turned off | Delete the checks first. Kubernetes removes the agents, also if the order was wrong | A draining state keeps the check objects, but adds a third state, a drain controller and a two-step rollout |
| D4 | What a disabled check adds to `ClusterHealth` | `Unknown`, so it is not green | `Skipped` keeps it green and hides checks someone still relies on |
| D5 | OLM | Capabilities can be turned off; the bundle's permissions stay | Narrower permissions need an extra bundle per supported selection |
| D6 | Namespace allowlist for probes | A separate story | Roles per listed namespace, changes to the leftover-pod cleanup and rules for checks outside the list, all before anything ships |
