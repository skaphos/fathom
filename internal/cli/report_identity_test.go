/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package cli

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"maps"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	"github.com/skaphos/fathom/internal/nodecert"
)

// writer is one evaluator as a source of results. It writes one result per
// outcome for the logical checks it runs on a target, in the current form or in
// the form of release 0.7.0.
type writer struct {
	name string
	// checks is how many logical checks write returns results for.
	checks int
	write  func(results []fathomv1.HealthReportResult, legacy bool) []fathomv1.HealthReportCheck
}

const (
	resultPass  = fathomv1.HealthReportResultPass
	resultFail  = fathomv1.HealthReportResultFail
	resultError = fathomv1.HealthReportResultError
)

// writersFor returns every evaluator that shares targets with others or whose
// form changed, all on one target and using name wherever a file, an object or a
// definition supplies free text.
func writersFor(name string) []writer {
	on := func(family, kind string, r fathomv1.HealthReportResult, details map[string]string) fathomv1.HealthReportCheck {
		return fathomv1.HealthReportCheck{Family: family, Result: r, Details: details,
			TargetRef: fathomv1.HealthReportTargetRef{Kind: kind, Name: "target"}}
	}
	// simple writes results that differ only in one detail.
	simple := func(kind, detail string, values ...string) writer {
		return writer{detail, len(values), func(rs []fathomv1.HealthReportResult, _ bool) (out []fathomv1.HealthReportCheck) {
			for i, r := range rs {
				out = append(out, on("f", kind, r, map[string]string{detail: values[i]}))
			}
			return out
		}}
	}
	condition := func(label string, types ...string) writer {
		return writer{label, len(types), func(rs []fathomv1.HealthReportResult, legacy bool) (out []fathomv1.HealthReportCheck) {
			for i, r := range rs {
				c := on("f", "Object", r, map[string]string{"conditionType": types[i]})
				if r == resultError {
					c.Summary = "failed to read Object target: unavailable"
					if legacy {
						c.Details = nil
					}
				}
				out = append(out, c)
			}
			return out
		}}
	}
	// chain is one kubeconfig entry holding n certificates.
	chain := func(kind, entry string, n int) writer {
		return writer{fmt.Sprintf("%s chain of %d", kind, n), n, func(rs []fathomv1.HealthReportResult, _ bool) (out []fathomv1.HealthReportCheck) {
			for i, r := range rs {
				source := "kubeconfig:" + kind + ":" + entry
				if n > 1 {
					source = fmt.Sprintf("%s#%d", source, i)
				}
				out = append(out, on("f", "Object", r, map[string]string{"path": "/k.conf", "source": source}))
			}
			return out
		}}
	}
	return []writer{
		condition("condition", "Ready"),
		condition("two conditions", "Ready", "Available"),
		condition("two checks on one condition", "Ready", "Ready"),
		{"workload", 1, func(rs []fathomv1.HealthReportResult, _ bool) []fathomv1.HealthReportCheck {
			return []fathomv1.HealthReportCheck{on("f", "Object", rs[0], map[string]string{"component": name})}
		}},
		{"webhook read error", 1, func(rs []fathomv1.HealthReportResult, _ bool) []fathomv1.HealthReportCheck {
			c := on("f", "Object", rs[0], map[string]string{"webhookCount": "1"})
			if rs[0] == resultError {
				c.Details, c.Summary = nil, "failed to read Object: unavailable"
			}
			return []fathomv1.HealthReportCheck{c}
		}},
		simple("Object", "field", "status."+name, "status.other"),
		simple("Object", "annotation", name, "example.com/other"),
		simple("Object", "key", name, "other.yaml"),
		simple("Object", "selector", "a="+name, "b=other"),
		simple("Object", "path", name, "/other"),
		chain("client", name, 1),
		chain("client", name, 2),
		chain("ca", name, 1),
		chain("ca", name, 2),
		{"certificate file", 1, func(rs []fathomv1.HealthReportResult, legacy bool) []fathomv1.HealthReportCheck {
			source := "file"
			if rs[0] == resultError && !legacy {
				source = "kubeconfig"
			}
			return []fathomv1.HealthReportCheck{on("f", "Object", rs[0], map[string]string{"path": "/whole" + name, "source": source})}
		}},
		{"adapter lookup", 1, func(rs []fathomv1.HealthReportResult, legacy bool) []fathomv1.HealthReportCheck {
			details := map[string]string{"target": name, "recordType": "Host"}
			if rs[0] == resultError && legacy {
				delete(details, "recordType")
			}
			return []fathomv1.HealthReportCheck{on("f", "DNSName", rs[0], details)}
		}},
		{"DNSCheck", 2, func(rs []fathomv1.HealthReportResult, _ bool) []fathomv1.HealthReportCheck {
			return []fathomv1.HealthReportCheck{
				on("f", "DNSName", rs[0], map[string]string{"recordType": "Host", "resolver": "cluster"}),
				on("f", "DNSName", rs[1], map[string]string{"recordType": "A", "resolver": "cluster"}),
			}
		}},
	}
}

