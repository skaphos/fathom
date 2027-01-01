/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package app

import (
	"context"
	"crypto/tls"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/retry"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/cluster"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	fathomv1alpha1 "github.com/skaphos/fathom/api/v1alpha1"
	"github.com/skaphos/fathom/internal/adapter/impersonation"
	"github.com/skaphos/fathom/internal/controller"
	"github.com/skaphos/fathom/internal/nodecert"
	"github.com/skaphos/fathom/internal/nodehealth"
	"github.com/skaphos/fathom/internal/probe"
	"github.com/skaphos/fathom/pkg/adapter"
	"github.com/skaphos/fathom/pkg/addondefinition"
)

// The scenarios below play the user, the kubelet, the DaemonSet controller and
// the node-agent, which envtest does not run.

// create adds obj as an administrator and deletes it when the run ends, so the
// next run starts without this one's checks.
func (r *permissionRun) create(obj client.Object) {
	r.Helper()
	r.env.create(r.T, obj)
	r.Cleanup(func() {
		if err := r.env.admin.Delete(context.Background(), obj); client.IgnoreNotFound(err) != nil {
			r.Errorf("delete %T %s: %v", obj, obj.GetName(), err)
		}
	})
}

func (r *permissionRun) get(obj client.Object) bool {
	r.Helper()
	err := r.env.admin.Get(r.ctx, client.ObjectKeyFromObject(obj), obj)
	if client.IgnoreNotFound(err) != nil {
		r.Fatal(err)
	}
	return err == nil
}

// edit changes obj as an administrator.
func (r *permissionRun) edit(obj client.Object, change func()) {
	r.Helper()
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := r.env.admin.Get(r.ctx, client.ObjectKeyFromObject(obj), obj); err != nil {
			return err
		}
		change()
		return r.env.admin.Update(r.ctx, obj)
	})
	if err != nil {
		r.Fatalf("edit %T %s: %v", obj, obj.GetName(), err)
	}
}

func (r *permissionRun) editStatus(obj client.Object, change func()) {
	r.Helper()
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := r.env.admin.Get(r.ctx, client.ObjectKeyFromObject(obj), obj); err != nil {
			return err
		}
		change()
		return r.env.admin.Status().Update(r.ctx, obj)
	})
	if err != nil {
		r.Fatalf("edit status of %T %s: %v", obj, obj.GetName(), err)
	}
}

// runNow asks for an evaluation, as `fathomctl run` does.
func (r *permissionRun) runNow(check client.Object, token string) {
	r.Helper()
	r.edit(check, func() {
		annotations := check.GetAnnotations()
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations[fathomv1.AnnotationRunNow] = token
		check.SetAnnotations(annotations)
	})
}

func (r *permissionRun) meta(suffix string) metav1.ObjectMeta {
	return r.metaIn(permissionNamespace, suffix)
}

func (r *permissionRun) metaIn(namespace, suffix string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Name: r.name + "-" + suffix, Namespace: namespace}
}

// seedHistory adds two old reports of check, so that a history limit of one
// makes the operator prune after its first evaluation. Two, because it counts
// cached reports, and the one it just created may not be cached yet.
func (r *permissionRun) seedHistory(kind string, check client.Object) {
	r.Helper()
	r.seedReport(kind, check, nil)
	r.seedReport(kind, check, nil)
}

// seedReport adds one report, observed an hour ago.
func (r *permissionRun) seedReport(kind string, check client.Object, annotations map[string]string) {
	r.Helper()
	r.create(&fathomv1.HealthReport{
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: "seed-", Namespace: check.GetNamespace(), Annotations: annotations,
			Labels: map[string]string{
				fathomv1.LabelHealthReportSourceKind: kind,
				fathomv1.LabelHealthReportSourceName: check.GetName(),
				fathomv1.LabelHealthReportSourceUID:  string(check.GetUID()),
			},
		},
		Spec: fathomv1.HealthReportSpec{
			SourceRef: fathomv1.HealthReportTargetRef{
				APIVersion: fathomv1.GroupVersion.String(), Kind: kind, Namespace: check.GetNamespace(), Name: check.GetName(),
			},
			Result: fathomv1.HealthReportResultPass, ObservedAt: metav1.NewTime(time.Now().Add(-time.Hour)),
		},
	})
}

