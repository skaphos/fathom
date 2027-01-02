/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"k8s.io/apimachinery/pkg/runtime"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	"github.com/skaphos/fathom/internal/healthreport"
)

func sizedReport(checks ...fathomv1.HealthReportCheck) *fathomv1.HealthReport {
	source := fathomv1.HealthReportTargetRef{APIVersion: "fathom.skaphos.io/v1", Kind: "AddonCheck", Namespace: "ns", Name: "big"}
	return &fathomv1.HealthReport{
		ObjectMeta: metav1.ObjectMeta{Name: "big-1", Namespace: "ns", Labels: map[string]string{"a": "b"}},
		Spec: fathomv1.HealthReportSpec{SourceRef: source, AddonType: "x", Result: fathomv1.HealthReportResultPass,
			Checks: checks, ObservedAt: metav1.NewTime(time.Unix(1700000000, 0))},
	}
}

func sizedCheck(name string, result fathomv1.HealthReportResult, summary string) fathomv1.HealthReportCheck {
	return fathomv1.HealthReportCheck{Family: "f", Result: result, Summary: summary,
		TargetRef:  fathomv1.HealthReportTargetRef{Kind: "Pod", Namespace: "ns", Name: name},
		Details:    map[string]string{"selector": "a=b"},
		ObservedAt: metav1.NewTime(time.Unix(1700000000, 0))}
}

