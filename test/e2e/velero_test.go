/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package e2e

import (
	"os/exec"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/skaphos/fathom/test/utils"
)

const (
	veleroSamplePath = "config/samples/fathom_v1_addoncheck_velero.yaml"
	veleroSampleName = "velero-sample"
	veleroSampleNS   = "default"
	veleroAddonNS    = "velero"
	// veleroSchedule is the chart's <fullname>-<key> name for the helmfile
	// fixture's `e2e` schedule.
	veleroSchedule       = "velero-e2e"
	veleroPausedSchedule = "velero-paused"
)

// veleroCRDs are the CRDs the Velero server requires at startup.
var veleroCRDs = []string{
	"backuprepositories.velero.io",
	"backups.velero.io",
	"backupstoragelocations.velero.io",
	"datadownloads.velero.io",
	"datauploads.velero.io",
	"deletebackuprequests.velero.io",
	"downloadrequests.velero.io",
	"podvolumebackups.velero.io",
	"podvolumerestores.velero.io",
	"restores.velero.io",
	"schedules.velero.io",
	"serverstatusrequests.velero.io",
	"volumesnapshotlocations.velero.io",
}

var _ = Describe("velero AddonCheck", Ordered, Label("velero"), func() {
	BeforeAll(func() {
		By("clearing any prior velero AddonCheck state")
		_, deleteErr := utils.Run(exec.Command("kubectl", "delete", "-f", veleroSamplePath,
			"--ignore-not-found=true", "--wait=true"))
		Expect(deleteErr).NotTo(HaveOccurred(), "a surviving check would keep its old status")

		// The sample runs every 5m, so wait for Velero to reach the state the
		// specs assert before the first run rather than polling for a second one.
		By("waiting for the fixture Schedule to produce a completed Backup")
		Eventually(func(g Gomega) {
			out, err := utils.Run(exec.Command("kubectl", "get", "backups.velero.io", "-n", veleroAddonNS,
				"-l", "velero.io/schedule-name="+veleroSchedule, "-o", "jsonpath={.items[*].status.phase}"))
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(strings.Fields(out)).To(ContainElement("Completed"), "backup phases: %q", out)
		}, 6*time.Minute, 5*time.Second).Should(Succeed())

		By("waiting for the BackupStorageLocation to be Available")
		_, err := utils.Run(exec.Command("kubectl", "wait", "backupstoragelocations.velero.io/default",
			"-n", veleroAddonNS, "--for=jsonpath={.status.phase}=Available", "--timeout=2m"))
		Expect(err).NotTo(HaveOccurred())

		By("applying the velero AddonCheck sample")
		_, err = utils.Run(exec.Command("kubectl", "apply", "-f", veleroSamplePath))
		Expect(err).NotTo(HaveOccurred(), "Failed to apply velero AddonCheck sample")
	})

	AfterAll(func() {
		By("cleaning up the velero AddonCheck")
		_, _ = utils.Run(exec.Command("kubectl", "delete", "-f", veleroSamplePath, "--ignore-not-found=true"))
	})

	AfterEach(func() {
		if !CurrentSpecReport().Failed() {
			return
		}
		dumpAddonCheckDiagnostics(veleroSampleName, veleroSampleNS)
		By("dumping Velero state")
		for _, args := range [][]string{
			{"get", "backupstoragelocations.velero.io,schedules.velero.io,backups.velero.io,pods", "-n", veleroAddonNS, "-o", "wide"},
			{"describe", "backupstoragelocations.velero.io", "-n", veleroAddonNS},
			{"logs", "deployment/velero", "-n", veleroAddonNS, "--tail=100"},
		} {
			if out, err := utils.Run(exec.Command("kubectl", args...)); err == nil {
				GinkgoWriter.Println(out)
			}
		}
	})

	It("should pass the install, its storage, and the schedule that backs up", func() {
		want := []struct{ family, kind, name string }{
			{"system_health", "Deployment", "velero"},
			{"storage_health", "BackupStorageLocation", "default"},
		}
		for _, crd := range veleroCRDs {
			want = append(want, struct{ family, kind, name string }{"system_health", "CustomResourceDefinition", crd})
		}
		Eventually(func(g Gomega) {
			report, err := latestHealthReport(veleroSampleName, veleroSampleNS)
			g.Expect(err).NotTo(HaveOccurred(), "failed to fetch latest HealthReport")
			// An Error anywhere means a read failed, for example for a missing grant.
			for i := range report.Spec.Checks {
				c := &report.Spec.Checks[i]
				if c.Result == "Error" {
					stopOnTerminalResult(c, c.Family, c.TargetRef.Kind+"/"+c.TargetRef.Name)
				}
			}
			for _, w := range want {
				c := findCheck(report, w.family, w.kind, w.name)
				stopOnTerminalResult(c, w.family, w.kind+"/"+w.name)
				g.Expect(c).NotTo(BeNil(), "%s check missing for %s %s", w.family, w.kind, w.name)
				g.Expect(c.Result).To(Equal("Pass"), "%s %s %s: %s", w.family, w.kind, w.name, c.Summary)
			}

			backup := findCheck(report, "backup_health", "Schedule", veleroSchedule)
			stopOnTerminalResult(backup, "backup_health", "Schedule/"+veleroSchedule)
			g.Expect(backup).NotTo(BeNil(), "backup_health check missing for Schedule %s", veleroSchedule)
			g.Expect(backup.Result).To(Equal("Pass"), backup.Summary)
			g.Expect(backup.Summary).To(ContainSubstring("Completed"))
			g.Expect(backup.Details).To(HaveKey("lastUsableRun"))
		}, 3*time.Minute, 5*time.Second).Should(Succeed())
	})

	It("should warn about the paused schedule", func() {
		Eventually(func(g Gomega) {
			report, err := latestHealthReport(veleroSampleName, veleroSampleNS)
			g.Expect(err).NotTo(HaveOccurred(), "failed to fetch latest HealthReport")
			c := findCheck(report, "backup_health", "Schedule", veleroPausedSchedule)
			stopOnTerminalResult(c, "backup_health", "Schedule/"+veleroPausedSchedule)
			g.Expect(c).NotTo(BeNil(), "backup_health check missing for Schedule %s", veleroPausedSchedule)
			g.Expect(c.Result).To(Equal("Warn"), c.Summary)
			g.Expect(c.Summary).To(ContainSubstring("paused"))
		}, 3*time.Minute, 5*time.Second).Should(Succeed())
	})

	It("should report Ready=True on the AddonCheck", func() {
		Eventually(func(g Gomega) {
			ready, err := addonCheckReadyTrue(veleroSampleName, veleroSampleNS)
			g.Expect(err).NotTo(HaveOccurred(), "failed to fetch AddonCheck status")
			g.Expect(ready).To(BeTrue(), "AddonCheck %s/%s did not reach Ready=True", veleroSampleNS, veleroSampleName)
		}, 3*time.Minute, 5*time.Second).Should(Succeed())
	})
})
