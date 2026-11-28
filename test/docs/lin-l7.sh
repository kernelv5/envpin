#!/usr/bin/env bash
# L7: SIGKILL of `ep run`: direct child dies (Pdeathsig), grandchildren survive. usage: bash lin-l7.sh <envpin-lin>
set -u
T=$(mktemp -d /tmp/t24r1b.XXXXXX); case "$T" in /tmp/t24r1b.??????) ;; *) exit 9;; esac
export HOME="$T/home"; mkdir -p "$HOME"
cp "$1" "$T/ep"; chmod +x "$T/ep"
unset $(env | grep -o '^ENVPIN_[A-Z_]*') 2>/dev/null
PIDS=""; cleanup() { for p in $PIDS; do kill "$p" 2>/dev/null; done; sleep 1; case "$T" in /tmp/t24r1b.??????) rm -rf "$T";; esac; }; trap cleanup EXIT
PORT=$((20000 + RANDOM % 15000))
"$T/ep" server --port $PORT > "$T/s.out" 2>&1 & PIDS=$!
sleep 2
TOK=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
printf '127.0.0.1\n%s\n' $PORT | "$T/ep" configure >/dev/null; ENVPIN_TOKEN=$TOK "$T/ep" login >/dev/null
printf 'abcdefgh1234' | "$T/ep" secrets set K1 >/dev/null
cat > "$T/child.sh" <<'INNER'
#!/bin/sh
# direct child: spawns a grandchild then waits
sleep 237 &
echo "$$ $!" > "$CHILDINFO"
wait
INNER
chmod +x "$T/child.sh"
export CHILDINFO="$T/info.txt"
"$T/ep" run -- sh "$T/child.sh" & RP=$!
sleep 2
read CP GP < "$T/info.txt"
echo "ep run pid=$RP direct child=$CP grandchild=$GP"
kill -9 $RP; sleep 1
for p in $CP $GP; do if kill -0 $p 2>/dev/null; then echo "pid $p ALIVE"; else echo "pid $p dead"; fi; done
kill $GP 2>/dev/null
