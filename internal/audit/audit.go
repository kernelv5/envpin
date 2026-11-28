// Package audit records who did what to the encrypted audit log (SPEC 10).
//
// Events never carry secret values: callers pass names, counts and flags only.
// The store seals every event with the data key before writing it.
package audit

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/store"
)

// Results of an audited action.
const (
	ResultOK     = "ok"
	ResultDenied = "denied"
	ResultError  = "error"
)

// maxField caps every text field of an event (in runes) so a caller cannot bloat the log
// or smuggle a long secret into it. A clipped field ends in clipMarker.
const (
	maxField   = 128
	clipMarker = "\u2026"
)

// Recorder appends audit events to the store. A nil *Recorder is valid and records nothing.
type Recorder struct {
	st     *store.Store
	errLog io.Writer
	mu     sync.Mutex // serialises errLog writes
	now    func() time.Time
}

// New returns a recorder writing to st. Failures to write an event are reported to
// errLog (nil = discard) and never fail the request being audited.
func New(st *store.Store, errLog io.Writer) *Recorder {
	if errLog == nil {
		errLog = io.Discard
	}
	return &Recorder{st: st, errLog: errLog, now: time.Now}
}

// Record writes one event for an authenticated caller p (nil = unknown caller).
// action is e.g. "read", "reveal", "write", "delete", "token.create"; result is
// "ok", "denied" or "error". detail is for counts and flags only ("count=5",
// "force"): NEVER pass a secret value.
func (r *Recorder) Record(req *http.Request, p *auth.Principal, action, workspace, key, result, detail string) {
	if r == nil {
		return
	}
	e := store.AuditEvent{
		Action:    action,
		Workspace: workspace,
		Key:       key,
		Result:    normResult(result),
		Detail:    detail,
	}
	if p != nil {
		e.User = p.User.Name
		e.TokenID = p.TokenID()
		e.TokenLabel = p.Label()
	}
	r.append(req, e)
}

// RecordAnon writes an event for a caller that is not authenticated, such as a
// failed login: user is the attempted user name (never the password).
func (r *Recorder) RecordAnon(req *http.Request, user, action, result, detail string) {
	if r == nil {
		return
	}
	r.append(req, store.AuditEvent{
		User:   user,
		Action: action,
		Result: normResult(result),
		Detail: detail,
	})
}

func (r *Recorder) append(req *http.Request, e store.AuditEvent) {
	e.Time = r.now().UTC()
	if req != nil {
		e.IP = auth.ClientIP(req)
	}
	for _, f := range []*string{&e.User, &e.TokenID, &e.TokenLabel, &e.IP, &e.Workspace, &e.Key, &e.Action, &e.Detail} {
		*f = clip(*f)
	}
	if r.st == nil {
		return
	}
	if err := r.st.AppendAudit(e); err != nil {
		r.mu.Lock()
		fmt.Fprintf(r.errLog, "%s audit: cannot record %q: %v\n", e.Time.Format(time.RFC3339), e.Action, err)
		r.mu.Unlock()
	}
}

// Logf writes a line to the recorder's error log (used by the API for internal
// errors). It must never be given secret values.
func (r *Recorder) Logf(format string, a ...any) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	fmt.Fprintf(r.errLog, "%s "+format+"\n", append([]any{r.now().UTC().Format(time.RFC3339)}, a...)...)
}

func normResult(s string) string {
	switch s {
	case ResultOK, ResultDenied, ResultError:
		return s
	case "":
		return ResultOK
	}
	return ResultError
}

// clip makes s valid UTF-8 and at most maxField runes, replacing the cut tail with clipMarker.
func clip(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if len(s) <= maxField { // fast path: at most maxField bytes means at most maxField runes
		return s
	}
	if utf8.RuneCountInString(s) <= maxField {
		return s
	}
	rs := []rune(s)
	return string(rs[:maxField-1]) + clipMarker
}
