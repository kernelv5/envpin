package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/mask"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
)

func TestItemPutDefaultsAndStatus(t *testing.T) {
	e := newTestEnv(t)
	w := e.as("rw", "PUT", "/api/v1/workspaces/dev/items/NEW_ONE", map[string]any{"value": "first-value-1"})
	wantStatus(t, w, http.StatusCreated)
	it := decode[wire.Item](t, w)
	if it.Key != "NEW_ONE" || it.Type != "secret" || !it.Sensitive || it.Version != 1 || it.UpdatedBy != "rw" || it.Tags == nil {
		t.Fatalf("defaults wrong: %+v", it)
	}
	w = e.as("rw", "PUT", "/api/v1/workspaces/dev/items/NEW_ONE", map[string]any{
		"value": "second-value-2", "sensitive": false, "tags": []string{"a", "b"}, "description": "d",
	})
	wantStatus(t, w, http.StatusOK)
	it = decode[wire.Item](t, w)
	if it.Version != 2 || it.Sensitive || it.Description != "d" || len(it.Tags) != 2 {
		t.Fatalf("update wrong: %+v", it)
	}
	// GET returns the real value; non-sensitive is never masked.
	g := decode[wire.Item](t, e.as("rw", "GET", "/api/v1/workspaces/dev/items/NEW_ONE?mask=true", nil))
	if g.Value != "second-value-2" || g.Masked {
		t.Fatalf("non-sensitive value must not be masked: %+v", g)
	}
}

func TestItemPutValidation(t *testing.T) {
	e := newTestEnv(t)
	long := strings.Repeat("x", store.MaxValueBytes+1)
	tests := []struct {
		name, path string
		body       any
		status     int
		code       string
	}{
		{"bad key", "/api/v1/workspaces/dev/items/1BAD", map[string]any{"value": "v1234567"}, 400, "bad_request"},
		{"empty value", "/api/v1/workspaces/dev/items/K1", map[string]any{"value": ""}, 400, "bad_request"},
		{"bad type", "/api/v1/workspaces/dev/items/K1", map[string]any{"value": "v", "type": "blob"}, 400, "bad_request"},
		{"bad tag", "/api/v1/workspaces/dev/items/K1", map[string]any{"value": "v", "tags": []string{"UPPER"}}, 400, "bad_request"},
		{"unknown field", "/api/v1/workspaces/dev/items/K1", `{"value":"v","bogus":1}`, 400, "bad_request"},
		{"wrong type", "/api/v1/workspaces/dev/items/K1", `{"value":5}`, 400, "bad_request"},
		{"not json", "/api/v1/workspaces/dev/items/K1", `value=abc`, 400, "bad_request"},
		{"trailing data", "/api/v1/workspaces/dev/items/K1", `{"value":"v"} {"value":"w"}`, 400, "bad_request"},
		{"empty body", "/api/v1/workspaces/dev/items/K1", ``, 400, "bad_request"},
		{"value over 1MB", "/api/v1/workspaces/dev/items/K1", map[string]any{"value": long}, 400, "bad_request"},
		{"body over 8MiB", "/api/v1/workspaces/dev/items/K1", `{"value":"` + strings.Repeat("y", 8<<20) + `"}`, 413, "too_large"},
		{"unknown ws", "/api/v1/workspaces/nope/items/K1", map[string]any{"value": "v1234567"}, 404, "not_found"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := e.as("admin", "PUT", tc.path, tc.body)
			wantError(t, w, tc.status, tc.code)
			if strings.Contains(w.Body.String(), "bogus") && tc.name != "unknown field" {
				t.Fatalf("error echoes request content: %s", w.Body.String())
			}
		})
	}
	// A value-bearing syntax error must not be echoed back.
	w := e.as("admin", "PUT", "/api/v1/workspaces/dev/items/K1", `{"value": s3cretSyntax}`)
	wantError(t, w, 400, "bad_request")
	if strings.Contains(w.Body.String(), "s3cretSyntax") || strings.Contains(w.Body.String(), "'s'") {
		t.Fatalf("syntax error echoes body: %s", w.Body.String())
	}
}

