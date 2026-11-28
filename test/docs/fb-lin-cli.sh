#!/usr/bin/env bash
# fb: Parts A+B on Linux bash: help Examples and docs/cli.md fences, README Quick start/Usage, ai-agents.md, install.md (runnable parts).
# usage (WSL): bash fb-lin-cli.sh <envpin-linux> [phase...]   phases: cli readme agents server
SELF=$(dirname "$(readlink -f "$0")")
. "$SELF/fb-lin-lib.sh" "$1" || exit 9; shift; [ -n "${T:-}" ] || exit 9; cd "$T" || exit 9
PH=${*:-cli readme agents server}
has() { case " $PH " in *" $1 "*) return 0;; esac; return 1; }
cat > "$T/ed.sh" <<'INNER'
#!/bin/sh
for last; do :; done
echo "note body from fake editor" > "$last"
INNER
chmod +x "$T/ed.sh"; export VISUAL="$T/ed.sh"; unset EDITOR

if has cli; then
fresh cli
hdr "CLI PHASE: connection"
xx "ping" - ep ping
xx "status" - ep status
xx "status --json" - ep status --json
xx "show version" - ep show version
xx "configure (prompts; defaults answered with random port)" "\n$PORT\n\n" ep configure
xx "configure --host 10.0.0.5 --port 7700 --yes  [SUBST host/port]" - ep configure --host 127.0.0.1 --port $PORT --yes
xx "configure --host 127.0.0.1 --scheme http  [AS WRITTEN; no ping after]" - ep configure --host 127.0.0.1 --scheme http
ls -R "$HOME/.envpin" | head -12
xx "configure --host 127.0.0.1 --port P --scheme http  [SUBST port]" - ep configure --host 127.0.0.1 --port $PORT --scheme http
xx "configure --trust-fingerprint 3f1c...e9a0  [placeholder; SUBST host/port]" - ep configure --host 127.0.0.1 --port $PORT --trust-fingerprint 3f1c...e9a0
xx "ping after configure" - ep ping
xx "login (hidden prompt, piped)" "$TOK\n" ep login
xx "ENVPIN_TOKEN=epk_... ep login [AS WRITTEN placeholder]" - 'ENVPIN_TOKEN=epk_... ep login'
xx "ENVPIN_TOKEN=<real> ep login" - 'ENVPIN_TOKEN=$TOK ep login'
xx "logout" - ep logout
xx "ping after logout" - ep ping
xx "login again" - 'ENVPIN_TOKEN=$TOK ep login'
hdr "workspaces"
xx "workspace show" - ep workspace show
xx "workspace new staging" - ep workspace new staging
for n in dev ai-agent old; do ep workspace new $n > /dev/null; done
xx "workspace list" - ep workspace list
xx "workspace select dev" - ep workspace select dev
xx "workspace delete old (empty)" - ep workspace delete old
ep workspace new old >/dev/null; ep -w old secrets set K1 abcdefghijkl >/dev/null
xx "workspace delete old (non-empty, no --force: expect refuse)" - ep workspace delete old
xx "workspace delete old --force" - ep workspace delete old --force
xx "global: ep -w staging show --type secret" - ep -w staging show --type secret
hdr "secrets"
xx "secrets set DB_PASSWORD (prompt)" "prompt-value-123\n" ep secrets set DB_PASSWORD
xx "secrets set LOG_LEVEL debug --plain --tag backend" - ep secrets set LOG_LEVEL debug --plain --tag backend
xx "secrets set API_KEY ... (stdin value)" "long-api-value-1\n" ep secrets set API_KEY --tag backend --expires 2027-01-31 --desc '"Stripe live key"'
xx "secrets set DB_PASSWORD again (v2)" "prompt-value-456\n" ep secrets set DB_PASSWORD
xx "secrets get DB_PASSWORD" - ep secrets get DB_PASSWORD
xx "secrets get LOG_LEVEL" - ep secrets get LOG_LEVEL
xx "secrets history DB_PASSWORD" - ep secrets history DB_PASSWORD
xx "secrets rollback DB_PASSWORD --version 2" - ep secrets rollback DB_PASSWORD --version 2
xx "secrets rollback (no --version: expect error)" - ep secrets rollback DB_PASSWORD
ep secrets set OLD_KEY abcdefghijkl >/dev/null
xx "secrets delete OLD_KEY (confirm y)" "y\n" ep secrets delete OLD_KEY
ep secrets set OLD_KEY abcdefghijkl >/dev/null
xx "secrets delete OLD_KEY --yes" - ep secrets delete OLD_KEY --yes
xx "show" - ep show
xx "show --type secret --tag backend" - ep show --type secret --tag backend
xx "show --search db" - ep show --search db
xx "show --json (masked field)" - ep show --json
xx "notes add 'Prod runbook' --tag ops (fake VISUAL)" - ep notes add '"Prod runbook"' --tag ops
xx "EDITOR=\"code --wait\" notes add ideas [code is a stub]" - 'EDITOR="code --wait" ep notes add ideas'
xx "notes add ideas2 with doc EDITOR quoting form" - "export EDITOR='\"\$T/ed.sh\" --wait'; ep notes add ideas2"
unset EDITOR
xx "notes edit ideas2" - ep notes edit ideas2
xx "show --type note" - ep show --type note
xx "copy DB_PASSWORD (fake xclip)" - ep copy DB_PASSWORD
echo "clipboard file holds: $(head -c 40 $FBCLIP 2>/dev/null)"
xx "generate" - ep generate
xx "generate --length 48 --symbols" - ep generate --length 48 --symbols
xx "generate --save DB_PASSWORD" - ep generate --save DB_PASSWORD
xx "generate --length 7 (expect error)" - ep generate --length 7
hdr "hook: load / unload / security (current bash shell)"
exs "eval shell init bash" - 'eval "$(ep shell init bash)"'
exs "load" - ep load
echo "DB_PASSWORD loaded? ${DB_PASSWORD:+yes}  LOG_LEVEL=${LOG_LEVEL:-<unset>}"
exs "unload" - ep unload
echo "after unload DB_PASSWORD=${DB_PASSWORD:-<unset>}"
exs "load --tag backend --tag postgres (no match)" - ep load --tag backend --tag postgres
exs "ep -w dev load --verbose" - ep -w dev load --verbose
echo "after -w dev load: LOG_LEVEL=${LOG_LEVEL:-<unset>} API_KEY set? ${API_KEY:+yes}"
exs "unload" - ep unload
exs "security (status)" - ep security
exs "security off (confirm y)" "y\n" ep security off
echo "ENVPIN_SECURITY=${ENVPIN_SECURITY:-<unset>}"
xx "secrets get while off" - ep secrets get API_KEY
exs "security on" - ep security on
echo "ENVPIN_SECURITY=${ENVPIN_SECURITY:-<unset>}"
hdr "run"
printf '#!/bin/sh
echo deploy-stub "$@" "DB=${DB_PASSWORD:+set}"
' > deploy.sh; chmod +x deploy.sh
xx "run -- npm test" - ep run -- npm test
xx "run --tag backend -- go run ./cmd/api [go stub]" - ep run --tag backend -- go run ./cmd/api
ep -w ai-agent secrets set X1 abcdefghijkl --tag backend >/dev/null; ep -w ai-agent secrets set X2 abcdefghijkl --tag backend --tag stripe >/dev/null
xx "run -w ai-agent --tag backend --tag stripe -- ./deploy.sh --dry-run" - ep run -w ai-agent --tag backend --tag stripe -- ./deploy.sh --dry-run
xx "run without -- (D28)" - ep run --tag backend npm test
hdr "import / export"
printf 'A_ONE=1\nB_TWO="two words"\n' > .env; printf 'P1=x1234567890\n' > prod.env; printf '{"J1":"jv-1234567890"}' > secrets.json
xx "import .env" - ep import .env
xx "import prod.env --tag prod --tag imported" - ep import prod.env --tag prod --tag imported
ep workspace new staging >/dev/null 2>&1
xx "import secrets.json --overwrite -w staging" - ep import secrets.json --overwrite -w staging
xx "export -o backup.env (confirm y)" "y\n" ep export -o backup.env
xx "export --format json --tag prod -o prod.json (confirm y)" "y\n" ep export --format json --tag prod -o prod.json
rm -f .env
xx "export --yes -o .env" - ep export --yes -o .env
ls -l backup.env prod.json .env | awk '{print $1,$NF}'
hdr "backup / restore"
export PASSP=fbpass-12345
xx "backup -o envpin-2026-11-25.etb (prompt x2)" "$PASSP\n$PASSP\n" ep backup -o envpin-2026-11-25.etb
xx "ENVPIN_BACKUP_PASSPHRASE=... backup -o nightly.etb --force [real pass]" - 'ENVPIN_BACKUP_PASSPHRASE=$PASSP ep backup -o nightly.etb --force'
xx "ENVPIN_BACKUP_PASSPHRASE=... [AS WRITTEN: literal ...]" - 'ENVPIN_BACKUP_PASSPHRASE=... ep backup -o nightly2.etb --force'
xx "restore envpin-2026-11-25.etb (prompt pass, confirm)" "$PASSP\ny\n" ep restore envpin-2026-11-25.etb
xx "restore nightly.etb --yes (env pass)" - 'ENVPIN_BACKUP_PASSPHRASE=$PASSP ep restore nightly.etb --yes'
xx "ping after restore" - ep ping
hdr "users and tokens"
xx "user add ai-agent" - ep user add ai-agent
xx "user add alice --password (prompt)" "alicepass-12345\nalicepass-12345\n" ep user add alice --password
xx "user grant ai-agent ai-agent --read" - ep user grant ai-agent ai-agent --read
xx "user list" - ep user list
xx "token create run-only (doc example)" - ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label '"claude-code laptop"'
ep user grant alice dev --read-write >/dev/null
xx "token create read-only (doc example)" - ep token create --user alice --workspace dev --read-only --label ci
xx "token list" - ep token list
xx "token revoke tok_... [AS WRITTEN]" - ep token revoke 'tok_...'
xx "user revoke ai-agent ai-agent" - ep user revoke ai-agent ai-agent
xx "user delete ai-agent" - ep user delete ai-agent
hdr "completion / shell init"
xx "completion bash (head)" - 'ep completion bash | head -3'
xx "completion zsh (head)" - 'ep completion zsh | head -3'
xx "completion powershell (head)" - 'ep completion powershell | head -3'
xx "source <(ep completion bash)" - 'source <(ep completion bash); complete -p ep'
xx "shell init zsh (head)" - 'ep shell init zsh | head -3'
fi

