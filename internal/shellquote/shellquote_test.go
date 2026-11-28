package shellquote

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Values chosen to break naive quoting in every supported shell.
var hostile = []string{
	"plain",
	"it's",
	`"double"`,
	"$HOME ${PATH} $(id) `whoami`",
	"a\nb\nc",
	"trailing-newline\n",
	"; rm -rf / #",
	`back\slash \' \"`,
	"‘smart’ ‚quotes‛ ’",
	"日本語 пароль 🎉",
	"%PATH% !bang! ^caret",
	"* ? [a-z] ~",
	"-n",
	"tab\there",
	"'",
	"''",
	"$env:PATH @(1) #{x}",
}

func TestExportRejects(t *testing.T) {
	for _, k := range []string{"", "1ABC", "A-B", "A B", "A;B", "$X", "Ä"} {
		if _, err := Export(Bash, k, "v"); err != ErrBadKey {
			t.Errorf("key %q accepted", k)
		}
		if _, err := Unset(PowerShell, k); err != ErrBadKey {
			t.Errorf("unset key %q accepted", k)
		}
	}
	if _, err := Export(Bash, "K", "a\x00b"); err != ErrNUL {
		t.Error("NUL accepted")
	}
}

func TestParseShell(t *testing.T) {
	for in, want := range map[string]Shell{"bash": Bash, "ZSH": Zsh, "pwsh": PowerShell, "powershell": PowerShell} {
		if got, err := ParseShell(in); err != nil || got != want {
			t.Errorf("ParseShell(%q) = %v, %v", in, got, err)
		}
	}
	if _, err := ParseShell("fish"); err == nil {
		t.Error("fish accepted")
	}
}

func keyName(i int) string { return fmt.Sprintf("ET_TEST_%d", i) }

// posixScript evals the exports the way the hook does, then prints each value NUL-terminated.
func posixScript(t *testing.T, sh Shell) string {
	var exports strings.Builder
	for i, v := range hostile {
		line, err := Export(sh, keyName(i), v)
		if err != nil {
			t.Fatal(err)
		}
		exports.WriteString(line + "\n")
	}
	exports.WriteString("export ET_TEST_GONE=x\n")
	unset, _ := Unset(sh, "ET_TEST_GONE")
	var s strings.Builder
	s.WriteString("eval " + Quote(Bash, exports.String()) + "\n")
	s.WriteString(unset + "\n")
	for i := range hostile {
		fmt.Fprintf(&s, "printf '%%s\\0' \"$%s\"\n", keyName(i))
	}
	s.WriteString("printf '%s' \"${ET_TEST_GONE-UNSET}\"\n")
	return s.String()
}

func checkPOSIX(t *testing.T, out []byte) {
	parts := bytes.Split(out, []byte{0})
	if len(parts) != len(hostile)+1 {
		t.Fatalf("got %d values, want %d: %q", len(parts)-1, len(hostile), out)
	}
	for i, v := range hostile {
		if string(parts[i]) != v {
			t.Errorf("value %d: got %q, want %q", i, parts[i], v)
		}
	}
	if string(parts[len(hostile)]) != "UNSET" {
		t.Errorf("unset failed: %q", parts[len(hostile)])
	}
}

func TestEvalPOSIX(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bash/zsh eval is tested on Linux/macOS (WSL on this host)")
	}
	for _, sh := range []Shell{Bash, Zsh} {
		t.Run(string(sh), func(t *testing.T) {
			bin, err := exec.LookPath(string(sh))
			if err != nil {
				t.Skipf("%s not installed", sh)
			}
			cmd := exec.Command(bin, "-c", posixScript(t, sh))
			cmd.Env = append(os.Environ(), "LC_ALL=C.UTF-8")
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("%s: %v", sh, err)
			}
			checkPOSIX(t, out)
		})
	}
}

func TestEvalPowerShell(t *testing.T) {
	var shells []string
	for _, name := range []string{"powershell", "pwsh"} {
		if p, err := exec.LookPath(name); err == nil {
			shells = append(shells, p)
		}
	}
	if len(shells) == 0 {
		t.Skip("no PowerShell installed")
	}
	var s strings.Builder
	var exports strings.Builder
	for i, v := range hostile {
		line, err := Export(PowerShell, keyName(i), v)
		if err != nil {
			t.Fatal(err)
		}
		exports.WriteString(line + "\n")
	}
	exports.WriteString("$env:ET_TEST_GONE = 'x'\n")
	unset, _ := Unset(PowerShell, "ET_TEST_GONE")
	exports.WriteString(unset + "\n")
	// The hook runs: Invoke-Expression (output | Out-String)
	s.WriteString("$code = @'\n" + exports.String() + "'@\n")
	s.WriteString("Invoke-Expression $code\n")
	for i := range hostile {
		fmt.Fprintf(&s, "[Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes([string]$env:%s))\n", keyName(i))
	}
	s.WriteString("if (Test-Path Env:ET_TEST_GONE) { 'STILL-SET' } else { 'UNSET' }\n")
	script := filepath.Join(t.TempDir(), "t.ps1")
	if err := os.WriteFile(script, []byte(s.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsFunc(s.String(), func(r rune) bool { return r > 127 }) {
		t.Fatal("PowerShell output must be pure ASCII")
	}
	for _, bin := range shells {
		t.Run(filepath.Base(bin), func(t *testing.T) {
			out, err := exec.Command(bin, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script).CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			lines := strings.Fields(string(out))
			if len(lines) != len(hostile)+1 {
				t.Fatalf("got %d lines: %s", len(lines), out)
			}
			for i, v := range hostile {
				got, err := base64.StdEncoding.DecodeString(lines[i])
				want := v
				if err != nil || string(got) != want {
					t.Errorf("value %d: got %q, want %q", i, got, want)
				}
			}
			if lines[len(hostile)] != "UNSET" {
				t.Errorf("unset failed: %s", lines[len(hostile)])
			}
		})
	}
}
