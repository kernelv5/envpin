#!/usr/bin/env bash
# A.2b: selected workspace case (no ENVPIN_WORKSPACE) for a run-only token on workspace ai-agent
. "$(dirname "$0")/fa-lib.sh"; fa_init
fa_start_server
ep workspace new ai-agent >/dev/null; ep user add ai-agent >/dev/null; ep user grant ai-agent ai-agent --read >/dev/null
printf 'sv-1234567\n' | ep -w ai-agent secrets set STRIPE_KEY --tag stripe >/dev/null 2>&1
AT=$(ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label x 2>&1 | grep -o 'epk_[A-Za-z0-9_-]*' | head -1)
rm -f "$HOME/.envpin/config.yaml"
printf '127.0.0.1\n%s\n' $PORT | ep configure >/dev/null 2>&1
export ENVPIN_TOKEN=$AT
echo "== login with run-only token + workspace select ai-agent, then run with no ENVPIN_WORKSPACE"
ep login 2>&1; echo rc=$?
ep workspace select ai-agent 2>&1; echo rc=$?
unset ENVPIN_TOKEN
echo "-- (token now from config file)"
ep run --tag stripe -- sh -c 'echo got=$STRIPE_KEY' 2>&1; echo rc=$?
echo "-- ENVPIN_WORKSPACE=default overrides selected"
ENVPIN_WORKSPACE=default ep run -- true 2>&1; echo rc=$?
echo "-- selected is default (select default) -> fails"
ep workspace select default 2>&1; echo rc=$?
ep run -- true 2>&1; echo rc=$?
