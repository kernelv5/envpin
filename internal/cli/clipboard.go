package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// clipboard is the system clipboard as seen by `copy` and the auto-clear helper.
// Values only ever travel over a pipe (stdin/stdout), never as command-line arguments,
// because arguments are visible in process listings.
type clipboard interface {
	Name() string
	Read() (string, error)
	Write(s string) error
	Clear() error
}

// systemClipboard finds the clipboard of this machine. Tests replace it.
var systemClipboard = detectClipboard

const clipboardTimeout = 10 * time.Second

// cmdSpec is a program and its fixed arguments.
type cmdSpec struct {
	name string
	args []string
}

// execClipboard drives a clipboard through external programs.
type execClipboard struct {
	label string
	write cmdSpec  // reads the new content from stdin
	read  cmdSpec  // prints the content on stdout
	clear *cmdSpec // nil: clear by writing an empty string
	// decode converts the read program's stdout to the clipboard text (nil: as is).
	decode func([]byte) (string, error)
}

func (c *execClipboard) Name() string { return c.label }

// run executes spec. Output is captured only when asked: xclip and wl-copy fork a background
// process that keeps stdout open to serve the selection, which would make a captured
// stdout block until the timeout.
func (c *execClipboard) run(spec cmdSpec, stdin string, capture bool) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), clipboardTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, spec.name, spec.args...)
	hideWindow(cmd)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out bytes.Buffer
	if capture {
		cmd.Stdout = &out
	}
	// stderr is not captured on purpose: tool messages could in theory quote content.
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s failed: %v", c.label, err)
	}
	return out.Bytes(), nil
}

func (c *execClipboard) Write(s string) error {
	_, err := c.run(c.write, s, false)
	return err
}

func (c *execClipboard) Read() (string, error) {
	b, err := c.run(c.read, "", true)
	if err != nil {
		return "", err
	}
	if c.decode != nil {
		return c.decode(b)
	}
	return string(b), nil
}

func (c *execClipboard) Clear() error {
	if c.clear != nil {
		_, err := c.run(*c.clear, "", false)
		return err
	}
	return c.Write("")
}

// ---- auto-clear logic ----

// valueHash is the SHA-256 (hex) the clear helper compares the clipboard against.
func valueHash(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

// clipboardHolds reports whether the clipboard text is the hashed value. Some tools add or
// change a trailing newline or convert line endings, so those variants count as a match too.
func clipboardHolds(text, wantHash string) bool {
	want, err := hex.DecodeString(wantHash)
	if err != nil || len(want) != sha256.Size {
		return false
	}
	lf := strings.ReplaceAll(text, "\r\n", "\n")
	cands := []string{text, lf, strings.TrimSuffix(text, "\n"), strings.TrimSuffix(text, "\r\n"), strings.TrimSuffix(lf, "\n")}
	match := 0
	for _, c := range cands {
		h := sha256.Sum256([]byte(c))
		match |= subtle.ConstantTimeCompare(h[:], want)
	}
	return match == 1
}

// clearClipboardIfUnchanged waits, then clears the clipboard only if it still holds the
// value with the given hash (so something the user copied meanwhile is left alone) and,
// when current is set, only if current() says this copy is still the latest one (a later
// `copy` of the same value restarts the timer and owns the clipboard). It reports whether
// it cleared the clipboard.
func clearClipboardIfUnchanged(cb clipboard, after time.Duration, wantHash string, sleep func(time.Duration), current func() bool) (bool, error) {
	if h, err := hex.DecodeString(wantHash); err != nil || len(h) != sha256.Size {
		return false, errors.New("invalid --hash: expected a SHA-256 in hex")
	}
	if after > 0 {
		sleep(after)
	}
	if current != nil && !current() {
		return false, nil
	}
	cur, err := cb.Read()
	if err != nil {
		return false, err
	}
	if !clipboardHolds(cur, wantHash) {
		return false, nil
	}
	if err := cb.Clear(); err != nil {
		return false, err
	}
	return true, nil
}
