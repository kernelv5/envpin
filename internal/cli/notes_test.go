package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/secfile"
	"github.com/kernelv5/envpin/internal/store"
)

// TestT10EditorHelper is not a test: it is the fake editor. The CLI runs the test binary as
// $EDITOR with `-test.run=^TestT10EditorHelper$ -- <file>`; the behaviour comes from env vars.
func TestT10EditorHelper(t *testing.T) {
	n := len(os.Args)
	if n < 3 || os.Args[n-2] != "--" || os.Getenv("T10_EDITOR_MODE") == "" {
		return // running as a normal test: do nothing
	}
	path := os.Args[n-1]
	initial, _ := os.ReadFile(path)
	private, _ := secfile.IsPrivate(path)
	content := os.Getenv("T10_EDITOR_CONTENT")
	mode := os.Getenv("T10_EDITOR_MODE")
	switch mode {
	case "write", "fail":
		_ = os.WriteFile(path, []byte(content), 0o600)
	case "append":
		_ = os.WriteFile(path, append(initial, content...), 0o600)
	}
	// The log is written last, so a reader that waits for it knows the edit is on disk.
	if logPath := os.Getenv("T10_EDITOR_LOG"); logPath != "" {
		rec, _ := json.Marshal(map[string]any{"path": path, "initial": string(initial), "private": private})
		_ = os.WriteFile(logPath, rec, 0o600)
	}
	if mode == "fail" {
		os.Exit(3)
	}
	os.Exit(0)
}

type editorRun struct {
	Path    string `json:"path"`
	Initial string `json:"initial"`
	Private bool   `json:"private"`
}

// t10Editor points $EDITOR at the fake editor and returns a func reading what it recorded.
func t10Editor(t *testing.T, mode, content string) func() (editorRun, bool) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "editor.log")
	t.Setenv("EDITOR", `"`+exe+`" -test.run=^TestT10EditorHelper$ --`)
	t.Setenv("T10_EDITOR_MODE", mode)
	t.Setenv("T10_EDITOR_CONTENT", content)
	t.Setenv("T10_EDITOR_LOG", logPath)
	return func() (editorRun, bool) {
		data, err := os.ReadFile(logPath)
		if err != nil {
			return editorRun{}, false
		}
		var r editorRun
		if err := json.Unmarshal(data, &r); err != nil {
			t.Fatalf("editor log: %v", err)
		}
		return r, true
	}
}

// t10NoTempLeft asserts the editor's temp file is gone and nothing else is left behind.
func t10NoTempLeft(t *testing.T, e *t10Env, ran editorRun) {
	t.Helper()
	if ran.Path != "" {
		if _, err := os.Stat(ran.Path); !os.IsNotExist(err) {
			t.Errorf("temp file %s still exists (err %v)", ran.Path, err)
		}
	}
	left, _ := os.ReadDir(e.tmp)
	for _, f := range left {
		t.Errorf("leftover in temp dir: %s", f.Name())
	}
}

func TestNotesAdd(t *testing.T) {
	e := newT10Env(t)
	ran := t10Editor(t, "write", "# Runbook\r\nStep 1: *restart* it\r\n```sh\r\nmake up\r\n```\r\n")

	out, errs := t10Must(t, "", "notes", "add", "Prod", "runbook", "--tag", "ops", "--tag", "prod", "--desc", "How to deploy")
	if want := `Created note "Prod runbook" (version 1) in workspace "dev".` + "\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	t10NoLeak(t, "notes add", []string{"restart", "make up"}, out, errs)

	it := e.item("Prod runbook")
	wantBody := "# Runbook\nStep 1: *restart* it\n```sh\nmake up\n```\n"
	if it.Type != store.TypeNote || it.Value != wantBody || !it.Sensitive {
		t.Errorf("stored note = %+v (want body %q)", it, wantBody)
	}
	if strings.Join(it.Tags, ",") != "ops,prod" || it.Description != "How to deploy" {
		t.Errorf("tags/desc = %v / %q", it.Tags, it.Description)
	}
	r, ok := ran()
	if !ok {
		t.Fatal("editor did not run")
	}
	if r.Initial != "" {
		t.Errorf("add should start from an empty file, got %q", r.Initial)
	}
	if !r.Private {
		t.Error("temp file was not owner-only while the editor ran")
	}
	if !strings.HasSuffix(r.Path, ".md") {
		t.Errorf("temp file %s should be .md", r.Path)
	}
	t10NoTempLeft(t, e, r)
}

func TestNotesAddAborts(t *testing.T) {
	tests := []struct {
		name, mode, content, wantErr string
	}{
		{"empty content", "write", "", "note not saved"},
		{"whitespace only", "write", " \r\n\t\n", "note not saved"},
		{"untouched", "none", "", "note not saved"},
		{"editor fails", "fail", "partial secret text", "editor"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newT10Env(t)
			ran := t10Editor(t, tt.mode, tt.content)
			out, errs, msg := t10Fail(t, "", "notes", "add", "Draft")
			if !strings.Contains(msg, tt.wantErr) {
				t.Errorf("error = %q, want %q", msg, tt.wantErr)
			}
			t10NoLeak(t, "abort", []string{"partial secret text"}, out, errs, msg)
			if e.hasItem("Draft") {
				t.Error("a note was created")
			}
			r, ok := ran()
			if !ok {
				t.Fatal("editor did not run")
			}
			t10NoTempLeft(t, e, r)
		})
	}
}

