# REST API

The envpin REST API is JSON over HTTP or HTTPS. It lives under `/api/v1`. The CLI and the web UI
use only this API, so anything they can do, a script can do.

The full, machine-readable description is the OpenAPI 3 file
[`api/openapi.yaml`](../api/openapi.yaml). The server also serves it at
`/api/v1/openapi.yaml`. This page gives the overview, the rules and some working examples.

Contents:

- [Base URL](#base-url)
- [Authentication](#authentication)
- [Errors](#errors)
- [Run-only tokens](#run-only-tokens)
- [Rate limit](#rate-limit)
- [Versioning and headers](#versioning-and-headers)
- [Endpoints](#endpoints)
- [Examples](#examples)

## Base URL

```text
http://127.0.0.1:7700/api/v1
https://server.example.com:7700/api/v1     (when TLS is on)
```

Examples in this page use this shell variable:

```sh
export S=http://127.0.0.1:7700
```

Use `https://` when TLS is on. For a self-signed certificate, see
[Security](security.md#transport) for how the CLI pins it. `curl` needs `--cacert` for a
self-signed certificate.

## Authentication

Two ways to authenticate. Use the first one for scripts and agents.

### Bearer token

Send the token in the `Authorization` header:

```http
Authorization: Bearer epk_...
```

Tokens start with `epk_`. Create one with `ep token create` or
`POST /api/v1/tokens`. The token is shown once. The server stores only its SHA-256 hash.

### Web session (cookie and CSRF token)

The web UI uses a session cookie. Scripts can use it too.

1. `POST /api/v1/auth/login` with the username and the web UI password. The server sets the
   `envpin_session` cookie (HttpOnly, SameSite=Strict, and Secure on HTTPS). The response also
   contains a `csrf_token`.
2. For every `POST`, `PUT` and `DELETE` that uses the cookie, send the CSRF token in the
   `X-CSRF-Token` header. A missing or wrong token gets `403`.
3. The session ends after the idle timeout (15 minutes by default, `session.ui_idle_timeout`).
   `POST /api/v1/auth/logout` ends it at once.

`GET /api/v1/auth/session` returns the user, the CSRF token and the idle timeout. Only web sessions
can call it. A token gets `403`.

### Who can call what

| Role | Scope |
| --- | --- |
| No credentials | `health`, `version`, `openapi.yaml`, `auth/login` |
| Any token or session | `ping`, `workspaces` (only the ones you can see) |
| Web session only | `auth/logout`, `auth/session` (a token gets `403`) |
| Read grant | Items: list, get, versions, export, `env` (for `load`) |
| Read-write grant | Items: put, delete, rollback, import |
| Admin | Workspaces, users, grants, all tokens, settings, server info, audit, backup, restore |

A token can be narrowed to some workspaces, read-only, or run-only. A narrowed token is never an
admin, even if its user is one.

Workspaces you cannot see return `404`, so the API does not reveal that they exist.

## Errors

Every error has one JSON shape:

```json
{"error":{"code":"forbidden","message":"run-only tokens cannot read values"}}
```

| HTTP status | `code` | Meaning |
| --- | --- | --- |
| 400 | `bad_request` | The request is not valid (bad JSON, bad field, bad name) |
| 401 | `unauthorized` | Missing, invalid, expired or revoked credentials |
| 403 | `forbidden` | Authenticated, but not allowed (wrong role, read-only, run-only, or a missing CSRF token) |
| 404 | `not_found` | Not found, or not visible to you |
| 405 | `method_not_allowed` | The path exists, but not for this method. The `Allow` header lists the methods that work. |
| 409 | `conflict` | The change clashes with existing data |
| 413 | `too_large` | Request body too large (see [Limits](#limits)) |
| 429 | `rate_limited` | Too many failed logins or tokens (see [Rate limit](#rate-limit)) |
| 500 | `internal` | Server error. Details stay in the server log. |

Messages never contain secret values.

### Limits

| What | Limit | Over the limit |
| --- | --- | --- |
| JSON request body (most endpoints) | 64 KiB | `413 too_large` |
| `PUT` item request body | 8 MiB | `413 too_large` |
| Item value | 1 MiB | `400 bad_request` |
| `POST /import` body | 16 MiB | `413 too_large` |
| `POST /restore` body | 64 MiB | `413 too_large` |
| Backup passphrase | 8 to 1024 characters, no leading or trailing space, no control characters | `400 bad_request` |
| `GET /audit` `limit` | Default 200, maximum 1000 | A value above 1000 is lowered to 1000. `0`, a negative number or a non-number gives `400 bad_request`. |

`HEAD` works on every `GET` path, with the same headers and no body.

## Run-only tokens

A token created with `run_only: true` can run commands with secrets, but no read route returns them to it. The run flow below is the one exception.

- Every endpoint that returns values answers `403`. That includes `GET` items (even with
  `mask=true`), item versions, and export. Listing items with `GET /items` is also `403`.
- The one value path is `POST /api/v1/env` with `"purpose": "run"` and `"shell": "json"`. The
  `ep run` command uses it to put the values into one child process.
- Any other `POST /api/v1/env` call from a run-only token gets `403`.
- To find out which keys exist, a run-only agent uses the MCP `list_items` tool. It returns keys,
  tags and types, never values. See [AI agents](ai-agents.md).

## Rate limit

The server counts failed authentication attempts per client IP (per /64 for IPv6).

- After 10 failures in one minute, the IP gets `429 rate_limited` until the minute passes.
- Invalid tokens and failed logins count.
- Expired or stale session cookies and CSRF failures do not count. This keeps an old browser tab
  from locking you out.

## Versioning and headers

- The API version is in the path: `/api/v1`. A breaking change means a new major version, such as
  `/api/v2`.
- Every response carries the `X-Envpin-Version` header with the server version.
- `GET /api/v1/version` returns `server`, `api`, `min_cli` and the TLS state. The CLI warns when it is
  older than `min_cli`, or when the major versions differ.
- Security headers: `Content-Security-Policy`, `X-Frame-Options: DENY`,
  `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, and `Cache-Control: no-store` on
  the API. `Strict-Transport-Security` is sent over HTTPS.

## Endpoints

Paths are relative to `/api/v1`. The full schema of each one is in
[`api/openapi.yaml`](../api/openapi.yaml).

| Method | Path | Purpose | Who |
| --- | --- | --- | --- |
| GET | `/health` | Liveness: `{"status":"ok"}` | anyone |
| GET | `/version` | Server version, API version, `min_cli` | anyone |
| GET | `/openapi.yaml` | This API description | anyone |
| GET | `/ping` | Token check: user, role, token label, server time | token or session |
| POST | `/auth/login` | Web login. Sets the session cookie. | anyone |
| POST | `/auth/logout` | Ends the session | session (a token gets `403`) |
| GET | `/auth/session` | Current user, CSRF token, idle timeout | session |
| GET | `/workspaces` | Workspaces you can see | any |
| POST | `/workspaces` | Create a workspace | admin |
| DELETE | `/workspaces/{ws}` | Delete a workspace (`?force=true` to delete items too) | admin |
| GET | `/workspaces/{ws}/items` | List items (`tag`, `type`, `search`, `mask`) | read |
| GET | `/workspaces/{ws}/items/{key}` | One item (`mask` or `reveal`) | read |
| PUT | `/workspaces/{ws}/items/{key}` | Create or update an item | read-write |
| DELETE | `/workspaces/{ws}/items/{key}` | Delete an item | read-write |
| GET | `/workspaces/{ws}/items/{key}/versions` | Version history (last 10) | read |
| POST | `/workspaces/{ws}/items/{key}/rollback` | Restore a version as a new version | read-write |
| POST | `/workspaces/{ws}/import` | Import a `.env` or JSON body (`overwrite`, `tag`, `format`) | read-write |
| GET | `/workspaces/{ws}/export` | Clear-text export (`format`, `tag`, `type`) | read |
| POST | `/env` | Secrets for `load` (shell code) or `run` (JSON) | read, or run for `purpose: run` |
| GET | `/users` | List users | admin |
| POST | `/users` | Create a user | admin |
| DELETE | `/users/{id}` | Delete a user and their tokens | admin |
| POST | `/users/{id}/password` | Set a web UI password | admin |
| GET | `/users/{id}/grants` | List workspace grants | admin |
| POST | `/users/{id}/grants` | Grant read or read-write on a workspace | admin |
| DELETE | `/users/{id}/grants/{ws}` | Revoke a grant | admin |
| GET | `/tokens` | List tokens (admin: all; others: their own) | admin, or a user's own tokens; a narrowed token gets `403` |
| POST | `/tokens` | Create a token (returned once) | admin, or for yourself; a narrowed token gets `403` |
| DELETE | `/tokens/{id}` | Revoke a token | admin or owner |
| GET, PUT | `/settings` | Read or change settings | admin |
| GET | `/server` | Server information | admin |
| GET | `/audit` | Audit log (`since`, `until`, `user`, `token`, `workspace`, `key`, `action`, `result`, `limit`) | admin |
| POST | `/backup` | Encrypted backup download | admin |
| POST | `/restore` | Restore a backup. Replaces all data. | admin |

The MCP endpoint `POST /mcp` is also in the OpenAPI file. It uses JSON-RPC over HTTP. See
[AI agents](ai-agents.md#route-a-mcp-endpoint).

Path segments such as `{key}` must be URL-escaped. A note called `Prod runbook` is
`Prod%20runbook`.

## Examples

These examples use `curl`. They work on Linux, macOS, and Windows (`curl.exe` in PowerShell).

### Windows and PowerShell

PowerShell mangles quotes inside inline JSON that is passed to `curl.exe`. Write the JSON to a file,
and send it with `--data-binary "@file.json"`:

```powershell
$S = 'http://127.0.0.1:7700'
$tok = $env:ENVPIN_TOKEN
Set-Content -Path body.json -Value '{"value":"s3cr3t-value","type":"secret","sensitive":true,"tags":["backend"]}' -NoNewline
curl.exe -s -X PUT -H "Authorization: Bearer $tok" -H "Content-Type: application/json" --data-binary "@body.json" "$S/api/v1/workspaces/dev/items/DB_PASSWORD"
```

The `Invoke-RestMethod` cmdlet also works. The examples below use `curl`.

### Health, version and token check

```sh
curl -s "$S/api/v1/health"
# {"status":"ok"}

curl -s "$S/api/v1/version"

curl -s -H "Authorization: Bearer $ENVPIN_TOKEN" "$S/api/v1/ping"
```

### List items with tags

Tags are AND. Only items that carry every tag are returned. `mask=true` replaces sensitive values
with a masked form, so the listing never carries clear values.

```sh
curl -s -H "Authorization: Bearer $ENVPIN_TOKEN" \
  "$S/api/v1/workspaces/dev/items?tag=backend&tag=postgres&type=secret&mask=true"
```

### Get one item

```sh
curl -s -H "Authorization: Bearer $ENVPIN_TOKEN" \
  "$S/api/v1/workspaces/dev/items/DB_PASSWORD"
```

The response carries the clear value (to a token that may read it; a run-only token gets `403`).
Add `?mask=true` to get the masked form instead. `?reveal=true` also returns the clear value and
records the read as a `reveal` event in the audit log; the web UI uses it when a person clicks the
eye icon.

### Create or update a secret

```sh
curl -s -X PUT \
  -H "Authorization: Bearer $ENVPIN_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"value":"s3cr3t-value","type":"secret","sensitive":true,"tags":["backend","postgres"],"description":"Main Postgres"}' \
  "$S/api/v1/workspaces/dev/items/DB_PASSWORD"
```

The server returns `201` when it creates the item, and `200` when it updates it. A plain value has
`"sensitive": false`.

### Delete, history and rollback

```sh
curl -s -X DELETE -H "Authorization: Bearer $ENVPIN_TOKEN" \
  "$S/api/v1/workspaces/dev/items/OLD_KEY"

curl -s -H "Authorization: Bearer $ENVPIN_TOKEN" \
  "$S/api/v1/workspaces/dev/items/DB_PASSWORD/versions?mask=true"

curl -s -X POST \
  -H "Authorization: Bearer $ENVPIN_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"version":2}' \
  "$S/api/v1/workspaces/dev/items/DB_PASSWORD/rollback"
```

### Run flow for an agent (run-only token)

`POST /api/v1/env` with `"purpose": "run"` and `"shell": "json"` returns the secrets for one child
process. Expired secrets are not returned. The `ep run` command uses this call.

```sh
curl -s -X POST \
  -H "Authorization: Bearer $ENVPIN_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"workspace":"dev","tags":["backend"],"shell":"json","purpose":"run"}' \
  "$S/api/v1/env"
```

The response has a `vars` list. Only your script should hold these values. Do not print them.

A run-only token that asks for `shell: bash` (or `purpose: load`) gets `403`. A user token with
read access can use `shell: bash`, `zsh` or `powershell`. The response then has a `script` field
with shell code. The ep hook does not run that field. It builds its own code from the JSON
values. Use `shell: json` in your own tools.

### Log in with the web session, then write

```sh
# 1. log in; the cookie goes to cj.txt, and the response has csrf_token
curl -s -c cj.txt -H "Content-Type: application/json" \
  -d '{"username":"admin","password":"<web password from admin-token.txt>"}' \
  "$S/api/v1/auth/login"

# 2. write with the cookie and the CSRF token
CSRF=$(curl -s -b cj.txt "$S/api/v1/auth/session" | jq -r .csrf_token)
curl -s -X PUT -b cj.txt \
  -H "X-CSRF-Token: $CSRF" -H "Content-Type: application/json" \
  -d '{"value":"s3cr3t-value","type":"secret","sensitive":true}' \
  "$S/api/v1/workspaces/dev/items/API_TOKEN"

# 3. log out
curl -s -X POST -b cj.txt -H "X-CSRF-Token: $CSRF" "$S/api/v1/auth/logout"
```

The examples use `jq`. Install it, or copy the value of `csrf_token` by hand.

### Create a run-only token for an agent

Admin only. The response contains the token once, in the `token` field.

```sh
curl -s -X POST \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"user":"ai-agent","workspaces":["dev"],"run_only":true,"ttl":"24h","label":"claude-code laptop"}' \
  "$S/api/v1/tokens"
```

Revoke it by its `id` (the `tok_...` value from the list):

```sh
curl -s -X DELETE -H "Authorization: Bearer $ADMIN_TOKEN" "$S/api/v1/tokens/tok_..."
```

### Audit log

Admin only. Newest first. Events never contain values or tokens. Audit fields are clipped to 128
characters, so an exact `key=` filter on a longer key finds nothing.

```sh
curl -s -H "Authorization: Bearer $ADMIN_TOKEN" \
  "$S/api/v1/audit?action=read&result=ok&limit=50"

curl -s -H "Authorization: Bearer $ADMIN_TOKEN" \
  "$S/api/v1/audit?user=ai-agent&since=2026-11-25T00:00:00Z"
```

### Export

Admin or read access. The response is clear text. Store it carefully.

```sh
curl -s -H "Authorization: Bearer $ENVPIN_TOKEN" \
  "$S/api/v1/workspaces/dev/export?format=env" -o dev.env
```

### Backup and restore

Admin only. The backup is encrypted with the passphrase in the JSON body.

```sh
curl -s -X POST \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"passphrase":"<backup passphrase>"}' \
  "$S/api/v1/backup" -o envpin.etb
```

Restore sends the file as the raw body and the passphrase in a header. This replaces all data:

```sh
curl -s -X POST \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H "X-Backup-Passphrase: <backup passphrase>" \
  -H "Content-Type: application/octet-stream" \
  --data-binary "@envpin.etb" \
  "$S/api/v1/restore"
```

A wrong passphrase returns `400` and changes nothing.
