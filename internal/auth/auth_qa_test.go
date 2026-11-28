package auth

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/store"
)

type fixture struct {
	st   *store.Store
	a    *Authenticator
	user *store.User
	adm  *store.User
}

func qaFixture(t *testing.T) *fixture {
	t.Helper()
	st := newStore(t)
	h, _ := crypto.HashPassword("pw-123456")
	adm := &store.User{Name: "root", Role: RoleAdmin, PasswordHash: h}
	if err := st.CreateUser(adm); err != nil {
		t.Fatal(err)
	}
	usr := &store.User{Name: "alice", Role: RoleUser, PasswordHash: h, Grants: map[string]string{"dev": GrantReadWrite, "prod": GrantRead}}
	if err := st.CreateUser(usr); err != nil {
		t.Fatal(err)
	}
	return &fixture{st: st, a: NewAuthenticator(st, NewSessions(15*time.Minute), nil), user: usr, adm: adm}
}

func (f *fixture) token(t *testing.T, u *store.User, mod func(*store.Token)) (string, *store.Token) {
	t.Helper()
	p, h, _ := NewToken()
	tk := &store.Token{UserID: u.ID, Hash: h, Label: "qa"}
	if mod != nil {
		mod(tk)
	}
	if err := f.st.CreateToken(tk); err != nil {
		t.Fatal(err)
	}
	return p, tk
}

func rawAuth(v string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("Authorization", v) }
}

func ip(addr string) func(*http.Request) { return func(r *http.Request) { r.RemoteAddr = addr } }

// ---- token format & tampering ----

func TestQATokenFormat(t *testing.T) {
	for i := 0; i < 200; i++ {
		p, h, err := NewToken()
		if err != nil {
			t.Fatal(err)
		}
		if len(p) != 47 || !strings.HasPrefix(p, "epk_") || !LooksLikeToken(p) {
			t.Fatalf("bad token %q", p)
		}
		if strings.ContainsAny(p[4:], "+/=") {
			t.Fatalf("not base64url: %q", p)
		}
		if h != HashToken(p) || len(h) != 64 {
			t.Fatal("hash")
		}
	}
}

func TestQATokenTamper(t *testing.T) {
	f := qaFixture(t)
	good, _ := f.token(t, f.adm, nil)
	alpha := "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-"
	f.a.Limiter = NewLimiter(1_000_000, time.Minute) // do not trip limiter in this loop
	for i := 4; i < len(good); i++ {
		for _, c := range []byte{alpha[0], alpha[63], '!', ' ', '+', '/', '=', 0xff} {
			if c == good[i] {
				continue
			}
			b := []byte(good)
			b[i] = c
			if _, err := f.a.Authenticate(req("GET", rawAuth("Bearer "+string(b)))); err != ErrUnauthenticated {
				// note: tampering the last char can only matter if hash differs; it must
				t.Fatalf("tampered token (pos %d -> %q) accepted/err=%v", i, c, err)
			}
		}
	}
	for _, bad := range []string{
		good[:len(good)-1], good + "A", "ETK_" + good[4:], good[:4], "epk_", good[4:], "epk_" + good[4:] + "\x00", "epk_ " + good[5:],
		strings.Repeat("A", 100000), "epk_" + strings.Repeat("A", 43), "epk_\u00e9" + good[5:],
	} {
		if _, err := f.a.Authenticate(req("GET", rawAuth("Bearer "+bad))); err != ErrUnauthenticated {
			t.Errorf("bad token %.20q accepted: %v", bad, err)
		}
	}
	if _, err := f.a.Authenticate(req("GET", bearer(good))); err != nil {
		t.Fatalf("good token rejected: %v", err)
	}
}

// Only the SHA-256 hash may be at rest: search the raw db file for the plain token.
func TestQATokenNotStoredInClear(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "envpin.db"))
	if err != nil {
		t.Fatal(err)
	}
	k, _ := crypto.NewKey()
	st.Unlock(k)
	var out bytes.Buffer
	res, err := Bootstrap(st, dir, &out, true)
	if err != nil {
		t.Fatal(err)
	}
	tk, _ := st.ListTokens("")
	for _, x := range tk {
		if x.Hash == res.Token || strings.Contains(x.Hash, res.Token[4:]) {
			t.Fatal("token stored in clear")
		}
	}
	st.Close()
	raw, _ := os.ReadFile(filepath.Join(dir, "envpin.db"))
	if bytes.Contains(raw, []byte(res.Token)) || bytes.Contains(raw, []byte(res.Token[4:])) {
		t.Fatal("plain token found in data file")
	}
	if bytes.Contains(raw, []byte(res.Password)) {
		t.Fatal("plain web password found in data file")
	}
	if !bytes.Contains(raw, []byte(HashToken(res.Token))) {
		t.Log("hash not found as hex in file (unexpected but not a failure)")
	}
}

// ---- Bearer header variants ----

func TestQABearerVariants(t *testing.T) {
	f := qaFixture(t)
	f.a.Limiter = NewLimiter(1_000_000, time.Minute)
	good, _ := f.token(t, f.adm, nil)
	type c struct {
		hdr  string
		want bool
	}
	cases := []c{
		{"Bearer " + good, true},
		{"bearer " + good, true},
		{"BEARER " + good, true},
		{"Bearer  " + good, true}, // extra space tolerated
		{"Bearer " + good + " ", true},
		{"Bearer\t" + good, false},
		{"Bearer" + good, false},
		{"Token " + good, false},
		{"Basic " + good, false},
		{good, false},
		{"Bearer " + good + " extra", false},
		{"Bearer " + good + ",Bearer x", false},
		{"Bearer", false},
		{"Bearer ", false},
		{"", false},
	}
	for _, x := range cases {
		_, err := f.a.Authenticate(req("GET", rawAuth(x.hdr)))
		if (err == nil) != x.want {
			t.Errorf("header %q: err=%v want ok=%v", x.hdr, err, x.want)
		}
	}
	// multiple Authorization headers: first wins (Header.Get); second must not be able to elevate
	r := req("GET")
	r.Header.Add("Authorization", "Bearer epk_"+strings.Repeat("A", 43))
	r.Header.Add("Authorization", "Bearer "+good)
	if _, err := f.a.Authenticate(r); err == nil {
		t.Error("second Authorization header honoured")
	}
	// token in query string / other headers must be ignored
	r = req("GET")
	r.URL.RawQuery = "token=" + good
	r.Header.Set("X-Api-Key", good)
	if _, err := f.a.Authenticate(r); err != ErrUnauthenticated {
		t.Errorf("token via query/X-Api-Key accepted: %v", err)
	}
}

// ---- expiry / revocation / deleted user / role changes ----

