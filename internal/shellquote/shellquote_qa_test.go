package shellquote

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

const qaSeed = 20261125

// pieces that stress quoting in one or more shells
var qaPieces = []string{
	"'", "''", "'''", `\'`, `'\''`, `\`, `\\`, `"`, `""`, "`", "$", "$$", "$(", ")", "${", "}", "$((1+1))",
	"$(touch CANARY)", "`touch CANARY`", "; touch CANARY", "&& touch CANARY", "| touch CANARY", "\n", "\r", "\r\n", "\t",
	" ", "  ", "#", "!", "!!", "~", "*", "?", "[", "]", "{a,b}", "<", ">", "&", "%", "^", "=", "-", "--", "-n", "-e",
	"\x01", "\x02", "\x1b", "\x7f", "\x1b[31m", "\u2018", "\u2019", "\u201a", "\u201b", "\u201c", "\u201d", "\u00a0",
	"\u2028", "\u2029", "\ufeff", "\u0085", "é", "ü", "日本", "🎉", "ı", "İ", "\U0001F468\u200d\U0001F469",
	"EOF", "'@", "@'", "\n'@\n", "\n@'\n", "<<EOF", "$env:PATH", "$(Get-Date)", "@(1)", "#{x}", "%PATH%", "%%", "!x!",
	"'; touch CANARY; '", "\"; touch CANARY; \"", "'\n touch CANARY\n'", "'+$(touch CANARY)+'", "‘; touch CANARY; ‘", "’; touch CANARY; ’",
	"‚; touch CANARY; ‚", "‛; touch CANARY; ‛", "'$(touch CANARY)'", "\\\n", "$'x'", "$\"x\"", "=~", "a=b",
}

func qaValues(n int, validUTF8Only bool) []string {
	r := rand.New(rand.NewSource(qaSeed))
	var out []string
	out = append(out, "x", "'", "''", "\n", "\r\n", " ", "a\n", "\n\n\n", "'\n'", "-n", "-e", "\\", "\x01", "\x7f", "\x01\x7f\x01")
	for len(out) < n {
		var sb strings.Builder
		k := 1 + r.Intn(12)
		for i := 0; i < k; i++ {
			switch r.Intn(4) {
			case 0, 1:
				sb.WriteString(qaPieces[r.Intn(len(qaPieces))])
			case 2:
				sb.WriteByte(byte(1 + r.Intn(126))) // ASCII (no NUL)
			case 3:
				if validUTF8Only || r.Intn(2) == 0 {
					sb.WriteRune(rune(0xA0 + r.Intn(0x2FFF)))
				} else {
					sb.WriteByte(byte(0x80 + r.Intn(0x80))) // raw high byte: possibly invalid UTF-8
				}
			}
		}
		out = append(out, sb.String())
	}
	return out
}

func qaKey(i int) string { return fmt.Sprintf("QA_K%d", i) }

func TestQAKeyValidation(t *testing.T) {
	good := []string{"A", "_", "_1", "a_b_C9", strings.Repeat("A", 1000)}
	bad := []string{"", "1", "A-B", "A.B", "A B", "A\n", "\nA", "A\x00", "A;touch x", "A$(x)", "A`x`", "é", "Aé", "A٣", "ＡＢ", "A=B", "A\r", "A'", "A\"", " A", "A ", "$A", "A[0]", "A+", "A\u2028", "-A", "A\tB", "ＫＥＹ"}
	for _, k := range good {
		if !ValidKey(k) {
			t.Errorf("good key %q rejected", k)
		}
		for _, sh := range []Shell{Bash, Zsh, PowerShell} {
			if _, err := Export(sh, k, "v"); err != nil {
				t.Errorf("Export(%s,%q): %v", sh, k, err)
			}
			if _, err := Unset(sh, k); err != nil {
				t.Errorf("Unset(%s,%q): %v", sh, k, err)
			}
		}
	}
	for _, k := range bad {
		if ValidKey(k) {
			t.Errorf("bad key %q accepted by ValidKey", k)
		}
		for _, sh := range []Shell{Bash, Zsh, PowerShell} {
			if s, err := Export(sh, k, "v"); err == nil {
				t.Errorf("Export(%s,%q) accepted: %q", sh, k, s)
			}
			if s, err := Unset(sh, k); err == nil {
				t.Errorf("Unset(%s,%q) accepted: %q", sh, k, s)
			}
		}
	}
	// NUL rejected in every shell; other control bytes allowed
	for _, sh := range []Shell{Bash, Zsh, PowerShell} {
		if _, err := Export(sh, "K", "a\x00"); err != ErrNUL {
			t.Errorf("%s: NUL accepted", sh)
		}
		if _, err := Export(sh, "K", "\x01\x7f"); err != nil {
			t.Errorf("%s: control rejected: %v", sh, err)
		}
	}
}

func TestQAOutputShape(t *testing.T) {
	// SPEC: export KEY='...' for bash; $env:KEY = ... for PowerShell. Every Export is one physical line.
	for _, v := range qaValues(200, true) {
		if strings.ContainsRune(v, 0) {
			continue
		}
		for _, sh := range []Shell{Bash, Zsh} {
			s, err := Export(sh, "K", v)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(s, "export K='") || !strings.HasSuffix(s, "'") {
				t.Fatalf("shape %q", s)
			}
		}
		s, _ := Export(PowerShell, "K", v)
		if strings.ContainsAny(s, "\r\n") || !strings.HasPrefix(s, "$env:K = ") {
			t.Fatalf("ps shape %q", s)
		}
		for _, r := range s {
			if r > 126 {
				t.Fatalf("non-ASCII in PowerShell output: %q", s)
			}
		}
	}
	if s, _ := Unset(Bash, "K"); s != "unset K" {
		t.Error(s)
	}
	if got := Quote(Bash, "a'b"); got != `'a'\''b'` {
		t.Errorf("Quote = %s", got)
	}
}

