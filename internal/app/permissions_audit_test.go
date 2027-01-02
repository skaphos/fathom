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
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
// another reason does not count. It may fall inside an event, see auditLines.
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

// auditFrom summarizes this run's requests from a log position on.
func (r *permissionRun) auditFrom(start int64) auditSummary {
	r.Helper()
	r.readAudit()
	summary := auditSummary{requested: map[grant]bool{}}
	for _, logged := range r.logged {
		if logged.position < start {
			continue
		}
		q := logged.auditRequest
		if q.resource != "" {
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

// loggedRequest is a request and where its event begins in the log.
type loggedRequest struct {
	auditRequest
	position int64
}

// readAudit adds what the log gained since the last call to r.logged. Every wait
// reads the log several times a second, and parsing all of it each time would take
// most of a long run.
func (r *permissionRun) readAudit() {
	r.Helper()
	lines, end, err := auditLines(r.env.auditPath, r.logEnd)
	if err != nil {
		r.Fatal(err)
	}
	position := end
	for _, line := range lines {
		position -= int64(len(line))
	}
	r.logEnd = end
	operator := impersonation.SAUsername(permissionNamespace, r.account)
	for _, line := range lines {
		start := position
		position += int64(len(line))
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
		}
		r.logged = append(r.logged, loggedRequest{auditRequest: q, position: start})
	}
}

// auditLines returns the whole lines of the log at path that begin at or after
// from. The API server appends while this reads, and a file can grow in the
// middle of a write, so both ends may be inside a line. A line that from cuts was
// begun earlier and is left out, and so is one that is not finished yet.
//
// The position it returns is where the last of those lines ends, or from if there
// is none. Reading on from there misses nothing.
func auditLines(path string, from int64) ([][]byte, int64, error) {
	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, 0, err
	}
	if info.Size() < from {
		return nil, 0, fmt.Errorf("audit log %s has %d bytes, less than the earlier position %d: it was rotated or truncated", path, info.Size(), from)
	}
	// Start one byte early: at a line boundary that byte is the newline before it.
	position := max(from-1, 0)
	if _, err := file.Seek(position, io.SeekStart); err != nil {
		return nil, 0, err
	}
	raw, err := io.ReadAll(file)
	if err != nil {
		return nil, 0, err
	}
	if from > 0 {
		var cut []byte
		cut, raw, _ = bytes.Cut(raw, []byte("\n"))
		position += int64(len(cut)) + 1
	}
	var lines [][]byte
	for line := range bytes.Lines(raw) {
		if bytes.HasSuffix(line, []byte("\n")) {
			lines = append(lines, line)
			position += int64(len(line))
		}
	}
	if len(lines) == 0 {
		return nil, from, nil
	}
	return lines, position, nil
}

func TestAuditLines(t *testing.T) {
	const first, second, third = `{"n":1}` + "\n", `{"n":2}` + "\n", `{"n":3}` + "\n"
	for _, tc := range []struct {
		name    string
		written string
		from    int
		// appended is written after the position was taken.
		appended string
		want     []string
	}{
		{name: "from the start", written: first + second, want: []string{first, second}},
		{name: "from a line boundary", written: first + second, from: len(first), want: []string{second}},
		{name: "from inside a line", written: first + second + third, from: len(first) + 3, want: []string{third}},
		{name: "from inside the first line", written: first + second, from: 1, want: []string{second}},
		{name: "from just before a newline", written: first + second, from: len(first) - 1, want: []string{second}},
		{name: "from the end", written: first + second, from: len(first + second)},
		{name: "an unfinished last line", written: first + second[:4], want: []string{first}},
		{name: "appended after the position", written: first, from: len(first), appended: second + third, want: []string{second, third}},
		{name: "a line finished after the position", written: first + second[:4], from: len(first) + 4, appended: second[4:] + third, want: []string{third}},
		{name: "a line still unfinished after the position", written: first + second[:4], from: len(first) + 4, appended: second[4:6]},
		{name: "an empty log"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "audit.log")
			if err := os.WriteFile(path, []byte(tc.written+tc.appended), 0o600); err != nil {
				t.Fatal(err)
			}
			lines, end, err := auditLines(path, int64(tc.from))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, line := range lines {
				got = append(got, string(line))
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("auditLines = %q, want %q", got, tc.want)
			}

			// Reading on from the returned position yields the rest, once.
			log := tc.written + tc.appended
			complete := log[:strings.LastIndex(log, "\n")+1]
			if len(got) > 0 && end != int64(len(complete)) || len(got) == 0 && end != int64(tc.from) {
				t.Errorf("auditLines ended at %d of %q, having begun at %d", end, log, tc.from)
			}
			const last = `{"n":4}` + "\n"
			if err := os.WriteFile(path, []byte(complete+last), 0o600); err != nil {
				t.Fatal(err)
			}
			if len(got) > 0 {
				if more, _, err := auditLines(path, end); err != nil || len(more) != 1 || string(more[0]) != last {
					t.Errorf("the next read = %q, %v, want %q", more, err, last)
				}
			}
		})
	}

	t.Run("a log shorter than the position", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "audit.log")
		if err := os.WriteFile(path, []byte(first), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := auditLines(path, int64(len(first)+1)); err == nil {
			t.Error("auditLines accepted a log that shrank")
		}
	})
}