func TestQAExpiryRevocationDeletedUser(t *testing.T) {
	f := qaFixture(t)
	f.a.Limiter = NewLimiter(1_000_000, time.Minute)
	now := time.Now()
	f.a.now = func() time.Time { return now }

	exp := now.Add(time.Hour)
	tok, _ := f.token(t, f.user, func(k *store.Token) { k.ExpiresAt = &exp })
	if _, err := f.a.Authenticate(req("GET", bearer(tok))); err != nil {
		t.Fatalf("before expiry: %v", err)
	}
	now = exp.Add(-time.Nanosecond)
	if _, err := f.a.Authenticate(req("GET", bearer(tok))); err != nil {
		t.Fatalf("1ns before expiry: %v", err)
	}
	now = exp
	if _, err := f.a.Authenticate(req("GET", bearer(tok))); err != ErrUnauthenticated {
		t.Fatalf("at expiry instant must be rejected: %v", err)
	}
	now = exp.Add(24 * time.Hour)
	if _, err := f.a.Authenticate(req("GET", bearer(tok))); err != ErrUnauthenticated {
		t.Fatal("expired token accepted")
	}

	// revocation takes effect on the very next request
	now = time.Now()
	tok2, rec := f.token(t, f.user, nil)
	if _, err := f.a.Authenticate(req("GET", bearer(tok2))); err != nil {
		t.Fatal(err)
	}
	f.st.DeleteToken(rec.ID)
	if _, err := f.a.Authenticate(req("GET", bearer(tok2))); err != ErrUnauthenticated {
		t.Fatal("revoked token accepted")
	}

	// deleted user kills its tokens and sessions
	tok3, _ := f.token(t, f.user, nil)
	sess, _, err := f.a.Login(req("POST"), "alice", "pw-123456")
	if err != nil {
		t.Fatal(err)
	}
	ck := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: sess.ID}) }
	if _, err := f.a.Authenticate(req("GET", ck)); err != nil {
		t.Fatal(err)
	}
	if err := f.st.DeleteUser(f.user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.a.Authenticate(req("GET", bearer(tok3))); err != ErrUnauthenticated {
		t.Fatal("token of deleted user accepted")
	}
	if _, err := f.a.Authenticate(req("GET", ck)); err != ErrUnauthenticated {
		t.Fatal("session of deleted user accepted")
	}
	// a re-created user with the same name must not inherit the old token/session
	u2 := &store.User{Name: "alice", Role: RoleAdmin}
	f.st.CreateUser(u2)
	if _, err := f.a.Authenticate(req("GET", bearer(tok3))); err != ErrUnauthenticated {
		t.Fatal("token resurrected for re-created user name")
	}
	if _, err := f.a.Authenticate(req("GET", ck)); err != ErrUnauthenticated {
		t.Fatal("session resurrected for re-created user name")
	}
}

// Role/grant changes are effective on the next request, for tokens and sessions.
func TestQAGrantChangesEffectiveImmediately(t *testing.T) {
	f := qaFixture(t)
	tok, _ := f.token(t, f.user, nil)
	p, _ := f.a.Authenticate(req("GET", bearer(tok)))
	if !p.CanWrite("dev") {
		t.Fatal("setup")
	}
	u, _ := f.st.GetUser(f.user.ID)
	u.Grants = map[string]string{"dev": GrantRead}
	f.st.UpdateUser(u)
	p, _ = f.a.Authenticate(req("GET", bearer(tok)))
	if p.CanWrite("dev") || !p.CanRead("dev") || p.CanSeeWorkspace("prod") {
		t.Fatal("grant downgrade/revoke not effective on next request")
	}
	// demote admin
	atok, _ := f.token(t, f.adm, nil)
	p, _ = f.a.Authenticate(req("GET", bearer(atok)))
	if !p.IsAdmin() {
		t.Fatal("setup admin")
	}
	adm, _ := f.st.GetUser(f.adm.ID)
	adm.Role = RoleUser
	f.st.UpdateUser(adm)
	p, _ = f.a.Authenticate(req("GET", bearer(atok)))
	if p.IsAdmin() || p.CanSeeWorkspace("dev") {
		t.Fatal("demoted admin keeps privileges")
	}
}

// ---- permission matrix through real authentication ----

func TestQAPermissionMatrixViaAuthenticate(t *testing.T) {
	f := qaFixture(t)
	type want struct{ admin, mgmt, runOnly, ro bool }
	cases := []struct {
		name string
		u    *store.User
		mod  func(*store.Token)
		w    want
		vis  map[string][4]bool // ws -> see, read, write, run
	}{
		{"user plain", f.user, nil, want{false, true, false, false}, map[string][4]bool{"dev": {true, true, true, true}, "prod": {true, true, false, true}, "x": {}}},
		{"user ro", f.user, func(k *store.Token) { k.ReadOnly = true }, want{false, false, false, true}, map[string][4]bool{"dev": {true, true, false, true}, "prod": {true, true, false, true}, "x": {}}},
		{"user runonly", f.user, func(k *store.Token) { k.RunOnly = true }, want{false, false, true, true}, map[string][4]bool{"dev": {true, false, false, true}, "prod": {true, false, false, true}, "x": {}}},
		{"user ws-narrow incl ungranted", f.user, func(k *store.Token) { k.Workspaces = []string{"prod", "x"} }, want{false, false, false, false}, map[string][4]bool{"dev": {}, "prod": {true, true, false, true}, "x": {}}},
		{"admin plain", f.adm, nil, want{true, true, false, false}, map[string][4]bool{"dev": {true, true, true, true}, "zzz": {true, true, true, true}}},
		{"admin ws-narrow", f.adm, func(k *store.Token) { k.Workspaces = []string{"dev"} }, want{false, false, false, false}, map[string][4]bool{"dev": {true, true, true, true}, "prod": {}}},
		{"admin ro", f.adm, func(k *store.Token) { k.ReadOnly = true }, want{false, false, false, true}, map[string][4]bool{"dev": {true, true, false, true}}},
		{"admin runonly", f.adm, func(k *store.Token) { k.RunOnly = true }, want{false, false, true, true}, map[string][4]bool{"dev": {true, false, false, true}, "any": {true, false, false, true}}},
		{"admin runonly+ro", f.adm, func(k *store.Token) { k.RunOnly = true; k.ReadOnly = true }, want{false, false, true, true}, map[string][4]bool{"dev": {true, false, false, true}}},
	}
	for _, c := range cases {
		tok, _ := f.token(t, c.u, c.mod)
		p, err := f.a.Authenticate(req("GET", bearer(tok)))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if p.IsAdmin() != c.w.admin || p.CanManageTokens() != c.w.mgmt || p.RunOnly() != c.w.runOnly || p.ReadOnly() != c.w.ro {
			t.Errorf("%s: admin=%v mgmt=%v runonly=%v ro=%v", c.name, p.IsAdmin(), p.CanManageTokens(), p.RunOnly(), p.ReadOnly())
		}
		for ws, v := range c.vis {
			got := [4]bool{p.CanSeeWorkspace(ws), p.CanRead(ws), p.CanWrite(ws), p.CanRun(ws)}
			if got != v {
				t.Errorf("%s ws=%s: got see/read/write/run=%v want %v", c.name, ws, got, v)
			}
		}
		// invariants
		for _, ws := range []string{"dev", "prod", "x", "zzz", "", "default"} {
			if p.CanWrite(ws) && !p.CanRead(ws) && !p.RunOnly() {
				t.Errorf("%s ws=%q: write without read", c.name, ws)
			}
			if p.RunOnly() && (p.CanRead(ws) || p.CanWrite(ws)) {
				t.Errorf("%s ws=%q: run-only token can read/write", c.name, ws)
			}
			if p.CanRead(ws) && !p.CanSeeWorkspace(ws) || p.CanRun(ws) && !p.CanSeeWorkspace(ws) {
				t.Errorf("%s: containment violated", c.name)
			}
		}
	}
	// Session of a user: non-narrowed
	sess, _, _ := f.a.Login(req("POST"), "alice", "pw-123456")
	p, err := f.a.Authenticate(req("GET", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: sess.ID}) }))
	if err != nil || p.IsAdmin() || !p.CanManageTokens() || !p.CanWrite("dev") || p.CanWrite("prod") || p.CanSeeWorkspace("x") {
		t.Errorf("user session perms wrong: %v", err)
	}
	sess, _, _ = f.a.Login(req("POST"), "root", "pw-123456")
	p, _ = f.a.Authenticate(req("GET", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: sess.ID}) }))
	if !p.IsAdmin() || !p.CanWrite("anything") {
		t.Error("admin session perms wrong")
	}
}

