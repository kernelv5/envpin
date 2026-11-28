#!/usr/bin/env bash
T=$(mktemp -d /tmp/fc.XXXXXX); case "$T" in /tmp/fc.??????) ;; *) echo bad; exit 9;; esac
export HOME="$T/home"; mkdir -p "$HOME" "$T/bin"
for v in $(env | grep -o '^ENVPIN_[A-Z_]*'); do unset $v; done
cp /tmp/fc-envpin "$T/bin/ep"; export PATH="$T/bin:$PATH"
PORT=$((20000 + RANDOM % 15000))
timeout 4 script -qec "ep server --port $PORT" /dev/null > "$T/pty.out" 2>&1
tr -d '\r' < "$T/pty.out" | sed 's/epk_[A-Za-z0-9_-]*/epk_.../; s/\(Web UI login: *admin \/ \).*/\1<pw>/' | cat -A | head -12
tr -d '\r' < "$T/pty.out" > "$T/p.txt"
if grep -q -a -E '^Admin token \(shown once\):  epk_[A-Za-z0-9_-]{43}$' "$T/p.txt"; then echo FIRSTRUN_LINE_MATCH; else echo FIRSTRUN_LINE_MISMATCH; fi
case "$T" in /tmp/fc.??????) rm -rf "$T";; esac
