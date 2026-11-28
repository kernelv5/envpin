#!/usr/bin/env bash
# T24 QA 1c: docs/cli.md + install.md example commands run as written in bash and zsh (VAR=value forms, EDITOR forms, generate, history/rollback,
# workspace delete, user/token, logout, completion, backup/restore, rekey) plus first-run files/modes. Fake editor only; no clipboard.
# usage (WSL): bash lin-r1c-examples.sh <envpin-linux>
set -u
unset WAYLAND_DISPLAY
SRC=$1
T=$(mktemp -d /tmp/t24c.XXXXXX); case "$T" in /tmp/t24c.??????) ;; *) exit 9;; esac
export HOME="$T/home"; mkdir -p "$HOME" "$T/bin" "$T/ed dir"
unset $(env | grep -o '^ENVPIN_[A-Z_]*') 2>/dev/null
cp "$SRC" "$T/bin/ep"; chmod +x "$T/bin/ep"; export PATH="$T/bin:$PATH"
PIDS=""; cleanup() { for p in $PIDS; do kill "$p" 2>/dev/null; done; sleep 1; case "$T" in /tmp/t24c.??????) rm -rf "$T";; esac; }; trap cleanup EXIT
hdr() { echo; echo "=== $*"; }
PORT=$((20000 + RANDOM % 15000))
cd "$T"
hdr "first run (stdout/stderr to separate files, not a tty)"
ep server --port $PORT > "$T/server.out" 2> "$T/server.err" & PIDS=$!
sleep 2
sed "s#$HOME#~#g; s/epk_[A-Za-z0-9_-]*/epk_R/" "$T/server.out" | head -6; echo "-- stderr:"; sed "s#$HOME#~#g" "$T/server.err" | head -4
for f in .envpin/envpin-server.yaml .envpin/data .envpin/data/envpin.db .envpin/data/admin-token.txt .envpin/master.key; do printf '%s ' "$f"; stat -c '%a' "$HOME/$f"; done
grep -c epk_ "$T/server.out" "$T/server.err" | tr '\n' ' '; echo "(epk_ occurrences in server logs, expect 0 0)"
TOK=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
hdr "configure --host --port --yes / login via ENVPIN_TOKEN=... ep login (as written)"
ep configure --host 127.0.0.1 --port $PORT --yes
ENVPIN_TOKEN=$TOK ep login
ep ping | head -2
export ENVPIN_TOKEN=$TOK
for n in dev staging ai-agent old; do ep workspace new $n >/dev/null; done
ep workspace select dev; ep workspace show; ep workspace list
ep workspace delete old; ep -w staging secrets set K1 abcdefghijkl >/dev/null; ep workspace delete staging; ep workspace delete staging --force
ep workspace delete default
hdr "secrets set / get / history / rollback / delete"
printf 'prompt-value-123\n' | ep secrets set DB_PASSWORD
ep secrets set LOG_LEVEL debug --plain --tag backend
ep secrets set API_KEY --tag backend --expires 2027-01-31 --desc "Stripe live key" <<< 'long-api-value-1'
printf 'prompt-value-456\n' | ep secrets set DB_PASSWORD >/dev/null
ep secrets get DB_PASSWORD; ep secrets get LOG_LEVEL
ep secrets history DB_PASSWORD
ep secrets rollback DB_PASSWORD --version 1
ep secrets rollback DB_PASSWORD; echo "exit=$? (no --version)"
ep secrets set OLD_KEY abcdefghijkl >/dev/null; ep secrets delete OLD_KEY --yes
ep secrets set OLD2 abcdefghijkl >/dev/null; echo n | ep secrets delete OLD2; echo "exit=$?"
hdr "generate"
ep generate | wc -c; ep generate --length 48 --symbols | wc -c; ep generate --save DB_PASSWORD; ep generate --length 7; ep generate --length 129
hdr "show examples"
ep show --type secret --tag backend; ep show --search db
hdr "notes with fake editor (doc EDITOR forms)"
cat > "$T/ed dir/ed.sh" <<'INNER'
#!/bin/sh
for last; do :; done
echo "note body from fake editor" > "$last"
INNER
chmod +x "$T/ed dir/ed.sh"
export EDITOR='"'"$T/ed dir/ed.sh"'" --wait'
ep notes add "Prod runbook" --tag ops
EDITOR="$T/ed dir/ed.sh" ep notes add ideas
EDITOR="'$T/ed dir/ed.sh' --wait" ep notes edit ideas
unset EDITOR
ep show --type note
hdr "no VISUAL/EDITOR, no terminal: default vi (doc only says Notepad is refused)"
ep notes add viTest < /dev/null; echo "exit=$?"
hdr "user / token as written"
ep user add ai-agent; ep user add alice --password <<< 'alice-web-pass-1' ; ep user grant ai-agent ai-agent --read; ep user list
ep -w ai-agent secrets set DB_PASSWORD agent-db-secret-9 --tag backend >/dev/null
ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label "claude-code laptop" | sed 's/epk_[A-Za-z0-9_-]*/epk_R/'
ep token create --user alice --workspace dev --read-only --label ci | sed 's/epk_[A-Za-z0-9_-]*/epk_R/'
ep token list
ID=$(ep token list | awk '/ci/ {print $1}' | head -1); ep token revoke "$ID"
ep user revoke ai-agent ai-agent; ep user delete alice --yes
ep user grant ai-agent ai-agent --read >/dev/null
hdr "load/run/unload/security examples in bash and zsh (hook)"
for SH in bash zsh; do
cat > "$T/h-$SH.sh" <<INNER
eval "\$(ep shell init $SH)"
ep load; ep load --tag backend --tag postgres; ep -w dev load --verbose
ep unload
ep run --tag backend -- sh -c 'echo lvl=\$LOG_LEVEL'
ep run --tag backend sh -c 'echo nodash lvl=\$LOG_LEVEL'
ep security; ep security off --yes; ep secrets get DB_PASSWORD | cut -c1-6; ep security on
INNER
echo "--- $SH"; $SH "$T/h-$SH.sh" 2>&1
done
hdr "completion, shell init usage"
bash -c 'source <(ep completion bash) && echo bash-completion-ok'
zsh -c 'autoload -U compinit; compinit -u -d "$HOME/.zcd" 2>/dev/null; source <(ep completion zsh); echo zsh-completion-rc=$?' 2>&1 | tail -1
ep completion powershell | head -2 | cut -c1-80
hdr "import/export/backup/restore as written"
printf 'IMP_A=aaaaaaaaaa\nIMP_B=bbbbbbbbbb\n' > .env; printf '{"IMP_C":"cccccccccc"}' > secrets.json
ep import .env; ep import .env --tag prod --tag imported --overwrite; ep import secrets.json --overwrite -w staging
ep export --yes -o backup.env; ep export --format json --tag prod --yes -o prod.json; ep export --yes -o .env --force | tail -1
stat -c '%a %n' backup.env prod.json
ENVPIN_BACKUP_PASSPHRASE=backup-pass-1 ep backup -o nightly.etb
ENVPIN_BACKUP_PASSPHRASE=backup-pass-1 ep backup -o nightly.etb --force | tail -1
ENVPIN_BACKUP_PASSPHRASE=backup-pass-1 ep restore nightly.etb --yes
ENVPIN_BACKUP_PASSPHRASE=wrong-passphrase ep restore nightly.etb --yes; echo "exit=$? (wrong passphrase)"
ep ping | head -1
hdr "logout, status, show version"
unset ENVPIN_TOKEN
ep logout; ep ping | tail -1; ep status | head -3; ep show version | head -3
