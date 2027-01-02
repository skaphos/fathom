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
	// retentionRetryShare is how many reads and how many writes each pass
	// gives first to work that failed before (see retentionMemory), so
	// failing work is retried every pass without ever queuing fresh work
	// behind it.
	retentionRetryShare = 10
	// retentionCapReadShare is how many reads fresh orphan confirmations leave
	// for the cap's status re-reads; the cap takes what it needs and any
	// reads it leaves go back to orphan confirmation.
	retentionCapReadShare = 20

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

	// memory carries, per namespace, what one pass leaves the next: the work
	// that failed and where each rotation stopped (see retentionMemory).
	memMu  sync.Mutex
	memory map[string]retentionMemory
}

// retentionMemory is the fairness state a namespace's passes share.
//
// Every read (an uncached check GET) and every write (a delete or a stamp)
// that fails is deferred: fresh work is never queued behind it. Each pass
// first gives up to retentionRetryShare reads and writes to deferred work, in
// rotation from where the last pass's retries stopped; then fresh work gets
// the rest, in the documented order (window expiries, the cap oldest first,
// stamps), with orphan confirmations held to all but retentionCapReadShare
// reads so the cap's status re-reads always have some; then whatever is left
// goes back to the deferred rotation. A success clears a deferral; entries
// for objects that are gone, or no longer need the work, are dropped.
type retentionMemory struct {
	deferredReads  map[string]bool    // source keys whose uncached read failed
	deferredWrites map[types.UID]bool // reports whose delete or stamp was refused
	readsFrom      string             // deferred reads resume at this source key
	writesFrom     string             // deferred writes resume at this report name
	orphansFrom    string             // fresh orphan confirmations resume at this source key
	// confirmedGone holds the source keys (kind/name/uid) this reconciler's
	// own uncached read found gone: no such object, or one of that kind and
	// name with another UID. A UID never comes back, so the cache agreeing is
	// enough for these later on; it is lost on restart, which costs one read
	// per check. The key is the whole tuple the read confirmed, never the UID
	// label alone: a report can carry any labels, so a UID once confirmed
	// gone must not settle a report naming another check.
	confirmedGone map[string]bool
}

func (m retentionMemory) empty() bool {
	return len(m.deferredReads) == 0 && len(m.deferredWrites) == 0 && len(m.confirmedGone) == 0 && m.readsFrom == "" && m.writesFrom == "" && m.orphansFrom == ""
}

// memoryFor returns a working copy of the namespace's memory.
func (r *HealthReportRetentionReconciler) memoryFor(namespace string) retentionMemory {
	r.memMu.Lock()
	defer r.memMu.Unlock()
	m := r.memory[namespace]
	out := retentionMemory{
		deferredReads:  make(map[string]bool, len(m.deferredReads)),
		deferredWrites: make(map[types.UID]bool, len(m.deferredWrites)),
		readsFrom:      m.readsFrom,
		writesFrom:     m.writesFrom,
		orphansFrom:    m.orphansFrom,
		confirmedGone:  make(map[string]bool, len(m.confirmedGone)),
	}
	for k := range m.confirmedGone {
		out.confirmedGone[k] = true
	}
	for k := range m.deferredReads {
		out.deferredReads[k] = true
	}
	for k := range m.deferredWrites {
		out.deferredWrites[k] = true
	}
	return out
}

func (r *HealthReportRetentionReconciler) saveMemory(namespace string, m retentionMemory) {
	r.memMu.Lock()
	defer r.memMu.Unlock()
	if m.empty() {
		delete(r.memory, namespace)
		return
	}
	if r.memory == nil {
		r.memory = map[string]retentionMemory{}
	}
	r.memory[namespace] = m
}

// rotate returns keys sorted, starting at the first not before from and
// wrapping around, so successive passes reach every key deterministically.
func rotate(keys []string, from string) []string {
	sort.Strings(keys)
	at := sort.SearchStrings(keys, from)
	return append(keys[at:len(keys):len(keys)], keys[:at]...)
}

