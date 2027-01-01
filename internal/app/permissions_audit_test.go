/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/skaphos/fathom/internal/adapter/impersonation"
)

// auditSummary is what the API server saw from one run.
type auditSummary struct {
	// requested holds requests made as the operator itself, not as a reader.
	requested map[grant]bool
	// refused describes every 403 that is not expected, whoever the operator was
	// acting as.
	refused []string
	// expected holds the refusals that are.
	expected map[string]bool
	// readers holds the requests made through each impersonated account.
	readers map[string]map[grant]bool
}

// auditEvent is the part of audit.k8s.io/v1 Event this suite reads.
type auditEvent struct {
	Verb       string `json:"verb"`
	RequestURI string `json:"requestURI"`
	User       struct {
		Username string `json:"username"`
	} `json:"user"`
	ImpersonatedUser *struct {
		Username string `json:"username"`
	} `json:"impersonatedUser"`
	ObjectRef *struct {
		Resource    string `json:"resource"`
		Namespace   string `json:"namespace"`
		APIGroup    string `json:"apiGroup"`
		Subresource string `json:"subresource"`
	} `json:"objectRef"`
	ResponseStatus *struct {
		Code int32 `json:"code"`
	} `json:"responseStatus"`
	// Annotations carry the authorizer's decision. The log level used here
	// drops the message of a refusal.
	Annotations map[string]string `json:"annotations"`
}

// refusedBy tells what answered a request with 403. Admission runs only after
// the authorizer allowed the request, and impersonation is checked before it.
func (e auditEvent) refusedBy() string {
	switch e.Annotations["authorization.k8s.io/decision"] {
	case "forbid":
		return "RBAC"
	case "allow":
		return "admission"
	default:
		return "impersonation"
	}
}

func (r *permissionRun) audit() auditSummary {
	r.Helper()
	summary := auditSummary{requested: map[grant]bool{}, expected: map[string]bool{}, readers: map[string]map[grant]bool{}}
	file, err := os.Open(r.env.auditPath)
	if err != nil {
		r.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if _, err := file.Seek(r.auditStart, io.SeekStart); err != nil {
		r.Fatal(err)
	}
	raw, err := io.ReadAll(file)
	if err != nil {
		r.Fatal(err)
	}
	operator := impersonation.SAUsername(permissionNamespace, r.account)
	for line := range bytes.Lines(raw) {
		if !bytes.HasSuffix(line, []byte("\n")) {
			break // still being written
		}
		var event auditEvent
		if err := json.Unmarshal(line, &event); err != nil {
			r.Fatalf("parse audit event: %v", err)
		}
		if event.User.Username != operator {
			continue
		}
		as := ""
		if event.ImpersonatedUser != nil {
			as = event.ImpersonatedUser.Username
		}
		var g grant
		if ref := event.ObjectRef; ref != nil {
			g = grant{event.Verb, ref.APIGroup, ref.Resource}
			if ref.Subresource != "" {
				g.resource += "/" + ref.Subresource
			}
			if as == "" {
				summary.requested[g] = true
			} else {
				if summary.readers[as] == nil {
					summary.readers[as] = map[grant]bool{}
				}
				summary.readers[as][g] = true
			}
		}
		if event.ResponseStatus != nil && event.ResponseStatus.Code == 403 {
			refusal := fmt.Sprintf("%s refused by %s (%s)", g, event.refusedBy(), event.RequestURI)
			if as != "" {
				refusal += " as " + as
			}
			if slices.ContainsFunc(r.expected, func(prefix string) bool { return strings.HasPrefix(refusal, prefix) }) {
				summary.expected[refusal] = true
			} else if !slices.Contains(summary.refused, refusal) {
				summary.refused = append(summary.refused, refusal)
			}
		}
	}
	return summary
}
