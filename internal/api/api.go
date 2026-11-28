// Package api implements the REST API under /api/v1 (SPEC 7).
//
// Later tasks add routes from their own files in this package: call
// registerRoutes from init() and use the helpers defined here (authenticate,
// withAuth, writeJSON, writeError, mapStoreError, workspaceVisible, requireAccess,
// and the audit recorder a.Audit).
package api

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kernelv5/envpin/internal/audit"
	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/wire"
)

// Deps is everything the handlers need from the running server.
type Deps struct {
	Cfg      *config.Server
	Store    *store.Store
	Auth     *auth.Authenticator
	Sessions *auth.Sessions
	Audit    *audit.Recorder
	TLS      bool
	// ErrLog receives internal error details (never values). Optional: when nil,
	// the audit recorder's error log is used.
	ErrLog io.Writer
}

// API holds the shared state of all handlers.
type API struct {
	Cfg      *config.Server
	Store    *store.Store
	Auth     *auth.Authenticator
	Sessions *auth.Sessions
	Audit    *audit.Recorder
	TLS      bool

	errLog io.Writer
	logMu  sync.Mutex
	userMu sync.Mutex // serialises read-modify-write of users (grants, passwords, last-admin checks)
}

// extraRoutes are added by other files of this package (openapi, import/export,
// backup/restore, audit query) so they never edit the core route table.
var extraRoutes []func(a *API, mux *http.ServeMux)

// registerRoutes adds a route group; call it from init().
func registerRoutes(fn func(a *API, mux *http.ServeMux)) {
	extraRoutes = append(extraRoutes, fn)
}

const apiPrefix = "/api/v1/"

// New returns the handler for every path under /api/v1/.
func New(d Deps) http.Handler {
	a := &API{Cfg: d.Cfg, Store: d.Store, Auth: d.Auth, Sessions: d.Sessions, Audit: d.Audit, TLS: d.TLS, errLog: d.ErrLog}
	if a.Cfg == nil {
		def := config.DefaultServer()
		a.Cfg = &def
	}
	mux := http.NewServeMux()
	a.routes(mux)
	for _, fn := range extraRoutes {
		fn(a, mux)
	}
	mux.HandleFunc(apiPrefix, func(w http.ResponseWriter, r *http.Request) { a.fallback(mux, w, r) })

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set(wire.VersionHeader, versionString())
		h.Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

// fallback answers unknown paths with 404 and known paths with a wrong method with 405,
// both in the standard JSON error format.
func (a *API) fallback(mux *http.ServeMux, w http.ResponseWriter, r *http.Request) {
	var allowed []string
	for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete} {
		probe := r.Clone(r.Context())
		probe.Method = m
		if _, pattern := mux.Handler(probe); pattern != "" && pattern != apiPrefix {
			allowed = append(allowed, m)
		}
	}
	if len(allowed) > 0 {
		w.Header().Set("Allow", strings.Join(allowed, ", "))
		writeError(w, http.StatusMethodNotAllowed, wire.CodeMethodNotAllowed, "method not allowed")
		return
	}
	writeError(w, http.StatusNotFound, wire.CodeNotFound, "not found")
}

// logf writes an internal diagnostic line. It must never be given values.
func (a *API) logf(format string, args ...any) {
	if a.errLog != nil {
		a.logMu.Lock()
		defer a.logMu.Unlock()
		fmt.Fprintf(a.errLog, "%s api: "+format+"\n", append([]any{time.Now().UTC().Format(time.RFC3339)}, args...)...)
		return
	}
	a.Audit.Logf("api: "+format, args...)
}

// authenticate resolves the caller. On failure it has already written the
// 401 / 403 (CSRF) / 429 response and returns ok=false.
func (a *API) authenticate(w http.ResponseWriter, r *http.Request) (*auth.Principal, bool) {
	p, err := a.Auth.Authenticate(r)
	if err != nil {
		a.writeErr(w, err)
		return nil, false
	}
	return p, true
}

// withAuth wraps a handler that needs an authenticated caller.
func (a *API) withAuth(fn func(w http.ResponseWriter, r *http.Request, p *auth.Principal)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := a.authenticate(w, r)
		if !ok {
			return
		}
		fn(w, r, p)
	}
}

// Access levels checked by requireAccess.
const (
	needSee = iota
	needRun
	needRead
	needWrite
)

// requireAccess checks that p may use workspace ws at the given level. On failure it
// audits the attempt, writes the response (404 for a workspace the caller cannot see
// or that does not exist, 403 when it is visible but not allowed) and returns false.
// An empty action skips auditing.
func (a *API) requireAccess(w http.ResponseWriter, r *http.Request, p *auth.Principal, need int, action, ws, key string) bool {
	if !p.CanSeeWorkspace(ws) {
		a.Audit.Record(r, p, action, ws, key, audit.ResultDenied, "status=404")
		a.writeErr(w, errNotFound("workspace not found"))
		return false
	}
	exists, err := a.Store.WorkspaceExists(ws)
	if err != nil {
		a.failed(w, r, p, action, ws, key, err)
		return false
	}
	if !exists {
		a.Audit.Record(r, p, action, ws, key, audit.ResultError, "status=404")
		a.writeErr(w, errNotFound("workspace not found"))
		return false
	}
	switch need {
	case needRead:
		if !p.CanRead(ws) {
			a.deny(w, r, p, action, ws, key, readDeniedMsg(p))
			return false
		}
	case needWrite:
		if !p.CanWrite(ws) {
			msg := "you have read-only access to this workspace"
			if p.ReadOnly() {
				msg = "this token is read-only"
			}
			a.deny(w, r, p, action, ws, key, msg)
			return false
		}
	case needRun:
		if !p.CanRun(ws) {
			a.deny(w, r, p, action, ws, key, "no access to this workspace")
			return false
		}
	}
	return true
}

func readDeniedMsg(p *auth.Principal) string {
	if p.RunOnly() {
		return "run-only tokens cannot read values"
	}
	return "no read access to this workspace"
}

// deny audits a refused action and answers 403.
func (a *API) deny(w http.ResponseWriter, r *http.Request, p *auth.Principal, action, ws, key, msg string) {
	if action != "" {
		a.Audit.Record(r, p, action, ws, key, audit.ResultDenied, "status=403")
	}
	writeError(w, http.StatusForbidden, wire.CodeForbidden, msg)
}

// failed audits an error result (if action is set) and writes the mapped error response.
func (a *API) failed(w http.ResponseWriter, r *http.Request, p *auth.Principal, action, ws, key string, err error) {
	status, _, _ := mapStoreError(err)
	if action != "" {
		res := audit.ResultError
		if status == http.StatusForbidden {
			res = audit.ResultDenied
		}
		a.Audit.Record(r, p, action, ws, key, res, fmt.Sprintf("status=%d", status))
	}
	a.writeErr(w, err)
}

// ok records a successful action.
func (a *API) ok(r *http.Request, p *auth.Principal, action, ws, key, detail string) {
	a.Audit.Record(r, p, action, ws, key, audit.ResultOK, detail)
}

// requireAdmin answers 403 unless the caller is an un-narrowed admin.
func (a *API) requireAdmin(w http.ResponseWriter, r *http.Request, p *auth.Principal, action string) bool {
	if p.IsAdmin() {
		return true
	}
	a.deny(w, r, p, action, "", "", "administrator access required")
	return false
}
