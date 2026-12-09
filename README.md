<p align="center">
  <img src="docs/assets/logo.svg" alt="envpin" width="384">
</p>

<p align="center"><strong>Your local vault for env vars, AI agent credentials and private notes.</strong></p>

<p align="center">
  <a href="https://github.com/kernelv5/envpin/actions/workflows/test.yml"><img src="https://github.com/kernelv5/envpin/actions/workflows/test.yml/badge.svg" alt="Build status"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/kernelv5/envpin" alt="Go version"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/kernelv5/envpin" alt="License: Apache-2.0"></a>
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> ·
  <a href="#usage">Usage</a> ·
  <a href="#use-with-ai-agents">AI agents</a> ·
  <a href="#documentation">Documentation</a> ·
  <a href="#security">Security</a> ·
  <a href="#faq">FAQ</a>
</p>

<!-- A demo recording (demo.gif, made with docs/assets/demo.sh) goes here. -->

envpin is an open-source, self-hosted secrets service. One encrypted store loads credentials
into your terminal, gives AI agents safe access, and keeps your personal notes. It ships as one
Go binary with a server, a command line, a web UI and an MCP endpoint. The command is `ep`.

## Why envpin?

- 📋 **Environment exports.** You paste `export` lines from a notepad into every new session.
- 🤖 **Agent credentials.** Agents will not take secrets directly, so you write them to a file and they sit there in plain text.
- 🗒️ **Personal secrets.** Your personal passwords and notes have no safe, local home.

## Features

<table>
  <tr>
    <td align="center" width="33%">🔐<br><b>Encrypted at rest</b><br>AES-256-GCM on every value, note and description.</td>
    <td align="center" width="33%">🗂️<br><b>Workspaces</b><br>Keep <code>dev</code>, <code>staging</code> and <code>prod</code> apart. One is always selected.</td>
    <td align="center" width="33%">🏷️<br><b>Tags and types</b><br>Filter by tags (all must match). Items are secrets or notes.</td>
  </tr>
  <tr>
    <td align="center" width="33%">🤖<br><b>AI-agent ready</b><br>MCP endpoint and run-only tokens. Agents use secrets without the values showing up in their output.</td>
    <td align="center" width="33%">🌐<br><b>Web UI</b><br>Browse, edit, see history, manage users and read the audit log.</td>
    <td align="center" width="33%">💻<br><b>Cross-platform</b><br>One binary for Linux, macOS and Windows. Nothing else to install.</td>
  </tr>
</table>

## Quick start

### Install

**New to envpin?** Follow the step-by-step guide for your system. It shows what to type, what you
should see and how far along you are: [Windows](docs/install-windows.md) | [macOS](docs/install-macos.md) |
[Linux](docs/install-linux.md).

Install envpin with one command. Linux or macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/kernelv5/envpin/main/scripts/install.sh | sh
```

Windows (PowerShell, not as administrator):

```powershell
irm https://raw.githubusercontent.com/kernelv5/envpin/main/scripts/install.ps1 | iex
```

The installer picks the latest release. To install a specific version, set `ENVPIN_VERSION`
first (`1.2.0` and `v1.2.0` both work):

```sh
curl -fsSL https://raw.githubusercontent.com/kernelv5/envpin/main/scripts/install.sh | ENVPIN_VERSION=1.2.0 sh
```

```powershell
$env:ENVPIN_VERSION = '1.2.0'
irm https://raw.githubusercontent.com/kernelv5/envpin/main/scripts/install.ps1 | iex
```

To upgrade later, run `ep upgrade` (see [Upgrade](#upgrade) below). `ep --version` prints the
version you have. More options are in the [install guide](docs/install.md).

### Upgrade

One command upgrades envpin. It is safe to run at any time.

**Step 1. Upgrade.**

```sh
ep upgrade
```

It shows what it will do and asks `Upgrade now? [y/N]`. Type `y` and press Enter. Then it does
everything by itself: it downloads the new version and checks it, stops the server if it runs on
this computer, makes a backup (the program, your secrets database, master key and settings),
replaces the program and starts the server again. You should see:

```text
The server is running envpin 1.3.0.

