package api

import (
	"net/http"
	"time"

	"github.com/kernelv5/envpin/internal/audit"
	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/version"
	"github.com/kernelv5/envpin/internal/wire"
)

// routes registers every core route (REST routes table in docs/architecture.md).
// Import, export, audit query, backup, restore and openapi.yaml live in later files
// that use registerRoutes.
func (a *API) routes(mux *http.ServeMux) {
	h := func(pattern string, fn func(http.ResponseWriter, *http.Request, *auth.Principal)) {
		mux.HandleFunc(pattern, a.withAuth(fn))
	}

	mux.HandleFunc("GET "+apiPrefix+"health", a.health)
	mux.HandleFunc("GET "+apiPrefix+"version", a.version)
	h("GET "+apiPrefix+"ping", a.ping)

	mux.HandleFunc("POST "+apiPrefix+"auth/login", a.login)
	h("POST "+apiPrefix+"auth/logout", a.logout)
	h("GET "+apiPrefix+"auth/session", a.sessionInfo)

	h("GET "+apiPrefix+"workspaces", a.listWorkspaces)
	h("POST "+apiPrefix+"workspaces", a.createWorkspace)
	h("DELETE "+apiPrefix+"workspaces/{ws}", a.deleteWorkspace)

	h("GET "+apiPrefix+"workspaces/{ws}/items", a.listItems)
	h("GET "+apiPrefix+"workspaces/{ws}/items/{key}", a.getItem)
	h("PUT "+apiPrefix+"workspaces/{ws}/items/{key}", a.putItem)
	h("DELETE "+apiPrefix+"workspaces/{ws}/items/{key}", a.deleteItem)
	h("GET "+apiPrefix+"workspaces/{ws}/items/{key}/versions", a.itemVersions)
	h("POST "+apiPrefix+"workspaces/{ws}/items/{key}/rollback", a.rollbackItem)

	h("POST "+apiPrefix+"env", a.env)

	h("GET "+apiPrefix+"users", a.listUsers)
	h("POST "+apiPrefix+"users", a.createUser)
	h("DELETE "+apiPrefix+"users/{id}", a.deleteUser)
	h("POST "+apiPrefix+"users/{id}/password", a.setPassword)
	h("GET "+apiPrefix+"users/{id}/grants", a.listGrants)
	h("POST "+apiPrefix+"users/{id}/grants", a.addGrant)
	h("DELETE "+apiPrefix+"users/{id}/grants/{ws}", a.revokeGrant)

	h("GET "+apiPrefix+"tokens", a.listTokens)
	h("POST "+apiPrefix+"tokens", a.createToken)
	h("DELETE "+apiPrefix+"tokens/{id}", a.revokeToken)

	h("GET "+apiPrefix+"settings", a.getSettings)
	h("PUT "+apiPrefix+"settings", a.putSettings)
	h("GET "+apiPrefix+"server", a.serverInfo)
}

func (a *API) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, wire.Health{Status: "ok"})
}

func (a *API) version(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, wire.Version{Server: version.Version, API: version.API, MinCLI: version.MinCLI, TLS: a.TLS})
}

func (a *API) ping(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	pg := wire.Ping{
		Status:     "ok",
		User:       p.User.Name,
		Role:       p.User.Role,
		ReadOnly:   p.ReadOnly(),
		RunOnly:    p.RunOnly(),
		ServerTime: time.Now().UTC(),
		Version:    version.Version,
	}
	if p.Token != nil {
		pg.TokenLabel = p.Label()
	}
	writeJSON(w, http.StatusOK, pg)
}

// ---- settings and server info ----

const (
	settingIdle      = "ui_idle_timeout"
	settingClipboard = "clipboard_clear"

	minIdle, maxIdle           = time.Minute, 24 * time.Hour
	minClipboard, maxClipboard = time.Second, 10 * time.Minute
	defaultClipboard           = 20 * time.Second
)

func fmtDur(d time.Duration) string { return config.Duration(d).String() }

func (a *API) currentSettings() (wire.Settings, error) {
	s := wire.Settings{UIIdleTimeout: fmtDur(a.Sessions.IdleTimeout()), ClipboardClear: fmtDur(defaultClipboard)}
	v, ok, err := a.Store.GetSetting(settingClipboard)
	if err != nil {
		return s, err
	}
	if ok {
		if d, perr := config.ParseDuration(v); perr == nil && d > 0 {
			s.ClipboardClear = fmtDur(d.D())
		}
	}
	return s, nil
}

