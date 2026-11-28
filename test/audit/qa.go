//go:build ignore

// QA harness for T17 (audit query API, retention, coverage).
// Usage: go run test/audit/qa.go <path-to-envpin-binary> <scratch-dir>
// Starts real servers in a scratch dir (temp HOME/USERPROFILE/APPDATA/ENVPIN_CONFIG), drives them
// over HTTP and checks exact audit events, filters, leaks and retention.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/unlock"
	"github.com/kernelv5/envpin/internal/wire"
)

var (
	bin, scratch string
	fails        int
	passes       int
)

func check(ok bool, format string, a ...any) {
	if ok {
		passes++
		return
	}
	fails++
	fmt.Printf("FAIL: "+format+"\n", a...)
}

// ---------- server process ----------

type srv struct {
	cmd   *exec.Cmd
	base  string
	log   *os.File
	port  int
	dir   string
	extra []string
}

func freePort() int {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func startServer(dir string, port int, extraEnv []string, extraArgs ...string) *srv {
	home := filepath.Join(dir, "home")
	os.MkdirAll(home, 0o700)
	os.MkdirAll(filepath.Join(home, "AppData", "Roaming"), 0o700)
	logf, _ := os.OpenFile(filepath.Join(dir, "server.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	args := append([]string{"server", "--data-dir", filepath.Join(dir, "data"), "--key-file", filepath.Join(dir, "master.key"),
		"--port", strconv.Itoa(port), "--config", filepath.Join(dir, "envpin-server.yaml")}, extraArgs...)
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home, "APPDATA="+filepath.Join(home, "AppData", "Roaming"),
		"ENVPIN_CONFIG="+filepath.Join(dir, "envpin-server.yaml"))
	cmd.Env = append(cmd.Env, extraEnv...)
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		fmt.Println("cannot start server:", err)
		os.Exit(2)
	}
	s := &srv{cmd: cmd, base: fmt.Sprintf("http://127.0.0.1:%d", port), log: logf, port: port, dir: dir}
	for i := 0; i < 100; i++ {
		resp, err := http.Get(s.base + "/api/v1/health")
		if err == nil {
			resp.Body.Close()
			return s
		}
		time.Sleep(100 * time.Millisecond)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "server.log"))
	fmt.Println("server did not come up:\n", string(b))
	cmd.Process.Kill()
	os.Exit(2)
	return nil
}

func (s *srv) stop() {
	s.cmd.Process.Kill()
	s.cmd.Wait()
	s.log.Close()
	time.Sleep(300 * time.Millisecond)
}

// ---------- http helpers ----------

var everyAuditBody [][]byte // every /audit response body, for the leak scan

type actor struct {
	name   string // expected user name
	label  string // expected token label
	token  string
	client *http.Client // session actors
	csrf   string
}

