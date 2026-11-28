# Changelog

All notable changes to this project are documented here.
The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses [Semantic Versioning](https://semver.org/).

## [Unreleased]

First version, not yet released. Server, CLI, web UI and MCP endpoint ship in one binary and share one version.

### Added

**Server and storage**
- Encrypted store (bbolt): workspaces, items with tags, descriptions and expiry, the last 10 versions of every item, rollback.
- AES-256-GCM envelope encryption of every value, note body, description and audit detail. Keys, tags and other metadata stay readable for search and are authenticated.
- Unlock by key file (default, generated on first run, owner-only) or by passphrase (Argon2id). `ep server rekey` switches between them without re-encrypting the data.
- Listens on `127.0.0.1:7700` by default. Refuses to start on any other address without TLS; generates a self-signed certificate when none is given; `allowed_cidrs` is checked before authentication.
- Configuration by file, environment variable and flag (flag > env > file > default).
- `ep server install` for systemd, launchd and Windows services.

**Access**
- Admin and secondary users with per-workspace `read` or `read-write` grants.
- Tokens (`epk_…`, stored as SHA-256 hashes, shown once) that can be narrowed to workspaces, read-only, run-only, a lifetime and a label.
- Web login with username and password, session cookie (HttpOnly, SameSite=Strict, Secure on HTTPS), CSRF protection, auto-lock after 15 minutes idle.
- Rate limit of 10 failed authentications per minute per client address.

**REST API** (`/api/v1`)
- Health, version, ping, workspaces, items, versions, rollback, env, import, export, users and grants, tokens, audit, backup, restore, settings.
- OpenAPI 3 document in `api/openapi.yaml`, served at `/api/v1/openapi.yaml`.

**CLI**
- `configure`, `login`, `logout`, `ping`, `status`, `show version`, `workspace`, `user`, `token`, `completion`.
- `secrets set|get|delete|history|rollback`, `notes add|edit`, `show`, `copy` (clipboard cleared after 20 s), `generate`.
- Shell hooks for bash, zsh, Windows PowerShell 5.1 and PowerShell 7: `load`, `unload`, `security on|off`.
- `ep run` injects secrets into one command and redacts them from its output.
- `import` and `export` (`.env` and JSON), `backup` and `restore` (passphrase, Argon2id + AES-256-GCM).
- Values are masked by default (`first 4 characters + ********`; fully masked under 12 characters).

**AI agents**
- MCP endpoint (Streamable HTTP) at `/mcp` with `list_workspaces`, `list_items`, `run_with_secrets`, `get_secret`, `read_note`.
- `run_with_secrets` is off by default and can be limited to an allowlist of commands; it never uses a shell.
- Run-only tokens: every read route refuses to return values to them; only the run flow receives values, to hand to the command.

**Web UI**
- Workspaces, items with filters, reveal, copy, history and rollback, item editor with password generator, Markdown notes with live preview, import and export, users, tokens, audit log, settings, backup and restore. Light and dark theme. No third-party code; strict Content-Security-Policy.

**Project**
- Audit log of every read, reveal, write, delete, login and token change, without values, kept 90 days by default.
- CI: tests on Linux, macOS and Windows (race detector on Linux and macOS), golangci-lint, govulncheck. GoReleaser builds for linux/amd64, linux/arm64, darwin/amd64, darwin/arm64 and windows/amd64 with checksums and signing.
- `install.sh` and `install.ps1`.
- README, install guide, CLI reference, API reference, AI-agent guide, security notes, contributing guide, security policy, code of conduct, issue and pull-request templates.

### Known limitations

See [docs/security.md](docs/security.md#known-limitations). In short: redaction is best effort (exact match on values of 4 bytes or more); a run-only token is a guard against accidental leaks, not a sandbox; in PowerShell use `$LASTEXITCODE`, not `$?`, after `ep`; Windows PowerShell 5.1 turns piped non-ASCII text into `?` unless `$OutputEncoding` is UTF-8.

### Not verified before release

- Running on macOS (the code is cross-compiled and vetted for darwin, not executed).
- Installing and starting a real Windows service (needs an elevated shell).
- Downloads, badges and release signing against a published GitHub repository.
- The GitHub Actions workflows themselves: they have not run yet.
