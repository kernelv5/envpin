package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/secfile"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
	"github.com/spf13/cobra"
)

// ---- 1. terminal escape sequences in values ----

const (
	escSensitive = "\x1b[2Jabcdefghijklmn"        // masked form starts with ESC[2J
	escPlain     = "\x1b[31mred\x1b[0m and\nmore" // non-sensitive, control characters everywhere
)

func t10StdoutTTY(t *testing.T, v bool) {
	t.Helper()
	old := stdoutIsTTY
	stdoutIsTTY = func(*cobra.Command) bool { return v }
	t.Cleanup(func() { stdoutIsTTY = old })
}

func noControl(s string) bool {
	for _, r := range s {
		if needsEscape(r) && r != '\n' { // table/value lines end in a newline
			return false
		}
	}
	return true
}

func TestGetSanitizesForTerminalAndMaskedOutput(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "H_ESC", Value: escSensitive, Sensitive: true})
	e.seed(store.Item{Key: "H_PLAIN", Value: escPlain, Sensitive: false})

	tests := []struct {
		name string
		key  string
		off  bool
		tty  bool
		want string // exact stdout
	}{
		{"masked, pipe", "H_ESC", false, false, `\x1b[2J********` + "\n"},
		{"masked, terminal", "H_ESC", false, true, `\x1b[2J********` + "\n"},
		{"security off, pipe: exact bytes", "H_ESC", true, false, escSensitive + "\n"},
		{"security off, terminal: sanitized", "H_ESC", true, true, `\x1b[2Jabcdefghijklmn` + "\n"},
		{"non-sensitive, pipe: exact bytes", "H_PLAIN", false, false, escPlain + "\n"},
		{"non-sensitive, terminal: sanitized", "H_PLAIN", false, true, `\x1b[31mred\x1b[0m and\nmore` + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t10StdoutTTY(t, tt.tty)
			if tt.off {
				t.Setenv("ENVPIN_SECURITY", "off")
			} else {
				t.Setenv("ENVPIN_SECURITY", "")
			}
			out, errs := t10Must(t, "", "secrets", "get", tt.key)
			if out != tt.want {
				t.Errorf("stdout = %q, want %q", out, tt.want)
			}
			if tt.tty || !tt.off && tt.key == "H_ESC" {
				if strings.ContainsRune(out, 0x1b) {
					t.Errorf("raw ESC reached the terminal: %q", out)
				}
			}
			_ = errs
		})
	}

	// --json is always exact.
	t10StdoutTTY(t, true)
	t.Setenv("ENVPIN_SECURITY", "off")
	out, _ := t10Must(t, "", "secrets", "get", "H_ESC", "--json")
	var it wire.Item
	t10JSON(t, out, &it)
	if it.Value != escSensitive {
		t.Errorf("--json value = %q, want exact bytes", it.Value)
	}
}

func TestShowAndHistorySanitizeValues(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "H_ESC", Value: escSensitive, Sensitive: true})
	e.seed(store.Item{Key: "H_PLAIN", Value: escPlain, Sensitive: false})
	e.seed(store.Item{Key: "H_ESC", Value: escSensitive + "2", Sensitive: true})
	e.seed(store.Item{Key: "Note\u202eevil", Type: store.TypeNote, Value: "\x1b[2Jnote body goes here", Sensitive: false})

	for _, tty := range []bool{false, true} { // tables are sanitized regardless of the terminal
		t10StdoutTTY(t, tty)
		for _, off := range []string{"", "off"} {
			t.Setenv("ENVPIN_SECURITY", off)
			for _, args := range [][]string{{"show"}, {"secrets", "history", "H_ESC"}, {"show", "--type", "note"}} {
				out, errs := t10Must(t, "", args...)
				if !noControl(out) || !noControl(errs) {
					t.Errorf("tty=%v security=%q %v: control characters in output:\n%q", tty, off, args, out)
				}
				if args[0] == "show" && len(args) == 1 && !strings.Contains(out, `\x1b[2J`) {
					t.Errorf("tty=%v security=%q: expected the visible escape \\x1b[2J in:\n%s", tty, off, out)
				}
			}
		}
	}

	// A table row keeps its shape: one line per item, even for a multi-line value.
	t.Setenv("ENVPIN_SECURITY", "off")
	out, _ := t10Must(t, "", "show")
	if got := len(strings.Split(strings.TrimSpace(out), "\n")); got != 4 { // header + 3 items
		t.Errorf("show printed %d lines:\n%s", got, out)
	}

	// --json stays exact.
	out, _ = t10Must(t, "", "show", "--json")
	var l wire.ItemList
	t10JSON(t, out, &l)
	found := false
	for _, it := range l.Items {
		if it.Key == "H_PLAIN" && it.Value == escPlain {
			found = true
		}
	}
	if !found {
		t.Errorf("show --json lost the exact value:\n%s", out)
	}
	out, _ = t10Must(t, "", "secrets", "history", "H_ESC", "--json")
	var vs wire.Versions
	t10JSON(t, out, &vs)
	if len(vs.Versions) != 2 || vs.Versions[1].Value != escSensitive {
		t.Errorf("history --json = %+v", vs.Versions)
	}
}

