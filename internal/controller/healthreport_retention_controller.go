/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	"github.com/skaphos/fathom/internal/metrics"
	"github.com/skaphos/fathom/internal/nodehealth"
)

// HealthReport retention (spec 014, contracts/retention.md, ADR 0010).
//
// Reports are no longer dependents of their check: deleting a check keeps its
// history for a bounded window so "was this passing before the incident?"
// survives a deliberate stop (delete is the only stop since spec.paused went).
// This reconciler is keyed by namespace. On a check's deletion, and on a
// periodic sweep, it lists the namespace's reports, decides which ones belong
// to a check that no longer exists (by kind, name and UID, so a recreated
// check of the same name never inherits or loses its predecessor's history),
// stamps the moment it first found the check gone, deletes orphans older than
// the window, and keeps every kind under a per-namespace cap. Work per pass is
// bounded by a write budget; a pass that exhausts it continues after a short
// fixed pause.
const (
	// retentionWriteBudget bounds writes (stamps and deletes) per reconcile, so a
	// namespace whose checks went while the operator was down drains in bounded
	// passes instead of one startup burst (contracts/retention.md).
	retentionWriteBudget = 50
	// retentionReadBudget bounds the uncached GETs per reconcile (confirming a
	// check is gone, re-reading a live check's status before the cap takes one
	// of its reports), failed ones included, so a namespace with many checks
	// cannot turn an API outage into an unbounded burst of reads or hold the
	// worker. Work a pass could not confirm waits for the next pass, a
	// second later, and is never treated as confirmed in the meantime.
	retentionReadBudget = 50
	// retentionResync is how often a namespace is swept without a trigger, so
	// a check deleted while the operator was down is still noticed and its
	// orphans still expire.
	retentionResync = time.Hour
	// retentionContinueAfter is the pause before the next pass once a sweep has
	// spent its delete budget: a fixed short delay instead of the rate-limited
	// immediate requeue, so a large backlog drains at a steady, bounded rate.
	retentionContinueAfter = time.Second
	// retentionStalledAfter is the pause instead when a pass ran out of budget
	// without making progress (no deletion, stamp or successful uncached read
	// — every write met a report already gone or changed, say): retrying a
	// second later would spin on the same stale view.
	retentionStalledAfter = time.Minute

	eventReasonReportsPruned = "ReportsPruned"
	eventActionRetain        = "Retain"

	pruneReasonWindow = "window"
	pruneReasonCap    = "cap"
)

// HealthReportRetentionReconciler prunes orphaned and surplus HealthReports.
type HealthReportRetentionReconciler struct {
	client.Client
	// APIReader confirms, uncached, that a report's check is really gone (or
	// really carries another UID) before the report is treated as orphaned. It
	// MUST be an uncached reader: the manager's report and check informers
	// advance independently, so after a failover or a fast create the cache
	// can hold a report whose new or recreated check it has not seen yet, and
	// a cached miss alone would stamp or, with a zero window, delete a live
	// check's history. Listing and the common "check exists" answer stay on
	// the cache; only a negative answer costs a GET. Nil falls back to Client,
	// which is only appropriate in tests with an uncached client.
	APIReader client.Reader
	// Recorder emits one ReportsPruned Event per pass that deleted anything.
	Recorder events.EventRecorder
	// Window is how long a deleted check's reports are kept; zero prunes
	// orphans on the first pass that sees them.
	Window time.Duration
	// CapPerKind is the most reports of one source kind a namespace keeps,
	// live and orphaned alike; the oldest go first.
	CapPerKind int
	// Clock is the time source; nil means time.Now. Tests inject it.
	Clock func() time.Time

	// resume holds, per namespace, the report at which the last pass ran out
	// of read budget while confirming checks gone; the next pass starts there.
	// Without it every pass would spend the budget on the same leading
	// reports, and a check gone behind more than a budget's worth of
	// unconfirmable (or still live) ones would never be confirmed.
	resumeMu sync.Mutex
	resume   map[string]string
	// deferred holds, per namespace, the live checks whose status re-read
	// failed on an earlier pass, and deferFrom where the last pass's retries
	// of them ran out of reads. The cap re-reads healthy checks first, oldest
	// victim first, and gives deferred checks only the reads left over, in
	// rotation from deferFrom, so checks that keep failing can neither starve
	// a readable one nor each other. Both are guarded by resumeMu.
	deferred  map[string]map[string]bool
	deferFrom map[string]string
}

