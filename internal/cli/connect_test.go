package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/client"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/secfile"
	"github.com/kernelv5/envpin/internal/version"
	"github.com/kernelv5/envpin/internal/wire"
	"github.com/spf13/cobra"
)

const t09Token = "epk_GOODTOKEN_0123456789"

// t09API is an in-memory stand-in for the REST API contract.
type t09API struct {
	mu         sync.Mutex
	serverVer  string
	minCLI     string
	workspaces []wire.Workspace
	users      []wire.User
	tokens     []wire.Token
	bodies     map[string]string // "METHOD path" -> last request body
	calls      []string
	pingStatus int // when set, /ping answers with this error status
}

func newT09API() *t09API {
	return &t09API{
		serverVer: version.Version, minCLI: "1.0.0",
		workspaces: []wire.Workspace{
			{Name: "default", ItemCount: 2, Access: "read-write"},
			{Name: "dev", ItemCount: 0, Access: "read-write"},
			{Name: "full", ItemCount: 3, Access: "read-write"},
		},
		users:  []wire.User{{ID: "u1", Name: "admin", Role: "admin", Grants: map[string]string{}, HasPassword: true}},
		tokens: []wire.Token{{ID: "t1", UserID: "u1", User: "admin", Label: "admin (first run)"}},
		bodies: map[string]string{},
	}
}

func t09Reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func t09Err(w http.ResponseWriter, status int, code, msg string) {
	t09Reply(w, status, wire.ErrorBody{Error: wire.ErrorDetail{Code: code, Message: msg}})
}

func (f *t09API) handler() http.Handler {
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			f.calls = append(f.calls, r.Method+" "+r.URL.Path)
			b := new(bytes.Buffer)
			_, _ = b.ReadFrom(r.Body)
			f.bodies[r.Method+" "+r.URL.Path] = b.String()
			r.Body = t09NopCloser{bytes.NewReader(b.Bytes())}
			f.mu.Unlock()
			w.Header().Set(wire.VersionHeader, f.serverVer)
			if r.Header.Get("Authorization") != "Bearer "+t09Token {
				t09Err(w, 401, "unauthorized", "invalid or expired token")
				return
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			h(w, r)
		}
	}
	open := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set(wire.VersionHeader, f.serverVer)
			h(w, r)
		}
	}
	mux.HandleFunc("GET /api/v1/health", open(func(w http.ResponseWriter, r *http.Request) { t09Reply(w, 200, wire.Health{Status: "ok"}) }))
	mux.HandleFunc("GET /api/v1/version", open(func(w http.ResponseWriter, r *http.Request) {
		t09Reply(w, 200, wire.Version{Server: f.serverVer, API: "v1", MinCLI: f.minCLI})
	}))
	mux.HandleFunc("GET /api/v1/ping", auth(func(w http.ResponseWriter, r *http.Request) {
		if f.pingStatus != 0 {
			t09Err(w, f.pingStatus, "rate_limited", "slow down")
			return
		}
		t09Reply(w, 200, wire.Ping{Status: "ok", User: "admin", Role: "admin", ServerTime: time.Now(), Version: f.serverVer})
	}))
	mux.HandleFunc("GET /api/v1/workspaces", auth(func(w http.ResponseWriter, r *http.Request) {
		t09Reply(w, 200, wire.WorkspaceList{Workspaces: f.workspaces})
	}))
	mux.HandleFunc("POST /api/v1/workspaces", auth(func(w http.ResponseWriter, r *http.Request) {
		var req wire.CreateWorkspace
		_ = json.NewDecoder(r.Body).Decode(&req)
		for _, ws := range f.workspaces {
			if ws.Name == req.Name {
				t09Err(w, 409, "conflict", "workspace already exists")
				return
			}
		}
		ws := wire.Workspace{Name: req.Name, Access: "read-write"}
		f.workspaces = append(f.workspaces, ws)
		t09Reply(w, 201, ws)
	}))
	mux.HandleFunc("DELETE /api/v1/workspaces/{ws}", auth(func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("ws")
		for i, ws := range f.workspaces {
			if ws.Name != name {
				continue
			}
			if ws.ItemCount > 0 && r.URL.Query().Get("force") != "true" {
				t09Err(w, 409, "conflict", `workspace is not empty: "`+name+`" (use force to delete it with its items)`)
				return
			}
			f.workspaces = append(f.workspaces[:i], f.workspaces[i+1:]...)
			w.WriteHeader(204)
			return
		}
		t09Err(w, 404, "not_found", "workspace not found")
	}))
	mux.HandleFunc("GET /api/v1/users", auth(func(w http.ResponseWriter, r *http.Request) { t09Reply(w, 200, wire.UserList{Users: f.users}) }))
	mux.HandleFunc("POST /api/v1/users", auth(func(w http.ResponseWriter, r *http.Request) {
		var req wire.CreateUser
		_ = json.NewDecoder(r.Body).Decode(&req)
		role := req.Role
		if role == "" {
			role = "user"
		}
		u := wire.User{ID: "u" + strconv.Itoa(len(f.users)+1), Name: req.Name, Role: role, Grants: map[string]string{}, HasPassword: req.Password != ""}
		f.users = append(f.users, u)
		t09Reply(w, 201, u)
	}))
	mux.HandleFunc("DELETE /api/v1/users/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		for i, u := range f.users {
			if u.Name == r.PathValue("id") || u.ID == r.PathValue("id") {
				f.users = append(f.users[:i], f.users[i+1:]...)
				w.WriteHeader(204)
				return
			}
		}
		t09Err(w, 404, "not_found", "user not found")
	}))
	mux.HandleFunc("POST /api/v1/users/{id}/grants", auth(func(w http.ResponseWriter, r *http.Request) {
		var g wire.Grant
		_ = json.NewDecoder(r.Body).Decode(&g)
		for i, u := range f.users {
			if u.Name == r.PathValue("id") {
				f.users[i].Grants[g.Workspace] = g.Access
				t09Reply(w, 200, f.users[i])
				return
			}
		}
		t09Err(w, 404, "not_found", "user not found")
	}))
	mux.HandleFunc("DELETE /api/v1/users/{id}/grants/{ws}", auth(func(w http.ResponseWriter, r *http.Request) {
		for i, u := range f.users {
			if u.Name == r.PathValue("id") {
				delete(f.users[i].Grants, r.PathValue("ws"))
				t09Reply(w, 200, f.users[i])
				return
			}
		}
		t09Err(w, 404, "not_found", "user not found")
	}))
	mux.HandleFunc("GET /api/v1/tokens", auth(func(w http.ResponseWriter, r *http.Request) { t09Reply(w, 200, wire.TokenList{Tokens: f.tokens}) }))
	mux.HandleFunc("POST /api/v1/tokens", auth(func(w http.ResponseWriter, r *http.Request) {
		var req wire.CreateToken
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.User == "" {
			req.User = "admin"
		}
		t := wire.Token{ID: "t" + strconv.Itoa(len(f.tokens)+1), User: req.User, Label: req.Label, Workspaces: req.Workspaces, ReadOnly: req.ReadOnly, RunOnly: req.RunOnly}
		f.tokens = append(f.tokens, t)
		t09Reply(w, 201, wire.CreatedToken{Token: t, Plain: "epk_BRANDNEWTOKEN_abcdef"})
	}))
	mux.HandleFunc("DELETE /api/v1/tokens/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		for i, t := range f.tokens {
			if t.ID == r.PathValue("id") {
				f.tokens = append(f.tokens[:i], f.tokens[i+1:]...)
				w.WriteHeader(204)
				return
			}
		}
		t09Err(w, 404, "not_found", "token not found")
	}))
	return mux
}

