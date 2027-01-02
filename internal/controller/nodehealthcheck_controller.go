/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/go-logr/logr"
	fathomv1 "github.com/skaphos/fathom/api/v1"
	"github.com/skaphos/fathom/internal/metrics"
	"github.com/skaphos/fathom/internal/nodecert"
	"github.com/skaphos/fathom/internal/nodehealth"
)

const (
	nodeHealthKind = nodehealth.KindNodeHealthCheck

	nodeHealthConditionAccepted   = checkConditionAccepted
	nodeHealthConditionAgentReady = nodeCertConditionAgentReady
	nodeHealthConditionReady      = checkConditionReady
	nodeHealthConditionCoverage   = nodeCertConditionCoverage
	nodeHealthConditionAuthentic  = nodeCertConditionAuthentic
	// nodeHealthConditionPrivileged makes the elevated posture a spec buys
	// visible on the object: KubeletHealthz puts the agent on the host network
	// and ContainerRuntime runs it as root. A reader should never have to
	// derive that from the DaemonSet (#206).
	nodeHealthConditionPrivileged = "AgentPrivileged"

	// conditionReasonItemsRejected marks a spec carrying an item the operator's
	// allowlist refuses — never silently filtered (see rejectedNodeHealthItems).
	conditionReasonItemsRejected       = "ItemsRejected"
	conditionReasonReportsNotCollected = "ReportsNotCollected"
)

// NodeHealthCheckReconciler reconciles a NodeHealthCheck object. It manages a
// node-agent DaemonSet (one pod per selected node) running in health mode,
// merges the per-node report ConfigMaps those agents publish with the node
// conditions it reads itself, rolls the result into a single HealthReport,
// and mirrors the aggregate into Status (#206).
//
// It is written against the corrected node-scoped shape from the v0.5.0
// adversarial review rather than a copy of the certificate controller: every
// ensure-failure path persists status (COR-2), an incomplete window freezes
// the verdict (COR-3), completeness is per node identity (COR-4), and report
// authenticity is bound to the writing identity (SEC-1). Report freshness
// follows the agent's capped cadence, not the roll-up interval (#270).
type NodeHealthCheckReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// NodeAgentImage is the dedicated node-agent container image
	// (cmd/node-agent), run here in --mode health.
	NodeAgentImage string

	// NodeAgentRoleName identifies the legacy shared ClusterRole whose existing
	// per-check bindings are drained during migration. Defaults to
	// defaultNodeAgentRoleName.
	NodeAgentRoleName string

	// APIReader reads Node objects (for NodeCondition items) and the agent pods
	// (for coverage). It MUST be an uncached reader. Nodes are read one at a
	// time, only for the nodes agent pods actually landed on, so the operator
	// never starts a cluster-wide Node informer and a `get` grant is the whole
	// surface. Pods are deliberately absent from the manager's informer cache
	// (scopedCacheOptions, #164): a single cached Pod List would start an
	// unfiltered cluster-wide Pod informer and pull every pod into operator
	// memory. Nil falls back to Client, which is only appropriate in tests
	// with an uncached client.
	APIReader client.Reader

	// Tracer creates the per-Reconcile span. Optional; a nil Tracer falls back
	// to the global provider (a no-op unless tracing is enabled).
	Tracer trace.Tracer

	// Recorder emits the Kubernetes Events contract on NodeHealthCheck
	// resources. Optional: nil disables event recording.
	Recorder events.EventRecorder

	// Clock is the reconciler's notion of now for freshness and liveness.
	// Nil means time.Now; tests advance it to age reports out, since a report's
	// observation time is the API server's write time, which a test cannot
	// backdate.
	Clock func() time.Time
}

func (r *NodeHealthCheckReconciler) now() time.Time {
	if r.Clock != nil {
		return r.Clock()
	}
	return time.Now()
}

// +kubebuilder:rbac:groups=fathom.skaphos.io,resources=nodehealthchecks,verbs=get;list;watch
// +kubebuilder:rbac:groups=fathom.skaphos.io,resources=nodehealthchecks/status,verbs=update
// The operator creates dependents whose controller owner reference to the check
// sets blockOwnerDeletion. Clusters running the
// OwnerReferencesPermissionEnforcement admission plugin (OpenShift does) reject
// that without update on the owner's /finalizers, even though Fathom sets no
// finalizer.
// +kubebuilder:rbac:groups=fathom.skaphos.io,resources=nodehealthchecks/finalizers,verbs=update,roleName=manager-node-health-check
// +kubebuilder:rbac:groups=fathom.skaphos.io,resources=healthreports,verbs=create;get;list;watch;delete
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch
// The node-agent infrastructure grants below are identical to the
// NodeCertificateCheck controller's: both kinds provision the same object
// shapes, and controller-gen merges identical rules. They are repeated here
// so this kind's needs are declared where its code is, not inherited from a
// sibling that could be removed.
// +kubebuilder:rbac:groups=apps,resources=daemonsets,verbs=get;list;watch;create;update;delete,roleName=manager-node-health-check
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get;list;watch;create;update,roleName=manager-node-health-check
// Clusters running the OwnerReferencesPermissionEnforcement admission plugin let
// the operator set an owner on an existing report only if it may delete that
// report. This is a Role in the operator namespace: cluster-wide it would reach
// every ConfigMap.
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=delete,namespace=system,roleName=manager-node-health-check
// +kubebuilder:rbac:groups="",resources=serviceaccounts,verbs=get;list;watch;create;update,roleName=manager-node-health-check
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=roles;rolebindings,verbs=get;list;watch;create;update,roleName=manager-node-health-check
// +kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies,verbs=get;list;watch;create;update,roleName=manager-node-health-check
// +kubebuilder:rbac:groups="",resources=pods,verbs=list,roleName=manager-node-health-check
// +kubebuilder:rbac:groups=admissionregistration.k8s.io,resources=validatingadmissionpolicies;validatingadmissionpolicybindings,verbs=get;list;watch;create;update,roleName=manager-node-health-check
// NodeCondition items are graded from the Node object. The operator reads
// exactly the nodes its agent pods landed on, one Get each through an
// uncached reader — never a list, never a watch — so a compromised operator
// token cannot enumerate the fleet through this grant (compare #255). This is
// the only cluster-scoped read on nodes the operator holds.
// +kubebuilder:rbac:groups="",resources=nodes,verbs=get,roleName=manager-node-health-check

