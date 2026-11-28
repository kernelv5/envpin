package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
)

// aqSeed appends an event at a fixed time so filter tests are deterministic.
func (e *testEnv) aqSeed(ev store.AuditEvent) {
	e.t.Helper()
	e.must(e.st.AppendAudit(ev))
}

func aqQuery(t *testing.T, e *testEnv, who, query string) wire.AuditList {
	t.Helper()
	w := e.as(who, "GET", "/api/v1/audit"+query, nil)
	wantStatus(t, w, 200)
	return decode[wire.AuditList](t, w)
}

func aqIDs(l wire.AuditList) []string {
	var out []string
	for _, ev := range l.Events {
		out = append(out, ev.Key)
	}
	return out
}

func TestAuditQueryFilters(t *testing.T) {
	e := newTestEnv(t)
	base := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	// Key doubles as an event name in the assertions below. Oldest first.
	seed := []store.AuditEvent{
		{Time: base, User: "alice", TokenID: "tok1", TokenLabel: "laptop", IP: "10.0.0.1", Workspace: "dev", Key: "e1", Action: "read", Result: "ok"},
		{Time: base.Add(time.Hour), User: "alice", TokenID: "tok1", TokenLabel: "laptop", IP: "10.0.0.1", Workspace: "dev", Key: "e2", Action: "reveal", Result: "ok"},
		{Time: base.Add(2 * time.Hour), User: "bob", TokenID: "tok2", TokenLabel: "agent", IP: "10.0.0.2", Workspace: "prod", Key: "e3", Action: "mcp.read", Result: "denied"},
		{Time: base.Add(24 * time.Hour), User: "bob", TokenID: "tok2", TokenLabel: "agent", IP: "10.0.0.2", Workspace: "prod", Key: "e4", Action: "mcp.run", Result: "error"},
		{Time: base.Add(48 * time.Hour), User: "alice", Workspace: "", Key: "e5", Action: "login", Result: "ok"},
	}
	for _, ev := range seed {
		e.aqSeed(ev)
	}

	for _, tc := range []struct {
		name  string
		query string
		want  []string // newest first
	}{
		{"all", "?limit=100", []string{"e5", "e4", "e3", "e2", "e1"}},
		{"user", "?user=bob", []string{"e4", "e3"}},
		{"user exact", "?user=bo", nil},
		{"token label", "?token=laptop", []string{"e2", "e1"}},
		{"token id", "?token=tok2", []string{"e4", "e3"}},
		{"workspace", "?workspace=prod", []string{"e4", "e3"}},
		{"key", "?key=e2", []string{"e2"}},
		{"action exact", "?action=read", []string{"e1"}},
		{"action prefix", "?action=mcp.*", []string{"e4", "e3"}},
		{"action star", "?action=*", []string{"e5", "e4", "e3", "e2", "e1"}},
		{"result ok", "?result=ok", []string{"e5", "e2", "e1"}},
		{"result denied", "?result=denied", []string{"e3"}},
		{"result error", "?result=error", []string{"e4"}},
		{"since rfc3339", "?since=" + url.QueryEscape(base.Add(time.Hour).Format(time.RFC3339)), []string{"e5", "e4", "e3", "e2"}},
		{"until rfc3339", "?until=" + url.QueryEscape(base.Add(time.Hour).Format(time.RFC3339)), []string{"e2", "e1"}},
		{"since date", "?since=2026-03-11", []string{"e5", "e4"}},
		{"until date is end of day", "?until=2026-03-10", []string{"e3", "e2", "e1"}},
		{"same day range", "?since=2026-03-11&until=2026-03-11", []string{"e4"}},
		{"combined", "?user=alice&action=*&result=ok&since=2026-03-10&until=2026-03-10", []string{"e2", "e1"}},
		{"limit", "?limit=2", []string{"e5", "e4"}},
		{"no match", "?workspace=nowhere", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := aqQuery(t, e, "admin", tc.query)
			ids := aqIDs(got)
			if len(ids) != len(tc.want) || got.Count != len(tc.want) {
				t.Fatalf("keys = %v (count %d), want %v", ids, got.Count, tc.want)
			}
			for i := range ids {
				if ids[i] != tc.want[i] {
					t.Fatalf("keys = %v, want %v", ids, tc.want)
				}
			}
			if got.Events == nil {
				t.Fatal("events must be [] not null")
			}
		})
	}

	// Every field comes through.
	ev := aqQuery(t, e, "admin", "?key=e3").Events[0]
	want := wire.AuditEvent{ID: ev.ID, Time: base.Add(2 * time.Hour), User: "bob", TokenID: "tok2", TokenLabel: "agent", IP: "10.0.0.2", Workspace: "prod", Key: "e3", Action: "mcp.read", Result: "denied"}
	if ev.ID == "" || !ev.Time.Equal(want.Time) {
		t.Fatalf("event = %+v", ev)
	}
	ev.Time = want.Time
	if ev != want {
		t.Fatalf("event = %+v, want %+v", ev, want)
	}
}

