#!/usr/bin/env bash
# T24 QA 1c: Linux `load` entry-size boundary (128 KiB for NAME=value+NUL) and the 1 MiB total cap, bash and zsh.
# usage (WSL): bash /mnt/c/.../test/docs/lin-r1c-load.sh /mnt/c/.../envpin-linux
set -u
unset WAYLAND_DISPLAY
SRC=$1
T=$(mktemp -d /tmp/t24c.XXXXXX)
case "$T" in /tmp/t24c.??????) ;; *) echo "bad tmp"; exit 9;; esac
export HOME="$T/home"; mkdir -p "$HOME" "$T/bin"
unset $(env | grep -o '^ENVPIN_[A-Z_]*') 2>/dev/null
cp "$SRC" "$T/bin/ep"; chmod +x "$T/bin/ep"
export PATH="$T/bin:$PATH"
PIDS=""
cleanup() { for p in $PIDS; do kill "$p" 2>/dev/null; done; sleep 1; case "$T" in /tmp/t24c.??????) rm -rf "$T";; esac; }
trap cleanup EXIT
PORT=$((20000 + RANDOM % 15000))
export T; cd "$T"
ep server --port $PORT > "$T/server.out" 2> "$T/server.err" & PIDS="$!"
sleep 2
TOK=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
printf '127.0.0.1\n%s\n' $PORT | ep configure >/dev/null
ENVPIN_TOKEN=$TOK ep login >/dev/null
put() { # key, value-length, tag
  python3 - "$1" "$2" "$3" > "$T/body.json" <<'PY'
import json,sys
print(json.dumps({"value":"v"*int(sys.argv[2]),"type":"secret","sensitive":True,"tags":[sys.argv[3]]}))
PY
  curl -s -o /dev/null -w "$1 len=$2 put=%{http_code}\n" -X PUT -H "Authorization: Bearer $TOK" -H 'Content-Type: application/json' --data-binary @"$T/body.json" "http://127.0.0.1:$PORT/api/v1/workspaces/default/items/$1"
}
LONG=$(printf 'N%.0s' $(seq 1 200))
# limit: len(name)+1+len(value)+1 <= 131072  =>  len(name)+len(value) <= 131070
put KA 131068 lim      # 2+131068 = 131070 -> loads
put KB 131069 lim      # 131071 -> skipped
put KC 131072 lim      # value alone = 128 KiB -> skipped
put KD 131000 lim      # loads
put "$LONG" 130870 lim # 200+130870 = 131070 -> loads
put "${LONG}X" 130870 lim # 201+130870 = 131071 -> skipped
for SH in bash zsh; do
  echo "=== $SH"
  cat > "$T/hook-$SH.sh" <<INNER
eval "\$(ep shell init $SH)"
ep load --tag lim --verbose 2> \$T/o.txt; cut -c1-110 \$T/o.txt
for k in KA KB KC KD "$LONG" "${LONG}X"; do
  n=\$(printenv "\$k" | tr -d '\n' | wc -c)
  echo "\${#k}-char name: value length in env = \$n"
done
ep unload
INNER
  $SH "$T/hook-$SH.sh" 2>&1
done
echo "=== 1 MiB total cap"
for i in $(seq 1 14); do put "BIG$i" 100000 big; done | tail -1
for SH in bash zsh; do
  echo "--- $SH"
  cat > "$T/cap-$SH.sh" <<INNER
eval "\$(ep shell init $SH)"
before=\$(env | wc -c)
ep load --tag big 2> \$T/o.txt; grep -c skipped \$T/o.txt | sed 's/^/skipped warnings: /'; grep -v skipped \$T/o.txt | cut -c1-120; grep skipped \$T/o.txt | head -1 | cut -c1-230
after=\$(env -0 | tr -cd '\0' | wc -c)
echo "env bytes before=\$before after=\$(env -0 | wc -c)"
/bin/true && echo "child starts: ok"
ls / >/dev/null && echo "ls starts: ok"
ep unload
INNER
  $SH "$T/cap-$SH.sh" 2>&1
done
