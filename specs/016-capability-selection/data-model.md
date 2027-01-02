<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# Data Model: Capability Selection

No CRD change and nothing stored. The selection is manager configuration.

**Capability** (`internal/capability`, a fixed list)

| Field | Rule |
|---|---|
| `ID` | `dns-check`, `active-probes`, `node-certificate-check`, `node-health-check`, `addon-<adapter>`. Every other name is derived from it ([rule and table](contracts/configuration.md#names)). Renaming one is a breaking configuration change |
| `Kind` or `Adapter` | the check kind or adapter it runs, if any. A test ties adapters to `BuiltInAdapters()` |
| `DefaultOn` | true for all 21. A later capability may ship as false. Generated into the chart's data, and decides what `config/default` contains |

**Selection**: `Unlisted` (`default` unless set, or `disabled`) and a state per capability
(`enabled`, `disabled`, unset). A listed state wins. Otherwise `Unlisted: disabled` means off,
and `Unlisted: default` means the capability's own `DefaultOn`. `Unlisted: enabled` is an error
that explains the two values.

Validation, in the chart and in `Options.Validate`: known keys and states only;
explicitly enabled `active-probes` needs coredns, node-local-dns, kube-state-metrics or
cert-manager enabled. "Explicitly" means listed: the chart passes the declared value, not the
effective one. When it is on only by default, it is simply unused.

**Condition `ActiveProbes`** on `AddonCheck`: `False / CapabilityDisabled` while the adapter can
probe and active probes are off, otherwise absent. No schema change.

**Check state**: evaluated ⇄ not run (`Ready=False/CapabilityDisabled`, result `Unknown`,
history kept). Both changes happen at the first reconcile after the manager restarts; on
return the check is due at once.

**Generated files**, all covered by `verify-generated`:

| File | Content |
|---|---|
| `config/rbac/role.yaml` | the core: `manager-role`. Same path as today, less content |
| `config/rbac/capabilities/<id>/` | one capability's roles, bindings and reader account; replaces the rest of `role.yaml` and `config/rbac/addons/`. Its `kustomization.yaml` lists those on by default. `config/rbac` includes it, so an overlay on that directory alone stays complete |
| `config/components/capabilities/<id>/` | that directory plus its environment variable. None for `active-probes`; four adapters have a second, `<id>-active` |
| chart `files/capability-rbac.yaml` | rules and default by capability; replaces `manager-rules.yaml` and `addon-rbac.yaml` |
| `docs/reference/capabilities.md` | the reference table |
