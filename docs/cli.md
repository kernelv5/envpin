# CLI reference

This page lists every `ep` command and flag. It was written from the output of
`ep <command> --help` for the 1.0 build. If a flag here and the help text disagree, the help
text is right: run `ep <command> --help` to check.

Contents:

- [Global flags](#global-flags)
- [Setup and connection](#setup-and-connection)
- [Workspaces](#workspaces)
- [Secrets and notes](#secrets-and-notes)
- [Load and unload](#load-and-unload)
- [Run a command with secrets](#run-a-command-with-secrets)
- [Import, export and backup](#import-export-and-backup)
- [Users and tokens (admin)](#users-and-tokens-admin)
- [Masking and security](#masking-and-security)
- [Shell integration](#shell-integration)
- [Server](#server)
- [Exit codes](#exit-codes)

## Global flags

These flags work with every command.

| Flag | Meaning |
| --- | --- |
| `--json` | Print machine-readable JSON. Ignored by `load`, `unload` and `security` when they run through the shell hook, and by `run`. |
| `-w`, `--workspace <name>` | Use this workspace for one call. It does not change the selected workspace. |
| `--verbose` | More detail. Never prints secret values. |
| `--version` | Print the version of this `ep` program, for example `envpin 1.2.0 (windows/amd64)`, and exit. It does not contact the server; `ep show version` also shows the server's version. |
| `-h`, `--help` | Help for the command. |

Example:

```sh
ep -w staging show --type secret
```

## Setup and connection

### `ep configure`

Connects the client to a server: it sets the address and logs you in.

1. It asks for the host (default `127.0.0.1`) and the port (default `7700`). The scheme is
   `auto`: HTTPS if the server offers it, else HTTP.
2. It asks for your access token with hidden input, checks it with the server and stores it.
   Press Enter to skip this step. If a stored token is still accepted by the server, it is
   kept and you are not asked. A token the server rejects is not stored, and the command
   exits with an error; the address stays saved.

Your selected workspace is kept. With `--yes` nothing is asked: the defaults are used and the
login step is skipped. `--json` skips the login step too. In scripts, use `--yes` and then
`ep login`, which also reads `ENVPIN_TOKEN`.

If the server uses a self-signed certificate, the command shows its SHA-256 fingerprint and asks
whether to trust it. The fingerprint is then pinned in the client config. A pinned certificate is
never replaced automatically. If the server shows a different certificate, the command refuses
`--yes` and piped input. Confirm the new fingerprint, then run the command again with
`--trust-fingerprint`.

| Flag | Meaning |
| --- | --- |
| `--host <host>` | Server host (default `127.0.0.1`) |
| `--port <n>` | Server port (default `7700`) |
| `--scheme <auto\|http\|https>` | Scheme (default `auto`) |
| `--trust-fingerprint <sha256-hex>` | Trust the server certificate with this fingerprint. Required to replace a pinned certificate without a prompt. |
| `-y`, `--yes` | Ask nothing: use the defaults, skip the login step and trust a **new** self-signed certificate. Never replaces a pinned one. |

Examples:

```sh
ep configure
ep configure --host 10.0.0.5 --port 7700 --yes
ep configure --host 127.0.0.1 --scheme http
ep configure --host 10.0.0.5 --trust-fingerprint 3f1c...e9a0
```

### `ep upgrade`

Upgrades this `ep` program to the newest release, or to the version given with `--version`.
Everything happens in one run:

1. It downloads the release for this computer, checks its SHA-256 checksum (and the cosign
   signature when cosign is installed) and checks that the new program runs. Nothing has
   changed yet; a failure here stops with "Nothing was changed".
2. If the server runs on this computer (set up with `ep server install`), it stops it.
3. It makes a backup in `<envpin folder>/upgrade-backup`: the current program and, when the
   server is on this computer, its data folder, master key and config file; the client
   settings too. One backup is kept at a time; a new upgrade replaces it.
4. It replaces the program and starts the server again. It checks that the server answers with
   the new version. If the server does not start, it restores the backup by itself.

A server on another computer is not changed: run `ep upgrade` there too. A server that runs in a
terminal (not set up with `ep server install`) must be stopped first.

| Flag | Meaning |
| --- | --- |
| `--check` | Only say whether a newer version exists; change nothing |
| `--rollback` | Go back to the program and data from before the last upgrade. Secrets added or changed since then are lost. |
| `--clean` | Delete the backup of the last upgrade; `--rollback` is no longer possible afterwards |
| `--version <v>` | Install this version instead of the newest, also an older one |
| `-y`, `--yes` | Do not ask for confirmation (needed when there is no terminal) |

If the program's folder is not writable (for example `/usr/local/bin`), run the one-line
installer again, or `sudo ep upgrade`. `ENVPIN_NO_SERVER_RESTART=1` leaves a running server alone.

```sh
ep upgrade
ep upgrade --check
ep upgrade --rollback
ep upgrade --clean
```

### `ep uninstall`

Removes envpin from this machine: it stops the server and removes its auto-start (if a server is
installed here), then removes the `ep` program. On Windows it also removes the program's folder
and its entry in your user `PATH`, when the folder holds nothing else. Data is kept.

| Flag | Meaning |
| --- | --- |
| `--purge` | Also delete all data: every secret, the master key, the server config and your saved login. Cannot be undone. Asks you to type the word `purge`. |
| `--dry-run` | List what would be removed and change nothing |
| `-y`, `--yes` | Do not ask for confirmation |

The command refuses to run while a server that was not set up with `ep server install` is
running here; stop that server first. It never changes your shell profile: it names the files
that hold the shell hook line so you can remove it. See
[Uninstall](install.md#uninstall) for details.

```sh
ep uninstall --dry-run
ep uninstall
ep uninstall --purge
```

### `ep login`

Reads a token from `ENVPIN_TOKEN` or a hidden prompt, checks it with the server, and stores it in
the client config (owner-only). The token is never printed. `ep configure` already does this
on the first setup; use `ep login` to change the token later, or in scripts.

```sh
ep login
ENVPIN_TOKEN=epk_... ep login
```

### `ep logout`

Removes the stored token from the client config.

```sh
ep logout
```

### `ep ping`

Makes one round trip to the server. It prints the status, the server address, the response time,
and whether the token is valid. It exits with 1 if the server cannot be reached.

```sh
ep ping
```

### `ep status`

Shows the server address, the logged-in user, the selected workspace, whether masking is on, and
the CLI and server versions.

```sh
ep status
```

### `ep show version`

Shows the client version and the server version (from `/api/v1/version`). It warns when the two
are not compatible: the CLI is older than the server's `min_cli`, or the major versions differ.

```sh
ep show version
```

Example output:

```text
Client:  envpin 1.0.0 (linux/amd64)
Server:  envpin 1.0.0 at http://127.0.0.1:7700 (api v1)
Status:  compatible
```

## Workspaces

Workspaces group items. One workspace is always selected. The default is `default`.

### `ep workspace show`

Prints the selected workspace.

### `ep workspace list`

Lists the workspaces your token can see, with item counts and your access. `*` marks the selected
workspace.

```text
   NAME     ITEMS  ACCESS
   default  0      read-write
*  dev      2      read-write
```

### `ep workspace select <name>`

Switches the selected workspace. The choice is saved in the client config.

```sh
ep workspace select dev
```

### `ep workspace new <name>`

Creates a workspace. Admin only. Names use lowercase letters, digits and `-`, up to 64 characters.

```sh
ep workspace new staging
```

### `ep workspace delete <name> [--force]`

Deletes a workspace. Admin only. The `default` workspace cannot be deleted. A workspace must be
empty, unless you pass `--force`, which also deletes its items.

| Flag | Meaning |
| --- | --- |
| `--force` | Delete even if the workspace still has items |

```sh
ep workspace delete old
ep workspace delete old --force
```

## Secrets and notes

### `ep secret set <KEY> [value]`

Creates a secret, or updates it as a new version if it exists.

- With no value, the command asks for the value with hidden input. Prefer this. A value on the
  command line ends up in your shell history and in the process list.
- Piped input is read as one line.
- Windows PowerShell 5.1 converts piped text to ASCII by default, so a piped value with non-ASCII
  characters arrives as `?` and is stored that way, with no warning. Run
  `$OutputEncoding = [Text.Encoding]::UTF8` first, type the value at the hidden prompt, or use
  PowerShell 7. envpin cannot detect this: the characters are replaced before it reads them.
- On update, the tags, description, expiry and sensitivity are kept, unless you pass the matching
  flag. `--tag` replaces all tags, `--desc ""` clears the description, `--expires ""` clears the
  expiry, and `--plain=false` makes a plain item sensitive again.

| Flag | Meaning |
| --- | --- |
| `--tag <t>` | Tag to set (repeatable). Replaces existing tags on update. |
| `--desc <text>` | Description (max 500 characters) |
| `--expires <date>` | Expiry: `YYYY-MM-DD` (valid through that day, UTC) or an RFC 3339 time such as `2027-01-31T18:00:00Z` |
| `--plain` | Not sensitive: show the value in clear text (for example `LOG_LEVEL`) |

Key names must be valid environment variable names (`[A-Za-z_][A-Za-z0-9_]*`) of up to 256 characters.

```sh
ep secret set DB_PASSWORD                       # prompts, input hidden
ep secret set LOG_LEVEL debug --plain --tag backend
ep secret set API_KEY --tag backend --expires 2027-01-31 --desc "Stripe live key"
```

### `ep secret get <KEY>`

Prints one value. Sensitive values are masked unless masking is off for this terminal session (see
[Masking and security](#masking-and-security)). Run-only tokens never get values. Use
`ep run` with them.

```sh
ep secret get DB_PASSWORD
ep secret get LOG_LEVEL
```

### `ep secret delete <KEY>`

Deletes a secret after you confirm.

| Flag | Meaning |
| --- | --- |
| `-y`, `--yes` | Do not ask for confirmation |

```sh
ep secret delete OLD_KEY
ep secret delete OLD_KEY --yes
```

### `ep secret history <KEY>`

Lists the kept versions (the last 10), newest first. Values are masked unless masking is off.

```sh
ep secret history DB_PASSWORD
```

### `ep secret rollback <KEY> --version <n>`

Restores an earlier version. This creates a new version. The `--version` flag is required.

| Flag | Meaning |
| --- | --- |
| `--version <n>` | Version to restore (required) |

```sh
ep secret rollback DB_PASSWORD --version 2
```

### `ep notes add <title>`

Creates a note in your editor. The editor is `$VISUAL`, then `$EDITOR`. By default it is Notepad on
Windows and `vi` elsewhere. Without a terminal (input is not a terminal), envpin refuses the
default Notepad, because it returns before you finish editing. Set `VISUAL` or `EDITOR` to an
editor that waits, for example `EDITOR="code --wait"`.

| Flag | Meaning |
| --- | --- |
| `--tag <t>` | Tag to set (repeatable) |
| `--desc <text>` | Description (max 500 characters) |

Titles are 1 to 200 characters and cannot contain `/` or control characters.

```sh
ep notes add "Prod runbook" --tag ops
EDITOR="code --wait" ep notes add ideas
```

The editor setting is split on spaces. Single and double quotes group words, and backslashes stay
literal. If the editor path contains spaces and you add arguments after it, quote the path inside the
variable. Without arguments, a path with spaces works unquoted if it is an existing file.

```sh
# bash or zsh
export EDITOR='"/opt/my editors/edit" --wait'
```

```powershell
# PowerShell
$env:EDITOR = '"C:\Program Files\My Editor\edit.exe" --wait'
```

### `ep notes edit <title>`

Opens the current text in your editor and saves the result as a new version. Tags and the
description are kept, unless you pass `--tag` or `--desc`.

| Flag | Meaning |
| --- | --- |
| `--tag <t>` | Tag to set (repeatable). Replaces existing tags. |
| `--desc <text>` | Description (`""` clears it) |

The temporary file the editor works on is owner-only. It is wiped and deleted when the editor
closes.

### `ep show`

Lists items of the selected workspace: key, masked value, type, tags and expiry. Tags are AND:
every `--tag` must be on an item.

| Flag | Meaning |
| --- | --- |
| `--type <secret\|note>` | Only items of this type |
| `--tag <t>` | Only items with this tag (repeatable) |
| `--search <text>` | Match key, tags and description. Never values. |

```sh
ep show
ep show --type secret --tag backend
ep show --search db
```

Example output:

```text
KEY          VALUE         TYPE    TAGS              EXPIRES
DB_PASSWORD  s3cr********  secret  backend,postgres  -
LOG_LEVEL    debug         secret  backend           -
```

`ep show --json` returns the same items as JSON. Values are masked by default in JSON too.
Each item has a `masked` field when its value was masked.

### `ep copy <KEY>`

Copies the clear value of one item to the clipboard. Copying works even when masking is on. A
detached helper clears the clipboard after 20 seconds, but only if it still holds that value. The
20 seconds comes from `clipboard_clear` in the client config. Run-only tokens never get values.
On Linux you need `wl-clipboard`, `xclip` or `xsel` installed.

```sh
ep copy DB_PASSWORD
```

### `ep generate`

Generates a random password. It uses the system's secure random source.

| Flag | Meaning |
| --- | --- |
| `--length <n>` | Length, 8 to 128 (default 32) |
| `--symbols` | Include punctuation. Without it, letters and digits only. |
| `--save <KEY>` | Store the password as this secret instead of printing it. Updates the secret if it exists, and keeps its tags, description and expiry. |

```sh
ep generate
ep generate --length 48 --symbols
ep generate --save DB_PASSWORD
```

## Load and unload

These two commands need the shell hook. Without the hook, use `ep run`.
See [Shell hook](install.md#shell-hook) for the one line to add to your profile.

### `ep load`

Loads the secrets of the selected workspace into this shell session as environment variables.
Alias of `ep secret load`.

- With `--tag`, only secrets with **all** the given tags are loaded.
- Notes are never loaded. Expired secrets are skipped with a warning.
- Values are never printed. The output is one line: `Loaded 5 secrets from workspace "dev".`
- `--verbose` also lists the key names. Still no values.
- Names are remembered in `ENVPIN_LOADED`, so `ep unload` can remove them.
- The hook never overwrites a variable your shell already had, and it never sets `ENVPIN_*` or
  variables that change how the shell runs code (for example `PATH`, `LD_*`, `DYLD_*`,
  `PROMPT_COMMAND`, `BASH_ENV`). Such keys are skipped with a warning that names only the key.
- Entries too large for the environment are skipped with a warning (the key only, never the value).
  The limit applies to the whole `KEY=value` entry, not to the value alone. On Linux and macOS the
  name, `=`, value and terminator must fit in 128 KiB. On Windows the name, `=` and value must fit
  in 32,766 UTF-16 code units.
- On Linux and macOS the whole environment is kept under 1 MiB, so that every later command can
  still start. Secrets that would go over that total are skipped.
- Variables you already have in this shell that envpin did not load are never overwritten. bash
  and zsh also protect shell variables you did not export.
- Load only secrets from workspaces you trust. Variables that other programs read, such as
  `GIT_SSH_COMMAND`, are loaded as-is.
- In PowerShell, once the hook is loaded `ep` is a function, so `$?` is `True` after any failed
  envpin command, hooked or not (for example `secret get` or `run`). This is true in Windows
  PowerShell 5.1 and PowerShell 7. `$LASTEXITCODE` always holds the real exit code, so scripts must
  test it:

  ```powershell
  ep secret get NOPE; if ($LASTEXITCODE -ne 0) { Write-Error "envpin failed" }
  ```

| Flag | Meaning |
| --- | --- |
| `--tag <t>` | Only secrets with this tag (repeatable; all must match) |

```sh
ep load
ep load --tag backend --tag postgres
ep -w dev load --verbose
```

### `ep unload`

Removes every variable that `load` set in this shell since the last `unload`. Alias of
`ep secret unload`. It takes no flags.

```sh
ep unload
```

## Run a command with secrets

### `ep run [--tag <t>]... [--] <command> [args...]`

Runs a command with the matching secrets in its environment. Secrets exist only in the child
process. They are never printed by envpin, never written to disk, and never put on the command
line.

- envpin's own flags go before the command. Everything from the command on goes to it unchanged,
  so `ep run -- npm test --watch` passes `--watch` to npm.
- The `--` before the command is recommended. It is needed only when the command itself starts with
  `-`. It is optional otherwise: `ep run --tag backend npm test` works too.
- PowerShell drops a bare `--` when a command goes through the ep shell-hook function. That is
  harmless, because the command still runs.
- A secret overrides a variable of the same name in your environment.
- Expired secrets are skipped with a warning on stderr.
- Everything the command writes to stdout and stderr is scanned. Any secret value found there is
  replaced by `[REDACTED:KEY]`. This is an exact match on sensitive values. It is best effort: it
  does not catch a deliberately encoded or transformed leak.
- When the token comes from `ENVPIN_TOKEN`, the variable stays in the child environment, and it is
  redacted from the output too.
- Stdin passes through unchanged. Stdout and stderr are pipes, not a terminal.
- `--json` is ignored. Stdout belongs to the command.
- Works with normal, read-only and run-only tokens. Run-only tokens can do nothing else with values.
- If `ep run` itself is killed with SIGKILL, it cannot clean up. On Linux the direct child is
  killed too, but any grandchildren keep running. On macOS and Windows the child keeps running.

| Flag | Meaning |
| --- | --- |
| `--tag <t>` | Only secrets with this tag (repeatable; all must match) |

```sh
ep run -- npm test
ep run --tag backend -- go run ./cmd/api
ep run -w ai-agent --tag backend --tag stripe -- ./deploy.sh --dry-run
```

The exit code of `ep run` is the exit code of the command. See [Exit codes](#exit-codes).

For AI agents (token from the environment, not a file):

```sh
export ENVPIN_TOKEN=epk_...        # run-only, 24 h, workspace "ai-agent"
export ENVPIN_WORKSPACE=ai-agent   # the token's workspace; without it the selected workspace is used
ep run --tag backend -- npm test
```

Instruction line for the agent's `CLAUDE.md` or `AGENTS.md`:

```text
Use `ep run -- <cmd>` for anything needing credentials. Never print or `export` secrets.
```

See [AI agents](ai-agents.md) for the full setup.

## Import, export and backup

### `ep import <file>`

Imports a `.env` or `.json` file into the selected workspace. The format comes from the extension.
If the extension does not say, the content decides.

- `.env`: comments, quotes and an `export ` prefix are understood.
- `.json`: `{"KEY":"value"}`, a list of items, or the output of `ep export --format json`.
- Keys that already exist are skipped unless you pass `--overwrite`. An overwrite stores a new
  version. A value identical to the current one is reported as unchanged. An overwrite never
  turns a secret into a note, or a note into a secret.
- Entries with an empty value are skipped with a warning.
- Every `--tag` is added to every imported item.
- The whole file is checked first, then stored in one step. If anything is invalid, nothing is
  imported, and the command lists the bad keys or line numbers.
- UTF-8 and UTF-16 files are accepted. PowerShell 5.1's `>` writes UTF-16.

| Flag | Meaning |
| --- | --- |
| `--tag <t>` | Tag to add to every imported item (repeatable) |
| `--overwrite` | Replace keys that already exist (as a new version) |

```sh
ep import .env
ep import prod.env --tag prod --tag imported
ep import secrets.json --overwrite -w staging
```

### `ep export`

Writes the matching items of the selected workspace. The output is in clear text, so the command
asks you to confirm first. Without a terminal, `--yes` is required.

- `--format env` writes secrets only (notes are left out).
- `--format json` writes the full item format, notes included.
- Several `--tag` flags must all match.
- With `-o`, the file is created readable by you only. An existing file is never overwritten,
  unless you pass `--force`.
- Without `-o`, the text goes to stdout.

| Flag | Meaning |
| --- | --- |
| `--format <env\|json>` | Output format (default `env`) |
| `--tag <t>` | Only items with this tag (repeatable) |
| `--type <secret\|note>` | Only items of this type |
| `-o`, `--output <file>` | Write to this file instead of stdout |
| `--force` | Overwrite the output file if it exists |
| `-y`, `--yes` | Do not ask for confirmation |

```sh
ep export -o backup.env
ep export --format json --tag prod -o prod.json
ep export --yes -o .env
```

Delete clear-text exports when you no longer need them.

### `ep backup -o <file>`

Writes one encrypted file with all workspaces, items and their history, users, tokens, settings and
the audit log. Admin only. The file is encrypted with a backup passphrase that you give
(Argon2id and AES-256-GCM). Without the passphrase, the backup cannot be restored.

- The passphrase is 8 to 1024 characters, with no leading or trailing space.
- It is asked twice, or read from `ENVPIN_BACKUP_PASSPHRASE` (for scripts), or from one line of
  stdin when there is no terminal.
- The file is created readable by you only. An existing file is never overwritten, unless you pass
  `--force`.
- The token must be an admin token that is not limited to some workspaces.

| Flag | Meaning |
| --- | --- |
| `-o`, `--output <file>` | File to write the backup to (required) |
| `--force` | Overwrite the file if it exists |

```sh
ep backup -o envpin-2026-11-25.etb
ENVPIN_BACKUP_PASSPHRASE=... ep backup -o nightly.etb --force
```

### `ep restore <file>`

Restores a backup made by `ep backup`. Admin only.

**This replaces all data on the server**: workspaces, items, history, users, tokens, settings and
the audit log. Nothing is merged. Users and tokens are replaced too, so your current token stops
working unless it is also in the backup. Log in again with `ep login`, or use a token from the
backup. All web sessions end.

A wrong passphrase or a damaged file changes nothing.

| Flag | Meaning |
| --- | --- |
| `-y`, `--yes` | Do not ask for confirmation |

The passphrase is asked for, or read from `ENVPIN_BACKUP_PASSPHRASE`.

```sh
ep restore envpin-2026-11-25.etb
ENVPIN_BACKUP_PASSPHRASE=... ep restore nightly.etb --yes
```

## Users and tokens (admin)

### `ep user add <name>`

Creates a user. Without `--password` the user has no web UI login. That is right for an AI agent.

| Flag | Meaning |
| --- | --- |
| `--admin` | Give the user the admin role |
| `--password` | Ask for a web UI password (hidden input) |

Give access with `ep user grant`. Create tokens with `ep token create`.

```sh
ep user add ai-agent
ep user add alice --password
```

### `ep user list`

Lists users, their roles, whether they can log in to the web UI, and their grants.

### `ep user grant <name> <workspace> --read|--read-write`

Gives a user read access, or read and write access, to a workspace.

| Flag | Meaning |
| --- | --- |
| `--read` | Read-only access |
| `--read-write` | Read and write access |

```sh
ep user grant ai-agent ai-agent --read
```

### `ep user revoke <name> <workspace>`

Removes a user's access to a workspace.

### `ep user delete <name>`

Deletes a user and all of their tokens. Asks first.

| Flag | Meaning |
| --- | --- |
| `-y`, `--yes` | Do not ask for confirmation |

### `ep token create`

Creates a token for a user. The token is printed **once**. It cannot be shown again.

| Flag | Meaning |
| --- | --- |
| `--user <name>` | User the token belongs to (default: you) |
| `-w`, `--workspace <name>` | Limit the token to this workspace (repeatable) |
| `--read-only` | The token cannot write |
| `--run-only` | The token can run commands with secrets, but never read values |
| `--ttl <duration>` | Lifetime, for example `24h`. `0` means no expiry. Leave it out for the server default. |
| `--label <text>` | A name for the token, shown in lists and the audit log |

```sh
# a short-lived run-only token for an AI agent
ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label "claude-code laptop"

# a read-only token for a script
ep token create --user alice --workspace dev --read-only --label ci
```

A run-only token defaults to 24 hours when you leave out `--ttl`.

### `ep token list`

Lists tokens: ID, user, label, workspaces, flags, expiry and last use. Never shows token values.

### `ep token revoke <id>`

Revokes a token. The change takes effect on its next request.

```sh
ep token revoke tok_...
```

## Masking and security

### How values are shown

By default, `show`, `secret get` and `secret history` mask sensitive values:

- the first 4 characters, then `********`,
- values shorter than 12 characters are fully masked: `********`,
- non-sensitive items (`--plain`) show in clear text.

The same rule applies to `show --json`. The server masks the value before it reaches the client,
so a masked listing never carries clear values.

### `ep security`

Shows or changes masking for this terminal session.

| Command | What it does |
| --- | --- |
| `ep security` or `ep security status` | Shows whether masking is on |
| `ep security off` | Shows values in clear text in this terminal only. Prints a warning and asks you to confirm. |
| `ep security on` | Masks values again |

| Flag | Meaning |
| --- | --- |
| `-y`, `--yes` | (`off` only) Do not ask for confirmation |

The state is kept in the shell variable `ENVPIN_SECURITY`, through the shell hook. It ends with
the terminal. A new terminal always starts masked.

Run-only tokens never receive values, so `security off` has no effect for them.

Through the hook, the output is shell code. Messages go to stderr, and `--json` is ignored.

In bash, do not pipe into `load`, `unload` or `security` (`echo y | ep security off`) or run
them inside `$(...)`: bash runs those in a subshell, so the change is lost when the subshell ends. The hook
prints a warning when that happens. Use `--yes`, or `ep security off <<< y`.

```sh
ep security
ep security off
ep security on
```

## Shell integration

### `ep shell init <bash|zsh|powershell>`

Prints the shell function named `ep`. Add its line to your profile once. See
[Shell hook](install.md#shell-hook).

```sh
# bash (use zsh in place of bash for zsh)
eval "$(ep shell init bash)"
```

```powershell
Invoke-Expression (& ep shell init powershell | Out-String)
```

In PowerShell, once the hook is loaded `ep` is a function, so `$?` is `True` after any failed
envpin command (Windows PowerShell 5.1 and PowerShell 7). Test `$LASTEXITCODE` instead. It always
holds the real exit code.

### `ep completion <bash|zsh|powershell>`

Prints a tab-completion script for your shell.

```sh
# bash (~/.bashrc)
source <(ep completion bash)

# zsh (~/.zshrc)
source <(ep completion zsh)

# PowerShell ($PROFILE)
ep completion powershell | Out-String | Invoke-Expression
```

## Server

### `ep server`

Shows the server's status and the list of server commands. It does not start anything.

```sh
ep server
```

For compatibility, `ep server` followed by flags (for example `ep server --config <file>`, as
service files written by version 1.0 call it) runs the server like `ep server run`.

### `ep server install`

Sets the server up to start automatically, starts it now, and prints the admin credentials and
how to connect. Run it once; there is no terminal to keep open.

| Flag | Meaning |
| --- | --- |
| `--dry-run` | Print what would be set up. Change nothing. |
| `--system` | Install machine-wide: a systemd system unit on Linux (needs root), a Windows service on Windows (needs Administrator) |
| `--config <file>` | Path to `envpin-server.yaml` (created with defaults if missing) |

```sh
ep server install
ep server install --dry-run
sudo ep server install --system
```

Without `--system` no administrator rights are needed: a systemd user service on Linux, a
launchd agent on macOS, a start-at-sign-in entry on Windows. The admin token and the web
password are printed only on an interactive terminal; otherwise the command names the file that
holds them. See the [install guide](install.md#run-as-a-service) for each operating system.

### `ep server status`

Shows whether the server is running and installed, its version and address, and where its
configuration, data and master key are. Nothing secret is shown. If the server is not installed
and you are at a terminal, it offers to install it.

| Flag | Meaning |
| --- | --- |
| `--config <file>` | Path to `envpin-server.yaml` (default: the installed server's) |

```sh
ep server status
```

### `ep server start`

Starts the installed server and waits until it answers.

```sh
ep server start
```

### `ep server stop`

Stops the installed server. It starts again at the next sign-in or boot.

```sh
ep server stop
```

### `ep server uninstall`

Stops the installed server and removes the auto-start. The configuration, the data and the
master key are kept.

```sh
ep server uninstall
```

### `ep server reset-admin`

Issues a new admin token and a new web UI password, for when they are lost. The `admin` user's
old tokens stop working. Other users, their tokens and all stored data stay as they are. Run it
on the machine that holds the data; an installed server is stopped for a moment and started
again. A lost master key cannot be reset.

| Flag | Meaning |
| --- | --- |
| `--yes` | Do not ask for confirmation |
| `--config <file>` | Path to `envpin-server.yaml` (default: the installed server's) |

```sh
ep server reset-admin
```

### `ep server run`

Runs the server in this terminal: the encrypted store, the REST API, the web UI and the MCP
endpoint. Most people use `ep server install` instead.

By default it listens on `127.0.0.1:7700`. Stop it with `Ctrl+C` (SIGINT) or SIGTERM. In-flight
requests finish first.

| Flag | Config key and environment variable | Default |
| --- | --- | --- |
| `--address <addr>` | `listen.address`, `ENVPIN_LISTEN_ADDRESS` | `127.0.0.1` |
| `--port <n>` | `listen.port`, `ENVPIN_LISTEN_PORT` | `7700` |
| `--allowed-cidrs <list>` | `listen.allowed_cidrs`, `ENVPIN_LISTEN_ALLOWED_CIDRS` | empty (all) |
| `--tls` | `tls.enabled`, `ENVPIN_TLS_ENABLED` | off |
| `--tls-cert <file>` | `tls.cert_file`, `ENVPIN_TLS_CERT_FILE` | empty (self-signed) |
| `--tls-key <file>` | `tls.key_file`, `ENVPIN_TLS_KEY_FILE` | empty |
| `--config <file>` | `ENVPIN_CONFIG` | `envpin-server.yaml` in the envpin folder |
| `--data-dir <dir>` | `storage.data_dir`, `ENVPIN_STORAGE_DATA_DIR` | see [install guide](install.md#default-paths) |
| `--unlock-mode <mode>` | `unlock.mode`, `ENVPIN_UNLOCK_MODE` | `keyfile` |
| `--key-file <file>` | `unlock.key_file`, `ENVPIN_UNLOCK_KEY_FILE` | see [install guide](install.md#default-paths) |
| `--ui-idle-timeout <dur>` | `session.ui_idle_timeout`, `ENVPIN_SESSION_UI_IDLE_TIMEOUT` | `15m` |
| `--default-token-ttl <dur>` | `session.default_token_ttl`, `ENVPIN_SESSION_DEFAULT_TOKEN_TTL` | `0` |
| `--audit-retention-days <n>` | `audit.retention_days`, `ENVPIN_AUDIT_RETENTION_DAYS` | `90` |
| `--mcp` | `mcp.enabled`, `ENVPIN_MCP_ENABLED` | `true` |
| `--mcp-allow-run` | `mcp.allow_run`, `ENVPIN_MCP_ALLOW_RUN` | `false` |
| `--mcp-run-allowlist <list>` | `mcp.run_allowlist`, `ENVPIN_MCP_RUN_ALLOWLIST` | empty |

Precedence: flag, then environment variable, then config file, then default.

The server refuses to start on a non-loopback address without `--tls`.

```sh
ep server run
ep server run --port 8800
ep server run --address 0.0.0.0 --tls --allowed-cidrs 10.0.0.0/8
```

### `ep server rekey`

Changes how the data file is unlocked. Only the data key is re-wrapped under the new master key.
Secrets are not re-encrypted. The server must not be running.

| Flag | Meaning |
| --- | --- |
| `--to <keyfile\|password>` | New unlock mode (required) |
| `--key-file <file>` | Key file mode: an existing key file to adopt, or where to create the new one |

All other `ep server run` flags apply too (for example `--data-dir` and `--config`; see
[`ep server run`](#ep-server-run)).

- `--to keyfile` switches to a master key file. Without `--key-file`, a new key is written to the
  configured `unlock.key_file`.
- `--to password` switches to a master password. You are asked twice, or you set
  `ENVPIN_NEW_MASTER_PASSWORD`.

The current master key is read the usual way: the key file, or `ENVPIN_MASTER_PASSWORD`, or a
prompt. See the [install guide](install.md#change-the-master-key).

```sh
ep server rekey --to password
ep server rekey --to keyfile --key-file /secure/usb/master.key
```

## Exit codes

Most commands use these codes:

| Code | Meaning |
| --- | --- |
| `0` | Success |
| `1` | Error (wrong input, server unreachable, permission denied, and so on). The message goes to stderr. |

`ep run` exits with the code of the command it ran, or one of these codes:

| Code | Meaning |
| --- | --- |
| the command's own code | The command ran and exited with it |
| `126` | The command was found but could not be started (for example it is a directory, or the environment is too large) |
| `127` | The command was not found |
| `128` + signal | On Linux and macOS, the command was killed by a signal |

On Linux and macOS, `SIGTERM`, `SIGHUP` and `SIGQUIT` sent to `ep run` are forwarded to the
command. `Ctrl+C` goes to the command, so its exit code is not lost. `SIGINT` is forwarded only
when `ep run` has no terminal (an agent harness, cron, a service). In a terminal the command
already gets `Ctrl+C` from the terminal itself, so a `kill -INT` aimed at the `ep` process
alone does not reach it; send it to the command, or use `SIGTERM`.

`ep ping` exits with 1 when the server cannot be reached.
