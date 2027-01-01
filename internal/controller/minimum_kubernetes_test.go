/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/skaphos/fathom/internal/probe"
)

// minK8sLabel marks the specs `task test:min-k8s` also runs on the oldest
// supported Kubernetes version (ADR 0011). Together they must create every kind
// of object the operator creates at run time.
const minK8sLabel = "min-k8s"

var _ = Describe("Probe Pod admission", Label(minK8sLabel), func() {
	DescribeTable("the API server accepts a probe Pod for every resolver vantage point",
		func(from probe.DNSSource, nameservers []string) {
			pod, err := probe.Pod(probe.Request{
				Name: "min-k8s-probe", Namespace: "default", Image: "probe:test",
				Mode: probe.ModeDNS, Target: "kubernetes.default.svc.cluster.local.",
				DNSFrom: from, DNSNameservers: nameservers,
				AvoidPodLabels: map[string]string{"k8s-app": "kube-dns"}, TopologyKey: "kubernetes.io/hostname",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(k8sClient.Create(ctx, pod, client.DryRunAll)).To(Succeed())
		},
		Entry("cluster", probe.DNSFromCluster, nil),
		Entry("node", probe.DNSFromNode, nil),
		Entry("explicit", probe.DNSFromExplicit, []string{"10.0.0.10"}),
	)
})
