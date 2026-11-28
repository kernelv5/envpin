package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/kernelv5/envpin/internal/client"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/version"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// ---- session: config + resolved settings + API client ----

// session bundles what almost every command needs.
type session struct {
	Cfg       *config.Client  // file values (what Save writes)
	Res       config.Resolved // after ENVPIN_* overrides
	API       *client.Client
	Workspace string // effective workspace: --workspace > ENVPIN_WORKSPACE > config > "default"
}

// effectiveWorkspace applies the precedence --workspace flag > ENVPIN_WORKSPACE > config > "default".
// (config.Resolved already folds env > config > default.)
func effectiveWorkspace(res config.Resolved) string {
	if global.Workspace != "" {
		return global.Workspace
	}
	if res.Workspace != "" {
		return res.Workspace
	}
	return config.DefaultWorkspace
}

// loadSession loads the client config and builds the API client. It does no network I/O
// and does not require a token.
func loadSession() (*session, error) {
	cfg, err := config.LoadClient()
	if err != nil {
		return nil, err
	}
	res := cfg.Resolve()
	api, err := client.New(res)
	if err != nil {
		return nil, err
	}
	return &session{Cfg: cfg, Res: res, API: api, Workspace: effectiveWorkspace(res)}, nil
}

// errNotLoggedIn is returned when a command needs a token and none is configured.
var errNotLoggedIn = errors.New("not logged in or token invalid/expired: run `ep login`")

// openSession is loadSession plus: a token must exist, and a one-time version
// compatibility warning on stderr. Use it from every command that talks to the API
// with a token.
func openSession(cmd *cobra.Command) (*session, error) {
	s, err := loadSession()
	if err != nil {
		return nil, err
	}
	if s.Res.Token == "" {
		return nil, errNotLoggedIn
	}
	s.checkVersion(cmd)
	return s, nil
}

var versionChecked sync.Map // server URL -> struct{}

