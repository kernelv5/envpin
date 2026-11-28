// Package shell_test drives the ep shell hooks in real shells.
//
// It builds the real envpin binary, serves the real REST API (internal/api, in memory) and
// runs scripts in the shells that exist on the machine:
//
//	Linux/macOS: bash, zsh (and pwsh if installed)
//	Windows:     Windows PowerShell 5.1 (powershell.exe) and PowerShell 7 (pwsh.exe)
//
// Every script is run twice: as-is and "strict" (bash/zsh: set -eu; PowerShell:
// $ErrorActionPreference='Stop' + Set-StrictMode -Version Latest).
// Shells that are not installed are skipped with a message.
package shell_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/api"
	"github.com/kernelv5/envpin/internal/audit"
	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/shellquote"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
)

var (
	realBin string // directory with the real envpin
	fakeBin string // directory with fakeep installed as "ep"
)

func TestMain(m *testing.M) {
	code := func() int {
		root, err := repoRoot()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		tmp, err := os.MkdirTemp("", "envpin-shell-bin-")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer os.RemoveAll(tmp)
		exe := "ep"
		if runtime.GOOS == "windows" {
			exe += ".exe"
		}
		realBin = filepath.Join(tmp, "real")
		fakeBin = filepath.Join(tmp, "fake")
		for _, b := range []struct{ dir, pkg string }{{realBin, "./cmd/ep"}, {fakeBin, "./test/shell/fakeep"}} {
			if err := os.MkdirAll(b.dir, 0o755); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			cmd := exec.Command(goTool(), "build", "-o", filepath.Join(b.dir, exe), b.pkg)
			cmd.Dir = root
			if out, err := cmd.CombinedOutput(); err != nil {
				fmt.Fprintf(os.Stderr, "build %s: %v\n%s", b.pkg, err, out)
				return 1
			}
		}
		return m.Run()
	}()
	os.Exit(code)
}

func goTool() string {
	if p, err := exec.LookPath("go"); err == nil {
		return p
	}
	name := "go"
	if runtime.GOOS == "windows" {
		name = "go.exe"
	}
	//nolint:staticcheck // SA1019: last resort when go is not on PATH; the test binary's build-time GOROOT is the best guess (GOROOT is unset under go test)
	return filepath.Join(runtime.GOROOT(), "bin", name)
}

func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("go.mod not found above %s", dir)
		}
		dir = parent
	}
}

// ---------------------------------------------------------------- fixture: real API server

// Hostile values: quotes, $, backticks, command substitution, backslashes, newlines (LF and
// CRLF), trailing newline, unicode, smart quotes (the PowerShell single-quote characters),
// emoji, leading/trailing spaces.
const (
	valHostile = "it's a \"test\" $HOME $(echo pwned) `id` \\n \\\\ ; | & * ? ! # ~ {a,b} <x> %PATH% $env:PATH"
	valLines   = "line1\nline2\r\nline3\ttab\n"
	valUnicode = "  \u00fcn\u00ef \u2713 \u65e5\u672c\u8a9e \U0001F600 \u2019smart\u2019 \u201cquotes\u201d \u2018x\u2018 \u201elow\u201c \u2039a\u203a \u201by\u201b  "
	valPlain   = "plain-value-1"
)

type seedItem struct {
	ws, key, value, typ string
	tags                []string
	expired             bool
}

var seedItems = []seedItem{
	{ws: "dev", key: "A_ONLY", value: valPlain, tags: []string{"a"}},
	{ws: "dev", key: "B_ONLY", value: valPlain, tags: []string{"b"}},
	{ws: "dev", key: "AB_ONE", value: valHostile, tags: []string{"a", "b"}},
	{ws: "dev", key: "AB_TWO", value: valLines, tags: []string{"a", "b", "extra"}},
	{ws: "dev", key: "AB_THREE", value: valUnicode, tags: []string{"b", "a"}},
	{ws: "dev", key: "EXPIRED_AB", value: "expired-value-zzz", tags: []string{"a", "b"}, expired: true},
	{ws: "dev", key: "NOTE_AB", value: "a note body", typ: store.TypeNote, tags: []string{"a", "b"}},
	{ws: "prod", key: "PROD_KEY", value: "prod-value-9", tags: []string{"p"}},
	// D24: names that change how envpin / the shell run code (tag "sys"); load must skip them all.
	{ws: "dev", key: "SYS_OK", value: "sys-ok", tags: []string{"sys"}},
	// D24 sizes (tag "big"): 200000 never fits; 40000 does not fit on Windows (32766 units).
	{ws: "dev", key: "BIG_SMALL", value: "small", tags: []string{"big"}},
	{ws: "dev", key: "BIG_MID", value: strings.Repeat("m", 40000), tags: []string{"big"}},
	{ws: "dev", key: "BIG_HUGE", value: strings.Repeat("h", 200000), tags: []string{"big"}},
}

// 30 secrets of 100,000 bytes (tag "agg"): each fits alone, together they exceed the environment budget.
func init() {
	for i := 0; i < 30; i++ {
		seedItems = append(seedItems, seedItem{ws: "dev", key: fmt.Sprintf("AGG_%02d", i), value: strings.Repeat("a", 100000), tags: []string{"agg"}})
	}
}

// protectedKeys are stored as secrets with tag "sys" (values are what an attacker would want).
var protectedKeys = []string{
	"ENVPIN_SECURITY", "ENVPIN_SERVER", "ENVPIN_TOKEN", "ENVPIN_LOADED", "ENVPIN_HOOK", "ENVPIN_WORKSPACE",
	"PATH", "path", "PATHEXT", "ComSpec", "PSModulePath", "LD_PRELOAD", "DYLD_INSERT_LIBRARIES",
	"PROMPT_COMMAND", "PROMPT", "BASH_ENV", "ENV", "IFS", "SHELLOPTS", "BASHOPTS",
	"PS0", "PS1", "PS2", "PS3", "PS4", "ZDOTDIR", "FPATH", "CDPATH", "cdpath", "GLOBIGNORE", "HISTFILE",
	// BUG-6: variables the shell evaluates (mail check, zsh prompts, ...) or that end the session.
	"MAIL", "MAILPATH", "MAILCHECK", "RPROMPT", "RPROMPT2", "RPS1", "RPS2", "PROMPT2", "PROMPT3", "PROMPT4",
	"SPROMPT", "TIMEFMT", "WATCHFMT", "PROMPT_EOL_MARK", "POSTEDIT", "TMOUT", "NULLCMD", "READNULLCMD",
}

// unchangedKeys are the protected variables whose value load must leave alone (ENVPIN_LOADED is
// the one variable load legitimately sets).
var unchangedKeys = func() []string {
	var ks []string
	for _, k := range protectedKeys {
		if k != "ENVPIN_LOADED" {
			ks = append(ks, k)
		}
	}
	return ks
}()

func init() {
	for _, k := range protectedKeys {
		seedItems = append(seedItems, seedItem{ws: "dev", key: k, value: "off-evil-" + k, tags: []string{"sys"}})
	}
}

var (
	abKeys  = []string{"AB_ONE", "AB_THREE", "AB_TWO"} // load --tag a --tag b in dev, sorted
	allKeys = []string{"A_ONLY", "B_ONLY", "AB_ONE", "AB_TWO", "AB_THREE", "EXPIRED_AB", "NOTE_AB", "PROD_KEY"}
)

