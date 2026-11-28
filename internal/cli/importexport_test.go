package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/kernelv5/envpin/internal/dotenv"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
	"github.com/spf13/cobra"
)

func ieWrite(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func ieAsTTY(t *testing.T) {
	t.Helper()
	old := stdinIsTTY
	stdinIsTTY = func(*cobra.Command) bool { return true }
	t.Cleanup(func() { stdinIsTTY = old })
}

func ieMap(t *testing.T, data string) map[string]string {
	t.Helper()
	es, err := dotenv.Parse([]byte(data))
	if err != nil {
		t.Fatalf("parse: %v\n%s", err, data)
	}
	m := map[string]string{}
	for _, e := range es {
		m[e.Key] = e.Value
	}
	return m
}

func TestImportCommandEnv(t *testing.T) {
	e := newT10Env(t)
	f := ieWrite(t, ".env", "# c\nexport IMP_A=imp-value-aaa111\nIMP_B = 'imp value bbb'\n")
	out, errs := t10Must(t, "", "import", f)
	if out != "Imported 2, updated 0, skipped 0 into workspace \"dev\".\n" {
		t.Fatalf("stdout = %q", out)
	}
	t10NoLeak(t, "import", []string{"imp-value-aaa111", "imp value bbb"}, out, errs)
	if it := e.item("IMP_A"); it.Value != "imp-value-aaa111" || it.Type != "secret" || !it.Sensitive {
		t.Fatalf("IMP_A = %+v", it)
	}
	if reqs := e.seen(); !containsReq(reqs, "POST /api/v1/workspaces/dev/import?format=env") {
		t.Fatalf("requests = %v", reqs)
	}

	// Second run: everything exists.
	out, _ = t10Must(t, "", "import", f)
	if out != "Imported 0, updated 0, skipped 2 (already exist; use --overwrite) into workspace \"dev\".\n" {
		t.Fatalf("stdout = %q", out)
	}
	// --overwrite with --tag, --verbose lists keys but never values.
	out, _ = t10Must(t, "", "import", f, "--overwrite", "--tag", "one", "--tag", "two", "--verbose")
	if !strings.HasPrefix(out, "Imported 0, updated 2, skipped 0 into workspace") || !strings.Contains(out, "updated   IMP_A") || !strings.Contains(out, "updated   IMP_B") {
		t.Fatalf("stdout = %q", out)
	}
	t10NoLeak(t, "verbose", []string{"imp-value-aaa111", "imp value bbb"}, out)
	if it := e.item("IMP_B"); it.Version != 2 || !reflect.DeepEqual(it.Tags, []string{"one", "two"}) {
		t.Fatalf("IMP_B = %+v", it)
	}
}

// fetched reports whether any export or import request reached the server (the version probe does not count).
func (e *t10Env) fetched() bool {
	for _, r := range e.seen() {
		if strings.Contains(r, "/export") || strings.Contains(r, "/import") {
			return true
		}
	}
	return false
}

func containsReq(reqs []string, prefix string) bool {
	for _, r := range reqs {
		if strings.HasPrefix(r, prefix) {
			return true
		}
	}
	return false
}

func TestImportCommandJSONAndDetection(t *testing.T) {
	e := newT10Env(t)
	// .json extension
	f := ieWrite(t, "vars.json", `{"J_ONE":"json-one-value","J_TWO":"json-two-value"}`)
	out, _ := t10Must(t, "", "import", f, "--json")
	var res wire.ImportResult
	t10JSON(t, out, &res)
	if !reflect.DeepEqual(res.Imported, []string{"J_ONE", "J_TWO"}) || res.Workspace != "dev" {
		t.Fatalf("%+v", res)
	}
	if !containsReq(e.seen(), "POST /api/v1/workspaces/dev/import?format=json") {
		t.Fatalf("requests = %v", e.seen())
	}
	// unknown extension: detected by the server
	f = ieWrite(t, "dump.txt", `[{"key":"J_THREE","value":"three-val","sensitive":false,"tags":["x"],"type":"secret"}]`)
	t10Must(t, "", "import", f)
	if it := e.item("J_THREE"); it.Sensitive || it.Value != "three-val" || !reflect.DeepEqual(it.Tags, []string{"x"}) {
		t.Fatalf("J_THREE = %+v", it)
	}
	f = ieWrite(t, "plain.txt", "T_ENV=from-env-text\n")
	t10Must(t, "", "import", f)
	if !e.hasItem("T_ENV") {
		t.Fatal("T_ENV missing")
	}
}

func TestImportCommandErrors(t *testing.T) {
	e := newT10Env(t)
	bad := ieWrite(t, "bad.env", "GOOD=1\n1BAD=never-echo-me-123\nOTHER=\"unterminated-never-echo\n")
	_, errs, msg := t10Fail(t, "", "import", bad)
	if !strings.Contains(msg, "line 2") {
		t.Fatalf("message = %q", msg)
	}
	t10NoLeak(t, "import error", []string{"never-echo-me-123", "unterminated-never-echo"}, msg, errs)
	if e.hasItem("GOOD") {
		t.Fatal("GOOD imported although the file is invalid")
	}

	dir := t.TempDir()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"import", filepath.Join(dir, "nope.env")}, "cannot read"},
		{[]string{"import", dir}, "directory"},
		{[]string{"import", ieWrite(t, "empty.env", "")}, "empty"},
		{[]string{"import"}, "accepts 1 arg"},
	} {
		_, _, msg := t10Fail(t, "", tc.args...)
		if !strings.Contains(msg, tc.want) {
			t.Errorf("%v: message %q lacks %q", tc.args, msg, tc.want)
		}
	}
}