// Reconcile ensures the node-agent DaemonSet and its RBAC exist, merges the
// per-node report ConfigMaps with the node conditions, rolls them into a
// HealthReport, and mirrors the aggregate into Status.
func (r *NodeHealthCheckReconciler) Reconcile(ctx context.Context, req ctrl.Request) (result ctrl.Result, err error) {
	ctx, span := reconcilerTracer(r.Tracer).Start(ctx, "nodehealthcheck.reconcile", trace.WithAttributes(
		attribute.String("fathom.kind", nodeHealthKind),
		attribute.String("fathom.namespace", req.Namespace),
		attribute.String("fathom.name", req.Name),
	))
	defer func() { endReconcileSpan(span, err) }()

	start := time.Now()
	defer func() {
		outcome := "success"
		if err != nil {
			outcome = "error"
		}
		metrics.RecordReconcile(nodeHealthKind, outcome, time.Since(start))
	}()

	log := logf.FromContext(ctx).WithValues("namespacedName", req.NamespacedName)
	metrics.DeleteNodeHealthSeries(req.Namespace, req.Name)
	defer func() {
		if err != nil {
			metrics.DeleteNodeHealthSeries(req.Namespace, req.Name)
		}
	}()

	var check fathomv1.NodeHealthCheck
	if err := r.Get(ctx, req.NamespacedName, &check); err != nil {
		if apierrors.IsNotFound(err) {
			metrics.DeleteCheckSeries(nodeHealthKind, req.Namespace, req.Name)
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	before := check.Status.DeepCopy()
	defer func() {
		observeCheck(r.Recorder, &check, nodeHealthKind,
			fathomv1.HealthReportResult(before.LastResult), fathomv1.HealthReportResult(check.Status.LastResult),
			before.Conditions, check.Status.Conditions,
			// The staleness cadence published to monitoring (FathomCheckStale)
			// is the capped agent cadence, not spec.interval: a frozen verdict on
			// a 24h check must read as stale within minutes, not days.
			check.Status.LastRunTime, nodeHealthRequeueAfter(&check), err)
	}()
	check.Status.ObservedGeneration = check.Generation
	accepted := metav1.Condition{
		Type:               nodeHealthConditionAccepted,
		Status:             metav1.ConditionTrue,
		ObservedGeneration: check.Generation,
		Reason:             "SpecAccepted",
		Message:            "NodeHealthCheck specification has been accepted for reconciliation.",
	}
	if msgs := cadenceClampMessages(check.Spec.Interval, check.Spec.Timeout); len(msgs) > 0 {
		accepted.Reason = conditionReasonSpecClamped
		accepted.Message = strings.Join(msgs, "; ") + "."
	}
	setCondition(&check.Status.Conditions, accepted)

	items := resolveNodeHealthItems(&check)

	// An item the allowlist refuses (only possible for an object stored under
	// an older CRD) is a failed specification, not a filter: provisioning an
	// agent for the remainder — or for nothing, when every agent-side item is
	// refused — would report a vacuous verdict for a check that cannot measure
	// what it declares. The agent is revoked, not merely left alone: an agent
	// from the previous generation may hold the host network or root, and it
	// must not keep running under a specification the operator has refused
	// while status describes a different one. The last complete verdict is
	// retained, frozen, exactly as for any other incomplete window.
	if rejected := rejectedNodeHealthItems(&check); len(rejected) > 0 {
		message := fmt.Sprintf("Rejected %d item(s) the operator cannot run: %s.", len(rejected), strings.Join(rejected, ", "))
		r.setReportsNotCollected(&check)
		// The generation is rejected whether or not revocation succeeds, so
		// Accepted=False is written first: a failed Delete must never persist
		// Accepted=True for a refused spec.
		setCondition(&check.Status.Conditions, metav1.Condition{
			Type: nodeHealthConditionAccepted, Status: metav1.ConditionFalse, ObservedGeneration: check.Generation,
			Reason: conditionReasonItemsRejected, Message: message,
		})
		revoked := r.revokeAgent(ctx, &check)
		if err := withoutCollisions(revoked); err != nil {
			// The previous generation's agent — possibly host-network or root —
			// may still be running; say so rather than leave its old posture
			// advertised, and persist through failProvisioning (COR-2).
			setCondition(&check.Status.Conditions, metav1.Condition{
				Type: nodeHealthConditionPrivileged, Status: metav1.ConditionUnknown, ObservedGeneration: check.Generation,
				Reason: "AgentRevocationFailed", Message: "The specification was rejected but the previous generation's node-agent DaemonSet could not be removed and may still be running with its earlier privileges: " + err.Error(),
			})
			return r.failProvisioning(ctx, log, before, &check, "AgentRevocationFailed", err)
		}
		r.setReady(&check, metav1.ConditionFalse, conditionReasonItemsRejected, message)
		// An object of the agent's name that the check does not control was
		// not removed, so the messages name it instead of saying it is gone.
		withdrawn := "The specification was rejected; the node-agent DaemonSet has been removed and nothing is evaluated for this generation."
		notRunning := "No agent is running: the specification was rejected."
		if left := leftAlone(revoked); left != "" {
			withdrawn = "The specification was rejected and nothing is evaluated for this generation. " + left + "."
			notRunning = "No agent of this check is running: the specification was rejected. " + left + "."
		}
		r.invalidateAgentConditions(&check, conditionReasonItemsRejected, withdrawn)
		setCondition(&check.Status.Conditions, metav1.Condition{
			Type: nodeHealthConditionPrivileged, Status: metav1.ConditionFalse, ObservedGeneration: check.Generation,
			Reason: conditionReasonItemsRejected, Message: notRunning,
		})
		check.Status.DesiredNodes = 0
		check.Status.ReportingNodes = 0
		return r.finish(ctx, log, before, &check, nodeHealthRequeueAfter(&check))
	}

	// The privilege posture is a function of the spec alone, so it is current
	// for this generation before anything is provisioned — a provisioning
	// failure must never leave a previous generation's posture advertised.
	r.setAgentPrivileged(&check, items)

	authenticityEnforced, err := ensureReportAuthenticityPolicy(ctx, r.Client, log)
	if err != nil {
		setCondition(&check.Status.Conditions, metav1.Condition{
			Type:               nodeHealthConditionAuthentic,
			Status:             metav1.ConditionUnknown,
			ObservedGeneration: check.Generation,
			Reason:             reasonAuthenticityUnavailable,
			Message:            "Report authenticity enforcement is unavailable: " + err.Error(),
		})
		if revokeErr := withoutCollisions(r.revokeAgent(ctx, &check)); revokeErr != nil {
			return r.failProvisioning(ctx, log, before, &check, "AgentRevocationFailed", errors.Join(
				fmt.Errorf("report authenticity enforcement is unavailable: %w", err),
				revokeErr,
			))
		}
		return r.failProvisioning(ctx, log, before, &check, "AdmissionPolicyProvisioningFailed", err)
	}
	// A name the agent needs that is held by an object this check does not
	// control is a collision at whichever step meets it (#395).
	fail := func(reason string, cause error) (ctrl.Result, error) {
		if isNameCollision(cause) {
			return r.failNameCollision(ctx, log, before, &check, cause)
		}
		return r.failProvisioning(ctx, log, before, &check, reason, cause)
	}

	saName, err := r.ensureAgentRBAC(ctx, &check)
	// The one RBAC failure that does not stop the agent is reported when the
	// reconcile is otherwise done.
	undrained, err := splitUndrainedBinding(err)
	if err != nil {
		if isNameCollision(err) {
			return r.failNameCollision(ctx, log, before, &check, err)
		}
		if revokeErr := withoutCollisions(r.revokeAgent(ctx, &check)); revokeErr != nil {
			return r.failProvisioning(ctx, log, before, &check, "AgentRevocationFailed", errors.Join(
				fmt.Errorf("provision node-agent RBAC: %w", err),
				fmt.Errorf("revoke node-agent after RBAC provisioning failed: %w", revokeErr),
			))
		}
		return r.failProvisioning(ctx, log, before, &check, "RBACProvisioningFailed", err)
	}
	// Converge the NetworkPolicy before the DaemonSet so agent pods never start
	// with their liveness listener open cluster-wide (#153). For a
	// host-network agent the policy is inert — see setAgentPrivileged.
	if err := r.ensureAgentNetworkPolicy(ctx, &check, items); err != nil {
		return fail("NetworkPolicyProvisioningFailed", err)
	}
	ds, err := r.ensureDaemonSet(ctx, &check, saName, items)
	if err != nil {
		return fail("DaemonSetProvisioningFailed", err)
	}
	check.Status.DesiredNodes = ds.Status.DesiredNumberScheduled
	r.setAgentReady(&check, ds)

	reportNames, err := activeAgentReportNames(
		ctx,
		r.apiReader(),
		check.Namespace,
		nodeHealthAgentSelectorLabels(&check),
		ds,
		func(node string) string { return nodehealth.ReportConfigMapName(check.Name, node) },
	)
	if err != nil {
		r.invalidateAgentConditions(&check, "RBACProvisioningFailed", "The current agent fleet could not be read, so report permissions and coverage are unknown: "+err.Error())
		return r.failProvisioning(ctx, log, before, &check, "RBACProvisioningFailed", err)
	}
	if err := ensureScopedReportRBAC(ctx, r.apiReader(), r.Client, r.Scheme, &check, nodeHealthAgentLabels(&check), saName, reportNames); err != nil {
		if isNameCollision(err) {
			return r.failNameCollision(ctx, log, before, &check, err)
		}
		r.invalidateAgentConditions(&check, "RBACProvisioningFailed", "Report permissions could not be provisioned, so agent readiness and coverage are unknown: "+err.Error())
		return r.failProvisioning(ctx, log, before, &check, "RBACProvisioningFailed", err)
	}

	now := r.now()
	reports, rejections, err := r.collectNodeReports(ctx, log, &check, nodeHealthAgentItems(items), now, nodeHealthReportMaxAge(&check))
	if err != nil {
		r.setReportsNotCollected(&check)
		return r.failEvaluation(ctx, log, before, &check, "collect node reports", err)
	}
	check.Status.ReportingNodes = int32(len(reports))
	r.setReportsAuthentic(&check, rejections, authenticityEnforced)

	expected, err := r.expectedAgentNodes(ctx, &check, ds)
	if err != nil {
		return r.failEvaluation(ctx, log, before, &check, "discover nodes in scope", err)
	}

	evals, err := r.evaluateNodes(ctx, log, &check, reports, expected)
	if err != nil {
		return r.failEvaluation(ctx, log, before, &check, "evaluate node conditions", err)
	}
	observeNodeHealthReports(check.Namespace, check.Name, reports, expected)
	reported := nodeHealthNodeNameSet(evals)

	token, triggerPending := runTriggerDue(check.Annotations, check.Status.LastRunTrigger)

	// An incomplete window — a rollout, a node joining, an agent restart —
	// freezes the last known verdict instead of clearing it (COR-3). The
	// CoverageComplete condition carries the "this verdict is frozen" signal.
	complete := nodeCertReportsComplete(ds, expected, reported)
	if complete {
		// Only nodes currently in scope contribute to the verdict. A departed
		// node's still-fresh report is tolerated for coverage (it neither
		// completes nor blocks it) but must not shape the verdict, summary,
		// nodeResults, or HealthReport of a fleet it has left.
		inScope := nodeHealthEvaluationsInScope(evals, expected)
		aggregate := aggregateNodeHealth(inScope)
		// The liveness refresh (status.lastRunTime) is throttled to the agent
		// cadence, the same cadence published as the check's interval to
		// monitoring and to the HealthCheck wrapper. Throttling it to
		// spec.interval made a continuously healthy daily check look stale five
		// minutes after every refresh. HealthReports are still transition-only.
		if err := r.rollup(ctx, log, &check, inScope, aggregate, nodeHealthRequeueAfter(&check)); err != nil {
			return r.failEvaluation(ctx, log, before, &check, "persist HealthReport roll-up", err)
		}
	}
	r.setCoverage(&check, ds, expected, reported, complete)

	if triggerPending {
		consumeNodeHealthRunTrigger(&check, before, ds, expected, reports, token, now)
	}

	r.setReadyFromState(&check, ds, expected, reported)
	// Requeue on the agent cadence, not the roll-up interval. Freshness is
	// bounded by the capped agent cadence, and a silently dead agent — one that
	// stopped publishing, or cannot write its ConfigMap — raises no watch
	// event, so only a timely requeue lets the stale-report window be seen.
	// The roll-up transition cadence stays at interval inside rollup.
	result, err = r.finish(ctx, log, before, &check, nodeHealthRequeueAfter(&check))
	if err == nil && undrained != nil {
		return ctrl.Result{}, undrained
	}
	return result, err
}

func observeNodeHealthReports(namespace, check string, reports []nodehealth.NodeReport, expected map[string]struct{}) {
	for _, report := range reports {
		if _, ok := expected[report.Node]; ok {
			metrics.ObserveNodeHealthReport(namespace, check, report)
		}
	}
}

func (r *NodeHealthCheckReconciler) roleName() string {
	if r.NodeAgentRoleName == "" {
		return defaultNodeAgentRoleName
	}
	return r.NodeAgentRoleName
}

func (r *NodeHealthCheckReconciler) apiReader() client.Reader {
	if r.APIReader != nil {
		return r.APIReader
	}
	return r.Client
}

// nodeHealthTemplateToken is the run-now token the agent template carries: the
// annotation when set (a new one rolls the agents), otherwise the last
// consumed token so removing the annotation is not itself a template change.
func nodeHealthTemplateToken(check *fathomv1.NodeHealthCheck) string {
	if token, _ := runTriggerDue(check.Annotations, check.Status.LastRunTrigger); token != "" {
		return token
	}
	return check.Status.LastRunTrigger
}

// consumeNodeHealthRunTrigger completes a pending on-demand run once every
// node in scope has a fresh report carrying the token — the same per-node-
// identity rule as the routine roll-up, so a departed node cannot complete a
// trigger on a live node's behalf. LastRunTime is refreshed when the rollup did
// not already move it, so a waiter sees a run time at or after its request
// even when the aggregate was unchanged.
func consumeNodeHealthRunTrigger(check *fathomv1.NodeHealthCheck, before *fathomv1.NodeHealthCheckStatus, ds *appsv1.DaemonSet, expected map[string]struct{}, reports []nodehealth.NodeReport, token string, now time.Time) {
	if !nodeCertReportsComplete(ds, expected, nodeHealthTriggeredNodeSet(reports, token)) {
		return
	}
	check.Status.LastRunTrigger = token
	moved := check.Status.LastRunTime != nil &&
		(before.LastRunTime == nil || check.Status.LastRunTime.After(before.LastRunTime.Time))
	if !moved {
		refreshed := metav1.NewTime(now)
		check.Status.LastRunTime = &refreshed
	}
}

// finish persists Status if it changed and requeues after interval.
func (r *NodeHealthCheckReconciler) finish(ctx context.Context, log logr.Logger, before *fathomv1.NodeHealthCheckStatus, check *fathomv1.NodeHealthCheck, interval time.Duration) (ctrl.Result, error) {
	if !equality.Semantic.DeepEqual(before, &check.Status) {
		if err := r.Status().Update(ctx, check); err != nil {
			return ctrl.Result{}, err
		}
		log.V(1).Info("updated NodeHealthCheck status")
	}
	return ctrl.Result{RequeueAfter: interval}, nil
}

// failProvisioning records a provisioning failure on Ready and persists it
// before returning the error (COR-2): a check whose provisioning has been
// failing for days must not keep advertising the Ready=True/Pass it last
// succeeded with. The verdict itself is not cleared — provisioning failing says
// nothing about what the last complete evaluation found.
func (r *NodeHealthCheckReconciler) failProvisioning(ctx context.Context, log logr.Logger, before *fathomv1.NodeHealthCheckStatus, check *fathomv1.NodeHealthCheck, reason string, cause error) (ctrl.Result, error) {
	authentic := apiMeta.FindStatusCondition(check.Status.Conditions, nodeHealthConditionAuthentic)
	preserveAuthenticityFailure := reason == "AdmissionPolicyProvisioningFailed" || reason == "AgentRevocationFailed"
	if !preserveAuthenticityFailure || authentic == nil || authentic.ObservedGeneration != check.Generation || authentic.Reason != reasonAuthenticityUnavailable {
		r.setReportsNotCollected(check)
	}
	r.setReady(check, metav1.ConditionFalse, reason, cause.Error())
	agentMessage := "Provisioning failed for this generation; the agent's state and coverage are unknown: " + cause.Error()
	if reason == conditionReasonNameCollision {
		// The agent's state is known here: it was withdrawn. Both node-scoped
		// kinds carry the collision text alone.
		agentMessage = cause.Error()
	}
	r.invalidateAgentConditions(check, reason, agentMessage)
	if !equality.Semantic.DeepEqual(before, &check.Status) {
		if err := r.Status().Update(ctx, check); err != nil {
			log.Error(err, "failed to persist NodeHealthCheck status after provisioning failure", "reason", reason)
		}
	}
	return ctrl.Result{}, cause
}

// setReportsNotCollected prevents an earlier generation's authenticity result
// from being advertised when reconciliation stops before report collection.
func (r *NodeHealthCheckReconciler) setReportsNotCollected(check *fathomv1.NodeHealthCheck) {
	setCondition(&check.Status.Conditions, metav1.Condition{
		Type:               nodeHealthConditionAuthentic,
		Status:             metav1.ConditionUnknown,
		ObservedGeneration: check.Generation,
		Reason:             conditionReasonReportsNotCollected,
		Message:            "Node reports have not been collected for this generation.",
	})
}

// failEvaluation persists that the current evaluation is unavailable while
// retaining the last complete roll-up. AgentReady is left alone because a
// report, pod, Node, or HealthReport API error says nothing about whether the
// already-provisioned DaemonSet is healthy.
func (r *NodeHealthCheckReconciler) failEvaluation(ctx context.Context, log logr.Logger, before *fathomv1.NodeHealthCheckStatus, check *fathomv1.NodeHealthCheck, phase string, cause error) (ctrl.Result, error) {
	historical := before.DeepCopy()
	check.Status.LastRunTime = historical.LastRunTime
	check.Status.LastResult = historical.LastResult
	check.Status.Summary = historical.Summary
	check.Status.LastReportName = historical.LastReportName
	check.Status.NodeResults = historical.NodeResults

	message := fmt.Sprintf("Current evaluation is unavailable (%s): %v. The last complete verdict is retained.", phase, cause)
	r.setReady(check, metav1.ConditionFalse, "EvaluationFailed", message)
	setCondition(&check.Status.Conditions, metav1.Condition{
		Type:               nodeHealthConditionCoverage,
		Status:             metav1.ConditionUnknown,
		ObservedGeneration: check.Generation,
		Reason:             "EvaluationFailed",
		Message:            message,
	})
	if !equality.Semantic.DeepEqual(before, &check.Status) {
		if err := r.Status().Update(ctx, check); err != nil {
			// Preserve the evaluation error as the retry cause; the next reconcile
			// retries both the evaluation and this status write.
			log.Error(err, "failed to persist NodeHealthCheck status after evaluation failure", "phase", phase)
		}
	}
	return ctrl.Result{}, cause
}

// revokeAgent removes the node-agent DaemonSet for a specification the
// operator will not run. Clearing the per-check Role's rules and any legacy
// binding subjects revokes all report access. That cleanup and deleting the
// agent are both attempted, so failure of one does not prevent the other
// revocation step. The owner-referenced ServiceAccount, empty bindings and
// Role, and NetworkPolicy remain for later reconciliation.
func (r *NodeHealthCheckReconciler) revokeAgent(ctx context.Context, check *fathomv1.NodeHealthCheck) error {
	var revokeErrors []error
	if err := clearNodeAgentAccess(ctx, r.apiReader(), r.Client, check, nodeHealthAgentResourceName(check), r.roleName()); err != nil {
		revokeErrors = append(revokeErrors, fmt.Errorf("revoke node-agent API access: %w", err))
	}
	if err := deleteOwnedNodeAgentDaemonSet(ctx, r.apiReader(), r.Client, check, nodeHealthAgentResourceName(check)); err != nil {
		revokeErrors = append(revokeErrors, fmt.Errorf("remove node-agent DaemonSet: %w", err))
	}
	return errors.Join(revokeErrors...)
}

// failNameCollision handles a name the node-agent needs being held by an
// object this check does not control (#395). That object is not touched. What
// the check itself controls is withdrawn: its DaemonSet is deleted and its
// report access cleared. The condition names each object and what to do about
// it.
//
// A collision is not returned as an error. Nothing tells the operator when the
// other object goes, so the check is looked at again on a fixed, short period
// instead of an error backoff that grows with every attempt.
func (r *NodeHealthCheckReconciler) failNameCollision(ctx context.Context, log logr.Logger, before *fathomv1.NodeHealthCheckStatus, check *fathomv1.NodeHealthCheck, cause error) (ctrl.Result, error) {
	revokeErr := r.revokeAgent(ctx, check)
	if failed := withoutCollisions(revokeErr); failed != nil {
		// The failure first: it is the one to act on, and a long message is cut at
		// the end.
		return r.failProvisioning(ctx, log, before, check, "AgentRevocationFailed", errors.Join(
			fmt.Errorf("withdraw node-agent after a name collision: %w", failed),
			cause,
		))
	}
	collisions := collisionsIn(errors.Join(cause, revokeErr))
	logNameCollision(log, before.Conditions, collisions)
	// failProvisioning records and persists the condition; the error it hands
	// back is for backoff, which a collision does not use.
	_, _ = r.failProvisioning(ctx, log, before, check, conditionReasonNameCollision, collisions)
	return ctrl.Result{RequeueAfter: nodeAgentCollisionRecheck}, nil
}

// invalidateAgentConditions marks the conditions that describe a provisioned
// agent — AgentReady and CoverageComplete — False at the current generation.
// Without this, a provisioning failure on a new generation persisted
// Ready=False next to AgentReady=True/RolledOut and CoverageComplete=True left
// over from the previous generation, and no consumer checks a condition's
// observedGeneration, so the stale rows read as current.
func (r *NodeHealthCheckReconciler) invalidateAgentConditions(check *fathomv1.NodeHealthCheck, reason, message string) {
	for _, typ := range []string{nodeHealthConditionAgentReady, nodeHealthConditionCoverage} {
		setCondition(&check.Status.Conditions, metav1.Condition{
			Type: typ, Status: metav1.ConditionFalse, ObservedGeneration: check.Generation,
			Reason: reason, Message: message,
		})
	}
}

// ensureAgentRBAC provisions the agent's ServiceAccount and report-access
// names (see provisionNodeAgentRBAC) and returns the ServiceAccount name.
func (r *NodeHealthCheckReconciler) ensureAgentRBAC(ctx context.Context, check *fathomv1.NodeHealthCheck) (string, error) {
	name := nodeHealthAgentResourceName(check)
	err := provisionNodeAgentRBAC(ctx, r.apiReader(), r.Client, r.Scheme, check, name, nodeHealthAgentLabels(check), r.roleName())
	if _, fatal := splitUndrainedBinding(err); fatal != nil {
		return "", fatal
	}
	return name, err
}

// ensureAgentNetworkPolicy converges the per-check NetworkPolicy that isolates
// the agent pods (#153): metrics ingress only from namespaces labeled
// metrics=enabled, and egress limited to TCP ports 443 and 6443 with
// unrestricted destinations. It is created unconditionally so the surface is
// uniform; on a host-network agent it is inert, which the AgentPrivileged
// condition says out loud.
func (r *NodeHealthCheckReconciler) ensureAgentNetworkPolicy(ctx context.Context, check *fathomv1.NodeHealthCheck, items []nodehealth.Item) error {
	tcp := corev1.ProtocolTCP
	metricsPort := intstr.FromInt32(nodeHealthMetricsPort(check, items))
	apiServerPort := intstr.FromInt32(443)
	apiServerEndpointPort := intstr.FromInt32(6443)

	key := client.ObjectKey{Namespace: check.Namespace, Name: nodeHealthAgentResourceName(check)}
	_, err := ensureOwned(ctx, r.apiReader(), r.Client, r.Scheme, check, key, func(np *networkingv1.NetworkPolicy, _ bool) error {
		np.Labels = mergeLabels(np.Labels, nodeHealthAgentLabels(check))
		np.Spec = networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: nodeHealthAgentSelectorLabels(check)},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				From: []networkingv1.NetworkPolicyPeer{{
					NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
						metricsNamespaceLabelKey: metricsNamespaceLabelValue,
					}},
				}},
				Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: &metricsPort}},
			}},
			Egress: []networkingv1.NetworkPolicyEgressRule{{
				Ports: []networkingv1.NetworkPolicyPort{
					{Protocol: &tcp, Port: &apiServerPort},
					{Protocol: &tcp, Port: &apiServerEndpointPort},
				},
			}},
		}
		return nil
	})
	return err
}

