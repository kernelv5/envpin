package unlock

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/secfile"
	"github.com/kernelv5/envpin/internal/store"
)

func setup(t *testing.T, mode string) *config.Server {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv(PasswordEnv, "")
	t.Setenv(NewPasswordEnv, "")
	cfg := config.DefaultServer()
	cfg.Path = filepath.Join(dir, "envpin-server.yaml")
	cfg.Storage.DataDir = filepath.Join(dir, "data")
	cfg.Unlock.Mode = mode
	cfg.Unlock.KeyFile = filepath.Join(dir, "master.key")
	if err := config.SaveServer(&cfg); err != nil {
		t.Fatal(err)
	}
	return &cfg
}

func open(t *testing.T, cfg *config.Server) *store.Store {
	t.Helper()
	if err := secfile.MkdirAll(cfg.Storage.DataDir); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(DBPath(cfg))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func put(t *testing.T, st *store.Store) {
	t.Helper()
	if _, err := st.PutItem("default", store.Item{Key: "DB_PASSWORD", Value: "s3cr3t-value", Type: "secret", Sensitive: true}, "test"); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, st *store.Store) {
	t.Helper()
	it, err := st.GetItem("default", "DB_PASSWORD")
	if err != nil || it.Value != "s3cr3t-value" {
		t.Fatalf("read back: %v", err)
	}
}

func TestKeyfileMode(t *testing.T) {
	cfg := setup(t, config.UnlockKeyfile)
	var warn bytes.Buffer
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{Warn: &warn}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	st.Close()
	if !strings.Contains(warn.String(), "generated a new master key") {
		t.Error("no first-run warning")
	}
	if ok, _ := secfile.IsPrivate(cfg.Unlock.KeyFile); !ok {
		t.Error("key file not owner-only")
	}
	key1, _ := os.ReadFile(cfg.Unlock.KeyFile)

	st = open(t, cfg) // restart reuses the key
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	get(t, st)
	st.Close()
	if key2, _ := os.ReadFile(cfg.Unlock.KeyFile); !bytes.Equal(key1, key2) {
		t.Fatal("key file changed on restart")
	}

	os.Remove(cfg.Unlock.KeyFile) // missing key + existing data must not create a new key
	st = open(t, cfg)
	defer st.Close()
	if err := Unlock(st, cfg, Options{}); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing key: %v", err)
	}
	if _, err := os.Stat(cfg.Unlock.KeyFile); err == nil {
		t.Fatal("new key file created over existing data")
	}
}

func TestPasswordMode(t *testing.T) {
	cfg := setup(t, config.UnlockPassword)
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err == nil {
		t.Fatal("no password and no prompt should fail")
	}
	t.Setenv(PasswordEnv, "short")
	if err := Unlock(st, cfg, Options{}); err == nil {
		t.Fatal("short initial password accepted")
	}
	t.Setenv(PasswordEnv, "correct horse battery")
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	st.Close()

	t.Setenv(PasswordEnv, "wrong password!")
	st = open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err == nil || !strings.Contains(err.Error(), "wrong master password") {
		t.Fatalf("wrong password: %v", err)
	}
	st.Close()

	t.Setenv(PasswordEnv, "")
	st = open(t, cfg)
	defer st.Close()
	prompt := func(label string, confirm bool) ([]byte, error) { return []byte("correct horse battery"), nil }
	if err := Unlock(st, cfg, Options{Prompt: prompt}); err != nil {
		t.Fatalf("prompt unlock: %v", err)
	}
	get(t, st)
}

func TestRekeyKeyfileToPasswordAndBack(t *testing.T) {
	cfg := setup(t, config.UnlockKeyfile)
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	st.Close()

	t.Setenv(NewPasswordEnv, "new master password")
	st = open(t, cfg)
	if _, err := Rekey(st, cfg, RekeyRequest{To: config.UnlockPassword}, Options{}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	loaded, _, err := config.LoadServer(cfg.Path, nil)
	if err != nil || loaded.Unlock.Mode != config.UnlockPassword {
		t.Fatalf("config not updated: %v", err)
	}

	// The old key file no longer opens the data.
	st = open(t, cfg)
	if err := Unlock(st, &config.Server{Storage: cfg.Storage, Unlock: config.Unlock{Mode: config.UnlockKeyfile, KeyFile: cfg.Unlock.KeyFile}}, Options{}); err == nil {
		t.Fatal("old key still works")
	}
	st.Close()

	t.Setenv(PasswordEnv, "new master password")
	st = open(t, loaded)
	if err := Unlock(st, loaded, Options{}); err != nil {
		t.Fatal(err)
	}
	get(t, st)
	st.Close()

	// Bring your own key file.
	own := filepath.Join(t.TempDir(), "own.key")
	os.WriteFile(own, bytes.Repeat([]byte("k"), 32), 0o600)
	st = open(t, loaded)
	if _, err := Rekey(st, loaded, RekeyRequest{To: config.UnlockKeyfile, KeyFile: own}, Options{}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	final, _, _ := config.LoadServer(cfg.Path, nil)
	if final.Unlock.Mode != config.UnlockKeyfile || final.Unlock.KeyFile != own {
		t.Fatalf("config: %+v", final.Unlock)
	}
	st = open(t, final)
	defer st.Close()
	if err := Unlock(st, final, Options{}); err != nil {
		t.Fatal(err)
	}
	get(t, st)
}

func TestRekeyKeyfileRotate(t *testing.T) {
	cfg := setup(t, config.UnlockKeyfile)
	st := open(t, cfg)
	Unlock(st, cfg, Options{})
	put(t, st)
	old, _ := os.ReadFile(cfg.Unlock.KeyFile)
	if _, err := Rekey(st, cfg, RekeyRequest{To: config.UnlockKeyfile}, Options{}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	now, _ := os.ReadFile(cfg.Unlock.KeyFile)
	if bytes.Equal(old, now) {
		t.Fatal("key not rotated")
	}
	if _, err := os.Stat(cfg.Unlock.KeyFile + ".new"); err == nil {
		t.Fatal("pending key left behind")
	}
	st = open(t, cfg)
	defer st.Close()
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	get(t, st)
}
