package api

import (
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/shellquote"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
)

const trickyValue = "it's $(touch /tmp/x) `id` \"q\" \\ \n second line ; & | é€ 日本"

func envReq(ws, shell, purpose string, tags ...string) map[string]any {
	m := map[string]any{"workspace": ws, "shell": shell}
	if purpose != "" {
		m["purpose"] = purpose
	}
	if len(tags) > 0 {
		m["tags"] = tags
	}
	return m
}

func TestEnvScriptsMatchShellquote(t *testing.T) {
	e := newTestEnv(t)
	e.put("dev", store.Item{Key: "TRICKY", Value: trickyValue, Sensitive: true})
	// Keys sorted; the expired OLD_KEY and the note are not exported.
	vars := [][2]string{
		{"DB_PASSWORD", valDBPass},
		{"FUTURE_KEY", "future-secret-value-123"},
		{"LOG_LEVEL", valLevel},
		{"TRICKY", trickyValue},
	}
	for _, tc := range []struct {
		shell string
		sh    shellquote.Shell
	}{
		{"bash", shellquote.Bash},
		{"zsh", shellquote.Zsh},
		{"powershell", shellquote.PowerShell},
		{"pwsh", shellquote.PowerShell},
		{"BASH", shellquote.Bash},
	} {
		t.Run(tc.shell, func(t *testing.T) {
			w := e.as("rw", "POST", "/api/v1/env", envReq("dev", tc.shell, ""))
			wantStatus(t, w, 200)
			res := decode[wire.EnvResponse](t, w)
			var want strings.Builder
			for _, kv := range vars {
				line, err := shellquote.Export(tc.sh, kv[0], kv[1])
				if err != nil {
					t.Fatal(err)
				}
				want.WriteString(line + "\n")
			}
			if res.Script != want.String() {
				t.Fatalf("script mismatch:\n got: %q\nwant: %q", res.Script, want.String())
			}
			if res.Count != 4 || strings.Join(res.Keys, ",") != "DB_PASSWORD,FUTURE_KEY,LOG_LEVEL,TRICKY" {
				t.Fatalf("count/keys = %d %v", res.Count, res.Keys)
			}
			if len(res.Skipped) != 1 || res.Skipped[0] != "OLD_KEY" {
				t.Fatalf("skipped = %v", res.Skipped)
			}
			if res.Vars != nil || res.Workspace != "dev" {
				t.Fatalf("script response carries vars or wrong ws: %+v", res)
			}
			if strings.Contains(res.Script, valExpired) || strings.Contains(res.Script, valNote) {
				t.Fatal("expired secret or note leaked into the script")
			}
		})
	}
}

func TestEnvJSONVars(t *testing.T) {
	e := newTestEnv(t)
	for _, purpose := range []string{"", "load", "run"} {
		res := decode[wire.EnvResponse](t, e.as("rw", "POST", "/api/v1/env", envReq("dev", "json", purpose)))
		if res.Script != "" || res.Count != 3 || len(res.Vars) != 3 {
			t.Fatalf("purpose %q: %+v", purpose, res)
		}
		if v := res.Vars[0]; v.Key != "DB_PASSWORD" || v.Value != valDBPass || !v.Sensitive {
			t.Fatalf("first var = %+v", v)
		}
		if v := res.Vars[1]; v.Key != "FUTURE_KEY" {
			t.Fatalf("vars not sorted by key: %+v", res.Vars)
		}
		if v := res.Vars[2]; v.Key != "LOG_LEVEL" || v.Sensitive || v.Value != valLevel {
			t.Fatalf("third var = %+v", v)
		}
	}
}

func TestEnvTagsAndDefaults(t *testing.T) {
	e := newTestEnv(t)
	get := func(req map[string]any) wire.EnvResponse {
		return decode[wire.EnvResponse](t, e.as("rw", "POST", "/api/v1/env", req))
	}
	if r := get(envReq("dev", "json", "", "backend")); strings.Join(r.Keys, ",") != "DB_PASSWORD,LOG_LEVEL" || strings.Join(r.Skipped, ",") != "OLD_KEY" {
		t.Fatalf("tag backend: %+v", r) // Meeting notes carries the tag but is a note
	}
	if r := get(envReq("dev", "json", "", "backend", "prod")); strings.Join(r.Keys, ",") != "DB_PASSWORD" || len(r.Skipped) != 0 {
		t.Fatalf("tags AND: %+v", r)
	}
	if r := get(envReq("dev", "json", "", "nomatch")); r.Count != 0 || len(r.Keys) != 0 || len(r.Vars) != 0 {
		t.Fatalf("no match: %+v", r)
	}
	// An empty workspace defaults to "default".
	e.put("default", store.Item{Key: "DEF_KEY", Value: "default-ws-value"})
	if r := decode[wire.EnvResponse](t, e.as("admin", "POST", "/api/v1/env", map[string]any{"shell": "json"})); r.Workspace != "default" || r.Count != 1 {
		t.Fatalf("default workspace: %+v", r)
	}
	// Only secrets: a workspace holding just a note exports nothing.
	e.must(e.st.CreateWorkspace("notes"))
	e.put("notes", store.Item{Key: "A note", Type: store.TypeNote, Value: "just-a-note-body"})
	if r := decode[wire.EnvResponse](t, e.as("admin", "POST", "/api/v1/env", envReq("notes", "bash", ""))); r.Count != 0 || r.Script != "" {
		t.Fatalf("note exported: %+v", r)
	}
}

