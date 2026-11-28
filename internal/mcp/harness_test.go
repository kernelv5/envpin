package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/audit"
	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/store"
)

// Secret strings used by the fixtures. Every test scans responses, the audit log and the
// error log for them.
const (
	valDBPass  = "s3cr3t-value-ABC123"
	valLevel   = "debug-level-visible"
	valExpired = "expired-secret-value-XYZ"
	valFuture  = "future-secret-value-123"
	valNote    = "note-body-confidential-text"
	valProd    = "prod-secret-value-QQQ999"
	valShort   = "ab1"
)

// The test binary doubles as the child process of run_with_secrets tests:
// `<test-binary> __child__ <mode> args...`.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "__child__" {
		child(os.Args[2], os.Args[3:])
		return
	}
	os.Exit(m.Run())
}

func child(mode string, args []string) {
	switch mode {
	case "envdump": // every variable as NAME=value, sorted
		var lines []string
		for _, e := range os.Environ() {
			if strings.HasPrefix(e, "=") { // Windows drive-cwd entries
				continue
			}
			lines = append(lines, e)
		}
		sort.Strings(lines)
		fmt.Println(strings.Join(lines, "\n"))
	case "print": // value of env var args[0] on stdout and stderr
		fmt.Fprintln(os.Stdout, "out:"+os.Getenv(args[0]))
		fmt.Fprintln(os.Stderr, "err:"+os.Getenv(args[0]))
	case "args":
		for _, a := range args {
			fmt.Println("arg=" + a)
		}
	case "exit":
		n, _ := strconv.Atoi(args[0])
		fmt.Println("about to exit")
		os.Exit(n)
	case "sleep":
		fmt.Println("started")
		time.Sleep(60 * time.Second)
	case "spawn": // starts a grandchild that shares stdout/stderr, then sleeps
		c := exec.Command(os.Args[0], "__child__", "sleep")
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		_ = c.Start()
		time.Sleep(60 * time.Second)
	case "pwd":
		wd, _ := os.Getwd()
		fmt.Println(wd)
	case "big":
		n, _ := strconv.Atoi(args[0])
		os.Stdout.Write(bytes.Repeat([]byte("x"), n))
	case "split": // prints args[0] in two chunks with a pause between
		v := os.Getenv(args[0])
		os.Stdout.WriteString("pre-" + v[:5])
		os.Stdout.Sync()
		time.Sleep(50 * time.Millisecond)
		os.Stdout.WriteString(v[5:] + "-post\n")
	default:
		fmt.Fprintln(os.Stderr, "unknown mode", mode)
		os.Exit(99)
	}
}

// childCmd builds a command line that runs the test binary in the given mode.
func childCmd(mode string, args ...string) string {
	return `"` + os.Args[0] + `" __child__ ` + mode + " " + strings.Join(args, " ")
}

type testEnv struct {
	t       *testing.T
	st      *store.Store
	cfg     *config.Server
	errLog  *bytes.Buffer
	h       http.Handler
	tokens  map[string]string
	secrets []string
}

type envOpts struct {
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
	e := &testEnv{t: t, st: st, cfg: &cfg, errLog: &bytes.Buffer{}, tokens: map[string]string{}}
	e.h = New(Deps{
		Cfg: e.cfg, Store: st,
		Auth:   auth.NewAuthenticator(st, auth.NewSessions(time.Minute), lim),
		Audit:  audit.New(st, e.errLog),
		ErrLog: e.errLog,
	})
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
	return u
}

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

	admin := e.mkUser("admin", auth.RoleAdmin, map[string]string{})
	rw := e.mkUser("rw", auth.RoleUser, map[string]string{"dev": auth.GrantReadWrite, "prod": auth.GrantRead})
	ro := e.mkUser("ro", auth.RoleUser, map[string]string{"dev": auth.GrantRead})

	past := time.Now().Add(-time.Hour)
	e.tokens["admin"], _ = e.mkToken(admin, store.Token{Label: "admin-full"})
	e.tokens["rw"], _ = e.mkToken(rw, store.Token{Label: "rw-full"})
	e.tokens["ro"], _ = e.mkToken(ro, store.Token{Label: "ro-full"})
	e.tokens["narrow"], _ = e.mkToken(rw, store.Token{Label: "rw-prod-only", Workspaces: []string{"prod"}})
	e.tokens["runonly"], _ = e.mkToken(rw, store.Token{Label: "rw-runonly", RunOnly: true})
	e.tokens["expired"], _ = e.mkToken(rw, store.Token{Label: "rw-expired", ExpiresAt: &past})
	var rev *store.Token
	e.tokens["revoked"], rev = e.mkToken(rw, store.Token{Label: "rw-revoked"})
	e.must(e.st.DeleteToken(rev.ID))

	future := time.Now().Add(24 * time.Hour)
	expired := time.Now().Add(-time.Hour)
	e.put("dev", store.Item{Key: "DB_PASSWORD", Value: valDBPass, Sensitive: true, Tags: []string{"backend", "prod"}, Description: "Main Postgres"})
	e.put("dev", store.Item{Key: "LOG_LEVEL", Value: valLevel, Sensitive: false, Tags: []string{"backend"}})
	e.put("dev", store.Item{Key: "OLD_KEY", Value: valExpired, Sensitive: true, Tags: []string{"backend"}, ExpiresAt: &expired})
	e.put("dev", store.Item{Key: "FUTURE_KEY", Value: valFuture, Sensitive: true, Tags: []string{"frontend"}, ExpiresAt: &future})
	e.put("dev", store.Item{Key: "SHORT_ONE", Value: valShort, Sensitive: true, Tags: []string{"backend"}})
	e.put("dev", store.Item{Key: "Meeting notes", Type: store.TypeNote, Value: valNote, Sensitive: true, Tags: []string{"backend"}})
	e.put("prod", store.Item{Key: "PROD_KEY", Value: valProd, Sensitive: true})
}

