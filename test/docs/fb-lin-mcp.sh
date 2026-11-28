#!/usr/bin/env bash
# fb: Part D (Linux). usage (WSL): bash fb-lin-mcp.sh <envpin-linux> <docs/ai-agents.md>
SELF=$(dirname "$(readlink -f "$0")")
. "$SELF/fb-lin-lib.sh" "$1" || exit 9; DOC=$2; [ -n "${T:-}" ] || exit 9; cd "$T" || exit 9
printf '#!/bin/sh\nfor last; do :; done\necho "note body from fake editor" > "$last"\n' > ed.sh; chmod +x ed.sh; export VISUAL="$T/ed.sh"
for MODE in off on; do
  echo; echo "################ MODE $MODE"
  if [ $MODE = on ]; then export ENVPIN_MCP_ALLOW_RUN=true ENVPIN_MCP_RUN_ALLOWLIST="printenv,echo,sh -c"; fi
  fresh mcp$MODE
  ep workspace new ai-agent >/dev/null; ep user add ai-agent >/dev/null; ep user grant ai-agent ai-agent --read >/dev/null
  printf 'pw-value-12345\n' | ep -w ai-agent secrets set DB_PASSWORD --tag backend >/dev/null
  printf 'stripe-value-123\n' | ep -w ai-agent secrets set STRIPE_KEY --tag stripe >/dev/null
  ep -w ai-agent notes add Runbook >/dev/null
  RO=$(ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label "claude-code laptop" --json | python3 -c 'import sys,re; print(re.search(r"epk_[A-Za-z0-9_-]+",sys.stdin.read()).group(0))')
  python3 -I "$SELF/fb-mcp.py" "http://127.0.0.1:$PORT" "$TOK" "$RO" $MODE "$DOC" 2>&1 | mask
  unset ENVPIN_MCP_ALLOW_RUN ENVPIN_MCP_RUN_ALLOWLIST
done
