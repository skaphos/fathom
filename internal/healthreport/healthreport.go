/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

// Package healthreport holds what the operator, which writes HealthReports, and
// fathomctl, which compares them, must agree on.
package healthreport

// IdentityDetails returns the details that tell apart results sharing a family and
// target. Each names what was checked, never what was found, so an identity does
// not move when a result changes. An evaluator that can emit several results for
// one target must put what distinguishes them here, and set it on every outcome.
//
// Stored reports and released versions of fathomctl depend on these keys: add to
// them, but do not rename or remove one.
func IdentityDetails() []string {
	return []string{
		"type", "path", // NodeHealthCheck items; NodeCertificateCheck files
		"source",                 // certificates inside one file
		"recordType", "resolver", // DNSCheck vantage points
		"conditionType", // conditions of one object
		"field",         // status fields of one object
		"annotation",    // annotations of one object
		"key",           // data keys of one ConfigMap
		"selector",      // pod projection scans, which all target "Pod"
	}
}

// ShortenedMarker ends every text that was cut to fit. In an identity detail it is
// replaced by ShortenedDigestPrefix, a digest of the whole text and ")".
const ShortenedMarker = "... (shortened)"

// ShortenedDigestPrefix starts the end of an identity detail that was cut.
const ShortenedDigestPrefix = "... (shortened, "
