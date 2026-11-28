package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/config"
)

func allowRun(c *config.Server) { c.MCP.AllowRun = true }

func runArgs(cmd string, extra map[string]any) map[string]any {
	a := map[string]any{"command": cmd, "workspace": "dev"}
	for k, v := range extra {
		a[k] = v
	}
	return a
}

type runRes struct {
	ExitCode       int      `json:"exit_code"`
	Stdout         string   `json:"stdout"`
	Stderr         string   `json:"stderr"`
	TimedOut       bool     `json:"timed_out"`
	SkippedExpired []string `json:"skipped_expired"`
}

func decodeRun(t *testing.T, o toolOut) runRes {
	t.Helper()
	if o.IsError {
		t.Fatalf("tool error: %s", o.Text)
	}
	b, _ := json.Marshal(o.Structured)
	var r runRes
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	// The text content is the same result as JSON.
	var viaText runRes
	if err := json.Unmarshal([]byte(o.Text), &viaText); err != nil || !reflect.DeepEqual(r, viaText) {
		t.Fatalf("text content differs from structuredContent: %q", o.Text)
	}
	return r
}

func TestRunDisabledByDefault(t *testing.T) {
	e := newTestEnv(t)
	for _, who := range []string{"rw", "runonly", "admin"} {
		o := e.call(who, "run_with_secrets", runArgs(childCmd("print", "DB_PASSWORD"), nil))
		e.wantToolError(o, "run_with_secrets is disabled on this server (set mcp.allow_run: true)")
		e.noValues("disabled run", o.Raw)
	}
	if e.findEvent("mcp.run", "denied", "rw-full") == nil {
		t.Error("denied run not audited")
	}
}

func TestRunRedactsOutput(t *testing.T) {
	e := newTestEnv(t, envOpts{cfgFn: allowRun})
	for _, who := range []string{"rw", "runonly"} {
		t.Run(who, func(t *testing.T) {
			o := e.call(who, "run_with_secrets", runArgs(childCmd("print", "DB_PASSWORD"), nil))
			r := decodeRun(t, o)
			if r.ExitCode != 0 || r.TimedOut {
				t.Fatalf("result = %+v", r)
			}
			if strings.TrimSpace(r.Stdout) != "out:[REDACTED:DB_PASSWORD]" || strings.TrimSpace(r.Stderr) != "err:[REDACTED:DB_PASSWORD]" {
				t.Fatalf("stdout=%q stderr=%q", r.Stdout, r.Stderr)
			}
			e.noValues("run response", o.Raw)
		})
	}
	t.Run("non-sensitive values are shown", func(t *testing.T) {
		r := decodeRun(t, e.call("rw", "run_with_secrets", runArgs(childCmd("print", "LOG_LEVEL"), nil)))
		if strings.TrimSpace(r.Stdout) != "out:"+valLevel {
			t.Fatalf("stdout = %q", r.Stdout)
		}
	})
	t.Run("value split over two writes", func(t *testing.T) {
		r := decodeRun(t, e.call("rw", "run_with_secrets", runArgs(childCmd("split", "DB_PASSWORD"), nil)))
		if strings.TrimSpace(r.Stdout) != "pre-[REDACTED:DB_PASSWORD]-post" {
			t.Fatalf("stdout = %q", r.Stdout)
		}
	})
}

