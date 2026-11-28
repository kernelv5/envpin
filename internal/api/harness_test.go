package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/audit"
	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/store"
)

// Secret strings used by the fixtures. The audit scan asserts none of them (nor any value
// written by a test) ever shows up in an audit event or the error log.
const (
	valDBPass  = "s3cr3t-value-ABC123"
	valLevel   = "debug-level-visible"
	valExpired = "expired-secret-value-XYZ"
	valNote    = "note-body-confidential-text"
	valProd    = "prod-secret-value-QQQ999"
)

// Principal names used by the permission matrix, in column order.
var principals = []string{"admin", "nadmin", "rw", "ro", "narrow", "rotok", "runonly", "expired", "revoked", "none"}

type testEnv struct {
	t        *testing.T
	st       *store.Store
	cfg      *config.Server
	sessions *auth.Sessions
	authn    *auth.Authenticator
	rec      *audit.Recorder
	errLog   *bytes.Buffer
	h        http.Handler
	tokens   map[string]string // principal name -> plain token ("" = none)
	users    map[string]*store.User
	secrets  []string // every value written by tests; must never appear in audit
	tls      bool
}

type envOpts struct {
	tls     bool
	limiter *auth.Limiter
	cfgFn   func(*config.Server)
}

func newTestEnv(t *testing.T, opts ...envOpts) *testEnv {
	t.Helper()
	var o envOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "envpin.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	kek, err := crypto.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Unlock(kek); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultServer()
	if o.cfgFn != nil {
		o.cfgFn(&cfg)
	}
	lim := o.limiter
	if lim == nil {
		lim = auth.NewLimiter(100000, time.Minute)
	}
	sessions := auth.NewSessions(15 * time.Minute)
	e := &testEnv{
		t: t, st: st, cfg: &cfg, sessions: sessions,
		authn:  auth.NewAuthenticator(st, sessions, lim),
		errLog: &bytes.Buffer{},
		tokens: map[string]string{}, users: map[string]*store.User{}, tls: o.tls,
	}
	e.rec = audit.New(st, e.errLog)
	e.h = New(Deps{Cfg: e.cfg, Store: st, Auth: e.authn, Sessions: sessions, Audit: e.rec, TLS: o.tls, ErrLog: e.errLog})
	e.seed()
	return e
}

func (e *testEnv) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEnv) mkUser(name, role string, grants map[string]string) *store.User {
	e.t.Helper()
	u := &store.User{Name: name, Role: role, Grants: grants}
	e.must(e.st.CreateUser(u))
	e.users[name] = u
	return u
}

// mkToken stores a token for u and returns its plain text.
func (e *testEnv) mkToken(u *store.User, t store.Token) (string, *store.Token) {
	e.t.Helper()
	plain, hash, err := auth.NewToken()
	e.must(err)
	t.UserID, t.Hash = u.ID, hash
	e.must(e.st.CreateToken(&t))
	return plain, &t
}

func (e *testEnv) put(ws string, it store.Item) {
	e.t.Helper()
	if it.Type == "" {
		it.Type = store.TypeSecret
	}
	_, err := e.st.PutItem(ws, it, "seed")
	e.must(err)
	e.secrets = append(e.secrets, it.Value)
}

