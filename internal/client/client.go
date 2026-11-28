// Package client is the Go HTTP client for the envpin REST API (/api/v1).
// The CLI uses it for every server call. It never puts secret values into error strings.
package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/wire"
)

// DefaultTimeout is the per-request timeout of clients built by New.
const DefaultTimeout = 30 * time.Second

// maxBody caps how much of a response body is read into memory.
const maxBody = 512 << 20

// Client talks to one envpin server.
type Client struct {
	BaseURL string // e.g. http://127.0.0.1:7700 (no trailing slash)
	Token   string // sent as Authorization: Bearer
	HTTP    *http.Client

	mu            sync.Mutex
	serverVersion string
}

// APIError is an error reply from the server (wire.ErrorBody).
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	switch {
	case e.Message != "":
		return e.Message
	case e.Code != "":
		return e.Code
	}
	return fmt.Sprintf("server returned HTTP %d", e.Status)
}

// ConnError is a transport-level failure: the server could not be reached, or the TLS
// check failed. It never contains request paths, queries or bodies.
type ConnError struct {
	URL string // server base URL
	Err error
}

func (e *ConnError) Error() string { return fmt.Sprintf("cannot reach server at %s: %v", e.URL, e.Err) }
func (e *ConnError) Unwrap() error { return e.Err }

// PinError is returned when the server certificate does not match the pinned fingerprint.
type PinError struct{ Got, Want string }

func (e *PinError) Error() string {
	return fmt.Sprintf("server certificate fingerprint %s does not match the pinned fingerprint %s", e.Got, e.Want)
}

// IsUnreachable reports whether err means "nothing is listening / network down / timed out"
// (as opposed to a TLS or protocol problem).
func IsUnreachable(err error) bool {
	var ce *ConnError
	if !errors.As(err, &ce) {
		return false
	}
	var op *net.OpError
	if errors.As(ce.Err, &op) && op.Op == "dial" {
		return true
	}
	var ne net.Error
	return errors.As(ce.Err, &ne) && ne.Timeout()
}

// Fingerprint returns the SHA-256 of a DER certificate as lowercase hex.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// NormalizeFingerprint lowercases a fingerprint and strips ':' / spaces and an optional
// "sha256:" prefix, so pasted forms like "AB:CD:..." compare equal.
func NormalizeFingerprint(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, "sha256:")
	s = strings.NewReplacer(":", "", " ", "").Replace(s)
	return s
}

// ValidFingerprint reports whether s (already normalized) is 64 hex characters.
func ValidFingerprint(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// rootCAs overrides the system roots in tests only (nil = system roots).
var rootCAs *x509.CertPool

// tlsConfig returns the TLS config: system-root verification, or pinning when pin is set.
func tlsConfig(pin string) (*tls.Config, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: rootCAs}
	if pin == "" {
		return cfg, nil
	}
	want := NormalizeFingerprint(pin)
	if !ValidFingerprint(want) {
		return nil, errors.New("invalid tls_fingerprint: expected 64 hex characters (SHA-256)")
	}
	// The pin replaces CA verification: the connection is accepted only if the leaf
	// certificate's SHA-256 equals the pinned fingerprint.
	cfg.InsecureSkipVerify = true // #nosec G402 -- VerifyConnection below enforces the pin
	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 {
			return errors.New("server presented no certificate")
		}
		got := Fingerprint(cs.PeerCertificates[0].Raw)
		if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			return &PinError{Got: got, Want: want}
		}
		return nil
	}
	return cfg, nil
}

func newHTTP(tc *tls.Config, timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			DialContext:         (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSClientConfig:     tc,
			TLSHandshakeTimeout: 10 * time.Second,
			MaxIdleConns:        4,
			IdleConnTimeout:     30 * time.Second,
		},
		// Never follow redirects: the bearer token must only go to the configured server.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// New builds a client from the resolved client configuration.
func New(r config.Resolved) (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(r.Server), "/")
	if base == "" {
		base = config.DefaultServerURL
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid server address %q: expected http://host:port or https://host:port", base)
	}
	tc, err := tlsConfig(r.TLSFingerprint)
	if err != nil {
		return nil, err
	}
	return &Client{BaseURL: base, Token: r.Token, HTTP: newHTTP(tc, DefaultTimeout)}, nil
}

// ServerVersion is the X-Envpin-Version header of the most recent response ("" if none yet).
func (c *Client) ServerVersion() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.serverVersion
}

// seg escapes one path segment.
func seg(s string) string { return url.PathEscape(s) }

const apiPrefix = "/api/v1"

