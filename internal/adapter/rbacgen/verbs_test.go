/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package rbacgen_test

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	admissionv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"

	"github.com/skaphos/fathom/internal/adapter/declarative"
	"github.com/skaphos/fathom/internal/adapter/rbacgen"
	"github.com/skaphos/fathom/internal/app"
	"github.com/skaphos/fathom/pkg/adapter"
)

// grant is one (apiGroup, resource, verb) permission.
type grant struct{ group, resource, verb string }

func (g grant) String() string {
	group := g.group
	if group == "" {
		group = "core"
	}
	return fmt.Sprintf("%q on %s/%s", g.verb, group, g.resource)
}

// callRecorder is a client that answers every read with a minimal object and
// records the permission each call needs. A write it does not record fails the
// test, so an adapter cannot start using one unnoticed.
type callRecorder struct {
	client.Client
	t      *testing.T
	scheme *runtime.Scheme
	// absent, when set, is the one resource whose Gets answer NotFound, which
	// drives the fallback reads an adapter makes only when an object is missing.
	absent schema.GroupResource
	calls  map[grant]bool
}

func (c *callRecorder) record(obj runtime.Object, verb string) schema.GroupVersionResource {
	c.t.Helper()
	gvk, err := apiutil.GVKForObject(obj, c.scheme)
	if err != nil {
		c.t.Fatalf("resolve kind of %T: %v", obj, err)
	}
	gvk.Kind = strings.TrimSuffix(gvk.Kind, "List")
	gvr, _ := meta.UnsafeGuessKindToResource(gvk)
	if strings.HasSuffix(gvk.Kind, "way") {
		// The guess turns every trailing y into ies, including Gateway's. Kinds
		// with other irregular plurals need a case here too; a wrong guess shows
		// up as a pair of violations naming the guessed and the declared resource.
		gvr.Resource = strings.ToLower(gvk.Kind) + "s"
	}
	c.calls[grant{gvr.Group, gvr.Resource, verb}] = true
	return gvr
}

func (c *callRecorder) Get(_ context.Context, key client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
	gvr := c.record(obj, "get")
	if gvr.GroupResource() == c.absent {
		return apierrors.NewNotFound(c.absent, key.Name)
	}
	obj.SetNamespace(key.Namespace)
	obj.SetName(key.Name)
	// Just enough content for the adapters to go on to their dependent reads:
	// pods behind a workload, probes behind a Service, a finished probe Pod.
	switch o := obj.(type) {
	case *appsv1.Deployment:
		o.Spec.Selector = &metav1.LabelSelector{}
	case *appsv1.StatefulSet:
		o.Spec.Selector = &metav1.LabelSelector{}
	case *appsv1.DaemonSet:
		o.Spec.Selector = &metav1.LabelSelector{}
		o.Status.DesiredNumberScheduled = 1
	case *admissionv1.MutatingWebhookConfiguration:
		o.Webhooks = []admissionv1.MutatingWebhook{{Name: "item"}}
	case *admissionv1.ValidatingWebhookConfiguration:
		o.Webhooks = []admissionv1.ValidatingWebhook{{Name: "item"}}
	case *corev1.Service:
		o.Spec.ClusterIP = "10.0.0.10"
		o.Spec.Ports = []corev1.ServicePort{{Port: 8080}, {Port: 8081}}
	case *corev1.Pod:
		o.Status.Phase = corev1.PodSucceeded
		o.Status.ContainerStatuses = []corev1.ContainerStatus{{State: corev1.ContainerState{
			Terminated: &corev1.ContainerStateTerminated{Message: `{"outcome":"Pass"}`},
		}}}
	}
	return nil
}

func (c *callRecorder) List(_ context.Context, list client.ObjectList, _ ...client.ListOption) error {
	c.record(list, "list")
	gvk, err := apiutil.GVKForObject(list, c.scheme)
	if err != nil {
		return err
	}
	gvk.Kind = strings.TrimSuffix(gvk.Kind, "List")
	if u, ok := list.(*unstructured.UnstructuredList); ok {
		item := unstructured.Unstructured{}
		item.SetGroupVersionKind(gvk)
		item.SetName("item")
		u.Items = []unstructured.Unstructured{item}
		return nil
	}
	item, err := c.scheme.New(gvk)
	if err != nil {
		return err
	}
	return meta.SetList(list, []runtime.Object{item})
}

func (c *callRecorder) Create(_ context.Context, obj client.Object, _ ...client.CreateOption) error {
	c.record(obj, "create")
	return nil
}

func (c *callRecorder) Delete(_ context.Context, obj client.Object, _ ...client.DeleteOption) error {
	c.record(obj, "delete")
	return nil
}

// unrecorded fails the test for a client method the recorder has no verb for.
func (c *callRecorder) unrecorded(method string) {
	c.t.Helper()
	c.t.Fatalf("the adapter called client.%s, which callRecorder does not record: add the method and its verb to callRecorder", method)
}

func (c *callRecorder) Update(context.Context, client.Object, ...client.UpdateOption) error {
	c.unrecorded("Update")
	return nil
}

func (c *callRecorder) Patch(context.Context, client.Object, client.Patch, ...client.PatchOption) error {
	c.unrecorded("Patch")
	return nil
}