func (s *srv) do(a *actor, method, path string, body any, hdr ...string) (int, []byte) {
	var rd io.Reader
	if body != nil {
		switch b := body.(type) {
		case []byte:
			rd = bytes.NewReader(b)
		default:
			j, _ := json.Marshal(body)
			rd = bytes.NewReader(j)
		}
	}
	req, _ := http.NewRequest(method, s.base+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c := http.DefaultClient
	if a != nil {
		if a.token != "" {
			req.Header.Set("Authorization", "Bearer "+a.token)
		}
		if a.client != nil {
			c = a.client
			if method != "GET" {
				req.Header.Set("X-CSRF-Token", a.csrf)
			}
		}
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := c.Do(req)
	if err != nil {
		fmt.Println("request error:", err)
		os.Exit(2)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if strings.HasPrefix(path, "/api/v1/audit") {
		everyAuditBody = append(everyAuditBody, b)
	}
	return resp.StatusCode, b
}

// ---------- expected events ----------

type exp struct {
	User, Label, Action, WS, Key, Result string
	HasToken                             bool
}

var expected []exp

func (s *srv) act(a *actor, wantStatus int, method, path string, body any, e *exp, hdr ...string) []byte {
	st, b := s.do(a, method, path, body, hdr...)
	if wantStatus != 0 {
		check(st == wantStatus, "%s %s as %s: status %d want %d: %s", method, path, a.name+"/"+a.label, st, wantStatus, trunc(b))
	}
	if e != nil {
		e.User, e.Label = a.name, a.label
		e.HasToken = a.token != ""
		expected = append(expected, *e)
	}
	return b
}

func trunc(b []byte) string {
	if len(b) > 200 {
		return string(b[:200]) + "..."
	}
	return string(b)
}

// ---------- secrets planted ----------

var secretValues = []string{
	"S3cr3t-DB\"quoted$HOME`tick`'single'\\back\nline2-ünï-日本",
	"API-VALUE-aaaaaaaa-1111",
	"PROD-VALUE-bbbbbbbb-2222",
	"ALICE-NOTE-VALUE-cccc-3333",
	"WEB-VALUE-dddd-4444",
	"MCP-NOTE-eeee-5555",
	"TMPWS-VALUE-ffff-6666",
}

var passwords = []string{"PwAlice-Sup3r!x-QA17", "PwBob-Sup3r!x-QA17", "WrongPw-Leak-Canary-7777!", "MalloryPw-Canary-8888!"}

func decodeJSON[T any](b []byte) T {
	var v T
	json.Unmarshal(b, &v)
	return v
}

var allPlainTokens []string

func main() {
	bin, scratch = os.Args[1], os.Args[2]
	os.MkdirAll(scratch, 0o700)
	mainRun()
	fmt.Printf("\nRESULT: %d checks passed, %d failed\n", passes, fails)
	if fails > 0 {
		os.Exit(1)
	}
}

func mainRun() {
	dir := filepath.Join(scratch, "srv1")
	os.MkdirAll(dir, 0o700)
	port := freePort()
	s := startServer(dir, port, []string{"ENVPIN_MCP_ENABLED=true"})
	credB, err := os.ReadFile(filepath.Join(dir, "data", "admin-token.txt"))
	if err != nil {
		fmt.Println("no admin-token.txt:", err)
		os.Exit(2)
	}
	var adminTok, adminPw string
	for _, l := range strings.Split(string(credB), "\n") {
		if v, ok := strings.CutPrefix(l, "admin_token="); ok {
			adminTok = v
		}
		if v, ok := strings.CutPrefix(l, "web_password="); ok {
			adminPw = v
		}
	}
	allPlainTokens = append(allPlainTokens, adminTok)
	passwords = append(passwords, adminPw)
	A := &actor{name: "admin", label: "admin (first run)", token: adminTok}

	// ----- setup (admin)
	s.act(A, 201, "POST", "/api/v1/workspaces", wire.CreateWorkspace{Name: "dev"}, &exp{Action: "workspace.create", WS: "dev", Result: "ok"})
	s.act(A, 201, "POST", "/api/v1/workspaces", wire.CreateWorkspace{Name: "prod"}, &exp{Action: "workspace.create", WS: "prod", Result: "ok"})
	s.act(A, 201, "POST", "/api/v1/workspaces", wire.CreateWorkspace{Name: "tmpws"}, &exp{Action: "workspace.create", WS: "tmpws", Result: "ok"})
	ids := map[string]string{}
	for _, u := range []struct{ n, pw string }{{"alice", passwords[0]}, {"bob", passwords[1]}, {"agentbot", ""}} {
		b := s.act(A, 201, "POST", "/api/v1/users", wire.CreateUser{Name: u.n, Password: u.pw}, &exp{Action: "user.create", Result: "ok"})
		ids[u.n] = decodeJSON[wire.User](b).ID
	}
	grant := func(u, ws, acc string) {
		s.act(A, 0, "POST", "/api/v1/users/"+ids[u]+"/grants", wire.Grant{Workspace: ws, Access: acc}, &exp{Action: "grant", WS: ws, Result: "ok"})
	}
	grant("alice", "dev", "read-write")
	grant("bob", "prod", "read")
	grant("agentbot", "dev", "read-write")
	put := func(a *actor, ws, key, val string, want int, e *exp) {
		s.act(a, want, "PUT", "/api/v1/workspaces/"+ws+"/items/"+url.PathEscape(key), wire.PutItem{Value: val}, e)
	}
	put(A, "dev", "DB_PASS", secretValues[0], 201, &exp{Action: "write", WS: "dev", Key: "DB_PASS", Result: "ok"})
	put(A, "dev", "API_KEY", secretValues[1], 201, &exp{Action: "write", WS: "dev", Key: "API_KEY", Result: "ok"})
	put(A, "prod", "PROD_TOKEN", secretValues[2], 201, &exp{Action: "write", WS: "prod", Key: "PROD_TOKEN", Result: "ok"})

	mk := func(user string, req wire.CreateToken) *actor {
		req.User = user
		d := "token=%s user=" + user
		_ = d
		b := s.act(A, 201, "POST", "/api/v1/tokens", req, &exp{Action: "token.create", Result: "ok"})
		ct := decodeJSON[wire.CreatedToken](b)
		allPlainTokens = append(allPlainTokens, ct.Plain)
		return &actor{name: user, label: req.Label, token: ct.Plain}
	}
	_ = mk
	var tokIDs = map[string]string{}
	mkT := func(user string, req wire.CreateToken) *actor {
		req.User = user
		b := s.act(A, 201, "POST", "/api/v1/tokens", req, &exp{Action: "token.create", Result: "ok"})
		ct := decodeJSON[wire.CreatedToken](b)
		allPlainTokens = append(allPlainTokens, ct.Plain)
		tokIDs[req.Label] = ct.ID
		return &actor{name: user, label: req.Label, token: ct.Plain}
	}
	alice := mkT("alice", wire.CreateToken{Label: "alice-laptop", TTL: "0"})
	bob := mkT("bob", wire.CreateToken{Label: "bob-cli", TTL: "0"})
	runner := mkT("agentbot", wire.CreateToken{Label: "ci-runner", RunOnly: true, Workspaces: []string{"dev"}, TTL: "0"})
	adminRO := mkT("admin", wire.CreateToken{Label: "admin-ro", ReadOnly: true, TTL: "0"})
	adminDev := mkT("admin", wire.CreateToken{Label: "admin-dev", Workspaces: []string{"dev"}, TTL: "0"})
	mcpTok := mkT("alice", wire.CreateToken{Label: "alice-mcp", TTL: "0"})
	_ = mcpTok

	// ----- alice (user, read-write dev)
	ws := func(w, k string) string { return "/api/v1/workspaces/" + w + "/items/" + k }
	s.act(alice, 200, "GET", "/api/v1/workspaces/dev/items", nil, &exp{Action: "read", WS: "dev", Result: "ok"})
	s.act(alice, 200, "GET", ws("dev", "DB_PASS"), nil, &exp{Action: "read", WS: "dev", Key: "DB_PASS", Result: "ok"})
	b := s.act(alice, 200, "GET", ws("dev", "DB_PASS")+"?reveal=true", nil, &exp{Action: "reveal", WS: "dev", Key: "DB_PASS", Result: "ok"})
	check(decodeJSON[wire.Item](b).Value == secretValues[0], "reveal returned wrong value")
	put(alice, "dev", "ALICE_NOTE", secretValues[3], 201, &exp{Action: "write", WS: "dev", Key: "ALICE_NOTE", Result: "ok"})
	s.act(alice, 204, "DELETE", ws("dev", "ALICE_NOTE"), nil, &exp{Action: "delete", WS: "dev", Key: "ALICE_NOTE", Result: "ok"})
	s.act(alice, 404, "GET", ws("prod", "PROD_TOKEN"), nil, &exp{Action: "read", WS: "prod", Key: "PROD_TOKEN", Result: "denied"})
	put(alice, "prod", "X", "nope-xx", 404, &exp{Action: "write", WS: "prod", Key: "X", Result: "denied"})
	s.act(alice, 404, "GET", ws("dev", "MISSING"), nil, &exp{Action: "read", WS: "dev", Key: "MISSING", Result: "error"})
	s.act(A, 404, "GET", ws("nowhere", "K"), nil, &exp{Action: "read", WS: "nowhere", Key: "K", Result: "error"})
	// alice cannot read audit
	s.act(alice, 403, "GET", "/api/v1/audit", nil, &exp{Action: "audit", Result: "denied"})

	// ----- run-only agent
	s.act(runner, 403, "GET", ws("dev", "DB_PASS"), nil, &exp{Action: "read", WS: "dev", Key: "DB_PASS", Result: "denied"})
	s.act(runner, 403, "GET", ws("dev", "DB_PASS")+"?reveal=true", nil, &exp{Action: "reveal", WS: "dev", Key: "DB_PASS", Result: "denied"}) // BUG-1: server logs action=read
	s.act(runner, 200, "POST", "/api/v1/env", wire.EnvRequest{Workspace: "dev", Shell: "json", Purpose: "run"}, &exp{Action: "env.run", WS: "dev", Result: "ok"})
	s.act(runner, 403, "POST", "/api/v1/env", wire.EnvRequest{Workspace: "dev", Shell: "bash", Purpose: "load"}, &exp{Action: "env.load", WS: "dev", Result: "denied"})
	s.act(runner, 403, "GET", "/api/v1/audit", nil, &exp{Action: "audit", Result: "denied"})
	put(runner, "dev", "Q", "nope-yy", 403, &exp{Action: "write", WS: "dev", Key: "Q", Result: "denied"})

	// ----- bob (read prod)
	s.act(bob, 200, "GET", ws("prod", "PROD_TOKEN")+"?reveal=true", nil, &exp{Action: "reveal", WS: "prod", Key: "PROD_TOKEN", Result: "ok"})
	put(bob, "prod", "Y", "nope-zz", 403, &exp{Action: "write", WS: "prod", Key: "Y", Result: "denied"})
	s.act(bob, 403, "GET", "/api/v1/audit?user=bob", nil, &exp{Action: "audit", Result: "denied"})

	// ----- narrowed admins
	put(adminRO, "dev", "Z", "nope-ww", 403, &exp{Action: "write", WS: "dev", Key: "Z", Result: "denied"})
	s.act(adminRO, 403, "GET", "/api/v1/audit", nil, &exp{Action: "audit", Result: "denied"})
	s.act(adminDev, 403, "GET", "/api/v1/audit", nil, &exp{Action: "audit", Result: "denied"})
	// bad token: 401, no principal
	st, _ := s.do(&actor{token: "epk_bogus"}, "GET", "/api/v1/audit", nil)
	check(st == 401, "bogus token on /audit: %d", st)
	st, _ = s.do(nil, "GET", "/api/v1/audit", nil)
	check(st == 401, "no auth on /audit: %d", st)

	// ----- web logins
	webLogin := func(user, pw string, want int, e *exp) *actor {
		jar, _ := cookiejar.New(nil)
		c := &http.Client{Jar: jar}
		a := &actor{name: user, label: "web-session", client: c}
		st, b := s.do(a, "POST", "/api/v1/auth/login", wire.Login{Username: user, Password: pw})
		check(st == want, "login %s: %d want %d %s", user, st, want, trunc(b))
		if want == 200 {
			a.csrf = decodeJSON[wire.SessionInfo](b).CSRFToken
		}
		if e != nil {
			e.User = user
			e.Label = ""
			expected = append(expected, *e)
		}
		return a
	}
	_ = webLogin
	// login ok event: user, label "web-session"? (principal without Token -> label web-session, token id empty)
	webOK := func(user, pw string) *actor {
		a := webLogin(user, pw, 200, nil)
		expected = append(expected, exp{User: user, Label: "web-session", Action: "login", Result: "ok"})
		return a
	}
	webDeny := func(user, pw string) {
		webLogin(user, pw, 401, nil)
		if user == "mallory" {
			user = "(unknown user)" // T17 fix: attempted name of an unknown user is never stored
		}
		expected = append(expected, exp{User: user, Label: "", Action: "login", Result: "denied"})
	}
	webA := webOK("alice", passwords[0])
	webDeny("alice", passwords[2])
	webDeny("mallory", passwords[3])
	put(webA, "dev", "WEBKEY", secretValues[4], 201, &exp{Action: "write", WS: "dev", Key: "WEBKEY", Result: "ok"})
	// webA exp.HasToken false:
	expected[len(expected)-1].HasToken = false
	s.act(webA, 200, "GET", ws("dev", "WEBKEY")+"?reveal=true", nil, &exp{Action: "reveal", WS: "dev", Key: "WEBKEY", Result: "ok"})
	expected[len(expected)-1].HasToken = false
	s.act(webA, 403, "GET", "/api/v1/audit", nil, &exp{Action: "audit", Result: "denied"})
	expected[len(expected)-1].HasToken = false
	s.act(webA, 204, "POST", "/api/v1/auth/logout", nil, &exp{Action: "logout", Result: "ok"})
	expected[len(expected)-1].HasToken = false
	// admin web session: can query audit
	webAdm := webOK("admin", adminPw)
	st, b = s.do(webAdm, "GET", "/api/v1/audit?limit=1", nil)
	check(st == 200, "admin web session audit query: %d", st)
	s.act(webAdm, 204, "POST", "/api/v1/auth/logout", nil, &exp{Action: "logout", Result: "ok"})
	expected[len(expected)-1].HasToken = false
	// CSRF-less write by session: 403 and (probably) not audited since unauthenticated
	st, _ = s.do(&actor{name: "x", client: webA.client, csrf: "wrong"}, "POST", "/api/v1/auth/logout", nil)

	// ----- MCP
	mcp := func(a *actor, id int, tool string, args map[string]any, e *exp) {
		body := map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}}
		s.act(a, 0, "POST", "/mcp", body, e)
	}
	s.do(alice2(mcpTok), "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-03-26"}})
	mcp(mcpTok, 2, "list_workspaces", map[string]any{}, &exp{Action: "mcp.list_workspaces", Result: "ok"})
	mcp(mcpTok, 3, "get_secret", map[string]any{"workspace": "dev", "key": "DB_PASS"}, &exp{Action: "mcp.get_secret", WS: "dev", Key: "DB_PASS", Result: "ok"})
	mcp(runner, 4, "get_secret", map[string]any{"workspace": "dev", "key": "DB_PASS"}, &exp{Action: "mcp.get_secret", WS: "dev", Key: "DB_PASS", Result: "denied"})
	mcp(mcpTok, 5, "get_secret", map[string]any{"workspace": "prod", "key": "PROD_TOKEN"}, &exp{Action: "mcp.get_secret", WS: "prod", Key: "PROD_TOKEN", Result: "denied"})

	// ----- admin management events
	s.act(A, 200, "PUT", "/api/v1/settings", wire.Settings{UIIdleTimeout: "20m", ClipboardClear: "30s"}, &exp{Action: "settings", Result: "ok"})
	put(A, "tmpws", "TMPKEY", secretValues[6], 201, &exp{Action: "write", WS: "tmpws", Key: "TMPKEY", Result: "ok"})
	s.act(A, 200, "GET", ws("tmpws", "TMPKEY")+"/versions", nil, &exp{Action: "history", WS: "tmpws", Key: "TMPKEY", Result: "ok"})
	s.act(A, 200, "POST", ws("tmpws", "TMPKEY")+"/rollback", wire.Rollback{Version: 1}, &exp{Action: "rollback", WS: "tmpws", Key: "TMPKEY", Result: "ok"})
	s.act(A, 200, "POST", "/api/v1/env", wire.EnvRequest{Workspace: "tmpws", Shell: "bash"}, &exp{Action: "env.load", WS: "tmpws", Result: "ok"})
	s.act(A, 409, "DELETE", "/api/v1/workspaces/tmpws", nil, &exp{Action: "workspace.delete", WS: "tmpws", Result: "error"})
	s.act(A, 204, "DELETE", "/api/v1/workspaces/tmpws?force=true", nil, &exp{Action: "workspace.delete", WS: "tmpws", Result: "ok"})
	s.act(A, 204, "DELETE", "/api/v1/tokens/"+tokIDs["bob-cli"], nil, &exp{Action: "token.revoke", Result: "ok"})
	// revoked token now 401
	st, _ = s.do(bob, "GET", "/api/v1/workspaces", nil)
	check(st == 401, "revoked token still works: %d", st)
	s.act(A, 0, "POST", "/api/v1/users/"+ids["bob"]+"/password", wire.SetPassword{Password: "NewPwBob-QA17-xx!"}, &exp{Action: "user.password", Result: "ok"})
	passwords = append(passwords, "NewPwBob-QA17-xx!")
	s.act(A, 0, "DELETE", "/api/v1/users/"+ids["agentbot"]+"/grants/dev", nil, &exp{Action: "revoke", WS: "dev", Result: "ok"})
	s.act(A, 0, "POST", "/api/v1/backup", wire.Backup{Passphrase: "backup-pass-phrase-QA17"}, &exp{Action: "backup", Result: "ok"})
	passwords = append(passwords, "backup-pass-phrase-QA17")

	// ----- compare entire log
	time.Sleep(200 * time.Millisecond)
	st, b = s.do(A, "GET", "/api/v1/audit?limit=1000", nil)
	check(st == 200, "audit full query status %d", st)
	full := decodeJSON[wire.AuditList](b)
	check(full.Count == len(full.Events), "count %d != len %d", full.Count, len(full.Events))
	// Server-side events not in `expected`: none expected except first-run bootstrap (none) -> compare exactly.
	got := append([]wire.AuditEvent(nil), full.Events...)
	for i, j := 0, len(got)-1; i < j; i, j = i+1, j-1 {
		got[i], got[j] = got[j], got[i]
	}
	check(len(got) == len(expected), "event count: got %d expected %d", len(got), len(expected))
	for i := 0; i < len(got) && i < len(expected); i++ {
		g, e := got[i], expected[i]
		okv := g.User == e.User && g.Action == e.Action && g.Workspace == e.WS && g.Key == e.Key && g.Result == e.Result
		if e.Label != "" || e.HasToken {
			okv = okv && g.TokenLabel == e.Label
		}
		if e.HasToken {
			okv = okv && g.TokenID != ""
		}
		check(okv, "event %d mismatch:\n   got  %+v\n   want %+v", i, g, e)
		check(g.IP == "127.0.0.1", "event %d IP=%q", i, g.IP)
		check(!g.Time.IsZero() && time.Since(g.Time) < time.Hour && g.Time.Location() == time.UTC || g.Time.UTC().Equal(g.Time), "event %d time %v", i, g.Time)
		check(g.ID != "", "event %d empty id", i)
		if i > 0 {
			check(!g.Time.Before(got[i-1].Time), "event %d out of time order", i)
		}
		if e.HasToken && e.Action != "login" {
			// token ID must correspond to the label
			if id, ok := tokIDs[e.Label]; ok {
				check(g.TokenID == id, "event %d token id %q want %q", i, g.TokenID, id)
			}
		}
		if e.Label == "web-session" {
			check(g.TokenID == "", "web session event %d has token id %q", i, g.TokenID)
		}
	}
	for _, e := range got {
		_ = e
	}
	// print log for the report
	for i, g := range got {
		fmt.Printf("  #%02d %s user=%-8s tok=%-16s id=%-6s ws=%-7s key=%-10s %-18s %-6s %s\n", i, g.Time.Format("15:04:05.000"), g.User, g.TokenLabel, short(g.TokenID), g.Workspace, g.Key, g.Action, g.Result, g.Detail)
	}

	// ----- filter matrix (oracle computed locally over `got`)
	runFilters(s, A, got, tokIDs)

	// ----- hostile filter values
	hostile(s, A, got)

	// ----- unauthenticated username handling (password typed into username box / huge usernames)
	loginAbuse(s, A)

	// ----- leak scan (server running): audit responses
	final := scanAudit(s, A)
	_ = final
	s.stop()

	// ----- leak scan on disk + logs
	leakScan(dir)

	// ----- retention
	retention(dir)
}

