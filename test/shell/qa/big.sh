#!/bin/bash
# QA (T11): very large secret values through the hook (bash), and unload clobbering a pre-existing variable.
Q=/tmp/qa11
export PATH=$Q/bin:$PATH HOME=$Q/lin/home ENVPIN_CONFIG=$Q/lin/server.yaml ENVPIN_CLIENT_CONFIG=$Q/lin/client.yaml
unset ENVPIN_SECURITY ENVPIN_LOADED
eval "$(ep shell init bash)"
for n in 100000 200000 1000000; do
  head -c $n /dev/zero | tr '\0' 'x' > /tmp/qa11/big.txt
  rc=0; command ep -w dev secrets set QA_BIG --tag big < /tmp/qa11/big.txt >/tmp/qa11/big.out 2>&1 || rc=$?
  echo "set QA_BIG ($n bytes): rc=$rc $(head -c 150 /tmp/qa11/big.out)"
  if [ $rc -eq 0 ]; then
    ep -w dev load --tag big >/tmp/qa11/big.out2 2>&1; head -3 /tmp/qa11/big.out2
    echo "len=${#QA_BIG}"
    ls / >/dev/null 2>&1; echo "after load: ls rc=$? (E2BIG would be 126)"
    /bin/true; echo "after load: /bin/true rc=$?"
    ep unload >/tmp/qa11/big.out2 2>&1; head -2 /tmp/qa11/big.out2
  fi
  command ep -w dev secrets delete QA_BIG --yes >/dev/null 2>&1
done
echo "--- unload vs pre-existing variable"
export AB_PCT=precious-original
ep -w dev load --tag a --tag b 2>/dev/null
ep unload 2>/dev/null
echo "AB_PCT after load+unload: ${AB_PCT-<unset>} (user's original value lost?)"
echo "--- shell init argument handling"
for a in "" fish BASH sh pwsh zsh "bash extra"; do
  out=$(command ep shell init $a 2>&1); echo "shell init [$a] rc=$? lines=$(echo "$out" | wc -l) first=$(echo "$out" | head -1 | cut -c1-60)"
done
echo "--- hook sourced twice, then load"
eval "$(ep shell init bash)"; eval "$(ep shell init bash)"
ep -w dev load --tag a --tag b 2>/tmp/qa11/big.out2; head -2 /tmp/qa11/big.out2; echo "n=$(env | grep -c ^AB_)"; ep unload 2>/tmp/qa11/big.out2; cat /tmp/qa11/big.out2