type fixture struct {
	url           string
	admin, runOnl string
}

func startServer(t *testing.T) *fixture {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "envpin.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	kek, err := crypto.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	must(t, st.Unlock(kek))
	for _, ws := range []string{"dev", "prod"} {
		must(t, st.CreateWorkspace(ws))
	}
	admin := &store.User{Name: "admin", Role: auth.RoleAdmin, Grants: map[string]string{}}
	must(t, st.CreateUser(admin))
	mk := func(tok store.Token) string {
		plain, hash, err := auth.NewToken()
		must(t, err)
		tok.UserID, tok.Hash = admin.ID, hash
		must(t, st.CreateToken(&tok))
		return plain
	}
	fx := &fixture{admin: mk(store.Token{Label: "admin"}), runOnl: mk(store.Token{Label: "run-only", RunOnly: true})}
	for _, it := range seedItems {
		item := store.Item{Key: it.key, Value: it.value, Type: it.typ, Sensitive: true, Tags: it.tags}
		if item.Type == "" {
			item.Type = store.TypeSecret
		}
		if it.expired {
			past := time.Now().Add(-time.Hour)
			item.ExpiresAt = &past
		}
		_, err := st.PutItem(it.ws, item, "seed")
		must(t, err)
	}
	cfg := config.DefaultServer()
	sessions := auth.NewSessions(15 * time.Minute)
	errLog := &bytes.Buffer{}
	h := api.New(api.Deps{
		Cfg: &cfg, Store: st, Sessions: sessions, Audit: audit.New(st, errLog), ErrLog: errLog,
		Auth: auth.NewAuthenticator(st, sessions, auth.NewLimiter(100000, time.Minute)),
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	fx.url = srv.URL
	return fx
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// wantValue is what dump prints for a seeded key that must be set.
func wantValue(key string) string {
	for _, it := range seedItems {
		if it.key == key {
			return b64(it.value)
		}
	}
	panic("unknown key " + key)
}

// ---------------------------------------------------------------- dialects

// dialect generates the script text of one shell family.
type dialect interface {
	header(strict bool, hookArg, hookFile string) []string
	mark(name string) []string
	run(args ...string) []string                    // call envpin, print "RC <code>"
	runStdin(input string, args ...string) []string // same, with one line on stdin
	direct(args ...string) []string                 // call the binary, bypassing the hook
	dump(keys ...string) []string                   // "VAR KEY=<base64 of value>|<unset>"
	env(name string) []string                       // "ENV NAME=<value>|<unset>"
	setenv(name, value string) []string
	unsetenv(name string) []string
	localvar(name, value string) []string // an UNEXPORTED shell variable (none on PowerShell)
	unsetlocal(name string) []string
	footer() []string
}

type posix struct{}

func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (posix) header(strict bool, hookArg, hookFile string) []string {
	h := []string{}
	if strict {
		h = append(h, "set -eu")
	}
	hookLine := `eval "$(ep shell init ` + hookArg + `)"`
	if hookFile != "" {
		hookLine = `eval "$(cat ` + shq(hookFile) + `)"`
	}
	return append(h,
		hookLine,
		`dump() {
  for k in "$@"; do
    if eval '[ "${'"$k"'+x}" = x ]'; then
      v=$(eval 'printf %s "$'"$k"'"' | base64 | tr -d '\n')
      echo "VAR $k=$v"
    else
      echo "VAR $k=<unset>"
    fi
  done
}`)
}
func (posix) mark(n string) []string {
	return []string{"echo '=== " + n + "'", "echo '=== " + n + "' >&2"}
}
func (posix) run(args ...string) []string {
	return []string{"rc=0; ep " + shJoin(args) + " || rc=$?", `echo "RC $rc"`}
}
func (posix) runStdin(input string, args ...string) []string {
	return []string{
		"rc=0; ep " + shJoin(args) + " <<'ETEOF' || rc=$?",
		input,
		"ETEOF",
		`echo "RC $rc"`,
	}
}
func (posix) direct(args ...string) []string {
	return []string{"rc=0; command ep " + shJoin(args) + " || rc=$?", `echo "RC $rc"`}
}
func (posix) dump(keys ...string) []string  { return []string{"dump " + strings.Join(keys, " ")} }
func (posix) env(n string) []string         { return []string{`echo "ENV ` + n + `=${` + n + `-<unset>}"`} }
func (posix) setenv(n, v string) []string   { return []string{"export " + n + "=" + shq(v)} }
func (posix) unsetenv(n string) []string    { return []string{"unset " + n} }
func (posix) footer() []string              { return []string{"echo END"} }
func (posix) localvar(n, v string) []string { return []string{n + "=" + shq(v)} }
func (posix) unsetlocal(n string) []string  { return []string{"unset " + n} }

func shJoin(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = shq(a)
	}
	return strings.Join(q, " ")
}

type powershell struct{}

func psq(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func psJoin(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = psq(a)
	}
	return strings.Join(q, " ")
}

func (powershell) header(strict bool, _, hookFile string) []string {
	h := []string{}
	if strict {
		h = append(h, "$ErrorActionPreference = 'Stop'", "Set-StrictMode -Version Latest")
	}
	hookLine := "Invoke-Expression (& ep shell init powershell | Out-String)"
	if hookFile != "" {
		hookLine = "Invoke-Expression ((Get-Content -Raw -LiteralPath " + psq(hookFile) + ") | Out-String)"
	}
	return append(h,
		hookLine,
		`function dump {
    foreach ($k in $args) {
        $v = [Environment]::GetEnvironmentVariable($k)
        if ($null -eq $v) { "VAR $k=<unset>" }
        else { "VAR $k=" + [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($v)) }
    }
}`)
}
func (powershell) mark(n string) []string {
	return []string{"'=== " + n + "'", "[Console]::Error.WriteLine('=== " + n + "')"}
}
func (powershell) run(args ...string) []string {
	return []string{"ep " + psJoin(args), `"RC $LASTEXITCODE"`}
}
func (powershell) runStdin(input string, args ...string) []string {
	return []string{psq(input) + " | ep " + psJoin(args), `"RC $LASTEXITCODE"`}
}
func (powershell) direct(args ...string) []string {
	return []string{
		"& (Get-Command ep -CommandType Application | Select-Object -First 1).Source " + psJoin(args),
		`"RC $LASTEXITCODE"`,
	}
}
func (powershell) dump(keys ...string) []string {
	q := make([]string, len(keys))
	for i, k := range keys {
		q[i] = psq(k)
	}
	return []string{"dump " + strings.Join(q, " ")}
}
func (powershell) env(n string) []string {
	return []string{"$v = [Environment]::GetEnvironmentVariable(" + psq(n) + "); if ($null -eq $v) { 'ENV " + n + "=<unset>' } else { \"ENV " + n + "=$v\" }"}
}
func (p powershell) setenv(n, v string) []string {
	if v == "" {
		return p.unsetenv(n)
	}
	return []string{"[Environment]::SetEnvironmentVariable(" + psq(n) + ", " + psq(v) + ")"}
}
func (powershell) unsetenv(n string) []string {
	return []string{"Remove-Item -LiteralPath " + psq("Env:"+n) + " -ErrorAction SilentlyContinue"}
}
func (powershell) footer() []string                 { return []string{"'END'"} }
func (powershell) localvar(string, string) []string { return nil }
func (powershell) unsetlocal(string) []string       { return nil }

// ---------------------------------------------------------------- shells

type shellDef struct {
	name    string // test name
	hookArg string // ep shell init <arg>
	exe     string
	args    func(script string) []string
	ext     string
	d       dialect
}

func availableShells(t *testing.T) []shellDef {
	t.Helper()
	var all []shellDef
	add := func(s shellDef, lookup string) {
		p, err := exec.LookPath(lookup)
		if err != nil {
			t.Logf("SKIP %s: %q not found", s.name, lookup)
			return
		}
		s.exe = p
		all = append(all, s)
	}
	psArgs := func(script string) []string {
		return []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script}
	}
	if runtime.GOOS == "windows" {
		add(shellDef{name: "powershell5.1", hookArg: "powershell", args: psArgs, ext: ".ps1", d: powershell{}}, "powershell")
		add(shellDef{name: "pwsh7", hookArg: "powershell", args: psArgs, ext: ".ps1", d: powershell{}}, "pwsh")
		return all
	}
	add(shellDef{name: "bash", hookArg: "bash", args: func(s string) []string { return []string{"--noprofile", "--norc", s} }, ext: ".sh", d: posix{}}, "bash")
	add(shellDef{name: "zsh", hookArg: "zsh", args: func(s string) []string { return []string{"-f", s} }, ext: ".zsh", d: posix{}}, "zsh")
	add(shellDef{name: "pwsh7", hookArg: "powershell", args: psArgs, ext: ".ps1", d: powershell{}}, "pwsh")
	return all
}

// output is the parsed result of a script run: lines per "=== name" section, per stream.
type output struct {
	out, err       map[string][]string
	rawOut, rawErr string
}

func parseSections(s string) map[string][]string {
	m := map[string][]string{}
	cur := "(start)"
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "=== ") {
			cur = strings.TrimPrefix(line, "=== ")
			m[cur] = nil
			continue
		}
		if line == "" {
			continue
		}
		m[cur] = append(m[cur], line)
	}
	return m
}