func alice2(a *actor) *actor { return a }

func short(s string) string {
	if len(s) > 6 {
		return s[:6]
	}
	return s
}

// ---------- filter oracle ----------

type q struct {
	name  string
	query string
	f     func(e wire.AuditEvent) bool
	limit int
	want  int // expected HTTP status (0 = 200)
}

func match(e wire.AuditEvent, user, token, ws, key, action, result string, since, until time.Time) bool {
	if !since.IsZero() && e.Time.Before(since) {
		return false
	}
	if !until.IsZero() && e.Time.After(until) {
		return false
	}
	if user != "" && e.User != user {
		return false
	}
	if token != "" && e.TokenID != token && e.TokenLabel != token {
		return false
	}
	if ws != "" && e.Workspace != ws {
		return false
	}
	if key != "" && e.Key != key {
		return false
	}
	if action != "" {
		if p, ok := strings.CutSuffix(action, "*"); ok {
			if !strings.HasPrefix(e.Action, p) {
				return false
			}
		} else if e.Action != action {
			return false
		}
	}
	if result != "" && e.Result != result {
		return false
	}
	return true
}

func runFilters(s *srv, A *actor, all []wire.AuditEvent, tokIDs map[string]string) {
	newest := make([]wire.AuditEvent, len(all)) // newest first
	for i, e := range all {
		newest[len(all)-1-i] = e
	}
	type p struct{ user, token, ws, key, action, result, since, until, limit string }
	pt := func(v string) time.Time {
		if v == "" {
			return time.Time{}
		}
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
			return t.UTC()
		}
		t, _ := time.Parse("2006-01-02", v)
		return t
	}
	mid := all[len(all)/2]
	midT := mid.Time.UTC().Format(time.RFC3339Nano)
	midMinus := mid.Time.Add(-time.Nanosecond).UTC().Format(time.RFC3339Nano)
	midPlus := mid.Time.Add(time.Nanosecond).UTC().Format(time.RFC3339Nano)
	today := time.Now().UTC().Format("2006-01-02")
	tomorrow := time.Now().UTC().Add(24 * time.Hour).Format("2006-01-02")
	yesterday := time.Now().UTC().Add(-24 * time.Hour).Format("2006-01-02")
	cases := []p{
		{}, {user: "alice"}, {user: "admin"}, {user: "bob"}, {user: "agentbot"}, {user: "mallory"}, {user: "nobody"},
		{token: "alice-laptop"}, {token: tokIDs["alice-laptop"]}, {token: "ci-runner"}, {token: tokIDs["ci-runner"]},
		{token: "web-session"}, {token: "admin (first run)"}, {token: "admin-ro"}, {token: "admin-dev"}, {token: "alice-mcp"}, {token: "nope"},
		{ws: "dev"}, {ws: "prod"}, {ws: "tmpws"}, {ws: "nowhere"}, {ws: "DEV"},
		{key: "DB_PASS"}, {key: "PROD_TOKEN"}, {key: "db_pass"}, {key: "MISSING"},
		{action: "read"}, {action: "reveal"}, {action: "write"}, {action: "delete"}, {action: "login"}, {action: "logout"},
		{action: "token.create"}, {action: "token.revoke"}, {action: "token.*"}, {action: "mcp.*"}, {action: "env.*"}, {action: "user.*"},
		{action: "workspace.*"}, {action: "*"}, {action: "re*"}, {action: "rea*"}, {action: "read*"}, {action: "mcp.get_secret"}, {action: "mcp"}, {action: "mcp."}, {action: "mcp.*", result: "denied"},
		{result: "ok"}, {result: "denied"}, {result: "error"},
		{user: "alice", result: "denied"}, {user: "alice", ws: "prod"}, {user: "alice", token: "alice-laptop", action: "read*"},
		{user: "admin", action: "token.*", result: "ok"}, {ws: "dev", key: "DB_PASS", action: "reveal"}, {ws: "dev", key: "DB_PASS", result: "denied"},
		{user: "alice", token: "ci-runner"}, // contradictory -> empty
		{token: "web-session", action: "write"}, {action: "audit"}, {action: "audit", result: "denied"}, {action: "audit", user: "bob"},
		{since: midT}, {until: midT}, {since: midT, until: midT}, {since: midPlus}, {until: midMinus}, {since: midMinus, until: midPlus},
		{since: today}, {until: today}, {since: tomorrow}, {until: yesterday}, {since: yesterday, until: tomorrow}, {since: today, until: today},
		{since: midT, user: "alice"}, {until: midT, result: "denied"}, {since: midT, until: midPlus, action: "*"},
		{limit: "1"}, {limit: "3"}, {limit: "5", user: "alice"}, {limit: "1000"}, {limit: "5000"}, {limit: "200"}, {limit: "2", result: "denied"},
		{limit: "1", since: midT}, {limit: "2", until: midT},
	}
	for _, c := range cases {
		qs := url.Values{}
		for k, v := range map[string]string{"user": c.user, "token": c.token, "workspace": c.ws, "key": c.key, "action": c.action, "result": c.result, "since": c.since, "until": c.until, "limit": c.limit} {
			if v != "" {
				qs.Set(k, v)
			}
		}
		st, b := s.do(A, "GET", "/api/v1/audit?"+qs.Encode(), nil)
		var want []wire.AuditEvent
		lim := 200
		if c.limit != "" {
			lim, _ = strconv.Atoi(c.limit)
			if lim > 1000 {
				lim = 1000
			}
		}
		// until as a bare date = end of day
		until := pt(c.until)
		if len(c.until) == 10 {
			until = until.Add(24*time.Hour - time.Nanosecond)
		}
		for _, e := range newest {
			if match(e, c.user, c.token, c.ws, c.key, c.action, c.result, pt(c.since), until) {
				want = append(want, e)
				if len(want) == lim {
					break
				}
			}
		}
		if !check2(st == 200, "filters %q: status %d: %s", qs.Encode(), st, trunc(b)) {
			continue
		}
		got := decodeJSON[wire.AuditList](b)
		okv := got.Count == len(want) && len(got.Events) == len(want)
		if okv {
			for i := range want {
				if got.Events[i].ID != want[i].ID {
					okv = false
				}
			}
		}
		check(okv, "filters %q: got %d events want %d", qs.Encode(), len(got.Events), len(want))
		if got.Events == nil || strings.Contains(string(b), `"events":null`) {
			check(false, "filters %q: events is null not []", qs.Encode())
		}
	}
	fmt.Printf("  filter matrix: %d queries\n", len(cases))
}