func TestTableCell(t *testing.T) {
	tests := []struct {
		in   string
		max  int
		want string
	}{
		{"plain", 10, "plain"},
		{"\x1b[2Jabcd", 40, `\x1b[2Jabcd`},
		{"a\x1b[0mb\nsecond", 40, `a\x1b[0mb…`},
		{"abc\u202edef", 40, `abc\u202edef`},
		{"\x1b[31m" + strings.Repeat("x", 100), 5, `\x1b[31m…`},
	}
	for _, tt := range tests {
		if got := tableCell(tt.in, tt.max); got != tt.want {
			t.Errorf("tableCell(%q,%d) = %q, want %q", tt.in, tt.max, got, tt.want)
		}
	}
}

func TestCopyMessageSanitizesKey(t *testing.T) {
	e := newT10Env(t)
	t10Clipboard(t)
	e.seed(store.Item{Key: "Note\u202e\u2028x", Type: store.TypeNote, Value: "body text 12345", Sensitive: true})
	out, _ := t10Must(t, "", "copy", "Note\u202e\u2028x")
	if !noControl(out) || strings.ContainsAny(out, "\u202e\u2028") {
		t.Errorf("copy message has control characters: %q", out)
	}
}

// ---- 2. Notepad ----

// t10AsNotepad makes the fake editor count as the built-in default Notepad.
func t10AsNotepad(t *testing.T, tty bool) {
	t.Helper()
	old, oldTTY := chooseEditor, stdinIsTTY
	chooseEditor = func() (editorChoice, error) {
		argv, _, err := editorCommandInfo()
		return editorChoice{argv: argv, notepad: true}, err
	}
	stdinIsTTY = func(*cobra.Command) bool { return tty }
	t.Cleanup(func() { chooseEditor, stdinIsTTY = old, oldTTY })
}

// enterAfterEditor is a stdin that delivers Enter only once the fake editor has finished
// writing (its log file exists), like a user who presses Enter after saving.
type enterAfterEditor struct{ logPath string }

func (r enterAfterEditor) Read(p []byte) (int, error) {
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(r.logPath); err == nil {
			time.Sleep(50 * time.Millisecond)
			return copy(p, "\n"), nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return 0, io.EOF
}

func t10RunWithStdin(t *testing.T, stdin io.Reader, args ...string) (string, string, error) {
	t.Helper()
	root := NewRootCmd()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetIn(stdin)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), errb.String(), err
}

func TestNotesDefaultNotepadWaitsForEnter(t *testing.T) {
	e := newT10Env(t)
	// The fake editor writes the note and exits with status 3 at once, like the Windows 11
	// Notepad stub: a quick (even failing) exit must not be treated as an error.
	ran := t10Editor(t, "fail", "# Notepad note\nsaved text\n")
	t10AsNotepad(t, true)

	out, errs, err := t10RunWithStdin(t, enterAfterEditor{os.Getenv("T10_EDITOR_LOG")}, "notes", "add", "Pad")
	if err != nil {
		t.Fatalf("notes add: %v\n%s", err, errs)
	}
	if want := `Created note "Pad" (version 1) in workspace "dev".` + "\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	if !strings.Contains(errs, "Edit the note in Notepad, save it and close the window, then press Enter here") {
		t.Errorf("stderr lacks the instruction: %q", errs)
	}
	if strings.Contains(out, "press Enter") {
		t.Error("instruction must go to stderr")
	}
	if it := e.item("Pad"); it.Value != "# Notepad note\nsaved text\n" || it.Type != store.TypeNote {
		t.Errorf("stored = %+v", it)
	}
	r, ok := ran()
	if !ok || !r.Private {
		t.Errorf("editor ran=%v private=%v", ok, r.Private)
	}
	t10NoTempLeft(t, e, r)
	t10NoLeak(t, "notepad", []string{"saved text"}, out, errs)
}

