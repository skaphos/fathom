/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	"github.com/skaphos/fathom/internal/healthreport"
)

// A check can produce any number of results, but the API server stores objects of
// a limited size. etcd refuses a request over 1.5 MiB by default, and the API
// server stores custom resources as the JSON this file measures, plus under 1 KiB
// of its own metadata.
const (
	// maxHealthReportBytes is the largest report this operator writes, as encoded
	// JSON. It is a third of etcd's default limit, for the sake of memory: the
	// operator caches the reports it retains, decoded, which takes 1.5 to 2 times
	// the encoded size, and it runs in 128 MiB by default. 512 KiB holds about 1,000
	// to 1,500 results at their usual 340 to 540 bytes. With more, only the best are
	// left out.
	maxHealthReportBytes = 512 << 10
	// minHealthReportBytes is the smallest bound tried on a cluster whose limit is
	// lower than the default.
	minHealthReportBytes = 64 << 10
	// maxShortenedCheckBytes bounds one result in a report that does not fit, so a
	// few very long ones cannot displace many others.
	maxShortenedCheckBytes = 4 << 10
)

// isTooLargeToStore reports whether err says that an object exceeds a size limit:
// the API server's own for a request, or etcd's, which arrives as plain text.
func isTooLargeToStore(err error) bool {
	return apierrors.IsRequestEntityTooLargeError(err) ||
		(err != nil && strings.Contains(err.Error(), "etcdserver: request is too large"))
}

// boundHealthReport returns report unchanged if it encodes to at most limit bytes.
// Otherwise it returns a copy that does, with spec.truncation saying what is
// missing. The report's own result is never touched: it covers every check result,
// stored or not.
//
// Results longer than maxShortenedCheckBytes are shortened first. If that is not
// enough, results are kept in this order until the next one does not fit, and
// stored in their original order:
//
//  1. results about the check itself: ratio rollups, and an adapter's own failure.
//     They explain a verdict that the other results alone may not;
//  2. the rest, worst first, in the order they were produced.
//
// So no result is left out while a better one is kept. Families are not balanced
// against each other.
func boundHealthReport(report *fathomv1.HealthReport, limit int) (*fathomv1.HealthReport, error) {
	sizes := make([]int, len(report.Spec.Checks))
	for i, c := range report.Spec.Checks {
		size, err := encodedSize(c)
		if err != nil {
			return nil, err
		}
		sizes[i] = size
	}
	base, err := baseSize(report, nil)
	if err != nil {
		return nil, err
	}
	if base+listSize(sizes) <= limit {
		return report, nil
	}

	checks := slices.Clone(report.Spec.Checks)
	shortened := make([]bool, len(checks))
	for i := range checks {
		if sizes[i] <= maxShortenedCheckBytes {
			continue
		}
		if checks[i], sizes[i], err = shortenCheck(checks[i]); err != nil {
			return nil, err
		}
		shortened[i] = true
	}

	// Reserve room for the largest truncation note this report can need.
	worstNote := &fathomv1.HealthReportTruncation{}
	for _, result := range truncationResults {
		worstNote.OmittedByResult = append(worstNote.OmittedByResult, fathomv1.HealthReportResultCount{Result: result, Count: int32(len(checks))})
	}
	worstNote.ObservedChecks, worstNote.OmittedChecks, worstNote.ShortenedChecks = int32(len(checks)), int32(len(checks)), int32(len(checks))
	if base, err = baseSize(report, worstNote); err != nil {
		return nil, err
	}
	kept := keepWorst(checks, sizes, report.Spec.SourceRef, limit-base)

	bounded := *report
	bounded.Spec.Checks = nil
	note := &fathomv1.HealthReportTruncation{ObservedChecks: int32(len(checks))}
	omitted := map[fathomv1.HealthReportResult]int32{}
	for i, c := range checks {
		switch {
		case !kept[i]:
			note.OmittedChecks++
			omitted[knownResult(c.Result)]++
		case shortened[i]:
			note.ShortenedChecks++
			fallthrough
		default:
			bounded.Spec.Checks = append(bounded.Spec.Checks, c)
		}
	}
	for _, result := range truncationResults {
		if n := omitted[result]; n > 0 {
			note.OmittedByResult = append(note.OmittedByResult, fathomv1.HealthReportResultCount{Result: result, Count: n})
		}
	}
	bounded.Spec.Truncation = note
	return &bounded, nil
}