func TestRunEnvironment(t *testing.T) {
	t.Setenv("ENVPIN_MASTER_PASSWORD", "master-pw-from-server-env")
	t.Setenv("ENVPIN_TOKEN", "epk_server_token_value")
	t.Setenv("envpin_lowercase", "x")
	t.Setenv("HARMLESS_SERVER_VAR", "kept")
	t.Setenv("LOG_LEVEL", "server-level-overridden") // a secret replaces a server variable
	e := newTestEnv(t, envOpts{cfgFn: allowRun})
	e.secrets = append(e.secrets, "master-pw-from-server-env", "epk_server_token_value")

	o := e.call("runonly", "run_with_secrets", runArgs(childCmd("envdump"), map[string]any{"tags": []string{"backend"}}))
	r := decodeRun(t, o)
	env := map[string]string{}
	for _, line := range strings.Split(r.Stdout, "\n") {
		line = strings.TrimRight(line, "\r")
		if k, v, ok := strings.Cut(line, "="); ok {
			env[k] = v
		}
	}
	if env["DB_PASSWORD"] != "[REDACTED:DB_PASSWORD]" {
		t.Errorf("DB_PASSWORD = %q, want it injected (and redacted in the output)", env["DB_PASSWORD"])
	}
	if env["LOG_LEVEL"] != valLevel {
		t.Errorf("LOG_LEVEL = %q, want the secret to override the server variable", env["LOG_LEVEL"])
	}
	if env["HARMLESS_SERVER_VAR"] != "kept" {
		t.Errorf("server environment not inherited: %q", env["HARMLESS_SERVER_VAR"])
	}
	if _, ok := env["SHORT_ONE"]; !ok {
		t.Error("short secrets are injected too")
	}
	for k := range env {
		if strings.HasPrefix(strings.ToUpper(k), "ENVPIN_") {
			t.Errorf("child sees %s", k)
		}
	}
	for _, absent := range []string{"OLD_KEY", "FUTURE_KEY", "PROD_KEY", "Meeting notes"} {
		if _, ok := env[absent]; ok {
			t.Errorf("%s injected, want it absent (expired / wrong tag / other workspace / note)", absent)
		}
	}
	if !reflect.DeepEqual(r.SkippedExpired, []string{"OLD_KEY"}) {
		t.Errorf("skipped_expired = %v", r.SkippedExpired)
	}
	e.noValuesExcept("run response", o.Raw, valLevel) // the non-sensitive LOG_LEVEL is shown on purpose

	// Without a tag filter, FUTURE_KEY (not expired) is injected as well.
	r = decodeRun(t, e.call("rw", "run_with_secrets", runArgs(childCmd("envdump"), nil)))
	if !strings.Contains(r.Stdout, "FUTURE_KEY=[REDACTED:FUTURE_KEY]") {
		t.Errorf("FUTURE_KEY missing: %q", r.Stdout)
	}
}

func TestRunExitCodeAndErrors(t *testing.T) {
	e := newTestEnv(t, envOpts{cfgFn: allowRun})

	r := decodeRun(t, e.call("rw", "run_with_secrets", runArgs(childCmd("exit", "7"), nil)))
	if r.ExitCode != 7 || r.TimedOut || !strings.Contains(r.Stdout, "about to exit") {
		t.Fatalf("result = %+v", r)
	}
	r = decodeRun(t, e.call("rw", "run_with_secrets", runArgs(childCmd("exit", "0"), nil)))
	if r.ExitCode != 0 {
		t.Fatalf("result = %+v", r)
	}

	tests := []struct {
		name string
		who  string
		args map[string]any
		want string
	}{
		{"command not found", "rw", runArgs("definitely-not-a-command-xyz --flag", nil), "command not found: definitely-not-a-command-xyz"},
		{"empty command", "rw", runArgs("   ", nil), "command is empty"},
		{"unterminated quote", "rw", runArgs(`echo "oops`, nil), "unterminated double quote"},
		{"unterminated single quote", "rw", runArgs(`echo 'oops`, nil), "unterminated single quote"},
		{"missing workspace", "rw", map[string]any{"command": "x"}, "workspace is required"},
		{"unknown workspace", "rw", map[string]any{"command": childCmd("pwd"), "workspace": "nope"}, "workspace not found"},
		{"workspace not granted", "ro", map[string]any{"command": childCmd("pwd"), "workspace": "prod"}, "workspace not found"},
		{"workspace narrowed away", "narrow", runArgs(childCmd("pwd"), nil), "workspace not found"},
		{"timeout zero", "rw", runArgs(childCmd("pwd"), map[string]any{"timeout_s": 0}), "timeout_s must be"},
		{"timeout too big", "rw", runArgs(childCmd("pwd"), map[string]any{"timeout_s": 601}), "timeout_s must be"},
		{"timeout fraction", "rw", runArgs(childCmd("pwd"), map[string]any{"timeout_s": 1.5}), "timeout_s must be"},
		{"relative cwd", "rw", runArgs(childCmd("pwd"), map[string]any{"cwd": "relative/dir"}), "cwd must be an absolute path"},
		{"missing cwd", "rw", runArgs(childCmd("pwd"), map[string]any{"cwd": filepath.Join(t.TempDir(), "nope")}), "cwd is not an existing directory"},
		{"file as cwd", "rw", runArgs(childCmd("pwd"), map[string]any{"cwd": os.Args[0]}), "cwd is not an existing directory"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e.wantToolError(e.call(tc.who, "run_with_secrets", tc.args), tc.want)
		})
	}
	e.callErr("rw", map[string]any{"name": "run_with_secrets", "arguments": runArgs("x", map[string]any{"timeout_s": "soon"})}, codeInvalidParams)
	e.callErr("rw", map[string]any{"name": "run_with_secrets", "arguments": runArgs("x", map[string]any{"tags": 5})}, codeInvalidParams)
}

