<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Quickstart: Validating On-Demand Run Evidence

Scenarios that prove the feature once it exists. Nothing here works on release
0.7.0.

**Setup**: the operator with `check-runs` enabled, both node checks off, an
`AddonCheck` named `coredns` and one named `cilium`, and the minimal role from
[contracts/authorization.md](contracts/authorization.md). "Request" means the
guide's script, which follows
[contracts/checkrun-api.md](contracts/checkrun-api.md), run as the service
account `pipelines/release`.

| # | Do | Expect |
| --- | --- | --- |
| 1 | Request `coredns` in slot `release`, twice, keeping both records | Different `metadata.uid`, `runID` and times. Same number of `HealthReport`s |
| 2 | Request a runtime-backed check and read the record while the run is still queued | No `outcome` and no `verdict`, although `lastResult` is an old `Pass` |
| 3 | As the delegate: another check; another slot; its own name with `cilium` in the spec; an ordinary `kubectl create`; `annotate` the check; patch a record's status | All refused, also with the operator stopped |
| 4 | Apply a second request while the slot is taken | Refused: `spec` is immutable |
| 5 | With the operator off, wait until a request is 30 seconds past its deadline, and request again. Try again before that | The slot is freed; before that it is in use |
| 6 | Remove the role binding, request again | Forbidden |
| 7 | Edit `spec.interval` during a slow run; delete and recreate the check during another | `GenerationChanged`; `CheckRecreated` |
| 8 | Create 10 requests in 10 slots during a slow scheduled run, and let the operator see them all | One further evaluation, 10 records, one `runID` |
| 9 | Pause the operator past a request's deadline during its evaluation, then resume | `TimedOut`, never `Completed` |
| 10 | Delete the check | Its records remain |
| 11 | Start the operator without the CRD, with the capability off and then on; then without `delete` on `checkruns` | Other checks run each time; when on, `fathom_check_runs_available` is `0` and the log names what is missing |
| 12 | `fathomctl uninstall --purge-crds`, with and without `--export` | Records saved to `<file>.checkruns.json`, or a plan that says nothing is saved |
| 13 | Existing `fathomctl run` tests, capability off and on | Unmodified, passing |
| 14 | `fathomctl run ac/coredns --evidence --slot release --wait -o json` | As 1, in the CLI's envelope |

Scenarios 1, 3, 6, 11, 12 and 14 run in kind. 3 also runs in envtest without the
operator. The rest run in envtest, where the timing can be controlled. 14 belongs
to the CLI delivery.
