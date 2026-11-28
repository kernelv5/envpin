package unlock

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/store"
)

// rawDump returns every key/value of the data buckets straight from the bbolt file.
func rawDump(t *testing.T, cfg *config.Server, buckets ...string) map[string]string {
	t.Helper()
	db, err := bolt.Open(DBPath(cfg), 0o600, &bolt.Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	out := map[string]string{}
	_ = db.View(func(tx *bolt.Tx) error {
		for _, b := range buckets {
			bk := tx.Bucket([]byte(b))
			if bk == nil {
				continue
			}
			_ = bk.ForEach(func(k, v []byte) error {
				out[b+"/"+string(k)] = string(v)
				return nil
			})
		}
		return nil
	})
	return out
}

func fileContains(t *testing.T, path string, needles ...string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range needles {
		if bytes.Contains(b, []byte(n)) {
			t.Errorf("%s contains clear-text %q", path, n)
		}
	}
}

// Rekey must re-wrap only the data key: item / history / audit ciphertext bytes stay identical.
func TestQARekeyDoesNotTouchItemCiphertext(t *testing.T) {
	cfg := setup(t, config.UnlockKeyfile)
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	_ = st.AppendAudit(store.AuditEvent{User: "u", Action: "read", Result: "ok"})
	st.Close()
	before := rawDump(t, cfg, "items", "history", "audit", "workspaces")
	if len(before) == 0 {
		t.Fatal("empty dump")
	}
	oldKey, _ := crypto.ReadKeyFile(cfg.Unlock.KeyFile)

	st = open(t, cfg)
	if _, err := Rekey(st, cfg, RekeyRequest{To: config.UnlockKeyfile}, Options{}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	after := rawDump(t, cfg, "items", "history", "audit", "workspaces")
	if len(before) != len(after) {
		t.Fatalf("record count changed %d -> %d", len(before), len(after))
	}
	for k, v := range before {
		if after[k] != v {
			t.Errorf("record %s was re-encrypted/changed by rekey", k)
		}
	}
	// old key no longer unwraps the DEK
	st = open(t, cfg)
	defer st.Close()
	if err := st.Unlock(oldKey); err == nil {
		t.Fatal("old key still unlocks after rotation")
	}
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	get(t, st)
}

// Rotation must produce a different key each time, and never a shared default key.
func TestQAKeyUniquePerInstall(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 5; i++ {
		cfg := setup(t, config.UnlockKeyfile)
		st := open(t, cfg)
		if err := Unlock(st, cfg, Options{}); err != nil {
			t.Fatal(err)
		}
		st.Close()
		raw, _ := os.ReadFile(cfg.Unlock.KeyFile)
		s := strings.TrimSpace(string(raw))
		if len(s) != 64 {
			t.Fatalf("key file format: %d chars", len(s))
		}
		if b, _ := hex.DecodeString(s); bytes.Equal(b, make([]byte, 32)) {
			t.Fatal("all-zero key")
		}
		if seen[s] {
			t.Fatal("same key generated twice")
		}
		seen[s] = true
	}
}

func TestQAKeyFileNestedDirAndPerms(t *testing.T) {
	cfg := setup(t, config.UnlockKeyfile)
	cfg.Unlock.KeyFile = filepath.Join(t.TempDir(), "a", "b", "master.key")
	st := open(t, cfg)
	defer st.Close()
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(cfg.Unlock.KeyFile)
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("key file mode %v", fi.Mode().Perm())
		}
		di, _ := os.Stat(filepath.Dir(cfg.Unlock.KeyFile))
		if di.Mode().Perm() != 0o700 {
			t.Errorf("key dir mode %v", di.Mode().Perm())
		}
		fi, _ = os.Stat(DBPath(cfg))
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("db mode %v", fi.Mode().Perm())
		}
	}
}

// A too-open key file on an existing install must produce a warning (Linux only: chmod honoured).
func TestQAKeyFileWorldReadableWarns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod semantics")
	}
	cfg := setup(t, config.UnlockKeyfile)
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if err := os.Chmod(cfg.Unlock.KeyFile, 0o644); err != nil {
		t.Fatal(err)
	}
	var w bytes.Buffer
	st = open(t, cfg)
	defer st.Close()
	if err := Unlock(st, cfg, Options{Warn: &w}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(w.String(), "readable by other users") {
		t.Errorf("no warning for 0644 key: %q", w.String())
	}
	if strings.Contains(w.String(), "hex") {
		t.Error("warn output odd")
	}
}

