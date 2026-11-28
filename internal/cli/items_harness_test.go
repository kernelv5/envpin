package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/api"
	"github.com/kernelv5/envpin/internal/audit"
	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/store"
)

// t10Env is a real in-process API server (api.New over a temp store) plus a temp client
// config that points at it. Tokens: admin (full), readOnly and runOnly.
type t10Env struct {
	t        *testing.T
	st       *store.Store
	srv      *httptest.Server
	admin    string
	readOnly string
	runOnly  string
	tmp      string // TMPDIR/TEMP of the CLI under test (the editor's temp files go here)

	mu       sync.Mutex
	requests []string // "METHOD /path?query" of every API call
}

func newT10Env(t *testing.T) *t10Env {
	t.Helper()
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
	if err := st.CreateWorkspace("dev"); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultServer()
	sessions := auth.NewSessions(15 * time.Minute)
	authn := auth.NewAuthenticator(st, sessions, auth.NewLimiter(100000, time.Minute))
	h := api.New(api.Deps{Cfg: &cfg, Store: st, Auth: authn, Sessions: sessions, Audit: audit.New(st, io.Discard), ErrLog: io.Discard})

	e := &t10Env{t: t, st: st}
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		e.requests = append(e.requests, r.Method+" "+r.URL.RequestURI())
		e.mu.Unlock()
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(e.srv.Close)

	admin := &store.User{Name: "admin", Role: auth.RoleAdmin, Grants: map[string]string{}}
	rw := &store.User{Name: "agent", Role: auth.RoleUser, Grants: map[string]string{"dev": auth.GrantReadWrite}}
	for _, u := range []*store.User{admin, rw} {
		if err := st.CreateUser(u); err != nil {
			t.Fatal(err)
		}
	}
	mk := func(u *store.User, tok store.Token) string {
		plain, hash, err := auth.NewToken()
		if err != nil {
			t.Fatal(err)
		}
		tok.UserID, tok.Hash = u.ID, hash
		if err := st.CreateToken(&tok); err != nil {
			t.Fatal(err)
		}
		return plain
	}
	e.admin = mk(admin, store.Token{Label: "admin"})
	e.readOnly = mk(rw, store.Token{Label: "ro", ReadOnly: true})
	e.runOnly = mk(rw, store.Token{Label: "run", RunOnly: true})

	// Isolated config, home and temp dirs; masking on; workspace dev.
	dir := t.TempDir()
	e.tmp = filepath.Join(dir, "tmp")
	if err := os.MkdirAll(e.tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("TMPDIR", e.tmp)
	t.Setenv("TEMP", e.tmp)
	t.Setenv("TMP", e.tmp)
	t.Setenv("ENVPIN_CLIENT_CONFIG", filepath.Join(dir, ".envpin", "config.yaml"))
	for _, k := range []string{"ENVPIN_TOKEN", "ENVPIN_SERVER", "ENVPIN_SECURITY", "ENVPIN_HOOK", "VISUAL", "EDITOR"} {
		t.Setenv(k, "")
	}
	t.Setenv("LOCALAPPDATA", dir)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("ENVPIN_WORKSPACE", "dev")
	oldMarker := clipboardMarkerPath
	clipboardMarkerPath = func() (string, error) { return filepath.Join(dir, "cache", "envpin", "clipboard-gen"), nil }
	t.Cleanup(func() { clipboardMarkerPath = oldMarker })
	e.login(e.admin)
	return e
}

// login stores token in the client config.
func (e *t10Env) login(token string) {
	e.t.Helper()
	c := &config.Client{Server: e.srv.URL, Token: token, Path: config.ClientPath()}
	if err := c.Save(); err != nil {
		e.t.Fatal(err)
	}
}

// seed writes an item straight into the store.
func (e *t10Env) seed(it store.Item) {
	e.t.Helper()
	if it.Type == "" {
		it.Type = store.TypeSecret
	}
	if _, err := e.st.PutItem("dev", it, "seed"); err != nil {
		e.t.Fatal(err)
	}
}

func (e *t10Env) item(key string) *store.Item {
	e.t.Helper()
	it, err := e.st.GetItem("dev", key)
	if err != nil {
		e.t.Fatalf("item %q: %v", key, err)
	}
	return it
}

func (e *t10Env) hasItem(key string) bool {
	_, err := e.st.GetItem("dev", key)
	return err == nil
}

func (e *t10Env) resetRequests() {
	e.mu.Lock()
	e.requests = nil
	e.mu.Unlock()
}

func (e *t10Env) seen() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.requests...)
}

// run executes the CLI in-process: stdout, stderr and the error.
func t10Run(t *testing.T, stdin string, args ...string) (string, string, error) {
	t.Helper()
	root := NewRootCmd()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetIn(strings.NewReader(stdin))
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), errb.String(), err
}

func t10Must(t *testing.T, stdin string, args ...string) (string, string) {
	t.Helper()
	out, errs, err := t10Run(t, stdin, args...)
	if err != nil {
		t.Fatalf("ep %s: %v\nstdout: %s\nstderr: %s", strings.Join(args, " "), err, out, errs)
	}
	return out, errs
}

func t10Fail(t *testing.T, stdin string, args ...string) (string, string, string) {
	t.Helper()
	out, errs, err := t10Run(t, stdin, args...)
	if err == nil {
		t.Fatalf("ep %s succeeded, want an error\nstdout: %s\nstderr: %s", strings.Join(args, " "), out, errs)
	}
	return out, errs, err.Error()
}

func t10JSON(t *testing.T, s string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, s)
	}
}

// t10NoLeak fails if any of the secrets appears in any of the texts.
func t10NoLeak(t *testing.T, what string, secrets []string, texts ...string) {
	t.Helper()
	for _, s := range secrets {
		for _, txt := range texts {
			if strings.Contains(txt, s) {
				t.Errorf("%s: secret %q leaked into output:\n%s", what, s, txt)
			}
		}
	}
}
