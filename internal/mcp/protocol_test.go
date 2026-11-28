package mcp

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/auth"
)

func TestInitialize(t *testing.T) {
	e := newTestEnv(t)
	tests := []struct {
		name, client, want string
	}{
		{"newest", "2025-06-18", "2025-06-18"},
		{"middle", "2025-03-26", "2025-03-26"},
		{"oldest", "2024-11-05", "2024-11-05"},
		{"unknown future", "2099-01-01", "2025-06-18"},
		{"garbage", "banana", "2025-06-18"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp, _ := e.rpc("runonly", "initialize", map[string]any{
				"protocolVersion": tc.client,
				"capabilities":    map[string]any{},
				"clientInfo":      map[string]any{"name": "t", "version": "1"},
			})
			if resp.Error != nil {
				t.Fatalf("error: %+v", resp.Error)
			}
			var res struct {
				ProtocolVersion string         `json:"protocolVersion"`
				Capabilities    map[string]any `json:"capabilities"`
				ServerInfo      struct{ Name, Version string }
				Instructions    string
			}
			if err := json.Unmarshal(resp.Result, &res); err != nil {
				t.Fatal(err)
			}
			if res.ProtocolVersion != tc.want {
				t.Errorf("protocolVersion = %q, want %q", res.ProtocolVersion, tc.want)
			}
			if _, ok := res.Capabilities["tools"]; !ok || len(res.Capabilities) != 1 {
				t.Errorf("capabilities = %v, want only tools", res.Capabilities)
			}
			if res.ServerInfo.Name != "envpin" || res.ServerInfo.Version == "" {
				t.Errorf("serverInfo = %+v", res.ServerInfo)
			}
			if !strings.Contains(res.Instructions, "run_with_secrets") {
				t.Errorf("instructions = %q", res.Instructions)
			}
		})
	}
	// initialize without a protocol version is invalid params.
	resp, _ := e.rpc("rw", "initialize", map[string]any{})
	if resp.Error == nil || resp.Error.Code != codeInvalidParams {
		t.Fatalf("initialize without version: %+v", resp.Error)
	}
}

