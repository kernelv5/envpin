#!/usr/bin/env bash
# T24 docs QA part D: docs/ai-agents.md against /mcp. usage: mcp_check.sh <url> <admin-token> <runonly-token>
S=$1; AT=$2; RO=$3
rpc() { # token, json
  curl -s -w '\n[http %{http_code}]' -X POST "$S/mcp" -H "Authorization: Bearer $1" -H "Content-Type: application/json" -H "Accept: application/json, text/event-stream" -d "$2"; echo; }
call() { # token name argsjson
  rpc "$1" "{\"jsonrpc\":\"2.0\",\"id\":9,\"method\":\"tools/call\",\"params\":{\"name\":\"$2\",\"arguments\":$3}}"; }
echo "== initialize"; rpc "$AT" '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"qa","version":"0"}}}'
echo "== no token"; rpc "" '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
for T in "$AT" "$RO"; do
  [ "$T" = "$AT" ] && L=ADMIN || L=RUNONLY
  echo "######## $L tools/list"; rpc "$T" '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' | python -I -c "import sys,json,re;t=sys.stdin.read();m=re.search(r'\{.*\}',t,re.S);d=json.loads(m.group(0));print([x['name'] for x in d['result']['tools']]);print(t[-20:])"
  echo "-- list_workspaces"; call "$T" list_workspaces '{}'
  echo "-- list_items"; call "$T" list_items '{"workspace":"ai-agent"}'
  echo "-- list_items tags"; call "$T" list_items '{"workspace":"ai-agent","tags":["stripe"],"type":"secret"}'
  echo "-- get_secret"; call "$T" get_secret '{"workspace":"ai-agent","key":"DB_PASSWORD"}'
  echo "-- read_note"; call "$T" read_note '{"workspace":"dev","title":"Prod runbook"}'
  echo "-- run_with_secrets allowed (echo)"; call "$T" run_with_secrets '{"command":"cmd /c echo pw=%DB_PASSWORD% k=%STRIPE_KEY%","workspace":"ai-agent"}'
  echo "-- run tags"; call "$T" run_with_secrets '{"command":"cmd /c echo pw=%DB_PASSWORD% k=%STRIPE_KEY%","workspace":"ai-agent","tags":["stripe"]}'
  echo "-- run NOT in allowlist"; call "$T" run_with_secrets '{"command":"whoami","workspace":"ai-agent"}'
  echo "-- run prefix tricks"; call "$T" run_with_secrets '{"command":"cmd; whoami","workspace":"ai-agent"}'; call "$T" run_with_secrets '{"command":"C:/Windows/System32/cmd.exe /c echo x","workspace":"ai-agent"}'
  echo "-- run pwsh base64 leak"; call "$T" run_with_secrets '{"command":"pwsh -NoProfile -Command \"[Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($env:DB_PASSWORD))\"","workspace":"ai-agent"}'
  echo "-- run ENVPIN_ var removed"; call "$T" run_with_secrets '{"command":"pwsh -NoProfile -Command \"(Get-ChildItem Env: | Where-Object Name -like ENVPIN_*).Name -join \\\",\\\"\"","workspace":"ai-agent"}'
  echo "-- run timeout"; call "$T" run_with_secrets '{"command":"pwsh -NoProfile -Command Start-Sleep 20","workspace":"ai-agent","timeout_s":2}'
  echo "-- run bad cwd"; call "$T" run_with_secrets '{"command":"cmd /c echo hi","workspace":"ai-agent","cwd":"relative/dir"}'
  echo "-- run wrong ws"; call "$T" run_with_secrets '{"command":"cmd /c echo hi","workspace":"nope"}'
done
