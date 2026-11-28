package auth

import (
	"slices"

	"github.com/kernelv5/envpin/internal/store"
)

// Roles and grant levels.
const (
	RoleAdmin = "admin"
	RoleUser  = "user"

	GrantRead      = "read"
	GrantReadWrite = "read-write"
)

// Principal is the authenticated caller of one request.
// Exactly one of Token or SessionID is set.
type Principal struct {
	User      store.User
	Token     *store.Token
	SessionID string
}

// Narrowed reports whether the caller uses a token restricted beyond its user's rights.
func (p *Principal) Narrowed() bool {
	t := p.Token
	return t != nil && (len(t.Workspaces) > 0 || t.ReadOnly || t.RunOnly)
}

// IsAdmin is true only for an admin user acting through a session or an un-narrowed token.
// A narrowed admin token (e.g. handed to an agent) never manages users, tokens or settings.
func (p *Principal) IsAdmin() bool { return p.User.Role == RoleAdmin && !p.Narrowed() }

// RunOnly reports whether the caller may never receive values.
func (p *Principal) RunOnly() bool { return p.Token != nil && p.Token.RunOnly }

// ReadOnly reports whether the caller's token forbids writes.
func (p *Principal) ReadOnly() bool { return p.Token != nil && (p.Token.ReadOnly || p.Token.RunOnly) }

func (p *Principal) tokenAllows(ws string) bool {
	return p.Token == nil || len(p.Token.Workspaces) == 0 || slices.Contains(p.Token.Workspaces, ws)
}

func (p *Principal) grant(ws string) string {
	if p.User.Role == RoleAdmin {
		return GrantReadWrite
	}
	return p.User.Grants[ws]
}

// CanSeeWorkspace: the workspace is listed for this caller and its item metadata
// (keys, tags, types, descriptions) may be listed.
func (p *Principal) CanSeeWorkspace(ws string) bool {
	g := p.grant(ws)
	return (g == GrantRead || g == GrantReadWrite) && p.tokenAllows(ws)
}

// CanRead: values in ws may be returned to the caller. Never true for run-only tokens.
func (p *Principal) CanRead(ws string) bool { return p.CanSeeWorkspace(ws) && !p.RunOnly() }

// CanRun: secrets in ws may be injected into a command (ep run / run_with_secrets).
func (p *Principal) CanRun(ws string) bool { return p.CanSeeWorkspace(ws) }

// CanWrite: items in ws may be created, changed or deleted.
func (p *Principal) CanWrite(ws string) bool {
	return p.CanSeeWorkspace(ws) && !p.ReadOnly() && p.grant(ws) == GrantReadWrite
}

// CanManageTokens: the caller may list/create/revoke tokens (its own, or all if admin).
// Narrowed tokens cannot mint new tokens.
func (p *Principal) CanManageTokens() bool { return !p.Narrowed() }

// Label identifies the caller in the audit log.
func (p *Principal) Label() string {
	if p.Token != nil {
		if p.Token.Label != "" {
			return p.Token.Label
		}
		return p.Token.ID
	}
	return "web-session"
}

// TokenID returns the token ID or "".
func (p *Principal) TokenID() string {
	if p.Token != nil {
		return p.Token.ID
	}
	return ""
}
