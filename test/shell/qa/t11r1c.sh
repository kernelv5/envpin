#!/usr/bin/env bash
# T11 QA round 1c (bash/zsh, Linux): t11r1b with L10-precise checks (B1p replaced) + subshell-warning matrix L1..L15. Run after t11r1.sh setup.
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


# ---- L10: subshell warning matrix (bash warns; zsh never warns and runs last pipeline element in current shell)
WARNRE='ran in a subshell'
haswarn() { printf '%s' "$CERR" | grep -q "$WARNRE"; }
DOCS=/path/to/envpin/docs/cli.md
if [ "$SH" = bash ]; then
  runcase 'printf "y\n" | ep security off; M RC $?; M SEC "$(val ENVPIN_SECURITY)"'
  chk 'L1 [L10] bash: y | security off returns 0, does NOT change the parent shell, prints subshell warning on stderr (not stdout)' $([ "$(m RC)" = 0 ] && [ "$(m SEC)" = UNSET ] && haswarn && ! printf '%s' "$COUT" | grep -q "$WARNRE"; echo $?) "rc=$(m RC) sec=$(m SEC) err=$CERR"
  runcase 'echo y | ep load --tag a; M RC $?; M AV "$(val A_ONLY)"; M L "$(val ENVPIN_LOADED)"'
  chk 'L2 [L10] bash: echo y | load: parent unchanged + warning' $([ "$(m AV)" = UNSET ] && [ "$(m L)" = UNSET ] && haswarn; echo $?) "av=$(m AV) err=$CERR"
  runcase 'x=$(ep load --tag a); M RC $?; M AV "$(val A_ONLY)"'
  chk 'L3 [L10] bash: x=$(ep load ...) parent unchanged + warning' $([ "$(m AV)" = UNSET ] && haswarn; echo $?) "av=$(m AV) err=$CERR"
  runcase 'ep load --tag a | cat; M AV "$(val A_ONLY)"'
  chk 'L4 [L10] bash: load as FIRST element of a pipeline: parent unchanged + warning' $([ "$(m AV)" = UNSET ] && haswarn; echo $?) "av=$(m AV) err=$CERR"
  runcase 'ep load --tag a; M AV "$(val A_ONLY)"'
  chk 'L5 direct load changes the session, NO warning' $([ "$(m AV)" = plain-a ] && ! haswarn; echo $?) "av=$(m AV) err=$CERR"
  runcase 'ep security off --yes; M SEC "$(val ENVPIN_SECURITY)"'
  chk 'L6 --yes changes the session, NO warning' $([ "$(m SEC)" = off ] && ! haswarn; echo $?) "sec=$(m SEC) err=$CERR"
  runcase 'ep security off <<< y; M RC $?; M SEC "$(val ENVPIN_SECURITY)"'
  chk 'L7 <<< y changes the session, NO warning' $([ "$(m SEC)" = off ] && [ "$(m RC)" = 0 ] && ! haswarn; echo $?) "sec=$(m SEC) err=$CERR"
  runcase 'ep security status; ep security; ep security status | cat; M DONE 1'
  chk 'L8 security status (direct and piped): NO warning' $(! haswarn; echo $?) "err=$CERR"
  runcase 'echo y | ep -w nosuchws_zzz load; M RC $?; ep -w nosuchws_zzz load; M RC2 $?; echo n | ep security off; M RC3 $?'
  chk 'L9 failed commands (piped, direct, declined prompt): NO subshell warning, rc!=0' $([ "$(m RC)" != 0 ] && [ "$(m RC2)" != 0 ] && [ "$(m RC3)" != 0 ] && ! haswarn; echo $?) "rc=$(m RC),$(m RC2),$(m RC3) err=$CERR"
  runcase 'ep show version | cat >/dev/null; ep show --tag a | cat >/dev/null; x=$(ep secrets get LOG_LEVEL); M X "$x"; ep secrets get LOG_LEVEL | cat; y=$(ep --json show --type secret | wc -c); echo "$x" | ep secrets get LOG_LEVEL >/dev/null; M DONE 1'
  chk 'L10 pass-through commands in pipelines / $(...): NO warning, $(...) captured' $(! haswarn && [ "$(m X)" = debug ]; echo $?) "err=$CERR"
  runcase 'ep run --tag a -- sh -c "echo hi" | cat; z=$(ep run --tag a -- echo hi); M Z "$z"'
  chk 'L11 run in pipeline / $(...): NO warning, output captured' $(! haswarn && [ "$(m Z)" = hi ]; echo $?) "z=$(m Z) err=$CERR"
  runcase 'unset BASHPID; printf "y\n" | ep security off; M RC $?; M SEC "$(val ENVPIN_SECURITY)"; ep security off --yes; M SEC2 "$(val ENVPIN_SECURITY)"; ep load --tag a; M AV "$(val A_ONLY)"; M DONE 1'
  chk 'L12 [bash 3.2 emulation: BASHPID unset] hook works, no error text, direct forms change session' $([ "$(m RC)" = 0 ] && [ "$(m SEC2)" = off ] && [ "$(m AV)" = plain-a ] && [ "$(m DONE)" = 1 ] && ! printf '%s' "$CERR" | grep -qiE 'unbound|command not found|syntax'; echo $?) "rc=$(m RC) sec2=$(m SEC2) av=$(m AV) err=$CERR"
  PRE='set -eu -o pipefail'
  runcase 'ep load --tag a; M AV "$(val A_ONLY)"; ep security off <<< y; M SEC "$(val ENVPIN_SECURITY)"; echo y | ep security on; M RCP $?; M DONE 1'
  chk 'L13 under set -eu -o pipefail: direct load and <<< y work; piped form returns 0 and warns; no abort' $([ "$(m AV)" = plain-a ] && [ "$(m SEC)" = off ] && [ "$(m RCP)" = 0 ] && [ "$(m DONE)" = 1 ] && haswarn; echo $?) "av=$(m AV) sec=$(m SEC) rcp=$(m RCP) done=$(m DONE) err=$CERR"
  runcase 'echo y | ep -w nosuchws_zzz load || M FAILED $?; M DONE 1'
  chk 'L14 under set -eu -o pipefail: failing piped load propagates rc, no unbound var' $([ "$(m FAILED)" != "" ] && [ "$(m DONE)" = 1 ] && ! printf '%s' "$CERR" | grep -qiE 'unbound'; echo $?) "failed=$(m FAILED) err=$CERR"
  PRE=''
  chk 'L15 docs/cli.md tells bash users about the pipeline subshell (L10): text + <<< y workaround' $(grep -q 'bash runs those in a subshell' $DOCS && grep -q '<<< y' $DOCS; echo $?) ''
  chk 'L16 docs/cli.md tells PowerShell users about piped non-ASCII becoming ? (L9) and the $OutputEncoding workaround' $(grep -q 'converts piped text to ASCII' $DOCS && grep -q 'OutputEncoding = \[Text.Encoding\]::UTF8' $DOCS; echo $?) ''
