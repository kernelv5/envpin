package auth

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/secfile"
	"github.com/kernelv5/envpin/internal/store"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "envpin.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	k, _ := crypto.NewKey()
	if err := st.Unlock(k); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestNewToken(t *testing.T) {
	p, h, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if !LooksLikeToken(p) || len(p) != 4+43 {
		t.Fatalf("bad token format %q", p)
	}
	if h != HashToken(p) || len(h) != 64 || strings.Contains(h, p[4:]) {
		t.Fatal("bad hash")
	}
	p2, _, _ := NewToken()
	if p == p2 {
		t.Fatal("tokens repeat")
	}
	for _, bad := range []string{"", "epk_", "epk_short", "xyz_" + p[4:], p + "x", p[:20] + "!" + p[21:]} {
		if LooksLikeToken(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestPermissions(t *testing.T) {
	admin := store.User{Role: RoleAdmin}
	user := store.User{Role: RoleUser, Grants: map[string]string{"dev": GrantReadWrite, "prod": GrantRead}}
	tok := func(ws []string, ro, run bool) *store.Token {
		return &store.Token{Workspaces: ws, ReadOnly: ro, RunOnly: run}
	}
	type check struct {
		ws                       string
		see, read, write, runner bool
	}
	cases := []struct {
		name   string
		p      Principal
		admin  bool
		mgmt   bool
		checks []check
	}{
		{"admin session", Principal{User: admin, SessionID: "s"}, true, true, []check{{"any", true, true, true, true}}},
		{"admin full token", Principal{User: admin, Token: tok(nil, false, false)}, true, true, []check{{"any", true, true, true, true}}},
		{"admin narrowed ws", Principal{User: admin, Token: tok([]string{"dev"}, false, false)}, false, false,
			[]check{{"dev", true, true, true, true}, {"prod", false, false, false, false}}},
		{"admin read-only", Principal{User: admin, Token: tok(nil, true, false)}, false, false, []check{{"dev", true, true, false, true}}},
		{"user rw grant", Principal{User: user, Token: tok(nil, false, false)}, false, true,
			[]check{{"dev", true, true, true, true}, {"prod", true, true, false, true}, {"other", false, false, false, false}}},
		{"user token narrowed to prod", Principal{User: user, Token: tok([]string{"prod"}, false, false)}, false, false,
			[]check{{"dev", false, false, false, false}, {"prod", true, true, false, true}}},
		{"user token lists ungranted ws", Principal{User: user, Token: tok([]string{"secret-ws"}, false, false)}, false, false,
			[]check{{"secret-ws", false, false, false, false}}},
		{"run-only", Principal{User: user, Token: tok([]string{"dev"}, false, true)}, false, false,
			[]check{{"dev", true, false, false, true}}},
		{"run-only admin", Principal{User: admin, Token: tok(nil, false, true)}, false, false,
			[]check{{"dev", true, false, false, true}}},
	}
	for _, c := range cases {
		if c.p.IsAdmin() != c.admin {
			t.Errorf("%s: IsAdmin=%v", c.name, c.p.IsAdmin())
		}
		if c.p.CanManageTokens() != c.mgmt {
			t.Errorf("%s: CanManageTokens=%v", c.name, c.p.CanManageTokens())
		}
		for _, k := range c.checks {
			if c.p.CanSeeWorkspace(k.ws) != k.see || c.p.CanRead(k.ws) != k.read || c.p.CanWrite(k.ws) != k.write || c.p.CanRun(k.ws) != k.runner {
				t.Errorf("%s ws=%s: see=%v read=%v write=%v run=%v, want %+v", c.name, k.ws,
					c.p.CanSeeWorkspace(k.ws), c.p.CanRead(k.ws), c.p.CanWrite(k.ws), c.p.CanRun(k.ws), k)
			}
		}
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(10, time.Minute)
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	for i := 0; i < 9; i++ {
		l.Fail("1.2.3.4")
	}
	if l.Blocked("1.2.3.4") {
		t.Fatal("blocked after 9")
	}
	l.Fail("1.2.3.4")
	if !l.Blocked("1.2.3.4") || l.Blocked("5.6.7.8") {
		t.Fatal("limit not per-IP")
	}
	now = now.Add(61 * time.Second)
	if l.Blocked("1.2.3.4") {
		t.Fatal("still blocked after window")
	}
}

func TestSessions(t *testing.T) {
	s := NewSessions(15 * time.Minute)
	now := time.Unix(1000, 0)
	s.now = func() time.Time { return now }
	sess, err := s.New("u1")
	if err != nil || sess.ID == sess.CSRF || len(sess.ID) < 40 {
		t.Fatal("bad session")
	}
	now = now.Add(14 * time.Minute)
	if _, ok := s.Get(sess.ID); !ok {
		t.Fatal("expired too early")
	}
	now = now.Add(14 * time.Minute) // activity above refreshed the timer
	if _, ok := s.Get(sess.ID); !ok {
		t.Fatal("idle timer not refreshed")
	}
	now = now.Add(16 * time.Minute)
	if _, ok := s.Get(sess.ID); ok {
		t.Fatal("not locked after idle timeout")
	}
	c := NewCookie(sess, true)
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode {
		t.Fatal("cookie flags")
	}
}

func req(method string, mods ...func(*http.Request)) *http.Request {
	r := httptest.NewRequest(method, "/api/v1/ping", nil)
	r.RemoteAddr = "10.1.1.1:5555"
	for _, m := range mods {
		m(r)
	}
	return r
}

func bearer(tok string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+tok) }
}

func TestAuthenticate(t *testing.T) {
	st := newStore(t)
	u := &store.User{Name: "ai-agent", Role: RoleUser, Grants: map[string]string{"default": GrantRead}}
	if err := st.CreateUser(u); err != nil {
		t.Fatal(err)
	}
	mk := func(exp *time.Time) (string, *store.Token) {
		p, h, _ := NewToken()
		tk := &store.Token{UserID: u.ID, Hash: h, Label: "agent", ExpiresAt: exp}
		if err := st.CreateToken(tk); err != nil {
			t.Fatal(err)
		}
		return p, tk
	}
	a := NewAuthenticator(st, NewSessions(time.Minute), nil)

	good, gt := mk(nil)
	p, err := a.Authenticate(req("GET", bearer(good)))
	if err != nil || p.User.Name != "ai-agent" || p.Label() != "agent" {
		t.Fatalf("valid token: %v", err)
	}
	if tk, _ := st.GetToken(gt.ID); tk.LastUsedAt == nil {
		t.Error("last-used not recorded")
	}

	past := time.Now().Add(-time.Second)
	expired, _ := mk(&past)
	if _, err := a.Authenticate(req("GET", bearer(expired))); err != ErrUnauthenticated {
		t.Errorf("expired token: %v", err)
	}
	revoked, rt := mk(nil)
	st.DeleteToken(rt.ID)
	if _, err := a.Authenticate(req("GET", bearer(revoked))); err != ErrUnauthenticated {
		t.Errorf("revoked token: %v", err)
	}
	if _, err := a.Authenticate(req("GET")); err != ErrUnauthenticated {
		t.Errorf("no credentials: %v", err)
	}
	// 2 failures so far; 8 more reach the limit of 10, then even the good token gets 429.
	for i := 0; i < 8; i++ {
		a.Authenticate(req("GET", bearer("epk_bogus")))
	}
	if _, err := a.Authenticate(req("GET", bearer(good))); err != ErrRateLimited {
		t.Errorf("rate limit: %v", err)
	}
	other := req("GET", bearer(good))
	other.RemoteAddr = "10.9.9.9:1"
	if _, err := a.Authenticate(other); err != nil {
		t.Errorf("other IP affected: %v", err)
	}
}

func TestSessionAuthAndCSRF(t *testing.T) {
	st := newStore(t)
	h, _ := crypto.HashPassword("pw-123456")
	u := &store.User{Name: "alice", Role: RoleUser, PasswordHash: h}
	st.CreateUser(u)
	a := NewAuthenticator(st, NewSessions(time.Minute), nil)

	if _, _, err := a.Login(req("POST"), "alice", "wrong"); err != ErrUnauthenticated {
		t.Fatalf("wrong password: %v", err)
	}
	if _, _, err := a.Login(req("POST"), "nobody", "pw-123456"); err != ErrUnauthenticated {
		t.Fatalf("unknown user: %v", err)
	}
	sess, lu, err := a.Login(req("POST"), "alice", "pw-123456")
	if err != nil || lu.ID != u.ID {
		t.Fatalf("login: %v", err)
	}
	cookie := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: sess.ID}) }
	if p, err := a.Authenticate(req("GET", cookie)); err != nil || p.SessionID == "" || p.Label() != "web-session" {
		t.Fatalf("session GET: %v", err)
	}
	if _, err := a.Authenticate(req("POST", cookie)); err != ErrCSRF {
		t.Fatalf("POST without CSRF: %v", err)
	}
	bad := func(r *http.Request) { r.Header.Set(CSRFHeader, "nope") }
	if _, err := a.Authenticate(req("DELETE", cookie, bad)); err != ErrCSRF {
		t.Fatalf("POST with wrong CSRF: %v", err)
	}
	good := func(r *http.Request) { r.Header.Set(CSRFHeader, sess.CSRF) }
	if _, err := a.Authenticate(req("POST", cookie, good)); err != nil {
		t.Fatalf("POST with CSRF: %v", err)
	}
	st.DeleteUser(u.ID)
	if _, err := a.Authenticate(req("GET", cookie)); err != ErrUnauthenticated {
		t.Fatalf("deleted user session: %v", err)
	}
	userNoPw := &store.User{Name: "bot", Role: RoleUser}
	st.CreateUser(userNoPw)
	if _, _, err := a.Login(req("POST"), "bot", ""); err != ErrUnauthenticated {
		t.Fatalf("token-only user logged in: %v", err)
	}
}