func check2(ok bool, format string, a ...any) bool { check(ok, format, a...); return ok }

func hostile(s *srv, A *actor, all []wire.AuditEvent) {
	// each must return 200 with an exact match (empty unless it equals a real value) or a clean 400; never 500/leak.
	t := func(name, raw string, wantStatus int, wantEvents int) {
		st, b := s.do(A, "GET", "/api/v1/audit?"+raw, nil)
		check(st == wantStatus, "hostile %s: status %d want %d: %s", name, st, wantStatus, trunc(b))
		if st == 200 && wantEvents >= 0 {
			l := decodeJSON[wire.AuditList](b)
			check(len(l.Events) == wantEvents, "hostile %s: %d events want %d", name, len(l.Events), wantEvents)
		}
		if st >= 400 {
			var eb wire.ErrorBody
			check(json.Unmarshal(b, &eb) == nil && eb.Error.Code != "", "hostile %s: error body not standard: %s", name, trunc(b))
		}
	}
	e := url.QueryEscape
	t("sql", "user="+e("' OR '1'='1"), 200, 0)
	t("sql2", "user="+e("alice'; DROP TABLE audit;--"), 200, 0)
	t("regex", "user="+e(".*"), 200, 0)
	t("regex2", "key="+e("^DB_.*$"), 200, 0)
	t("percent", "user="+e("%"), 200, 0)
	t("underscore", "key="+e("DB_PAS_"), 200, 0)
	t("unicode", "user="+e("日本語"), 200, 0)
	t("unicode-key", "key="+e("ключ🔑"), 200, 0)
	t("nul", "user=alice%00", 200, 0)
	t("crlf", "user="+e("alice\r\nX-Evil: 1"), 200, 0)
	t("long256", "user="+strings.Repeat("a", 256), 200, 0)
	t("long257", "user="+strings.Repeat("a", 257), 400, -1)
	t("long-huge", "key="+strings.Repeat("b", 100000), 400, -1)
	t("bad-utf8", "user=%ff%fe", 400, -1)
	t("star-mid", "action="+e("re*d"), 400, -1)
	t("star-start", "action="+e("*read"), 400, -1)
	t("star-double", "action="+e("read**"), 400, -1)
	t("star-only", "action=*", 200, len(all)) // all (<200)
	t("star-in-user", "user="+e("al*"), 200, 0)
	t("star-in-key", "key="+e("DB*"), 200, 0)
	t("star-in-token", "token="+e("alice*"), 200, 0)
	t("result-upper", "result=OK", 400, -1)
	t("result-bogus", "result="+e("ok' OR 1=1"), 400, -1)
	t("since-garbage", "since=yesterday", 400, -1)
	t("since-sql", "since="+e("2026-01-01' OR 1=1"), 400, -1)
	t("until-garbage", "until=%00", 400, -1)
	t("until<since", "since=2026-05-02&until=2026-05-01", 400, -1)
	t("date-bad", "since=2026-13-45", 400, -1)
	t("date-slash", "since=2026/01/01", 400, -1)
	t("limit-0", "limit=0", 400, -1)
	t("limit-neg", "limit=-5", 400, -1)
	t("limit-abc", "limit=abc", 400, -1)
	t("limit-float", "limit=1.5", 400, -1)
	t("limit-huge", "limit=99999999999999999999", 400, -1)
	t("limit-space", "limit=%201", 400, -1)
	t("unknown-param", "foo=bar&user=zzz", 200, 0)
	t("dup-param", "user=alice&user=bob", 200, -1)
	t("empty-values", "user=&token=&workspace=&key=&action=&result=&since=&until=&limit=", 200, len(all))
	t("rfc3339-offset", "since="+e("2020-01-01T00:00:00+02:00"), 200, len(all))
	t("rfc3339-future-offset", "since="+e("2999-01-01T00:00:00-05:00"), 200, 0)
	t("rfc3339-plus-unescaped", "since=2020-01-01T00:00:00+02:00", 400, -1) // '+' decodes to space: documented client concern
	t("year-0001", "since=0001-01-01", 200, len(all))
	t("year-9999", "until=9999-12-31", 200, len(all))
	t("year-9999-since", "since=9999-12-31", 200, 0)
	t("pre-epoch", "since=1900-01-01&until=1901-01-01", 200, 0)
	t("pre-epoch-until", "until=1960-01-01", 200, 0)
	t("far-future-until-rfc", "until="+e("9999-12-31T23:59:59Z"), 200, len(all))
	t("far-future-until-big", "until="+e("9999-12-31"), 200, len(all))
	t("until-2300", "until=2300-01-01", 200, len(all))
	t("until-2262-12-31", "until=2262-12-31", 200, len(all))
	t("since-2300", "since=2300-01-01", 200, 0)
	t("since-3000", "since=3000-01-01", 200, 0)
	t("since-3000-rfc", "since="+e("3000-01-01T00:00:00Z"), 200, 0)
	t("since-2262-04-12", "since=2262-04-12", 200, 0)
	t("since-2262-04-11", "since=2262-04-11", 200, 0)
	// header / method abuse
	st, _ := s.do(A, "POST", "/api/v1/audit", map[string]string{})
	check(st == 405, "POST /audit status %d want 405", st)
	st, _ = s.do(A, "DELETE", "/api/v1/audit", nil)
	check(st == 405, "DELETE /audit status %d want 405", st)
	st, _ = s.do(A, "PUT", "/api/v1/audit", nil)
	check(st == 405, "PUT /audit status %d want 405", st)
}