func TestImportCommandPermissions(t *testing.T) {
	e := newT10Env(t)
	f := ieWrite(t, "p.env", "PERM_A=perm-value-1\n")
	for name, tok := range map[string]string{"read-only": e.readOnly, "run-only": e.runOnly} {
		e.login(tok)
		_, _, msg := t10Fail(t, "", "import", f)
		if !strings.Contains(strings.ToLower(msg), "read-only") && !strings.Contains(strings.ToLower(msg), "run-only") && !strings.Contains(msg, "access") {
			t.Errorf("%s: message %q", name, msg)
		}
		if e.hasItem("PERM_A") {
			t.Fatalf("%s token wrote an item", name)
		}
	}
	e.login("")
	_, _, msg := t10Fail(t, "", "import", f)
	if !strings.Contains(msg, "ep login") {
		t.Fatalf("message = %q", msg)
	}
}

func TestExportCommandConfirmation(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "EXP_A", Value: "exp-value-aaa111", Sensitive: true})

	// No terminal and no --yes: refuse before any request.
	e.resetRequests()
	out, errs, msg := t10Fail(t, "y\n", "export")
	if !strings.Contains(msg, "--yes") || out != "" || !strings.Contains(errs, "CLEAR TEXT") {
		t.Fatalf("msg=%q out=%q err=%q", msg, out, errs)
	}
	if e.fetched() {
		t.Fatalf("requests made: %v", e.seen())
	}
	t10NoLeak(t, "refusal", []string{"exp-value-aaa111"}, out, errs, msg)

	// With a terminal: the answer decides.
	ieAsTTY(t)
	for _, ans := range []string{"n\n", "\n", "nope\n"} {
		e.resetRequests()
		out, errs, msg = t10Fail(t, ans, "export")
		if !strings.Contains(msg, "cancelled") || out != "" || !strings.Contains(errs, "[y/N]") || e.fetched() {
			t.Fatalf("answer %q: msg=%q out=%q err=%q reqs=%v", ans, msg, out, errs, e.seen())
		}
	}
	out, errs = t10Must(t, "y\n", "export")
	if !strings.Contains(errs, "CLEAR TEXT") || !strings.Contains(errs, "[y/N]") {
		t.Fatalf("stderr = %q", errs)
	}
	if m := ieMap(t, out); !reflect.DeepEqual(m, map[string]string{"EXP_A": "exp-value-aaa111"}) {
		t.Fatalf("stdout = %q", out)
	}
	if strings.Contains(errs, "exp-value-aaa111") {
		t.Fatal("value on stderr")
	}

	// --yes works without a terminal too.
	stdinIsTTY = func(*cobra.Command) bool { return false }
	out, errs = t10Must(t, "", "export", "--yes")
	if !strings.Contains(errs, "CLEAR TEXT") || strings.Contains(errs, "[y/N]") || !strings.Contains(out, "EXP_A=exp-value-aaa111") {
		t.Fatalf("out=%q err=%q", out, errs)
	}
}