func TestQAParseShell(t *testing.T) {
	for _, s := range []string{"", " ", "cmd", "fish", "bash; id", "pwsh -c x", "powershell.exe", "BASH\n"} {
		if sh, err := ParseShell(s); err == nil && s != "BASH\n" {
			t.Errorf("ParseShell(%q) = %v", s, sh)
		}
	}
}

// ---- real POSIX shell evals (run on Linux / WSL) ----

func runPOSIX(t *testing.T, sh Shell, prelude string, locale string, values []string) {
	t.Helper()
	bin, err := exec.LookPath(string(sh))
	if err != nil {
		t.Skipf("%s not installed", sh)
	}
	dir := t.TempDir()
	var hook bytes.Buffer
	for i, v := range values {
		if strings.ContainsRune(v, 0) {
			t.Fatalf("generator produced NUL")
		}
		line, err := Export(sh, qaKey(i), v)
		if err != nil {
			t.Fatal(err)
		}
		hook.WriteString(line + "\n")
	}
	hookFile := filepath.Join(dir, "hook.out")
	os.WriteFile(hookFile, hook.Bytes(), 0o600)
	// Mirrors the real hook: eval "$(ep load)" in the live shell (cwd = dir to detect side effects).
	script := prelude + "\neval \"$(cat " + hookFile + ")\"\nenv -0\n"
	cmd := exec.Command(bin, "-c", script)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LC_ALL="+locale)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v\nstderr: %s", sh, err, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("unexpected stderr: %q", stderr.String())
	}
	got := map[string]string{}
	for _, kv := range bytes.Split(out, []byte{0}) {
		if i := bytes.IndexByte(kv, '='); i > 0 && strings.HasPrefix(string(kv), "QA_K") {
			got[string(kv[:i])] = string(kv[i+1:])
		}
	}
	bad := 0
	for i, v := range values {
		g, ok := got[qaKey(i)]
		// $(...) never strips inside quotes, so values must be exact
		if !ok || g != v {
			bad++
			if bad < 10 {
				t.Errorf("%s[%s] value %d: got %q want %q", sh, locale, i, g, v)
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d/%d mismatches", bad, len(values))
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if e.Name() != "hook.out" {
			t.Errorf("INJECTION: side-effect file %q created by eval", e.Name())
		}
	}
}

func TestQAEvalPOSIXFuzz(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("run in WSL")
	}
	preludes := map[Shell]map[string]string{
		Bash: {
			"plain":       "",
			"posix":       "set -o posix",
			"nounset":     "set -u",
			"extglob":     "shopt -s extglob nullglob failglob 2>/dev/null; true",
			"interactive": "set -o history -o histexpand",
			"noclobber":   "set -C",
		},
		Zsh: {
			"plain":       "",
			"rcquotes":    "setopt RC_QUOTES",
			"shwordsplit": "setopt SH_WORD_SPLIT GLOB_SUBST KSH_ARRAYS",
			"emulate-sh":  "emulate sh",
			"emulate-ksh": "emulate ksh",
			"histsubst":   "setopt BANG_HIST EXTENDED_GLOB NO_NOMATCH",
			"errexit":     "setopt ERR_EXIT NO_UNSET",
			"nomultibyte": "unsetopt MULTIBYTE",
		},
	}
	for _, sh := range []Shell{Bash, Zsh} {
		for name, prelude := range preludes[sh] {
			for _, loc := range []string{"C.UTF-8", "C"} {
				t.Run(fmt.Sprintf("%s/%s/%s", sh, name, loc), func(t *testing.T) {
					runPOSIX(t, sh, prelude, loc, qaValues(400, false))
				})
			}
		}
	}
}

