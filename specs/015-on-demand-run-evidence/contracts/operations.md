<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Contract: Enabling, Operating and Removing

Spec 016 defines how a capability is selected. `check-runs` ships off. Only listing
it turns it on; `unlisted: default` does not. Its names follow spec 016's rule:
Helm value `capabilities.check-runs`, flag `--capability-check-runs`, config key
`capabilities.check_runs`, variable `FATHOM_CAPABILITIES_CHECK_RUNS`.

## Enabling

The CRD must exist before the operator starts with the capability on.

| Method | CRD | Capability and permissions |
| --- | --- | --- |
| `fathomctl install`, `upgrade` | Applied by the command | `--set capabilities.check-runs=enabled` |
| Helm, new install | Applied by Helm | The same value |
| Helm, `helm upgrade` | **Not applied.** Apply the release's `fathom.skaphos.io_checkruns.yaml` first | The same value |
| Kustomize | Part of `config/crd` | List the component `config/components/capabilities/check-runs`. Next to `config/default`, set `namespace` and no `namePrefix` in that overlay (spec 016) |
| OLM | Updated with the bundle | **Not possible.** The bundle has no permissions for a capability that ships off. Use Helm or kustomize |
| Argo CD with the chart | Synced with the chart's other objects, unless `skipCrds` is set | Helm value |
| Flux `HelmRelease` | Only with `upgrade.crds: CreateReplace` | Helm value |

With `rbac.create=false` the value only reaches the manager. Add the permissions
in [authorization.md](authorization.md) yourself.

## When something is missing

| Situation | Operator | Requester |
| --- | --- | --- |
| CRD missing for about 30 seconds after the start | Runs without check runs. Error in the log naming the CRD and the command; `fathom_check_runs_available` is `0`. Restart after adding the CRD | The API server does not know the kind |
| CRD removed while running | Keeps running other checks | As above |
| Any permission missing for about 30 seconds after the start | As for a missing CRD; the log names every missing verb | Request gets no status |
| A status write refused later | Keeps running other checks; the metric drops to `0` until one succeeds | Request gets no status |
| Capability off | Nothing is started | Request gets no status. `fathomctl` says that no operator serves requests |

## Metrics

| Metric | Labels | Use |
| --- | --- | --- |
| `fathom_check_runs_available` | none | `1` when requests are served |
| `fathom_check_runs_total` | `outcome`, `reason` | Failures and refusals |

## Switching off

This says what must be true. The commands are in the guide (T035).

- Remove the delegates' grants first, and let unfinished requests end or delete
  them. After the switch nobody answers them.
- Archive what must be kept. Nothing deletes records once the capability is off.
- Records left behind stay readable. When the capability is turned on again they
  are deleted by age, and unfinished requests past their deadline end `TimedOut`.

## Downgrade

An older operator ignores `CheckRun`s. Switch off first.

## Uninstall

| Method | Records and CRD |
| --- | --- |
| `fathomctl uninstall` | Kept |
| `fathomctl uninstall --purge-crds` | Counted in the plan and deleted. Nothing is saved, and the plan says so |
| `fathomctl uninstall --purge-crds --export <file>` | Also saved, complete, to `<file>.checkruns.json` before anything is deleted. It is an archive and not for `kubectl apply`. If it cannot be written, nothing is deleted |
| Helm, kustomize, GitOps | Kept until the CRD is deleted |

A finalizer that a delegate set on its own request holds up the deletion. The
command names the object; remove the finalizer by hand.