// deferredFor returns a copy of the namespace's deferred checks and the key
// their retries start from.
func (r *HealthReportRetentionReconciler) deferredFor(namespace string) (map[string]bool, string) {
	r.resumeMu.Lock()
	defer r.resumeMu.Unlock()
	out := make(map[string]bool, len(r.deferred[namespace]))
	for k := range r.deferred[namespace] {
		out[k] = true
	}
	return out, r.deferFrom[namespace]
}

// setDeferred records the namespace's deferred checks and where their
// retries start next pass.
func (r *HealthReportRetentionReconciler) setDeferred(namespace string, deferred map[string]bool, from string) {
	r.resumeMu.Lock()
	defer r.resumeMu.Unlock()
	if r.deferred == nil {
		r.deferred, r.deferFrom = map[string]map[string]bool{}, map[string]string{}
	}
	if len(deferred) == 0 {
		delete(r.deferred, namespace)
	} else {
		r.deferred[namespace] = deferred
	}
	if from == "" {
		delete(r.deferFrom, namespace)
	} else {
		r.deferFrom[namespace] = from
	}
}

// resumeFrom returns the report name the namespace's next pass starts at.
func (r *HealthReportRetentionReconciler) resumeFrom(namespace string) string {
	r.resumeMu.Lock()
	defer r.resumeMu.Unlock()
	return r.resume[namespace]
}

// setResume records where the next pass starts; "" starts from the top.
func (r *HealthReportRetentionReconciler) setResume(namespace, name string) {
	r.resumeMu.Lock()
	defer r.resumeMu.Unlock()
	if name == "" {
		delete(r.resume, namespace)
		return
	}
	if r.resume == nil {
		r.resume = map[string]string{}
	}
	r.resume[namespace] = name
}

// rotatedOrder lists the reports by name, starting at the first whose name is
// not before start and wrapping around, so the read budget reaches every
// report over successive passes, deterministically.
func rotatedOrder(items []fathomv1.HealthReport, start string) []int {
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool { return items[order[a]].Name < items[order[b]].Name })
	at := sort.Search(len(order), func(i int) bool { return items[order[i]].Name >= start })
	return append(order[at:], order[:at]...)
}

// +kubebuilder:rbac:groups=fathom.skaphos.io,resources=healthreports,verbs=get;list;watch;patch;delete

func (r *HealthReportRetentionReconciler) now() time.Time {
	if r.Clock != nil {
		return r.Clock()
	}
	return time.Now()
}

// readBudget counts down a pass's uncached reads; short records that some
// work went unconfirmed because the budget ran out.
type readBudget struct {
	left  int
	short bool
	done  bool // at least one read succeeded: progress for this pass
}

func (b *readBudget) take() bool {
	if b.left <= 0 {
		b.short = true
		return false
	}
	b.left--
	return true
}

// reportSource is the identity a report carries in its labels.
type reportSource struct {
	kind, name, uid string
}

// key is the source's stable identity across passes.
func (s reportSource) key() string { return s.kind + "/" + s.name + "/" + s.uid }

func sourceOf(report *fathomv1.HealthReport) reportSource {
	return reportSource{
		kind: report.Labels[fathomv1.LabelHealthReportSourceKind],
		name: report.Labels[fathomv1.LabelHealthReportSourceName],
		uid:  report.Labels[fathomv1.LabelHealthReportSourceUID],
	}
}

