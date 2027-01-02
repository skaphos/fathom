/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package e2e

import (
	"fmt"
	"os/exec"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/skaphos/fathom/test/utils"
)

const (
	certManagerSamplePath = "config/samples/fathom_v1_addoncheck.yaml"
	certManagerSampleName = "addoncheck-sample"
	certManagerSampleNS   = "default"
	certManagerAddonNS    = "cert-manager"
)

// certManagerSystemHealthPasses lists the targets the cert-manager
// system_health family must report Pass on against a vanilla helmfile
// install. Cluster-scoped targets have an empty expected namespace. The
// adapter also emits Pod-level checks per Deployment, whose names are
// non-deterministic; they are asserted by component instead.
var certManagerSystemHealthPasses = []struct {
	kind      string
	name      string
	namespace string
}{
	{"Deployment", "cert-manager", certManagerAddonNS},
	{"Deployment", "cert-manager-webhook", certManagerAddonNS},
	{"Deployment", "cert-manager-cainjector", certManagerAddonNS},
	{"Service", "cert-manager-webhook", certManagerAddonNS},
	{"ValidatingWebhookConfiguration", "cert-manager-webhook", ""},
	{"MutatingWebhookConfiguration", "cert-manager-webhook", ""},
	{"CustomResourceDefinition", "certificates.cert-manager.io", ""},
	{"CustomResourceDefinition", "certificaterequests.cert-manager.io", ""},
	{"CustomResourceDefinition", "challenges.acme.cert-manager.io", ""},
	{"CustomResourceDefinition", "clusterissuers.cert-manager.io", ""},
	{"CustomResourceDefinition", "issuers.cert-manager.io", ""},
	{"CustomResourceDefinition", "orders.acme.cert-manager.io", ""},
	// The sample sets webhookProbe, so the adapter also creates an Issuer and a
	// Certificate with a server-side dry run and reports both as this target.
	{"Certificate", "fathom-webhook-probe", certManagerAddonNS},
}

var _ = Describe("cert-manager AddonCheck", Ordered, Label(utils.CoreLabel, "cert-manager"), func() {
	// Delete-then-apply ensures every run starts from a fresh CR, which
	// triggers an immediate on-create reconcile and clears stale
	// HealthReports from previous iterations on a reused cluster.
	BeforeAll(func() {
		By("clearing any prior cert-manager AddonCheck state")
		cmd := exec.Command("kubectl", "delete", "-f", certManagerSamplePath,
			"--ignore-not-found=true", "--wait=true")
		_, err := utils.Run(cmd)
		Expect(err).NotTo(HaveOccurred(), "a surviving check would keep its old status")

		By("applying the cert-manager AddonCheck sample")
		cmd = exec.Command("kubectl", "apply", "-f", certManagerSamplePath)
		_, err = utils.Run(cmd)
		Expect(err).NotTo(HaveOccurred(), "Failed to apply cert-manager AddonCheck sample")
	})

	AfterAll(func() {
		By("cleaning up the cert-manager AddonCheck")
		cmd := exec.Command("kubectl", "delete", "-f", certManagerSamplePath, "--ignore-not-found=true")
		_, _ = utils.Run(cmd)
	})

	AfterEach(func() {
		if !CurrentSpecReport().Failed() {
			return
		}
		dumpAddonCheckDiagnostics(certManagerSampleName, certManagerSampleNS)
	})

	It("should produce a HealthReport with system_health Pass for required components", func() {
		var latestReport healthReport
		verify := func(g Gomega) {
			report, err := latestHealthReport(certManagerSampleName, certManagerSampleNS)
			g.Expect(err).NotTo(HaveOccurred(), "failed to fetch latest HealthReport")
			latestReport = report

			for _, want := range certManagerSystemHealthPasses {
				c := findCheck(report, "system_health", want.kind, want.name)
				stopOnTerminalResult(c, "system_health", fmt.Sprintf("%s/%s", want.kind, want.name))
				g.Expect(c).NotTo(BeNil(),
					"system_health check missing for %s/%s in HealthReport %q",
					want.kind, want.name, report.Metadata.Name)
				g.Expect(c.Result).To(Equal("Pass"),
					"system_health check for %s/%s: got %q with summary %q",
					want.kind, want.name, c.Result, c.Summary)
				g.Expect(c.TargetRef.Namespace).To(Equal(want.namespace),
					"system_health check for %s/%s: expected namespace %q, got %q",
					want.kind, want.name, want.namespace, c.TargetRef.Namespace)
			}
		}
		Eventually(verify, 3*time.Minute, 5*time.Second).Should(Succeed(),
			"cert-manager system_health checks did not reach Pass within timeout")

		By(fmt.Sprintf("observed HealthReport %q with system_health Pass for required components",
			latestReport.Metadata.Name))
	})

	It("should emit Skipped entries for empty Issuer and Certificate lists", func() {
		// The helmfile fixture installs cert-manager but never creates
		// Issuers, ClusterIssuers, or Certificates, so the adapter's
		// empty-cluster contract is Skipped. SKA-428 ensures the Skipped
		// entries are attributed to the policy family that gated them
		// (issuer_health / certificate_health), not to system_health.
		verify := func(g Gomega) {
			report, err := latestHealthReport(certManagerSampleName, certManagerSampleNS)
			g.Expect(err).NotTo(HaveOccurred(), "failed to fetch latest HealthReport")

			issuer := findCheck(report, "issuer_health", "Issuer", "issuers")
			g.Expect(issuer).NotTo(BeNil(),
				"empty-cluster Skipped entry for Issuer/issuers under family=issuer_health missing from HealthReport %q",
				report.Metadata.Name)
			g.Expect(issuer.Result).To(Equal("Skipped"),
				"Issuer/issuers on empty cluster: got %q with summary %q",
				issuer.Result, issuer.Summary)

			cert := findCheck(report, "certificate_health", "Certificate", "certificates")
			g.Expect(cert).NotTo(BeNil(),
				"empty-cluster Skipped entry for Certificate/certificates under family=certificate_health missing from HealthReport %q",
				report.Metadata.Name)
			g.Expect(cert.Result).To(Equal("Skipped"),
				"Certificate/certificates on empty cluster: got %q with summary %q",
				cert.Result, cert.Summary)
		}
		Eventually(verify, 3*time.Minute, 5*time.Second).Should(Succeed())
	})

	It("should report Ready=True on the AddonCheck", func() {
		verify := func(g Gomega) {
			ready, err := addonCheckReadyTrue(certManagerSampleName, certManagerSampleNS)
			g.Expect(err).NotTo(HaveOccurred(), "failed to fetch AddonCheck status")
			g.Expect(ready).To(BeTrue(), "AddonCheck %s/%s did not reach Ready=True",
				certManagerSampleNS, certManagerSampleName)
		}
		Eventually(verify, 3*time.Minute, 5*time.Second).Should(Succeed())
	})

	It("should read every target, including Pods, under its own role", func() {
		// issuer_health lists ClusterIssuers too, but an empty list reports
		// nothing, so only a refused one would show, as an Error.
		eventuallyNoErrorResults(certManagerSampleName, certManagerSampleNS, func(g Gomega, report healthReport) {
			for _, component := range []string{"cert-manager", "cert-manager-webhook", "cert-manager-cainjector"} {
				expectPodResults(g, report, "system_health", certManagerAddonNS, component)
			}
		})
	})
})