func TestJSONBodyLimit64K(t *testing.T) {
	e := newTestEnv(t)
	big := `{"label":"` + strings.Repeat("a", 70<<10) + `"}`
	wantError(t, e.as("admin", "POST", "/api/v1/tokens", big), 413, "too_large")
	wantError(t, e.as("admin", "POST", "/api/v1/env", `{"workspace":"`+strings.Repeat("a", 70<<10)+`"}`), 413, "too_large")
}

func TestItemMaskAndReveal(t *testing.T) {
	e := newTestEnv(t)
	base := "/api/v1/workspaces/dev/items/DB_PASSWORD"

	plain := decode[wire.Item](t, e.as("ro", "GET", base, nil))
	if plain.Value != valDBPass || plain.Masked {
		t.Fatalf("plain get = %+v", plain)
	}
	masked := decode[wire.Item](t, e.as("ro", "GET", base+"?mask=true", nil))
	if masked.Value != mask.Value(valDBPass) || !masked.Masked {
		t.Fatalf("masked get = %+v", masked)
	}
	wantError(t, e.as("ro", "GET", base+"?mask=maybe", nil), 400, "bad_request")
	wantError(t, e.as("ro", "GET", base+"?mask=true&reveal=true", nil), 400, "bad_request")

	// Lists mask only sensitive items.
	list := decode[wire.ItemList](t, e.as("ro", "GET", "/api/v1/workspaces/dev/items?mask=true", nil))
	for _, it := range list.Items {
		if it.Sensitive && (it.Value == valDBPass || it.Value == valNote || !it.Masked) {
			t.Fatalf("sensitive item %q not masked: %+v", it.Key, it)
		}
		if !it.Sensitive && it.Masked {
			t.Fatalf("non-sensitive item %q masked", it.Key)
		}
		if it.Key == "LOG_LEVEL" && it.Value != valLevel {
			t.Fatalf("LOG_LEVEL value = %q", it.Value)
		}
	}

	// reveal=true is audited as "reveal"; a plain read as "read".
	e.as("ro", "GET", base+"?reveal=true", nil)
	evs := e.auditEvents(store.AuditFilter{Key: "DB_PASSWORD"})
	if hasEvent(evs, "reveal", "ok") == nil || hasEvent(evs, "read", "ok") == nil {
		t.Fatalf("want read and reveal events, got %+v", evs)
	}
}

func TestItemExpiredFlag(t *testing.T) {
	e := newTestEnv(t)
	list := decode[wire.ItemList](t, e.as("rw", "GET", "/api/v1/workspaces/dev/items", nil))
	got := map[string]bool{}
	for _, it := range list.Items {
		got[it.Key] = it.Expired
	}
	if !got["OLD_KEY"] || got["FUTURE_KEY"] || got["DB_PASSWORD"] {
		t.Fatalf("expired flags = %v", got)
	}
	one := decode[wire.Item](t, e.as("rw", "GET", "/api/v1/workspaces/dev/items/OLD_KEY", nil))
	if !one.Expired {
		t.Fatal("OLD_KEY should be flagged expired")
	}
	if future := decode[wire.Item](t, e.as("rw", "GET", "/api/v1/workspaces/dev/items/FUTURE_KEY", nil)); future.Expired || future.ExpiresAt == nil {
		t.Fatalf("FUTURE_KEY = %+v", future)
	}
}

