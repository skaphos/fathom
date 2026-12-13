<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Contract: HealthReport retention and the per-kind cap

## Ownership

From this release the operator writes HealthReports with no owner reference.
Deleting a check does not delete its reports. The relationship is carried by
the three `fathom.skaphos.io/source-*` labels ([api-v1.md](api-v1.md)).

## While the check lives

`spec.historyLimit` (default 10) is enforced by the check's own reconciler
after each report it writes, counting only reports whose three source labels
match the check (kind, name, **UID**). Reports left by a previous check of
the same name are neither counted nor pruned by it.

## After the check is deleted

| Step | Behaviour |
|---|---|
| orphan detection | a report is orphaned when no check with its source kind, name and UID exists |
| first observation | the operator annotates `fathom.skaphos.io/source-deleted-at` with the current time; the annotation is never rewritten |
| expiry | when `now − source-deleted-at > retention.report_window`, the report is deleted with reason `window` |
| window `0` | orphaned reports are deleted on the first pass that sees them |

Orphan detection runs on delete events of any check kind in the namespace
and on a periodic sweep, so a check deleted while the operator was down is
noticed on the next sweep; its `source-deleted-at` is then the sweep time.
A pass that leaves stamped reports behind schedules the next sweep for the
earliest expiry (at most an hour away), so the window is honoured promptly
rather than at the mercy of unrelated report traffic in the namespace.

## The per-kind cap

Independently of the window, each namespace keeps at most
`retention.report_cap_per_kind` (default 500) reports per source kind,
counting live and orphaned reports alike. When exceeded, the oldest reports
of that kind are deleted with reason `cap`. "Oldest" orders by
`spec.observedAt`, then creation time, then name.

## Bounded work

Each pass attempts at most 50 writes (stamps and deletes, refused attempts
included) and at most 50 uncached reads (confirming a check is gone,
re-reading a live check's status before capping one of its reports, failed
reads included). It requeues after one second if work remains and the pass
made progress (a deletion, a stamp or a successful read), after a minute if
it made none; a pass with a failed read or write returns the failures
together once the rest of the pass has run, so it is retried with backoff.

Deletes are bound to the UID and resourceVersion the pass listed: a report
replaced under the same name since is never deleted in its predecessor's
place, and a precondition conflict counts as "already gone".

### Fairness

Every read or write the API server refuses is **deferred**: the report (for
a delete or stamp) or the check (for a read) is remembered per namespace,
and fresh work is never queued behind it. Each pass then spends its budgets
in this order:

1. up to 10 reads retry deferred checks, in rotation from where the last
   retry stopped;
2. fresh orphan confirmations, in rotation from where the last pass stopped,
   leaving 20 reads for the cap;
3. up to 10 writes retry deferred reports, in rotation, each doing whatever
   it is due now (window delete, cap delete or stamp);
4. fresh window expiries, then the fresh cap, oldest first (a live check's
   status is re-read before one of its reports goes);
5. leftover reads finish orphan confirmations, then retry deferred checks;
   what they settle is expired and capped as in step 4;
6. fresh stamps;
7. leftover writes retry deferred reports.

A success clears a deferral; deferrals of reports or checks that are gone,
or that are due nothing any more, are dropped. A refused report still counts
towards its kind's excess, so a deletable newer report goes in its place.

The guarantee: an action the API server permits is reached within
⌈n/20⌉ passes if it has never failed, where n is the fresh work of its kind
ahead of it, and within ⌈d/10⌉ passes once it has, where d is the work
deferred on the same budget — however many objects keep failing, provided
the operator's cache eventually reflects the API server. Every fresh write
leaves the fresh queue (it succeeds, finds the object gone, or is deferred).
The cap spends no read on a report the cached view already spares (a name a
cached status gives, a newest report of a check the cache finds alive), so a
cap re-read ends in a deletion or a deferral unless the cache lags the API
server (the uncached status names a report the cached one does not, or the
cache misses a live check); with a converged cache that work also drains, at
20 or more actions per pass per budget; orphan confirmations rotate instead (a confirmed check whose stamps
are refused is confirmed again next pass), so for them n is every check
awaiting confirmation; and deferred work rotates at 10 or more per pass. A check whose state cannot be settled
(its reads keep failing, or the cache never shows it) keeps all of its
reports: never stamped, expired or capped on a guess. A stamp is no
evidence that a check is gone (anyone who can patch a report can add one, and
a lagging cache can miss a live check), so a stamped report's check is
confirmed uncached like any other, and counts towards n above. Only a check
UID the operator's own uncached read already found gone skips that read on
later passes, while the cache agrees; that memory is lost on restart, which
costs one read per such check.

### The cap's spared reports

The cap never removes the report a live check's `status.lastReportName`
names, nor a live check's newest report (created, its name not yet published
to status; every report tied for newest when creation and observation times
tie), so a namespace with more live checks of one kind than the cap stays
above it by at most two reports per live check, more only while a check's
newest timestamp is tied or the operator's cache still names an older report
than the API server (before deleting any report of a live check, the cap
re-reads that check's status uncached and spares both names). A pass never
blocks a check's own reconcile.

## Observability

| Signal | Shape |
|---|---|
| `fathom_healthreports_retained` | gauge, labels `namespace`, `source_kind`: orphaned reports currently held |
| `fathom_healthreports_pruned_total` | counter, labels `namespace`, `source_kind`, `reason` (`window`, `cap`) |
| Event | one per namespace per pass that deleted anything; regarding the most recently pruned report (it no longer exists; Events may reference deleted objects), so the Event is in the affected namespace; reason `ReportsPruned`; action `Retain`; message `pruned N HealthReports (window: a, cap: b)` |

No Event is emitted per report.

## `fathomctl reports`

Lists a check's reports by kind and name as today, so a deleted check's
history remains listable. Orphaned reports show `retained (check deleted
<time>)` in the listing, and the full-report view prints the three source
labels and the deleted-at annotation.

## Uninstall

`fathomctl uninstall` keeps custom resources, so retained reports survive it.
`--purge-crds` removes them with the CRD, as it does every Fathom object.

## Configuration

See data-model.md. Both options follow the flag, env var, config file,
default precedence of the operator.