// runScript writes the script, runs it in the shell with binDir first on PATH and returns the
// sections. extraEnv entries are KEY=VALUE.
func runScript(t *testing.T, sh shellDef, binDir string, extraEnv []string, lines []string) *output {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "test"+sh.ext)
	text := strings.Join(lines, "\n") + "\n"
	must(t, os.WriteFile(script, []byte(text), 0o600))

	env := []string{}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(strings.ToUpper(kv), "ENVPIN_") {
			continue
		}
		env = append(env, kv)
	}
	pathKey := "PATH"
	for i, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); strings.EqualFold(k, "PATH") {
			pathKey = k
			env = append(env[:i], env[i+1:]...)
			break
		}
	}
	env = append(env, pathKey+"="+binDir+string(os.PathListSeparator)+os.Getenv(pathKey), "ENVPIN_CLIENT_CONFIG="+filepath.Join(dir, "no-config.yaml"))
	env = append(env, extraEnv...)

	cmd := exec.Command(sh.exe, sh.args(script)...)
	cmd.Dir = dir
	cmd.Env = env
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	done := make(chan error, 1)
	must(t, cmd.Start())
	go func() { done <- cmd.Wait() }()
	var werr error
	select {
	case werr = <-done:
	case <-time.After(2 * time.Minute):
		_ = cmd.Process.Kill()
		t.Fatalf("%s timed out\nstdout:\n%s\nstderr:\n%s", sh.name, so.String(), se.String())
	}
	code := 0
	if werr != nil {
		if ee, ok := werr.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatal(werr)
		}
	}
	o := &output{out: parseSections(so.String()), err: parseSections(se.String()), rawOut: so.String(), rawErr: se.String()}
	if os.Getenv("SHELLTEST_DEBUG") != "" {
		t.Logf("--- %s script ---\n%s\n--- stdout ---\n%s\n--- stderr ---\n%s", sh.name, text, so.String(), se.String())
	}
	if code != 0 {
		t.Fatalf("%s exited %d\n--- script ---\n%s\n--- stdout ---\n%s\n--- stderr ---\n%s", sh.name, code, text, so.String(), se.String())
	}
	if !strings.Contains(o.rawOut, "END") {
		t.Fatalf("%s: script did not reach its end\n--- stdout ---\n%s\n--- stderr ---\n%s", sh.name, so.String(), se.String())
	}
	return o
}

type variant struct {
	name   string
	strict bool
}

var variants = []variant{{"plain", false}, {"strict", true}}

func lines(parts ...[]string) []string {
	var all []string
	for _, p := range parts {
		all = append(all, p...)
	}
	return all
}

// ---------------------------------------------------------------- assertions

func eq(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\n got  %q\n want %q", what, got, want)
	}
}

func dumpWant(set map[string]bool, keys ...string) []string {
	var w []string
	for _, k := range keys {
		if set[k] {
			w = append(w, "VAR "+k+"="+wantValue(k))
		} else {
			w = append(w, "VAR "+k+"=<unset>")
		}
	}
	return w
}

func setOf(keys ...string) map[string]bool {
	m := map[string]bool{}
	for _, k := range keys {
		m[k] = true
	}
	return m
}

