//go:build windows

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// A real Windows-service install (--system) from a non-elevated prompt must fail before creating the config file
// or printing the plan.
func TestServerInstallNotElevatedHasNoSideEffects(t *testing.T) {
	if windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("elevated: a real install would create a service")
	}
	dir := t.TempDir()
	cfg := filepath.Join(dir, "sub", "envpin-server.yaml")
	out, errOut, err := runInstallCmd(t, "--system", "--config", cfg)
	if err == nil || !strings.Contains(err.Error(), "elevated (Administrator) PowerShell") {
		t.Fatalf("want the elevation error, got %v", err)
	}
	if out != "" || errOut != "" {
		t.Errorf("nothing should be printed before the error: out=%q err=%q", out, errOut)
	}
	if _, err := os.Stat(filepath.Dir(cfg)); !os.IsNotExist(err) {
		t.Errorf("failed install created %s: %v", cfg, err)
	}
}