// A user with a corrupt/unknown role must have no rights.
func TestQAUnknownRoleNoRights(t *testing.T) {
	p := &Principal{User: store.User{Role: "superuser", Grants: map[string]string{"dev": "owner"}}}
	if p.IsAdmin() || p.CanSeeWorkspace("dev") || p.CanRead("dev") || p.CanWrite("dev") {
		t.Fatal("unknown role/grant gives rights")
	}
	p = &Principal{User: store.User{Role: RoleUser, Grants: map[string]string{"dev": ""}}}
	if p.CanSeeWorkspace("dev") {
		t.Fatal("empty grant gives rights")
	}
}

// ---- rate limiting ----

func TestQARateLimitExactCount(t *testing.T) {
	f := qaFixture(t)
	good, _ := f.token(t, f.adm, nil)
	bad := rawAuth("Bearer epk_" + strings.Repeat("B", 43))
	for i := 1; i <= 10; i++ {
		if _, err := f.a.Authenticate(req("GET", bad)); err != ErrUnauthenticated {
			t.Fatalf("failure %d: %v", i, err)
		}
	}
	if _, err := f.a.Authenticate(req("GET", bad)); err != ErrRateLimited {
		t.Fatalf("11th request: %v", err)
	}
	// blocked: valid credentials also 429, no-credential requests also 429
	if _, err := f.a.Authenticate(req("GET", bearer(good))); err != ErrRateLimited {
		t.Fatal("valid token not limited for blocked IP")
	}
	if _, err := f.a.Authenticate(req("GET")); err != ErrRateLimited {
		t.Fatal("anonymous request from blocked IP not 429")
	}
	if _, err := f.a.AuthenticateToken(req("GET", bearer(good))); err != ErrRateLimited {
		t.Fatal("AuthenticateToken not limited")
	}
	if _, _, err := f.a.Login(req("POST"), "root", "pw-123456"); err != ErrRateLimited {
		t.Fatal("Login not limited for blocked IP")
	}
}

func TestQARateLimitSpoofedHeadersDoNotHelp(t *testing.T) {
	f := qaFixture(t)
	good, _ := f.token(t, f.adm, nil)
	for i := 0; i < 10; i++ {
		r := req("GET", rawAuth("Bearer epk_"+strings.Repeat("C", 43)), ip("10.7.7.7:4000"))
		r.Header.Set("X-Forwarded-For", fmt.Sprintf("203.0.113.%d", i))
		r.Header.Set("X-Real-IP", fmt.Sprintf("198.51.100.%d", i))
		r.Header.Set("Forwarded", fmt.Sprintf("for=192.0.2.%d", i))
		r.Header.Set("True-Client-IP", fmt.Sprintf("1.1.1.%d", i))
		f.a.Authenticate(r)
	}
	r := req("GET", bearer(good), ip("10.7.7.7:4001")) // different source port, still same IP
	r.Header.Set("X-Forwarded-For", "8.8.8.8")
	if _, err := f.a.Authenticate(r); err != ErrRateLimited {
		t.Fatalf("spoofed XFF dodged the limiter: %v", err)
	}
	// a victim IP must not be blockable by spoofed headers either
	for i := 0; i < 20; i++ {
		r := req("GET", rawAuth("Bearer epk_"+strings.Repeat("D", 43)), ip("10.8.8.8:1"))
		r.Header.Set("X-Forwarded-For", "10.9.9.9")
		f.a.Authenticate(r)
	}
	v := req("GET", bearer(good), ip("10.9.9.9:1"))
	if _, err := f.a.Authenticate(v); err != nil {
		t.Fatalf("victim IP blocked via spoofed XFF: %v", err)
	}
	if ClientIP(req("GET", ip("[::1]:99"))) != "::1" || ClientIP(req("GET", ip("1.2.3.4:5"))) != "1.2.3.4" {
		t.Error("ClientIP parse")
	}
	if got := ClientIP(req("GET", ip("garbage"))); got != "garbage" {
		t.Errorf("ClientIP fallback %q", got)
	}
}

func TestQAMissingCredentialsDontCount(t *testing.T) {
	f := qaFixture(t)
	good, _ := f.token(t, f.adm, nil)
	for i := 0; i < 200; i++ {
		if _, err := f.a.Authenticate(req("GET")); err != ErrUnauthenticated {
			t.Fatal(err)
		}
		if _, err := f.a.Authenticate(req("GET", rawAuth("Basic abc"))); err != ErrUnauthenticated {
			t.Fatal(err)
		}
		if _, err := f.a.AuthenticateToken(req("GET")); err != ErrUnauthenticated {
			t.Fatal(err)
		}
	}
	if _, err := f.a.Authenticate(req("GET", bearer(good))); err != nil {
		t.Fatalf("anonymous requests counted toward the limit: %v", err)
	}
}

