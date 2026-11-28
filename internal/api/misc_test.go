package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/audit"
	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/version"
	"github.com/kernelv5/envpin/internal/wire"
)

func TestHealthVersionPing(t *testing.T) {
	e := newTestEnv(t)
	h := e.doWith("GET", "/api/v1/health", nil, nil)
	wantStatus(t, h, 200)
	if got := decode[wire.Health](t, h); got.Status != "ok" {
		t.Fatalf("health = %+v", got)
	}
	v := decode[wire.Version](t, e.doWith("GET", "/api/v1/version", nil, nil))
	if v.Server != version.Version || v.API != "v1" || v.MinCLI != version.MinCLI || v.TLS {
		t.Fatalf("version = %+v", v)
	}
	before := time.Now().Add(-time.Second)
	p := decode[wire.Ping](t, e.as("runonly", "GET", "/api/v1/ping", nil))
	if p.Status != "ok" || p.User != "rw" || p.Role != "user" || p.TokenLabel != "rw-runonly" || !p.RunOnly || !p.ReadOnly || p.ServerTime.Before(before) || p.Version != version.Version {
		t.Fatalf("ping = %+v", p)
	}
	p = decode[wire.Ping](t, e.as("admin", "GET", "/api/v1/ping", nil))
	if p.User != "admin" || p.Role != "admin" || p.RunOnly || p.ReadOnly {
		t.Fatalf("admin ping = %+v", p)
	}
}

func TestResponseHeadersAndErrors(t *testing.T) {
	e := newTestEnv(t)
	for _, path := range []string{"/api/v1/health", "/api/v1/ping", "/api/v1/nonsense"} {
		w := e.doWith("GET", path, nil, nil)
		if w.Header().Get("X-Envpin-Version") != version.Version {
			t.Errorf("%s: X-Envpin-Version = %q", path, w.Header().Get("X-Envpin-Version"))
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control = %q", path, w.Header().Get("Cache-Control"))
		}
	}
	wantError(t, e.doWith("GET", "/api/v1/nonsense", nil, nil), 404, "not_found")
	wantError(t, e.as("admin", "GET", "/api/v1/workspaces/dev/nonsense", nil), 404, "not_found")

	// Wrong method on a known path: JSON 405 with Allow.
	w := e.doWith("POST", "/api/v1/health", nil, nil)
	wantError(t, w, 405, "method_not_allowed")
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") || !strings.Contains(w.Header().Get("Allow"), "GET") {
		t.Fatalf("405 response: %v %s", w.Header(), w.Body.String())
	}
	wantStatus(t, e.as("admin", "PATCH", "/api/v1/workspaces/dev/items/DB_PASSWORD", nil), 405)
}

