/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/yaml"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	"github.com/skaphos/fathom/internal/adapter/impersonation"
	"github.com/skaphos/fathom/internal/probe"
)

// These specs run the operator's own writes as an identity holding exactly the
// shipped roles, against an API server running the
// OwnerReferencesPermissionEnforcement admission plugin (see suite_test.go).
// They fail if a retained /finalizers grant or the ConfigMap delete in the node
// checks' Roles is dropped (#397).
var _ = Describe("Owner reference permission enforcement", Ordered, func() {
	const (
		operatorNS = "ownerref-operator"
		tenantNS   = "ownerref-tenant"
		// The plugin resolves owner kinds through a discovery cache the API
		// server refreshes every 30s, so a first write can be refused because
		// the CRDs are not known yet.
		settle = 45 * time.Second
	)

	var operator, unfinalized client.Client

	// bind grants rules cluster-wide to a ServiceAccount identity and returns a
	// client impersonating it.
	bind := func(name string, rules []rbacv1.PolicyRule) client.Client {
		role := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name}, Rules: rules}
		binding := &rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: name},
			Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: name, Namespace: operatorNS}},
		}
		for _, obj := range []client.Object{role, binding} {
			Expect(k8sClient.Create(ctx, obj)).To(Succeed())
			DeferCleanup(func() { Expect(k8sClient.Delete(ctx, obj)).To(Succeed()) })
		}
		impersonated := rest.CopyConfig(cfg)
		impersonated.Impersonate = rest.ImpersonationConfig{UserName: impersonation.SAUsername(operatorNS, name)}
		c, err := client.New(impersonated, client.Options{Scheme: k8sClient.Scheme(), Mapper: k8sClient.RESTMapper()})
		Expect(err).NotTo(HaveOccurred())
		return c
	}

	// load returns the cluster-wide rules in a generated file, and its Role if any.
	load := func(path string) (cluster []rbacv1.PolicyRule, namespaced *rbacv1.Role) {
		raw, err := os.ReadFile(filepath.Join("..", "..", "config", "rbac", path))
		Expect(err).NotTo(HaveOccurred())
		for _, document := range strings.Split("\n"+string(raw), "\n---\n") {
			role := &rbacv1.Role{} // A ClusterRole has the same fields.
			Expect(yaml.Unmarshal([]byte(document), role)).To(Succeed())
			switch role.Kind {
			case "ClusterRole":
				cluster = role.Rules
			case "Role":
				namespaced = role
			}
		}
		return cluster, namespaced
	}

	create := func(obj client.Object) {
		Expect(k8sClient.Create(ctx, obj)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, obj))).To(Succeed()) })
	}
	certCheck := func(ns string) *fathomv1.NodeCertificateCheck {
		check := &fathomv1.NodeCertificateCheck{ObjectMeta: metav1.ObjectMeta{GenerateName: "ownerref-", Namespace: ns}}
		create(check)
		return check
	}
	healthCheck := func(ns string) *fathomv1.NodeHealthCheck {
		check := &fathomv1.NodeHealthCheck{
			ObjectMeta: metav1.ObjectMeta{GenerateName: "ownerref-", Namespace: ns},
			Spec: fathomv1.NodeHealthCheckSpec{Checks: []fathomv1.NodeHealthCheckItem{
				{Type: fathomv1.NodeHealthCheckDiskHeadroom, Path: "/var/lib/kubelet"},
			}},
		}
		create(check)
		return check
	}
	dnsCheck := func(ns string) *fathomv1.DNSCheck {
		check := &fathomv1.DNSCheck{
			ObjectMeta: metav1.ObjectMeta{GenerateName: "ownerref-", Namespace: ns},
			Spec: fathomv1.DNSCheckSpec{Targets: []fathomv1.DNSTarget{
				{Name: "a.example.com", RecordType: fathomv1.DNSRecordA},
			}},
		}
		create(check)
		return check
	}
	// report is unlabelled, so the cluster-scoped report-authenticity policy
	// other specs install never applies to it. Adoption does not read labels.
	report := func(ns string) *corev1.ConfigMap {
		cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{GenerateName: "ownerref-report-", Namespace: ns}}
		create(cm)
		return cm
	}
	certReconciler := func(c client.Client) *NodeCertificateCheckReconciler {
		r := newNodeCertReconciler()
		r.Client = c
		return r
	}
	healthReconciler := func(c client.Client) *NodeHealthCheckReconciler {
		r := newNodeHealthReconciler()
		r.Client, r.APIReader = c, c
		return r
	}

	BeforeAll(func() {
		for _, name := range []string{operatorNS, tenantNS} {
			Expect(k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}})).To(Succeed())
		}

		// The sum of what the operator's roles grant. The leader-election Role is
		// left out on purpose: nothing here may depend on it, because an install
		// with leader election off does not have it.
		var cluster []rbacv1.PolicyRule
		for _, path := range []string{
			"role.yaml", "capabilities/dns-check/role.yaml",
			"capabilities/node-certificate-check/role.yaml", "capabilities/node-health-check/role.yaml",
		} {
			rules, namespaced := load(path)
			Expect(rules).NotTo(BeEmpty(), path)
			cluster = append(cluster, rules...)
			if strings.Contains(path, "/node-") {
				Expect(namespaced).NotTo(BeNil(), path)
			}
			if namespaced == nil {
				continue
			}
			namespaced.Namespace = operatorNS
			Expect(k8sClient.Create(ctx, namespaced)).To(Succeed())
			Expect(k8sClient.Create(ctx, &rbacv1.RoleBinding{
				ObjectMeta: metav1.ObjectMeta{Name: namespaced.Name, Namespace: operatorNS},
				RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: namespaced.Name},
				Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: "ownerref-operator", Namespace: operatorNS}},
			})).To(Succeed())
		}
		operator = bind("ownerref-operator", cluster)
		unfinalized = bind("ownerref-unfinalized", slices.DeleteFunc(slices.Clone(cluster), func(rule rbacv1.PolicyRule) bool {
			return slices.ContainsFunc(rule.Resources, func(res string) bool { return strings.HasSuffix(res, "/finalizers") })
		}))
	})

	It("lets the operator create every NodeCertificateCheck dependent", func() {
		check, r := certCheck(tenantNS), certReconciler(operator)
		Eventually(func(g Gomega) {
			sa, err := r.ensureAgentRBAC(ctx, check)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(r.ensureAgentNetworkPolicy(ctx, check)).To(Succeed())
			ds, err := r.ensureDaemonSet(ctx, check, sa)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(metav1.IsControlledBy(ds, check)).To(BeTrue())
			g.Expect(ensureScopedReportRBAC(ctx, operator, operator, r.Scheme, check, agentLabels(check), sa, nil)).To(Succeed())
		}).Within(settle).Should(Succeed())
	})

	It("lets the operator create every NodeHealthCheck dependent", func() {
		check, r := healthCheck(tenantNS), healthReconciler(operator)
		items := resolveNodeHealthItems(check)
		Eventually(func(g Gomega) {
			sa, err := r.ensureAgentRBAC(ctx, check)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(r.ensureAgentNetworkPolicy(ctx, check, items)).To(Succeed())
			ds, err := r.ensureDaemonSet(ctx, check, sa, items)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(metav1.IsControlledBy(ds, check)).To(BeTrue())
			g.Expect(ensureScopedReportRBAC(ctx, operator, operator, r.Scheme, check, nodeHealthAgentLabels(check), sa, nil)).To(Succeed())
		}).Within(settle).Should(Succeed())
	})

	It("lets the operator create a DNSCheck probe Pod", func() {
		check := dnsCheck(tenantNS)
		pod, err := probe.Pod(probe.Request{
			Name: "ownerref-probe", Namespace: tenantNS, Image: "example.invalid/probe:test",
			Mode: probe.ModeDNS, Target: "a.example.com", RecordType: string(fathomv1.DNSRecordA), DNSFrom: probe.DNSFromNode,
			OwnerReferences: []metav1.OwnerReference{dnsCheckOwnerReference(check)},
		})
		Expect(err).NotTo(HaveOccurred())
		Eventually(func() error { return operator.Create(ctx, pod) }).Within(settle).Should(Succeed())
		Expect(k8sClient.Delete(ctx, pod, client.GracePeriodSeconds(0))).To(Succeed())
	})

	It("refuses dependents from the same role without /finalizers", func() {
		for _, owner := range []client.Object{certCheck(tenantNS), healthCheck(tenantNS), dnsCheck(tenantNS)} {
			Eventually(func(g Gomega) {
				cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: owner.GetName(), Namespace: tenantNS}}
				g.Expect(controllerutil.SetControllerReference(owner, cm, k8sClient.Scheme())).To(Succeed())
				err := unfinalized.Create(ctx, cm)
				g.Expect(apierrors.IsForbidden(err)).To(BeTrue(), "%T: %v", owner, err)
				// The plugin's own wording, so neither a plain RBAC denial nor a
				// stale discovery cache satisfies the spec.
				g.Expect(err).To(MatchError(ContainSubstring("can't set finalizers on")), "%T", owner)
			}).Within(settle).Should(Succeed())
		}
	})

	// adoptReportConfigMap swallows its error, so its effect is asserted instead.
	It("adopts existing report ConfigMaps in the operator namespace", func() {
		cert, certCM := certCheck(operatorNS), report(operatorNS)
		health, healthCM := healthCheck(operatorNS), report(operatorNS)
		Eventually(func(g Gomega) {
			certReconciler(operator).adoptReportConfigMap(ctx, logf.Log, cert, certCM)
			healthReconciler(operator).adoptReportConfigMap(ctx, logf.Log, health, healthCM)
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(certCM), certCM)).To(Succeed())
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(healthCM), healthCM)).To(Succeed())
			g.Expect(metav1.IsControlledBy(certCM, cert)).To(BeTrue(), "NodeCertificateCheck report not adopted")
			g.Expect(metav1.IsControlledBy(healthCM, health)).To(BeTrue(), "NodeHealthCheck report not adopted")
		}).Within(settle).Should(Succeed())
	})

	// The documented limitation, and the proof that the plugin is what makes the
	// namespaced ConfigMap delete necessary.
	It("refuses adoption where the operator may not delete ConfigMaps", func() {
		check, cm := certCheck(tenantNS), report(tenantNS)
		Eventually(func(g Gomega) {
			patched := cm.DeepCopy()
			g.Expect(controllerutil.SetControllerReference(check, patched, k8sClient.Scheme())).To(Succeed())
			err := operator.Update(ctx, patched)
			g.Expect(apierrors.IsForbidden(err)).To(BeTrue(), "%v", err)
			g.Expect(err).To(MatchError(ContainSubstring("cannot set an ownerRef on a resource you can't delete")))
		}).Within(settle).Should(Succeed())
	})
})
