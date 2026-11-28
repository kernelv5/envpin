package secfile

import (
	"os/exec"
	"testing"
)

// openToOthers gives Everyone read access. A new file is not always open to others on
// Windows: from an elevated account it is owned by the Administrators group and its
// inherited entries then all count as the owner's.
func openToOthers(t *testing.T, path string) {
	t.Helper()
	if out, err := exec.Command("icacls", path, "/grant", "*S-1-1-0:(R)").CombinedOutput(); err != nil {
		t.Fatalf("icacls: %v\n%s", err, out)
	}
}