func (a *API) getSettings(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if !a.requireAdmin(w, r, p, "") {
		return
	}
	s, err := a.currentSettings()
	if err != nil {
		a.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

// parseBounded parses a duration and checks min <= d <= max.
func parseBounded(field, raw string, min, max time.Duration) (time.Duration, error) {
	d, err := config.ParseDuration(raw)
	if err != nil {
		return 0, errBad("%s: %v", field, err)
	}
	if d.D() < min || d.D() > max {
		return 0, errBad("%s must be between %s and %s", field, fmtDur(min), fmtDur(max))
	}
	return d.D(), nil
}

func (a *API) putSettings(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	const action = "settings"
	if !a.requireAdmin(w, r, p, action) {
		return
	}
	var in wire.Settings
	if err := decodeJSON(w, r, &in, maxJSONBody); err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	// An empty field keeps the current value.
	var idle, clip time.Duration
	var err error
	if in.UIIdleTimeout != "" {
		if idle, err = parseBounded(settingIdle, in.UIIdleTimeout, minIdle, maxIdle); err != nil {
			a.failed(w, r, p, action, "", "", err)
			return
		}
	}
	if in.ClipboardClear != "" {
		if clip, err = parseBounded(settingClipboard, in.ClipboardClear, minClipboard, maxClipboard); err != nil {
			a.failed(w, r, p, action, "", "", err)
			return
		}
	}
	if idle > 0 {
		if err := a.Store.SetSetting(settingIdle, fmtDur(idle)); err != nil {
			a.failed(w, r, p, action, "", "", err)
			return
		}
		a.Sessions.SetIdleTimeout(idle)
	}
	if clip > 0 {
		if err := a.Store.SetSetting(settingClipboard, fmtDur(clip)); err != nil {
			a.failed(w, r, p, action, "", "", err)
			return
		}
	}
	cur, err := a.currentSettings()
	if err != nil {
		a.failed(w, r, p, action, "", "", err)
		return
	}
	a.ok(r, p, action, "", "", "ui_idle_timeout="+cur.UIIdleTimeout+" clipboard_clear="+cur.ClipboardClear)
	writeJSON(w, http.StatusOK, cur)
}

func (a *API) serverInfo(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if !a.requireAdmin(w, r, p, "") {
		return
	}
	cidrs := append([]string{}, a.Cfg.Listen.AllowedCIDRs...)
	writeJSON(w, http.StatusOK, wire.ServerInfo{
		Version:       version.Version,
		Address:       a.Cfg.Addr(),
		TLS:           a.TLS,
		AllowedCIDRs:  cidrs,
		UnlockMode:    a.Cfg.Unlock.Mode,
		DataDir:       a.Cfg.Storage.DataDir,
		MCPEnabled:    a.Cfg.MCP.Enabled,
		MCPAllowRun:   a.Cfg.MCP.AllowRun,
		RetentionDays: a.Cfg.Audit.RetentionDays,
	})
}

// ---- auth ----

func (a *API) sessionInfoFor(u *store.User, sess *auth.Session) wire.SessionInfo {
	return wire.SessionInfo{
		User:        toWireUser(*u),
		CSRFToken:   sess.CSRF,
		IdleTimeout: fmtDur(a.Sessions.IdleTimeout()),
	}
}

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	var in wire.Login
	if err := decodeJSON(w, r, &in, maxJSONBody); err != nil {
		a.writeErr(w, err)
		return
	}
	sess, u, err := a.Auth.Login(r, in.Username, in.Password)
	if err != nil {
		status, _, _ := mapStoreError(err)
		detail := "invalid credentials"
		if status == http.StatusTooManyRequests {
			detail = "rate_limited"
		}
		a.Audit.RecordAnon(r, a.loginAuditName(in.Username), "login", audit.ResultDenied, detail)
		if status == http.StatusUnauthorized {
			// Same message for unknown user, wrong password and no password set.
			writeError(w, status, wire.CodeUnauthorized, "invalid username or password")
			return
		}
		a.writeErr(w, err)
		return
	}
	http.SetCookie(w, auth.NewCookie(sess, a.TLS))
	a.Audit.Record(r, &auth.Principal{User: *u, SessionID: sess.ID}, "login", "", "", audit.ResultOK, "")
	writeJSON(w, http.StatusOK, a.sessionInfoFor(u, sess))
}

func (a *API) logout(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if p.SessionID == "" {
		a.deny(w, r, p, "logout", "", "", "logout applies to web sessions only")
		return
	}
	a.Sessions.Delete(p.SessionID)
	http.SetCookie(w, auth.ClearCookie(a.TLS))
	a.ok(r, p, "logout", "", "", "")
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) sessionInfo(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if p.SessionID == "" {
		a.deny(w, r, p, "", "", "", "no web session: this call needs the session cookie")
		return
	}
	sess, ok := a.Sessions.Get(p.SessionID)
	if !ok {
		a.writeErr(w, auth.ErrUnauthenticated)
		return
	}
	u := p.User
	writeJSON(w, http.StatusOK, a.sessionInfoFor(&u, sess))
}