// Invalid bearer tokens and failed logins count toward the limit; bad/expired session cookies
// and CSRF failures do NOT (rule adopted after QA round 1).
func TestQAInvalidCredentialKindsCount(t *testing.T) {
	notCounted := map[string]func(f *fixture){
		"bad cookie": func(f *fixture) {
			f.a.Authenticate(req("GET", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: "forged"}) }))
		},
		"csrf failure": func(f *fixture) {
			s, _ := f.a.Sessions.New(f.user.ID)
			f.a.Authenticate(req("POST", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: s.ID}) }))
		},
		"no credentials": func(f *fixture) { f.a.Authenticate(req("GET")) },
	}
	for name, fn := range notCounted {
		t.Run("not-counted/"+name, func(t *testing.T) {
			f := qaFixture(t)
			for i := 0; i < 50; i++ {
				fn(f)
			}
			if f.a.Limiter.Blocked("10.1.1.1") {
				t.Fatalf("%q must not count toward the failed-auth limit", name)
			}
		})
	}
	kinds := map[string]func(f *fixture, a func(*http.Request) bool){
		"bad bearer": func(f *fixture, _ func(*http.Request) bool) {
			f.a.Authenticate(req("GET", rawAuth("Bearer nope")))
		},
		"wrong pw": func(f *fixture, _ func(*http.Request) bool) { f.a.Login(req("POST"), "alice", "nope") },
		"unknown user": func(f *fixture, _ func(*http.Request) bool) {
			f.a.Login(req("POST"), "ghost", "nope")
		},
		"mcp bearer": func(f *fixture, _ func(*http.Request) bool) {
			f.a.AuthenticateToken(req("GET", rawAuth("Bearer epk_"+strings.Repeat("E", 43))))
		},
	}
	for name, fn := range kinds {
		t.Run("counted/"+name, func(t *testing.T) {
			f := qaFixture(t)
			for i := 0; i < 9; i++ {
				fn(f, nil)
			}
			if f.a.Limiter.Blocked("10.1.1.1") {
				t.Fatalf("9 failures of kind %q blocked", name)
			}
			fn(f, nil)
			if !f.a.Limiter.Blocked("10.1.1.1") {
				t.Fatalf("10 failures of kind %q did not block", name)
			}
		})
	}
}

// Window passes -> unblocked; blocked requests must not extend the block indefinitely.
func TestQARateLimitWindowRecovery(t *testing.T) {
	f := qaFixture(t)
	good, _ := f.token(t, f.adm, nil)
	now := time.Unix(10_000, 0)
	f.a.Limiter.now = func() time.Time { return now }
	for i := 0; i < 10; i++ {
		f.a.Authenticate(req("GET", rawAuth("Bearer bad")))
		now = now.Add(time.Second) // failures spread over 10s
	}
	for i := 0; i < 40; i++ { // hammering while blocked
		f.a.Authenticate(req("GET", bearer(good)))
		now = now.Add(time.Second)
	}
	// 50s since first failure + hammering; the last failure was ~40s ago. Wait until the window since the *failures* ended.
	now = now.Add(21 * time.Second)
	if _, err := f.a.Authenticate(req("GET", bearer(good))); err != nil {
		t.Fatalf("still blocked after window: %v (blocked requests extend the block)", err)
	}
}

func TestQARateLimitPerIPIsolation(t *testing.T) {
	f := qaFixture(t)
	good, _ := f.token(t, f.adm, nil)
	for i := 0; i < 10; i++ {
		f.a.Authenticate(req("GET", rawAuth("Bearer bad"), ip("10.0.0.1:1")))
	}
	if _, err := f.a.Authenticate(req("GET", bearer(good), ip("10.0.0.2:1"))); err != nil {
		t.Fatal("other IP affected")
	}
	if _, err := f.a.Authenticate(req("GET", bearer(good), ip("10.0.0.1:2"))); err != ErrRateLimited {
		t.Fatal("same IP different port not limited")
	}
}

// An expired/stale session cookie (open browser tab) must never block a later login.
func TestQAStaleCookieCannotBlockLogin(t *testing.T) {
	f := qaFixture(t)
	now := time.Now()
	f.a.Sessions.now = func() time.Time { return now }
	sess, _, err := f.a.Login(req("POST"), "alice", "pw-123456")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(16 * time.Minute) // idle past auto-lock
	ck := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: sess.ID}) }
	for i := 0; i < 100; i++ {
		if _, err := f.a.Authenticate(req("GET", ck)); err != ErrUnauthenticated {
			t.Fatalf("stale cookie: %v", err)
		}
		if _, err := f.a.Authenticate(req("POST", ck)); err != ErrUnauthenticated {
			t.Fatalf("stale cookie POST: %v", err)
		}
	}
	if _, _, err := f.a.Login(req("POST"), "alice", "pw-123456"); err != nil {
		t.Fatalf("stale cookie blocked re-login: %v", err)
	}
	// and a valid bearer from the same IP is not blocked either
	tok, _ := f.token(t, f.user, nil)
	if _, err := f.a.Authenticate(req("GET", bearer(tok))); err != nil {
		t.Fatalf("stale cookies blocked bearer: %v", err)
	}
	// forged cookies do not count, but bad bearers still do (exactly 10 needed even after many bad cookies)
	f2 := qaFixture(t)
	forged := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: "forged"}) }
	for i := 0; i < 30; i++ {
		f2.a.Authenticate(req("GET", forged))
	}
	for i := 0; i < 9; i++ {
		f2.a.Authenticate(req("GET", rawAuth("Bearer bad")))
	}
	if f2.a.Limiter.Blocked("10.1.1.1") {
		t.Fatal("bad cookies were counted")
	}
	f2.a.Authenticate(req("GET", rawAuth("Bearer bad")))
	if !f2.a.Limiter.Blocked("10.1.1.1") {
		t.Fatal("10 bad bearers did not block")
	}
	// invalid bearer + valid cookie is still a bearer failure
	f3 := qaFixture(t)
	s3, _, _ := f3.a.Login(req("POST"), "alice", "pw-123456")
	for i := 0; i < 10; i++ {
		f3.a.Authenticate(req("GET", rawAuth("Bearer bad"), func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: s3.ID}) }))
	}
	if !f3.a.Limiter.Blocked("10.1.1.1") {
		t.Fatal("bad bearer accompanied by a valid cookie must still count")
	}
}

// CSRF failures never count, even in volume, and a valid session keeps working.
func TestQACSRFFailuresDoNotCountOrBlock(t *testing.T) {
	f := qaFixture(t)
	s, _, _ := f.a.Login(req("POST"), "alice", "pw-123456")
	ck := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: s.ID}) }
	for i := 0; i < 100; i++ {
		if _, err := f.a.Authenticate(req("POST", ck)); err != ErrCSRF {
			t.Fatalf("want ErrCSRF got %v", err)
		}
	}
	r := req("POST", ck, func(r *http.Request) { r.Header.Set(CSRFHeader, s.CSRF) })
	if _, err := f.a.Authenticate(r); err != nil {
		t.Fatalf("legit POST after CSRF noise: %v", err)
	}
}