func loginAbuse(s *srv, A *actor) {
	canary := "PasswordTypedInUserBox-Canary-9999!"
	passwords = append(passwords, canary)
	s.do(nil, "POST", "/api/v1/auth/login", wire.Login{Username: canary, Password: "x"})
	huge := strings.Repeat("U", 60000)
	st, _ := s.do(nil, "POST", "/api/v1/auth/login", wire.Login{Username: huge, Password: "x"})
	fmt.Printf("  huge username login status: %d\n", st)
	// known user with a very long / invalid-UTF-8 name variants: only existing names may be stored
	s.do(nil, "POST", "/api/v1/auth/login", map[string]string{"username": "alice" + strings.Repeat("z", 500), "password": "x"})
	s.do(nil, "POST", "/api/v1/auth/login", []byte("{\"username\":\"bad\\udc00\xff\xfeutf\",\"password\":\"x\"}"))
	// flood until rate limited
	for i := 0; i < 30; i++ {
		s.do(nil, "POST", "/api/v1/auth/login", wire.Login{Username: huge, Password: "x"})
	}
	fmt.Println("  waiting 65s for the failed-auth limiter (same IP) to reset...")
	time.Sleep(65 * time.Second)
	// a user may not be named like the placeholder
	st, _ = s.do(A, "POST", "/api/v1/users", wire.CreateUser{Name: "(unknown user)"})
	check(st == 400, "creating user named \"(unknown user)\" should be refused, got %d", st)
	st, b := s.do(A, "GET", "/api/v1/audit?action=login&result=denied&limit=1000", nil)
	l := decodeJSON[wire.AuditList](b)
	maxRunes, sawCanary, unknown, rl := 0, false, 0, 0
	badUTF := false
	for _, e := range l.Events {
		if n := len([]rune(e.User)); n > maxRunes {
			maxRunes = n
		}
		if strings.Contains(e.User, "Canary") {
			sawCanary = true
		}
		if e.User == "(unknown user)" {
			unknown++
		}
		if e.Detail == "rate_limited" {
			rl++
		}
		if !utf8valid(e.User) || !utf8valid(e.Detail) {
			badUTF = true
		}
		if e.User != "alice" && e.User != "(unknown user)" && !(e.User == "admin") {
			check(false, "unexpected user stored on failed login: %q", firstLine(e.User)[:min(len(e.User), 40)])
		}
	}
	fmt.Printf("  denied login events=%d (status %d), unknown-user events=%d, rate_limited events=%d, longest user=%d runes, response bytes=%d\n", len(l.Events), st, unknown, rl, maxRunes, len(b))
	check(maxRunes <= 128, "user field of %d runes stored", maxRunes)
	check(!sawCanary, "password-like username stored verbatim")
	check(unknown >= 3, "unknown-user failed logins not recorded as (unknown user): %d", unknown)
	check(rl >= 1, "no rate_limited login event recorded")
	check(!badUTF, "invalid UTF-8 in stored events")

	// long key (256 allowed by store) is clipped in audit; filter by the real key
	longKey := "K" + strings.Repeat("L", 250)
	s.do(A, "POST", "/api/v1/workspaces", wire.CreateWorkspace{Name: "lk"})
	s.do(A, "PUT", "/api/v1/workspaces/lk/items/"+longKey, wire.PutItem{Value: "lk-value-1"})
	_, b = s.do(A, "GET", "/api/v1/audit?workspace=lk&action=write", nil)
	l = decodeJSON[wire.AuditList](b)
	if len(l.Events) == 1 {
		k := l.Events[0].Key
		fmt.Printf("  251-char key stored in audit as %d runes (ends %q)\n", len([]rune(k)), k[len(k)-3:])
		_, b2 := s.do(A, "GET", "/api/v1/audit?workspace=lk&key="+url.QueryEscape(longKey), nil)
		fmt.Printf("  filter by the full 251-char key finds %d events (note: clipped keys cannot be matched exactly)\n", decodeJSON[wire.AuditList](b2).Count)
	} else {
		check(false, "long key write: %d events", len(l.Events))
	}
}

