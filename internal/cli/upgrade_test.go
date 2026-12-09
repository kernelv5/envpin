package cli

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/service"
	"github.com/spf13/cobra"
)

// upgradeFixture is a fake computer (program, server data, key, configs, a server that can
// run) plus a fake release site. Nothing touches the real machine.
type upgradeFixture struct {
	t                        *testing.T
	root, exe, db, key, srvC string
	client                   string
	cfg                      *config.Server
	env                      upgradeEnv
	installed, up            bool
	serverVer                string
	stops, starts            int
	startErr                 error
	onStart                  func()
	latest                   string
	corrupt                  bool
	site                     *httptest.Server
}

func exeFileName() string {
	if runtime.GOOS == "windows" {
		return "ep.exe"
	}
	return "ep"
}

func releaseArchive(t *testing.T, ver string) (name string, data []byte) {
	t.Helper()
	content := []byte("NEW-" + ver)
	var buf bytes.Buffer
	if runtime.GOOS == "windows" {
		name = fmt.Sprintf("envpin_%s_%s_%s.zip", ver, runtime.GOOS, runtime.GOARCH)
		zw := zip.NewWriter(&buf)
		for _, f := range []struct{ n, c string }{{"LICENSE", "x"}, {"ep.exe", string(content)}} {
			w, _ := zw.Create(f.n)
			_, _ = w.Write([]byte(f.c))
		}
		_ = zw.Close()
	} else {
		name = fmt.Sprintf("envpin_%s_%s_%s.tar.gz", ver, runtime.GOOS, runtime.GOARCH)
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		for _, f := range []struct{ n, c string }{{"LICENSE", "x"}, {"ep", string(content)}} {
			_ = tw.WriteHeader(&tar.Header{Name: f.n, Mode: 0o755, Size: int64(len(f.c)), Typeflag: tar.TypeReg})
			_, _ = tw.Write([]byte(f.c))
		}
		_ = tw.Close()
		_ = gz.Close()
	}
	return name, buf.Bytes()
}

func newUpgradeFixture(t *testing.T) *upgradeFixture {
	t.Helper()
	f := &upgradeFixture{t: t, root: t.TempDir(), installed: true, up: true, serverVer: "1.0.0", latest: "9.9.9"}
	f.exe = filepath.Join(f.root, "bin", exeFileName())
	f.db = filepath.Join(f.root, "envpin", "data", "envpin.db")
	f.key = filepath.Join(f.root, "envpin", "master.key")
	f.srvC = filepath.Join(f.root, "envpin", "envpin-server.yaml")
	f.client = filepath.Join(f.root, ".envpin", "config.yaml")
	for p, c := range map[string]string{f.exe: "OLD", f.db: "DB1", f.key: "KEY1", f.srvC: "port: 1", f.client: "server: x"} {
		writeFixtureFile(t, p)
		if err := os.WriteFile(p, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.DefaultServer()
	cfg.Path = f.srvC
	cfg.Storage.DataDir = filepath.Dir(f.db)
	cfg.Unlock.Mode = config.UnlockKeyfile
	cfg.Unlock.KeyFile = f.key
	f.cfg = &cfg

	f.site = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest" {
			fmt.Fprintf(w, `{"tag_name":"v%s"}`, f.latest)
			return
		}
		ver := strings.TrimPrefix(strings.Split(strings.TrimPrefix(r.URL.Path, "/download/"), "/")[0], "v")
		name, data := releaseArchive(t, ver)
		sum := sha256.Sum256(data)
		switch filepath.Base(r.URL.Path) {
		case name:
			if f.corrupt {
				data = append(data, 'x')
			}
			_, _ = w.Write(data)
		case fmt.Sprintf("envpin_%s_checksums.txt", ver):
			fmt.Fprintf(w, "%s  %s\n", hex.EncodeToString(sum[:]), name)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.site.Close)

	f.env = upgradeEnv{
		apiURL: f.site.URL + "/latest", downloadBase: f.site.URL + "/download", allowHTTP: true,
		client: upgradeHTTPClient(true), current: "1.0.0", exe: f.exe, goos: runtime.GOOS, goarch: runtime.GOARCH,
		serverConfig: func() (*config.Server, error) { return f.cfg, nil },
		serverState:  func() service.State { return service.State{Installed: f.installed} },
		serverVersion: func(*config.Server) (string, bool) {
			return f.serverVer, f.up
		},
		stopServer: func(*config.Server) error { f.stops++; f.up = false; return nil },
		startServer: func(*config.Server) error {
			f.starts++
			if f.onStart != nil {
				f.onStart()
			}
			if f.startErr != nil {
				return f.startErr
			}
			f.up = true
			f.serverVer = strings.TrimPrefix(f.read(f.exe), "NEW-")
			if f.serverVer == "OLD" {
				f.serverVer = "1.0.0"
			}
			return nil
		},
		verifyBinary: func(p, want string) error {
			if b, _ := os.ReadFile(p); string(b) != "NEW-"+want {
				return errors.New("wrong program")
			}
			return nil
		},
		interactive:  true,
		backupRoot:   filepath.Join(f.root, "envpin", "upgrade-backup"),
		clientConfig: f.client,
	}
	return f
}

func (f *upgradeFixture) read(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return "<missing>"
	}
	return string(b)
}

