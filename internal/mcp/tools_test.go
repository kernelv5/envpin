package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/store"
)

func TestListWorkspaces(t *testing.T) {
	e := newTestEnv(t)
	tests := []struct {
		who  string
		want map[string]string
	}{
		{"admin", map[string]string{"default": "read-write", "dev": "read-write", "prod": "read-write"}},
		{"rw", map[string]string{"dev": "read-write", "prod": "read"}},
		{"ro", map[string]string{"dev": "read"}},
		{"narrow", map[string]string{"prod": "read"}},
		{"runonly", map[string]string{"dev": "run", "prod": "run"}},
	}
	for _, tc := range tests {
		t.Run(tc.who, func(t *testing.T) {
			o := e.call(tc.who, "list_workspaces", map[string]any{})
			if o.IsError {
				t.Fatalf("error: %s", o.Text)
			}
			list, _ := o.Structured["workspaces"].([]any)
			got := map[string]string{}
			for _, x := range list {
				m := x.(map[string]any)
				got[m["name"].(string)] = m["access"].(string)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			}
			// The text content is the same data as JSON.
			var again map[string]any
			if err := json.Unmarshal([]byte(o.Text), &again); err != nil || len(again["workspaces"].([]any)) != len(tc.want) {
				t.Fatalf("text content = %q", o.Text)
			}
		})
	}
}

func TestListItems(t *testing.T) {
	e := newTestEnv(t)
	keys := func(o toolOut) string {
		t.Helper()
		if o.IsError {
			t.Fatalf("tool error: %s", o.Text)
		}
		var ks []string
		for _, x := range o.Structured["items"].([]any) {
			ks = append(ks, x.(map[string]any)["key"].(string))
		}
		return strings.Join(ks, ",")
	}
	tests := []struct {
		name string
		who  string
		args map[string]any
		want string
	}{
		{"all", "rw", map[string]any{"workspace": "dev"}, "DB_PASSWORD,FUTURE_KEY,LOG_LEVEL,Meeting notes,OLD_KEY,SHORT_ONE"},
		{"tag", "rw", map[string]any{"workspace": "dev", "tags": []string{"backend"}}, "DB_PASSWORD,LOG_LEVEL,Meeting notes,OLD_KEY,SHORT_ONE"},
		{"tags AND", "rw", map[string]any{"workspace": "dev", "tags": []string{"backend", "prod"}}, "DB_PASSWORD"},
		{"type secret", "rw", map[string]any{"workspace": "dev", "type": "secret", "tags": []string{"backend"}}, "DB_PASSWORD,LOG_LEVEL,OLD_KEY,SHORT_ONE"},
		{"type note", "rw", map[string]any{"workspace": "dev", "type": "note"}, "Meeting notes"},
		{"read-only user", "ro", map[string]any{"workspace": "dev", "type": "note"}, "Meeting notes"},
		{"run-only token", "runonly", map[string]any{"workspace": "dev", "tags": []string{"frontend"}}, "FUTURE_KEY"},
		{"admin", "admin", map[string]any{"workspace": "prod"}, "PROD_KEY"},
		{"no match", "rw", map[string]any{"workspace": "dev", "tags": []string{"nope"}}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o := e.call(tc.who, "list_items", tc.args)
			if got := keys(o); got != tc.want {
				t.Fatalf("keys = %q, want %q", got, tc.want)
			}
			e.noValues("list_items response", o.Raw)
			if strings.Contains(o.Raw, `\"value\"`) || strings.Contains(o.Raw, `"value"`) {
				t.Fatalf("list_items response has a value field: %s", o.Raw)
			}
		})
	}

	t.Run("metadata", func(t *testing.T) {
		o := e.call("rw", "list_items", map[string]any{"workspace": "dev"})
		by := map[string]map[string]any{}
		for _, x := range o.Structured["items"].([]any) {
			m := x.(map[string]any)
			by[m["key"].(string)] = m
		}
		db := by["DB_PASSWORD"]
		if db["type"] != "secret" || db["description"] != "Main Postgres" || db["sensitive"] != true || db["expired"] != false {
			t.Errorf("DB_PASSWORD = %v", db)
		}
		if tags := db["tags"].([]any); len(tags) != 2 {
			t.Errorf("tags = %v", tags)
		}
		if by["LOG_LEVEL"]["sensitive"] != false || by["OLD_KEY"]["expired"] != true || by["FUTURE_KEY"]["expired"] != false {
			t.Errorf("flags wrong: %v", by)
		}
		if by["Meeting notes"]["type"] != "note" {
			t.Errorf("note type = %v", by["Meeting notes"])
		}
		if o.Structured["count"].(float64) != 6 || o.Structured["workspace"] != "dev" {
			t.Errorf("envelope = %v", o.Structured)
		}
	})

	t.Run("errors", func(t *testing.T) {
		e.wantToolError(e.call("rw", "list_items", map[string]any{"workspace": "nope"}), "workspace not found")
		e.wantToolError(e.call("ro", "list_items", map[string]any{"workspace": "prod"}), "workspace not found")    // not granted
		e.wantToolError(e.call("narrow", "list_items", map[string]any{"workspace": "dev"}), "workspace not found") // token narrowed away
		e.wantToolError(e.call("rw", "list_items", map[string]any{}), "workspace is required")
		e.wantToolError(e.call("rw", "list_items", map[string]any{"workspace": "dev", "type": "banana"}), "type must be")
	})
}

