#!/usr/bin/env bash
# fc main: points 1-5 live on Linux. Binary: /tmp/fc-envpin
D=$(cd "$(dirname "$0")" && pwd)
T=$(mktemp -d /tmp/fc.XXXXXX); case "$T" in /tmp/fc.??????) ;; *) echo bad tmp; exit 9;; esac
export HOME="$T/home"; mkdir -p "$HOME" "$T/bin"
for v in $(env | grep -o '^ENVPIN_[A-Z_]*'); do unset $v; done
cp /tmp/fc-envpin "$T/bin/ep"; chmod +x "$T/bin/ep"; export PATH="$T/bin:$PATH"
PIDS=""
fc_cleanup() { for p in $PIDS; do kill "$p" 2>/dev/null; done; sleep 1; case "$T" in /tmp/fc.??????) rm -rf "$T";; esac; }
trap fc_cleanup EXIT
PORT=$((20000 + RANDOM % 15000))
tokof() { grep -o 'epk_[A-Za-z0-9_-]*' | head -1; }
echo "##### P3a first-run line under a pty"
timeout 4 script -qec "ep server --port $PORT" /dev/null > "$T/pty.out" 2>&1
tr -d '\r' < "$T/pty.out" > "$T/pty.txt"
grep -n -a 'Admin token' "$T/pty.txt" | sed 's/epk_[A-Za-z0-9_-]*/epk_.../' | cat -A | head -3
if grep -q -a -E '^Admin token \(shown once\):  epk_[A-Za-z0-9_-]{43}$' "$T/pty.txt"; then echo "FIRSTRUN_LINE_MATCH (two spaces, begins at column 0)"; else echo "FIRSTRUN_LINE_MISMATCH"; fi
grep -a -n -E 'Web UI|assword' "$T/pty.txt" | sed 's/: *[^ ]*$/: <redacted>/' | head
sleep 1
case "$HOME" in /tmp/fc.??????/home) rm -rf "$HOME/.envpin";; esac
echo "##### start real server (mcp allow_run for printenv)"
ep server --port $PORT --mcp-allow-run --mcp-run-allowlist printenv > "$T/s.out" 2>&1 &
PIDS="$!"
for i in $(seq 1 40); do sleep 0.25; curl -s -o /dev/null http://127.0.0.1:$PORT/api/v1/version && break; done
ADM=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
BASE=http://127.0.0.1:$PORT
printf '127.0.0.1\n%s\n' $PORT | ep configure >/dev/null 2>&1
ENVPIN_TOKEN=$ADM ep login >/dev/null 2>&1
ep user list
echo "##### docs/ai-agents.md Recommended setup, literal"
DOC=/path/to/envpin/docs/ai-agents.md
for l in 'ep workspace new ai-agent' 'ep user add ai-agent' 'ep user grant ai-agent ai-agent --read' 'ep -w ai-agent secrets set DB_PASSWORD --tag backend' 'ep -w ai-agent secrets set STRIPE_KEY --tag stripe' 'ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label "claude-code laptop"'; do
  if grep -q -F -- "$l" "$DOC"; then echo "doc has: $l"; else echo "DOC MISSING LINE: $l"; fi
done
ep workspace new ai-agent; echo rc=$?
ep user add ai-agent; echo rc=$?
ep user grant ai-agent ai-agent --read; echo rc=$?
printf 'dbpass-needle-1\n' | ep -w ai-agent secrets set DB_PASSWORD --tag backend; echo rc=$?
printf 'stripe-needle-2\n' | ep -w ai-agent secrets set STRIPE_KEY --tag stripe; echo rc=$?
OUT=$(ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label "claude-code laptop" 2>&1); echo rc=$?
RO=$(echo "$OUT" | tokof); echo "run-only token len ${#RO}"
curl -s -X PUT -H "Authorization: Bearer $ADM" -H 'Content-Type: application/json' -d '{"value":"notebody-needle-3","type":"note"}' $BASE/api/v1/workspaces/ai-agent/items/NOTE1 | head -c 120; echo
ep workspace new staging >/dev/null; ep user grant ai-agent staging --read >/dev/null
printf 'dbpass-needle-1\n' | ep -w staging secrets set DB_PASSWORD --tag backend >/dev/null
OUT=$(ep token create --user ai-agent --workspace staging --run-only --ttl 24h --label "claude-code laptop" 2>&1); ROS=$(echo "$OUT" | tokof)
ep user add bob >/dev/null; ep user grant bob ai-agent --read >/dev/null
BOB=$(ep token create --user bob 2>&1 | tokof)
BOB2=$(ep token create --user bob --label bob2 2>&1 | tokof)
NAR=$(ep token create --user admin --workspace ai-agent 2>&1 | tokof)
echo "tokens: ro=${#RO} ros=${#ROS} bob=${#BOB} nar=${#NAR}"
echo; echo "##### P1/P5 REST"
python3 -I "$D/fc-api.py" $BASE "$ADM" "$RO" "$BOB" "$NAR"
echo; echo "##### P1 MCP"
python3 -I "$D/fc-mcp.py" $BASE "$RO"
echo; echo "##### P5 extra"
curl -s -o /dev/null -w "bob creates token for ai-agent user -> %{http_code}\n" -X POST -H "Authorization: Bearer $BOB" -H 'Content-Type: application/json' -d '{"user":"ai-agent","label":"x"}' $BASE/api/v1/tokens
curl -s -o /dev/null -w "bob DELETE nonexistent token -> %{http_code}\n" -X DELETE -H "Authorization: Bearer $BOB" $BASE/api/v1/tokens/tok_doesnotexist

