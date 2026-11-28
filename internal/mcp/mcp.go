// Package mcp implements the MCP endpoint at /mcp (SPEC 8): the Model Context
// Protocol over the Streamable HTTP transport, reduced to what a tools-only
// server needs.
//
// Every POST carries one JSON-RPC 2.0 message and is answered with a single
// application/json response (no SSE, no sessions). Notifications get 202.
// Batches, GET and DELETE are refused. Authentication is a Bearer token on every
// request; the Origin header, when present, must match the request Host
// (DNS-rebinding protection).
//
// Tools never put a secret value into an error message, a log line or the audit
// log. Values leave this package only through get_secret and read_note, which
// run-only tokens can never use.
package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/kernelv5/envpin/internal/audit"
	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/version"
	"github.com/kernelv5/envpin/internal/wire"
)

// Deps is everything the endpoint needs from the running server (a subset of api.Deps).
type Deps struct {
	Cfg   *config.Server
	Store *store.Store
	Auth  *auth.Authenticator
	Audit *audit.Recorder
	// ErrLog receives internal error details (never values). Optional: when nil,
	// the audit recorder's error log is used.
	ErrLog io.Writer
}

// JSON-RPC 2.0 error codes.
const (
	codeParse          = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternal       = -32603
	codeUnauthorized   = -32001 // implementation-defined: missing/invalid token
	codeRateLimited    = -32002 // implementation-defined: too many failed attempts
)

// maxRequestBody bounds one JSON-RPC message.
const maxRequestBody = 1 << 20

// Protocol versions this server speaks, newest first.
var supportedVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

const instructions = "envpin gives you access to secrets without showing them to you. " +
	"Prefer run_with_secrets: it runs a command with the workspace's secrets injected as environment " +
	"variables and returns only the output, with secret values replaced by [REDACTED:KEY]. " +
	"Use list_items to see which keys exist. Never print, echo or export secret values."

type server struct {
	cfg    *config.Server
	st     *store.Store
	auth   *auth.Authenticator
	rec    *audit.Recorder
	errLog io.Writer
	logMu  sync.Mutex
	now    func() time.Time
}

// New returns the handler for /mcp.
func New(d Deps) http.Handler {
	s := &server{cfg: d.Cfg, st: d.Store, auth: d.Auth, rec: d.Audit, errLog: d.ErrLog, now: time.Now}
	if s.cfg == nil {
		def := config.DefaultServer()
		s.cfg = &def
	}
	return http.HandlerFunc(s.serveHTTP)
}

// logf writes an internal diagnostic line. It must never be given values.
func (s *server) logf(format string, args ...any) {
	if s.errLog != nil {
		s.logMu.Lock()
		defer s.logMu.Unlock()
		fmt.Fprintf(s.errLog, "%s mcp: "+format+"\n", append([]any{time.Now().UTC().Format(time.RFC3339)}, args...)...)
		return
	}
	s.rec.Logf("mcp: "+format, args...)
}