type t09NopCloser struct{ *bytes.Reader }

func (t09NopCloser) Close() error { return nil }

// t09Env points every config location at a temp dir and writes a client config.
func t09Env(t *testing.T, server, token string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("APPDATA", dir)
	path := filepath.Join(dir, ".envpin", "config.yaml")
	t.Setenv("ENVPIN_CLIENT_CONFIG", path)
	for _, k := range []string{"ENVPIN_TOKEN", "ENVPIN_SERVER", "ENVPIN_WORKSPACE", "ENVPIN_SECURITY", "ENVPIN_HOOK"} {
		t.Setenv(k, "")
	}
	if server != "" || token != "" {
		c := &config.Client{Server: server, Token: token, Path: path}
		if err := c.Save(); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func t09LoadCfg(t *testing.T, path string) *config.Client {
	t.Helper()
	c, err := config.LoadClient()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// t09Run executes the CLI in-process and returns stdout, stderr and the command error.
func t09Run(t *testing.T, stdin string, args ...string) (string, string, error) {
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

func t09MustRun(t *testing.T, stdin string, args ...string) (string, string) {
	t.Helper()
	out, errs, err := t09Run(t, stdin, args...)
	if err != nil {
		t.Fatalf("ep %s: %v\nstdout: %s\nstderr: %s", strings.Join(args, " "), err, out, errs)
	}
	return out, errs
}

func t09Start(t *testing.T) (*t09API, *httptest.Server) {
	t.Helper()
	f := newT09API()
	srv := httptest.NewServer(f.handler())
	t.Cleanup(srv.Close)
	return f, srv
}

func t09JSON(t *testing.T, s string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), v); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, s)
	}
}

func t09Private(t *testing.T, path string) {
	t.Helper()
	ok, err := secfile.IsPrivate(path)
	if err != nil || !ok {
		t.Fatalf("config %s is not owner-only (ok=%v err=%v)", path, ok, err)
	}
}

