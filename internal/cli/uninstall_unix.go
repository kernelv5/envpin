//go:build !windows

package cli

import (
	"fmt"
	"os"
)

// removeBinary deletes the running program. A running binary can be unlinked on Linux
// and macOS; the folder (such as ~/.local/bin) is shared and is left alone.
func removeBinary(exe string, _ bool) ([]string, error) {
	if err := os.Remove(exe); err != nil {
		return nil, err
	}
	return []string{fmt.Sprintf("Deleted %s", exe)}, nil
}
