package app

import (
	"io"
	"net/http"

	"github.com/kernelv5/envpin/internal/api"
	"github.com/kernelv5/envpin/internal/audit"
	"github.com/kernelv5/envpin/internal/mcp"
	"github.com/kernelv5/envpin/web"
)

func logOf(d *Deps) io.Writer {
	if d.Log == nil {
		return io.Discard
	}
	return d.Log
}

func init() {
	APIHandler = func(d *Deps) http.Handler {
		log := logOf(d)
		return api.New(api.Deps{
			Cfg:      d.Cfg,
			Store:    d.Store,
			Auth:     d.Auth,
			Sessions: d.Sessions,
			Audit:    audit.New(d.Store, log),
			TLS:      d.TLS,
			ErrLog:   log,
		})
	}
	MCPHandler = func(d *Deps) http.Handler {
		log := logOf(d)
		return mcp.New(mcp.Deps{
			Cfg:    d.Cfg,
			Store:  d.Store,
			Auth:   d.Auth,
			Audit:  audit.New(d.Store, log),
			ErrLog: log,
		})
	}
	WebHandler = func(*Deps) http.Handler { return web.Handler() }
}