func TestPing(t *testing.T) {
	_, srv := t09Start(t)
	cfg := t09Env(t, srv.URL, t09Token)
	_ = cfg
	out, _ := t09MustRun(t, "", "ping")
	for _, want := range []string{"status: ok", "server: " + srv.URL, "response time: ", " ms", "token valid: yes"} {
		if !strings.Contains(out, want) {
			t.Errorf("ping output missing %q:\n%s", want, out)
		}
	}
	out, _ = t09MustRun(t, "", "ping", "--json")
	var j struct {
		Status     string  `json:"status"`
		Server     string  `json:"server"`
		ResponseMS float64 `json:"response_ms"`
		TokenValid bool    `json:"token_valid"`
		Token      string  `json:"token"`
	}
	t09JSON(t, out, &j)
	if j.Status != "ok" || j.Server != srv.URL || !j.TokenValid || j.Token != "valid" || j.ResponseMS < 0 { // a local round trip can be under the Windows timer resolution (0 ms)
		t.Errorf("bad ping json: %+v", j)
	}

	// invalid token: server reachable, token not valid
	t09Env(t, srv.URL, "epk_WRONG")
	out, _ = t09MustRun(t, "", "ping")
	if !strings.Contains(out, "status: unauthorized") || strings.Contains(out, "status: ok") || !strings.Contains(out, "token valid: no") {
		t.Errorf("invalid-token ping:\n%s", out)
	}
	// no token
	t09Env(t, srv.URL, "")
	out, _ = t09MustRun(t, "", "ping")
	if !strings.Contains(out, "token valid: no token") {
		t.Errorf("no-token ping:\n%s", out)
	}
}

func TestPingUnreachable(t *testing.T) {
	_, srv := t09Start(t)
	url := srv.URL
	srv.Close()
	t09Env(t, url, t09Token)
	out, _, err := t09Run(t, "", "ping")
	if err == nil || !strings.Contains(err.Error(), "cannot reach server at "+url) || !strings.Contains(err.Error(), "ep server") {
		t.Fatalf("want friendly unreachable error, got %v", err)
	}
	if strings.Contains(out, "status: ok") {
		t.Errorf("must not print ok:\n%s", out)
	}
	out, _, err = t09Run(t, "", "ping", "--json")
	if err == nil {
		t.Fatal("want error exit")
	}
	var j map[string]any
	t09JSON(t, out, &j)
	if j["status"] != "unreachable" {
		t.Errorf("json: %v", j)
	}
}

func TestLogin(t *testing.T) {
	t.Run("prompt", func(t *testing.T) {
		_, srv := t09Start(t)
		cfg := t09Env(t, srv.URL, "")
		out, errs := t09MustRun(t, t09Token+"\n", "login")
		if !strings.Contains(out, "Logged in as admin (admin)") {
			t.Errorf("out: %s", out)
		}
		if strings.Contains(out+errs, t09Token) {
			t.Errorf("token printed:\nout=%s\nerr=%s", out, errs)
		}
		if got := t09LoadCfg(t, cfg).Token; got != t09Token {
			t.Errorf("stored token = %q", got)
		}
		t09Private(t, cfg)
	})
	t.Run("env", func(t *testing.T) {
		_, srv := t09Start(t)
		cfg := t09Env(t, srv.URL, "")
		t.Setenv("ENVPIN_TOKEN", t09Token)
		out, _ := t09MustRun(t, "", "login", "--json")
		var j map[string]any
		t09JSON(t, out, &j)
		if j["logged_in"] != true || j["user"] != "admin" || strings.Contains(out, t09Token) {
			t.Errorf("json: %s", out)
		}
		if t09LoadCfg(t, cfg).Token != t09Token {
			t.Error("token not stored")
		}
	})
	t.Run("rejected", func(t *testing.T) {
		_, srv := t09Start(t)
		cfg := t09Env(t, srv.URL, "")
		_, errs, err := t09Run(t, "epk_BAD\n", "login")
		if err == nil || !strings.Contains(err.Error(), "rejected") {
			t.Fatalf("want rejection, got %v", err)
		}
		if strings.Contains(err.Error()+errs, "epk_BAD") {
			t.Error("token echoed")
		}
		if t09LoadCfg(t, cfg).Token != "" {
			t.Error("bad token was stored")
		}
	})
	t.Run("empty", func(t *testing.T) {
		_, srv := t09Start(t)
		t09Env(t, srv.URL, "")
		if _, _, err := t09Run(t, "\n", "login"); err == nil {
			t.Fatal("empty token accepted")
		}
	})
}

