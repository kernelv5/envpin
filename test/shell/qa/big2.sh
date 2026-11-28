#!/bin/bash
# QA (T11 round 2): KEY=value size boundary on Linux (limit 131071 bytes) and exec still works after load.
Q=/tmp/qa11
export PATH=$Q/bin:$PATH HOME=$Q/lin/home ENVPIN_CONFIG=$Q/lin/server.yaml ENVPIN_CLIENT_CONFIG=$Q/lin/client.yaml
unset ENVPIN_SECURITY ENVPIN_LOADED
eval "$(ep shell init bash)"
for size in 131070 131071 131072 131073; do
  n=$((size - 7))   # key QA_BIG (6) + '='
  head -c $n /dev/zero | tr '\0' 'q' >/tmp/qa11/big.txt
  command ep -w dev secrets set QA_BIG --tag big </tmp/qa11/big.txt >/dev/null 2>&1
  ep -w dev load --tag big >/tmp/qa11/o.txt 2>/tmp/qa11/e.txt
  if [ -n "${QA_BIG+x}" ]; then st=loaded; else st=skipped; fi
  /bin/true; ex=$?
  /usr/bin/env true; ex2=$?
  ep unload >/dev/null 2>&1; echo "KEY=value=$size: $st; exec rc=$ex/$ex2"
  command ep -w dev secrets delete QA_BIG --yes >/dev/null 2>&1 </dev/null
done
rm -f /tmp/qa11/big.txt
