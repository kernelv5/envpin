# envpin architecture

## Dev environment on this machine (Windows host)

- Repo: `C:\path\to\envpin` (WSL path `/path/to/envpin`).
- PowerShell: Go is not on PATH in new shells until refreshed. Start every PowerShell command with
  `$env:Path = [System.Environment]::GetEnvironmentVariable("Path","Machine") + ";" + [System.Environment]::GetEnvironmentVariable("Path","User")`.
  No cgo on Windows, so use plain `go test` there.
- Race tests + real Linux bash/zsh: WSL Ubuntu has Go 1.27.4, gcc, bash, zsh:
  `wsl -d Ubuntu -- bash -lc "cd /path/to/envpin && export GOCACHE=/tmp/gocache GOPATH=/tmp/gopath GOFLAGS=-buildvcs=false && go test -race ./internal/<pkg>/..."`
  Put any runtime data dirs for Linux tests under `/tmp` (not `/mnt/c`, where chmod is not honoured).
- Shells for hook tests: `powershell` (5.1), `pwsh` (7.6), WSL `bash` and `zsh`.
- Shared machine rules: several agents test at once. Name your test binary uniquely
  (e.g. `envpin-qa14.exe`), stop ONLY the process IDs you started (never kill by name,
  never kill processes you didn't start), use free random ports, and always point
  HOME/USERPROFILE/APPDATA/ENVPIN_CONFIG/ENVPIN_CLIENT_CONFIG at your own temp dir.
  Never write tokens or secrets to files inside the repo.

This document is the engineering contract between packages. SPEC.md is the product
source of truth; this file only fixes *how* the code is split so several people can
work in parallel. If the two disagree, SPEC.md wins and this file gets fixed.

## Binary and module

- Module: `github.com/kernelv5/envpin`, Go 1.27.
- One binary, `ep`. `ep server run` runs the service (and `ep server install` sets it up to start automatically); every other subcommand is the CLI.
- Direct dependencies (do not add more without Lead approval):
  `github.com/spf13/cobra` (CLI + completion), `go.etcd.io/bbolt` (storage),
  `golang.org/x/crypto` (argon2), `golang.org/x/term` (hidden input),
  `golang.org/x/sys` (Windows ACL/service), `gopkg.in/yaml.v3` (config).
- The web UI is plain HTML/CSS/JS in `web/static/`, embedded with `go:embed`.
  No build step, no npm, no third-party scripts. `go install` must produce a full binary.

## Package map

```
cmd/ep          main(): os.Exit(cli.Execute())
internal/version     Version/Commit/Date (ldflags), API="v1", MinCLI, Compatible()
internal/crypto      AES-256-GCM, Argon2id, key files, passphrase sealing, password generator   [Lead]
internal/secfile     owner-only files/dirs (0600/0700, Windows DACL)                              [Lead]
internal/unlock      keyfile/password unlock, rekey                                                [Lead]
internal/auth        tokens, password hashing, principals/permissions, rate limit, sessions, bootstrap [Lead]
internal/shellquote  safe bash/zsh/PowerShell quoting for eval'd output                            [Lead]
internal/mask        display masking rule                                                          [Lead]
internal/store       bbolt encrypted store: workspaces, items, versions, users, tokens, settings, audit, dump/restore
internal/config      server config (default<file<env<flag) and client config
internal/server      listener, TLS (incl. self-signed), loopback/TLS rule, CIDR filter, headers, logging, `ep server`
internal/wire        JSON request/response types shared by api, mcp, client
internal/api         REST handlers under /api/v1
internal/audit       Recorder (writes events), query, retention pruning
internal/mcp         MCP Streamable HTTP endpoint at /mcp
internal/redact      streaming exact-match redaction ([REDACTED:KEY])
internal/client      Go HTTP client for the API (used by the CLI)
internal/cli         cobra commands, shell hooks, masking display, run, clipboard
web/                 embedded SPA (web.Handler())
api/openapi.yaml     OpenAPI 3 document, embedded and served at /api/v1/openapi.yaml
```

## Request flow (server)

```
TCP accept -> TLS (if enabled) -> CIDR filter (before auth) -> X-Envpin-Version + security headers
  -> /api/v1/*  api.New(deps)      (auth: Bearer token or session cookie + CSRF header)
  -> /mcp       mcp.New(deps)      (auth: Bearer token only)
  -> /          web.Handler()      (static SPA, strict CSP)
```

## Key contracts

### crypto (Lead)

```go
const KeySize = 32
var ErrDecrypt error
func RandomBytes(n int) ([]byte, error)
func NewKey() ([]byte, error)
func Seal(key, plaintext, aad []byte) ([]byte, error)   // AES-256-GCM, output = version|nonce|ciphertext+tag
func Open(key, sealed, aad []byte) ([]byte, error)
type KDFParams struct{ Time, MemoryKiB uint32; Threads uint8 }
var DefaultKDF KDFParams
func DeriveKey(pass, salt []byte, p KDFParams) []byte  // Argon2id -> 32 bytes
func HashPassword(pw string) (string, error)            // PHC "$argon2id$v=19$m=..,t=..,p=..$salt$hash"
func VerifyPassword(pw, encoded string) bool             // constant time
func SealWithPassphrase(pass, plaintext []byte) ([]byte, error) // self-describing blob (backups)
func OpenWithPassphrase(pass, blob []byte) ([]byte, error)
func GeneratePassword(length int, letters, digits, symbols bool) (string, error) // 8..128, crypto/rand, unbiased
func LoadOrCreateKeyFile(path string) (key []byte, created bool, err error)
func ReadKeyFile(path string) ([]byte, error)            // raw 32 bytes, 64 hex chars, or base64 of 32 bytes
func Wipe(b []byte)
```

### store

`Open(path)` opens/creates `<data_dir>/envpin.db` (bbolt, 1 s lock timeout -> clear
"already in use" error). `Unlock(kek)` generates and wraps a random data key (DEK) on
first use, otherwise unwraps it (`ErrBadMasterKey`). Every value, description, and every
audit event is sealed with the DEK; AAD binds ciphertext to its location
(`item|ws|key|version|field`, `audit|id`). Keys and tags stay clear. `default` workspace
exists after first Open.

Errors: `ErrNotFound`, `ErrExists`, `ErrNotEmpty`, `ErrInvalid` (wrapped with a message),
`ErrBadMasterKey`, `ErrLocked`.

```go
type Workspace struct{ Name string; CreatedAt time.Time; ItemCount int }
type Item struct {
    Key, Value, Type string // Type: "secret" | "note"
    Sensitive bool
    Tags []string
    Description string
    ExpiresAt *time.Time
    Version int
    CreatedAt, UpdatedAt time.Time
    UpdatedBy string
}
func (Item) Expired(now time.Time) bool
type Query struct{ Tags []string; Type, Search string } // tags AND; search: key, tags, description (never value)
type User struct{ ID, Name, Role, PasswordHash string; Grants map[string]string; CreatedAt time.Time } // Role "admin"|"user"; grant "read"|"read-write"
type Token struct{ ID, UserID, Hash, Label string; Workspaces []string; ReadOnly, RunOnly bool; ExpiresAt *time.Time; CreatedAt time.Time; LastUsedAt *time.Time }
type AuditEvent struct{ ID string; Time time.Time; User, TokenID, TokenLabel, IP, Workspace, Key, Action, Result, Detail string }
type AuditFilter struct{ Since, Until time.Time; User, Token, Workspace, Key, Action, Result string; Limit int } // Action "mcp.*" = prefix match

func Open(path string) (*Store, error)
func (s *Store) Close() error
func (s *Store) Unlock(kek []byte) error
func (s *Store) Rekey(newKEK []byte, meta map[string][]byte) error // re-wraps DEK only, atomically with meta
func (s *Store) MetaGet(name string) ([]byte, error)            // clear-text metadata (e.g. KDF salt)
func (s *Store) MetaPut(name string, v []byte) error
// workspaces
ListWorkspaces() ([]Workspace, error); CreateWorkspace(name string) error
DeleteWorkspace(name string, force bool) error; WorkspaceExists(name string) (bool, error)
// items
GetItem(ws, key string) (*Item, error); QueryItems(ws string, q Query) ([]Item, error)
PutItem(ws string, it Item, by string) (*Item, error)       // validates, version+1, keeps last 10
DeleteItem(ws, key string) error
ItemVersions(ws, key string) ([]Item, error)                 // newest first, current included
RollbackItem(ws, key string, version int, by string) (*Item, error) // creates a new version
// users & tokens
CreateUser(User) error; GetUser(id) (*User, error); GetUserByName(name) (*User, error)
ListUsers() ([]User, error); UpdateUser(User) error; DeleteUser(id) error // also deletes tokens
CreateToken(Token) error; GetToken(id) (*Token, error); GetTokenByHash(hash) (*Token, error)
ListTokens(userID string) ([]Token, error) // "" = all; DeleteToken(id) error; TouchToken(id string, t time.Time) error
// settings (clear text, non-secret)
GetSetting(name string) (string, bool, error); SetSetting(name, value string) error
// audit (encrypted)
AppendAudit(AuditEvent) error; QueryAudit(AuditFilter) ([]AuditEvent, error); PruneAudit(before time.Time) (int, error)
// backup
Dump() (*Dump, error); ReplaceAll(*Dump) error
// validation helpers (also used by CLI/API)
func ValidWorkspaceName(string) error; func ValidateItem(Item) error
```

### auth (Lead)

```go
const TokenPrefix = "epk_"
func NewToken() (plain, hash string, err error)  // epk_ + base64url(32 random bytes); hash = hex(SHA-256)
func HashToken(plain string) string
type Principal struct{ User store.User; Token *store.Token; SessionID string }
func (p *Principal) IsAdmin() bool              // admin role AND (session OR un-narrowed token)
func (p *Principal) CanSeeWorkspace(ws string) bool
func (p *Principal) CanRead(ws string) bool
func (p *Principal) CanWrite(ws string) bool
func (p *Principal) RunOnly() bool
func (p *Principal) CanManageTokens() bool      // session or un-narrowed token
func (p *Principal) Label() string              // token label, or "web-session"
type Authenticator  // NewAuthenticator(st *store.Store, sessions *Sessions, limiter *Limiter)
func (a *Authenticator) Authenticate(r *http.Request) (*Principal, error) // ErrUnauthenticated, ErrRateLimited, ErrCSRF
func (a *Authenticator) AuthenticateToken(r *http.Request) (*Principal, error) // Bearer only (MCP)
func (a *Authenticator) Login(r *http.Request, name, password string) (*Session, *store.User, error)
func (p *Principal) CanRun(ws string) bool      // inject into a process (run-only tokens: yes)
func (p *Principal) RunOnly() bool; ReadOnly() bool; Narrowed() bool; TokenID() string
func ClientIP(r *http.Request) string           // from RemoteAddr only (no proxy headers)
func NewSessions(idle time.Duration) *Sessions  // New/Get/Delete/DeleteUser/SetIdleTimeout/IdleTimeout
func NewCookie(*Session, secure bool) *http.Cookie; ClearCookie(secure bool) *http.Cookie
const SessionCookie = "envpin_session"; const CSRFHeader = "X-CSRF-Token"
func Bootstrap(st *store.Store, dataDir string, out io.Writer) (*BootstrapResult, error)
    // first run: user "admin" + token (label "admin (first run)") + random web password,
    // printed once and written to <data_dir>/admin-token.txt (owner-only)
```

Permission semantics: `CanSeeWorkspace` (list + item metadata) ⊇ `CanRun` ⊇ `CanRead` (values) ⊇ `CanWrite`.
Run-only tokens: see + run, never read. A narrowed token (workspaces subset / read-only / run-only)
is never admin and cannot manage tokens.

### unlock (Lead)

```go
func DBPath(cfg *config.Server) string
func Unlock(st *store.Store, cfg *config.Server, o Options) error   // keyfile | password (ENVPIN_MASTER_PASSWORD or prompt)
func Rekey(st *store.Store, cfg *config.Server, req RekeyRequest, o Options) (msg string, err error)
type Options struct{ Prompt Prompter; Warn io.Writer }
type Prompter func(label string, confirm bool) ([]byte, error)
```

### wire

`internal/wire` holds every REST request/response body. api, mcp, client and the web UI must
use exactly these JSON shapes.

### Wire conventions (api, mcp, client)

- Errors: `{"error":{"code":"<code>","message":"..."}}`; codes: `bad_request`(400),
  `unauthorized`(401), `forbidden`(403), `not_found`(404), `conflict`(409),
  `rate_limited`(429), `internal`(500). Messages never contain values.
- Item JSON: `key, value, type, sensitive, tags, description, expires_at (null), expired (omitempty), version, created_at, updated_at, updated_by`.
- Query param `mask=true` returns server-side masked values (used by UI and by CLI `show`).
  `GET /items/{key}?reveal=true` is logged as a `reveal` audit event.
- Run-only tokens get `403 forbidden` from every endpoint that returns values. `POST /api/v1/env`
  with `"purpose":"run"` is the run flow (section 8) and is the only value path for them.
- Every response carries `X-Envpin-Version`.

### REST routes (all under /api/v1; bodies are `internal/wire` types)

| Method | Path | Body → Reply | Who | Audit action |
|---|---|---|---|---|
| GET | /health | → Health | anyone | – |
| GET | /version | → Version | anyone | – |
| GET | /openapi.yaml | → YAML | anyone | – |
| GET | /ping | → Ping | token/session | – |
| POST | /auth/login | Login → SessionInfo (+ Set-Cookie) | anyone | login (ok/denied) |
| POST | /auth/logout | → 204 | session | logout |
| GET | /auth/session | → SessionInfo | session | – |
| GET | /workspaces | → WorkspaceList (only visible ones) | any principal | – |
| POST | /workspaces | CreateWorkspace → Workspace (201) | admin | workspace.create |
| DELETE | /workspaces/{ws}?force=true | → 204 | admin | workspace.delete |
| GET | /workspaces/{ws}/items?tag=&tag=&type=&search=&mask=true | → ItemList | read (run-only: 403) | read (one event per call, Detail = count) |
| GET | /workspaces/{ws}/items/{key}?mask=true / ?reveal=true | → Item | read (run-only: 403) | read, or reveal when reveal=true |
| PUT | /workspaces/{ws}/items/{key} | PutItem → Item (201 new / 200 update) | write | write |
| DELETE | /workspaces/{ws}/items/{key} | → 204 | write | delete |
| GET | /workspaces/{ws}/items/{key}/versions?mask=true | → Versions | read (run-only: 403) | history |
| POST | /workspaces/{ws}/items/{key}/rollback | Rollback → Item | write | rollback |
| POST | /workspaces/{ws}/import?overwrite=true&tag=t&format=env\|json | raw .env or JSON body → ImportResult | write | import (T15) |
| GET | /workspaces/{ws}/export?format=env\|json&tag=&type= | → file body | read (run-only: 403) | export (T15) |
| POST | /env | EnvRequest → EnvResponse | load: read; run: CanRun | env.load / env.run |
| GET | /users | → UserList | admin | – |
| POST | /users | CreateUser → User (201) | admin | user.create |
| DELETE | /users/{id} | → 204 (not the last admin, not self) | admin | user.delete |
| POST | /users/{id}/password | SetPassword → 204 | admin | user.password |
| GET | /users/{id}/grants | → map ws→access | admin | – |
| POST | /users/{id}/grants | Grant → User | admin | grant |
| DELETE | /users/{id}/grants/{ws} | → User | admin | revoke |
| GET | /tokens | → TokenList (admin: all; else own) | CanManageTokens | – |
| POST | /tokens | CreateToken → CreatedToken (201) | CanManageTokens; non-admin only for self and never wider than own grants | token.create |
| DELETE | /tokens/{id} | → 204 | admin or owner | token.revoke |
| GET/PUT | /settings | Settings | admin | settings |
| GET | /server | → ServerInfo | admin | – |
| GET | /audit?since=&until=&user=&token=&workspace=&key=&action=&result=&limit= | → AuditList | admin | – (T17) |
| POST | /backup | Backup → octet-stream | admin | backup (T16) |
| POST | /restore | multipart/raw body + `X-Backup-Passphrase` header → 204 | admin | restore (T16) |

`{key}` path segments are URL-escaped (note titles may contain spaces). `{id}` for users accepts the user ID
or the user name. `ws` must exist (404 otherwise). Permission failures → 403 `forbidden`; a workspace the
caller cannot see → 404 (do not reveal existence). Every value-returning route returns 403 to run-only tokens.

### Release artifacts (contract between GoReleaser T20 and install scripts T21)

- Repository: `https://github.com/kernelv5/envpin`; tags `vMAJOR.MINOR.PATCH`.
- Archives (version without the `v`): `envpin_<version>_<os>_<arch>.tar.gz` for linux/darwin,
  `envpin_<version>_windows_amd64.zip` for Windows; os ∈ linux, darwin, windows; arch ∈ amd64, arm64.
  Each archive holds `ep` (`ep.exe`), `LICENSE`, `README.md`.
- Checksums: `envpin_<version>_checksums.txt` (SHA-256, `sha256sum` format), signed with cosign keyless:
  `envpin_<version>_checksums.txt.sig` and `.pem`.
- Latest version: `https://api.github.com/repos/kernelv5/envpin/releases/latest` → `tag_name`;
  downloads from `https://github.com/kernelv5/envpin/releases/download/<tag>/<file>`.
- Install locations: Linux/macOS `~/.local/bin` (override with `ENVPIN_INSTALL_DIR`, e.g.
  `/usr/local/bin` when run with the needed permissions); Windows `%LOCALAPPDATA%\Programs\envpin`
  added to the user PATH. The scripts take options from environment variables only.

### Shell hook protocol

`ep shell init <shell>` prints a function named `ep`. For `load`, `unload`,
`security` (and `secrets load|unload`) it runs the real binary with `ENVPIN_HOOK=<shell>`
and evaluates stdout. In hook mode the binary writes only shell code to stdout and all
human messages to stderr. Without `ENVPIN_HOOK`, those commands print how to install the
hook and suggest `ep run`. Variables set by `load` are tracked in `ENVPIN_LOADED`
(comma-separated key names) so `unload` can remove them.

### CLI layout

Each command group lives in its own file in `internal/cli` and registers itself with
`func init() { register(newXxxCmd) }`, so parallel work never edits `root.go`.
Global persistent flags: `--json`, `--workspace/-w`, `--verbose`.