func TestLogout(t *testing.T) {
	_, srv := t09Start(t)
	cfg := t09Env(t, srv.URL, t09Token)
	out, _ := t09MustRun(t, "", "logout")
	if !strings.Contains(out, "Logged out") {
		t.Errorf("out: %s", out)
	}
	c := t09LoadCfg(t, cfg)
	if c.Token != "" || c.Server != srv.URL {
		t.Errorf("cfg after logout: %+v", c)
	}
	t09MustRun(t, "", "logout") // idempotent
	out, _ = t09MustRun(t, "", "logout", "--json")
	var j map[string]any
	t09JSON(t, out, &j)
}

func TestStatus(t *testing.T) {
	_, srv := t09Start(t)
	cfg := t09Env(t, srv.URL, t09Token)
	c := t09LoadCfg(t, cfg)
	c.Workspace = "dev"
	_ = c.Save()

	out, _ := t09MustRun(t, "", "status")
	for _, want := range []string{"Server:", srv.URL, "admin (admin)", "Workspace:", "dev", "Security:", "on", "CLI version:", version.Version, "Server version:"} {
		if !strings.Contains(out, want) {
			t.Errorf("status missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, t09Token) {
		t.Error("token printed")
	}
	t.Setenv("ENVPIN_SECURITY", "off")
	out, _ = t09MustRun(t, "", "status", "--json", "--workspace", "prod")
	var j struct {
		Server, User, Workspace, Security, CLI, ServerVer string
		LoggedIn                                          bool
	}
	var raw map[string]any
	t09JSON(t, out, &raw)
	j.Workspace, _ = raw["workspace"].(string)
	j.Security, _ = raw["security"].(string)
	j.User, _ = raw["user"].(string)
	if j.Workspace != "prod" || j.Security != "off" || j.User != "admin" || raw["server_version"] != version.Version || raw["cli_version"] != version.Version {
		t.Errorf("status json: %v", raw)
	}
	// unreachable server: still prints, no error
	srv.Close()
	out, _ = t09MustRun(t, "", "status")
	if !strings.Contains(out, "unreachable") {
		t.Errorf("status offline:\n%s", out)
	}
}

func TestShowVersion(t *testing.T) {
	tests := []struct {
		name, serverVer, minCLI string
		wantStatus              string
		wantWarn                bool
	}{
		{"compatible", version.Version, "1.0.0", "Status:  compatible", false},
		{"major differs", "2.0.0", "2.0.0", "Status:  INCOMPATIBLE: client major version", true},
		{"older than min", "1.9.0", "1.9.0", "Status:  INCOMPATIBLE: client", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := t09Start(t)
			f.serverVer, f.minCLI = tc.serverVer, tc.minCLI
			t09Env(t, srv.URL, t09Token)
			out, errs, err := t09Run(t, "", "show", "version")
			if tc.name == "older than min" && version.Version != "1.0.0" {
				t.Skip("depends on client version 1.0.0")
			}
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(out), "\n")
			if len(lines) != 3 {
				t.Fatalf("want 3 lines:\n%s", out)
			}
			if !strings.HasPrefix(lines[0], "Client:  envpin "+version.Version+" (") || !strings.HasSuffix(lines[0], ")") {
				t.Errorf("client line: %q", lines[0])
			}
			if lines[1] != "Server:  envpin "+tc.serverVer+" at "+srv.URL+" (api v1)" {
				t.Errorf("server line: %q", lines[1])
			}
			if !strings.HasPrefix(lines[2], tc.wantStatus) {
				t.Errorf("status line: %q want prefix %q", lines[2], tc.wantStatus)
			}
			if tc.wantWarn != strings.Contains(errs, "Warning:") {
				t.Errorf("stderr = %q, wantWarn=%v", errs, tc.wantWarn)
			}
		})
	}
	t.Run("json", func(t *testing.T) {
		_, srv := t09Start(t)
		t09Env(t, srv.URL, t09Token)
		out, _ := t09MustRun(t, "", "show", "version", "--json")
		var j struct {
			Compatible bool `json:"compatible"`
			Server     struct{ Version, API string }
		}
		t09JSON(t, out, &j)
		if !j.Compatible || j.Server.Version != version.Version || j.Server.API != "v1" {
			t.Errorf("json: %s", out)
		}
	})
	t.Run("server down", func(t *testing.T) {
		_, srv := t09Start(t)
		u := srv.URL
		srv.Close()
		t09Env(t, u, t09Token)
		out, _, err := t09Run(t, "", "show", "version")
		if err == nil || !strings.Contains(err.Error(), "cannot reach server") {
			t.Fatalf("err = %v", err)
		}
		if !strings.HasPrefix(out, "Client:  envpin ") || strings.Contains(out, "Server:") {
			t.Errorf("out: %q", out)
		}
	})
}

