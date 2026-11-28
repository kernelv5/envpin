#!/usr/bin/env bash
# T11 QA round 1b EXTRA checks for bash and zsh (Linux): piped-stdin exactness (B) and hook behaviour (C).
# Uses the seed from t11r1.sh setup (workspace dev, tags a/b, LOG_LEVEL, A_ONLY ...).
# Usage (inside WSL/Linux): bash t11r1b.sh bash|zsh <bindir> <port> <token> <workdir>
SH=$1; BIN=$2; PORT=$3; TOKEN=$4; WORK=$5
mkdir -p "$WORK/home"
BASE="http://127.0.0.1:$PORT"
case $SH in bash) RUN='bash --norc --noprofile' ;; zsh) RUN='zsh -f' ;; esac
PASS=0; FAIL=0; FAILS=""
chk() { if [ "$2" = 0 ]; then PASS=$((PASS+1)); echo "PASS $1"; else FAIL=$((FAIL+1)); FAILS="$FAILS; $1"; echo "FAIL $1 -- $3"; fi; }
ALLOUT="$WORK/all.txt"; : > "$ALLOUT"
PRE=''
runcase() { # code [stdin]
  local f="$WORK/case.$RANDOM.sh"
  { echo 'sha() { printf %s "$1" | sha256sum | cut -d" " -f1; }'
    echo 'M() { printf "M:%s=%s\n" "$1" "$2"; }'
    echo 'val() { eval "printf %s \"\${$1-UNSET}\""; }'
    [ -n "$PRE" ] && echo "$PRE"
    echo "eval \"\$(ep shell init $SH)\""
    printf '%s\n' "$1"; } > "$f"
  ( export PATH="$BIN:$PATH" HOME="$WORK/home" ENVPIN_CLIENT_CONFIG="${CFG:-$WORK/none.yaml}" ENVPIN_SERVER="$BASE" ENVPIN_TOKEN="$TOKEN" ENVPIN_WORKSPACE=dev
    [ -n "$NOTOKEN" ] && unset ENVPIN_TOKEN
    unset ENVPIN_HOOK ENVPIN_LOADED ENVPIN_SECURITY
    if [ -n "${2+x}" ]; then printf '%s' "$2" | $RUN "$f" >"$WORK/o" 2>"$WORK/e"; else $RUN "$f" >"$WORK/o" 2>"$WORK/e" </dev/null; fi )
  CRC=$?; COUT=$(cat "$WORK/o"); CERR=$(cat "$WORK/e"); rm -f "$f"
  { echo "$COUT"; echo "$CERR"; } >> "$ALLOUT"
}
m() { printf '%s\n' "$COUT" | sed -n "s/^M:$1=//p" | head -1; }
api_get() { curl -s -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/workspaces/dev/items/$1" | python3 -c "import json,sys
d=json.load(sys.stdin)
sys.stdout.buffer.write(d['value'].encode()) if 'value' in d else sys.stdout.write('__NONE__')" | xxd -p | tr -d '\n'; }
hex() { printf %s "$1" | xxd -p | tr -d '\n'; }
put() { curl -s -o /dev/null -X PUT -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d "{\"value\":\"$2\",\"tags\":[\"qb\"]}" "$BASE/api/v1/workspaces/dev/items/$1"; }
echo "=== shell=$SH (extra)"
NOTOKEN=''

# ---- B
runcase 'ep security off <<< y; M RC $?; M SEC "$(val ENVPIN_SECURITY)"'
chk 'B1 here-string y to security off => off' $([ "$(m SEC)" = off ] && [ "$(m RC)" = 0 ]; echo $?) "sec=$(m SEC) $CERR"
runcase 'printf "y\n" | ep security off; M RC $?; M SEC "$(val ENVPIN_SECURITY)"'
chk 'B1p PIPELINE printf y | ep security off => off in THIS shell' $([ "$(m SEC)" = off ] && [ "$(m RC)" = 0 ]; echo $?) "rc=$(m RC) sec=$(m SEC) last-stderr-line: $(printf '%s' "$CERR" | tail -1)"
runcase 'printf "n\n" | ep security off; M RC $?; M SEC "$(val ENVPIN_SECURITY)"'
chk 'B2 n | security off => stays masked, rc!=0' $([ "$(m SEC)" = UNSET ] && [ "$(m RC)" != 0 ]; echo $?) "sec=$(m SEC) rc=$(m RC) $CERR"
runcase 'printf "\n" | ep security off; M SEC "$(val ENVPIN_SECURITY)"'
chk 'B3 empty line | security off => stays masked' $([ "$(m SEC)" = UNSET ]; echo $?) "sec=$(m SEC) $CERR"
put QA_DEL1 to-delete
runcase 'printf "y\n" | ep secrets delete QA_DEL1; M RC $?'
chk 'B4 y | secrets delete deletes' $([ "$(api_get QA_DEL1)" = "$(printf %s __NONE__ | xxd -p | tr -d '\n')" ] && [ "$(m RC)" = 0 ]; echo $?) "rc=$(m RC) $CERR"
runcase 'printf "value\n" | ep secrets set QA_SET1; M RC $?'
chk 'B5 value | secrets set stores exactly "value"' $([ "$(api_get QA_SET1)" = "$(hex value)" ]; echo $?) "stored=$(api_get QA_SET1) $CERR"
runcase 'printf "value" | ep secrets set QA_SET2; M RC $?'
chk 'B5b value without trailing newline stored exactly' $([ "$(api_get QA_SET2)" = "$(hex value)" ]; echo $?) "stored=$(api_get QA_SET2) $CERR"
NA=$(printf 'e\xc3\xa9 \xe6\x97\xa5\xe6\x9c\xac \xf0\x9f\x98\x80')
runcase 'printf "e\303\251 \346\227\245\346\234\254 \360\237\230\200\n" | ep secrets set QA_NA1; M RC $?'
chk 'B6 piped non-ASCII (e-acute, CJK, emoji) stored exactly' $([ "$(api_get QA_NA1)" = "$(hex "$NA")" ]; echo $?) "stored=$(api_get QA_NA1) expected=$(hex "$NA")"
BM=$(printf 'ab\xef\xbb\xbfcd')
runcase 'printf "ab\357\273\277cd\n" | ep secrets set QA_BOM1; M RC $?'
chk 'B7 U+FEFF in the MIDDLE preserved' $([ "$(api_get QA_BOM1)" = "$(hex "$BM")" ]; echo $?) "stored=$(api_get QA_BOM1) expected=$(hex "$BM")"
for k in QA_SET1 QA_SET2 QA_NA1 QA_BOM1; do "$BIN/ep" -w dev secrets delete $k --yes >/dev/null 2>&1 < /dev/null; done
CFG="$WORK/login-$RANDOM.yaml"; NOTOKEN=1
runcase 'unset ENVPIN_SERVER; ep configure --host 127.0.0.1 --port '"$PORT"' --scheme http --yes >/dev/null; printf "%s\n" "'"$TOKEN"'" | ep login >/dev/null; M RC $?; export ENVPIN_SERVER='"$BASE"'; unset ENVPIN_TOKEN; M GOT "$(ep secrets get LOG_LEVEL)"'
chk 'B8 piped token | login accepted + stored' $([ "$(m RC)" = 0 ] && [ "$(m GOT)" = debug ]; echo $?) "rc=$(m RC) got=$(m GOT) $CERR"
chk 'B8b login never prints the token' $(! printf '%s%s' "$COUT" "$CERR" | grep -qF "$TOKEN"; echo $?) ''
CFG="$WORK/login-bad-$RANDOM.yaml"
runcase 'unset ENVPIN_SERVER; ep configure --host 127.0.0.1 --port '"$PORT"' --scheme http --yes >/dev/null; printf "epk_notavalidtoken\n" | ep login; M RC $?; grep -q notavalid "$ENVPIN_CLIENT_CONFIG" && M STORED yes || M STORED no'
chk 'B8c piped bad token rejected, nothing stored' $([ "$(m RC)" != 0 ] && [ "$(m STORED)" = no ]; echo $?) "rc=$(m RC) $CERR"
CFG=''; NOTOKEN=''

# ---- C
runcase 'ep security off --yes; ep load --tag a --tag b; M RC $?; ep load --verbose --tag a; M SEC "$(val ENVPIN_SECURITY)"'
np=$(printf '%s\n' "$COUT" | grep -vc '^M:')
chk 'C1 load AFTER security off: stdout only markers, no values anywhere' $([ "$np" = 0 ] && [ "$(m RC)" = 0 ] && [ "$(m SEC)" = off ] && ! printf '%s\n%s' "$COUT" "$CERR" | grep -qE "pwn|plain-a|plain-b|expired-value|it's a|touch /tmp"; echo $?) "out=$COUT err=$CERR"
runcase 'ep unload; M RC $?; ep secrets unload; M RC2 $?; M L "$(val ENVPIN_LOADED)"'
np=$(printf '%s\n' "$COUT" | grep -vc '^M:')
chk 'C2 unload with nothing loaded: rc 0 (both forms), no stdout, stderr only the Unloaded-0 line' $([ "$(m RC)" = 0 ] && [ "$(m RC2)" = 0 ] && [ "$np" = 0 ] && [ "$(printf '%s\n' "$CERR" | grep -vc '^Unloaded 0 secrets\.$')" = 0 ]; echo $?) "out=$COUT err=$CERR"
# C3 side by side
S="$WORK/sync-$RANDOM"; mkdir -p "$S"
runcase 'ep security off --yes; M A_SEC "$(val ENVPIN_SECURITY)"; : > '"$S"'/a.ready; t=0; while [ ! -e '"$S"'/b.done ] && [ $t -lt 600 ]; do sleep 0.1; t=$((t+1)); done; M A_SEC2 "$(val ENVPIN_SECURITY)"; ep secrets get A_ONLY' &
APID=$!
sleep 0.2
SAVE_ALL="$ALLOUT"
# second shell uses its own output files
OWORK="$WORK"; WORK="$OWORK/b"; mkdir -p "$WORK/home"
runcase 't=0; while [ ! -e '"$S"'/a.ready ] && [ $t -lt 600 ]; do sleep 0.1; t=$((t+1)); done; M B_SEC "$(val ENVPIN_SECURITY)"; ep secrets get A_ONLY; ep secrets get H_PCT; : > '"$S"'/b.done'
BOUT="$COUT"; BERR="$CERR"; WORK="$OWORK"
wait $APID
# first case wrote into $WORK/o,e (shared names before WORK swap) - re-read after wait
AOUT=$(cat "$WORK/o"); AERR=$(cat "$WORK/e")
chk 'C3 two shells side by side: A off, B stays masked, A stays off' $(printf '%s\n' "$AOUT" | grep -qx 'M:A_SEC=off' && printf '%s\n' "$AOUT" | grep -qx 'M:A_SEC2=off' && printf '%s\n' "$AOUT" | grep -qx 'plain-a' && printf '%s\n' "$BOUT" | grep -qx 'M:B_SEC=UNSET' && printf '%s\n' "$BOUT" | grep -qx '\*\*\*\*\*\*\*\*' && ! printf '%s' "$BOUT" | grep -q 'plain-a'; echo $?) "A=[$AOUT] B=[$BOUT] Berr=$BERR"
# C4 set -u / set -e after init
runcase 'set -u; ep load --tag a --tag b; M RC $?; ep unload; M RC2 $?; ep security status; M RC3 $?; ep security off --yes; M RC4 $?; ep security on; M RC5 $?; M DONE 1'
chk 'C4 hook survives set -u (after init)' $([ "$(m RC)" = 0 ] && [ "$(m RC2)" = 0 ] && [ "$(m RC4)" = 0 ] && [ "$(m RC5)" = 0 ] && [ "$(m DONE)" = 1 ] && ! printf '%s' "$CERR" | grep -qiE 'unbound|parameter not set|no such variable'; echo $?) "err=$CERR"
runcase 'set -e; ep load --tag a --tag b; M RC $?; ep unload; M RC2 $?; ep security status >/dev/null; ep security off --yes; ep security on; ep secrets get LOG_LEVEL; M DONE 1'
chk 'C5 hook survives set -e (after init); successful calls do not abort' $([ "$(m RC)" = 0 ] && [ "$(m RC2)" = 0 ] && [ "$(m DONE)" = 1 ]; echo $?) "out=$COUT err=$CERR"
PRE='set -eu'
runcase 'ep load --tag a --tag b; M RC $?; ep unload; M RC2 $?; "$(command -v true)"; ep -w nosuchws_zzz load || M FAILRC $?; M DONE 1'
chk 'C6 hook defined and used under set -eu; failing load returns rc (no abort inside hook, no unbound var)' $([ "$(m RC)" = 0 ] && [ "$(m RC2)" = 0 ] && [ "$(m FAILRC)" != "" ] && [ "$(m FAILRC)" != 0 ] && [ "$(m DONE)" = 1 ] && ! printf '%s' "$CERR" | grep -qiE 'unbound|parameter not set'; echo $?) "out=$COUT err=$CERR"
if [ "$SH" = bash ]; then PRE='set -eu -o pipefail'; else PRE='setopt pipefail errexit nounset'; fi
runcase 'ep load --tag a; M RC $?; ep security off <<< y; M RC2 $?; M SEC "$(val ENVPIN_SECURITY)"; M DONE 1'
chk 'C7 pipefail+errexit+nounset: load and here-string security off work' $([ "$(m RC)" = 0 ] && [ "$(m RC2)" = 0 ] && [ "$(m SEC)" = off ] && [ "$(m DONE)" = 1 ]; echo $?) "out=$COUT err=$CERR"
PRE=''
if grep -qE "pwn|expired-value-zzz|it's a|plain-b|pv-tok|pv-ld|touch /tmp" "$ALLOUT"; then chk 'C8 no secret value text on any output (outside security off)' 1 "$(grep -oE "pwn|expired-value-zzz|it's a|plain-b|pv-tok|pv-ld" "$ALLOUT" | sort -u | tr '\n' ,)"; else chk 'C8 no secret value text on any output (outside security off)' 0 ''; fi
echo "RESULT-EXTRA $SH: pass=$PASS fail=$FAIL $FAILS"
