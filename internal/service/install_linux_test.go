//go:build linux

package service

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/config"
)

func linuxFixture(t *testing.T) (home string, cfg config.Server) {
	t.Helper()
	home = filepath.Join(t.TempDir(), "home dir & co")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	cfg = config.DefaultServer()
	cfg.Path = filepath.Join(home, ".envpin", "envpin-server.yaml")
	cfg.Storage.DataDir = filepath.Join(home, ".envpin", "data")
	cfg.Unlock.KeyFile = filepath.Join(home, ".envpin", "master.key")
	return home, cfg
}

func TestUserUnitPath(t *testing.T) {
	t.Setenv("HOME", "/home/a")
	t.Setenv("XDG_CONFIG_HOME", "")
	if p, _ := userUnitPath(); p != "/home/a/.config/systemd/user/envpin.service" {
		t.Errorf("default path %q", p)
	}
	t.Setenv("XDG_CONFIG_HOME", "/x/cfg")
	if p, _ := userUnitPath(); p != "/x/cfg/systemd/user/envpin.service" {
		t.Errorf("XDG path %q", p)
	}
	t.Setenv("XDG_CONFIG_HOME", "relative")
	if p, _ := userUnitPath(); p != "/home/a/.config/systemd/user/envpin.service" {
		t.Errorf("relative XDG must be ignored, got %q", p)
	}
}

func TestInstallDryRunLinux(t *testing.T) {
	home, cfg := linuxFixture(t)
	var out, errb bytes.Buffer
	if err := Install(Options{Cfg: &cfg, Exe: "/usr/local/bin/ep", DryRun: true, Out: &out, Err: &errb}); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	for _, want := range []string{
		"Dry run", "ExecStart=/usr/local/bin/ep server --config \"" + cfg.Path + "\"",
		"systemctl --user daemon-reload && systemctl --user enable --now envpin",
		"systemctl --user status envpin", "journalctl --user -u envpin", "loginctl enable-linger $USER",
		"systemctl --user disable --now envpin",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("dry-run output lacks %q:\n%s", want, s)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".config")); !os.IsNotExist(err) {
		t.Errorf("dry run created ~/.config: %v", err)
	}
	if errb.Len() != 0 {
		t.Errorf("unexpected warnings: %s", errb.String())
	}
}

func TestInstallUserUnitLinux(t *testing.T) {
	home, cfg := linuxFixture(t)
	var out, errb bytes.Buffer
	if err := Install(Options{Cfg: &cfg, Exe: "/opt/my tools/ep", Out: &out, Err: &errb}); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(home, ".config", "systemd", "user", "envpin.service")
	b, err := os.ReadFile(unit)
	if err != nil {
		t.Fatalf("unit not written: %v", err)
	}
	if !strings.Contains(string(b), `ExecStart="/opt/my tools/ep" server --config "`+cfg.Path+`"`) {
		t.Errorf("unit content:\n%s", b)
	}
	if !strings.Contains(out.String(), "Wrote "+unit) {
		t.Errorf("output: %s", out.String())
	}
	// Re-installing overwrites.
	if err := Install(Options{Cfg: &cfg, Exe: "/opt/other/ep", Out: &out, Err: &errb}); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(unit)
	if !strings.Contains(string(b), "/opt/other/ep") {
		t.Error("re-install did not overwrite the unit")
	}
	// Nothing but the unit directory tree was created under HOME; no config/data side effects.
	if _, err := os.Stat(cfg.Storage.DataDir); !os.IsNotExist(err) {
		t.Errorf("user install must not create the data dir: %v", err)
	}
}

func TestInstallSystemNeedsRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	_, cfg := linuxFixture(t)
	var out bytes.Buffer
	err := Install(Options{Cfg: &cfg, Exe: "/usr/bin/ep", System: true, Out: &out})
	if err == nil || !strings.Contains(err.Error(), "needs root") {
		t.Fatalf("want a clear root error, got %v", err)
	}
	if _, serr := os.Stat(systemUnitPath); serr == nil {
		t.Skip("a real unit exists on this machine")
	}
	// Dry run works unprivileged and shows the hardened system unit.
	out.Reset()
	if err := Install(Options{Cfg: &cfg, Exe: "/usr/bin/ep", System: true, DryRun: true, Out: &out}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/etc/systemd/system/envpin.service", "ProtectSystem=strict", "ProtectHome=read-only", "ReadWritePaths=", "User=", "sudo systemctl daemon-reload", "needs root"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("system dry run lacks %q:\n%s", want, out.String())
		}
	}
}

func TestPreflightLinux(t *testing.T) {
	if err := Preflight(false, false); err != nil {
		t.Errorf("user unit needs no privileges: %v", err)
	}
	if err := Preflight(true, true); err != nil {
		t.Errorf("--system --dry-run needs no root: %v", err)
	}
	err := Preflight(true, false)
	if os.Geteuid() == 0 {
		if err != nil {
			t.Errorf("root: %v", err)
		}
	} else if err == nil || !strings.Contains(err.Error(), "needs root") {
		t.Errorf("non-root --system = %v, want the root error", err)
	}
}

func TestInstallPasswordModeWarnsLinux(t *testing.T) {
	_, cfg := linuxFixture(t)
	cfg.Unlock.Mode = config.UnlockPassword
	var out, errb bytes.Buffer
	if err := Install(Options{Cfg: &cfg, Exe: "/usr/bin/ep", DryRun: true, Out: &out, Err: &errb}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"cannot prompt", "ENVPIN_MASTER_PASSWORD", "EnvironmentFile", "rekey --to keyfile"} {
		if !strings.Contains(errb.String(), want) {
			t.Errorf("warning lacks %q: %s", want, errb.String())
		}
	}
}

func TestChownRootOwnedSkipsOthers(t *testing.T) {
	f := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Owned by the current (non-root) user: must be left alone even with a bogus target.
	if os.Geteuid() != 0 {
		if err := chownRootOwned(f, 12345, 12345, false); err != nil {
			t.Fatalf("should be a no-op: %v", err)
		}
	}
	if err := chownRootOwned(filepath.Join(t.TempDir(), "missing"), 0, 0, false); !os.IsNotExist(err) {
		t.Errorf("missing path: %v", err)
	}
}
