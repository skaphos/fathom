/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package cli

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"

	fathomv1 "github.com/skaphos/fathom/api/v1"
)

// Comparing two reports needs to know which result in one is the same check as
// which result in the other. That is decided here, and only here: a stored
// report is immutable and may come from an older release, so a change to what an
// evaluator writes never reaches it. When an evaluator starts to set or spell an
// identifying detail differently, teach this file the old form. Stored v1 reports
// start with release 0.7.0, so no older form exists.
//
// # Identity
//
// A check is identified by its family, its target and the checkKeyDetails. Parts
// are quoted before they are joined, so no value can run into the next. Results
// with the same identity are paired in the order they were written, which is the
// order the evaluators ran in.
//
// Three details do not identify a check as they are written.
//
// # source
//
// Written by the node-agent's certificate scanner (internal/nodecert/scan.go),
// for a path that the "path" detail names:
//
//	source = whole | entry | entry "#" index
//	whole  = "file" | "dir" | "kubeconfig"
//	entry  = "file" | "dir:" file name
//	       | "kubeconfig:client:" user name | "kubeconfig:ca:" cluster name
//	index  = decimal, counting from 0
//
// The scanner adds the index only when an entry holds several certificates, so a
// lone certificate and the first of several are the same one: index 0. Names are
// free text from the file and may themselves end in "#0". An index is therefore
// recognised by its siblings: the scanner always writes all of 0, 1, ... and
// never the bare entry beside them.
//
// A whole source is a result about the path itself. Which word it gets depends
// on how far the scanner came, and release 0.7.0 said "file" for an unreachable
// kubeconfig. All of them stand for the path.
//
// # recordType
//
// Written by DNSCheck, always together with resolver, and by the CoreDNS and
// NodeLocal DNSCache adapters. Release 0.7.0 left it out in those two adapters
// when no probe answered. They only ever look up "Host".
//
// # conditionType
//
// Written by ConditionCheck. Release 0.7.0 wrote no details at all when a named
// object could not be read, only the summary "failed to read <kind> <name>: ".
// No other evaluator writes that summary without details. The type itself cannot
// be recovered.
//
// # Limits
//
// A stored report does not always say enough. In these cases the count for one
// comparison can be too high, or too low but not zero, unless noted:
//
//   - A stored condition error without its type is identified by its position
//     among the conditions of the target. If the number or order of those
//     differs between the reports it counts as changed. If a release or
//     definition replaced one unreadable condition with another in the same
//     step, the two errors look like one check and count as unchanged.
//   - Kubeconfig users "a#0" and "a#1" with one certificate each are written
//     exactly like user "a" with two.
//   - Several checks of one definition can share an identity. If the definition
//     was edited between the reports, their order no longer matches, and a pure
//     swap of equal results counts as unchanged.
//   - A result about a whole path replaces the results of its certificates, and
//     is compared with the first certificate of a plain file.

// checkKeyDetails are the details that tell apart results sharing a family and
// target. Each names what was checked, never what was found, so an identity does
// not move when a result changes. An evaluator that can emit several results for
// one target must put what distinguishes them here, and set it on every outcome.
var checkKeyDetails = []string{
	"type", "path", // NodeHealthCheck items; NodeCertificateCheck files
	"source",                 // certificates inside one file
	"recordType", "resolver", // DNSCheck vantage points
	"conditionType", // conditions of one object
	"field",         // status fields of one object
	"annotation",    // annotations of one object
	"key",           // data keys of one ConfigMap
	"selector",      // pod projection scans, which all target "Pod"
}

// checkIdentity is one result with what identifies it.
type checkIdentity struct {
	result fathomv1.HealthReportResult
	// key is the full identity.
	key string
	// untypedKey is the identity without the condition type.
	untypedKey    string
	conditionType string
	// lostType is set when there was a condition type but the report lacks it.
	lostType bool
}

// identifyChecks returns the identity of every result, in order.
func identifyChecks(checks []fathomv1.HealthReportCheck) []checkIdentity {
	sources := certificateSources(checks)
	out := make([]checkIdentity, len(checks))
	for i, c := range checks {
		id := checkIdentity{result: c.Result, conditionType: c.Details["conditionType"], lostType: lostConditionType(c)}
		base := targetKey(c)
		for _, detail := range checkKeyDetails {
			value := c.Details[detail]
			switch {
			case detail == "conditionType":
				continue
			case detail == "source" && value != "":
				value = sources.parse(c)
			case detail == "recordType" && value == "" && isHostLookup(c):
				value = string(fathomv1.DNSRecordHost)
			}
			base = append(base, value)
		}
		id.untypedKey = joinKey(base...)
		id.key = joinKey(id.untypedKey, id.conditionType, strconv.FormatBool(id.lostType))
		out[i] = id
	}
	return out
}

// targetKey identifies the family and target of a result. The API group is part
// of it, but not the version, which may change for the same object.
func targetKey(c fathomv1.HealthReportCheck) []string {
	group := schema.FromAPIVersionAndKind(c.TargetRef.APIVersion, c.TargetRef.Kind).Group
	return []string{c.Family, group, c.TargetRef.Kind, c.TargetRef.Namespace, c.TargetRef.Name}
}

