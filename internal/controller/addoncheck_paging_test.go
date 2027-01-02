/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"context"
	"fmt"
	"strconv"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/skaphos/fathom/internal/adapter/declarative"
	"github.com/skaphos/fathom/internal/adapter/impersonation"
	"github.com/skaphos/fathom/pkg/adapter"
)

// An operator running outside a cluster has a cache-backed manager client, and
// the cache cannot page. Handing that client to adapters turned every typed list
// into an Error, even an empty one.
var _ = Describe("AddonCheck adapters on a local run", func() {
	It("read every object although the manager client is cached", func() {
		DeferCleanup(impersonation.SetRunningInClusterForTest(false))

		unthrottled := rest.CopyConfig(cfg)
		unthrottled.QPS = -1
		direct, err := client.New(unthrottled, client.Options{Scheme: scheme.Scheme})
		Expect(err).NotTo(HaveOccurred())

		mgr, err := ctrl.NewManager(cfg, ctrl.Options{
			Scheme: scheme.Scheme, Metrics: metricsserver.Options{BindAddress: "0"},
		})
		Expect(err).NotTo(HaveOccurred())
		mgrCtx, stop := context.WithCancel(ctx)
		stopped := make(chan error, 1)
		go func() { stopped <- mgr.Start(mgrCtx) }()
		DeferCleanup(func() {
			stop()
			Eventually(stopped, 30*time.Second).Should(Receive(Succeed()))
		})
		Expect(mgr.GetCache().WaitForCacheSync(mgrCtx)).To(BeTrue())

		r := &AddonCheckReconciler{Client: mgr.GetClient(), AddonClients: impersonation.New(mgr), LocalClient: direct}
		runClient, err := r.adapterClient(ctx, "paged")
		Expect(err).NotTo(HaveOccurred())

		engine := declarative.MustEngine(declarative.AddonDefinition{
			AddonType: "paged", AdapterVersion: "0.1.0",
			Families: []declarative.FamilyDefinition{{
				Name: "pods", DefaultEnabled: true,
				PodProjections: []declarative.PodProjectionCheck{{
					Selector: map[string]string{"paging-test": "true"}, VolumeName: "token",
				}},
			}},
		})
		matched := func() string {
			result, err := engine.Run(ctx, adapter.Request{Client: runClient, Logger: ctrl.Log})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.Checks).To(HaveLen(1))
			Expect(result.Checks[0].Outcome).NotTo(Equal(adapter.OutcomeError), result.Checks[0].Summary)
			if result.Checks[0].Outcome == adapter.OutcomeSkipped {
				return "0"
			}
			return result.Checks[0].Details["matchedPods"]
		}

		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "paging-"}}
		Expect(direct.Create(ctx, ns)).To(Succeed())
		DeferCleanup(func() {
			Expect(direct.DeleteAllOf(ctx, &corev1.Pod{}, client.InNamespace(ns.Name), client.GracePeriodSeconds(0))).To(Succeed())
			Expect(direct.Delete(ctx, ns)).To(Succeed())
		})
		created := 0
		// 501 is one more than a page, which the cache would also cut short.
		for _, total := range []int{0, 1, 501} {
			for ; created < total; created++ {
				Expect(direct.Create(ctx, &corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{
						Name: fmt.Sprintf("p%d", created), Namespace: ns.Name,
						Labels: map[string]string{"paging-test": "true"},
					},
					Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "none"}}},
				})).To(Succeed())
			}
			Expect(matched()).To(Equal(strconv.Itoa(total)))
		}
	})
})
