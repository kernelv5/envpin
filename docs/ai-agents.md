# AI agents

AI agents often need credentials: a database password for a test, or an API key for a deploy. Agents
should not see those values. envpin gives an agent a scoped token. The agent then uses the secrets
without the values appearing in what it reads.

There are two routes. Use the one that your setup allows:

| Route | How the agent reaches envpin | Values in what the agent reads? |
| --- | --- | --- |
| **A. MCP endpoint** | Its MCP client calls `/mcp` on the server | No. Output is redacted. |
| **B. CLI only** | It runs `ep run -- <command>` in its own terminal | No. The child process gets the values, and the output is redacted. |

Both routes use the same token rules. Both are logged in the audit log.

Contents:

- [Recommended setup](#recommended-setup)
- [Route A: MCP endpoint](#route-a-mcp-endpoint)
- [Route B: CLI](#route-b-cli)
- [Instructions for the agent](#instructions-for-the-agent)
- [Revoke an agent](#revoke-an-agent)
- [Audit](#audit)
- [What a leak looks like, and its limits](#limits)

## Recommended setup

Use one user per agent, with read access to one workspace, and a short token. An agent then can
see only what you give it, and you can revoke it without touching other users.

Run these as an admin on the server:

```sh
ep workspace new ai-agent
ep user add ai-agent
ep user grant ai-agent ai-agent --read

# put the secrets the agent needs into its workspace (prompts for each value)
ep -w ai-agent secrets set DB_PASSWORD --tag backend
ep -w ai-agent secrets set STRIPE_KEY --tag stripe

# a run-only token that lives 24 hours
ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label "claude-code laptop"
```

Copy the token from the output. It is shown once. Give it to the agent's environment only. Do not
write it into a file in your project.

What each flag does:

- `user add` creates a user with no web UI login.
- `user grant ... --read` gives the agent's user read access to the workspace. The token below is
  limited to that workspace.
- `--workspace ai-agent` limits the token to that one workspace.
- `--run-only` lets the token run commands with secrets. Every read route refuses to give it a
  value; only the run flow of `ep run` receives them, to hand to the command (see
  [Limits](#limits)).
- `--ttl 24h` makes the token expire after 24 hours. Run-only tokens default to 24 hours when you
  leave out `--ttl`.

Create a new token each day, or give the agent a longer-lived token only when you need one.

## Route A: MCP endpoint

The server speaks MCP (Streamable HTTP) at `/mcp`. The agent's MCP client connects with its token.

### Config for Claude Code

Add this to the project's `.mcp.json`, or to the user-level MCP config:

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

Keep the real token out of the file. The snippet reads it from the `ENVPIN_TOKEN` environment
variable. Claude Code expands `${ENVPIN_TOKEN}` in `.mcp.json`. Set the variable in the shell that
starts the agent:

```sh
export ENVPIN_TOKEN=epk_...
```

```powershell
$env:ENVPIN_TOKEN = 'epk_...'
```

Other MCP clients may take the same JSON. Check their docs for the header syntax and for variable
expansion. Use `https://` in the URL when TLS is on.

### The five tools

| Tool | Returns | Run-only token |
| --- | --- | --- |
| `list_workspaces` | Workspace names the token can use, with the access level | yes |
| `list_items(workspace, tags?, type?)` | Keys, tags, types, descriptions. Never values. | yes |
| `run_with_secrets(command, workspace, tags?, cwd?, timeout_s?)` | Exit code, stdout and stderr. Secrets are injected, and any value in the output is replaced by `[REDACTED:KEY]`. | yes, when enabled (see below) |
| `get_secret(workspace, key)` | The clear value of one secret | **no**. The call is refused. |
| `read_note(workspace, title)` | The text of a note | **no**. The call is refused. |

A run-only token sees all five tools in its list. The two that return values refuse to run for it.
Agents that follow the tool descriptions use `list_items` and `run_with_secrets` only.

### `run_with_secrets`

This tool runs a command **on the server machine**, with the workspace's secrets in its environment.
It is off by default. Turn it on in the server config:

```yaml
mcp:
  enabled: true
  allow_run: true
  run_allowlist: ["npm test", "pytest", "terraform plan"]
```

Or with flags and environment variables:

```sh
ep server run --mcp-allow-run --mcp-run-allowlist "npm test,pytest"
ENVPIN_MCP_ALLOW_RUN=true ENVPIN_MCP_RUN_ALLOWLIST="npm test,pytest" ep server run
```

Arguments:

| Argument | Meaning |
| --- | --- |
| `command` | The command line, for example `"npm test"`. It is split into arguments and run without a shell. |
| `workspace` | Workspace whose secrets are injected |
| `tags` | Optional. Inject only secrets that carry all of these tags. |
| `cwd` | Optional. An absolute path to an existing directory on the server. |
| `timeout_s` | Optional. Seconds before the command is killed. Default 60, maximum 600. |

How it behaves:

- The command runs **without a shell**. Pipes (`|`), redirects (`>`), `&&`, `;` and `$VAR` do not
  work. Quote arguments that contain spaces.
- Only secrets (not notes) that are not expired are injected.
- Stdout and stderr are each capped at 1 MiB.
- The `ENVPIN_*` variables of the server are removed from the child environment. The master
  password never reaches the command.
- Every call is logged with the action `mcp.run`, together with the token label.

#### Allowlist and its limits

`run_allowlist` is a list of command prefixes. The server checks the leading words of the command
against each entry, word by word:

- `npm` allows `npm test`, `npm install` and `npm exec`.
- `npm test` allows `npm test --watch`, but not `npm install`.
- The first word must match exactly. `npm;` and `/tmp/evil/npm` do not match `npm`. On Windows the
  first word is compared without case.

Limits to know:

- **A prefix is as strong as the program it names.** `npm` allows `npm exec`, and `npm exec` can
  start any program. `pytest` can run any Python code in your project. Allow the narrowest prefix
  you can, such as `npm test`.
- **An empty list allows every command** once `allow_run` is `true`. Always set a list.
- **Commands run as the server's user.** On Windows, the service runs as `LocalSystem`. A command
  then runs with full rights on the machine.
- The allowlist does not stop a command from writing the secret to a file, or sending it over the
  network. Only the output is redacted.

### Redaction

Output from `run_with_secrets` and `ep run` is scanned for the exact values of the secrets. A
match is replaced by `[REDACTED:KEY]`. Values shorter than 4 bytes are not redacted, because
replacing them would mangle normal output. Read [Limits](#limits) before you rely on this.

## Route B: CLI

Use this route when MCP is blocked, or when your agent runs commands in a terminal. The agent runs
`ep run`, like a developer does. The token comes from the environment, not from a file.

```sh
export ENVPIN_TOKEN=epk_...              # run-only, 24 h, workspace "ai-agent"
export ENVPIN_WORKSPACE=ai-agent         # needed unless the token's workspace is the selected one (or pass -w)
ep run --tag backend -- npm test
```

```powershell
$env:ENVPIN_TOKEN = 'epk_...'
$env:ENVPIN_WORKSPACE = 'ai-agent'
ep run --tag backend -- npm test
```

- The secrets go into the one process that `ep run` starts. Nothing is written to disk.
- The agent sees only the command's output, which is redacted.
- Put envpin's flags before the command. The `--` before the command is recommended, but optional.
- The exit code of `ep run` is the exit code of the command. See [Exit codes](cli.md#exit-codes).
- `ENVPIN_TOKEN` also goes into the child environment, so nested `ep` calls work. The token
  itself is redacted from the output, like any secret.

The agent's machine needs the `ep` binary. It does not need a server config. It connects to the
server with `ENVPIN_SERVER`, or with the server address stored by `ep configure`:

```sh
export ENVPIN_SERVER=http://127.0.0.1:7700
```

For a self-signed TLS server, run `ep configure` once on the agent's machine. It pins the
certificate fingerprint.

## Instructions for the agent

Add this line to the project's `CLAUDE.md` (for Claude Code) or `AGENTS.md` (for other agents):

```text
Use `ep run -- <cmd>` for anything needing credentials. Never print or `export` secrets.
```

The agent then uses `ep run` for commands that need a secret, and does not print one.

## Revoke an agent

Revoke a single token. The change takes effect on the next request:

```sh
ep token list
ep token revoke tok_...
```

Remove the agent's user, and all of its tokens:

```sh
ep user delete ai-agent
```

Revoking one token never affects other users or agents.

To cut off MCP for everyone, set `mcp.enabled: false` in the server config, and restart the server.
To stop all command runs through MCP, set `mcp.allow_run: false`.

## Audit

Every agent call is written to the audit log with the token label:

- MCP calls use action names that start with `mcp.` (for example `mcp.list_items` and `mcp.run`).
- `ep run` uses the action `env.run`.

The audit log never stores values. There is no CLI command for it. Use the web UI (Audit log) or
`GET /api/v1/audit`. See [REST API](api.md).

## Limits

- **Redaction is best effort.** It replaces exact matches of secret values. It does not catch a
  value that the command encodes or changes, such as base64, URL-encoding, reversed text, or a value
  split across lines in a way that changes its bytes. A hostile agent can leak a secret on purpose.
- **A run-only token limits damage, but it does not make a hostile agent safe.** The agent can still
  use the secrets through the commands you allow. On the CLI route the token is also what
  `ep run` uses to fetch the values (`POST /api/v1/env` with `purpose=run`), so a program that
  holds the token and calls that route directly gets them. Allow only the commands you trust.
- **Keep the workspace small.** Put only the secrets that the agent needs in its workspace.
- **Prefer short tokens.** A token that expires after 24 hours limits what a leaked token can do.
- **Output size.** Output of `run_with_secrets` is capped at 1 MiB (1,048,576 bytes) per stream.
  Output past the cap is dropped, and the command keeps running until it exits or times out. When a
  stream was cut, envpin appends the line `[output truncated at 1 MiB]` (preceded by a newline) to
  it, so a cut stream is about 28 bytes longer than 1 MiB. `ep run`
  streams the command's output as it comes, without a cap.