var awkwardNames = []string{
	"plain", "", "a#0", "a#1", "a#0#0", "#0", "#", "a#", "a#00", "a#-1", "a#9999999999999999999999",
	"a|b", "a/b", "a:b", "a b", `a","b`, `a\`, "ca:a", "é\n",
}

// The same state must compare as unchanged, and one changed result as one,
// whichever release wrote either report, for every evaluator alone and for every
// two of them on one target.
func TestChangedCheckCount_Properties(t *testing.T) {
	t.Parallel()
	for _, name := range awkwardNames {
		t.Run(fmt.Sprintf("%q", name), func(t *testing.T) {
			t.Parallel()
			writers := writersFor(name)
			for i, first := range writers {
				assertComparesCorrectly(t, []fathomv1.HealthReportResult{resultPass, resultFail, resultError}, first)
				for _, second := range writers[i+1:] {
					if first.name == second.name || overlaps(first, second) {
						continue
					}
					// Only an error is ever written differently, so two outcomes do.
					outcomes := []fathomv1.HealthReportResult{resultPass, resultError}
					assertComparesCorrectly(t, outcomes, first, second)
					assertComparesCorrectly(t, outcomes, second, first)
				}
			}
		})
	}
}

// A detail that says what was found must not identify a check, or one changed
// result would count as one check gone and another added.
func TestChangedCheckCount_FindingsAreNotIdentity(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		kind         string
		identity     map[string]string
		finding      map[string]string
		found, clear fathomv1.HealthReportResult
	}{
		"staleness": {"Prometheus", map[string]string{"conditionType": "Reconciled", "status": "True"},
			map[string]string{"staleness": "StaleObservedGeneration", "reason": "NoSelectedResources", "observedGeneration": "1", "generation": "2"},
			fathomv1.HealthReportResultWarn, resultPass},
		"requiredBy": {"CustomResourceDefinition", map[string]string{"crd": "target"},
			map[string]string{"absent": "true", "requiredBy": "prometheuses.monitoring.coreos.com"},
			resultFail, resultPass},
	} {
		report := func(result fathomv1.HealthReportResult, found bool) *fathomv1.HealthReport {
			details := maps.Clone(tc.identity)
			if found {
				maps.Copy(details, tc.finding)
			}
			return &fathomv1.HealthReport{Spec: fathomv1.HealthReportSpec{Checks: []fathomv1.HealthReportCheck{
				storedCheck("f", tc.kind, "target", result, details),
			}}}
		}
		if got := changedCheckCount(report(tc.found, true), report(tc.clear, false)); got != 1 {
			t.Errorf("%s: one changed result counts %d", name, got)
		}
		if got := changedCheckCount(report(tc.found, true), report(tc.found, false)); got != 0 {
			t.Errorf("%s: an unchanged result counts %d", name, got)
		}
	}
}

// overlaps leaves out pairs that would be two versions of the same checks.
func overlaps(a, b writer) bool {
	kinds := [][]string{
		{"condition", "two conditions", "two checks on one condition"},
		{"client chain of 1", "client chain of 2"},
		{"ca chain of 1", "ca chain of 2"},
	}
	return slices.ContainsFunc(kinds, func(k []string) bool { return slices.Contains(k, a.name) && slices.Contains(k, b.name) })
}

func assertComparesCorrectly(t *testing.T, outcomes []fathomv1.HealthReportResult, writers ...writer) {
	t.Helper()
	total, label := 0, ""
	for _, w := range writers {
		total += w.checks
		label += "[" + w.name + "]"
	}
	report := func(state []fathomv1.HealthReportResult, legacy bool) *fathomv1.HealthReport {
		r, at := &fathomv1.HealthReport{}, 0
		for _, w := range writers {
			r.Spec.Checks = append(r.Spec.Checks, w.write(state[at:at+w.checks], legacy)...)
			at += w.checks
		}
		return r
	}
	// Every assignment of outcomes to the logical checks.
	for n, states := 0, pow(len(outcomes), total); n < states; n++ {
		state := make([]fathomv1.HealthReportResult, total)
		for i, rest := 0, n; i < total; i, rest = i+1, rest/len(outcomes) {
			state[i] = outcomes[rest%len(outcomes)]
		}
		for _, form := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
			older := report(state, form[0])
			if got := changedCheckCount(report(state, form[1]), older); got != 0 {
				t.Fatalf("%s %v, legacy %v: unchanged state counts %d changes", label, state, form, got)
			}
			for i := range state {
				for _, o := range outcomes {
					if o == state[i] {
						continue
					}
					next := slices.Clone(state)
					next[i] = o
					if got := changedCheckCount(report(next, form[1]), older); got != 1 {
						t.Fatalf("%s %v to %v, legacy %v: one change counts %d", label, state, next, form, got)
					}
				}
			}
		}
	}
}

func pow(base, exponent int) int {
	out := 1
	for range exponent {
		out *= base
	}
	return out
}

// An entry that gains or loses certificates changes by exactly that many.
func TestChangedCheckCount_CertificateChainsGrowAndShrink(t *testing.T) {
	t.Parallel()
	scan := func(source string, n int) *fathomv1.HealthReport {
		r := &fathomv1.HealthReport{}
		for i := range n {
			s := source
			if n > 1 {
				s = fmt.Sprintf("%s#%d", source, i)
			}
			r.Spec.Checks = append(r.Spec.Checks, storedCheck("f", "Node", "n", resultPass, map[string]string{"path": "/p", "source": s}))
		}
		return r
	}
	for _, name := range awkwardNames {
		for _, source := range []string{"file", "dir:" + name + ".crt", "kubeconfig:client:" + name, "kubeconfig:ca:" + name} {
			for from := 1; from <= 12; from++ {
				for to := 1; to <= 12; to++ {
					if got, want := changedCheckCount(scan(source, to), scan(source, from)), max(from-to, to-from); got != want {
						t.Errorf("%q from %d to %d certificates: got %d changes, want %d", source, from, to, got, want)
					}
				}
			}
		}
	}
}

// Users whose names look like the indexes of another user's chain.
func TestChangedCheckCount_KubeconfigNamesLikeIndexes(t *testing.T) {
	t.Parallel()
	scan := func(results map[string]fathomv1.HealthReportResult, sources ...string) *fathomv1.HealthReport {
		r := &fathomv1.HealthReport{}
		for _, s := range sources {
			result := results[s]
			if result == "" {
				result = resultPass
			}
			r.Spec.Checks = append(r.Spec.Checks, storedCheck("f", "Node", "n", result, map[string]string{"path": "/k.conf", "source": "kubeconfig:client:" + s}))
		}
		return r
	}
	for _, sources := range [][]string{{"a", "a#0"}, {"a", "a#0", "a#1"}, {"a#0", "a#1"}, {"a#0", "a#2"}, {"a#1"}} {
		if got := changedCheckCount(scan(nil, sources...), scan(nil, sources...)); got != 0 {
			t.Errorf("%v unchanged: got %d", sources, got)
		}
		for _, s := range sources {
			if got := changedCheckCount(scan(map[string]fathomv1.HealthReportResult{s: resultFail}, sources...), scan(nil, sources...)); got != 1 {
				t.Errorf("%v with %s changed: got %d, want 1", sources, s, got)
			}
		}
	}
	// Removing user "a#0" beside user "a" is one change, not a growing chain.
	if got := changedCheckCount(scan(nil, "a"), scan(nil, "a", "a#0")); got != 1 {
		t.Errorf("user removed: got %d, want 1", got)
	}
	// Stated limit: this cannot be told from "a" losing its second certificate.
	// It is still reported as a change.
	if got := changedCheckCount(scan(nil, "a"), scan(nil, "a#0", "a#1")); got == 0 {
		t.Error("an ambiguous change was hidden")
	}
}

// The source grammar is what the scanner really writes.
func TestChangedCheckCount_ReadsTheScannersSources(t *testing.T) {
	t.Parallel()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(365 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certificate := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))

	scan := func(name, content string) *fathomv1.HealthReport {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		r := &fathomv1.HealthReport{}
		for _, c := range nodecert.Scan(nodecert.ScanOptions{Paths: []string{filepath.Join(dir, name)}, Now: now}) {
			r.Spec.Checks = append(r.Spec.Checks, storedCheck("f", "Node", "n", fathomv1.HealthReportResult(c.Outcome),
				map[string]string{"path": "/" + name, "source": c.Source}))
		}
		return r
	}
	kubeconfig := func(chain int) string {
		data := base64.StdEncoding.EncodeToString([]byte(strings.Repeat(certificate, chain)))
		return fmt.Sprintf("users:\n- name: admin#0\n  user: {client-certificate-data: %s}\n"+
			"clusters:\n- name: admin#0\n  cluster: {certificate-authority-data: %s}\n", data, base64.StdEncoding.EncodeToString([]byte(certificate)))
	}
	for _, tc := range []struct {
		name         string
		older, newer *fathomv1.HealthReport
		rows         int
	}{
		{"certificate file", scan("a.crt", certificate), scan("a.crt", certificate+certificate), 2},
		{"kubeconfig", scan("k.conf", kubeconfig(1)), scan("k.conf", kubeconfig(2)), 3},
	} {
		if got := len(tc.newer.Spec.Checks); got != tc.rows {
			t.Fatalf("%s: scanned %d certificates, want %d", tc.name, got, tc.rows)
		}
		if got := changedCheckCount(tc.newer, tc.older); got != 1 {
			t.Errorf("%s: one added certificate counts %d changes", tc.name, got)
		}
	}
}