// completeProbePods plays the kubelet for probe pods.
func (r *permissionRun) completeProbePods() {
	selector, err := labels.Parse("fathom.skaphos.io/managed-by=fathom,fathom.skaphos.io/probe")
	if err != nil {
		panic(err)
	}
	for r.ctx.Err() == nil {
		var pods corev1.PodList
		if err := r.env.admin.List(r.ctx, &pods, client.MatchingLabelsSelector{Selector: selector}); err == nil {
			for i := range pods.Items {
				if pod := &pods.Items[i]; pod.Status.Phase == corev1.PodPending {
					pod.Status = terminatedProbe(time.Now())
					_ = r.env.admin.Status().Update(r.ctx, pod)
				}
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func terminatedProbe(at time.Time) corev1.PodStatus {
	return corev1.PodStatus{
		Phase: corev1.PodSucceeded,
		ContainerStatuses: []corev1.ContainerStatus{{
			Name: "probe",
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
				Message: `{"outcome":"Pass","summary":"ok"}`, FinishedAt: metav1.NewTime(at),
			}},
		}},
	}
}

// waitForOwnerDiscovery waits until the owner reference plugin knows the check
// kinds. It reads a discovery cache the API server refreshes every 30s, and
// until then it refuses owner references that are in fact permitted.
func (r *permissionRun) waitForOwnerDiscovery(owner client.Object) {
	r.Helper()
	cfg := rest.CopyConfig(r.cfg)
	cfg.BearerToken = r.tokenFor(permissionNamespace, operatorAccount, nil)
	operator, err := client.New(cfg, client.Options{Scheme: r.env.admin.Scheme()})
	if err != nil {
		r.Fatal(err)
	}
	cm := &corev1.ConfigMap{ObjectMeta: r.metaIn(owner.GetNamespace(), "discovery")}
	if err := controllerutil.SetControllerReference(owner, cm, operator.Scheme()); err != nil {
		r.Fatal(err)
	}
	for deadline := time.Now().Add(discoveryWait); ; time.Sleep(time.Second) {
		err := operator.Create(r.ctx, cm.DeepCopy(), client.DryRunAll)
		if err == nil {
			return
		}
		if !apierrors.IsForbidden(err) || time.Now().After(deadline) {
			r.Fatalf("owner references to %T are refused: %v", owner, err)
		}
	}
}

// --- checks -------------------------------------------------------------------

func (r *permissionRun) addonCheck(addon string) *fathomv1.AddonCheck {
	r.Helper()
	check := &fathomv1.AddonCheck{
		ObjectMeta: r.meta(addon),
		Spec:       fathomv1.AddonCheckSpec{AddonType: addon, HistoryLimit: ptr.To(int32(1))},
	}
	r.create(check)
	return check
}

// readerRequested reports whether the operator made a request through the
// reader account of addon.
func (r *permissionRun) readerRequested(addon string, g grant) bool {
	return r.audit().readers[impersonation.SAUsername(permissionNamespace, adapter.AddonServiceAccountName(addon))][g]
}

func (r *permissionRun) requireEvaluated(check *fathomv1.AddonCheck) {
	r.Helper()
	defer func() {
		if r.Failed() {
			r.Logf("AddonCheck %s: %+v", check.Name, check.Status)
		}
	}()
	r.eventually("AddonCheck "+check.Name+" to be evaluated", func() bool {
		return r.get(check) && check.Status.LastResult != ""
	})
}

// addonCheckScenario runs one adapter that reads and launches probe pods.
func addonCheckScenario() permissionScenario {
	var check *fathomv1.AddonCheck
	return permissionScenario{
		seed: func(r *permissionRun) {
			check = r.addonCheck("coredns")
			r.seedHistory("AddonCheck", check)
		},
		drive: func(r *permissionRun) { r.requireEvaluated(check) },
	}
}

// everyAdapterScenario runs all built-in adapters with their default policy.
// No addon is installed, apart from a kube-state-metrics Service so that its
// endpoint probe runs.
func everyAdapterScenario() permissionScenario {
	var checks []*fathomv1.AddonCheck
	return permissionScenario{
		seed: func(r *permissionRun) {
			r.create(&corev1.Service{
				ObjectMeta: metav1.ObjectMeta{Name: "kube-state-metrics", Namespace: metav1.NamespaceSystem},
				Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080}}},
			})
			for i, a := range BuiltInAdapters() {
				check := r.addonCheck(a.Name())
				if i == 0 {
					r.seedHistory("AddonCheck", check)
				}
				checks = append(checks, check)
			}
		},
		drive: func(r *permissionRun) {
			for _, check := range checks {
				r.requireEvaluated(check)
			}
			for _, addon := range []string{"coredns", "node-local-dns", "kube-state-metrics"} {
				r.eventually(addon+" to launch and delete a probe pod", func() bool {
					return r.readerRequested(addon, grant{"create", "", "pods"}) && r.readerRequested(addon, grant{"delete", "", "pods"})
				})
			}
		},
	}
}