func TestNotesEditorNotFound(t *testing.T) {
	e := newT10Env(t)
	t.Setenv("EDITOR", "definitely-not-an-editor-xyz")
	_, _, msg := t10Fail(t, "", "notes", "add", "Draft")
	if !strings.Contains(msg, "not found") || !strings.Contains(msg, "EDITOR") {
		t.Errorf("error = %q", msg)
	}
	t10NoTempLeft(t, e, editorRun{})
}

func TestNotesAddExistingAndPermissions(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "Existing", Type: store.TypeNote, Value: "original body text", Sensitive: true})
	e.seed(store.Item{Key: "A_SECRET", Value: "secret-value-123456", Sensitive: true})
	ran := t10Editor(t, "write", "replacement text")

	for _, title := range []string{"Existing", "A_SECRET"} {
		_, _, msg := t10Fail(t, "", "notes", "add", title)
		if !strings.Contains(msg, "already exists") {
			t.Errorf("add %s error = %q", title, msg)
		}
	}
	if _, ok := ran(); ok {
		t.Error("the editor should not open when the note already exists")
	}
	if e.item("Existing").Value != "original body text" {
		t.Error("existing note was overwritten")
	}

	e.login(e.readOnly)
	_, _, msg := t10Fail(t, "", "notes", "add", "Fresh")
	if !strings.Contains(msg, "read-only") || e.hasItem("Fresh") {
		t.Errorf("read-only token: error %q, created=%v", msg, e.hasItem("Fresh"))
	}
	t10NoTempLeft(t, e, func() editorRun { r, _ := ran(); return r }())

	e.login(e.runOnly)
	_, _, msg = t10Fail(t, "", "notes", "add", "Fresh")
	if !strings.Contains(msg, "run-only") {
		t.Errorf("run-only error = %q", msg)
	}
}

func TestNotesEdit(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "Meeting", Type: store.TypeNote, Value: "# Meeting\nagenda one\n", Sensitive: true, Tags: []string{"work"}, Description: "weekly"})
	ran := t10Editor(t, "append", "agenda two\n")

	e.resetRequests()
	out, errs := t10Must(t, "", "notes", "edit", "Meeting")
	if want := `Updated note "Meeting" (version 2) in workspace "dev".` + "\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	t10NoLeak(t, "notes edit", []string{"agenda"}, out, errs)
	it := e.item("Meeting")
	if it.Value != "# Meeting\nagenda one\nagenda two\n" || it.Type != store.TypeNote {
		t.Errorf("body = %q", it.Value)
	}
	if strings.Join(it.Tags, ",") != "work" || it.Description != "weekly" || !it.Sensitive {
		t.Errorf("edit lost metadata: %+v", it)
	}
	r, ok := ran()
	if !ok {
		t.Fatal("editor did not run")
	}
	if r.Initial != "# Meeting\nagenda one\n" {
		t.Errorf("editor started with %q, want the current body", r.Initial)
	}
	if !r.Private {
		t.Error("temp file was not owner-only")
	}
	t10NoTempLeft(t, e, r)
	// Reading the body into an editor is a logged reveal.
	revealed := false
	for _, req := range e.seen() {
		if strings.Contains(req, "reveal=true") {
			revealed = true
		}
	}
	if !revealed {
		t.Errorf("edit should fetch the body with reveal=true, requests: %v", e.seen())
	}

	// New tags and description replace the old ones.
	t10Must(t, "", "notes", "edit", "Meeting", "--tag", "a", "--tag", "b", "--desc", "new desc")
	it = e.item("Meeting")
	if strings.Join(it.Tags, ",") != "a,b" || it.Description != "new desc" || it.Version != 3 {
		t.Errorf("after flags: %+v", it)
	}
}

func TestNotesEditNoChange(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "Meeting", Type: store.TypeNote, Value: "# Meeting\nbody\n", Sensitive: true, Tags: []string{"work"}})
	t10Editor(t, "none", "")
	out, _ := t10Must(t, "", "notes", "edit", "Meeting")
	if !strings.Contains(out, "No changes") {
		t.Errorf("output = %q", out)
	}
	if e.item("Meeting").Version != 1 {
		t.Error("an unchanged edit created a new version")
	}
	// Same body but new tags is still a change.
	t10Must(t, "", "notes", "edit", "Meeting", "--tag", "personal")
	if it := e.item("Meeting"); it.Version != 2 || strings.Join(it.Tags, ",") != "personal" {
		t.Errorf("tag-only edit: %+v", it)
	}
}