// +kubebuilder:rbac:groups=fathom.skaphos.io,resources=healthreports,verbs=get;list;watch;patch;delete
// Deleted checks are watched, and a check's absence is confirmed by a direct get.
// +kubebuilder:rbac:groups=fathom.skaphos.io,resources=addonchecks;dnschecks;nodecertificatechecks;nodehealthchecks,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

func (r *HealthReportRetentionReconciler) now() time.Time {
	if r.Clock != nil {
		return r.Clock()
	}
	return time.Now()
}

// budget counts down a pass's reads or writes; short records that some work
// was left undone because it ran out.
type budget struct {
	left  int
	short bool
}

// take spends one unit unless that would leave keep or fewer.
func (b *budget) take(keep int) bool {
	if b.left <= keep {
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

// sourceState is what a pass knows about a report's check.
type sourceState int

const (
	// sourcePending: the cache finds the check gone and no stamp says the
	// operator confirmed it; an uncached read must confirm it.
	sourcePending sourceState = iota
	// sourceCachedLive: the cache finds the check; the cap re-reads its status
	// uncached before taking one of its reports.
	sourceCachedLive
	// sourceGone: confirmed gone (uncached, or cache and stamp agree).
	sourceGone
	// sourceLive: confirmed alive by an uncached read this pass.
	sourceLive
	// sourceUnsure: a read of it failed this pass; none of its reports is touched.
	sourceUnsure
)

type sourceInfo struct {
	src     reportSource
	state   sourceState
	reports []*fathomv1.HealthReport
	newest  map[string]bool // reports tied for newest, spared while the check lives
}

// retentionPass is one sweep of one namespace.
type retentionPass struct {
	r         *HealthReportRetentionReconciler
	ctx       context.Context
	namespace string
	now       time.Time

	sources   map[string]*sourceInfo // by source key
	sourceFor map[types.UID]*sourceInfo
	count     map[string]int  // standing operator reports per kind
	protected map[string]bool // report names the cap spares

	reads, writes budget
	mem           retentionMemory
	failures      []error

	deleted   map[types.UID]bool
	pruned    map[string]map[string]int // reason -> kind -> count
	last      *fathomv1.HealthReport
	readOK    bool // a read succeeded: progress
	stamped   bool // a stamp was written: progress
	retrySoon bool // a stamp met a Conflict: look again shortly (not progress)
}

// Reconcile sweeps one namespace (req.Name).
func (r *HealthReportRetentionReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	namespace := req.Name
	log := logf.FromContext(ctx).WithValues("namespace", namespace)

	var list fathomv1.HealthReportList
	if err := r.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return ctrl.Result{}, fmt.Errorf("list HealthReports in %s: %w", namespace, err)
	}
	if len(list.Items) == 0 {
		// Nothing to retain: drop the namespace's gauge series rather than pin
		// four zero-valued ones for every namespace ever swept, and forget it.
		metrics.DeleteRetentionSeries(namespace)
		r.saveMemory(namespace, retentionMemory{})
		return r.retireNamespace(ctx, namespace)
	}

	p := &retentionPass{
		r: r, ctx: ctx, namespace: namespace, now: r.now(),
		sources:   map[string]*sourceInfo{},
		sourceFor: map[types.UID]*sourceInfo{},
		count:     map[string]int{},
		protected: map[string]bool{},
		reads:     budget{left: retentionReadBudget},
		writes:    budget{left: retentionWriteBudget},
		mem:       r.memoryFor(namespace),
		deleted:   map[types.UID]bool{},
		pruned:    map[string]map[string]int{},
	}
	p.classify(list.Items)

	// Deletions come before stamps. A stamp only starts a clock, while the
	// window's expiries and the cap are what bound the namespace; in this
	// order a policy that refuses deletes delays stamps, which only postpones
	// deletion: the safe direction. Retries of deferred work go first, held
	// to a share, so fresh work always has most of each budget and failing
	// work is still retried every pass.
	p.retryReads(retentionRetryShare)
	p.confirmOrphans(retentionCapReadShare)
	p.retryWrites(retentionRetryShare)
	p.expire()
	p.capKinds()
	// Leftover reads: orphan confirmations past the cap's share, then
	// deferred reads; whatever they settle is expired and capped like the
	// rest. Then the last fresh work, the stamps, and only then do leftover
	// writes go to deferred work.
	p.confirmOrphans(0)
	p.retryReads(retentionReadBudget)
	p.expire()
	p.capKinds()
	p.stampOrphans()
	p.retryWrites(retentionWriteBudget)
	p.remember()

	// Observability: what is retained now, what went, and why.
	var nextExpiry time.Duration
	retained := map[string]int{}
	for _, s := range p.sources {
		if s.state != sourceGone {
			continue
		}
		for _, report := range s.reports {
			if p.deleted[report.UID] {
				continue
			}
			retained[s.src.kind]++
			if at, ok := orphanedAt(report); ok && r.Window > 0 {
				// A report already due but still here (stamped this pass:
				// stamps are whole seconds, so with a sub-second window and a
				// fractional clock a fresh stamp can be overdue when written;
				// or its delete ran out of budget) is swept again shortly,
				// not at the hourly resync.
				nextExpiry = soonerExpiry(nextExpiry, max(r.Window-p.now.Sub(at), retentionContinueAfter))
			}
		}
	}
	r.observeRetained(namespace, retained)
	total := 0
	for reason, kinds := range p.pruned {
		for kind, n := range kinds {
			metrics.RecordReportsPruned(namespace, kind, reason, n)
			total += n
		}
	}
	if total > 0 {
		log.Info("pruned HealthReports", "deleted", total, "window", countOf(p.pruned, pruneReasonWindow), "cap", countOf(p.pruned, pruneReasonCap))
		if r.Recorder != nil && p.last != nil {
			// An Event may reference an object that no longer exists (Pod events
			// do); regarding the last pruned report keeps it in the namespace,
			// which a cluster-scoped subject could not (research R11).
			recordEvent(r.Recorder, p.last, corev1.EventTypeNormal, eventReasonReportsPruned, eventActionRetain,
				"pruned %d HealthReports (window: %d, cap: %d)", total, countOf(p.pruned, pruneReasonWindow), countOf(p.pruned, pruneReasonCap))
		}
	}
	// Failed reads and writes are returned together once the whole pass has
	// run, so the rate limiter backs the namespace off without one refusal
	// holding up the rest.
	if len(p.failures) > 0 {
		return ctrl.Result{}, fmt.Errorf("%d retention read(s) or write(s) in %s failed: %w", len(p.failures), namespace, errors.Join(p.failures...))
	}
	if p.writes.short || p.reads.short {
		// Unfinished work continues shortly, but only after a pass that moved
		// something; one that only met reports already gone or changed waits
		// longer rather than spin on the same stale view.
		if total > 0 || p.stamped || p.readOK {
			return ctrl.Result{RequeueAfter: retentionContinueAfter}, nil
		}
		return ctrl.Result{RequeueAfter: retentionStalledAfter}, nil
	}
	if p.retrySoon {
		// A stamp met a Conflict: whether the report is stamped is unknown
		// until it is read again, so look again shortly.
		return ctrl.Result{RequeueAfter: retentionContinueAfter}, nil
	}
	return ctrl.Result{RequeueAfter: nextPass(nextExpiry)}, nil
}

// retireNamespace drops a namespace's pruned counters once the namespace is
// gone. They stay while it exists, empty or not: a counter that vanished
// while its namespace lives would read as a reset. The Namespace is read
// uncached, by name, so the operator needs only get on namespaces and keeps
// no Namespace informer.
//
// An empty namespace leaves nothing watched that could trigger a sweep when
// it is deleted, so while it still has counters it is looked at again: at
// the hourly resync while it lives, sooner once it is terminating. Without
// counters there is nothing to retire, so it costs no read and no requeue.
func (r *HealthReportRetentionReconciler) retireNamespace(ctx context.Context, namespace string) (ctrl.Result, error) {
	if !metrics.HasPrunedSeries(namespace) {
		return ctrl.Result{}, nil
	}
	var ns corev1.Namespace
	err := r.apiReader().Get(ctx, client.ObjectKey{Name: namespace}, &ns)
	switch {
	case apierrors.IsNotFound(err):
		metrics.DeleteNamespaceRetentionSeries(namespace)
		return ctrl.Result{}, nil
	case err != nil:
		return ctrl.Result{}, fmt.Errorf("read Namespace %s: %w", namespace, err)
	case !ns.DeletionTimestamp.IsZero():
		return ctrl.Result{RequeueAfter: retentionStalledAfter}, nil
	}
	return ctrl.Result{RequeueAfter: retentionResync}, nil
}

// classify groups the operator's reports by check and asks the cache about
// each check. Reports the operator did not write (an unknown kind, no source
// name) and reports already being deleted are left out entirely: nothing in
// the pass can reach them. A report held by a finalizer was counted once, by
// the pass whose delete succeeded, and the cap counts it as gone.
func (p *retentionPass) classify(items []fathomv1.HealthReport) {
	for i := range items {
		report := &items[i]
		src := sourceOf(report)
		if src.name == "" || !reportWritingKind(src.kind) || report.DeletionTimestamp != nil {
			continue
		}
		s := p.sources[src.key()]
		if s == nil {
			s = &sourceInfo{src: src}
			p.sources[src.key()] = s
		}
		s.reports = append(s.reports, report)
		p.sourceFor[report.UID] = s
		p.count[src.kind]++
	}
	for _, s := range p.sources {
		// The cached lookup costs no read. A check the cache finds gone is
		// settled without an uncached read only when this reconciler's own
		// uncached read already found that UID gone (a UID never comes back).
		// A stamp is no evidence: anyone who can patch a report can add one,
		// and a lagging cache can miss a live check, so a stamped report whose
		// check is not confirmed is confirmed within the read budget like any
		// other. A report without a UID label follows the name alone, which a
		// new check can take again, so it never qualifies.
		live, latest, err := p.r.sourceMatches(p.ctx, p.r.Client, p.namespace, s.src)
		switch {
		case err != nil:
			p.failures = append(p.failures, err)
			s.state = sourceUnsure
		case live:
			s.state = sourceCachedLive
			if latest != "" {
				p.protected[latest] = true
			}
		case s.src.uid != "" && p.mem.confirmedGone[s.src.key()]:
			s.state = sourceGone
		default:
			s.state = sourcePending
		}
	}
	// A live check has its newest report spared, not only the one its status
	// names: a writer creates the report first and publishes
	// status.lastReportName after, and this sweep (triggered by that very
	// creation) can run in between. Timestamps are coarse (whole seconds) and
	// report names are hashes, so every report tied for newest is spared.
	// Each live check therefore holds back two reports from the cap, more only
	// while its newest timestamp is tied or the cache lags its status. Whether
	// a check lives may only be settled later in the pass, so capVictim
	// applies this once it is.
	for _, s := range p.sources {
		s.newest = map[string]bool{}
		var newest []*fathomv1.HealthReport
		for _, report := range s.reports {
			switch {
			case len(newest) == 0 || (!sameAge(newest[0], report) && olderHealthReport(newest[0], report, "")):
				newest = []*fathomv1.HealthReport{report}
			case sameAge(newest[0], report):
				newest = append(newest, report)
			}
		}
		for _, report := range newest {
			s.newest[report.Name] = true
		}
	}
}

// resolve settles whether a check is gone with an uncached read (see
// APIReader), within the read budget leaving keep reads over. The read also
// refreshes a live check's status, whose named report the cap then spares as
// well as the cached one. A deferred check is read only by a retry; a failed
// read defers it and leaves it unsure for the rest of the pass.
func (p *retentionPass) resolve(s *sourceInfo, retry bool, keep int) bool {
	switch s.state {
	case sourceGone, sourceLive:
		return true
	case sourceUnsure:
		return false
	}
	k := s.src.key()
	if p.mem.deferredReads[k] && !retry {
		return false
	}
	if !p.reads.take(keep) {
		return false
	}
	live, latest, err := p.r.sourceMatches(p.ctx, p.r.apiReader(), p.namespace, s.src)
	if err != nil {
		p.failures = append(p.failures, err)
		p.mem.deferredReads[k] = true
		s.state = sourceUnsure
		return false
	}
	p.readOK = true
	delete(p.mem.deferredReads, k)
	if !live {
		s.state = sourceGone
		if s.src.uid != "" {
			p.mem.confirmedGone[k] = true
		}
		return true
	}
	s.state = sourceLive
	if latest != "" {
		p.protected[latest] = true
	}
	return true
}

// confirmOrphans spends reads on checks the cache finds gone, in rotation from
// where the last pass stopped, leaving keep reads for the cap.
func (p *retentionPass) confirmOrphans(keep int) {
	var keys []string
	for k, s := range p.sources {
		if s.state == sourcePending && !p.mem.deferredReads[k] {
			keys = append(keys, k)
		}
	}
	from := p.mem.orphansFrom
	p.mem.orphansFrom = ""
	for _, k := range rotate(keys, from) {
		if p.reads.left <= keep {
			// Out of reads (or down to the cap's share): resume here.
			p.reads.short = p.reads.short || keep == 0
			p.mem.orphansFrom = k
			return
		}
		p.resolve(p.sources[k], false, keep)
	}
}

// retryReads re-reads deferred checks, at most limit of them, in rotation
// from where the last retry stopped.
func (p *retentionPass) retryReads(limit int) {
	var keys []string
	for k, s := range p.sources {
		if p.mem.deferredReads[k] && (s.state == sourcePending || s.state == sourceCachedLive) {
			keys = append(keys, k)
		}
	}
	from := p.mem.readsFrom
	p.mem.readsFrom = ""
	spent := 0
	for _, k := range rotate(keys, from) {
		if spent == limit || p.reads.left == 0 {
			// Out of reads (or of the retry share): resume here.
			p.reads.short = p.reads.short || p.reads.left == 0
			p.mem.readsFrom = k
			return
		}
		spent++
		p.resolve(p.sources[k], true, 0)
	}
}

// remove deletes a report the pass observed. The delete is bound to the UID
// and resourceVersion the sweep read: a report deleted and recreated under the
// same name since the list is a different object no decision here looked at,
// and a precondition Conflict means the observed one is gone just as NotFound
// does. Only a deletion this pass made is counted: one already gone adds
// nothing to the counter or the Event. A refused delete is deferred.
func (p *retentionPass) remove(report *fathomv1.HealthReport, reason string, retry bool) bool {
	if p.deleted[report.UID] {
		return true
	}
	if p.mem.deferredWrites[report.UID] && !retry {
		return false
	}
	if !p.writes.take(0) {
		return false
	}
	err := p.r.Delete(p.ctx, report, client.Preconditions{UID: &report.UID, ResourceVersion: &report.ResourceVersion})
	if err != nil && !apierrors.IsNotFound(err) && !apierrors.IsConflict(err) {
		p.failures = append(p.failures, fmt.Errorf("delete HealthReport %s/%s: %w", report.Namespace, report.Name, err))
		p.mem.deferredWrites[report.UID] = true
		return false
	}
	delete(p.mem.deferredWrites, report.UID)
	p.deleted[report.UID] = true
	kind := report.Labels[fathomv1.LabelHealthReportSourceKind]
	p.count[kind]--
	if err == nil {
		if p.pruned[reason] == nil {
			p.pruned[reason] = map[string]int{}
		}
		p.pruned[reason][kind]++
		p.last = report
	}
	return true
}

// stampReport records when the report's check was found gone; a refused stamp
// is deferred.
func (p *retentionPass) stampReport(report *fathomv1.HealthReport, retry bool) {
	if p.mem.deferredWrites[report.UID] && !retry {
		return
	}
	if !p.writes.take(0) {
		return
	}
	wrote, retry, err := p.r.stamp(p.ctx, report, p.now)
	if err != nil {
		p.failures = append(p.failures, err)
		p.mem.deferredWrites[report.UID] = true
		return
	}
	delete(p.mem.deferredWrites, report.UID)
	p.stamped = p.stamped || wrote
	p.retrySoon = p.retrySoon || retry
}

// windowDue reports whether an orphan's window has run out.
func (p *retentionPass) windowDue(report *fathomv1.HealthReport) bool {
	if p.r.Window <= 0 {
		return true
	}
	at, ok := orphanedAt(report)
	return ok && p.r.Window-p.now.Sub(at) <= 0
}

func (p *retentionPass) needsStamp(report *fathomv1.HealthReport) bool {
	_, ok := orphanedAt(report)
	return p.r.Window > 0 && !ok
}

// goneSources lists the checks confirmed gone, in a fixed order.
func (p *retentionPass) goneSources() []*sourceInfo {
	var out []*sourceInfo
	for _, s := range p.sources {
		if s.state == sourceGone {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].src.key() < out[j].src.key() })
	return out
}