func TestAuditQueryDefaultAndMaxLimit(t *testing.T) {
	e := newTestEnv(t)
	base := time.Now().UTC().Add(-time.Hour)
	for i := 0; i < 1100; i++ {
		e.aqSeed(store.AuditEvent{Time: base.Add(time.Duration(i) * time.Millisecond), User: "u", Action: "read", Result: "ok", Key: fmt.Sprintf("k%04d", i)})
	}
	if got := aqQuery(t, e, "admin", ""); got.Count != 200 || len(got.Events) != 200 || got.Events[0].Key != "k1099" {
		t.Fatalf("default limit: count=%d first=%s", got.Count, got.Events[0].Key)
	}
	if got := aqQuery(t, e, "admin", "?limit=1000"); got.Count != 1000 {
		t.Fatalf("limit=1000: count=%d", got.Count)
	}
	if got := aqQuery(t, e, "admin", "?limit=5000"); got.Count != 1000 {
		t.Fatalf("limit above max must clamp to 1000, got %d", got.Count)
	}
	if got := aqQuery(t, e, "admin", "?limit=1"); got.Count != 1 {
		t.Fatalf("limit=1: count=%d", got.Count)
	}
}

func TestAuditQueryBadParams(t *testing.T) {
	e := newTestEnv(t)
	for _, q := range []string{
		"?since=yesterday", "?since=2026-13-01", "?since=2026-03-10T25:00:00Z", "?until=10/03/2026",
		"?since=2026-03-12&until=2026-03-10", "?result=maybe", "?result=OK",
		"?limit=0", "?limit=-3", "?limit=abc", "?limit=1.5",
		"?action=mcp.*x", "?action=*.read",
		"?user=" + strings.Repeat("a", 300),
		"?user=%ff",
	} {
		t.Run(q, func(t *testing.T) {
			wantError(t, e.as("admin", "GET", "/api/v1/audit"+q, nil), 400, "bad_request")
		})
	}
	// since == until is a valid empty-or-single-instant range.
	wantStatus(t, e.as("admin", "GET", "/api/v1/audit?since=2026-03-10&until=2026-03-10", nil), 200)
}

