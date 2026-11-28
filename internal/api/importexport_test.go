package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/dotenv"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
)

const (
	impBase = "/api/v1/workspaces/"
	impVal1 = "import-value-one-AAA111"
	impVal2 = "import-value-two-BBB222"
	impVal3 = "import-value-three-CCC333"
)

// newImpEnv is the standard fixture plus a "scratch" workspace that rw may write and ro may read.
func newImpEnv(t *testing.T) *testEnv {
	t.Helper()
	e := newTestEnv(t)
	e.must(e.st.CreateWorkspace("scratch"))
	for name, grant := range map[string]string{"rw": "read-write", "ro": "read"} {
		u := e.users[name]
		u.Grants["scratch"] = grant
		e.must(e.st.UpdateUser(u))
	}
	return e
}

func (e *testEnv) importAs(who, ws, query, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.as(who, "POST", impBase+ws+"/import"+query, body)
}

func (e *testEnv) wsItems(ws string) map[string]store.Item {
	e.t.Helper()
	items, err := e.st.QueryItems(ws, store.Query{})
	e.must(err)
	m := map[string]store.Item{}
	for _, it := range items {
		m[it.Key] = it
	}
	return m
}

func realisticEnv(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../dotenv/testdata/realistic.env")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestImportEnvBasic(t *testing.T) {
	e := newImpEnv(t)
	e.secrets = append(e.secrets, impVal1, impVal2)
	w := e.importAs("rw", "scratch", "", "# c\nexport A_KEY="+impVal1+"\nB_KEY = \""+impVal2+"\"\n")
	wantStatus(t, w, 200)
	res := decode[wire.ImportResult](t, w)
	if res.Workspace != "scratch" || !reflect.DeepEqual(res.Imported, []string{"A_KEY", "B_KEY"}) || len(res.Updated) != 0 || len(res.Skipped) != 0 {
		t.Fatalf("result %+v", res)
	}
	got := e.wsItems("scratch")
	a := got["A_KEY"]
	if a.Value != impVal1 || a.Type != store.TypeSecret || !a.Sensitive || a.Version != 1 || a.UpdatedBy != "rw" || len(a.Tags) != 0 {
		t.Fatalf("A_KEY = %+v", a)
	}
	if got["B_KEY"].Value != impVal2 {
		t.Fatalf("B_KEY = %+v", got["B_KEY"])
	}
	e.assertNoValuesInAudit()
}

func TestImportSkipOverwriteAndTags(t *testing.T) {
	e := newImpEnv(t)
	e.secrets = append(e.secrets, impVal1, impVal2, impVal3)
	e.put("scratch", store.Item{Key: "KEEP", Value: "orig-keep-value-1", Sensitive: false, Tags: []string{"old"}, Description: "keep me"})
	body := "KEEP=" + impVal1 + "\nNEWONE=" + impVal2 + "\n"

	// Without overwrite: existing is skipped, new one imported with the added tags.
	w := e.importAs("rw", "scratch", "?tag=imp&tag=two&tag=imp", body)
	wantStatus(t, w, 200)
	res := decode[wire.ImportResult](t, w)
	if !reflect.DeepEqual(res.Imported, []string{"NEWONE"}) || !reflect.DeepEqual(res.Skipped, []string{"KEEP"}) || len(res.Updated) != 0 {
		t.Fatalf("result %+v", res)
	}
	got := e.wsItems("scratch")
	if got["KEEP"].Value != "orig-keep-value-1" || got["KEEP"].Version != 1 {
		t.Fatalf("skipped item changed: %+v", got["KEEP"])
	}
	if !reflect.DeepEqual(got["NEWONE"].Tags, []string{"imp", "two"}) {
		t.Fatalf("tags = %v", got["NEWONE"].Tags)
	}

	// With overwrite: updated as a new version; metadata of the existing secret is kept
	// and the added tags are merged in.
	w = e.importAs("rw", "scratch", "?overwrite=true&tag=imp", "KEEP="+impVal3+"\n")
	wantStatus(t, w, 200)
	res = decode[wire.ImportResult](t, w)
	if !reflect.DeepEqual(res.Updated, []string{"KEEP"}) || len(res.Imported) != 0 || len(res.Skipped) != 0 {
		t.Fatalf("result %+v", res)
	}
	k := e.wsItems("scratch")["KEEP"]
	if k.Value != impVal3 || k.Version != 2 || k.Sensitive || k.Description != "keep me" || !reflect.DeepEqual(k.Tags, []string{"old", "imp"}) {
		t.Fatalf("KEEP = %+v", k)
	}
	vs, err := e.st.ItemVersions("scratch", "KEEP")
	e.must(err)
	if len(vs) != 2 || vs[1].Value != "orig-keep-value-1" {
		t.Fatalf("versions = %+v", vs)
	}

	evs := e.auditEvents(store.AuditFilter{Action: "import", Limit: 10})
	if len(evs) != 2 {
		t.Fatalf("import events = %d", len(evs))
	}
	for _, ev := range evs {
		if ev.Result != "ok" || ev.Workspace != "scratch" || ev.Key != "" || !strings.Contains(ev.Detail, "imported=") {
			t.Fatalf("event %+v", ev)
		}
	}
	e.assertNoValuesInAudit()
}