// rawPost sends a raw body to /mcp.
func (e *testEnv) rawPost(tok string, body any, mod func(*http.Request)) *httptest.ResponseRecorder {
	e.t.Helper()
	var rd []byte
	switch b := body.(type) {
	case string:
		rd = []byte(b)
	case []byte:
		rd = b
	default:
		var err error
		rd, err = json.Marshal(b)
		e.must(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(rd))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Host = "127.0.0.1:7700"
	if tok != "" {
		r.Header.Set("Authorization", "Bearer "+tok)
	}
	if mod != nil {
		mod(r)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

type rpcResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error"`
}

// rpc sends one JSON-RPC request as the named principal.
func (e *testEnv) rpc(who, method string, params any) (*rpcResp, *httptest.ResponseRecorder) {
	e.t.Helper()
	msg := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		msg["params"] = params
	}
	w := e.rawPost(e.tokens[who], msg, nil)
	if w.Code != http.StatusOK {
		e.t.Fatalf("%s: HTTP %d: %s", method, w.Code, w.Body.String())
	}
	var resp rpcResp
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		e.t.Fatalf("response is not JSON: %q", w.Body.String())
	}
	if resp.JSONRPC != "2.0" || string(resp.ID) != "1" {
		e.t.Fatalf("bad envelope: %s", w.Body.String())
	}
	return &resp, w
}

type toolOut struct {
	IsError    bool
	Text       string
	Structured map[string]any
	Raw        string
}

// call runs tools/call and decodes a successful JSON-RPC response.
func (e *testEnv) call(who, tool string, args any) toolOut {
	e.t.Helper()
	resp, w := e.rpc(who, "tools/call", map[string]any{"name": tool, "arguments": args})
	if resp.Error != nil {
		e.t.Fatalf("tools/call %s: JSON-RPC error: %s", tool, w.Body.String())
	}
	var res struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError           bool           `json:"isError"`
		StructuredContent map[string]any `json:"structuredContent"`
	}
	if err := json.Unmarshal(resp.Result, &res); err != nil {
		e.t.Fatal(err)
	}
	if len(res.Content) != 1 || res.Content[0].Type != "text" {
		e.t.Fatalf("content = %s", w.Body.String())
	}
	return toolOut{IsError: res.IsError, Text: res.Content[0].Text, Structured: res.StructuredContent, Raw: w.Body.String()}
}

// callErr runs tools/call expecting a JSON-RPC error.
func (e *testEnv) callErr(who string, params any, code int) {
	e.t.Helper()
	resp, w := e.rpc(who, "tools/call", params)
	if resp.Error == nil || resp.Error.Code != code {
		e.t.Fatalf("want JSON-RPC error %d, got %s", code, w.Body.String())
	}
}

func (e *testEnv) wantToolError(o toolOut, substr string) {
	e.t.Helper()
	if !o.IsError || !strings.Contains(o.Text, substr) {
		e.t.Fatalf("want tool error containing %q, got isError=%v text=%q", substr, o.IsError, o.Text)
	}
	if o.Structured != nil {
		e.t.Fatalf("error result carries structuredContent: %v", o.Structured)
	}
}

func (e *testEnv) noValues(label, s string) { e.t.Helper(); e.noValuesExcept(label, s) }

func (e *testEnv) noValuesExcept(label, s string, except ...string) {
	e.t.Helper()
	for _, v := range e.secrets {
		if slices.Contains(except, v) {
			continue
		}
		if len(v) >= 4 && strings.Contains(s, v) {
			e.t.Errorf("%s leaks a stored value: %q", label, v)
		}
	}
}

func (e *testEnv) auditEvents() []store.AuditEvent {
	e.t.Helper()
	evs, err := e.st.QueryAudit(store.AuditFilter{Limit: 1000})
	e.must(err)
	return evs
}

func (e *testEnv) findEvent(action, result, label string) *store.AuditEvent {
	evs := e.auditEvents()
	for i := range evs {
		if evs[i].Action == action && evs[i].Result == result && evs[i].TokenLabel == label {
			return &evs[i]
		}
	}
	return nil
}

// doMethod sends a request with a non-POST method (with a valid token).
func (e *testEnv) doMethod(method string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/mcp", nil)
	r.Header.Set("Authorization", "Bearer "+e.tokens["rw"])
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}
