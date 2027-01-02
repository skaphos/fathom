/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package healthreport_test

import (
	"slices"
	"testing"

	"github.com/skaphos/fathom/internal/healthreport"
)

// The operator writes these values and fathomctl reads them, possibly from another
// release, so changing one is a compatibility decision.
func TestContract(t *testing.T) {
	want := []string{"type", "path", "source", "recordType", "resolver", "conditionType", "field", "annotation", "key", "selector"}
	if got := healthreport.IdentityDetails(); !slices.Equal(got, want) {
		t.Errorf("IdentityDetails() = %q, want %q", got, want)
	}
	if healthreport.ShortenedMarker != "... (shortened)" || healthreport.ShortenedDigestPrefix != "... (shortened, " {
		t.Errorf("markers changed: %q, %q", healthreport.ShortenedMarker, healthreport.ShortenedDigestPrefix)
	}
}

func TestIdentityDetails_ReturnsACopy(t *testing.T) {
	healthreport.IdentityDetails()[0] = "changed"
	if got := healthreport.IdentityDetails()[0]; got != "type" {
		t.Errorf("a caller changed the keys to start with %q", got)
	}
}