func TestRunCwd(t *testing.T) {
	e := newTestEnv(t, envOpts{cfgFn: allowRun})
	dir, err := filepath.EvalSymlinks(t.TempDir())
	e.must(err)
	r := decodeRun(t, e.call("rw", "run_with_secrets", runArgs(childCmd("pwd"), map[string]any{"cwd": dir})))
	got, err := filepath.EvalSymlinks(strings.TrimSpace(r.Stdout))
	if err != nil || !strings.EqualFold(got, dir) {
		t.Fatalf("cwd = %q (%v), want %q", r.Stdout, err, dir)
	}
}

func TestRunArgsAreLiteral(t *testing.T) {
	e := newTestEnv(t, envOpts{cfgFn: allowRun})
	marker := filepath.Join(t.TempDir(), "pwned")
	cmd := childCmd("args", `'a;b'`, `"c && d"`, `$HOME`, `|`, `>`+marker, "`x`", `$(x)`, `*`)
	r := decodeRun(t, e.call("rw", "run_with_secrets", runArgs(cmd, nil)))
	var got []string
	for _, line := range strings.Split(strings.TrimSpace(r.Stdout), "\n") {
		got = append(got, strings.TrimPrefix(strings.TrimRight(line, "\r"), "arg="))
	}
	want := []string{"a;b", "c && d", "$HOME", "|", ">" + marker, "`x`", "$(x)", "*"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("argv = %q\nwant   %q", got, want)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a redirect was interpreted by a shell")
	}
}