// healthCheckScenario mirrors one check of every kind.
func healthCheckScenario() permissionScenario {
	return permissionScenario{drive: func(r *permissionRun) {
		addon := &fathomv1.AddonCheck{ObjectMeta: r.meta("target"), Spec: fathomv1.AddonCheckSpec{AddonType: "not-installed"}}
		dns := newDNSCheck(r.meta("target"))
		cert := &fathomv1.NodeCertificateCheck{ObjectMeta: r.meta("target")}
		health := newNodeHealthCheck(r.meta("target"))
		for kind, target := range map[string]client.Object{
			"AddonCheck": addon, "DNSCheck": dns, "NodeCertificateCheck": cert, "NodeHealthCheck": health,
		} {
			r.create(target)
			meta := r.meta("mirror-" + strings.ToLower(kind))
			wrapper := &fathomv1.HealthCheck{ObjectMeta: meta, Spec: fathomv1.HealthCheckSpec{
				CheckRef: fathomv1.CheckTargetRef{APIVersion: fathomv1.GroupVersion.String(), Kind: kind, Name: target.GetName()},
			}}
			r.create(wrapper)
			r.eventually("HealthCheck "+wrapper.Name+" to be reconciled", func() bool {
				return r.get(wrapper) && wrapper.Status.ObservedGeneration > 0
			})
		}
		r.editStatus(addon, func() {
			now := metav1.Now()
			addon.Status.LastResult, addon.Status.LastRunTime = string(fathomv1.HealthReportResultFail), &now
		})
	}}
}

func clusterHealthScenario() permissionScenario {
	return permissionScenario{drive: func(r *permissionRun) {
		wrapper := &fathomv1.HealthCheck{ObjectMeta: r.meta("member"), Spec: fathomv1.HealthCheckSpec{
			CheckRef: fathomv1.CheckTargetRef{APIVersion: fathomv1.GroupVersion.String(), Kind: "AddonCheck", Name: "absent"},
		}}
		r.create(wrapper)
		summary := &fathomv1.ClusterHealth{ObjectMeta: metav1.ObjectMeta{Name: r.name}}
		r.create(summary)
		r.eventually("ClusterHealth to be reconciled", func() bool {
			return r.get(summary) && summary.Status.ObservedGeneration > 0
		})
		r.editStatus(wrapper, func() { wrapper.Status.Result = fathomv1.HealthReportResultFail })
	}}
}

// retentionScenario leaves reports of deleted checks: a fresh one of each kind,
// which is stamped, and an expired one in a namespace of its own, which is
// deleted and leaves that namespace empty.
func retentionScenario() permissionScenario {
	return permissionScenario{drive: func(r *permissionRun) {
		for _, kind := range []string{"AddonCheck", "DNSCheck", "NodeCertificateCheck", "NodeHealthCheck"} {
			r.seedReport(kind, deletedCheck(r.meta("gone")), nil)
		}
		other := r.meta("gone")
		other.Namespace = r.name + "-retired"
		r.env.create(r.T, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: other.Namespace}})
		r.seedReport("DNSCheck", deletedCheck(other), map[string]string{
			fathomv1.AnnotationHealthReportSourceDeletedAt: time.Now().AddDate(-1, 0, 0).UTC().Format(time.RFC3339),
		})
		r.eventually("the expired report to be pruned", func() bool {
			var reports fathomv1.HealthReportList
			if err := r.env.admin.List(r.ctx, &reports, client.InNamespace(other.Namespace)); err != nil {
				r.Fatal(err)
			}
			return len(reports.Items) == 0
		})
		// Deleting any check sweeps its now empty namespace. This one has no
		// adapter, so it leaves no report. The operator must have seen the check
		// before it goes, so repeat until it has.
		last := other
		last.Name = r.name + "-last"
		r.eventually("the empty namespace to be looked up", func() bool {
			check := &fathomv1.AddonCheck{ObjectMeta: last, Spec: fathomv1.AddonCheckSpec{AddonType: "not-installed"}}
			r.env.create(r.T, check)
			time.Sleep(200 * time.Millisecond)
			if err := r.env.admin.Delete(r.ctx, check); err != nil {
				r.Fatal(err)
			}
			return r.audit().requested[grant{"get", "", "namespaces"}]
		})
		// A missing check is confirmed by a direct read of its kind.
		for _, resource := range []string{"addonchecks", "dnschecks", "nodecertificatechecks", "nodehealthchecks"} {
			r.requireRequested(grant{"get", fathomv1.GroupVersion.Group, resource})
		}
	}}
}

