<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Quickstart: Validating On-Demand Run Evidence

Scenarios that prove the feature once it exists. Nothing here works on release
0.7.0.

**Setup**: the operator with `check-runs` enabled, both node checks off, an
`AddonCheck` named `coredns` and one named `cilium`, and the minimal role from
[contracts/authorization.md](contracts/authorization.md). `AS` is
`--as=system:serviceaccount:pipelines:release`, and `run-*.yaml` are requests
with the right UIDs.

| # | Do | Expect |
| --- | --- | --- |
| 1 | `fathomctl run ac/coredns --evidence --wait -o json`, twice | Two records with different `metadata.uid`, `runID` and times. Same number of `HealthReport`s |
| 2 | Request a runtime-backed check while its worker is busy | No `outcome` and no `verdict`, although `lastResult` is an old `Pass` |
| 3 | `kubectl $AS create -f run-coredns.yaml` | Created |
| 4 | `kubectl $AS create -f run-cilium.yaml`; `kubectl $AS annotate addoncheck coredns a=b` | Both Forbidden |
| 5 | Patch a record's status as cluster administrator | Refused by the policy |
| 6 | Remove the role binding, repeat 3 | Forbidden |
| 7 | Delete the policy binding, create a request, apply the binding again from a backup that includes its annotation | `Rejected`, `AuthorizationNotEnforced` |
| 8 | Edit `spec.interval` during a slow run; delete and recreate the check during another | `GenerationChanged`; `CheckRecreated` |
| 9 | Create 10 requests during a run | One further evaluation, 10 records, one `runID` |
| 10 | Fill one check's limit | `TooManyRequests` for every requester of that check; earlier records intact; another check can still be requested |
| 11 | Delete the check | Its records remain |
| 12 | Start the operator without the CRD, with the capability off and then on | Other checks run both times; when on, `fathom_check_runs_available` is `0` |
| 13 | `fathomctl uninstall --purge-crds` | No policy left. Records saved to their own file |
| 14 | Restart the operator, then force a change of leader | Requests are served without a new verification |
| 15 | Enable the capability while an old finished record exists | Requests refused until it is deleted |
| 16 | Existing `fathomctl run` tests, capability off and on | Unmodified, passing |

Scenarios 1 and 3 to 6 run in kind and in envtest. 12 and 13 run in kind. The
rest run in envtest, where the timing can be controlled.
