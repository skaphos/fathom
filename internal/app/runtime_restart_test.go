/*
SPDX-FileCopyrightText: 2027 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	fathomv1alpha1 "github.com/skaphos/fathom/api/v1alpha1"
	execution "github.com/skaphos/fathom/internal/adapter/runtime"
	limits "github.com/skaphos/fathom/pkg/addondefinition"
)

const (
	restartNamespace = "fathom-restart"
	restartAddon     = "restart-addon"
	restartReader    = "restart-reader"
	restartToken     = "queued-before-restart"

	// The first operator never releases its Lease, so the second waits out the
	// default 15s lease. Queued work can then wait one missing-input poll when
	// the pool wakes before dispatch opens (skaphos/fathom#461). The rest is
	// room for a slow machine.
	restartTakeover = 15*time.Second + limits.MissingInputPoll + limits.MaxRunDuration + 30*time.Second
)

// takeoverGraceManager sets the runtime session's takeover grace as the wiring
// registers it. Dispatch opens only after the grace, so a long one holds queued
// work and a short one saves the second operator the production 30 seconds.
type takeoverGraceManager struct {
	ctrl.Manager
	grace   time.Duration
	session *RuntimeLeadership
	pool    *runtimeWorkerPool
}

func (m *takeoverGraceManager) Add(r manager.Runnable) error {
	switch runnable := r.(type) {
	case *RuntimeLeadership:
		runnable.grace = m.grace
		m.session = runnable
	case *runtimeWorkerPool:
		m.pool = runnable
	}
	return m.Manager.Add(r)
}

// runningOperator is one real Run against the test API server.
type runningOperator struct {
	*takeoverGraceManager
	cancel context.CancelFunc
	done   chan error
}

// stop ends the operator and waits for Run to return. It is safe to repeat.
func (o *runningOperator) stop(t *testing.T) {
	t.Helper()
	o.cancel()
	select {
	case err, running := <-o.done:
		if running && err != nil {
			t.Errorf("Run: %v", err)
		}
	case <-time.After(time.Minute):
		t.Error("the operator did not stop")
	}
}

func startOperator(t *testing.T, cfg *rest.Config, grace time.Duration) *runningOperator {
	t.Helper()
	opts := eligibleRuntimeOptions()
	opts.Namespace = restartNamespace
	opts.Metrics.BindAddress = "0"
	opts.HealthProbeBindAddress = "0"

	built := make(chan *takeoverGraceManager, 1)
	original := managerFactory
	managerFactory = func(cfg *rest.Config, mgrOpts ctrl.Options) (ctrl.Manager, error) {
		// Controller names are unique per process and Run has run before.
		mgrOpts.Controller.SkipNameValidation = ptr.To(true)
		mgr, err := ctrl.NewManager(cfg, mgrOpts)
		if err != nil {
			return nil, err
		}
		wrapped := &takeoverGraceManager{Manager: mgr, grace: grace}
		built <- wrapped
		return wrapped, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	operator := &runningOperator{cancel: cancel, done: make(chan error, 1)}
	go func() {
		defer close(operator.done)
		operator.done <- Run(ctx, cfg, opts, nil)
	}()
	t.Cleanup(func() { operator.stop(t) })

	select {
	case operator.takeoverGraceManager = <-built:
	case <-time.After(30 * time.Second):
		t.Error("Run never built a manager")
	}
	managerFactory = original
	if t.Failed() {
		t.FailNow()
	}
	return operator
}

// countEvaluations puts a proxy in front of the API server and counts the reads
// of the definition's target made as the delegated reader. One evaluation makes
// exactly one, and nothing else makes any.
func countEvaluations(t *testing.T, cfg *rest.Config) (*rest.Config, *atomic.Int32) {
	t.Helper()
	target, err := url.Parse(cfg.Host)
	if err != nil {
		t.Fatalf("parse the API server address %q: %v", cfg.Host, err)
	}
	transport, err := rest.TransportFor(cfg)
	if err != nil {
		t.Fatalf("build the API server transport: %v", err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Transport = transport
	proxy.FlushInterval = -1 // watches stream

	var evaluations atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/deployments/"+restartAddon) &&
			r.Header.Get("Impersonate-User") == "system:serviceaccount:"+restartNamespace+":"+restartReader {
			evaluations.Add(1)
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		server.CloseClientConnections()
		server.Close()
	})
	return &rest.Config{Host: server.URL}, &evaluations
}

// createQueuedCheck stores an authorized definition and a check that passed a
// moment ago, so that after the first reconcile the run-now token is the only
// reason to run it again.
func createQueuedCheck(t *testing.T, live client.Client) types.NamespacedName {
	t.Helper()
	create := func(obj client.Object) {
		t.Helper()
		if err := live.Create(t.Context(), obj); err != nil {
			t.Fatalf("create %T: %v", obj, err)
		}
		t.Cleanup(func() { _ = live.Delete(context.Background(), obj) })
	}
	meta := metav1.ObjectMeta{Name: restartAddon, Namespace: restartNamespace}

	// Kept, because nothing finishes deleting a namespace here and -count=N reuses it.
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: restartNamespace}}
	if err := live.Create(t.Context(), namespace); err != nil && !apierrors.IsAlreadyExists(err) {
		t.Fatalf("create the operator namespace: %v", err)
	}
	account := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: restartReader, Namespace: restartNamespace}}
	create(account)
	create(&rbacv1.Role{ObjectMeta: meta, Rules: []rbacv1.PolicyRule{{
		APIGroups: []string{"apps"}, Resources: []string{"deployments"}, Verbs: []string{"get"},
	}}})
	create(&rbacv1.RoleBinding{
		ObjectMeta: meta,
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: restartAddon},
		Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: restartReader, Namespace: restartNamespace}},
	})
	definition := &fathomv1alpha1.AddonDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: restartAddon},
		Spec: fathomv1alpha1.AddonDefinitionSpec{
			AddonType: restartAddon, AdapterVersion: "1.0.0", SemanticsVersion: 1,
			Families: []fathomv1alpha1.DefinitionFamily{{
				Name: "health", DefaultEnabled: true,
				Checks: []fathomv1alpha1.DefinitionCheck{{
					// The Deployment does not exist, so a real run reports Fail
					// and cannot be mistaken for the seeded Pass.
					Name: "workload", Kind: "Workload",
					Workload: &fathomv1alpha1.DefinitionWorkload{
						Target: fathomv1alpha1.DefinitionTarget{
							Scope: "Namespaced", Namespaces: []fathomv1alpha1.DefinitionDNSLabel{restartNamespace},
						},
						Kind: "Deployment", DefaultName: restartAddon,
					},
				}},
			}},
		},
	}
	create(definition)
	create(&fathomv1alpha1.AddonDefinitionBinding{
		ObjectMeta: meta,
		Spec: fathomv1alpha1.AddonDefinitionBindingSpec{
			DefinitionRef:     fathomv1alpha1.DefinitionReference{Name: restartAddon, UID: string(definition.UID)},
			ServiceAccountRef: fathomv1alpha1.DefinitionObjectReference{Name: restartReader, UID: string(account.UID)},
			Enabled:           true,
			TargetScope:       fathomv1alpha1.DefinitionBindingScope{Namespaces: []fathomv1alpha1.DefinitionDNSLabel{restartNamespace}},
		},
	})

	check := &fathomv1.AddonCheck{ObjectMeta: meta, Spec: fathomv1.AddonCheckSpec{
		AddonType: restartAddon, Interval: &metav1.Duration{Duration: time.Hour},
	}}
	check.Annotations = map[string]string{fathomv1.AnnotationRunNow: restartToken}
	create(check)
	now := metav1.Now()
	check.Status.LastResult = string(fathomv1.HealthReportResultPass)
	check.Status.LastRunTime = &now
	apiMeta.SetStatusCondition(&check.Status.Conditions, metav1.Condition{
		Type: "Ready", Status: metav1.ConditionTrue, Reason: "RunCompleted", ObservedGeneration: check.Generation,
	})
	if err := live.Status().Update(t.Context(), check); err != nil {
		t.Fatalf("seed the previous verdict: %v", err)
	}
	return client.ObjectKeyFromObject(check)
}

// An on-demand request that is queued when the operator stops lives only in the
// check's annotation. The next leader must find it through its own startup, run
// it once, and record it with that run's verdict (#443).
//
// Both operators are the real Run with leader election and runtime loading. The
// first holds the run by never leaving its takeover grace, so dispatch cannot
// open before it is stopped.
func TestRunCompletesARuntimeRequestQueuedBeforeARestart(t *testing.T) {
	if envtestCfg == nil {
		t.Skip("envtest unavailable; run via `task test` for full coverage")
	}
	writeManagerToken(t, "system:serviceaccount:"+restartNamespace+":"+testManagerServiceAccount)
	scheme, err := NewScheme()
	if err != nil {
		t.Fatalf("NewScheme: %v", err)
	}
	live, err := client.New(envtestCfg, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatalf("build a direct client: %v", err)
	}
	key := createQueuedCheck(t, live)
	cfg, evaluations := countEvaluations(t, envtestCfg)

	status := func() fathomv1.AddonCheckStatus {
		t.Helper()
		var check fathomv1.AddonCheck
		if err := live.Get(t.Context(), key, &check); err != nil {
			t.Fatalf("read the check: %v", err)
		}
		return check.Status
	}
	eventually := func(what string, timeout time.Duration, done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(timeout); !done(); time.Sleep(100 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out after %s waiting for %s; status: %+v", timeout, what, status())
			}
		}
	}

	first := startOperator(t, cfg, time.Hour)
	// The reconcile that queues the run also stores the observed generation.
	eventually("the first operator to reconcile the check", time.Minute, func() bool { return status().ObservedGeneration != 0 })
	first.stop(t)

	if admission, _ := first.pool.scheduler.Next(time.Now()); admission == nil ||
		admission.Work() != (execution.Work{Definition: restartAddon, Check: key}) {
		t.Fatalf("the first operator stopped without the run in its queue: %+v", admission)
	}
	if got := status(); got.LastRunTrigger != "" || got.LastResult != string(fathomv1.HealthReportResultPass) || evaluations.Load() != 0 {
		t.Fatalf("after the first operator: lastRunTrigger = %q, lastResult = %q, %d evaluations; want the request pending and nothing run",
			got.LastRunTrigger, got.LastResult, evaluations.Load())
	}

	second := startOperator(t, cfg, time.Millisecond)
	eventually("the second operator to complete the request", restartTakeover, func() bool { return status().LastRunTrigger != "" })

	got := status()
	if got.LastRunTrigger != restartToken || got.LastResult != string(fathomv1.HealthReportResultFail) {
		t.Fatalf("lastRunTrigger = %q, lastResult = %q, want %q with the new run's Fail", got.LastRunTrigger, got.LastResult, restartToken)
	}
	evidence := got.LastSuccessfulEvaluation
	if evidence == nil || evidence.Authority.LeaderEpoch == nil ||
		evidence.Authority.LeaderEpoch.HolderIdentity != second.session.Identity() {
		t.Fatalf("the verdict is not attributed to the second operator: %+v", evidence)
	}
	// Long enough for a wake queued during the run to be admitted.
	time.Sleep(3 * time.Second)
	second.stop(t)
	if n := evaluations.Load(); n != 1 {
		t.Fatalf("one request was evaluated %d times, want once", n)
	}
}