func (e *testEnv) seed() {
	e.must(e.st.CreateWorkspace("dev"))
	e.must(e.st.CreateWorkspace("prod"))
	e.must(e.st.CreateWorkspace("empty"))

	admin := e.mkUser("admin", auth.RoleAdmin, map[string]string{})
	rw := e.mkUser("rw", auth.RoleUser, map[string]string{"dev": auth.GrantReadWrite, "prod": auth.GrantRead})
	ro := e.mkUser("ro", auth.RoleUser, map[string]string{"dev": auth.GrantRead})

	past := time.Now().Add(-time.Hour)
	e.tokens["admin"], _ = e.mkToken(admin, store.Token{Label: "admin-full"})
	e.tokens["nadmin"], _ = e.mkToken(admin, store.Token{Label: "admin-narrow", Workspaces: []string{"dev"}})
	e.tokens["rw"], _ = e.mkToken(rw, store.Token{Label: "rw-full"})
	e.tokens["ro"], _ = e.mkToken(ro, store.Token{Label: "ro-full"})
	e.tokens["narrow"], _ = e.mkToken(rw, store.Token{Label: "rw-prod-only", Workspaces: []string{"prod"}})
	e.tokens["rotok"], _ = e.mkToken(rw, store.Token{Label: "rw-readonly", ReadOnly: true})
	e.tokens["runonly"], _ = e.mkToken(rw, store.Token{Label: "rw-runonly", RunOnly: true})
	e.tokens["expired"], _ = e.mkToken(rw, store.Token{Label: "rw-expired", ExpiresAt: &past})
	var rev *store.Token
	e.tokens["revoked"], rev = e.mkToken(rw, store.Token{Label: "rw-revoked"})
	e.must(e.st.DeleteToken(rev.ID))
	e.tokens["none"] = ""

	future := time.Now().Add(24 * time.Hour)
	expired := time.Now().Add(-time.Hour)
	e.put("dev", store.Item{Key: "DB_PASSWORD", Value: valDBPass, Sensitive: true, Tags: []string{"backend", "prod"}, Description: "Main Postgres"})
	e.put("dev", store.Item{Key: "LOG_LEVEL", Value: valLevel, Sensitive: false, Tags: []string{"backend"}})
	e.put("dev", store.Item{Key: "OLD_KEY", Value: valExpired, Sensitive: true, Tags: []string{"backend"}, ExpiresAt: &expired})
	e.put("dev", store.Item{Key: "FUTURE_KEY", Value: "future-secret-value-123", Sensitive: true, Tags: []string{"frontend"}, ExpiresAt: &future})
	e.put("dev", store.Item{Key: "Meeting notes", Type: store.TypeNote, Value: valNote, Sensitive: true, Tags: []string{"backend"}})
	e.put("prod", store.Item{Key: "PROD_KEY", Value: valProd, Sensitive: true})
}

// do performs a request. body: nil, string/[]byte (raw) or any value (JSON-encoded).
func (e *testEnv) do(tok, method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.doWith(method, path, body, func(r *http.Request) {
		if tok != "" {
			r.Header.Set("Authorization", "Bearer "+tok)
		}
	})
}

func (e *testEnv) doWith(method, path string, body any, mod func(*http.Request)) *httptest.ResponseRecorder {
	e.t.Helper()
	var rd *bytes.Reader
	switch b := body.(type) {
	case nil:
		rd = bytes.NewReader(nil)
	case string:
		rd = bytes.NewReader([]byte(b))
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		e.must(err)
		rd = bytes.NewReader(raw)
	}
	r := httptest.NewRequest(method, path, rd)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if mod != nil {
		mod(r)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// as performs a request as a named principal.
func (e *testEnv) as(who, method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(e.tokens[who], method, path, body)
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	return v
}

func wantStatus(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, want, w.Body.String())
	}
}

// wantError asserts the standard error body.
func wantError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	wantStatus(t, w, status)
	var eb struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &eb); err != nil {
		t.Fatalf("error body is not JSON: %q", w.Body.String())
	}
	if eb.Error.Code != code || eb.Error.Message == "" {
		t.Fatalf("error body = %s, want code %q with a message", w.Body.String(), code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("error Content-Type = %q", ct)
	}
}

func (e *testEnv) auditEvents(f store.AuditFilter) []store.AuditEvent {
	e.t.Helper()
	evs, err := e.st.QueryAudit(f)
	e.must(err)
	return evs
}

func hasEvent(evs []store.AuditEvent, action, result string) *store.AuditEvent {
	for i := range evs {
		if evs[i].Action == action && evs[i].Result == result {
			return &evs[i]
		}
	}
	return nil
}