// deletedCheck stands for a check that no longer exists.
func deletedCheck(meta metav1.ObjectMeta) client.Object {
	meta.UID = "00000000-0000-0000-0000-000000000000"
	return &fathomv1.DNSCheck{ObjectMeta: meta}
}

// sweeperScenario leaves a probe pod behind, as a crashed operator does.
func sweeperScenario() permissionScenario {
	return permissionScenario{seed: func(r *permissionRun) {
		meta := r.meta("orphan")
		pod, err := probe.Pod(probe.Request{
			Name: meta.Name, Namespace: meta.Namespace, Image: "example.invalid/probe:test",
			Mode: probe.ModeDNS, Target: "a.example.com",
		})
		if err != nil {
			r.Fatal(err)
		}
		r.create(pod)
		r.editStatus(pod, func() { pod.Status = terminatedProbe(time.Now().Add(-time.Hour)) })
	}}
}

func newDNSCheck(meta metav1.ObjectMeta) *fathomv1.DNSCheck {
	return &fathomv1.DNSCheck{ObjectMeta: meta, Spec: fathomv1.DNSCheckSpec{
		Targets:      []fathomv1.DNSTarget{{Name: "a.example.com", RecordType: fathomv1.DNSRecordA}},
		HistoryLimit: ptr.To(int32(1)),
	}}
}

func dnsCheckScenario(namespace string) permissionScenario {
	var check *fathomv1.DNSCheck
	return permissionScenario{
		seed: func(r *permissionRun) {
			check = newDNSCheck(r.metaIn(namespace, "dns"))
			r.create(check)
			r.seedHistory("DNSCheck", check)
			r.waitForOwnerDiscovery(check)
		},
		drive: func(r *permissionRun) {
			r.eventually("the DNSCheck in "+namespace+" to pass", func() bool {
				return r.get(check) && check.Status.LastResult == string(fathomv1.HealthReportResultPass)
			})
		},
	}
}

func newNodeHealthCheck(meta metav1.ObjectMeta) *fathomv1.NodeHealthCheck {
	return &fathomv1.NodeHealthCheck{ObjectMeta: meta, Spec: fathomv1.NodeHealthCheckSpec{
		Checks: []fathomv1.NodeHealthCheckItem{
			{Type: fathomv1.NodeHealthCheckDiskHeadroom, Path: "/var/lib/kubelet"},
			{Type: fathomv1.NodeHealthCheckNodeCondition},
		},
		HistoryLimit: ptr.To(int32(1)),
	}}
}

func nodeCertificateScenario(namespace string) permissionScenario {
	var check *fathomv1.NodeCertificateCheck
	return permissionScenario{
		seed: func(r *permissionRun) {
			check = &fathomv1.NodeCertificateCheck{ObjectMeta: r.metaIn(namespace, "cert-"+namespace), Spec: fathomv1.NodeCertificateCheckSpec{HistoryLimit: ptr.To(int32(1))}}
			r.create(check)
			r.seedHistory(nodecert.KindNodeCertificateCheck, check)
			r.waitForOwnerDiscovery(check)
		},
		drive: func(r *permissionRun) {
			r.playNodeAgent(check, nodecert.KindNodeCertificateCheck, check.Name+"-node-agent", func(node string, _ []string) (string, string) {
				report, err := nodecert.EncodeReport(nodecert.NodeReport{
					Node: node, CheckName: check.Name, ObservedAt: time.Now(), Aggregate: nodecert.OutcomePass,
				})
				if err != nil {
					r.Fatal(err)
				}
				return nodecert.NodeReportConfigMapName(check.Name, node), report
			})
		},
	}
}

