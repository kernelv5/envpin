package api

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
)

func createTok(t *testing.T, e *testEnv, who string, req map[string]any, status int) wire.CreatedToken {
	t.Helper()
	w := e.as(who, "POST", "/api/v1/tokens", req)
	wantStatus(t, w, status)
	if status != 201 {
		return wire.CreatedToken{}
	}
	return decode[wire.CreatedToken](t, w)
}

func TestTokenCreateStoresOnlyHash(t *testing.T) {
	e := newTestEnv(t)
	ct := createTok(t, e, "admin", map[string]any{"user": "rw", "label": "laptop", "workspaces": []string{"dev"}}, 201)
	if !strings.HasPrefix(ct.Plain, "epk_") || !auth.LooksLikeToken(ct.Plain) {
		t.Fatalf("plain token = %q", ct.Plain)
	}
	if ct.User != "rw" || ct.Label != "laptop" || len(ct.Workspaces) != 1 || ct.ID == "" || ct.ExpiresAt != nil {
		t.Fatalf("created = %+v", ct)
	}
	stored, err := e.st.GetToken(ct.ID)
	e.must(err)
	if stored.Hash != auth.HashToken(ct.Plain) || strings.Contains(stored.Hash, ct.Plain) {
		t.Fatal("stored token must be the hash")
	}
	// The plain token is never listed again.
	lw := e.as("admin", "GET", "/api/v1/tokens", nil)
	wantStatus(t, lw, 200)
	if strings.Contains(lw.Body.String(), ct.Plain) || strings.Contains(lw.Body.String(), stored.Hash) {
		t.Fatal("token list leaks the token or its hash")
	}
	// The new token works and is narrowed to dev.
	wantStatus(t, e.do(ct.Plain, "GET", "/api/v1/workspaces/dev/items", nil), 200)
	wantError(t, e.do(ct.Plain, "GET", "/api/v1/workspaces/prod/items", nil), 404, "not_found")
}

func TestTokenTTL(t *testing.T) {
	e := newTestEnv(t, envOpts{cfgFn: func(c *config.Server) { c.Session.DefaultTokenTTL = config.Duration(2 * time.Hour) }})
	near := func(got *time.Time, want time.Duration) {
		t.Helper()
		if got == nil {
			t.Fatalf("no expiry, want ~%v", want)
		}
		if d := time.Until(*got) - want; d > 5*time.Second || d < -5*time.Second {
			t.Fatalf("expiry in %v, want ~%v", time.Until(*got), want)
		}
	}
	near(createTok(t, e, "admin", map[string]any{}, 201).ExpiresAt, 2*time.Hour)                            // server default
	near(createTok(t, e, "admin", map[string]any{"run_only": true}, 201).ExpiresAt, 24*time.Hour)           // D11
	near(createTok(t, e, "admin", map[string]any{"ttl": "30m"}, 201).ExpiresAt, 30*time.Minute)             // explicit
	near(createTok(t, e, "admin", map[string]any{"run_only": true, "ttl": "1h"}, 201).ExpiresAt, time.Hour) // explicit wins
	if ct := createTok(t, e, "admin", map[string]any{"ttl": "0"}, 201); ct.ExpiresAt != nil {               // never
		t.Fatalf("ttl 0 should not expire: %+v", ct)
	}
	if ct := createTok(t, e, "admin", map[string]any{"ttl": "0", "run_only": true}, 201); ct.ExpiresAt != nil {
		t.Fatalf("ttl 0 should not expire for run-only: %+v", ct)
	}
	for _, bad := range []string{"soon", "-5m", "24 hours", "1d"} {
		wantError(t, e.as("admin", "POST", "/api/v1/tokens", map[string]any{"ttl": bad}), 400, "bad_request")
	}

	// Without a server default, a normal token never expires.
	e2 := newTestEnv(t)
	if ct := createTok(t, e2, "admin", map[string]any{}, 201); ct.ExpiresAt != nil {
		t.Fatalf("default without config should not expire: %+v", ct)
	}
}