// raw performs one request and returns the status and (capped) body. Non-2xx replies become *APIError.
func (c *Client) raw(ctx context.Context, method, path string, q url.Values, body []byte, ctype string, hdr map[string]string) ([]byte, int, error) {
	u := c.BaseURL + apiPrefix + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, 0, errors.New("cannot build request")
	}
	req.Header.Set("Accept", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // drop the URL (path and query) from the message
		}
		return nil, 0, &ConnError{URL: c.BaseURL, Err: err}
	}
	defer resp.Body.Close()
	if v := resp.Header.Get(wire.VersionHeader); v != "" {
		c.mu.Lock()
		c.serverVersion = v
		c.mu.Unlock()
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, resp.StatusCode, &ConnError{URL: c.BaseURL, Err: errors.New("connection lost while reading the response")}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, resp.StatusCode, parseAPIError(resp.StatusCode, data)
	}
	return data, resp.StatusCode, nil
}

func parseAPIError(status int, data []byte) *APIError {
	var eb wire.ErrorBody
	if json.Unmarshal(data, &eb) == nil && (eb.Error.Code != "" || eb.Error.Message != "") {
		return &APIError{Status: status, Code: eb.Error.Code, Message: eb.Error.Message}
	}
	msg := http.StatusText(status)
	if status >= 300 && status < 400 {
		msg = "unexpected redirect from server (check the server address and scheme)"
	}
	return &APIError{Status: status, Message: msg}
}

// call sends in as JSON (if non-nil) and decodes a JSON reply into out (if non-nil).
func (c *Client) call(ctx context.Context, method, path string, q url.Values, in, out any) (int, error) {
	var body []byte
	ctype := ""
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, errors.New("cannot encode request")
		}
		body, ctype = b, "application/json"
	}
	data, status, err := c.raw(ctx, method, path, q, body, ctype, nil)
	if err != nil {
		return status, err
	}
	if out != nil && len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return status, errors.New("unexpected response from server (is this an ep server?)")
		}
	}
	return status, nil
}

func (c *Client) get(path string, q url.Values, out any) error {
	_, err := c.call(context.Background(), http.MethodGet, path, q, nil, out)
	return err
}

// ---- health, version, ping ----