// Reconcile sweeps one namespace (req.Name).
func (r *HealthReportRetentionReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	namespace := req.Name
	log := logf.FromContext(ctx).WithValues("namespace", namespace)
	now := r.now()

	var list fathomv1.HealthReportList
	if err := r.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return ctrl.Result{}, fmt.Errorf("list HealthReports in %s: %w", namespace, err)
	}
	if len(list.Items) == 0 {
		// Nothing to retain: drop the namespace's gauge series rather than pin
		// four zero-valued ones for every namespace ever swept.
		metrics.DeleteRetentionSeries(namespace)
		return ctrl.Result{}, nil
	}

	reads := &readBudget{left: retentionReadBudget}

	// Orphans: reports whose check (same kind, name and UID) no longer exists.
	// The operator writes a stamp only once the check was confirmed gone, and
	// a UID never comes back, so when the cache also finds the check gone a
	// stamped source needs no uncached confirmation: the window's expiries
	// cost no GET, and the read budget goes to checks not yet confirmed. The
	// cached lookup is still made: anyone who can patch a report can add the
	// annotation, and a stamp alone must never outvote a check the cache can
	// see. A report without a UID label follows the name alone, which a new
	// check can take again, so it never qualifies; nor does a foreign kind.
	alive := map[reportSource]bool{}
	stampedGone := map[reportSource]bool{}
	for i := range list.Items {
		report := &list.Items[i]
		if src := sourceOf(report); src.uid != "" && src.name != "" && reportWritingKind(src.kind) {
			if _, stamped := orphanedAt(report); stamped {
				stampedGone[src] = true
			}
		}
	}
	protected := map[string]bool{}                        // a live check's latest report; the cap spares it
	newest := map[reportSource][]*fathomv1.HealthReport{} // ties kept together
	var orphans []*fathomv1.HealthReport
	// Failed reads and writes are collected and returned together once the
	// whole pass has run: one check the API server will not show must not
	// hold up the rest of the namespace (already-stamped reports need no read
	// to expire), and the returned error still backs the namespace off.
	var failures []error
	unconfirmed := map[reportSource]bool{} // alive by assumption: neither window nor cap
	resumeAt := ""                         // where this pass ran out of reads, if it did
	for _, i := range rotatedOrder(list.Items, r.resumeFrom(namespace)) {
		report := &list.Items[i]
		src := sourceOf(report)
		if src.name == "" || !reportWritingKind(src.kind) {
			// Not a report this operator wrote: never an orphan, so neither
			// the window nor a stamp ever reaches it (and the cap skips it too).
			continue
		}
		if report.DeletionTimestamp != nil {
			// Already being deleted (a finalizer holds it): it is on its way
			// out, so it is neither an orphan to expire again nor retained,
			// and the cap counts it as gone. Deleting it again would succeed
			// and count it as pruned on every pass until the finalizer goes;
			// it was counted once, by the pass whose delete succeeded.
			continue
		}
		live, known := alive[src]
		if !known {
			wasShort := reads.short
			var latest string
			var unsure bool
			var err error
			live, latest, unsure, err = r.checkExists(ctx, namespace, src, reads, stampedGone[src])
			if err != nil {
				failures = append(failures, err)
			}
			if unsure {
				unconfirmed[src] = true
			}
			if !wasShort && reads.short {
				resumeAt = report.Name
			}
			alive[src] = live
			if live && latest != "" {
				protected[latest] = true
			}
		}
		if !live {
			orphans = append(orphans, report)
			continue
		}
		switch cur := newest[src]; {
		case len(cur) == 0 || (!sameAge(cur[0], report) && olderHealthReport(cur[0], report, "")):
			newest[src] = []*fathomv1.HealthReport{report}
		case sameAge(cur[0], report):
			newest[src] = append(cur, report)
		}
	}
	r.setResume(namespace, resumeAt)
	// A live check's newest report is spared too, not only the one its status
	// names: a writer creates the report first and publishes
	// status.lastReportName after, and this sweep (triggered by that very
	// creation) can run in between. Sparing only the named, previous report
	// would cap away the new one and leave the writer publishing a dangling
	// name that an unchanged verdict never recreates. Timestamps are coarse
	// (whole seconds) and report names are hashes, so when several reports
	// share the newest creation and observation time nothing says which one
	// is in flight: all of them are spared rather than letting the name
	// tie-break pick one. Each live check therefore holds back two reports
	// from the cap, more only while its newest timestamp is tied.
	for _, reports := range newest {
		for _, report := range reports {
			protected[report.Name] = true
		}
	}

	// Writes are budgeted and tolerant: one report the API server refuses (an
	// admission policy, a missing verb) must not stop the rest of the namespace
	// from being stamped, expired or capped, so failures are collected and the
	// pass is returned as failed only once everything else has been tried.
	budget := retentionWriteBudget
	pruned := map[string]map[string]int{} // reason -> kind -> count
	deleted := map[types.UID]bool{}
	attempted := map[types.UID]bool{} // deletes tried this pass, refused or not
	var last *fathomv1.HealthReport
	// remove reports whether the report is gone: deleted now, or already gone
	// (NotFound), which is the outcome either way. Only a deletion this pass
	// made is counted, though: a report a stale list still shows, or that the
	// check's own history prune removed meanwhile, is gone for the cap's
	// arithmetic but was not pruned here, so it adds nothing to the counter or
	// the Event. The delete is bound to the UID and resourceVersion the sweep
	// read: a report deleted and recreated under the same name since the list
	// (by its check, or by someone else entirely) is a different object the
	// window or cap decision never looked at, and a precondition Conflict
	// means the observed one is gone just as NotFound does.
	remove := func(report *fathomv1.HealthReport, reason string) bool {
		budget-- // an attempt the API server saw, refused or not
		attempted[report.UID] = true
		err := r.Delete(ctx, report, client.Preconditions{UID: &report.UID, ResourceVersion: &report.ResourceVersion})
		switch {
		case apierrors.IsNotFound(err), apierrors.IsConflict(err):
			deleted[report.UID] = true
			return true
		case err != nil:
			failures = append(failures, fmt.Errorf("delete HealthReport %s/%s: %w", report.Namespace, report.Name, err))
			return false
		}
		deleted[report.UID] = true
		if pruned[reason] == nil {
			pruned[reason] = map[string]int{}
		}
		pruned[reason][report.Labels[fathomv1.LabelHealthReportSourceKind]]++
		last = report
		return true
	}

	// Deletions come before stamps. A stamp only starts a clock, while the
	// window's expiries and the cap are what bound the namespace; if stamps
	// spent the budget first, a policy that refuses patches but allows deletes
	// would exhaust every pass on the same refused stamps (50 unstamped
	// orphans suffice) and the cap would never run. In this order a policy
	// that refuses deletes instead starves stamps, which only postpones
	// deletion: the safe direction.

	// Window: expire the old orphans, set the unstamped aside for the stamp
	// phase, and remember how soon the earliest survivor is due so the next
	// pass is not left to the hourly resync or to unrelated report traffic in
	// the namespace.
	var nextExpiry time.Duration
	var unstamped []*fathomv1.HealthReport
	for _, report := range orphans {
		if r.Window <= 0 {
			if budget > 0 {
				remove(report, pruneReasonWindow)
			}
			continue
		}
		deletedAt, ok := orphanedAt(report)
		if !ok {
			unstamped = append(unstamped, report)
			continue
		}
		if remaining := r.Window - now.Sub(deletedAt); remaining > 0 {
			nextExpiry = soonerExpiry(nextExpiry, remaining)
			continue
		}
		if budget > 0 {
			remove(report, pruneReasonWindow)
		}
	}

	// Cap: per kind, oldest first, live and orphaned alike — except the report
	// a live check's status.lastReportName still names, which stays referenceable,
	// and each live check's newest report, whose name may not be published yet.
	// Only the reports this operator writes are counted or capped: the same
	// foreign reports orphan detection skips (no source name, or a kind
	// checkExists treats as alive) are never this sweep's to delete.
	byKind := map[string][]*fathomv1.HealthReport{}
	for i := range list.Items {
		report := &list.Items[i]
		if deleted[report.UID] || report.DeletionTimestamp != nil {
			continue
		}
		kind := report.Labels[fathomv1.LabelHealthReportSourceKind]
		if !reportWritingKind(kind) || report.Labels[fathomv1.LabelHealthReportSourceName] == "" {
			continue
		}
		byKind[kind] = append(byKind[kind], report)
	}
	// The cached status pointer can lag too: the API may already name a newer
	// report than the informer has seen, and sparing only the cached name
	// would cap away the one the check names now. Before the cap deletes any
	// report of a live check, that check's status is re-read uncached (once
	// per check per pass, and only for checks that actually have a victim)
	// and the report it names is spared too; the cached name stays spared as
	// well. A check whose status cannot be re-read loses no reports this pass.
	//
	// The re-reads draw on the pass's read budget, and are shared out in two
	// tiers so that checks whose reads keep failing cannot starve the rest:
	// first every other check, in the cap's own oldest-victim-first order;
	// then, with the reads left over, the checks deferred by an earlier
	// failure, in rotation from where the last pass's retries stopped. A
	// failure defers a check, a success restores it. Deletion stays
	// oldest-first among the checks confirmed this pass.
	deferred, deferFrom := r.deferredFor(namespace)
	stillDeferred := map[string]bool{}
	for k := range deferred {
		stillDeferred[k] = true
	}
	deferShort := "" // the deferred check at which this pass ran out of reads
	confirmed := map[reportSource]bool{}
	confirmLatest := func(src reportSource) (ok, starved bool) {
		if ok, seen := confirmed[src]; seen {
			return ok, false
		}
		if !reads.take() {
			confirmed[src] = false // unconfirmed: its reports wait for the next pass
			return false, true
		}
		_, latest, err := r.sourceMatches(ctx, r.apiReader(), namespace, src)
		if err != nil {
			failures = append(failures, err)
			confirmed[src] = false
			stillDeferred[src.key()] = true
			return false, false
		}
		reads.done = true
		delete(stillDeferred, src.key())
		if latest != "" {
			protected[latest] = true
		}
		confirmed[src] = true
		return true, false
	}
	if r.CapPerKind > 0 {
		kinds := make([]string, 0, len(byKind))
		excess := map[string]int{}
		for kind, reports := range byKind {
			if excess[kind] = len(reports) - r.CapPerKind; excess[kind] > 0 {
				kinds = append(kinds, kind)
				sort.Slice(reports, func(i, j int) bool { return olderHealthReport(reports[i], reports[j], "") })
			}
		}
		sort.Strings(kinds)
		for _, retrying := range []bool{false, true} {
			for _, kind := range kinds {
				victims := byKind[kind]
				if retrying {
					victims = deferredVictims(victims, alive, deferred, deferFrom)
				}
				for _, victim := range victims {
					if excess[kind] <= 0 || budget == 0 {
						break
					}
					if protected[victim.Name] || deleted[victim.UID] {
						continue
					}
					// A report the window already tried to delete this pass was
					// refused (a success would have removed it from the list):
					// asking again only spends budget a deletable newer victim
					// needs, and a namespace of refused expired orphans would
					// exhaust every pass on the same refusals.
					if attempted[victim.UID] {
						continue
					}
					src := sourceOf(victim)
					// A check this pass could not confirm either way keeps all of
					// its reports until a pass that can.
					if unconfirmed[src] {
						continue
					}
					if alive[src] {
						if !retrying && deferred[src.key()] {
							continue // its turn comes with the reads left over
						}
						ok, starved := confirmLatest(src)
						if retrying && starved && deferShort == "" {
							deferShort = src.key()
						}
						if !ok || protected[victim.Name] {
							continue
						}
					}
					// Only a removal shrinks the excess: a refused victim must not
					// stand in for a deletable newer one, or every retry picks the
					// same refusal and the kind stays over its cap. The budget
					// still bounds how far past refusals one pass walks.
					if remove(victim, pruneReasonCap) {
						excess[kind]--
					}
				}
			}
		}
	}
	// Forget deferred checks that are gone or no longer live.
	liveKeys := map[string]bool{}
	for src, live := range alive {
		if live {
			liveKeys[src.key()] = true
		}
	}
	for k := range stillDeferred {
		if !liveKeys[k] {
			delete(stillDeferred, k)
		}
	}
	r.setDeferred(namespace, stillDeferred, deferShort)

	// Stamp: record the first observation of each orphan the cap left behind,
	// with whatever budget the deletions did not spend.
	stamped := false
	for _, report := range unstamped {
		if budget == 0 {
			break
		}
		if deleted[report.UID] {
			continue // capped away this pass; nothing left to stamp
		}
		budget--
		ok, err := r.stamp(ctx, report, now)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		stamped = stamped || ok
		// Stamped now, or (on a Conflict) by someone no later than now: either
		// way it expires no later than one window from now.
		nextExpiry = soonerExpiry(nextExpiry, r.Window)
	}

	// Observability: what is retained now, what went, and why.
	retained := map[string]int{}
	for _, report := range orphans {
		if !deleted[report.UID] {
			retained[report.Labels[fathomv1.LabelHealthReportSourceKind]]++
		}
	}
	r.observeRetained(namespace, retained)
	total := 0
	for reason, kinds := range pruned {
		for kind, n := range kinds {
			metrics.RecordReportsPruned(namespace, kind, reason, n)
			total += n
		}
	}
	if total > 0 {
		log.Info("pruned HealthReports", "deleted", total, "window", countOf(pruned, pruneReasonWindow), "cap", countOf(pruned, pruneReasonCap))
		if r.Recorder != nil && last != nil {
			// An Event may reference an object that no longer exists (Pod events
			// do); regarding the last pruned report keeps it in the namespace,
			// which a cluster-scoped subject could not (research R11).
			r.Recorder.Eventf(last, nil, corev1.EventTypeNormal, eventReasonReportsPruned, eventActionRetain,
				"pruned %d HealthReports (window: %d, cap: %d)", total, countOf(pruned, pruneReasonWindow), countOf(pruned, pruneReasonCap))
		}
	}
	if len(failures) > 0 {
		return ctrl.Result{}, fmt.Errorf("%d retention read(s) or write(s) in %s failed: %w", len(failures), namespace, errors.Join(failures...))
	}
	if budget == 0 || reads.short {
		// Unfinished work continues shortly, but only after a pass that moved
		// something; one that only met reports already gone or changed waits
		// longer rather than spin on the same stale view. Failed writes and
		// reads never get here: they return an error, and controller-runtime's
		// rate limiter backs off.
		if total > 0 || stamped || reads.done {
			return ctrl.Result{RequeueAfter: retentionContinueAfter}, nil
		}
		return ctrl.Result{RequeueAfter: retentionStalledAfter}, nil
	}
	return ctrl.Result{RequeueAfter: nextPass(nextExpiry)}, nil
}

