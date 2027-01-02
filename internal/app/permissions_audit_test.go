/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package app

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/skaphos/fathom/internal/adapter/impersonation"
)

// auditSummary is what the API server saw from one run.
type auditSummary struct {
	requests []auditRequest
	// requested holds the grants used as the operator itself, not as a reader.
	requested map[grant]bool
	// refused describes every 403 that is not expected, whoever the operator was
	// acting as.
	refused []string
}

// auditRequest is one request by the operator.
type auditRequest struct {
	grant
	namespace, name string
	// as is the impersonated account, if any.
	as string
	// refusedBy is empty for a request that was not refused.
	refusedBy  string
	agent, uri string
}

// matches reports whether q is the request want describes. An empty namespace
// or name in want stands for any, and a name ending in * for a prefix.
func (q auditRequest) matches(want auditRequest) bool {
	prefix, isPrefix := strings.CutSuffix(want.name, "*")
	return q.grant == want.grant && q.as == want.as && q.refusedBy == want.refusedBy &&
		(want.namespace == "" || q.namespace == want.namespace) &&
		(want.name == "" || q.name == want.name || isPrefix && strings.HasPrefix(q.name, prefix))
}

func (q auditRequest) String() string {
	out := q.grant.String()
	if q.refusedBy != "" {
		out += " refused by " + q.refusedBy
	}
	if q.uri != "" {
		out += " (" + q.uri + ")"
	} else {
		out += " (" + q.namespace + "/" + q.name + ")"
	}
	if q.as != "" {
		out += " as " + q.as
	}
	return out
}

func (s auditSummary) has(want auditRequest) bool {
	return slices.ContainsFunc(s.requests, func(q auditRequest) bool { return q.matches(want) })
}

// hasReader reports whether any request was made as account.
func (s auditSummary) hasReader(account string) bool {
	return slices.ContainsFunc(s.requests, func(q auditRequest) bool { return q.as == account && q.refusedBy == "" })
}

// auditEvent is the part of audit.k8s.io/v1 Event this suite reads.
type auditEvent struct {
	Verb       string `json:"verb"`
	RequestURI string `json:"requestURI"`
	UserAgent  string `json:"userAgent"`
	User       struct {
		Username string `json:"username"`
	} `json:"user"`
	ImpersonatedUser *struct {
		Username string `json:"username"`
	} `json:"impersonatedUser"`
	ObjectRef *struct {
		Resource    string `json:"resource"`
		Namespace   string `json:"namespace"`
		Name        string `json:"name"`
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

// auditEnd is the current end of the audit log. An assertion that an action
// causes a request starts there, so that the same request made earlier for
// another reason does not count.
func (r *permissionRun) auditEnd() int64 {
	r.Helper()
	info, err := os.Stat(r.env.auditPath)
	if err != nil {
		r.Fatal(err)
	}
	return info.Size()
}

// audit reads this run's part of the log.
func (r *permissionRun) audit() auditSummary {
	r.Helper()
	return r.auditFrom(r.auditStart)
}

func (r *permissionRun) auditFrom(start int64) auditSummary {
	r.Helper()
	summary := auditSummary{requested: map[grant]bool{}}
	file, err := os.Open(r.env.auditPath)
	if err != nil {
		r.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if _, err := file.Seek(start, io.SeekStart); err != nil {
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
		q := auditRequest{agent: event.UserAgent, uri: event.RequestURI}
		if event.ImpersonatedUser != nil {
			q.as = event.ImpersonatedUser.Username
		}
		if event.ResponseStatus != nil && event.ResponseStatus.Code == 403 {
			q.refusedBy = event.refusedBy()
		}
		if ref := event.ObjectRef; ref != nil {
			q.grant = grant{event.Verb, ref.APIGroup, ref.Resource}
			if ref.Subresource != "" {
				q.resource += "/" + ref.Subresource
			}
			q.namespace, q.name = ref.Namespace, ref.Name
			summary.requests = append(summary.requests, q)
			if q.as == "" {
				summary.requested[q.grant] = true
			}
		}
		if q.refusedBy != "" && !slices.ContainsFunc(r.expected, q.matches) && !slices.Contains(summary.refused, q.String()) {
			summary.refused = append(summary.refused, q.String())
		}
	}
	return summary
}