// expire deletes confirmed orphans whose window has run out.
func (p *retentionPass) expire() {
	for _, s := range p.goneSources() {
		for _, report := range s.reports {
			if !p.deleted[report.UID] && p.windowDue(report) {
				p.remove(report, pruneReasonWindow, false)
			}
		}
	}
}

// stampOrphans stamps confirmed orphans not yet stamped.
func (p *retentionPass) stampOrphans() {
	for _, s := range p.goneSources() {
		for _, report := range s.reports {
			if !p.deleted[report.UID] && p.needsStamp(report) {
				p.stampReport(report, false)
			}
		}
	}
}

// capVictim reports whether the cap may take report now: its kind is over the
// cap, the report is spared by nothing, and its check is settled (gone, or
// alive with its status re-read uncached so the report it names now is
// spared too). A check that cannot be settled keeps all of its reports.
//
// No read is spent on a report the cached view already spares: the name a
// check's cached status gives, and a check's newest report while the cache
// finds the check alive (an uncached read could only confirm the check lives,
// which spares it all the same). Otherwise those reads would succeed, delete
// nothing, and repeat in the same order every pass, ahead of a victim further
// on that a read would free.
func (p *retentionPass) capVictim(report *fathomv1.HealthReport) bool {
	if p.r.CapPerKind <= 0 || p.deleted[report.UID] || p.protected[report.Name] {
		return false
	}
	if p.count[report.Labels[fathomv1.LabelHealthReportSourceKind]] <= p.r.CapPerKind {
		return false
	}
	s := p.sourceFor[report.UID]
	if s.newest[report.Name] && (s.state == sourceCachedLive || s.state == sourceLive) {
		return false
	}
	if !p.resolve(s, false, 0) || p.protected[report.Name] {
		return false
	}
	return s.state == sourceGone || !s.newest[report.Name]
}

