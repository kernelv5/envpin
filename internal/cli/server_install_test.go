package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func runInstallCmd(t *testing.T, args ...string) (out, errOut string, err error) {
	t.Helper()
	root := NewRootCmd()
	var o, e bytes.Buffer
	root.SetOut(&o)
	root.SetErr(&e)
	root.SetArgs(append([]string{"server", "install"}, args...))
	err = root.Execute()
	return o.String(), e.String(), err
}

func TestServerInstallRegisteredWithFlags(t *testing.T) {
	root := NewRootCmd()
	cmd, _, err := root.Find([]string{"server", "install"})
	if err != nil || cmd == nil || cmd.Name() != "install" {
		t.Fatalf("server install not registered: %v", err)
	}
	for _, f := range []string{"dry-run", "system", "config"} {
		if cmd.Flags().Lookup(f) == nil {
			t.Errorf("missing --%s", f)
		}
	}
}

func TestServerInstallDryRunMissingConfigNotCreated(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("unsupported OS")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("ENVPIN_CONFIG", "")
	cfg := filepath.Join(t.TempDir(), "sub dir", "envpin-server.yaml")
	out, errOut, err := runInstallCmd(t, "--dry-run", "--config", cfg)
	if err != nil {
		t.Fatalf("dry run failed: %v\n%s", err, errOut)
	}
	if !strings.Contains(out, "Dry run") || !strings.Contains(out, cfg) {
		t.Errorf("output should show the resolved config path:\n%s", out)
	}
	if !strings.Contains(errOut, "does not exist") {
		t.Errorf("missing-config note not printed: %q", errOut)
	}
	if _, err := os.Stat(cfg); !os.IsNotExist(err) {
		t.Errorf("--dry-run must not create the config file: %v", err)
	}
	entries, _ := os.ReadDir(home)
	if len(entries) != 0 {
		t.Errorf("--dry-run created files in HOME: %v", entries)
	}
}

func TestServerInstallDryRunUsesEnvConfig(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "env-config.yaml")
	t.Setenv("ENVPIN_CONFIG", cfg)
	out, _, err := runInstallCmd(t, "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, cfg) {
		t.Errorf("ENVPIN_CONFIG not honoured:\n%s", out)
	}
}

func TestServerInstallRejectsArgs(t *testing.T) {
	if _, _, err := runInstallCmd(t, "extra"); err == nil {
		t.Error("positional arguments should be rejected")
	}
}