func nodeHealthScenario(namespace string) permissionScenario {
	var check *fathomv1.NodeHealthCheck
	return permissionScenario{
		seed: func(r *permissionRun) {
			check = newNodeHealthCheck(r.metaIn(namespace, "health-"+namespace))
			r.create(check)
			r.seedHistory(nodehealth.KindNodeHealthCheck, check)
			r.waitForOwnerDiscovery(check)
		},
		drive: func(r *permissionRun) {
			r.playNodeAgent(check, nodehealth.KindNodeHealthCheck, check.Name+"-node-health-agent", func(node string, args []string) (string, string) {
				value := func(flag string) string { return args[slices.Index(args, flag)+1] }
				items, err := nodehealth.DecodeItems(value("--checks"))
				if err != nil {
					r.Fatal(err)
				}
				timeout, err := time.ParseDuration(value("--timeout"))
				if err != nil {
					r.Fatal(err)
				}
				results := make([]nodehealth.CheckResult, 0, len(items))
				for _, item := range items {
					results = append(results, nodehealth.CheckResult{Type: item.Type, Path: nodehealth.ItemKey(item), Outcome: nodehealth.OutcomePass})
				}
				report, err := nodehealth.EncodeReport(nodehealth.NodeReport{
					Node: node, CheckName: check.Name, ObservedAt: time.Now(), Aggregate: nodehealth.OutcomePass,
					Checks: results, ItemsDigest: nodehealth.ItemsDigest(items, timeout),
				})
				if err != nil {
					r.Fatal(err)
				}
				return nodehealth.ReportConfigMapName(check.Name, node), report
			})
		},
	}
}

