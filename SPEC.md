# envpin — Technical Specification v1.0 (Draft for Approval)

Nov 25, 2026 · @Mohammad Shafiul

## 1. Overview

envpin is an open-source, self-hosted secrets service: one encrypted store that loads credentials into terminals, hands them to AI agents safely, and keeps personal notes. It ships as a single Go binary with a server, a CLI, a web UI and an MCP endpoint. The command is `ep`.

**Problems it solves**

1. **Environment exports.** Developers keep variables in notepads and paste `export` lines by hand into every new session.
2. **Credentials for AI agents.** Agents won't take credentials directly, so users write them to a file and ask the agent to source it. The secrets then sit in plain text and in chat history.
3. **Personal secrets.** There is no shared, safe place on the local machine for personal credentials and notes.

**Goals for v1**

- One command loads a workspace's secrets into the current bash or PowerShell session.
- AI agents get credentials through a scoped token, via MCP or the CLI, ideally without ever seeing the values.
- Everything on disk is encrypted.
- Install = download one binary; works on Linux, macOS and Windows.
- Kept light: flat workspaces and tags, no policy language.

**Non-goals for v1**

- Docker image (planned later).
- Clustering, high availability or replication.
- Dynamic secrets (generated database credentials, cloud IAM leases).
- SSO / OAuth login.

## 2. Architecture

One Go binary holds the server, the CLI, the web UI and the MCP endpoint; it runs on Linux, macOS and Windows with no runtime or dependencies. Go was chosen for single-file cross-platform builds, a solid HTTP server and strong crypto in the standard library.

&#91;embedded content: envpin architecture · 5 clients, 1 server, encrypted store\]

Every client talks to the server over HTTP(S); only the server reads or writes the encrypted data file.

**Network binding**

- Default: listens on `127.0.0.1:7700` only, so nothing outside the machine can connect.
- The config file can set `0.0.0.0` or a specific interface, a list of allowed subnets (CIDR, e.g. `10.0.0.0/8`), and any port.
- When bound beyond loopback, TLS is required: the user supplies a certificate, or the server generates a self-signed one on first run.
- Clients choose server address and port with `ep configure` (section 6).

## 3. Data model and storage

All data lives in workspaces; every item in a workspace is a key–value record with a type and tags. The model follows Terraform workspaces: one is always selected, and `default` exists from first run.

**Workspace**

- Created on first run: `default`. Anything added without choosing a workspace goes there.
- Names: lowercase letters, digits and `-`, up to 64 characters, unique.
- `default` cannot be deleted. Deleting any other workspace requires it to be empty, or `--force`.
- Suggested convention (not enforced): a `personal` workspace that only the admin can see.

**Item**

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| key | string | yes | Unique within a workspace. For secrets, must be a valid env-var name: `[A-Za-z_][A-Za-z0-9_]*` |
| value | string | yes | For notes: Markdown text, code blocks supported. Max 1 MB |
| type | enum | yes | `secret` or `note` |
| sensitive | bool | no | Default `true`. `false` = clear-text config value (e.g. `LOG_LEVEL`), never masked |
| tags | string\[\] | no | Zero or more. Lowercase, `[a-z0-9-_]`, max 20 per item |
| description | string | no | Free text, max 500 characters |
| expires\_at | datetime | no | After this date the item is flagged expired; `load` skips it with a warning |
| version | int | auto | Starts at 1, +1 on every change |
| created\_at, updated\_at, updated\_by | auto | auto | Set by the server |

The last 10 versions of each item are kept, so a value can be rolled back.

**Encryption at rest**