// nodeHealthMetricsPort is the legacy-named port for the liveness listener:
// the shared container port normally, a per-check host port when the agent shares the
// node's network namespace.
func nodeHealthMetricsPort(check *fathomv1.NodeHealthCheck, items []nodehealth.Item) int32 {
	if nodeHealthNeedsHostNetwork(items) {
		return nodeHealthHostMetricsPort(check)
	}
	return metricsContainerPort
}

// ensureDaemonSet converges the node-agent DaemonSet to the desired spec and
// returns the live object (with Status) for rollout bookkeeping. The template
// is rewritten only when the controller's own computed intent changes (the
// stored spec hash), so server-side defaulting never reads as drift and
// churns the agents into a perpetual rolling restart (#143 / SKA-589).
func (r *NodeHealthCheckReconciler) ensureDaemonSet(ctx context.Context, check *fathomv1.NodeHealthCheck, saName string, items []nodehealth.Item) (*appsv1.DaemonSet, error) {
	name := nodeHealthAgentResourceName(check)
	desired := r.desiredDaemonSet(check, saName, items)
	desiredHash := nodeAgentSpecHash(desired)

	key := types.NamespacedName{Namespace: check.Namespace, Name: name}
	ds, err := ensureOwned(ctx, r.apiReader(), r.Client, r.Scheme, check, key, func(ds *appsv1.DaemonSet, creating bool) error {
		ds.Labels = mergeLabels(ds.Labels, desired.Labels)
		if creating {
			// Selector is immutable: set it only on create.
			ds.Spec.Selector = desired.Spec.Selector
		}
		if nodeAgentTemplateNeedsWrite(ds.Annotations[nodeAgentSpecHashAnnotation], desiredHash) {
			ds.Spec.Template = desired.Spec.Template
			if desiredHash != "" {
				if ds.Annotations == nil {
					ds.Annotations = make(map[string]string, 1)
				}
				ds.Annotations[nodeAgentSpecHashAnnotation] = desiredHash
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := r.Get(ctx, key, ds); err != nil {
		return nil, err
	}
	return ds, nil
}

// desiredDaemonSet renders the agent pod template. The privilege each check
// type costs is granted only when an item of that type is present: hostPath
// mounts for the headroom paths, hostNetwork for KubeletHealthz, and the CRI
// socket plus root for ContainerRuntime. A spec with only headroom checks
// keeps exactly the hardened profile the certificate agent runs with.
func (r *NodeHealthCheckReconciler) desiredDaemonSet(check *fathomv1.NodeHealthCheck, saName string, items []nodehealth.Item) *appsv1.DaemonSet {
	labels := nodeHealthAgentLabels(check)
	agentItems := nodeHealthAgentItems(items)
	hostNetwork := nodeHealthNeedsHostNetwork(items)
	root := nodeHealthNeedsRoot(items)
	metricsPort := nodeHealthMetricsPort(check, items)

	var volumes []corev1.Volume
	var mounts []corev1.VolumeMount
	dirType := corev1.HostPathDirectory
	for i, dir := range nodehealth.MountDirs(agentItems) {
		volName := "host-" + strconv.Itoa(i)
		volumes = append(volumes, corev1.Volume{
			Name:         volName,
			VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: dir, Type: &dirType}},
		})
		mounts = append(mounts, corev1.VolumeMount{Name: volName, MountPath: dir, ReadOnly: true})
	}
	// hostPath type Socket: the kubelet refuses to start the pod when the
	// socket is absent, so a wrong socketPath surfaces as AgentReady=False and
	// incomplete coverage rather than as a verdict about a runtime that was
	// never reached.
	socketType := corev1.HostPathSocket
	mounted := make(map[string]struct{}, len(mounts))
	for _, m := range mounts {
		mounted[m.MountPath] = struct{}{}
	}
	for i, sock := range nodeHealthSocketPaths(agentItems) {
		// Admission rejects a headroom path equal to a socket; for an object
		// stored under an older CRD the socket mount is skipped rather than
		// producing a pod with two mounts at one path that the kubelet rejects.
		if _, dup := mounted[sock]; dup {
			continue
		}
		mounted[sock] = struct{}{}
		volName := "cri-" + strconv.Itoa(i)
		volumes = append(volumes, corev1.Volume{
			Name:         volName,
			VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: sock, Type: &socketType}},
		})
		mounts = append(mounts, corev1.VolumeMount{Name: volName, MountPath: sock, ReadOnly: true})
	}

	args := []string{
		"--mode", "health",
		"--check-name", check.Name,
		"--check-namespace", check.Namespace,
		"--checks", joinNodeHealthArgs(agentItems),
		"--interval", nodeHealthAgentInterval(check).String(),
		"--timeout", nodeHealthAgentTimeout(check).String(),
		"--metrics-bind-address", ":" + strconv.Itoa(int(metricsPort)),
	}
	if hostNetwork {
		// On the host network the liveness port is a host port: a collision must
		// crash the agent (AgentReady=False) rather than be tolerated.
		args = append(args, "--fatal-metrics-bind")
	}

	env := []corev1.EnvVar{{
		Name:      "NODE_NAME",
		ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "spec.nodeName"}},
	}}
	var templateAnnotations map[string]string
	if token := nodeHealthTemplateToken(check); token != "" {
		templateAnnotations = map[string]string{fathomv1.AnnotationRunNow: token}
		env = append(env, corev1.EnvVar{
			Name: nodecert.EnvRunTrigger,
			ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{
				APIVersion: "v1",
				FieldPath:  "metadata.annotations['" + fathomv1.AnnotationRunNow + "']",
			}},
		})
	}

	runAsNonRoot := !root
	runAsUser := int64(65532)
	if root {
		runAsUser = 0
	}
	allowPrivilegeEscalation := false
	readOnlyRootFilesystem := true
	automount := true
	graceperiod := int64(30)
	seccomp := corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}
	dnsPolicy := corev1.DNSClusterFirst
	if hostNetwork {
		dnsPolicy = corev1.DNSClusterFirstWithHostNet
	}

	return &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{Name: nodeHealthAgentResourceName(check), Namespace: check.Namespace, Labels: labels},
		Spec: appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{MatchLabels: nodeHealthAgentSelectorLabels(check)},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels, Annotations: templateAnnotations},
				Spec: corev1.PodSpec{
					ServiceAccountName:            saName,
					AutomountServiceAccountToken:  &automount,
					NodeSelector:                  copyStringMap(check.Spec.NodeSelector),
					Tolerations:                   resolveNodeHealthTolerations(check),
					HostNetwork:                   hostNetwork,
					RestartPolicy:                 corev1.RestartPolicyAlways,
					DNSPolicy:                     dnsPolicy,
					SchedulerName:                 corev1.DefaultSchedulerName,
					TerminationGracePeriodSeconds: &graceperiod,
					SecurityContext:               &corev1.PodSecurityContext{RunAsNonRoot: &runAsNonRoot, RunAsUser: &runAsUser, SeccompProfile: &seccomp},
					Volumes:                       volumes,
					Containers: []corev1.Container{{
						Name:            "node-agent",
						Image:           r.NodeAgentImage,
						ImagePullPolicy: corev1.PullIfNotPresent,
						Command:         []string{"/node-agent"},
						Args:            args,
						Env:             env,
						Ports:           []corev1.ContainerPort{{Name: "metrics", ContainerPort: metricsPort, Protocol: corev1.ProtocolTCP}},
						// The agent answers /healthz from its own progress: a pass that
						// never returns (statfs wedged on a hung mount) makes it 503 once
						// overdue, and the kubelet restarts the container. The probe execs
						// the agent binary against loopback rather than using an HTTP
						// probe from the kubelet: the per-check NetworkPolicy admits
						// ingress only from metrics-labelled namespaces, and an enforcing
						// CNI would deny a kubelet-originated probe and restart healthy
						// agents. Loopback inside the pod's own network namespace is not
						// policed.
						LivenessProbe: &corev1.Probe{
							ProbeHandler:        corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"/node-agent", "--probe-healthz", "http://127.0.0.1:" + strconv.Itoa(int(metricsPort)) + "/healthz"}}},
							InitialDelaySeconds: 10,
							PeriodSeconds:       60,
							TimeoutSeconds:      5,
							SuccessThreshold:    1,
							FailureThreshold:    3,
						},
						TerminationMessagePath:   "/dev/termination-log",
						TerminationMessagePolicy: corev1.TerminationMessageReadFile,
						SecurityContext: &corev1.SecurityContext{
							AllowPrivilegeEscalation: &allowPrivilegeEscalation,
							ReadOnlyRootFilesystem:   &readOnlyRootFilesystem,
							RunAsNonRoot:             &runAsNonRoot,
							RunAsUser:                &runAsUser,
							Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
						},
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("10m"), corev1.ResourceMemory: resource.MustParse("32Mi")},
							Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("64Mi")},
						},
						VolumeMounts: mounts,
					}},
				},
			},
		},
	}
}

