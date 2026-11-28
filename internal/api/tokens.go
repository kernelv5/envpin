package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
)

const (
	// runOnlyDefaultTTL is the lifetime of a run-only token created without a TTL
	// (decision D11, SPEC 4 "short-lived tokens (default 24 h)").
	runOnlyDefaultTTL = 24 * time.Hour
	maxLabelLen       = 100
)

func toWireToken(t store.Token, userName string) wire.Token {
	ws := t.Workspaces
	if ws == nil {
		ws = []string{}
	}
	return wire.Token{
		ID: t.ID, UserID: t.UserID, User: userName, Label: t.Label, Workspaces: ws,
		ReadOnly: t.ReadOnly, RunOnly: t.RunOnly, ExpiresAt: t.ExpiresAt, CreatedAt: t.CreatedAt,
		LastUsedAt: t.LastUsedAt,
	}
}

func (a *API) userNames() (map[string]string, error) {
	users, err := a.Store.ListUsers()
	if err != nil {
		return nil, err
	}
	m := make(map[string]string, len(users))
	for _, u := range users {
		m[u.ID] = u.Name
	}
	return m, nil
}

func (a *API) listTokens(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if !p.CanManageTokens() {
		a.deny(w, r, p, "", "", "", "this token cannot manage tokens")
		return
	}
	owner := p.User.ID
	if p.IsAdmin() {
		owner = ""
	}
	toks, err := a.Store.ListTokens(owner)
	if err != nil {
		a.writeErr(w, err)
		return
	}
	names, err := a.userNames()
	if err != nil {
		a.writeErr(w, err)
		return
	}
	out := wire.TokenList{Tokens: make([]wire.Token, 0, len(toks))}
	for _, t := range toks {
		out.Tokens = append(out.Tokens, toWireToken(t, names[t.UserID]))
	}
	writeJSON(w, http.StatusOK, out)
}

// tokenTTL resolves the expiry of a new token: "" = default (24 h for run-only, else
// session.default_token_ttl), "0" = never.
func (a *API) tokenTTL(raw string, runOnly bool, now time.Time) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	var ttl time.Duration
	if raw == "" {
		ttl = a.Cfg.Session.DefaultTokenTTL.D()
		if runOnly {
			ttl = runOnlyDefaultTTL
		}
	} else {
		d, err := config.ParseDuration(raw)
		if err != nil {
			return nil, errBad("ttl: %v", err)
		}
		if d < 0 {
			return nil, errBad("ttl must not be negative")
		}
		ttl = d.D()
	}
	if ttl == 0 {
		return nil, nil
	}
	exp := now.Add(ttl).UTC()
	return &exp, nil
}

func (a *API) createToken(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "token.create"
	if !p.CanManageTokens() {
		a.deny(w, r, p, action, "", "", "this token cannot manage tokens")
		return
	}
	var in wire.CreateToken
	if err := decodeJSON(w, r, &in, maxJSONBody); err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	admin := p.IsAdmin()

	// Target user: the caller unless an admin names someone else.
	target := p.User
	if in.User != "" && in.User != p.User.ID && in.User != p.User.Name {
		if !admin {
			a.deny(w, r, p, action, "", "", "you can only create tokens for yourself")
			return
		}
		u, err := a.resolveUser(in.User)
		if err != nil {
			a.failed(w, r, p, action, "", "", err)
			return
		}
		target = *u
	}

	// Workspaces: de-duplicated; never wider than the caller's own grants (admins: any existing workspace).
	seen := map[string]bool{}
	var wss []string
	for _, ws := range in.Workspaces {
		if seen[ws] {
			continue
		}
		seen[ws] = true
		wss = append(wss, ws)
		if admin {
			if err := store.ValidWorkspaceName(ws); err != nil {
				a.failed(w, r, p, action, ws, "", err)
				return
			}
			ok, err := a.Store.WorkspaceExists(ws)
			if err != nil {
				a.failed(w, r, p, action, ws, "", err)
				return
			}
			if !ok {
				a.failed(w, r, p, action, ws, "", errBad("workspace %q does not exist", ws))
				return
			}
		} else if _, granted := p.User.Grants[ws]; !granted {
			a.deny(w, r, p, action, ws, "", "token workspaces must be within your own grants")
			return
		}
	}

	label := strings.TrimSpace(in.Label)
	if len(label) > maxLabelLen {
		a.failed(w, r, p, action, "", "", errBad("label must be at most %d characters", maxLabelLen))
		return
	}
	now := time.Now().UTC()
	exp, err := a.tokenTTL(in.TTL, in.RunOnly, now)
	if err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	plain, hash, err := auth.NewToken()
	if err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	t := &store.Token{
		UserID: target.ID, Hash: hash, Label: label, Workspaces: wss,
		ReadOnly: in.ReadOnly, RunOnly: in.RunOnly, ExpiresAt: exp, CreatedAt: now,
	}
	if err := a.Store.CreateToken(t); err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	detail := "token=" + t.ID + " user=" + target.Name
	if t.ReadOnly {
		detail += " read-only"
	}
	if t.RunOnly {
		detail += " run-only"
	}
	a.ok(r, p, action, "", "", detail)
	writeJSON(w, http.StatusCreated, wire.CreatedToken{Token: toWireToken(*t, target.Name), Plain: plain})
}

func (a *API) revokeToken(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "token.revoke"
	if !p.CanManageTokens() {
		a.deny(w, r, p, action, "", "", "this token cannot manage tokens")
		return
	}
	t, err := a.Store.GetToken(r.PathValue("id"))
	if err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	if t.UserID != p.User.ID && !p.IsAdmin() {
		a.deny(w, r, p, action, "", "", "you can only revoke your own tokens")
		return
	}
	if err := a.Store.DeleteToken(t.ID); err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	a.ok(r, p, action, "", "", "token="+t.ID)
	w.WriteHeader(http.StatusNoContent)
}
