<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Contract: Enabling, Operating and Removing

Spec 016 defines how a capability is selected. `check-runs` ships off. Only listing
it turns it on; `capabilities.unlisted=default` does not.

## Enabling

The CRD must exist before the operator starts with the capability on.

On first enable no old records may exist, because nothing vouches for them. If
`kubectl get checkruns -A` lists any with an outcome other than `Rejected`,
archive and delete them. Until then requests are refused and
`fathom_check_runs_available` is `0`.

| Method | CRD | Capability and permissions |
| --- | --- | --- |
| `fathomctl install`, `upgrade` | Applied by the command | `--set capabilities.checkRuns=enabled` |
| Helm, new install | Applied by Helm | The same value |
| Helm, `helm upgrade` | **Not applied.** Run `kubectl apply --server-side -f` on the release's `checkruns` CRD first | The same value |
| Kustomize | Part of `config/crd` | Add the component `config/components/capabilities/check-runs`. Mind spec 016's note on `namePrefix` |
| OLM | Updated with the bundle | **Not possible.** The bundle has no permissions for a capability that ships off. Use Helm or kustomize |
| Argo CD with the chart | Synced with the chart's other objects, unless `skipCrds` is set | Helm value |
| Flux `HelmRelease` | Only with `upgrade.crds: CreateReplace` | Helm value |

Do not put the policy or its binding in Git. The operator owns them. Another tool
that writes them only causes repeated verification and refused requests.

## When something is missing

| Situation | Operator | Requester |
| --- | --- | --- |
| CRD missing | Runs without check runs. Error in the log naming the CRD and the command; `fathom_check_runs_available` is `0`. Restart after adding the CRD | The API server does not know the kind |
| CRD removed while running | Keeps running other checks | As above |
| Admission policies not served | As for a missing CRD | Request gets no status |
| Permission to read `checkruns` missing, or the operator cannot learn its own account name | As for a missing CRD; the log names what was refused | Request gets no status |
| Policy being verified | Serves other checks; the metric is `0` until done | Waits with `VerifyingPolicy`, then is refused and can ask again |
| Capability off | Nothing is started | Request gets no status. `fathomctl` says that no operator serves requests |

## Metrics

| Metric | Labels | Use |
| --- | --- | --- |
| `fathom_check_runs_available` | none | `1` when requests are served. A drop outside enabling and upgrades means the policy was touched |
| `fathom_check_runs_total` | `outcome`, `reason` | Refusals and failures |
| `fathom_check_runs_record_bytes` | `namespace` | How close a namespace is to its limit |

## Switching off

1. Remove the delegates' `run` grants.
2. Wait for unfinished requests, or delete them.
3. Archive what must be kept. Nothing prunes records once the capability is off.
4. Turn the capability off.
5. Delete the records, then the policy. Keep that order: while records exist,
   the policy is what stops others from writing them.

   ```sh
   kubectl delete checkruns -A --all
   kubectl delete validatingadmissionpolicybinding,validatingadmissionpolicy \
     fathom-checkrun-authorization
   ```

Records left behind stay readable. When the capability is turned on again they
are pruned by age, and unfinished requests past their deadline end `TimedOut`.

## Upgrade and downgrade

An operator upgrade that changes the policy, which its release notes say, refuses
the requests that are unfinished at that moment. Their callers ask again. Records
are kept.

An older operator ignores `CheckRun`s and the policy. Switch off first.

## Uninstall

| Method | Policy and binding | Records and CRD |
| --- | --- | --- |
| `fathomctl uninstall` | Deleted with the other operator-created objects | Kept |
| `fathomctl uninstall --purge-crds` | Deleted | Counted in the plan, saved complete to a separate file, then deleted. The file is an archive and is not for `kubectl apply` |
| Helm, kustomize, GitOps | Delete by hand, as above | Kept until the CRD is deleted |