else
  runcase 'printf "y\n" | ep security off; M RC $?; M SEC "$(val ENVPIN_SECURITY)"'
  chk 'L1 [L10] zsh: y | security off changes the session (last element runs in current shell), NO warning' $([ "$(m RC)" = 0 ] && [ "$(m SEC)" = off ] && ! haswarn; echo $?) "rc=$(m RC) sec=$(m SEC) err=$CERR"
  runcase 'echo y | ep load --tag a; M AV "$(val A_ONLY)"'
  chk 'L2 [L10] zsh: echo y | load changes the session, NO warning' $([ "$(m AV)" = plain-a ] && ! haswarn; echo $?) "av=$(m AV) err=$CERR"
  runcase 'x=$(ep load --tag a); M AV "$(val A_ONLY)"; ep load --tag a | cat; M AV2 "$(val A_ONLY)"; ep security off --yes; ep security off <<< y; M DONE 1'
  chk 'L3 zsh: $(...) / first pipeline element do not change the parent; NO warning in any form' $([ "$(m AV)" = UNSET ] && [ "$(m DONE)" = 1 ] && ! printf '%s' "$CERR" | grep -qi 'subshell'; echo $?) "av=$(m AV) err=$CERR"
  runcase 'ep load --tag a; M AV "$(val A_ONLY)"; ep security status; ep show version | cat >/dev/null; x=$(ep secrets get LOG_LEVEL); M X "$x"'
  chk 'L4 zsh: direct, status, pass-through: NO warning' $([ "$(m AV)" = plain-a ] && [ "$(m X)" = debug ] && ! printf '%s' "$CERR" | grep -qi 'subshell'; echo $?) "err=$CERR"
  PRE='setopt pipefail errexit nounset'
  runcase 'echo y | ep security off; M SEC "$(val ENVPIN_SECURITY)"; ep load --tag a; M DONE 1'
  chk 'L5 zsh under errexit/nounset/pipefail: piped security off works, no warning' $([ "$(m SEC)" = off ] && [ "$(m DONE)" = 1 ] && ! printf '%s' "$CERR" | grep -qi 'subshell'; echo $?) "sec=$(m SEC) err=$CERR"
  PRE=''
fi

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
