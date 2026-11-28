package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
)

const webPassword = "correct-horse-battery-9"

func (e *testEnv) mkWebUser(name, role string, grants map[string]string) {
	e.t.Helper()
	wantStatus(e.t, e.as("admin", "POST", "/api/v1/users", map[string]any{"name": name, "password": webPassword, "role": role}), 201)
	for ws, acc := range grants {
		wantStatus(e.t, e.as("admin", "POST", "/api/v1/users/"+name+"/grants", map[string]string{"workspace": ws, "access": acc}), 200)
	}
}

func sessionCookie(w *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.SessionCookie {
			return c
		}
	}
	return nil
}

func (e *testEnv) login(user, pw string) (*httptest.ResponseRecorder, *http.Cookie) {
	w := e.doWith("POST", "/api/v1/auth/login", wire.Login{Username: user, Password: pw}, nil)
	return w, sessionCookie(w)
}

func withCookie(c *http.Cookie, csrf string) func(*http.Request) {
	return func(r *http.Request) {
		r.AddCookie(c)
		if csrf != "" {
			r.Header.Set(auth.CSRFHeader, csrf)
		}
	}
}

func TestLoginSessionLogout(t *testing.T) {
	e := newTestEnv(t)
	e.mkWebUser("webby", "user", map[string]string{"dev": "read-write"})

	w, c := e.login("webby", webPassword)
	wantStatus(t, w, 200)
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Secure || c.Path != "/" {
		t.Fatalf("cookie = %+v", c)
	}
	info := decode[wire.SessionInfo](t, w)
	if info.User.Name != "webby" || info.CSRFToken == "" || info.IdleTimeout != "15m" || info.User.Grants["dev"] != "read-write" {
		t.Fatalf("session info = %+v", info)
	}
	if strings.Contains(w.Body.String(), "argon2id") || strings.Contains(w.Body.String(), webPassword) {
		t.Fatal("login response leaks password material")
	}

	// GET with the cookie alone works; the same session info comes back.
	g := e.doWith("GET", "/api/v1/auth/session", nil, withCookie(c, ""))
	wantStatus(t, g, 200)
	if got := decode[wire.SessionInfo](t, g); got.CSRFToken != info.CSRFToken || got.User.Name != "webby" {
		t.Fatalf("session = %+v", got)
	}
	wantStatus(t, e.doWith("GET", "/api/v1/workspaces/dev/items", nil, withCookie(c, "")), 200)

	// State-changing calls need the CSRF header.
	put := map[string]string{"value": "web-written-value"}
	wantError(t, e.doWith("PUT", "/api/v1/workspaces/dev/items/WEB_KEY", put, withCookie(c, "")), 403, "forbidden")
	wantError(t, e.doWith("PUT", "/api/v1/workspaces/dev/items/WEB_KEY", put, withCookie(c, "wrong")), 403, "forbidden")
	wantStatus(t, e.doWith("PUT", "/api/v1/workspaces/dev/items/WEB_KEY", put, withCookie(c, info.CSRFToken)), 201)
	e.secrets = append(e.secrets, "web-written-value")

	// The web session is non-narrowed: it can manage its own tokens.
	wantStatus(t, e.doWith("POST", "/api/v1/tokens", map[string]any{"label": "from-ui"}, withCookie(c, info.CSRFToken)), 201)

	// Audit shows the web session label.
	ev := hasEvent(e.auditEvents(store.AuditFilter{Key: "WEB_KEY"}), "write", "ok")
	if ev == nil || ev.User != "webby" || ev.TokenLabel != "web-session" || ev.TokenID != "" {
		t.Fatalf("write event = %+v", ev)
	}

	// Logout needs CSRF, clears the cookie and ends the session.
	wantError(t, e.doWith("POST", "/api/v1/auth/logout", nil, withCookie(c, "")), 403, "forbidden")
	lo := e.doWith("POST", "/api/v1/auth/logout", nil, withCookie(c, info.CSRFToken))
	wantStatus(t, lo, 204)
	if cc := sessionCookie(lo); cc == nil || cc.MaxAge >= 0 || cc.Value != "" {
		t.Fatalf("logout must clear the cookie, got %+v", cc)
	}
	wantError(t, e.doWith("GET", "/api/v1/auth/session", nil, withCookie(c, "")), 401, "unauthorized")
	if hasEvent(e.auditEvents(store.AuditFilter{Action: "logout"}), "logout", "ok") == nil {
		t.Fatal("logout not audited")
	}
}

func TestLoginSecureCookieOnTLS(t *testing.T) {
	e := newTestEnv(t, envOpts{tls: true})
	e.mkWebUser("webby", "user", nil)
	_, c := e.login("webby", webPassword)
	if c == nil || !c.Secure {
		t.Fatalf("cookie must be Secure on TLS: %+v", c)
	}
	v := decode[wire.Version](t, e.doWith("GET", "/api/v1/version", nil, nil))
	if !v.TLS {
		t.Fatal("version.tls should be true")
	}
}