func TestVersionWarningOnceOnStderr(t *testing.T) {
	f, srv := t09Start(t)
	f.minCLI = "99.0.0"
	f.serverVer = "99.0.0"
	t09Env(t, srv.URL, t09Token)
	out, errs := t09MustRun(t, "", "workspace", "list", "--json")
	if !strings.Contains(errs, "Warning:") {
		t.Errorf("no version warning on stderr: %q", errs)
	}
	var j map[string]any
	t09JSON(t, out, &j) // stdout stays valid JSON
	_, errs = t09MustRun(t, "", "workspace", "list")
	if strings.Contains(errs, "Warning:") {
		t.Errorf("warned twice: %q", errs)
	}
}

func TestWorkspace(t *testing.T) {
	_, srv := t09Start(t)
	cfg := t09Env(t, srv.URL, t09Token)

	out, _ := t09MustRun(t, "", "workspace", "show")
	if strings.TrimSpace(out) != "default" {
		t.Errorf("show: %q", out)
	}
	out, _ = t09MustRun(t, "", "workspace", "list")
	if !strings.Contains(out, "*  default") || !strings.Contains(out, "   dev") || !strings.Contains(out, "NAME") {
		t.Errorf("list:\n%s", out)
	}
	out, _ = t09MustRun(t, "", "workspace", "select", "dev")
	if out != "Switched to workspace \"dev\".\n" {
		t.Errorf("select: %q", out)
	}
	if t09LoadCfg(t, cfg).Workspace != "dev" {
		t.Error("selection not saved")
	}
	t09Private(t, cfg)
	out, _ = t09MustRun(t, "", "workspace", "list", "--json")
	var lj struct {
		Selected   string
		Workspaces []struct {
			Name      string
			ItemCount int `json:"item_count"`
			Selected  bool
		}
	}
	t09JSON(t, out, &lj)
	if lj.Selected != "dev" || len(lj.Workspaces) != 3 || !lj.Workspaces[1].Selected || lj.Workspaces[0].Selected || lj.Workspaces[2].ItemCount != 3 {
		t.Errorf("list json: %s", out)
	}
	// --workspace overrides, env beats config but flag beats env
	out, _ = t09MustRun(t, "", "workspace", "show", "--workspace", "prod")
	if strings.TrimSpace(out) != "prod" {
		t.Errorf("flag override: %q", out)
	}
	t.Setenv("ENVPIN_WORKSPACE", "fromenv")
	out, _ = t09MustRun(t, "", "workspace", "show")
	if strings.TrimSpace(out) != "fromenv" {
		t.Errorf("env override: %q", out)
	}
	out, _ = t09MustRun(t, "", "workspace", "show", "-w", "flag", "--json")
	var sj map[string]string
	t09JSON(t, out, &sj)
	if sj["workspace"] != "flag" {
		t.Errorf("flag over env: %s", out)
	}
	t.Setenv("ENVPIN_WORKSPACE", "")

	if _, _, err := t09Run(t, "", "workspace", "select", "nope"); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("select missing: %v", err)
	}
	if t09LoadCfg(t, cfg).Workspace != "dev" {
		t.Error("failed select changed config")
	}

	out, _ = t09MustRun(t, "", "workspace", "new", "staging")
	if out != "Created workspace \"staging\".\n" {
		t.Errorf("new: %q", out)
	}
	if _, _, err := t09Run(t, "", "workspace", "new", "staging"); err == nil {
		t.Error("duplicate create accepted")
	}
	_, _, err := t09Run(t, "", "workspace", "delete", "full")
	if err == nil || !strings.Contains(err.Error(), "--force") {
		t.Errorf("non-empty delete should hint --force: %v", err)
	}
	out, _ = t09MustRun(t, "", "workspace", "delete", "full", "--force")
	if !strings.Contains(out, "Deleted workspace \"full\"") {
		t.Errorf("force delete: %q", out)
	}
	t09MustRun(t, "", "workspace", "delete", "staging", "--json")
}

func TestWorkspaceNeedsLogin(t *testing.T) {
	_, srv := t09Start(t)
	t09Env(t, srv.URL, "")
	_, _, err := t09Run(t, "", "workspace", "list")
	if err == nil || !strings.Contains(err.Error(), "ep login") {
		t.Fatalf("err = %v", err)
	}
	t09Env(t, srv.URL, "epk_STALE")
	_, _, err = t09Run(t, "", "workspace", "list")
	if err == nil || !strings.Contains(err.Error(), "not logged in or token invalid/expired: run `ep login`") {
		t.Fatalf("401 mapping: %v", err)
	}
	var ae *client.APIError
	if !errors.As(err, &ae) || ae.Status != 401 {
		t.Errorf("original error not wrapped: %v", err)
	}
}