if has pty; then
fresh pty
hdr "PTY PHASE: interactive forms on a real terminal"
printf 'ptyval-1234567890
' | ep secrets set DB_PASSWORD >/dev/null
xp "ptyval-9999
ptyval-9999
" ep secrets set DB_PASSWORD
xp "y
" ep secrets delete DB_PASSWORD
printf 'ptyval-1234567890
' | ep secrets set DB_PASSWORD >/dev/null
xp "y
" ep export -o backup.env
xp "y
" ep export --format json --tag prod -o prod.json
xp "" ep export --yes -o dev.env
ep user add ai-agent >/dev/null
xp "y
" ep user delete ai-agent
xp "n
" ep secrets delete DB_PASSWORD
xp "pass-12345678
pass-12345678
" ep backup -o pty.etb
xp "pass-12345678
y
" ep restore pty.etb
xp "


" ep configure
xp "$TOK
" ep login
echo "--- token revoke real id"
ID=$(ep token list --json | python3 -c 'import sys,json; d=json.load(sys.stdin); d=d.get("tokens",d) if isinstance(d,dict) else d; print(d[0]["id"])')
echo "first token id: $ID (not revoking admin); create + revoke a throwaway"
TID=$(ep token create --user admin --label qa-throwaway --json | python3 -c 'import sys,json; print(json.load(sys.stdin)["id"])' 2>/dev/null); echo "throwaway id: $TID"
xx "token revoke <id>" - ep token revoke "$TID"
xx "copy DB_PASSWORD (fake xclip, DISPLAY set)" - ep copy DB_PASSWORD
echo "clipboard file holds: $(head -c 40 $FBCLIP 2>/dev/null)"
fi