func TestGetSecretAndReadNote(t *testing.T) {
	e := newTestEnv(t)

	t.Run("get_secret ok", func(t *testing.T) {
		for _, who := range []string{"rw", "ro", "admin"} {
			o := e.call(who, "get_secret", map[string]any{"workspace": "dev", "key": "DB_PASSWORD"})
			if o.IsError || o.Text != valDBPass || o.Structured["value"] != valDBPass || o.Structured["key"] != "DB_PASSWORD" {
				t.Fatalf("%s: %+v", who, o)
			}
		}
		o := e.call("rw", "get_secret", map[string]any{"workspace": "prod", "key": "PROD_KEY"})
		if o.Text != valProd {
			t.Fatalf("prod: %+v", o)
		}
		o = e.call("rw", "get_secret", map[string]any{"workspace": "dev", "key": "OLD_KEY"})
		if o.IsError || o.Structured["expired"] != true {
			t.Fatalf("expired secret: %+v", o)
		}
	})
	t.Run("read_note ok", func(t *testing.T) {
		o := e.call("rw", "read_note", map[string]any{"workspace": "dev", "title": "Meeting notes"})
		if o.IsError || o.Text != valNote || o.Structured["text"] != valNote || o.Structured["title"] != "Meeting notes" {
			t.Fatalf("%+v", o)
		}
	})
	t.Run("run-only never gets values", func(t *testing.T) {
		for _, c := range []struct {
			tool string
			args map[string]any
		}{
			{"get_secret", map[string]any{"workspace": "dev", "key": "DB_PASSWORD"}},
			{"get_secret", map[string]any{"workspace": "prod", "key": "PROD_KEY"}},
			{"get_secret", map[string]any{"workspace": "dev", "key": "LOG_LEVEL"}},
			{"get_secret", map[string]any{"workspace": "dev", "key": "NO_SUCH_KEY"}},
			{"read_note", map[string]any{"workspace": "dev", "title": "Meeting notes"}},
		} {
			o := e.call("runonly", c.tool, c.args)
			e.wantToolError(o, "run-only tokens never receive values")
			e.noValues(c.tool, o.Raw)
		}
	})
	t.Run("errors", func(t *testing.T) {
		e.wantToolError(e.call("rw", "get_secret", map[string]any{"workspace": "dev", "key": "NO_SUCH"}), "item not found")
		e.wantToolError(e.call("rw", "get_secret", map[string]any{"workspace": "dev", "key": "Meeting notes"}), "use read_note")
		e.wantToolError(e.call("rw", "get_secret", map[string]any{"workspace": "dev"}), "key is required")
		e.wantToolError(e.call("rw", "get_secret", map[string]any{"key": "X"}), "workspace is required")
		e.wantToolError(e.call("rw", "get_secret", map[string]any{"workspace": "nope", "key": "X"}), "workspace not found")
		e.wantToolError(e.call("ro", "get_secret", map[string]any{"workspace": "prod", "key": "PROD_KEY"}), "workspace not found")
		e.wantToolError(e.call("narrow", "get_secret", map[string]any{"workspace": "dev", "key": "DB_PASSWORD"}), "workspace not found")
		e.wantToolError(e.call("rw", "read_note", map[string]any{"workspace": "dev", "title": "nope"}), "note not found")
		e.wantToolError(e.call("rw", "read_note", map[string]any{"workspace": "dev", "title": "DB_PASSWORD"}), "use get_secret")
		e.wantToolError(e.call("rw", "read_note", map[string]any{"workspace": "dev"}), "title is required")
	})
}

