/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"fmt"
	"strings"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/skaphos/fathom/internal/healthreport"
)

// maxStatusTextBytes bounds every condition message and event note. The API server
// accepts condition messages of up to 32,768 characters, and event notes of up to
// 1,024 bytes.
const maxStatusTextBytes = 1024

// maxDetectedVersionBytes bounds a detected version. A label value has at most 63
// characters and an image tag 128.
const maxDetectedVersionBytes = 256

// setCondition is apiMeta.SetStatusCondition with a bounded message. Every
// metav1.Condition in this package is set through it. AddonDefinition and
// AddonDefinitionBinding have a condition type of their own, which
// conditionSpec.condition builds and bounds in the same way.
func setCondition(conditions *[]metav1.Condition, condition metav1.Condition) {
	condition.Message = shortenText(condition.Message, maxStatusTextBytes)
	apiMeta.SetStatusCondition(conditions, condition)
}

// recordEvent records an event with a bounded note. A nil recorder disables events.
func recordEvent(recorder events.EventRecorder, obj client.Object, eventType, reason, action, format string, args ...any) {
	if recorder == nil {
		return
	}
	recorder.Eventf(obj, nil, eventType, reason, action, "%s", shortenText(fmt.Sprintf(format, args...), maxStatusTextBytes))
}

// recordWarning records a Warning event.
func recordWarning(recorder events.EventRecorder, obj client.Object, reason, action, format string, args ...any) {
	recordEvent(recorder, obj, corev1.EventTypeWarning, reason, action, format, args...)
}

// shortenText cuts s to at most limit bytes at a character boundary, and says so at
// the end.
func shortenText(s string, limit int) string {
	return cutText(s, limit, healthreport.ShortenedMarker)
}

// cutText returns s if it fits in limit bytes, and otherwise as much of it as fits
// before end. Bytes that are not UTF-8 are replaced first: JSON does the same, with
// three bytes for each, so s would be longer when stored than when measured.
func cutText(s string, limit int, end string) string {
	s = strings.ToValidUTF8(s, string(utf8.RuneError))
	if len(s) <= limit {
		return s
	}
	cut := max(limit-len(end), 0)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + end
}