// collectNodeReports lists fresh per-node report ConfigMaps for this check,
// decodes them, and keeps only reports that satisfy the shared authenticity
// bindings (SEC-1), the freshness bound, and the current spec (a report that
// does not carry a result for every agent-side item predates the template and
// is not consumed). Reports are keyed by node so duplicates cannot inflate
// coverage.
func (r *NodeHealthCheckReconciler) collectNodeReports(ctx context.Context, log logr.Logger, check *fathomv1.NodeHealthCheck, agentItems []nodehealth.Item, now time.Time, maxAge time.Duration) ([]nodehealth.NodeReport, []reportRejection, error) {
	var cms corev1.ConfigMapList
	if err := r.List(ctx, &cms,
		client.InNamespace(check.Namespace),
		client.MatchingLabels{
			nodecert.LabelManagedBy:  nodecert.ManagedByValue,
			nodecert.LabelSourceKind: nodeHealthKind,
			nodecert.LabelSourceName: check.Name,
		},
	); err != nil {
		return nil, nil, err
	}

	var rejections []reportRejection
	reportsByNode := make(map[string]nodehealth.NodeReport, len(cms.Items))
	for i := range cms.Items {
		cm := &cms.Items[i]
		raw, ok := cm.Data[nodecert.ConfigMapReportKey]
		if !ok {
			continue
		}
		report, err := nodehealth.DecodeReport(raw)
		if err != nil {
			log.Error(err, "skipping unparsable node health report ConfigMap", "configmap", cm.Name)
			continue
		}
		annotated := cm.Annotations[nodecert.AnnotationNodeName]
		if reason := nodehealth.VerifyReportBinding(cm.Name, annotated, check.Name, report); reason != nodecert.ReportAccepted {
			rejections = append(rejections, reportRejection{ConfigMap: cm.Name, Node: report.Node, Reason: reason})
			if reason.IndicatesForgery() {
				log.Info("rejected node health report that failed its authenticity bindings",
					"configmap", cm.Name, "reason", string(reason), "annotatedNode", annotated, "reportNode", report.Node)
			} else {
				log.V(1).Info("skipping node health report", "configmap", cm.Name, "reason", string(reason))
			}
			continue
		}
		if nodeHealthClockSkewNotable(report.ObservedAt, now) {
			// Default level: the node's clock is ahead of the operator's by more
			// than drift explains. The report still counts (age is measured
			// from arrival), but somebody should fix that clock.
			log.Info("node health report is stamped ahead of the operator's clock; node clock skew", "configmap", cm.Name, "node", report.Node, "observedAt", report.ObservedAt, "operatorNow", now)
		}
		if !nodeHealthReportFresh(nodeHealthObservedBound(report.ObservedAt, cm), now, maxAge) {
			log.V(1).Info("skipping stale node health report", "configmap", cm.Name, "node", report.Node, "observedAt", report.ObservedAt, "maxAge", maxAge.String())
			continue
		}
		if !nodehealth.ReportWellFormed(report) {
			log.Info("skipping malformed node health report with an unknown outcome", "configmap", cm.Name, "node", report.Node)
			continue
		}
		if !nodeHealthReportCoversSpec(report, agentItems, nodeHealthAgentTimeout(check)) {
			log.V(1).Info("skipping node health report that predates the current spec", "configmap", cm.Name, "node", report.Node)
			continue
		}
		if existing, ok := reportsByNode[report.Node]; ok && !report.ObservedAt.After(existing.ObservedAt) {
			continue
		}
		r.adoptReportConfigMap(ctx, log, check, cm)
		reportsByNode[report.Node] = report
	}
	reports := make([]nodehealth.NodeReport, 0, len(reportsByNode))
	for _, report := range reportsByNode {
		reports = append(reports, report)
	}
	sort.Slice(reports, func(i, j int) bool { return reports[i].Node < reports[j].Node })
	return reports, rejections, nil
}