// truncationResults lists every result, worst first.
var truncationResults = []fathomv1.HealthReportResult{
	fathomv1.HealthReportResultError,
	fathomv1.HealthReportResultFail,
	fathomv1.HealthReportResultUnknown,
	fathomv1.HealthReportResultWarn,
	fathomv1.HealthReportResultSkipped,
	fathomv1.HealthReportResultPass,
}

// knownResult maps a value outside the enum to Unknown.
func knownResult(r fathomv1.HealthReportResult) fathomv1.HealthReportResult {
	if r.Severity() == 0 {
		return fathomv1.HealthReportResultUnknown
	}
	return r
}

// keepWorst picks which checks fit in room bytes, in the order boundHealthReport
// describes.
func keepWorst(checks []fathomv1.HealthReportCheck, sizes []int, source fathomv1.HealthReportTargetRef, room int) []bool {
	rank := func(c fathomv1.HealthReportCheck) int {
		if c.TargetRef == source {
			return len(truncationResults) + 1
		}
		return knownResult(c.Result).Severity()
	}
	order := make([]int, len(checks))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(rank(checks[b]), rank(checks[a])) })

	kept := make([]bool, len(checks))
	room -= listOverhead
	for _, i := range order {
		if room -= sizes[i] + 1; room < 0 { // 1 for the comma
			break
		}
		kept[i] = true
	}
	return kept
}

// encodedSize is the length of v as the JSON the API server stores.
func encodedSize(v any) (int, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return 0, fmt.Errorf("measure HealthReport: %w", err)
	}
	return len(data), nil
}

// baseSize is the encoded size of report without its checks and with note.
func baseSize(report *fathomv1.HealthReport, note *fathomv1.HealthReportTruncation) (int, error) {
	empty := *report
	empty.Spec.Checks = nil
	empty.Spec.Truncation = note
	return encodedSize(&empty)
}

// listOverhead is what a non-empty list of checks adds besides its elements and
// the commas between them.
const listOverhead = len(`"checks":[],`)

// listSize is what checks with the given encoded sizes add to a report. Measuring
// them one at a time avoids encoding a report that is far too large.
func listSize(sizes []int) int {
	if len(sizes) == 0 {
		return 0 // An empty list is not written at all.
	}
	total := listOverhead + len(sizes) - 1
	for _, size := range sizes {
		total += size
	}
	return total
}

// shortenCheck cuts c until it encodes to at most maxShortenedCheckBytes, and
// returns it with its new size. What identifies the result goes last: first the
// summary and the other details are cut, then those details are dropped, and only
// then are the identity details cut too. c itself is not modified.
//
// The text limits are tries, longest first. One text of 1024 bytes is enough for
// any message worth reading, and a summary and two details of that length still fit
// in maxShortenedCheckBytes. 256 makes room for about a dozen details, and 64, the
// shortest that still says something beside the marker, for a few dozen.
func shortenCheck(c fathomv1.HealthReportCheck) (fathomv1.HealthReportCheck, int, error) {
	full := c
	for _, step := range []struct {
		textLimit, identityLimit int
		dropOthers               bool
	}{
		{textLimit: 1024}, {textLimit: 256}, {textLimit: 64},
		{textLimit: 1024, dropOthers: true}, {textLimit: 64, dropOthers: true},
		{textLimit: 256, identityLimit: 256, dropOthers: true}, {textLimit: 64, identityLimit: 64, dropOthers: true},
	} {
		c.Summary = shortenText(full.Summary, step.textLimit)
		c.Details = nil
		for k, v := range full.Details {
			switch {
			case slices.Contains(healthreport.IdentityDetails(), k):
				if step.identityLimit > 0 {
					v = shortenIdentity(v, step.identityLimit)
				}
			case step.dropOthers:
				continue
			default:
				v = shortenText(v, step.textLimit)
			}
			if c.Details == nil {
				c.Details = map[string]string{}
			}
			c.Details[k] = v
		}
		if size, err := encodedSize(c); err != nil || size <= maxShortenedCheckBytes {
			return c, size, err
		}
	}
	size, err := encodedSize(c)
	return c, size, err
}

// shortenIdentity is shortenText for a text that tells results apart. It ends in a
// digest of the whole text, so different texts stay different.
func shortenIdentity(s string, limit int) string {
	sum := sha256.Sum256([]byte(s))
	return cutText(s, limit, healthreport.ShortenedDigestPrefix+hex.EncodeToString(sum[:8])+")")
}