func joinKey(parts ...string) string {
	quoted := make([]string, len(parts))
	for i, p := range parts {
		quoted[i] = strconv.Quote(p)
	}
	return strings.Join(quoted, ",")
}

// isHostLookup reports whether c is a lookup by the CoreDNS or NodeLocal
// DNSCache adapter. DNSCheck names a resolver, and a custom resource of kind
// DNSName has an API version.
func isHostLookup(c fathomv1.HealthReportCheck) bool {
	return c.TargetRef.Kind == "DNSName" && c.TargetRef.APIVersion == "" && c.Details["resolver"] == ""
}

// lostConditionType reports whether c is a ConditionCheck read error from before
// those carried the condition type.
func lostConditionType(c fathomv1.HealthReportCheck) bool {
	return c.Result == fathomv1.HealthReportResultError && len(c.Details) == 0 &&
		strings.HasPrefix(c.Summary, fmt.Sprintf("failed to read %s %s: ", c.TargetRef.Kind, c.TargetRef.Name))
}

// certSources holds the sources one report has for each certificate path.
type certSources map[string]map[string]bool

func certificatePath(c fathomv1.HealthReportCheck) []string {
	return append(targetKey(c), c.Details["path"])
}

func certificateSources(checks []fathomv1.HealthReportCheck) certSources {
	s := certSources{}
	for _, c := range checks {
		source := c.Details["source"]
		if source == "" {
			continue
		}
		path := joinKey(certificatePath(c)...)
		if s[path] == nil {
			s[path] = map[string]bool{}
		}
		s[path][source] = true
	}
	return s
}

// parse splits a source into its entry and index and returns them as one value.
func (s certSources) parse(c fathomv1.HealthReportCheck) string {
	source := c.Details["source"]
	entry, index := source, 0
	siblings := s[joinKey(certificatePath(c)...)]
	if at := strings.LastIndex(source, "#"); at >= 0 {
		if n, err := strconv.Atoi(source[at+1:]); err == nil && isCertificateIndex(siblings, source[:at], n, source[at+1:]) {
			entry, index = source[:at], n
		}
	}
	if entry == "dir" || entry == "kubeconfig" {
		entry = "file"
	}
	return joinKey(entry, strconv.Itoa(index))
}

// isCertificateIndex reports whether the scanner numbered entry's certificates,
// n being one of them, rather than text being part of a name.
func isCertificateIndex(siblings map[string]bool, entry string, n int, text string) bool {
	if n < 0 || strconv.Itoa(n) != text || siblings[entry] {
		return false
	}
	for i := 0; i <= max(n, 1); i++ {
		if !siblings[entry+"#"+strconv.Itoa(i)] {
			return false
		}
	}
	return true
}

// changedCheckCount counts the checks that changed result, appeared or went
// away between two reports.
func changedCheckCount(newer, older *fathomv1.HealthReport) int {
	added, removed := identifyChecks(newer.Spec.Checks), identifyChecks(older.Spec.Checks)
	placeLostTypes(added, removed)
	changed, added, removed := pairChecks(added, removed)
	return changed + len(added) + len(removed)
}

// placeLostTypes gives condition results that lost their type an identity. Both
// reports list the conditions of one target in the same order, so if they list
// equally many, and the types agree wherever both are known, the position says
// which condition is meant. Otherwise nothing does, and the results stay
// without a counterpart.
func placeLostTypes(a, b []checkIdentity) {
	type group struct {
		ids  [2][]*checkIdentity
		lost bool
	}
	groups := map[string]*group{}
	for side, ids := range [][]checkIdentity{a, b} {
		for i := range ids {
			id := &ids[i]
			if id.conditionType == "" && !id.lostType {
				continue
			}
			g := groups[id.untypedKey]
			if g == nil {
				g = &group{}
				groups[id.untypedKey] = g
			}
			g.ids[side] = append(g.ids[side], id)
			g.lost = g.lost || id.lostType
		}
	}
	for key, g := range groups {
		agree := func(x, y *checkIdentity) bool {
			return x.lostType || y.lostType || x.conditionType == y.conditionType
		}
		if !g.lost || !slices.EqualFunc(g.ids[0], g.ids[1], agree) {
			continue
		}
		for _, ids := range g.ids {
			for position, id := range ids {
				id.key = joinKey("position", key, strconv.Itoa(position))
			}
		}
	}
}

// pairChecks pairs the results of two reports that have the same key, in order.
// It returns how many pairs differ in result, and the results without a partner.
func pairChecks(newer, older []checkIdentity) (changed int, added, removed []checkIdentity) {
	waiting := make(map[string][]int, len(older))
	for i, id := range older {
		waiting[id.key] = append(waiting[id.key], i)
	}
	paired := make([]bool, len(older))
	for _, id := range newer {
		candidates := waiting[id.key]
		if len(candidates) == 0 {
			added = append(added, id)
			continue
		}
		i := candidates[0]
		waiting[id.key] = candidates[1:]
		paired[i] = true
		if older[i].result != id.result {
			changed++
		}
	}
	for i, id := range older {
		if !paired[i] {
			removed = append(removed, id)
		}
	}
	return changed, added, removed
}
