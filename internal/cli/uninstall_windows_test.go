//go:build windows

package cli

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWithoutPathEntry(t *testing.T) {
	t.Setenv("EP_TEST_BASE", `C:\Users\me\AppData\Local`)
	dir := `C:\Users\me\AppData\Local\Programs\envpin`
	cases := []struct {
		name, in, want string
		changed        bool
	}{
		{"last entry", `C:\a;C:\b;` + dir, `C:\a;C:\b`, true},
		{"middle, other case, trailing backslash", `C:\a;c:\users\ME\appdata\local\programs\ENVPIN\;C:\b`, `C:\a;C:\b`, true},
		{"written with a variable", `C:\a;%EP_TEST_BASE%\Programs\envpin`, `C:\a`, true},
		{"quoted", `"` + dir + `";C:\a`, `C:\a`, true},
		{"twice", dir + `;C:\a;` + dir, `C:\a`, true},
		{"absent", `C:\a;C:\b`, `C:\a;C:\b`, false},
		{"a longer path is not a match", dir + `2;C:\a`, dir + `2;C:\a`, false},
		{"other entries keep their variables", `%USERPROFILE%\bin;` + dir, `%USERPROFILE%\bin`, true},
	}
	for _, c := range cases {
		got, changed := withoutPathEntry(c.in, dir)
		if got != c.want || changed != c.changed {
			t.Errorf("%s: got %q %v, want %q %v", c.name, got, changed, c.want, c.changed)
		}
	}
}

// The real helper: a program file in a folder with a space is gone a few seconds later.
// The folders are temp folders that are on no PATH, so the user PATH is not written.
func TestRemoveBinaryWindows(t *testing.T) {
	gone := func(p string) bool {
		for i := 0; i < 60; i++ {
			if !exists(p) {
				return true
			}
			time.Sleep(250 * time.Millisecond)
		}
		return false
	}
	t.Run("own folder is removed with it", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "ep own dir")
		exe := filepath.Join(dir, "ep.exe")
		writeFixtureFile(t, exe)
		if _, err := removeBinary(exe, true); err != nil {
			t.Fatal(err)
		}
		if !gone(exe) || !gone(dir) {
			t.Errorf("exe gone=%v dir gone=%v", !exists(exe), !exists(dir))
		}
	})
	t.Run("a shared folder and its other files stay", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "shared tools")
		exe, other := filepath.Join(dir, "ep.exe"), filepath.Join(dir, "other.exe")
		writeFixtureFile(t, exe)
		writeFixtureFile(t, other)
		if _, err := removeBinary(exe, false); err != nil {
			t.Fatal(err)
		}
		if !gone(exe) || !exists(other) {
			t.Errorf("exe gone=%v other kept=%v", !exists(exe), exists(other))
		}
	})
	t.Run("a path cmd would misread is refused", func(t *testing.T) {
		exe := filepath.Join(t.TempDir(), "a&b", "ep.exe")
		writeFixtureFile(t, exe)
		if _, err := removeBinary(exe, false); err == nil || !exists(exe) {
			t.Errorf("err=%v", err)
		}
		_ = os.Remove(exe)
	})
}
