package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/store"
)

// assertNoValuesInAudit scans every stored audit event (and the error log) for any value
// the tests ever wrote or that the fixtures hold.
func (e *testEnv) assertNoValuesInAudit() {
	e.t.Helper()
	evs := e.auditEvents(store.AuditFilter{Limit: 100000})
	if len(evs) == 0 {
		e.t.Fatal("no audit events to scan")
	}
	secrets := append([]string{valDBPass, valLevel, valExpired, valNote, valProd, trickyValue, "future-secret-value-123"}, e.secrets...)
	for _, ev := range evs {
		raw, _ := json.Marshal(ev)
		for _, s := range secrets {
			if len(s) >= 6 && strings.Contains(string(raw), s) {
				e.t.Fatalf("audit event contains a value (%q): %s", s, raw)
			}
		}
		if strings.Contains(string(raw), "epk_") {
			e.t.Fatalf("audit event contains a token: %s", raw)
		}
	}
	for _, s := range secrets {
		if len(s) >= 6 && strings.Contains(e.errLog.String(), s) {
			e.t.Fatalf("error log contains a value (%q): %s", s, e.errLog.String())
		}
	}
}

func TestAuditCoversEveryAction(t *testing.T) {
	e := newTestEnv(t)
	base := "/api/v1/workspaces/dev/items/"
	e.mkWebUser("auditee", "user", nil)

	steps := []struct {
		who, method, path string
		body              any
	}{
		{"rw", "GET", "/api/v1/workspaces/dev/items", nil},
		{"rw", "GET", base + "DB_PASSWORD", nil},
		{"rw", "GET", base + "DB_PASSWORD?reveal=true", nil},
		{"rw", "PUT", base + "AUD_KEY", map[string]string{"value": "audit-value-one"}},
		{"rw", "PUT", base + "AUD_KEY", map[string]string{"value": "audit-value-two"}},
		{"rw", "GET", base + "AUD_KEY/versions", nil},
		{"rw", "POST", base + "AUD_KEY/rollback", map[string]int{"version": 1}},
		{"rw", "DELETE", base + "AUD_KEY", nil},
		{"rw", "POST", "/api/v1/env", envReq("dev", "bash", "")},
		{"runonly", "POST", "/api/v1/env", envReq("dev", "json", "run")},
		{"ro", "PUT", base + "AUD_KEY", map[string]string{"value": "denied-write-value"}},
		{"runonly", "GET", base + "DB_PASSWORD", nil},
		{"admin", "POST", "/api/v1/workspaces", map[string]string{"name": "aud-ws"}},
		{"admin", "DELETE", "/api/v1/workspaces/aud-ws?force=true", nil},
		{"admin", "POST", "/api/v1/users", map[string]string{"name": "aud-user", "password": "aud-user-pass-1"}},
		{"admin", "POST", "/api/v1/users/aud-user/grants", map[string]string{"workspace": "dev", "access": "read"}},
		{"admin", "DELETE", "/api/v1/users/aud-user/grants/dev", nil},
		{"admin", "POST", "/api/v1/users/aud-user/password", map[string]string{"password": "aud-user-pass-2"}},
		{"admin", "DELETE", "/api/v1/users/aud-user", nil},
		{"admin", "POST", "/api/v1/tokens", map[string]string{"label": "aud-token"}},
		{"admin", "PUT", "/api/v1/settings", map[string]string{"clipboard_clear": "25s"}},
	}
	for _, s := range steps {
		w := e.as(s.who, s.method, s.path, s.body)
		if w.Code >= 500 {
			t.Fatalf("%s %s: %d %s", s.method, s.path, w.Code, w.Body.String())
		}
	}
	// A token revoke and a failed + successful login.
	ct := createTok(t, e, "admin", map[string]any{"label": "to-revoke"}, 201)
	wantStatus(t, e.as("admin", "DELETE", "/api/v1/tokens/"+ct.ID, nil), 204)
	e.login("auditee", "bad")
	e.login("auditee", webPassword)

	evs := e.auditEvents(store.AuditFilter{Limit: 1000})
	for _, w := range []struct{ action, result string }{
		{"read", "ok"}, {"reveal", "ok"}, {"write", "ok"}, {"history", "ok"}, {"rollback", "ok"}, {"delete", "ok"},
		{"env.load", "ok"}, {"env.run", "ok"}, {"write", "denied"}, {"read", "denied"},
		{"workspace.create", "ok"}, {"workspace.delete", "ok"},
		{"user.create", "ok"}, {"grant", "ok"}, {"revoke", "ok"}, {"user.password", "ok"}, {"user.delete", "ok"},
		{"token.create", "ok"}, {"token.revoke", "ok"}, {"settings", "ok"},
		{"login", "ok"}, {"login", "denied"},
	} {
		if hasEvent(evs, w.action, w.result) == nil {
			t.Errorf("no audit event %s/%s", w.action, w.result)
		}
	}

	find := func(action, result, key string) *store.AuditEvent {
		for i := range evs {
			if evs[i].Action == action && evs[i].Result == result && evs[i].Key == key {
				return &evs[i]
			}
		}
		return nil
	}
	if ev := find("read", "ok", ""); ev == nil || ev.Detail != "count=5" || ev.Workspace != "dev" {
		t.Errorf("list read event = %+v (want one event per call with count=5)", ev)
	}
	if ev := find("reveal", "ok", "DB_PASSWORD"); ev == nil || ev.User != "rw" || ev.TokenLabel != "rw-full" || ev.TokenID == "" || ev.IP == "" || ev.Time.IsZero() || ev.ID == "" {
		t.Errorf("reveal event = %+v", ev)
	}
	if ev := find("write", "denied", "AUD_KEY"); ev == nil || ev.User != "ro" || ev.TokenLabel != "ro-full" {
		t.Errorf("denied write = %+v", ev)
	}
	if ev := find("read", "denied", "DB_PASSWORD"); ev == nil || ev.TokenLabel != "rw-runonly" {
		t.Errorf("denied run-only read = %+v", ev)
	}
	if ev := find("write", "ok", "AUD_KEY"); ev == nil || !strings.Contains(ev.Detail, "version=") {
		t.Errorf("write event = %+v", ev)
	}
	// Failed login records the attempted name only.
	for _, ev := range evs {
		if ev.Action == "login" && ev.Result == "denied" && (ev.User != "auditee" || ev.TokenID != "") {
			t.Errorf("denied login event = %+v", ev)
		}
	}
	e.assertNoValuesInAudit()
}