func TestRunAllowlist(t *testing.T) {
	exe := `"` + os.Args[0] + `"`
	setup := func(list ...string) *testEnv {
		return newTestEnv(t, envOpts{cfgFn: func(c *config.Server) { c.MCP.AllowRun = true; c.MCP.RunAllowlist = list }})
	}

	t.Run("prefix entry", func(t *testing.T) {
		e := setup(exe + " __child__")
		r := decodeRun(t, e.call("rw", "run_with_secrets", runArgs(childCmd("exit", "3"), nil)))
		if r.ExitCode != 3 {
			t.Fatalf("result = %+v", r)
		}
	})
	t.Run("multi-word entry", func(t *testing.T) {
		e := setup(exe + " __child__ exit")
		decodeRun(t, e.call("rw", "run_with_secrets", runArgs(childCmd("exit", "0"), nil)))
		e.wantToolError(e.call("rw", "run_with_secrets", runArgs(childCmd("print", "DB_PASSWORD"), nil)), "not allowed")
	})
	t.Run("entry must match word for word", func(t *testing.T) {
		e := setup("go test")
		for _, cmd := range []string{
			"go install",
			"go",
			"gotest",
			"go-test",
			"/usr/bin/go test",
			"./go test",
			"go; rm -rf /",
			"go test; rm -rf /x", // second word is "test;", not "test"
		} {
			e.wantToolError(e.call("rw", "run_with_secrets", runArgs(cmd, nil)), "not allowed")
		}
	})
	t.Run("shell metacharacters never smuggle a command past the allowlist", func(t *testing.T) {
		e := setup("npm")
		marker := filepath.Join(t.TempDir(), "pwned")
		for _, cmd := range []string{
			"npm; rm -rf /",
			"npm&&x",
			"npm|x",
			"npm$(x)",
			"`npm`",
			"npmx",
			"npm.exe",
			"/tmp/evil/npm",
			"x npm",
			`"npm;" x`,
			"npm;touch " + marker,
			"npm&&touch " + marker,
		} {
			o := e.call("rw", "run_with_secrets", runArgs(cmd, nil))
			if !o.IsError || !strings.Contains(o.Text, "not allowed") {
				t.Errorf("%q was not refused by the allowlist: %.80s", cmd, o.Text)
			}
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatal("a command after a metacharacter was executed")
		}
	})
	t.Run("blank entries allow nothing", func(t *testing.T) {
		e := setup("", "   ")
		e.wantToolError(e.call("rw", "run_with_secrets", runArgs(childCmd("pwd"), nil)), "not allowed")
	})
	t.Run("empty allowlist allows any command", func(t *testing.T) {
		e := setup()
		decodeRun(t, e.call("rw", "run_with_secrets", runArgs(childCmd("pwd"), nil)))
	})
	t.Run("allowlisted run is audited without arguments", func(t *testing.T) {
		e := setup(exe + " __child__")
		e.call("rw", "run_with_secrets", runArgs(childCmd("args", "TOPSECRETARG-9f3k"), nil))
		e.call("rw", "run_with_secrets", runArgs("rm TOPSECRETARG-9f3k", nil))
		for _, ev := range e.auditEvents() {
			b, _ := json.Marshal(ev)
			if strings.Contains(string(b), "TOPSECRETARG") {
				t.Fatalf("audit event holds command-line arguments: %s", b)
			}
		}
		ev := e.findEvent("mcp.run", "ok", "rw-full")
		if ev == nil || ev.Detail != "cmd="+os.Args[0]+" exit=0" || ev.Workspace != "dev" {
			t.Fatalf("event = %+v", ev)
		}
		if e.findEvent("mcp.run", "denied", "rw-full") == nil {
			t.Fatal("allowlist refusal not audited")
		}
	})
}

func TestRunTimeout(t *testing.T) {
	e := newTestEnv(t, envOpts{cfgFn: allowRun})
	for _, mode := range []string{"sleep", "spawn"} { // spawn: a grandchild holds the pipes too
		t.Run(mode, func(t *testing.T) {
			start := time.Now()
			o := e.call("rw", "run_with_secrets", runArgs(childCmd(mode), map[string]any{"timeout_s": 1}))
			elapsed := time.Since(start)
			r := decodeRun(t, o)
			if !r.TimedOut || r.ExitCode != -1 {
				t.Fatalf("result = %+v", r)
			}
			// The whole tree must die with the timeout; otherwise the open pipes would
			// hold the call until the 3 s wait delay.
			if elapsed > 2500*time.Millisecond {
				t.Fatalf("took %v, want the process tree killed after ~1s", elapsed)
			}
			if mode == "sleep" && !strings.Contains(r.Stdout, "started") {
				t.Errorf("output before the timeout is kept: %q", r.Stdout)
			}
		})
	}
	if ev := e.findEvent("mcp.run", "ok", "rw-full"); ev == nil || !strings.Contains(ev.Detail, "timed_out") {
		t.Errorf("timeout not audited: %+v", ev)
	}
}

func TestRunOutputCap(t *testing.T) {
	e := newTestEnv(t, envOpts{cfgFn: allowRun})
	r := decodeRun(t, e.call("rw", "run_with_secrets", runArgs(childCmd("big", "2000000"), nil)))
	if r.ExitCode != 0 {
		t.Fatalf("exit = %d", r.ExitCode)
	}
	if len(r.Stdout) != maxOutput+len(truncatedMark) || !strings.HasSuffix(r.Stdout, truncatedMark) {
		t.Fatalf("stdout length %d, want %d with marker", len(r.Stdout), maxOutput+len(truncatedMark))
	}
	r = decodeRun(t, e.call("rw", "run_with_secrets", runArgs(childCmd("big", "1000"), nil)))
	if len(r.Stdout) != 1000 || strings.Contains(r.Stdout, "truncated") {
		t.Fatalf("small output altered: %d bytes", len(r.Stdout))
	}
}

