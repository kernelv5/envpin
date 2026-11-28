#!/usr/bin/env bash
# Repro: does `ep run` in zsh (with hook) lose PATH entries? usage: lin-zsh-path.sh <linux envpin binary>
set -u
SRC=$1
T=$(mktemp -d /tmp/t24zsh.XXXXXX)
case "$T" in /tmp/t24zsh.??????) ;; *) exit 9;; esac
export HOME="$T/home"; mkdir -p "$HOME" "$T/bin"
cp "$SRC" "$T/bin/ep"; chmod +x "$T/bin/ep"; export PATH="$T/bin:$PATH"
PIDS=""
cleanup() { for p in $PIDS; do kill "$p" 2>/dev/null; done; sleep 1; case "$T" in /tmp/t24zsh.??????) rm -rf "$T";; esac; }
trap cleanup EXIT
PORT=$((20000 + RANDOM % 15000))
ep server --port $PORT > "$T/s.out" 2>&1 & PIDS=$!
sleep 2
TOK=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
printf '127.0.0.1\n%s\n' $PORT | ep configure >/dev/null
ENVPIN_TOKEN=$TOK ep login >/dev/null
printf '%s' 'p@ss-w0rd-long-enough' | ep secrets set DB_PASSWORD >/dev/null
echo "outer PATH=$PATH"
echo "--- bash, hook"
bash -c 'eval "$(ep shell init bash)"; ep run -- sh -c "echo PATH=\$PATH; command -v base64"'
echo "--- zsh, hook"
zsh -c 'eval "$(ep shell init zsh)"; echo "zsh PATH=$PATH"; ep run -- sh -c "echo PATH=\$PATH; command -v base64"'
echo "--- zsh, no hook"
zsh -c 'ep run -- sh -c "echo PATH=\$PATH; command -v base64"'
echo "--- zsh, base64 itself"
zsh -c 'command -v base64; printf %s abc | base64'
echo "--- zsh, env var named path (zsh ties path to PATH)"
zsh -c 'eval "$(ep shell init zsh)"; ep secrets set GOOD v1234567890 --plain >/dev/null; ep run -- sh -c "echo \$GOOD"'