// deferredVictims returns the victims of live checks deferred by an earlier
// failed re-read, ordered by check in rotation from the key from (so the
// leftover reads reach every deferred check over successive passes), then
// oldest first within a check.
func deferredVictims(victims []*fathomv1.HealthReport, alive map[reportSource]bool, deferred map[string]bool, from string) []*fathomv1.HealthReport {
	var out []*fathomv1.HealthReport
	for _, v := range victims {
		if src := sourceOf(v); alive[src] && deferred[src.key()] {
			out = append(out, v)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := sourceOf(out[i]).key(), sourceOf(out[j]).key()
		if aFirst, bFirst := a >= from, b >= from; aFirst != bFirst {
			return aFirst
		}
		return a < b // stable: oldest first within one check
	})
	return out
}

// sameAge reports whether two reports share both the creation and the
// observation time, the two keys olderHealthReport orders by before the name.
func sameAge(left, right *fathomv1.HealthReport) bool {
	return left.CreationTimestamp.Equal(&right.CreationTimestamp) && left.Spec.ObservedAt.Equal(&right.Spec.ObservedAt)
}

// soonerExpiry folds a window expiry into the running minimum; zero means none yet.
func soonerExpiry(current, candidate time.Duration) time.Duration {
	if current <= 0 || candidate < current {
		return candidate
	}
	return current
}