func TestQAEvalPOSIXLarge(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("run in WSL")
	}
	big := strings.Repeat("it's a \"$HOME\" `x`\n", 5000) // ~100 KB
	for _, sh := range []Shell{Bash, Zsh} {
		runPOSIX(t, sh, "", "C.UTF-8", []string{big, strings.Repeat("'", 50000)})
	}
}

// ---- real PowerShell evals ----

func findPS() map[string]string {
	m := map[string]string{}
	if p, err := exec.LookPath("powershell"); err == nil && runtime.GOOS == "windows" {
		m["powershell5"] = p
	}
	if p, err := exec.LookPath("pwsh"); err == nil {
		m["pwsh"] = p
	}
	return m
}

func runPS(t *testing.T, bin string, values []string, mode string) {
	t.Helper()
	dir := t.TempDir()
	var hook strings.Builder
	for i, v := range values {
		line, err := Export(PowerShell, qaKey(i), v)
		if err != nil {
			t.Fatal(err)
		}
		hook.WriteString(line + "\n")
	}
	hookFile := filepath.Join(dir, "hook.ps1")
	os.WriteFile(hookFile, []byte(hook.String()), 0o600)
	var body string
	switch mode {
	case "iex-outstring":
		// as in the spec'd hook: Invoke-Expression (& ep ... | Out-String)
		body = "$code = (Get-Content -LiteralPath '" + hookFile + "' -Raw | Out-String)\nInvoke-Expression $code\n"
	case "iex-lines":
		// each output line evaluated separately
		body = "Get-Content -LiteralPath '" + hookFile + "' | ForEach-Object { Invoke-Expression $_ }\n"
	case "dotsource":
		body = ". '" + hookFile + "'\n"
	}
	body = "Set-Location -LiteralPath '" + dir + "'\n" + body
	body += fmt.Sprintf("0..%d | ForEach-Object { $v = [Environment]::GetEnvironmentVariable(('QA_K' + $_), 'Process'); if ($null -eq $v) { 'NULL' } else { [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($v)) } }\n", len(values)-1)
	script := filepath.Join(dir, "t.ps1")
	os.WriteFile(script, []byte(body), 0o600)
	cmd := exec.Command(bin, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v\nstderr:%s\nstdout:%s", err, stderr.String(), out)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr: %s", stderr.String())
	}
	lines := strings.Fields(string(out))
	if len(lines) != len(values) {
		t.Fatalf("got %d lines want %d: %.300s", len(lines), len(values), out)
	}
	bad := 0
	for i, v := range values {
		if lines[i] == "NULL" {
			if v != "" {
				bad++
				t.Errorf("value %d (%q) not set", i, v)
			}
			continue
		}
		g, err := base64.StdEncoding.DecodeString(lines[i])
		if err != nil || string(g) != v {
			bad++
			if bad < 10 {
				t.Errorf("value %d: got %q want %q", i, g, v)
			}
		}
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if e.Name() != "hook.ps1" && e.Name() != "t.ps1" {
			t.Errorf("INJECTION: side-effect file %q", e.Name())
		}
	}
}

