#!/usr/bin/env bash
# QA T23: README "Use with AI agents" checks (Linux). Needs release server on 18923. usage: lin-agent.sh ROOT
ROOT=$1; rm -rf "$ROOT"; mkdir -p "$ROOT/home"
export HOME="$ROOT/home" ENVPIN_CONFIG="$ROOT/home/.envpin/server.yaml" ENVPIN_CLIENT_CONFIG="$ROOT/home/.envpin/client.yaml"
export ENVPIN_DOWNLOAD_BASE=http://127.0.0.1:18923/download ENVPIN_VERSION=1.0.0 ENVPIN_INSTALL_DIR="$ROOT/bin"
curl -fsSL http://127.0.0.1:18923/install.sh | sh >/dev/null; export PATH="$ROOT/bin:$PATH"
ep server >"$ROOT/server.out" 2>&1 & SPID=$!; sleep 3
TOK=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
ep configure --yes >/dev/null; echo "$TOK" | ep login >/dev/null 2>&1
ep workspace new staging >/dev/null; ep workspace select staging >/dev/null
ep secrets set DB_PASSWORD s3cr3t-value --tag backend >/dev/null
ep secrets set LOG_LEVEL debug --plain --tag backend >/dev/null
ep user add ai-agent >/dev/null; ep user grant ai-agent staging --read >/dev/null
AT=$(ep token create --user ai-agent --workspace staging --run-only --ttl 24h --label "claude-code laptop" | grep -o 'epk_[A-Za-z0-9_-]*')
echo "== MCP snippet: initialize + tools/list with Bearer (token not printed)"
curl -s -X POST http://127.0.0.1:7700/mcp -H "Authorization: Bearer $AT" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"qa","version":"1"}}}' | head -c 400; echo
curl -s -X POST http://127.0.0.1:7700/mcp -H "Authorization: Bearer $AT" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -d '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' | head -c 1200; echo
echo "== Route B variants"
rm -f "$ENVPIN_CLIENT_CONFIG"
( export ENVPIN_TOKEN=$AT
  ENVPIN_WORKSPACE=staging ep run --tag backend -- sh -c 'echo db=$DB_PASSWORD level=$LOG_LEVEL'; echo rc=$?
  ep run --tag backend -- sh -c 'echo db=$DB_PASSWORD'; echo rc=$? )
echo "-- agent token on workspace 'default' instead"
ep workspace select default >/dev/null; ep secrets set DB_PASSWORD s3cr3t-value --tag backend >/dev/null
ep user grant ai-agent default --read >/dev/null
AT2=$(ep token create --user ai-agent --workspace default --run-only --ttl 24h | grep -o 'epk_[A-Za-z0-9_-]*')
( export ENVPIN_TOKEN=$AT2; ep run --tag backend -- sh -c 'echo db=$DB_PASSWORD'; echo rc=$? )
kill $SPID