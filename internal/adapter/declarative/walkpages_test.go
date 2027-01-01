/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package declarative

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/skaphos/fathom/pkg/adapter"
)

func numberedPods(n int) []corev1.Pod {
	pods := make([]corev1.Pod, n)
	for i := range pods {
		pods[i] = *podInNamespace(fmt.Sprintf("p%d", i), "app", "ns")
	}
	return pods
}

// podReader serves pods through list, which sees the options of each call.
func podReader(t *testing.T, list func(out *corev1.PodList, o *client.ListOptions) error) client.Client {
	t.Helper()
	return interceptor.NewClient(newFakeClient(t).(client.WithWatch), interceptor.Funcs{
		List: func(_ context.Context, _ client.WithWatch, out client.ObjectList, opts ...client.ListOption) error {
			return list(out.(*corev1.PodList), new(client.ListOptions).ApplyOptions(opts))
		},
	})
}

// apiLikeList pages like the API server.
func apiLikeList(pods []corev1.Pod) func(*corev1.PodList, *client.ListOptions) error {
	return func(out *corev1.PodList, o *client.ListOptions) error {
		offset, _ := strconv.Atoi(o.Continue)
		end := len(pods)
		if o.Limit > 0 {
			end = min(offset+int(o.Limit), end)
		}
		out.Items = pods[offset:end]
		if end < len(pods) {
			out.SetContinue(strconv.Itoa(end))
		}
		return nil
	}
}

// walkNames returns the names consumed, honoring reset.
func walkNames(c client.Client) ([]string, error) {
	var names []string
	err := EvalContext{Ctx: context.Background(), Client: c}.walkPages(&corev1.PodList{}, func(raw client.ObjectList) error {
		for _, p := range raw.(*corev1.PodList).Items {
			names = append(names, p.Name)
		}
		return nil
	}, func() { names = nil })
	return names, err
}

func TestWalkPages_ReadsEveryObjectOnce(t *testing.T) {
	for _, n := range []int{0, 1, builtInPageSize, builtInPageSize + 1, 3*builtInPageSize + 1} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			pods, calls := numberedPods(n), 0
			names, err := walkNames(podReader(t, func(out *corev1.PodList, o *client.ListOptions) error {
				if calls++; len(out.Items) != 0 || out.Continue != "" {
					t.Error("the previous page was handed back to the client")
				}
				return apiLikeList(pods)(out, o)
			}))
			if err != nil {
				t.Fatal(err)
			}
			var want []string
			for _, p := range pods {
				want = append(want, p.Name)
			}
			if !slices.Equal(names, want) {
				t.Errorf("consumed %d objects, want each of %d once", len(names), n)
			}
			if want := max(1, (n+builtInPageSize-1)/builtInPageSize); calls != want {
				t.Errorf("made %d calls, want %d", calls, want)
			}
		})
	}
}

// expiringList expires the continue token of every call for which expire is true.
func expiringList(pods []corev1.Pod, calls *int, expire func(call int) bool) func(*corev1.PodList, *client.ListOptions) error {
	return func(out *corev1.PodList, o *client.ListOptions) error {
		if *calls++; o.Continue != "" && expire(*calls) {
			return apierrors.NewResourceExpired("continue token expired")
		}
		return apiLikeList(pods)(out, o)
	}
}

func TestWalkPages_ResetsOnExpiredToken(t *testing.T) {
	calls := 0
	pods := numberedPods(2*builtInPageSize + 1)
	names, err := walkNames(podReader(t, expiringList(pods, &calls, func(call int) bool { return call == 3 })))
	if err != nil || len(names) != len(pods) || calls != 6 {
		t.Errorf("consumed %d objects in %d calls, %v; want %d objects in 6 calls", len(names), calls, err, len(pods))
	}
}

// An existing evaluator must not count a page twice when the listing restarts.
func TestCheckPods_AcrossExpiredToken(t *testing.T) {
	calls := 0
	c := podReader(t, expiringList(numberedPods(builtInPageSize+1), &calls, func(call int) bool { return call == 2 }))
	sel := &metav1.LabelSelector{MatchLabels: map[string]string{testLabelKey: "app"}}
	checks := checkPods(EvalContext{Ctx: context.Background(), Client: c, Family: "f"}, "ns", sel, "app", 3)
	if calls != 4 {
		t.Errorf("made %d calls, want two pages, then two again", calls)
	}
	seen := map[string]bool{}
	for _, check := range checks {
		if check.Outcome != adapter.OutcomePass || seen[check.TargetRef.Name] {
			t.Fatalf("%s = %s %q, or reported twice", check.TargetRef.Name, check.Outcome, check.Summary)
		}
		seen[check.TargetRef.Name] = true
	}
	if len(seen) != builtInPageSize+1 {
		t.Errorf("got %d results, want one per pod", len(seen))
	}
}

func TestWalkPages_BoundsRestarts(t *testing.T) {
	calls := 0
	_, err := walkNames(podReader(t, expiringList(numberedPods(builtInPageSize+1), &calls, func(int) bool { return true })))
	if !apierrors.IsResourceExpired(err) {
		t.Errorf("walkPages = %v, want the expiry", err)
	}
	if want := 2 * (builtInPageRestarts + 1); calls != want {
		t.Errorf("made %d calls, want %d", calls, want)
	}
}

func TestWalkPages_StopsWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	pods, calls := numberedPods(builtInPageSize+1), 0
	c := podReader(t, func(out *corev1.PodList, o *client.ListOptions) error {
		calls++
		cancel()
		return apiLikeList(pods)(out, o)
	})
	err := EvalContext{Ctx: ctx, Client: c}.walkPages(&corev1.PodList{}, func(client.ObjectList) error { return nil }, func() {})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Errorf("walkPages = %v after %d calls, want to stop after one page", err, calls)
	}
}

// A token that comes back, at once or later, would walk the same pages until the
// run times out. TestWalkPages_ResetsOnExpiredToken covers the legitimate case: a
// restarted listing may see the same tokens again.
func TestWalkPages_RejectsRepeatedToken(t *testing.T) {
	for name, cycle := range map[string][]string{"consecutive": {"A"}, "later": {"A", "B"}} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			names, err := walkNames(podReader(t, func(out *corev1.PodList, _ *client.ListOptions) error {
				if calls > 10 {
					return errors.New("still walking")
				}
				out.Items = []corev1.Pod{*podInNamespace(strconv.Itoa(calls), "app", "ns")}
				out.SetContinue(cycle[calls%len(cycle)])
				calls++
				return nil
			}))
			if err == nil || !strings.Contains(err.Error(), "repeated a continue token") {
				t.Errorf("walkPages = %v after %d calls, want it to reject the repeat", err, calls)
			}
			if calls != len(cycle)+1 || len(names) != len(cycle) {
				t.Errorf("made %d calls and consumed %v, want to stop at the repeat without consuming it", calls, names)
			}
		})
	}
}