func encode(t *testing.T, report *fathomv1.HealthReport) []byte {
	t.Helper()
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func mustBound(t *testing.T, report *fathomv1.HealthReport, limit int) *fathomv1.HealthReport {
	t.Helper()
	bounded, err := boundHealthReport(report, limit)
	if err != nil {
		t.Fatal(err)
	}
	return bounded
}

// The bound is exact: at the encoded size nothing changes, one byte below it
// something has to go.
func TestBoundHealthReport_Boundary(t *testing.T) {
	for name, checks := range map[string][]fathomv1.HealthReportCheck{
		"none": nil,
		"one":  {sizedCheck("a", "Pass", "fine")},
		// Text that takes more bytes encoded than in memory.
		"escaped": {sizedCheck("a", "Pass", "<&>\"\\\n\u2028é"), sizedCheck("b", "Warn", "\x01"), sizedCheck("c", "Fail", "x")},
	} {
		t.Run(name, func(t *testing.T) {
			report := sizedReport(checks...)
			before := encode(t, report)
			at := mustBound(t, report, len(before))
			if at != report || !bytes.Equal(encode(t, at), before) {
				t.Error("a report that fits was changed")
			}
			over := mustBound(t, report, len(before)-1)
			if over.Spec.Truncation == nil {
				t.Error("a report one byte too large was left alone")
			}
			if !bytes.Equal(encode(t, report), before) {
				t.Error("the original report was modified")
			}
		})
	}
}

// Whatever the results are, what is stored fits, keeps the worst, and accounts for
// every result.
func TestBoundHealthReport_KeepsTheWorst(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range 100 {
		var checks []fathomv1.HealthReportCheck
		for j := range 50 + rng.IntN(300) {
			result := append([]fathomv1.HealthReportResult{"", "Odd"}, truncationResults...)[rng.IntN(8)]
			c := sizedCheck(fmt.Sprintf("p%04d", j), result, strings.Repeat("s<", rng.IntN(200)))
			if rng.IntN(50) == 0 {
				c.Summary = strings.Repeat("é", 20000)
			}
			if rng.IntN(100) == 0 {
				c.TargetRef = sizedReport().Spec.SourceRef
			}
			checks = append(checks, c)
		}
		report := sizedReport(checks...)
		limit := minHealthReportBytes + rng.IntN(32<<10)
		if len(encode(t, report)) <= limit {
			continue
		}
		bounded := mustBound(t, report, limit)
		if n := len(encode(t, bounded)); n > limit {
			t.Fatalf("case %d: %d bytes, over the limit of %d", i, n, limit)
		}
		if bounded.Spec.Result != report.Spec.Result || bounded.Name != report.Name {
			t.Fatalf("case %d: the verdict or name changed", i)
		}

		// The stored results are the originals in their original order.
		note, next, shortened := bounded.Spec.Truncation, 0, 0
		left := map[fathomv1.HealthReportResult]int32{}
		worstLeft, bestKept := 0, 99
		for _, c := range checks {
			self := c.TargetRef == report.Spec.SourceRef
			rank := knownResult(c.Result).Severity()
			if next < len(bounded.Spec.Checks) {
				got := bounded.Spec.Checks[next]
				if got.TargetRef == c.TargetRef && got.Result == c.Result && strings.HasPrefix(c.Summary, strings.TrimSuffix(got.Summary, healthreport.ShortenedMarker)) {
					next++
					if got.Summary != c.Summary {
						shortened++
					}
					if !self {
						bestKept = min(bestKept, rank)
					}
					continue
				}
			}
			if self {
				t.Fatalf("case %d: a result about the check itself was left out", i)
			}
			left[knownResult(c.Result)]++
			worstLeft = max(worstLeft, rank)
		}
		if next != len(bounded.Spec.Checks) {
			t.Fatalf("case %d: stored results are not the originals in order", i)
		}
		if worstLeft > bestKept {
			t.Fatalf("case %d: left out severity %d but kept %d", i, worstLeft, bestKept)
		}
		if int(note.ObservedChecks) != len(checks) || int(note.ObservedChecks-note.OmittedChecks) != next || int(note.ShortenedChecks) != shortened {
			t.Fatalf("case %d: note %+v does not match %d of %d kept, %d shortened", i, note, next, len(checks), shortened)
		}
		for _, c := range note.OmittedByResult {
			if left[c.Result] != c.Count {
				t.Fatalf("case %d: note says %d %s left out, want %d", i, c.Count, c.Result, left[c.Result])
			}
			delete(left, c.Result)
		}
		if len(left) != 0 {
			t.Fatalf("case %d: note does not mention %v", i, left)
		}
	}
}

// A ratio policy can turn many failures into a Pass. The rollup that explains it
// must outlive them, whatever its own result is.
func TestBoundHealthReport_KeepsRatioRollup(t *testing.T) {
	var checks []fathomv1.HealthReportCheck
	for i := range 5000 {
		checks = append(checks, sizedCheck(fmt.Sprint(i), "Fail", "down"))
	}
	report := sizedReport(checks...)
	report.Spec.Checks = append(report.Spec.Checks, fathomv1.HealthReportCheck{Family: "f", Result: "Pass", TargetRef: report.Spec.SourceRef, Summary: "ratio rollup"})
	bounded := mustBound(t, report, 100<<10)
	if last := bounded.Spec.Checks[len(bounded.Spec.Checks)-1]; last.Summary != "ratio rollup" {
		t.Errorf("last stored result = %+v, want the rollup", last)
	}
}

func TestBoundHealthReport_ShortensLongResults(t *testing.T) {
	long := sizedCheck("long", "Error", strings.Repeat("é", 2<<20))
	long.Details = map[string]string{"path": "/etc/x", "sans": strings.Repeat("host.example.org,", 100000)}
	many := sizedCheck("many", "Fail", "x")
	for i := range 5000 {
		many.Details[fmt.Sprintf("key-%d", i)] = "value"
	}
	report := sizedReport(long, sizedCheck("ok", "Pass", "fine"), many)
	bounded := mustBound(t, report, maxHealthReportBytes)
	if len(bounded.Spec.Checks) != 3 {
		t.Fatalf("stored %d results, want all 3", len(bounded.Spec.Checks))
	}
	if got := *bounded.Spec.Truncation; got.OmittedChecks != 0 || got.ShortenedChecks != 2 || got.ObservedChecks != 3 {
		t.Errorf("note = %+v", got)
	}
	got := bounded.Spec.Checks[0]
	if !strings.HasSuffix(got.Summary, healthreport.ShortenedMarker) || !utf8.ValidString(got.Summary) || got.Details["path"] != "/etc/x" {
		t.Errorf("shortened result = %.80q, path %q", got.Summary, got.Details["path"])
	}
	for _, c := range bounded.Spec.Checks {
		if size, _ := encodedSize(c); size > maxShortenedCheckBytes {
			t.Errorf("%s still takes %d bytes", c.TargetRef.Name, size)
		}
	}
	if len(many.Details) != 5001 || len(long.Summary) != 4<<20 {
		t.Error("the original results were modified")
	}
}

// However much has to go, results that only an identity detail tells apart must stay
// apart.
func TestBoundHealthReport_ShorteningKeepsIdentity(t *testing.T) {
	var checks []fathomv1.HealthReportCheck
	for i := range 50 {
		c := sizedCheck("same", "Fail", strings.Repeat("s", 5000))
		c.Details = map[string]string{"conditionType": fmt.Sprintf("Type%d", i), "path": "/etc/x"}
		for k := range 3000 {
			c.Details[fmt.Sprintf("other-%d", k)] = "value"
		}
		checks = append(checks, c)
	}
	for i := range 2 {
		c := sizedCheck("same", "Fail", "x")
		c.Details = map[string]string{"path": strings.Repeat("/long", 5000) + fmt.Sprint(i)}
		checks = append(checks, c)
	}
	// Every identity detail at once, all too long.
	all := sizedCheck("same", "Fail", "x")
	for _, k := range healthreport.IdentityDetails() {
		all.Details[k] = strings.Repeat("<", 10000)
	}
	checks = append(checks, all)

	bounded := mustBound(t, sizedReport(checks...), maxHealthReportBytes)
	if len(bounded.Spec.Checks) != len(checks) {
		t.Fatalf("stored %d of %d results", len(bounded.Spec.Checks), len(checks))
	}
	seen := map[string]bool{}
	for i, c := range bounded.Spec.Checks {
		if size, _ := encodedSize(c); size > maxShortenedCheckBytes {
			t.Errorf("result %d takes %d bytes", i, size)
		}
		id := ""
		for _, k := range healthreport.IdentityDetails() {
			if (c.Details[k] == "") != (checks[i].Details[k] == "") {
				t.Errorf("result %d lost its %s", i, k)
			}
			id += "|" + c.Details[k]
		}
		if seen[id] {
			t.Errorf("result %d has the identity of another one", i)
		}
		seen[id] = true
		if want := checks[i].Details["conditionType"]; i < 50 && c.Details["conditionType"] != want {
			t.Errorf("result %d has condition type %q, want %q uncut", i, c.Details["conditionType"], want)
		}
	}
}

// limitedClient stores nothing over limit bytes, like an etcd with a lower
// --max-request-bytes, and answers with its error text.
func limitedClient(t *testing.T, limit int, sizes *[]int) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := fathomv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return interceptor.NewClient(fake.NewClientBuilder().WithScheme(scheme).Build(), interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			data, _ := json.Marshal(obj)
			*sizes = append(*sizes, len(data))
			if len(data) > limit {
				return errors.New("etcdserver: request is too large")
			}
			return c.Create(ctx, obj, opts...)
		},
	})
}