Done. envpin is now 1.3.0.

A backup of envpin 1.2.0 is kept in ...
  Something wrong?       Go back with:       ep upgrade --rollback
  Everything works?      Delete the backup:  ep upgrade --clean
```

If the server does not start with the new version, `ep upgrade` puts the old version back by
itself and tells you so.

**Step 2. Check.** Open a new terminal and run `ep --version` and `ep ping`. You should see the
new version and `status: ok`.

**Step 3. Finish.** When everything works, delete the backup:

```sh
ep upgrade --clean
```

Something wrong after an upgrade? Go back to the version you had, with its data:

```sh
ep upgrade --rollback
```

Secrets you added or changed after the upgrade are lost when you roll back.

- `ep upgrade --check` only tells you whether a newer version exists.
- A server on another computer is not changed: run `ep upgrade` on that computer too.
- `ep upgrade` came with 1.3.0. On an older version, run the one-line installer once instead;
  from then on, use `ep upgrade`.

### Build from source

To build `ep` yourself you need [Go](https://go.dev/dl/) 1.27 or newer.

```sh
git clone https://github.com/kernelv5/envpin.git
cd envpin
go build -o ep ./cmd/ep        # on Windows: go build -o ep.exe ./cmd/ep
```

Move `ep` (or `ep.exe`) to a folder on your `PATH`, for example `~/.local/bin`.

### First run

Do these steps once, in order. Each step shows the command, what you should see, and what to
do if you see something else. On Windows use PowerShell; on Linux and macOS use the terminal.

**Step 1. Check that `ep` is found.** Open a **new** terminal window (the installer changed
your `PATH`, and windows that were already open do not see it). Then run:

```sh
ep server status
```

You should see `The server is not installed.` at the end. If you see `ep: command not found`
(Linux, macOS) or `The term 'ep' is not recognized` (Windows), close the window and open a new
one. Still not found on Linux or macOS? Add `~/.local/bin` to your `PATH`, as the installer told
you.

**Step 2. Start the server.**

```sh
ep server install
```

You should see `envpin is installed and running.` and a block titled `Your admin credentials`
with an `Admin token` (it starts with `epk_`) and a `Web UI login`. **Copy both into a password
manager now.** You need the token in the next step. They are also saved in `admin-token.txt` in
the data folder (`~/.envpin/data` on Linux and macOS, `%APPDATA%\envpin\data` on Windows); delete
that file once you have saved them. Lost them? `ep server reset-admin` issues new ones.

The server now starts by itself every time you sign in. You do not need to keep a window open,
and you do not need administrator rights.

**Step 3. Connect and log in.**

```sh
ep configure
```

It asks three questions:

1. `Server host [127.0.0.1]:` press **Enter**.
2. `Server port [7700]:` press **Enter**.
3. `Token:` paste the admin token from step 2 and press **Enter**. Nothing appears while you
   paste. That is on purpose: the token is hidden.

You should see `Logged in as admin (admin) on http://127.0.0.1:7700.` If it says the token was
rejected, paste it again, without spaces before or after it. Then check the connection:

```sh
ep ping
```

You should see `status: ok` and `token valid: yes (user admin)`.

**Step 4. Store your first secret.**

```sh
ep secret set DB_PASSWORD s3cr3t-value --tag backend
```

You should see `Created secret "DB_PASSWORD" (version 1) in workspace "default".` To store a
real secret, leave out the value (`ep secret set DB_PASSWORD --tag backend`): `ep` then asks for
it with hidden input, so it does not end up in your shell history. Already have a `.env` file?
`ep import .env --tag backend` stores every line of it at once.

**Step 5. Set up `ep load` in your shell.** `ep load` puts secrets into the terminal you are
working in. A program cannot change the terminal that started it, so envpin adds a small shell
function, the *shell hook*. You add one line to your shell's startup file, once. The commands
below create the file if it is missing and add the line only if it is not there yet, so running
them twice is safe.