// adoptReportConfigMap sets a controller owner reference on a report ConfigMap
// so it is garbage-collected with the check. Failures are non-fatal.
func (r *NodeHealthCheckReconciler) adoptReportConfigMap(ctx context.Context, log logr.Logger, check *fathomv1.NodeHealthCheck, cm *corev1.ConfigMap) {
	if metav1.IsControlledBy(cm, check) {
		return
	}
	patched := cm.DeepCopy()
	if err := controllerutil.SetControllerReference(check, patched, r.Scheme); err != nil {
		log.V(1).Info("cannot set owner reference on report ConfigMap", "configmap", cm.Name, "error", err.Error())
		return
	}
	// A distinct field manager, so the adoption is recorded as its own
	// managedFields entry. Sharing the agent's manager name would fold this
	// write into the entry that owns the report payload and refresh its time,
	// which the freshness bound would then mistake for report arrival.
	if err := r.Update(ctx, patched, client.FieldOwner(nodeHealthAdopterFieldManager)); err != nil {
		log.V(1).Info("adopt report ConfigMap failed; will retry", "configmap", cm.Name, "error", err.Error())
	}
}

// nodeHealthAdopterFieldManager names the operator's adoption writes in
// managedFields; nodeHealthObservedBound never reads their time.
const nodeHealthAdopterFieldManager = "fathom-report-adopter"