// nextPass is the pause before a namespace is swept again: the hourly resync,
// or sooner when a retained report's window is about to elapse, floored so a
// stamp truncated to whole seconds cannot schedule a zero-length pause.
func nextPass(nextExpiry time.Duration) time.Duration {
	if nextExpiry <= 0 || nextExpiry > retentionResync {
		return retentionResync
	}
	return max(nextExpiry, retentionContinueAfter)
}

func countOf(pruned map[string]map[string]int, reason string) int {
	n := 0
	for _, c := range pruned[reason] {
		n += c
	}
	return n
}

// orphanedAt reads the deleted-at stamp; absent or unparsable counts as unstamped.
func orphanedAt(report *fathomv1.HealthReport) (time.Time, bool) {
	raw, ok := report.Annotations[fathomv1.AnnotationHealthReportSourceDeletedAt]
	if !ok {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, raw)
	return t, err == nil
}

// stamp records the first time the report's check was found gone. The
// annotation is written once and never rewritten. The patch is conditional
// on the resourceVersion the sweep read: a creation-triggered pass can read a
// cached, still unstamped copy after an earlier pass's stamp landed, and an
// unconditional merge patch would replace the original time and silently
// extend retention. A Conflict means the report changed since it was read
// (most likely: it is already stamped), so this pass leaves it to the next
// one, which reads it fresh; it is not a failure.
//
// It reports whether this call wrote the stamp.
func (r *HealthReportRetentionReconciler) stamp(ctx context.Context, report *fathomv1.HealthReport, now time.Time) (bool, error) {
	patch := client.MergeFromWithOptions(report.DeepCopy(), client.MergeFromWithOptimisticLock{})
	if report.Annotations == nil {
		report.Annotations = map[string]string{}
	}
	report.Annotations[fathomv1.AnnotationHealthReportSourceDeletedAt] = now.UTC().Format(time.RFC3339)
	err := r.Patch(ctx, report, patch)
	switch {
	case err == nil:
		return true, nil
	case apierrors.IsNotFound(err), apierrors.IsConflict(err):
		return false, nil
	}
	return false, fmt.Errorf("stamp HealthReport %s/%s: %w", report.Namespace, report.Name, err)
}

