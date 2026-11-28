#!/usr/bin/env bash
# T24 QA 1c: run api_check.sh and api_check2.sh (docs/api.md claims) against a fresh Linux server. usage (WSL): bash lin-r1c-api.sh <envpin-linux>
set -u
unset WAYLAND_DISPLAY
SRC=$1; D=$(cd "$(dirname "$0")" && pwd)
T=$(mktemp -d /tmp/t24c.XXXXXX)
case "$T" in /tmp/t24c.??????) ;; *) echo "bad tmp"; exit 9;; esac
export HOME="$T/home"; mkdir -p "$HOME" "$T/bin" "$T/w"
unset $(env | grep -o '^ENVPIN_[A-Z_]*') 2>/dev/null
cp "$SRC" "$T/bin/ep"; chmod +x "$T/bin/ep"; export PATH="$T/bin:$PATH"
ln -s "$(command -v python3)" "$T/bin/python"
PIDS=""
cleanup() { for p in $PIDS; do kill "$p" 2>/dev/null; done; sleep 1; case "$T" in /tmp/t24c.??????) rm -rf "$T";; esac; }
trap cleanup EXIT
PORT=$((20000 + RANDOM % 15000)); S=http://127.0.0.1:$PORT
ep server --port $PORT > "$T/server.out" 2> "$T/server.err" & PIDS="$!"
sleep 2
F="$HOME/.envpin/data/admin-token.txt"
TOK=$(sed -n 's/^admin_token=//p' "$F")
printf '127.0.0.1\n%s\n' $PORT | ep configure >/dev/null
ENVPIN_TOKEN=$TOK ep login >/dev/null
ep workspace new dev >/dev/null; ep workspace new ai-agent >/dev/null
ep user add ai-agent >/dev/null; ep user grant ai-agent ai-agent --read >/dev/null
printf '%s' 'agent-db-secret-9' | ep -w ai-agent secrets set DB_PASSWORD >/dev/null
printf '%s' 'prompt-value-123' | ep -w dev secrets set DB_PASSWORD --tag backend --tag postgres >/dev/null
ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label qa | grep -o 'epk_[A-Za-z0-9_-]*' > "$T/ro.txt"
echo "##### api_check.sh"
bash "$D/api_check.sh" "$S" "$TOK" "$T/ro.txt" "$T/w" "$F" 2>&1 | sed 's/epk_[A-Za-z0-9_-]*/epk_R/g' | cut -c1-210
echo "##### api_check2.sh"
bash "$D/api_check2.sh" "$S" "$TOK" "$T/w2" 2>&1 | sed 's/epk_[A-Za-z0-9_-]*/epk_R/g' | cut -c1-210