func TestImportJSONShapes(t *testing.T) {
	exp := time.Date(2031, 1, 2, 3, 4, 5, 0, time.UTC)
	tests := []struct {
		name   string
		query  string
		body   string
		wantIn []string
		check  func(t *testing.T, got map[string]store.Item)
	}{
		{"flat", "", `{"FLAT_A":"` + impVal1 + `","FLAT_B":"b value with spaces"}`, []string{"FLAT_A", "FLAT_B"}, func(t *testing.T, got map[string]store.Item) {
			if it := got["FLAT_A"]; it.Type != "secret" || !it.Sensitive || it.Value != impVal1 {
				t.Fatalf("%+v", it)
			}
		}},
		{"flat with format param and BOM", "?format=json", "\ufeff" + `{"FLAT_A":"v-aaaa"}`, []string{"FLAT_A"}, nil},
		{"array of items", "", `[{"key":"ITEM_A","value":"` + impVal1 + `","type":"secret","sensitive":false,"tags":["x","y"],"description":"d1","expires_at":"2031-01-02T03:04:05Z"},
			{"key":"My note","value":"# body","type":"note","tags":["n"]},{"key":"ITEM_B","value":"v2"}]`,
			[]string{"ITEM_A", "ITEM_B", "My note"}, func(t *testing.T, got map[string]store.Item) {
				a := got["ITEM_A"]
				if a.Sensitive || !reflect.DeepEqual(a.Tags, []string{"x", "y"}) || a.Description != "d1" || a.ExpiresAt == nil || !a.ExpiresAt.Equal(exp) {
					t.Fatalf("ITEM_A = %+v", a)
				}
				n := got["My note"]
				if n.Type != "note" || !n.Sensitive || n.Value != "# body" || !reflect.DeepEqual(n.Tags, []string{"n"}) {
					t.Fatalf("note = %+v", n)
				}
				if b := got["ITEM_B"]; b.Type != "secret" || !b.Sensitive {
					t.Fatalf("ITEM_B = %+v", b)
				}
			}},
		{"export document", "?tag=extra", `{"workspace":"dev","count":1,"items":[{"key":"DOC_A","value":"v1","type":"secret","sensitive":true,"tags":["t"],"version":7,"created_at":"2020-01-01T00:00:00Z","updated_by":"x","expired":true}]}`,
			[]string{"DOC_A"}, func(t *testing.T, got map[string]store.Item) {
				a := got["DOC_A"]
				if a.Version != 1 || !reflect.DeepEqual(a.Tags, []string{"t", "extra"}) {
					t.Fatalf("DOC_A = %+v", a)
				}
			}},
		{"duplicate keys last wins", "", `[{"key":"DUP","value":"first"},{"key":"DUP","value":"second"}]`, []string{"DUP"}, func(t *testing.T, got map[string]store.Item) {
			if got["DUP"].Value != "second" {
				t.Fatalf("%+v", got["DUP"])
			}
		}},
		{"empty object", "", `{}`, nil, nil},
		{"flat key named items", "", `{"items":"just a string"}`, []string{"items"}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newImpEnv(t)
			w := e.importAs("rw", "scratch", tc.query, tc.body)
			wantStatus(t, w, 200)
			res := decode[wire.ImportResult](t, w)
			var want []string
			want = append(want, tc.wantIn...)
			sort.Strings(want)
			if len(want) == 0 {
				want = []string{}
			}
			if !reflect.DeepEqual(res.Imported, want) {
				t.Fatalf("imported %v, want %v", res.Imported, want)
			}
			if tc.check != nil {
				tc.check(t, e.wsItems("scratch"))
			}
		})
	}
}