func utf8valid(s string) bool { return strings.ToValidUTF8(s, "") == s }

// ---------- leak scanning ----------

func scanAudit(s *srv, A *actor) int {
	st, b := s.do(A, "GET", "/api/v1/audit?limit=1000", nil)
	_ = st
	_ = b
	n := 0
	for _, body := range everyAuditBody {
		n++
		for _, v := range leakNeedles() {
			check(!bytes.Contains(body, []byte(v)) && !bytes.Contains(body, jsonEsc(v)), "LEAK: /audit response contains %q", firstLine(v))
		}
	}
	fmt.Printf("  scanned %d /audit responses for %d needles\n", n, len(leakNeedles()))
	return n
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func jsonEsc(v string) []byte {
	b, _ := json.Marshal(v)
	return b[1 : len(b)-1]
}

func leakNeedles() []string {
	var n []string
	n = append(n, secretValues...)
	n = append(n, passwords...)
	n = append(n, allPlainTokens...)
	return n
}

func leakScan(dir string) {
	needles := leakNeedles()
	// 1) server log
	logb, _ := os.ReadFile(filepath.Join(dir, "server.log"))
	for _, v := range needles {
		check(!bytes.Contains(logb, []byte(v)) && !bytes.Contains(logb, jsonEsc(v)), "LEAK: server.log contains %q", firstLine(v))
	}
	fmt.Printf("  server.log: %d bytes scanned\n", len(logb))
	// 2) every file under data dir (except the first-run credentials file, which intentionally holds the admin token/password)
	var files int
	filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || filepath.Base(path) == "server.log" || filepath.Base(path) == "admin-token.txt" {
			return nil
		}
		if strings.Contains(path, string(filepath.Separator)+"home"+string(filepath.Separator)) {
			return nil
		}
		b, _ := os.ReadFile(path)
		files++
		for _, v := range needles {
			check(!bytes.Contains(b, []byte(v)) && !bytes.Contains(b, jsonEsc(v)), "LEAK: %s contains %q", filepath.Base(path), firstLine(v))
		}
		if strings.HasSuffix(path, ".db") {
			// audit details must not be readable: strings that exist only in the audit log
			for _, f := range []string{"mallory", "web-session", "invalid credentials", "status=403", "run-only tokens cannot", "token.create", "mcp.get_secret", "env.run", "alice-laptop", "ci-runner", "\"action\"", "\"result\"", "127.0.0.1", "reveal", "token.revoke", "workspace.create", "denied"} {
				if bytes.Contains(b, []byte(f)) {
					// token labels may legitimately live in the (clear) tokens bucket; report as info, fail for audit-only words
					switch f {
					case "alice-laptop", "ci-runner":
						fmt.Printf("  note: %q found in raw db (tokens bucket metadata, not necessarily audit)\n", f)
					default:
						check(false, "RAW DB contains audit-only text %q in clear", f)
					}
				}
			}
		}
		return nil
	})
	fmt.Printf("  scanned %d on-disk files (data dir, key file, etc.)\n", files)
}

