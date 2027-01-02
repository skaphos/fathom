/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"helm.sh/helm/v4/pkg/action"
	chartcommon "helm.sh/helm/v4/pkg/chart/common"
	kubefake "helm.sh/helm/v4/pkg/kube/fake"
	releasev1 "helm.sh/helm/v4/pkg/release/v1"
	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/tools/leaderelection/resourcelock"
	"sigs.k8s.io/controller-runtime/pkg/client"

	helmchart "github.com/skaphos/fathom/deploy/helm"
	"github.com/skaphos/fathom/internal/probe"
)

// minK8sLabel marks the specs `task test:min-k8s` also runs on the oldest
// supported Kubernetes version (ADR 0011). Together they submit everything
// Fathom installs and every kind of object the operator creates at run time.
// envtest has no controllers or kubelet, so this proves the API server accepts
// the objects, not that anything runs.
const minK8sLabel = "min-k8s"

var _ = Describe("API server under test", Label(minK8sLabel), func() {
	It("is the Kubernetes version the task asked for", func() {
		want := os.Getenv("FATHOM_EXPECT_K8S_VERSION")
		if want == "" {
			Skip("FATHOM_EXPECT_K8S_VERSION is not set; the test tasks set it")
		}
		clientset, err := kubernetes.NewForConfig(cfg)
		Expect(err).NotTo(HaveOccurred())
		server, err := clientset.Discovery().ServerVersion()
		Expect(err).NotTo(HaveOccurred())
		// want may name a patch: 1.35.0.
		Expect(want+".").To(HavePrefix(server.Major+"."+server.Minor+"."), "the server reports %s", server.GitVersion)
	})
})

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

var _ = Describe("Manager bookkeeping objects", Label(minK8sLabel), func() {
	It("records Events and holds the leader election Lease", func() {
		clientset, err := kubernetes.NewForConfig(cfg)
		Expect(err).NotTo(HaveOccurred())

		broadcaster := events.NewBroadcaster(&events.EventSinkImpl{Interface: clientset.EventsV1()})
		DeferCleanup(broadcaster.Shutdown)
		Expect(broadcaster.StartRecordingToSinkWithContext(ctx)).To(Succeed())
		subject := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "min-k8s-event", Namespace: "default"}}
		broadcaster.NewRecorder(scheme.Scheme, "min-k8s").
			Eventf(subject, nil, corev1.EventTypeNormal, "MinimumKubernetes", "Test", "accepted")
		Eventually(func(g Gomega) {
			list := &eventsv1.EventList{}
			g.Expect(k8sClient.List(ctx, list, client.InNamespace("default"))).To(Succeed())
			g.Expect(slices.ContainsFunc(list.Items, func(e eventsv1.Event) bool { return e.Regarding.Name == subject.Name })).To(BeTrue())
		}).Within(10 * time.Second).Should(Succeed())

		lock, err := resourcelock.New(resourcelock.LeasesResourceLock, "default", "min-k8s-lease",
			clientset.CoreV1(), clientset.CoordinationV1(), resourcelock.ResourceLockConfig{Identity: "min-k8s"})
		Expect(err).NotTo(HaveOccurred())
		now := metav1.Now()
		Expect(lock.Create(ctx, resourcelock.LeaderElectionRecord{HolderIdentity: "min-k8s", LeaseDurationSeconds: 15, AcquireTime: now, RenewTime: now})).To(Succeed())
	})
})

var _ = Describe("Helm chart objects", Label(minK8sLabel), func() {
	It("are all accepted with the chart's default values", func() {
		objects := renderChart()
		kinds := map[string]bool{}
		for _, obj := range objects {
			kinds[obj.GetKind()] = true
			if mapping, err := k8sClient.RESTMapper().RESTMapping(obj.GroupVersionKind().GroupKind(), obj.GroupVersionKind().Version); err == nil &&
				mapping.Scope.Name() == "namespace" && obj.GetNamespace() == "" {
				obj.SetNamespace("default")
			}
			Expect(k8sClient.Create(ctx, obj, client.DryRunAll)).To(Succeed(), "%s %s", obj.GetKind(), obj.GetName())
		}
		// An empty or partial render must not pass.
		Expect(kinds).To(And(HaveKey("Deployment"), HaveKey("Service"), HaveKey("ServiceAccount"),
			HaveKey("ClusterRole"), HaveKey("ClusterRoleBinding"), HaveKey("Role"), HaveKey("RoleBinding")))
	})
})

