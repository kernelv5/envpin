#!/usr/bin/env bash
# T24 QA 1c: README/install.md claim: first-run admin token + web password are printed when stdout is a terminal (pty via script(1)). usage (WSL): bash lin-r1c-tty.sh <envpin-linux>
set -u
SRC=$1
T=$(mktemp -d /tmp/t24c.XXXXXX); case "$T" in /tmp/t24c.??????) ;; *) exit 9;; esac
export HOME="$T/home"; mkdir -p "$HOME" "$T/bin"
unset $(env | grep -o '^ENVPIN_[A-Z_]*') 2>/dev/null
cp "$SRC" "$T/bin/ep"; chmod +x "$T/bin/ep"; export PATH="$T/bin:$PATH"
cleanup() { sleep 1; case "$T" in /tmp/t24c.??????) rm -rf "$T";; esac; }; trap cleanup EXIT
PORT=$((20000 + RANDOM % 15000))
timeout 6 script -qec "ep server --port $PORT" /dev/null > "$T/pty.out" 2>&1
sed 's/epk_[A-Za-z0-9_-]*/epk_REDACTED/; s/\(Web UI password[^:]*: \).*/\1<pw>/; s/\(web_password=\).*/\1<pw>/' "$T/pty.out" | tr -d '\r' | sed "s#$HOME#~#g" | head -20
echo "--- file"; sed 's/epk_[A-Za-z0-9_-]*/epk_REDACTED/; s/\(web_password=\).*/\1<pw>/' "$HOME/.envpin/data/admin-token.txt"