func (c *callRecorder) Apply(context.Context, runtime.ApplyConfiguration, ...client.ApplyOption) error {
	c.unrecorded("Apply")
	return nil
}

func (c *callRecorder) DeleteAllOf(context.Context, client.Object, ...client.DeleteAllOfOption) error {
	c.unrecorded("DeleteAllOf")
	return nil
}

func (c *callRecorder) Status() client.SubResourceWriter {
	c.unrecorded("Status")
	return nil
}

func (c *callRecorder) SubResource(name string) client.SubResourceClient {
	c.unrecorded("SubResource(" + name + ")")
	return nil
}

// observedGrants runs a with every family enabled and returns the permissions
// its calls need: once with everything present, then once per resource it Gets
// with that resource missing.
func observedGrants(t *testing.T, a adapter.Adapter) map[grant]bool {
	t.Helper()
	scheme, err := app.NewScheme()
	if err != nil {
		t.Fatalf("build scheme: %v", err)
	}
	policy := map[adapter.Family]adapter.FamilyPolicy{}
	for _, f := range a.Capabilities().Families {
		policy[f] = adapter.FamilyPolicy{Enabled: true, Thresholds: map[string]string{
			// Opt-in checks. An adapter that gates a read behind a new threshold
			// must turn it on here; see TestAdapterVerbsMatchCalls for what
			// happens otherwise.
			"webhookProbe": "true",
		}}
	}
	calls := map[grant]bool{}
	run := func(absent schema.GroupResource) {
		_, err := a.Run(t.Context(), adapter.Request{
			Target: adapter.TargetRef{Kind: "AddonCheck", Namespace: "checks", Name: a.Name()},
			Client: &callRecorder{t: t, scheme: scheme, absent: absent, calls: calls},
			Policy: policy,
			Logger: logr.Discard(),
		})
		if err != nil {
			t.Fatalf("run %s with %q absent: %v", a.Name(), absent, err)
		}
	}
	run(schema.GroupResource{})
	for g := range maps.Clone(calls) {
		// A probe Pod is the only Pod read by name, and it exists once created.
		if g.verb == "get" && g.resource != "pods" {
			run(schema.GroupResource{Group: g.group, Resource: g.resource})
		}
	}
	return calls
}

// verbViolations compares the declared rules with the observed calls in both
// directions: a grant no call uses is excess privilege, and a call with no grant
// is Forbidden on a real cluster.
func verbViolations(rules []adapter.PolicyRule, observed map[grant]bool) []string {
	declared := map[grant]bool{}
	for _, r := range rules {
		for _, g := range r.APIGroups {
			for _, res := range r.Resources {
				for _, v := range r.Verbs {
					declared[grant{g, res, v}] = true
				}
			}
		}
	}
	var out []string
	for g := range declared {
		if !observed[g] {
			out = append(out, fmt.Sprintf("grants %s, but no call uses it", g))
		}
	}
	for g := range observed {
		if !declared[g] {
			out = append(out, fmt.Sprintf("calls %s, but no rule grants it", g))
		}
	}
	slices.Sort(out)
	return out
}

// TestAdapterVerbsMatchCalls fails when a built-in adapter's RBAC rules differ
// from the client calls it makes. The adapter client is uncached, so a by-name
// read needs only get, an enumeration only list, and nothing needs watch. The
// needed verbs come from running each adapter, not from a list of grants.
//
// It sees only the calls these runs reach:
//   - A read behind a threshold observedGrants does not set is not observed. If
//     its grant is declared, the grant is reported as unused; if the grant is
//     forgotten too, nothing is reported. Thresholds are a plain map, so the
//     test cannot see which keys an adapter looked up.
//   - Likewise a read that needs two resources missing at once, or an object
//     with particular content.
//   - It compares verbs and resources, not namespaces or object names.
func TestAdapterVerbsMatchCalls(t *testing.T) {
	for _, a := range app.BuiltInAdapters() {
		t.Run(a.Name(), func(t *testing.T) {
			rules := rbacgen.Collect([]adapter.Adapter{a})[0].Rules
			for _, v := range verbViolations(rules, observedGrants(t, a)) {
				t.Error(v)
			}
		})
	}
}

// TestVerbViolationsCatchesExcessAndMissing proves the guard reports a watch, a
// list on a by-name read, and a missing grant.
func TestVerbViolationsCatchesExcessAndMissing(t *testing.T) {
	a := declarative.MustEngine(declarative.AddonDefinition{
		AddonType: "rogue",
		Families: []declarative.FamilyDefinition{{
			Name: "system_health",
			Workloads: []declarative.WorkloadCheck{{
				Kind: declarative.KindDeployment, DefaultNamespace: "rogue", DefaultName: "rogue", CheckPods: true,
			}},
		}},
		RBAC: []adapter.PolicyRule{
			{APIGroups: []string{"apps"}, Resources: []string{"deployments"}, Verbs: []string{"get", "list", "watch"}},
		},
	})
	got := verbViolations(a.RBACRules(), observedGrants(t, a))
	want := []string{
		`calls "list" on core/pods, but no rule grants it`,
		`grants "list" on apps/deployments, but no call uses it`,
		`grants "watch" on apps/deployments, but no call uses it`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("violations = %q, want %q", got, want)
	}
}
