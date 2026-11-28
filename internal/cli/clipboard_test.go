package cli

import (
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/store"
)

// fakeClipboard is an in-memory clipboard.
type fakeClipboard struct {
	mu       sync.Mutex
	text     string
	writes   int
	clears   int
	readErr  error
	writeErr error
}

func (f *fakeClipboard) Name() string { return "fake" }
func (f *fakeClipboard) Read() (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.text, f.readErr
}
func (f *fakeClipboard) Write(s string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeErr != nil {
		return f.writeErr
	}
	f.text = s
	f.writes++
	return nil
}
func (f *fakeClipboard) Clear() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.text = ""
	f.clears++
	return nil
}

func (f *fakeClipboard) get() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.text
}

type spawnCall struct {
	after       time.Duration
	hash, nonce string
}

// t10Clipboard installs a fake clipboard and a recording spawner.
func t10Clipboard(t *testing.T) (*fakeClipboard, *[]spawnCall) {
	t.Helper()
	fc := &fakeClipboard{}
	var calls []spawnCall
	oldSys, oldSpawn := systemClipboard, spawnClipboardClear
	systemClipboard = func() (clipboard, error) { return fc, nil }
	spawnClipboardClear = func(after time.Duration, hash, nonce string) error {
		calls = append(calls, spawnCall{after, hash, nonce})
		return nil
	}
	t.Cleanup(func() { systemClipboard, spawnClipboardClear = oldSys, oldSpawn })
	return fc, &calls
}

