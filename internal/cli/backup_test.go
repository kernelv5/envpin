package cli

import (
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kernelv5/envpin/internal/api"
	"github.com/kernelv5/envpin/internal/audit"
	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/client"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/secfile"
	"github.com/kernelv5/envpin/internal/store"
)

const (
	bkPass   = "correct horse battery staple"
	bkSecret = "backup-cli-secret-value-777"
)

// bkTarget is a second, independent server ("another machine"): own store, own master key,
// own users and tokens.
type bkTarget struct {
	st    *store.Store
	srv   *httptest.Server
	admin string
}

func newBkTarget(t *testing.T) *bkTarget {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "other.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	kek, err := crypto.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Unlock(kek); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultServer()
	sessions := auth.NewSessions(15 * time.Minute)
	authn := auth.NewAuthenticator(st, sessions, auth.NewLimiter(100000, time.Minute))
	srv := httptest.NewServer(api.New(api.Deps{Cfg: &cfg, Store: st, Auth: authn, Sessions: sessions, Audit: audit.New(st, io.Discard), ErrLog: io.Discard}))
	t.Cleanup(srv.Close)
	u := &store.User{Name: "other-admin", Role: auth.RoleAdmin, Grants: map[string]string{}}
	if err := st.CreateUser(u); err != nil {
		t.Fatal(err)
	}
	plain, hash, err := auth.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateToken(&store.Token{UserID: u.ID, Hash: hash, Label: "other"}); err != nil {
		t.Fatal(err)
	}
	return &bkTarget{st: st, srv: srv, admin: plain}
}

func bkPoint(t *testing.T, url, token string) {
	t.Helper()
	c := &config.Client{Server: url, Token: token, Path: config.ClientPath()}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
}

func (e *t10Env) hasRequest(prefix string) bool {
	for _, r := range e.seen() {
		if strings.HasPrefix(r, prefix) {
			return true
		}
	}
	return false
}

func TestBackupCommand(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "DB_PASSWORD", Value: bkSecret, Sensitive: true})
	dir := t.TempDir()
	file := filepath.Join(dir, "my.etb")

	out, errs := t10Must(t, bkPass+"\n", "backup", "-o", file)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !crypto.IsPassphraseBlob(data) {
		t.Fatal("file is not a passphrase blob")
	}
	if strings.Contains(string(data), bkSecret) || strings.Contains(string(data), "DB_PASSWORD") {
		t.Error("backup file contains clear text")
	}
	want := "Backup written to " + file + " (" + strconv.Itoa(len(data)) + " bytes). Keep the passphrase safe: without it the backup cannot be restored.\n"
	if out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	t10NoLeak(t, "backup", []string{bkPass, bkSecret}, out, errs)
	if ok, err := secfile.IsPrivate(file); err != nil || !ok {
		t.Errorf("backup file is not owner-only: %v %v", ok, err)
	}

	// Never overwrites without --force; the existing file is untouched.
	_, _, msg := t10Fail(t, bkPass+"\n", "backup", "-o", file)
	if !strings.Contains(msg, "already exists") || !strings.Contains(msg, "--force") {
		t.Errorf("overwrite error = %q", msg)
	}
	if again, _ := os.ReadFile(file); string(again) != string(data) {
		t.Error("existing file was modified")
	}
	t10Must(t, bkPass+"\n", "backup", "-o", file, "--force")
	if again, _ := os.ReadFile(file); string(again) == string(data) || !crypto.IsPassphraseBlob(again) {
		t.Error("--force did not write a new backup")
	}

	// Required flag.
	t10Fail(t, "", "backup")
}

