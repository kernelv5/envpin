package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/kernelv5/envpin/internal/audit"
	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/redact"
	"github.com/kernelv5/envpin/internal/store"
)

// Limits of run_with_secrets.
const (
	defaultTimeoutS = 60
	maxTimeoutS     = 600
	// maxOutput caps stdout and stderr each, after redaction.
	maxOutput     = 1 << 20
	truncatedMark = "\n[output truncated at 1 MiB]"
	maxCommandLen = 32 << 10
	killWaitDelay = 3 * time.Second
	envpinEnvPref = "ENVPIN_"
)

// runOutput is the structured result of run_with_secrets.
type runOutput struct {
	ExitCode       int      `json:"exit_code"`
	Stdout         string   `json:"stdout"`
	Stderr         string   `json:"stderr"`
	TimedOut       bool     `json:"timed_out"`
	SkippedExpired []string `json:"skipped_expired"`
}

func (s *server) runWithSecrets(r *http.Request, p *auth.Principal, args json.RawMessage) (*toolResult, *rpcError) {
	var in struct {
		Command   string   `json:"command"`
		Workspace string   `json:"workspace"`
		Tags      []string `json:"tags"`
		Cwd       string   `json:"cwd"`
		TimeoutS  *float64 `json:"timeout_s"`
	}
	if rerr := parseArgs(args, &in); rerr != nil {
		return nil, rerr
	}
	deny := func(result, detail, format string, a ...any) (*toolResult, *rpcError) {
		s.rec.Record(r, p, actRun, in.Workspace, "", result, detail)
		return errResult(format, a...), nil
	}

	if !s.cfg.MCP.AllowRun {
		return deny(audit.ResultDenied, "run disabled", "run_with_secrets is disabled on this server (set mcp.allow_run: true)")
	}

	// Pure argument validation first; nothing touches the store or the disk yet.
	if len(in.Command) > maxCommandLen {
		return deny(audit.ResultError, "invalid command", "command is too long")
	}
	argv, err := splitCommand(in.Command, runtime.GOOS != "windows")
	if err != nil {
		return deny(audit.ResultError, "invalid command", "invalid command: %v", err)
	}
	timeout := time.Duration(defaultTimeoutS) * time.Second
	if in.TimeoutS != nil {
		t := *in.TimeoutS
		if t != float64(int(t)) || t < 1 || t > maxTimeoutS {
			return deny(audit.ResultError, "invalid timeout", "timeout_s must be a whole number of seconds between 1 and %d", maxTimeoutS)
		}
		timeout = time.Duration(int(t)) * time.Second
	}
	if allow := s.cfg.MCP.RunAllowlist; len(allow) > 0 && !commandAllowed(argv, allow) {
		return deny(audit.ResultDenied, "cmd="+argv[0]+" not in allowlist",
			"command %q is not allowed by the server's mcp.run_allowlist (allowed prefixes: %s)", argv[0], strings.Join(allow, ", "))
	}

	if e := s.access(r, p, actRun, needRun, in.Workspace, ""); e != nil {
		return e, nil
	}

	dir := ""
	if in.Cwd != "" {
		dir = filepath.Clean(in.Cwd)
		if !filepath.IsAbs(dir) {
			return deny(audit.ResultError, "invalid cwd", "cwd must be an absolute path")
		}
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			return deny(audit.ResultError, "invalid cwd", "cwd is not an existing directory on the server")
		}
	}
	path, err := lookPath(argv[0], dir)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return deny(audit.ResultError, "cmd="+argv[0]+" not found", "command not found: %s", argv[0])
		}
		return deny(audit.ResultError, "cmd="+argv[0]+" not runnable", "cannot run %s: %v", argv[0], err)
	}

	items, err := s.st.QueryItems(in.Workspace, store.Query{Tags: in.Tags, Type: store.TypeSecret})
	if err != nil {
		return s.storeErr(r, p, actRun, in.Workspace, "", err, "workspace"), nil
	}
	now := s.now()
	vars := make(map[string]string, len(items))
	var redactions []redact.Secret
	skipped := []string{}
	sort.Slice(items, func(i, j int) bool { return items[i].Key < items[j].Key })
	for i := range items {
		it := &items[i]
		if it.Expired(now) {
			skipped = append(skipped, it.Key)
			continue
		}
		vars[it.Key] = it.Value
		if it.Sensitive {
			redactions = append(redactions, redact.Secret{Key: it.Key, Value: it.Value})
		}
		it.Value = ""
	}
	red := redact.New(redactions)

	res, err := execute(path, argv, buildEnv(os.Environ(), vars), dir, timeout, red)
	// Drop our copy of the values as soon as the command no longer needs them.
	for k := range vars {
		vars[k] = ""
	}
	if err != nil {
		s.rec.Record(r, p, actRun, in.Workspace, "", audit.ResultError, "cmd="+argv[0]+" start failed")
		return errResult("cannot start %s: %v", argv[0], err), nil
	}
	res.SkippedExpired = skipped

	detail := fmt.Sprintf("cmd=%s exit=%d", argv[0], res.ExitCode)
	if res.TimedOut {
		detail += " timed_out"
	}
	s.rec.Record(r, p, actRun, in.Workspace, "", audit.ResultOK, detail)
	return &toolResult{Structured: res}, nil
}