func TestImportEmptyInputsAreNoOps(t *testing.T) {
	e := newImpEnv(t)
	for _, body := range []string{"# only a comment\n\n", "  \n"} {
		w := e.importAs("rw", "scratch", "", body)
		wantStatus(t, w, 200)
		res := decode[wire.ImportResult](t, w)
		if len(res.Imported)+len(res.Updated)+len(res.Skipped) != 0 {
			t.Fatalf("%+v", res)
		}
	}
	wantError(t, e.importAs("rw", "scratch", "", ""), 400, "bad_request")
}

func TestImportInvalidWritesNothing(t *testing.T) {
	const secretish = "must-never-be-echoed-ZZZ999"
	tests := []struct {
		name  string
		query string
		body  string
		want  []string // substrings of the error message
	}{
		{"bad env key", "", "GOOD=1\n1BAD=" + secretish + "\n", []string{"line 2", "invalid variable name"}},
		{"unterminated quote", "", "GOOD=1\nBAD=\"" + secretish + "\n", []string{"line 2", "unterminated"}},
		{"bad tag param", "?tag=BAD%20TAG", "GOOD=1\n", []string{"tag"}},
		{"too long key", "", "GOOD=1\n" + strings.Repeat("K", 257) + "=" + secretish + "\n", []string{"secret key"}},
		{"json non-string value", "", `{"GOOD":"1","NUM":5,"OBJ":{"a":"` + secretish + `"}}`, []string{"NUM", "OBJ", "must be a string"}},
		{"json invalid item", "", `[{"key":"GOOD","value":"1"},{"key":"bad key!","value":"` + secretish + `"},{"key":"1NOVAL"}]`, []string{"bad key!", "1NOVAL", "secret key"}},
		{"json bad type", "", `[{"key":"GOOD","value":"1","type":"weird"}]`, []string{"GOOD", "type must be"}},
		{"json bad tag", "", `[{"key":"GOOD","value":"1","tags":["UPPER"]}]`, []string{"GOOD", "tag"}},
		{"json masked item", "", `[{"key":"GOOD","value":"abcd********","masked":true}]`, []string{"GOOD", "masked"}},
		{"json broken", "", `{"GOOD":"` + secretish, []string{"not valid"}},
		{"json trailing", "?format=json", `{"A":"1"} {"B":"2"}`, []string{"not valid"}},
		{"json array of strings", "", `["` + secretish + `"]`, []string{"not valid"}},
		{"bad format", "?format=xml", "A=1\n", []string{"format"}},
		{"bad overwrite", "?overwrite=maybe", "A=1\n", []string{"overwrite"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newImpEnv(t)
			e.secrets = append(e.secrets, secretish)
			before := e.wsItems("scratch")
			w := e.importAs("rw", "scratch", tc.query, tc.body)
			wantError(t, w, 400, "bad_request")
			for _, s := range tc.want {
				if !strings.Contains(w.Body.String(), s) {
					t.Errorf("message lacks %q: %s", s, w.Body.String())
				}
			}
			if strings.Contains(w.Body.String(), secretish) {
				t.Errorf("error echoes a value: %s", w.Body.String())
			}
			if after := e.wsItems("scratch"); !reflect.DeepEqual(before, after) {
				t.Fatalf("workspace changed: %v", after)
			}
			evs := e.auditEvents(store.AuditFilter{Action: "import", Limit: 5})
			if len(evs) != 1 || evs[0].Result != "error" {
				t.Fatalf("audit = %+v", evs)
			}
			e.assertNoValuesInAudit()
		})
	}
}