func TestItemListFilters(t *testing.T) {
	e := newTestEnv(t)
	keys := func(q string) []string {
		l := decode[wire.ItemList](t, e.as("rw", "GET", "/api/v1/workspaces/dev/items"+q, nil))
		if l.Count != len(l.Items) || l.Workspace != "dev" {
			t.Fatalf("count/workspace wrong: %+v", l)
		}
		var out []string
		for _, it := range l.Items {
			out = append(out, it.Key)
		}
		return out
	}
	tests := []struct {
		q    string
		want string
	}{
		{"", "DB_PASSWORD,FUTURE_KEY,LOG_LEVEL,Meeting notes,OLD_KEY"},
		{"?tag=backend", "DB_PASSWORD,LOG_LEVEL,Meeting notes,OLD_KEY"},
		{"?tag=backend&tag=prod", "DB_PASSWORD"},
		{"?tag=backend&tag=frontend", ""},
		{"?type=note", "Meeting notes"},
		{"?type=note&tag=backend", "Meeting notes"},
		{"?type=secret&tag=prod", "DB_PASSWORD"},
		{"?search=postgres", "DB_PASSWORD"},
		{"?search=" + valDBPass, ""}, // values are never searched
	}
	for _, tc := range tests {
		if got := strings.Join(keys(tc.q), ","); got != tc.want {
			t.Errorf("query %q = %q, want %q", tc.q, got, tc.want)
		}
	}
	wantError(t, e.as("rw", "GET", "/api/v1/workspaces/dev/items?type=bogus", nil), 400, "bad_request")
	// Empty result is an empty array, not null.
	w := e.as("admin", "GET", "/api/v1/workspaces/empty/items", nil)
	wantStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatalf("empty list body: %s", w.Body.String())
	}
}

func TestItemDeleteVersionsRollback(t *testing.T) {
	e := newTestEnv(t)
	base := "/api/v1/workspaces/dev/items/ROLL_KEY"
	for i, v := range []string{"roll-value-one", "roll-value-two", "roll-value-three"} {
		w := e.as("rw", "PUT", base, map[string]any{"value": v})
		wantStatus(t, w, []int{201, 200, 200}[i])
		e.secrets = append(e.secrets, v)
	}
	vs := decode[wire.Versions](t, e.as("rw", "GET", base+"/versions", nil))
	if vs.Workspace != "dev" || vs.Key != "ROLL_KEY" || len(vs.Versions) != 3 || vs.Versions[0].Version != 3 || vs.Versions[0].Value != "roll-value-three" {
		t.Fatalf("versions = %+v", vs)
	}
	mv := decode[wire.Versions](t, e.as("rw", "GET", base+"/versions?mask=true", nil))
	for _, v := range mv.Versions {
		if !v.Masked || strings.HasPrefix(v.Value, "roll-value-t") && len(v.Value) > 12 {
			t.Fatalf("masked version leaked: %+v", v)
		}
	}
	rb := decode[wire.Item](t, e.as("rw", "POST", base+"/rollback", map[string]int{"version": 1}))
	if rb.Version != 4 || rb.Value != "roll-value-one" {
		t.Fatalf("rollback = %+v", rb)
	}
	wantError(t, e.as("rw", "POST", base+"/rollback", map[string]int{"version": 99}), 404, "not_found")
	wantError(t, e.as("rw", "POST", base+"/rollback", map[string]int{"version": 0}), 400, "bad_request")
	wantError(t, e.as("rw", "POST", base+"/rollback", `{"version":1,"x":2}`), 400, "bad_request")

	wantStatus(t, e.as("rw", "DELETE", base, nil), 204)
	wantError(t, e.as("rw", "GET", base, nil), 404, "not_found")
	wantError(t, e.as("rw", "DELETE", base, nil), 404, "not_found")
	wantError(t, e.as("rw", "GET", base+"/versions", nil), 404, "not_found")
}

func TestNoteKeyWithSpacesEscaped(t *testing.T) {
	e := newTestEnv(t)
	title := "Weekly plan & ideas"
	path := "/api/v1/workspaces/dev/items/" + url.PathEscape(title)
	wantStatus(t, e.as("rw", "PUT", path, map[string]any{"type": "note", "value": "# plan body text"}), 201)
	it := decode[wire.Item](t, e.as("rw", "GET", path, nil))
	if it.Key != title || it.Type != "note" {
		t.Fatalf("note = %+v", it)
	}
	// The pre-seeded note is reachable through its escaped title too.
	it = decode[wire.Item](t, e.as("rw", "GET", "/api/v1/workspaces/dev/items/Meeting%20notes", nil))
	if it.Key != "Meeting notes" || it.Value != valNote {
		t.Fatalf("seeded note = %+v", it)
	}
}