// lookPath resolves argv0 like a shell would, without ever looking into the current
// directory implicitly. A relative path with a separator is taken relative to dir.
func lookPath(argv0, dir string) (string, error) {
	if dir != "" && !filepath.IsAbs(argv0) && strings.ContainsAny(argv0, `/\`) && filepath.Base(argv0) != argv0 {
		argv0 = filepath.Join(dir, argv0)
	}
	return exec.LookPath(argv0)
}

// buildEnv returns base without any ENVPIN_* variable (the server may hold
// ENVPIN_MASTER_PASSWORD or ENVPIN_TOKEN) and with vars added. Variables of vars
// replace same-named ones of base (case-insensitively on Windows).
func buildEnv(base []string, vars map[string]string) []string {
	out := make([]string, 0, len(base)+len(vars))
	for _, e := range base {
		name := e
		if i := strings.IndexByte(e[min(1, len(e)):], '='); i >= 0 {
			name = e[:i+min(1, len(e))]
		}
		if strings.HasPrefix(strings.ToUpper(name), envpinEnvPref) {
			continue
		}
		if shadowed(name, vars) {
			continue
		}
		out = append(out, e)
	}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, k+"="+vars[k])
	}
	return out
}

func shadowed(name string, vars map[string]string) bool {
	if runtime.GOOS != "windows" {
		_, ok := vars[name]
		return ok
	}
	for k := range vars {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

// execute runs path with argv directly (never through a shell), kills the whole
// process tree on timeout, and captures stdout and stderr through redactors.
func execute(path string, argv, env []string, dir string, timeout time.Duration, red *redact.Redactor) (*runOutput, error) {
	cmd := exec.Command(path, argv[1:]...)
	cmd.Args = argv
	cmd.Env = env
	cmd.Dir = dir
	cmd.WaitDelay = killWaitDelay
	var outBuf, errBuf capBuf
	outW := red.Writer(&outBuf)
	errW := red.Writer(&errBuf)
	cmd.Stdout = outW
	cmd.Stderr = errW
	prepare(cmd)

	if err := cmd.Start(); err != nil {
		return nil, startError(err)
	}
	kill, cleanup := afterStart(cmd)

	// done guards kill so a late timer never signals a process that has been reaped
	// (or a closed job handle).
	var (
		mu       sync.Mutex
		done     bool
		timedOut atomic.Bool
	)
	timer := time.AfterFunc(timeout, func() {
		mu.Lock()
		defer mu.Unlock()
		if !done {
			timedOut.Store(true)
			kill()
		}
	})
	werr := cmd.Wait()
	mu.Lock()
	done = true
	mu.Unlock()
	timer.Stop()
	cleanup()
	_ = outW.Close()
	_ = errW.Close()

	res := &runOutput{ExitCode: -1, TimedOut: timedOut.Load(), Stdout: outBuf.String(), Stderr: errBuf.String()}
	var ee *exec.ExitError
	switch {
	case werr == nil, errors.Is(werr, exec.ErrWaitDelay):
		res.ExitCode = signedExit(cmd.ProcessState.ExitCode())
	case errors.As(werr, &ee):
		res.ExitCode = signedExit(ee.ExitCode())
	default:
		return nil, errors.New("waiting for the command failed")
	}
	if res.TimedOut {
		res.ExitCode = -1
	}
	return res, nil
}

// startError reduces a Start error to text that is safe to show (no environment).
func startError(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return fmt.Errorf("%s: %v", pe.Op, pe.Err)
	}
	return errors.New("the process could not be started")
}

// capBuf keeps the first maxOutput bytes and silently drops the rest, so a chatty
// child never blocks on a full pipe.
type capBuf struct {
	buf       bytes.Buffer
	truncated bool
}

func (c *capBuf) Write(p []byte) (int, error) {
	room := maxOutput - c.buf.Len()
	if len(p) > room {
		c.buf.Write(p[:room])
		c.truncated = true
		return len(p), nil
	}
	c.buf.Write(p)
	return len(p), nil
}

func (c *capBuf) String() string {
	b := c.buf.Bytes()
	if !c.truncated {
		return string(b)
	}
	for i := 0; i < utf8.UTFMax-1 && len(b) > 0; i++ {
		if r, size := utf8.DecodeLastRune(b); r == utf8.RuneError && size <= 1 {
			b = b[:len(b)-1]
		} else {
			break
		}
	}
	return string(b) + truncatedMark
}

// splitCommand splits a command line into arguments the way a POSIX shell would for
// plain words: whitespace separates, single quotes keep everything literal, double
// quotes allow \" \\ \$ \` escapes, and outside quotes a backslash escapes the next
// character. Nothing else is special: ; & | < > $ * etc. are ordinary characters,
// because the result is executed directly, never by a shell. Unterminated quotes
// and a trailing backslash are errors. With posix=false (Windows) a backslash is
// literal except for \" inside double quotes, so paths like C:\tools\node.exe work.
func splitCommand(s string, posix bool) ([]string, error) {
	if strings.ContainsRune(s, 0) {
		return nil, errors.New("command contains a NUL byte")
	}
	var (
		args   []string
		cur    strings.Builder
		inWord bool
	)
	rs := []rune(s)
	flush := func() {
		if inWord {
			args = append(args, cur.String())
			cur.Reset()
			inWord = false
		}
	}
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			flush()
		case c == '\\' && posix:
			if i+1 >= len(rs) {
				return nil, errors.New("trailing backslash")
			}
			i++
			if rs[i] == '\n' { // line continuation
				continue
			}
			cur.WriteRune(rs[i])
			inWord = true
		case c == '\'':
			j := i + 1
			for j < len(rs) && rs[j] != '\'' {
				cur.WriteRune(rs[j])
				j++
			}
			if j >= len(rs) {
				return nil, errors.New("unterminated single quote")
			}
			i = j
			inWord = true
		case c == '"':
			j := i + 1
			closed := false
			for j < len(rs) {
				d := rs[j]
				if d == '"' {
					closed = true
					break
				}
				if d == '\\' && j+1 < len(rs) {
					n := rs[j+1]
					if n == '"' || (posix && (n == '\\' || n == '$' || n == '`')) {
						cur.WriteRune(n)
						j += 2
						continue
					}
					if posix && n == '\n' {
						j += 2
						continue
					}
				}
				cur.WriteRune(d)
				j++
			}
			if !closed {
				return nil, errors.New("unterminated double quote")
			}
			i = j
			inWord = true
		default:
			cur.WriteRune(c)
			inWord = true
		}
	}
	flush()
	if len(args) == 0 {
		return nil, errors.New("command is empty")
	}
	if args[0] == "" {
		return nil, errors.New("command name is empty")
	}
	return args, nil
}

