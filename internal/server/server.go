// Package server is the HTTP(S) listener of envpin: TLS (including a generated
// self-signed certificate), the allowed-CIDR filter, security headers, access
// logging and panic recovery. Routing and authentication live in the handler it wraps.
package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/kernelv5/envpin/internal/wire"
)

// MaxBodyBytes is the global request body cap (a safety net; handlers may be stricter).
const MaxBodyBytes = 64 << 20

// ContentSecurityPolicy is sent on every response.
const ContentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"connect-src 'self'; font-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// Options configures a Server.
type Options struct {
	Addr         string       // host:port; port 0 picks a free port (see Server.URL)
	TLS          bool         // serve HTTPS
	CertFile     string       // with TLS: certificate (PEM); empty + KeyFile empty = self-signed
	KeyFile      string       // with TLS: private key (PEM)
	DataDir      string       // where the self-signed certificate lives (<DataDir>/tls)
	AllowedCIDRs []*net.IPNet // empty = allow all; loopback peers are always allowed
	Handler      http.Handler // the application; nil answers 404 not_found
	Log          io.Writer    // access log; nil discards
}

// Server wraps an http.Server bound to a real listener.
type Server struct {
	opts Options
	log  *lockedWriter
	ln   net.Listener
	srv  *http.Server
	fp   string
	url  string

	closeOnce sync.Once
}

// New validates the options, prepares TLS (generating a self-signed certificate on
// first run) and binds the listener, so a bad address or a busy port fails here and
// URL() already reports the real port. Call Serve to start accepting; Close to give up.
func New(o Options) (*Server, error) {
	if o.Log == nil {
		o.Log = io.Discard
	}
	if o.Handler == nil {
		o.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			WriteError(w, http.StatusNotFound, wire.CodeNotFound, "not found")
		})
	}
	s := &Server{opts: o, log: &lockedWriter{w: o.Log}}

	var tlsCfg *tls.Config
	if o.TLS {
		host, _, _ := net.SplitHostPort(o.Addr)
		var extra []net.IP
		if ip := net.ParseIP(host); ip != nil {
			extra = append(extra, ip)
		}
		var err error
		tlsCfg, s.fp, err = loadTLS(o, extra)
		if err != nil {
			return nil, err
		}
	}

	// An IPv4 literal (e.g. 0.0.0.0) must not silently become a dual-stack listener.
	network, host, listenAddr := "tcp", "", o.Addr
	if h, port, err := net.SplitHostPort(o.Addr); err == nil {
		host = h
		if ip := net.ParseIP(h); ip != nil {
			switch {
			case ip.IsUnspecified() && ip.To4() == nil:
				// "::" means any address, both families. Go would make a tcp6
				// listener IPv6-only; an empty host gives a dual-stack one.
				network, listenAddr = "tcp", net.JoinHostPort("", port)
			case ip.To4() != nil:
				network = "tcp4"
			default:
				network = "tcp6"
			}
		}
	}
	ln, err := net.Listen(network, listenAddr)
	if err != nil {
		return nil, fmt.Errorf("cannot listen on %s: %w", o.Addr, err)
	}
	s.ln = ln
	scheme := "http"
	if o.TLS {
		scheme = "https"
	}
	shown := displayAddr(ln.Addr())
	if t, ok := ln.Addr().(*net.TCPAddr); ok && host != "" {
		shown = net.JoinHostPort(host, strconv.Itoa(t.Port)) // as configured, with the real port
	}
	s.url = scheme + "://" + shown

	s.srv = &http.Server{
		Handler:           s.chain(o.Handler),
		TLSConfig:         tlsCfg,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          log.New(s.log, "server: ", 0),
	}
	return s, nil
}

// displayAddr renders a listener address as host:port (IPv6 bracketed).
func displayAddr(a net.Addr) string {
	if t, ok := a.(*net.TCPAddr); ok {
		return net.JoinHostPort(t.IP.String(), strconv.Itoa(t.Port))
	}
	return a.String()
}

// URL is the base URL the server listens on, e.g. https://127.0.0.1:7700.
func (s *Server) URL() string { return s.url }

// Addr is the real listen address (useful when Options.Addr used port 0).
func (s *Server) Addr() net.Addr { return s.ln.Addr() }

// Fingerprint is the SHA-256 (hex) of the leaf certificate, or "" without TLS.
func (s *Server) Fingerprint() string { return s.fp }

// Handler returns the fully wrapped handler (for tests with httptest).
func (s *Server) Handler() http.Handler { return s.srv.Handler }

// Close stops the listener immediately without waiting for requests.
func (s *Server) Close() error {
	var err error
	s.closeOnce.Do(func() { err = s.srv.Close() })
	return err
}

// Serve accepts connections until ctx is cancelled, then shuts down gracefully
// (in-flight requests get 10 s). It returns nil after a clean shutdown.
func (s *Server) Serve(ctx context.Context) error {
	errc := make(chan error, 1)
	go func() {
		var err error
		if s.opts.TLS {
			err = s.srv.ServeTLS(s.ln, "", "")
		} else {
			err = s.srv.Serve(s.ln)
		}
		errc <- err
	}()
	select {
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.srv.Shutdown(sctx); err != nil {
		_ = s.srv.Close() // drop long-lived connections (e.g. streams) that did not finish
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// WriteError writes the standard JSON error body.
func WriteError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(wire.ErrorBody{Error: wire.ErrorDetail{Code: code, Message: msg}})
}

// lockedWriter serialises writes from concurrent requests.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