if has readme; then
fresh readme
hdr "README PHASE: Quick start (server+configure+login done by fresh with substitutions), then Usage top to bottom"
exs "shell hook" - 'eval "$(ep shell init bash)"'
xx "secrets set DB_PASSWORD s3cr3t-value --tag backend" - ep secrets set DB_PASSWORD s3cr3t-value --tag backend
exs "ep load --tag backend" - ep load --tag backend
echo "DB_PASSWORD=${DB_PASSWORD:-<unset>}"
exs "unload" - ep unload
echo "--- Usage block, line by line (README order)"
xx "workspace new staging" - ep workspace new staging
xx "workspace select staging" - ep workspace select staging
xx "workspace list" - ep workspace list
xx "set API_KEY" - ep secrets set API_KEY s3cr3t-value --tag backend --tag stripe --expires 2027-01-31 --desc '"Stripe live key"'
xx "set LOG_LEVEL" - ep secrets set LOG_LEVEL debug --plain --tag backend
xx "set DB_PASSWORD" - ep secrets set DB_PASSWORD s3cr3t-value --tag backend --tag postgres
xx "set API_KEY v2" - ep secrets set API_KEY s3cr3t-value-2 --tag backend --tag stripe
xx "get API_KEY" - ep secrets get API_KEY
xx "history API_KEY" - ep secrets history API_KEY
xx "rollback API_KEY --version 2" - ep secrets rollback API_KEY --version 2
xx "show --type secret --tag backend" - ep show --type secret --tag backend
xx "show --search db" - ep show --search db
exs "load --tag backend --tag postgres" - ep load --tag backend --tag postgres
echo "DB_PASSWORD set? ${DB_PASSWORD:+yes}"
exs "unload" - ep unload
xx "run --tag backend -- npm test" - ep run --tag backend -- npm test
exs "security off" "y\n" ep security off
exs "security on" - ep security on
xx "copy API_KEY (fake clipboard)" - ep copy API_KEY
xx "generate --length 40 --symbols" - ep generate --length 40 --symbols
xx "generate --save DB_PASSWORD" - ep generate --save DB_PASSWORD
xx "notes add 'Prod runbook' --tag ops (fake VISUAL)" - ep notes add '"Prod runbook"' --tag ops
printf 'IMP=abc123456789\n' > .env
xx "import .env --tag imported" - ep import .env --tag imported
xx "export --format env -o dev.env (y)" "y\n" ep export --format env -o dev.env
xx "user add ai-agent" - ep user add ai-agent
xx "user grant ai-agent staging --read" - ep user grant ai-agent staging --read
xx "token create ... staging" - ep token create --user ai-agent --workspace staging --run-only --ttl 24h --label '"claude-code laptop"'
xx "backup -o envpin-backup.etb" "fbpass-12345\nfbpass-12345\n" ep backup -o envpin-backup.etb
xx "restore envpin-backup.etb" "fbpass-12345\ny\n" ep restore envpin-backup.etb
fi

