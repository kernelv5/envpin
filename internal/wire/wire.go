// Package wire defines the JSON request and response bodies of the REST API (/api/v1).
// It is shared by the server (internal/api, internal/mcp) and the Go client (internal/client).
package wire

import "time"

// Error codes and their HTTP statuses (SPEC 7).
const (
	CodeBadRequest       = "bad_request"        // 400
	CodeUnauthorized     = "unauthorized"       // 401
	CodeForbidden        = "forbidden"          // 403
	CodeNotFound         = "not_found"          // 404
	CodeMethodNotAllowed = "method_not_allowed" // 405
	CodeConflict         = "conflict"           // 409
	CodeTooLarge         = "too_large"          // 413
	CodeRateLimited      = "rate_limited"       // 429
	CodeInternal         = "internal"           // 500
)

// VersionHeader is set on every response.
const VersionHeader = "X-Envpin-Version"

// ErrorBody is {"error":{"code":"forbidden","message":"..."}}. Messages never contain values.
type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Health is GET /api/v1/health.
type Health struct {
	Status string `json:"status"` // "ok"
}

// Version is GET /api/v1/version.
type Version struct {
	Server string `json:"server"`
	API    string `json:"api"`
	MinCLI string `json:"min_cli"`
	TLS    bool   `json:"tls"`
}

// Ping is GET /api/v1/ping.
type Ping struct {
	Status     string    `json:"status"` // "ok"
	User       string    `json:"user"`
	Role       string    `json:"role"`
	TokenLabel string    `json:"token_label,omitempty"`
	ReadOnly   bool      `json:"read_only,omitempty"`
	RunOnly    bool      `json:"run_only,omitempty"`
	ServerTime time.Time `json:"server_time"`
	Version    string    `json:"version"`
}

// Workspace is one entry of GET /api/v1/workspaces.
type Workspace struct {
	Name      string    `json:"name"`
	ItemCount int       `json:"item_count"`
	Access    string    `json:"access"` // "read", "read-write" or "run" (effective for this caller)
	CreatedAt time.Time `json:"created_at"`
}

type WorkspaceList struct {
	Workspaces []Workspace `json:"workspaces"`
}

// CreateWorkspace is POST /api/v1/workspaces.
type CreateWorkspace struct {
	Name string `json:"name"`
}

// Item is the document-style item format (SPEC 5).
// Value is omitted only in metadata listings (MCP list_items); the REST API always sends it
// (masked when ?mask=true).
type Item struct {
	Key         string     `json:"key"`
	Value       string     `json:"value"`
	Type        string     `json:"type"`
	Sensitive   bool       `json:"sensitive"`
	Tags        []string   `json:"tags"`
	Description string     `json:"description,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at"`
	Expired     bool       `json:"expired,omitempty"`
	Masked      bool       `json:"masked,omitempty"`
	Version     int        `json:"version"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	UpdatedBy   string     `json:"updated_by,omitempty"`
}

// ItemList is GET /api/v1/workspaces/{ws}/items.
type ItemList struct {
	Workspace string `json:"workspace"`
	Count     int    `json:"count"`
	Items     []Item `json:"items"`
}

// PutItem is the body of PUT /api/v1/workspaces/{ws}/items/{key}.
// Sensitive defaults to true when omitted; Type defaults to "secret".
type PutItem struct {
	Value       string     `json:"value"`
	Type        string     `json:"type,omitempty"`
	Sensitive   *bool      `json:"sensitive,omitempty"`
	Tags        []string   `json:"tags,omitempty"`
	Description string     `json:"description,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
}

// Versions is GET .../items/{key}/versions (newest first).
type Versions struct {
	Workspace string `json:"workspace"`
	Key       string `json:"key"`
	Versions  []Item `json:"versions"`
}

// Rollback is POST .../items/{key}/rollback.
type Rollback struct {
	Version int `json:"version"`
}

// EnvRequest is POST /api/v1/env. Purpose "run" is the only value path for run-only
// tokens; the values go into a child process environment, never to a display.
type EnvRequest struct {
	Workspace string   `json:"workspace"`
	Tags      []string `json:"tags,omitempty"`
	Shell     string   `json:"shell"`             // "bash" | "zsh" | "powershell" | "json"
	Purpose   string   `json:"purpose,omitempty"` // "load" (default) | "run"
}

// EnvVar is one exported secret in a JSON-shell env response.
type EnvVar struct {
	Key       string `json:"key"`
	Value     string `json:"value"`
	Sensitive bool   `json:"sensitive"`
}

// EnvResponse is the reply to POST /api/v1/env.
type EnvResponse struct {
	Workspace string   `json:"workspace"`
	Count     int      `json:"count"`
	Keys      []string `json:"keys"`
	Skipped   []string `json:"skipped,omitempty"` // expired keys, skipped with a warning
	Script    string   `json:"script,omitempty"`  // shell code for bash/zsh/powershell
	Vars      []EnvVar `json:"vars,omitempty"`    // for shell "json"
}

