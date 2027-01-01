<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Contract: selecting capabilities

## Manager

| Config key | Flag | Environment variable |
|---|---|---|
| `capabilities.unlisted` | `--capability-unlisted` | `FATHOM_CAPABILITIES_UNLISTED` |
| `capabilities.<id>` | `--capability-<id>` | `FATHOM_CAPABILITIES_<ID>` |

In keys and variables `-` becomes `_`: `FATHOM_CAPABILITIES_NODE_HEALTH_CHECK`,
`FATHOM_CAPABILITIES_ADDON_ENVOY_GATEWAY`. A capability is `enabled`, `disabled`, or
empty for "not listed".

`unlisted` decides what happens to capabilities that are not listed:

- `default`, the shipped value: each uses its own default. That is on for the 20 that
  exist today. A later capability that ships off is turned on only by listing it.
- `disabled`: all of them are off.

`unlisted: enabled` is rejected, by the chart and the manager, with a message that
explains these two values: it would read as "turn on everything", which neither does. Any
other value, an unknown key, or an unknown `FATHOM_CAPABILITIES_` variable is also an
error.

| Selection | Result |
|---|---|
| nothing set | all 20 on |
| `node_health_check=disabled` | everything else |
| `unlisted=disabled`, `addon_envoy_gateway=enabled` | Envoy Gateway only, also after upgrades |
| `unlisted=disabled`, `active_probes=enabled` | error: no selected adapter can use it |
| coredns, node-local-dns, kube-state-metrics and cert-manager `disabled` | everything else; `active-probes` is on by default but unused, which is no error |
| `unlisted=disabled` | starts, and logs that nothing will be checked |

## Helm

The shipped read-only example, rendered in a test:

```yaml
capabilities:
  unlisted: default
  dnsCheck: disabled
  activeProbes: disabled
  nodeCertificateCheck: disabled
  nodeHealthCheck: disabled
  addons: {}                    # for example {istio: disabled}
```

- One template helper computes the effective state; the flags and every role come from
  it. Each capability's own default is generated into the chart's data file, so the chart
  and the manager cannot differ.
- The chart **always** passes `--capability-unlisted` and every capability as a flag, with
  the **declared** value, empty for the ones not listed. That includes the shipped values. A
  flag that is given outranks environment and config file even when it is empty, so no
  config file, wherever it is mounted, can change the selection behind the roles. The manager
  can still tell "listed as enabled" from "on by default": only
  the first makes `active-probes` without a usable adapter an error.
- The schema rejects unknown keys and adapter names. Rendering fails, naming `capabilities`
  as the place to set it, when a capability is set in:
  - `extraArgs`: any `--capability-` flag. `extraArgs` comes after the chart's own flags, and
    the last of two equal flags wins, so this one would take effect;
  - `extraEnv` (`FATHOM_CAPABILITIES_*`) and `config.data`: the chart's flags would win, and
    the setting would be ignored without a word.
- With `rbac.create=false` only the flags are rendered. The administrator keeps the
  roles in step using the reference table.
- While a node check is off, the chart notes say: delete the checks of that kind
  **before** turning it off; if any remain, delete them now. The comment on the value
  says the same.

## Kustomize

`config/default` renders the core and every capability that is on by default, which today
is all 20. `config/selective` is the core with `FATHOM_CAPABILITIES_UNLISTED=disabled`. Each Component under
`config/components/capabilities/` adds one capability's roles **and** its environment
variable:

```yaml
namespace: fathom-system
namePrefix: fathom-
resources:
  - https://github.com/skaphos/fathom//config/crd?ref=vX.Y.Z
  - https://github.com/skaphos/fathom//config/selective?ref=vX.Y.Z
components:
  - https://github.com/skaphos/fathom//config/components/capabilities/addon-envoy-gateway?ref=vX.Y.Z
```

The overlay sets the namespace and prefix, so they reach the components' objects.

To add a capability that ships off to the full install, list its component next to
`config/default` instead. **Do not set `namePrefix` in that overlay**: `config/default`
already has one, and it would be applied twice, renaming every object of the running install.
The component's own roles then have no prefix; their bindings still find the manager.

A component cannot react to another one, so `active-probes` has none. coredns,
node-local-dns, kube-state-metrics and cert-manager come as `addon-<name>` (reads) and
`addon-<name>-active` (the same plus its active probes, and
`FATHOM_CAPABILITIES_ACTIVE_PROBES=enabled`); list one.

The setting is global, so use the same variant for all of the four you select. **A mix fails
the build**: each variant tests and sets an annotation on the manager Deployment that
`config/selective` provides, and the second kind finds the wrong value. Listing both variants
of one adapter fails too.

## OLM

Set the variables under `spec.config.env` of the Subscription. The manager stops using
the capability; the bundle's permissions stay. The bundle is built from `config/default`,
so a capability that ships off **cannot be turned on** with OLM: the manager would start it
without its permissions. Install with Helm or kustomize for either.

## fathomctl

`install` and `upgrade` take the selection through `-f` and `--set`. `run --wait` treats
`CapabilityDisabled` as final. The permission check of `upgrade` also covers `delete` on
ClusterRoles, ClusterRoleBindings, Roles, RoleBindings and ServiceAccounts, because Helm now
deletes some of them during an upgrade. Nothing else changes.
