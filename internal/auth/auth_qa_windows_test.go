//go:build windows

package auth

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// icacls inspection of the first-run credentials file: only the current user (and optionally
// SYSTEM / Administrators) may appear, inheritance must be disabled, and no Everyone/Users/Authenticated Users.
func TestQABootstrapFileACL(t *testing.T) {
	st := newStore(t)
	dir := t.TempDir()
	res, err := Bootstrap(st, dir, &bytes.Buffer{}, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{res.File} {
		out, err := exec.Command("icacls", p).CombinedOutput()
		if err != nil {
			t.Fatalf("icacls: %v %s", err, out)
		}
		s := string(out)
		t.Logf("icacls %s:\n%s", p, s)
		for _, bad := range []string{"Everyone", "BUILTIN\\Users", "Authenticated Users", "NT AUTHORITY\\INTERACTIVE"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s grants access to %s", p, bad)
			}
		}
		user := os.Getenv("USERNAME")
		if user != "" && !strings.Contains(s, user) {
			t.Errorf("owner %s missing from ACL", user)
		}
		if strings.Contains(s, "(I)") {
			t.Errorf("ACL still inherits permissions: %s", s)
		}
	}
}