// ---------- retention ----------

func retention(srvDir string) {
	// Fresh server dir; seed old events through the store with the real key file, then start the real binary with
	// --audit-retention-days 1.
	dir := filepath.Join(scratch, "srv2")
	os.MkdirAll(dir, 0o700)
	port := freePort()
	s := startServer(dir, port, nil)
	s.stop()
	cfg := config.DefaultServer()
	cfg.Storage.DataDir = filepath.Join(dir, "data")
	cfg.Unlock.KeyFile = filepath.Join(dir, "master.key")
	st, err := store.Open(unlock.DBPath(&cfg))
	if err != nil {
		check(false, "retention: open store: %v", err)
		return
	}
	if err := unlock.Unlock(st, &cfg, unlock.Options{Warn: io.Discard}); err != nil {
		check(false, "retention: unlock: %v", err)
		st.Close()
		return
	}
	now := time.Now()
	ages := []struct {
		name string
		h    float64
	}{{"fresh-1h", 1}, {"12h", 12}, {"23h", 23}, {"25h", 25}, {"2d", 48}, {"30d", 720}, {"100d", 2400}, {"1y", 8760}}
	for _, a := range ages {
		check(st.AppendAudit(store.AuditEvent{Time: now.Add(-time.Duration(a.h * float64(time.Hour))), User: "ret", Action: "read", Key: a.name, Result: "ok", IP: "127.0.0.1"}) == nil, "seed %s", a.name)
	}
	st.Close()

	adminTok := ""
	cb, _ := os.ReadFile(filepath.Join(dir, "data", "admin-token.txt"))
	for _, l := range strings.Split(string(cb), "\n") {
		if v, ok := strings.CutPrefix(l, "admin_token="); ok {
			adminTok = v
		}
	}
	A := &actor{name: "admin", label: "admin (first run)", token: adminTok}
	s = startServer(dir, port, nil, "--audit-retention-days", "1")
	_, b := s.do(A, "GET", "/api/v1/audit?user=ret&limit=1000", nil)
	l := decodeJSON[wire.AuditList](b)
	var keys []string
	for _, e := range l.Events {
		keys = append(keys, e.Key)
	}
	sort.Strings(keys)
	fmt.Printf("  retention=1d: kept %v\n", keys)
	check(strings.Join(keys, ",") == "12h,23h,fresh-1h", "retention=1: kept %v, want [12h 23h fresh-1h]", keys)
	s.stop()

	// Re-seed with retention default 90d: keep 30d, drop 100d/1y. Env var form.
	st, _ = store.Open(unlock.DBPath(&cfg))
	unlock.Unlock(st, &cfg, unlock.Options{Warn: io.Discard})
	for _, a := range ages {
		st.AppendAudit(store.AuditEvent{Time: now.Add(-time.Duration(a.h * float64(time.Hour))), User: "ret2", Action: "read", Key: a.name, Result: "ok"})
	}
	st.Close()
	s = startServer(dir, port, nil) // default 90 days
	_, b = s.do(A, "GET", "/api/v1/audit?user=ret2&limit=1000", nil)
	l = decodeJSON[wire.AuditList](b)
	keys = nil
	for _, e := range l.Events {
		keys = append(keys, e.Key)
	}
	sort.Strings(keys)
	fmt.Printf("  retention=90d(default): kept %v\n", keys)
	check(strings.Join(keys, ",") == "12h,23h,25h,2d,30d,fresh-1h", "retention=90: kept %v", keys)
	s.stop()

	// env var form
	st, _ = store.Open(unlock.DBPath(&cfg))
	unlock.Unlock(st, &cfg, unlock.Options{Warn: io.Discard})
	for _, a := range ages {
		st.AppendAudit(store.AuditEvent{Time: now.Add(-time.Duration(a.h * float64(time.Hour))), User: "ret3", Action: "read", Key: a.name, Result: "ok"})
	}
	st.Close()
	s = startServer(dir, port, []string{"ENVPIN_AUDIT_RETENTION_DAYS=3"})
	_, b = s.do(A, "GET", "/api/v1/audit?user=ret3&limit=1000", nil)
	l = decodeJSON[wire.AuditList](b)
	keys = nil
	for _, e := range l.Events {
		keys = append(keys, e.Key)
	}
	sort.Strings(keys)
	fmt.Printf("  retention=3d(env): kept %v\n", keys)
	check(strings.Join(keys, ",") == "12h,23h,25h,2d,fresh-1h", "retention=3 env: kept %v", keys)
	s.stop()

	// invalid value refused
	cmd := exec.Command(bin, "server", "--data-dir", filepath.Join(dir, "data"), "--key-file", filepath.Join(dir, "master.key"), "--port", strconv.Itoa(port), "--config", filepath.Join(dir, "envpin-server.yaml"), "--audit-retention-days", "0")
	cmd.Env = append(os.Environ(), "HOME="+filepath.Join(dir, "home"), "USERPROFILE="+filepath.Join(dir, "home"), "APPDATA="+filepath.Join(dir, "home", "AppData", "Roaming"), "ENVPIN_CONFIG="+filepath.Join(dir, "envpin-server.yaml"))
	out, err := cmd.CombinedOutput()
	check(err != nil && strings.Contains(string(out), "retention"), "retention 0 should be refused: err=%v out=%s", err, trunc(out))
}