func TestUser(t *testing.T) {
	f, srv := t09Start(t)
	t09Env(t, srv.URL, t09Token)

	out, _ := t09MustRun(t, "", "user", "add", "ai-agent")
	if out != "Created user \"ai-agent\" (user).\n" {
		t.Errorf("add: %q", out)
	}
	out, errs := t09MustRun(t, "s3cret-web-pw\n", "user", "add", "alice", "--admin", "--password", "--json")
	var u wire.User
	t09JSON(t, out, &u)
	if u.Role != "admin" || !u.HasPassword || strings.Contains(out+errs, "s3cret-web-pw") {
		t.Errorf("add --password: %s / %s", out, errs)
	}
	if !strings.Contains(f.bodies["POST /api/v1/users"], "s3cret-web-pw") {
		t.Error("password not sent to server")
	}

	if _, _, err := t09Run(t, "", "user", "grant", "ai-agent", "dev"); err == nil {
		t.Error("grant without --read/--read-write accepted")
	}
	if _, _, err := t09Run(t, "", "user", "grant", "ai-agent", "dev", "--read", "--read-write"); err == nil {
		t.Error("grant with both flags accepted")
	}
	out, _ = t09MustRun(t, "", "user", "grant", "ai-agent", "dev", "--read")
	if out != "Granted read on workspace \"dev\" to \"ai-agent\".\n" {
		t.Errorf("grant: %q", out)
	}
	t09MustRun(t, "", "user", "grant", "ai-agent", "full", "--read-write")
	out, _ = t09MustRun(t, "", "user", "list")
	if !strings.Contains(out, "ai-agent") || !strings.Contains(out, "dev:read, full:read-write") || !strings.Contains(out, "all") {
		t.Errorf("list:\n%s", out)
	}
	out, _ = t09MustRun(t, "", "user", "revoke", "ai-agent", "dev")
	if !strings.Contains(out, "Revoked") {
		t.Errorf("revoke: %q", out)
	}
	out, _ = t09MustRun(t, "", "user", "list", "--json")
	var ul wire.UserList
	t09JSON(t, out, &ul)
	if len(ul.Users) != 3 || len(ul.Users[1].Grants) != 1 {
		t.Errorf("list json: %s", out)
	}

	// delete: declined, no input, confirmed, --yes
	if _, _, err := t09Run(t, "n\n", "user", "delete", "alice"); err == nil || !strings.Contains(err.Error(), "aborted") {
		t.Errorf("decline: %v", err)
	}
	if _, _, err := t09Run(t, "", "user", "delete", "alice"); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("no stdin: %v", err)
	}
	if len(f.users) != 3 {
		t.Fatal("user deleted without confirmation")
	}
	out, _ = t09MustRun(t, "y\n", "user", "delete", "alice")
	if !strings.Contains(out, "Deleted user \"alice\"") {
		t.Errorf("delete: %q", out)
	}
	t09MustRun(t, "", "user", "delete", "ai-agent", "--yes", "--json")
	if len(f.users) != 1 {
		t.Errorf("users left: %d", len(f.users))
	}
}

func TestToken(t *testing.T) {
	f, srv := t09Start(t)
	t09Env(t, srv.URL, t09Token)

	out, errs := t09MustRun(t, "", "token", "create", "--user", "ai-agent", "--workspace", "ai-agent", "-w", "dev", "--run-only", "--read-only", "--ttl", "24h", "--label", "claude-code laptop")
	if !strings.Contains(out, "epk_BRANDNEWTOKEN_abcdef") || !strings.Contains(out, "only once") {
		t.Errorf("create:\n%s", out)
	}
	if strings.Contains(errs, "epk_") {
		t.Errorf("token on stderr: %s", errs)
	}
	var body wire.CreateToken
	t09JSON(t, f.bodies["POST /api/v1/tokens"], &body)
	if body.User != "ai-agent" || strings.Join(body.Workspaces, ",") != "ai-agent,dev" || !body.RunOnly || !body.ReadOnly || body.TTL != "24h" || body.Label != "claude-code laptop" {
		t.Errorf("request body: %+v", body)
	}

	out, _ = t09MustRun(t, "", "token", "create", "--json")
	var cj struct {
		wire.CreatedToken
		Warning string `json:"warning"`
	}
	t09JSON(t, out, &cj)
	if cj.Plain != "epk_BRANDNEWTOKEN_abcdef" || cj.Warning == "" || cj.ID == "" {
		t.Errorf("create json: %s", out)
	}

	// the plain token must appear nowhere else
	for _, args := range [][]string{{"token", "list"}, {"token", "list", "--json"}, {"status"}, {"user", "list"}} {
		o, e := t09MustRun(t, "", args...)
		if strings.Contains(o+e, "BRANDNEWTOKEN") || strings.Contains(o+e, t09Token) {
			t.Errorf("%v leaked a token:\n%s%s", args, o, e)
		}
	}
	out, _ = t09MustRun(t, "", "token", "list")
	if !strings.Contains(out, "ID") || !strings.Contains(out, "claude-code laptop") || !strings.Contains(out, "read-only,run-only") || !strings.Contains(out, "ai-agent,dev") {
		t.Errorf("list:\n%s", out)
	}
	out, _ = t09MustRun(t, "", "token", "revoke", "t2")
	if out != "Revoked token t2.\n" {
		t.Errorf("revoke: %q", out)
	}
	if _, _, err := t09Run(t, "", "token", "revoke", "nope"); err == nil {
		t.Error("revoke of unknown token succeeded")
	}
	for _, bad := range []string{"abc", "-5h"} {
		if _, _, err := t09Run(t, "", "token", "create", "--ttl", bad); err == nil {
			t.Errorf("--ttl %q accepted", bad)
		}
	}
	t09MustRun(t, "", "token", "create", "--ttl", "0")
}