// Health is GET /health.
func (c *Client) Health() (*wire.Health, error) {
	var out wire.Health
	if err := c.get("/health", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Version is GET /version.
func (c *Client) Version() (*wire.Version, error) { return c.VersionCtx(context.Background()) }

// VersionCtx is Version with a caller-supplied context (for short timeouts).
func (c *Client) VersionCtx(ctx context.Context) (*wire.Version, error) {
	var out wire.Version
	if _, err := c.call(ctx, http.MethodGet, "/version", nil, nil, &out); err != nil {
		return nil, err
	}
	if out.Server == "" {
		return nil, errors.New("unexpected response from server (is this an ep server?)")
	}
	return &out, nil
}

// Ping is GET /ping (checks the token).
func (c *Client) Ping() (*wire.Ping, error) {
	var out wire.Ping
	if err := c.get("/ping", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- workspaces ----

// ListWorkspaces is GET /workspaces.
func (c *Client) ListWorkspaces() (*wire.WorkspaceList, error) {
	var out wire.WorkspaceList
	if err := c.get("/workspaces", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateWorkspace is POST /workspaces (admin).
func (c *Client) CreateWorkspace(name string) (*wire.Workspace, error) {
	var out wire.Workspace
	if _, err := c.call(context.Background(), http.MethodPost, "/workspaces", nil, wire.CreateWorkspace{Name: name}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteWorkspace is DELETE /workspaces/{ws}?force=true (admin).
func (c *Client) DeleteWorkspace(name string, force bool) error {
	q := url.Values{}
	if force {
		q.Set("force", "true")
	}
	_, err := c.call(context.Background(), http.MethodDelete, "/workspaces/"+seg(name), q, nil, nil)
	return err
}

// ---- items ----

func tagValues(q url.Values, tags []string) {
	for _, t := range tags {
		q.Add("tag", t)
	}
}

// ListItems is GET /workspaces/{ws}/items (tags AND). mask=true asks for server-side masked values.
func (c *Client) ListItems(ws string, tags []string, typ, search string, mask bool) (*wire.ItemList, error) {
	q := url.Values{}
	tagValues(q, tags)
	if typ != "" {
		q.Set("type", typ)
	}
	if search != "" {
		q.Set("search", search)
	}
	if mask {
		q.Set("mask", "true")
	}
	var out wire.ItemList
	if err := c.get("/workspaces/"+seg(ws)+"/items", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetItem is GET /workspaces/{ws}/items/{key}. reveal=true is logged by the server as a reveal.
func (c *Client) GetItem(ws, key string, mask, reveal bool) (*wire.Item, error) {
	q := url.Values{}
	if mask {
		q.Set("mask", "true")
	}
	if reveal {
		q.Set("reveal", "true")
	}
	var out wire.Item
	if err := c.get("/workspaces/"+seg(ws)+"/items/"+seg(key), q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PutItem is PUT /workspaces/{ws}/items/{key}. created is true when the server answered 201.
func (c *Client) PutItem(ws, key string, body wire.PutItem) (item *wire.Item, created bool, err error) {
	var out wire.Item
	status, err := c.call(context.Background(), http.MethodPut, "/workspaces/"+seg(ws)+"/items/"+seg(key), nil, body, &out)
	if err != nil {
		return nil, false, err
	}
	return &out, status == http.StatusCreated, nil
}

// DeleteItem is DELETE /workspaces/{ws}/items/{key}.
func (c *Client) DeleteItem(ws, key string) error {
	_, err := c.call(context.Background(), http.MethodDelete, "/workspaces/"+seg(ws)+"/items/"+seg(key), nil, nil, nil)
	return err
}

// Versions is GET /workspaces/{ws}/items/{key}/versions (newest first).
func (c *Client) Versions(ws, key string, mask bool) (*wire.Versions, error) {
	q := url.Values{}
	if mask {
		q.Set("mask", "true")
	}
	var out wire.Versions
	if err := c.get("/workspaces/"+seg(ws)+"/items/"+seg(key)+"/versions", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Rollback is POST /workspaces/{ws}/items/{key}/rollback.
func (c *Client) Rollback(ws, key string, version int) (*wire.Item, error) {
	var out wire.Item
	if _, err := c.call(context.Background(), http.MethodPost, "/workspaces/"+seg(ws)+"/items/"+seg(key)+"/rollback", nil, wire.Rollback{Version: version}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Env is POST /env (load / run flow).
func (c *Client) Env(req wire.EnvRequest) (*wire.EnvResponse, error) {
	var out wire.EnvResponse
	if _, err := c.call(context.Background(), http.MethodPost, "/env", nil, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- users ----

// ListUsers is GET /users (admin).
func (c *Client) ListUsers() (*wire.UserList, error) {
	var out wire.UserList
	if err := c.get("/users", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateUser is POST /users (admin).
func (c *Client) CreateUser(req wire.CreateUser) (*wire.User, error) {
	var out wire.User
	if _, err := c.call(context.Background(), http.MethodPost, "/users", nil, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteUser is DELETE /users/{id} (id is the user ID or name).
func (c *Client) DeleteUser(id string) error {
	_, err := c.call(context.Background(), http.MethodDelete, "/users/"+seg(id), nil, nil, nil)
	return err
}

// SetPassword is POST /users/{id}/password (admin reset).
func (c *Client) SetPassword(id, password string) error {
	_, err := c.call(context.Background(), http.MethodPost, "/users/"+seg(id)+"/password", nil, wire.SetPassword{Password: password}, nil)
	return err
}

// ListGrants is GET /users/{id}/grants (workspace -> access).
func (c *Client) ListGrants(id string) (map[string]string, error) {
	out := map[string]string{}
	if err := c.get("/users/"+seg(id)+"/grants", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Grant is POST /users/{id}/grants. access is "read" or "read-write".
func (c *Client) Grant(id, workspace, access string) (*wire.User, error) {
	var out wire.User
	if _, err := c.call(context.Background(), http.MethodPost, "/users/"+seg(id)+"/grants", nil, wire.Grant{Workspace: workspace, Access: access}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Revoke is DELETE /users/{id}/grants/{ws}.
func (c *Client) Revoke(id, workspace string) (*wire.User, error) {
	var out wire.User
	if _, err := c.call(context.Background(), http.MethodDelete, "/users/"+seg(id)+"/grants/"+seg(workspace), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- tokens ----

// ListTokens is GET /tokens (admin: all; others: own).
func (c *Client) ListTokens() (*wire.TokenList, error) {
	var out wire.TokenList
	if err := c.get("/tokens", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateToken is POST /tokens. The plain token is only in the reply.
func (c *Client) CreateToken(req wire.CreateToken) (*wire.CreatedToken, error) {
	var out wire.CreatedToken
	if _, err := c.call(context.Background(), http.MethodPost, "/tokens", nil, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RevokeToken is DELETE /tokens/{id}.
func (c *Client) RevokeToken(id string) error {
	_, err := c.call(context.Background(), http.MethodDelete, "/tokens/"+seg(id), nil, nil, nil)
	return err
}

// ---- settings, server info ----

// GetSettings is GET /settings (admin).
func (c *Client) GetSettings() (*wire.Settings, error) {
	var out wire.Settings
	if err := c.get("/settings", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PutSettings is PUT /settings (admin).
func (c *Client) PutSettings(s wire.Settings) (*wire.Settings, error) {
	var out wire.Settings
	if _, err := c.call(context.Background(), http.MethodPut, "/settings", nil, s, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ServerInfo is GET /server (admin).
func (c *Client) ServerInfo() (*wire.ServerInfo, error) {
	var out wire.ServerInfo
	if err := c.get("/server", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- import / export / audit / backup / restore (server routes arrive in later tasks) ----

// Import is POST /workspaces/{ws}/import with a raw .env or JSON body. format is "env" or "json"
// ("" lets the server detect it).
func (c *Client) Import(ws string, body []byte, format string, tags []string, overwrite bool) (*wire.ImportResult, error) {
	q := url.Values{}
	if format != "" {
		q.Set("format", format)
	}
	tagValues(q, tags)
	if overwrite {
		q.Set("overwrite", "true")
	}
	ctype := "text/plain"
	if format == "json" {
		ctype = "application/json"
	}
	data, _, err := c.raw(context.Background(), http.MethodPost, "/workspaces/"+seg(ws)+"/import", q, body, ctype, nil)
	if err != nil {
		return nil, err
	}
	var out wire.ImportResult
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, errors.New("unexpected response from server (is this an ep server?)")
	}
	return &out, nil
}

// Export is GET /workspaces/{ws}/export. The returned bytes are clear text.
func (c *Client) Export(ws, format string, tags []string, typ string) ([]byte, error) {
	q := url.Values{}
	if format != "" {
		q.Set("format", format)
	}
	tagValues(q, tags)
	if typ != "" {
		q.Set("type", typ)
	}
	data, _, err := c.raw(context.Background(), http.MethodGet, "/workspaces/"+seg(ws)+"/export", q, nil, "", nil)
	return data, err
}

// AuditFilter selects audit events; zero fields are not sent.
type AuditFilter struct {
	Since, Until                        time.Time
	User, Token, Workspace, Key, Action string
	Limit                               int
}

// Audit is GET /audit (admin).
func (c *Client) Audit(f AuditFilter) (*wire.AuditList, error) {
	q := url.Values{}
	if !f.Since.IsZero() {
		q.Set("since", f.Since.UTC().Format(time.RFC3339))
	}
	if !f.Until.IsZero() {
		q.Set("until", f.Until.UTC().Format(time.RFC3339))
	}
	for k, v := range map[string]string{"user": f.User, "token": f.Token, "workspace": f.Workspace, "key": f.Key, "action": f.Action} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if f.Limit > 0 {
		q.Set("limit", strconv.Itoa(f.Limit))
	}
	var out wire.AuditList
	if err := c.get("/audit", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Backup is POST /backup: the encrypted backup file bytes.
func (c *Client) Backup(passphrase string) ([]byte, error) {
	body, err := json.Marshal(wire.Backup{Passphrase: passphrase})
	if err != nil {
		return nil, errors.New("cannot encode request")
	}
	data, _, err := c.raw(context.Background(), http.MethodPost, "/backup", nil, body, "application/json", nil)
	return data, err
}

// Restore is POST /restore with the raw backup bytes and the passphrase in X-Backup-Passphrase.
func (c *Client) Restore(data []byte, passphrase string) error {
	_, _, err := c.raw(context.Background(), http.MethodPost, "/restore", nil, data, "application/octet-stream",
		map[string]string{"X-Backup-Passphrase": passphrase})
	return err
}

// CanonicalURL normalises a server URL so different spellings of the same address compare
// equal: whitespace and a trailing "/" or "." are dropped, scheme and host are lowercased,
// IP literals are normalised (including IPv4-mapped IPv6, so [::ffff:127.0.0.1] equals
// 127.0.0.1), and the default port of the scheme is removed. Names are not resolved, so
// "localhost" and "127.0.0.1" stay different. Unparseable input is only trimmed and lowercased.
func CanonicalURL(s string) string {
	s = strings.TrimSpace(s)
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.Scheme == "" {
		return strings.TrimRight(strings.ToLower(s), "/.")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.TrimRight(strings.ToLower(u.Hostname()), ".")
	if ip := net.ParseIP(strings.SplitN(host, "%", 2)[0]); ip != nil && !strings.Contains(host, "%") {
		if v4 := ip.To4(); v4 != nil {
			host = v4.String()
		} else {
			host = ip.String()
		}
	}
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	hostport := host
	if strings.Contains(host, ":") {
		hostport = "[" + host + "]"
	}
	if port != "" {
		hostport += ":" + port
	}
	out := scheme + "://" + hostport
	if p := strings.TrimRight(u.EscapedPath(), "/"); p != "" {
		out += p
	}
	return out
}