// expectedAgentNodes returns the identities of the nodes the agent DaemonSet
// is currently scheduled on, read from the agent pods themselves (the source of
// truth for scope without a cluster-wide Node read). Terminating pods no longer
// establish scope: their nodes have departed this DaemonSet's current fleet,
// and their still-fresh reports must not shape the next complete roll-up.
//
// Only pods the managed DaemonSet controls count. Labels are public: any
// principal with pod create in the namespace could otherwise plant a labelled
// pod naming a node that will never report and pin coverage incomplete — a
// frozen verdict — for as long as it likes.
func (r *NodeHealthCheckReconciler) expectedAgentNodes(ctx context.Context, check *fathomv1.NodeHealthCheck, ds *appsv1.DaemonSet) (map[string]struct{}, error) {
	// Uncached on purpose — see APIReader.
	var pods corev1.PodList
	if err := r.apiReader().List(ctx, &pods,
		client.InNamespace(check.Namespace),
		client.MatchingLabels(nodeHealthAgentSelectorLabels(check)),
	); err != nil {
		return nil, err
	}
	nodes := make(map[string]struct{}, len(pods.Items))
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.DeletionTimestamp != nil {
			continue
		}
		if !metav1.IsControlledBy(pod, ds) {
			continue
		}
		if node := pod.Spec.NodeName; node != "" {
			nodes[node] = struct{}{}
		}
	}
	return nodes, nil
}