func TestAuditQueryAdminOnly(t *testing.T) {
	e := newTestEnv(t)
	e.aqSeed(store.AuditEvent{User: "x", Action: "read", Result: "ok", Key: "KEEP"})
	for _, who := range []string{"nadmin", "rw", "ro", "narrow", "rotok", "runonly"} {
		t.Run(who, func(t *testing.T) {
			w := e.as(who, "GET", "/api/v1/audit", nil)
			wantError(t, w, 403, "forbidden")
			if strings.Contains(w.Body.String(), "KEEP") {
				t.Fatal("forbidden response leaks events")
			}
		})
	}
	for _, who := range []string{"none", "expired", "revoked"} {
		wantError(t, e.as(who, "GET", "/api/v1/audit", nil), 401, "unauthorized")
	}
	// Wrong methods are refused; the log is never writable through the API.
	for _, m := range []string{"POST", "PUT", "DELETE"} {
		wantError(t, e.as("admin", m, "/api/v1/audit", nil), 405, "method_not_allowed")
	}
	wantStatus(t, e.as("admin", "GET", "/api/v1/audit", nil), 200)

	// An admin web session may query too.
	e.mkWebUser("webadmin", "admin", nil)
	_, c := e.login("webadmin", webPassword)
	w := e.doWith("GET", "/api/v1/audit?action=user.create", nil, withCookie(c, ""))
	wantStatus(t, w, 200)
	if l := decode[wire.AuditList](t, w); l.Count == 0 {
		t.Fatal("web admin sees no user.create events")
	}
	// A web session of a normal user may not.
	e.mkWebUser("webuser", "user", nil)
	_, c = e.login("webuser", webPassword)
	wantError(t, e.doWith("GET", "/api/v1/audit", nil, withCookie(c, "")), 403, "forbidden")

	// A refused query is audited as a denial with the caller's token label; a successful
	// query is not (the UI polls it).
	evs := e.auditEvents(store.AuditFilter{Action: "audit"})
	if ev := hasEvent(evs, "audit", "ok"); ev != nil {
		t.Fatalf("a successful query must not audit itself: %+v", ev)
	}
	for _, label := range []string{"admin-narrow", "rw-full", "ro-full", "rw-prod-only", "rw-readonly", "rw-runonly", "web-session"} {
		found := false
		for _, ev := range evs {
			found = found || (ev.Result == "denied" && ev.TokenLabel == label && ev.IP == aqIP)
		}
		if !found {
			t.Errorf("no denied audit event for %s", label)
		}
	}
}

func TestAuditQueryNewestFirstAndNoSecretFields(t *testing.T) {
	e := newTestEnv(t)
	wantStatus(t, e.as("rw", "PUT", "/api/v1/workspaces/dev/items/NF_KEY", map[string]string{"value": "nf-secret-value-1"}), 201)
	wantStatus(t, e.as("rw", "GET", "/api/v1/workspaces/dev/items/NF_KEY?reveal=true", nil), 200)
	w := e.as("admin", "GET", "/api/v1/audit?key=NF_KEY", nil)
	wantStatus(t, w, 200)
	l := decode[wire.AuditList](t, w)
	if l.Count != 2 || l.Events[0].Action != "reveal" || l.Events[1].Action != "write" {
		t.Fatalf("events = %+v", l.Events)
	}
	if !l.Events[0].Time.After(l.Events[1].Time) && !l.Events[0].Time.Equal(l.Events[1].Time) {
		t.Fatal("not newest first")
	}
	if strings.Contains(w.Body.String(), "nf-secret-value-1") {
		t.Fatal("audit response contains a value")
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q", cc)
	}
}

// ---- coverage: every value-touching and admin route is audited ----

const aqIP = "192.0.2.1" // httptest.NewRequest's RemoteAddr host

type aqStep struct {
	name   string
	run    func() *httptest.ResponseRecorder
	status int
	want   store.AuditEvent // Action, Result, User, TokenLabel, Workspace, Key are compared
	detail string           // substring the detail must contain
}