func TestWorkspaceHiddenFromUnauthorized(t *testing.T) {
	e := newTestEnv(t)
	// "ro" has no grant on prod; prod exists. Both must answer identically to a missing workspace.
	hidden := e.as("ro", "GET", "/api/v1/workspaces/prod/items", nil)
	missing := e.as("ro", "GET", "/api/v1/workspaces/doesnotexist/items", nil)
	wantError(t, hidden, 404, "not_found")
	wantError(t, missing, 404, "not_found")
	if hidden.Body.String() != missing.Body.String() {
		t.Fatalf("hidden vs missing differ:\n%s\n%s", hidden.Body.String(), missing.Body.String())
	}
	for _, m := range []struct{ method, path string }{
		{"GET", "/api/v1/workspaces/prod/items/PROD_KEY"},
		{"PUT", "/api/v1/workspaces/prod/items/PROD_KEY"},
		{"DELETE", "/api/v1/workspaces/prod/items/PROD_KEY"},
		{"GET", "/api/v1/workspaces/prod/items/PROD_KEY/versions"},
		{"POST", "/api/v1/workspaces/prod/items/PROD_KEY/rollback"},
	} {
		wantStatus(t, e.as("ro", m.method, m.path, map[string]any{"value": "zzzzzzzz", "version": 1}), 404)
	}
	list := decode[wire.WorkspaceList](t, e.as("ro", "GET", "/api/v1/workspaces", nil))
	if len(list.Workspaces) != 1 || list.Workspaces[0].Name != "dev" {
		t.Fatalf("ro sees %+v", list)
	}
}

func TestWorkspaceListAccessLabels(t *testing.T) {
	e := newTestEnv(t)
	access := func(who string) map[string]string {
		l := decode[wire.WorkspaceList](t, e.as(who, "GET", "/api/v1/workspaces", nil))
		m := map[string]string{}
		for _, w := range l.Workspaces {
			m[w.Name] = w.Access
			if w.Name == "dev" && w.ItemCount != 5 {
				t.Errorf("%s: dev item_count = %d, want 5", who, w.ItemCount)
			}
		}
		return m
	}
	check := func(who string, want map[string]string) {
		t.Helper()
		got := access(who)
		if len(got) != len(want) {
			t.Fatalf("%s sees %v, want %v", who, got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Fatalf("%s: %s access %q, want %q (all: %v)", who, k, got[k], v, got)
			}
		}
	}
	check("admin", map[string]string{"default": "read-write", "dev": "read-write", "prod": "read-write", "empty": "read-write"})
	check("rw", map[string]string{"dev": "read-write", "prod": "read"})
	check("ro", map[string]string{"dev": "read"})
	check("narrow", map[string]string{"prod": "read"})
	check("rotok", map[string]string{"dev": "read", "prod": "read"})
	check("runonly", map[string]string{"dev": "run", "prod": "run"})
}

func TestWorkspaceCreateDelete(t *testing.T) {
	e := newTestEnv(t)
	w := e.as("admin", "POST", "/api/v1/workspaces", map[string]string{"name": "staging"})
	wantStatus(t, w, 201)
	if ws := decode[wire.Workspace](t, w); ws.Name != "staging" || ws.Access != "read-write" || ws.CreatedAt.IsZero() {
		t.Fatalf("created = %+v", ws)
	}
	wantError(t, e.as("admin", "POST", "/api/v1/workspaces", map[string]string{"name": "staging"}), 409, "conflict")
	wantError(t, e.as("admin", "POST", "/api/v1/workspaces", map[string]string{"name": "Bad Name"}), 400, "bad_request")
	wantError(t, e.as("admin", "POST", "/api/v1/workspaces", `{"name":"x","extra":1}`), 400, "bad_request")

	wantError(t, e.as("admin", "DELETE", "/api/v1/workspaces/default", nil), 400, "bad_request")
	wantError(t, e.as("admin", "DELETE", "/api/v1/workspaces/nope", nil), 404, "not_found")
	wantError(t, e.as("admin", "DELETE", "/api/v1/workspaces/dev", nil), 409, "conflict")
	wantError(t, e.as("admin", "DELETE", "/api/v1/workspaces/dev?force=perhaps", nil), 400, "bad_request")
	wantStatus(t, e.as("admin", "DELETE", "/api/v1/workspaces/dev?force=true", nil), 204)
	wantStatus(t, e.as("admin", "DELETE", "/api/v1/workspaces/staging", nil), 204)
	// Grants to a deleted workspace disappear with it.
	u, _ := e.st.GetUserByName("rw")
	if _, ok := u.Grants["dev"]; ok {
		t.Fatal("grant for deleted workspace remains")
	}
	if ev := e.auditEvents(store.AuditFilter{Action: "workspace.delete"}); len(ev) < 2 {
		t.Fatalf("workspace.delete events: %+v", ev)
	} else if hasEvent(ev, "workspace.delete", "ok") == nil {
		t.Fatalf("no ok delete event: %+v", ev)
	}
}