// Rate limit key: IPv4 per address, IPv6 per /64.
func TestQAIPv6Prefix64Limiting(t *testing.T) {
	f := qaFixture(t)
	good, _ := f.token(t, f.adm, nil)
	bad := rawAuth("Bearer epk_" + strings.Repeat("F", 43))
	for i := 0; i < 10; i++ {
		f.a.Authenticate(req("GET", bad, ip(fmt.Sprintf("[2001:db8:1:2::%x]:1000", i+1))))
	}
	// same /64, different host bits -> blocked
	if _, err := f.a.Authenticate(req("GET", bearer(good), ip("[2001:db8:1:2:ffff:ffff:ffff:ffff]:5"))); err != ErrRateLimited {
		t.Fatalf("same /64 not limited: %v", err)
	}
	// different /64 -> fine
	if _, err := f.a.Authenticate(req("GET", bearer(good), ip("[2001:db8:1:3::1]:5"))); err != nil {
		t.Fatalf("other /64 affected: %v", err)
	}
	// an IPv4 address is not affected
	if _, err := f.a.Authenticate(req("GET", bearer(good), ip("10.0.0.5:5"))); err != nil {
		t.Fatalf("IPv4 affected by IPv6 block: %v", err)
	}
	// IPv4: per address, neighbours independent
	for i := 0; i < 10; i++ {
		f.a.Authenticate(req("GET", bad, ip("192.0.2.10:1")))
	}
	if _, err := f.a.Authenticate(req("GET", bearer(good), ip("192.0.2.11:1"))); err != nil {
		t.Fatalf("neighbouring IPv4 affected: %v", err)
	}
	if _, err := f.a.Authenticate(req("GET", bearer(good), ip("192.0.2.10:2"))); err != ErrRateLimited {
		t.Fatal("IPv4 not limited")
	}
	// IPv4-mapped IPv6 is the same client as the IPv4 address
	if _, err := f.a.Authenticate(req("GET", bearer(good), ip("[::ffff:192.0.2.10]:2"))); err != ErrRateLimited {
		t.Fatal("IPv4-mapped IPv6 form dodges the IPv4 limit")
	}
	// expanded / uppercase IPv6 notation maps to the same prefix
	for _, a := range []string{"[2001:0DB8:0001:0002:0:0:0:9]:1", "[2001:DB8:1:2::9]:1"} {
		if _, err := f.a.Authenticate(req("GET", bearer(good), ip(a))); err != ErrRateLimited {
			t.Fatalf("notation %s dodges the /64 limit: %v", a, err)
		}
	}
	// garbage RemoteAddr must not panic and is keyed on itself
	for _, a := range []string{"", "garbage", "[fe80::1%eth0]:1", "999.1.1.1:1", ":::"} {
		f.a.Authenticate(req("GET", bad, ip(a)))
		f.a.Login(req("POST", ip(a)), "x", "y")
	}
}

// ---- sessions / CSRF ----

func TestQACSRFCrossSessionAndSafeMethods(t *testing.T) {
	f := qaFixture(t)
	f.a.Limiter = NewLimiter(1_000_000, time.Minute)
	sa, _, _ := f.a.Login(req("POST"), "alice", "pw-123456")
	sb, _, _ := f.a.Login(req("POST"), "root", "pw-123456")
	ckA := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: sa.ID}) }
	hdr := func(v string) func(*http.Request) { return func(r *http.Request) { r.Header.Set(CSRFHeader, v) } }

	if sa.ID == sb.ID || sa.CSRF == sb.CSRF || sa.ID == sa.CSRF {
		t.Fatal("session identifiers collide")
	}
	for _, m := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		if _, err := f.a.Authenticate(req(m, ckA, hdr(sb.CSRF))); err != ErrCSRF {
			t.Errorf("%s with another session's CSRF token: %v", m, err)
		}
		if _, err := f.a.Authenticate(req(m, ckA, hdr(sa.ID))); err != ErrCSRF {
			t.Errorf("%s with session id as CSRF token: %v", m, err)
		}
		if _, err := f.a.Authenticate(req(m, ckA, hdr(""))); err != ErrCSRF {
			t.Errorf("%s with empty CSRF: %v", m, err)
		}
		if _, err := f.a.Authenticate(req(m, ckA, hdr(sa.CSRF+"x"))); err != ErrCSRF {
			t.Errorf("%s with extended CSRF: %v", m, err)
		}
		if _, err := f.a.Authenticate(req(m, ckA, hdr(sa.CSRF[:len(sa.CSRF)-1]))); err != ErrCSRF {
			t.Errorf("%s with truncated CSRF: %v", m, err)
		}
		if _, err := f.a.Authenticate(req(m, ckA, hdr(sa.CSRF))); err != nil {
			t.Errorf("%s with right CSRF: %v", m, err)
		}
	}
	// CSRF in cookie/query/form must not count
	r := req("POST", ckA)
	r.AddCookie(&http.Cookie{Name: "csrf", Value: sa.CSRF})
	r.URL.RawQuery = "csrf=" + sa.CSRF + "&_csrf=" + sa.CSRF
	if _, err := f.a.Authenticate(r); err != ErrCSRF {
		t.Errorf("CSRF accepted outside header: %v", err)
	}
	for _, m := range []string{"GET", "HEAD", "OPTIONS"} {
		if _, err := f.a.Authenticate(req(m, ckA)); err != nil {
			t.Errorf("%s needs no CSRF: %v", m, err)
		}
	}
	// unusual methods must require CSRF (fail closed)
	for _, m := range []string{"TRACE", "CONNECT", "get", "PROPFIND", ""} {
		if m == "" {
			continue
		}
		if _, err := f.a.Authenticate(req(m, ckA)); err != ErrCSRF {
			t.Errorf("method %q without CSRF accepted: %v", m, err)
		}
	}
	// Bearer tokens are CSRF-exempt by design (no ambient credentials)
	tok, _ := f.token(t, f.adm, nil)
	if _, err := f.a.Authenticate(req("POST", bearer(tok))); err != nil {
		t.Errorf("bearer POST: %v", err)
	}
	// Invalid bearer + valid cookie + valid CSRF must NOT fall back to the cookie
	if _, err := f.a.Authenticate(req("GET", ckA, rawAuth("Bearer epk_"+strings.Repeat("Z", 43)))); err != ErrUnauthenticated {
		t.Errorf("bad bearer fell back to cookie: %v", err)
	}
}