func TestAuditCoversEveryRouteExactlyOnce(t *testing.T) {
	e := newTestEnv(t)
	const (
		v1, v2         = "cov-value-one-A1B2C3", "cov-value-two-D4E5F6"
		pwNew, pwReset = "cov-newuser-pass-1", "cov-newuser-pass-2"
		wsName         = "cov-ws"
	)
	started := time.Now().UTC().Add(-time.Second)
	e.mkWebUser("webby", "user", map[string]string{"dev": "read-write"})
	itemBase := "/api/v1/workspaces/dev/items/"

	var cookie *http.Cookie
	var csrf string
	var tokenID, tokenPlain string
	web := func(method, path string, body any) *httptest.ResponseRecorder {
		return e.doWith(method, path, body, withCookie(cookie, csrf))
	}
	as := func(who, method, path string, body any) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder { return e.as(who, method, path, body) }
	}
	// Another user's token, for the "revoke someone else's token" denial.
	adminToks, err := e.st.ListTokens(e.users["admin"].ID)
	e.must(err)
	var adminFullID string
	for _, tk := range adminToks {
		if tk.Label == "admin-full" {
			adminFullID = tk.ID
		}
	}
	if adminFullID == "" {
		t.Fatal("fixture token admin-full not found")
	}
	secretsWritten := []string{v1, v2, pwNew, pwReset, webPassword, "cov-bad-password-zz"}

	steps := []aqStep{
		{name: "login denied", status: 401,
			run:  func() *httptest.ResponseRecorder { w, _ := e.login("webby", "cov-bad-password-zz"); return w },
			want: store.AuditEvent{Action: "login", Result: "denied", User: "webby"}},
		{name: "login unknown user", status: 401,
			run:  func() *httptest.ResponseRecorder { w, _ := e.login("ghost", "cov-bad-password-zz"); return w },
			want: store.AuditEvent{Action: "login", Result: "denied", User: unknownLoginUser}},
		{name: "login ok", status: 200,
			run: func() *httptest.ResponseRecorder {
				w, c := e.login("webby", webPassword)
				cookie = c
				if w.Code == 200 {
					csrf = decode[wire.SessionInfo](t, w).CSRFToken
				}
				return w
			},
			want: store.AuditEvent{Action: "login", Result: "ok", User: "webby", TokenLabel: "web-session"}},
		{name: "list items", status: 200, run: as("rw", "GET", "/api/v1/workspaces/dev/items", nil),
			want: store.AuditEvent{Action: "read", Result: "ok", User: "rw", TokenLabel: "rw-full", Workspace: "dev"}, detail: "count="},
		{name: "get item masked", status: 200, run: as("rw", "GET", itemBase+"DB_PASSWORD", nil),
			want: store.AuditEvent{Action: "read", Result: "ok", User: "rw", TokenLabel: "rw-full", Workspace: "dev", Key: "DB_PASSWORD"}},
		{name: "reveal item", status: 200, run: as("rw", "GET", itemBase+"DB_PASSWORD?reveal=true", nil),
			want: store.AuditEvent{Action: "reveal", Result: "ok", User: "rw", TokenLabel: "rw-full", Workspace: "dev", Key: "DB_PASSWORD"}},
		{name: "put item (token)", status: 201, run: as("rw", "PUT", itemBase+"COV_KEY", map[string]string{"value": v1}),
			want: store.AuditEvent{Action: "write", Result: "ok", User: "rw", TokenLabel: "rw-full", Workspace: "dev", Key: "COV_KEY"}, detail: "version=1"},
		{name: "put item (web session)", status: 200, run: func() *httptest.ResponseRecorder {
			return web("PUT", itemBase+"COV_KEY", map[string]string{"value": v2})
		},
			want: store.AuditEvent{Action: "write", Result: "ok", User: "webby", TokenLabel: "web-session", Workspace: "dev", Key: "COV_KEY"}, detail: "version=2"},
		{name: "versions", status: 200, run: as("rw", "GET", itemBase+"COV_KEY/versions", nil),
			want: store.AuditEvent{Action: "history", Result: "ok", User: "rw", TokenLabel: "rw-full", Workspace: "dev", Key: "COV_KEY"}},
		{name: "rollback", status: 200, run: as("rw", "POST", itemBase+"COV_KEY/rollback", map[string]int{"version": 1}),
			want: store.AuditEvent{Action: "rollback", Result: "ok", User: "rw", TokenLabel: "rw-full", Workspace: "dev", Key: "COV_KEY"}, detail: "from=1"},
		{name: "delete item", status: 204, run: as("rw", "DELETE", itemBase+"COV_KEY", nil),
			want: store.AuditEvent{Action: "delete", Result: "ok", User: "rw", TokenLabel: "rw-full", Workspace: "dev", Key: "COV_KEY"}},
		{name: "env load", status: 200, run: as("rw", "POST", "/api/v1/env", envReq("dev", "bash", "")),
			want: store.AuditEvent{Action: "env.load", Result: "ok", User: "rw", TokenLabel: "rw-full", Workspace: "dev"}},
		{name: "env run (run-only token)", status: 200, run: as("runonly", "POST", "/api/v1/env", envReq("dev", "json", "run")),
			want: store.AuditEvent{Action: "env.run", Result: "ok", User: "rw", TokenLabel: "rw-runonly", Workspace: "dev"}},
		{name: "env load denied (run-only)", status: 403, run: as("runonly", "POST", "/api/v1/env", envReq("dev", "bash", "")),
			want: store.AuditEvent{Action: "env.load", Result: "denied", User: "rw", TokenLabel: "rw-runonly", Workspace: "dev"}},
		{name: "env load hidden workspace", status: 404, run: as("ro", "POST", "/api/v1/env", envReq("prod", "bash", "")),
			want: store.AuditEvent{Action: "env.load", Result: "denied", User: "ro", TokenLabel: "ro-full", Workspace: "prod"}},
		{name: "read denied (run-only)", status: 403, run: as("runonly", "GET", itemBase+"DB_PASSWORD", nil),
			want: store.AuditEvent{Action: "read", Result: "denied", User: "rw", TokenLabel: "rw-runonly", Workspace: "dev", Key: "DB_PASSWORD"}},
		{name: "reveal denied (run-only)", status: 403, run: as("runonly", "GET", itemBase+"DB_PASSWORD?reveal=true", nil),
			want: store.AuditEvent{Action: "reveal", Result: "denied", User: "rw", TokenLabel: "rw-runonly", Workspace: "dev", Key: "DB_PASSWORD"}},
		{name: "write denied (read-only grant)", status: 403, run: as("ro", "PUT", itemBase+"COV_KEY", map[string]string{"value": "cov-denied-value-QQ"}),
			want: store.AuditEvent{Action: "write", Result: "denied", User: "ro", TokenLabel: "ro-full", Workspace: "dev", Key: "COV_KEY"}},
		{name: "delete denied (read-only token)", status: 403, run: as("rotok", "DELETE", itemBase+"DB_PASSWORD", nil),
			want: store.AuditEvent{Action: "delete", Result: "denied", User: "rw", TokenLabel: "rw-readonly", Workspace: "dev", Key: "DB_PASSWORD"}},
		{name: "rollback denied", status: 403, run: as("ro", "POST", itemBase+"DB_PASSWORD/rollback", map[string]int{"version": 1}),
			want: store.AuditEvent{Action: "rollback", Result: "denied", User: "ro", TokenLabel: "ro-full", Workspace: "dev", Key: "DB_PASSWORD"}},
		{name: "versions of missing key", status: 404, run: as("rw", "GET", itemBase+"NOPE_KEY/versions", nil),
			want: store.AuditEvent{Action: "history", Result: "error", User: "rw", TokenLabel: "rw-full", Workspace: "dev", Key: "NOPE_KEY"}},
		{name: "get missing key", status: 404, run: as("rw", "GET", itemBase+"NOPE_KEY", nil),
			want: store.AuditEvent{Action: "read", Result: "error", User: "rw", TokenLabel: "rw-full", Workspace: "dev", Key: "NOPE_KEY"}},

		{name: "workspace create", status: 201, run: as("admin", "POST", "/api/v1/workspaces", map[string]string{"name": wsName}),
			want: store.AuditEvent{Action: "workspace.create", Result: "ok", User: "admin", TokenLabel: "admin-full", Workspace: wsName}},
		{name: "workspace create denied", status: 403, run: as("rw", "POST", "/api/v1/workspaces", map[string]string{"name": "cov-nope"}),
			want: store.AuditEvent{Action: "workspace.create", Result: "denied", User: "rw", TokenLabel: "rw-full"}},
		{name: "workspace delete denied (narrowed admin)", status: 403, run: as("nadmin", "DELETE", "/api/v1/workspaces/"+wsName, nil),
			want: store.AuditEvent{Action: "workspace.delete", Result: "denied", User: "admin", TokenLabel: "admin-narrow"}},
		{name: "workspace delete", status: 204, run: as("admin", "DELETE", "/api/v1/workspaces/"+wsName+"?force=true", nil),
			want: store.AuditEvent{Action: "workspace.delete", Result: "ok", User: "admin", TokenLabel: "admin-full", Workspace: wsName}},

		{name: "user create", status: 201, run: as("admin", "POST", "/api/v1/users", map[string]string{"name": "cov-user", "password": pwNew}),
			want: store.AuditEvent{Action: "user.create", Result: "ok", User: "admin", TokenLabel: "admin-full"}, detail: "user=cov-user"},
		{name: "user create denied", status: 403, run: as("rw", "POST", "/api/v1/users", map[string]string{"name": "cov-user2", "password": pwNew}),
			want: store.AuditEvent{Action: "user.create", Result: "denied", User: "rw", TokenLabel: "rw-full"}},
		{name: "grant", status: 200, run: as("admin", "POST", "/api/v1/users/cov-user/grants", map[string]string{"workspace": "dev", "access": "read"}),
			want: store.AuditEvent{Action: "grant", Result: "ok", User: "admin", TokenLabel: "admin-full", Workspace: "dev"}, detail: "user=cov-user"},
		{name: "revoke", status: 200, run: as("admin", "DELETE", "/api/v1/users/cov-user/grants/dev", nil),
			want: store.AuditEvent{Action: "revoke", Result: "ok", User: "admin", TokenLabel: "admin-full", Workspace: "dev"}, detail: "user=cov-user"},
		{name: "password", status: 204, run: as("admin", "POST", "/api/v1/users/cov-user/password", map[string]string{"password": pwReset}),
			want: store.AuditEvent{Action: "user.password", Result: "ok", User: "admin", TokenLabel: "admin-full"}, detail: "user=cov-user"},
		{name: "password denied", status: 403, run: as("rw", "POST", "/api/v1/users/cov-user/password", map[string]string{"password": pwReset}),
			want: store.AuditEvent{Action: "user.password", Result: "denied", User: "rw", TokenLabel: "rw-full"}},
		{name: "grant denied", status: 403, run: as("rw", "POST", "/api/v1/users/cov-user/grants", map[string]string{"workspace": "dev", "access": "read"}),
			want: store.AuditEvent{Action: "grant", Result: "denied", User: "rw", TokenLabel: "rw-full"}},
		{name: "revoke denied", status: 403, run: as("rw", "DELETE", "/api/v1/users/cov-user/grants/dev", nil),
			want: store.AuditEvent{Action: "revoke", Result: "denied", User: "rw", TokenLabel: "rw-full"}},
		{name: "user delete denied", status: 403, run: as("rw", "DELETE", "/api/v1/users/cov-user", nil),
			want: store.AuditEvent{Action: "user.delete", Result: "denied", User: "rw", TokenLabel: "rw-full"}},
		{name: "user delete", status: 204, run: as("admin", "DELETE", "/api/v1/users/cov-user", nil),
			want: store.AuditEvent{Action: "user.delete", Result: "ok", User: "admin", TokenLabel: "admin-full"}, detail: "user=cov-user"},

		{name: "token create", status: 201, run: func() *httptest.ResponseRecorder {
			w := e.as("admin", "POST", "/api/v1/tokens", map[string]any{"label": "cov-token"})
			if w.Code == 201 {
				ct := decode[wire.CreatedToken](t, w)
				tokenID, tokenPlain = ct.ID, ct.Plain
			}
			return w
		}, want: store.AuditEvent{Action: "token.create", Result: "ok", User: "admin", TokenLabel: "admin-full"}},
		{name: "token revoke", status: 204, run: func() *httptest.ResponseRecorder {
			return e.as("admin", "DELETE", "/api/v1/tokens/"+tokenID, nil)
		}, want: store.AuditEvent{Action: "token.revoke", Result: "ok", User: "admin", TokenLabel: "admin-full"}},
		{name: "token create denied (narrowed)", status: 403, run: as("nadmin", "POST", "/api/v1/tokens", map[string]any{"label": "cov-token-2"}),
			want: store.AuditEvent{Action: "token.create", Result: "denied", User: "admin", TokenLabel: "admin-narrow"}},
		{name: "token revoke denied (other user)", status: 403, run: as("ro", "DELETE", "/api/v1/tokens/"+adminFullID, nil),
			want: store.AuditEvent{Action: "token.revoke", Result: "denied", User: "ro", TokenLabel: "ro-full"}},

		{name: "settings", status: 200, run: as("admin", "PUT", "/api/v1/settings", map[string]string{"clipboard_clear": "25s"}),
			want: store.AuditEvent{Action: "settings", Result: "ok", User: "admin", TokenLabel: "admin-full"}},
		{name: "settings denied", status: 403, run: as("rw", "PUT", "/api/v1/settings", map[string]string{"clipboard_clear": "25s"}),
			want: store.AuditEvent{Action: "settings", Result: "denied", User: "rw", TokenLabel: "rw-full"}},

		{name: "logout", status: 204, run: func() *httptest.ResponseRecorder { return web("POST", "/api/v1/auth/logout", nil) },
			want: store.AuditEvent{Action: "logout", Result: "ok", User: "webby", TokenLabel: "web-session"}},
		{name: "logout with a token is refused", status: 403, run: as("rw", "POST", "/api/v1/auth/logout", nil),
			want: store.AuditEvent{Action: "logout", Result: "denied", User: "rw", TokenLabel: "rw-full"}},
	}

	for _, s := range steps {
		before := len(e.auditEvents(store.AuditFilter{Limit: 100000}))
		w := s.run()
		if w.Code != s.status {
			t.Fatalf("%s: status = %d, want %d; body: %s", s.name, w.Code, s.status, w.Body.String())
		}
		all := e.auditEvents(store.AuditFilter{Limit: 100000})
		if len(all)-before != 1 {
			t.Fatalf("%s: wrote %d audit events, want exactly 1: %+v", s.name, len(all)-before, all[:max(0, len(all)-before)])
		}
		got := all[0]
		if got.Action != s.want.Action || got.Result != s.want.Result || got.User != s.want.User ||
			got.TokenLabel != s.want.TokenLabel || got.Workspace != s.want.Workspace || got.Key != s.want.Key {
			t.Errorf("%s: event = %+v, want %+v", s.name, got, s.want)
		}
		if got.ID == "" || got.IP != aqIP || got.Time.Before(started) || got.Time.After(time.Now().Add(time.Second)) {
			t.Errorf("%s: id/ip/time wrong: %+v", s.name, got)
		}
		switch {
		case s.want.TokenLabel == "web-session" || s.want.TokenLabel == "":
			if got.TokenID != "" {
				t.Errorf("%s: session/anonymous event carries token id %q", s.name, got.TokenID)
			}
		default:
			tk, err := e.st.GetToken(got.TokenID)
			if err != nil || tk.Label != s.want.TokenLabel {
				t.Errorf("%s: token id %q does not resolve to label %q (%v)", s.name, got.TokenID, s.want.TokenLabel, err)
			}
		}
		if s.detail != "" && !strings.Contains(got.Detail, s.detail) {
			t.Errorf("%s: detail = %q, want it to contain %q", s.name, got.Detail, s.detail)
		}
	}

	// Nothing the test wrote or any credential may appear in any event or in the error log.
	secrets := append([]string{valDBPass, valLevel, valExpired, valNote, valProd, "future-secret-value-123", tokenPlain, csrf, cookie.Value}, secretsWritten...)
	for _, tk := range e.tokens {
		secrets = append(secrets, tk)
	}
	all := e.auditEvents(store.AuditFilter{Limit: 100000})
	apiBody := e.as("admin", "GET", "/api/v1/audit?limit=1000", nil).Body.String()
	for _, ev := range all {
		raw, _ := json.Marshal(ev)
		for _, s := range secrets {
			if s != "" && strings.Contains(string(raw), s) {
				t.Fatalf("audit event contains %q: %s", s, raw)
			}
		}
		if strings.Contains(string(raw), "argon2") {
			t.Fatalf("audit event contains a password hash: %s", raw)
		}
	}
	for _, s := range secrets {
		if s == "" {
			continue
		}
		if strings.Contains(apiBody, s) {
			t.Fatalf("GET /audit response contains %q", s)
		}
		if strings.Contains(e.errLog.String(), s) {
			t.Fatalf("error log contains %q", s)
		}
	}
	if strings.Contains(apiBody, "epk_") {
		t.Fatal("GET /audit response contains a token")
	}
}

