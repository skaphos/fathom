<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Contract: CheckRun API

Fields are defined in [data-model.md](../data-model.md). This page is what
clients may rely on.

## Example

```yaml
apiVersion: fathom.skaphos.io/v1alpha1
kind: CheckRun
metadata:
  name: addoncheck.coredns.release
  namespace: fathom-system
spec:
  checkRef: {kind: AddonCheck, name: coredns, uid: 3f0c…}
  checkGeneration: 4
  slot: release
  requestID: 7f3a1c5e9b204d86
  timeout: 5m
status:
  runID: 6k2v9q…
  checkGeneration: 4
  attempts: 1
  startedAt: "2027-01-05T10:02:11Z"
  finishedAt: "2027-01-05T10:02:13Z"
  outcome: Completed
  reason: RunCompleted
  verdict: Warn
  adapterName: coredns
  conditions:
  - {type: Finished, status: "True", reason: Completed, lastTransitionTime: "2027-01-05T10:02:13Z", message: ""}
  coverage:
    totalTargets: 2
    omittedTargets: 0
    families:
    - {name: dns_resolution, state: NotReported, counts: {pass: 0, warn: 0, fail: 0, error: 0, skipped: 0, unknown: 0}}
    - {name: system_health, state: Evaluated, result: Warn, counts: {pass: 1, warn: 1, fail: 0, error: 0, skipped: 0, unknown: 0}}
    targets:
    - {family: system_health, targetRef: {apiVersion: apps/v1, kind: Deployment, namespace: kube-system, name: coredns}, result: Warn, checks: 1, skipped: 0, message: 1 of 2 replicas available}
    - {family: system_health, targetRef: {apiVersion: v1, kind: Service, namespace: kube-system, name: kube-dns}, result: Pass, checks: 1, skipped: 0}
```

## Guarantees

1. **Fresh**: a `Completed` record describes an evaluation that started after
   the operator saw the request, and whose outcome was decided before the deadline.
2. **Attributed**: it describes exactly the check UID in `spec` and the
   generation in `status`.
3. **Final**: the content of a record with an `outcome` cannot change. It is kept for the whole
   window unless its requester, or an administrator, removes it.
4. **Honest about gaps**: `verdict` and `coverage` are present only when `outcome` is
   `Completed`. The schema enforces it. What is left out is counted,
   and aggregates are marked.
5. **Independent**: a request in another slot, an annotation or a scheduled run
   does not change the outcome.

Not guaranteed: one evaluation per request (compare `runID`); a record after the
window; that the check's current status still matches the record.

## Requesting without fathomctl

The guide (T035) carries a script that e2e runs. Any client must follow these
rules:

1. Create the request with server-side apply. That is what a grant by name allows.
2. Use a new random `requestID` each time, at least 16 hexadecimal digits. Time and process ID
   are not enough: two jobs can share both, and would then share one record.
3. Free a taken slot only if its request is finished, or more than 30 seconds past
   its deadline, and delete it with its UID as a precondition.
4. Keep the UID that the creation returned. If a later read shows another, the
   request was replaced.
5. Succeed only on `outcome=Completed` with an accepted verdict. A read error, a
   missing record and no outcome by the deadline are failures.

## GitOps

A `CheckRun` is an action, not desired state. Do not commit one. It also cannot be
a plain manifest hook, because the check's UID is not known in Git. Use a hook
Job (an Argo CD sync hook, a Helm hook, or a Job after a Flux reconciliation)
that runs the guide's script or `fathomctl run --evidence --wait`. The Job's service
account needs the role in [authorization.md](authorization.md). That role can be
committed.

## Archiving

A record can be read without any other object. Keep `metadata`, `spec` and
`status` together.

- **From a pipeline**: keep the output of
  `fathomctl run … --evidence --wait -o json` before the slot is used again.
- **From a collector**: watch `checkruns`, store each object once `outcome` is
  set, and use `metadata.uid` as the key. Only its stored copies are safe. A delegate
  may be able to remove a record at any time, so the collector may miss one while it is down. A
  pipeline that depends on it checks that the copy exists before it frees the slot.

Sign the copy if it must be provable later.