func TestQASessionFixationAndForgery(t *testing.T) {
	f := qaFixture(t)
	f.a.Limiter = NewLimiter(1_000_000, time.Minute)
	attacker := "attacker-chosen-session-id"
	ck := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: v}) }
	}
	// attacker-fixated cookie is useless
	if _, err := f.a.Authenticate(req("GET", ck(attacker))); err != ErrUnauthenticated {
		t.Fatal("unknown session id accepted")
	}
	// login while presenting that cookie: server must issue a fresh id, and the planted id stays invalid
	r := req("POST", ck(attacker))
	sess, _, err := f.a.Login(r, "alice", "pw-123456")
	if err != nil {
		t.Fatal(err)
	}
	if sess.ID == attacker {
		t.Fatal("session fixation: server adopted client-supplied id")
	}
	if _, err := f.a.Authenticate(req("GET", ck(attacker))); err != ErrUnauthenticated {
		t.Fatal("planted id valid after login")
	}
	// every login gets a distinct id & csrf, long enough
	ids := map[string]bool{}
	for i := 0; i < 300; i++ {
		s, _ := f.a.Sessions.New("u")
		if len(s.ID) < 43 || len(s.CSRF) < 43 || ids[s.ID] || ids[s.CSRF] {
			t.Fatal("weak/duplicate session ids")
		}
		ids[s.ID], ids[s.CSRF] = true, true
	}
	// ID of a session doesn't work with different case / padding / whitespace
	for _, v := range []string{strings.ToUpper(sess.ID), sess.ID + "=", " " + sess.ID, sess.ID + " ", strings.ToLower(sess.ID)} {
		if v == sess.ID {
			continue
		}
		if _, err := f.a.Authenticate(req("GET", ck(v))); err == nil {
			t.Errorf("mangled session id %q accepted", v)
		}
	}
	// session ID presented as a bearer token isn't valid
	if _, err := f.a.Authenticate(req("GET", rawAuth("Bearer "+sess.ID))); err == nil {
		t.Error("session id accepted as bearer")
	}
	// token string presented as cookie isn't valid
	tok, _ := f.token(t, f.adm, nil)
	if _, err := f.a.Authenticate(req("GET", ck(tok))); err == nil {
		t.Error("API token accepted as session cookie")
	}
	// logout invalidates
	f.a.Sessions.Delete(sess.ID)
	if _, err := f.a.Authenticate(req("GET", ck(sess.ID))); err != ErrUnauthenticated {
		t.Error("deleted session still valid")
	}
}

func TestQASessionIdleTimeout(t *testing.T) {
	f := qaFixture(t)
	f.a.Limiter = NewLimiter(1_000_000, time.Minute)
	now := time.Now()
	f.a.Sessions.now = func() time.Time { return now }
	sess, _, _ := f.a.Login(req("POST"), "alice", "pw-123456")
	ck := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: sess.ID}) }
	now = now.Add(14 * time.Minute)
	if _, err := f.a.Authenticate(req("GET", ck)); err != nil {
		t.Fatal("expired early")
	}
	now = now.Add(14 * time.Minute) // activity slid the window
	if _, err := f.a.Authenticate(req("GET", ck)); err != nil {
		t.Fatal("idle timer not sliding")
	}
	now = now.Add(15*time.Minute + time.Second)
	if _, err := f.a.Authenticate(req("GET", ck)); err != ErrUnauthenticated {
		t.Fatal("session survived idle timeout")
	}
	// configurable: shorten applies to live sessions
	s2, _ := f.a.Sessions.New(f.user.ID)
	f.a.Sessions.SetIdleTimeout(time.Minute)
	if f.a.Sessions.IdleTimeout() != time.Minute {
		t.Fatal("timeout not changed")
	}
	now = now.Add(2 * time.Minute)
	if _, ok := f.a.Sessions.Get(s2.ID); ok {
		t.Fatal("shortened timeout not applied")
	}
	f.a.Sessions.SetIdleTimeout(0)
	f.a.Sessions.SetIdleTimeout(-time.Second)
	if f.a.Sessions.IdleTimeout() != time.Minute {
		t.Fatal("non-positive timeout accepted")
	}
	if NewSessions(0).IdleTimeout() != 15*time.Minute {
		t.Fatal("default idle timeout not 15m")
	}
	// DeleteUser kills all sessions
	a, _ := f.a.Sessions.New("uX")
	b, _ := f.a.Sessions.New("uX")
	f.a.Sessions.DeleteUser("uX")
	if _, ok := f.a.Sessions.Get(a.ID); ok {
		t.Fatal("session survived DeleteUser")
	}
	if _, ok := f.a.Sessions.Get(b.ID); ok {
		t.Fatal("session survived DeleteUser")
	}
}

// A bad-CSRF request must not extend the idle timer (otherwise cross-site noise keeps a session alive).
func TestQABadCSRFDoesNotRefreshIdleTimer(t *testing.T) {
	f := qaFixture(t)
	f.a.Limiter = NewLimiter(1_000_000, time.Minute)
	now := time.Now()
	f.a.Sessions.now = func() time.Time { return now }
	sess, _, _ := f.a.Login(req("POST"), "alice", "pw-123456")
	ck := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: sess.ID}) }
	now = now.Add(10 * time.Minute)
	if _, err := f.a.Authenticate(req("POST", ck)); err != ErrCSRF {
		t.Fatal(err)
	}
	now = now.Add(10 * time.Minute) // 20 min since last *valid* activity
	if _, err := f.a.Authenticate(req("GET", ck)); err != ErrUnauthenticated {
		t.Fatalf("a request failing CSRF refreshed the session idle timer: %v", err)
	}

	// control: a valid POST and a valid GET do refresh
	sess, _, _ = f.a.Login(req("POST"), "alice", "pw-123456")
	ck2 := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: sess.ID}) }
	now = now.Add(10 * time.Minute)
	if _, err := f.a.Authenticate(req("POST", ck2, func(r *http.Request) { r.Header.Set(CSRFHeader, sess.CSRF) })); err != nil {
		t.Fatal(err)
	}
	now = now.Add(10 * time.Minute)
	if _, err := f.a.Authenticate(req("GET", ck2)); err != nil {
		t.Fatalf("valid activity did not refresh: %v", err)
	}
	// wrong-CSRF requests do not keep an almost-dead session alive either
	now = now.Add(14 * time.Minute)
	f.a.Authenticate(req("POST", ck2, func(r *http.Request) { r.Header.Set(CSRFHeader, "x") }))
	now = now.Add(2 * time.Minute)
	if _, err := f.a.Authenticate(req("GET", ck2)); err != ErrUnauthenticated {
		t.Fatalf("session kept alive by bad-CSRF request: %v", err)
	}
}

func TestQACookieAttributes(t *testing.T) {
	s := &Session{ID: "abc"}
	for _, secure := range []bool{true, false} {
		c := NewCookie(s, secure)
		str := c.String()
		if !strings.Contains(str, "HttpOnly") || !strings.Contains(str, "SameSite=Strict") || c.Secure != secure || c.Path != "/" {
			t.Errorf("cookie %q", str)
		}
		if secure != strings.Contains(str, "Secure") {
			t.Errorf("Secure flag mismatch: %q", str)
		}
		if c.Domain != "" {
			t.Error("domain attribute must not be set")
		}
		cc := ClearCookie(secure)
		if cc.MaxAge >= 0 || cc.Value != "" || !cc.HttpOnly || cc.SameSite != http.SameSiteStrictMode || cc.Secure != secure {
			t.Errorf("clear cookie %q", cc.String())
		}
	}
	if SessionCookie != "envpin_session" || CSRFHeader != "X-CSRF-Token" {
		t.Error("constants")
	}
}