func t09HostPort(t *testing.T, rawURL string) (string, string) {
	t.Helper()
	h, p, err := net.SplitHostPort(strings.TrimPrefix(strings.TrimPrefix(rawURL, "https://"), "http://"))
	if err != nil {
		t.Fatal(err)
	}
	return h, p
}

func TestConfigure(t *testing.T) {
	t.Run("http non-interactive keeps token", func(t *testing.T) {
		_, srv := t09Start(t)
		cfg := t09Env(t, "", "")
		c := &config.Client{Token: t09Token, Workspace: "dev", Path: cfg}
		_ = c.Save()
		h, p := t09HostPort(t, srv.URL)
		out, _ := t09MustRun(t, "", "configure", "--host", h, "--port", p, "--yes")
		if !strings.Contains(out, "Server set to "+srv.URL) {
			t.Errorf("out: %s", out)
		}
		got := t09LoadCfg(t, cfg)
		if got.Server != srv.URL || got.Token != t09Token || got.Workspace != "dev" || got.TLSFingerprint != "" {
			t.Errorf("cfg: %+v", got)
		}
		t09Private(t, cfg)
	})
	t.Run("interactive prompts", func(t *testing.T) {
		_, srv := t09Start(t)
		cfg := t09Env(t, "", "")
		h, p := t09HostPort(t, srv.URL)
		_, errs := t09MustRun(t, h+"\n"+p+"\n", "configure")
		if !strings.Contains(errs, "Server host [127.0.0.1]") || !strings.Contains(errs, "Server port [7700]") {
			t.Errorf("prompts: %q", errs)
		}
		if t09LoadCfg(t, cfg).Server != srv.URL {
			t.Errorf("cfg: %+v", t09LoadCfg(t, cfg))
		}
	})
	t.Run("self-signed trusted by prompt", func(t *testing.T) {
		f := newT09API()
		srv := httptest.NewTLSServer(f.handler())
		defer srv.Close()
		cfg := t09Env(t, "", "")
		h, p := t09HostPort(t, srv.URL)
		fp := client.Fingerprint(srv.Certificate().Raw)
		out, errs := t09MustRun(t, h+"\n"+p+"\ny\n", "configure")
		if !strings.Contains(errs, fp) || !strings.Contains(errs, "Trust this certificate?") {
			t.Errorf("stderr should show fingerprint and ask:\n%s", errs)
		}
		if !strings.Contains(out, "Server set to https://") {
			t.Errorf("out: %s", out)
		}
		got := t09LoadCfg(t, cfg)
		if got.Server != srv.URL || got.TLSFingerprint != fp {
			t.Errorf("cfg: %+v", got)
		}
		// pinned connection now works through the normal commands
		c := &config.Client{Server: got.Server, Token: t09Token, TLSFingerprint: got.TLSFingerprint, Path: cfg}
		_ = c.Save()
		o, _ := t09MustRun(t, "", "ping")
		if !strings.Contains(o, "token valid: yes") {
			t.Errorf("ping over pinned tls:\n%s", o)
		}
		// reconfiguring the same, already pinned server does not ask again
		_, errs = t09MustRun(t, "", "configure", "--host", h, "--port", p)
		if strings.Contains(errs, "Trust this certificate?") {
			t.Errorf("asked again for a pinned cert: %s", errs)
		}
		// wrong pin: friendly error, no connection
		c.TLSFingerprint = strings.Repeat("ab", 32)
		_ = c.Save()
		_, _, err := t09Run(t, "", "ping")
		if err == nil || !strings.Contains(err.Error(), "pinned fingerprint") {
			t.Errorf("wrong pin: %v", err)
		}
	})
	t.Run("self-signed declined", func(t *testing.T) {
		f := newT09API()
		srv := httptest.NewTLSServer(f.handler())
		defer srv.Close()
		cfg := t09Env(t, "http://old:1", "")
		h, p := t09HostPort(t, srv.URL)
		_, _, err := t09Run(t, "n\n", "configure", "--host", h, "--port", p)
		if err == nil || !strings.Contains(err.Error(), "not trusted") {
			t.Fatalf("err = %v", err)
		}
		if t09LoadCfg(t, cfg).Server != "http://old:1" {
			t.Error("declined configure changed the config")
		}
	})
	t.Run("self-signed --yes json", func(t *testing.T) {
		f := newT09API()
		srv := httptest.NewTLSServer(f.handler())
		defer srv.Close()
		t09Env(t, "", "")
		h, p := t09HostPort(t, srv.URL)
		out, _ := t09MustRun(t, "", "configure", "--host", h, "--port", p, "--yes", "--json")
		var j map[string]any
		t09JSON(t, out, &j)
		if j["tls_fingerprint"] != client.Fingerprint(srv.Certificate().Raw) {
			t.Errorf("json: %s", out)
		}
	})
	t.Run("unreachable saves nothing", func(t *testing.T) {
		_, srv := t09Start(t)
		h, p := t09HostPort(t, srv.URL)
		srv.Close()
		cfg := t09Env(t, "", "")
		_, _, err := t09Run(t, "", "configure", "--host", h, "--port", p, "--yes")
		if err == nil || !strings.Contains(err.Error(), "cannot reach") {
			t.Fatalf("err = %v", err)
		}
		if _, statErr := os.Stat(cfg); statErr == nil {
			t.Error("config written for an unreachable server")
		}
	})
	t.Run("explicit http skips probe", func(t *testing.T) {
		cfg := t09Env(t, "", "")
		t09MustRun(t, "", "configure", "--host", "127.0.0.1", "--port", "1", "--scheme", "http")
		if t09LoadCfg(t, cfg).Server != "http://127.0.0.1:1" {
			t.Errorf("cfg: %+v", t09LoadCfg(t, cfg))
		}
	})
	t.Run("validation", func(t *testing.T) {
		t09Env(t, "", "")
		for _, args := range [][]string{
			{"--host", "http://x", "--port", "1"},
			{"--host", "h", "--port", "0"},
			{"--host", "h", "--port", "70000"},
			{"--host", "h", "--port", "1", "--scheme", "ftp"},
		} {
			if _, _, err := t09Run(t, "", append([]string{"configure", "--yes"}, args...)...); err == nil {
				t.Errorf("configure %v should fail", args)
			}
		}
	})
}