func TestReportSize_LowerClusterLimit(t *testing.T) {
	var checks []fathomv1.HealthReportCheck
	for i := range 10000 {
		checks = append(checks, sizedCheck(fmt.Sprint(i), "Pass", "fine"))
	}
	var sizes []int
	stored, created, err := createOrReuseHealthReport(context.Background(), limitedClient(t, 300<<10, &sizes), nil, sizedReport(), sizedReport(checks...))
	if err != nil || !created || len(sizes) != 2 {
		t.Fatalf("created %v, %v, attempts %v; want success at the second", created, err, sizes)
	}
	if n := stored.Spec.Truncation; n == nil || n.ObservedChecks != 10000 || int(n.OmittedChecks) != 10000-len(stored.Spec.Checks) {
		t.Errorf("note = %+v with %d stored: each attempt must start from all results", n, len(stored.Spec.Checks))
	}

	sizes = nil
	_, _, err = createOrReuseHealthReport(context.Background(), limitedClient(t, 1000, &sizes), nil, sizedReport(), sizedReport(checks...))
	if !isTooLargeToStore(err) || len(sizes) != 4 {
		t.Errorf("err %v after attempts %v, want the size error after four", err, sizes)
	}
}

func TestReportSize_OtherErrorsAreNotRetried(t *testing.T) {
	calls := 0
	c := interceptor.NewClient(fake.NewClientBuilder().Build(), interceptor.Funcs{
		Create: func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error {
			calls++
			return errors.New("forbidden")
		},
	})
	if _, _, err := createOrReuseHealthReport(context.Background(), c, nil, sizedReport(), sizedReport()); err == nil || calls != 1 {
		t.Errorf("err %v after %d calls, want the error after one", err, calls)
	}
}
