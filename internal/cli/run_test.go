package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/wire"
)

const (
	t12Token     = "epk_RUNTOKEN_abcdef0123456789"
	t12RunOnly   = "epk_RUNONLY_abcdef0123456789"
	t12Secret    = "s3cr3t-value-123"
	t12HelperEnv = "ENVPIN_RUN_HELPER"
)

// ---- helper child process: the test binary itself ----

// TestRunHelperProcess is not a test: with ENVPIN_RUN_HELPER=1 it acts as the child
// process of `ep run` (args after the second "--": mode, params...).
func TestRunHelperProcess(t *testing.T) {
	if os.Getenv(t12HelperEnv) != "1" {
		return
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	if len(args) == 0 {
		os.Exit(2)
	}
	switch args[0] {
	case "exit": // exit N
		n, _ := strconv.Atoi(args[1])
		os.Exit(n)
	case "env": // env NAME... -> NAME=value lines
		for _, n := range args[1:] {
			os.Stdout.WriteString(n + "=" + os.Getenv(n) + "\n")
		}
	case "check": // check NAME VALUE -> exit 0 if equal, 9 otherwise
		if os.Getenv(args[1]) != args[2] {
			os.Exit(9)
		}
	case "dump-env":
		for _, e := range os.Environ() {
			os.Stdout.WriteString(e + "\n")
		}
	case "out", "err": // out|err PIECE... -> each piece is a separate write
		f := os.Stdout
		if args[0] == "err" {
			f = os.Stderr
		}
		for _, p := range args[1:] {
			f.WriteString(p)
			time.Sleep(15 * time.Millisecond)
		}
	case "stdin":
		b := make([]byte, 64)
		n, _ := os.Stdin.Read(b)
		os.Stdout.Write(b[:n])
	case "wait-term": // wait-term READYFILE: exit 42 on SIGTERM (unix test)
		waitTerm(args[1])
	case "count-int": // count-int READYFILE OUTFILE: write the number of SIGINTs received (unix test)
		countInt(args[1], args[2])
	case "spawn-tree": // spawn-tree READYFILE MARKERFILE (unix test)
		spawnTree(args[1], args[2])
	case "term-marker": // term-marker READYFILE MARKERFILE (unix test)
		termMarker(args[1], args[2])
	case "stubborn": // stubborn READYFILE: ignore SIGTERM, write pid to READYFILE (linux test)
		stubborn(args[1])
	case "cli": // cli ARGS...: run the envpin CLI in this process (unix test)
		root := NewRootCmd()
		root.SetArgs(args[1:])
		if err := root.Execute(); err != nil {
			if ee, ok := err.(*exitError); ok {
				os.Exit(ee.code)
			}
			os.Stderr.WriteString("Error: " + err.Error() + "\n")
			os.Exit(1)
		}
	}
	os.Exit(0)
}

// ---- fake API ----

type t12API struct {
	mu      sync.Mutex
	vars    []wire.EnvVar
	skipped []string
	reqs    []wire.EnvRequest
	calls   int
}

func (f *t12API) handler() http.Handler {
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(wire.VersionHeader, "0.0.0")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	fail := func(w http.ResponseWriter, status int, code, msg string) {
		reply(w, status, wire.ErrorBody{Error: wire.ErrorDetail{Code: code, Message: msg}})
	}
	mux.HandleFunc("/api/v1/version", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, wire.Version{})
	})
	mux.HandleFunc("/api/v1/env", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls++
		auth := r.Header.Get("Authorization")
		if auth != "Bearer "+t12Token && auth != "Bearer "+t12RunOnly {
			fail(w, 401, "unauthorized", "invalid or expired token")
			return
		}
		var req wire.EnvRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			fail(w, 400, "bad_request", "bad body")
			return
		}
		f.reqs = append(f.reqs, req)
		// D10: run-only tokens only with purpose=run and shell=json.
		if auth == "Bearer "+t12RunOnly && (req.Purpose != "run" || req.Shell != "json") {
			fail(w, 403, "forbidden", "run-only token")
			return
		}
		keys := make([]string, 0, len(f.vars))
		for _, v := range f.vars {
			keys = append(keys, v.Key)
		}
		reply(w, 200, wire.EnvResponse{Workspace: req.Workspace, Count: len(f.vars), Keys: keys, Skipped: f.skipped, Vars: f.vars})
	})
	return mux
}

