# Install envpin

This guide covers installing envpin, the first run, the shell hook, running the server as a
service, changing the master key, the server configuration, and uninstalling.

envpin is one binary. `ep` is the command line, and `ep server install` sets up and starts the server.
It runs on Linux (amd64, arm64), macOS (Intel and Apple Silicon) and Windows (amd64).
You need no other software.

**First time?** The step-by-step guides take you from nothing to a working setup, with the
expected output of every step: [Windows](install-windows.md), [macOS](install-macos.md),
[Linux](install-linux.md). This page is the full reference.

Contents:

- [One-line installers](#one-line-installers)
- [Manual download and verification](#manual-download-and-verification)
- [Install with Go](#install-with-go)
- [First run](#first-run)
- [Shell hook](#shell-hook)
- [Run as a service](#run-as-a-service)
- [Change the master key](#change-the-master-key)
- [Server configuration](#server-configuration)
- [TLS and allowed networks](#tls-and-allowed-networks)
- [Default paths](#default-paths)
- [Upgrade](#upgrade)
- [Uninstall](#uninstall)

## One-line installers

### Linux and macOS

```sh
curl -fsSL https://raw.githubusercontent.com/kernelv5/envpin/main/scripts/install.sh | sh
```

The script installs the latest release to `~/.local/bin/ep`. Make sure `~/.local/bin` is
on your `PATH`. If it is not, the script prints the line to add to your profile.

Options are environment variables:

| Variable | Default | What it does |
| --- | --- | --- |
| `ENVPIN_VERSION` | latest | Release to install, for example `1.0.0` or `v1.0.0` |
| `ENVPIN_INSTALL_DIR` | `$HOME/.local/bin` | Folder for the binary |

To install a fixed version:

```sh
curl -fsSL https://raw.githubusercontent.com/kernelv5/envpin/main/scripts/install.sh | ENVPIN_VERSION=1.0.0 sh
```

The script checks the archive against the release SHA-256 checksums before it installs anything.
If `cosign` is on your `PATH`, it also checks the signature of the checksums file. If the
checks fail, the script stops and leaves no binary behind.

The script uses `curl` when it is installed, and refuses any redirect from HTTPS to plain HTTP.
Without `curl` it falls back to GNU `wget`, which can follow such a redirect; the SHA-256 check
still applies, but prefer `curl`.

To install into `/usr/local/bin`, install the binary there with `sudo` after the script runs:

```sh
sudo install -m 0755 ~/.local/bin/ep /usr/local/bin/ep
```

### Windows (PowerShell)

Open a normal (not elevated) PowerShell window and run:

```powershell
irm https://raw.githubusercontent.com/kernelv5/envpin/main/scripts/install.ps1 | iex
```

The script installs the latest release to `%LOCALAPPDATA%\Programs\envpin\ep.exe` and adds
that folder to your user `PATH`. Open a new PowerShell window after it finishes.

Options are environment variables. Set them before the `irm` line:

| Variable | Default | What it does |
| --- | --- | --- |
| `ENVPIN_VERSION` | latest | Release to install, for example `1.0.0` or `v1.0.0` |
| `ENVPIN_INSTALL_DIR` | `%LOCALAPPDATA%\Programs\envpin` | Folder for `ep.exe` |
| `ENVPIN_NO_PATH_UPDATE` | unset | Set to `1` to leave the user `PATH` unchanged |

To install a fixed version:

```powershell
$env:ENVPIN_VERSION = '1.0.0'
irm https://raw.githubusercontent.com/kernelv5/envpin/main/scripts/install.ps1 | iex
```

The script checks the zip against the release SHA-256 checksums before it extracts anything. If
`cosign` is on your `PATH`, it also checks the signature. The script needs no administrator rights.

If the script says it cannot replace `ep.exe`, a server is still running. Stop it
(`Ctrl+C` in its window, or stop the service) and run the installer again.

## Manual download and verification

Use this method if you cannot run the installer, or if you want to check every file yourself.

Each release on [GitHub Releases](https://github.com/kernelv5/envpin/releases) contains:

| File | Contents |
| --- | --- |
| `envpin_<version>_linux_amd64.tar.gz` | Linux, Intel and AMD |
| `envpin_<version>_linux_arm64.tar.gz` | Linux, ARM64 |
| `envpin_<version>_darwin_amd64.tar.gz` | macOS, Intel |
| `envpin_<version>_darwin_arm64.tar.gz` | macOS, Apple Silicon |
| `envpin_<version>_windows_amd64.zip` | Windows, amd64 |
| `envpin_<version>_checksums.txt` | SHA-256 checksum of every archive |
| `envpin_<version>_checksums.txt.sig` and `.pem` | cosign signature of the checksums file |

Each archive holds `ep` (or `ep.exe`), `LICENSE` and `README.md`.

### Linux and macOS

Set the version and the archive for your system, then download both files:

```sh
VERSION=1.0.0
ARCHIVE=envpin_${VERSION}_linux_amd64.tar.gz     # use darwin_arm64 on Apple Silicon Macs
BASE=https://github.com/kernelv5/envpin/releases/download/v${VERSION}

curl -fsSLO "$BASE/$ARCHIVE"
curl -fsSLO "$BASE/envpin_${VERSION}_checksums.txt"
```

Check the checksum. On Linux:

```sh
sha256sum -c --ignore-missing envpin_${VERSION}_checksums.txt
```

On macOS, compare the two hashes by eye. The first line is the expected hash. The second line is
the hash of your download. They must be the same:

```sh
grep "$ARCHIVE\$" envpin_${VERSION}_checksums.txt
shasum -a 256 "$ARCHIVE"
```

Unpack and install:

```sh
tar -xzf "$ARCHIVE" ep
mkdir -p ~/.local/bin
install -m 0755 ep ~/.local/bin/ep
```

### Windows

```powershell
$v = '1.0.0'
$zip = "envpin_${v}_windows_amd64.zip"
$base = "https://github.com/kernelv5/envpin/releases/download/v$v"

Invoke-WebRequest -Uri "$base/$zip" -OutFile $zip
Invoke-WebRequest -Uri "$base/envpin_${v}_checksums.txt" -OutFile "envpin_${v}_checksums.txt"

$line = Select-String -Path "envpin_${v}_checksums.txt" -Pattern ([regex]::Escape($zip) + '$') | Select-Object -First 1
$want = ($line.Line -split '\s+')[0].ToLowerInvariant()
$got = (Get-FileHash -Algorithm SHA256 -LiteralPath $zip).Hash.ToLowerInvariant()
if ($got -ne $want) { throw "SHA-256 mismatch for $zip. Do not use this file." }
"Checksum OK"

$dir = Join-Path $env:LOCALAPPDATA 'Programs\envpin'
New-Item -ItemType Directory -Path $dir -Force | Out-Null
Expand-Archive -LiteralPath $zip -DestinationPath $dir -Force
```

Then add `%LOCALAPPDATA%\Programs\envpin` to your user `PATH` (Settings, System, About, Advanced
system settings, Environment Variables), or run the binary by its full path.

### Verify the signature (optional, with cosign)

The release signature shows that the checksums file was made by the envpin release workflow on
GitHub. Releases are signed with cosign v2 (the `.sig` and `.pem` files). Install
[cosign](https://docs.sigstore.dev/cosign/system_config/installation/) and run:

```sh
cosign verify-blob \
  --certificate envpin_${VERSION}_checksums.txt.pem \
  --signature envpin_${VERSION}_checksums.txt.sig \
  --certificate-identity-regexp '^https://github.com/kernelv5/envpin/\.github/workflows/.+@refs/tags/v.+$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  envpin_${VERSION}_checksums.txt
```

On Windows, use the same command in PowerShell with `${v}` in place of `${VERSION}`. The
checksums file must pass this check before you trust the checksums in it.

## Install with Go

If you have Go 1.27 or later:

```sh
go install github.com/kernelv5/envpin/cmd/ep@latest
```

The binary goes to `$(go env GOPATH)/bin` (usually `~/go/bin`). Add that folder to your `PATH`.
This builds from source with your own Go toolchain. It does not install a signed release
archive.

## First run

Install and start the server:

```sh
ep server install
```

This one command:

1. creates the config file `envpin-server.yaml` with default settings,
2. sets the server up to start automatically (see [Run as a service](#run-as-a-service)),
3. starts it in the background, so there is no terminal to keep open,
4. on the first start, creates the data directory, a master key file (default unlock mode
   `keyfile`), the user `admin` with a random web UI password, and an admin API token,
5. prints the admin token and the web UI password, and how to connect.

The admin token and the web UI password are also in an owner-only file:

```text
<data_dir>/admin-token.txt
```

The default data directory is listed in [Default paths](#default-paths).

The command prints the token and password only when its output is an interactive terminal. When
the output is redirected, it prints only the path to the file. Nothing secret goes into a log.

Then point the client at the server and log in:

```sh
ep configure
ep ping
```

- `ep configure` asks for the host (default `127.0.0.1`) and the port (default `7700`); press
  Enter to accept a default. It uses HTTPS when the server offers it, and HTTP otherwise.
  Then it asks for the token with hidden input, checks it and stores it in the client
  config, which is readable by you only.
- To change the token later without touching the address, run `ep login`.
- `ep ping` prints `status: ok` when everything works.

`admin-token.txt` holds the only copy of the web UI password. Save both values in a password
manager before you delete the file. If you lose them, issue new ones:

```sh
ep server reset-admin
```

It gives the `admin` user a new token and a new web password and revokes that user's old tokens.
Other users and all stored data stay as they are. Run it on the machine that holds the data. A
lost master key cannot be reset; only a backup helps then.

Check the server at any time with:

```sh
ep server status
ep show version
```

`ep server status` shows whether the server is running and installed, its version and address,
and where its files are. `ep show version` also needs the server. Without it, the command
prints the client version and an error.

To run the server in a terminal instead (it stops with `Ctrl+C`):

```sh
ep server run
```

## Shell hook

`ep load` puts secrets into your current shell. A program cannot change the environment of
the terminal that started it, so envpin uses a small shell function. Add one line to your
profile, once. Open a new terminal after you add it.

The commands below create the startup file if it is missing and add the line only if it is not
there yet, so running them twice is safe.

**Windows (PowerShell).** Paste both lines:

```powershell
if (-not (Test-Path $PROFILE)) { New-Item -ItemType File -Path $PROFILE -Force | Out-Null }
if (-not (Select-String -Path $PROFILE -Pattern 'ep shell init' -Quiet)) { Add-Content -Path $PROFILE -Value 'Invoke-Expression (& ep shell init powershell | Out-String)' }
```

The line it adds is:

```powershell
Invoke-Expression (& ep shell init powershell | Out-String)
```

Close the window and open a new one. If the new window shows a red error with `running scripts is
disabled on this system`, PowerShell blocked your profile. Run this once, answer `Y` if asked, and
open a new window again:

```powershell
Set-ExecutionPolicy -Scope CurrentUser RemoteSigned
```

The hook works in Windows PowerShell 5.1 and in PowerShell 7. Each of them has its own profile
file, so if you use both, run the two lines in each.

**Linux and macOS.** Find out which shell you use:

```sh
echo $0
```

Then run the one line that matches.

zsh or `-zsh` (the default on macOS):

```sh
grep -qs 'ep shell init' ~/.zshrc || echo 'eval "$(ep shell init zsh)"' >> ~/.zshrc
```

bash or `-bash`, on Linux:

```sh
grep -qs 'ep shell init' ~/.bashrc || echo 'eval "$(ep shell init bash)"' >> ~/.bashrc
```

bash or `-bash`, on macOS. Terminal there starts login shells, which read `~/.bash_profile` and
not `~/.bashrc`:

```sh
grep -qs 'ep shell init' ~/.bash_profile || echo 'eval "$(ep shell init bash)"' >> ~/.bash_profile
```

The line it adds is `eval "$(ep shell init bash)"` (or `zsh`). Close the terminal and open a new
one.

Test it in the new window:

```sh
ep load --tag backend
```

The hook prints one line, for example `Loaded 2 secrets from workspace "dev".`. The values stay
out of the output. To remove them again, run `ep unload`.

If the hook is missing, `ep load` prints the line to add. It also suggests
`ep run -- <command>`, which needs no hook.

## Run as a service

`ep server install` sets the server up to start automatically and starts it. The commands to
control it are the same on every system:

```sh
ep server status       # running? installed? version, address, file locations
ep server stop
ep server start
ep server uninstall    # stop it and remove the auto-start; data is kept
```

Preview the install first. This writes nothing:

```sh
ep server install --dry-run
```

### Linux (systemd user service)

```sh
ep server install
systemctl --user status envpin
journalctl --user -u envpin -f
```

The unit file is `~/.config/systemd/user/envpin.service`. It runs
`ep server --config <path>` with the absolute path of the binary and of the config file.

To keep the service running after you log out, and start it at boot:

```sh
loginctl enable-linger $USER
```

For a system-wide service, run the install with root rights. The service runs as the user who
ran `sudo` (`SUDO_USER`):

```sh
sudo ep server install --system
sudo systemctl status envpin
sudo journalctl -u envpin -f
```

The system unit is `/etc/systemd/system/envpin.service`.

### macOS (launchd agent)

```sh
ep server install
launchctl print gui/$(id -u)/dev.envpin.server
tail -f ~/Library/Logs/envpin/envpin.err.log ~/Library/Logs/envpin/envpin.out.log
```

The agent is `~/Library/LaunchAgents/dev.envpin.server.plist`. Its logs go to
`~/Library/Logs/envpin/`. Restart it with
`launchctl kickstart -k gui/$(id -u)/dev.envpin.server`.

If you install again while the agent is loaded, unload it first:

```sh
launchctl bootout gui/$(id -u)/dev.envpin.server
```

### Windows (starts at sign-in)

```powershell
ep server install
```

No Administrator rights are needed. The install adds an entry that starts the server in the
background when you sign in (`HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, value
`envpin`), and starts it now. The server's log is `server.log` in the data directory. It holds
start and stop messages, warnings and one line per request, never a secret.

#### Windows service (starts at boot)

To run the server before anyone signs in, install a Windows service instead. Run the normal
install once first, so the data files and the first-run credentials belong to you, then remove
it and open PowerShell **as Administrator**:

```powershell
ep server uninstall
ep server install --system
```

The service is named `envpin`. It starts automatically and runs as `LocalSystem`. The install
adds SYSTEM to the owner-only access lists of the data directory, the master key file and the
config file, so the service can read them. Nobody else gains access.

If a service starts first, it creates the admin credentials file as SYSTEM. Then only an
elevated prompt can take ownership and read that file.

View the service's log, and remove it:

```powershell
Get-WinEvent -FilterHashtable @{LogName='Application'; ProviderName='envpin'} -MaxEvents 20 | Format-List TimeCreated, Message
ep server uninstall
```

The Windows event log holds start and stop events and warnings. It never holds requests or
secrets.

### Password mode and services

A service cannot ask for a password. If the unlock mode is `password`, give the service the
variable `ENVPIN_MASTER_PASSWORD` through the service manager. The install command shows how.
Otherwise, switch to a key file with `ep server rekey --to keyfile`.

## Change the master key

The master key protects the data key. Changing the master key re-wraps only the data key. Your
secrets are not decrypted and encrypted again. You can switch between a key file and a password.

Stop the server or the service first. The data file is locked while the server runs, so the
command fails if it is still running.

Switch from the key file to a password. You are asked for the new password twice:

```sh
ep server rekey --to password
```

Use a password from an environment variable instead (useful in scripts):

```sh
ENVPIN_NEW_MASTER_PASSWORD='use-a-long-passphrase' ep server rekey --to password
```

Start the server with the password. On an interactive terminal it asks for the password. In
scripts, set `ENVPIN_MASTER_PASSWORD`:

```sh
ENVPIN_MASTER_PASSWORD='use-a-long-passphrase' ep server run
```

Switch back to a key file. The `--key-file` path is the new key file. It is adopted if it already
exists, and created otherwise:

```sh
ep server rekey --to keyfile --key-file /secure/usb/master.key
```

The current master key is read the usual way: from the config file or from
`ENVPIN_UNLOCK_KEY_FILE` (key file mode), or from `ENVPIN_MASTER_PASSWORD` or a prompt (password
mode). `--key-file` always names the new key file.

Back up the key file, or keep the password safe. Without it, the data cannot be decrypted, and
nothing can recover it. Keep an encrypted backup too (see [Upgrade](#upgrade)).

## Server configuration

The server reads `envpin-server.yaml`. The first run creates it with the defaults below. Settings
come from four places, in this order (first wins):

1. a command-line flag (for example `--port 8800`),
2. an environment variable (for example `ENVPIN_LISTEN_PORT=8800`),
3. the config file,
4. the built-in default.

The config file path is the default location, or the value of `--config` or `ENVPIN_CONFIG`.

```yaml
# envpin-server.yaml
listen:
  address: 127.0.0.1        # 0.0.0.0 to accept remote clients (requires TLS)
  port: 7700
  allowed_cidrs: []         # e.g. ["10.0.0.0/8", "192.168.1.0/24"]; empty = allow all that reach the port
tls:
  enabled: false            # must be true when address is not loopback: the server refuses to start otherwise
  cert_file: ""             # empty + enabled = generate a self-signed certificate
  key_file: ""
storage:
  data_dir: ~/.envpin/data # Windows: %APPDATA%\envpin\data
unlock:
  mode: keyfile             # keyfile | password
  key_file: ~/.envpin/master.key   # Windows: %APPDATA%\envpin\master.key
session:
  ui_idle_timeout: 15m      # web UI logs you out after this idle time
  default_token_ttl: 0      # 0 = no expiry; run-only tokens default to 24h
audit:
  retention_days: 90        # audit events older than this are deleted
mcp:
  enabled: true             # the /mcp endpoint for AI agents
  allow_run: false          # allow the MCP run_with_secrets tool (see docs/ai-agents.md)
  run_allowlist: []         # command prefixes run_with_secrets may start
```

Every key, with its environment variable and flag:

| Config key | Environment variable | Flag | Default |
| --- | --- | --- | --- |
| `listen.address` | `ENVPIN_LISTEN_ADDRESS` | `--address` | `127.0.0.1` |
| `listen.port` | `ENVPIN_LISTEN_PORT` | `--port` | `7700` |
| `listen.allowed_cidrs` | `ENVPIN_LISTEN_ALLOWED_CIDRS` | `--allowed-cidrs` | empty (all) |
| `tls.enabled` | `ENVPIN_TLS_ENABLED` | `--tls` | `false` |
| `tls.cert_file` | `ENVPIN_TLS_CERT_FILE` | `--tls-cert` | empty (self-signed) |
| `tls.key_file` | `ENVPIN_TLS_KEY_FILE` | `--tls-key` | empty |
| `storage.data_dir` | `ENVPIN_STORAGE_DATA_DIR` | `--data-dir` | see [Default paths](#default-paths) |
| `unlock.mode` | `ENVPIN_UNLOCK_MODE` | `--unlock-mode` | `keyfile` |
| `unlock.key_file` | `ENVPIN_UNLOCK_KEY_FILE` | `--key-file` | see [Default paths](#default-paths) |
| `session.ui_idle_timeout` | `ENVPIN_SESSION_UI_IDLE_TIMEOUT` | `--ui-idle-timeout` | `15m` |
| `session.default_token_ttl` | `ENVPIN_SESSION_DEFAULT_TOKEN_TTL` | `--default-token-ttl` | `0` (no expiry) |
| `audit.retention_days` | `ENVPIN_AUDIT_RETENTION_DAYS` | `--audit-retention-days` | `90` |
| `mcp.enabled` | `ENVPIN_MCP_ENABLED` | `--mcp` | `true` |
| `mcp.allow_run` | `ENVPIN_MCP_ALLOW_RUN` | `--mcp-allow-run` | `false` |
| `mcp.run_allowlist` | `ENVPIN_MCP_RUN_ALLOWLIST` | `--mcp-run-allowlist` | empty |

Lists (`allowed_cidrs`, `run_allowlist`) take a comma-separated value in an environment variable
or flag, for example `ENVPIN_LISTEN_ALLOWED_CIDRS=10.0.0.0/8,192.168.1.0/24`.

Notes on the table:

- `--config` (or `ENVPIN_CONFIG`) chooses the config file. `--key-file` on `ep server rekey`
  names the new key file, not the current one.
- `session.default_token_ttl` applies to new tokens that have no `--ttl`. Run-only tokens default
  to 24 hours.
- `audit.retention_days` controls how long audit events are kept. Older events are deleted.

Client settings are separate. The client keeps its own config file, described in
[Default paths](#default-paths). Its environment variables are `ENVPIN_SERVER`, `ENVPIN_TOKEN`,
`ENVPIN_WORKSPACE` and `ENVPIN_CLIENT_CONFIG`.

## TLS and allowed networks

By default the server listens on `127.0.0.1` only. Nothing outside the machine can connect.

To accept clients from other machines, you must turn on TLS. The server refuses to start on any
address other than loopback without TLS:

```sh
ep server run --address 0.0.0.0 --tls --allowed-cidrs 10.0.0.0/8
```

- Without `--tls-cert` and `--tls-key`, the server creates a self-signed certificate on the first
  run. It keeps the certificate in `<data_dir>/tls`. The server prints the SHA-256 fingerprint of
  the certificate.
- With your own certificate, pass `--tls-cert` and `--tls-key` (or the config keys).
- `ep configure` shows the fingerprint of a self-signed certificate and asks you to trust it.
  The client then pins that fingerprint. If the server later shows a different certificate, the
  client refuses to connect. It never replaces a pinned fingerprint on its own. Read
  [Security](security.md) for the details.

`allowed_cidrs` limits which client addresses can connect. The check runs before authentication:
a client outside the list is rejected before it reaches the API. Connections from the server
machine itself (loopback) are always allowed.

## Default paths

Paths on Linux and macOS are the same, except for the note below. `~` is your home directory.

| What | Linux and macOS | Windows |
| --- | --- | --- |
| Server config | `~/.envpin/envpin-server.yaml` | `%APPDATA%\envpin\envpin-server.yaml` |
| Data directory | `~/.envpin/data` | `%APPDATA%\envpin\data` |
| Data file | `<data_dir>/envpin.db` | `<data_dir>\envpin.db` |
| First-run admin file | `<data_dir>/admin-token.txt` | `<data_dir>\admin-token.txt` |
| Master key file (keyfile mode) | `~/.envpin/master.key` | `%APPDATA%\envpin\master.key` |
| Self-signed TLS certificate | `<data_dir>/tls` | `<data_dir>\tls` |
| Client config (token, server, workspace) | `~/.envpin/config.yaml` | `%USERPROFILE%\.envpin\config.yaml` |
| Binary (installer) | `~/.local/bin/ep` | `%LOCALAPPDATA%\Programs\envpin\ep.exe` |
| User service | `~/.config/systemd/user/envpin.service` | Run entry `envpin` (starts at sign-in) |
| System service | `/etc/systemd/system/envpin.service` | Windows service `envpin` |
| macOS agent | `~/Library/LaunchAgents/dev.envpin.server.plist` | not applicable |
| macOS agent logs | `~/Library/Logs/envpin/` | not applicable |

Environment variables move the server paths: `ENVPIN_CONFIG`, `ENVPIN_STORAGE_DATA_DIR` and
`ENVPIN_UNLOCK_KEY_FILE`. The client config path moves with `ENVPIN_CLIENT_CONFIG`.

All envpin files are owner-only: mode `0600` for files and `0700` for folders on Linux and macOS,
and an owner-only access list on Windows.

## Upgrade

From version 1.3.0 on, one command upgrades envpin, with a backup and a way back:

```sh
ep upgrade              # stop the server, back up, upgrade, start the server
ep upgrade --rollback   # something wrong? go back to the version and data you had
ep upgrade --clean      # everything works? delete the backup
```

`ep upgrade` shows what it will do and asks once. See [`ep upgrade`](cli.md#ep-upgrade) for every
step and option. A server on another computer is not changed: run `ep upgrade` there too.

On a version older than 1.3.0, run the one-line installer again instead. If the server was set
up with `ep server install` and is running, the installer stops it, replaces the binary and
starts it again. Make a backup first with `ep backup -o ~/envpin-before-upgrade.etb`.

## Uninstall

One command removes envpin from the machine:

```sh
ep uninstall --dry-run     # see what would be removed; changes nothing
ep uninstall               # remove the server's auto-start and the program; keep the data
ep uninstall --purge       # also delete every secret, the master key, the config and the login
```

- `ep uninstall` stops the server and removes its auto-start if a server is installed here, then
  removes the `ep` program. On Windows it also removes the program's folder and that folder's
  entry in your user `PATH`, when the folder holds nothing else. Your data stays, so installing
  envpin again brings everything back.
- `ep uninstall --purge` also deletes the data. That is every secret and the master key, and it
  cannot be undone. Make a backup first with `ep backup` if you may need the secrets again. The
  command lists what it deletes and asks you to type the word `purge`.
- The default folders are deleted whole: `~/.envpin` (plus `%APPDATA%\envpin` on Windows and
  `~/Library/Logs/envpin` on macOS). If you moved the data directory, a file or the client config
  somewhere else, only envpin's own files in that place are deleted, never the folder.
- `--yes` skips the confirmation, also for `--purge`. Use it only in scripts.
- On a machine that is only a client, there is no server and no secret data: the command removes
  the program, and with `--purge` the saved login.
- For a machine-wide service, run it with `sudo` (Linux) or from an elevated PowerShell (Windows).

Two things are left for you:

1. The shell hook line in `~/.bashrc`, `~/.bash_profile`, `~/.zshrc` or `$PROFILE`. The command
   names the files where it found one. Remove the line, or every new shell reports that `ep` is
   not found.
2. Backup files (`.etb`) and key files you made yourself.

To remove only the server and keep the program (for example to use this machine as a client),
use `ep server uninstall`.
