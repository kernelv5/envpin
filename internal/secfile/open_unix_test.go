//go:build !windows

package secfile

import (
	"os"
	"testing"
)

// openToOthers makes the file readable by group and others, whatever the umask is.
func openToOthers(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
}