echo; echo "##### P2: agent examples, NO client config"
mv "$HOME/.envpin/config.yaml" "$T/admin-config.yaml"; ls -A "$HOME/.envpin"
cat > "$T/bin/npm" <<'N'
#!/bin/sh
echo "fake npm $*"
echo "DB_PASSWORD=$DB_PASSWORD"
echo "STRIPE_KEY=$STRIPE_KEY"
echo "TOKEN_SET=${ENVPIN_TOKEN:+yes}"
N
chmod +x "$T/bin/npm"
runex() {
  echo "--- $1"
  ( export ENVPIN_SERVER=$BASE ENVPIN_TOKEN=$2 ENVPIN_WORKSPACE=$3; ep run --tag backend -- npm test; echo "rc=$?" ) 2>&1
}
runex "ai-agents.md Route B" "$RO" ai-agent
runex "cli.md agent example" "$RO" ai-agent
runex "run --help agent example" "$RO" ai-agent
runex "README Use with AI agents (staging)" "$ROS" staging
echo "--- ensure no config got created:"; ls -A "$HOME/.envpin"
echo "--- cli.md:438 example"
printf '#!/bin/sh\necho deploy "$@" STRIPE=$STRIPE_KEY DB=$DB_PASSWORD\n' > "$T/deploy.sh"; chmod +x "$T/deploy.sh"
( cd "$T"; ENVPIN_SERVER=$BASE ENVPIN_TOKEN=$RO ep run -w ai-agent --tag backend --tag stripe -- ./deploy.sh --dry-run; echo rc=$? )
echo "--- run --help text"; ep run --help | sed -n '/For an agent/,/Never print/p'

echo; echo "##### P3b selected workspace without ENVPIN_WORKSPACE"
cp "$T/admin-config.yaml" "$HOME/.envpin/config.yaml"
ep workspace select staging; echo "selected staging rc=$?"
echo "--- selected=staging, token for staging, no ENVPIN_WORKSPACE (expect injects)"
ENVPIN_TOKEN=$ROS ep run --tag backend -- npm test; echo rc=$?
echo "--- selected=staging, token for ai-agent, no ENVPIN_WORKSPACE (expect workspace not found)"
ENVPIN_TOKEN=$RO ep run --tag backend -- npm test; echo rc=$?
ep workspace select default >/dev/null
echo "--- selected=default, token ai-agent (expect workspace not found)"
ENVPIN_TOKEN=$RO ep run --tag backend -- npm test; echo rc=$?
ep workspace select staging >/dev/null
echo "--- selected=staging but ENVPIN_WORKSPACE=ai-agent overrides"
ENVPIN_TOKEN=$RO ENVPIN_WORKSPACE=ai-agent ep run --tag backend -- npm test; echo rc=$?

echo; echo "##### P4 ENVPIN_TOKEN child environment"
cat > "$T/bin/tokprobe" <<'N'
#!/bin/sh
echo "child ENVPIN_TOKEN set=${ENVPIN_TOKEN:+yes} len=${#ENVPIN_TOKEN}"
echo "child ENVPIN_TOKEN value: $ENVPIN_TOKEN"
N
chmod +x "$T/bin/tokprobe"
echo "--- case A: token from ENVPIN_TOKEN"
ENVPIN_TOKEN=$RO ENVPIN_WORKSPACE=ai-agent ep run -- tokprobe
echo "--- case B: token from client config (login), variable unset"
ENVPIN_TOKEN=$RO ep login 2>&1 | tail -2
echo "ENVPIN_TOKEN in this shell: $(env | grep -c '^ENVPIN_TOKEN')"
ENVPIN_WORKSPACE=ai-agent ep run -- tokprobe
echo "--- audit actions seen"
curl -s -H "Authorization: Bearer $ADM" "$BASE/api/v1/audit?limit=200" | python3 -I -c 'import json,sys; j=json.load(sys.stdin); e=j.get("events",j); print(sorted({x["action"] for x in e}))'
echo DONE