// playNodeAgent rolls out the agent DaemonSet on one node and publishes its
// report with the agent's own node-bound token, so the report passes the
// admission policy and the per-check Role. It then undoes what the operator
// provisioned, for the operator to repair, and finally blocks provisioning, for
// the operator to revoke the agent.
func (r *permissionRun) playNodeAgent(check client.Object, kind, agent string, report func(node string, args []string) (name, data string)) {
	r.Helper()
	namespace := check.GetNamespace()
	meta := metav1.ObjectMeta{Name: agent, Namespace: namespace}
	node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: agent}}
	r.create(node)

	ds := &appsv1.DaemonSet{ObjectMeta: meta}
	r.eventually("the agent DaemonSet", func() bool { return r.get(ds) })
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: agent, Namespace: namespace, Labels: ds.Spec.Template.Labels},
		Spec:       *ds.Spec.Template.Spec.DeepCopy(),
	}
	pod.Spec.NodeName = node.Name
	if err := controllerutil.SetControllerReference(ds, pod, r.env.admin.Scheme()); err != nil {
		r.Fatal(err)
	}
	r.create(pod)
	rollOut := func() {
		r.editStatus(ds, func() {
			ds.Status = appsv1.DaemonSetStatus{
				ObservedGeneration: ds.Generation, DesiredNumberScheduled: 1, CurrentNumberScheduled: 1,
				UpdatedNumberScheduled: 1, NumberReady: 1, NumberAvailable: 1,
			}
		})
	}
	rollOut()

	cfg := rest.CopyConfig(r.cfg)
	cfg.BearerToken = r.tokenFor(namespace, agent, pod)
	agentClient, err := client.New(cfg, client.Options{Scheme: r.env.admin.Scheme(), Mapper: r.env.admin.RESTMapper()})
	if err != nil {
		r.Fatal(err)
	}
	// Outside the operator namespace the owner reference plugin refuses the
	// adoption of reports, as docs/reference/operator-rbac.md says.
	adoption := ""
	if namespace != permissionNamespace {
		adoption = "update configmaps refused by admission (/api/v1/namespaces/" + namespace + "/"
		r.expected = append(r.expected, adoption)
	}
	name, data := report(node.Name, ds.Spec.Template.Spec.Containers[0].Args)
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: namespace,
			Annotations: map[string]string{nodecert.AnnotationNodeName: node.Name},
			Labels: map[string]string{
				nodecert.LabelManagedBy: nodecert.ManagedByValue, nodecert.LabelSourceKind: kind,
				nodecert.LabelSourceName: check.GetName(), nodecert.LabelNode: "node",
			},
		},
		Data: map[string]string{nodecert.ConfigMapReportKey: data},
	}
	r.eventually("the agent to publish its report", func() bool {
		err := agentClient.Create(r.ctx, cm.DeepCopy())
		if err != nil && !apierrors.IsForbidden(err) && !apierrors.IsAlreadyExists(err) {
			r.Fatal(err)
		}
		return err == nil || apierrors.IsAlreadyExists(err)
	})
	r.eventually("the report to be adopted and rolled up", func() bool {
		var reports fathomv1.HealthReportList
		if err := r.env.admin.List(r.ctx, &reports, client.InNamespace(namespace),
			client.MatchingLabels{fathomv1.LabelHealthReportSourceUID: string(check.GetUID())}); err != nil {
			r.Fatal(err)
		}
		seeded := 0
		for _, report := range reports.Items {
			if strings.HasPrefix(report.Name, "seed-") {
				seeded++
			}
		}
		adopted := r.get(cm) && metav1.IsControlledBy(cm, check)
		if adoption != "" {
			adopted = slices.ContainsFunc(slices.Collect(maps.Keys(r.audit().expected)), func(s string) bool { return strings.HasPrefix(s, adoption) })
		}
		return adopted && seeded < 2
	})

	// Drift, then a run-now token, which also changes the DaemonSet template.
	sa := &corev1.ServiceAccount{ObjectMeta: meta}
	r.edit(sa, func() { delete(sa.Labels, nodecert.LabelSourceName) })
	np := &networkingv1.NetworkPolicy{ObjectMeta: meta}
	r.edit(np, func() { np.Spec.Egress = nil })
	access := metav1.ObjectMeta{Name: agent + "-report-access", Namespace: namespace}
	binding := &rbacv1.RoleBinding{ObjectMeta: access}
	r.edit(binding, func() { binding.Subjects = nil })
	role := &rbacv1.Role{ObjectMeta: access}
	r.edit(role, func() { role.Rules = nil })
	policies := metav1.ObjectMeta{Name: "fathom-node-report-authenticity"}
	policy := &admissionregistrationv1.ValidatingAdmissionPolicy{ObjectMeta: policies}
	r.edit(policy, func() { policy.Labels = nil })
	policyBinding := &admissionregistrationv1.ValidatingAdmissionPolicyBinding{ObjectMeta: policies}
	r.edit(policyBinding, func() { policyBinding.Labels = nil })
	r.runNow(check, "drift")
	r.eventually("the drift to be repaired", func() bool {
		return r.get(sa) && r.get(np) && r.get(binding) && r.get(role) && r.get(policy) && r.get(policyBinding) &&
			sa.Labels[nodecert.LabelSourceName] != "" && len(np.Spec.Egress) > 0 && len(binding.Subjects) > 0 &&
			len(role.Rules) > 0 && len(policy.Labels) > 0 && len(policyBinding.Labels) > 0
	})

	// A RoleBinding the check does not own stops provisioning.
	r.create(&rbacv1.RoleBinding{
		ObjectMeta: meta,
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "view"},
	})
	r.runNow(check, "revoke")
	r.eventually("the agent DaemonSet to be revoked", func() bool { return !r.get(ds) })

	// The policy and its binding outlive the check. Remove them so that the next
	// run has to create them.
	r.Cleanup(func() {
		for _, obj := range []client.Object{policy, policyBinding} {
			if err := client.IgnoreNotFound(r.env.admin.Delete(context.Background(), obj)); err != nil {
				r.Error(err)
			}
		}
	})
}

// definitionSteps selects what a run does with a bound definition.
type definitionSteps struct {
	// evaluate runs checks on it, and drain then disables its binding.
	evaluate, drain bool
}