// evaluateNodes merges each fresh agent report with the operator-graded node
// conditions. Nodes are read one at a time through the uncached reader, only
// for nodes that reported, so the read surface is exactly the fleet in scope.
// A node that cannot be read is an Error on that node's NodeCondition checks —
// the report still counts toward coverage, because the agent did its part.
func (r *NodeHealthCheckReconciler) evaluateNodes(ctx context.Context, log logr.Logger, check *fathomv1.NodeHealthCheck, reports []nodehealth.NodeReport, expected map[string]struct{}) ([]nodeHealthEvaluation, error) {
	conditionTypes := nodeHealthConditionTypes(check)
	evals := make([]nodeHealthEvaluation, 0, len(reports))
	for _, report := range reports {
		// A fresh report can outlive the pod that established this node as part
		// of the current fleet. Do not let an irrelevant Node read failure from
		// such a departed node block evaluation of the nodes still in scope.
		if _, ok := expected[report.Node]; !ok {
			continue
		}
		var conditions []nodehealth.CheckResult
		if len(conditionTypes) > 0 {
			var node corev1.Node
			if err := r.apiReader().Get(ctx, types.NamespacedName{Name: report.Node}, &node); err != nil {
				if !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err) {
					return nil, err
				}
				// NotFound: the node left between the agent's scan and now.
				// Forbidden: the operator lacks the nodes/get grant on this
				// cluster (a restricted install). Both are graded, not hidden.
				log.V(1).Info("cannot read node for condition checks", "node", report.Node, "error", err.Error())
				for _, typ := range conditionTypes {
					conditions = append(conditions, nodehealth.CheckResult{
						Type: nodehealth.TypeNodeCondition, Path: typ, Outcome: nodehealth.OutcomeError,
						Summary: fmt.Sprintf("cannot read node: %v", err),
					})
				}
			} else {
				conditions = evaluateNodeConditions(&node, conditionTypes)
			}
		}
		evals = append(evals, mergeNodeHealthEvaluation(report, conditions))
	}
	return evals, nil
}

// rollup reconciles the aggregate into HealthReport history under the
// transition-only contract (#157): a new HealthReport only when the aggregate
// changes; otherwise LastRunTime is refreshed on the interval cadence. The
// per-node results and summary are refreshed on every complete evaluation so
// status reflects the latest measurements even when the fold is unchanged.
func (r *NodeHealthCheckReconciler) rollup(ctx context.Context, log logr.Logger, check *fathomv1.NodeHealthCheck, evals []nodeHealthEvaluation, aggregate fathomv1.HealthReportResult, interval time.Duration) error {
	now := r.now()
	check.Status.NodeResults = nodeHealthNodeResults(evals)
	check.Status.Summary = nodeHealthSummary(evals, aggregate)

	switch decideNodeHealthRollup(&check.Status, string(aggregate), interval, now) {
	case rollupNoop:
		return nil
	case rollupRefreshLiveness:
		refreshed := metav1.NewTime(now)
		check.Status.LastRunTime = &refreshed
		// Retention runs on every complete roll-up, not only when a report is
		// created: a lowered spec.historyLimit must take effect even while the
		// aggregate is unchanged, and a reused deterministic report must not
		// skip it either. The report status names stays referenceable.
		pruneNodeHealthHealthReports(ctx, r.Client, log, check, check.Status.LastReportName)
		return nil
	}

	observedAt := metav1.NewTime(now)
	report := healthReportForNodeHealth(check, evals, aggregate, observedAt)
	useDeterministicHealthReportName(report, check.Name,
		nodeHealthKind,
		string(check.UID),
		strconv.FormatInt(check.Generation, 10),
		check.Status.LastReportName,
		check.Status.LastResult,
		string(aggregate),
	)
	persistedReport, _, err := createOrReuseHealthReport(ctx, r.Client, r.Recorder, check, report)
	if err != nil {
		return err
	}
	pruneNodeHealthHealthReports(ctx, r.Client, log, check, persistedReport.Name)

	// The observable run time must never move backward (COR-3), even when a
	// deterministic HealthReport is reused with its original ObservedAt.
	if check.Status.LastRunTime == nil || persistedReport.Spec.ObservedAt.After(check.Status.LastRunTime.Time) {
		check.Status.LastRunTime = &persistedReport.Spec.ObservedAt
	}
	check.Status.LastReportName = persistedReport.Name
	check.Status.LastResult = string(persistedReport.Spec.Result)
	return nil
}

// setCoverage records whether the current verdict was computed from a
// complete evaluation of the fleet, so a frozen verdict is distinguishable
// from a fresh one.
func (r *NodeHealthCheckReconciler) setCoverage(check *fathomv1.NodeHealthCheck, ds *appsv1.DaemonSet, expected, reported map[string]struct{}, complete bool) {
	condition := metav1.Condition{
		Type:               nodeHealthConditionCoverage,
		Status:             metav1.ConditionTrue,
		ObservedGeneration: check.Generation,
		Reason:             "AllNodesReporting",
		Message:            fmt.Sprintf("All %d node(s) in scope published a fresh evaluation.", len(expected)),
	}
	if !complete {
		condition.Status = metav1.ConditionFalse
		switch {
		case ds.Status.DesiredNumberScheduled == 0:
			condition.Reason = "NoMatchingNodes"
			condition.Message = "No nodes match the node-agent DaemonSet; nothing to evaluate."
		case !nodeAgentRolledOut(ds):
			condition.Reason = "AgentRollingOut"
			condition.Message = "Node-agent DaemonSet is still rolling out; the last known verdict is retained."
		default:
			condition.Reason = "PartialReports"
			condition.Message = fmt.Sprintf("%s have not published a fresh evaluation; the last known verdict is retained.",
				coverageGapSummary(expected, reported, ds.Status.DesiredNumberScheduled))
		}
	}
	setCondition(&check.Status.Conditions, condition)
}

