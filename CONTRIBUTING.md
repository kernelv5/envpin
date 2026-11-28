# Contributing to envpin

Thank you for helping. envpin is a self-hosted secrets service. Its users trust it with their
passwords, so we keep changes small, tested and reviewed.

Please read the [Code of Conduct](CODE_OF_CONDUCT.md) first. To report a security problem, do
**not** open an issue or a pull request. Read [SECURITY.md](SECURITY.md) instead.

Contents:

- [Ways to help](#ways-to-help)
- [Development setup](#development-setup)
- [Build and test](#build-and-test)
- [Lint and vulnerability checks](#lint-and-vulnerability-checks)
- [Project layout](#project-layout)
- [Working rules](#working-rules)
- [Commit messages](#commit-messages)
- [Pull requests](#pull-requests)
- [License](#license)

## Ways to help

- **Report a bug.** Use the bug report form. Include the output of `ep show version`.
- **Suggest a feature.** Use the feature request form first. Discuss it before you write code. Large
  changes need an agreed design.
- **Improve the docs.** Fix a wrong flag, add a missing example, or make a step clearer. The docs live
  in `docs/`, `README.md` and the root Markdown files.
- **Send code.** Start with an open issue, or ask on the issue first if you plan a large change.

Keep to the scope of the product. The product scope is in [SPEC.md](SPEC.md). Non-goals for v1 are
listed in its section 1: no Docker image yet, no clustering, no dynamic secrets, no SSO.

## Development setup

You need:

| Tool | Version | Why |
| --- | --- | --- |
| Go | 1.27 or newer (see `go.mod`) | Build and test |
| Git | any recent | Clone, version stamping |
| GNU make | any | Optional. Wraps the commands below on Linux and macOS. |
| golangci-lint | v2 (CI uses v2.15) | `make lint` |
| Node.js | 22 | Web UI unit tests only |
| bash and zsh | any | Shell hook tests |
| Python 3, `sh`, `tar`, `curl` | any | Installer tests only |
| GoReleaser | v2 | Snapshot release builds only (`make snapshot`) |

Get the source:

```sh
git clone https://github.com/kernelv5/envpin.git
cd envpin
go version          # should print go1.27 or newer
```

Run the binary from the source tree without touching your real config or data. Point the envpin
variables at a temp folder first. Do not change `HOME` or `USERPROFILE`: the Go module cache lives
under them.

```sh
export TMP_ET=$(mktemp -d)
export ENVPIN_CONFIG="$TMP_ET/envpin-server.yaml" ENVPIN_CLIENT_CONFIG="$TMP_ET/client.yaml"
export ENVPIN_STORAGE_DATA_DIR="$TMP_ET/data" ENVPIN_UNLOCK_KEY_FILE="$TMP_ET/master.key"
go run ./cmd/ep server run --port 7800
```

On Windows (PowerShell):

```powershell
$tmp = Join-Path $env:TEMP ("envpin-dev-" + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tmp | Out-Null
$env:ENVPIN_CONFIG = "$tmp\envpin-server.yaml"; $env:ENVPIN_CLIENT_CONFIG = "$tmp\client.yaml"
$env:ENVPIN_STORAGE_DATA_DIR = "$tmp\data"; $env:ENVPIN_UNLOCK_KEY_FILE = "$tmp\master.key"
go run .\cmd\ep server --port 7800
```

Never put a real token or a real secret into the repository. Use `epk_...` and `s3cr3t-value` in
examples and tests.

## Build and test

Linux and macOS, with `make`:

| Target | What it runs |
| --- | --- |
| `make build` | Builds `./ep` with version information (`CGO_ENABLED=0`) |
| `make test` | `go vet ./...` and `go test ./...` |
| `make race` | `go test -race ./...` (needs cgo and a C compiler) |
| `make lint` | `golangci-lint run ./...` |
| `make vuln` | `govulncheck` on all packages (pinned, fetched on demand) |
| `make snapshot` | Local GoReleaser build in `dist/`. No signing, no publishing. |
| `make clean` | Removes `dist/` and the local binaries |

Windows has no `make` by default. Run the same commands directly:

```powershell
go build -o ep.exe ./cmd/ep
go vet ./...
go test ./...
```

Test suites:

| Suite | Command | Notes |
| --- | --- | --- |
| Go unit tests | `go test ./...` | All platforms. Windows runs without cgo. |
| Race detector | `go test -race ./...` | Linux and macOS. Not run on Windows in CI. |
| Shell hook tests | `go test -race -count=1 -v ./test/shell/` | Needs `bash` and `zsh`. PowerShell 5.1 and `pwsh` run too when installed. A missing shell is a skip. In CI, a skipped bash or zsh is a failure. |
| Web UI unit tests | `node --test web/static/js/test/*.test.mjs` | Node 22. No npm packages are needed. |
| Install script tests (Linux, macOS) | `sh scripts/test-install.sh` | Builds a fake release, serves it on 127.0.0.1, and runs `install.sh` in temp folders. Needs `go`, `tar`, `sha256sum` or `shasum`, `python3` and `curl`. |
| Install script tests (Windows) | `powershell -NoProfile -ExecutionPolicy Bypass -File scripts\test-install.ps1` | Runs `install.ps1` in fresh `powershell.exe` processes. Pass `-IncludePathTest` to also test the user `PATH` change (the test restores it). |

New tests must use temp folders. They must not write to your real home folder, your real
`%APPDATA%`, or your real `PATH`.

Add a test for every bug fix. Add tests for crypto, auth, unlock and shell quoting changes. These
areas need the most care.

## Lint and vulnerability checks

- `make lint` runs golangci-lint v2 with `.golangci.yml`. The run must report **0 issues**.
  Fix the cause. A `//nolint` comment is allowed only for a verified false positive, and it must
  give a reason.
- `make vuln` runs govulncheck. CI runs it too.
- The lint config does not check formatting. Run `gofmt -l .` before you commit, and fix any file
  it lists (`gofmt -w <file>`).

## Project layout

The main packages are listed here. [docs/architecture.md](docs/architecture.md) explains the
contracts between them.

```text
cmd/ep          main(): os.Exit(cli.Execute())
internal/version     version, commit, API version, min CLI version
internal/crypto      AES-256-GCM, Argon2id, key files, password generator
internal/secfile     owner-only files and folders (0600/0700, Windows access lists)
internal/unlock      keyfile and password unlock, rekey
internal/auth        tokens, password hashes, permissions, rate limit, sessions, first run
internal/shellquote  safe quoting for shell code (bash, zsh, PowerShell)
internal/mask        display masking rule
internal/store       encrypted store (bbolt): workspaces, items, versions, users, tokens, audit
internal/config      server config (default < file < env < flag) and client config
internal/server      listener, TLS (including self-signed), CIDR filter, headers, service entry
internal/wire        JSON request and response types shared by api, mcp and client
internal/api         REST handlers under /api/v1
internal/mcp         MCP endpoint at /mcp
internal/redact      streaming exact-match redaction
internal/audit       audit events, query, retention
internal/client      Go HTTP client for the API (used by the CLI)
internal/cli         cobra commands, shell hooks, masking, run, clipboard
internal/service     systemd, launchd and Windows service installs
internal/dotenv      .env parsing for import
web/                 embedded web UI (plain HTML, CSS and JavaScript, no build step)
api/openapi.yaml     OpenAPI 3 description of the REST API
scripts/             install.sh, install.ps1 and their tests
test/                QA and end-to-end scripts (not part of `go test ./...`)
docs/                user docs (install, CLI, API, agents, security)
```

Each CLI command group lives in its own file under `internal/cli` and registers itself from an
`init()` function. Add a command in a new file. Do not edit `root.go` for it.

## Working rules

- **Read the spec first.** [SPEC.md](SPEC.md) is the product truth. If the code and the spec
  disagree, the spec wins, and we fix one of them in the same pull request.
- **API changes** need three updates in the same pull request: `internal/wire` (the types),
  `api/openapi.yaml` (the description), and `docs/api.md` (the overview). Breaking changes need a new
  major API version.
- **Values never leak.** Secret values, tokens and passwords must never appear in logs, error
  messages, the audit log or test output. Error messages may name a key, never its value.
- **Owner-only files.** Anything that holds secrets is written with `internal/secfile`. Do not use
  `os.WriteFile` with loose permissions for them.
- **Keep dependencies small.** `go.mod` lists the direct dependencies. Do not add one without a
  discussion in an issue first. Prefer the standard library.
- **Web UI.** No build step, no npm packages, no third-party scripts. The Content Security Policy
  must stay strict.
- **Scripts.** `scripts/install.sh` is POSIX `sh`. It must pass `sh -n` and run on Linux and macOS.
  `scripts/install.ps1` must run on Windows PowerShell 5.1. `.ps1` files use CRLF line endings
  (set by `.gitattributes`).
- **Docs.** Plain, short sentences. Examples must be copy-paste ready and work on Linux, macOS and
  Windows. Check every flag with `ep <command> --help`. Never document a flag that does not
  exist.
- **Security-sensitive changes** (crypto, auth, unlock, shell quoting, redaction, run-only rules)
  need an extra reviewer. Say so in the pull request.

## Commit messages

Use the Conventional Commits style. The first line is `type: summary`, in the imperative mood, up
to 72 characters:

```text
fix: refuse to load a value that is larger than the environment allows
docs: add the agent setup steps
test: cover the masking rule for values of 12 characters
```

Common types: `feat`, `fix`, `docs`, `test`, `refactor`, `ci`, `chore`. Add a body when the reason is
not obvious. Explain why the change is needed, not only what it does.

## Pull requests

1. Fork the repository and create a branch from `main`.
2. Make a small, focused change. Split unrelated changes into separate pull requests.
3. Add or update tests. Add a line to the `[Unreleased]` section of [CHANGELOG.md](CHANGELOG.md).
4. Run the checks: `go vet ./...`, `go test ./...`, `go test -race ./...` (Linux or macOS),
   `make lint`, and the shell or script suites if you touched them.
5. Open the pull request and fill in the template checklist.

Maintainers review every pull request. A reviewer may ask for changes. Please answer review comments
in the same pull request.

## License

envpin is licensed under the [Apache License 2.0](LICENSE). By submitting a contribution, you agree
that it is licensed under the same license.