Windows (PowerShell). Paste both lines:

```powershell
if (-not (Test-Path $PROFILE)) { New-Item -ItemType File -Path $PROFILE -Force | Out-Null }
if (-not (Select-String -Path $PROFILE -Pattern 'ep shell init' -Quiet)) { Add-Content -Path $PROFILE -Value 'Invoke-Expression (& ep shell init powershell | Out-String)' }
```

Linux or macOS. First find out which shell you use:

```sh
echo $0
```

If it prints `zsh` or `-zsh` (the default on macOS), run:

```sh
grep -qs 'ep shell init' ~/.zshrc || echo 'eval "$(ep shell init zsh)"' >> ~/.zshrc
```

If it prints `bash` or `-bash` on Linux, run:

```sh
grep -qs 'ep shell init' ~/.bashrc || echo 'eval "$(ep shell init bash)"' >> ~/.bashrc
```

If it prints `bash` or `-bash` on macOS, run:

```sh
grep -qs 'ep shell init' ~/.bash_profile || echo 'eval "$(ep shell init bash)"' >> ~/.bash_profile
```

**Close the terminal and open a new one.** The line only takes effect in new windows.

On Windows, if the new window shows a red error with `running scripts is disabled on this
system`, PowerShell blocked your profile. Run this once, answer `Y` if asked, and open a new
window again:

```powershell
Set-ExecutionPolicy -Scope CurrentUser RemoteSigned
```

Windows PowerShell 5.1 (the blue *Windows PowerShell*) and PowerShell 7 (*PowerShell*, `pwsh`)
each have their own profile file. If you use both, do step 5 in each of them.

**Step 6. Load your secrets.** In the new window:

```sh
ep load --tag backend
```

You should see `Loaded 1 secret from workspace "default".` The secret is now set in this
terminal, for example as `$DB_PASSWORD` (Linux, macOS) or `$env:DB_PASSWORD` (Windows). The value
itself is never printed. Run `ep unload` to remove it again.

If you see ``Error: `ep load` needs the ep shell hook, and it is not active in this shell``, the line
from step 5 did not run. Check that you opened a new window, and on Windows that there was no red
error when it opened. Need secrets for a single command only? `ep run -- <command>` works without
the hook.

That is the whole setup.

#### Good to know

- **Server commands.** `ep server status` shows whether the server is running. `ep server stop`
  and `ep server start` control it. To run it in a terminal instead, use `ep server run`.
- **Address and port.** The server listens on `127.0.0.1`, port `7700`. Only this machine can
  reach it. To change the port, edit the server config file (`ep server status` shows where it
  is), then run `ep configure --host <host> --port <port>`.
- **A server on another machine.** Skip step 2. In step 3, type that machine's address and port
  instead of pressing Enter, and paste a token that its admin gave you.
- **Changing the token later.** Run `ep login`.
- **Seeing your secrets.** `ep show` lists them with values masked.
- **Removing envpin.** `ep uninstall` removes the server's auto-start and the program and keeps
  your data. `ep uninstall --purge` also deletes the data. `--dry-run` shows what would go.
  Remove the line from step 5 yourself.

Need another install method, or a machine-wide service? See the
[install guide](docs/install.md).

## Usage

These are the most common commands. Run `ep <command> --help` for every flag, or read the
[CLI reference](docs/cli.md).