// checkVersion warns on stderr (once per server per process) when this CLI is older than the
// server's min_cli or has a different major version. It never fails the command.
func (s *session) checkVersion(cmd *cobra.Command) {
	if _, done := versionChecked.LoadOrStore(s.API.BaseURL, struct{}{}); done {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	v, err := s.API.VersionCtx(ctx)
	if err != nil {
		return
	}
	if ok, reason := version.Compatible(version.Version, v.Server, v.MinCLI); !ok {
		fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", sanitize(reason))
	}
}

// ---- errors ----

// friendlyError carries a user-facing message and the original error.
type friendlyError struct {
	msg string
	err error
}

func (e *friendlyError) Error() string { return e.msg }
func (e *friendlyError) Unwrap() error { return e.err }

// friendly turns client errors into messages that say what to do. Other errors pass through.
// Use it on every error returned from an API call.
func friendly(err error) error {
	if err == nil {
		return nil
	}
	var ae *client.APIError
	if errors.As(err, &ae) {
		if ae.Status == 401 {
			return &friendlyError{"not logged in or token invalid/expired: run `ep login`", err}
		}
		// The message comes from the server: never let it carry terminal escapes.
		if clean := sanitize(ae.Message); clean != ae.Message {
			return &friendlyError{clean, err}
		}
		return err
	}
	var pe *client.PinError
	if errors.As(err, &pe) {
		return &friendlyError{"the server certificate does not match the pinned fingerprint (it may have changed, or this is not your server): run `ep configure` to review it (re-trusting needs a typed yes or --trust-fingerprint)", err}
	}
	var ce *client.ConnError
	if errors.As(err, &ce) {
		switch {
		case client.IsUnreachable(err):
			return &friendlyError{fmt.Sprintf("cannot reach server at %s: is `ep server` running?", ce.URL), err}
		case client.IsCertError(err):
			return &friendlyError{fmt.Sprintf("the certificate of %s is not trusted: run `ep configure` to pin it", ce.URL), err}
		}
	}
	return err
}

// ---- output ----

// printJSON writes v as indented JSON to stdout.
func printJSON(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// newTable returns an aligned-column writer on stdout; call Flush when done.
func newTable(cmd *cobra.Command) *tabwriter.Writer {
	return tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
}

// formatTime renders an optional timestamp for tables.
func formatTime(t *time.Time, none string) string {
	if t == nil || t.IsZero() {
		return none
	}
	return t.Local().Format("2006-01-02 15:04")
}

// securityOff reports whether masking is off for this shell session (SPEC 6).
func securityOff() bool { return strings.EqualFold(os.Getenv("ENVPIN_SECURITY"), "off") }

// ---- prompts (all prompt text goes to stderr so stdout stays clean) ----

func inputFile(cmd *cobra.Command) (*os.File, bool) {
	f, ok := cmd.InOrStdin().(*os.File)
	if !ok {
		return nil, false
	}
	return f, term.IsTerminal(int(f.Fd()))
}

// readLine reads one line byte by byte, so no input is lost to buffering between prompts.
// A leading UTF-8 byte order mark is dropped: Windows PowerShell 5.1 prefixes one to text
// piped into a native program when the console code page is 65001, which would otherwise turn
// `"y" | ep security off` into an answer that is not "y".
func readLine(r io.Reader) (string, error) {
	line, err := readRawLine(r)
	// With $OutputEncoding set to UTF-8 as well, PowerShell 5.1 sends two marks, so drop them all.
	for strings.HasPrefix(line, "\xef\xbb\xbf") {
		line = line[3:]
	}
	return line, err
}

func readRawLine(r io.Reader) (string, error) {
	var buf []byte
	b := make([]byte, 1)
	for {
		n, err := r.Read(b)
		if n == 1 {
			if b[0] == '\n' {
				return strings.TrimRight(string(buf), "\r"), nil
			}
			buf = append(buf, b[0])
		}
		if err != nil {
			if err == io.EOF && len(buf) > 0 {
				return strings.TrimRight(string(buf), "\r"), nil
			}
			return "", err
		}
	}
}

// promptLine asks a question with an optional default. Empty input (or end of input) gives def.
func promptLine(cmd *cobra.Command, label, def string) (string, error) {
	if def != "" {
		fmt.Fprintf(cmd.ErrOrStderr(), "%s [%s]: ", label, def)
	} else {
		fmt.Fprintf(cmd.ErrOrStderr(), "%s: ", label)
	}
	line, err := readLine(cmd.InOrStdin())
	if err != nil {
		if err == io.EOF {
			fmt.Fprintln(cmd.ErrOrStderr())
			if def != "" {
				return def, nil
			}
			return "", fmt.Errorf("no input for %q", label)
		}
		return "", err
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return def, nil
	}
	return line, nil
}

// promptSecret reads a value without echo on a terminal; from a pipe or file it reads one line.
// The returned value is not trimmed.
func promptSecret(cmd *cobra.Command, label string) (string, error) {
	fmt.Fprintf(cmd.ErrOrStderr(), "%s: ", label)
	if f, isTTY := inputFile(cmd); isTTY {
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(cmd.ErrOrStderr())
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	line, err := readLine(cmd.InOrStdin())
	// Piped input is not echoed: end the prompt line so later output starts on its own line.
	fmt.Fprintln(cmd.ErrOrStderr())
	if err != nil {
		if err == io.EOF {
			return "", &noInputError{label: label}
		}
		return "", err
	}
	return line, nil
}

// noInputError is returned by promptSecret when the input ended before a value was given.
type noInputError struct{ label string }

func (e *noInputError) Error() string { return fmt.Sprintf("no input for %q", e.label) }

// promptNewSecret reads a new password; on a terminal it asks twice and requires a match.
func promptNewSecret(cmd *cobra.Command, label string) (string, error) {
	first, err := promptSecret(cmd, label)
	if err != nil {
		return "", err
	}
	if _, isTTY := inputFile(cmd); !isTTY {
		return first, nil
	}
	second, err := promptSecret(cmd, "Confirm "+strings.ToLower(label[:1])+label[1:])
	if err != nil {
		return "", err
	}
	if first != second {
		return "", errors.New("the two entries do not match")
	}
	return first, nil
}

// confirmPrompt asks "question [y/N]". Callers handle --yes themselves and skip this.
// With no input available (closed stdin) it returns an error rather than assuming "no".
func confirmPrompt(cmd *cobra.Command, question string) (bool, error) {
	fmt.Fprintf(cmd.ErrOrStderr(), "%s [y/N]: ", question)
	line, err := readLine(cmd.InOrStdin())
	if err != nil {
		if err == io.EOF {
			fmt.Fprintln(cmd.ErrOrStderr())
			return false, errors.New("confirmation needed but no input is available (use --yes to skip the prompt)")
		}
		return false, err
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true, nil
	}
	return false, nil
}

// sanitize makes an untrusted string (a name, label or description from the server, a flag or
// the environment) safe to print to a terminal: control characters, including ESC, CR, LF
// and TAB, C1 controls, line separators and bidirectional overrides become visible escapes
// such as \x1b or \n. Use it for every user-controlled string in human output; JSON output
// must stay exact.
func sanitize(s string) string {
	clean := true
	for _, r := range s {
		if needsEscape(r) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case !needsEscape(r):
			b.WriteRune(r)
		case r < 0x100:
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
	}
	return b.String()
}

func needsEscape(r rune) bool {
	switch {
	case unicode.IsControl(r): // C0, DEL, C1
		return true
	case r == 0x2028 || r == 0x2029: // line / paragraph separators
		return true
	case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069, r == 0x200E, r == 0x200F, r == 0x061C: // bidi controls
		return true
	}
	return false
}

// stdinIsTTY reports whether the command reads from a terminal. It is a variable so tests
// can simulate an interactive session.
var stdinIsTTY = func(cmd *cobra.Command) bool {
	_, isTTY := inputFile(cmd)
	return isTTY
}