func TestExportCommandFileOutput(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "FILE_A", Value: "file-value-aaa111", Sensitive: true, Tags: []string{"t1"}})
	e.seed(store.Item{Key: "FILE_B", Value: "file-value-bbb222", Sensitive: true})
	e.seed(store.Item{Key: "A note", Type: "note", Value: "note-body-text-111", Sensitive: true, Tags: []string{"t1"}})
	dir := t.TempDir()
	out := filepath.Join(dir, "x.env")

	stdout, stderr := t10Must(t, "", "export", "-o", out, "--yes")
	if strings.Contains(stdout, "file-value") || strings.Contains(stderr, "file-value") {
		t.Fatalf("value printed: %q %q", stdout, stderr)
	}
	if !strings.Contains(stdout, "Exported workspace \"dev\"") || !strings.Contains(stdout, out) {
		t.Fatalf("stdout = %q", stdout)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if m := ieMap(t, string(data)); !reflect.DeepEqual(m, map[string]string{"FILE_A": "file-value-aaa111", "FILE_B": "file-value-bbb222"}) {
		t.Fatalf("file = %q", data)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(out); st.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v", st.Mode().Perm())
		}
	}

	// existing file: refused before anything is fetched; --force overwrites.
	e.resetRequests()
	_, _, msg := t10Fail(t, "", "export", "-o", out, "--yes")
	if !strings.Contains(msg, "already exists") || !strings.Contains(msg, "--force") || e.fetched() {
		t.Fatalf("msg = %q reqs=%v", msg, e.seen())
	}
	t10Must(t, "", "export", "-o", out, "--yes", "--force", "--tag", "t1")
	data, _ = os.ReadFile(out)
	if m := ieMap(t, string(data)); !reflect.DeepEqual(m, map[string]string{"FILE_A": "file-value-aaa111"}) {
		t.Fatalf("forced file = %q", data)
	}

	// json with filters and --json report
	jf := filepath.Join(dir, "x.json")
	rep, _ := t10Must(t, "", "export", "--format", "json", "--type", "note", "-o", jf, "--yes", "--json")
	var r map[string]any
	t10JSON(t, rep, &r)
	if r["file"] != jf || r["format"] != "json" || r["workspace"] != "dev" {
		t.Fatalf("report = %v", r)
	}
	jd, _ := os.ReadFile(jf)
	var doc wire.ItemList
	t10JSON(t, string(jd), &doc)
	if doc.Count != 1 || doc.Items[0].Key != "A note" || doc.Items[0].Value != "note-body-text-111" {
		t.Fatalf("doc = %+v", doc)
	}
}

func TestExportCommandErrors(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "ERR_A", Value: "err-value-aaa111", Sensitive: true})
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"export", "--yes", "--format", "yaml"}, "--format"},
		{[]string{"export", "--yes", "--type", "weird"}, "--type"},
		{[]string{"export", "--yes", "extra"}, "unknown command"},
	} {
		e.resetRequests()
		_, _, msg := t10Fail(t, "", tc.args...)
		if !strings.Contains(msg, tc.want) || e.fetched() {
			t.Errorf("%v: %q", tc.args, msg)
		}
	}
	e.login(e.runOnly)
	out, errs, msg := t10Fail(t, "", "export", "--yes")
	if !strings.Contains(msg, "run-only") {
		t.Fatalf("msg = %q", msg)
	}
	t10NoLeak(t, "run-only", []string{"err-value-aaa111"}, out, errs, msg)
	e.login("")
	_, _, msg = t10Fail(t, "", "export", "--yes")
	if !strings.Contains(msg, "ep login") {
		t.Fatalf("msg = %q", msg)
	}
}