// definitionScenario binds a runtime definition to a reader of its own.
func definitionScenario(steps definitionSteps) permissionScenario {
	var binding *fathomv1alpha1.AddonDefinitionBinding
	return permissionScenario{
		seed: func(r *permissionRun) {
			definition := &fathomv1alpha1.AddonDefinition{
				ObjectMeta: metav1.ObjectMeta{Name: r.name},
				Spec: fathomv1alpha1.AddonDefinitionSpec{
					AddonType: fathomv1alpha1.DefinitionDNSLabel(r.name), AdapterVersion: "1.0.0", SemanticsVersion: 1,
				},
			}
			for _, obj := range decodeObjects(r.T, mustRead(r.T, "../../config/samples/addondefinition/workload.yaml")) {
				var sample fathomv1alpha1.AddonDefinition
				if err := fromUnstructured(obj, &sample); err != nil {
					r.Fatal(err)
				}
				definition.Spec.Families = sample.Spec.Families
				// Otherwise a check without a policy evaluates nothing.
				definition.Spec.Families[0].DefaultEnabled = true
			}
			reader := r.name + "-reader"
			rendered, _, err := addondefinition.Render(definition, addondefinition.RenderOptions{
				ServiceAccount: reader, OperatorNamespace: permissionNamespace,
				OperatorServiceAccount: r.account, BuiltinNames: addondefinition.BuiltinNames(),
			})
			if err != nil {
				r.Fatal(err)
			}
			for _, obj := range decodeObjects(r.T, rendered) {
				if obj.GetKind() != "AddonDefinitionBinding" {
					r.create(obj)
				}
			}
			sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: reader, Namespace: permissionNamespace}}
			if !r.get(definition) || !r.get(sa) {
				r.Fatal("the rendered definition and reader were not created")
			}
			binding = &fathomv1alpha1.AddonDefinitionBinding{
				ObjectMeta: metav1.ObjectMeta{Name: r.name, Namespace: permissionNamespace},
				Spec: fathomv1alpha1.AddonDefinitionBindingSpec{
					DefinitionRef:     fathomv1alpha1.DefinitionReference{Name: fathomv1alpha1.DefinitionDNSLabel(r.name), UID: string(definition.UID)},
					ServiceAccountRef: fathomv1alpha1.DefinitionObjectReference{Name: fathomv1alpha1.DefinitionResourceName(reader), UID: string(sa.UID)},
					Enabled:           true,
					TargetScope:       fathomv1alpha1.DefinitionBindingScope{Namespaces: []fathomv1alpha1.DefinitionDNSLabel{"default"}},
				},
			}
			r.create(binding)
			r.waitAllowed(authorizationv1.ResourceAttributes{
				Verb: "impersonate", Resource: "serviceaccounts", Name: reader, Namespace: permissionNamespace,
			})
		},
		drive: func(r *permissionRun) {
			if steps.evaluate {
				r.evaluateRuntimeChecks()
			}
			if steps.drain {
				r.edit(binding, func() { binding.Spec.Enabled = false })
				r.eventually("the disabled binding to drain", func() bool {
					return r.get(binding) && slices.ContainsFunc(binding.Status.Conditions, func(c fathomv1alpha1.DefinitionStatusCondition) bool {
						return c.Type == "Drained" && c.Status == metav1.ConditionTrue
					})
				})
				// A drain is acknowledged only on direct reads of these.
				r.requireRequested(
					grant{"get", fathomv1.GroupVersion.Group, "addondefinitionbindings"},
					grant{"get", "coordination.k8s.io", "leases"},
				)
			}
		},
	}
}