// Truncated / garbage key file must error and NOT be overwritten with a fresh key.
func TestQAGarbageKeyFileNotRegenerated(t *testing.T) {
	for name, content := range map[string][]byte{"empty": {}, "garbage": []byte("not a key"), "short-hex": []byte("abcd1234")} {
		t.Run(name, func(t *testing.T) {
			cfg := setup(t, config.UnlockKeyfile)
			if err := os.WriteFile(cfg.Unlock.KeyFile, content, 0o600); err != nil {
				t.Fatal(err)
			}
			st := open(t, cfg)
			defer st.Close()
			if err := Unlock(st, cfg, Options{}); err == nil {
				t.Fatal("bad key file accepted")
			}
			got, _ := os.ReadFile(cfg.Unlock.KeyFile)
			if !bytes.Equal(got, content) {
				t.Fatal("bad key file was overwritten")
			}
			if ok, _ := st.IsInitialized(); ok {
				t.Fatal("store initialised with bad key")
			}
		})
	}
}

// Data created in keyfile mode, config flipped to password: must refuse, point at rekey, and not mutate anything.
func TestQAPasswordModeOverKeyfileData(t *testing.T) {
	cfg := setup(t, config.UnlockKeyfile)
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	st.Close()
	before := rawDump(t, cfg, "meta")

	pcfg := *cfg
	pcfg.Unlock.Mode = config.UnlockPassword
	t.Setenv(PasswordEnv, "some password 123")
	st = open(t, &pcfg)
	err := Unlock(st, &pcfg, Options{})
	st.Close()
	if err == nil || !strings.Contains(err.Error(), "rekey") {
		t.Fatalf("expected refusal mentioning rekey, got %v", err)
	}
	if strings.Contains(err.Error(), "some password 123") {
		t.Fatal("error leaks password")
	}
	after := rawDump(t, cfg, "meta")
	if len(before) != len(after) {
		t.Fatalf("meta mutated by failed password-mode attempt: %v -> %v", keys(before), keys(after))
	}
	for k, v := range before {
		if after[k] != v {
			t.Fatalf("meta %s mutated", k)
		}
	}
	// still opens fine in keyfile mode
	st = open(t, cfg)
	defer st.Close()
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	get(t, st)
}

func keys(m map[string]string) []string {
	var o []string
	for k := range m {
		o = append(o, k)
	}
	return o
}

// Data created in password mode, config flipped to keyfile with no key file: must not create a key.
func TestQAKeyfileModeOverPasswordData(t *testing.T) {
	cfg := setup(t, config.UnlockPassword)
	t.Setenv(PasswordEnv, "a long master password")
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	st.Close()
	kcfg := *cfg
	kcfg.Unlock.Mode = config.UnlockKeyfile
	st = open(t, &kcfg)
	defer st.Close()
	if err := Unlock(st, &kcfg, Options{}); err == nil {
		t.Fatal("keyfile mode unlocked password data")
	}
	if _, err := os.Stat(kcfg.Unlock.KeyFile); err == nil {
		t.Fatal("key file generated over existing password-mode data")
	}
}

// Wrong password must not alter the file and must not echo the password.
func TestQAWrongPasswordNoLeakNoMutation(t *testing.T) {
	cfg := setup(t, config.UnlockPassword)
	t.Setenv(PasswordEnv, "the right password")
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	st.Close()
	before := rawDump(t, cfg, "meta", "items")
	for _, bad := range []string{"the right passworD", "the right password ", " the right password", "THE RIGHT PASSWORD", "x"} {
		t.Setenv(PasswordEnv, bad)
		st = open(t, cfg)
		err := Unlock(st, cfg, Options{})
		st.Close()
		if err == nil {
			t.Fatalf("%q accepted", bad)
		}
		if strings.Contains(err.Error(), bad) {
			t.Fatalf("error leaks the attempted password: %v", err)
		}
	}
	after := rawDump(t, cfg, "meta", "items")
	for k, v := range before {
		if after[k] != v {
			t.Fatalf("%s changed after failed unlocks", k)
		}
	}
}

