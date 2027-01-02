/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package e2e

import (
	"fmt"
	"os/exec"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/skaphos/fathom/test/utils"
)

const (
	promOpSamplePath  = "config/samples/fathom_v1_addoncheck_prometheus_operator.yaml"
	promOpSampleName  = "prometheus-operator-sample"
	promOpSampleNS    = "default"
	promOpAddonNS     = "monitoring"
	promOpDeployment  = "kube-prometheus-stack-operator"
	promOpWebhookName = "kube-prometheus-stack-admission"
	promOpBrokenName  = "prometheus-operator-broken"
	promOpBrokenNS    = "prometheus-operator-broken"
)

// promOpBrokenManifest is an Alertmanager whose pod can never be scheduled, and
// a check scoped to its namespace.
const promOpBrokenManifest = `
apiVersion: v1
kind: Namespace
metadata:
  name: prometheus-operator-broken
---
apiVersion: monitoring.coreos.com/v1
kind: Alertmanager
metadata:
  name: broken
  namespace: prometheus-operator-broken
spec:
  replicas: 1
  nodeSelector:
    fathom.skaphos.io/no-such-node: "true"
`

const promOpBrokenCheck = `
apiVersion: fathom.skaphos.io/v1
kind: AddonCheck
metadata:
  name: prometheus-operator-broken
  namespace: prometheus-operator-broken
spec:
  addonType: prometheus-operator
  policy:
    instance_health:
      enabled: true
      namespaces:
        - prometheus-operator-broken
`

func applyPromOpManifest(manifest string) {
	GinkgoHelper()
	cmd := exec.Command("kubectl", "apply", "-f", "-")
	cmd.Stdin = strings.NewReader(manifest)
	_, err := utils.Run(cmd)
	Expect(err).NotTo(HaveOccurred(), "failed to apply manifest")
}

// waitForPromOpCondition waits for target to report conditionType=status, for
// whatever is left until deadline.
func waitForPromOpCondition(target, namespace, conditionType, status string, deadline time.Time) {
	GinkgoHelper()
	By(fmt.Sprintf("waiting for %s to report %s=%s", target, conditionType, status))
	// kubectl reads a negative timeout as a week, so always leave one second.
	remaining := max(time.Until(deadline).Round(time.Second), time.Second)
	_, err := utils.Run(exec.Command("kubectl", "wait", "--for=condition="+conditionType+"="+status,
		target, "-n", namespace, "--timeout="+remaining.String()))
	Expect(err).NotTo(HaveOccurred(), "%s did not report %s=%s", target, conditionType, status)
}

// promOpInstances are the custom resources the kube-prometheus-stack fixture
// creates, as kind -> name.
var promOpInstances = map[string]string{
	"Prometheus":   "kube-prometheus-stack-prometheus",
	"Alertmanager": "kube-prometheus-stack-alertmanager",
}

var promOpCRDs = []string{
	"prometheuses.monitoring.coreos.com",
	"alertmanagers.monitoring.coreos.com",
	"alertmanagerconfigs.monitoring.coreos.com",
	"servicemonitors.monitoring.coreos.com",
	"podmonitors.monitoring.coreos.com",
	"probes.monitoring.coreos.com",
	"prometheusrules.monitoring.coreos.com",
	"prometheusagents.monitoring.coreos.com",
	"thanosrulers.monitoring.coreos.com",
	"scrapeconfigs.monitoring.coreos.com",
}

