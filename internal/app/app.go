// Package app wires the ep server together: store, unlock, bootstrap, auth,
// listener and the three handlers (REST API, MCP, web UI).
package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/secfile"
	"github.com/kernelv5/envpin/internal/server"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/unlock"
	"github.com/kernelv5/envpin/internal/version"
	"github.com/kernelv5/envpin/internal/wire"
)

// Deps is everything a handler package needs from the running server.
type Deps struct {
	Cfg      *config.Server
	Store    *store.Store
	Auth     *auth.Authenticator
	Sessions *auth.Sessions
	TLS      bool
	Log      io.Writer // server error log (never receives values)
}

// Handler constructors. Later tasks set them from their own init() (or from the
// CLI wiring); a nil hook answers 404 not_found for its routes.
var (
	APIHandler func(*Deps) http.Handler // mounted at /api/v1/
	MCPHandler func(*Deps) http.Handler // mounted at /mcp when mcp.enabled
	WebHandler func(*Deps) http.Handler // mounted at /
)

// auditPruneEvery is how often old audit events are deleted.
const auditPruneEvery = 24 * time.Hour

func notFound() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server.WriteError(w, http.StatusNotFound, wire.CodeNotFound, "not found")
	})
}

func mount(hook func(*Deps) http.Handler, d *Deps) http.Handler {
	if hook == nil {
		return notFound()
	}
	if h := hook(d); h != nil {
		return h
	}
	return notFound()
}

// NewMux builds the root routing table.
func NewMux(d *Deps) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/api/v1/", mount(APIHandler, d))
	if d.Cfg.MCP.Enabled {
		mux.Handle("/mcp", mount(MCPHandler, d))
	} else {
		mux.Handle("/mcp", notFound()) // never fall through to the web UI
	}
	mux.Handle("/", mount(WebHandler, d))
	return mux
}

// idleTimeout is the stored "ui_idle_timeout" setting if valid, else the config value.
func idleTimeout(st *store.Store, cfg *config.Server, warn io.Writer) time.Duration {
	if v, ok, err := st.GetSetting("ui_idle_timeout"); err == nil && ok && v != "" {
		if d, perr := config.ParseDuration(v); perr == nil && d > 0 {
			return d.D()
		}
		fmt.Fprintf(warn, "warning: ignoring invalid stored ui_idle_timeout %q\n", v)
	}
	return cfg.Session.UIIdleTimeout.D()
}

func pruneAudit(st *store.Store, days int, warn io.Writer) {
	cutoff := time.Now().AddDate(0, 0, -days)
	if _, err := st.PruneAudit(cutoff); err != nil {
		fmt.Fprintf(warn, "warning: audit retention prune failed: %v\n", err)
	}
}

// Serve runs the server until ctx is cancelled. It refuses to start on a
// non-loopback address without TLS (SPEC 11).
func Serve(ctx context.Context, cfg *config.Server, stdout, stderr io.Writer, prompt unlock.Prompter) error {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	configWarnings(cfg, stderr)
	if err := secfile.MkdirAll(cfg.Storage.DataDir); err != nil {
		return fmt.Errorf("create data directory %s: %w", cfg.Storage.DataDir, err)
	}
	st, err := store.Open(unlock.DBPath(cfg))
	if err != nil {
		return err
	}
	defer st.Close()
	if err := unlock.Unlock(st, cfg, unlock.Options{Prompt: prompt, Warn: stderr}); err != nil {
		return err
	}

	sessions := auth.NewSessions(idleTimeout(st, cfg, stderr))
	d := &Deps{
		Cfg:      cfg,
		Store:    st,
		Sessions: sessions,
		Auth:     auth.NewAuthenticator(st, sessions, nil),
		TLS:      cfg.TLS.Enabled,
		Log:      stderr,
	}

	// Bind (and generate the certificate) before bootstrap, so the one-time admin
	// credentials are only printed for a server that is really going to start.
	srv, err := server.New(server.Options{
		Addr:         cfg.Addr(),
		TLS:          cfg.TLS.Enabled,
		CertFile:     cfg.TLS.CertFile,
		KeyFile:      cfg.TLS.KeyFile,
		DataDir:      cfg.Storage.DataDir,
		AllowedCIDRs: cfg.ParsedCIDRs(),
		Handler:      NewMux(d),
		Log:          stderr,
	})
	if err != nil {
		return err
	}
	defer srv.Close()

	if _, err := auth.Bootstrap(st, cfg.Storage.DataDir, stdout, isTerminal(stdout)); err != nil {
		return fmt.Errorf("first-run setup: %w", err)
	}

	pruneAudit(st, cfg.Audit.RetentionDays, stderr)
	pruneCtx, stopPrune := context.WithCancel(ctx)
	defer stopPrune()
	go func() {
		t := time.NewTicker(auditPruneEvery)
		defer t.Stop()
		for {
			select {
			case <-pruneCtx.Done():
				return
			case <-t.C:
				pruneAudit(st, cfg.Audit.RetentionDays, stderr)
			}
		}
	}()

	printBanner(stdout, cfg, srv)
	return srv.Serve(ctx)
}

// configWarnings reports settings that are accepted but probably not what was meant.
func configWarnings(cfg *config.Server, w io.Writer) {
	if !cfg.TLS.Enabled && (cfg.TLS.CertFile != "" || cfg.TLS.KeyFile != "") {
		fmt.Fprintln(w, "warning: tls.cert_file/key_file are set but tls.enabled is false: serving plain HTTP (set tls.enabled: true or --tls to use them)")
	}
}

func printBanner(w io.Writer, cfg *config.Server, srv *server.Server) {
	fmt.Fprintf(w, "ep server %s listening on %s\n", version.Version, srv.URL())
	if fp := srv.Fingerprint(); fp != "" {
		fmt.Fprintf(w, "TLS certificate SHA-256 fingerprint: %s\n", fp)
	}
	fmt.Fprintf(w, "Data directory: %s\n", cfg.Storage.DataDir)
	fmt.Fprintf(w, "Unlock mode: %s\n", cfg.Unlock.Mode)
	if cfg.MCP.Enabled {
		run := "off"
		if cfg.MCP.AllowRun {
			run = "on"
		}
		fmt.Fprintf(w, "MCP: enabled (run_with_secrets: %s)\n", run)
	} else {
		fmt.Fprintln(w, "MCP: disabled")
	}
}