// ---- Login behaviour ----

func TestQALoginEdgeCases(t *testing.T) {
	f := qaFixture(t)
	f.a.Limiter = NewLimiter(1_000_000, time.Minute)
	noPw := &store.User{Name: "bot", Role: RoleUser}
	f.st.CreateUser(noPw)
	hostile := []struct{ n, p string }{
		{"alice", ""}, {"", ""}, {"", "pw-123456"}, {"ALICE", "pw-123456"}, {"alice ", "pw-123456"},
		{"alice\x00", "pw-123456"}, {"alice' OR '1'='1", "x"}, {"bot", ""}, {"bot", "anything"},
		{"alice", "pw-123456\x00"}, {"alice", "PW-123456"}, {"alice", strings.Repeat("x", 1<<20)},
		{strings.Repeat("a", 1<<16), "x"},
	}
	for _, h := range hostile {
		if _, _, err := f.a.Login(req("POST"), h.n, h.p); err != ErrUnauthenticated {
			t.Errorf("login(%.20q,%.10q) = %v", h.n, h.p, err)
		}
	}
	if _, u, err := f.a.Login(req("POST"), "alice", "pw-123456"); err != nil || u.Name != "alice" {
		t.Fatalf("good login: %v", err)
	}
	// legacy hash corruption: malformed stored hash must not log in
	bad := &store.User{Name: "corrupt", Role: RoleAdmin, PasswordHash: "plain-text-password"}
	f.st.CreateUser(bad)
	if _, _, err := f.a.Login(req("POST"), "corrupt", "plain-text-password"); err == nil {
		t.Error("plain-text stored 'hash' matched password")
	}
	if _, _, err := f.a.Login(req("POST"), "corrupt", "plain-text-password"); err == nil {
		t.Error("plain-text stored 'hash' matched password")
	}
}

// User-enumeration timing: unknown user vs wrong password must cost about the same.
// A login path that skips Argon2 for unknown users would be >10x faster, so a 3x limit on
// interleaved medians catches it while tolerating scheduler noise. Skipped under -race,
// whose instrumentation distorts timing.
func TestQALoginTimingNoEnumeration(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	if raceEnabled {
		t.Skip("timing comparison is unreliable under the race detector")
	}
	f := qaFixture(t)
	f.a.Limiter = NewLimiter(1_000_000, time.Minute)
	f.st.CreateUser(&store.User{Name: "bot", Role: RoleUser})
	names := []string{"alice", "ghost", "bot"}
	for _, n := range names { // warm up (dummy hash, caches, allocator)
		for i := 0; i < 3; i++ {
			f.a.Login(req("POST"), n, "wrong-password")
		}
	}
	const samples = 25
	ds := map[string][]time.Duration{}
	for i := 0; i < samples; i++ { // interleaved so drift hits all cases equally
		for _, n := range names {
			s := time.Now()
			f.a.Login(req("POST"), n, "wrong-password")
			ds[n] = append(ds[n], time.Since(s))
		}
	}
	median := func(n string) time.Duration {
		d := ds[n]
		sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
		return d[len(d)/2]
	}
	wrong, unknown, nopw := median("alice"), median("ghost"), median("bot")
	t.Logf("median: wrong-pw=%v unknown-user=%v token-only-user=%v", wrong, unknown, nopw)
	ratio := func(a, b time.Duration) float64 {
		if a < b {
			a, b = b, a
		}
		return float64(a) / float64(b)
	}
	const limit = 3.0
	if r := ratio(wrong, unknown); r > limit {
		t.Errorf("user enumeration via timing: wrong-pw vs unknown-user ratio %.2f (limit %.1f)", r, limit)
	}
	if r := ratio(wrong, nopw); r > limit {
		t.Errorf("user enumeration via timing: wrong-pw vs token-only user ratio %.2f (limit %.1f)", r, limit)
	}
}

// ---- concurrency ----

func TestQAConcurrentAuthenticateRace(t *testing.T) {
	f := qaFixture(t)
	f.a.Limiter = NewLimiter(1_000_000, time.Minute)
	good, rec := f.token(t, f.user, nil)
	sess, _, _ := f.a.Login(req("POST"), "alice", "pw-123456")
	var wg sync.WaitGroup
	var okTok, okSess, badSeen int64
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 150; i++ {
				switch (g + i) % 6 {
				case 0, 1:
					if _, err := f.a.Authenticate(req("GET", bearer(good), ip(fmt.Sprintf("10.0.%d.1:1", g)))); err == nil {
						atomic.AddInt64(&okTok, 1)
					}
				case 2:
					if _, err := f.a.Authenticate(req("POST", func(r *http.Request) {
						r.AddCookie(&http.Cookie{Name: SessionCookie, Value: sess.ID})
						r.Header.Set(CSRFHeader, sess.CSRF)
					})); err == nil {
						atomic.AddInt64(&okSess, 1)
					}
				case 3:
					if _, err := f.a.Authenticate(req("GET", rawAuth("Bearer epk_"+strings.Repeat("Q", 43)))); err != nil {
						atomic.AddInt64(&badSeen, 1)
					}
				case 4:
					f.a.Sessions.New("x")
					f.a.Sessions.SetIdleTimeout(15 * time.Minute)
				case 5:
					f.a.Limiter.Blocked("10.1.1.1")
				}
			}
		}(g)
	}
	// revoke mid-flight
	wg.Add(1)
	go func() { defer wg.Done(); time.Sleep(5 * time.Millisecond); f.st.DeleteToken(rec.ID) }()
	wg.Wait()
	if okSess == 0 || badSeen == 0 {
		t.Fatalf("counters: sess=%d bad=%d tok=%d", okSess, badSeen, okTok)
	}
	if _, err := f.a.Authenticate(req("GET", bearer(good), ip("10.200.0.1:1"))); err != ErrUnauthenticated {
		t.Fatalf("revoked token valid after race: %v", err)
	}
}

func TestQALimiterConcurrentExactness(t *testing.T) {
	l := NewLimiter(10, time.Minute)
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); l.Fail("1.1.1.1") }()
	}
	wg.Wait()
	if !l.Blocked("1.1.1.1") {
		t.Fatal("not blocked after 100 concurrent failures")
	}
	// bounded memory under address spray
	l2 := NewLimiter(10, time.Millisecond)
	for i := 0; i < 50000; i++ {
		l2.Fail(fmt.Sprintf("ip-%d", i))
	}
	time.Sleep(5 * time.Millisecond)
	l2.Fail("trigger")
	l2.mu.Lock()
	n := len(l2.fails)
	l2.mu.Unlock()
	if n > 20000 {
		t.Errorf("limiter map grew to %d entries", n)
	}
}

