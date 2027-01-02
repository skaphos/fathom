<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Contract: selecting capabilities

## Names

One rule turns a capability's ID into every name:

- **Helm value** under `capabilities`: the ID itself.
- **Flag**: `--capability-` and the ID.
- **Config file key** under `capabilities`: the ID with `-` as `_`, because environment
  variables are derived from these keys, and a shell cannot assign one that contains `-`.
- **Environment variable**: `FATHOM_CAPABILITIES_` and that key in capitals.

The Helm keys are flat and hyphenated, unlike the chart's other values, so that the name in
a role's label, in a check's message and in the values file is the same.

| ID and Helm value | Flag | Config file key | Environment variable |
|---|---|---|---|
| `unlisted` | `--capability-unlisted` | `unlisted` | `FATHOM_CAPABILITIES_UNLISTED` |
| `dns-check` | `--capability-dns-check` | `dns_check` | `FATHOM_CAPABILITIES_DNS_CHECK` |
| `active-probes` | `--capability-active-probes` | `active_probes` | `FATHOM_CAPABILITIES_ACTIVE_PROBES` |
| `node-certificate-check` | `--capability-node-certificate-check` | `node_certificate_check` | `FATHOM_CAPABILITIES_NODE_CERTIFICATE_CHECK` |
| `node-health-check` | `--capability-node-health-check` | `node_health_check` | `FATHOM_CAPABILITIES_NODE_HEALTH_CHECK` |
| `addon-argocd` | `--capability-addon-argocd` | `addon_argocd` | `FATHOM_CAPABILITIES_ADDON_ARGOCD` |
| `addon-azure-workload-identity` | `--capability-addon-azure-workload-identity` | `addon_azure_workload_identity` | `FATHOM_CAPABILITIES_ADDON_AZURE_WORKLOAD_IDENTITY` |
| `addon-cert-manager` | `--capability-addon-cert-manager` | `addon_cert_manager` | `FATHOM_CAPABILITIES_ADDON_CERT_MANAGER` |
| `addon-cilium` | `--capability-addon-cilium` | `addon_cilium` | `FATHOM_CAPABILITIES_ADDON_CILIUM` |
| `addon-coredns` | `--capability-addon-coredns` | `addon_coredns` | `FATHOM_CAPABILITIES_ADDON_COREDNS` |
| `addon-descheduler` | `--capability-addon-descheduler` | `addon_descheduler` | `FATHOM_CAPABILITIES_ADDON_DESCHEDULER` |
| `addon-envoy-gateway` | `--capability-addon-envoy-gateway` | `addon_envoy_gateway` | `FATHOM_CAPABILITIES_ADDON_ENVOY_GATEWAY` |
| `addon-external-dns` | `--capability-addon-external-dns` | `addon_external_dns` | `FATHOM_CAPABILITIES_ADDON_EXTERNAL_DNS` |
| `addon-external-secrets` | `--capability-addon-external-secrets` | `addon_external_secrets` | `FATHOM_CAPABILITIES_ADDON_EXTERNAL_SECRETS` |
| `addon-istio` | `--capability-addon-istio` | `addon_istio` | `FATHOM_CAPABILITIES_ADDON_ISTIO` |
| `addon-keda` | `--capability-addon-keda` | `addon_keda` | `FATHOM_CAPABILITIES_ADDON_KEDA` |
| `addon-kube-state-metrics` | `--capability-addon-kube-state-metrics` | `addon_kube_state_metrics` | `FATHOM_CAPABILITIES_ADDON_KUBE_STATE_METRICS` |
| `addon-kured` | `--capability-addon-kured` | `addon_kured` | `FATHOM_CAPABILITIES_ADDON_KURED` |
| `addon-metrics-server` | `--capability-addon-metrics-server` | `addon_metrics_server` | `FATHOM_CAPABILITIES_ADDON_METRICS_SERVER` |
| `addon-node-local-dns` | `--capability-addon-node-local-dns` | `addon_node_local_dns` | `FATHOM_CAPABILITIES_ADDON_NODE_LOCAL_DNS` |
| `addon-velero` | `--capability-addon-velero` | `addon_velero` | `FATHOM_CAPABILITIES_ADDON_VELERO` |
| `addon-vpa` | `--capability-addon-vpa` | `addon_vpa` | `FATHOM_CAPABILITIES_ADDON_VPA` |

