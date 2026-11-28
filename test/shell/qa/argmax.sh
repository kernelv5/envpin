#!/bin/bash
# QA (T11 round 3): the 1 MiB budget assumes ARG_MAX >= 2 MiB (8 MB stack). macOS has ARG_MAX = 1 MiB, and Linux
# with `ulimit -s 4096` also has 1 MiB. Does a budget-full load break later commands there?
Q=/tmp/qa11
export PATH=$Q/bin:$PATH HOME=$Q/lin/home ENVPIN_CONFIG=$Q/lin/server.yaml ENVPIN_CLIENT_CONFIG=$Q/lin/client.yaml
unset ENVPIN_SECURITY ENVPIN_LOADED
for i in $(seq 1 30); do head -c 100000 /dev/zero | tr '\0' 'w' >$Q/v.txt; command ep -w dev secrets set BG_$i --tag tot <$Q/v.txt >/dev/null 2>&1; done
for stack in 8192 4096 2048; do
(
  ulimit -s $stack
  eval "$(ep shell init bash)"
  echo "stack=${stack}KB getconf ARG_MAX=$(getconf ARG_MAX)"
  ep -w dev load --tag tot >$Q/o.txt 2>$Q/e.txt; echo "  $(grep Loaded $Q/e.txt)"
  /bin/true; echo "  exec after load rc=$? (126 = Argument list too long)"
  /bin/echo "$(printf 'a%.0s' $(seq 1 2000))" >/dev/null; echo "  exec with a 2 KB argument rc=$?"
  ep unload >$Q/o.txt 2>&1; echo "  unload rc=$?"
)
done
for i in $(seq 1 30); do command ep -w dev secrets delete BG_$i --yes >/dev/null 2>&1 </dev/null; done
rm -f $Q/v.txt
