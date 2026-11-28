#!/usr/bin/env bash
# T24 r1b Linux checks. usage (in WSL): bash lin-r1b.sh /mnt/c/.../envpin-lin
# All state under one mktemp dir with its own HOME. Only PIDs this script starts are killed.
set -u
SRC=$1
T=$(mktemp -d /tmp/t24r1b.XXXXXX)
case "$T" in /tmp/t24r1b.??????) ;; *) echo "bad tmp"; exit 9;; esac
export HOME="$T/home"; mkdir -p "$HOME" "$T/bin"
unset $(env | grep -o '^ENVPIN_[A-Z_]*') 2>/dev/null
cp "$SRC" "$T/bin/ep"; chmod +x "$T/bin/ep"
export PATH="$T/bin:$PATH"
PIDS=""
cleanup() { for p in $PIDS; do kill "$p" 2>/dev/null; done; sleep 1; case "$T" in /tmp/t24r1b.??????) rm -rf "$T";; esac; }
trap cleanup EXIT
hdr() { echo; echo "=== $*"; }
PORT=$((20000 + RANDOM % 15000))
cat > "$T/gen.sh" <<'INNER'
#!/bin/sh
head -c 3000000 /dev/zero | tr '\0' 'o'
head -c 3000000 /dev/zero | tr '\0' 'e' >&2
echo "pw=$DB_PASSWORD"
INNER
cd "$T"
ep server --port $PORT --mcp-allow-run --mcp-run-allowlist "sh" > "$T/server.out" 2> "$T/server.err" & PIDS="$!"
sleep 2
TOK=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
printf '127.0.0.1\n%s\n' $PORT | ep configure >/dev/null
ENVPIN_TOKEN=$TOK ep login
H="Authorization: Bearer $TOK"
put() { # key len char tags
  python3 - "$1" "$2" "$3" > "$T/body.json" <<'PY'
import json,sys
print(json.dumps({"value":sys.argv[3]*int(sys.argv[2]),"type":"secret","sensitive":True,"tags":["lim"]}))
PY
  curl -s -o /dev/null -w "put $1 len=$2: %{http_code}\n" -X PUT -H "$H" -H 'Content-Type: application/json' --data-binary @"$T/body.json" "http://127.0.0.1:$PORT/api/v1/workspaces/default/items/$1"
}
hdr "A1 Linux per-entry limit (key K, entry=K=value; limit 131071 bytes)"
put K1 131069 a   # entry 131071 -> ok
put K2 131070 b   # entry 131072 = 128 KiB exactly
put K3 131072 c   # value exactly 128 KiB
put K4 131100 d   # clearly over
put K5 100000 e   # well under
cat > "$T/h1.sh" <<'INNER'
eval "$(ep shell init bash)"
ep load --tag lim --verbose > "$LT/out.txt" 2>&1; cut -c1-260 "$LT/out.txt"
for k in K1 K2 K3 K4 K5; do v=${!k-}; if [ -n "$v" ]; then echo "$k: set len=${#v}"; else echo "$k: NOT SET"; fi; done
echo "later command still runs:"; /bin/true && echo ok-true
ep unload
INNER
LT=$T bash "$T/h1.sh"
hdr "A1 Linux 1 MiB total cap: 12 secrets of 100000 bytes (1.2 MB)"
for i in 01 02 03 04 05 06 07 08 09 10 11 12; do put "T_$i" 100000 x >/dev/null; done
cat > "$T/h2.sh" <<'INNER'
eval "$(ep shell init bash)"
ep load --tag lim --verbose > "$LT/out.txt" 2>&1; cut -c1-330 "$LT/out.txt"
n=0; tot=0; for k in $(compgen -e | grep '^T_'); do n=$((n+1)); done; echo "T_ vars set: $n"
echo "env bytes: $(env | wc -c)"
/bin/true && echo "later command ok"; ls / >/dev/null && echo "ls ok"
INNER
LT=$T bash "$T/h2.sh"
hdr "A1 warnings contain no values (grep for run of x)"
LT=$T bash "$T/h2.sh" 2>&1 | grep -c 'xxxxxxxxxx' | sed 's/^/lines with value chars (expect 0): /'
hdr "L8: key > 128 chars and audit key= filter"
LK=$(python3 -c "print('K'+'A'*199)")
curl -s -o /dev/null -w "put 200-char key: %{http_code}\n" -X PUT -H "$H" -H 'Content-Type: application/json' -d '{"value":"longkeyvalue123","type":"secret","sensitive":true}' "http://127.0.0.1:$PORT/api/v1/workspaces/default/items/$LK"
curl -s -H "$H" "http://127.0.0.1:$PORT/api/v1/audit?key=$LK" | python3 -c "import sys,json; d=json.load(sys.stdin); print('audit key=<200 chars> events:', len(d['events']))"
curl -s -H "$H" "http://127.0.0.1:$PORT/api/v1/audit?action=write&limit=3" | python3 -c "import sys,json; d=json.load(sys.stdin); [print('event key len', len(e.get('key') or ''), (e.get('key') or '')[:12]) for e in d['events']]"
SH=$(python3 -c "print('S'+'B'*127)")
curl -s -o /dev/null -X PUT -H "$H" -H 'Content-Type: application/json' -d '{"value":"shortervalue123","type":"secret","sensitive":true}' "http://127.0.0.1:$PORT/api/v1/workspaces/default/items/$SH"
curl -s -H "$H" "http://127.0.0.1:$PORT/api/v1/audit?key=$SH" | python3 -c "import sys,json; d=json.load(sys.stdin); print('audit key=<128 chars> events:', len(d['events']))"
hdr "L10: bash subshell warning"
bash -c 'eval "$(ep shell init bash)"; echo y | ep security off; echo "SEC=${ENVPIN_SECURITY-unset}"' 2>&1
bash -c 'eval "$(ep shell init bash)"; x=$(ep load --tag lim 2>&1 | head -c 200); echo "after \$(...) T_01 set? ${T_01:+yes}"' 2>&1 | cut -c1-300
zsh -c 'eval "$(ep shell init zsh)"; echo y | ep security off; echo "zsh SEC=${ENVPIN_SECURITY-unset}"' 2>&1
hdr "A4 MCP run_with_secrets ~3MB stdout + ~3MB stderr"
ep workspace new mcpws >/dev/null; printf '%s' 'mcp-secret-value-77' | ep -w mcpws secrets set DB_PASSWORD >/dev/null
curl -s -X POST "http://127.0.0.1:$PORT/mcp" -H "$H" -H "Content-Type: application/json" -H "Accept: application/json, text/event-stream" \
 -d "{\"jsonrpc\":\"2.0\",\"id\":9,\"method\":\"tools/call\",\"params\":{\"name\":\"run_with_secrets\",\"arguments\":{\"command\":\"sh $T/gen.sh\",\"workspace\":\"mcpws\",\"timeout_s\":60}}}" > "$T/mcp.out"
python3 - "$T/mcp.out" <<'PY'
import sys,json,re
t=open(sys.argv[1],encoding='utf-8').read()
m=re.search(r'\{.*\}',t,re.S); d=json.loads(m.group(0))
print('keys',list(d.get('result',d).keys()))
res=d['result']
if 'structuredContent' in res: print('structured keys', list(res['structuredContent'].keys()))
for c in res.get('content',[]):
    txt=c.get('text','')
    print('content text bytes', len(txt.encode()))
    try:
        j=json.loads(txt)
        for k,v in j.items():
            if isinstance(v,str): print(k,'bytes',len(v.encode()),'tail',repr(v[-40:]),'o-count',v.count('o'),'e-count',v.count('e'))
            else: print(k,v)
    except Exception as e:
        print('not json; head',repr(txt[:120]),'tail',repr(txt[-120:]))
sc=res.get('structuredContent')
if sc:
    for k,v in sc.items():
        if isinstance(v,str): print('SC',k,'bytes',len(v.encode()),'tail',repr(v[-40:]))
        else: print('SC',k,v)
PY
hdr "done"