func TestNotesDefaultNotepadEdit(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "Pad", Type: store.TypeNote, Value: "line one\n", Sensitive: true, Tags: []string{"x"}})
	ran := t10Editor(t, "append", "line two\n")
	t10AsNotepad(t, true)
	if _, errs, err := t10RunWithStdin(t, enterAfterEditor{os.Getenv("T10_EDITOR_LOG")}, "notes", "edit", "Pad"); err != nil {
		t.Fatalf("notes edit: %v\n%s", err, errs)
	}
	if it := e.item("Pad"); it.Value != "line one\nline two\n" || strings.Join(it.Tags, ",") != "x" || it.Version != 2 {
		t.Errorf("stored = %+v", it)
	}
	r, _ := ran()
	t10NoTempLeft(t, e, r)
}

func TestNotesDefaultNotepadNeedsTerminal(t *testing.T) {
	e := newT10Env(t)
	ran := t10Editor(t, "write", "should never be written")
	t10AsNotepad(t, false)
	_, _, msg := t10Fail(t, "\n", "notes", "add", "Pad")
	if !strings.Contains(msg, "EDITOR") || !strings.Contains(msg, "terminal") {
		t.Errorf("error = %q", msg)
	}
	if _, ok := ran(); ok {
		t.Error("the editor started without a terminal")
	}
	if e.hasItem("Pad") {
		t.Error("note created")
	}
	t10NoTempLeft(t, e, editorRun{})
}

func TestNotesDefaultNotepadNoEnterAborts(t *testing.T) {
	e := newT10Env(t)
	ran := t10Editor(t, "write", "text written before the abort")
	t10AsNotepad(t, true)
	_, _, msg := t10Fail(t, "", "notes", "add", "Pad") // stdin closed: no Enter
	if !strings.Contains(msg, "nothing was saved") || e.hasItem("Pad") {
		t.Errorf("error = %q, created=%v", msg, e.hasItem("Pad"))
	}
	r, _ := ran()
	t10NoTempLeft(t, e, r)
}

func TestNotesNotepadOnlyForTheBuiltInDefault(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "")
	_, builtin, err := editorCommandInfo()
	if err != nil || builtin != (runtime.GOOS == "windows") {
		t.Errorf("default: builtin=%v err=%v (GOOS %s)", builtin, err, runtime.GOOS)
	}
	t.Setenv("EDITOR", "notepad")
	if _, builtin, _ := editorCommandInfo(); builtin {
		t.Error("an explicit EDITOR=notepad is the user's choice, not the built-in default")
	}
	t.Setenv("VISUAL", "code --wait")
	if _, builtin, _ := editorCommandInfo(); builtin {
		t.Error("VISUAL set but treated as built-in")
	}
}

// ---- 3. clipboard generations ----

func TestCopyWritesGenerationMarker(t *testing.T) {
	e := newT10Env(t)
	fc, calls := t10Clipboard(t)
	e.seed(store.Item{Key: "K", Value: "same-value-123456", Sensitive: true})

	t10Must(t, "", "copy", "K")
	t10Must(t, "", "copy", "K")
	if len(*calls) != 2 {
		t.Fatalf("helpers started: %d", len(*calls))
	}
	n1, n2 := (*calls)[0].nonce, (*calls)[1].nonce
	if len(n1) != 32 || len(n2) != 32 || n1 == n2 {
		t.Fatalf("nonces = %q, %q: want two different 32-hex values", n1, n2)
	}
	path, _ := clipboardMarkerPath()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != n2 {
		t.Errorf("marker holds %q, want the latest nonce %q", data, n2)
	}
	if ok, err := secfile.IsPrivate(path); err != nil || !ok {
		t.Errorf("marker not owner-only (ok=%v err=%v)", ok, err)
	}
	if strings.Contains(string(data), "same-value") {
		t.Error("marker contains the value")
	}
	_ = fc

	// A failed copy must not retire the helper of the earlier copy.
	fc.writeErr = errors.New("busy")
	t10Fail(t, "", "copy", "K")
	data, _ = os.ReadFile(path)
	if strings.TrimSpace(string(data)) != n2 || len(*calls) != 2 {
		t.Errorf("failed copy changed the marker (%q) or started a helper", data)
	}
}