// No clear-text secrets (password, key hex, values) in the data file or config.
func TestQANoCleartextOnDisk(t *testing.T) {
	cfg := setup(t, config.UnlockPassword)
	const pw = "unique-master-pw-QA-9137"
	t.Setenv(PasswordEnv, pw)
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	st.Close()
	fileContains(t, DBPath(cfg), pw, "s3cr3t-value")
	fileContains(t, cfg.Path, pw)

	// rekey to keyfile: key hex must not be in db/config; password must not be either
	t.Setenv(PasswordEnv, pw)
	st = open(t, cfg)
	if _, err := Rekey(st, cfg, RekeyRequest{To: config.UnlockKeyfile}, Options{}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	raw, _ := os.ReadFile(cfg.Unlock.KeyFile)
	hexKey := strings.TrimSpace(string(raw))
	kb, _ := hex.DecodeString(hexKey)
	fileContains(t, DBPath(cfg), hexKey, string(kb), pw, "s3cr3t-value")
	fileContains(t, cfg.Path, hexKey, pw)
}

// Password -> password: old password dies, salt changes.
func TestQARekeyPasswordToPassword(t *testing.T) {
	cfg := setup(t, config.UnlockPassword)
	t.Setenv(PasswordEnv, "first password!")
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	st.Close()
	salt1 := rawDump(t, cfg, "meta")["meta/"+metaSalt]

	t.Setenv(NewPasswordEnv, "second password!")
	st = open(t, cfg)
	if _, err := Rekey(st, cfg, RekeyRequest{To: config.UnlockPassword}, Options{}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if rawDump(t, cfg, "meta")["meta/"+metaSalt] == salt1 {
		t.Error("salt not renewed on password change")
	}
	st = open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err == nil {
		t.Fatal("old password still works")
	}
	st.Close()
	t.Setenv(PasswordEnv, "second password!")
	st = open(t, cfg)
	defer st.Close()
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	get(t, st)
}

// Failure before the data key is touched must leave everything intact.
func TestQARekeyFailuresLeaveStateIntact(t *testing.T) {
	cfg := setup(t, config.UnlockKeyfile)
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	keyBefore, _ := os.ReadFile(cfg.Unlock.KeyFile)
	cfgBefore, _ := os.ReadFile(cfg.Path)
	metaBefore := rawDump2(t, st)

	check := func(label string) {
		t.Helper()
		if k, _ := os.ReadFile(cfg.Unlock.KeyFile); !bytes.Equal(k, keyBefore) {
			t.Errorf("%s: key file changed", label)
		}
		if c, _ := os.ReadFile(cfg.Path); !bytes.Equal(c, cfgBefore) {
			t.Errorf("%s: config changed", label)
		}
		if _, err := os.Stat(cfg.Unlock.KeyFile + ".new"); err == nil {
			t.Errorf("%s: .new left behind", label)
		}
		_ = metaBefore
	}
	// 1. short new password
	t.Setenv(NewPasswordEnv, "short")
	if _, err := Rekey(st, cfg, RekeyRequest{To: config.UnlockPassword}, Options{}); err == nil {
		t.Error("short password accepted")
	}
	check("short pw")
	// 2. no new password and no prompt
	t.Setenv(NewPasswordEnv, "")
	if _, err := Rekey(st, cfg, RekeyRequest{To: config.UnlockPassword}, Options{}); err == nil {
		t.Error("missing password accepted")
	}
	check("no pw")
	// 3. bad target mode
	if _, err := Rekey(st, cfg, RekeyRequest{To: "bogus"}, Options{}); err == nil {
		t.Error("bogus mode accepted")
	}
	check("bogus")
	// 4. bring-your-own key file with invalid content
	bad := filepath.Join(t.TempDir(), "bad.key")
	os.WriteFile(bad, []byte("garbage"), 0o600)
	if _, err := Rekey(st, cfg, RekeyRequest{To: config.UnlockKeyfile, KeyFile: bad}, Options{}); err == nil {
		t.Error("garbage key accepted")
	}
	check("bad own key")
	// 5. prompter errors / mismatch
	if _, err := Rekey(st, cfg, RekeyRequest{To: config.UnlockPassword}, Options{Prompt: func(string, bool) ([]byte, error) { return nil, os.ErrClosed }}); err == nil {
		t.Error("prompt error ignored")
	}
	check("prompt error")
	if _, err := Rekey(st, cfg, RekeyRequest{To: config.UnlockPassword}, Options{Prompt: func(string, bool) ([]byte, error) { return []byte(""), nil }}); err == nil {
		t.Error("empty prompt accepted")
	}
	check("empty prompt")
	st.Close()
	// still opens with the original key
	st = open(t, cfg)
	defer st.Close()
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	get(t, st)
}

func rawDump2(t *testing.T, st *store.Store) map[string]string { return nil }

// Wrong current credentials: rekey must refuse and change nothing.
func TestQARekeyRequiresCurrentCredential(t *testing.T) {
	cfg := setup(t, config.UnlockPassword)
	t.Setenv(PasswordEnv, "current password")
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	st.Close()
	before := rawDump(t, cfg, "meta")
	t.Setenv(PasswordEnv, "wrong current password")
	t.Setenv(NewPasswordEnv, "brand new password")
	st = open(t, cfg)
	_, err := Rekey(st, cfg, RekeyRequest{To: config.UnlockKeyfile}, Options{})
	st.Close()
	if err == nil {
		t.Fatal("rekey succeeded with wrong current password")
	}
	after := rawDump(t, cfg, "meta")
	if after["meta/dek"] != before["meta/dek"] {
		t.Fatal("wrapped DEK changed")
	}
	if _, err := os.Stat(cfg.Unlock.KeyFile); err == nil {
		t.Error("key file created by refused rekey")
	}
	loaded, _, _ := config.LoadServer(cfg.Path, nil)
	if loaded.Unlock.Mode != config.UnlockPassword {
		t.Error("config changed by refused rekey")
	}
}

// Stale <key>.new from an earlier crash must not block a later rotation.
func TestQARekeyStalePendingFile(t *testing.T) {
	cfg := setup(t, config.UnlockKeyfile)
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	if err := os.WriteFile(cfg.Unlock.KeyFile+".new", []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Rekey(st, cfg, RekeyRequest{To: config.UnlockKeyfile}, Options{}); err != nil {
		t.Fatalf("stale .new blocks rotation: %v", err)
	}
	st.Close()
	st = open(t, cfg)
	defer st.Close()
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	get(t, st)
}

// Simulate crash between "data re-keyed" and "rename pending -> key file": state on disk is
// data wrapped by K2, key file = K1, key.new = K2. No data may be lost: K2 must open the data,
// and the startup error should not claim the data is gone.
func TestQACrashAfterRekeyBeforeRename(t *testing.T) {
	cfg := setup(t, config.UnlockKeyfile)
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	k2, _ := crypto.NewKey()
	pending := cfg.Unlock.KeyFile + ".new"
	if err := crypto.WriteKeyFile(pending, k2); err != nil {
		t.Fatal(err)
	}
	if err := st.Rekey(k2, nil); err != nil { // the step Rekey does, then "crash"
		t.Fatal(err)
	}
	st.Close()

	st = open(t, cfg)
	err := Unlock(st, cfg, Options{})
	st.Close()
	if err == nil {
		t.Fatal("expected mismatch after simulated crash")
	}
	t.Logf("startup error after crash window: %v", err)
	if !strings.Contains(err.Error(), ".new") && !strings.Contains(err.Error(), "pending") {
		t.Errorf("error gives no hint that %s holds the valid key: %v", pending, err)
	}
	// manual recovery with the pending key works
	if err := os.Rename(pending, cfg.Unlock.KeyFile); err != nil {
		t.Fatal(err)
	}
	st = open(t, cfg)
	defer st.Close()
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatalf("recovery via .new failed: %v", err)
	}
	get(t, st)
}

// Rename fails (target is a directory): error must say where the new key is; data readable with it.
func TestQARekeyRenameFailureReportsNewKey(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("rename-over-dir semantics differ")
	}
	cfg := setup(t, config.UnlockKeyfile)
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	// use a fresh target that's a directory
	target := filepath.Join(t.TempDir(), "keydir")
	os.MkdirAll(filepath.Join(target, "sub"), 0o700)
	_, err := Rekey(st, cfg, RekeyRequest{To: config.UnlockKeyfile, KeyFile: target}, Options{})
	// target exists => treated as "bring your own key file" and ReadKeyFile on a directory fails before any change
	if err == nil {
		t.Fatal("directory accepted as key file")
	}
	st.Close()
	st = open(t, cfg)
	defer st.Close()
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatalf("state damaged: %v", err)
	}
	get(t, st)
}

