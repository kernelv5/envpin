//go:build !windows

package dotenv

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Values that a shell would act on if they were quoted carelessly.
var hostileValues = []string{
	"`touch CANARY`", "abc`touch CANARY`def", "$(touch CANARY)", "${IFS}", "$HOME", "\"; touch CANARY; \"",
	"'; touch CANARY; '", "a'b", "it's `touch CANARY`", "it's $(touch CANARY) \"q\"", "line1\nline2", "line1\r\nline2",
	"\r", "a\rb", "tab\there", "back\\slash", "\\", "\\\\", "\\n", "\\$HOME", "trail\\", "a\\\nb", "!hist", "!!", "~", "~root", "=cmd", "a;b|c&d",
	"-----BEGIN PRIVATE KEY-----\nMIIE\nabc\n-----END PRIVATE KEY-----\n", " lead", "trail ", "# not a comment", "a #b",
	"*", "?", "[a-z]", "{a,b}", "x=y", "é世界🔐", "\u2028", "\x1b[31m", "\x7f", "\n", "\n\n", "'", "\"", "`", "$", "$(", "${",
	"''", "\"\"", "a\"b'c", "$'x'", "<(touch CANARY)", "\\`touch CANARY\\`",
}

func shellPath(name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return p
}

// sourceWith sources file in a clean shell and returns the environment it ends up with.
func sourceWith(t *testing.T, shell, file, dir string) map[string]string {
	t.Helper()
	cmd := exec.Command(shell, "-c", `set -a; . "$1"; env -0`, "_", file)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s failed to source the file: %v\n%s\n%s", shell, err, errb.String(), file)
	}
	m := map[string]string{}
	for _, rec := range bytes.Split(out.Bytes(), []byte{0}) {
		if k, v, ok := strings.Cut(string(rec), "="); ok && strings.HasPrefix(k, "K") {
			m[k] = v
		}
	}
	return m
}

// Sourcing the written file in real bash and zsh gives exactly the values and runs nothing.
func TestWriteSourcedByShells(t *testing.T) {
	shells := map[string]string{}
	for _, n := range []string{"bash", "zsh"} {
		if p := shellPath(n); p != "" {
			shells[n] = p
		}
	}
	if len(shells) == 0 {
		t.Skip("neither bash nor zsh is installed")
	}
	if shellPath("env") == "" {
		t.Skip("env not found")
	}
	r := rand.New(rand.NewSource(20261126))
	var all []string
	all = append(all, hostileValues...)
	for i := 0; i < 400; i++ {
		all = append(all, randValue(r))
	}
	const perFile = 25
	for name, sh := range shells {
		for start := 0; start < len(all); start += perFile {
			end := min(start+perFile, len(all))
			dir := t.TempDir()
			var es []Entry
			for i := start; i < end; i++ {
				es = append(es, Entry{Key: fmt.Sprintf("K%d", i), Value: all[i]})
			}
			file := filepath.Join(dir, "x.env")
			// a header comment like the API writes, then the entries
			content := append([]byte("# ep export of workspace \"dev\" - contains clear-text secrets\n"), Write(es)...)
			if err := os.WriteFile(file, content, 0o600); err != nil {
				t.Fatal(err)
			}
			got := sourceWith(t, sh, file, dir)
			for _, e := range es {
				if got[e.Key] != e.Value {
					t.Errorf("%s: %s: sourced %q, want %q\nline: %s", name, e.Key, got[e.Key], e.Value, lineOf(content, e.Key))
				}
			}
			if _, err := os.Stat(filepath.Join(dir, "CANARY")); err == nil {
				t.Fatalf("%s executed a command from the exported file:\n%s", name, content)
			}
			// and our own parser agrees with the shell
			back, err := Parse(content)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range back {
				if got[e.Key] != e.Value {
					t.Errorf("%s: Parse gives %q for %s, shell gives %q", name, e.Value, e.Key, got[e.Key])
				}
			}
		}
	}
}

func lineOf(content []byte, key string) string {
	s := string(content)
	i := strings.Index(s, "\n"+key+"=")
	if i < 0 {
		return ""
	}
	rest := s[i+1:]
	if j := strings.Index(rest, "\nK"); j >= 0 {
		rest = rest[:j]
	}
	return fmt.Sprintf("%q", rest)
}

// The shared acceptance fixture, exported again, sources to the same variables in bash.
func TestRealisticExportSourcedByBash(t *testing.T) {
	sh := shellPath("bash")
	if sh == "" || shellPath("env") == "" {
		t.Skip("bash not installed")
	}
	src, err := os.ReadFile("testdata/realistic.env")
	if err != nil {
		t.Fatal(err)
	}
	es, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	for i := range es {
		es[i].Key = "K" + es[i].Key // the helper only looks at K* variables
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "x.env")
	if err := os.WriteFile(file, Write(es), 0o600); err != nil {
		t.Fatal(err)
	}
	got := sourceWith(t, sh, file, dir)
	for _, e := range es {
		if got[e.Key] != e.Value {
			t.Errorf("%s: sourced %q, want %q", e.Key, got[e.Key], e.Value)
		}
	}
	if len(got) < len(es) {
		t.Fatalf("sourced %d of %d variables", len(got), len(es))
	}
}
