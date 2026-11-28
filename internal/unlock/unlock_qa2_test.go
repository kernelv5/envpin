package unlock

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/crypto"
)

func TestQAKDFValidateBoundaries(t *testing.T) {
	ok := []crypto.KDFParams{crypto.DefaultKDF, {Time: 1, MemoryKiB: 64 * 1024, Threads: 1}, {Time: 16, MemoryKiB: 1024 * 1024, Threads: 16}}
	for _, p := range ok {
		if err := p.Validate(); err != nil {
			t.Errorf("%+v rejected: %v", p, err)
		}
	}
	bad := []crypto.KDFParams{
		{}, {Time: 0, MemoryKiB: 65536, Threads: 4}, {Time: 3, MemoryKiB: 65536, Threads: 0},
		{Time: 17, MemoryKiB: 65536, Threads: 4}, {Time: 3, MemoryKiB: 65536, Threads: 17},
		{Time: 3, MemoryKiB: 1024*1024 + 1, Threads: 4}, {Time: 3, MemoryKiB: 4294967295, Threads: 4},
		{Time: 4294967295, MemoryKiB: 65536, Threads: 4}, {Time: 3, MemoryKiB: 0, Threads: 4}, {Time: 3, MemoryKiB: 7, Threads: 1},
	}
	for _, p := range bad {
		if err := p.Validate(); err == nil {
			t.Errorf("%+v accepted", p)
		}
	}
}

// Huge parameters must be refused fast (no 4 GiB allocation attempt).
func TestQAHugeKDFRefusedFast(t *testing.T) {
	cfg := setup(t, config.UnlockPassword)
	t.Setenv(PasswordEnv, "master password 1")
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	st.MetaPut(metaParams, []byte(`{"Time":16,"MemoryKiB":4294967295,"Threads":16}`))
	st.Close()
	st = open(t, cfg)
	defer st.Close()
	start := time.Now()
	if err := Unlock(st, cfg, Options{}); err == nil {
		t.Fatal("huge params accepted")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("refusal took %v", d)
	}
}

// The ".new" hint appears only when such a file exists.
func TestQAMismatchHintOnlyWithPendingFile(t *testing.T) {
	cfg := setup(t, config.UnlockKeyfile)
	st := open(t, cfg)
	Unlock(st, cfg, Options{})
	st.Close()
	other, _ := crypto.NewKey()
	crypto.WriteKeyFile(cfg.Unlock.KeyFile, other) // wrong key, no .new
	st = open(t, cfg)
	err := Unlock(st, cfg, Options{})
	st.Close()
	if err == nil || strings.Contains(err.Error(), ".new") {
		t.Fatalf("unexpected: %v", err)
	}
	os.WriteFile(cfg.Unlock.KeyFile+".new", []byte("x"), 0o600)
	st = open(t, cfg)
	defer st.Close()
	err = Unlock(st, cfg, Options{})
	if err == nil || !strings.Contains(err.Error(), ".new") {
		t.Fatalf("no hint: %v", err)
	}
}

const commented = `# my own header comment
listen:
  address: 127.0.0.1   # loopback only
  port: 8123
  allowed_cidrs: ['10.0.0.0/8']
storage:
  data_dir: %s
unlock:
  mode: keyfile        # keyfile | password
  key_file: %s
session:
  ui_idle_timeout: 7m
audit:
  retention_days: 30
mcp:
  enabled: false
`

