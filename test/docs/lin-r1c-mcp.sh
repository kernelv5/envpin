#!/usr/bin/env bash
# T24 QA 1c: docs/ai-agents.md MCP claims (five tools, run-only refusals, allowlist, ENVPIN_ stripped, 1 MiB cap line, audit names). usage (WSL): bash lin-r1c-mcp.sh <envpin-linux>
set -u
unset WAYLAND_DISPLAY
SRC=$1
T=$(mktemp -d /tmp/t24c.XXXXXX)
case "$T" in /tmp/t24c.??????) ;; *) echo "bad tmp"; exit 9;; esac
export HOME="$T/home"; mkdir -p "$HOME" "$T/bin"
unset $(env | grep -o '^ENVPIN_[A-Z_]*') 2>/dev/null
cp "$SRC" "$T/bin/ep"; chmod +x "$T/bin/ep"; export PATH="$T/bin:$PATH"
PIDS=""
cleanup() { for p in $PIDS; do kill "$p" 2>/dev/null; done; sleep 1; case "$T" in /tmp/t24c.??????) rm -rf "$T";; esac; }
trap cleanup EXIT
PORT=$((20000 + RANDOM % 15000)); S=http://127.0.0.1:$PORT
ENVPIN_MCP_ALLOW_RUN=true ENVPIN_MCP_RUN_ALLOWLIST="sh -c,printenv" ep server --port $PORT > "$T/server.out" 2> "$T/server.err" & PIDS="$!"
sleep 2
TOK=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
printf '127.0.0.1\n%s\n' $PORT | ep configure >/dev/null
ENVPIN_TOKEN=$TOK ep login >/dev/null
ep workspace new ai-agent >/dev/null; ep user add ai-agent >/dev/null; ep user grant ai-agent ai-agent --read >/dev/null
printf '%s' 'agent-db-secret-9' | ep -w ai-agent secrets set DB_PASSWORD --tag backend >/dev/null
printf '%s' 'agent-stripe-key-9' | ep -w ai-agent secrets set STRIPE_KEY --tag stripe >/dev/null
RO=$(ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label "claude-code laptop" | grep -o 'epk_[A-Za-z0-9_-]*')
rpc() { curl -s -X POST "$S/mcp" -H "Authorization: Bearer $1" -H "Content-Type: application/json" -H "Accept: application/json, text/event-stream" -d "$2"; echo; }
call() { rpc "$1" "{\"jsonrpc\":\"2.0\",\"id\":9,\"method\":\"tools/call\",\"params\":{\"name\":\"$2\",\"arguments\":$3}}"; }
echo "== tools/list (run-only): names"; rpc "$RO" '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' | grep -o '"name":"[a-z_]*"' | tr '\n' ' '; echo
echo "== list_workspaces"; call "$RO" list_workspaces '{}' | cut -c1-300
echo "== list_items"; call "$RO" list_items '{"workspace":"ai-agent"}' | cut -c1-400
echo "== get_secret run-only (refused)"; call "$RO" get_secret '{"workspace":"ai-agent","key":"DB_PASSWORD"}' | cut -c1-300
echo "== read_note run-only (refused)"; call "$RO" read_note '{"workspace":"ai-agent","title":"x"}' | cut -c1-300
echo "== run_with_secrets allowed, redaction"; call "$RO" run_with_secrets '{"command":"sh -c \"echo pw=$DB_PASSWORD k=$STRIPE_KEY\"","workspace":"ai-agent"}' | cut -c1-400
echo "== run tags (only stripe)"; call "$RO" run_with_secrets '{"command":"sh -c \"echo pw=[$DB_PASSWORD] k=$STRIPE_KEY\"","workspace":"ai-agent","tags":["stripe"]}' | cut -c1-400
echo "== not in allowlist"; call "$RO" run_with_secrets '{"command":"whoami","workspace":"ai-agent"}' | cut -c1-300
echo "== prefix trick 'sh;'"; call "$RO" run_with_secrets '{"command":"sh; whoami","workspace":"ai-agent"}' | cut -c1-300
echo "== ENVPIN_ stripped"; call "$RO" run_with_secrets '{"command":"sh -c \"env | grep -c ENVPIN_\"","workspace":"ai-agent"}' | cut -c1-300
echo "== 1 MiB cap line"; call "$RO" run_with_secrets '{"command":"sh -c \"head -c 1200000 /dev/zero | tr \\000 a\"","workspace":"ai-agent"}' | python3 -c "
import sys,json,re
t=sys.stdin.read()
m=json.loads(t[t.index('{'):])
txt=json.dumps(m)
print('response chars',len(txt),'; has truncation marker:', 'output truncated at 1 MiB' in txt)
c=m['result']['content'][0]['text']
i=c.find('[output truncated at 1 MiB]'); print('marker repr tail:', repr(c[i-3:i+30]) if i>=0 else None)
d=re.search(r'(a{1000,})', c); print('a-run length', len(d.group(1)) if d else 0)
"
echo "== timeout"; call "$RO" run_with_secrets '{"command":"sh -c \"sleep 20\"","workspace":"ai-agent","timeout_s":2}' | cut -c1-300
echo "== cwd relative"; call "$RO" run_with_secrets '{"command":"printenv HOME","workspace":"ai-agent","cwd":"relative/dir"}' | cut -c1-300
echo "== timeout_s 601"; call "$RO" run_with_secrets '{"command":"printenv HOME","workspace":"ai-agent","timeout_s":601}' | cut -c1-300
echo "== audit action names"
curl -s -H "Authorization: Bearer $TOK" "$S/api/v1/audit?limit=1000" | grep -o '"action":"[a-z._]*"' | sort | uniq -c
echo "== secrets in audit/server logs?"; curl -s -H "Authorization: Bearer $TOK" "$S/api/v1/audit?limit=1000" | grep -c -e agent-db-secret-9 -e agent-stripe-key-9; cat "$T/server.out" "$T/server.err" | grep -c -e agent-db-secret-9 -e epk_
echo "== mcp disabled flag"; kill $PIDS; sleep 1
ENVPIN_MCP_ENABLED=false ep server --port $((PORT+1)) > "$T/s2.out" 2>&1 & PIDS="$!"; sleep 2
curl -s -o /dev/null -w 'mcp disabled -> %{http_code}\n' -X POST "http://127.0.0.1:$((PORT+1))/mcp" -H "Authorization: Bearer $TOK" -H "Content-Type: application/json" -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