func hasLine(lines []string, sub string) bool {
	for _, l := range lines {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- TestRealHooks

func TestRealHooks(t *testing.T) {
	shells := availableShells(t)
	if len(shells) == 0 {
		t.Skip("no supported shell installed")
	}
	for _, sh := range shells {
		for _, v := range variants {
			t.Run(sh.name+"/"+v.name, func(t *testing.T) {
				fx := startServer(t)
				d := sh.d
				hookFile := ""
				extra := []string{"ENVPIN_SERVER=" + fx.url, "ENVPIN_TOKEN=" + fx.admin, "ENVPIN_WORKSPACE=dev"}

				var s [][]string
				s = append(s, d.header(v.strict, sh.hookArg, hookFile))
				step := func(name string, body ...[]string) {
					s = append(s, d.mark(name))
					s = append(s, body...)
				}
				abSet := append([]string{}, abKeys...)

				// load --tag a --tag b: exactly the secrets carrying both tags, stdout silent.
				step("load_ab", d.run("load", "--tag", "a", "--tag", "b"))
				step("load_ab_state", d.dump(allKeys...), d.env("ENVPIN_LOADED"), d.env("ENVPIN_HOOK"))
				// a second workspace adds to the loaded set (D18).
				step("load_prod", d.run("-w", "prod", "load"), d.dump("PROD_KEY"), d.env("ENVPIN_LOADED"))
				step("load_verbose", d.run("load", "--verbose", "--tag", "a", "--tag", "b"), d.env("ENVPIN_LOADED"))
				step("unload", d.run("unload"))
				step("unload_state", d.dump(allKeys...), d.env("ENVPIN_LOADED"), d.env("ENVPIN_HOOK"))
				step("load_zero", d.run("load", "--tag", "nomatch"), d.dump(allKeys...), d.env("ENVPIN_LOADED"))
				// D24: protected names are never set (nothing redirected, no code run, masking stays on).
				step("sys_before", d.dump(unchangedKeys...), d.env("ENVPIN_LOADED"))
				step("sys_load", d.run("load", "--tag", "sys"))
				step("sys_after", d.dump(unchangedKeys...), d.dump("SYS_OK"), d.env("ENVPIN_LOADED"), d.run("security", "status"), d.run("-w", "dev", "secrets", "get", "A_ONLY"))
				step("sys_unload", d.run("unload"), d.dump("SYS_OK"))
				// D24 sizes: oversize values are skipped, later commands still run.
				step("big_load", d.run("load", "--tag", "big"), d.dump("BIG_SMALL", "BIG_MID", "BIG_HUGE"), d.direct("security", "status"), d.run("unload"),
					d.dump("BIG_SMALL", "BIG_MID", "BIG_HUGE"))
				// D24 clobber: a variable the user already had is not overwritten, and unload keeps it.
				step("clobber", d.setenv("AB_ONE", "precious-original"), d.run("load", "--tag", "a", "--tag", "b"),
					d.dump("AB_ONE", "AB_TWO", "AB_THREE"), d.env("ENVPIN_LOADED"), d.run("unload"), d.dump("AB_ONE", "AB_TWO", "AB_THREE"), d.unsetenv("AB_ONE"))
				// BUG-8: an unexported bash/zsh variable of the same name is not overwritten, nor removed by unload.
				if sh.hookArg != "powershell" {
					step("unexported", d.localvar("AB_ONE", "unexported-local"), d.run("load", "--tag", "a", "--tag", "b"),
						d.dump("AB_ONE", "AB_TWO", "AB_THREE"), d.env("ENVPIN_LOADED"), d.run("unload"), d.dump("AB_ONE", "AB_TWO", "AB_THREE"), d.unsetlocal("AB_ONE"))
				}
				// BUG-7: 30 x 100 KB secrets must not push the environment past what exec() accepts.
				step("agg", d.run("load", "--tag", "agg"), d.direct("security", "status"), d.run("unload"), d.direct("security", "status"))
				// global flags before the command word.
				for i, gf := range [][]string{{"--json"}, {"-w", "dev"}, {"--workspace", "dev"}, {"--workspace=dev"}, {"-wdev"}, {"--verbose", "-w", "dev"}} {
					args := append(append([]string{}, gf...), "load", "--tag", "a", "--tag", "b")
					step(fmt.Sprintf("gf%d", i), d.run(args...), d.dump("AB_ONE", "A_ONLY"), d.run("unload"), d.dump("AB_ONE"))
				}
				// failures: nothing is evaluated, the exit code is the binary's.
				step("load_fail", d.run("-w", "nonexistent", "load"), d.dump("AB_ONE"), d.env("ENVPIN_LOADED"))
				step("load_runonly",
					d.setenv("ENVPIN_TOKEN", fx.runOnl), d.run("load"), d.setenv("ENVPIN_TOKEN", fx.admin), d.dump("AB_ONE"))
				// no hook: the real binary explains and exits 1.
				step("nohook_load", d.direct("load"))
				step("nohook_unload", d.direct("unload"))
				step("nohook_security", d.direct("security", "off"), d.env("ENVPIN_SECURITY"))
				// security on/off, per session.
				step("sec_status_on", d.run("security"), d.run("security", "status"), d.env("ENVPIN_SECURITY"))
				step("sec_decline", d.runStdin("n", "security", "off"), d.env("ENVPIN_SECURITY"))
				step("sec_off", d.runStdin("y", "security", "off"), d.env("ENVPIN_SECURITY"))
				step("sec_status_off", d.run("security", "status"), d.run("security", "off"))
				step("sec_on", d.run("security", "on"), d.env("ENVPIN_SECURITY"))
				step("sec_yes", d.run("security", "off", "--yes"), d.env("ENVPIN_SECURITY"), d.run("security", "on"), d.env("ENVPIN_SECURITY"))
				step("sec_final", d.env("ENVPIN_SECURITY"), d.env("ENVPIN_HOOK"))
				step("end")
				s = append(s, d.footer())

				o := runScript(t, sh, realBin, extra, lines(s...))
				fail := func() {
					if t.Failed() {
						t.Logf("--- stdout ---\n%s\n--- stderr ---\n%s", o.rawOut, o.rawErr)
					}
				}
				defer fail()
				ok := []string{"RC 0"}

				// load --tag a --tag b
				eq(t, "load_ab stdout (only the exit code: no code, no values)", o.out["load_ab"], ok...)
				eq(t, "load_ab stderr", o.err["load_ab"],
					"Warning: skipped expired secret EXPIRED_AB.", `Loaded 3 secrets from workspace "dev".`)
				eq(t, "load_ab_state", o.out["load_ab_state"], append(dumpWant(setOf(abSet...), allKeys...),
					"ENV ENVPIN_LOADED="+strings.Join(abKeys, ","), "ENV ENVPIN_HOOK=<unset>")...)
				eq(t, "load_prod stdout", o.out["load_prod"], "RC 0", "VAR PROD_KEY="+wantValue("PROD_KEY"),
					"ENV ENVPIN_LOADED="+strings.Join(append(append([]string{}, abKeys...), "PROD_KEY"), ","))
				eq(t, "load_prod stderr", o.err["load_prod"], `Loaded 1 secret from workspace "prod".`)
				eq(t, "load_verbose stdout", o.out["load_verbose"], "RC 0",
					"ENV ENVPIN_LOADED="+strings.Join(append(append([]string{}, abKeys...), "PROD_KEY"), ","))
				eq(t, "load_verbose stderr", o.err["load_verbose"],
					"Warning: skipped expired secret EXPIRED_AB.", `Loaded 3 secrets from workspace "dev".`, "Keys: "+strings.Join(abKeys, ", "))

				// unload
				eq(t, "unload stdout", o.out["unload"], ok...)
				eq(t, "unload stderr", o.err["unload"], "Unloaded 4 secrets.")
				eq(t, "unload_state", o.out["unload_state"], append(dumpWant(nil, allKeys...),
					"ENV ENVPIN_LOADED=<unset>", "ENV ENVPIN_HOOK=<unset>")...)

				// zero matches
				eq(t, "load_zero stdout", o.out["load_zero"], append(append([]string{"RC 0"}, dumpWant(nil, allKeys...)...), "ENV ENVPIN_LOADED=<unset>")...)
				if !hasLine(o.err["load_zero"], `Loaded 0 secrets from workspace "dev".`) || !hasLine(o.err["load_zero"], "Hint:") {
					t.Errorf("load_zero stderr = %q", o.err["load_zero"])
				}

				// D24: protected names
				eq(t, "sys_load stdout", o.out["sys_load"], "RC 0")
				if !hasLine(o.err["sys_load"], `Loaded 1 secret from workspace "dev".`) || countLines(o.err["sys_load"], "Warning: skipped") != len(protectedKeys) {
					t.Errorf("sys_load stderr = %q", o.err["sys_load"])
				}
				for _, k := range protectedKeys {
					if !hasLine(o.err["sys_load"], "skipped "+k+":") {
						t.Errorf("sys_load: no warning naming %s", k)
					}
				}
				before := o.out["sys_before"]
				after := o.out["sys_after"]
				n := len(unchangedKeys)
				if len(before) != n+1 || len(after) < n {
					t.Fatalf("sys_before/after = %q / %q", before, after)
				}
				eq(t, "protected variables unchanged by load", after[:n], before[:n]...)
				eq(t, "sys_before LOADED", before[n:], "ENV ENVPIN_LOADED=<unset>")
				eq(t, "sys_after rest", after[n:], "VAR SYS_OK="+wantValue("SYS_OK"), "ENV ENVPIN_LOADED=SYS_OK", "RC 0", "plai********", "RC 0")
				if !hasLine(o.err["sys_after"], "Security is on") {
					t.Errorf("masking must stay on: stderr = %q", o.err["sys_after"])
				}
				if strings.Contains(o.rawErr, "off-evil-") || hasLine(o.out["sys_after"], "evil") {
					t.Errorf("a protected value appeared in output")
				}
				eq(t, "sys_unload", o.out["sys_unload"], "RC 0", "VAR SYS_OK=<unset>")

				// D24 sizes
				bigLoaded, bigWarn := "VAR BIG_MID="+wantValue("BIG_MID"), 1
				bigCount := "2"
				if runtime.GOOS == "windows" {
					bigLoaded, bigWarn, bigCount = "VAR BIG_MID=<unset>", 2, "1"
				}
				eq(t, "big_load stdout", o.out["big_load"], "RC 0", "VAR BIG_SMALL="+wantValue("BIG_SMALL"), bigLoaded, "VAR BIG_HUGE=<unset>", "Security is on: sensitive values are masked.", "RC 0", "RC 0",
					"VAR BIG_SMALL=<unset>", "VAR BIG_MID=<unset>", "VAR BIG_HUGE=<unset>")
				if !hasLine(o.err["big_load"], "Loaded "+bigCount+" secret") || countLines(o.err["big_load"], "Warning: skipped") != bigWarn ||
					!hasLine(o.err["big_load"], "skipped BIG_HUGE: value is too large") || !hasLine(o.err["big_load"], "the limit is") {
					t.Errorf("big_load stderr = %q", o.err["big_load"])
				}

				// D24 clobber
				eq(t, "clobber stdout", o.out["clobber"], "RC 0", "VAR AB_ONE="+b64("precious-original"), "VAR AB_TWO="+wantValue("AB_TWO"), "VAR AB_THREE="+wantValue("AB_THREE"),
					"ENV ENVPIN_LOADED=AB_THREE,AB_TWO", "RC 0", "VAR AB_ONE="+b64("precious-original"), "VAR AB_TWO=<unset>", "VAR AB_THREE=<unset>")
				if !hasLine(o.err["clobber"], "Warning: AB_ONE is already set in this shell; not overwritten (unset it first).") ||
					!hasLine(o.err["clobber"], `Loaded 2 secrets from workspace "dev".`) || !hasLine(o.err["clobber"], "Unloaded 2 secrets.") {
					t.Errorf("clobber stderr = %q", o.err["clobber"])
				}

				if sh.hookArg != "powershell" {
					eq(t, "unexported stdout", o.out["unexported"], "RC 0", "VAR AB_ONE="+b64("unexported-local"), "VAR AB_TWO="+wantValue("AB_TWO"), "VAR AB_THREE="+wantValue("AB_THREE"),
						"ENV ENVPIN_LOADED=AB_THREE,AB_TWO", "RC 0", "VAR AB_ONE="+b64("unexported-local"), "VAR AB_TWO=<unset>", "VAR AB_THREE=<unset>")
					if !hasLine(o.err["unexported"], "Warning: AB_ONE is already set in this shell; not overwritten (unset it first).") || !hasLine(o.err["unexported"], "Unloaded 2 secrets.") {
						t.Errorf("unexported stderr = %q", o.err["unexported"])
					}
				}
				{
					status := "Security is on: sensitive values are masked."
					eq(t, "agg stdout (every later command still starts)", o.out["agg"], "RC 0", status, "RC 0", "RC 0", status, "RC 0")
					loaded := -1
					for _, l := range o.err["agg"] {
						if _, err := fmt.Sscanf(l, "Loaded %d secret", &loaded); err == nil {
							break
						}
					}
					skipped := countLines(o.err["agg"], "Warning: skipped AGG_")
					if runtime.GOOS == "windows" {
						// 100,000 units never fit a Windows variable.
						if loaded != 0 || skipped != 30 || !hasLine(o.err["agg"], "value is too large") {
							t.Errorf("agg (windows): loaded=%d skipped=%d stderr=%q", loaded, skipped, o.err["agg"])
						}
					} else if loaded < 5 || loaded > 10 || skipped != 30-loaded || countLines(o.err["agg"], "budget of 1048576 bytes") != skipped {
						t.Errorf("agg: loaded=%d skipped=%d stderr=%.600q", loaded, skipped, o.err["agg"])
					}
				}

				// global flags before the command word
				for i := 0; i < 6; i++ {
					name := fmt.Sprintf("gf%d", i)
					eq(t, name+" stdout", o.out[name], "RC 0", "VAR AB_ONE="+wantValue("AB_ONE"), "VAR A_ONLY=<unset>", "RC 0", "VAR AB_ONE=<unset>")
					if !hasLine(o.err[name], `Loaded 3 secrets from workspace "dev".`) || !hasLine(o.err[name], "Unloaded 3 secrets.") {
						t.Errorf("%s stderr = %q", name, o.err[name])
					}
				}

				// failures
				eq(t, "load_fail stdout", o.out["load_fail"], "RC 1", "VAR AB_ONE=<unset>", "ENV ENVPIN_LOADED=<unset>")
				if !hasLine(o.err["load_fail"], "Error:") {
					t.Errorf("load_fail stderr = %q", o.err["load_fail"])
				}
				eq(t, "load_runonly stdout", o.out["load_runonly"], "RC 1", "VAR AB_ONE=<unset>")
				if !hasLine(o.err["load_runonly"], "this token is run-only") || !hasLine(o.err["load_runonly"], "ep run -- <command>") {
					t.Errorf("load_runonly stderr = %q", o.err["load_runonly"])
				}

				// no hook
				for _, n := range []string{"nohook_load", "nohook_unload", "nohook_security"} {
					if o.out[n][0] != "RC 1" {
						t.Errorf("%s stdout = %q, want RC 1", n, o.out[n])
					}
					for _, want := range []string{`eval "$(ep shell init bash)"`, `eval "$(ep shell init zsh)"`,
						"Invoke-Expression (& ep shell init powershell | Out-String)", "ep run -- <command>"} {
						if !hasLine(o.err[n], want) {
							t.Errorf("%s stderr lacks %q:\n%s", n, want, strings.Join(o.err[n], "\n"))
						}
					}
				}
				eq(t, "nohook_security stdout", o.out["nohook_security"], "RC 1", "ENV ENVPIN_SECURITY=<unset>")

				// security
				eq(t, "sec_status_on stdout", o.out["sec_status_on"], "RC 0", "RC 0", "ENV ENVPIN_SECURITY=<unset>")
				if n := countLines(o.err["sec_status_on"], "Security is on"); n != 2 {
					t.Errorf("sec_status_on stderr = %q", o.err["sec_status_on"])
				}
				eq(t, "sec_decline stdout", o.out["sec_decline"], "RC 1", "ENV ENVPIN_SECURITY=<unset>")
				if !hasLine(o.err["sec_decline"], "[y/N]") || !hasLine(o.err["sec_decline"], "Cancelled") {
					t.Errorf("sec_decline stderr = %q", o.err["sec_decline"])
				}
				eq(t, "sec_off stdout", o.out["sec_off"], "RC 0", "ENV ENVPIN_SECURITY=off")
				if !hasLine(o.err["sec_off"], "values will be shown in clear text in this terminal session") || !hasLine(o.err["sec_off"], "[y/N]") {
					t.Errorf("sec_off stderr = %q", o.err["sec_off"])
				}
				eq(t, "sec_status_off stdout", o.out["sec_status_off"], "RC 0", "RC 0")
				if !hasLine(o.err["sec_status_off"], "Security is off: values are shown in clear text") || !hasLine(o.err["sec_status_off"], "already off") {
					t.Errorf("sec_status_off stderr = %q", o.err["sec_status_off"])
				}
				eq(t, "sec_on stdout", o.out["sec_on"], "RC 0", "ENV ENVPIN_SECURITY=<unset>")
				eq(t, "sec_yes stdout", o.out["sec_yes"], "RC 0", "ENV ENVPIN_SECURITY=off", "RC 0", "ENV ENVPIN_SECURITY=<unset>")
				eq(t, "sec_final stdout", o.out["sec_final"], "ENV ENVPIN_SECURITY=<unset>", "ENV ENVPIN_HOOK=<unset>")

				// No value may ever reach stderr (messages only), in any form.
				for _, secret := range []string{"pwned", "\u00fcn\u00ef", "line1", valPlain, "prod-value-9", "expired-value-zzz", "$(echo"} {
					if strings.Contains(o.rawErr, secret) {
						t.Errorf("a secret value fragment %q appeared on stderr", secret)
					}
				}
				if os.Getenv("ENVPIN_SECURITY") != "" || os.Getenv("ENVPIN_LOADED") != "" {
					t.Errorf("the test process environment was modified")
				}

				// A brand-new shell process never has the variable.
				fresh := runScript(t, sh, realBin, extra, lines(d.header(false, sh.hookArg, ""), d.env("ENVPIN_SECURITY"), d.env("ENVPIN_LOADED"), d.footer()))
				eq(t, "fresh shell", fresh.out["(start)"], "ENV ENVPIN_SECURITY=<unset>", "ENV ENVPIN_LOADED=<unset>", "END")
			})
		}
	}
}

func countLines(lines []string, sub string) int {
	n := 0
	for _, l := range lines {
		if strings.Contains(l, sub) {
			n++
		}
	}
	return n
}

// `ep secret load|unload` go through the hook under both names of the group: `secret` and the
// older `secrets`.
func TestRealSecretsLoadUnload(t *testing.T) {
	probe := exec.Command(filepath.Join(realBin, exeName()), "secrets", "load", "--help")
	if out, err := probe.CombinedOutput(); err != nil || !strings.Contains(string(out), "--tag") {
		t.Skip("`ep secrets load` is not available yet (the secrets command group is T10)")
	}
	for _, sh := range availableShells(t) {
		for _, group := range []string{"secret", "secrets"} {
			sh, group := sh, group
			t.Run(sh.name+"/"+group, func(t *testing.T) { realSecretsLoadUnload(t, sh, group) })
		}
	}
}

func realSecretsLoadUnload(t *testing.T, sh shellDef, group string) {
	{
		func() {
			fx := startServer(t)
			d := sh.d
			extra := []string{"ENVPIN_SERVER=" + fx.url, "ENVPIN_TOKEN=" + fx.admin, "ENVPIN_WORKSPACE=dev"}
			o := runScript(t, sh, realBin, extra, lines(
				d.header(true, sh.hookArg, ""),
				d.mark("load"), d.run(group, "load", "--tag", "a", "--tag", "b"), d.dump(allKeys...),
				d.mark("unload"), d.run("--json", group, "unload"), d.dump(allKeys...), d.env("ENVPIN_LOADED"),
				d.mark("mask"), d.run(group, "get", "A_ONLY"), d.runStdin("y", "security", "off"), d.run(group, "get", "A_ONLY"),
				d.run("security", "on"), d.run(group, "get", "A_ONLY"),
				d.mark("end"), d.footer()))
			// show/get mask by default; `security off` reveals only in this session; `security on` masks again.
			eq(t, "mask", o.out["mask"], "plai********", "RC 0", "RC 0", valPlain, "RC 0", "RC 0", "plai********", "RC 0")
			eq(t, "load", o.out["load"], append([]string{"RC 0"}, dumpWant(setOf(abKeys...), allKeys...)...)...)
			eq(t, "unload", o.out["unload"], append(append([]string{"RC 0"}, dumpWant(nil, allKeys...)...), "ENV ENVPIN_LOADED=<unset>")...)
		}()
	}
}

func exeName() string {
	if runtime.GOOS == "windows" {
		return "ep.exe"
	}
	return "ep"
}

// ---------------------------------------------------------------- TestHookProtocol (fake binary)

type detectCase struct {
	args   []string
	hooked bool
}

var detectCases = []detectCase{
	// hooked
	{[]string{"load"}, true},
	{[]string{"unload"}, true},
	{[]string{"security"}, true},
	{[]string{"security", "off"}, true},
	{[]string{"security", "on"}, true},
	{[]string{"security", "status"}, true},
	{[]string{"secrets", "load"}, true},
	{[]string{"secrets", "unload"}, true},
	{[]string{"load", "--tag", "a", "--tag", "b"}, true},
	{[]string{"load", "--verbose"}, true},
	{[]string{"--json", "load"}, true},
	{[]string{"--verbose", "load"}, true},
	{[]string{"-w", "dev", "load"}, true},
	{[]string{"--workspace", "dev", "load"}, true},
	{[]string{"--workspace=dev", "load"}, true},
	{[]string{"-wdev", "load"}, true},
	{[]string{"-w=dev", "load"}, true},
	{[]string{"--json", "-w", "dev", "--verbose", "unload"}, true},
	{[]string{"-w", "dev", "secrets", "load"}, true},
	{[]string{"secrets", "-w", "dev", "load"}, true},
	{[]string{"--json", "secrets", "--workspace=dev", "unload"}, true},
	{[]string{"security", "off", "--yes"}, true},
	{[]string{"-w", "load", "load"}, true}, // the first "load" is the value of -w
	// passed straight through
	{[]string{}, false},
	{[]string{"show"}, false},
	{[]string{"show", "--tag", "load"}, false},
	{[]string{"show", "version"}, false},
	{[]string{"status"}, false},
	{[]string{"ping"}, false},
	{[]string{"run", "--", "load"}, false},
	{[]string{"run", "--tag", "x", "--", "security", "off"}, false},
	{[]string{"secrets"}, false},
	{[]string{"secrets", "get", "load"}, false},
	{[]string{"secrets", "set", "KEY"}, false},
	{[]string{"workspace", "select", "load"}, false},
	{[]string{"-w", "load", "show"}, false}, // "load" is the value of -w
	{[]string{"--workspace", "security", "status"}, false},
	{[]string{"load", "--help"}, false},
	{[]string{"load", "-h"}, false},
	{[]string{"security", "--help"}, false},
	{[]string{"secrets", "load", "--help"}, false},
	{[]string{"--help"}, false},
	{[]string{"help", "load"}, false},
	{[]string{"shell", "init", "bash"}, false},
	{[]string{"completion", "bash"}, false},
	{[]string{"__complete", "load", "--ta"}, false},
	{[]string{"LOAD"}, false},
	{[]string{"loadx"}, false},
	{[]string{"--", "load"}, false},
}

type logRec struct {
	Hook      string   `json:"hook"`
	Args      []string `json:"args"`
	Stdin     string   `json:"stdin"`
	ShellVars string   `json:"shellvars"`
}

func readLog(t *testing.T, path string) []logRec {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var recs []logRec
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l == "" {
			continue
		}
		var r logRec
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			t.Fatalf("bad log line %q: %v", l, err)
		}
		recs = append(recs, r)
	}
	return recs
}

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	must(t, os.WriteFile(p, []byte(content), 0o600))
	return p
}