// User is a user as returned by /api/v1/users. Password hashes are never returned.
type User struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Role        string            `json:"role"`
	Grants      map[string]string `json:"grants"`
	HasPassword bool              `json:"has_password"`
	CreatedAt   time.Time         `json:"created_at"`
}

type UserList struct {
	Users []User `json:"users"`
}

// CreateUser is POST /api/v1/users. Password is optional (token-only users, e.g. agents).
type CreateUser struct {
	Name     string `json:"name"`
	Password string `json:"password,omitempty"`
	Role     string `json:"role,omitempty"` // "user" (default) or "admin"
}

// SetPassword is POST /api/v1/users/{id}/password (admin reset).
type SetPassword struct {
	Password string `json:"password"`
}

// Grant is POST /api/v1/users/{id}/grants. Access: "read" | "read-write".
type Grant struct {
	Workspace string `json:"workspace"`
	Access    string `json:"access"`
}

// Token is token metadata. The plain token is only in CreatedToken.
type Token struct {
	ID         string     `json:"id"`
	UserID     string     `json:"user_id"`
	User       string     `json:"user"`
	Label      string     `json:"label"`
	Workspaces []string   `json:"workspaces"`
	ReadOnly   bool       `json:"read_only"`
	RunOnly    bool       `json:"run_only"`
	ExpiresAt  *time.Time `json:"expires_at"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

type TokenList struct {
	Tokens []Token `json:"tokens"`
}

// CreateToken is POST /api/v1/tokens. TTL is a Go duration ("24h"); empty = server default
// (session.default_token_ttl), "0" = no expiry. User defaults to the caller.
type CreateToken struct {
	User       string   `json:"user,omitempty"` // name or ID
	Workspaces []string `json:"workspaces,omitempty"`
	ReadOnly   bool     `json:"read_only,omitempty"`
	RunOnly    bool     `json:"run_only,omitempty"`
	TTL        string   `json:"ttl,omitempty"`
	Label      string   `json:"label,omitempty"`
}

// CreatedToken is the reply to POST /api/v1/tokens: the only time the plain token is shown.
type CreatedToken struct {
	Token
	Plain string `json:"token"`
}

// Login is POST /api/v1/auth/login (web UI).
type Login struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// SessionInfo is the reply to login and GET /api/v1/auth/session.
type SessionInfo struct {
	User        User   `json:"user"`
	CSRFToken   string `json:"csrf_token"`
	IdleTimeout string `json:"idle_timeout"`
}

// Settings is GET/PUT /api/v1/settings (admin).
type Settings struct {
	UIIdleTimeout  string `json:"ui_idle_timeout"`
	ClipboardClear string `json:"clipboard_clear"`
}

// ServerInfo is GET /api/v1/server (admin): read-only info for the web UI settings page.
type ServerInfo struct {
	Version       string   `json:"version"`
	Address       string   `json:"address"`
	TLS           bool     `json:"tls"`
	AllowedCIDRs  []string `json:"allowed_cidrs"`
	UnlockMode    string   `json:"unlock_mode"`
	DataDir       string   `json:"data_dir"`
	MCPEnabled    bool     `json:"mcp_enabled"`
	MCPAllowRun   bool     `json:"mcp_allow_run"`
	RetentionDays int      `json:"audit_retention_days"`
}

// ImportResult is the reply to POST /api/v1/workspaces/{ws}/import.
type ImportResult struct {
	Workspace string   `json:"workspace"`
	Imported  []string `json:"imported"`
	Updated   []string `json:"updated"`
	Skipped   []string `json:"skipped"`
	// Unchanged lists keys that exist already with the same value and metadata
	// (--overwrite stores no new version for them).
	Unchanged []string `json:"unchanged,omitempty"`
	// Warnings explain entries that were left out (key and reason, never values).
	Warnings []string `json:"warnings,omitempty"`
}

// AuditEvent is one entry of GET /api/v1/audit. Never contains values.
type AuditEvent struct {
	ID         string    `json:"id"`
	Time       time.Time `json:"time"`
	User       string    `json:"user"`
	TokenID    string    `json:"token_id,omitempty"`
	TokenLabel string    `json:"token_label,omitempty"`
	IP         string    `json:"ip"`
	Workspace  string    `json:"workspace,omitempty"`
	Key        string    `json:"key,omitempty"`
	Action     string    `json:"action"`
	Result     string    `json:"result"` // "ok" | "denied" | "error"
	Detail     string    `json:"detail,omitempty"`
}

type AuditList struct {
	Count  int          `json:"count"`
	Events []AuditEvent `json:"events"`
}

// Backup is POST /api/v1/backup: returns an encrypted file (application/octet-stream).
type Backup struct {
	Passphrase string `json:"passphrase"`
}