var _ = Describe("prometheus-operator AddonCheck", Ordered, Label("prometheus-operator"), func() {
	BeforeAll(func() {
		By("clearing any prior prometheus-operator AddonCheck state")
		cmd := exec.Command("kubectl", "delete", "-f", promOpSamplePath,
			"--ignore-not-found=true", "--wait=true")
		_, err := utils.Run(cmd)
		Expect(err).NotTo(HaveOccurred(), "a surviving check would keep its old status")
		cmd = exec.Command("kubectl", "delete", "namespace", promOpBrokenNS, "--ignore-not-found=true", "--wait=true")
		_, err = utils.Run(cmd)
		Expect(err).NotTo(HaveOccurred(), "a surviving check would keep its old status")

		// The operator creates the StatefulSets after helmfile returns. A run
		// before their pods are ready would record a correct Fail that stands
		// until spec.interval elapses. All waits share one deadline.
		deadline := time.Now().Add(5 * time.Minute)
		for _, target := range []string{
			"prometheuses.monitoring.coreos.com/" + promOpInstances["Prometheus"],
			"alertmanagers.monitoring.coreos.com/" + promOpInstances["Alertmanager"],
		} {
			waitForPromOpCondition(target, promOpAddonNS, "Reconciled", "True", deadline)
			waitForPromOpCondition(target, promOpAddonNS, "Available", "True", deadline)
		}

		By("applying the prometheus-operator AddonCheck sample")
		cmd = exec.Command("kubectl", "apply", "-f", promOpSamplePath)
		_, err = utils.Run(cmd)
		Expect(err).NotTo(HaveOccurred(), "Failed to apply prometheus-operator AddonCheck sample")
	})

	AfterAll(func() {
		By("cleaning up the prometheus-operator AddonCheck")
		cmd := exec.Command("kubectl", "delete", "-f", promOpSamplePath, "--ignore-not-found=true")
		_, _ = utils.Run(cmd)
		cmd = exec.Command("kubectl", "delete", "namespace", promOpBrokenNS, "--ignore-not-found=true", "--wait=false")
		_, _ = utils.Run(cmd)
	})

	AfterEach(func() {
		if !CurrentSpecReport().Failed() {
			return
		}
		dumpAddonCheckDiagnostics(promOpSampleName, promOpSampleNS)
		dumpAddonCheckDiagnostics(promOpBrokenName, promOpBrokenNS)
	})

	expectPass := func(g Gomega, c *checkResult, family, label string) {
		stopOnTerminalResult(c, family, label)
		g.Expect(c).NotTo(BeNil(), "%s check missing for %s", family, label)
		g.Expect(c.Result).To(Equal("Pass"), "%s %s: got %q with summary %q", family, label, c.Result, c.Summary)
	}

	It("should report system_health Pass for the operator and its admission webhooks", func() {
		verify := func(g Gomega) {
			report, err := latestHealthReport(promOpSampleName, promOpSampleNS)
			g.Expect(err).NotTo(HaveOccurred(), "failed to fetch latest HealthReport")

			deployment := findCheck(report, "system_health", "Deployment", promOpDeployment)
			expectPass(g, deployment, "system_health", "Deployment/"+promOpDeployment)
			g.Expect(deployment.TargetRef.Namespace).To(Equal(promOpAddonNS))
			for _, kind := range []string{"ValidatingWebhookConfiguration", "MutatingWebhookConfiguration"} {
				expectPass(g, findCheck(report, "system_health", kind, promOpWebhookName),
					"system_health", kind+"/"+promOpWebhookName)
			}
		}
		Eventually(verify, 3*time.Minute, 5*time.Second).Should(Succeed())
	})

	It("should report crd_health Pass for the monitoring.coreos.com CRDs", func() {
		verify := func(g Gomega) {
			report, err := latestHealthReport(promOpSampleName, promOpSampleNS)
			g.Expect(err).NotTo(HaveOccurred(), "failed to fetch latest HealthReport")
			for _, name := range promOpCRDs {
				expectPass(g, findCheck(report, "crd_health", "CustomResourceDefinition", name), "crd_health", "CRD/"+name)
			}
		}
		Eventually(verify, 3*time.Minute, 5*time.Second).Should(Succeed())
	})

	It("should score both conditions of the live Prometheus and Alertmanager", func() {
		verify := func(g Gomega) {
			report, err := latestHealthReport(promOpSampleName, promOpSampleNS)
			g.Expect(err).NotTo(HaveOccurred(), "failed to fetch latest HealthReport")
			for kind, name := range promOpInstances {
				for _, condition := range []string{"Reconciled", "Available"} {
					expectPass(g, findCheckByDetail(report, "instance_health", kind, name, "conditionType", condition),
						"instance_health", kind+"/"+name+" "+condition)
				}
			}
		}
		Eventually(verify, 3*time.Minute, 5*time.Second).Should(Succeed())
	})

	It("should emit Skipped instance_health for kinds with no objects", func() {
		verify := func(g Gomega) {
			report, err := latestHealthReport(promOpSampleName, promOpSampleNS)
			g.Expect(err).NotTo(HaveOccurred(), "failed to fetch latest HealthReport")
			for listName, kind := range map[string]string{
				"prometheusagents": "PrometheusAgent",
				"thanosrulers":     "ThanosRuler",
			} {
				c := findCheck(report, "instance_health", kind, listName)
				g.Expect(c).NotTo(BeNil(), "instance_health Skipped entry %s missing", listName)
				g.Expect(c.Result).To(Equal("Skipped"), "instance_health %s: got %q with summary %q",
					listName, c.Result, c.Summary)
			}
		}
		Eventually(verify, 3*time.Minute, 5*time.Second).Should(Succeed())
	})

	It("should report Ready=True on the AddonCheck", func() {
		verify := func(g Gomega) {
			ready, err := addonCheckReadyTrue(promOpSampleName, promOpSampleNS)
			g.Expect(err).NotTo(HaveOccurred(), "failed to fetch AddonCheck status")
			g.Expect(ready).To(BeTrue(), "AddonCheck %s/%s did not reach Ready=True", promOpSampleNS, promOpSampleName)
		}
		Eventually(verify, 3*time.Minute, 5*time.Second).Should(Succeed())
	})

	It("should report no Error result and grade the operator Pods under its own role", func() {
		eventuallyNoErrorResults(promOpSampleName, promOpSampleNS, func(g Gomega, report healthReport) {
			expectPodResults(g, report, "system_health", promOpAddonNS, "prometheus-operator")
		})
	})

	It("should report Fail for an Alertmanager whose pod cannot become ready", func() {
		applyPromOpManifest(promOpBrokenManifest)
		deadline := time.Now().Add(2 * time.Minute)
		const target = "alertmanagers.monitoring.coreos.com/broken"
		waitForPromOpCondition(target, promOpBrokenNS, "Reconciled", "True", deadline)
		waitForPromOpCondition(target, promOpBrokenNS, "Available", "False", deadline)
		applyPromOpManifest(promOpBrokenCheck)

		verify := func(g Gomega) {
			report, err := latestHealthReport(promOpBrokenName, promOpBrokenNS)
			g.Expect(err).NotTo(HaveOccurred(), "failed to fetch latest HealthReport")
			expectNoErrorResults(g, report)
			available := findCheckByDetail(report, "instance_health", "Alertmanager", "broken", "conditionType", "Available")
			g.Expect(available).NotTo(BeNil(), "Available check missing for the broken Alertmanager")
			g.Expect(available.Result).To(Equal("Fail"), "summary %q", available.Summary)
			g.Expect(available.Details["status"]).To(Equal("False"))
			expectPass(g, findCheckByDetail(report, "instance_health", "Alertmanager", "broken", "conditionType", "Reconciled"),
				"instance_health", "Alertmanager/broken Reconciled")
		}
		Eventually(verify, 2*time.Minute, 5*time.Second).Should(Succeed())
	})
})
