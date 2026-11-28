package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
)

func init() {
	registerRoutes(func(a *API, mux *http.ServeMux) {
		mux.HandleFunc("GET "+apiPrefix+"audit", a.withAuth(a.queryAudit))
	})
}

// unknownLoginUser stands in for the user of a failed login whose name matches no account.
const unknownLoginUser = "(unknown user)"

// loginAuditName is the user recorded for a failed login: the account's real name when
// the attempted name exists, otherwise a fixed placeholder. The attempted text of an
// unknown name is never logged, because people sometimes type a password into the
// username box.
func (a *API) loginAuditName(attempted string) string {
	if u, err := a.Store.GetUserByName(attempted); err == nil && u != nil && u.Name != "" {
		return u.Name
	}
	return unknownLoginUser
}

// Limits for GET /audit.
const (
	auditDefaultLimit = 200
	auditMaxLimit     = 1000
	auditMaxParamLen  = 256
)

// parseAuditTime reads RFC 3339 or YYYY-MM-DD (UTC). For a bare date, endOfDay selects
// the last instant of that day instead of its start.
func parseAuditTime(name, raw string, endOfDay bool) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		if endOfDay {
			t = t.Add(24*time.Hour - time.Nanosecond)
		}
		return t, nil
	}
	return time.Time{}, errBad("query parameter %q must be an RFC 3339 time or a YYYY-MM-DD date", name)
}

// auditFilterFromQuery validates the query string of GET /audit.
func auditFilterFromQuery(r *http.Request) (store.AuditFilter, error) {
	q := r.URL.Query()
	var f store.AuditFilter
	var err error
	if v := q.Get("since"); v != "" {
		if f.Since, err = parseAuditTime("since", v, false); err != nil {
			return f, err
		}
	}
	if v := q.Get("until"); v != "" {
		if f.Until, err = parseAuditTime("until", v, true); err != nil {
			return f, err
		}
	}
	if !f.Since.IsZero() && !f.Until.IsZero() && f.Until.Before(f.Since) {
		return f, errBad("query parameter %q must not be before %q", "until", "since")
	}
	for name, dst := range map[string]*string{
		"user": &f.User, "token": &f.Token, "workspace": &f.Workspace, "key": &f.Key, "action": &f.Action,
	} {
		v := q.Get(name)
		if len(v) > auditMaxParamLen || !utf8.ValidString(v) {
			return f, errBad("query parameter %q is not valid", name)
		}
		*dst = v
	}
	if strings.Contains(strings.TrimSuffix(f.Action, "*"), "*") {
		return f, errBad("query parameter %q may only end in *", "action")
	}
	switch res := q.Get("result"); res {
	case "", "ok", "denied", "error":
		f.Result = res
	default:
		return f, errBad("query parameter %q must be ok, denied or error", "result")
	}
	f.Limit = auditDefaultLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return f, errBad("query parameter %q must be a positive integer", "limit")
		}
		f.Limit = min(n, auditMaxLimit)
	}
	return f, nil
}

// queryAudit is GET /api/v1/audit (admin only, newest first). A successful read of the
// log is not itself audited (the web UI polls it); a refused attempt is recorded as a
// denied "audit" event so an agent probing the log shows up in it.
func (a *API) queryAudit(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if !a.requireAdmin(w, r, p, "audit") {
		return
	}
	f, err := auditFilterFromQuery(r)
	if err != nil {
		a.writeErr(w, err)
		return
	}
	evs, err := a.Store.QueryAudit(f)
	if err != nil {
		a.writeErr(w, err)
		return
	}
	out := wire.AuditList{Count: len(evs), Events: make([]wire.AuditEvent, 0, len(evs))}
	for _, e := range evs {
		out.Events = append(out.Events, wire.AuditEvent{
			ID: e.ID, Time: e.Time, User: e.User, TokenID: e.TokenID, TokenLabel: e.TokenLabel,
			IP: e.IP, Workspace: e.Workspace, Key: e.Key, Action: e.Action, Result: e.Result, Detail: e.Detail,
		})
	}
	writeJSON(w, http.StatusOK, out)
}
