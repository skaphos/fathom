/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package capability_test

import (
	"regexp"
	"slices"
	"testing"

	"github.com/skaphos/fathom/internal/capability"
)

func TestAll(t *testing.T) {
	t.Parallel()
	id := regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	seen := map[string]bool{}
	kinds := map[string]string{}
	for _, c := range capability.All() {
		// Flags, environment variables and object names are derived from the ID.
		if !id.MatchString(c.ID) {
			t.Errorf("%q cannot be used in every name derived from it", c.ID)
		}
		if seen[c.ID] {
			t.Errorf("%s is listed twice", c.ID)
		}
		seen[c.ID] = true
		if c.Adapter != "" && c.ID != "addon-"+c.Adapter {
			t.Errorf("%s runs the adapter %s", c.ID, c.Adapter)
		}
		if c.Kind != "" {
			kinds[c.ID] = c.Kind
		}
		// A capability that ships off must say so here as well.
		if !c.DefaultOn {
			t.Errorf("%s is off by default, which changes what a default install does", c.ID)
		}
	}
	want := map[string]string{
		"dns-check": "DNSCheck", "node-certificate-check": "NodeCertificateCheck", "node-health-check": "NodeHealthCheck",
	}
	if len(kinds) != len(want) {
		t.Errorf("check kinds = %v, want %v", kinds, want)
	}
	for id, kind := range want {
		if kinds[id] != kind {
			t.Errorf("%s runs %q, want %s", id, kinds[id], kind)
		}
	}
	if !seen[capability.ActiveProbes] {
		t.Error("active-probes is not listed")
	}
}

func TestAllReturnsACopy(t *testing.T) {
	t.Parallel()
	first := capability.All()
	first[0].ID = "changed"
	if slices.Equal(first, capability.All()) {
		t.Error("a caller can change the list")
	}
}
