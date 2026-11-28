#!/bin/bash
# QA (T11 round 2): many large (individually legal) secrets: does the TOTAL environment break later exec?
Q=/tmp/qa11
export PATH=$Q/bin:$PATH HOME=$Q/lin/home ENVPIN_CONFIG=$Q/lin/server.yaml ENVPIN_CLIENT_CONFIG=$Q/lin/client.yaml
unset ENVPIN_SECURITY ENVPIN_LOADED
eval "$(ep shell init bash)"
head -c 100000 /dev/zero | tr '\0' 'w' >/tmp/qa11/big.txt
for i in $(seq 1 30); do command ep -w dev secrets set QA_TOT_$i --tag tot </tmp/qa11/big.txt >/dev/null 2>&1; done
ep -w dev load --tag tot >/tmp/qa11/o.txt 2>/tmp/qa11/e.txt; echo "load rc=$?"; head -c 300 /tmp/qa11/e.txt
/bin/true; echo "exec after load rc=$? (126 = E2BIG: shell bricked)"
echo "env size (builtin): $(printf '%s' "$(declare -px)" | wc -c 2>&1 | head -c 50)"
ep unload >/tmp/qa11/o.txt 2>&1; echo "unload rc=$? $(head -c 100 /tmp/qa11/o.txt)"
/bin/true; echo "exec after unload rc=$?"
for i in $(seq 1 30); do command ep -w dev secrets delete QA_TOT_$i --yes >/dev/null 2>&1 </dev/null; done
rm -f /tmp/qa11/big.txt