func TestTokenCreateRules(t *testing.T) {
	e := newTestEnv(t)

	// A normal user mints tokens for themself, within their grants (dev rw, prod read).
	ct := createTok(t, e, "rw", map[string]any{"workspaces": []string{"prod"}, "read_only": true, "label": "mine"}, 201)
	if ct.User != "rw" || !ct.ReadOnly || ct.UserID != e.users["rw"].ID {
		t.Fatalf("created = %+v", ct)
	}
	createTok(t, e, "rw", map[string]any{"user": "rw"}, 201)
	createTok(t, e, "rw", map[string]any{"user": e.users["rw"].ID}, 201)
	// ...never for another user, never beyond their grants (403, not 404: grants are their own data).
	createTok(t, e, "rw", map[string]any{"user": "ro"}, 403)
	createTok(t, e, "rw", map[string]any{"user": "ghost"}, 403)
	createTok(t, e, "rw", map[string]any{"workspaces": []string{"empty"}}, 403)
	createTok(t, e, "rw", map[string]any{"workspaces": []string{"dev", "empty"}}, 403)
	createTok(t, e, "ro", map[string]any{"workspaces": []string{"prod"}}, 403)

	// Narrowed tokens cannot mint tokens, whatever they ask for.
	for _, who := range []string{"nadmin", "narrow", "rotok", "runonly"} {
		createTok(t, e, who, map[string]any{}, 403)
		wantStatus(t, e.as(who, "GET", "/api/v1/tokens", nil), 403)
	}
	// ...including tokens created through the API.
	nt := createTok(t, e, "admin", map[string]any{"workspaces": []string{"dev"}}, 201)
	wantStatus(t, e.do(nt.Plain, "POST", "/api/v1/tokens", map[string]any{}), 403)

	// Admin: any user (name or ID), any existing workspace, flags.
	a := createTok(t, e, "admin", map[string]any{"user": "ro", "workspaces": []string{"dev", "dev", "prod"}, "run_only": true, "read_only": true}, 201)
	if a.User != "ro" || len(a.Workspaces) != 2 || !a.RunOnly || !a.ReadOnly {
		t.Fatalf("admin-created = %+v", a)
	}
	createTok(t, e, "admin", map[string]any{"user": "ghost"}, 404)
	createTok(t, e, "admin", map[string]any{"workspaces": []string{"nope"}}, 400)
	createTok(t, e, "admin", map[string]any{"workspaces": []string{"Bad Name"}}, 400)
	createTok(t, e, "admin", map[string]any{"label": strings.Repeat("l", 101)}, 400)
	wantError(t, e.as("admin", "POST", "/api/v1/tokens", `{"label":"x","admin":true}`), 400, "bad_request")
	// Empty body = all defaults for the caller.
	wantStatus(t, e.as("admin", "POST", "/api/v1/tokens", `{}`), 201)
	wantError(t, e.as("admin", "POST", "/api/v1/tokens", ``), 400, "bad_request")
}

func TestTokenListVisibilityAndLastUsed(t *testing.T) {
	e := newTestEnv(t)
	all := decode[wire.TokenList](t, e.as("admin", "GET", "/api/v1/tokens", nil))
	owners := map[string]bool{}
	for _, tk := range all.Tokens {
		owners[tk.User] = true
		if tk.Workspaces == nil {
			t.Fatalf("workspaces must be [] not null: %+v", tk)
		}
	}
	if !owners["admin"] || !owners["rw"] || !owners["ro"] {
		t.Fatalf("admin should see everyone's tokens: %v", owners)
	}
	own := decode[wire.TokenList](t, e.as("rw", "GET", "/api/v1/tokens", nil))
	if len(own.Tokens) == 0 {
		t.Fatal("rw sees no tokens")
	}
	for _, tk := range own.Tokens {
		if tk.User != "rw" {
			t.Fatalf("rw sees %q's token", tk.User)
		}
	}
	// last_used_at is filled by authentication.
	var rwTok *wire.Token
	for i := range own.Tokens {
		if own.Tokens[i].Label == "rw-full" {
			rwTok = &own.Tokens[i]
		}
	}
	if rwTok == nil || rwTok.LastUsedAt == nil {
		t.Fatalf("rw-full last_used_at not set after use: %+v", rwTok)
	}
	var untouched *wire.Token
	for i := range all.Tokens {
		if all.Tokens[i].Label == "rw-prod-only" {
			untouched = &all.Tokens[i]
		}
	}
	if untouched == nil || untouched.LastUsedAt != nil {
		t.Fatalf("unused token should have null last_used_at: %+v", untouched)
	}
}

