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
  generateName: coredns-
  namespace: fathom-system
spec:
  checkRef: {kind: AddonCheck, name: coredns, uid: 3f0c…}
  checkGeneration: 4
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
  sizeBytes: 1290
  coverage:
    totalTargets: 2
    omittedTargets: 0
    families:
    - {name: dns_resolution, state: NotReported, counts: {pass: 0, warn: 0, fail: 0, error: 0, skipped: 0, unknown: 0}}
    - {name: system_health, state: Evaluated, result: Warn, counts: {pass: 1, warn: 1, fail: 0, error: 0, skipped: 0, unknown: 0}}
    targets:
    - {family: system_health, targetRef: {apiVersion: apps/v1, kind: Deployment, namespace: kube-system, name: coredns}, result: Warn, checks: 1, message: 1 of 2 replicas available}
    - {family: system_health, targetRef: {apiVersion: v1, kind: Service, namespace: kube-system, name: kube-dns}, result: Pass, checks: 1}
```

## Guarantees

1. **Fresh**: a `Completed` record describes an evaluation that started after
   the operator saw the request.
2. **Attributed**: it describes exactly the check UID in `spec` and the
   generation in `status`.
3. **Final**: a record with an `outcome` never changes, and a run's record is
   kept for the whole window.
4. **Honest about gaps**: no outcome, no verdict. What is left out is counted.
5. **Independent**: another request, an annotation or a scheduled run does not
   change the outcome.

Not guaranteed: one evaluation per request (compare `runID`); a record after the
window; that the check's current status still matches the record.

## Requesting and waiting with kubectl

Poll with `get`. `kubectl wait` also needs `list` and `watch`, which the minimal
role does not grant.

```sh
uid=$(kubectl -n fathom-system get addoncheck coredns -o jsonpath='{.metadata.uid}')
run=$(kubectl -n fathom-system create -o name -f - <<YAML
apiVersion: fathom.skaphos.io/v1alpha1
kind: CheckRun
metadata: {generateName: coredns-}
spec: {timeout: 5m, checkRef: {kind: AddonCheck, name: coredns, uid: $uid}}
YAML
)
for _ in $(seq 165); do
  outcome=$(kubectl -n fathom-system get "$run" -o jsonpath='{.status.outcome}')
  [ -n "$outcome" ] && break
  sleep 2
done
```

Read `.status.outcome` before `.status.verdict`. An empty outcome after the
deadline means that no operator serves requests. On `AuthorizationNotEnforced`,
ask again.

## GitOps

A `CheckRun` is an action, not desired state. Do not commit one. It also cannot be
a plain manifest hook, because the check's UID is not known in Git. Use a hook
Job (an Argo CD sync hook, a Helm hook, or a Job after a Flux reconciliation)
that runs the script above or `fathomctl run --evidence --wait`. The requester is
the Job's service account, which needs the role in
[authorization.md](authorization.md).

## Archiving

A record can be read without any other object. Keep `metadata`, `spec` and
`status` together.

- **From a pipeline**: keep the output of
  `fathomctl run … --evidence --wait -o json`.
- **From a collector**: watch `checkruns`, store each object once `outcome` is
  set, and use `metadata.uid` as the key. It must not be down for longer than
  the window.

Sign the copy if it must be provable later.