func TestEnvRunOnlyRules(t *testing.T) {
	e := newTestEnv(t)
	// The run flow works for run-only tokens: purpose=run with shell=json.
	res := decode[wire.EnvResponse](t, e.as("runonly", "POST", "/api/v1/env", envReq("dev", "json", "run")))
	if res.Count != 3 || res.Vars[0].Value != valDBPass {
		t.Fatalf("run flow: %+v", res)
	}
	for name, req := range map[string]map[string]any{
		"load json":      envReq("dev", "json", "load"),
		"default json":   envReq("dev", "json", ""),
		"run bash":       envReq("dev", "bash", "run"),
		"run powershell": envReq("dev", "powershell", "run"),
		"load bash":      envReq("dev", "bash", ""),
	} {
		w := e.as("runonly", "POST", "/api/v1/env", req)
		wantError(t, w, 403, "forbidden")
		for _, v := range []string{valDBPass, valLevel, "export ", "$env:"} {
			if strings.Contains(w.Body.String(), v) {
				t.Fatalf("%s: denied response contains %q", name, v)
			}
		}
	}
	// Auditing: run-only attempts are logged as denied; the run flow as env.run.
	evs := e.auditEvents(store.AuditFilter{})
	if hasEvent(evs, "env.run", "ok") == nil || hasEvent(evs, "env.load", "denied") == nil || hasEvent(evs, "env.run", "denied") == nil {
		t.Fatalf("audit events: %+v", evs)
	}
}

func TestEnvValidation(t *testing.T) {
	e := newTestEnv(t)
	for name, tc := range map[string]struct {
		body   any
		status int
		code   string
	}{
		"missing shell":   {map[string]any{"workspace": "dev"}, 400, "bad_request"},
		"unknown shell":   {envReq("dev", "fish", ""), 400, "bad_request"},
		"unknown purpose": {envReq("dev", "bash", "export"), 400, "bad_request"},
		"unknown field":   {`{"workspace":"dev","shell":"bash","x":1}`, 400, "bad_request"},
		"unknown ws":      {envReq("nope", "bash", ""), 404, "not_found"},
		"prod readable":   {envReq("prod", "bash", ""), 200, ""},
	} {
		w := e.as("rw", "POST", "/api/v1/env", tc.body)
		if tc.code == "" {
			wantStatus(t, w, tc.status)
			continue
		}
		t.Run(name, func(t *testing.T) { wantError(t, w, tc.status, tc.code) })
	}
	wantError(t, e.as("ro", "POST", "/api/v1/env", envReq("prod", "bash", "")), 404, "not_found")
}

func TestSecretWithNULRejectedAtWriteWithoutLeak(t *testing.T) {
	e := newTestEnv(t)
	// The store rejects NUL bytes in secret values, so /env never meets one in fresh data.
	// (The defensive skip in env.go for legacy data cannot be reached through the store API.)
	w := e.as("rw", "PUT", "/api/v1/workspaces/dev/items/NUL_KEY", map[string]string{"value": "before\x00after-secret"})
	wantError(t, w, 400, "bad_request")
	if strings.Contains(w.Body.String(), "after-secret") || strings.Contains(w.Body.String(), "before") {
		t.Fatalf("error echoes the value: %s", w.Body.String())
	}
	wantError(t, e.as("rw", "GET", "/api/v1/workspaces/dev/items/NUL_KEY", nil), 404, "not_found")
	res := decode[wire.EnvResponse](t, e.as("rw", "POST", "/api/v1/env", envReq("dev", "bash", "")))
	if res.Count != 3 {
		t.Fatalf("env after rejected write: %+v", res)
	}
}
func TestEnvAuditDetailHasCountsOnly(t *testing.T) {
	e := newTestEnv(t)
	e.as("rw", "POST", "/api/v1/env", envReq("dev", "bash", ""))
	ev := hasEvent(e.auditEvents(store.AuditFilter{}), "env.load", "ok")
	if ev == nil || ev.Workspace != "dev" || ev.Detail != "count=3 skipped=1" || ev.User != "rw" || ev.TokenLabel != "rw-full" {
		t.Fatalf("event = %+v", ev)
	}
}