func TestTokenRevoke(t *testing.T) {
	e := newTestEnv(t)
	ct := createTok(t, e, "rw", map[string]any{"label": "to-go"}, 201)
	wantStatus(t, e.do(ct.Plain, "GET", "/api/v1/ping", nil), 200)

	wantError(t, e.as("ro", "DELETE", "/api/v1/tokens/"+ct.ID, nil), 403, "forbidden")
	wantError(t, e.as("admin", "DELETE", "/api/v1/tokens/tok_doesnotexist", nil), 404, "not_found")
	wantStatus(t, e.as("rw", "DELETE", "/api/v1/tokens/"+ct.ID, nil), 204)
	// Effective on the very next request.
	wantError(t, e.do(ct.Plain, "GET", "/api/v1/ping", nil), 401, "unauthorized")
	wantError(t, e.as("rw", "DELETE", "/api/v1/tokens/"+ct.ID, nil), 404, "not_found")

	// Admin may revoke anyone's token, even the one it is using.
	other := createTok(t, e, "ro", map[string]any{}, 201)
	wantStatus(t, e.as("admin", "DELETE", "/api/v1/tokens/"+other.ID, nil), 204)
	wantError(t, e.do(other.Plain, "GET", "/api/v1/ping", nil), 401, "unauthorized")

	evs := e.auditEvents(store.AuditFilter{})
	if hasEvent(evs, "token.create", "ok") == nil || hasEvent(evs, "token.revoke", "ok") == nil || hasEvent(evs, "token.revoke", "denied") == nil {
		t.Fatalf("token events missing: %+v", evs)
	}
	for _, ev := range evs {
		if strings.Contains(ev.Detail, "epk_") || strings.Contains(ev.Key, "epk_") {
			t.Fatalf("plain token in audit: %+v", ev)
		}
	}
}

func TestExpiredAndRevokedTokensRejectedEverywhere(t *testing.T) {
	e := newTestEnv(t)
	for _, who := range []string{"expired", "revoked", "none"} {
		for _, p := range []string{"/api/v1/ping", "/api/v1/workspaces", "/api/v1/workspaces/dev/items", "/api/v1/tokens"} {
			w := e.as(who, "GET", p, nil)
			wantError(t, w, 401, "unauthorized")
			if w.Header().Get("WWW-Authenticate") == "" {
				t.Fatalf("%s %s: no WWW-Authenticate header", who, p)
			}
		}
	}
	// Garbage bearer values.
	for _, tok := range []string{"epk_short", "notatoken", "epk_" + strings.Repeat("A", 43)} {
		wantError(t, e.do(tok, "GET", "/api/v1/ping", nil), 401, "unauthorized")
	}
}

func TestRateLimit429(t *testing.T) {
	e := newTestEnv(t, envOpts{limiter: auth.NewLimiter(3, time.Minute)})
	for i := 0; i < 3; i++ {
		wantError(t, e.do("epk_"+strings.Repeat("B", 43), "GET", "/api/v1/ping", nil), 401, "unauthorized")
	}
	wantError(t, e.do("epk_"+strings.Repeat("B", 43), "GET", "/api/v1/ping", nil), 429, "rate_limited")
	// Even a valid token from the blocked address is refused, and login too.
	wantError(t, e.as("admin", "GET", "/api/v1/ping", nil), 429, "rate_limited")
	wantError(t, e.doWith("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "x"}, nil), 429, "rate_limited")
	// Health stays open.
	wantStatus(t, e.doWith("GET", "/api/v1/health", nil, nil), 200)
}

func TestRateLimitedResponsesCarryRetryAfter(t *testing.T) {
	e := newTestEnv(t, envOpts{limiter: auth.NewLimiter(1, time.Minute)})
	e.do("epk_"+strings.Repeat("C", 43), "GET", "/api/v1/ping", nil)
	for _, w := range []*httptest.ResponseRecorder{
		e.as("admin", "GET", "/api/v1/ping", nil),
		e.doWith("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "x"}, nil),
	} {
		wantError(t, w, 429, "rate_limited")
		if got := w.Header().Get("Retry-After"); got != "60" {
			t.Fatalf("Retry-After = %q", got)
		}
	}
}