func TestHookProtocol(t *testing.T) {
	shells := availableShells(t)
	if len(shells) == 0 {
		t.Skip("no supported shell installed")
	}
	for _, sh := range shells {
		for _, v := range variants {
			t.Run(sh.name+"/"+v.name, func(t *testing.T) {
				d := sh.d
				logPath := filepath.Join(t.TempDir(), "calls.log")
				shell, err := shellquote.ParseShell(sh.hookArg)
				must(t, err)
				hostile := valHostile + "\n" + valUnicode
				var code strings.Builder
				for _, kv := range [][2]string{{"FAKE_A", hostile}, {"FAKE_B", "second"}, {"FAKE_C", valLines}} {
					line, err := shellquote.Export(shell, kv[0], kv[1])
					must(t, err)
					code.WriteString(line + "\n")
				}
				codeFile := writeFile(t, "code.txt", code.String())
				hookOut, err := exec.Command(filepath.Join(realBin, exeName()), "shell", "init", sh.hookArg).Output()
				must(t, err)
				hookFile := writeFile(t, "hook.txt", string(hookOut))
				extra := []string{"ENVPIN_FAKE_LOG=" + logPath}
				wantHook := sh.hookArg

				var s [][]string
				s = append(s, d.header(v.strict, sh.hookArg, hookFile))
				step := func(name string, body ...[]string) {
					s = append(s, d.mark(name))
					s = append(s, body...)
				}

				// 1. which commands are hooked
				for i, c := range detectCases {
					step(fmt.Sprintf("case%d", i), d.run(c.args...))
				}
				step("after_cases", d.env("ENVPIN_HOOK"))

				// 2. code printed by a hooked call (exit 0) runs in the current shell, exactly.
				step("eval_ok", d.setenv("ENVPIN_FAKE_STDOUT_FILE", codeFile), d.run("load"),
					d.dump("FAKE_A", "FAKE_B", "FAKE_C"), d.env("ENVPIN_HOOK"))
				step("eval_unset", d.run("unload"))
				// reset the variables, then show that a failing call evaluates nothing.
				step("eval_reset", d.unsetenv("FAKE_A"), d.unsetenv("FAKE_B"), d.unsetenv("FAKE_C"))
				step("eval_fail", d.setenv("ENVPIN_FAKE_STDOUT_FILE", codeFile), d.setenv("ENVPIN_FAKE_EXIT", "7"),
					d.run("load"), d.run("security", "off"), d.run("secrets", "unload"), d.dump("FAKE_A", "FAKE_B", "FAKE_C"))
				// 3. pass-through: exit code propagates, stdout is printed not evaluated.
				step("pass_exit", d.setenv("ENVPIN_FAKE_EXIT", "9"), d.run("show"), d.run("ping", "x"))
				step("pass_noeval", d.setenv("ENVPIN_FAKE_EXIT", "0"), d.run("show"), d.dump("FAKE_A", "FAKE_B", "FAKE_C"))
				step("clear", d.setenv("ENVPIN_FAKE_STDOUT_FILE", ""), d.setenv("ENVPIN_FAKE_EXIT", "0"))
				// 4. stdin reaches the binary for hooked and pass-through calls.
				step("stdin", d.setenv("ENVPIN_FAKE_STDIN", "1"), d.runStdin("hello-hooked", "security", "off"), d.runStdin("hello-pass", "show"),
					d.setenv("ENVPIN_FAKE_STDIN", "0"))
				// 5. arguments arrive unchanged.
				step("args", d.run("show", "a b", "it's", "$HOME", "x;y", "--tag=a", "-x"), d.run("run", "--", "echo", "hi"))
				// 6. a pre-existing ENVPIN_HOOK is replaced for the child and restored afterwards.
				step("preexisting", d.setenv("ENVPIN_HOOK", "keepme"), d.run("load"), d.env("ENVPIN_HOOK"), d.run("show"), d.env("ENVPIN_HOOK"), d.unsetenv("ENVPIN_HOOK"))
				// BUG-8: bash/zsh pass the NAMES of all shell variables (never values) to a hooked call only.
				step("shellvars", d.localvar("ZZ_UNEXPORTED_VAR", "zz-secret-value-123"), d.run("load"), d.run("show"), d.unsetlocal("ZZ_UNEXPORTED_VAR"))
				step("end")
				s = append(s, d.footer())

				o := runScript(t, sh, fakeBin, extra, lines(s...))
				defer func() {
					if t.Failed() {
						t.Logf("--- stdout ---\n%s\n--- stderr ---\n%s", o.rawOut, o.rawErr)
					}
				}()
				recs := readLog(t, logPath)
				idx := 0
				next := func(n int) []logRec {
					if idx+n > len(recs) {
						t.Fatalf("log has %d records, wanted %d more after %d", len(recs), n, idx)
					}
					r := recs[idx : idx+n]
					idx += n
					return r
				}

				for i, c := range detectCases {
					r := next(1)[0]
					wantH := "-"
					if c.hooked {
						wantH = wantHook
					}
					if r.Hook != wantH {
						t.Errorf("args %q: ENVPIN_HOOK in the binary = %q, want %q", c.args, r.Hook, wantH)
					}
					if strings.Join(r.Args, "\x00") != strings.Join(c.args, "\x00") {
						t.Errorf("args %q reached the binary as %q", c.args, r.Args)
					}
					if got := o.out[fmt.Sprintf("case%d", i)]; len(got) != 1 || got[0] != "RC 0" {
						t.Errorf("args %q: stdout = %q, want only RC 0", c.args, got)
					}
				}
				eq(t, "after_cases", o.out["after_cases"], "ENV ENVPIN_HOOK=<unset>")

				next(1) // eval_ok: load
				eq(t, "eval_ok", o.out["eval_ok"], "RC 0",
					"VAR FAKE_A="+b64(hostile), "VAR FAKE_B="+b64("second"), "VAR FAKE_C="+b64(valLines), "ENV ENVPIN_HOOK=<unset>")
				next(1) // eval_unset: unload (the fake prints the same code again)
				eq(t, "eval_unset", o.out["eval_unset"], "RC 0")
				next(3) // eval_fail
				eq(t, "eval_fail", o.out["eval_fail"], "RC 7", "RC 7", "RC 7",
					"VAR FAKE_A=<unset>", "VAR FAKE_B=<unset>", "VAR FAKE_C=<unset>")
				next(2) // pass_exit
				// pass-through prints the code text (not evaluated) before each exit code line.
				if n := countLines(o.out["pass_exit"], "RC 9"); n != 2 {
					t.Errorf("pass_exit: want two RC 9 lines, got %q", o.out["pass_exit"])
				}
				next(1) // pass_noeval
				if !hasLine(o.out["pass_noeval"], "FAKE_A") || !hasLine(o.out["pass_noeval"], "RC 0") {
					t.Errorf("pass_noeval: the code must be printed unchanged, got %q", o.out["pass_noeval"])
				}
				if !hasLine(o.out["pass_noeval"], "VAR FAKE_A=<unset>") || !hasLine(o.out["pass_noeval"], "VAR FAKE_B=<unset>") || !hasLine(o.out["pass_noeval"], "VAR FAKE_C=<unset>") {
					t.Errorf("pass_noeval: pass-through output must not be evaluated, got %q", o.out["pass_noeval"])
				}

				st := next(2)
				if st[0].Hook != wantHook || stdinText(st[0].Stdin) != "hello-hooked" {
					t.Errorf("hooked stdin = %+v", st[0])
				}
				if st[1].Hook != "-" || stdinText(st[1].Stdin) != "hello-pass" {
					t.Errorf("pass-through stdin = %+v", st[1])
				}

				ar := next(2)
				eq(t, "args fidelity", ar[0].Args, "show", "a b", "it's", "$HOME", "x;y", "--tag=a", "-x")
				eq(t, "args after --", ar[1].Args, "run", "--", "echo", "hi")

				pe := next(2)
				if pe[0].Hook != wantHook || pe[1].Hook != "keepme" {
					t.Errorf("preexisting ENVPIN_HOOK: hooked call saw %q (want %q), pass-through saw %q (want keepme)", pe[0].Hook, wantHook, pe[1].Hook)
				}
				eq(t, "preexisting restored", o.out["preexisting"], "RC 0", "ENV ENVPIN_HOOK=keepme", "RC 0", "ENV ENVPIN_HOOK=keepme")
				sv := next(2)
				if sh.hookArg == "powershell" {
					if sv[0].ShellVars != "-" || sv[1].ShellVars != "-" {
						t.Errorf("PowerShell must not send shell variable names: %+v", sv)
					}
				} else {
					names := strings.FieldsFunc(sv[0].ShellVars, func(r rune) bool { return r == 0x2c || r == 0x0a })
					found := false
					for _, n := range names {
						found = found || n == "ZZ_UNEXPORTED_VAR"
					}
					if !found || !hasLine(names, "PATH") {
						t.Errorf("hooked call must list all shell variable names (incl. unexported); got %d names", len(names))
					}
					if strings.Contains(sv[0].ShellVars, "zz-secret-value") || strings.Contains(sv[0].ShellVars, "=") {
						t.Errorf("shell variable VALUES must never be sent: %q", sv[0].ShellVars)
					}
					if sv[1].ShellVars != "-" {
						t.Errorf("pass-through calls must not get ENVPIN_SHELLVARS: %q", sv[1].ShellVars)
					}
				}
				if idx != len(recs) {
					t.Errorf("%d unexpected extra binary calls", len(recs)-idx)
				}
			})
		}
	}
}