if has agents; then
fresh agents
hdr "AGENTS PHASE: docs/ai-agents.md setup block"
xx "workspace new ai-agent" - ep workspace new ai-agent
xx "user add ai-agent" - ep user add ai-agent
xx "user grant ai-agent ai-agent --read" - ep user grant ai-agent ai-agent --read
xx "-w ai-agent secrets set DB_PASSWORD (prompt)" "pw-value-12345\n" ep -w ai-agent secrets set DB_PASSWORD
xx "-w ai-agent secrets set STRIPE_KEY --tag stripe (prompt)" "stripe-value-123\n" ep -w ai-agent secrets set STRIPE_KEY --tag stripe
ep -w ai-agent secrets set APP_MODE prod --plain --tag backend >/dev/null
echo "--- token create (capture)"
TOKJ=$(ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label "claude-code laptop" --json); echo "$TOKJ" | mask | head -c 300; echo
RO=$(echo "$TOKJ" | python3 -c 'import sys,re; t=sys.stdin.read(); print(re.search(r"epk_[A-Za-z0-9_-]+",t).group(0))'); export RO
echo "run-only token len ${#RO}"
echo "$TOK" > "$T/admin.tok"; echo "$RO" > "$T/ro.tok"; echo "$PORT" > "$T/port.txt"
hdr "Route B as the agent (env only, isolated client config)"
mkdir -p "$T/agenthome"
xx "agent: ENVPIN_SERVER/TOKEN/WORKSPACE then ep run --tag backend -- npm test" - 'HOME=$T/agenthome ENVPIN_SERVER=http://127.0.0.1:$PORT ENVPIN_TOKEN=$RO ENVPIN_WORKSPACE=ai-agent ep run --tag backend -- npm test'
xx "agent: run without ENVPIN_WORKSPACE (README says: workspace not found)" - 'HOME=$T/agenthome ENVPIN_SERVER=http://127.0.0.1:$PORT ENVPIN_TOKEN=$RO ep run --tag backend -- npm test'
xx "agent: secrets get must be forbidden" - 'HOME=$T/agenthome ENVPIN_SERVER=http://127.0.0.1:$PORT ENVPIN_TOKEN=$RO ENVPIN_WORKSPACE=ai-agent ep secrets get DB_PASSWORD'
xx "agent: run echoing a secret is redacted" - 'HOME=$T/agenthome ENVPIN_SERVER=http://127.0.0.1:$PORT ENVPIN_TOKEN=$RO ENVPIN_WORKSPACE=ai-agent ep run -- sh -c "echo \$DB_PASSWORD"'
xx "token list" - ep token list
xx "token revoke tok_... [AS WRITTEN]" - ep token revoke 'tok_...'
xx "user delete ai-agent" - ep user delete ai-agent
fi