func TestCompletion(t *testing.T) {
	t09Env(t, "", "")
	for shell, marker := range map[string]string{"bash": "bash completion", "zsh": "#compdef", "powershell": "Register-ArgumentCompleter"} {
		out, _ := t09MustRun(t, "", "completion", shell)
		if !strings.Contains(out, marker) {
			t.Errorf("%s completion lacks %q (len %d)", shell, marker, len(out))
		}
	}
	if _, _, err := t09Run(t, "", "completion", "fish"); err == nil {
		t.Error("fish accepted")
	}
	if _, _, err := t09Run(t, "", "completion"); err == nil {
		t.Error("missing shell accepted")
	}
}

func TestShowParent(t *testing.T) {
	t09Env(t, "", "")
	old := runShowItems
	defer func() { runShowItems = old }()

	runShowItems = nil
	if _, _, err := t09Run(t, "", "show"); err == nil || !strings.Contains(err.Error(), "not implemented") {
		t.Errorf("nil hook: %v", err)
	}
	var got showOptions
	runShowItems = func(cmd *cobra.Command, o showOptions) error { got = o; return nil }
	t09MustRun(t, "", "show", "--type", "note", "--tag", "a", "--tag", "b", "--search", "db")
	if got.Type != "note" || strings.Join(got.Tags, ",") != "a,b" || got.Search != "db" {
		t.Errorf("opts: %+v", got)
	}
	if _, _, err := t09Run(t, "", "show", "--type", "bogus"); err == nil {
		t.Error("bad --type accepted")
	}
	if _, _, err := t09Run(t, "", "show", "bogus"); err == nil {
		t.Error("unknown show subcommand accepted")
	}
}

func TestEnvServerOverride(t *testing.T) {
	_, srv := t09Start(t)
	t09Env(t, "http://127.0.0.1:1", t09Token) // dead address in the file
	t.Setenv("ENVPIN_SERVER", srv.URL)
	out, _ := t09MustRun(t, "", "ping")
	if !strings.Contains(out, "server: "+srv.URL) {
		t.Errorf("ENVPIN_SERVER ignored:\n%s", out)
	}
}

func TestLoginDoesNotPersistEnvOverrides(t *testing.T) {
	_, srv := t09Start(t)
	cfg := t09Env(t, srv.URL, "")
	t.Setenv("ENVPIN_SERVER", srv.URL)
	t.Setenv("ENVPIN_WORKSPACE", "fromenv")
	t.Setenv("ENVPIN_TOKEN", t09Token)
	t09MustRun(t, "", "login")
	got := t09LoadCfg(t, cfg)
	if got.Server != srv.URL || got.Workspace != "" || got.Token != t09Token {
		t.Errorf("env overrides leaked into file: %+v", got)
	}
}
