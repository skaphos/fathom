/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	fathomv1 "github.com/skaphos/fathom/api/v1"
)

var _ = Describe("DNSCheck run-now trigger", func() {
	It("records a due token once and never clears it", func() {
		ns := newDNSNamespace(ctx)
		check := createDNSCheck(ctx, ns, "runnow", fathomv1.DNSCheckSpec{
			Targets: []fathomv1.DNSTarget{{Name: "a.example.com", RecordType: fathomv1.DNSRecordA}},
		})
		launcher := &fakeDNSLauncher{}
		clock := newDNSTestClock()
		r := newDNSCheckReconciler(launcher, 4)
		r.Clock = clock.Now

		reconcileDNSCheck(ctx, r, check)
		Expect(launcher.launches()).To(Equal(1))
		Expect(reloadDNSCheck(ctx, check).Status.LastRunTrigger).To(BeEmpty())

		// A new token runs the check inside its interval, and the run records
		// the token as consumed.
		current := reloadDNSCheck(ctx, check)
		current.Annotations = map[string]string{fathomv1.AnnotationRunNow: "tok-1"}
		Expect(k8sClient.Update(ctx, current)).To(Succeed())
		reconcileDNSCheck(ctx, r, check)
		Expect(launcher.launches()).To(Equal(2), "a fresh run-now token must not wait for the interval")
		Expect(reloadDNSCheck(ctx, check).Status.LastRunTrigger).To(Equal("tok-1"))

		// The same token on a later reconcile fires nothing: consume-once.
		reconcileDNSCheck(ctx, r, check)
		Expect(launcher.launches()).To(Equal(2), "a consumed token must not run the check again")
		Expect(reloadDNSCheck(ctx, check).Status.LastRunTrigger).To(Equal("tok-1"))

		// Removing the annotation is not a trigger, and the cadence-driven run
		// that follows preserves the consumed token, so the same value
		// re-applied later cannot fire again.
		current = reloadDNSCheck(ctx, check)
		current.Annotations = nil
		Expect(k8sClient.Update(ctx, current)).To(Succeed())
		reconcileDNSCheck(ctx, r, check)
		Expect(launcher.launches()).To(Equal(2), "removing the annotation must not run the check")
		clock.Advance(fathomv1.DefaultDNSCheckInterval)
		reconcileDNSCheck(ctx, r, check)
		Expect(launcher.launches()).To(Equal(3))
		Expect(reloadDNSCheck(ctx, check).Status.LastRunTrigger).To(Equal("tok-1"))

		current = reloadDNSCheck(ctx, check)
		current.Annotations = map[string]string{fathomv1.AnnotationRunNow: "tok-1"}
		Expect(k8sClient.Update(ctx, current)).To(Succeed())
		reconcileDNSCheck(ctx, r, check)
		Expect(launcher.launches()).To(Equal(3), "a spent token re-applied must not run the check")
	})
})