func TestBootstrapNotRevealedWhenNotTerminal(t *testing.T) {
	st := newStore(t)
	var out bytes.Buffer
	res, err := Bootstrap(st, t.TempDir(), &out, false)
	if err != nil || !res.Created {
		t.Fatalf("bootstrap: %v", err)
	}
	if strings.Contains(out.String(), res.Token) || strings.Contains(out.String(), res.Password) {
		t.Fatal("credentials printed to a non-terminal output")
	}
	if !strings.Contains(out.String(), res.File) {
		t.Fatal("credentials file path not printed")
	}
	if b, _ := os.ReadFile(res.File); !strings.Contains(string(b), res.Token) {
		t.Fatal("credentials file missing token")
	}
}

func TestBootstrap(t *testing.T) {
	st := newStore(t)
	dir := t.TempDir()
	var out bytes.Buffer
	res, err := Bootstrap(st, dir, &out, true)
	if err != nil || !res.Created {
		t.Fatalf("bootstrap: %v", err)
	}
	if !strings.Contains(out.String(), res.Token) || !LooksLikeToken(res.Token) {
		t.Fatal("token not printed")
	}
	b, err := os.ReadFile(res.File)
	if err != nil || !strings.Contains(string(b), res.Token) {
		t.Fatal("token file")
	}
	if ok, _ := secfile.IsPrivate(res.File); !ok {
		t.Error("token file not owner-only")
	}
	tk, err := st.GetTokenByHash(HashToken(res.Token))
	if err != nil {
		t.Fatal("token hash not stored")
	}
	if tk.Hash == res.Token {
		t.Fatal("token stored in clear")
	}
	u, err := st.GetUserByName("admin")
	if err != nil || u.Role != RoleAdmin || !crypto.VerifyPassword(res.Password, u.PasswordHash) {
		t.Fatal("admin user")
	}
	out.Reset()
	res2, err := Bootstrap(st, dir, &out, true)
	if err != nil || res2.Created || out.Len() != 0 {
		t.Fatal("second bootstrap did something")
	}
}
