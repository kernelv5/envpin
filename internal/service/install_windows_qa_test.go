//go:build windows

package service

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/secfile"
	"golang.org/x/sys/windows"
)

// The registered command line must decompose back to exactly exe + args.
func TestQAWindowsCommandLineRoundTrip(t *testing.T) {
	for _, exe := range []string{
		`C:\Program Files\envpin\ep.exe`,
		`C:\dir with space\sub dir\e.exe`,
		`C:\Users\jörg & co\bin\ep.exe`,
		`\\server\share name\ep.exe`,
		`C:\plain\ep.exe`,
	} {
		args := []string{"server", "--config", `C:\Users\a b\cfg dir\envpin-server.yaml`, "--data-dir", `C:\data dir\`, "--key-file", `C:\k "q"\master.key`}
		cl := WindowsCommandLine(exe, args)
		got, err := windows.DecomposeCommandLine(cl)
		if err != nil {
			t.Fatalf("DecomposeCommandLine(%q): %v", cl, err)
		}
		want := append([]string{exe}, args...)
		if len(got) != len(want) {
			t.Fatalf("%q -> %q, want %q", cl, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("arg %d: %q, want %q (cmdline %s)", i, got[i], want[i], cl)
			}
		}
		// An unquoted path with spaces is the classic unquoted-service-path hole.
		if strings.Contains(exe, " ") && !strings.HasPrefix(cl, `"`) {
			t.Errorf("binary path with spaces is not quoted: %s", cl)
		}
	}
}

// grantSystem on a file that inherits from its parent must not drop the inherited
// entries nor add anyone besides SYSTEM; unicode/space paths are handled.
func TestQAGrantSystemUnicodeSpacesAndInherited(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dä ta dir")
	if err := secfile.MkdirAll(dir); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dir, "ключ file.key")
	if err := secfile.WriteFile(f, []byte("x")); err != nil {
		t.Fatal(err)
	}
	before, _ := exec.Command("icacls", f).CombinedOutput()
	if err := grantSystem(f, false); err != nil {
		t.Fatal(err)
	}
	after, _ := exec.Command("icacls", f).CombinedOutput()
	b, a := string(before), string(after)
	if strings.Contains(b, "NT AUTHORITY\\SYSTEM") {
		t.Skipf("SYSTEM already present before: %s", b)
	}
	if !strings.Contains(a, "NT AUTHORITY\\SYSTEM:(F)") {
		t.Errorf("no SYSTEM ACE:\n%s", a)
	}
	// Every principal that was listed before is still listed; nobody new except SYSTEM.
	count := func(s string) int { return strings.Count(s, ":(") }
	if count(a) != count(b)+1 {
		t.Errorf("ACE count %d -> %d, want +1\nbefore:\n%s\nafter:\n%s", count(b), count(a), b, a)
	}
	// Directory grant (non-recursive) leaves existing file entries and stays protected.
	if err := grantSystem(dir, true); err != nil {
		t.Fatal(err)
	}
	out, _ := exec.Command("icacls", dir).CombinedOutput()
	// icacls renders generic-all ACEs either as (OI)(CI)(F) or as a pair: (F) + (OI)(CI)(IO)(F).
	if !strings.Contains(string(out), "NT AUTHORITY\\SYSTEM:(OI)(CI)(F)") && !strings.Contains(string(out), "NT AUTHORITY\\SYSTEM:(OI)(CI)(IO)(F)") {
		t.Errorf("directory ACE not inheritable (OI)(CI):\n%s", out)
	}
	if strings.Contains(string(out), "Everyone") || strings.Contains(string(out), "BUILTIN\\Users") {
		t.Errorf("dir opened to others:\n%s", out)
	}
	// Missing path errors, not panics.
	if err := grantSystem(filepath.Join(dir, "missing"), false); err == nil {
		t.Error("grantSystem on a missing path should error")
	}
	_ = os.Remove(f)
}
