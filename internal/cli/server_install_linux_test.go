//go:build linux

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A failed `--system` install (not root) must not create the config file or print the plan.
func TestServerInstallSystemNotRootHasNoSideEffects(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ENVPIN_CONFIG", "")
	cfg := filepath.Join(home, ".envpin", "envpin-server.yaml")
	out, errOut, err := runInstallCmd(t, "--system")
	if err == nil || !strings.Contains(err.Error(), "needs root") {
		t.Fatalf("want a root error, got %v", err)
	}
	if out != "" || errOut != "" {
		t.Errorf("nothing should be printed before the error: out=%q err=%q", out, errOut)
	}
	if _, err := os.Stat(filepath.Join(home, ".envpin")); !os.IsNotExist(err) {
		t.Errorf("failed install created %s: %v", cfg, err)
	}
}