// ---- bootstrap ----

func TestQABootstrapOnceAndPerms(t *testing.T) {
	st := newStore(t)
	dir := filepath.Join(t.TempDir(), "data")
	var out bytes.Buffer
	res, err := Bootstrap(st, dir, &out, true)
	if err != nil || !res.Created {
		t.Fatal(err)
	}
	fi, err := os.Stat(res.File)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("admin-token.txt mode %v", fi.Mode().Perm())
	}
	if filepath.Base(res.File) != "admin-token.txt" || filepath.Dir(res.File) != dir {
		t.Errorf("file location %s", res.File)
	}
	body, _ := os.ReadFile(res.File)
	if !strings.Contains(string(body), res.Token) {
		t.Error("token missing from file")
	}
	if strings.Count(out.String(), res.Token) != 1 {
		t.Errorf("token printed %d times", strings.Count(out.String(), res.Token))
	}
	// admin user + token wired together; token is un-narrowed admin
	a := NewAuthenticator(st, NewSessions(0), nil)
	p, err := a.Authenticate(req("GET", bearer(res.Token)))
	if err != nil || !p.IsAdmin() || !p.CanManageTokens() || p.Token.Label != "admin (first run)" || p.Token.ExpiresAt != nil {
		t.Fatalf("bootstrap token: %v %+v", err, p)
	}
	// web password works
	if _, _, err := a.Login(req("POST"), "admin", res.Password); err != nil {
		t.Fatalf("bootstrap password: %v", err)
	}
	if len(res.Password) < 16 {
		t.Errorf("weak bootstrap password length %d", len(res.Password))
	}
	// second & third run: nothing, nothing printed, file untouched
	for i := 0; i < 2; i++ {
		out.Reset()
		r2, err := Bootstrap(st, dir, &out, true)
		if err != nil || r2.Created || r2.Token != "" || r2.Password != "" || out.Len() != 0 {
			t.Fatal("later bootstrap did something")
		}
	}
	if b2, _ := os.ReadFile(res.File); !bytes.Equal(b2, body) {
		t.Error("credentials file rewritten")
	}
	us, _ := st.ListUsers()
	ts, _ := st.ListTokens("")
	if len(us) != 1 || len(ts) != 1 {
		t.Errorf("users=%d tokens=%d", len(us), len(ts))
	}
	// two bootstraps produce different credentials
	st2 := newStore(t)
	res2, _ := Bootstrap(st2, t.TempDir(), &bytes.Buffer{}, true)
	if res2.Token == res.Token || res2.Password == res.Password {
		t.Error("bootstrap credentials repeat")
	}
}

// Bootstrap must not run if any user exists (even a non-admin), e.g. after restore.
func TestQABootstrapSkippedWhenUsersExist(t *testing.T) {
	st := newStore(t)
	st.CreateUser(&store.User{Name: "someone", Role: RoleUser})
	var out bytes.Buffer
	r, err := Bootstrap(st, t.TempDir(), &out, true)
	if err != nil || r.Created || out.Len() != 0 {
		t.Fatal("bootstrap ran with existing users")
	}
}

// If the credentials file cannot be written the admin must not be silently locked out:
// either nothing is persisted, or the token is still shown.
func TestQABootstrapFileWriteFailureDoesNotLockOut(t *testing.T) {
	st := newStore(t)
	base := t.TempDir()
	blocker := filepath.Join(base, "iamafile")
	os.WriteFile(blocker, []byte("x"), 0o600)
	var out bytes.Buffer
	_, err := Bootstrap(st, filepath.Join(blocker, "data"), &out, true) // parent is a file -> write fails
	if err == nil {
		t.Skip("write unexpectedly succeeded")
	}
	t.Logf("bootstrap error: %v", err)
	users, _ := st.ListUsers()
	toks, _ := st.ListTokens("")
	shown := out.Len() > 0
	// retry on next start
	out.Reset()
	r2, err2 := Bootstrap(st, t.TempDir(), &out, true)
	if len(users) > 0 && !shown && (err2 != nil || !r2.Created) {
		t.Errorf("LOCKOUT: failed bootstrap left %d user(s)/%d token(s) in the store, nothing was shown, and the next start creates no credentials (created=%v err=%v)",
			len(users), len(toks), r2 != nil && r2.Created, err2)
	}
}

// Bootstrap output must not be printed when the write fails in a way that loses the secret;
// and printed secrets never go to the data file other than the 0600 file.
func TestQABootstrapStoreHasOnlyHashes(t *testing.T) {
	st := newStore(t)
	res, _ := Bootstrap(st, t.TempDir(), &bytes.Buffer{}, true)
	us, _ := st.ListUsers()
	for _, u := range us {
		if strings.Contains(u.PasswordHash, res.Password) || !strings.HasPrefix(u.PasswordHash, "$argon2id$") {
			t.Errorf("user password storage: %q", u.PasswordHash[:min(12, len(u.PasswordHash))])
		}
	}
	d, err := st.Dump()
	if err == nil {
		raw := fmt.Sprintf("%+v", d)
		if strings.Contains(raw, res.Token) || strings.Contains(raw, res.Password) {
			t.Error("plain secret in store dump")
		}
	}
}

// AuthenticateToken is Bearer-only.
func TestQAAuthenticateTokenBearerOnly(t *testing.T) {
	f := qaFixture(t)
	sess, _, _ := f.a.Login(req("POST"), "alice", "pw-123456")
	r := req("GET", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: sess.ID}) })
	if _, err := f.a.AuthenticateToken(r); err != ErrUnauthenticated {
		t.Fatalf("MCP path accepted cookie: %v", err)
	}
	good, _ := f.token(t, f.user, nil)
	if p, err := f.a.AuthenticateToken(req("POST", bearer(good))); err != nil || p.Token == nil {
		t.Fatalf("MCP bearer: %v", err)
	}
}

// Last-used is throttled but updated.
func TestQATokenLastUsed(t *testing.T) {
	f := qaFixture(t)
	now := time.Now()
	f.a.now = func() time.Time { return now }
	tok, rec := f.token(t, f.user, nil)
	f.a.Authenticate(req("GET", bearer(tok)))
	r1, _ := f.st.GetToken(rec.ID)
	if r1.LastUsedAt == nil {
		t.Fatal("not recorded")
	}
	now = now.Add(2 * time.Minute)
	f.a.Authenticate(req("GET", bearer(tok)))
	r2, _ := f.st.GetToken(rec.ID)
	if !r2.LastUsedAt.After(*r1.LastUsedAt) {
		t.Error("last-used not refreshed after throttle window")
	}
}
