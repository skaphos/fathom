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

- The reconcile only queues work. Up to release 0.7.0 it also marks the token as
  consumed at that point (#443). #460 moves that into the write that publishes the
  verdict, and has the worker decide on an uncached read whether a run is still
  due. This design builds on #460: a pending request must count as due there too.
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

#460 closes C1 and #444 closes C2 to C4 for annotation callers. C5 to C9 follow
from having one slot and no record.

## R3. Options

**(a) A request object.** One `CheckRun` per request, with the record in its
status.

**(b) Status fields and a restricting policy.** The annotation stays. The `v1`
kinds gain a short list of completions. An admission policy limits some
identities that may `patch` to changing only that annotation.

**(c) A standing trigger object.** An administrator creates one `CheckTrigger`
per check and delegate. The delegate may patch only that object, through
`resourceNames`. Its status keeps the last few records.

Dropped early: the `scale` subresource as a narrow write path (one integer,
wrong meaning, changes `v1`); a custom subresource (custom resources support
only `status` and `scale`); an HTTP endpoint (the constitution forbids a side
channel); a `HealthReport` per request (reverses ADR 0002 and uses up
`historyLimit`).

| Criterion | (a) `CheckRun`, named by what it asks for | (b) Status fields | (c) Standing trigger |
| --- | --- | --- | --- |
| Can RBAC alone delegate it? | **Yes** (R5) | No. The grant is `patch` on the check | **Yes** |
| Overlapping requests | One per slot, any number of slots | One slot, last writer wins | One per trigger |
| Supersession | Only when the check changes | Any later token | Any later token on that trigger |
| Retention and bounds | 24 hours; stored objects limited by the names granted | Short list; a busy check drops a record before it is read | Short list per trigger. Same risk |
| Record is final | **Enforced by the API server** | No | No: the list is rewritten |
| Upgrade | New kind, CRD and capability | Smallest step | New kind and CRD |
| Stability cost | `v1alpha1` | Frozen in `v1` at once | `v1alpha1` |
| GitOps | The grant is committed. Requests are actions and are not | Edits a Git-managed check | The trigger is committed. Each request edits it |
| Audit | The object's name carries check and slot, so even the `Metadata` level shows both | A `patch` among others | A `patch`. The name identifies the delegate |
| API writes per request | 4: create, start, finish, delete | 1 | 2 |
| Setup per caller | A Role. None for people with wider rights | A policy | A Role and an object |

## R4. Decision: (a)

(b) is out: a missing policy exposes the check's spec, and the evidence format
would be frozen before #424 has used it.

(c) was ahead on one point, delegation by RBAC without a policy. Naming each
request by what it asks for gives (a) the same property. What remains in favour
of (a) is a final record per request, which #424 and any archive depend on, and
that people can run a check without an administrator creating an object first.

## R5. Permission by object name

**Why not an admission policy.** The design first accepted used a made-up verb
`run`, tested by a policy on `create`. A policy can only take back what RBAC has
already allowed, so wherever it is not in effect the answer is "allowed". Nothing
in a request can prove later that it was checked, because a requester can write
any mark itself. And a policy does not limit how many objects are stored.

**RBAC refuses by default.** It cannot limit `create` by name when the name is
not in the request, which is why `POST` ignores `resourceNames`. Server-side apply
is different. The name is in the URL, and the API server authorizes the creation
separately, with the verb `create` and that name
(`apiserver/pkg/endpoints/handlers/patch.go`, `createAuthorizerAttributes`). So a
rule with `create` and `patch` and a list of names allows creating exactly those
objects, and nothing else.

The Kubernetes RBAC documentation says that `create` cannot be restricted by
resource name. That is true of an ordinary create, and it does not mention apply.
The boundary therefore rests on behaviour that is in the API server's code but is
not promised in its documentation. A test on every supported Kubernetes version
guards it (T004). If it ever changed, `create` with names would stop matching and
requests would be refused, not allowed.

**The name must mean something.** A schema rule requires

```text
self.metadata.name == 'addoncheck.' + self.spec.checkRef.name + '.' + self.spec.slot
```

and a slot has no dots. The last dot therefore always separates the slot, and the
first always ends the kind, so no name can stand for two different requests, even
for checks with dots in their names. The rule applies to everyone, in the schema,
with no object that could be missing.

Reproduced on real API servers, with the schema rule, a role naming one object,
and an impersonated user:

| Attempt by a delegate granted `addoncheck.coredns.release` | 1.33.0 and 1.37.0 |
| --- | --- |
| Apply under the granted name; get; delete; apply again | Allowed. The new object has a new UID |
| Apply for another check, or in another slot | Forbidden |
| Ordinary create (`POST`) under the granted name | Forbidden |
| The granted name with another check in `spec`, or with `coredns.release` as the check | Refused by the schema |
| A new `requestID` while the name is taken | Refused: `spec` is immutable |
| The same `requestID` again | Allowed, and returns the existing object |
| Write the record's status; list all requests | Forbidden |
| Apply after the role binding is removed | Forbidden |

An independent review repeated this on 1.35.0 and 1.37.0, tried further ways around
it, and found none. Those cases are part of T004.

**Consequences**

- *Storage*: a delegate has at most as many objects as it has names, with the
  operator running or not.
- *Revocation*: removing the grant refuses by default, as soon as the API servers
  see it.
- *A name holds one request.* A request cannot be changed, so a second one under a
  taken name is refused. The caller deletes its finished request first, or uses
  another slot.
- *Applying the same request twice* would quietly return the first. Each request
  therefore carries a `requestID` that its caller makes up. A different ID under a
  taken name is refused as a change to `spec`.
- *`patch`* lets the delegate change metadata on its own request. It cannot change
  `spec`, and has no right on `status`.
- *Removing its own record*: a delegate with `delete` always can. One without it can
  add an owner reference, and garbage collection then deletes the record, unless the
  cluster runs the `OwnerReferencesPermissionEnforcement` admission plugin. That plugin
  asks for `delete` on the object before it lets anyone change its owners. OpenShift
  runs it, and so does envtest, where 1.35, 1.36 and 1.37 refused. That a cluster
  without it allows this follows from the code and was not tried. On no cluster can a
  delegate change a record, or remove another's.
- *Why that is safe*: a missing record never passes for a good one. The CLI reports
  it as `Unreadable`, and #424 blocks. Removing a failed record therefore does not turn
  it into a pass, whoever can do it.
- *Length*: the name has at most 253 characters, so with the longest slot, 40, a
  check's name can have at most 201.

**Who can write a record** is a matter of RBAC on `checkruns/status`, like every
other status in the cluster, including the check's own `lastResult`.

## R6. What is stored and cached

- A record's status is at most 256 KiB. Metadata is limited only by the API
  server, so one name can hold at most one object of about 1.5 MiB, etcd's default
  limit for a request.
- The operator's cache keeps neither `status.coverage` nor anything the requester
  can fill: annotations, labels, owner references, finalizers and managed fields are dropped
  when an object is stored. The operator writes status as a patch that carries the
  resource version, so a reduced copy is never written back. Listing still decodes
  each object once, so memory rises briefly when the operator starts or lists again.
- controller-runtime resolves every kind named in its cache options at start and
  fails if one is not served (`pkg/cache/cache.go`, `defaultOpts`, v0.25.3). The
  entry is therefore added only when the capability is on and the kind is served.
- People with `create` without names can store any number of requests, as with any
  other kind. That is a grant for people, and a `ResourceQuota` limits it. Fathom
  ships no such role in the first version.

## R7. Tying a result to a request

The order of operations is the guarantee:

1. Read the pending requests for the check, at most 50.
2. Write `runID`, `startedAt`, the check's generation and, for runtime-backed
   checks, the revision and authority to each request.
3. Evaluate.
4. Write the check's status, guarded by a resource version. Built-in checks use the
   version they were evaluated at. Runtime-backed checks use the one their final
   fence reads, after it has confirmed UID, generation, policy, revision and
   authority. A check that changes after that makes the write fail.
5. Write the final record to each request from step 1.

Details:

- **Step 4 is always sent** for an evaluation that serves requests, even when the
  status is identical. An accepted write is the proof. The runtime path skips an
  identical write today.
- **Conflict in step 4**: read the check live. Same UID and generation: evaluate
  again, at most five evaluations in all. Different: `Superseded`.
- **Failure in step 2**: leave that request out and go on with the others. A
  delegate may have deleted or changed its own request, and must not stall the rest.
- **Failure in step 5**: write the same record again. The final-record rule
  makes a repeat harmless. After a crash the next leader finds `startedAt` with
  no outcome, and evaluates again.
- **Deadline**: one helper decides and writes every outcome. It compares the deadline
  with the operator's clock, sets `finishedAt` to that moment, and decides `TimedOut`
  if the deadline has passed. A late timeout reconciler therefore cannot let
  `Completed` through. The API server cannot check a deadline at commit, so a slow
  write can arrive after it; `finishedAt` still shows when it was decided. The
  request's creation time comes from the API server, so clock skew shifts the
  deadline by as much.
- **Times come from the evaluation**, never from a `HealthReport`.
- **Runtime-backed checks**: the worker reads the pending requests at its
  pre-run fence. The scheduler keeps one active run and one queued wake per
  check, so a request that arrives during a run is served by the wake.

**Why the request must name the check's UID.** If the operator recorded the UID
on first sight, a check recreated before that, for example while the operator
was down, would not be noticed. A request restored from a backup would also run
against the new check. Requiring it closes both. The cost is one read by the caller, which
`fathomctl` already makes. `spec.serviceAccountRef.uid` on
`AddonDefinitionBinding` sets the precedent.

**Cache lag.** The cached check may be missing or older than the request. The
operator reads live before it ends a request for that reason. If the cached
generation is lower than the one requested, it waits for the cache. The live
read costs one `get` and only happens on a mismatch.

## R8. Load

- On-demand evaluations may hold at most two of the four built-in `AddonCheck`
  workers and two of the four runtime slots. The other two are always left for
  scheduled work.
- The gap is at least 10 seconds and at least the length of the last on-demand
  evaluation. The length is kept in memory only. After a start or a change of leader
  the gap is 10 seconds until the next evaluation has been measured.
- **No latency is promised.**

## R9. Coverage from what adapters report

`adapter.Result` is a flat list of results, each with a family, target and
outcome. `Capabilities().Families` lists the families an adapter can report.

The operator cannot tell why a family reported nothing. Default enablement is
decided inside each adapter, so disabled, matched nothing, and forgot to report
look the same. The record says `NotReported` and does not guess. For a gate that
is enough: a required family that reported nothing must block either way.

**Aggregates.** Some results name a group instead of an object, such as the pod
projection scan and the EndpointSlices behind a service, which are reported under the
service's name even when there is only one. Taken as a target, that would hide that
single objects are not listed. The engine marks them with a
new well-known detail, `aggregate`, like the existing `absent`, and coverage carries
the mark. Placeholders for a failed list, an absent API or an empty selection are
not aggregates: they observed nothing. This is an additive change to the adapter
contract.

Several results for one object in one family are folded to the worst, with a count
of all and of the skipped ones. Ratio rollups set the family's result and are not targets, so a target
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

The CLI polls with `get` and compares the UID that the creation returned, so a
request that was deleted and replaced is not taken for its own.

**No `ClusterHealth`.** Its status is the operator's last selection, cut at 100. It
can miss a check that has matched since. Repeating the selection in the CLI would
duplicate the controller, so evidence mode leaves the kind out.

## R11. Installing, switching off and removing

**Capability.** The feature is `check-runs` in spec 016, with its own default of
off. It owns the `checkruns` permissions and shares none.
`capabilities.unlisted=default` leaves it off. Only listing it turns it on.

**Off means silent.** With the capability off the operator has no permission to
write to a `CheckRun`, so it cannot answer. `CapabilityDisabled` is therefore
the answer for the other case: check runs are on, and the add-on the check needs
is off. The CLI detects the silent case by a request that gets no status.

**CRD or permission missing.** Helm does not add CRDs on `helm upgrade`, and a
watch that cannot start would stop the manager. Spec 016 checks no permissions at
start. So with the capability on, and before the manager is built, the operator
asks whether the kind is served and, with self subject access reviews, whether it
holds every verb it needs: `get`, `list`, `watch` and `delete` on `checkruns`,
`patch` on `checkruns/status`. If anything is missing, the feature is unavailable
until the next start: an error that names it, a metric, and every other check
works. If a status write is refused later, the metric drops as well. The
question is repeated for about 30 seconds first, because roles and CRDs are often
applied moments after the operator's pod starts.

**Uninstall.** `fathomctl uninstall` refuses `--purge-crds` for kinds it does not
know (`purgeKinds` in `internal/cli/lifecycle_cleanup.go`), so `CheckRun` joins
the list. The existing export strips status, which would lose the evidence, and
writes files meant for `kubectl apply`, which would request new runs. With
`--export <file>`, `CheckRun`s therefore go, complete, to `<file>.checkruns.json`.
Without `--export` nothing is saved, as today, and the plan says so.

Steps per install method are in
[contracts/operations.md](contracts/operations.md).