func TestPing(t *testing.T) {
	e := newTestEnv(t)
	resp, w := e.rpc("rw", "ping", nil)
	if resp.Error != nil || strings.TrimSpace(string(resp.Result)) != "{}" {
		t.Fatalf("ping = %s", w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q", ct)
	}
}

func TestToolsList(t *testing.T) {
	e := newTestEnv(t)
	resp, w := e.rpc("runonly", "tools/list", nil)
	if resp.Error != nil {
		t.Fatal(w.Body.String())
	}
	var res struct {
		Tools []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			InputSchema struct {
				Type       string                    `json:"type"`
				Required   []string                  `json:"required"`
				Properties map[string]map[string]any `json:"properties"`
			} `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(resp.Result, &res); err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"list_workspaces":  nil,
		"list_items":       {"workspace"},
		"run_with_secrets": {"command", "workspace"},
		"get_secret":       {"workspace", "key"},
		"read_note":        {"workspace", "title"},
	}
	if len(res.Tools) != len(want) {
		t.Fatalf("got %d tools: %s", len(res.Tools), w.Body.String())
	}
	for _, tool := range res.Tools {
		req, ok := want[tool.Name]
		if !ok {
			t.Errorf("unexpected tool %q", tool.Name)
			continue
		}
		if tool.InputSchema.Type != "object" || tool.InputSchema.Properties == nil || tool.Description == "" {
			t.Errorf("%s: incomplete definition %+v", tool.Name, tool)
		}
		if strings.Join(tool.InputSchema.Required, ",") != strings.Join(req, ",") {
			t.Errorf("%s: required = %v, want %v", tool.Name, tool.InputSchema.Required, req)
		}
	}
	run := string(resp.Result)
	if !strings.Contains(run, "PREFERRED") || !strings.Contains(run, "Prefer run_with_secrets") {
		t.Errorf("descriptions should steer agents to run_with_secrets")
	}
	for _, p := range []string{"command", "workspace", "tags", "cwd", "timeout_s"} {
		if !strings.Contains(run, `"`+p+`"`) {
			t.Errorf("run_with_secrets schema lacks %q", p)
		}
	}
}

func TestJSONRPCErrors(t *testing.T) {
	e := newTestEnv(t)
	tests := []struct {
		name   string
		body   any
		status int
		code   int
	}{
		{"parse error", `{"jsonrpc":"2.0","id":1,"method":`, 400, codeParse},
		{"not json", `hello`, 400, codeParse},
		{"empty body", ``, 400, codeParse},
		{"batch", `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, 400, codeInvalidRequest},
		{"wrong version", `{"jsonrpc":"1.0","id":1,"method":"ping"}`, 400, codeInvalidRequest},
		{"no version", `{"id":1,"method":"ping"}`, 400, codeInvalidRequest},
		{"no method", `{"jsonrpc":"2.0","id":1}`, 400, codeInvalidRequest},
		{"method not a string", `{"jsonrpc":"2.0","id":1,"method":5}`, 400, codeInvalidRequest},
		{"null id", `{"jsonrpc":"2.0","id":null,"method":"ping"}`, 400, codeInvalidRequest},
		{"object id", `{"jsonrpc":"2.0","id":{},"method":"ping"}`, 400, codeInvalidRequest},
		{"unknown method", map[string]any{"jsonrpc": "2.0", "id": 7, "method": "resources/list"}, 200, codeMethodNotFound},
		{"tools/call without name", map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": map[string]any{}}, 200, codeInvalidParams},
		{"tools/call params not an object", `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":[1]}`, 200, codeInvalidParams},
		{"unknown tool", map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": map[string]any{"name": "rm_rf"}}, 200, codeInvalidParams},
		{"arguments wrong type", map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": map[string]any{"name": "list_items", "arguments": map[string]any{"workspace": 5}}}, 200, codeInvalidParams},
		{"tags wrong type", map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": map[string]any{"name": "list_items", "arguments": map[string]any{"workspace": "dev", "tags": "backend"}}}, 200, codeInvalidParams},
		{"arguments not an object", `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"list_items","arguments":"x"}}`, 200, codeInvalidParams},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := e.rawPost(e.tokens["rw"], tc.body, nil)
			if w.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
			var resp rpcResp
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("body not JSON: %q", w.Body.String())
			}
			if resp.JSONRPC != "2.0" || resp.Error == nil || resp.Error.Code != tc.code || resp.Error.Message == "" || len(resp.Result) != 0 {
				t.Fatalf("response = %s, want error %d", w.Body.String(), tc.code)
			}
			if string(resp.ID) == "" {
				t.Fatalf("id missing: %s", w.Body.String())
			}
		})
	}
}

func TestResponseIDEchoed(t *testing.T) {
	e := newTestEnv(t)
	for _, id := range []string{`"abc-1"`, `42`, `0`} {
		w := e.rawPost(e.tokens["rw"], `{"jsonrpc":"2.0","id":`+id+`,"method":"ping"}`, nil)
		var resp rpcResp
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		if string(resp.ID) != id || resp.Error != nil {
			t.Errorf("id %s: got %s", id, w.Body.String())
		}
	}
}

func TestNotifications(t *testing.T) {
	e := newTestEnv(t)
	for _, body := range []string{
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":3}}`,
		`{"jsonrpc":"2.0","method":"some/unknown/notification"}`,
		`{"jsonrpc":"2.0","id":9,"result":{}}`, // a client response
	} {
		w := e.rawPost(e.tokens["rw"], body, nil)
		if w.Code != http.StatusAccepted || w.Body.Len() != 0 {
			t.Errorf("%s: status %d body %q, want 202 empty", body, w.Code, w.Body.String())
		}
	}
	// Notifications still need a token.
	w := e.rawPost("", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated notification = %d", w.Code)
	}
}

func TestMethodsNotAllowed(t *testing.T) {
	e := newTestEnv(t)
	for _, m := range []string{http.MethodGet, http.MethodDelete, http.MethodPut, http.MethodPatch, http.MethodOptions} {
		w := e.doMethod(m)
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s = %d, want 405", m, w.Code)
		}
		if w.Header().Get("Allow") != "POST" {
			t.Errorf("%s Allow = %q", m, w.Header().Get("Allow"))
		}
	}
}

func TestOrigin(t *testing.T) {
	e := newTestEnv(t)
	tests := []struct {
		name, origin, host string
		want               int
	}{
		{"none", "", "127.0.0.1:7700", 200},
		{"same host and port", "http://127.0.0.1:7700", "127.0.0.1:7700", 200},
		{"same, https", "https://example.org:7700", "example.org:7700", 200},
		{"case-insensitive", "http://LocalHost:7700", "localhost:7700", 200},
		{"default port omitted", "http://example.org", "example.org:80", 200},
		{"other host", "http://evil.example", "127.0.0.1:7700", 403},
		{"rebinding: same name other port", "http://127.0.0.1:9999", "127.0.0.1:7700", 403},
		{"null origin", "null", "127.0.0.1:7700", 403},
		{"garbage", "::::", "127.0.0.1:7700", 403},
		{"file scheme", "file://127.0.0.1:7700", "127.0.0.1:7700", 403},
		{"suffix trick", "http://127.0.0.1:7700.evil.example", "127.0.0.1:7700", 403},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := e.rawPost(e.tokens["rw"], `{"jsonrpc":"2.0","id":1,"method":"ping"}`, func(r *http.Request) {
				r.Host = tc.host
				if tc.origin != "" {
					r.Header.Set("Origin", tc.origin)
				}
			})
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.want, w.Body.String())
			}
		})
	}
	// A bad Origin is refused even without a token (checked before authentication).
	w := e.rawPost("", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") })
	if w.Code != http.StatusForbidden {
		t.Errorf("bad origin, no token = %d", w.Code)
	}
}