var _ = Describe("CRD manifests", Label(minK8sLabel), func() {
	paths, err := filepath.Glob(filepath.Join("..", "..", "config", "crd", "bases", "*.yaml"))
	if err != nil {
		panic(err)
	}

	// envtest decodes the manifests into Go types and installs them without
	// strict validation, so on its own it hides fields the server does not know.
	It("reach the server with every field intact", func() {
		Expect(paths).To(HaveLen(9))
		for _, path := range paths {
			Expect(submitCRD(readObjects(path)[0])).To(Succeed(), filepath.Base(path))
		}
	})

	DescribeTable("are refused when they carry a field the server does not know",
		func(fields ...string) {
			crd := readObjects(filepath.Join("..", "..", "config", "crd", "bases", "fathom.skaphos.io_dnschecks.yaml"))[0]
			versions, _, err := unstructured.NestedSlice(crd.Object, "spec", "versions")
			Expect(err).NotTo(HaveOccurred())
			parent := versions[0].(map[string]any)
			for _, f := range fields {
				parent = parent[f].(map[string]any)
			}
			parent["x-fathom-unknown"] = true
			Expect(unstructured.SetNestedSlice(crd.Object, versions, "spec", "versions")).To(Succeed())
			Expect(submitCRD(crd)).To(MatchError(ContainSubstring("x-fathom-unknown")))
		},
		Entry("on a version"),
		Entry("in a property schema", "schema", "openAPIV3Schema", "properties", "spec"),
		// Array item schemas have their own JSON decoder, which strict
		// validation does not reach into.
		Entry("in an array item schema", "schema", "openAPIV3Schema", "properties", "spec", "properties", "targets", "items"),
	)
})

// submitCRD dry-runs a raw CRD manifest against the installed CRD and fails if
// the server refuses it or returns it without something that was submitted.
func submitCRD(crd *unstructured.Unstructured) error {
	installed := &unstructured.Unstructured{}
	installed.SetGroupVersionKind(crd.GroupVersionKind())
	if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(crd), installed); err != nil {
		return err
	}
	submitted := crd.DeepCopy()
	crd.SetResourceVersion(installed.GetResourceVersion())
	if err := k8sClient.Update(ctx, crd, client.DryRunAll); err != nil {
		return err
	}
	if dropped := droppedFields("", submitted.Object, crd.Object); len(dropped) > 0 {
		return fmt.Errorf("the server dropped or changed %s", strings.Join(dropped, ", "))
	}
	return nil
}

// droppedFields lists the paths in want that got lacks or holds differently.
// Extra fields in got are the server's defaults.
func droppedFields(path string, want, got any) []string {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return []string{path}
		}
		var out []string
		for _, k := range slices.Sorted(maps.Keys(w)) {
			if _, ok := g[k]; !ok {
				out = append(out, path+"."+k)
				continue
			}
			out = append(out, droppedFields(path+"."+k, w[k], g[k])...)
		}
		return out
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return []string{path}
		}
		var out []string
		for i := range w {
			out = append(out, droppedFields(fmt.Sprintf("%s[%d]", path, i), w[i], g[i])...)
		}
		return out
	default:
		if fmt.Sprint(want) != fmt.Sprint(got) {
			return []string{path}
		}
		return nil
	}
}

// renderChart renders the chart fathomctl embeds, with its default values, for
// the version of the API server under test.
func renderChart() []*unstructured.Unstructured {
	GinkgoHelper()
	chart, err := helmchart.Load("1.0.0")
	Expect(err).NotTo(HaveOccurred())
	clientset, err := kubernetes.NewForConfig(cfg)
	Expect(err).NotTo(HaveOccurred())
	server, err := clientset.Discovery().ServerVersion()
	Expect(err).NotTo(HaveOccurred())

	helm := action.NewConfiguration(action.ConfigurationSetLogger(slog.DiscardHandler))
	helm.KubeClient = &kubefake.PrintingKubeClient{Out: io.Discard}
	install := action.NewInstall(helm)
	install.DryRunStrategy = action.DryRunClient
	install.ReleaseName, install.Namespace = "fathom", "default"
	install.SkipCRDs, install.Replace = true, true
	install.KubeVersion = &chartcommon.KubeVersion{Version: server.GitVersion, Major: server.Major, Minor: server.Minor}
	rendered, err := install.RunWithContext(ctx, chart, nil)
	Expect(err).NotTo(HaveOccurred())
	rel, ok := rendered.(*releasev1.Release)
	Expect(ok).To(BeTrue(), "unexpected Helm release type %T", rendered)
	return decodeObjects(strings.NewReader(rel.Manifest))
}

func readObjects(path string) []*unstructured.Unstructured {
	GinkgoHelper()
	file, err := os.Open(path)
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = file.Close() }()
	return decodeObjects(file)
}

func decodeObjects(r io.Reader) []*unstructured.Unstructured {
	GinkgoHelper()
	var out []*unstructured.Unstructured
	decoder := yaml.NewYAMLOrJSONDecoder(r, 4096)
	for {
		obj := &unstructured.Unstructured{}
		err := decoder.Decode(&obj.Object)
		if errors.Is(err, io.EOF) {
			return out
		}
		Expect(err).NotTo(HaveOccurred())
		if len(obj.Object) > 0 {
			out = append(out, obj)
		}
	}
}