// t12Setup starts the fake API and points the CLI at it with the given token.
func t12Setup(t *testing.T, token string, vars []wire.EnvVar, skipped ...string) *t12API {
	t.Helper()
	f := &t12API{vars: vars, skipped: skipped}
	srv := httptest.NewServer(f.handler())
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("ENVPIN_CLIENT_CONFIG", filepath.Join(dir, ".envpin", "config.yaml"))
	t.Setenv("ENVPIN_SERVER", srv.URL)
	t.Setenv("ENVPIN_TOKEN", token)
	t.Setenv("ENVPIN_WORKSPACE", "")
	t.Setenv("ENVPIN_SECURITY", "")
	t.Setenv(t12HelperEnv, "1")
	return f
}

// t12Run runs `ep <pre...> -- <this test binary as helper> <helperArgs...>`.
func t12Run(t *testing.T, stdin string, pre []string, helperArgs ...string) (stdout, stderr string, err error) {
	t.Helper()
	args := append([]string{"run"}, pre...)
	args = append(args, "--", os.Args[0], "-test.run=^TestRunHelperProcess$", "--")
	args = append(args, helperArgs...)
	return t12Exec(stdin, args...)
}

func t12Exec(stdin string, args ...string) (string, string, error) {
	root := NewRootCmd()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetIn(strings.NewReader(stdin))
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), errb.String(), err
}

func t12Code(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	ee, ok := err.(*exitError)
	if !ok {
		t.Fatalf("expected *exitError or nil, got %T: %v", err, err)
	}
	return ee.code
}

var t12Vars = []wire.EnvVar{
	{Key: "DB_PASSWORD", Value: t12Secret, Sensitive: true},
	{Key: "LOG_LEVEL", Value: "debug", Sensitive: false},
}

// ---- tests ----

func TestRunInjectsAndKeepsEnvironment(t *testing.T) {
	f := t12Setup(t, t12Token, t12Vars)
	t.Setenv("T12_EXISTING", "keepme")
	t.Setenv("DB_PASSWORD", "old-value")

	out, errs, err := t12Run(t, "", []string{"--tag", "backend", "--tag", "db", "-w", "ai-agent"}, "env", "DB_PASSWORD", "LOG_LEVEL", "T12_EXISTING")
	if c := t12Code(t, err); c != 0 {
		t.Fatalf("exit %d, stderr %q", c, errs)
	}
	// The child got the real values (checked separately, so redaction cannot hide a bug)...
	if _, _, err := t12Run(t, "", nil, "check", "DB_PASSWORD", t12Secret); t12Code(t, err) != 0 {
		t.Error("child did not receive the real DB_PASSWORD (or the old value was not overridden)")
	}
	// ...but only redacted values reach us. Non-sensitive values are shown.
	want := "DB_PASSWORD=[REDACTED:DB_PASSWORD]\nLOG_LEVEL=debug\nT12_EXISTING=keepme\n"
	if out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	if errs != "" {
		t.Errorf("stderr = %q, want empty", errs)
	}
	if strings.Contains(out+errs, t12Secret) {
		t.Error("secret value reached the output")
	}
	req := f.reqs[0]
	wantReq := wire.EnvRequest{Workspace: "ai-agent", Tags: []string{"backend", "db"}, Shell: "json", Purpose: "run"}
	if !reflect.DeepEqual(req, wantReq) {
		t.Errorf("request = %+v, want %+v", req, wantReq)
	}
}

func TestRunDefaultWorkspaceAndNoTags(t *testing.T) {
	f := t12Setup(t, t12Token, t12Vars)
	if _, _, err := t12Run(t, "", nil, "exit", "0"); t12Code(t, err) != 0 {
		t.Fatal(err)
	}
	if r := f.reqs[0]; r.Workspace != "default" || len(r.Tags) != 0 || r.Purpose != "run" || r.Shell != "json" {
		t.Errorf("request = %+v", r)
	}
}

