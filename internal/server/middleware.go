package server

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/kernelv5/envpin/internal/version"
	"github.com/kernelv5/envpin/internal/wire"
)

// statusWriter records the status code and whether the response has started.
type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusWriter) WriteHeader(code int) {
	if !w.wrote {
		w.status, w.wrote = code, true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if !w.wrote {
		w.status, w.wrote = http.StatusOK, true
	}
	return w.ResponseWriter.Write(p)
}

// Flush supports streaming responses (MCP).
func (w *statusWriter) Flush() {
	if !w.wrote {
		w.status, w.wrote = http.StatusOK, true
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack is passed through when the underlying writer supports it.
func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("hijacking not supported")
	}
	return h.Hijack()
}

// Unwrap lets http.ResponseController reach the real writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// chain wraps the application handler. Order, outermost first:
// panic recovery + access log, security headers, CIDR filter (before any auth), body cap.
func (s *Server) chain(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		start := time.Now()
		w := &statusWriter{ResponseWriter: rw}
		setSecurityHeaders(w.Header(), r.URL.Path, s.opts.TLS)
		defer func() {
			rec := recover()
			if rec != nil {
				if rec == http.ErrAbortHandler {
					s.logRequest(r, w.status, time.Since(start))
					panic(rec)
				}
				// Only the panic's type is logged: its value could carry request data.
				fmt.Fprintf(s.log, "%s panic in handler (%T) for %s %s\n%s", nowStamp(), rec, r.Method, r.URL.EscapedPath(), debug.Stack())
				if !w.wrote {
					WriteError(w, http.StatusInternalServerError, wire.CodeInternal, "internal server error")
				}
			}
			s.logRequest(r, w.status, time.Since(start))
		}()

		if !allowedPeer(r.RemoteAddr, s.opts.AllowedCIDRs) {
			WriteError(w, http.StatusForbidden, wire.CodeForbidden, "client address not allowed")
			return
		}
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, MaxBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

func nowStamp() string { return time.Now().UTC().Format(time.RFC3339) }

// logRequest writes one access-log line: time, client IP, method, URL path only
// (never the query string, headers or body), status, duration.
func (s *Server) logRequest(r *http.Request, status int, d time.Duration) {
	if status == 0 {
		status = http.StatusOK
	}
	fmt.Fprintf(s.log, "%s %s %s %s %d %s\n", nowStamp(), peerHost(r.RemoteAddr), r.Method, r.URL.EscapedPath(), status, d.Round(time.Microsecond))
}

func peerHost(remote string) string {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	return host
}

// allowedPeer applies allowed_cidrs. Empty list = everyone; loopback peers (the
// machine itself) are always allowed; an unparseable peer is denied.
func allowedPeer(remote string, cidrs []*net.IPNet) bool {
	if len(cidrs) == 0 {
		return true
	}
	host := peerHost(remote)
	if i := strings.IndexByte(host, '%'); i >= 0 { // IPv6 zone
		host = host[:i]
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	for _, n := range cidrs {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// setSecurityHeaders sets the headers every response carries (SPEC 7, 11).
func setSecurityHeaders(h http.Header, path string, tls bool) {
	h.Set(wire.VersionHeader, version.Version)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", ContentSecurityPolicy)
	if strings.HasPrefix(path, "/api/") || path == "/mcp" || strings.HasPrefix(path, "/mcp/") {
		h.Set("Cache-Control", "no-store")
	}
	if tls {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
}