func TestClipboardHolds(t *testing.T) {
	const v = "my-secret-value-1"
	h := valueHash(v)
	tests := []struct {
		name string
		text string
		hash string
		want bool
	}{
		{"exact", v, h, true},
		{"trailing LF", v + "\n", h, true},
		{"trailing CRLF", v + "\r\n", h, true},
		{"different", "something else", h, false},
		{"empty", "", h, false},
		{"prefix only", v[:5], h, false},
		{"bad hash", v, "zz", false},
		{"short hash", v, "abcd", false},
		{"empty hash", v, "", false},
	}
	for _, tt := range tests {
		if got := clipboardHolds(tt.text, tt.hash); got != tt.want {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
	multi := "line1\nline2"
	if !clipboardHolds("line1\r\nline2", valueHash(multi)) {
		t.Error("CRLF-converted multi-line value should match")
	}
}

func TestClearClipboardIfUnchanged(t *testing.T) {
	const v = "my-secret-value-1"
	var slept []time.Duration
	sleep := func(d time.Duration) { slept = append(slept, d) }

	t.Run("still holds the value: cleared after the delay", func(t *testing.T) {
		slept = nil
		fc := &fakeClipboard{text: v}
		cleared, err := clearClipboardIfUnchanged(fc, 20*time.Second, valueHash(v), sleep, nil)
		if err != nil || !cleared || fc.text != "" || fc.clears != 1 {
			t.Errorf("cleared=%v err=%v text=%q clears=%d", cleared, err, fc.text, fc.clears)
		}
		if len(slept) != 1 || slept[0] != 20*time.Second {
			t.Errorf("slept %v, want [20s]", slept)
		}
	})
	t.Run("user copied something else: left alone", func(t *testing.T) {
		fc := &fakeClipboard{text: "a different thing the user copied"}
		cleared, err := clearClipboardIfUnchanged(fc, time.Second, valueHash(v), sleep, nil)
		if err != nil || cleared || fc.clears != 0 || fc.text == "" {
			t.Errorf("cleared=%v err=%v clears=%d text=%q", cleared, err, fc.clears, fc.text)
		}
	})
	t.Run("already empty", func(t *testing.T) {
		fc := &fakeClipboard{}
		if cleared, err := clearClipboardIfUnchanged(fc, time.Second, valueHash(v), sleep, nil); cleared || err != nil || fc.clears != 0 {
			t.Errorf("cleared=%v err=%v clears=%d", cleared, err, fc.clears)
		}
	})
	t.Run("read error", func(t *testing.T) {
		fc := &fakeClipboard{text: v, readErr: errors.New("no display")}
		if cleared, err := clearClipboardIfUnchanged(fc, time.Second, valueHash(v), sleep, nil); cleared || err == nil || fc.clears != 0 {
			t.Errorf("cleared=%v err=%v", cleared, err)
		}
	})
	t.Run("invalid hash is rejected before waiting", func(t *testing.T) {
		slept = nil
		fc := &fakeClipboard{text: v}
		if _, err := clearClipboardIfUnchanged(fc, time.Second, "nothex", sleep, nil); err == nil || len(slept) != 0 {
			t.Errorf("err=%v slept=%v", err, slept)
		}
	})
	t.Run("zero delay does not sleep", func(t *testing.T) {
		slept = nil
		fc := &fakeClipboard{text: v}
		if cleared, _ := clearClipboardIfUnchanged(fc, 0, valueHash(v), sleep, nil); !cleared || len(slept) != 0 {
			t.Errorf("cleared=%v slept=%v", cleared, slept)
		}
	})
}

func TestCopyCommand(t *testing.T) {
	e := newT10Env(t)
	fc, calls := t10Clipboard(t)
	const pass = "s3cr3t-value-ABC123"
	e.seed(store.Item{Key: "DB_PASSWORD", Value: pass, Sensitive: true})

	e.resetRequests()
	out, errs := t10Must(t, "", "copy", "DB_PASSWORD")
	if want := "Copied DB_PASSWORD to the clipboard; it will be cleared in 20s.\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	t10NoLeak(t, "copy", []string{pass}, out, errs)
	if fc.text != pass {
		t.Errorf("clipboard = %q, want the clear value", fc.text)
	}
	if len(*calls) != 1 || (*calls)[0].after != 20*time.Second || (*calls)[0].hash != valueHash(pass) {
		t.Errorf("auto-clear helper calls = %+v", *calls)
	}
	// The helper receives only a hash, never the value.
	if strings.Contains((*calls)[0].hash, pass) {
		t.Error("value passed to the helper")
	}
	revealed := false
	for _, r := range e.seen() {
		if strings.Contains(r, "reveal=true") {
			revealed = true
		}
	}
	if !revealed {
		t.Errorf("copy should be logged as a reveal; requests: %v", e.seen())
	}

	// Works even with masking on, and with --json.
	out, _ = t10Must(t, "", "copy", "DB_PASSWORD", "--json")
	t10NoLeak(t, "copy --json", []string{pass}, out)
	if !strings.Contains(out, `"copied": true`) || !strings.Contains(out, `"clear_after": "20s"`) {
		t.Errorf("json = %s", out)
	}
}

func TestCopyUsesConfiguredClearTime(t *testing.T) {
	e := newT10Env(t)
	_, calls := t10Clipboard(t)
	e.seed(store.Item{Key: "K", Value: "value-123456789", Sensitive: true})
	c, err := config.LoadClient()
	if err != nil {
		t.Fatal(err)
	}
	c.ClipboardClear = config.Duration(5 * time.Second)
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	out, _ := t10Must(t, "", "copy", "K")
	if !strings.Contains(out, "cleared in 5s") || (*calls)[0].after != 5*time.Second {
		t.Errorf("out=%q calls=%+v", out, *calls)
	}
}

func TestCopyErrors(t *testing.T) {
	e := newT10Env(t)
	fc, calls := t10Clipboard(t)
	const pass = "s3cr3t-value-ABC123"
	e.seed(store.Item{Key: "DB_PASSWORD", Value: pass, Sensitive: true})

	if _, _, msg := t10Fail(t, "", "copy", "MISSING"); !strings.Contains(msg, "not found") {
		t.Errorf("error = %q", msg)
	}

	e.login(e.runOnly)
	out, errs, msg := t10Fail(t, "", "copy", "DB_PASSWORD")
	if !strings.Contains(msg, "run-only") {
		t.Errorf("run-only error = %q", msg)
	}
	t10NoLeak(t, "run-only copy", []string{pass}, out, errs, msg)
	if fc.text != "" || len(*calls) != 0 {
		t.Errorf("run-only copy touched the clipboard (%q) or started a helper", fc.text)
	}

	e.login(e.admin)
	fc.writeErr = errors.New("clipboard busy")
	_, _, msg = t10Fail(t, "", "copy", "DB_PASSWORD")
	if !strings.Contains(msg, "cannot copy") || len(*calls) != 0 {
		t.Errorf("write failure: error %q, helper calls %d", msg, len(*calls))
	}
	fc.writeErr = nil

	systemClipboard = func() (clipboard, error) { return nil, errors.New("no clipboard available: install xclip") }
	_, _, msg = t10Fail(t, "", "copy", "DB_PASSWORD")
	if !strings.Contains(msg, "no clipboard") {
		t.Errorf("no-clipboard error = %q", msg)
	}
}

func TestCopyHelperStartFailureIsOnlyAWarning(t *testing.T) {
	e := newT10Env(t)
	fc, _ := t10Clipboard(t)
	spawnClipboardClear = func(time.Duration, string, string) error { return errors.New("cannot fork") }
	e.seed(store.Item{Key: "K", Value: "value-123456789", Sensitive: true})
	out, errs := t10Must(t, "", "copy", "K")
	if fc.text != "value-123456789" || !strings.Contains(errs, "Warning") || strings.Contains(out, "will be cleared") {
		t.Errorf("out=%q errs=%q", out, errs)
	}
}

func TestClipboardClearCommand(t *testing.T) {
	newT10Env(t)
	fc, _ := t10Clipboard(t)
	const v = "my-secret-value-1"

	fc.text = v
	if _, _, err := t10Run(t, "", "__clipboard-clear", "--after", "0s", "--hash", valueHash(v)); err != nil {
		t.Fatal(err)
	}
	if fc.text != "" {
		t.Errorf("clipboard not cleared: %q", fc.text)
	}
	fc.text = "other"
	if _, _, err := t10Run(t, "", "__clipboard-clear", "--after", "0s", "--hash", valueHash(v)); err != nil {
		t.Fatal(err)
	}
	if fc.text != "other" {
		t.Errorf("a different clipboard content was cleared")
	}
	if _, _, err := t10Run(t, "", "__clipboard-clear", "--after", "0s", "--hash", "bad"); err == nil {
		t.Error("bad hash accepted")
	}

	// The helper command is not advertised.
	out, _ := t10Must(t, "", "--help")
	if strings.Contains(out, "__clipboard-clear") {
		t.Errorf("hidden command shown in help:\n%s", out)
	}
}

// TestSystemClipboardRoundTrip talks to the real clipboard of this machine. It is opt-in
// because it overwrites whatever is on the clipboard.
func TestSystemClipboardRoundTrip(t *testing.T) {
	if os.Getenv("ENVPIN_TEST_REAL_CLIPBOARD") != "1" {
		t.Skip("set ENVPIN_TEST_REAL_CLIPBOARD=1 to test the real clipboard (overwrites it)")
	}
	cb, err := detectClipboard()
	if err != nil {
		t.Skipf("no clipboard here: %v", err)
	}
	for _, v := range []string{"plain-ascii-value-123", "ünï©ödé ✓ value $HOME `x` \"q\" 'q' %PATH%", "line1\nline2 with tab\t!"} {
		if err := cb.Write(v); err != nil {
			t.Fatalf("write: %v", err)
		}
		got, err := cb.Read()
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if !clipboardHolds(got, valueHash(v)) {
			t.Errorf("round trip mismatch: wrote %q, read %q", v, got)
		}
		cleared, err := clearClipboardIfUnchanged(cb, 0, valueHash(v), time.Sleep, nil)
		if err != nil || !cleared {
			t.Errorf("clear: %v %v", cleared, err)
		}
		if got, _ := cb.Read(); got != "" {
			t.Errorf("clipboard not empty after clear: %q", got)
		}
	}
}