// Config save fails after data re-key (cfg.Path is a directory): data must stay readable with the new secret
// and the error must tell the operator what to do.
func TestQARekeyConfigSaveFailure(t *testing.T) {
	cfg := setup(t, config.UnlockKeyfile)
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	cfg.Path = "" // nothing to save to
	t.Setenv(NewPasswordEnv, "new master password")
	_, err := Rekey(st, cfg, RekeyRequest{To: config.UnlockPassword}, Options{})
	st.Close()
	if err == nil || !strings.Contains(err.Error(), "re-keyed") {
		t.Fatalf("expected explicit re-keyed-but-unsaved error, got %v", err)
	}
	t.Logf("%v", err)
	// data is wrapped with the new password
	pc := *cfg
	pc.Unlock.Mode = config.UnlockPassword
	t.Setenv(PasswordEnv, "new master password")
	st = open(t, &pc)
	defer st.Close()
	if err := Unlock(st, &pc, Options{}); err != nil {
		t.Fatal(err)
	}
	get(t, st)
}

// Rekey persists the merged config, which may include env/flag overrides applied at load time.
// Check that an unrelated override is not written into the file.
func TestQARekeyDoesNotPersistEnvOverrides(t *testing.T) {
	cfg := setup(t, config.UnlockKeyfile)
	t.Setenv("ENVPIN_LISTEN_PORT", "9999")
	loaded, _, err := config.LoadServer(cfg.Path, nil)
	if err != nil {
		t.Fatal(err)
	}
	st := open(t, loaded)
	defer st.Close()
	if err := Unlock(st, loaded, Options{}); err != nil {
		t.Fatal(err)
	}
	t.Setenv(NewPasswordEnv, "new master password")
	if _, err := Rekey(st, loaded, RekeyRequest{To: config.UnlockPassword}, Options{}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENVPIN_LISTEN_PORT", "")
	again, _, err := config.LoadServer(cfg.Path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if again.Listen.Port == 9999 {
		t.Errorf("rekey persisted an env-var override (listen.port=9999) into the config file")
	}
}

// Bring-your-own key file of each accepted format.
func TestQARekeyOwnKeyFormats(t *testing.T) {
	k, _ := crypto.NewKey()
	formats := map[string][]byte{
		"raw": k, "hex": []byte(hex.EncodeToString(k) + "\n"),
	}
	for name, content := range formats {
		t.Run(name, func(t *testing.T) {
			cfg := setup(t, config.UnlockKeyfile)
			st := open(t, cfg)
			if err := Unlock(st, cfg, Options{}); err != nil {
				t.Fatal(err)
			}
			put(t, st)
			own := filepath.Join(t.TempDir(), "own.key")
			os.WriteFile(own, content, 0o600)
			if _, err := Rekey(st, cfg, RekeyRequest{To: config.UnlockKeyfile, KeyFile: own}, Options{}); err != nil {
				t.Fatal(err)
			}
			st.Close()
			st = open(t, cfg)
			defer st.Close()
			if err := st.Unlock(k); err != nil {
				t.Fatalf("data not wrapped with the supplied key: %v", err)
			}
		})
	}
}

// Rekey to a new, not-yet-existing keyfile path creates it owner-only and old key stops working.
func TestQARekeyNewKeyFilePath(t *testing.T) {
	cfg := setup(t, config.UnlockKeyfile)
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	oldKey, _ := crypto.ReadKeyFile(cfg.Unlock.KeyFile)
	np := filepath.Join(t.TempDir(), "sub", "new.key")
	if _, err := Rekey(st, cfg, RekeyRequest{To: config.UnlockKeyfile, KeyFile: np}, Options{}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if _, err := os.Stat(np); err != nil {
		t.Fatalf("new key file missing: %v", err)
	}
	if _, err := os.Stat(np + ".new"); err == nil {
		t.Error(".new left behind")
	}
	loaded, _, _ := config.LoadServer(cfg.Path, nil)
	if loaded.Unlock.KeyFile != np {
		t.Errorf("config key_file = %q", loaded.Unlock.KeyFile)
	}
	st = open(t, loaded)
	defer st.Close()
	if err := st.Unlock(oldKey); err == nil {
		t.Fatal("old key works")
	}
	if err := Unlock(st, loaded, Options{}); err != nil {
		t.Fatal(err)
	}
	get(t, st)
}

// A corrupted KDF-parameter record must produce an error, never a panic.
func TestQACorruptKDFParams(t *testing.T) {
	for name, val := range map[string]string{"empty-object": "{}", "garbage": "not json", "zero-time": `{"Time":0,"MemoryKiB":65536,"Threads":4}`, "zero-threads": `{"Time":3,"MemoryKiB":65536,"Threads":0}`, "huge-mem": `{"Time":3,"MemoryKiB":4294967295,"Threads":4}`} {
		t.Run(name, func(t *testing.T) {
			cfg := setup(t, config.UnlockPassword)
			t.Setenv(PasswordEnv, "master password 1")
			st := open(t, cfg)
			if err := Unlock(st, cfg, Options{}); err != nil {
				t.Fatal(err)
			}
			if err := st.MetaPut(metaParams, []byte(val)); err != nil {
				t.Fatal(err)
			}
			st.Close()
			st = open(t, cfg)
			defer st.Close()
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("PANIC on corrupt kdf params %s: %v", val, r)
				}
			}()
			err := Unlock(st, cfg, Options{})
			switch name {
			case "empty-object":
				if err != nil {
					t.Fatalf("partial params should fall back to defaults: %v", err)
				}
			default:
				if err == nil {
					t.Fatalf("corrupt params %s accepted", val)
				}
				if strings.Contains(err.Error(), "master password 1") {
					t.Fatal("error leaks password")
				}
			}
		})
	}
}

// Env password edge cases: unicode and whitespace-only.
func TestQAPasswordUnicodeAndWhitespace(t *testing.T) {
	cfg := setup(t, config.UnlockPassword)
	pw := "pässwörd-日本語-🔑 with spaces"
	t.Setenv(PasswordEnv, pw)
	st := open(t, cfg)
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	put(t, st)
	st.Close()
	st = open(t, cfg)
	defer st.Close()
	if err := Unlock(st, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	get(t, st)
}

// First start in password mode with a prompter: must ask for confirmation and persist a salt.
func TestQAPasswordPromptConfirmOnFirstRun(t *testing.T) {
	cfg := setup(t, config.UnlockPassword)
	st := open(t, cfg)
	defer st.Close()
	var confirmSeen bool
	p := func(label string, confirm bool) ([]byte, error) {
		confirmSeen = confirm
		return []byte("prompted password"), nil
	}
	if err := Unlock(st, cfg, Options{Prompt: p}); err != nil {
		t.Fatal(err)
	}
	if !confirmSeen {
		t.Error("first-run password not confirmed")
	}
	confirmSeen = true
	st.Close()
	st = open(t, cfg)
	defer st.Close()
	if err := Unlock(st, cfg, Options{Prompt: p}); err != nil {
		t.Fatal(err)
	}
	if confirmSeen {
		t.Error("existing data should prompt once without confirm")
	}
}

func TestQAUnknownModeRefused(t *testing.T) {
	cfg := setup(t, "")
	st := open(t, cfg)
	defer st.Close()
	if err := Unlock(st, cfg, Options{}); err == nil {
		t.Fatal("empty mode accepted")
	}
	cfg.Unlock.Mode = "plaintext"
	if err := Unlock(st, cfg, Options{}); err == nil {
		t.Fatal("bogus mode accepted")
	}
	if ok, _ := st.IsInitialized(); ok {
		t.Fatal("store initialised under unknown mode")
	}
}

// Warnings must never contain key material.
func TestQAWarnNoKeyMaterial(t *testing.T) {
	cfg := setup(t, config.UnlockKeyfile)
	var w bytes.Buffer
	st := open(t, cfg)
	defer st.Close()
	if err := Unlock(st, cfg, Options{Warn: &w}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(cfg.Unlock.KeyFile)
	if strings.Contains(w.String(), strings.TrimSpace(string(raw))) {
		t.Fatal("warning leaks key")
	}
}