// evaluateRuntimeChecks runs checks on the run's definition until one
// completes. Its Deployment does not exist, so the verdict is Fail, and only
// the definition's own reader may look for it.
func (r *permissionRun) evaluateRuntimeChecks() {
	r.Helper()
	if r.publish {
		r.publishDefinition()
	}
	// A check that runs before the leader opens runtime dispatch is next tried a
	// minute later (#461), so keep adding new ones instead.
	var checks []*fathomv1.AddonCheck
	next := time.Now()
	r.eventually("a runtime AddonCheck to be evaluated", func() bool {
		if !time.Now().Before(next) {
			check := &fathomv1.AddonCheck{
				ObjectMeta: r.meta(fmt.Sprintf("runtime-%d", len(checks))), Spec: fathomv1.AddonCheckSpec{AddonType: r.name},
			}
			r.create(check)
			checks, next = append(checks, check), time.Now().Add(3*time.Second)
		}
		for _, check := range checks {
			if r.get(check) && check.Status.LastResult != "" {
				if check.Status.LastResult != string(fathomv1.HealthReportResultFail) {
					r.Fatalf("runtime AddonCheck result is %s, want Fail for a missing Deployment", check.Status.LastResult)
				}
				return true
			}
		}
		return false
	})
	if !r.audit().readers[impersonation.SAUsername(permissionNamespace, r.name+"-reader")][grant{"get", "apps", "deployments"}] {
		r.Error("the runtime AddonCheck was evaluated without a request by its reader")
	}
	// The fences read all of these directly.
	r.requireRequested(
		grant{"get", fathomv1.GroupVersion.Group, "addondefinitions"},
		grant{"get", fathomv1.GroupVersion.Group, "addondefinitionbindings"},
		grant{"list", fathomv1.GroupVersion.Group, "addondefinitionbindings"},
		grant{"get", fathomv1.GroupVersion.Group, "addonchecks"},
		grant{"get", "", "serviceaccounts"},
		grant{"get", "coordination.k8s.io", "leases"},
	)
}

// publishDefinition compiles the run's definition into the operator's registry
// with an administrator's reads and writes.
func (r *permissionRun) publishDefinition() {
	r.Helper()
	admin, err := cluster.New(r.env.cfg, func(o *cluster.Options) { o.Scheme = r.env.admin.Scheme() })
	if err != nil {
		r.Fatal(err)
	}
	if err := controller.RegisterAddonDefinitionIndexes(r.ctx, admin.GetFieldIndexer()); err != nil {
		r.Fatal(err)
	}
	go func() { _ = admin.Start(r.ctx) }()
	if !admin.GetCache().WaitForCacheSync(r.ctx) {
		r.Fatal("the administrator's cache did not synchronize")
	}
	var operator *controller.AddonDefinitionReconciler
	select {
	case operator = <-r.publisher:
	case <-time.After(r.wait):
		r.Fatal("the operator built no definition reconciler")
	}
	publisher := &controller.AddonDefinitionReconciler{
		Client: admin.GetClient(), Scheme: admin.GetScheme(), Registry: operator.Registry,
		OperatorNamespace: operator.OperatorNamespace, ManagerServiceAccount: operator.ManagerServiceAccount,
		OperatorBuild: operator.OperatorBuild, CacheSynced: admin.GetCache().WaitForCacheSync,
	}
	definition := &fathomv1alpha1.AddonDefinition{ObjectMeta: metav1.ObjectMeta{Name: r.name}}
	r.eventually("the definition to be published", func() bool {
		if _, err := publisher.Reconcile(r.ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(definition)}); err != nil {
			r.Logf("publish the definition: %v", err)
		}
		return r.get(definition) && slices.ContainsFunc(definition.Status.Conditions, func(c fathomv1alpha1.DefinitionStatusCondition) bool {
			return c.Type == "Ready" && c.Status == metav1.ConditionTrue
		})
	})
}

// metricsScenario scrapes the secured endpoint, which makes the operator review
// the caller's token and access.
func metricsScenario(address string) permissionScenario {
	return permissionScenario{drive: func(r *permissionRun) {
		// The endpoint's certificate is self-signed.
		scraper := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec // test endpoint on loopback
		r.eventually("the metrics endpoint to refuse an unauthorized caller", func() bool {
			request, err := http.NewRequestWithContext(r.ctx, http.MethodGet, "https://"+address+"/metrics", nil)
			if err != nil {
				r.Fatal(err)
			}
			request.Header.Set("Authorization", "Bearer "+r.token)
			response, err := scraper.Do(request)
			if err != nil {
				return false
			}
			defer func() { _ = response.Body.Close() }()
			return response.StatusCode == http.StatusForbidden
		})
		r.requireRequested(
			grant{"create", "authentication.k8s.io", "tokenreviews"},
			grant{"create", "authorization.k8s.io", "subjectaccessreviews"},
		)
	}}
}

// freeAddress returns a loopback address nothing listens on.
func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	return listener.Addr().String()
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func fromUnstructured(obj *unstructured.Unstructured, into any) error {
	return runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, into)
}