- Storage: one embedded database file (SQLite or bbolt — developer's choice) in the data directory.
- Every value, note body and description is encrypted with AES-256-GCM before it is written. Keys and tags stay in the clear so they can be indexed and searched.
- Envelope encryption: a random data key encrypts the records; the master key encrypts the data key. Changing the master key re-encrypts only the data key.
- Unlock modes, set in the config file:
  - `keyfile` (default): on first run the server generates a random 256-bit key, unique to that machine, and saves it with owner-only permissions (0600 / Windows ACL). Works out of the box with no setup.
  - `password`: the master key is derived from a passphrase with Argon2id. The server prompts at start, or reads `ENVPIN_MASTER_PASSWORD`.
- There is never a shared built-in default key. The README explains how to switch from the generated key file to a password or your own key file (`envpin-server rekey`).

## 4. Users, tokens and access

Access is a simple map: each user has a token and a list of workspaces they may read, or read and write. No paths and no policy language.

**Users**

- **Admin**: created on first run. Full access to every workspace, user and setting. The first admin token is printed once to the server console and written to a 0600 file in the data directory.
- **Secondary users**: created by the admin, with a name and a list of workspace grants.

| Role | Workspaces | Items | Users and tokens | Settings |
| --- | --- | --- | --- | --- |
| admin | all, create/delete | read/write all | manage | manage |
| user | granted only | `read` or `read-write` per grant | own tokens only | none |

**Tokens**

- Format: `epk_` + 32 random bytes, base64url. Stored only as a SHA-256 hash; shown once at creation.
- Each token belongs to a user and can be narrowed further: a subset of that user's workspaces, read-only, an expiry (e.g. 24 h), and a label ("claude-code laptop").
- Sent as `Authorization: Bearer <token>`.
- Revocable at any time from the CLI or web UI; revocation takes effect on the next request.

**AI agent tokens**

- Recommended setup: a user per agent (e.g. `ai-agent`) with read access to one workspace, and short-lived tokens (default 24 h).
- An agent token may have the `run-only` flag: it can use `ep run` and the MCP `run_with_secrets` tool, but the API never returns values to it (see section 8).

**Web UI login**

- Username + password for people (Argon2id hash). A successful login issues a session cookie (HttpOnly, Secure when on HTTPS, SameSite=Strict).
- Auto-lock after 15 minutes idle (configurable).

## 5. Querying and filtering

Items are fetched by key, by tags, by type, or any mix; with no filter you get everything in the current workspace that the token can read.

**Rules**

- **Tags are AND.** `--tag backend --tag frontend --tag visible` returns only items that carry all three tags.
- **Type** filters to `secret` or `note`. Combine freely with tags: `--type note --tag backend`.
- **Key** returns one item; `--search <text>` matches key, tags and description (never values).
- `load` and `run` use `type=secret` by default; notes are never exported to the environment.
- Expired items are returned with `"expired": true`; `load`/`run` skip them and warn.

**Response format (JSON, document-style like MongoDB)**

```json
{
  "workspace": "default",
  "count": 2,
  "items": [
    {
      "key": "DB_PASSWORD",
      "value": "s3cr3t-value",
      "type": "secret",
      "sensitive": true,
      "tags": ["backend", "prod"],
      "description": "Main Postgres",
      "expires_at": null,
      "version": 3,
      "updated_at": "2026-11-25T10:00:00Z"
    },
    {
      "key": "LOG_LEVEL",
      "value": "debug",
      "type": "secret",
      "sensitive": false,
      "tags": ["backend"],
      "version": 1,
      "updated_at": "2026-11-20T08:12:00Z"
    }
  ]
}
```

API responses always carry the real value (to an authorized, non-run-only token). Masking happens in the CLI display (section 6).

## 6. CLI specification

The CLI follows Terraform's style (`ep workspace select dev`) and works the same in bash, zsh and PowerShell. Every command accepts `--json` for machine-readable output and `--workspace <name>` to override the selected workspace for one call.

**Setup and connection**

| Command | What it does |
| --- | --- |
| `ep configure` | Interactive: server host (default `127.0.0.1`), port (default `7700`), scheme (HTTPS if the server offers it, else HTTP). Saves to the client config. Then asks for a token (hidden input), verifies and stores it, unless a stored token is still valid; skipped with `--yes`, `--json`, an empty answer or no input |
| `ep upgrade` | Upgrades to the newest release (or `--version`): verifies the download, stops the local server, backs up program, data, key and settings, replaces the program, starts the server, and rolls back by itself if it does not start. `--rollback` restores the backup, `--clean` deletes it, `--check` only reports |
| `ep uninstall` | Removes the server's auto-start and the program from this machine; data is kept. `--purge` also deletes the data, master key, configuration and saved login after the word `purge` is typed; `--dry-run` lists and changes nothing |
| `ep login` | Prompts for a token (or reads `ENVPIN_TOKEN`), verifies it, stores it in the client config (0600) |
| `ep logout` | Removes the stored token |
| `ep ping` | Round trip to the server. Prints `status: ok`, server address, response time in ms, and whether the token is valid |
| `ep status` | Server address, logged-in user, selected workspace, security on/off, CLI and server version |
| `ep show version` | Client version and server version (pulled from `/api/v1/version`), plus a warning if they are incompatible |
| `ep shell init <bash\|zsh\|powershell>` | Prints the one-time shell hook (see below) |
| `ep completion <shell>` | Prints a tab-completion script |

**Workspaces**

| Command | What it does |
| --- | --- |
| `ep workspace show` | Prints the selected workspace |
| `ep workspace list` | All workspaces the token can see, with item counts; `*` marks the selected one |
| `ep workspace select <name>` | Switches the selected workspace (saved in the client config) |
| `ep workspace new <name>` | Creates a workspace (admin) |
| `ep workspace delete <name> [--force]` | Deletes a workspace (admin; not `default`) |

**Secrets and notes**

| Command | What it does |
| --- | --- |
| `ep secret set <KEY> [value] [--tag t]... [--desc d] [--expires 2027-01-31] [--plain]` | Creates or updates a secret. With no value, prompts with hidden input. `--plain` = not sensitive |
| `ep secret get <KEY>` | Prints one value (respects masking) |
| `ep secret delete <KEY>` | Deletes after confirmation |
| `ep secret history <KEY>` / `rollback <KEY> --version n` | Lists versions / restores one |
| `ep notes add <title>` / `notes edit <title>` | Opens `$EDITOR` (Notepad on Windows); saves the text as a note |
| `ep show [--type secret\|note] [--tag t]... [--search s]` | Table of matching items: key, value (masked), type, tags, expiry |
| `ep secret load [--tag t]...` | Loads matching secrets into the current shell. Alias: `ep load` |
| `ep secret unload` | Removes the variables the last `load` set |
| `ep run [--tag t]... -- <command>` | Runs a command with matching secrets injected into its environment only |
| `ep copy <KEY>` | Copies a value to the clipboard; clears it after 20 s |
| `ep generate [--length 32] [--symbols] [--save KEY]` | Random password; optionally saves it as a secret |

**Import, export, backup**

| Command | What it does |
| --- | --- |
| `ep import <file> [--tag t]... [--overwrite]` | Imports a `.env` or `.json` file into the selected workspace |
| `ep export [--format env\|json] [--tag t]... [-o file]` | Exports matching items; asks for confirmation since output is clear text |
| `ep backup -o file` / `ep restore file` | Encrypted full backup / restore (admin) |

**Users and tokens (admin)**

`ep user list | add <name> | delete <name> | grant <name> <workspace> --read|--read-write | revoke <name> <workspace>` and `ep token create --user <name> [--workspace w]... [--read-only] [--run-only] [--ttl 24h] [--label l] | list | revoke <id>`.

**Example session**

```bash
$ ep workspace select dev
Switched to workspace "dev".
$ ep load --tag backend --tag postgres
Loaded 5 secrets from workspace "dev".
$ ep show --type secret --tag backend
KEY            VALUE          TYPE    TAGS
DB_PASSWORD    s3cr********   secret  backend,postgres
DB_HOST        db.internal    secret  backend,postgres
API_KEY        sk-l********   secret  backend
```

**How `load` reaches your shell**

A program cannot change the environment of the terminal that started it, so `load` works through a small shell function, the same way conda and direnv do. The user adds one line to their profile, once:

```bash
# ~/.bashrc or ~/.zshrc
eval "$(ep shell init bash)"
```

```powershell
# $PROFILE
Invoke-Expression (& ep shell init powershell | Out-String)
```

That line defines a shell function named `ep`. For `load`, `unload` and `security`, the function calls the real binary, which prints shell commands (`export KEY='...'` for bash, `$env:KEY = '...'` for PowerShell, values safely quoted). The function runs them in the current session. All other subcommands pass straight through to the binary.

- Output to the user: one line, `Loaded 5 secrets from workspace "dev"`. Values are never printed.
- `--verbose` lists the key names loaded, still without values.
- If the hook is not installed, `load` prints an error explaining how to add it, and suggests `ep run`.

**Masking and `security off`**

- By default `show` and `get` mask sensitive values: the first 4 characters, then `********`. Values shorter than 12 characters are fully masked. Non-sensitive items show in clear.
- `ep security off` prints a warning and asks for confirmation. It then sets `ENVPIN_SECURITY=off` in the current shell through the hook, so values print in clear text.
- It is session-based: closing the terminal (or `ep security on`) turns masking back on. A new terminal always starts masked.
- Run-only tokens never receive values, so `security off` has no effect for them.

## 7. REST API

The API is JSON over HTTP(S) under `/api/v1`, with a Bearer token on every call except health and version. The CLI and web UI use only this API, so anything they can do, a script can do.

| Method | Path | Purpose | Who |
| --- | --- | --- | --- |
| GET | `/api/v1/health` | Liveness: `{"status":"ok"}` | anyone |
| GET | `/api/v1/version` | `{"server":"1.0.0","api":"v1","min_cli":"1.0.0"}` | anyone |
| GET | `/api/v1/ping` | Round trip with token check; returns user and server time | token |
| GET | `/api/v1/workspaces` | List visible workspaces | token |
| POST | `/api/v1/workspaces` | Create `{"name":"dev"}` | admin |
| DELETE | `/api/v1/workspaces/{ws}` | Delete | admin |
| GET | `/api/v1/workspaces/{ws}/items?tag=a&tag=b&type=secret&search=db` | Query (tags AND) | read |
| GET | `/api/v1/workspaces/{ws}/items/{key}` | One item | read |
| PUT | `/api/v1/workspaces/{ws}/items/{key}` | Create or update | read-write |
| DELETE | `/api/v1/workspaces/{ws}/items/{key}` | Delete | read-write |
| GET | `/api/v1/workspaces/{ws}/items/{key}/versions` | Version history | read |
| POST | `/api/v1/workspaces/{ws}/items/{key}/rollback` | `{"version":2}` | read-write |
| POST | `/api/v1/workspaces/{ws}/import` | Body: `.env` or JSON | read-write |
| GET | `/api/v1/workspaces/{ws}/export?format=env` | Export | read |
| POST | `/api/v1/env` | Returns env lines for `load`/`run`: `{"workspace","tags","shell":"bash\|powershell\|json"}` | read |
| GET/POST/DELETE | `/api/v1/users`, `/api/v1/users/{id}/grants` | User and grant management | admin |
| GET/POST/DELETE | `/api/v1/tokens` | Token management | admin, or own tokens |
| GET | `/api/v1/audit?since=&token=&key=` | Access log | admin |
| POST | `/api/v1/backup`, `/api/v1/restore` | Encrypted backup / restore | admin |
| POST | `/mcp` | MCP endpoint (section 8) | token |

**Conventions**

- Errors: `{"error":{"code":"forbidden","message":"..."}}` with matching HTTP status (400, 401, 403, 404, 409, 429, 500).
- Run-only tokens get `403` from any endpoint that would return a value; they can use `/api/v1/env` only through the run flow (section 8).
- Rate limit on failed auth: 10 failures per minute per IP, then `429`.
- Every response carries `X-Envpin-Version`.
- An OpenAPI 3 file (`openapi.yaml`) ships in the repo and is served at `/api/v1/openapi.yaml`.
- Optional (v1.1): a Unix socket / Windows named pipe with the same API, for local apps.

## 8. AI agents: MCP endpoint and CLI fallback

Agents get credentials through their own scoped token, and the safe default is that they use secrets without ever seeing them. Two routes cover every setup, including organizations that block MCP.

**Route A: built-in MCP endpoint**

The server exposes MCP (Streamable HTTP) at `/mcp`. The agent's MCP config points at it with its token:

```json
{
  "mcpServers": {
    "envpin": {
      "type": "http",
      "url": "http://127.0.0.1:7700/mcp",
      "headers": { "Authorization": "Bearer epk_..." }
    }
  }
}
```

| MCP tool | Returns | Available to run-only token |
| --- | --- | --- |
| `list_workspaces` | Names the token can see | yes |
| `list_items(workspace, tags?, type?)` | Keys, tags, types, descriptions — never values | yes |
| `run_with_secrets(command, workspace, tags?, cwd?, timeout_s?)` | Exit code, stdout, stderr of the command, run with secrets injected; any secret value found in the output is replaced by `[REDACTED:KEY]` | yes |
| `get_secret(workspace, key)` | The value | no (normal tokens only) |
| `read_note(workspace, title)` | Note text | no |

`run_with_secrets` runs the command on the machine where the server runs. It is disabled unless `mcp.allow_run: true` is set in the server config, and it can be limited to an allowlist of command prefixes (e.g. `npm`, `pytest`, `terraform`).

**Route B: CLI only (MCP blocked)**

The agent uses the CLI in its own terminal, like a developer. The user gives the token through the environment, not a file:

```bash
export ENVPIN_TOKEN=epk_...   # run-only, 24 h, workspace "ai-agent"
ep run --tag backend -- npm test
```

The secrets go into that one process. The agent sees only the command's output, which the CLI also redacts. Instructions for the agent can live in the project's `CLAUDE.md` / `AGENTS.md`: "Use `ep run -- <cmd>` for anything needing credentials. Never print or `export` secrets."

**Safety notes**

- Every agent call is in the audit log with its token label.
- Revoking one agent token never affects other users or agents.
- Redaction is best-effort (exact-match on values); it does not stop a deliberately encoded leak. Run-only tokens limit damage; they do not make a hostile agent safe.

## 9. Web UI

The web UI does everything the CLI does, including user management, and is served by the same binary at `/`. It is a single-page app built into the binary (`go:embed`), so there is nothing extra to install.

| Screen | Functions |
| --- | --- |
| Login | Username + password; auto-lock after 15 min idle |
| Workspaces | List, switch, create, delete; item count per workspace |
| Items | Table of key, masked value, type, tags, expiry. Filter by tag (AND), type, search text. Reveal (eye icon, logged), copy (clears clipboard after 20 s), edit, delete, version history and rollback |
| Item editor | Key, value, type, sensitive toggle, tags (chips), description, expiry date, password generator |
| Notes | Markdown editor with live preview and code blocks with syntax highlighting; tags; same list and filters as items |
| Import / export | Upload `.env` or JSON into a workspace; download export (warning shown) |
| Users | Add, delete, reset password, grant workspaces read or read-write |
| Tokens | Create (user, workspaces, read-only, run-only, TTL, label), list with last-used time, revoke. New token shown once with a copy button |
| Audit log | Filter by user, token, workspace, key, action, date |
| Settings | Session timeout, backup and restore, server info |

- Footer on every page: `ep server v1.0.0`.
- Light and dark theme; works at 1280 px and on a tablet.
- Frontend stack is the developer's choice; suggested: Svelte or React + Vite, compiled to static files.

## 10. Supporting features

These are the everyday features users expect from a secrets tool; all are in v1.

| Feature | Behaviour |
| --- | --- |
| Audit log | Every read, reveal, write, delete, login and token change: time, user, token label, client IP, workspace, key, result. Never the value. Kept 90 days (configurable), stored encrypted |
| Import | `.env` (comments and quotes handled, ` export  ` prefix accepted) and JSON (`{"KEY":"value"}` or the item format). Existing keys skipped unless `--overwrite` |
| Export | `.env` or JSON, filtered by tags/type. Clear text, so the CLI and UI confirm first |
| Backup / restore | One file, encrypted with the backup passphrase you give (Argon2id + AES-256-GCM). Restore replaces all data after confirmation |
| Version history | Last 10 versions per item; rollback creates a new version |
| Expiry | Items past `expires_at` are flagged in UI and CLI; `load`/`run` skip them with a warning |
| Password generator | Length 8–128, letters/digits/symbols toggles, uses `crypto/rand` |
| Clipboard copy | CLI and UI; auto-clear after 20 s (configurable) |
| Search | Key, tags and description; values are never searched |
| Health check | `GET /api/v1/health` for monitoring |
| Shell completion | bash, zsh, PowerShell |

**Versioning**

- Semantic versioning (`MAJOR.MINOR.PATCH`); server, CLI and web UI share one version, since they ship in one binary and one release.
- The API is versioned in the path (`/api/v1`). Breaking API changes = new major version.
- `GET /api/v1/version` returns the server version and `min_cli`. The CLI warns if it is older than `min_cli` or a different major version than the server.
- `ep show version` example:

```
Client:  envpin 1.0.0 (linux/amd64)
Server:  envpin 1.0.0 at http://127.0.0.1:7700 (api v1)
Status:  compatible
```

## 11. Configuration, security, scope and acceptance

**Server config file** (`envpin-server.yaml`, created with defaults on first run)

```yaml
listen:
  address: 127.0.0.1        # 0.0.0.0 to accept remote clients
  port: 7700
  allowed_cidrs: []         # e.g. ["10.0.0.0/8", "192.168.1.0/24"]; empty = allow all that reach the port
tls:
  enabled: false            # forced true if address is not loopback
  cert_file: ""             # empty + enabled = auto-generate a self-signed cert
  key_file: ""
storage:
  data_dir: ~/.envpin/data # %APPDATA%\envpin\data on Windows
unlock:
  mode: keyfile             # keyfile | password
  key_file: ~/.envpin/master.key
session:
  ui_idle_timeout: 15m
  default_token_ttl: 0      # 0 = no expiry; agent tokens default 24h
audit:
  retention_days: 90
mcp:
  enabled: true
  allow_run: false
  run_allowlist: []
```

Every setting can also be set by flag (`--port 8800`) or env var (`ENVPIN_LISTEN_PORT`). Order: flag > env > file > default.

**Client config** (`~/.envpin/config.yaml`, 0600): server URL, token, selected workspace. `ENVPIN_TOKEN`, `ENVPIN_SERVER` and `ENVPIN_WORKSPACE` override it.

**Security requirements**

- The server refuses to start on a non-loopback address unless TLS is enabled.
- `allowed_cidrs` is checked before authentication.
- Values are never written to logs, error messages or the audit log.
- Decrypted values are held in memory only as long as a request needs them.
- Token comparison is constant-time; tokens and passwords are stored hashed.
- Web UI: CSRF protection, strict Content-Security-Policy, no third-party scripts.
- Dependencies kept minimal; `govulncheck` and `go test -race` run in CI.
- Release binaries are signed and published with SHA-256 checksums.

**Packaging and repo**

- Language: Go (latest stable). One binary, `ep`, with `ep server run` to run the service (`ep server install` sets it up to start automatically); or two binaries (`ep`, `envpin-server`) built from one module — developer's choice, documented in the README.
- Builds for linux/amd64, linux/arm64, darwin/amd64, darwin/arm64, windows/amd64 via GoReleaser and GitHub Actions.
- Service install helpers: `ep server install` writes a systemd unit, a launchd plist or a Windows service.
- Open-source license: to be chosen (MIT or Apache-2.0 suggested).
- README covers install, first run, shell hook, agent setup, changing the master key.

**Later (not v1)**

- Docker image.
- Unix socket / named pipe transport.
- SSO / OIDC login, dynamic secrets, replication.
- Browser extension or desktop tray app.

**Open questions for approval**

- [x] Final product name: envpin; the command is `ep` (decided 2026-11-28).
- [ ] Default port: 7700 proposed.
- [ ] One binary or separate client and server binaries.
- [ ] License: MIT or Apache-2.0.
- [ ] Should `run_with_secrets` (agent runs commands through the server) ship enabled by default, or stay opt-in as proposed?

**Acceptance criteria for v1**

- [ ] Fresh install on Linux, macOS and Windows: download binary, start server, `configure`, `login`, `ping` returns ok — in under 5 minutes, with no other software installed.
- [ ] `ep load --tag a --tag b` sets exactly the secrets carrying both tags in bash, zsh and PowerShell, and prints only the count.
- [ ] `show` masks values by default; `security off` reveals them only in that terminal session.
- [ ] The data file contains no clear-text values (verified by test).
- [ ] A read-only agent token cannot write; a run-only token cannot read values through any API or MCP tool.
- [ ] An agent completes `ep run -- <cmd>` via CLI, and the same via MCP, without the value appearing in its output.
- [ ] Server on `0.0.0.0` without TLS refuses to start; with `allowed_cidrs` set, other IPs get rejected.
- [ ] Import of a 50-line `.env` file and export back produce the same variables.
- [ ] Backup from one machine restores on another.
- [ ] `ep show version` reports client and server versions and warns on a mismatch.
- [ ] Web UI covers every function in section 9.

## 12. Open-source repository and README

The project ships as a public GitHub repository that a newcomer can understand in 30 seconds and install in 5 minutes.

**Repository layout**

```
envpin/
├── cmd/ep/          # main entry (CLI + `ep server`)
├── internal/
│   ├── server/           # HTTP listener, routing, TLS, CIDR filter
│   ├── api/              # REST handlers (/api/v1)
│   ├── mcp/              # MCP endpoint
│   ├── auth/             # users, tokens, grants
│   ├── store/            # encrypted storage, versions
│   ├── crypto/           # AES-GCM, Argon2id, key handling
│   ├── audit/
│   └── cli/              # commands, shell hooks, masking
├── web/                  # web UI source, built into the binary
├── docs/                 # install, CLI reference, API, agents, security
├── scripts/install.sh    # curl | sh installer (Linux/macOS)
├── scripts/install.ps1   # PowerShell installer (Windows)
├── api/openapi.yaml
├── .github/workflows/    # test, lint, release
├── .github/ISSUE_TEMPLATE/
├── .goreleaser.yaml
├── README.md
├── CONTRIBUTING.md
├── SECURITY.md
├── CODE_OF_CONDUCT.md
├── CHANGELOG.md
└── LICENSE
```

**README.md must contain, in this order**

1. Logo / icon (SVG in `docs/assets/`), project name and a one-line tagline, e.g. "Your local vault for env vars, AI agent credentials and private notes."
2. Badges: build status, latest release, Go version, license, downloads.
3. A short animated demo (GIF or asciinema) of `configure → load → run`.
4. **Why envpin?** — the three problems from section 1, with icons, each in one sentence.
5. **Features** — a grid with an icon per feature (encrypted, workspaces, tags, AI-agent ready, web UI, cross-platform).
6. **Quick start** — install in one command per OS, start the server, add the shell hook, first `load`, in under 10 lines.
7. **Usage** — the most common commands with examples; link to the full CLI reference.
8. **Use with AI agents** — MCP config snippet and the `ep run` pattern.
9. **FAQ** — e.g. "How is this different from a .env file?", "vs HashiCorp Vault?", "Is it safe to give my AI agent a token?", "What if I lose my master key?", "Does it work offline?"
10. **Security** — how data is encrypted; link to SECURITY.md for reporting issues.
11. Roadmap, Contributing, License.

**Installation channels for v1**

- GitHub Releases binaries with checksums (all 5 platform targets).
- `install.sh` (Linux/macOS) and `install.ps1` (Windows) one-liners.
- `go install` for Go users.
- Homebrew tap and Scoop bucket: nice to have in v1, otherwise v1.1.

* [ ] README checked by someone who has never seen the project: they can install and load a secret using only the README.