func TestNotesEditErrors(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "Meeting", Type: store.TypeNote, Value: "# Meeting\nbody\n", Sensitive: true})
	e.seed(store.Item{Key: "A_SECRET", Value: "secret-value-123456", Sensitive: true})
	ran := t10Editor(t, "write", "")

	_, _, msg := t10Fail(t, "", "notes", "edit", "Nope")
	if !strings.Contains(msg, "not found") || !strings.Contains(msg, "notes add") {
		t.Errorf("missing note error = %q", msg)
	}
	_, _, msg = t10Fail(t, "", "notes", "edit", "A_SECRET")
	if !strings.Contains(msg, "not a note") {
		t.Errorf("edit secret error = %q", msg)
	}
	if _, ok := ran(); ok {
		t.Error("the editor opened although the edit could not succeed")
	}

	// Clearing the body aborts and keeps the old text.
	_, _, msg = t10Fail(t, "", "notes", "edit", "Meeting")
	if !strings.Contains(msg, "note not saved") {
		t.Errorf("empty edit error = %q", msg)
	}
	if e.item("Meeting").Value != "# Meeting\nbody\n" {
		t.Error("an aborted edit changed the note")
	}
	r, _ := ran()
	t10NoTempLeft(t, e, r)

	e.login(e.runOnly)
	_, _, msg = t10Fail(t, "", "notes", "edit", "Meeting")
	if !strings.Contains(msg, "run-only") {
		t.Errorf("run-only error = %q", msg)
	}
}

func TestSplitCommandLine(t *testing.T) {
	tests := []struct {
		in      string
		want    []string
		wantErr bool
	}{
		{"vim", []string{"vim"}, false},
		{"code --wait", []string{"code", "--wait"}, false},
		{"  code   --wait  ", []string{"code", "--wait"}, false},
		{`"C:\Program Files\Notepad++\notepad++.exe" -multiInst`, []string{`C:\Program Files\Notepad++\notepad++.exe`, "-multiInst"}, false},
		{`emacsclient -a ''`, []string{"emacsclient", "-a", ""}, false},
		{`sh -c 'vim "$1"'`, []string{"sh", "-c", `vim "$1"`}, false},
		{`C:\tools\vim.exe`, []string{`C:\tools\vim.exe`}, false},
		{`"unterminated`, nil, true},
		{"", nil, false},
	}
	for _, tt := range tests {
		got, err := splitCommandLine(tt.in)
		if (err != nil) != tt.wantErr {
			t.Errorf("%q: err = %v", tt.in, err)
			continue
		}
		if !tt.wantErr && !reflect.DeepEqual(got, tt.want) && !(len(got) == 0 && len(tt.want) == 0) {
			t.Errorf("%q: got %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestEditorCommandPrecedence(t *testing.T) {
	def := "vi"
	if runtime.GOOS == "windows" {
		def = "notepad"
	}
	tests := []struct {
		visual, editor string
		want           []string
	}{
		{"", "", []string{def}},
		{"", "nano", []string{"nano"}},
		{"vim", "nano", []string{"vim"}},
		{"  ", "nano -w", []string{"nano", "-w"}},
		{"code --wait", "", []string{"code", "--wait"}},
	}
	for _, tt := range tests {
		t.Setenv("VISUAL", tt.visual)
		t.Setenv("EDITOR", tt.editor)
		got, err := editorCommand()
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("VISUAL=%q EDITOR=%q: got %q, %v; want %q", tt.visual, tt.editor, got, err, tt.want)
		}
	}
	// An unquoted path with spaces that exists is one program.
	dir := t.TempDir()
	prog := filepath.Join(dir, "my editor.exe")
	if err := os.WriteFile(prog, []byte("x"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VISUAL", prog)
	if got, _ := editorCommand(); len(got) != 1 || got[0] != prog {
		t.Errorf("path with spaces split: %q", got)
	}
	t.Setenv("VISUAL", `"unterminated`)
	if _, err := editorCommand(); err == nil {
		t.Error("unparseable $VISUAL accepted")
	}
}

func TestNormalizeNoteBody(t *testing.T) {
	tests := []struct{ in, want string }{
		{"a\r\nb\r\n", "a\nb\n"},
		{"\ufeff# Title\n", "# Title\n"},
		{"plain", "plain"},
		{"lone\rcr", "lone\rcr"},
	}
	for _, tt := range tests {
		if got := normalizeNoteBody(tt.in); got != tt.want {
			t.Errorf("normalizeNoteBody(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestWipeAndRemove(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "note.md")
	alias := filepath.Join(dir, "alias.md")
	secret := strings.Repeat("TOP-SECRET-NOTE ", 5000) // spans several write chunks
	if err := os.WriteFile(path, []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, alias); err != nil {
		t.Skipf("hard links not supported here: %v", err)
	}
	wipeAndRemove(path)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("file not removed: %v", err)
	}
	// The alias shares the data blocks: it shows what was left on disk.
	data, err := os.ReadFile(alias)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != len(secret) {
		t.Fatalf("size changed: %d != %d", len(data), len(secret))
	}
	for i, b := range data {
		if b != 0 {
			t.Fatalf("byte %d not wiped", i)
		}
	}
	wipeAndRemove(filepath.Join(dir, "missing")) // must not panic
}
