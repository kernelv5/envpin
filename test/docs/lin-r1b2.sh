#!/usr/bin/env bash
# T24 r1b Linux part 2: just-under value, $(...) warning, EDITOR doc examples. usage: bash lin-r1b2.sh <envpin-lin>
set -u
SRC=$1
T=$(mktemp -d /tmp/t24r1b.XXXXXX)
case "$T" in /tmp/t24r1b.??????) ;; *) echo "bad tmp"; exit 9;; esac
export HOME="$T/home"; mkdir -p "$HOME" "$T/bin" "$T/my editors"
unset $(env | grep -o '^ENVPIN_[A-Z_]*') 2>/dev/null
cp "$SRC" "$T/bin/ep"; chmod +x "$T/bin/ep"
export PATH="$T/bin:$PATH"
PIDS=""
cleanup() { for p in $PIDS; do kill "$p" 2>/dev/null; done; sleep 1; case "$T" in /tmp/t24r1b.??????) rm -rf "$T";; esac; }
trap cleanup EXIT
hdr() { echo; echo "=== $*"; }
PORT=$((20000 + RANDOM % 15000))
cd "$T"
ep server --port $PORT > "$T/server.out" 2> "$T/server.err" & PIDS="$!"
sleep 2
TOK=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
printf '127.0.0.1\n%s\n' $PORT | ep configure >/dev/null
ENVPIN_TOKEN=$TOK ep login
H="Authorization: Bearer $TOK"
put() { python3 - "$2" "$3" > "$T/body.json" <<'PY'
import json,sys
print(json.dumps({"value":sys.argv[2]*int(sys.argv[1]),"type":"secret","sensitive":True,"tags":["lim"]}))
PY
  curl -s -o /dev/null -w "put $1 len=$2: %{http_code}\n" -X PUT -H "$H" -H 'Content-Type: application/json' --data-binary @"$T/body.json" "http://127.0.0.1:$PORT/api/v1/workspaces/default/items/$1"; }
hdr "A1 Linux: key 'K' (entry = 1+1+value): under = value 131069, over = 131070"
# put <key> <len> <char>
put K 131069 u ; put KK 131069 o
cat > "$T/h.sh" <<'INNER'
eval "$(ep shell init bash)"
ep load --tag lim --verbose > "$LT/o.txt" 2>&1; cut -c1-200 "$LT/o.txt"
for k in K KK; do v=${!k-}; if [ -n "$v" ]; then echo "$k: set len=${#v}"; else echo "$k: NOT SET"; fi; done
INNER
LT=$T bash "$T/h.sh"
hdr "L10 \$(...) warning"
cat > "$T/h3.sh" <<'INNER'
eval "$(ep shell init bash)"
x=$(ep load --tag lim)
echo "x=[${x:0:20}] K set? ${K:+yes}"
INNER
bash "$T/h3.sh" 2>&1 | cut -c1-250
hdr "EDITOR examples"
cat > "$T/my editors/edit" <<'INNER'
#!/bin/sh
echo "ARGS(count=$#): $*" >> "$EDLOG"
for last; do :; done
echo "edited-by-fake" >> "$last"
INNER
chmod +x "$T/my editors/edit"
export EDLOG="$T/edlog.txt"
# doc example, with /opt/my editors/edit replaced by our spaced path
export EDITOR="\"$T/my editors/edit\" --wait"
echo "-- doc example (quoted path + arg): notes add / edit"
ep notes add n1; echo "exit=$?"
ep notes edit n1; echo "exit=$?"
echo "-- unquoted spaced path + arg (doc: must quote)"
export EDITOR="$T/my editors/edit --wait"
ep notes add n2; echo "exit=$?"
echo "-- unquoted spaced path, no args (doc: works if existing file)"
export EDITOR="$T/my editors/edit"
ep notes add n3; echo "exit=$?"
ep notes edit n3; echo "exit=$?"
echo "-- single-quoted path + args"
export EDITOR="'$T/my editors/edit' --a --b"
ep notes add n4; echo "exit=$?"
echo "-- code --wait style"
cp "$T/my editors/edit" "$T/bin/fakecode"; export EDITOR="fakecode --wait"
ep notes add n5; echo "exit=$?"
echo "-- VISUAL before EDITOR"
VISUAL="fakecode --visual" EDITOR=nonexistent ep notes edit n5; echo "exit=$?"
sed "s#/tmp/t24r1b.[A-Za-z0-9]*#TMP#g" "$EDLOG"
ep show --type note
ls /tmp/envpin-note* 2>/dev/null | wc -l | sed 's/^/leftover note temp files: /'