```sh
# workspaces (one is always selected; "default" exists from the start)
ep workspace new staging
ep workspace select staging
ep workspace list

# secrets: sensitive by default, shown masked
ep secret set API_KEY s3cr3t-value --tag backend --tag stripe --expires 2027-01-31 --desc "Stripe live key"
ep secret set LOG_LEVEL debug --plain --tag backend   # --plain: shown in clear text
ep secret set DB_PASSWORD s3cr3t-value --tag backend --tag postgres
ep secret set API_KEY s3cr3t-value-2 --tag backend --tag stripe   # a new version
ep secret get API_KEY                                  # prints a masked value, e.g. s3cr********
ep secret history API_KEY
ep secret rollback API_KEY --version 2                 # needs version 2 (the set above)

# list items (tags are AND: every --tag must be on the item)
ep show --type secret --tag backend
ep show --search db

# load into this shell (needs the shell hook), run with secrets, unload
ep load --tag backend --tag postgres
ep unload
ep run --tag backend -- npm test                        # secrets only for this process

# show values in clear text in this terminal only, then mask again
ep security off
ep security on

# copy one value to the clipboard (cleared after 20 seconds; Linux needs wl-clipboard, xclip or xsel)
ep copy API_KEY

# generate a password, optionally save it as a secret
ep generate --length 40 --symbols
ep generate --save DB_PASSWORD

# notes are Markdown and open in your editor ($VISUAL, $EDITOR, or Notepad on Windows)
ep notes add "Prod runbook" --tag ops

# import a .env file, export back (export is clear text, so envpin asks first)
ep import .env --tag imported
ep export --format env -o dev.env

# users and tokens (admin): a token for an AI agent that expires in 24 hours
ep user add ai-agent
ep user grant ai-agent staging --read
ep token create --user ai-agent --workspace staging --run-only --ttl 24h --label "claude-code laptop"

# encrypted backup and restore (admin)
ep backup -o envpin-backup.etb
ep restore envpin-backup.etb
```

## Documentation

- Step-by-step setup: [Windows](docs/install-windows.md), [macOS](docs/install-macos.md),
  [Linux](docs/install-linux.md). Install, check, server, client and `ep load`, with expected output.
- [Install guide](docs/install.md): one-line installers, manual install, first run, services, config.
- [CLI reference](docs/cli.md): every command and flag, masking rules, exit codes.
- [REST API](docs/api.md): authentication, errors, endpoints. The full schema is in
  [`api/openapi.yaml`](api/openapi.yaml).
- [AI agents](docs/ai-agents.md): MCP setup, run-only tokens, agent instructions, limits.
- [Security](docs/security.md): how data is protected, known limitations, hardening.

## Use with AI agents

Give an agent its own user, a token for one workspace, and a short lifetime. The agent can then
use the secrets without the values showing up in what it reads.

There are two routes. Use the one that fits your agent.

**Route A: MCP endpoint.** Point the agent's MCP client at `/mcp` with the token. The token comes
from an environment variable, so it stays out of your project files:

```json
{
  "mcpServers": {
    "envpin": {
      "type": "http",
      "url": "http://127.0.0.1:7700/mcp",
      "headers": { "Authorization": "Bearer ${ENVPIN_TOKEN}" }
    }
  }
}
```

The agent can list keys, and it can run commands with secrets through `run_with_secrets`. That tool
is off by default. Turn it on only with a narrow allowlist. It never returns secret values.

**Route B: CLI.** If MCP is blocked, the agent runs commands in its own terminal:

```sh
export ENVPIN_TOKEN=epk_...          # a run-only token, 24 hours
export ENVPIN_WORKSPACE=staging      # the workspace that token is limited to
ep run --tag backend -- npm test
```

```powershell
$env:ENVPIN_TOKEN = 'epk_...'
$env:ENVPIN_WORKSPACE = 'staging'
ep run --tag backend -- npm test
```

Set `ENVPIN_WORKSPACE` to the workspace your token is limited to. Without it, the CLI uses the
selected workspace (`default` unless you changed it), and a token for another workspace fails with "workspace not found".

The agent sees only the command's output, and envpin replaces secret values in that output with
`[REDACTED:KEY]`. Add this line to the project's `CLAUDE.md` or `AGENTS.md`:

```text
Use `ep run -- <cmd>` for anything needing credentials. Never print or `export` secrets.
```

Full setup, the allowlist rules and revoking are in [AI agents](docs/ai-agents.md).

## FAQ