// Calls that cannot be attributed to a caller leave no event, and read-only
// metadata routes (lists of users, grants, tokens, workspaces, settings, server) are not
// value-touching; this pins that behaviour so a change is a conscious decision.
func TestAuditUnauditedRoutesAreMetadataOnly(t *testing.T) {
	e := newTestEnv(t)
	n := len(e.auditEvents(store.AuditFilter{Limit: 100000}))
	for _, p := range []string{"/api/v1/health", "/api/v1/version", "/api/v1/ping", "/api/v1/workspaces", "/api/v1/users", "/api/v1/users/rw/grants",
		"/api/v1/tokens", "/api/v1/settings", "/api/v1/server", "/api/v1/audit"} {
		if w := e.as("admin", "GET", p, nil); w.Code != 200 {
			t.Fatalf("GET %s = %d", p, w.Code)
		}
	}
	if got := len(e.auditEvents(store.AuditFilter{Limit: 100000})); got != n {
		t.Fatalf("metadata reads wrote %d events", got-n)
	}
}

func TestAuditQueryUntilFarFuture(t *testing.T) {
	e := newTestEnv(t)
	e.aqSeed(store.AuditEvent{User: "u", Action: "read", Result: "ok", Key: "NOW"})
	for _, q := range []string{"?until=9999-12-31", "?until=2262-12-31", "?until=2300-01-01T00:00:00Z", "?since=0001-01-01", "?since=1900-01-01&until=9999-12-31"} {
		if got := aqQuery(t, e, "admin", q); got.Count != 1 {
			t.Errorf("%s: count = %d, want 1", q, got.Count)
		}
	}
	if got := aqQuery(t, e, "admin", "?since=9999-12-31"); got.Count != 0 {
		t.Errorf("since far future: count = %d, want 0", got.Count)
	}
}