func TestAuth(t *testing.T) {
	e := newTestEnv(t)
	for _, who := range []string{"", "expired", "revoked", "garbage"} {
		tok := e.tokens[who]
		if who == "garbage" {
			tok = "epk_" + strings.Repeat("A", 43)
		}
		w := e.rawPost(tok, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%q: status %d, want 401", who, w.Code)
			continue
		}
		if got := w.Header().Get("WWW-Authenticate"); !strings.HasPrefix(got, "Bearer") {
			t.Errorf("%q: WWW-Authenticate = %q", who, got)
		}
		var resp rpcResp
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Error == nil || resp.JSONRPC != "2.0" {
			t.Errorf("%q: body = %s", who, w.Body.String())
		}
	}
	// A session cookie or Basic auth is not accepted: Bearer only.
	w := e.rawPost("", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: "x"})
		r.Header.Set("Authorization", "Basic dXNlcjpwdw==")
	})
	if w.Code != http.StatusUnauthorized {
		t.Errorf("cookie/basic = %d", w.Code)
	}
	// Everything the endpoint answers carries the version header.
	if w.Header().Get("X-Envpin-Version") == "" {
		t.Error("missing X-Envpin-Version")
	}
}

func TestRateLimit(t *testing.T) {
	e := newTestEnv(t, envOpts{limiter: auth.NewLimiter(3, 60_000_000_000)})
	body := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for i := 0; i < 3; i++ {
		if w := e.rawPost("epk_"+strings.Repeat("B", 43), body, nil); w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i, w.Code)
		}
	}
	w := e.rawPost("epk_"+strings.Repeat("B", 43), body, nil)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("after limit = %d (%v)", w.Code, w.Header())
	}
	var resp rpcResp
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Error == nil {
		t.Fatalf("429 body = %s", w.Body.String())
	}
	// The limit is per client IP, so even a valid token is blocked now.
	if w := e.rawPost(e.tokens["rw"], body, nil); w.Code != http.StatusTooManyRequests {
		t.Fatalf("valid token while blocked = %d", w.Code)
	}
}

func TestBodyTooLarge(t *testing.T) {
	e := newTestEnv(t)
	big := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"` + strings.Repeat("a", maxRequestBody) + `"}}`
	w := e.rawPost(e.tokens["rw"], big, nil)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d", w.Code)
	}
}