func (f *upgradeFixture) run(stdin string, fn func(*cobra.Command) error) (string, error) {
	cmd := &cobra.Command{}
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(strings.NewReader(stdin))
	err := fn(cmd)
	return out.String(), err
}

func (f *upgradeFixture) upgrade(stdin string, check, yes bool, want string) (string, error) {
	return f.run(stdin, func(c *cobra.Command) error { return runUpgrade(c, f.env, check, yes, want) })
}

func TestUpgrade(t *testing.T) {
	t.Run("--check only reports", func(t *testing.T) {
		f := newUpgradeFixture(t)
		out, err := f.upgrade("", true, false, "")
		if err != nil || !strings.Contains(out, "A newer version of envpin is available: 9.9.9 (you have 1.0.0)") {
			t.Fatalf("%v\n%s", err, out)
		}
		if f.read(f.exe) != "OLD" || f.stops != 0 || exists(f.env.backupRoot) {
			t.Error("--check changed something")
		}
	})
	t.Run("already the newest", func(t *testing.T) {
		f := newUpgradeFixture(t)
		f.latest = "1.0.0"
		out, err := f.upgrade("", false, true, "")
		if err != nil || !strings.Contains(out, "You have the newest version of envpin (1.0.0)") || f.read(f.exe) != "OLD" {
			t.Fatalf("%v\n%s", err, out)
		}
	})
	t.Run("upgrades with a local server: stop, backup, replace, start", func(t *testing.T) {
		f := newUpgradeFixture(t)
		out, err := f.upgrade("y\n", false, false, "")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if f.read(f.exe) != "NEW-9.9.9" || f.stops != 1 || f.starts != 1 || f.serverVer != "9.9.9" {
			t.Errorf("exe=%q stops=%d starts=%d server=%s", f.read(f.exe), f.stops, f.starts, f.serverVer)
		}
		b := f.env.backupRoot
		for p, want := range map[string]string{
			filepath.Join(b, "program", exeFileName()):      "OLD",
			filepath.Join(b, "server", "data", "envpin.db"): "DB1",
			filepath.Join(b, "server", "master.key"):        "KEY1",
			filepath.Join(b, "server", "config.yaml"):       "port: 1",
			filepath.Join(b, "client", "config.yaml"):       "server: x",
		} {
			if got := f.read(p); got != want {
				t.Errorf("backup %s = %q, want %q", p, got, want)
			}
		}
		for _, s := range []string{"The server is running envpin 9.9.9.", "Done. envpin is now 9.9.9.", "ep upgrade --rollback", "ep upgrade --clean"} {
			if !strings.Contains(out, s) {
				t.Errorf("missing %q in:\n%s", s, out)
			}
		}
		if exists(f.exe + ".old") {
			t.Error("the moved-aside program was left behind")
		}
	})
	t.Run("a bad download changes nothing", func(t *testing.T) {
		f := newUpgradeFixture(t)
		f.corrupt = true
		out, err := f.upgrade("", false, true, "")
		if err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") || !strings.Contains(err.Error(), "Nothing was changed") {
			t.Fatalf("%v\n%s", err, out)
		}
		if f.read(f.exe) != "OLD" || f.stops != 0 || exists(f.env.backupRoot) {
			t.Error("changed something after a bad download")
		}
	})
	t.Run("without a terminal it needs --yes", func(t *testing.T) {
		f := newUpgradeFixture(t)
		f.env.interactive = false
		if _, err := f.upgrade("", false, false, ""); err == nil || !strings.Contains(err.Error(), "--yes") {
			t.Fatalf("err=%v", err)
		}
		if f.read(f.exe) != "OLD" {
			t.Error("changed without --yes")
		}
	})
	t.Run("answering no changes nothing", func(t *testing.T) {
		f := newUpgradeFixture(t)
		if _, err := f.upgrade("n\n", false, false, ""); err == nil || f.read(f.exe) != "OLD" || f.stops != 0 {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("a server that does not start is rolled back automatically", func(t *testing.T) {
		f := newUpgradeFixture(t)
		f.startErr = errors.New("boom")
		f.onStart = func() {
			if f.starts == 1 { // the new version damages the data, then fails
				_ = os.WriteFile(f.db, []byte("DB-BROKEN"), 0o600)
			} else {
				f.startErr = nil
			}
		}
		out, err := f.upgrade("", false, true, "")
		if err == nil || !strings.Contains(err.Error(), "envpin 1.0.0 was put back") {
			t.Fatalf("%v\n%s", err, out)
		}
		if f.read(f.exe) != "OLD" || f.read(f.db) != "DB1" || !f.up || f.serverVer != "1.0.0" {
			t.Errorf("exe=%q db=%q up=%v server=%s\n%s", f.read(f.exe), f.read(f.db), f.up, f.serverVer, out)
		}
	})
	t.Run("--rollback restores the program and the data", func(t *testing.T) {
		f := newUpgradeFixture(t)
		if out, err := f.upgrade("", false, true, ""); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		_ = os.WriteFile(f.db, []byte("DB2"), 0o600)
		_ = os.WriteFile(f.client, []byte("server: changed"), 0o600)
		out, err := f.run("y\n", func(c *cobra.Command) error { return runRollback(c, f.env, false) })
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if f.read(f.exe) != "OLD" || f.read(f.db) != "DB1" || f.read(f.client) != "server: x" || !f.up || f.serverVer != "1.0.0" {
			t.Errorf("exe=%q db=%q client=%q up=%v\n%s", f.read(f.exe), f.read(f.db), f.read(f.client), f.up, out)
		}
		if !strings.Contains(out, "Secrets added or changed since the upgrade are lost") || !strings.Contains(out, "Done. envpin is back at 1.0.0.") {
			t.Errorf("out:\n%s", out)
		}
		if exists(f.db+".before-rollback") || exists(filepath.Dir(f.db)+".before-rollback") {
			t.Error("the set-aside data folder was left behind")
		}
	})
	t.Run("--clean deletes the backup; then there is nothing to roll back", func(t *testing.T) {
		f := newUpgradeFixture(t)
		if out, err := f.upgrade("", false, true, ""); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		out, err := f.run("", func(c *cobra.Command) error { return runCleanBackup(c, f.env, true) })
		if err != nil || exists(f.env.backupRoot) || !strings.Contains(out, "Your upgrade is complete") {
			t.Fatalf("%v\n%s", err, out)
		}
		if out, err = f.run("", func(c *cobra.Command) error { return runCleanBackup(c, f.env, true) }); err != nil || !strings.Contains(out, "Nothing to do") {
			t.Fatalf("second clean: %v\n%s", err, out)
		}
		if _, err = f.run("", func(c *cobra.Command) error { return runRollback(c, f.env, true) }); err == nil || !errors.Is(err, errNoBackup) {
			t.Fatalf("rollback after clean: %v", err)
		}
		if f.read(f.exe) != "NEW-9.9.9" || f.read(f.db) != "DB1" {
			t.Error("--clean touched the installed program or data")
		}
	})
	t.Run("a computer that only has the client", func(t *testing.T) {
		f := newUpgradeFixture(t)
		f.installed, f.up = false, false
		_ = os.RemoveAll(filepath.Dir(f.db))
		out, err := f.upgrade("", false, true, "")
		if err != nil || f.read(f.exe) != "NEW-9.9.9" || f.stops != 0 || f.starts != 0 {
			t.Fatalf("%v\n%s", err, out)
		}
		if !strings.Contains(out, "not on this computer") || exists(filepath.Join(f.env.backupRoot, "server")) ||
			f.read(filepath.Join(f.env.backupRoot, "client", "config.yaml")) != "server: x" {
			t.Errorf("out:\n%s", out)
		}
	})
	t.Run("a server running in a terminal is refused", func(t *testing.T) {
		f := newUpgradeFixture(t)
		f.installed = false
		if _, err := f.upgrade("", false, true, ""); err == nil || !strings.Contains(err.Error(), "Stop it first") || f.read(f.exe) != "OLD" {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("--version installs that version, also an older one", func(t *testing.T) {
		f := newUpgradeFixture(t)
		f.env.current = "2.0.0"
		out, err := f.upgrade("", false, true, "1.5.0")
		if err != nil || f.read(f.exe) != "NEW-1.5.0" || !strings.Contains(out, "(an older version)") {
			t.Fatalf("%v\n%s", err, out)
		}
	})
	t.Run("plain HTTP is refused for real downloads", func(t *testing.T) {
		f := newUpgradeFixture(t)
		f.env.allowHTTP = false
		if _, err := f.upgrade("", true, false, ""); err == nil || !strings.Contains(err.Error(), "non-HTTPS") {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("an invalid --version is refused", func(t *testing.T) {
		f := newUpgradeFixture(t)
		if _, err := f.upgrade("", false, true, "1.2;rm"); err == nil || !strings.Contains(err.Error(), "invalid version") {
			t.Fatalf("err=%v", err)
		}
	})
}

func TestChecksumFor(t *testing.T) {
	h := strings.Repeat("a", 64)
	if got, err := checksumFor([]byte(h+"  x.zip\n"+strings.Repeat("b", 64)+" *y.zip\n"), "y.zip"); err != nil || got != strings.Repeat("b", 64) {
		t.Errorf("got %q %v", got, err)
	}
	if _, err := checksumFor([]byte("zz  x.zip\n"), "x.zip"); err == nil {
		t.Error("malformed checksum accepted")
	}
	if _, err := checksumFor([]byte(h+"  x.zip\n"), "other.zip"); err == nil {
		t.Error("missing entry accepted")
	}
}

func TestUpgradeFlagsExclusive(t *testing.T) {
	if _, _, err := t09Run(t, "", "upgrade", "--check", "--clean"); err == nil || !strings.Contains(err.Error(), "only one of") {
		t.Fatalf("err=%v", err)
	}
}