// checkExists reports whether the check a report names still exists with the
// same UID, and the report its status currently names so the cap can spare
// it. A kind this operator does not write reports for is treated as alive, so
// foreign reports are never pruned. A cached "gone" is only a hint: it is
// confirmed through APIReader before the report is called an orphan.
// The answer is unsure when the check could not be confirmed either way (a
// failed read, or the pass's read budget spent): the caller then counts the
// check as alive and spares its reports from the window and the cap for this
// pass, so nothing is stamped or deleted on a guess.
//
// stamped says the operator already confirmed this source gone on an earlier
// pass; a cached "gone" then needs no uncached confirmation.
func (r *HealthReportRetentionReconciler) checkExists(ctx context.Context, namespace string, src reportSource, reads *readBudget, stamped bool) (live bool, latest string, unsure bool, err error) {
	if !reportWritingKind(src.kind) {
		return true, "", false, nil
	}
	live, latest, err = r.sourceMatches(ctx, r.Client, namespace, src)
	if err != nil {
		return true, "", true, err
	}
	if live {
		return true, latest, false, nil
	}
	if stamped {
		return false, "", false, nil
	}
	if !reads.take() {
		return true, "", true, nil
	}
	// Uncached on purpose — see APIReader. A lagging cache's "gone" is the
	// answer that would cost history, so the API server has the last word.
	live, latest, err = r.sourceMatches(ctx, r.apiReader(), namespace, src)
	if err != nil {
		return true, "", true, err
	}
	reads.done = true
	return live, latest, false, nil
}