func TestRunAudit(t *testing.T) {
	e := newTestEnv(t, envOpts{cfgFn: allowRun})
	e.call("runonly", "run_with_secrets", runArgs(childCmd("print", "DB_PASSWORD"), nil))
	e.call("admin", "run_with_secrets", map[string]any{"command": childCmd("pwd"), "workspace": "nope"})
	e.call("ro", "run_with_secrets", map[string]any{"command": childCmd("pwd"), "workspace": "prod"})
	if ev := e.findEvent("mcp.run", "ok", "rw-runonly"); ev == nil || ev.Workspace != "dev" || !strings.HasSuffix(ev.Detail, " exit=0") {
		t.Errorf("ok event = %+v", ev)
	}
	if e.findEvent("mcp.run", "error", "admin-full") == nil {
		t.Error("unknown workspace not audited")
	}
	if e.findEvent("mcp.run", "denied", "ro-full") == nil {
		t.Error("invisible workspace not audited as denied")
	}
	for _, ev := range e.auditEvents() {
		b, _ := json.Marshal(ev)
		e.noValues("audit "+ev.Action, string(b))
		if strings.Contains(string(b), "DB_PASSWORD\"") && ev.Action == "mcp.run" && ev.Key != "" {
			t.Errorf("run event carries a key: %s", b)
		}
	}
	e.noValues("error log", e.errLog.String())
}

func TestSplitCommand(t *testing.T) {
	tests := []struct {
		in    string
		posix bool
		want  []string
		err   string
	}{
		{"npm test", true, []string{"npm", "test"}, ""},
		{"  npm   test  ", true, []string{"npm", "test"}, ""},
		{"a\tb\nc\r\nd", true, []string{"a", "b", "c", "d"}, ""},
		{`echo "hello world"`, true, []string{"echo", "hello world"}, ""},
		{`echo 'hello  world'`, true, []string{"echo", "hello  world"}, ""},
		{`echo "a 'b' c"`, true, []string{"echo", "a 'b' c"}, ""},
		{`echo 'a "b" c'`, true, []string{"echo", `a "b" c`}, ""},
		{`echo a\ b`, true, []string{"echo", "a b"}, ""},
		{`echo "a\"b"`, true, []string{"echo", `a"b`}, ""},
		{`echo "a\\b"`, true, []string{"echo", `a\b`}, ""},
		{`echo "a\nb"`, true, []string{"echo", `a\nb`}, ""},
		{`echo 'a\nb'`, true, []string{"echo", `a\nb`}, ""},
		{`echo "\$HOME"`, true, []string{"echo", "$HOME"}, ""},
		{`echo "" ''`, true, []string{"echo", "", ""}, ""},
		{`a"b c"d'e f'g`, true, []string{"ab cde fg"}, ""},
		{"npm; rm -rf /", true, []string{"npm;", "rm", "-rf", "/"}, ""},
		{"npm&&x", true, []string{"npm&&x"}, ""},
		{"a | b > c < d & e $(f) `g` $H *", true, []string{"a", "|", "b", ">", "c", "<", "d", "&", "e", "$(f)", "`g`", "$H", "*"}, ""},
		{"héllo wörld", true, []string{"héllo", "wörld"}, ""},
		{"a \\\nb", true, []string{"a", "b"}, ""},
		{`echo "oops`, true, nil, "unterminated double quote"},
		{`echo 'oops`, true, nil, "unterminated single quote"},
		{`echo "a\"`, true, nil, "unterminated double quote"},
		{`echo a\`, true, nil, "trailing backslash"},
		{"", true, nil, "empty"},
		{"   \t ", true, nil, "empty"},
		{`""`, true, nil, "command name is empty"},
		{"a\x00b", true, nil, "NUL"},
		// Windows mode: backslashes are literal, so paths survive.
		{`C:\tools\node.exe run "C:\my dir\x.js"`, false, []string{`C:\tools\node.exe`, "run", `C:\my dir\x.js`}, ""},
		{`echo "a\"b"`, false, []string{"echo", `a"b`}, ""},
		{`echo a\ b`, false, []string{"echo", `a\`, "b"}, ""},
		{`echo "oops`, false, nil, "unterminated double quote"},
	}
	for _, tc := range tests {
		got, err := splitCommand(tc.in, tc.posix)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("splitCommand(%q, %v) error = %v, want %q", tc.in, tc.posix, err, tc.err)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("splitCommand(%q, %v) = %q, %v; want %q", tc.in, tc.posix, got, err, tc.want)
		}
	}
}

func TestCommandAllowed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("case-insensitive on Windows; covered by TestRunAllowlist")
	}
	tests := []struct {
		argv  []string
		allow []string
		want  bool
	}{
		{[]string{"npm", "test"}, []string{"npm"}, true},
		{[]string{"npm"}, []string{"npm"}, true},
		{[]string{"npm", "install"}, []string{"npm"}, true},
		{[]string{"npm", "test", "--watch"}, []string{"npm test"}, true},
		{[]string{"npm", "install"}, []string{"npm test"}, false},
		{[]string{"npm"}, []string{"npm test"}, false},
		{[]string{"npm", "install"}, []string{"pytest", "npm install"}, true},
		{[]string{"NPM"}, []string{"npm"}, false},
		{[]string{"npm;"}, []string{"npm"}, false},
		{[]string{"npm&&x"}, []string{"npm"}, false},
		{[]string{"/tmp/npm"}, []string{"npm"}, false},
		{[]string{"npm", "test"}, []string{`"npm" 'test'`}, true},
		{[]string{"npm test"}, []string{"npm test"}, false}, // one argument containing a space
		{[]string{"npm", "test"}, []string{`"npm test"`}, false},
		{[]string{"npm", "test"}, []string{`"unterminated`}, false},
		{[]string{"npm"}, []string{""}, false},
		{[]string{"npm"}, nil, false},
	}
	for _, tc := range tests {
		if got := commandAllowed(tc.argv, tc.allow); got != tc.want {
			t.Errorf("commandAllowed(%q, %q) = %v, want %v", tc.argv, tc.allow, got, tc.want)
		}
	}
}

