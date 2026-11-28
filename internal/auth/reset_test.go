package auth

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/secfile"
	"github.com/kernelv5/envpin/internal/store"
)

func TestResetAdmin(t *testing.T) {
	st := newStore(t)
	dir := t.TempDir()
	first, err := Bootstrap(st, dir, &bytes.Buffer{}, false)
	if err != nil || !first.Created {
		t.Fatalf("bootstrap: %v", err)
	}
	admin, err := st.GetUserByName("admin")
	if err != nil {
		t.Fatal(err)
	}
	// A second admin token and another user's token: the first must go, the second stay.
	_, extraHash, _ := NewToken()
	if err := st.CreateToken(&store.Token{UserID: admin.ID, Hash: extraHash, Label: "laptop"}); err != nil {
		t.Fatal(err)
	}
	other := &store.User{Name: "bob", Role: RoleUser, Grants: map[string]string{}}
	if err := st.CreateUser(other); err != nil {
		t.Fatal(err)
	}
	_, bobHash, _ := NewToken()
	if err := st.CreateToken(&store.Token{UserID: other.ID, Hash: bobHash, Label: "bob"}); err != nil {
		t.Fatal(err)
	}

	res, err := ResetAdmin(st, dir)
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	if res.Token == first.Token || res.Password == first.Password || !LooksLikeToken(res.Token) {
		t.Fatal("reset did not issue new credentials")
	}
	if _, err := st.GetTokenByHash(HashToken(first.Token)); err == nil {
		t.Error("the first-run admin token still works")
	}
	if _, err := st.GetTokenByHash(extraHash); err == nil {
		t.Error("another admin token still works")
	}
	if _, err := st.GetTokenByHash(HashToken(res.Token)); err != nil {
		t.Errorf("the new admin token is not stored: %v", err)
	}
	if _, err := st.GetTokenByHash(bobHash); err != nil {
		t.Errorf("another user's token was revoked: %v", err)
	}
	u, err := st.GetUserByName("admin")
	if err != nil || u.ID != admin.ID || u.Role != RoleAdmin {
		t.Fatalf("admin user changed: %+v %v", u, err)
	}
	if !crypto.VerifyPassword(res.Password, u.PasswordHash) || crypto.VerifyPassword(first.Password, u.PasswordHash) {
		t.Error("web password not replaced")
	}
	b, err := os.ReadFile(res.File)
	if err != nil || !strings.Contains(string(b), "admin_token="+res.Token) || !strings.Contains(string(b), "web_password="+res.Password) {
		t.Errorf("credentials file not rewritten: %v", err)
	}
	if strings.Contains(string(b), first.Token) {
		t.Error("credentials file still holds the old token")
	}
	if ok, _ := secfile.IsPrivate(res.File); !ok {
		t.Error("credentials file not owner-only")
	}
}

func TestResetAdminWithoutAdminUser(t *testing.T) {
	if _, err := ResetAdmin(newStore(t), t.TempDir()); err == nil {
		t.Fatal("want an error when there is no admin user")
	}
}
