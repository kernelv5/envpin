package auth

import (
	"fmt"
	"path/filepath"

	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/secfile"
	"github.com/kernelv5/envpin/internal/store"
)

// ResetAdmin gives the "admin" user a new token and a new web UI password, for when the
// first-run credentials are lost. Every existing token of that user is revoked; other
// users, their tokens and all data are untouched. The new credentials are written to the
// owner-only credentials file in dataDir, like on first run. The server must not be
// running (the store is opened by one process at a time).
func ResetAdmin(st *store.Store, dataDir string) (*BootstrapResult, error) {
	u, err := st.GetUserByName("admin")
	if err != nil {
		return nil, fmt.Errorf("find the admin user: %w", err)
	}
	password, err := crypto.GeneratePassword(20, true, true, false)
	if err != nil {
		return nil, err
	}
	pwHash, err := crypto.HashPassword(password)
	if err != nil {
		return nil, err
	}
	plain, hash, err := NewToken()
	if err != nil {
		return nil, err
	}
	// File first, as in Bootstrap: if it cannot be written nothing has changed yet.
	file := filepath.Join(dataDir, AdminCredentialsFile)
	content := fmt.Sprintf("# envpin admin credentials (reset). Keep this file private; delete it once stored safely.\n"+
		"admin_token=%s\nweb_user=admin\nweb_password=%s\n", plain, password)
	if err := secfile.WriteFile(file, []byte(content)); err != nil {
		return nil, fmt.Errorf("write %s: %w", file, err)
	}
	old, err := st.ListTokens(u.ID)
	if err != nil {
		return nil, err
	}
	if err := st.CreateToken(&store.Token{UserID: u.ID, Hash: hash, Label: "admin (reset)"}); err != nil {
		return nil, err
	}
	u.PasswordHash = pwHash
	if err := st.UpdateUser(u); err != nil {
		return nil, err
	}
	for i := range old {
		if err := st.DeleteToken(old[i].ID); err != nil {
			return nil, fmt.Errorf("revoke an old admin token: %w", err)
		}
	}
	return &BootstrapResult{Created: true, Token: plain, Password: password, File: file}, nil
}