func TestBuildEnv(t *testing.T) {
	base := []string{"PATH=/bin", "HOME=/h", "ENVPIN_MASTER_PASSWORD=pw", "envpin_token=t", "EnvPin_X=1", "ENVPINISH=ok", "DB=old", "=C:=C:\\x"}
	got := buildEnv(base, map[string]string{"DB": "new", "Z": "z", "A": "a"})
	want := []string{"PATH=/bin", "HOME=/h", "ENVPINISH=ok", "=C:=C:\\x", "A=a", "DB=new", "Z=z"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %q\nwant  %q", got, want)
	}
	// The input slice is not modified.
	if base[2] != "ENVPIN_MASTER_PASSWORD=pw" {
		t.Fatal("base modified")
	}
}

func TestCapBuf(t *testing.T) {
	var c capBuf
	n, err := c.Write([]byte("hello"))
	if n != 5 || err != nil || c.String() != "hello" {
		t.Fatalf("small write: %d %v %q", n, err, c.String())
	}
	var big capBuf
	chunk := []byte(strings.Repeat("é", 1000)) // 2000 bytes, so the cut lands mid-rune
	for i := 0; i < 1000; i++ {
		if n, err := big.Write(chunk); n != len(chunk) || err != nil {
			t.Fatalf("write must never fail or shorten: %d %v", n, err)
		}
	}
	s := big.String()
	if !strings.HasSuffix(s, truncatedMark) || len(s) > maxOutput+len(truncatedMark) {
		t.Fatalf("len = %d", len(s))
	}
	body := strings.TrimSuffix(s, truncatedMark)
	if !isValidUTF8(body) {
		t.Fatal("truncation cut a rune in half")
	}
}

func isValidUTF8(s string) bool { return strings.ToValidUTF8(s, "") == s }

func TestSignedExit(t *testing.T) {
	for in, want := range map[int]int{0: 0, 7: 7, 255: 255, -1: -1, 4294963238: -4058, 4294967295: -1, 2147483647: 2147483647} {
		if got := signedExit(in); got != want {
			t.Errorf("signedExit(%d) = %d, want %d", in, got, want)
		}
	}
}