func TestImportInvalidDoesNotTouchExistingEvenWithOverwrite(t *testing.T) {
	e := newImpEnv(t)
	e.put("scratch", store.Item{Key: "A", Value: "original-a-value"})
	w := e.importAs("rw", "scratch", "?overwrite=true", "A=new-a-value\n2B=x\n")
	wantStatus(t, w, 400)
	if it := e.wsItems("scratch")["A"]; it.Value != "original-a-value" || it.Version != 1 {
		t.Fatalf("A = %+v", it)
	}
}

func TestImportListsAreCapped(t *testing.T) {
	e := newImpEnv(t)
	// identical keys collapse to one entry (last wins), so use numbered keys
	var items []string
	for i := 0; i < 30; i++ {
		items = append(items, `{"key":"bad key `+strings.Repeat("x", i)+`","value":"v"}`)
	}
	body := "[" + strings.Join(items, ",") + "]"
	w := e.importAs("rw", "scratch", "", body)
	wantError(t, w, 400, "bad_request")
	if !strings.Contains(w.Body.String(), "and 10 more") {
		t.Fatalf("%s", w.Body.String())
	}
}

func TestImportPermissions(t *testing.T) {
	e := newImpEnv(t)
	body := "PERM_KEY=perm-value-123\n"
	e.secrets = append(e.secrets, "perm-value-123")
	cases := []struct {
		who, ws string
		status  int
	}{
		{"admin", "scratch", 200},
		{"nadmin", "scratch", 404}, // token limited to dev: cannot see "scratch"
		{"rw", "scratch", 200},
		{"ro", "dev", 403},
		{"rotok", "dev", 403},
		{"runonly", "dev", 403},
		{"rw", "prod", 403},     // read-only grant
		{"narrow", "prod", 403}, // token limited to prod, user has read there
		{"narrow", "dev", 404},
		{"expired", "dev", 401},
		{"revoked", "dev", 401},
		{"none", "dev", 401},
		{"rw", "nonexistent", 404},
	}
	for _, c := range cases {
		e2 := e
		before := len(e2.wsItems("dev")) + len(e2.wsItems("prod")) + len(e2.wsItems("scratch"))
		w := e2.importAs(c.who, c.ws, "?overwrite=true", body)
		if w.Code != c.status {
			t.Errorf("%s -> %s: status %d, want %d (%s)", c.who, c.ws, w.Code, c.status, w.Body.String())
		}
		after := len(e2.wsItems("dev")) + len(e2.wsItems("prod")) + len(e2.wsItems("scratch"))
		if c.status != 200 && before != after {
			t.Errorf("%s -> %s: items were written despite %d", c.who, c.ws, c.status)
		}
		if c.status != 200 && c.status != 401 {
			wantError(t, w, c.status, map[int]string{403: "forbidden", 404: "not_found"}[c.status])
		}
	}
	// The denied attempts are audited.
	if hasEvent(e.auditEvents(store.AuditFilter{Action: "import", Limit: 100}), "import", "denied") == nil {
		t.Fatal("no denied import event")
	}
	e.assertNoValuesInAudit()
}

func TestImportBodyLimit(t *testing.T) {
	e := newImpEnv(t)
	big := strings.Repeat("A", maxImportBody+1)
	w := e.importAs("rw", "scratch", "?format=json", big)
	wantError(t, w, 413, "too_large")
	if len(e.wsItems("scratch")) != 0 {
		t.Fatal("items written")
	}
}

func TestImportRequiresPOST(t *testing.T) {
	e := newImpEnv(t)
	wantStatus(t, e.as("rw", "GET", impBase+"scratch/import", nil), 405)
	wantStatus(t, e.as("rw", "POST", impBase+"scratch/export", nil), 405)
}

