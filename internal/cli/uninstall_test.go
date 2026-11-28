package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/service"
	"github.com/spf13/cobra"
)

// uninstallFixture builds a fake machine under a temp home: default envpin folders with
// data, a client config, a binary in its own folder and a neighbour file that must survive.
// Every action on the machine is replaced, so a server installed for the real user is
// never seen or touched.
type uninstallFixture struct {
	home, exe, neighbour string
	cfg                  *config.Server
	env                  uninstallEnv
	removedServer        int
	removedBinary        int
}

func writeFixtureFile(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newUninstallFixture(t *testing.T) *uninstallFixture {
	t.Helper()
	client := t09Env(t, "http://127.0.0.1:1", "epk_x") // points HOME, USERPROFILE, APPDATA at a temp dir
	home := filepath.Dir(filepath.Dir(client))
	t.Setenv("ENVPIN_CONFIG", "")
	cfg := config.DefaultServer()
	cfg.Path = config.DefaultServerPath()
	if !within(cfg.Path, home) || !within(cfg.Storage.DataDir, home) || !within(cfg.Unlock.KeyFile, home) {
		t.Fatalf("fixture escaped the temp home: %s %s", cfg.Path, cfg.Storage.DataDir)
	}
	writeFixtureFile(t, cfg.Path)
	writeFixtureFile(t, cfg.Unlock.KeyFile)
	writeFixtureFile(t, filepath.Join(cfg.Storage.DataDir, "envpin.db"))
	writeFixtureFile(t, filepath.Join(cfg.Storage.DataDir, "tls", "cert.pem"))
	f := &uninstallFixture{home: home, cfg: &cfg, exe: filepath.Join(home, "bin", "ep"), neighbour: filepath.Join(home, "keep.txt")}
	writeFixtureFile(t, f.exe)
	writeFixtureFile(t, f.neighbour)
	f.env = uninstallEnv{
		serverConfig: func() (*config.Server, error) { return f.cfg, nil },
		serverState:  func() service.State { return service.State{Installed: true, Kind: "test"} },
		serverUp:     func(*config.Server) bool { return false },
		removeServer: func(*config.Server) error { f.removedServer++; return nil },
		exe:          f.exe,
		removeBinary: func(exe string, _ bool) ([]string, error) { f.removedBinary++; return nil, os.Remove(exe) },
	}
	return f
}

func (f *uninstallFixture) run(stdin string, purge, yes, dryRun bool) (string, error) {
	cmd := &cobra.Command{}
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(strings.NewReader(stdin))
	err := runUninstall(cmd, f.env, purge, yes, dryRun)
	return out.String(), err
}

func TestUninstall(t *testing.T) {
	t.Run("keeps the data without --purge", func(t *testing.T) {
		f := newUninstallFixture(t)
		out, err := f.run("y\n", false, false, false)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if f.removedServer != 1 || f.removedBinary != 1 || exists(f.exe) {
			t.Errorf("server=%d binary=%d exe exists=%v", f.removedServer, f.removedBinary, exists(f.exe))
		}
		for _, p := range []string{f.cfg.Path, f.cfg.Unlock.KeyFile, filepath.Join(f.cfg.Storage.DataDir, "envpin.db"), config.ClientPath(), f.neighbour} {
			if !exists(p) {
				t.Errorf("deleted without --purge: %s", p)
			}
		}
		if !strings.Contains(out, "Your data was kept.") || !strings.Contains(out, "use --purge") {
			t.Errorf("out: %s", out)
		}
	})
	t.Run("--purge deletes data, key, config and login, nothing else", func(t *testing.T) {
		f := newUninstallFixture(t)
		out, err := f.run("purge\n", true, false, false)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		for _, p := range []string{f.cfg.Path, f.cfg.Unlock.KeyFile, f.cfg.Storage.DataDir, config.ClientPath(), config.BaseDir(), f.exe} {
			if exists(p) {
				t.Errorf("still there after --purge: %s", p)
			}
		}
		if !exists(f.neighbour) || !exists(f.home) {
			t.Error("--purge deleted something that is not envpin's")
		}
	})
	t.Run("--purge needs the word purge", func(t *testing.T) {
		for _, answer := range []string{"y\n", "yes\n", "\n", ""} {
			f := newUninstallFixture(t)
			out, err := f.run(answer, true, false, false)
			if err == nil || !strings.Contains(err.Error(), "nothing was changed") {
				t.Fatalf("answer %q: err=%v\n%s", answer, err, out)
			}
			if f.removedServer != 0 || f.removedBinary != 0 || !exists(filepath.Join(f.cfg.Storage.DataDir, "envpin.db")) {
				t.Errorf("answer %q changed something", answer)
			}
		}
	})
	t.Run("answering no changes nothing", func(t *testing.T) {
		f := newUninstallFixture(t)
		if _, err := f.run("n\n", false, false, false); err == nil {
			t.Fatal("no error")
		}
		if f.removedServer != 0 || !exists(f.exe) {
			t.Error("changed something")
		}
	})
	t.Run("--dry-run lists and changes nothing", func(t *testing.T) {
		f := newUninstallFixture(t)
		out, err := f.run("", true, true, true)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "Dry run: nothing was changed.") || !strings.Contains(out, config.BaseDir()) || !strings.Contains(out, f.exe) {
			t.Errorf("out: %s", out)
		}
		if f.removedServer != 0 || f.removedBinary != 0 || !exists(f.exe) || !exists(f.cfg.Unlock.KeyFile) {
			t.Error("dry run changed something")
		}
	})
	t.Run("a server that cannot be removed stops everything", func(t *testing.T) {
		f := newUninstallFixture(t)
		f.env.removeServer = func(*config.Server) error { return errors.New("access denied") }
		out, err := f.run("", true, true, false)
		if err == nil || !strings.Contains(err.Error(), "Nothing else was changed") {
			t.Fatalf("err=%v\n%s", err, out)
		}
		if !exists(f.exe) || !exists(filepath.Join(f.cfg.Storage.DataDir, "envpin.db")) {
			t.Error("deleted after the server could not be removed")
		}
	})
	t.Run("a running server that is not installed is refused", func(t *testing.T) {
		f := newUninstallFixture(t)
		f.env.serverState = func() service.State { return service.State{} }
		f.env.serverUp = func(*config.Server) bool { return true }
		_, err := f.run("", true, true, false)
		if err == nil || !strings.Contains(err.Error(), "stop it first") || !exists(f.exe) || !exists(f.cfg.Unlock.KeyFile) {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("a custom data folder loses only envpin's files", func(t *testing.T) {
		f := newUninstallFixture(t)
		custom := filepath.Join(f.home, "projects")
		mine := filepath.Join(custom, "thesis.txt")
		for _, p := range []string{mine, filepath.Join(custom, "envpin.db"), filepath.Join(custom, "admin-token.txt"), filepath.Join(custom, "tls", "cert.pem")} {
			writeFixtureFile(t, p)
		}
		f.cfg.Storage.DataDir = custom
		out, err := f.run("", true, true, false)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if !exists(mine) || exists(filepath.Join(custom, "envpin.db")) || exists(filepath.Join(custom, "tls")) {
			t.Errorf("custom folder handled wrongly:\n%s", out)
		}
	})
	t.Run("a client config moved elsewhere loses only that file", func(t *testing.T) {
		f := newUninstallFixture(t)
		// A folder named envpin that is not envpin's own, such as a checkout of the source.
		repo := filepath.Join(f.home, "code", "envpin")
		client, source := filepath.Join(repo, "client.yaml"), filepath.Join(repo, "main.go")
		writeFixtureFile(t, client)
		writeFixtureFile(t, source)
		t.Setenv("ENVPIN_CLIENT_CONFIG", client)
		out, err := f.run("", true, true, false)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if exists(client) || !exists(source) {
			t.Errorf("client gone=%v source kept=%v\n%s", !exists(client), exists(source), out)
		}
	})
	t.Run("names the profile that holds the shell hook", func(t *testing.T) {
		f := newUninstallFixture(t)
		rc := filepath.Join(f.home, ".bashrc")
		if err := os.WriteFile(rc, []byte("eval \"$(ep shell init bash)\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := f.run("", false, true, false)
		if err != nil || !strings.Contains(out, rc) || !exists(rc) {
			t.Fatalf("err=%v\n%s", err, out)
		}
	})
}
