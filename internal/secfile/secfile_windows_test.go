//go:build windows

package secfile

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// The installed Windows service runs as LocalSystem and checks a key file that the
// installing user owns, with a DACL of {owner: F, SYSTEM: F}. That must count as private.
func TestIsPrivateForServiceCaller(t *testing.T) {
	p := filepath.Join(t.TempDir(), "master.key")
	if err := WriteFile(p, []byte("k")); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("icacls", p, "/grant", "*S-1-5-18:(F)").CombinedOutput(); err != nil {
		t.Fatalf("icacls: %v %s", err, out)
	}
	system, _ := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if ok, err := isPrivateFor(p, system); err != nil || !ok {
		t.Fatalf("service view of {owner, SYSTEM}: private=%v err=%v", ok, err)
	}
	if ok, _ := isPrivate(p); !ok {
		t.Fatal("owner view of {owner, SYSTEM} not private")
	}
	// A third principal makes it non-private for every caller.
	if out, err := exec.Command("icacls", p, "/grant", "*S-1-5-32-545:(R)").CombinedOutput(); err != nil {
		t.Fatalf("icacls: %v %s", err, out)
	}
	if ok, _ := isPrivateFor(p, system); ok {
		t.Fatal("Users entry ignored for service caller")
	}
	if ok, _ := isPrivate(p); ok {
		t.Fatal("Users entry ignored for owner")
	}
	os.Remove(p)
}