`unlisted` is not a capability; it follows the same rule. Kustomize components use the ID as
directory name ([below](#kustomize)).

## Manager

A capability is `enabled`, `disabled`, or empty for "not listed".

`unlisted` decides what happens to capabilities that are not listed:

- `default`, the shipped value: each uses its own default. That is on for the 21 that
  exist today. A later capability that ships off is turned on only by listing it.
- `disabled`: all of them are off.

`unlisted: enabled` is rejected, by the chart and the manager, with a message that
explains these two values: it would read as "turn on everything", which neither does. Any
other value, an unknown key, or an unknown `FATHOM_CAPABILITIES_` variable is also an
error.

| Selection | Result |
|---|---|
| nothing set | all 21 on |
| `node-health-check: disabled` | everything else |
| `unlisted: disabled`, `addon-envoy-gateway: enabled` | Envoy Gateway only, also after upgrades |
| `unlisted: disabled`, `active-probes: enabled` | error: no selected adapter can use it |
| `addon-coredns`, `addon-node-local-dns`, `addon-kube-state-metrics` and `addon-cert-manager` all `disabled` | everything else; `active-probes` is on by default but unused, which is no error |
| `unlisted: disabled` | starts, and logs that nothing will be checked |

## Helm

The shipped read-only example, rendered in a test:

```yaml
capabilities:
  dns-check: disabled
  active-probes: disabled
  node-certificate-check: disabled
  node-health-check: disabled
```

Envoy Gateway only:

```yaml
capabilities:
  unlisted: disabled
  addon-envoy-gateway: enabled
```

The shipped `values.yaml` has `unlisted: default` and every ID with an empty value.

- One template helper computes the effective state; the flags and every role come from
  it. Each capability's own default is generated into the chart's data file, so the chart
  and the manager of one release agree. The chart needs an image of its own release: an older
  manager does not know the flags and refuses to start.
- The chart **always** passes `--capability-unlisted` and every capability as a flag, with
  the **declared** value, empty for the ones not listed. That includes the shipped values. A
  flag that is given outranks environment and config file even when it is empty, so no
  config file, wherever it is mounted, can change the selection behind the roles. The manager
  can still tell "listed as enabled" from "on by default": only
  the first makes `active-probes` without a usable adapter an error.
- The schema lists `unlisted` and the 21 IDs and rejects every other key. Rendering fails, naming `capabilities`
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
is all 21. `config/selective` is the core with `FATHOM_CAPABILITIES_UNLISTED=disabled`. Each
Component `config/components/capabilities/<id>` adds one capability's roles **and** its
environment variable:

```yaml
namespace: fathom-system
namePrefix: fathom-
resources:
  - https://github.com/skaphos/fathom//config/crd?ref=vX.Y.Z
  - https://github.com/skaphos/fathom//config/selective?ref=vX.Y.Z
components:
  - https://github.com/skaphos/fathom//config/components/capabilities/addon-envoy-gateway?ref=vX.Y.Z
```

This overlay sets the namespace and prefix itself, because `config/selective` has neither.
Kustomize applies them to the components' objects too, and follows every reference: role
bindings, and the account named in an impersonation Role.

To add a capability that ships off to the full install, list its component next to
`config/default` instead:

```yaml
namespace: fathom-system        # required, the same as in config/default
resources:
  - https://github.com/skaphos/fathom//config/default?ref=vX.Y.Z
components:
  - https://github.com/skaphos/fathom//config/components/capabilities/<id>?ref=vX.Y.Z
```

- **Set `namespace`.** Without it the component's namespaced objects stay in the placeholder
  namespace `system`, and its bindings there name an account that does not exist.
- **Do not set `namePrefix`.** `config/default` has its own, inside its own kustomization, which
  applies only to its own objects. A second one here would rename those again, to
  `fathom-fathom-controller-manager` and so on. The component's objects therefore keep their
  base names, without `fathom-`; kustomize still makes their bindings name
  `fathom-controller-manager`.

A component cannot react to another one, so `active-probes` has none. coredns,
node-local-dns, kube-state-metrics and cert-manager come as `addon-<name>` (reads) and
`addon-<name>-active` (the same plus its active probes, and
`FATHOM_CAPABILITIES_ACTIVE_PROBES=enabled`); list one.

The setting is global, so use the same variant for all of the four you select. **A mix fails
the build**: each variant tests and sets an annotation on the manager Deployment that
`config/selective` provides, and the second kind finds the wrong value. Listing both variants
of one adapter fails too.

## OLM

Set the variables under `spec.config.env` of the Subscription; OLM puts them on the manager's
Deployment. The bundle's Deployment therefore passes no `--capability-` flag, which would
outrank them. The manager stops using
the capability; the bundle's permissions stay. The bundle is built from `config/default`,
so a capability that ships off **cannot be turned on** through OLM alone: the manager would start it
without its permissions. Install with Helm or kustomize for either.

## fathomctl

`install` and `upgrade` take the selection through `-f` and `--set`. `run --wait` treats
`CapabilityDisabled` as final. The permission check of `upgrade` also covers `delete` on
ClusterRoles, ClusterRoleBindings, Roles, RoleBindings and ServiceAccounts, because Helm now
deletes some of them during an upgrade. Its other verbs get no new flags.