// SPEC 11 through the real CLI: import a 50-line .env, export it back, same variables.
func TestAcceptanceCLIRoundTrip(t *testing.T) {
	e := newT10Env(t)
	src, err := os.ReadFile("../dotenv/testdata/realistic.env")
	if err != nil {
		t.Fatal(err)
	}
	want := ieMap(t, string(src))
	if strings.Count(string(src), "\n") < 50 || len(want) < 30 {
		t.Fatalf("fixture too small: %d lines, %d vars", strings.Count(string(src), "\n"), len(want))
	}
	f := ieWrite(t, ".env", string(src))
	out, _ := t10Must(t, "", "import", f)
	if !strings.HasPrefix(out, "Imported "+strconv.Itoa(len(want))+", updated 0, skipped 0") {
		t.Fatalf("stdout = %q", out)
	}
	exp, _ := t10Must(t, "", "export", "--yes")
	if got := ieMap(t, exp); !reflect.DeepEqual(got, want) {
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s: %q != %q", k, got[k], v)
			}
		}
		t.Fatalf("maps differ: %d vs %d", len(got), len(want))
	}

	// JSON export into a new workspace gives identical items.
	if err := e.st.CreateWorkspace("copy"); err != nil {
		t.Fatal(err)
	}
	e.seed(store.Item{Key: "TAGGED", Value: "tagged-val-1", Sensitive: false, Tags: []string{"a", "b"}, Description: "desc here"})
	e.seed(store.Item{Key: "Some note", Type: "note", Value: "# heading\nbody", Sensitive: true, Tags: []string{"a"}})
	jf := filepath.Join(t.TempDir(), "dev.json")
	t10Must(t, "", "export", "--format", "json", "-o", jf, "--yes")
	t10Must(t, "", "import", jf, "-w", "copy")
	a, _ := e.st.QueryItems("dev", store.Query{})
	b, _ := e.st.QueryItems("copy", store.Query{})
	if len(a) != len(b) || len(a) != len(want)+2 {
		t.Fatalf("counts %d %d", len(a), len(b))
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.Key != y.Key || x.Value != y.Value || x.Type != y.Type || x.Sensitive != y.Sensitive || x.Description != y.Description || !reflect.DeepEqual(x.Tags, y.Tags) {
			t.Fatalf("item %d differs:\n%+v\n%+v", i, x, y)
		}
	}
}

func TestImportCommandWarningsAndUnchanged(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "A_NOTE", Type: "note", Value: "note-body-1", Sensitive: true})
	f := ieWrite(t, "w.env", "KEEP_ME=keep-value-1\nEMPTY_ONE=\nQUOTED_EMPTY=\"\"\nA_NOTE=secret-over-note\n")
	out, errs := t10Must(t, "", "import", f, "--overwrite")
	if out != "Imported 1, updated 0, skipped 1 into workspace \"dev\".\n" {
		t.Fatalf("stdout = %q", out)
	}
	for _, w := range []string{"Warning: EMPTY_ONE: empty value, skipped", "Warning: QUOTED_EMPTY: empty value, skipped", "Warning: A_NOTE exists as a note; not overwritten"} {
		if !strings.Contains(errs, w) {
			t.Errorf("stderr lacks %q: %q", w, errs)
		}
	}
	t10NoLeak(t, "warnings", []string{"keep-value-1", "secret-over-note", "note-body-1"}, out, errs)
	if e.hasItem("EMPTY_ONE") || e.item("A_NOTE").Type != "note" {
		t.Fatal("empty value stored or note changed")
	}

	// identical content again: unchanged, no new version
	out, _ = t10Must(t, "", "import", f, "--overwrite", "--verbose")
	if !strings.HasPrefix(out, "Imported 0, updated 0, unchanged 1, skipped 1 into workspace") || !strings.Contains(out, "unchanged KEEP_ME") {
		t.Fatalf("stdout = %q", out)
	}
	if e.item("KEEP_ME").Version != 1 {
		t.Fatalf("version = %d", e.item("KEEP_ME").Version)
	}
	// --json carries the new fields
	jo, _ := t10Must(t, "", "import", f, "--overwrite", "--json")
	var res wire.ImportResult
	t10JSON(t, jo, &res)
	if !reflect.DeepEqual(res.Unchanged, []string{"KEEP_ME"}) || len(res.Warnings) != 3 {
		t.Fatalf("%+v", res)
	}
}

func TestImportCommandUTF16(t *testing.T) {
	e := newT10Env(t)
	var raw []byte
	raw = append(raw, 0xFF, 0xFE)
	for _, u := range utf16.Encode([]rune("U16_KEY=u16-value-é\r\n")) {
		raw = append(raw, byte(u), byte(u>>8))
	}
	p := filepath.Join(t.TempDir(), "ps51.env")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t10Must(t, "", "import", p)
	if v := e.item("U16_KEY").Value; v != "u16-value-é" {
		t.Fatalf("U16_KEY = %q", v)
	}
}

func TestExportExampleDoesNotUseRedirect(t *testing.T) {
	out, _ := t10Must(t, "", "export", "--help")
	if strings.Contains(out, "> .env") || !strings.Contains(out, "-o .env") {
		t.Fatalf("help = %s", out)
	}
}

func TestTransferTimeoutIsRaised(t *testing.T) {
	if transferTimeout < 10*time.Minute {
		t.Fatalf("transferTimeout = %s", transferTimeout)
	}
}
