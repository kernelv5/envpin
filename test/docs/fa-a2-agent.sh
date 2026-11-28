#!/usr/bin/env bash
# A.2: follow the agent examples literally with a run-only token on workspace ai-agent and NO client config file
. "$(dirname "$0")/fa-lib.sh"; fa_init
fa_start_server
ADM=$TOK
echo "== docs/ai-agents.md Recommended setup (as admin)"
ep workspace new ai-agent; echo rc=$?
ep user add ai-agent; echo rc=$?
ep user grant ai-agent ai-agent --read; echo rc=$?
printf 'db-pass-value-123\n' | ep -w ai-agent secrets set DB_PASSWORD; echo rc=$?
printf 'sk_live_stripe_value_9\n' | ep -w ai-agent secrets set STRIPE_KEY --tag stripe; echo rc=$?
OUT=$(ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label "claude-code laptop" 2>&1); echo rc=$?
AT=$(echo "$OUT" | grep -o 'epk_[A-Za-z0-9_-]*' | head -1); echo "token len ${#AT}"
echo "$OUT" | sed 's/epk_[A-Za-z0-9_-]*/epk_REDACTED/'
# now a clean agent environment: NO client config
mv "$HOME/.envpin/config.yaml" "$T/admin-config.yaml"
ls "$HOME/.envpin"
cat > "$T/bin/npm" <<'N'
#!/bin/sh
echo "fake npm $* ; DB_PASSWORD=$DB_PASSWORD STRIPE_KEY=$STRIPE_KEY TOK=${ENVPIN_TOKEN:+set}"
echo "token-echo: $ENVPIN_TOKEN"
N
chmod +x "$T/bin/npm"
export ENVPIN_SERVER=http://127.0.0.1:$PORT
export ENVPIN_TOKEN=$AT
echo "== Route B literal (README/ai-agents/cli): ENVPIN_WORKSPACE=ai-agent; ep run --tag backend -- npm test"
export ENVPIN_WORKSPACE=ai-agent
ep run --tag backend -- npm test; echo "rc=$?"
echo "== same without --tag (ai-agents setup secrets are not tagged backend)"
ep run -- npm test; echo "rc=$?"
echo "== --tag stripe"
ep run --tag stripe -- npm test; echo "rc=$?"
echo "== config file created by running?"; ls "$HOME/.envpin"
echo "== WITHOUT ENVPIN_WORKSPACE (default workspace)"
unset ENVPIN_WORKSPACE
ep run --tag stripe -- npm test; echo "rc=$?"
echo "== without ENVPIN_WORKSPACE but -w ai-agent"
ep run -w ai-agent --tag stripe -- npm test; echo "rc=$?"
echo "== cli.md example: ep run -w ai-agent --tag backend --tag stripe -- ./deploy.sh --dry-run"
printf '#!/bin/sh\necho deploy "$@" $STRIPE_KEY\n' > "$T/deploy.sh"; chmod +x "$T/deploy.sh"; cd "$T"
ep run -w ai-agent --tag backend --tag stripe -- ./deploy.sh --dry-run; echo "rc=$?"
ep run -w ai-agent --tag stripe -- ./deploy.sh --dry-run; echo "rc=$?"
echo "== run-only cannot read values"
export ENVPIN_WORKSPACE=ai-agent
ep secrets get STRIPE_KEY; echo "rc=$?"
ep show; echo "rc=$?"
ep workspace list; echo "rc=$?"
echo "== ENVPIN_WORKSPACE=default but token limited: statement 'fails with workspace not found'"
ENVPIN_WORKSPACE=default ep run -- true; echo rc=$?
echo "== if the selected workspace is the token's: use a config with selected=ai-agent, no env"
unset ENVPIN_WORKSPACE
printf 'server: http://127.0.0.1:%s\nworkspace: ai-agent\n' $PORT > "$T/cc.yaml"
cat "$T/admin-config.yaml" | sed 's/epk_[A-Za-z0-9_-]*/epk_RED/;s/token:.*/token: <x>/'