func TestBackupPassphraseSources(t *testing.T) {
	e := newT10Env(t)
	file := filepath.Join(t.TempDir(), "env.etb")

	// Environment variable: no prompt, nothing about the value printed.
	t.Setenv("ENVPIN_BACKUP_PASSPHRASE", bkPass)
	out, errs := t10Must(t, "", "backup", "-o", file)
	t10NoLeak(t, "env passphrase", []string{bkPass}, out, errs)
	if strings.Contains(errs, "assphrase:") {
		t.Errorf("prompted although the variable is set: %q", errs)
	}
	data, _ := os.ReadFile(file)
	if _, err := crypto.OpenWithPassphrase([]byte(bkPass), data); err != nil {
		t.Errorf("file does not open with the env passphrase: %v", err)
	}

	// Too long: rejected client-side with a clear message, no request.
	for _, n := range []int{1025, 70000} {
		t.Setenv("ENVPIN_BACKUP_PASSPHRASE", strings.Repeat("x", n))
		f2 := filepath.Join(t.TempDir(), "long.etb")
		e.resetRequests()
		_, _, msg := t10Fail(t, "", "backup", "-o", f2)
		if !strings.Contains(msg, "at most 1024") || strings.Contains(msg, "64 MiB") {
			t.Errorf("%d chars: message %q", n, msg)
		}
		if _, err := os.Stat(f2); err == nil || e.hasRequest("POST /api/v1/backup") {
			t.Errorf("%d chars: file written or request sent", n)
		}
	}
	t.Setenv("ENVPIN_BACKUP_PASSPHRASE", strings.Repeat("x", 1024))
	t10Must(t, "", "backup", "-o", filepath.Join(t.TempDir(), "max.etb"))

	// Too short / bad: rejected before any request, no file.
	for _, bad := range []string{"short", "      padded ", "tab\tinside-it"} {
		t.Setenv("ENVPIN_BACKUP_PASSPHRASE", bad)
		f2 := filepath.Join(t.TempDir(), "x.etb")
		e.resetRequests()
		t10Fail(t, "", "backup", "-o", f2)
		if _, err := os.Stat(f2); err == nil {
			t.Errorf("file written for passphrase %q", bad)
		}
		if e.hasRequest("POST /api/v1/backup") {
			t.Errorf("request sent for passphrase %q", bad)
		}
	}

	// Stdin without a terminal: one line.
	t.Setenv("ENVPIN_BACKUP_PASSPHRASE", "")
	f3 := filepath.Join(t.TempDir(), "stdin.etb")
	t10Must(t, "pässwörd-ünïcode\n", "backup", "-o", f3)
	data, _ = os.ReadFile(f3)
	if _, err := crypto.OpenWithPassphrase([]byte("pässwörd-ünïcode"), data); err != nil {
		t.Errorf("stdin passphrase: %v", err)
	}
	t10Fail(t, "", "backup", "-o", filepath.Join(t.TempDir(), "none.etb")) // no input at all
}

func TestAdminOnlyMapping(t *testing.T) {
	big := &client.APIError{Status: 413, Message: "request body too large"}
	if m := adminOnly(big, false).Error(); m != "request too large" {
		t.Errorf("backup 413 = %q", m)
	}
	if m := adminOnly(big, true).Error(); !strings.Contains(m, "64 MiB") {
		t.Errorf("restore 413 = %q", m)
	}
	if m := adminOnly(&client.APIError{Status: 403}, false).Error(); !strings.Contains(m, "administrator access required") {
		t.Errorf("403 = %q", m)
	}
}

func TestBackupJSONAndPermissions(t *testing.T) {
	e := newT10Env(t)
	file := filepath.Join(t.TempDir(), "j.etb")
	out, _ := t10Must(t, bkPass+"\n", "backup", "-o", file, "--json")
	var res struct {
		File  string
		Bytes int
	}
	t10JSON(t, out, &res)
	data, _ := os.ReadFile(file)
	if res.File != file || res.Bytes != len(data) {
		t.Errorf("json = %+v (file %d bytes)", res, len(data))
	}

	// A non-admin token gets a clear message and no file.
	e.login(e.readOnly)
	f2 := filepath.Join(t.TempDir(), "denied.etb")
	_, _, msg := t10Fail(t, bkPass+"\n", "backup", "-o", f2)
	if !strings.Contains(msg, "administrator access required") {
		t.Errorf("message = %q", msg)
	}
	if _, err := os.Stat(f2); err == nil {
		t.Error("file written although denied")
	}
	_, _, msg = t10Fail(t, bkPass+"\n", "restore", file, "--yes")
	if !strings.Contains(msg, "administrator access required") {
		t.Errorf("restore message = %q", msg)
	}
}