func TestRunRedactsOutputAndErrors(t *testing.T) {
	cases := []struct {
		name, stream string
		pieces       []string
		want         string
	}{
		{"whole line", "out", []string{"pw=" + t12Secret + "\n"}, "pw=[REDACTED:DB_PASSWORD]\n"},
		{"split write", "out", []string{"pw=s3cr3t-", "value-123", " ok\n"}, "pw=[REDACTED:DB_PASSWORD] ok\n"},
		{"split in three", "out", []string{"s3c", "r3t-val", "ue-123\n"}, "[REDACTED:DB_PASSWORD]\n"},
		{"at the very end, no newline", "out", []string{"x " + t12Secret}, "x [REDACTED:DB_PASSWORD]"},
		{"partial prefix at end is kept", "out", []string{"x s3cr3t-val"}, "x s3cr3t-val"},
		{"stderr whole", "err", []string{"fail: " + t12Secret + "\n"}, "fail: [REDACTED:DB_PASSWORD]\n"},
		{"stderr split, no newline", "err", []string{"fail: s3cr3t", "-value-123"}, "fail: [REDACTED:DB_PASSWORD]"},
		{"non-sensitive untouched", "out", []string{"level=debug\n"}, "level=debug\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t12Setup(t, t12Token, t12Vars)
			out, errs, err := t12Run(t, "", nil, append([]string{tc.stream}, tc.pieces...)...)
			if c := t12Code(t, err); c != 0 {
				t.Fatalf("exit %d (stderr %q)", c, errs)
			}
			got, other := out, errs
			if tc.stream == "err" {
				got, other = errs, out
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
			if other != "" {
				t.Errorf("other stream = %q, want empty", other)
			}
		})
	}
}

func TestRunExitCodes(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"zero", []string{"exit", "0"}, 0},
		{"three", []string{"exit", "3"}, 3},
		{"seventeen", []string{"exit", "17"}, 17},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t12Setup(t, t12Token, t12Vars)
			_, _, err := t12Run(t, "", nil, tc.args...)
			if got := t12Code(t, err); got != tc.want {
				t.Errorf("exit = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestRunCommandNotFound(t *testing.T) {
	f := t12Setup(t, t12Token, t12Vars)
	out, errs, err := t12Exec("", "run", "--", "definitely-not-a-command-xyz", "arg")
	if c := t12Code(t, err); c != 127 {
		t.Errorf("exit = %d, want 127", c)
	}
	if out != "" || !strings.Contains(errs, "command not found: definitely-not-a-command-xyz") {
		t.Errorf("stdout %q stderr %q", out, errs)
	}
	if f.calls != 0 {
		t.Errorf("a missing command must not fetch secrets (calls=%d)", f.calls)
	}
	// A path that does not exist is "not found" too.
	_, _, err = t12Exec("", "run", "--", filepath.Join(t.TempDir(), "nope"))
	if c := t12Code(t, err); c != 127 {
		t.Errorf("missing path: exit = %d, want 127", c)
	}
}

func TestRunCannotStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a file that exists but is not executable")
	}
	t12Setup(t, t12Token, t12Vars)
	p := filepath.Join(t.TempDir(), "notexec")
	if err := os.WriteFile(p, []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, errs, err := t12Exec("", "run", "--", p)
	if c := t12Code(t, err); c != 126 {
		t.Errorf("exit = %d, want 126 (stderr %q)", c, errs)
	}
	if !strings.Contains(errs, "cannot run") {
		t.Errorf("stderr = %q", errs)
	}
}

func TestRunExpiredSkippedWarning(t *testing.T) {
	t12Setup(t, t12Token, t12Vars, "OLD_KEY", "OLDER_KEY")
	out, errs, err := t12Run(t, "", nil, "env", "LOG_LEVEL")
	if c := t12Code(t, err); c != 0 {
		t.Fatalf("exit %d", c)
	}
	want := "warning: skipped expired secret OLD_KEY\nwarning: skipped expired secret OLDER_KEY\n"
	if errs != want {
		t.Errorf("stderr = %q, want %q", errs, want)
	}
	if out != "LOG_LEVEL=debug\n" {
		t.Errorf("stdout = %q", out)
	}
}

