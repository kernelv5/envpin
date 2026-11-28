#!/bin/bash
# QA (T11 round 3): the 1 MiB aggregate environment budget. Run: bash budget.sh bash|zsh
SH=${1:-bash}
Q=/tmp/qa11
export PATH=$Q/bin:$PATH HOME=$Q/lin/home ENVPIN_CONFIG=$Q/lin/server.yaml ENVPIN_CLIENT_CONFIG=$Q/lin/client.yaml
unset ENVPIN_SECURITY ENVPIN_LOADED
[ "$SH" = zsh ] && setopt sh_word_split 2>/dev/null
eval "$(ep shell init $SH)"
E() { command ep "$@"; }
mk() { head -c "$2" /dev/zero | tr '\0' 'w' >$Q/v.txt; E -w dev secrets set "$1" --tag "$3" <$Q/v.txt >/dev/null 2>&1; }
envsize() { env -0 | wc -c; }
sz() { eval "printf %s \"\${$1-}\"" | wc -c; }
cleanup() { for i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 26 27 28 29 30; do E -w dev secrets delete BG_$i --yes >/dev/null 2>&1 </dev/null; done; E -w dev secrets delete QA_B --yes >/dev/null 2>&1 </dev/null; rm -f $Q/v.txt; }

echo "== 1. 30 x 100000 B secrets (3 MB) -> budget caps, shell stays usable"
for i in $(seq 1 30); do mk BG_$i 100000 tot; done
ep -w dev load --tag tot >$Q/o.txt 2>$Q/e.txt; rc=$?
n=$(env | grep -c '^BG_')
/bin/true; ex=$?
echo "rc=$rc loaded=$n skipped-warnings=$(grep -c 'over its budget' $Q/e.txt) exec=$ex env=$(envsize) bytes"
grep -m1 'over its budget' $Q/e.txt | cut -c1-260; grep Loaded $Q/e.txt
echo "which loaded (sorted order expected: lowest names first): $(env | grep -o '^BG_[0-9]*' | sort -t_ -k2 -n | tr '\n' ' ')"
ep unload >$Q/o.txt 2>$Q/e.txt; echo "unload rc=$? env after=$(envsize)"; /bin/true; echo "exec after unload=$?"

echo "== 2. existing large env (9 x 100 KB exported by the user) then load"
for i in 1 2 3 4 5 6 7 8 9; do export "UBIG_$i=$(head -c 100000 /dev/zero | tr '\0' 'u')"; done
echo "env before=$(envsize)"
ep -w dev load --tag tot >$Q/o.txt 2>$Q/e.txt; echo "rc=$? loaded=$(env | grep -c '^BG_') warnings=$(grep -c 'over its budget' $Q/e.txt)"; /bin/true; echo "exec=$? env=$(envsize)"
ep unload >/dev/null 2>&1
for i in 1 2 3 4 5 6 7 8 9; do unset UBIG_$i; done

echo "== 3. exact boundary (binary search on one secret QA_B)"
lo=1; hi=131000
while [ $((hi-lo)) -gt 1 ]; do
  mid=$(( (lo+hi)/2 )); mk QA_B $mid b
  ep -w dev load --tag b >$Q/o.txt 2>$Q/e.txt
  if [ -n "${QA_B+x}" ]; then lo=$mid; else hi=$mid; fi
  ep unload >/dev/null 2>&1
done
# Only one secret can be that large per variable (128 KiB), so fill the env first with a user variable to hit the cap
echo "single-secret search ended lo=$lo (cap not reachable with one variable: expected 131000+)"
echo "-- fill env with exported pad then find the boundary"
export PAD="$(head -c 120000 /dev/zero | tr '\0' 'p')"
for i in 1 2 3 4 5 6 7; do export "PAD_$i=$(head -c 120000 /dev/zero | tr '\0' 'p')"; done
base=$(envsize); echo "env now $base bytes (child view differs by ~ENVPIN_HOOK + _ ), cap 1048576"
lo=1; hi=131000
while [ $((hi-lo)) -gt 1 ]; do
  mid=$(( (lo+hi)/2 )); mk QA_B $mid b
  ep -w dev load --tag b >$Q/o.txt 2>$Q/e.txt
  if [ -n "${QA_B+x}" ]; then lo=$mid; else hi=$mid; fi
  ep unload >/dev/null 2>&1
done
need=$(( 1048576 - base ))
echo "largest value loaded = $lo bytes; env after = (base $base) + KEY=value+NUL($((lo+5+1+1))) = $((base+lo+7)); distance to 1 MiB = $((1048576-(base+lo+7)))"
mk QA_B $lo b; ep -w dev load --tag b >$Q/o.txt 2>$Q/e.txt; echo "at max: loaded=$([ -n "${QA_B+x}" ] && echo yes || echo no) env=$(envsize)"; /bin/true; echo "exec at max env: $?"
/bin/ls / >/dev/null 2>&1; echo "ls rc=$?"
ep unload >/dev/null 2>&1

echo "== 4. replacement of a loaded key with a bigger value"
for i in 1 2 3 4 5 6 7 8 9 10 11; do unset PAD_$i; done; unset PAD
for i in 1 2 3 4 5 6 7; do mk BG_$i 130000 rep; done
ep -w dev load --tag rep >$Q/o.txt 2>$Q/e.txt; echo "load 7x130000: $(grep Loaded $Q/e.txt) budget-warn=$(grep -c budget $Q/e.txt) env=$(envsize)"
mk BG_8 130000 rep; mk BG_1 131000 rep
ep -w dev load --tag rep >$Q/o.txt 2>$Q/e.txt; echo "reload with BG_1 bigger + BG_8 new: $(grep -E 'Loaded|budget' $Q/e.txt | cut -c1-120 | tr '\n' '|')"
echo "BG_1 len=$(sz BG_1) BG_8 set=$([ -n "${BG_8+x}" ] && echo yes || echo no) env=$(envsize)"; /bin/true; echo "exec=$?"
ep unload >$Q/o.txt 2>$Q/e.txt; echo "unload: $(cat $Q/e.txt) env=$(envsize)"; /bin/true; echo "exec=$?"
echo "== 5. replacement pushing the environment over the budget keeps the old value"
for i in 1 2 3 4 5 6 7 8; do mk BG_$i 130000 rep; done
ep -w dev load --tag rep >$Q/o.txt 2>$Q/e.txt; echo "initial: $(grep Loaded $Q/e.txt) env=$(envsize)"
for i in 1 2 3 4 5 6 7 8; do mk BG_$i 131000 rep; done
ep -w dev load --tag rep >$Q/o.txt 2>$Q/e.txt; echo "after growing all by 1000 B: $(grep -E 'Loaded|budget' $Q/e.txt | cut -c1-110 | tr '\n' '|') env=$(envsize)"
echo "lens: $(for i in 1 2 3 4 5 6 7 8; do printf '%s ' $(sz BG_$i); done)"; /bin/true; echo "exec=$?"
echo "ENVPIN_LOADED=$ENVPIN_LOADED"
ep unload >/dev/null 2>&1; /bin/true; echo "exec after unload=$?"cleanup