func TestFailedLoginAuditNeverHoldsAttemptedUnknownName(t *testing.T) {
	e := newTestEnv(t)
	e.mkWebUser("webby", "user", nil)
	typedPassword := "my-secret-pw-typed-in-username-box"
	for _, name := range []string{typedPassword, strings.Repeat("A", 60000), "", "nobody"} {
		w, _ := e.login(name, "whatever-password-1")
		wantError(t, w, 401, "unauthorized")
	}
	w, _ := e.login("webby", "wrong-password-xx") // a known name is logged as is
	wantError(t, w, 401, "unauthorized")

	evs := e.auditEvents(store.AuditFilter{Action: "login"})
	if len(evs) != 5 {
		t.Fatalf("login events = %d, want 5", len(evs))
	}
	var unknown, known int
	for _, ev := range evs {
		raw, _ := json.Marshal(ev)
		if len(raw) > 1024 {
			t.Fatalf("event is %d bytes", len(raw))
		}
		if strings.Contains(string(raw), typedPassword) || strings.Contains(string(raw), "AAAA") || strings.Contains(string(raw), "nobody") {
			t.Fatalf("event holds the attempted name: %s", raw)
		}
		switch ev.User {
		case unknownLoginUser:
			unknown++
		case "webby":
			known++
		default:
			t.Fatalf("unexpected user %q", ev.User)
		}
	}
	if unknown != 4 || known != 1 {
		t.Fatalf("unknown=%d known=%d", unknown, known)
	}
}