func TestRunOnlyToken(t *testing.T) {
	t12Setup(t, t12RunOnly, t12Vars)
	out, errs, err := t12Run(t, "", []string{"--tag", "backend"}, "env", "DB_PASSWORD")
	if c := t12Code(t, err); c != 0 {
		t.Fatalf("exit %d stderr %q", c, errs)
	}
	if out != "DB_PASSWORD=[REDACTED:DB_PASSWORD]\n" {
		t.Errorf("stdout = %q", out)
	}
	if _, _, err := t12Run(t, "", nil, "check", "DB_PASSWORD", t12Secret); t12Code(t, err) != 0 {
		t.Error("child did not get the real value with a run-only token")
	}
}

func TestRunDoesNotLeakToken(t *testing.T) {
	t12Setup(t, t12Token, t12Vars)
	out, errs, err := t12Run(t, "", []string{"--json"}, "dump-env")
	if c := t12Code(t, err); c != 0 {
		t.Fatalf("exit %d stderr %q", c, errs)
	}
	if strings.Contains(out+errs, t12Token) {
		t.Error("ENVPIN_TOKEN reached the output")
	}
	if !strings.Contains(out, "ENVPIN_TOKEN=[REDACTED:ENVPIN_TOKEN]") {
		t.Errorf("token not redacted in child output:\n%s", out)
	}
	if strings.Contains(out+errs, t12Secret) {
		t.Error("secret reached the output")
	}
}

func TestRunJSONFlagIgnored(t *testing.T) {
	t12Setup(t, t12Token, t12Vars)
	out, errs, err := t12Run(t, "", []string{"--json"}, "out", "hello\n")
	if c := t12Code(t, err); c != 0 {
		t.Fatalf("exit %d stderr %q", c, errs)
	}
	if out != "hello\n" {
		t.Errorf("stdout = %q: with --json, stdout must still be only the child's output", out)
	}
}

func TestRunNothingToRedactPassesThrough(t *testing.T) {
	t12Setup(t, t12Token, []wire.EnvVar{{Key: "LOG_LEVEL", Value: "debug"}})
	out, _, err := t12Run(t, "", nil, "out", "plain ", "text")
	if c := t12Code(t, err); c != 0 || out != "plain text" {
		t.Errorf("exit %d out %q", c, out)
	}
}

func TestRunStdinPassthrough(t *testing.T) {
	t12Setup(t, t12Token, t12Vars)
	out, _, err := t12Run(t, "from stdin", nil, "stdin")
	if c := t12Code(t, err); c != 0 || out != "from stdin" {
		t.Errorf("exit %d out %q", c, out)
	}
}

func TestRunUsageErrors(t *testing.T) {
	f := t12Setup(t, t12Token, t12Vars)
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"no command", []string{"run", "--tag", "x", "--"}, "no command given"},
		{"bare run", []string{"run"}, "no command given"},
		{"only flags", []string{"run", "--tag", "x"}, "no command given"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, _, err := t12Exec("", tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want containing %q", err, tc.want)
			}
			if _, isExit := err.(*exitError); isExit {
				t.Errorf("usage error must not be an exit-code error")
			}
			if out != "" {
				t.Errorf("stdout = %q", out)
			}
		})
	}
	if f.calls != 0 {
		t.Errorf("usage errors must not call the API (calls=%d)", f.calls)
	}
}

func TestRunNotLoggedInAndBadToken(t *testing.T) {
	t12Setup(t, "", t12Vars)
	_, _, err := t12Run(t, "", nil, "exit", "0")
	if err == nil || !strings.Contains(err.Error(), "ep login") {
		t.Errorf("no token: err = %v", err)
	}
	t12Setup(t, "epk_wrong", t12Vars)
	_, _, err = t12Run(t, "", nil, "exit", "0")
	if err == nil || !strings.Contains(err.Error(), "ep login") {
		t.Errorf("bad token: err = %v", err)
	}
}