// sourceMatches reads the check a report names through reader and reports
// whether it exists with the report's UID, and the report its status names.
func (r *HealthReportRetentionReconciler) sourceMatches(ctx context.Context, reader client.Reader, namespace string, src reportSource) (bool, string, error) {
	var obj client.Object
	var latest func() string
	switch src.kind {
	case "AddonCheck":
		o := &fathomv1.AddonCheck{}
		obj, latest = o, func() string { return o.Status.LastReportName }
	case dnsCheckKind:
		o := &fathomv1.DNSCheck{}
		obj, latest = o, func() string { return o.Status.LastReportName }
	case "NodeCertificateCheck":
		o := &fathomv1.NodeCertificateCheck{}
		obj, latest = o, func() string { return o.Status.LastReportName }
	case nodehealth.KindNodeHealthCheck:
		o := &fathomv1.NodeHealthCheck{}
		obj, latest = o, func() string { return o.Status.LastReportName }
	default:
		return true, "", nil
	}
	err := reader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: src.name}, obj)
	switch {
	case apierrors.IsNotFound(err):
		return false, "", nil
	case err != nil:
		return false, "", fmt.Errorf("get %s %s/%s: %w", src.kind, namespace, src.name, err)
	}
	// A report written before UID labels existed (none survive the v1
	// replacement, but be defensive) follows the name alone.
	if src.uid != "" && string(obj.GetUID()) != src.uid {
		return false, "", nil
	}
	return true, latest(), nil
}