func (r *NodeHealthCheckReconciler) setAgentReady(check *fathomv1.NodeHealthCheck, ds *appsv1.DaemonSet) {
	status := metav1.ConditionFalse
	reason := "RollingOut"
	message := "Node-agent DaemonSet is rolling out."
	switch {
	case ds.Status.DesiredNumberScheduled == 0:
		reason = "NoMatchingNodes"
		message = "No nodes match the node-agent DaemonSet; nothing to evaluate."
	case nodeAgentRolledOut(ds):
		status = metav1.ConditionTrue
		reason = "RolledOut"
		message = "Node-agent DaemonSet is ready on all selected nodes."
	}
	setCondition(&check.Status.Conditions, metav1.Condition{
		Type:               nodeHealthConditionAgentReady,
		Status:             status,
		ObservedGeneration: check.Generation,
		Reason:             reason,
		Message:            message,
	})
}

// setAgentPrivileged records the elevated posture the resolved items require.
// True means the agent runs beyond the hardened default profile; the message
// says exactly how and why, so the cost of a check type is auditable on the
// object that asked for it.
func (r *NodeHealthCheckReconciler) setAgentPrivileged(check *fathomv1.NodeHealthCheck, items []nodehealth.Item) {
	hostNetwork := nodeHealthNeedsHostNetwork(items)
	root := nodeHealthNeedsRoot(items)
	condition := metav1.Condition{
		Type:               nodeHealthConditionPrivileged,
		Status:             metav1.ConditionFalse,
		ObservedGeneration: check.Generation,
		Reason:             "Hardened",
		Message:            "Node-agent runs non-root with no host network; only read-only hostPath mounts for the headroom paths.",
	}
	switch {
	case hostNetwork && root:
		condition.Status = metav1.ConditionTrue
		condition.Reason = "HostNetworkAndRoot"
	case hostNetwork:
		condition.Status = metav1.ConditionTrue
		condition.Reason = "HostNetwork"
	case root:
		condition.Status = metav1.ConditionTrue
		condition.Reason = "RunAsRoot"
	}
	if condition.Status == metav1.ConditionTrue {
		condition.Message = "Node-agent runs with elevated privilege: " +
			nodeHealthPrivilegeSummary(hostNetwork, root, nodeHealthHostMetricsPort(check), nodeHealthSocketPaths(items)) + "."
	}
	setCondition(&check.Status.Conditions, condition)
}

func (r *NodeHealthCheckReconciler) setReadyFromState(check *fathomv1.NodeHealthCheck, ds *appsv1.DaemonSet, expected, reported map[string]struct{}) {
	switch {
	case ds.Status.DesiredNumberScheduled == 0:
		r.setReady(check, metav1.ConditionFalse, "NoMatchingNodes", "No nodes match the node-agent DaemonSet.")
	case len(reported) == 0:
		r.setReady(check, metav1.ConditionFalse, "AwaitingReports", "Waiting for node-agents to publish fresh evaluations.")
	case len(missingNodes(expected, reported)) > 0 || int32(len(expected)) < ds.Status.DesiredNumberScheduled:
		r.setReady(check, metav1.ConditionFalse, "PartialReports", "Waiting for every selected node-agent to publish a fresh evaluation.")
	case !nodeAgentRolledOut(ds):
		r.setReady(check, metav1.ConditionFalse, "AgentRollingOut", "Node-agent DaemonSet is still rolling out.")
	default:
		r.setReady(check, metav1.ConditionTrue, "Reporting", "Node-agents are reporting and a HealthReport was rolled up.")
	}
}

// setReportsAuthentic records whether any collected report failed its
// authenticity bindings, and raises a Warning event when one did (SEC-1).
func (r *NodeHealthCheckReconciler) setReportsAuthentic(check *fathomv1.NodeHealthCheck, rejections []reportRejection, enforced bool) {
	forged := forgeryRejections(rejections)
	if len(forged) == 0 {
		setCondition(&check.Status.Conditions, reportsAuthenticCondition(nodeHealthConditionAuthentic, check.Generation, enforced))
		return
	}

	named := forged
	suffix := ""
	if len(named) > maxRejectionMessageReports {
		named = named[:maxRejectionMessageReports]
		suffix = fmt.Sprintf(" and %d more", len(forged)-maxRejectionMessageReports)
	}
	details := make([]string, 0, len(named))
	for _, rej := range named {
		details = append(details, fmt.Sprintf("%s (%s)", rej.ConfigMap, rej.Reason))
	}
	message := fmt.Sprintf("Rejected %d node report(s) that failed authenticity bindings: %s%s.",
		len(forged), strings.Join(details, ", "), suffix)

	setCondition(&check.Status.Conditions, metav1.Condition{
		Type:               nodeHealthConditionAuthentic,
		Status:             metav1.ConditionFalse,
		ObservedGeneration: check.Generation,
		Reason:             eventReasonForgedReport,
		Message:            message,
	})
	if r.Recorder != nil {
		recordWarning(r.Recorder, check, eventReasonForgedReport, eventActionEvaluate, "%s", message)
	}
}

func (r *NodeHealthCheckReconciler) setReady(check *fathomv1.NodeHealthCheck, status metav1.ConditionStatus, reason, message string) {
	setCondition(&check.Status.Conditions, metav1.Condition{
		Type:               nodeHealthConditionReady,
		Status:             status,
		ObservedGeneration: check.Generation,
		Reason:             reason,
		Message:            message,
	})
}

// SetupWithManager wires the reconciler. It owns the DaemonSet, ServiceAccount,
// Role, RoleBindings, and NetworkPolicy it creates, and watches report
// ConfigMaps by label so a fresh node report triggers a roll-up.
func (r *NodeHealthCheckReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.NodeAgentRoleName == "" {
		r.NodeAgentRoleName = defaultNodeAgentRoleName
	}
	if r.APIReader == nil {
		r.APIReader = mgr.GetAPIReader()
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(&fathomv1.NodeHealthCheck{}).
		Owns(&appsv1.DaemonSet{}).
		Owns(&corev1.ServiceAccount{}).
		Owns(&rbacv1.Role{}).
		Owns(&rbacv1.RoleBinding{}).
		Owns(&networkingv1.NetworkPolicy{}).
		Watches(
			&corev1.ConfigMap{},
			handler.EnqueueRequestsFromMapFunc(checkForNodeHealthReportConfigMap),
			builder.WithPredicates(predicate.ResourceVersionChangedPredicate{}),
		).
		Named("nodehealthcheck").
		Complete(r)
}

// checkForNodeHealthReportConfigMap maps a per-node report ConfigMap back to
// the NodeHealthCheck that owns it, using the source labels the agent writes.
func checkForNodeHealthReportConfigMap(_ context.Context, obj client.Object) []reconcile.Request {
	labels := obj.GetLabels()
	if labels[nodecert.LabelManagedBy] != nodecert.ManagedByValue ||
		labels[nodecert.LabelSourceKind] != nodeHealthKind {
		return nil
	}
	name := labels[nodecert.LabelSourceName]
	if name == "" {
		return nil
	}
	return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: obj.GetNamespace(), Name: name}}}
}
