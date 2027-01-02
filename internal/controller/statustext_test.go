/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"

	"github.com/skaphos/fathom/internal/healthreport"
)

func TestShortenText(t *testing.T) {
	for _, s := range []string{strings.Repeat("a", 100), strings.Repeat("é", 50), strings.Repeat("\U0001F600", 25)} {
		if got := shortenText(s, 100); got != s {
			t.Errorf("a text that fits was changed to %q", got)
		}
		for limit := 20; limit < 100; limit++ {
			got := shortenText(s, limit)
			if len(got) > limit || len(got) < limit-3 || !utf8.ValidString(got) || !strings.HasSuffix(got, healthreport.ShortenedMarker) {
				t.Fatalf("limit %d: %d bytes, %q", limit, len(got), got)
			}
		}
	}
}

func TestSetCondition_BoundsMessage(t *testing.T) {
	var conditions []metav1.Condition
	setCondition(&conditions, metav1.Condition{Type: "Ready", Status: metav1.ConditionFalse, Reason: "X", Message: strings.Repeat("e", 2<<20)})
	if n := len(conditions[0].Message); n != maxStatusTextBytes {
		t.Errorf("message has %d bytes, want %d", n, maxStatusTextBytes)
	}
}

func TestRecordEvent_BoundsNote(t *testing.T) {
	recordWarning(nil, nil, "X", "Y", "no recorder") // Must not panic.
	recorder := events.NewFakeRecorder(1)
	recordWarning(recorder, &corev1.Pod{}, "X", "Y", "failed: %s", strings.Repeat("%", 2<<20))
	got := <-recorder.Events
	if !strings.HasSuffix(got, "%"+healthreport.ShortenedMarker) || len(got) > maxStatusTextBytes+len("Warning X ") {
		t.Errorf("event has %d bytes and ends in %q", len(got), got[len(got)-40:])
	}
}

// Invalid bytes take three bytes each once stored, which must not push a message
// past the limit.
func TestMessagesStayBoundedWithInvalidUTF8(t *testing.T) {
	atCut := maxStatusTextBytes - len(healthreport.ShortenedMarker)
	for name, text := range map[string]string{
		"only invalid bytes":     strings.Repeat("\xff", 5000),
		"alternating":            strings.Repeat("a\xff", 2000),
		"just below the limit":   strings.Repeat("a\xff", maxStatusTextBytes/2-1),
		"at the limit":           strings.Repeat("a", maxStatusTextBytes-1) + "\xff",
		"before the cut":         strings.Repeat("a", atCut-1) + "\xff" + strings.Repeat("b", 2000),
		"at the cut":             strings.Repeat("a", atCut) + "\xff" + strings.Repeat("b", 2000),
		"a split character":      strings.Repeat("a", atCut-1) + "\xc3" + strings.Repeat("b", 2000),
		"short with one invalid": "a\xffb",
	} {
		t.Run(name, func(t *testing.T) {
			var conditions []metav1.Condition
			setCondition(&conditions, metav1.Condition{Type: "Ready", Status: metav1.ConditionFalse, Reason: "X", Message: text})
			recorder := events.NewFakeRecorder(1)
			recordWarning(recorder, &corev1.Pod{}, "X", "Y", "%s", text)
			for kind, got := range map[string]string{
				"condition": conditions[0].Message,
				"event":     strings.TrimPrefix(<-recorder.Events, "Warning X "),
			} {
				encoded, err := json.Marshal(got)
				if err != nil {
					t.Fatal(err)
				}
				var stored string
				if err := json.Unmarshal(encoded, &stored); err != nil {
					t.Fatal(err)
				}
				if len(stored) > maxStatusTextBytes || stored != got {
					t.Errorf("%s: %d bytes, %d once stored, want the same and at most %d", kind, len(got), len(stored), maxStatusTextBytes)
				}
			}
		})
	}
}

// A condition or event written any other way would not be bounded.
func TestConditionsAndEventsAreWrittenBounded(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) < 10 {
		t.Fatalf("found %d files, %v", len(files), err)
	}
	// Definition and binding conditions are built in one place, which
	// TestDefinitionCondition_BoundsMessage covers.
	const definitionCondition = ".DefinitionStatusCondition{"
	var builders []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") || file == "statustext.go" {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, direct := range []string{".SetStatusCondition(", ".Eventf("} {
			if strings.Contains(string(data), direct) {
				t.Errorf("%s calls %s; use setCondition, recordEvent, or recordWarning", file, strings.Trim(direct, ".("))
			}
		}
		for range strings.Count(string(data), definitionCondition) {
			builders = append(builders, file)
		}
	}
	if want := []string{"addondefinitionbinding_controller.go"}; !slices.Equal(builders, want) {
		t.Errorf("DefinitionStatusCondition is built in %v, want only conditionSpec.condition in %v", builders, want)
	}
}

func TestDefinitionCondition_BoundsMessage(t *testing.T) {
	got := conditionSpec{Type: "Ready", Message: strings.Repeat("é", 5000)}.condition(1).Message
	if len(got) > maxStatusTextBytes || !utf8.ValidString(got) || !strings.HasSuffix(got, healthreport.ShortenedMarker) {
		t.Errorf("message has %d bytes and ends in %q", len(got), got[len(got)-30:])
	}
}

// With names of the greatest length, the list of objects is cut but not the advice
// after it, so the message stays as it is when it becomes a condition.
func TestNodeAgentCollisionMessagesKeepTheirAdvice(t *testing.T) {
	var collisions nodeAgentCollisions
	for range 5 {
		collisions = append(collisions, &nodeAgentCollisionError{Kind: "ServiceAccount", Namespace: strings.Repeat("n", 63), Name: strings.Repeat("o", 253),
			OwnerKind: "NodeCertificateCheck", OwnerName: strings.Repeat("c", 253), Controller: "Deployment " + strings.Repeat("d", 253), Detail: "its subjects include the node-agent's ServiceAccount"})
	}
	for _, count := range []int{1, 5} {
		message := collisions[:count].Error()
		if shortenText(message, maxStatusTextBytes) != message {
			t.Errorf("%d collisions: message has %d bytes and would be cut again", count, len(message))
		}
		for _, want := range []string{"ServiceAccount " + strings.Repeat("n", 63) + "/" + strings.Repeat("o", 253), "does not modify, use or delete",
			"Delete it, or give the check another name", "removing the node-agent's ServiceAccount from its subjects is enough", "looks again every minute."} {
			if !strings.Contains(message, want) {
				t.Errorf("%d collisions: message lacks %.60q", count, want)
			}
		}

		left := leftAlone(collisions[:count])
		if len(left) > maxStatusTextBytes/2 || !strings.Contains(left, strings.Repeat("o", 253)) || !strings.Contains(left, "controlled by this check and w") {
			t.Errorf("%d collisions: %d bytes, %q", count, len(left), left)
		}
	}
}

func TestSplitProbeAnswers_BoundsLength(t *testing.T) {
	longest, longer := strings.Repeat("a", dnsAnswerMaxLen), strings.Repeat("b", dnsAnswerMaxLen+1)
	got := splitProbeAnswers(strings.Join([]string{longest, longer, longer + "c", "10.0.0.1"}, ","))
	want := []string{longest, shortenText(longer, dnsAnswerMaxLen), "10.0.0.1"} // The set has no duplicates, cut or not.
	if !slices.Equal(got, want) {
		t.Errorf("answers = %q, want %q", got, want)
	}
}