// rpcRequest is one incoming JSON-RPC message (request, notification or response).
type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return e.Message }

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func (s *server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set(wire.VersionHeader, version.Version)
	h.Set("Cache-Control", "no-store")

	defer func() {
		if rec := recover(); rec != nil {
			s.logf("panic while handling a request (%T)", rec)
			writeRPC(w, http.StatusInternalServerError, nil, nil, &rpcError{codeInternal, "internal error"})
		}
	}()

	if r.Method != http.MethodPost {
		h.Set("Allow", http.MethodPost)
		writeRPC(w, http.StatusMethodNotAllowed, nil, nil, &rpcError{codeInvalidRequest, "method not allowed: use POST"})
		return
	}
	if !originAllowed(r) {
		writeRPC(w, http.StatusForbidden, nil, nil, &rpcError{codeInvalidRequest, "origin not allowed"})
		return
	}

	p, err := s.auth.AuthenticateToken(r)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrRateLimited):
			h.Set("Retry-After", "60")
			writeRPC(w, http.StatusTooManyRequests, nil, nil, &rpcError{codeRateLimited, auth.ErrRateLimited.Error()})
		case errors.Is(err, auth.ErrUnauthenticated):
			h.Set("WWW-Authenticate", `Bearer realm="envpin"`)
			writeRPC(w, http.StatusUnauthorized, nil, nil, &rpcError{codeUnauthorized, "missing, invalid, expired or revoked Bearer token"})
		default:
			s.logf("authentication failed: %v", err)
			writeRPC(w, http.StatusInternalServerError, nil, nil, &rpcError{codeInternal, "internal error"})
		}
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeRPC(w, http.StatusRequestEntityTooLarge, nil, nil, &rpcError{codeInvalidRequest, "request too large"})
			return
		}
		writeRPC(w, http.StatusBadRequest, nil, nil, &rpcError{codeParse, "cannot read request body"})
		return
	}
	body = bytes.TrimSpace(body)
	if len(body) > 0 && body[0] == '[' {
		writeRPC(w, http.StatusBadRequest, nil, nil, &rpcError{codeInvalidRequest, "JSON-RPC batches are not supported: send one message per request"})
		return
	}
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		var ute *json.UnmarshalTypeError
		if errors.As(err, &ute) {
			writeRPC(w, http.StatusBadRequest, nil, nil, &rpcError{codeInvalidRequest, "invalid request"})
			return
		}
		writeRPC(w, http.StatusBadRequest, nil, nil, &rpcError{codeParse, "parse error: body is not valid JSON"})
		return
	}
	if req.JSONRPC != "2.0" {
		writeRPC(w, http.StatusBadRequest, nil, nil, &rpcError{codeInvalidRequest, `invalid request: "jsonrpc" must be "2.0"`})
		return
	}
	hasID := len(req.ID) > 0
	if hasID && !validID(req.ID) {
		writeRPC(w, http.StatusBadRequest, nil, nil, &rpcError{codeInvalidRequest, "invalid request: id must be a string or a number"})
		return
	}
	if req.Method == "" {
		// A response sent by the client (we never send requests): accept and ignore.
		if len(req.Result) > 0 || len(req.Error) > 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeRPC(w, http.StatusBadRequest, nil, nil, &rpcError{codeInvalidRequest, "invalid request: method is required"})
		return
	}
	if !hasID { // notification
		w.WriteHeader(http.StatusAccepted)
		return
	}

	result, rerr := s.dispatch(r, p, &req)
	writeRPC(w, http.StatusOK, req.ID, result, rerr)
}

func validID(id json.RawMessage) bool {
	t := bytes.TrimSpace(id)
	if len(t) == 0 {
		return false
	}
	return t[0] == '"' || t[0] == '-' || (t[0] >= '0' && t[0] <= '9')
}

func (s *server) dispatch(r *http.Request, p *auth.Principal, req *rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		return s.initialize(req.Params)
	case "ping":
		return struct{}{}, nil
	case "tools/list":
		return map[string]any{"tools": toolDefs()}, nil
	case "tools/call":
		return s.callTool(r, p, req.Params)
	}
	return nil, &rpcError{codeMethodNotFound, "method not found: " + clipStr(req.Method, 64)}
}

func (s *server) initialize(params json.RawMessage) (any, *rpcError) {
	var in struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := decodeParams(params, &in); err != nil || in.ProtocolVersion == "" {
		return nil, &rpcError{codeInvalidParams, "invalid params: protocolVersion is required"}
	}
	ver := supportedVersions[0]
	for _, v := range supportedVersions {
		if v == in.ProtocolVersion {
			ver = v
		}
	}
	return map[string]any{
		"protocolVersion": ver,
		"capabilities":    map[string]any{"tools": map[string]any{}},
		"serverInfo":      map[string]any{"name": "envpin", "version": version.Version},
		"instructions":    instructions,
	}, nil
}

// decodeParams decodes a params object; absent params decode as an empty object.
func decodeParams(raw json.RawMessage, v any) error {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || string(t) == "null" {
		t = []byte("{}")
	}
	if t[0] != '{' {
		return errors.New("params must be an object")
	}
	return json.Unmarshal(t, v)
}

func writeRPC(w http.ResponseWriter, status int, id json.RawMessage, result any, rerr *rpcError) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	resp := rpcResponse{JSONRPC: "2.0", ID: id}
	if rerr != nil {
		resp.Error = rerr
	} else {
		if result == nil {
			result = struct{}{}
		}
		resp.Result = result
	}
	buf, err := json.Marshal(resp)
	if err != nil {
		status = http.StatusInternalServerError
		buf = []byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32603,"message":"internal error"}}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(buf)
}

// originAllowed implements the DNS-rebinding check required by the MCP transport
// spec: a request without Origin (any non-browser client) passes; with Origin, its
// host must be the host the request was sent to.
func originAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	return hostsEqual(u.Host, r.Host)
}

func hostsEqual(a, b string) bool {
	norm := func(h string) string {
		h = strings.ToLower(h)
		h = strings.TrimSuffix(h, ":80")
		return strings.TrimSuffix(h, ":443")
	}
	return norm(a) == norm(b)
}

func clipStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
