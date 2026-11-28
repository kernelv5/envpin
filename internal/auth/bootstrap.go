package auth

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/secfile"
	"github.com/kernelv5/envpin/internal/store"
)

// AdminCredentialsFile is written once, owner-only, in the data directory on first run.
const AdminCredentialsFile = "admin-token.txt"

// BootstrapResult describes the credentials created on first run.
type BootstrapResult struct {
	Created  bool
	Token    string
	Password string
	File     string
}

// Bootstrap creates the admin user, an admin token and an initial web UI password
// when no users exist. The credentials are written to a 0600 file in dataDir and,
// when reveal is true (out is an interactive terminal), printed once to out.
// With reveal false (service managers, log files) only the file path is printed, so
// the credentials never land in a persistent log. On later runs it does nothing.
func Bootstrap(st *store.Store, dataDir string, out io.Writer, reveal bool) (*BootstrapResult, error) {
	users, err := st.ListUsers()
	if err != nil {
		return nil, err
	}
	if len(users) > 0 {
		return &BootstrapResult{}, nil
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
	// Write the credentials file before anything is committed: if it fails, nothing
	// is persisted and the next start simply retries (no admin locked out).
	file := filepath.Join(dataDir, AdminCredentialsFile)
	content := fmt.Sprintf("# envpin first-run admin credentials. Keep this file private; delete it once stored safely.\n"+
		"admin_token=%s\nweb_user=admin\nweb_password=%s\n", plain, password)
	if err := secfile.WriteFile(file, []byte(content)); err != nil {
		return nil, fmt.Errorf("write %s: %w", file, err)
	}
	u := &store.User{Name: "admin", Role: RoleAdmin, PasswordHash: pwHash, Grants: map[string]string{}}
	if err := st.CreateUser(u); err != nil {
		return nil, err
	}
	if err := st.CreateToken(&store.Token{UserID: u.ID, Hash: hash, Label: "admin (first run)"}); err != nil {
		_ = st.DeleteUser(u.ID) // roll back so the next start bootstraps again
		return nil, err
	}
	if !reveal {
		fmt.Fprintf(out, "First run: created user \"admin\". The admin token and web UI password were written to %s (owner-only).\n", file)
		return &BootstrapResult{Created: true, Token: plain, Password: password, File: file}, nil
	}
	fmt.Fprintf(out, "\n"+
		"================ envpin first run ================\n"+
		"Admin token (shown once):  %s\n"+
		"Web UI login:              admin / %s\n"+
		"Also saved (owner-only) to: %s\n"+
		"Next: ep configure && ep login\n"+
		"===================================================\n\n", plain, password, file)
	return &BootstrapResult{Created: true, Token: plain, Password: password, File: file}, nil
}