func TestRunSkipsUnusableNames(t *testing.T) {
	t12Setup(t, t12Token, []wire.EnvVar{
		{Key: "BAD=KEY", Value: "xxxxxxxx", Sensitive: true},
		{Key: "OK_KEY", Value: "yyyyyyyy", Sensitive: true},
	})
	out, errs, err := t12Run(t, "", nil, "env", "OK_KEY")
	if c := t12Code(t, err); c != 0 {
		t.Fatalf("exit %d", c)
	}
	if out != "OK_KEY=[REDACTED:OK_KEY]\n" {
		t.Errorf("stdout = %q", out)
	}
	if !strings.Contains(errs, `skipped "BAD=KEY"`) || strings.Contains(errs, "xxxxxxxx") {
		t.Errorf("stderr = %q", errs)
	}
}

func TestMergeEnv(t *testing.T) {
	vars := []wire.EnvVar{{Key: "Api_Key", Value: "new"}, {Key: "ADDED", Value: "1"}}
	base := []string{"=C:=C:\\work", "PATH=/bin", "API_KEY=old", "api_key=old2", "Api_Key=old3", "KEEP=x"}
	cases := []struct {
		name string
		ci   bool
		want []string
	}{
		{"case-sensitive (unix)", false, []string{"=C:=C:\\work", "PATH=/bin", "API_KEY=old", "api_key=old2", "KEEP=x", "Api_Key=new", "ADDED=1"}},
		{"case-insensitive (windows)", true, []string{"=C:=C:\\work", "PATH=/bin", "KEEP=x", "Api_Key=new", "ADDED=1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := mergeEnv(base, vars, tc.ci); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %q\nwant %q", got, tc.want)
			}
		})
	}
	if len(base) != 6 || base[2] != "API_KEY=old" {
		t.Error("mergeEnv modified its input")
	}
}

func TestEnvName(t *testing.T) {
	cases := map[string]string{
		"A=b":           "A",
		"A=":            "A",
		"A=b=c":         "A",
		"=C:=C:\\x":     "=C:",
		"NOEQUALS":      "NOEQUALS",
		"":              "",
		"=":             "=",
		"=X":            "=X",
		"PATH=C:\\a;b=": "PATH",
	}
	for in, want := range cases {
		if got := envName(in); got != want {
			t.Errorf("envName(%q) = %q, want %q", in, got, want)
		}
	}
}

// On Windows an existing "path" variable must be replaced by a secret named "PATH"-style
// regardless of case, and the child must see exactly one.
func TestRunWindowsCaseInsensitiveOverride(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows only")
	}
	t12Setup(t, t12Token, []wire.EnvVar{{Key: "Mixed_Case", Value: "from-vault", Sensitive: false}})
	t.Setenv("MIXED_CASE", "from-shell")
	out, _, err := t12Run(t, "", nil, "env", "MIXED_CASE", "mixed_case")
	if c := t12Code(t, err); c != 0 {
		t.Fatalf("exit %d", c)
	}
	if out != "MIXED_CASE=from-vault\nmixed_case=from-vault\n" {
		t.Errorf("stdout = %q", out)
	}
}

func TestTooBigMessage(t *testing.T) {
	huge := strings.Repeat("x", 130*1024)
	msg := tooBigMessage("tool", []wire.EnvVar{{Key: "BIG", Value: huge}, {Key: "SMALL", Value: "v"}})
	if !strings.Contains(msg, "BIG (130 KiB)") || strings.Contains(msg, "SMALL") || strings.Contains(msg, "xxxx") || !strings.Contains(msg, "--tag") {
		t.Errorf("msg = %q", msg)
	}
	// Nothing individually oversized: the total is the problem.
	msg = tooBigMessage("tool", []wire.EnvVar{{Key: "A", Value: "v"}})
	if strings.Contains(msg, " A ") || !strings.Contains(msg, "together") {
		t.Errorf("msg = %q", msg)
	}
}

func TestRunDirectoryIsNotRunnable(t *testing.T) {
	f := t12Setup(t, t12Token, t12Vars)
	dir := t.TempDir()
	_, errs, err := t12Exec("", "run", "--", dir)
	if c := t12Code(t, err); c != 126 {
		t.Errorf("exit = %d, want 126 (stderr %q)", c, errs)
	}
	if !strings.Contains(errs, "is a directory") {
		t.Errorf("stderr = %q", errs)
	}
	if f.calls != 0 {
		t.Errorf("no API call expected, got %d", f.calls)
	}
}