func TestSettings(t *testing.T) {
	e := newTestEnv(t)
	s := decode[wire.Settings](t, e.as("admin", "GET", "/api/v1/settings", nil))
	if s.UIIdleTimeout != "15m" || s.ClipboardClear != "20s" {
		t.Fatalf("defaults = %+v", s)
	}
	w := e.as("admin", "PUT", "/api/v1/settings", wire.Settings{UIIdleTimeout: "30m", ClipboardClear: "45s"})
	wantStatus(t, w, 200)
	if got := decode[wire.Settings](t, w); got.UIIdleTimeout != "30m" || got.ClipboardClear != "45s" {
		t.Fatalf("put reply = %+v", got)
	}
	if e.sessions.IdleTimeout() != 30*time.Minute {
		t.Fatalf("sessions idle timeout = %v", e.sessions.IdleTimeout())
	}
	if v, ok, _ := e.st.GetSetting("ui_idle_timeout"); !ok || v != "30m" {
		t.Fatalf("stored idle = %q %v", v, ok)
	}
	if v, ok, _ := e.st.GetSetting("clipboard_clear"); !ok || v != "45s" {
		t.Fatalf("stored clipboard = %q %v", v, ok)
	}
	if got := decode[wire.Settings](t, e.as("admin", "GET", "/api/v1/settings", nil)); got.UIIdleTimeout != "30m" || got.ClipboardClear != "45s" {
		t.Fatalf("get after put = %+v", got)
	}
	// Partial update keeps the other value.
	wantStatus(t, e.as("admin", "PUT", "/api/v1/settings", wire.Settings{ClipboardClear: "1m"}), 200)
	if got := decode[wire.Settings](t, e.as("admin", "GET", "/api/v1/settings", nil)); got.UIIdleTimeout != "30m" || got.ClipboardClear != "1m" {
		t.Fatalf("partial = %+v", got)
	}

	for name, in := range map[string]wire.Settings{
		"idle too short":     {UIIdleTimeout: "30s"},
		"idle too long":      {UIIdleTimeout: "25h"},
		"idle zero":          {UIIdleTimeout: "0"},
		"idle junk":          {UIIdleTimeout: "soon"},
		"clipboard zero":     {ClipboardClear: "0"},
		"clipboard too fast": {ClipboardClear: "500ms"},
		"clipboard too long": {ClipboardClear: "11m"},
		"clipboard junk":     {ClipboardClear: "x"},
	} {
		t.Run(name, func(t *testing.T) { wantError(t, e.as("admin", "PUT", "/api/v1/settings", in), 400, "bad_request") })
	}
	// Bounds are inclusive.
	wantStatus(t, e.as("admin", "PUT", "/api/v1/settings", wire.Settings{UIIdleTimeout: "1m", ClipboardClear: "1s"}), 200)
	wantStatus(t, e.as("admin", "PUT", "/api/v1/settings", wire.Settings{UIIdleTimeout: "24h", ClipboardClear: "10m"}), 200)
	wantError(t, e.as("admin", "PUT", "/api/v1/settings", `{"ui_idle_timeout":"5m","other":1}`), 400, "bad_request")

	// An invalid update changes nothing.
	if e.sessions.IdleTimeout() != 24*time.Hour {
		t.Fatalf("idle = %v", e.sessions.IdleTimeout())
	}
	if hasEvent(e.auditEvents(store.AuditFilter{Action: "settings"}), "settings", "ok") == nil {
		t.Fatal("settings change not audited")
	}
}

func TestServerInfo(t *testing.T) {
	e := newTestEnv(t, envOpts{tls: true, cfgFn: func(c *config.Server) {
		c.Listen.Address = "0.0.0.0"
		c.Listen.Port = 7711
		c.Listen.AllowedCIDRs = []string{"10.0.0.0/8"}
		c.MCP.AllowRun = true
		c.Audit.RetentionDays = 30
		c.Storage.DataDir = "/data/envpin"
	}})
	info := decode[wire.ServerInfo](t, e.as("admin", "GET", "/api/v1/server", nil))
	want := wire.ServerInfo{
		Version: version.Version, Address: "0.0.0.0:7711", TLS: true, AllowedCIDRs: []string{"10.0.0.0/8"},
		UnlockMode: "keyfile", DataDir: "/data/envpin", MCPEnabled: true, MCPAllowRun: true, RetentionDays: 30,
	}
	if info.Version != want.Version || info.Address != want.Address || !info.TLS || len(info.AllowedCIDRs) != 1 ||
		info.UnlockMode != want.UnlockMode || info.DataDir != want.DataDir || !info.MCPEnabled || !info.MCPAllowRun || info.RetentionDays != 30 {
		t.Fatalf("server info = %+v", info)
	}
	// Empty CIDR list is [] not null.
	e2 := newTestEnv(t)
	if w := e2.as("admin", "GET", "/api/v1/server", nil); !strings.Contains(w.Body.String(), `"allowed_cidrs":[]`) {
		t.Fatalf("body = %s", w.Body.String())
	}
}