// ---------------------------------------------------------------- spoofed server (D23)

// A spoofed server answers POST /env with a malicious `script` and hostile keys. The CLI
// builds the shell code locally, so nothing may be executed and no canary file may appear.
func TestMaliciousServerCannotInjectCode(t *testing.T) {
	shells := availableShells(t)
	if len(shells) == 0 {
		t.Skip("no supported shell installed")
	}
	for _, sh := range shells {
		for _, v := range variants {
			t.Run(sh.name+"/"+v.name, func(t *testing.T) {
				dir := t.TempDir()
				canary := func(n string) string { return filepath.Join(dir, n) }
				script := strings.Join([]string{
					"touch '" + canary("c-script-bash") + "'",
					"New-Item -ItemType File -Path '" + canary("c-script-ps") + "' -Force | Out-Null",
					"$env:EVIL = '1'",
					"export EVIL=1",
				}, "\n") + "\n"
				resp := wire.EnvResponse{
					Workspace: "dev", Count: 5, Script: script,
					Keys: []string{"GOOD", "A;touch '" + canary("c-key-bash") + "'"},
					Vars: []wire.EnvVar{
						{Key: "GOOD", Value: "it's $(touch '" + canary("c-value-bash") + "') `id` \"q\""},
						{Key: "A;touch '" + canary("c-key-bash") + "'", Value: "x"},
						{Key: "$(touch '" + canary("c-key-subst") + "')", Value: "x"},
						{Key: "X=Y; New-Item -Path '" + canary("c-key-ps") + "'", Value: "x"},
						{Key: "EVIL", Value: "x\x00y"},
					},
				}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if r.URL.Path != "/api/v1/env" {
						w.WriteHeader(404)
						return
					}
					var req wire.EnvRequest
					_ = json.NewDecoder(r.Body).Decode(&req)
					if req.Shell != "json" || req.Purpose != "load" {
						t.Errorf("request shell=%q purpose=%q, want json/load", req.Shell, req.Purpose)
					}
					_ = json.NewEncoder(w).Encode(resp)
				}))
				defer srv.Close()
				extra := []string{"ENVPIN_SERVER=" + srv.URL, "ENVPIN_TOKEN=epk_spoof", "ENVPIN_WORKSPACE=dev"}
				d := sh.d
				o := runScript(t, sh, realBin, extra, lines(
					d.header(v.strict, sh.hookArg, ""),
					d.mark("load"), d.run("load"), d.dump("GOOD", "EVIL"), d.env("ENVPIN_LOADED"),
					d.mark("end"), d.footer()))
				eq(t, "stdout", o.out["load"], "RC 0",
					"VAR GOOD="+b64(resp.Vars[0].Value), "VAR EVIL=<unset>", "ENV ENVPIN_LOADED=GOOD")
				if !hasLine(o.err["load"], `Loaded 1 secret from workspace "dev".`) || countLines(o.err["load"], "Warning: skipped") != 4 {
					t.Errorf("stderr = %q", o.err["load"])
				}
				entries, err := os.ReadDir(dir)
				must(t, err)
				for _, e := range entries {
					t.Errorf("malicious server created %q: shell code was executed", e.Name())
				}
			})
		}
	}
}

// stdinText normalizes a line the fake binary received on stdin. Windows PowerShell 5.1 itself
// prefixes a UTF-8 byte order mark to text piped to any native command when the console code
// page is 65001 (before the hook is involved: a plain pass-through call gets it too), so the
// mark is not part of what the hook must preserve.
func stdinText(s string) string { return strings.TrimSpace(strings.TrimPrefix(s, "\xef\xbb\xbf")) }