func TestItemUpdatedByAndTimestamps(t *testing.T) {
	e := newTestEnv(t)
	before := time.Now().Add(-time.Second)
	w := e.as("admin", "PUT", "/api/v1/workspaces/dev/items/STAMPED", map[string]any{"value": "stamp-value-1", "expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
	wantStatus(t, w, 201)
	it := decode[wire.Item](t, w)
	if it.CreatedAt.Before(before) || it.UpdatedAt.Before(before) || it.UpdatedBy != "admin" || it.ExpiresAt == nil {
		t.Fatalf("item = %+v", it)
	}
}

func TestConcurrentRequests(t *testing.T) {
	e := newTestEnv(t)
	done := make(chan string, 16)
	for i := 0; i < 8; i++ {
		go func(i int) {
			key := "CONC_" + string(rune('A'+i))
			w := e.as("rw", "PUT", "/api/v1/workspaces/dev/items/"+key, map[string]string{"value": "concurrent-value-1"})
			if w.Code != 201 {
				done <- "put " + key + ": " + w.Body.String()
				return
			}
			if w := e.as("rw", "GET", "/api/v1/workspaces/dev/items", nil); w.Code != 200 {
				done <- "list: " + w.Body.String()
				return
			}
			if w := e.as("admin", "POST", "/api/v1/users/rw/grants", map[string]string{"workspace": "dev", "access": "read-write"}); w.Code != 200 {
				done <- "grant: " + w.Body.String()
				return
			}
			done <- ""
		}(i)
	}
	for i := 0; i < 8; i++ {
		if msg := <-done; msg != "" {
			t.Error(msg)
		}
	}
}

func TestDeniedRevealIsAuditedAsReveal(t *testing.T) {
	e := newTestEnv(t)
	base := "/api/v1/workspaces/dev/items/DB_PASSWORD"
	wantStatus(t, e.as("runonly", "GET", base+"?reveal=true", nil), 403)
	wantStatus(t, e.as("runonly", "GET", base, nil), 403)
	wantStatus(t, e.as("narrow", "GET", base+"?reveal=true", nil), 404)
	evs := e.auditEvents(store.AuditFilter{Key: "DB_PASSWORD"})
	found := map[string]bool{}
	for _, ev := range evs {
		if ev.Action == "reveal" && ev.Result == "denied" {
			found[ev.TokenLabel] = true
		}
	}
	if !found["rw-runonly"] || !found["rw-prod-only"] {
		t.Fatalf("denied reveals not audited as reveal/denied: %+v", evs)
	}
	if hasEvent(evs, "read", "denied") == nil {
		t.Fatalf("denied plain read missing: %+v", evs)
	}
	if n := len(evs); n != 3 {
		t.Fatalf("want 3 events, got %d: %+v", n, evs)
	}
}

func TestNoteTitleWithEdgeSpacesIs400(t *testing.T) {
	e := newTestEnv(t)
	for _, title := range []string{" lead", "trail ", " both "} {
		w := e.as("rw", "PUT", "/api/v1/workspaces/dev/items/"+url.PathEscape(title), map[string]any{"type": "note", "value": "body-text-1"})
		wantError(t, w, 400, "bad_request")
	}
}