func TestReadNoteNotesNeverHitErrorLog(t *testing.T) {
	e := newTestEnv(t)
	e.call("runonly", "get_secret", map[string]any{"workspace": "dev", "key": "DB_PASSWORD"})
	e.call("rw", "get_secret", map[string]any{"workspace": "dev", "key": "DB_PASSWORD"})
	e.noValues("error log", e.errLog.String())
}

func TestAudit(t *testing.T) {
	e := newTestEnv(t)
	e.call("rw", "list_workspaces", map[string]any{})
	e.call("rw", "list_items", map[string]any{"workspace": "dev"})
	e.call("rw", "get_secret", map[string]any{"workspace": "dev", "key": "DB_PASSWORD"})
	e.call("rw", "read_note", map[string]any{"workspace": "dev", "title": "Meeting notes"})
	e.call("runonly", "get_secret", map[string]any{"workspace": "dev", "key": "DB_PASSWORD"})
	e.call("runonly", "read_note", map[string]any{"workspace": "dev", "title": "Meeting notes"})
	e.call("ro", "list_items", map[string]any{"workspace": "prod"})
	e.call("rw", "get_secret", map[string]any{"workspace": "dev", "key": "NO_SUCH"})

	for _, w := range []struct{ action, result, label, ws, key string }{
		{"mcp.list_workspaces", "ok", "rw-full", "", ""},
		{"mcp.list_items", "ok", "rw-full", "dev", ""},
		{"mcp.get_secret", "ok", "rw-full", "dev", "DB_PASSWORD"},
		{"mcp.read_note", "ok", "rw-full", "dev", "Meeting notes"},
		{"mcp.get_secret", "denied", "rw-runonly", "dev", "DB_PASSWORD"},
		{"mcp.read_note", "denied", "rw-runonly", "dev", "Meeting notes"},
		{"mcp.list_items", "denied", "ro-full", "prod", ""},
		{"mcp.get_secret", "error", "rw-full", "dev", "NO_SUCH"},
	} {
		ev := e.findEvent(w.action, w.result, w.label)
		if ev == nil {
			t.Errorf("no %s/%s event for %s", w.action, w.result, w.label)
			continue
		}
		if ev.Workspace != w.ws || ev.Key != w.key {
			t.Errorf("%s: ws/key = %q/%q, want %q/%q", w.action, ev.Workspace, ev.Key, w.ws, w.key)
		}
	}
	for _, ev := range e.auditEvents() {
		b, _ := json.Marshal(ev)
		e.noValues("audit event "+ev.Action, string(b))
	}
}

func TestToolsDoNotMutate(t *testing.T) {
	e := newTestEnv(t)
	before, err := e.st.QueryItems("dev", store.Query{})
	e.must(err)
	e.call("rw", "list_items", map[string]any{"workspace": "dev"})
	e.call("rw", "get_secret", map[string]any{"workspace": "dev", "key": "DB_PASSWORD"})
	after, err := e.st.QueryItems("dev", store.Query{})
	e.must(err)
	if len(before) != len(after) {
		t.Fatalf("items changed: %d -> %d", len(before), len(after))
	}
	for i := range before {
		if before[i].Version != after[i].Version {
			t.Fatalf("%s version changed", before[i].Key)
		}
	}
}
