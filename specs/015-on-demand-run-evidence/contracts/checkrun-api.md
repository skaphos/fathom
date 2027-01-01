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
  requestID: 20270105T100210-7f3a1c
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
3. **Final**: a record with an `outcome` never changes. It is kept for the whole
   window unless its requester, or an administrator, removes it.
4. **Honest about gaps**: no outcome, no verdict. What is left out is counted,
   and aggregates are marked.
5. **Independent**: a request in another slot, an annotation or a scheduled run
   does not change the outcome.

Not guaranteed: one evaluation per request (compare `runID`); a record after the
window; that the check's current status still matches the record.

## Requesting with kubectl

Requests are made with server-side apply, because that is what a grant by name
allows. The script frees the slot by the same rule as `fathomctl`, and fails unless
its own request completed with an accepted verdict. It needs GNU `date`, and expects
every job that uses the slot to use the same timeout.

```sh
set -eu
ns=fathom-system check=coredns slot=release timeout=300   # seconds
name=addoncheck.$check.$slot

# Free the slot: only a finished request, or one 30 seconds past its deadline.
old=$(kubectl -n $ns get checkrun $name --ignore-not-found \
  -o jsonpath='{.metadata.uid} {.metadata.creationTimestamp} {.status.outcome}')
set -- $old
if [ -n "${1:-}" ]; then
  age=$(( $(date -u +%s) - $(date -u -d "$2" +%s) ))
  if [ -z "${3:-}" ] && [ $age -le $((timeout + 30)) ]; then
    echo "slot $slot is in use" >&2; exit 1
  fi
  echo "{\"apiVersion\":\"v1\",\"kind\":\"DeleteOptions\",\"preconditions\":{\"uid\":\"$1\"}}" |
    kubectl delete -f - --raw \
      /apis/fathom.skaphos.io/v1alpha1/namespaces/$ns/checkruns/$name >/dev/null
fi

check_uid=$(kubectl -n $ns get addoncheck $check -o jsonpath='{.metadata.uid}')
run_uid=$(kubectl apply --server-side -o jsonpath='{.metadata.uid}' -f - <<YAML
apiVersion: fathom.skaphos.io/v1alpha1
kind: CheckRun
metadata: {name: $name, namespace: $ns}
spec:
  checkRef: {kind: AddonCheck, name: $check, uid: $check_uid}
  slot: $slot
  requestID: $(date -u +%Y%m%dT%H%M%S)-$$
  timeout: ${timeout}s
YAML
)

for _ in $(seq $(((timeout + 30) / 2))); do
  state=$(kubectl -n $ns get checkrun $name \
    -o jsonpath='{.metadata.uid} {.status.outcome} {.status.verdict}')
  set -- $state
  [ "$1" = "$run_uid" ] || { echo "request was replaced" >&2; exit 1; }
  [ -z "${2:-}" ] || break
  sleep 2
done
case "${2:-none} ${3:-none}" in
  "Completed Pass"|"Completed Warn"|"Completed Skipped") echo "$2 $3" ;;
  *) echo "not accepted: ${2:-no outcome} ${3:-}" >&2; exit 1 ;;
esac
```

Any failing `kubectl` ends the script. The previous record is gone once the slot is
freed, so archive it first. No outcome after the deadline means that no operator
serves requests.

## GitOps

A `CheckRun` is an action, not desired state. Do not commit one. It also cannot be
a plain manifest hook, because the check's UID is not known in Git. Use a hook
Job (an Argo CD sync hook, a Helm hook, or a Job after a Flux reconciliation)
that runs the script above or `fathomctl run --evidence --wait`. The Job's service
account needs the role in [authorization.md](authorization.md). That role can be
committed.

## Archiving

A record can be read without any other object. Keep `metadata`, `spec` and
`status` together.

- **From a pipeline**: keep the output of
  `fathomctl run … --evidence --wait -o json` before the slot is used again.
- **From a collector**: watch `checkruns`, store each object once `outcome` is
  set, and use `metadata.uid` as the key. It must not be down for longer than
  the window. This is the only way to keep records that a delegate must not be able to
  remove.

Sign the copy if it must be provable later.
