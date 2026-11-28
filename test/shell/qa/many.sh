#!/bin/bash
# QA (T11 round 3): 16000 small secrets: does the ENVPIN_LOADED bookkeeping variable itself exceed 128 KiB?
Q=/tmp/qa11
export PATH=$Q/bin:$PATH HOME=$Q/lin/home ENVPIN_CONFIG=$Q/lin/server.yaml ENVPIN_CLIENT_CONFIG=$Q/lin/client.yaml
unset ENVPIN_SECURITY ENVPIN_LOADED
eval "$(ep shell init bash)"
ep -w many load --tag many >$Q/o.txt 2>$Q/e.txt; echo "load rc=$?"; head -c 300 $Q/e.txt
echo "ENVPIN_LOADED length: ${#ENVPIN_LOADED}"
/bin/true; echo "exec after load rc=$? (126 = shell bricked)"
echo "MK vars set: $(compgen -v | grep -c '^MK_')"
ep unload >$Q/o.txt 2>$Q/e.txt; echo "unload rc=$?"; head -c 200 $Q/e.txt
/bin/true; echo "exec after unload rc=$?"
echo "MK vars left: $(compgen -v | grep -c '^MK_')"