**How is this different from a `.env` file?**
A `.env` file is plain text. Anyone who can read the file reads every secret, and copies of it
spread into backups and chat logs. envpin encrypts every value on disk, groups secrets
into workspaces and tags, and loads only what you ask for into one shell or one process. The
trade-off: envpin is a server, so it needs to be running. Sharing with a team works only through
one server that everyone can reach. There is no sync between servers.

**How is this different from HashiCorp Vault?**
Vault is a large, multi-user platform. It has policies, dynamic secrets, leases, high availability
and single sign-on. envpin is one binary for one person or a small team, with flat workspaces, tags
and a simple access map. It has no dynamic secrets, no policy language, no clustering and no SSO.
If you need those, use Vault. If you want a safe local vault for your env vars and agents, envpin
is smaller to run.

**Is it safe to give my AI agent a token?**
It is safer than a `.env` file, but it is not risk-free. Use a run-only token: the agent can run
commands with the secrets, and every read route (the web UI, the MCP tools, `secret get`, `show`,
export) refuses to give it a value. The one exception is the run flow itself: `ep run` fetches the values with that token so it can hand them to the command, so a
run-only token is a guard against accidental leaks, not a sandbox for a hostile agent. Give the token one
workspace, a 24-hour lifetime, and a user of its own. Keep `run_with_secrets` off, or allow only the
exact commands you need. Redaction is best effort. It matches exact values only, so a command that
encodes a secret can leak it. A hostile agent with a token that can run commands can still leak
secrets. Read the [agent limits](docs/ai-agents.md#limits) first.

**What if I lose my master key?**
Then the data cannot be decrypted, and nobody can recover it. That is by design. Protect the
master key (the key file, or the password in password mode) as you would protect the secrets
themselves. Keep it on a different disk from the data file. Make encrypted backups with
`ep backup`. A backup needs only its own passphrase to restore, so it is the way out if the
master key is lost. A backup only helps if you made one before the loss.

**Does it work offline?**
Yes. envpin does not call any cloud service, and the server, the CLI and the web UI all run on your
machine. You need a network connection only to download the release and to reach the server from
other machines. The one-line installers need the internet once.

**Does it run on Windows?**
Yes, on amd64. The shell hook works in Windows PowerShell 5.1 and in PowerShell 7. ARM64 Windows is
not built yet.

**Is there a Docker image?**
Not yet. It is planned for a later release.

## Security

- **Encryption at rest.** Every value, note and description is sealed with AES-256-GCM. A random
  data key does the sealing, and a master key wraps the data key (envelope encryption).
- **Master key.** The default is a random 256-bit key file, owner-only. Password mode derives the key
  from your passphrase with Argon2id. Switch with `ep server rekey`. Secrets are not re-encrypted.
- **Network.** The server listens on `127.0.0.1` only. It refuses to listen on any other address
  unless you turn TLS on (`--tls`). With TLS on and no certificate of your own, a self-signed one is
  generated, and the CLI pins its fingerprint.
  `allowed_cidrs` limits which networks can connect.
- **Tokens and passwords.** Tokens are shown once. The server stores only their SHA-256 hashes. Web
  passwords are stored with Argon2id. Failed logins are rate-limited.
- **Audit log.** Every read, write, login and token change is logged with who, when and what. The log
  never holds a value, and it is encrypted.

Read [docs/security.md](docs/security.md) for the threat model and the known limitations. To report a
vulnerability, follow [SECURITY.md](SECURITY.md). Please do not open a public issue for it.

## Roadmap

Planned after v1:

- Docker image
- Unix socket and Windows named pipe transport, for local apps
- SSO and OIDC login
- Dynamic secrets (generated database credentials, cloud leases)
- Replication
- Browser extension or desktop tray app

Planned for v1.1: a Homebrew tap and a Scoop bucket for installs.

## Contributing

Contributions are welcome. Start with [CONTRIBUTING.md](CONTRIBUTING.md) for the development setup,
the tests and the pull request checklist. Everyone who takes part must follow the
[Code of Conduct](CODE_OF_CONDUCT.md).

## License

envpin is licensed under the [Apache License 2.0](LICENSE).