func TestLoginFailures(t *testing.T) {
	e := newTestEnv(t)
	e.mkWebUser("webby", "user", nil)
	// Token-only user: no password, cannot log in.
	wantStatus(t, e.as("admin", "POST", "/api/v1/users", map[string]string{"name": "agentonly"}), 201)

	var msgs []string
	for _, tc := range []wire.Login{
		{Username: "webby", Password: "wrong-password"},
		{Username: "nobody", Password: webPassword},
		{Username: "agentonly", Password: ""},
		{Username: "", Password: ""},
	} {
		w, c := e.login(tc.Username, tc.Password)
		wantError(t, w, 401, "unauthorized")
		if c != nil {
			t.Fatal("failed login set a cookie")
		}
		msgs = append(msgs, w.Body.String())
	}
	for _, m := range msgs[1:] {
		if m != msgs[0] {
			t.Fatalf("login failure messages differ (user enumeration): %q vs %q", m, msgs[0])
		}
	}
	wantError(t, e.doWith("POST", "/api/v1/auth/login", `{"username":"webby","password":"x","remember":true}`, nil), 400, "bad_request")
	wantError(t, e.doWith("POST", "/api/v1/auth/login", `nope`, nil), 400, "bad_request")

	evs := e.auditEvents(store.AuditFilter{Action: "login"})
	var attempted []string
	for _, ev := range evs {
		if ev.Result != "denied" || ev.IP == "" {
			t.Fatalf("login event = %+v", ev)
		}
		attempted = append(attempted, ev.User)
		if strings.Contains(ev.Detail, "wrong-password") {
			t.Fatal("password in audit detail")
		}
	}
	if len(evs) != 4 || !contains(attempted, "webby") || !contains(attempted, "agentonly") || contains(attempted, "nobody") || !contains(attempted, "(unknown user)") {
		t.Fatalf("expected 4 denied login events (known names, placeholder for unknown ones), got %v", attempted)
	}

	// A successful login is audited as ok under the real user.
	e.login("webby", webPassword)
	ok := hasEvent(e.auditEvents(store.AuditFilter{Action: "login"}), "login", "ok")
	if ok == nil || ok.User != "webby" || ok.TokenLabel != "web-session" {
		t.Fatalf("ok login event = %+v", ok)
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func TestLoginRateLimitAndAudit(t *testing.T) {
	e := newTestEnv(t, envOpts{limiter: auth.NewLimiter(3, time.Minute)})
	e.mkWebUser("webby", "user", nil)
	for i := 0; i < 3; i++ {
		w, _ := e.login("webby", "bad-guess")
		wantError(t, w, 401, "unauthorized")
	}
	w, c := e.login("webby", webPassword) // correct password, but the IP is blocked
	wantError(t, w, 429, "rate_limited")
	if c != nil {
		t.Fatal("rate-limited login set a cookie")
	}
	var limited bool
	for _, ev := range e.auditEvents(store.AuditFilter{Action: "login"}) {
		if ev.Result == "denied" && ev.Detail == "rate_limited" && ev.User == "webby" {
			limited = true
		}
	}
	if !limited {
		t.Fatal("rate-limited login not audited")
	}
}

func TestWebSessionPermissionsFollowUser(t *testing.T) {
	e := newTestEnv(t)
	e.mkWebUser("reader", "user", map[string]string{"dev": "read"})
	_, c := e.login("reader", webPassword)
	w := e.doWith("GET", "/api/v1/auth/session", nil, withCookie(c, ""))
	csrf := decode[wire.SessionInfo](t, w).CSRFToken

	wantStatus(t, e.doWith("GET", "/api/v1/workspaces/dev/items", nil, withCookie(c, "")), 200)
	wantError(t, e.doWith("PUT", "/api/v1/workspaces/dev/items/R_KEY", map[string]string{"value": "reader-value-1"}, withCookie(c, csrf)), 403, "forbidden")
	wantError(t, e.doWith("GET", "/api/v1/users", nil, withCookie(c, "")), 403, "forbidden")
	wantError(t, e.doWith("POST", "/api/v1/workspaces", map[string]string{"name": "xx"}, withCookie(c, csrf)), 403, "forbidden")
	wantError(t, e.doWith("GET", "/api/v1/workspaces/prod/items", nil, withCookie(c, "")), 404, "not_found")

	// A web admin session can administrate.
	e.mkWebUser("webadmin", "admin", nil)
	_, ac := e.login("webadmin", webPassword)
	acsrf := decode[wire.SessionInfo](t, e.doWith("GET", "/api/v1/auth/session", nil, withCookie(ac, ""))).CSRFToken
	wantStatus(t, e.doWith("GET", "/api/v1/users", nil, withCookie(ac, "")), 200)
	wantStatus(t, e.doWith("POST", "/api/v1/workspaces", map[string]string{"name": "from-ui"}, withCookie(ac, acsrf)), 201)
}
