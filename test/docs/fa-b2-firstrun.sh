#!/usr/bin/env bash
# B: first-run credential handling: file always; printed only when stdout is a terminal
. "$(dirname "$0")/fa-lib.sh"; fa_init
P=$(fa_port)
echo "### pty (interactive terminal)"
timeout 5 script -qec "ep server --port $P" /dev/null > "$T/pty.out" 2>&1
tr -d '\r' < "$T/pty.out" | sed 's/epk_[A-Za-z0-9_-]*/epk_RED/; s/\(assword[^:]*:  *\).*/\1<pw>/' | sed "s#$HOME#~#g" | head -20
echo "--- file (always):"; sed 's/epk_[A-Za-z0-9_-]*/epk_RED/; s/\(web_password=\).*/\1<pw>/' "$HOME/.envpin/data/admin-token.txt"
rm -rf "$HOME/.envpin"
echo "### stdout piped to a file (service/log): printed?"
ep server --port $P > "$T/log.out" 2> "$T/log.err" & SP=$!; PIDS="$SP"; sleep 2.5
echo "token in stdout log: $(grep -c 'epk_' "$T/log.out") stderr: $(grep -c 'epk_' "$T/log.err")"
PW=$(sed -n 's/^web_password=//p' "$HOME/.envpin/data/admin-token.txt")
echo "password in logs: $(cat "$T/log.out" "$T/log.err" | grep -c -F "$PW")"
sed "s#$HOME#~#g" "$T/log.out" | head -8
echo "file perms: $(stat -c %a "$HOME/.envpin/data/admin-token.txt")"
echo "second start prints nothing new: (file unchanged)"; 