func TestQAEvalPowerShellFuzz(t *testing.T) {
	shells := findPS()
	if len(shells) == 0 {
		t.Skip("no PowerShell")
	}
	// PowerShell env values are UTF-16: only valid UTF-8 can round trip. Empty string handled separately.
	vals := qaValues(300, true)
	for name, bin := range shells {
		for _, mode := range []string{"iex-outstring", "iex-lines", "dotsource"} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				var use []string
				for _, v := range vals {
					if utf8.ValidString(v) {
						use = append(use, v)
					}
				}
				runPS(t, bin, use, mode)
			})
		}
	}
}

func TestQAEvalPowerShellLarge(t *testing.T) {
	shells := findPS()
	if len(shells) == 0 {
		t.Skip("no PowerShell")
	}
	// Windows limits a single environment variable to 32767 chars; stay below to test quoting, not the OS.
	big := strings.Repeat("it's ‘x’ \"$HOME\" `x`\n", 1000)
	for name, bin := range shells {
		t.Run(name, func(t *testing.T) { runPS(t, bin, []string{big, strings.Repeat("'", 20000)}, "iex-outstring") })
	}
}

// Informational probes: behaviours that differ between shells.
func TestQAPowerShellEmptyValue(t *testing.T) {
	shells := findPS()
	if len(shells) == 0 {
		t.Skip("no PowerShell")
	}
	for name, bin := range shells {
		line, _ := Export(PowerShell, "QA_EMPTY", "")
		script := line + "\nif (Test-Path Env:QA_EMPTY) { 'SET' } else { 'UNSET' }\n"
		out, err := exec.Command(bin, "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", name, err, out)
		}
		t.Logf("%s: empty value -> %s (bash sets it to empty)", name, strings.TrimSpace(string(out)))
		// Accepted platform limitation (Lead decision): the store requires non-empty values (SPEC 3),
		// so an empty value can never reach the hook. Informational only.
	}
}

func TestQAPowerShellInvalidUTF8(t *testing.T) {
	shells := findPS()
	if len(shells) == 0 {
		t.Skip("no PowerShell")
	}
	bin := ""
	for _, b := range shells {
		bin = b
	}
	line, err := Export(PowerShell, "QA_BAD", "a\xffb")
	t.Logf("invalid UTF-8 value: err=%v line=%s", err, line)
	script := line + "\n[Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($env:QA_BAD))\n"
	out, _ := exec.Command(bin, "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput()
	got, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(string(out)))
	if string(got) != "a\xffb" {
		t.Logf("invalid UTF-8 not preserved in PowerShell (expected, UTF-16 env): got %q", got)
	}
}

// bash/zsh hooks read through "$(...)": make sure the hook text itself survives command substitution
// with trailing newline stripping (final newline of the *code* only).
func TestQAExportEndsCleanly(t *testing.T) {
	s, _ := Export(Bash, "K", "v\n\n")
	if !strings.HasSuffix(s, "'") {
		t.Errorf("Export output must not end in a newline that could be stripped into the value: %q", s)
	}
}