func (r *HealthReportRetentionReconciler) apiReader() client.Reader {
	if r.APIReader != nil {
		return r.APIReader
	}
	return r.Client
}

// reportWritingKinds are the check kinds this operator writes HealthReports
// for; checkExists resolves exactly these.
var reportWritingKinds = []string{"AddonCheck", dnsCheckKind, "NodeCertificateCheck", nodehealth.KindNodeHealthCheck}

// reportWritingKind reports whether kind is one this operator writes reports for.
func reportWritingKind(kind string) bool {
	return slices.Contains(reportWritingKinds, kind)
}

func (r *HealthReportRetentionReconciler) observeRetained(namespace string, retained map[string]int) {
	for _, kind := range reportWritingKinds {
		metrics.ObserveReportsRetained(namespace, kind, retained[kind])
	}
}

// SetupWithManager keys the reconciler by namespace: a check's deletion and a
// report's creation each enqueue their namespace; Reconcile's requeue keeps
// every namespace that has reports on the periodic sweep.
func (r *HealthReportRetentionReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.APIReader == nil {
		r.APIReader = mgr.GetAPIReader()
	}
	toNamespace := handler.EnqueueRequestsFromMapFunc(func(_ context.Context, obj client.Object) []reconcile.Request {
		return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: obj.GetNamespace()}}}
	})
	deleteOnly := predicate.Funcs{
		CreateFunc:  func(event.CreateEvent) bool { return false },
		UpdateFunc:  func(event.UpdateEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
		DeleteFunc:  func(event.DeleteEvent) bool { return true },
	}
	createOnly := predicate.Funcs{
		CreateFunc:  func(event.CreateEvent) bool { return true },
		UpdateFunc:  func(event.UpdateEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
		DeleteFunc:  func(event.DeleteEvent) bool { return false },
	}
	return ctrl.NewControllerManagedBy(mgr).
		Named("healthreport-retention").
		Watches(&fathomv1.HealthReport{}, toNamespace, builder.WithPredicates(createOnly)).
		Watches(&fathomv1.AddonCheck{}, toNamespace, builder.WithPredicates(deleteOnly)).
		Watches(&fathomv1.DNSCheck{}, toNamespace, builder.WithPredicates(deleteOnly)).
		Watches(&fathomv1.NodeCertificateCheck{}, toNamespace, builder.WithPredicates(deleteOnly)).
		Watches(&fathomv1.NodeHealthCheck{}, toNamespace, builder.WithPredicates(deleteOnly)).
		Complete(r)
}
