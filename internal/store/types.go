package store

import (
	"errors"
	"time"
)

// Sentinel errors. ErrInvalid is wrapped with a human-readable message.
var (
	ErrNotFound     = errors.New("not found")
	ErrExists       = errors.New("already exists")
	ErrNotEmpty     = errors.New("workspace is not empty")
	ErrInvalid      = errors.New("invalid")
	ErrBadMasterKey = errors.New("wrong master key")
	ErrLocked       = errors.New("store is locked")
)

// DefaultWorkspace always exists and cannot be deleted.
const DefaultWorkspace = "default"

// Limits from SPEC section 3.
const (
	MaxValueBytes  = 1 << 20
	MaxTags        = 20
	MaxDescription = 500
	MaxVersions    = 10
)

// Item types.
const (
	TypeSecret = "secret"
	TypeNote   = "note"
)

// User roles and grant levels.
const (
	RoleAdmin       = "admin"
	RoleUser        = "user"
	GrantRead       = "read"
	GrantReadWrite  = "read-write"
	dumpFormat      = 1
	defaultAuditMax = 1000
)

// Workspace is a named collection of items.
type Workspace struct {
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	ItemCount int       `json:"item_count"`
}

// Item is one key-value record (a secret or a note).
type Item struct {
	Key         string     `json:"key"`
	Value       string     `json:"value"`
	Type        string     `json:"type"` // "secret" | "note"
	Sensitive   bool       `json:"sensitive"`
	Tags        []string   `json:"tags"`
	Description string     `json:"description"`
	ExpiresAt   *time.Time `json:"expires_at"`
	Version     int        `json:"version"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	UpdatedBy   string     `json:"updated_by"`
}

// Expired reports whether the item's expiry date has passed at time now.
func (i Item) Expired(now time.Time) bool {
	return i.ExpiresAt != nil && now.After(*i.ExpiresAt)
}

// Query filters items in one workspace. Tags are ANDed, Type is an exact match,
// Search is a case-insensitive substring of key, any tag or description (never value).
type Query struct {
	Tags   []string
	Type   string
	Search string
}

// User is a person or agent account. Role is "admin" or "user"; grant values
// are "read" or "read-write".
type User struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Role         string            `json:"role"`
	PasswordHash string            `json:"password_hash,omitempty"`
	Grants       map[string]string `json:"grants,omitempty"`
	CreatedAt    time.Time         `json:"created_at"`
}

// Token is an API token. Only its hash is stored.
type Token struct {
	ID         string     `json:"id"`
	UserID     string     `json:"user_id"`
	Hash       string     `json:"hash"`
	Label      string     `json:"label,omitempty"`
	Workspaces []string   `json:"workspaces,omitempty"`
	ReadOnly   bool       `json:"read_only,omitempty"`
	RunOnly    bool       `json:"run_only,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

// AuditEvent is one audit log entry. It never contains secret values.
type AuditEvent struct {
	ID         string    `json:"id"`
	Time       time.Time `json:"time"`
	User       string    `json:"user,omitempty"`
	TokenID    string    `json:"token_id,omitempty"`
	TokenLabel string    `json:"token_label,omitempty"`
	IP         string    `json:"ip,omitempty"`
	Workspace  string    `json:"workspace,omitempty"`
	Key        string    `json:"key,omitempty"`
	Action     string    `json:"action"`
	Result     string    `json:"result,omitempty"`
	Detail     string    `json:"detail,omitempty"`
}

// AuditFilter selects audit events. Zero values mean "no filter". Token matches
// TokenID or TokenLabel. Action is an exact match, or a prefix match when it ends
// in "*" (for example "mcp.*"). Result is "ok", "denied" or "error". Results are
// newest first; Limit 0 means 1000.
type AuditFilter struct {
	Since, Until time.Time
	User         string
	Token        string
	Workspace    string
	Key          string
	Action       string
	Result       string
	Limit        int
}

// Dump is a complete decrypted copy of the store, for encrypted backups.
// Items maps workspace -> items including history, oldest version first per key.
type Dump struct {
	Format     int               `json:"format"`
	CreatedAt  time.Time         `json:"created_at"`
	Workspaces []Workspace       `json:"workspaces"`
	Items      map[string][]Item `json:"items"`
	Users      []User            `json:"users"`
	Tokens     []Token           `json:"tokens"`
	Settings   map[string]string `json:"settings"`
	Audit      []AuditEvent      `json:"audit"`
}
