# Changelog

All notable changes to this project are documented here.
The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses [Semantic Versioning](https://semver.org/).

## [1.3.0] - 2026-12-09

### Added

- `ep upgrade`: upgrades envpin in one step. It downloads the new release and checks its
  checksum (and cosign signature when cosign is installed), stops the server on this computer,
  backs up the program, the secrets database, the master key and the settings, replaces the
  program, and starts the server again. If the server does not start, it goes back by itself.
  `ep upgrade --rollback` returns to the version and data from before the upgrade,
  `ep upgrade --clean` deletes the backup, and `ep upgrade --check` only reports whether a newer
  version exists.
- Step-by-step install guides for [Windows](docs/install-windows.md),
  [macOS](docs/install-macos.md) and [Linux](docs/install-linux.md).

### Changed

- The installers print one line, `Signature OK (cosign).`, when the cosign check passes. The
  deprecation notes that newer cosign versions print are no longer shown. When the check fails,
  cosign's full message is still shown.

## [1.2.0] - 2026-12-09

### Added

- `ep --version` prints the version of the `ep` program without contacting a server.
- `ep uninstall`: removes the server's auto-start and the program in one step and keeps the
  data. `ep uninstall --purge` also deletes every secret, the master key, the configuration
  and the saved login, after you type the word `purge`. `--dry-run` lists what would be
  removed. The shell hook line in your profile is left for you to remove.

### Changed

- `ep configure` now also logs you in: after the server address it asks for your token
  (hidden input), checks it and stores it. Press Enter to skip. A stored token that the
  server still accepts is kept without asking. `--yes` and `--json` skip the login
  step, so scripts that use them behave as before. A script that pipes answers to `ep configure`
  without `--yes` must not send extra lines: the line after the port (and after a certificate
  answer) is now read as the token. `ep login` is unchanged.
- The setup instructions (installers, `ep server install`, README, install guide) now say
  `ep configure` only, in place of `ep configure --yes` followed by `ep login`.
- The "cannot reach a server" error of `ep configure` points to `ep server status`.
- The command for secrets is now `ep secret` (`ep secret set`, `ep secret get`, ...), since each
  call handles one secret. **Breaking:** `ep secrets` is no longer accepted; replace it with
  `ep secret` in your scripts (`ep load` and `ep unload` are unchanged).
- The shell hook's internal variables use the `__ep_` prefix instead of the old `__et_`.
- The Windows service and the Linux systemd unit are described as "envpin server".
- The installers' first-run steps and the README quick start now point to `ep import .env` for
  bringing in an existing `.env` file.
- The README's first run is now a numbered step-by-step guide: each step gives the command, what
  you should see and what to do if you see something else. Setting up the shell hook for `ep load`
  is a paste-ready command for PowerShell, zsh and bash that creates the startup file if needed
  and adds the line only once. The same commands are in the installers' closing steps and the
  install guide, with the fix for PowerShell's `running scripts is disabled` error.

### Fixed

- The installers now warn when another copy of `ep` is on your PATH, list each copy with the
  command to delete it, and say how to check with `which -a ep` or `Get-Command ep -All`. Before,
  an older copy could keep running after an install without any notice.
- When the install folder is not on your PATH, the Linux and macOS installer prints one
  paste-ready line for your shell's startup file (`~/.zshrc`, `~/.bashrc` or `~/.bash_profile`)
  that adds the folder only once.

## [1.1.0] - 2026-11-28

### Changed

- `ep server install` now does the whole setup in one step: it registers the auto-start, starts
  the server and prints the admin credentials and how to connect. On Windows the default no
  longer needs Administrator rights: the server starts in the background at sign-in.
  `--system` installs the Windows service (elevated), as before.
- `ep server` alone now shows the server's status and the list of server commands instead of
  starting the server. Use `ep server run` for a server in the terminal. `ep server` with
  flags (for example `ep server --config <path>`, as existing service files call it) still
  runs the server.

### Added

- `ep server status`: running or not, installed or not, version, address and file locations;
  offers to install when nothing is set up.
- `ep server start`, `ep server stop`, `ep server uninstall` (data is kept).
- `ep server reset-admin`: a new admin token and web password when they are lost.
- The installers print step-by-step instructions built around `ep server install`.

### Fixed

- `ep run` on macOS without a terminal: signals now reach the whole command tree, once.

### Not verified

- `ep server install`, `start`, `stop` and `uninstall` were run for real on Windows only. The
  Linux (systemd) and macOS (launchd) paths are covered by unit tests of the generated files,
  not by a real install.

## [1.0.0] - 2026-11-28

First release. Server, CLI, web UI and MCP endpoint ship in one binary and share one version.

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

- Using envpin on macOS by hand (the automated tests pass on the macOS CI runner).
- Installing and starting a real Windows service (needs an elevated shell).