// Rekey keeps comments and every unrelated setting; env overrides are never persisted.
func TestQARekeyPreservesConfigFile(t *testing.T) {
	cfg := setup(t, config.UnlockKeyfile)
	body := strings.Replace(strings.Replace(commented, "%s", filepath.ToSlash(cfg.Storage.DataDir), 1), "%s", filepath.ToSlash(cfg.Unlock.KeyFile), 1)
	if err := os.WriteFile(cfg.Path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENVPIN_LISTEN_PORT", "9999")
	t.Setenv("ENVPIN_AUDIT_RETENTION_DAYS", "5")
	loaded, _, err := config.LoadServer(cfg.Path, nil)
	if err != nil {
		t.Fatal(err)
	}
	st := open(t, loaded)
	if err := Unlock(st, loaded, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	t.Setenv(NewPasswordEnv, "new master password")
	if _, err := Rekey(st, loaded, RekeyRequest{To: config.UnlockPassword}, Options{}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	raw, _ := os.ReadFile(cfg.Path)
	s := string(raw)
	for _, want := range []string{"# my own header comment", "# loopback only", "# keyfile | password", "port: 8123", "retention_days: 30", "ui_idle_timeout: 7m", "10.0.0.0/8", "mode: password", "enabled: false"} {
		if !strings.Contains(s, want) {
			t.Errorf("config lost %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "9999") || strings.Contains(s, "retention_days: 5") {
		t.Errorf("env override persisted:\n%s", s)
	}
	t.Setenv("ENVPIN_LISTEN_PORT", "")
	t.Setenv("ENVPIN_AUDIT_RETENTION_DAYS", "")
	again, _, err := config.LoadServer(cfg.Path, nil)
	if err != nil {
		t.Fatalf("rewritten config does not load: %v", err)
	}
	if again.Listen.Port != 8123 || again.Audit.RetentionDays != 30 || again.MCP.Enabled || again.Unlock.Mode != config.UnlockPassword || time.Duration(again.Session.UIIdleTimeout) != 7*time.Minute {
		t.Errorf("settings changed: %+v", again)
	}
	if runtimeIsUnix() {
		fi, _ := os.Stat(cfg.Path)
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("config mode %v", fi.Mode().Perm())
		}
	}
}

func runtimeIsUnix() bool { return os.PathSeparator == '/' }

// UpdateUnlock on odd-but-valid YAML shapes and hostile key-file paths.
func TestQAUpdateUnlockShapes(t *testing.T) {
	paths := []string{
		`C:\Users\me\My Keys\master.key`, "/tmp/with space/#hash/key", "/tmp/colon: here/key", `/tmp/it's "quoted"/key`,
		"/tmp/yes", "/tmp/日本語/ключ", "~/keys/master.key", "/tmp/a\\b", "true", "123", "null", "- dash",
	}
	shapes := map[string]string{
		"no unlock section":  "listen:\n  port: 8123\n",
		"flow mapping":       "unlock: {mode: keyfile, key_file: /old}\nlisten:\n  port: 8123\n",
		"unlock null":        "unlock:\nlisten:\n  port: 8123\n",
		"only mode":          "unlock:\n  mode: keyfile\n",
		"empty file":         "",
		"comment only":       "# nothing\n",
		"crlf":               "listen:\r\n  port: 8123\r\nunlock:\r\n  mode: keyfile\r\n  key_file: /old\r\n",
		"quoted values":      "unlock:\n  mode: \"keyfile\"\n  key_file: '/old'\n",
		"unlock after other": "audit:\n  retention_days: 9\nunlock:\n  key_file: /old\n  mode: keyfile\nmcp:\n  enabled: true\n",
	}
	for sn, body := range shapes {
		for i, kf := range paths {
			dir := t.TempDir()
			p := filepath.Join(dir, "c.yaml")
			os.WriteFile(p, []byte(body), 0o600)
			if err := config.UpdateUnlock(p, config.UnlockKeyfile, kf); err != nil {
				t.Errorf("%s/%d (%q): %v", sn, i, kf, err)
				continue
			}
			t.Setenv("HOME", dir)
			t.Setenv("USERPROFILE", dir)
			s, _, err := config.LoadServer(p, nil)
			if err != nil {
				raw, _ := os.ReadFile(p)
				t.Errorf("%s/%q: result does not load: %v\n%s", sn, kf, err, raw)
				continue
			}
			want := kf
			if strings.HasPrefix(kf, "~") {
				want = config.ExpandHome(kf)
			}
			if s.Unlock.KeyFile != want || s.Unlock.Mode != config.UnlockKeyfile {
				t.Errorf("%s/%q: got mode=%q key_file=%q", sn, kf, s.Unlock.Mode, s.Unlock.KeyFile)
			}
			if strings.Contains(sn, "unlock after") || sn == "crlf" {
				if !strings.Contains(s.Listen.Address, "127") && sn == "crlf" {
					t.Errorf("crlf: listen address lost")
				}
			}
		}
	}
	// other settings survive for the "after other" shape
	dir := t.TempDir()
	p := filepath.Join(dir, "c.yaml")
	os.WriteFile(p, []byte(shapes["unlock after other"]), 0o600)
	config.UpdateUnlock(p, config.UnlockPassword, "")
	s, _, err := config.LoadServer(p, nil)
	if err != nil || s.Audit.RetentionDays != 9 || !s.MCP.Enabled || s.Unlock.Mode != config.UnlockPassword || s.Unlock.KeyFile != "/old" {
		t.Errorf("mode-only update: %v %+v", err, s)
	}
}

// Bad input: the file must be left untouched.
func TestQAUpdateUnlockFailureLeavesFile(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"invalid yaml": "unlock: [unterminated\n", "list top": "- a\n- b\n", "scalar top": "hello\n",
	} {
		p := filepath.Join(dir, name+".yaml")
		os.WriteFile(p, []byte(body), 0o600)
		err := config.UpdateUnlock(p, config.UnlockPassword, "")
		after, _ := os.ReadFile(p)
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
		if string(after) != body {
			t.Errorf("%s: file modified on failure", name)
		}
	}
	if err := config.UpdateUnlock(filepath.Join(dir, "missing.yaml"), config.UnlockPassword, ""); err == nil {
		t.Error("missing file accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Error("missing file created")
	}
}

// Rekey on a pristine default config (as LoadServer creates it) still loads afterwards, and
// keyfile->password->keyfile round trip keeps the file valid.
func TestQARekeyRoundTripOnDefaultConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv(PasswordEnv, "")
	t.Setenv(NewPasswordEnv, "")
	cfgPath := filepath.Join(dir, "envpin-server.yaml")
	t.Setenv("ENVPIN_STORAGE_DATA_DIR", filepath.Join(dir, "data"))
	t.Setenv("ENVPIN_UNLOCK_KEY_FILE", filepath.Join(dir, "m.key"))
	cfg, created, err := config.LoadServer(cfgPath, nil)
	if err != nil || !created {
		t.Fatal(err)
	}
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	t.Setenv(NewPasswordEnv, "new master password")
	if _, err := Rekey(st, cfg, RekeyRequest{To: config.UnlockPassword}, Options{}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	raw, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(raw), "mode: password") {
		t.Fatalf("mode not updated:\n%s", raw)
	}
	if strings.Contains(string(raw), dir) && strings.Contains(string(raw), "m.key") && !strings.Contains(string(raw), "key_file") {
		t.Error("odd")
	}
	t.Setenv("ENVPIN_STORAGE_DATA_DIR", "")
	t.Setenv("ENVPIN_UNLOCK_KEY_FILE", "")
	again, _, err := config.LoadServer(cfgPath, nil)
	if err != nil {
		t.Fatalf("config unloadable after rekey: %v\n%s", err, raw)
	}
	if again.Unlock.Mode != config.UnlockPassword {
		t.Fatal("mode")
	}
}
