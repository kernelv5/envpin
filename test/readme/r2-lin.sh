#!/usr/bin/env bash
# QA T23 round 2: follow README literally on Linux. usage: <bash|zsh -f> r2-lin.sh ROOT EXE PORT SHELLNAME
# Download stand-in: copy a self-built linux/amd64 binary to $ROOT/bin. Isolated HOME. Port replaces 7700.
ROOT=$1; EXE=$2; PORT=$3; SH=$4
rm -rf "$ROOT"; mkdir -p "$ROOT/home" "$ROOT/bin" "$ROOT/stub" "$ROOT/work"
export HOME="$ROOT/home"; unset XDG_CONFIG_HOME ENVPIN_CONFIG ENVPIN_CLIENT_CONFIG ENVPIN_TOKEN ENVPIN_WORKSPACE ENVPIN_URL
# npm stub (WSL has no node/npm of its own; the Windows npm shim is not usable)
printf '#!/bin/sh\necho "> test"; echo "LOG_LEVEL=$LOG_LEVEL"\n' > "$ROOT/stub/npm"; chmod +x "$ROOT/stub/npm"
T0=$(date +%s.%N)
cp "$EXE" "$ROOT/bin/ep"; chmod +x "$ROOT/bin/ep"      # stands in for the download step
export PATH="$ROOT/bin:$ROOT/stub:$PATH"
N=0; BAD=0
C() { N=$((N+1)); echo ">>> [$N] $*"; }
R() { rc=$?; echo "rc=$rc"; [ $rc -ne 0 ] && BAD=$((BAD+1)); return 0; }
ep server --port "$PORT" >"$ROOT/server.out" 2>"$ROOT/server.err" &
SPID=$!; echo "SERVER_PID=$SPID port=$PORT shell=$SH"
for i in $(seq 1 60); do grep -q "listening" "$ROOT/server.out" 2>/dev/null && break; sleep 0.25; done
echo "--- server stdout (non-TTY, token masked)"; sed -E 's/epk_[A-Za-z0-9_-]+/epk_<hidden>/' "$ROOT/server.out"
echo "--- server stderr"; cat "$ROOT/server.err"
TF="$HOME/.envpin/data/admin-token.txt"
echo "admin-token.txt at README path: $([ -f "$TF" ] && echo yes || echo NO)"; ls -l "$TF" 2>&1
sed -E 's/=.*/=<hidden>/' "$TF"
TOK=$(sed -n 's/^admin_token=//p' "$TF")
C "ep configure --yes --port N"; ep configure --yes --port "$PORT"; R
C "ep login (token on stdin)"; printf '%s\n' "$TOK" | ep login; R
C "ep ping"; ep ping; R
echo "INSTALL->PING SECONDS (excluding download): $(echo "$(date +%s.%N) - $T0" | bc)"
eval "$(ep shell init $SH)"
echo "hook: $(type ep | head -1)"
C "secrets set DB_PASSWORD s3cr3t-value --tag backend"; ep secrets set DB_PASSWORD s3cr3t-value --tag backend; R
C "load --tag backend"; ep load --tag backend; R
echo "DB_PASSWORD in shell: [$DB_PASSWORD]"
C "unload"; ep unload; R
echo "DB_PASSWORD after unload: [$DB_PASSWORD]"
cd "$ROOT/work"
C "workspace new staging"; ep workspace new staging; R
C "workspace select staging"; ep workspace select staging; R
C "workspace list"; ep workspace list; R
C "secrets set API_KEY"; ep secrets set API_KEY s3cr3t-value --tag backend --tag stripe --expires 2027-01-31 --desc "Stripe live key"; R
C "secrets set LOG_LEVEL --plain"; ep secrets set LOG_LEVEL debug --plain --tag backend; R
C "secrets set DB_PASSWORD staging"; ep secrets set DB_PASSWORD s3cr3t-value --tag backend --tag postgres; R
C "secrets set API_KEY v2"; ep secrets set API_KEY s3cr3t-value-2 --tag backend --tag stripe; R
C "secrets get API_KEY"; ep secrets get API_KEY; R
C "secrets history API_KEY"; ep secrets history API_KEY; R
C "secrets rollback API_KEY --version 2"; ep secrets rollback API_KEY --version 2; R
C "show --type secret --tag backend"; ep show --type secret --tag backend; R
C "show --search db"; ep show --search db; R
C "load --tag backend --tag postgres"; ep load --tag backend --tag postgres; R
echo "after load: DB_PASSWORD=[$DB_PASSWORD] LOG_LEVEL=[$LOG_LEVEL]"
C "unload"; ep unload; R
echo "after unload: DB_PASSWORD=[$DB_PASSWORD] LOG_LEVEL=[$LOG_LEVEL]"
C "run --tag backend -- npm test (npm stub)"; ep run --tag backend -- npm test; R
C "security off (y on stdin)"; ep security off <<< y; R
C "security on"; ep security on; R
C "copy API_KEY"; ep copy API_KEY; R
C "generate --length 40 --symbols"; ep generate --length 40 --symbols | sed 's/./x/g'; R
C "generate --save DB_PASSWORD (y on stdin)"; ep generate --save DB_PASSWORD <<< y; R
printf '#!/bin/sh\necho "# runbook" > "$1"\n' > "$ROOT/ed.sh"; chmod +x "$ROOT/ed.sh"
C 'notes add "Prod runbook" --tag ops (fake editor)'; EDITOR="$ROOT/ed.sh" VISUAL= ep notes add "Prod runbook" --tag ops; R
printf 'A=1\nB=two words\n# c\nC="q"\n' > .env
C "import .env --tag imported"; ep import .env --tag imported; R
C "export --format env -o dev.env (y on stdin, no TTY)"; echo y | ep export --format env -o dev.env; R
C "export in a real PTY via script(1)"; (echo y; sleep 1) | script -qec "ep export --format env -o dev2.env" /dev/null; R
ls -l dev.env dev2.env 2>&1
C "user add ai-agent"; ep user add ai-agent; R
C "user grant ai-agent staging --read"; ep user grant ai-agent staging --read; R
C "token create"; TO=$(ep token create --user ai-agent --workspace staging --run-only --ttl 24h --label "claude-code laptop" 2>&1); R
echo "$TO" | sed -E 's/epk_[A-Za-z0-9_-]+/epk_<hidden>/'
AT=$(echo "$TO" | grep -o 'epk_[A-Za-z0-9_-]*')
C "backup -o envpin-backup.etb"; printf 'pw-correct-horse\npw-correct-horse\n' | ep backup -o envpin-backup.etb; R
C "restore envpin-backup.etb"; printf 'pw-correct-horse\ny\n' | ep restore envpin-backup.etb; R
echo "=== AI agents: Route A MCP"
M() { curl -s -X POST "http://127.0.0.1:$PORT/mcp" -H "Authorization: Bearer $AT" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -d "$1"; echo; }
M '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"qa","version":"1"}}}' | cut -c1-250
M '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' | cut -c1-300
M '{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"list_items","arguments":{"workspace":"staging"}}}' > "$ROOT/li.json"
cut -c1-300 "$ROOT/li.json"; echo "values leaked (s3cr3t): $(grep -c s3cr3t "$ROOT/li.json")"
M '{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"list_items","arguments":{"workspace":"default"}}}' | cut -c1-200
echo "=== AI agents: Route B"
ep workspace select default >/dev/null
export ENVPIN_TOKEN=$AT
C "Route B without ENVPIN_WORKSPACE"; ep run --tag backend -- npm test; R
export ENVPIN_WORKSPACE=staging
C "Route B with ENVPIN_WORKSPACE=staging"; ep run --tag backend -- npm test; R
C "agent secrets get"; ep secrets get DB_PASSWORD; R
C "agent load"; ep load --tag backend; R
unset ENVPIN_TOKEN ENVPIN_WORKSPACE
echo "TOTAL numbered: $N nonzero rc: $BAD"
kill $SPID; echo "server stopped"
