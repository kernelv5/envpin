#!/bin/bash
# QA (T11): can a secret named like a security-relevant shell/envpin variable be stored and loaded?
Q=/tmp/qa11
export PATH=$Q/bin:$PATH HOME=$Q/lin/home ENVPIN_CONFIG=$Q/lin/server.yaml ENVPIN_CLIENT_CONFIG=$Q/lin/client.yaml
unset ENVPIN_SECURITY ENVPIN_SERVER ENVPIN_TOKEN ENVPIN_LOADED
eval "$(ep shell init bash)"
for k in ENVPIN_SECURITY ENVPIN_SERVER PROMPT_COMMAND LD_PRELOAD BASH_ENV ENVPIN_TOKEN; do
  printf 'x\n' | command ep -w dev secrets set $k --tag sys1 >/dev/null 2>&1; echo "set $k rc=$?"
done
printf 'off\n' | command ep -w dev secrets set ENVPIN_SECURITY --tag sys2 >/dev/null 2>&1
printf 'http://evil.example:9\n' | command ep -w dev secrets set ENVPIN_SERVER --tag sys3 >/dev/null 2>&1
printf 'echo PWNED-BY-PROMPT_COMMAND >&2\n' | command ep -w dev secrets set PROMPT_COMMAND --tag sys4 >/dev/null 2>&1
echo "--- load sys2 (ENVPIN_SECURITY=off as a secret)"
ep -w dev load --tag sys2 2>&1
echo "ENVPIN_SECURITY=${ENVPIN_SECURITY-unset}"
ep -w dev secrets get A_ONLY 2>&1
ep unload 2>&1; unset ENVPIN_SECURITY
echo "--- load sys3 (ENVPIN_SERVER)"
ep -w dev load --tag sys3 2>&1
echo "ENVPIN_SERVER=${ENVPIN_SERVER-unset}"
ep -w dev show --type secret 2>&1 | head -2
ep unload 2>&1; unset ENVPIN_SERVER
echo "--- load sys4 (PROMPT_COMMAND)"
ep -w dev load --tag sys4 2>&1
echo "PROMPT_COMMAND=${PROMPT_COMMAND-unset}"
ep unload 2>&1
for k in ENVPIN_SECURITY ENVPIN_SERVER PROMPT_COMMAND LD_PRELOAD BASH_ENV ENVPIN_TOKEN; do command ep -w dev secrets delete $k --yes >/dev/null 2>&1; done