// capKinds keeps every kind under the cap, oldest first, live and orphaned
// alike, skipping deferred reports: a refused report still counts towards its
// kind's excess, so a deletable newer one goes in its place.
func (p *retentionPass) capKinds() {
	if p.r.CapPerKind <= 0 {
		return
	}
	byKind := map[string][]*fathomv1.HealthReport{}
	for _, s := range p.sources {
		for _, report := range s.reports {
			if !p.deleted[report.UID] {
				byKind[s.src.kind] = append(byKind[s.src.kind], report)
			}
		}
	}
	kinds := make([]string, 0, len(byKind))
	for kind := range byKind {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	for _, kind := range kinds {
		reports := byKind[kind]
		sort.Slice(reports, func(i, j int) bool { return olderHealthReport(reports[i], reports[j], "") })
		for _, report := range reports {
			if p.count[kind] <= p.r.CapPerKind {
				break
			}
			if p.writes.left == 0 {
				// No write left to act on a re-read status: spend no reads.
				p.writes.short = true
				return
			}
			if p.mem.deferredWrites[report.UID] {
				continue
			}
			if p.capVictim(report) {
				p.remove(report, pruneReasonCap, false)
			}
		}
	}
}

// retryWrites retries deferred deletes and stamps, at most limit of them, in
// rotation by report name from where the last retry stopped. Each report gets
// whatever it is due now; one due nothing any more is forgotten, and one whose
// check cannot be settled this pass stays deferred.
func (p *retentionPass) retryWrites(limit int) {
	byName := map[string]*fathomv1.HealthReport{}
	var names []string
	for _, s := range p.sources {
		for _, report := range s.reports {
			if p.mem.deferredWrites[report.UID] && !p.deleted[report.UID] {
				byName[report.Name] = report
				names = append(names, report.Name)
			}
		}
	}
	from := p.mem.writesFrom
	p.mem.writesFrom = ""
	spent := 0
	for _, name := range rotate(names, from) {
		if spent == limit || p.writes.left == 0 {
			// Out of writes (or of the retry share): resume here.
			p.writes.short = p.writes.short || p.writes.left == 0
			p.mem.writesFrom = name
			return
		}
		report := byName[name]
		s := p.sourceFor[report.UID]
		before := p.writes.left
		switch {
		case s.state == sourceGone && p.windowDue(report):
			p.remove(report, pruneReasonWindow, true)
		case p.capVictim(report):
			p.remove(report, pruneReasonCap, true)
		case s.state == sourceGone && p.needsStamp(report):
			p.stampReport(report, true)
		case s.state != sourcePending && s.state != sourceUnsure:
			// Due nothing now: a live check's report is due only the cap, and
			// a stamped orphan only its window.
			delete(p.mem.deferredWrites, report.UID)
		}
		spent += before - p.writes.left
	}
}

// remember keeps the deferrals that still mean something for the next pass:
// reads of checks still unsettled, writes of reports still standing.
func (p *retentionPass) remember() {
	for k := range p.mem.deferredReads {
		if s := p.sources[k]; s == nil || s.state == sourceGone || s.state == sourceLive {
			delete(p.mem.deferredReads, k)
		}
	}
	for uid := range p.mem.deferredWrites {
		if p.sourceFor[uid] == nil || p.deleted[uid] {
			delete(p.mem.deferredWrites, uid)
		}
	}
	// A confirmation is kept while some report of that check remains.
	for k := range p.mem.confirmedGone {
		s := p.sources[k]
		if s == nil || !slices.ContainsFunc(s.reports, func(r *fathomv1.HealthReport) bool { return !p.deleted[r.UID] }) {
			delete(p.mem.confirmedGone, k)
		}
	}
	p.r.saveMemory(p.namespace, p.mem)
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
// extend retention. A Conflict means the report changed since it was read:
// perhaps it was stamped, perhaps only an unrelated field changed. It is not
// a failure, but nothing is known about the stamp either, so the pass claims
// none and asks for a prompt retry, which reads the report fresh.
//
// It reports whether this call wrote the stamp, and whether a Conflict asks
// for that retry. The listed report is updated in memory only when the stamp
// was written, so the pass never schedules against a stamp that may not exist.
func (r *HealthReportRetentionReconciler) stamp(ctx context.Context, report *fathomv1.HealthReport, now time.Time) (wrote, retry bool, err error) {
	patched := report.DeepCopy()
	patch := client.MergeFromWithOptions(report.DeepCopy(), client.MergeFromWithOptimisticLock{})
	if patched.Annotations == nil {
		patched.Annotations = map[string]string{}
	}
	patched.Annotations[fathomv1.AnnotationHealthReportSourceDeletedAt] = now.UTC().Format(time.RFC3339)
	err = r.Patch(ctx, patched, patch)
	switch {
	case err == nil:
		report.Annotations = patched.Annotations
		return true, false, nil
	case apierrors.IsConflict(err):
		return false, true, nil
	case apierrors.IsNotFound(err):
		return false, false, nil
	}
	return false, false, fmt.Errorf("stamp HealthReport %s/%s: %w", report.Namespace, report.Name, err)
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
// for; sourceMatches resolves exactly these.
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