func TestAuditRecordsErrorsAndNotFound(t *testing.T) {
	e := newTestEnv(t)
	wantStatus(t, e.as("rw", "GET", "/api/v1/workspaces/dev/items/NOPE_KEY", nil), 404)
	wantStatus(t, e.as("rw", "PUT", "/api/v1/workspaces/dev/items/1bad", map[string]string{"value": "x1234567"}), 400)
	wantStatus(t, e.as("ro", "GET", "/api/v1/workspaces/prod/items", nil), 404) // hidden workspace
	evs := e.auditEvents(store.AuditFilter{})
	if ev := hasEvent(evs, "read", "error"); ev == nil || ev.Key != "NOPE_KEY" || ev.Detail != "status=404" {
		t.Errorf("read error event = %+v", ev)
	}
	if ev := hasEvent(evs, "write", "error"); ev == nil || ev.Detail != "status=400" {
		t.Errorf("write error event = %+v", ev)
	}
	if ev := hasEvent(evs, "read", "denied"); ev == nil || ev.Workspace != "prod" || ev.User != "ro" {
		t.Errorf("hidden workspace attempt = %+v", ev)
	}
	// Unauthenticated calls create no audit noise.
	n := len(evs)
	e.as("none", "GET", "/api/v1/workspaces/dev/items", nil)
	e.as("expired", "GET", "/api/v1/workspaces/dev/items", nil)
	if got := len(e.auditEvents(store.AuditFilter{})); got != n {
		t.Errorf("unauthenticated requests created %d events", got-n)
	}
}

func TestAuditNeverHoldsValuesAfterMatrix(t *testing.T) {
	e := newTestEnv(t)
	// Writes with distinctive values, through every value-carrying route.
	vals := []string{"zz-write-value-alpha", "zz-write-value-beta", "zz-pw-gamma-delta-1", "zz-note-body-epsilon"}
	wantStatus(t, e.as("rw", "PUT", "/api/v1/workspaces/dev/items/Z_KEY", map[string]string{"value": vals[0]}), 201)
	wantStatus(t, e.as("rw", "PUT", "/api/v1/workspaces/dev/items/Z_KEY", map[string]string{"value": vals[1]}), 200)
	wantStatus(t, e.as("admin", "POST", "/api/v1/users", map[string]string{"name": "zuser", "password": vals[2]}), 201)
	wantStatus(t, e.as("rw", "PUT", "/api/v1/workspaces/dev/items/Zed%20note", map[string]any{"type": "note", "value": vals[3]}), 201)
	e.as("rw", "GET", "/api/v1/workspaces/dev/items/Z_KEY?reveal=true", nil)
	e.as("rw", "POST", "/api/v1/env", envReq("dev", "bash", ""))
	e.as("ro", "PUT", "/api/v1/workspaces/dev/items/Z_KEY", map[string]string{"value": "zz-denied-value-zeta"})
	e.as("rw", "PUT", "/api/v1/workspaces/dev/items/Z_KEY", `{"value":"zz-broken-value-eta",}`)
	e.as("rw", "PUT", "/api/v1/workspaces/dev/items/Z_KEY", `{"value":"zz-unknown-field-theta","x":1}`)
	e.secrets = append(e.secrets, vals...)
	e.secrets = append(e.secrets, "zz-denied-value-zeta", "zz-broken-value-eta", "zz-unknown-field-theta")
	e.assertNoValuesInAudit()
}
