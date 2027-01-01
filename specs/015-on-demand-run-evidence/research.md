<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Research: On-Demand Run Evidence and Delegated Run Requests

**Feature**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md) | **Date**: 2027-01-01

Read at `main` 2de0fda (after release 0.7.0). "Reproduced" means a throwaway
test, not committed, showed the behaviour. "Read" means it follows from the
code and was not run.

## R1. What happens today

`runTriggerDue` (`internal/controller/runtrigger.go`) decides for every
executable kind. The `fathom.skaphos.io/run-now` annotation is due when it is
set and differs from `status.lastRunTrigger`. There is one slot for the request
and one for the last consumed value. Nothing records when a token was seen or
which generation it ran against.

**Built-in `AddonCheck`**

- The adapter runs inside the reconcile, and one status write publishes the
  result and the token. If the check changed meanwhile, the write conflicts and
  the check runs again, so a token is consumed only by an evaluation that began
  after it was seen.
- After a conflict, the run time and report may be older than the request
  (#444).
- When the verdict is unchanged no report is written, so families and targets
  are not recorded anywhere.

**Runtime-backed `AddonCheck`**

- The reconcile only queues work, and marks the token as consumed at that
  point (#443).
- `RuntimeFence` already captures UID, generation, policy digest, definition
  revision, binding, service account and leader epoch, and checks them again
  before publishing. This design reuses it.

**Other kinds** (for later)

- `DNSCheck` evaluates on every reconcile (#394). Its status lists every
  target.
- The node kinds pass the token to agents by restarting them, and wait for
  every node. An overlapping token restarts the fleet again, a silent node
  leaves the token pending for ever, and certificate reports are not bound to
  the spec (#343).

**CLI and role**

- `fathomctl run` sends a merge patch, so `fathomctl-runner-role` needs `patch`
  on the checks. RBAC cannot limit that to one annotation.
- `--wait` polls for the token, and reads the verdict from the check's current
  status. The JSON has no UID, generation, times or coverage.

## R2. Where a result can be confused with another

| # | Situation | What a caller sees today | Status |
| --- | --- | --- | --- |
| C1 | Runtime-backed run queued, failed or lost | The old verdict as this run's result | #443, reproduced |
| C2 | Status write conflict | The run time and report may be older than the request | #444, reproduced |
| C3 | Token completes, then another is written before the next poll | The completed run is reported as superseded | #444, reproduced |
| C4 | Check recreated with the same name and annotation | The new object's result is accepted | #444, reproduced |
| C5 | Token completes, then a scheduled run lands before the poll | The later run's verdict | Read |
| C6 | Spec edited between request and run | A verdict for another generation, with no sign of it | Read |
| C7 | Two consecutive `Pass` results | The same report. Only the token and a time of one-second precision differ | Read |
| C8 | `Pass` with a family or target that was never looked at | Nothing | Read |
| C9 | Annotation removed by other tooling before completion | Reported as superseded | Read |

Fixing #443 and #444 closes C1 to C4 for annotation callers. C5 to C9 follow
from having one slot and no record.

## R3. Options

**(a) A request object.** One `CheckRun` per request, with the record in its
status. Permission is the verb `run` on the named check, tested at admission.

**(b) Status fields and a restricting policy.** The annotation stays. The `v1`
kinds gain a short list of completions. A policy limits some identities that
may `patch` to changing only that annotation.

**(c) A standing trigger object.** An administrator creates one `CheckTrigger`
per check and delegate, naming the check in an immutable field. The delegate
may patch only that object, through `resourceNames`. Its status keeps the last
few records.

Dropped early: the `scale` subresource as a narrow write path (one integer,
wrong meaning, changes `v1`); a custom subresource (custom resources support
only `status` and `scale`); an HTTP endpoint (the constitution forbids a side
channel); a `HealthReport` per request (reverses ADR 0002 and uses up
`historyLimit`).

| Criterion | (a) `CheckRun` | (b) Status fields | (c) Standing trigger |
| --- | --- | --- | --- |
| Can RBAC alone delegate it? | The grant is RBAC. Tying it to a named check needs a policy | No. The grant is `patch` on the check | **Yes, fully** |
| Policy missing | Operator must notice, and refuse | Delegate can edit the spec | **Does not apply** |
| Overlapping requests | **Independent** | One slot, last writer wins | One slot per trigger |
| Supersession | Only when the check changes | Any later token | Any later token on that trigger |
| Retention | Window, limits and a prune pass | Short list; a busy check drops a record before it is read | **Short list per trigger, nothing to prune.** Same risk of dropping |
| Flooding | Needs limits on count, size and rate | Rate only | **Rate only** |
| Record is final | Enforced by the API server | No | No: the list is rewritten |
| Upgrade | New kind, CRD and capability | Smallest step | New kind and CRD, no capability |
| Stability cost | `v1alpha1` | Frozen in `v1` at once | `v1alpha1` |
| GitOps | A request is an action and is not committed | Edits a Git-managed check | **The delegation is committed.** Each request then edits that object |
| Audit | One `create` per request | A `patch` among others | A `patch`. The trigger's name identifies the delegate |
| API writes per request | 4: create, start, finish, delete | 1 | 2 |
| Delegate's side effects | None; it cannot update its request | Whole check if the policy fails | May change the trigger's own metadata |

## R4. Decision: (a), and how close (c) comes

(b) is out. A missing policy exposes the check's spec, and the evidence format
would be frozen before #424 has used it.

(c) is a serious alternative. It needs no policy, so R6 disappears. It has one
bounded object per delegate, so R8 disappears. It needs no spec 016 capability.
For a few fixed pipelines that each rerun a few checks one at a time, it is the
better engineering trade, and both issues' minimum criteria can be met with it.

`CheckRun` still wins, for three reasons:

1. **Evidence per request.** #423 asks for results tied to the request that
   produced them, and for overlapping requests to work. With one slot, two jobs
   of the same pipeline supersede each other, and a third caller can push a
   record off the list before it is read. Callers would need their own locking.
2. **A record that cannot change.** #424 and any archive depend on it. With one
   object per request the API server can enforce it. With a list that is
   rewritten on each run it cannot.
3. **No preparation per caller.** `fathomctl run` works for people, for `--all`
   and for the checks behind a `ClusterHealth`. With (c) each pair of caller
   and check needs an object first.

The price is the policy, the limits and the prune pass below. If those had to
be cut, (c) is what should replace (a), not a weaker (a).

## R5. Permission per check, through admission

A `ValidatingAdmissionPolicy` can ask the cluster's authorizer about the
requester for any verb, including one that exists for no other purpose. The
Kubernetes documentation uses a made-up `breakglass` verb this way.

Reproduced on a real API server with a prototype kind, policy and impersonated
users:

| Attempt | Result | Versions |
| --- | --- | --- |
| Request the named check, as a user and as a service account bound through a group | Accepted | 1.37.0 |
| Request another check; request again after only `run` was removed | Refused | 1.37.0 |
| Patch the check's annotations, spec, finalizers or status | Refused by RBAC | 1.37.0 |
| Change `spec`, or change, clear or remove the status of a finished record, as administrator | Refused by the schema | 1.37.0 |
| Request another check with the policy binding deleted | **Accepted**: the operator must notice | 1.37.0 |
| Request without the check's UID | Refused by the schema | 1.33.0, 1.37.0 |
| Write a record's status as administrator; the same as the operator | Refused; accepted | 1.33.0, 1.37.0 |
| Add an owner reference to a request | Refused | 1.33.0, 1.37.0 |
| Nine annotations, or one of 1025 characters | Refused | 1.33.0, 1.37.0 |
| `list` by name as the delegate, which `kubectl wait` needs | Refused by RBAC | 1.33.0, 1.37.0 |
| Policy and binding: annotate; edit and revert; delete and restore | Generation stays; rises by two; new UID | 1.33.0, 1.37.0 |

The owner reference was tried on an existing request. Creation uses the same
rule and was not tried separately. The `ResourceQuota` in R8 was not tried; it
is documented Kubernetes behaviour.

**Status writes.** The policy also matches `checkruns/status` and accepts only
the operator's username, which the operator learns from a self subject review.
RBAC alone would leave evidence open to anyone with a wildcard role.

**Metadata.** Owner references would let garbage collection delete a record
early, and finalizers would block pruning. Labels and annotations are limited
because the operator caches them.

**Who installs it.** The operator creates and repairs the policy, as it does
for node reports. A static manifest would need a copy per install method, would
stay deleted if deleted, and would have to be compared anyway.

## R6. Knowing that the policy was in force

A policy says nothing about requests created while it was absent or different.
Comparing creation times with a "policy since" time depends on clocks and can be
restored from a backup. The design uses order instead.

**The mark.** The binding carries one annotation,
`fathom.skaphos.io/policy-verified`, with the UID and generation of the policy
and of the binding. A spec change raises the generation, and a recreated object
has a new UID. An annotation change does neither. So an edit that was reverted,
a restored backup and a GitOps repair all leave a mark that does not match.

**What to compare with.** The API server fills in defaults, so a stored policy
never equals the spec the operator sends. The operator gets its expected spec
from a server-side dry-run update, which returns the defaulted form. It does this
when it becomes leader, and again before it treats a difference as real, because
an upgraded API server may add defaults. Comparison is on the unstructured
objects, so fields the operator's library does not know count too. Reproduced on
1.33.0 and 1.37.0: the plain spec differs from the stored policy, the dry-run
result equals it and changes nothing, and a tampered spec differs.

**Verification** runs when the mark is missing or does not match, or a spec
differs from the expected one:

1. Create or repair the policy and the binding. An operator that has seen a
   matching mark since it started puts that old mark on a binding it has to
   recreate. An accidental deletion is then a gap, not a first enable.
2. Wait 30 seconds, so that every API server has loaded them. Meanwhile,
   unfinished requests show the waiting reason `VerifyingPolicy`.
3. List requests live. End every unfinished one as `Rejected` with
   `AuthorizationNotEnforced`. Its message says to ask again now. Repeat until
   every refusal was accepted by the API server.
4. If there was no mark, the live list must also hold no record with an outcome
   other than `Rejected` (see below).
5. Read both objects live again. If they are unchanged since step 1, write the
   mark. Otherwise start over.

Requests that appear after step 3 were created under the policy. The mark is
written last, so a crash at any point repeats the whole procedure. Nothing runs
until the mark matches. An unchanged policy and mark need no verification, so a
restart or a new leader serves requests at once.

**Before each evaluation**, after the pending requests were read, and **on each
prune pass**, at least every 10 minutes, the operator reads the policy and the
binding live and checks both specs, UIDs and generations.

**Records from before the policy.** While the policy is absent, anyone with RBAC
on `checkruns/status` can write a finished record, and a finished record cannot
be told from a genuine one. Without a mark the operator has never vouched for
any record, so it serves nothing until every `CheckRun` with an outcome other
than `Rejected` is deleted. `Rejected` is exempt because it is not evidence, and
because the refusals of step 3 would otherwise block a restart. The
administrator deletes them, not the operator, which could be destroying genuine
records whose mark was lost. If the policy disappears later, records written in
that gap survive. The prune-pass check keeps the gap short, and the trust
boundary states it.

**Operator upgrades.** A release that changes the policy, or a changed operator
account name, fails the comparison. Verification then runs once and refuses the
requests that were unfinished at that moment.

**Remaining assumption**: 30 seconds is enough for every API server to load a
policy. An API server that lags longer could admit an unchecked request.

**If the self subject review is refused**, the operator does not know which
account the policy should name, and treats the feature as unavailable.

## R7. Tying a result to a request

The order of operations is the guarantee:

1. Read the pending requests for the check.
2. Confirm the policy (R6).
3. Write `runID`, `startedAt` and the check's generation to each request.
4. Evaluate.
5. Write the check's status with the resource version the evaluation used. A
   changed or recreated check makes this fail.
6. Write the final record to each request from step 1.

Details:

- **Conflict in step 5**: read the check live. Same UID and generation: evaluate
  again, at most five times. Different: `Superseded`.
- **Status unchanged in step 5** at one-second precision: a live read of UID and
  generation replaces the write.
- **Failure in step 6**: write the same record again. The final-record rule
  makes a repeat harmless. After a crash the next leader finds `startedAt` with
  no outcome, and evaluates again.
- **Times come from the evaluation**, never from a `HealthReport`.
- **Runtime-backed checks**: the worker reads the pending requests at its
  pre-run fence. The scheduler keeps one active run and one queued wake per
  check, so a request that arrives during a run is served by the wake.

**Why the request must name the check's UID.** If the operator recorded the UID
on first sight, a check recreated before that, for example while the operator
was down, would not be noticed. A request restored from a backup would also run
again. Requiring it closes both. The cost is one read by the caller, which
`fathomctl` already makes. `spec.serviceAccountRef.uid` on
`AddonDefinitionBinding` sets the precedent.

**Cache lag.** The cached check may be missing or older than the request. The
operator reads live before it ends a request for that reason. If the cached
generation is lower than the one requested, it waits for the cache. The live
read costs one `get` and only happens on a mismatch.

## R8. Limits, memory and load

| Limit | Value |
| --- | --- |
| Targets per record | 1000, the runtime path's existing limit |
| Record | 256 KiB |
| Unfinished requests per check | 10. Each counts as 256 KiB until it finishes |
| Run records per check | 4 MiB, and 500 |
| Records per namespace | 32 MiB |
| Records in the cluster | 256 MiB |
| Window | 24 hours |
| `Rejected` records | Kept 10 minutes, at most 20 per check name. They hold no evidence |

What that means:

- Size is the limit that matters. Records that average more than 8 KiB reach
  4 MiB first. A typical add-on check has tens of targets and a record of a few
  KiB, so it reaches 500 instead: one run every three minutes, all day.
- A check with 1000 targets produced a record of about 180 KiB in the prototype.
  4 MiB then holds 22 of them. At the full 256 KiB it holds 16.
- **Everyone who may run a check shares its limit.** A pipeline that requests
  without pause can fill it, and block the others for up to the window. Nothing
  here prevents that, and a quota does not either.
- One check can take an eighth of its namespace. A delegate with `run` on eight
  checks can fill the namespace, and block new requests until records expire.
- Eight full namespaces fill the cluster's share, which is an eighth of etcd's
  default 2 GiB quota.

**Limits are applied when the operator first sees a request.** Admission cannot
count. A caller can therefore create objects faster than they are refused. The
metadata limits allow about 17 KiB of labels and annotations each, the operator
deletes surplus `Rejected` records, and API priority and fairness applies. A `ResourceQuota` on
`count/checkruns.fathom.skaphos.io` is the only hard stop on the number of
objects, and protects the cluster, not other requesters. It must be above 530
for each check that can be run (500 records, 10 unfinished, 20 refused), or it
blocks requests before Fathom's own limits do.

**Memory.** The operator's cache of `CheckRun`s drops `status.coverage` and
managed fields when it stores a record, and keeps `status.sizeBytes`, which it wrote itself, for the
size limits. This is safe because the operator writes coverage once, in the
write that freezes the record. It never writes back a cached copy.

controller-runtime resolves every kind named in its cache options at start and
fails if one is not served (`pkg/cache/cache.go`, `defaultOpts`, v0.25.3). The
entry is therefore added only when the capability is on and the kind is served.

**Work.** On-demand evaluations may hold at most two of the four built-in
`AddonCheck` workers and two of the four runtime slots. The gap is at least 10
seconds and at least the length of the last on-demand evaluation, so one check
is busy on demand for at most half the time.

## R9. Coverage from what adapters report

`adapter.Result` is a flat list of results, each with a family, target and
outcome. `Capabilities().Families` lists the families an adapter can report.

The operator cannot tell why a family reported nothing. Default enablement is
decided inside each adapter, so disabled, matched nothing, and forgot to report
look the same. The record says `NotReported` and does not guess. For a gate that
is enough: a required family that reported nothing must block either way.

Several results for one object in one family are folded to the worst, with a
count. Ratio rollups set the family's result and are not targets, so a target
can be `Fail` in a family that is `Pass`.

## R10. CLI

A new flag, `--evidence`, creates requests instead of annotations and prints a
versioned envelope around unmodified `CheckRun` objects.

- Using requests automatically when available was rejected: the same command
  would need different rights on different clusters.
- Falling back to the annotation was rejected: it returns weaker evidence under
  a flag that promises strong evidence.
- Adding fields to today's array was rejected: #424 needs "unavailable" to be
  unmistakable.

The CLI polls with `get`. `kubectl wait` also needs `list` and `watch`, which
would show a delegate every record in the namespace as it changes, so the
documented procedure polls too.

## R11. Installing, switching off and removing

**Capability.** The feature is `check-runs` in spec 016, with its own default of
off. It owns the `checkruns` permissions and shares the admission policy
permissions with the node checks, so it works without them.
`capabilities.unlisted=default` leaves it off. Only listing it turns it on.

**Off means silent.** With the capability off the operator has no permission to
write to a `CheckRun`, so it cannot answer. `CapabilityDisabled` is therefore
the answer for the other case: check runs are on, and the add-on the check needs
is off. The CLI detects the silent case by a request that gets no status.

**CRD or permission missing.** Helm does not add CRDs on `helm upgrade`. A watch
on a missing kind, or one the operator may not list, would stop the manager, and
spec 016 makes no permission check at start. So before it builds the manager, and
only with the capability on, the operator lists one `CheckRun` and reads the
policy API. If either is refused or not served, the feature is unavailable for this run of the
operator: an error in the log, a metric, and every other check works. A restart
is needed after the cause is fixed.

**Uninstall.** `fathomctl uninstall` refuses `--purge-crds` for kinds it does
not know, and deletes operator-created policies by name
(`internal/cli/lifecycle_cleanup.go`). Both lists need the new objects. The
purge export strips status so that objects can be applied again. That would lose
the evidence and create new requests, so `CheckRun`s go to a separate file,
complete, that is not for applying.

Steps per install method are in
[contracts/operations.md](contracts/operations.md).
