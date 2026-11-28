package auth

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/store"
)

// Failed bootstrap persists nothing; retry succeeds and its credentials are the ones on disk.
func TestQABootstrapFailureThenRetry(t *testing.T) {
	st := newStore(t)
	base := t.TempDir()
	blocker := filepath.Join(base, "iamafile")
	os.WriteFile(blocker, []byte("x"), 0o600)
	var out bytes.Buffer
	if _, err := Bootstrap(st, filepath.Join(blocker, "data"), &out, true); err == nil {
		t.Skip("write unexpectedly succeeded")
	}
	if out.Len() != 0 {
		t.Error("failed bootstrap printed credentials that were not persisted")
	}
	if us, _ := st.ListUsers(); len(us) != 0 {
		t.Fatalf("failed bootstrap left %d users", len(us))
	}
	if ts, _ := st.ListTokens(""); len(ts) != 0 {
		t.Fatalf("failed bootstrap left %d tokens", len(ts))
	}
	dir := t.TempDir()
	// stale file from an earlier aborted attempt must be replaced, not trusted
	os.WriteFile(filepath.Join(dir, AdminCredentialsFile), []byte("admin_token=epk_stale\n"), 0o600)
	res, err := Bootstrap(st, dir, &out, true)
	if err != nil || !res.Created {
		t.Fatalf("retry: %v", err)
	}
	body, _ := os.ReadFile(res.File)
	if strings.Contains(string(body), "epk_stale") || !strings.Contains(string(body), res.Token) || !strings.Contains(string(body), res.Password) {
		t.Fatalf("credentials file does not match the issued credentials: %q", body)
	}
	a := NewAuthenticator(st, NewSessions(0), nil)
	if p, err := a.Authenticate(req("GET", bearer(res.Token))); err != nil || !p.IsAdmin() {
		t.Fatalf("token from file does not work: %v", err)
	}
	if _, _, err := a.Login(req("POST"), "admin", res.Password); err != nil {
		t.Fatalf("password from file does not work: %v", err)
	}
	out.Reset()
	r3, _ := Bootstrap(st, dir, &out, true)
	if r3.Created || out.Len() != 0 {
		t.Fatal("third run bootstrapped again")
	}
	if b2, _ := os.ReadFile(res.File); !bytes.Equal(b2, body) {
		t.Fatal("file rewritten on later run")
	}
}

// Closed store: user creation fails -> nothing printed.
func TestQABootstrapStoreFailureLeavesNoPrintedSecret(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "envpin.db"))
	if err != nil {
		t.Fatal(err)
	}
	k, _ := crypto.NewKey()
	st.Unlock(k)
	dir := t.TempDir()
	st.Close()
	var out bytes.Buffer
	if _, err := Bootstrap(st, dir, &out, true); err == nil {
		t.Fatal("bootstrap on closed store succeeded")
	}
	if out.Len() != 0 {
		t.Fatalf("secrets printed although bootstrap failed: %q", out.String())
	}
}