func TestRestoreOtherMachine(t *testing.T) {
	e := newT10Env(t)
	e.seed(store.Item{Key: "DB_PASSWORD", Value: "old-" + bkSecret, Sensitive: true})
	e.seed(store.Item{Key: "DB_PASSWORD", Value: bkSecret, Sensitive: true})
	file := filepath.Join(t.TempDir(), "m.etb")
	t10Must(t, bkPass+"\n", "backup", "-o", file)

	b := newBkTarget(t)
	if err := b.st.CreateWorkspace("local"); err != nil {
		t.Fatal(err)
	}
	bkPoint(t, b.srv.URL, b.admin)

	// Warning and prompt go to stderr; "n" aborts without touching anything.
	out, errs, msg := t10Fail(t, bkPass+"\nn\n", "restore", file)
	if !strings.Contains(errs, "This REPLACES ALL data on "+b.srv.URL) || !strings.Contains(errs, "[y/N]") {
		t.Errorf("warning/prompt missing: %q", errs)
	}
	if !strings.Contains(msg, "cancelled") || out != "" {
		t.Errorf("msg %q out %q", msg, out)
	}
	if _, err := b.st.GetItem("dev", "DB_PASSWORD"); err == nil {
		t.Fatal("restored although the user said no")
	}
	t10NoLeak(t, "restore", []string{bkPass, bkSecret}, out, errs, msg)

	// Confirm with y.
	out, errs = t10Must(t, bkPass+"\ny\n", "restore", file)
	if !strings.Contains(out, "Restore complete. Users and tokens now match the backup; log in again if your token stopped working.") {
		t.Errorf("stdout = %q", out)
	}
	t10NoLeak(t, "restore", []string{bkPass, bkSecret}, out, errs)
	it, err := b.st.GetItem("dev", "DB_PASSWORD")
	if err != nil || it.Value != bkSecret || it.Version != 2 {
		t.Fatalf("restored item = %+v, %v", it, err)
	}
	if ws, _ := b.st.ListWorkspaces(); len(ws) != 2 { // default + dev; "local" is gone
		t.Errorf("workspaces after restore: %+v", ws)
	}

	// The target's own token no longer works; the source admin's token does.
	_, _, msg = t10Fail(t, bkPass+"\n", "restore", file, "--yes")
	if !strings.Contains(msg, "ep login") {
		t.Errorf("stale token message = %q", msg)
	}
	bkPoint(t, b.srv.URL, e.admin)
	t.Setenv("ENVPIN_BACKUP_PASSPHRASE", bkPass)
	t10Must(t, "", "restore", file, "--yes")

	// And the secret is readable from the target through the CLI.
	t10Must(t, "", "secrets", "get", "DB_PASSWORD")
}

func TestRestoreErrors(t *testing.T) {
	e := newT10Env(t)
	dir := t.TempDir()
	good := filepath.Join(dir, "g.etb")
	t10Must(t, bkPass+"\n", "backup", "-o", good)

	plain := filepath.Join(dir, "plain.env")
	os.WriteFile(plain, []byte("KEY=value\n"), 0o600)
	e.resetRequests()
	for _, f := range []string{plain, filepath.Join(dir, "missing.etb")} {
		_, _, msg := t10Fail(t, bkPass+"\ny\n", "restore", f, "--yes")
		if !(strings.Contains(msg, "not an ep backup file") || strings.Contains(msg, "cannot read")) {
			t.Errorf("%s: message %q", f, msg)
		}
	}
	if e.hasRequest("POST /api/v1/restore") {
		t.Error("a request was sent for an unusable file")
	}

	// Wrong passphrase: the server's message, nothing changed.
	data := e.st
	before, _ := data.Dump()
	_, _, msg := t10Fail(t, "wrong passphrase!!\n", "restore", good, "--yes")
	if !strings.Contains(msg, "wrong passphrase or corrupted backup") {
		t.Errorf("message = %q", msg)
	}
	after, _ := data.Dump()
	if !reflect.DeepEqual(before.Items, after.Items) || !reflect.DeepEqual(before.Users, after.Users) {
		t.Error("wrong passphrase changed data")
	}

	// A damaged file.
	raw, _ := os.ReadFile(good)
	bad := filepath.Join(dir, "bad.etb")
	os.WriteFile(bad, raw[:len(raw)-10], 0o600)
	_, _, msg = t10Fail(t, bkPass+"\n", "restore", bad, "--yes")
	if !strings.Contains(msg, "wrong passphrase or corrupted backup") {
		t.Errorf("truncated: %q", msg)
	}

	// No passphrase at all / confirmation impossible.
	t10Fail(t, "", "restore", good, "--yes")
	_, _, msg = t10Fail(t, bkPass+"\n", "restore", good)
	if !strings.Contains(msg, "--yes") {
		t.Errorf("no-confirmation message = %q", msg)
	}
	t10Fail(t, "", "restore")
}

func TestRestoreJSON(t *testing.T) {
	e := newT10Env(t)
	file := filepath.Join(t.TempDir(), "r.etb")
	t.Setenv("ENVPIN_BACKUP_PASSPHRASE", bkPass)
	t10Must(t, "", "backup", "-o", file)
	_ = e
	out, _ := t10Must(t, "", "restore", file, "--yes", "--json")
	var res struct {
		Restored bool
		File     string
		Bytes    int
		Server   string
	}
	t10JSON(t, out, &res)
	if !res.Restored || res.Bytes == 0 {
		t.Errorf("json = %s", out)
	}
	t10NoLeak(t, "json", []string{bkPass}, out)
}