func TestInternalErrorIsGenericAndLogged(t *testing.T) {
	// A store that was never unlocked: authentication works (no data key needed) but every
	// call that touches item data fails with an internal error.
	st, err := store.Open(filepath.Join(t.TempDir(), "locked.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	u := &store.User{Name: "admin", Role: "admin"}
	if err := st.CreateUser(u); err != nil {
		t.Fatal(err)
	}
	plain, hash, _ := auth.NewToken()
	if err := st.CreateToken(&store.Token{UserID: u.ID, Hash: hash}); err != nil {
		t.Fatal(err)
	}
	var errLog bytes.Buffer
	sessions := auth.NewSessions(time.Minute)
	cfg := config.DefaultServer()
	h := New(Deps{Cfg: &cfg, Store: st, Auth: auth.NewAuthenticator(st, sessions, nil), Sessions: sessions,
		Audit: audit.New(st, &errLog), ErrLog: &errLog})
	r := httptest.NewRequest("GET", "/api/v1/workspaces/default/items", nil)
	r.Header.Set("Authorization", "Bearer "+plain)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	wantError(t, w, 500, "internal")
	if strings.Contains(w.Body.String(), "locked") {
		t.Fatalf("internal detail leaked to the client: %s", w.Body.String())
	}
	if !strings.Contains(errLog.String(), "store is locked") {
		t.Fatalf("internal error not logged: %q", errLog.String())
	}
	// The audit write failed too (locked store): reported to the log, the request was not affected.
	if !strings.Contains(errLog.String(), "audit: cannot record") {
		t.Fatalf("audit failure not logged: %q", errLog.String())
	}
}
func TestMapStoreError(t *testing.T) {
	tests := []struct {
		err    error
		status int
		code   string
	}{
		{store.ErrNotFound, 404, "not_found"},
		{store.ErrExists, 409, "conflict"},
		{store.ErrNotEmpty, 409, "conflict"},
		{store.ErrInvalid, 400, "bad_request"},
		{store.ErrLocked, 500, "internal"},
		{store.ErrBadMasterKey, 500, "internal"},
		{errBad("x"), 400, "bad_request"},
		{errForbidden("x"), 403, "forbidden"},
		{&http.MaxBytesError{Limit: 1}, 413, "too_large"},
		{errNotFound("x"), 404, "not_found"},
	}
	for _, tc := range tests {
		st, code, msg := mapStoreError(tc.err)
		if st != tc.status || code != tc.code || msg == "" {
			t.Errorf("mapStoreError(%v) = %d %s %q", tc.err, st, code, msg)
		}
	}
	// ErrInvalid keeps its message, without the sentinel prefix.
	_, _, msg := mapStoreError(store.ValidateItem(store.Item{Key: "1x", Type: "secret", Value: "v"}))
	if !strings.Contains(msg, "environment variable") || strings.HasPrefix(msg, "invalid:") {
		t.Fatalf("msg = %q", msg)
	}
	// Unknown errors never leak their text.
	_, _, msg = mapStoreError(http.ErrServerClosed)
	if msg != "internal server error" {
		t.Fatalf("msg = %q", msg)
	}
}

func TestExtraRoutesHook(t *testing.T) {
	saved := extraRoutes
	defer func() { extraRoutes = saved }()
	registerRoutes(func(a *API, mux *http.ServeMux) {
		mux.HandleFunc("GET /api/v1/extra/{id}", a.withAuth(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
			writeJSON(w, 200, map[string]string{"id": r.PathValue("id"), "user": p.User.Name})
		}))
	})
	e := newTestEnv(t)
	w := e.as("rw", "GET", "/api/v1/extra/42", nil)
	wantStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), `"id":"42"`) || !strings.Contains(w.Body.String(), `"user":"rw"`) {
		t.Fatalf("body = %s", w.Body.String())
	}
	wantError(t, e.doWith("GET", "/api/v1/extra/42", nil, nil), 401, "unauthorized")
}
