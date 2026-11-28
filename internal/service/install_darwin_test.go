//go:build darwin

package service

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/config"
)

func darwinFixture(t *testing.T) (string, config.Server) {
	t.Helper()
	home := filepath.Join(t.TempDir(), "Users", "jörg & co")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	cfg := config.DefaultServer()
	cfg.Path = filepath.Join(home, ".envpin", "envpin-server.yaml")
	cfg.Storage.DataDir = filepath.Join(home, ".envpin", "data")
	cfg.Unlock.KeyFile = filepath.Join(home, ".envpin", "master.key")
	return home, cfg
}

func TestInstallDryRunDarwin(t *testing.T) {
	home, cfg := darwinFixture(t)
	var out bytes.Buffer
	if err := Install(Options{Cfg: &cfg, Exe: "/usr/local/bin/ep", DryRun: true, Out: &out}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"launchctl bootstrap gui/$(id -u)", "launchctl print gui/$(id -u)/dev.envpin.server", "launchctl bootout", "envpin.err.log", "&amp;"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("dry run lacks %q:\n%s", want, out.String())
		}
	}
	if _, err := os.Stat(filepath.Join(home, "Library")); !os.IsNotExist(err) {
		t.Errorf("dry run created ~/Library: %v", err)
	}
}

func TestInstallDarwin(t *testing.T) {
	home, cfg := darwinFixture(t)
	var out bytes.Buffer
	if err := Install(Options{Cfg: &cfg, Exe: "/usr/local/bin/ep", Out: &out}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(LaunchdPlistPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "<string>dev.envpin.server</string>") || !strings.Contains(string(b), "&amp;") {
		t.Errorf("plist:\n%s", b)
	}
	if fi, err := os.Stat(LaunchdLogDir(home)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("log dir: %v %v", fi, err)
	}
	if err := Install(Options{Cfg: &cfg, Exe: "/usr/local/bin/ep", System: true, DryRun: true, Out: &out}); err == nil {
		t.Error("--system must be rejected on macOS")
	}
}