func TestSecondCopyOfSameValueIsNotClearedEarly(t *testing.T) {
	e := newT10Env(t)
	fc, calls := t10Clipboard(t)
	const v = "same-value-123456"
	e.seed(store.Item{Key: "K", Value: v, Sensitive: true})
	t10Must(t, "", "copy", "K")
	t10Must(t, "", "copy", "K") // second copy: same value, new generation
	h1, h2 := (*calls)[0], (*calls)[1]
	if h1.hash != h2.hash {
		t.Fatal("same value should have the same hash")
	}
	run := func(c spawnCall) {
		t.Helper()
		t10Must(t, "", "__clipboard-clear", "--after", "0s", "--hash", c.hash, "--nonce", c.nonce)
	}

	run(h1) // the first copy's timer fires first: it is stale
	if fc.get() != v {
		t.Fatal("the first copy's helper cleared the clipboard of the second copy")
	}
	run(h2)
	if fc.get() != "" {
		t.Error("the latest copy's helper did not clear the clipboard")
	}
}

func TestClipboardGenerationFallbacks(t *testing.T) {
	e := newT10Env(t)
	fc, calls := t10Clipboard(t)
	const v = "same-value-123456"
	e.seed(store.Item{Key: "K", Value: v, Sensitive: true})
	h := valueHash(v)
	clear := func(args ...string) {
		t.Helper()
		fc.text = v
		t10Must(t, "", append([]string{"__clipboard-clear", "--after", "0s", "--hash", h}, args...)...)
	}

	clear() // no nonce: value hash only
	if fc.get() != "" {
		t.Error("helper without a nonce should clear by hash")
	}
	clear("--nonce", "abcd") // marker file absent: cannot tell, clear
	if fc.get() != "" {
		t.Error("missing marker should not block clearing")
	}
	t10Must(t, "", "copy", "K")
	path, _ := clipboardMarkerPath()
	if err := os.WriteFile(path, []byte("someone-elses-nonce\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	clear("--nonce", (*calls)[0].nonce) // marker holds another nonce: stale
	if fc.get() != v {
		t.Error("stale helper cleared the clipboard")
	}

	// Marker cannot be written: copy still works and the helper falls back to the hash.
	clipboardMarkerPath = func() (string, error) { return filepath.Join(path, "not-a-dir", "x"), nil }
	n := len(*calls)
	t10Must(t, "", "copy", "K")
	if (*calls)[n].nonce != "" {
		t.Errorf("nonce = %q, want empty when the marker cannot be written", (*calls)[n].nonce)
	}
	clipboardMarkerPath = func() (string, error) { return "", errors.New("no cache dir") }
	t10Must(t, "", "copy", "K")
	if (*calls)[n+1].nonce != "" {
		t.Error("nonce without a cache dir")
	}
}

// TestGenerationWithRealTimers runs two helpers with short real timeouts: the earlier one
// must leave the clipboard alone, the later one clears it.
func TestGenerationWithRealTimers(t *testing.T) {
	newT10Env(t) // isolated marker path
	fc := &fakeClipboard{text: "value-under-test-1"}
	h := valueHash(fc.text)
	n1, n2 := "11111111111111111111111111111111", "22222222222222222222222222222222"
	path, _ := clipboardMarkerPath()
	if err := secfile.WriteFile(path, []byte(n2+"\n")); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	var c1, c2 bool
	wg.Add(2)
	go func() {
		defer wg.Done()
		c1, _ = clearClipboardIfUnchanged(fc, 50*time.Millisecond, h, time.Sleep, clipboardGenerationCurrent(n1))
	}()
	go func() {
		defer wg.Done()
		c2, _ = clearClipboardIfUnchanged(fc, 150*time.Millisecond, h, time.Sleep, clipboardGenerationCurrent(n2))
	}()
	time.Sleep(100 * time.Millisecond)
	if fc.get() == "" {
		t.Error("the stale helper cleared the clipboard")
	}
	wg.Wait()
	if c1 || !c2 || fc.get() != "" {
		t.Errorf("c1=%v c2=%v clipboard=%q", c1, c2, fc.get())
	}
}