if has server; then
hdr "SERVER PHASE (Linux only)"
fresh srv
xx "server install --dry-run" - ep server install --dry-run
xx "server install (writes under temp HOME only)" - ep server install
ls -la "$HOME/.config/systemd/user" 2>&1 | head -5
echo "--- server flags doc example: --port 8800 (random port, own HOME)"
export HOME="$T/home-s2"; mkdir -p "$HOME"; P2=$((20000 + RANDOM % 15000))
ep server --port $P2 > "$T/s2.out" 2>&1 & PIDS="$PIDS $!"; sleep 3; curl -s http://127.0.0.1:$P2/api/v1/health; echo
echo "--- server --address 0.0.0.0 --tls --allowed-cidrs 10.0.0.0/8 (random port)"
export HOME="$T/home-s3"; mkdir -p "$HOME"; P3=$((20000 + RANDOM % 15000))
ep server --address 0.0.0.0 --port $P3 --tls --allowed-cidrs 10.0.0.0/8 > "$T/s3.out" 2>&1 & PIDS="$PIDS $!"; sleep 4
curl -sk https://127.0.0.1:$P3/api/v1/health; echo " (from 127.0.0.1 with allowed_cidrs 10/8: expect refusal/empty)"; head -5 "$T/s3.out" | mask
echo "--- non-loopback without --tls must refuse"
export HOME="$T/home-s4"; mkdir -p "$HOME"; timeout 8 ep server --address 0.0.0.0 --port $((20000 + RANDOM % 15000)) 2>&1 | head -3; echo "rc=${PIPESTATUS[0]}"
fi
echo; echo "ALL DONE"
