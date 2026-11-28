#!/usr/bin/env bash
# T24 r1b Linux part 3: MCP allowlist semantics, audit action names, run-only refusals. usage: bash lin-r1b3.sh <envpin-lin>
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
cd "$T"
ep server --port $PORT --mcp-allow-run --mcp-run-allowlist "echo hi,printenv DB_PASSWORD" > "$T/server.out" 2> "$T/server.err" & PIDS="$!"
sleep 2
TOK=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
printf '127.0.0.1\n%s\n' $PORT | ep configure >/dev/null
ENVPIN_TOKEN=$TOK ep login
ep workspace new ai-agent >/dev/null; ep user add ai-agent >/dev/null; ep user grant ai-agent ai-agent --read >/dev/null
printf '%s' 'agent-db-secret-9' | ep -w ai-agent secrets set DB_PASSWORD >/dev/null
RO=$(ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label "claude-code laptop" | grep -o 'epk_[A-Za-z0-9_-]*')
rpc() { curl -s -X POST "http://127.0.0.1:$PORT/mcp" -H "Authorization: Bearer $1" -H "Content-Type: application/json" -H "Accept: application/json, text/event-stream" -d "$2"; echo; }
call() { rpc "$1" "{\"jsonrpc\":\"2.0\",\"id\":9,\"method\":\"tools/call\",\"params\":{\"name\":\"$2\",\"arguments\":$3}}" | cut -c1-330; }
hdr "allowlist: 'echo hi' / 'printenv DB_PASSWORD'"
for c in "echo hi" "echo hi there" "echo hello" "echo" "echo hi; id" "/bin/echo hi" "printenv DB_PASSWORD" "printenv HOME" "id"; do echo "-- [$c]"; call "$RO" run_with_secrets "{\"command\":\"$c\",\"workspace\":\"ai-agent\"}"; done
hdr "run-only: get_secret / read_note / list_items / list_workspaces"
call "$RO" get_secret '{"workspace":"ai-agent","key":"DB_PASSWORD"}'
call "$RO" read_note '{"workspace":"ai-agent","title":"x"}'
call "$RO" list_items '{"workspace":"ai-agent"}'
call "$RO" list_workspaces '{}'
hdr "Route B + audit action names"
( export ENVPIN_TOKEN=$RO ENVPIN_WORKSPACE=ai-agent; ep run -- sh -c 'echo "got=$DB_PASSWORD"' )
curl -s -H "Authorization: Bearer $TOK" "http://127.0.0.1:$PORT/api/v1/audit?limit=1000" | python3 -c "
import sys,json
ev=json.load(sys.stdin)['events']
print(sorted(set(e['action'] for e in ev)))
print([ (e['action'],e['result'],e.get('token_label')) for e in ev if e['action'].startswith('mcp.run') or e['action']=='env.run'][:4])
t=json.dumps(ev); print('secret value in audit:', 'agent-db-secret-9' in t)"
hdr "empty allowlist with allow_run (doc: allows everything)"
kill $PIDS; PIDS=""; sleep 2
ep server --port $PORT --mcp-allow-run > "$T/server2.out" 2>&1 & PIDS="$!"; sleep 2
call "$RO" run_with_secrets '{"command":"id -u","workspace":"ai-agent"}'
kill $PIDS; PIDS=""; sleep 1
hdr "allow_run off by default"
ep server --port $PORT > "$T/server3.out" 2>&1 & PIDS="$!"; sleep 2
call "$RO" run_with_secrets '{"command":"id -u","workspace":"ai-agent"}'