func TestExportEnv(t *testing.T) {
	e := newImpEnv(t)
	w := e.as("rw", "GET", impBase+"dev/export", nil)
	wantStatus(t, w, 200)
	if ct := w.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); cd != `attachment; filename="envpin-dev.env"` {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	body := w.Body.String()
	if !strings.HasPrefix(body, "# ep export of workspace \"dev\" - contains clear-text secrets\n") {
		t.Fatalf("header missing:\n%s", body)
	}
	if !strings.Contains(body, "1 note(s) not exported") {
		t.Fatalf("notes comment missing:\n%s", body)
	}
	if strings.Contains(body, valNote) || strings.Contains(body, "Meeting") {
		t.Fatalf("note exported:\n%s", body)
	}
	es, err := dotenv.Parse(w.Body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, en := range es {
		got[en.Key] = en.Value
	}
	want := map[string]string{"DB_PASSWORD": valDBPass, "LOG_LEVEL": valLevel, "OLD_KEY": valExpired, "FUTURE_KEY": "future-secret-value-123"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	// real values, never masked
	if strings.Contains(body, "********") {
		t.Fatal("masked value in export")
	}

	evs := e.auditEvents(store.AuditFilter{Action: "export", Limit: 5})
	if len(evs) != 1 || evs[0].Result != "ok" || evs[0].Detail != "format=env count=4" || evs[0].Workspace != "dev" {
		t.Fatalf("audit = %+v", evs)
	}
	e.assertNoValuesInAudit()
}

func TestExportFilters(t *testing.T) {
	e := newImpEnv(t)
	get := func(q string) map[string]string {
		w := e.as("admin", "GET", impBase+"dev/export"+q, nil)
		wantStatus(t, w, 200)
		es, err := dotenv.Parse(w.Body.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]string{}
		for _, en := range es {
			m[en.Key] = en.Value
		}
		return m
	}
	keys := func(m map[string]string) []string {
		var k []string
		for key := range m {
			k = append(k, key)
		}
		sort.Strings(k)
		return k
	}
	if got := keys(get("?tag=backend")); !reflect.DeepEqual(got, []string{"DB_PASSWORD", "LOG_LEVEL", "OLD_KEY"}) {
		t.Fatalf("tag=backend: %v", got)
	}
	// tags are ANDed
	if got := keys(get("?tag=backend&tag=prod")); !reflect.DeepEqual(got, []string{"DB_PASSWORD"}) {
		t.Fatalf("tag AND: %v", got)
	}
	if got := keys(get("?tag=nope")); len(got) != 0 {
		t.Fatalf("tag=nope: %v", got)
	}
	if got := keys(get("?type=note")); len(got) != 0 { // env holds secrets only
		t.Fatalf("type=note env: %v", got)
	}
	if got := keys(get("?type=secret&format=env")); len(got) != 4 {
		t.Fatalf("type=secret: %v", got)
	}
}

func TestExportJSON(t *testing.T) {
	e := newImpEnv(t)
	w := e.as("rw", "GET", impBase+"dev/export?format=json", nil)
	wantStatus(t, w, 200)
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); cd != `attachment; filename="envpin-dev.json"` {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	doc := decode[wire.ItemList](t, w)
	if doc.Workspace != "dev" || doc.Count != 5 || len(doc.Items) != 5 {
		t.Fatalf("doc = %+v", doc)
	}
	byKey := map[string]wire.Item{}
	for _, it := range doc.Items {
		byKey[it.Key] = it
	}
	if it := byKey["DB_PASSWORD"]; it.Value != valDBPass || it.Masked || it.Description != "Main Postgres" || !reflect.DeepEqual(it.Tags, []string{"backend", "prod"}) {
		t.Fatalf("DB_PASSWORD = %+v", it)
	}
	if it := byKey["OLD_KEY"]; !it.Expired || it.ExpiresAt == nil || it.Value != valExpired {
		t.Fatalf("OLD_KEY = %+v", it)
	}
	if it := byKey["Meeting notes"]; it.Type != "note" || it.Value != valNote {
		t.Fatalf("note = %+v", it)
	}
	if it := byKey["FUTURE_KEY"]; it.Expired {
		t.Fatalf("FUTURE_KEY flagged expired")
	}
	evs := e.auditEvents(store.AuditFilter{Action: "export", Limit: 5})
	if len(evs) != 1 || evs[0].Detail != "format=json count=5" {
		t.Fatalf("audit = %+v", evs)
	}
	// filters apply to json too
	w = e.as("rw", "GET", impBase+"dev/export?format=json&type=note&tag=backend", nil)
	wantStatus(t, w, 200)
	if d := decode[wire.ItemList](t, w); d.Count != 1 || d.Items[0].Key != "Meeting notes" {
		t.Fatalf("filtered = %+v", d)
	}
	e.assertNoValuesInAudit()
}

func TestExportPermissions(t *testing.T) {
	e := newImpEnv(t)
	cases := []struct {
		who, ws string
		status  int
	}{
		{"admin", "dev", 200},
		{"rw", "dev", 200},
		{"ro", "dev", 200},
		{"rotok", "dev", 200},
		{"rw", "prod", 200},
		{"runonly", "dev", 403},
		{"narrow", "dev", 404},
		{"narrow", "prod", 200},
		{"nadmin", "prod", 404},
		{"ro", "prod", 404},
		{"expired", "dev", 401},
		{"revoked", "dev", 401},
		{"none", "dev", 401},
		{"rw", "nonexistent", 404},
	}
	for _, c := range cases {
		for _, f := range []string{"env", "json"} {
			w := e.as(c.who, "GET", impBase+c.ws+"/export?format="+f, nil)
			if w.Code != c.status {
				t.Errorf("%s %s %s: status %d, want %d", c.who, c.ws, f, w.Code, c.status)
				continue
			}
			if c.status == 403 {
				wantError(t, w, 403, "forbidden")
				if strings.Contains(w.Body.String(), valDBPass) {
					t.Errorf("value in 403 body")
				}
			}
		}
	}
	denied := hasEvent(e.auditEvents(store.AuditFilter{Action: "export", Limit: 100}), "export", "denied")
	if denied == nil {
		t.Fatal("no denied export event")
	}
	e.assertNoValuesInAudit()
}

func TestExportBadParams(t *testing.T) {
	e := newImpEnv(t)
	wantError(t, e.as("rw", "GET", impBase+"dev/export?format=yaml", nil), 400, "bad_request")
	wantError(t, e.as("rw", "GET", impBase+"dev/export?type=weird", nil), 400, "bad_request")
}

func TestExportEmptyWorkspace(t *testing.T) {
	e := newImpEnv(t)
	w := e.as("rw", "GET", impBase+"scratch/export", nil)
	wantStatus(t, w, 200)
	if es, err := dotenv.Parse(w.Body.Bytes()); err != nil || len(es) != 0 {
		t.Fatalf("%v %v", es, err)
	}
	w = e.as("rw", "GET", impBase+"scratch/export?format=json", nil)
	wantStatus(t, w, 200)
	if d := decode[wire.ItemList](t, w); d.Count != 0 || d.Items == nil {
		t.Fatalf("%+v", d)
	}
}

// SPEC section 11: a 50-line .env imported and exported back gives the same variables.
func TestAcceptanceEnvRoundTrip(t *testing.T) {
	e := newImpEnv(t)
	src := realisticEnv(t)
	if n := strings.Count(string(src), "\n"); n < 50 {
		t.Fatalf("fixture has %d lines, want at least 50", n)
	}
	want, err := dotenv.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range want {
		e.secrets = append(e.secrets, en.Value)
	}

	w := e.importAs("admin", "scratch", "", string(src))
	wantStatus(t, w, 200)
	res := decode[wire.ImportResult](t, w)
	if len(res.Imported) != len(want) || len(res.Skipped) != 0 {
		t.Fatalf("imported %d of %d: %+v", len(res.Imported), len(want), res)
	}

	w = e.as("admin", "GET", impBase+"scratch/export?format=env", nil)
	wantStatus(t, w, 200)
	got, err := dotenv.Parse(w.Body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	toMap := func(es []dotenv.Entry) map[string]string {
		m := map[string]string{}
		for _, en := range es {
			m[en.Key] = en.Value
		}
		return m
	}
	wm, gm := toMap(want), toMap(got)
	if !reflect.DeepEqual(wm, gm) {
		for k, v := range wm {
			if gm[k] != v {
				t.Errorf("%s: %q != %q", k, gm[k], v)
			}
		}
		t.Fatalf("maps differ (%d vs %d)", len(wm), len(gm))
	}
	// spot checks on the tricky ones
	for k, v := range map[string]string{
		"JWT_SECRET":         `s3cr3t#with#hashes and $dollars and \backslashes`,
		"API_TOKEN":          "abc123#not-a-comment",
		"DB_POOL_SIZE":       "20",
		"PADDED_VALUE":       "padded value",
		"MULTI_LINE_ESCAPED": "line one\nline two\nline three",
		"GREETING":           "Hello, \"world\"!\tTab and \\ backslash and $HOME",
	} {
		if gm[k] != v {
			t.Errorf("%s = %q, want %q", k, gm[k], v)
		}
	}
	if !strings.HasPrefix(gm["TLS_PRIVATE_KEY"], "-----BEGIN PRIVATE KEY-----\nMII") || !strings.HasSuffix(gm["TLS_PRIVATE_KEY"], "-----END PRIVATE KEY-----") {
		t.Fatalf("PEM = %q", gm["TLS_PRIVATE_KEY"])
	}
	// Exporting again gives the identical file (deterministic).
	w2 := e.as("admin", "GET", impBase+"scratch/export?format=env", nil)
	if w2.Body.String() != w.Body.String() {
		t.Fatal("export is not deterministic")
	}
	e.assertNoValuesInAudit()
}

// Export json, import into a new workspace: identical items.
func TestAcceptanceJSONRoundTrip(t *testing.T) {
	e := newImpEnv(t)
	e.must(e.st.CreateWorkspace("copy"))
	w := e.as("admin", "GET", impBase+"dev/export?format=json", nil)
	wantStatus(t, w, 200)
	exported := w.Body.String()

	w = e.importAs("admin", "copy", "?format=json", exported)
	wantStatus(t, w, 200)
	res := decode[wire.ImportResult](t, w)
	if len(res.Imported) != 5 {
		t.Fatalf("%+v", res)
	}
	norm := func(m map[string]store.Item) map[string]store.Item {
		out := map[string]store.Item{}
		for k, it := range m {
			it.Version, it.CreatedAt, it.UpdatedAt, it.UpdatedBy = 0, time.Time{}, time.Time{}, ""
			if it.ExpiresAt != nil {
				x := it.ExpiresAt.UTC().Truncate(time.Millisecond)
				it.ExpiresAt = &x
			}
			out[k] = it
		}
		return out
	}
	if a, b := norm(e.wsItems("dev")), norm(e.wsItems("copy")); !reflect.DeepEqual(a, b) {
		t.Fatalf("items differ:\n%+v\n%+v", a, b)
	}
	// and the document form re-exports identically (modulo server-managed fields)
	w = e.as("admin", "GET", impBase+"copy/export?format=json", nil)
	var d1, d2 wire.ItemList
	_ = json.Unmarshal([]byte(exported), &d1)
	_ = json.Unmarshal(w.Body.Bytes(), &d2)
	if d1.Count != d2.Count {
		t.Fatalf("counts %d %d", d1.Count, d2.Count)
	}
}

func TestImportConcurrentSkipsOnlyOnce(t *testing.T) {
	e := newImpEnv(t)
	done := make(chan *httptest.ResponseRecorder, 8)
	for i := 0; i < 8; i++ {
		go func() {
			r := httptest.NewRequest("POST", impBase+"scratch/import", strings.NewReader("RACE_KEY=v-race-1\n"))
			r.Header.Set("Authorization", "Bearer "+e.tokens["rw"])
			w := httptest.NewRecorder()
			e.h.ServeHTTP(w, r)
			done <- w
		}()
	}
	imported := 0
	for i := 0; i < 8; i++ {
		w := <-done
		if w.Code != http.StatusOK {
			t.Fatalf("status %d", w.Code)
		}
		var res wire.ImportResult
		_ = json.Unmarshal(w.Body.Bytes(), &res)
		imported += len(res.Imported)
	}
	if imported != 1 {
		t.Fatalf("imported %d times, want exactly once", imported)
	}
	if it := e.wsItems("scratch")["RACE_KEY"]; it.Version != 1 {
		t.Fatalf("version %d", it.Version)
	}
}