// commandAllowed reports whether argv starts with one of the allowlist entries. Each
// entry is split into words and compared word by word against the leading words of
// argv: "npm" allows "npm test" and "npm install"; "npm test" allows "npm test --watch"
// but not "npm install". argv[0] must match exactly (case-insensitively on Windows),
// so "npm;" or "/tmp/evil/npm" never match "npm".
func commandAllowed(argv, allowlist []string) bool {
	for _, entry := range allowlist {
		words, err := splitCommand(entry, runtime.GOOS != "windows")
		// An empty (or blank) entry must never match everything.
		if err != nil || len(words) == 0 || len(words) > len(argv) {
			continue
		}
		match := true
		for i, w := range words {
			if i == 0 && runtime.GOOS == "windows" {
				match = strings.EqualFold(w, argv[0])
			} else {
				match = w == argv[i] //nolint:gosec // G602: len(words) <= len(argv) is checked at the top of the loop, so i is in range
			}
			if !match {
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// signedExit reports an exit code as a signed 32-bit value. Windows exit codes are
// unsigned 32-bit numbers, so a child that exits with -4058 would otherwise show as
// 4294963238.
func signedExit(code int) int {
	return int(int32(uint32(code))) //nolint:gosec // G115: wrapping to 32 bits is the point (two's complement reinterpretation of a Windows exit code)
}
