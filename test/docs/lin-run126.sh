#!/usr/bin/env bash
# cli.md exit codes: run with oversized environment -> 126?; directory as command -> 126. usage: bash lin-run126.sh <envpin-lin>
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
for i in 01 02 03 04 05 06 07 08 09 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25; do
  python3 -c "import json;print(json.dumps({'value':'x'*100000,'type':'secret','sensitive':True}))" > "$T/b.json"
  curl -s -o /dev/null -X PUT -H "Authorization: Bearer $TOK" -H 'Content-Type: application/json' --data-binary @"$T/b.json" "http://127.0.0.1:$PORT/api/v1/workspaces/default/items/BIG_$i"
done
"$T/ep" run -- true > "$T/o.txt" 2>&1; echo "run with 2.5MB env: exit=$?"; cut -c1-300 "$T/o.txt"
"$T/ep" -w default run -- /tmp > "$T/o2.txt" 2>&1; echo "dir as command: exit=$?"; cut -c1-200 "$T/o2.txt"
