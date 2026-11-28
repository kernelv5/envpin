# Security

This page explains how envpin protects your data, what it does not protect, and what you should
do to run it safely. To report a vulnerability, read [SECURITY.md](../SECURITY.md). Do not open a
public issue for it.

Contents:

- [Threat model](#threat-model)
- [Data at rest](#data-at-rest)
- [Master key](#master-key)
- [Passwords and tokens](#passwords-and-tokens)
- [Transport](#transport)
- [Web UI](#web-ui)
- [Shell hook and the CLI](#shell-hook-and-the-cli)
- [Run-only tokens and redaction](#run-only-tokens-and-redaction)
- [Audit log](#audit-log)
- [Backups](#backups)
- [Known limitations](#known-limitations)
- [Hardening checklist](#hardening-checklist)
- [Reporting](#reporting)

## Threat model

envpin is built for one user, or a small team, running a server on their own machine or on a
machine they control. It helps against these risks:

- **Someone reads the data file.** The values are encrypted. Only metadata is clear. See
  [Data at rest](#data-at-rest).
- **Someone on the network connects to the server.** The server listens on loopback only by
  default. Remote access needs TLS, and can be limited to network ranges.
- **A script or AI agent leaks a secret by accident.** Agents get run-only tokens. They can use
  secrets without the values appearing in what they read. Command output is redacted. See
  [Run-only tokens and redaction](#run-only-tokens-and-redaction).
- **A stolen or guessed token.** Tokens are long random strings. The server stores only their
  hashes. Tokens can be short-lived and narrowed to one workspace. Failed logins are rate-limited.
- **A web attack on the UI.** The UI uses a strict Content Security Policy, CSRF tokens, and a
  session cookie that JavaScript cannot read.
- **Someone who can write to a shared workspace.** The shell hook never runs code that the server
  sends. It refuses to set variables that change how the shell runs code.

envpin does **not** protect against the following. Plan for them separately:

- **Someone with administrator or root rights on the server machine.** They can read the server's
  memory, and the key file if the server can read it. Keep the server machine itself secure.
- **Someone who has both the data file and the key file** (in keyfile mode). They can decrypt
  everything. Keep the key file on a different disk or a different machine from the data file, or
  use password mode.
- **A compromised client machine.** After `ep load`, the values are in your shell environment.
  Any program running as your user can read them. After `ep copy` or `ep secrets get`,
  the value is on your screen or clipboard.
- **A user with the admin token.** Admins can read everything. That is by design.
- **A hostile agent that can run commands.** If you allow `run_with_secrets` or `ep run`, the
  command can send the secrets anywhere. Run-only tokens limit damage. They do not make a hostile
  agent safe.
- **Lost keys or passwords.** If you lose the master key (or its password) and have no backup, the
  data cannot be recovered. This is by design.
- **Denial of service.** Rate limits count failed logins per client address. They do not stop
  floods of valid requests.
- **A compromised release.** Install checks (SHA-256 and cosign) prove the file matches the release.
  They cannot prove that the release itself is safe.

## Data at rest

The data lives in one file, `envpin.db`, in the data directory. The file is readable by its owner
only.

envpin uses envelope encryption:

- A random **data key** (32 bytes, one per store) encrypts the records.
- The **master key** encrypts (wraps) the data key. Changing the master key re-wraps only the data
  key. Secrets are not encrypted again.
- Values, descriptions and every audit event are encrypted with **AES-256-GCM**. Each record uses
  its own random nonce.
- Each encrypted record is bound to its location with additional authenticated data (its workspace,
  key, version or field). If someone moves a record to another key, workspace or version, the
  decryption fails.

What is clear text in the data file:

| Data | Stored as |
| --- | --- |
| Item values, descriptions, note bodies | Encrypted |
| Audit events | Encrypted |
| Item keys, tags, types, `sensitive` flag, expiry, timestamps, `updated_by` | Clear text, but authenticated. Changing them is detected. |
| Workspace names, user names and roles, workspace grants, token labels and expiry | Clear text |
| Token hashes (SHA-256 of each token) | Clear text (the tokens themselves are not stored) |
| Web password hashes (Argon2id) | Clear text (hashes only) |
| The key-derivation salt (password mode) | Clear text |

Key names and tags are kept in the clear so the server can search and filter them. Do not put
secret information in a key name, a tag or a workspace name.

## Master key

Two unlock modes, set with `unlock.mode`:

| | `keyfile` (default) | `password` |
| --- | --- | --- |
| Master key | Random 256-bit key, saved in a key file | Derived from your password with **Argon2id** |
| Start the server | Automatic | You type the password, or set `ENVPIN_MASTER_PASSWORD` |
| Services | Work out of the box | Need `ENVPIN_MASTER_PASSWORD` in the service |
| Protects against | Someone who copies only the data file | Someone who copies the data file **and** the key file |
| Lose it | Data is lost | Data is lost |

- The key file is created on first run, with owner-only permissions (`0600`, or an owner-only access
  list on Windows). Back it up, and store the backup separately from the data file.
- There is never a built-in or shared default key.
- Switch modes or move to a new key file with `ep server rekey`. See the
  [install guide](install.md#change-the-master-key).

## Passwords and tokens

- **API tokens** start with `epk_` and carry 32 random bytes (base64url). The server stores only the
  SHA-256 hash. The token is shown once, when it is created.
- **Web UI passwords** are stored as Argon2id hashes. Password checks use a constant-time
  comparison.
- **Web sessions** use a 256-bit random session ID. The cookie is `HttpOnly`, `SameSite=Strict`,
  and `Secure` over HTTPS. Sessions end after `session.ui_idle_timeout` (15 minutes by default).
- **CSRF**: every write (`POST`, `PUT`, `DELETE`) made with a session cookie must send the
  `X-CSRF-Token` header. Bearer-token calls do not use cookies, so they need no CSRF token.
- **Narrowed tokens** (limited to some workspaces, read-only or run-only) are never admin. They
  cannot create tokens or manage users.
- **Revocation** takes effect on the next request.
- **Failed logins** and **invalid tokens** count toward a rate limit: 10 failures per minute per
  client address. Expired cookies and CSRF errors do not count. This keeps an old browser tab from
  locking you out.

## Transport

- By default the server listens on `127.0.0.1` only.
- The server **refuses to start** on any other address unless TLS is on.
- Without your own certificate, the server creates a **self-signed certificate** on first run, in
  `<data_dir>/tls`. The server prints its SHA-256 fingerprint.
- `ep configure` shows the fingerprint and asks you to trust it. The client then **pins** it in
  the client config (`tls_fingerprint`). Later connections succeed only if the certificate matches.
- A pinned certificate is **never replaced automatically**. If the server shows a different
  certificate, the CLI refuses `--yes` and piped input. You must confirm the new fingerprint, or pass
  it with `--trust-fingerprint`.
- `listen.allowed_cidrs` limits which client addresses can connect. The check runs **before**
  authentication. Connections from the server machine itself (loopback) are always allowed.
- envpin uses the address of the TCP connection. It ignores proxy headers such as
  `X-Forwarded-For`. Behind a reverse proxy, every client looks like the proxy. Set `allowed_cidrs`
  to the proxy's address in that case.
- Over HTTPS, responses carry `Strict-Transport-Security`.

## Web UI

- **Content Security Policy:** `default-src 'self'`, `script-src 'self'`, `object-src 'none'`,
  `base-uri 'none'`, `form-action 'self'`, `frame-ancestors 'none'`, plus same-origin-only rules
  for styles, fonts and connections (images may also be `data:` URLs). The UI loads nothing from third
  parties.
- **No build step, no third-party code.** The UI is plain HTML, CSS and JavaScript, built into the
  binary.
- **Clickjacking:** `X-Frame-Options: DENY`.
- **Caching:** API responses carry `Cache-Control: no-store`.
- **Auto-lock:** the UI logs you out after 15 minutes idle (`session.ui_idle_timeout`).
- **Reveal** writes an audit event. **Copy** clears the clipboard after 20 seconds.

Every response also carries `X-Content-Type-Options: nosniff` and `Referrer-Policy: no-referrer`.

## Shell hook and the CLI

- **Masking is a display rule, not access control.** `show` and `secrets get` mask sensitive values
  on screen. Anyone with read access can still get the clear value through the API, and
  `ep export` writes the clear values to a file. Keep exports safe, and delete them when you
  no longer need them.
- **`ep security off`** shows values in clear text for **this terminal session only**. It asks
  you to confirm. A new terminal starts masked. Run-only tokens never get values.
- **`ep load` never runs code from the server.** The server sends values as JSON. The hook
  builds the shell code itself, and quotes every value for the shell. A spoofed or compromised
  server can at most set variable values, never run commands in your shell.
- **`load` protects your shell.** It never sets `ENVPIN_*` variables (so it cannot turn masking
  off or redirect your token). It never sets variables that change how the shell or the loader runs
  code, such as `PATH`, `LD_*`, `DYLD_*`, `PROMPT_COMMAND`, `BASH_ENV`, `IFS` or `PS1`. It never
  overwrites a variable that your shell already had. It skips values too large for the environment.
  Each skipped key produces a warning that names only the key.
- **The hook never writes values to disk.** It captures the output in memory.
- **`ep copy`** puts the value on the clipboard. A detached helper clears the clipboard after 20
  seconds, but only if it still holds that value.
- **`ep notes`** uses a temporary file that only you can read. The file is wiped and deleted when
  the editor closes.
- **Hidden input.** When `ep secrets set` prompts for a value, your input is hidden. A value
  typed on the command line ends up in your shell history and in the process list. Prefer the
  prompt.
- **Service logs never contain secrets.** The first-run admin token and password are always
  written to the owner-only `admin-token.txt` file, and printed as well only when the server runs in
  an interactive terminal.

## Run-only tokens and redaction

A run-only token (`--run-only`) can run commands with secrets. No read route gives it a value. The one exception is the run flow itself: `ep run` fetches the values with that token so it can hand them to the command
(`POST /api/v1/env` with `purpose=run` and `shell=json`, see [the API reference](api.md)). A program
that holds the token and calls that route directly gets the values, so treat a run-only token as
protection against accidental leaks, not as a sandbox for a hostile agent.

- `ep run` and the MCP `run_with_secrets` tool give the values to **one child process**. They
  never print them, write them to disk, or put them on a command line.
- Every other endpoint that returns values answers `403` to a run-only token. `get_secret` and `read_note`
  refuse it too.
- **Redaction** scans the command's stdout and stderr for the exact values of sensitive secrets, and
  replaces each match with `[REDACTED:KEY]`. The token itself is redacted the same way.

Limits of redaction:

- It is **best effort**. It only matches exact values.
- It does not catch a value that the command **encodes or transforms**, such as base64, URL encoding,
  reversed text, or a value split and re-joined.
- Values **shorter than 4 bytes** are not redacted. Redacting such short strings would damage normal
  output.
- Redaction can be slow on hostile output. See [Known limitations](#known-limitations).

See [AI agents](ai-agents.md#limits) for how to use these tools safely.

## Audit log

Every read, reveal, write, delete, login, token change, backup, restore, load, run and agent call is
recorded with:

- the time,
- the user and the token label,
- the client IP address,
- the workspace and key (where it applies),
- the action and the result, and a short detail (for example a count).

The audit log **never contains values or token strings**. Each event is encrypted as a whole. The log
is kept for `audit.retention_days` (90 days by default). Older events are deleted.

Only admins can read the log. Use the web UI (Audit log) or `GET /api/v1/audit`. There is no CLI
command for it. See [REST API](api.md).

## Backups

`ep backup -o <file>` writes one file with all workspaces, items and their history, users,
tokens, settings and the audit log. The file is encrypted with a **backup passphrase**
(Argon2id and AES-256-GCM). The passphrase is the only key, so it does not depend on the master key.

- Anyone with the file and the passphrase can restore everything. Store both safely, and in separate
  places.
- The file works on any envpin server. Restore a backup on a new machine with `ep restore`.
- A restore **replaces all data**: users, tokens, items, history, settings and the audit log. Your
  current token may stop working after a restore. See the [CLI reference](cli.md#envpin-restore-file).
- A wrong passphrase or a damaged file changes nothing.

Make backups regularly. A backup of the data file alone is not enough: you also need the master key,
or its password.

## Known limitations

These limits are known. Some are in the design, and some are open work.

| Limitation | What it means for you |
| --- | --- |
| **Replay of an older version (L2).** Someone who can write to the data file can put back an older, validly encrypted version of one item. They can also restore an older copy of the whole file. Moving records and editing metadata are detected. | Protect the data file with its file permissions and your backups. Do not share write access to the data directory. |
| **Redaction can be slow on hostile output (L1).** Output that repeats long secret prefixes can take seconds to scan. Normal output is fast: about 0.18 s for 10 MB with 200 secrets. | A hostile command can slow `ep run`. Run only commands you trust. |
| **Some install paths not yet tested end to end (L4).** `ep server install` has been run for real on Windows in its default form (start at sign-in). The Windows service (`--system`), the Linux systemd units and the macOS launchd agent have unit tests of the generated files and a dry run, not a real install and start by the maintainers. | Test `ep server install` on a machine you can rebuild. Check with `ep server status` that the server runs, and that you can read the logs. |
| **PowerShell `$?` after a failed command (L5).** Once the hook is loaded, `ep` is a function. So `$?` is `True` after any failed envpin command, hooked or not (for example `secrets get` or `run`), in Windows PowerShell 5.1 and PowerShell 7. `$LASTEXITCODE` always holds the real exit code. | In PowerShell scripts, test `$LASTEXITCODE`, not `$?`: `ep secrets get NOPE; if ($LASTEXITCODE -ne 0) { ... }`. See [Load and unload](cli.md#envpin-load). |
| **Killing `ep run` with SIGKILL (L7).** If `ep run` itself is killed with SIGKILL, Linux kills the direct child, but grandchildren keep running. On macOS and Windows the child keeps running. | Stop commands with a normal signal (Ctrl+C or SIGTERM) so `ep run` can stop the child. See [Run a command with secrets](cli.md#run-a-command-with-secrets). |
| **Long audit fields are clipped (L8).** Audit fields are clipped to 128 characters. An exact `key=` filter on a longer key finds nothing. | Filter by user, action or time instead, and look for the key in the results. See [Audit log](api.md#audit-log). |
| **`install.sh` with `wget` (L6).** Without `curl`, the script falls back to `wget`, which can follow an HTTPS to HTTP redirect. The SHA-256 check still runs. | Install `curl`, or use the manual install with signature check. See [Install](install.md). |
| **PowerShell 5.1 and non-ASCII piped text (L9).** With the default `$OutputEncoding`, PowerShell 5.1 turns non-ASCII characters in piped text into `?` before envpin reads them. envpin cannot detect this. | Set `$OutputEncoding` to UTF-8, use the hidden prompt, or use PowerShell 7. See [`secrets set`](cli.md#envpin-secrets-set-key-value). |
| **bash pipelines and `$(...)` (L10).** In bash, `load`, `unload` and `security` used in a pipeline or in `$(...)` run in a subshell and do not change your terminal. The hook prints a warning. | Use `--yes` or a here-string instead of a pipe. See [`security`](cli.md#envpin-security). zsh runs the last pipeline element in the current shell. |
| **Redaction does not cover short values.** Values under 4 bytes are not redacted (D12). | Do not use very short secrets (such as a 3-character PIN) with agents or `run`. |
| **Password mode needs the password at start.** A service cannot ask for it. | Set `ENVPIN_MASTER_PASSWORD` in the service, or use keyfile mode. |
| **Not in v1.** Single sign-on, dynamic secrets (generated database credentials), replication, clustering, a Docker image, and a Unix socket or named pipe. | Plan for these outside envpin. |

## Hardening checklist

- Keep the server on `127.0.0.1` unless you need remote access. For remote access, turn on TLS and
  set `allowed_cidrs`.
- Keep the master key file on a different disk or machine from the data file, or use password mode.
- Store the admin token and web password in a password manager. Then delete `admin-token.txt`.
- Give each agent its own user, one workspace and a run-only token with a short TTL. Revoke it when
  you are done.
- Keep `mcp.allow_run` off, or set a narrow `run_allowlist`. Never leave the list empty when
  `allow_run` is on.
- Use a separate, non-admin user token for day-to-day work. Keep the admin token for admin tasks only.
- Make backups regularly. Store the backup, the key file (or password) and the passphrase apart.
- Keep envpin up to date. Run `ep show version` after each upgrade.
- Keep `audit.retention_days` at a length that fits your review needs.

## Reporting

Report vulnerabilities privately through GitHub Security Advisories. Do not open a public issue. See
[SECURITY.md](../SECURITY.md) for the process, the supported versions and the response times.

Advisory form: <https://github.com/kernelv5/envpin/security/advisories/new>
