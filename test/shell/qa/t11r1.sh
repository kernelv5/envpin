#!/usr/bin/env bash
# T11 QA round 1 (independent): bash and zsh against a REAL ep server (Linux).
# Usage (inside WSL/Linux):  bash t11r1.sh setup  <bindir> <port> <token> <workdir>
#                            bash t11r1.sh bash|zsh <bindir> <port> <token> <workdir>
MODE=$1; BIN=$2; PORT=$3; TOKEN=$4; WORK=$5
mkdir -p "$WORK/home"
BASE="http://127.0.0.1:$PORT"
if [ "$MODE" = setup ]; then
python3 - "$BASE" "$TOKEN" "$WORK" <<'PY'
import json, sys, urllib.request, hashlib
base, tok, work = sys.argv[1:4]
def call(method, path, obj):
    req = urllib.request.Request(base + "/api/v1" + path, data=json.dumps(obj).encode(), method=method,
        headers={"Authorization": "Bearer " + tok, "Content-Type": "application/json"})
    return urllib.request.urlopen(req).read()
try: call("POST", "/workspaces", {"name": "dev"})
except Exception: pass
items = {
 "H_QUOTES": "it's a \"test\" 'single' \"double\"",
 "H_HOME": "$HOME ${HOME} $USER $1 $@ $$ !! ~ * ? # {a,b}",
 "H_CMD": "$(touch /tmp/t11qa_pwn) `touch /tmp/t11qa_pwn2` ; | & < > && ||",
 "H_NL": "line1\nline2\r\nline3\ttab",
 "H_TRAILNL": "x\n\n",
 "H_SPACES": "  lead and trail  ",
 "H_SMART": "’smart’ “quotes” ‘x‘ „low“ ‚a‛",
 "H_PCT": "%PATH% $env:PATH %~dp0 100% ^ \\ \\\\ \\n",
 "H_UNI": "é 日本語 \U0001F600 üï ✓",
 "H_EVAL": "'; touch /tmp/t11qa_pwn3; echo '",
 "H_DASH": "-rf --force -n",
}
exp = {}
for k, v in items.items():
    call("PUT", "/workspaces/dev/items/" + k, {"value": v, "tags": ["a", "b"]}); exp[k] = hashlib.sha256(v.encode()).hexdigest()
call("PUT", "/workspaces/dev/items/A_ONLY", {"value": "plain-a", "tags": ["a"]})
call("PUT", "/workspaces/dev/items/B_ONLY", {"value": "plain-b", "tags": ["b"]})
call("PUT", "/workspaces/dev/items/EXPIRED_AB", {"value": "expired-value-zzz", "tags": ["a", "b"], "expires_at": "2000-01-01T00:00:00Z"})
call("PUT", "/workspaces/dev/items/NOTE_AB", {"value": "a note body", "tags": ["a", "b"], "type": "note"})
call("PUT", "/workspaces/dev/items/LOG_LEVEL", {"value": "debug", "tags": ["a"], "sensitive": False})
for k, v in {"PATH":"pv-path","LD_PRELOAD":"pv-ld","LD_LIBRARY_PATH":"pv-ldl","DYLD_INSERT_LIBRARIES":"pv-dyld","PROMPT_COMMAND":"pv-pc","BASH_ENV":"pv-bash","IFS":"pv-ifs","PS1":"pv-ps1","ENVPIN_SECURITY":"off","ENVPIN_TOKEN":"pv-tok","ENVPIN_SERVER":"http://evil.invalid","OKP":"okp-value"}.items():
    call("PUT", "/workspaces/dev/items/" + k, {"value": v, "tags": ["prot"]})
call("PUT", "/workspaces/dev/items/BIGV", {"value": "x" * 200000, "tags": ["big"]})
call("PUT", "/workspaces/dev/items/SMALLV", {"value": "small", "tags": ["big"]})
call("PUT", "/workspaces/dev/items/SHV", {"value": "from-server", "tags": ["shv"]})
for i in range(14):  # 14 x ~100 KB: more than the 1 MiB environment budget
    call("PUT", "/workspaces/dev/items/BUD_%02d" % i, {"value": chr(65 + i) * 100000, "tags": ["bud"]})
json.dump(exp, open(work + "/expected.json", "w"))
print("seeded")
PY
exit 0
fi

SH=$MODE
case $SH in bash) RUN='bash --norc --noprofile' ;; zsh) RUN='zsh -f' ;; esac
PASS=0; FAIL=0; FAILS=""
chk() { if [ "$2" = 0 ]; then PASS=$((PASS+1)); echo "PASS $1"; else FAIL=$((FAIL+1)); FAILS="$FAILS; $1"; echo "FAIL $1 -- $3"; fi; }
ALLOUT="$WORK/all.txt"; : > "$ALLOUT"
# rc/out/err of the last case are in CRC COUT CERR
runcase() { # code [stdin]
  local f="$WORK/case.$RANDOM.sh"
  { echo 'sha() { printf %s "$1" | sha256sum | cut -d" " -f1; }'
    echo 'vsha() { if [ "${1+x}" ]; then :; fi; eval "if [ \"\${$1+x}\" = x ]; then printf %s \"\${$1}\" | sha256sum | cut -d\" \" -f1; else echo UNSET; fi"; }'
    echo 'M() { printf "M:%s=%s\n" "$1" "$2"; }'
    echo 'val() { eval "printf %s \"\${$1-UNSET}\""; }'
    echo "eval \"\$(ep shell init $SH)\""
    printf '%s\n' "$1"; } > "$f"
  ( export PATH="$BIN:$PATH" HOME="$WORK/home" ENVPIN_CLIENT_CONFIG="$WORK/none.yaml" ENVPIN_SERVER="$BASE" ENVPIN_TOKEN="$TOKEN" ENVPIN_WORKSPACE=dev
    unset ENVPIN_HOOK ENVPIN_LOADED ENVPIN_SECURITY
    if [ -n "${2+x}" ]; then printf '%s' "$2" | $RUN "$f" >"$WORK/o" 2>"$WORK/e"; else $RUN "$f" >"$WORK/o" 2>"$WORK/e" </dev/null; fi )
  CRC=$?; COUT=$(cat "$WORK/o"); CERR=$(cat "$WORK/e"); rm -f "$f"
  { echo "$COUT"; echo "$CERR"; } >> "$ALLOUT"
}
m() { printf '%s\n' "$COUT" | sed -n "s/^M:$1=//p" | head -1; }
HAVE_MSG() { printf '%s\n' "$CERR" | grep -qE "$1"; }
exp() { python3 -c "import json;print(json.load(open('$WORK/../work-setup/expected.json'))['$1'])"; }
HK="H_QUOTES H_HOME H_CMD H_NL H_TRAILNL H_SPACES H_SMART H_PCT H_UNI H_EVAL H_DASH"
NHK=11
markall='for k in H_QUOTES H_HOME H_CMD H_NL H_TRAILNL H_SPACES H_SMART H_PCT H_UNI H_EVAL H_DASH A_ONLY B_ONLY EXPIRED_AB NOTE_AB LOG_LEVEL; do M $k "$(vsha $k)"; done; M LOADED "$(val ENVPIN_LOADED)"; M SEC "$(val ENVPIN_SECURITY)"; M HOOKVAR "$(val ENVPIN_HOOK)"; env | grep -q "^ENVPIN_HOOK=" && M HOOKEXP yes || M HOOKEXP no'

echo "=== shell=$SH"
rm -f /tmp/t11qa_pwn /tmp/t11qa_pwn2 /tmp/t11qa_pwn3
# 1 no hook
for c in "load" "unload" "security off" "security on" "secrets load"; do
  env -u ENVPIN_HOOK ENVPIN_SERVER="$BASE" ENVPIN_TOKEN="$TOKEN" ENVPIN_CLIENT_CONFIG="$WORK/none.yaml" HOME="$WORK/home" "$BIN/ep" -w dev $c >"$WORK/o" 2>"$WORK/e" </dev/null; rc=$?
  [ $rc -ne 0 ] && grep -q 'shell init' "$WORK/e" && grep -q 'ep run' "$WORK/e" && [ ! -s "$WORK/o" ]
  chk "nohook[$c]: explains hook + ep run, rc!=0, no stdout" $? "rc=$rc $(cat $WORK/e)"
done
# 2 load a+b
runcase 'ep load --tag a --tag b; M RC $?
'"$markall"
chk "load a+b: rc 0" $([ "$(m RC)" = 0 ]; echo $?) "rc=$(m RC) $CERR"
nl=$(printf '%s\n' "$CERR" | grep -c .)
{ [ "$nl" = 2 ] && printf '%s\n' "$CERR" | grep -qx 'Loaded 11 secrets from workspace "dev".' && printf '%s\n' "$CERR" | grep -q 'expired secret EXPIRED_AB'; }
chk "load a+b: stderr = expired warning + count line only" $? "$CERR"
np=$(printf '%s\n' "$COUT" | grep -vc '^M:'); chk "load a+b: nothing but markers on stdout" $([ "$np" = 0 ]; echo $?) "$COUT"
for k in $HK; do chk "load: $k exact value" $([ "$(m $k)" = "$(exp $k)" ]; echo $?) "got=$(m $k)"; done
for k in A_ONLY B_ONLY EXPIRED_AB NOTE_AB LOG_LEVEL; do chk "load a+b: $k NOT set" $([ "$(m $k)" = UNSET ]; echo $?) "$(m $k)"; done
[ "$(printf '%s' "$(m LOADED)" | tr ',' '\n' | sort | tr '\n' ' ')" = "$(printf '%s\n' $HK | sort | tr '\n' ' ')" ]; chk "ENVPIN_LOADED = exactly the loaded keys" $? "$(m LOADED)"
chk "ENVPIN_HOOK not left in shell / not exported" $([ "$(m HOOKVAR)" = UNSET ] && [ "$(m HOOKEXP)" = no ]; echo $?) "$(m HOOKVAR) $(m HOOKEXP)"
[ ! -e /tmp/t11qa_pwn ] && [ ! -e /tmp/t11qa_pwn2 ] && [ ! -e /tmp/t11qa_pwn3 ]; chk "hostile values executed nothing" $? "marker file exists"
runcase 'ep load --tag a --tag b; for k in H_UNI H_NL H_QUOTES; do M child_$k "$(sh -c "printf %s \"\$$k\" | sha256sum | cut -d\" \" -f1")"; done'
chk "values exported to child processes unchanged (UNI, NL, QUOTES)" $([ "$(m child_H_UNI)" = "$(exp H_UNI)" ] && [ "$(m child_H_NL)" = "$(exp H_NL)" ] && [ "$(m child_H_QUOTES)" = "$(exp H_QUOTES)" ]; echo $?) "$COUT"
# 3 verbose
runcase 'ep load --verbose --tag a --tag b'
kl=$(printf '%s\n' "$CERR" | grep '^Keys:')
{ [ -n "$kl" ] && printf '%s' "$kl" | grep -q H_UNI && ! printf '%s\n' "$CERR" | grep -qE "pwn|plain-|expired-value|it's a"; }; chk "verbose: Keys line lists names only" $? "$CERR"
# 4 unload / two loads / pre-existing
runcase 'export PRE_KEEP=mine; ep load --tag a --tag b; ep load --tag b; M L1 "$(val ENVPIN_LOADED)"; ep unload; M RC $?
'"$markall"'
M PRE "$(val PRE_KEEP)"'
left=0; for k in $HK A_ONLY B_ONLY; do [ "$(m $k)" = UNSET ] || left=1; done
chk "two loads then unload: all removed, ENVPIN_LOADED unset" $([ $left = 0 ] && [ "$(m LOADED)" = UNSET ] && [ "$(m RC)" = 0 ]; echo $?) "left=$left loaded=$(m LOADED)"
chk "second load (--tag b) set B_ONLY and tracked it" $(printf '%s' "$(m L1)" | grep -q B_ONLY; echo $?) "$(m L1)"
chk "unload leaves pre-existing exported variable" $([ "$(m PRE)" = mine ]; echo $?) "$(m PRE)"
runcase 'export A_ONLY=mine-A; ep load --tag a; M AV "$(val A_ONLY)"; M L "$(val ENVPIN_LOADED)"; ep unload; M AV2 "$(val A_ONLY)"'
{ [ "$(m AV)" = mine-A ] && printf '%s\n' "$CERR" | grep -q 'A_ONLY is already set' && ! printf '%s' "$CERR" | grep -qE 'mine-A|plain-a'; }; chk "exported pre-existing A_ONLY not overwritten; warning names key only" $? "$CERR"
chk "ENVPIN_LOADED excludes skipped key; unload keeps user value" $([ "$(m AV2)" = mine-A ] && ! printf '%s' "$(m L)" | grep -q A_ONLY; echo $?) "L=$(m L) AV2=$(m AV2)"
# unexported shell variable
runcase 'SHV=local-unexported; ep load --tag shv; M SHV "$(val SHV)"; M L "$(val ENVPIN_LOADED)"; sh -c "[ -z \"\${SHV+x}\" ]" && M CHILD notexported || M CHILD exported'
{ [ "$(m SHV)" = local-unexported ] && printf '%s\n' "$CERR" | grep -q 'SHV is already set' && [ "$(m CHILD)" = notexported ]; }; chk "unexported shell variable not clobbered (and not exported by load)" $? "SHV=$(m SHV) child=$(m CHILD) $CERR"
# 5 protected
runcase 'i0=$IFS; p0=$PATH; ep load --tag prot; M RC $?; [ "$p0" = "$PATH" ] && M PATHSAME yes || M PATHSAME no; for k in LD_PRELOAD LD_LIBRARY_PATH DYLD_INSERT_LIBRARIES PROMPT_COMMAND BASH_ENV ENVPIN_SECURITY; do M $k "$(vsha $k)"; done; M IFSOK "$([ "$IFS" = "$i0" ] && echo yes || echo no)"; M PS1V "$(val PS1)"; M OKP "$(val OKP)"; M LOADED "$(val ENVPIN_LOADED)"; M TOK "$(val ENVPIN_TOKEN)"; M SRV "$(val ENVPIN_SERVER)"'
allw=0; for n in PATH LD_PRELOAD LD_LIBRARY_PATH DYLD_INSERT_LIBRARIES PROMPT_COMMAND BASH_ENV IFS PS1 ENVPIN_SECURITY ENVPIN_TOKEN ENVPIN_SERVER; do printf '%s\n' "$CERR" | grep -qE "skipped $n\b" || { allw=1; echo "   no warning for $n"; }; done
chk "protected names each refused with a warning" $allw "$CERR"
{ [ "$(m PATHSAME)" = yes ] && [ "$(m LOADED)" = OKP ] && [ "$(m OKP)" = okp-value ] && [ "$(m LD_PRELOAD)" = UNSET ] && [ "$(m BASH_ENV)" = UNSET ] && [ "$(m IFSOK)" = yes ] && [ "$(m TOK)" = "$TOKEN" ] && [ "$(m SRV)" = "$BASE" ] && [ "$(m ENVPIN_SECURITY)" = UNSET ] && [ "$(m PS1V)" != pv-ps1 ] && ! printf '%s' "$CERR" | grep -qE 'pv-|evil\.invalid'; }; chk "protected: nothing changed, only OKP loaded, no values in warnings" $? "loaded=$(m LOADED) $CERR"
# 6 oversized / aggregate budget
runcase 'ep load --tag big; M RC $?; M BL "$(val BIGV | wc -c | tr -d " ")"; M SL "$(val SMALLV)"; /bin/true && M TRUE ok'
{ [ "$(m SL)" = small ] && [ "$(m BL)" = 5 ] && printf '%s\n' "$CERR" | grep -q 'skipped BIGV' && ! printf '%s' "$CERR" | grep -q xxxxxxxx && [ "$(m TRUE)" = ok ]; }; chk "oversized value skipped with warning; small loaded; later commands still run" $? "BL=$(m BL) $(printf '%s' "$CERR" | cut -c1-300)"
runcase 'ep load --tag bud; M RC $?; n=0; for k in 00 01 02 03 04 05 06 07 08 09 10 11 12 13; do [ -n "$(val BUD_$k | tr -d U,N,S,E,T)" ] 2>/dev/null; done; M ENVSZ "$(env | wc -c | tr -d " ")"; /bin/true && M TRUE ok; /bin/ls / >/dev/null && M LS ok; M LOADED "$(val ENVPIN_LOADED)"'
{ [ "$(m TRUE)" = ok ] && [ "$(m LS)" = ok ] && [ "$(m ENVSZ)" -lt 1100000 ] && printf '%s\n' "$CERR" | grep -q 'budget'; }; chk "aggregate env budget: some skipped with warning, env < 1.05MB, commands still start" $? "envsz=$(m ENVSZ) err=$(printf '%s' "$CERR" | cut -c1-200)"
# 7 security
runcase 'M S0 "$(val ENVPIN_SECURITY)"; ep security; ep secrets get H_HOME; ep secrets get A_ONLY; ep secrets get LOG_LEVEL; ep security off; M RCN $?; M SECN "$(val ENVPIN_SECURITY)"' 'n
'
chk "security off + n: warning, masked, rc!=0" $([ "$(m RCN)" != 0 ] && [ "$(m SECN)" = UNSET ] && printf '%s\n' "$CERR" | grep -q WARNING; echo $?) "rc=$(m RCN) sec=$(m SECN) $CERR"
printf '%s\n' "$COUT" | grep -qx '$HOM\*\*\*\*\*\*\*\*' && printf '%s\n' "$COUT" | grep -qx '\*\*\*\*\*\*\*\*' && printf '%s\n' "$COUT" | grep -qx 'debug'; chk "masking: first4+8 stars; <12 fully masked; plain clear" $? "$COUT"
runcase 'ep security off; M SECE "$(val ENVPIN_SECURITY)"' '
'; chk "security off + empty answer: stays masked" $([ "$(m SECE)" = UNSET ]; echo $?) "$(m SECE)"
runcase 'ep security off; M SECM "$(val ENVPIN_SECURITY)"' 'maybe
'; chk "security off + maybe: stays masked" $([ "$(m SECM)" = UNSET ]; echo $?) ""
len0=$(wc -c < "$ALLOUT")
runcase 'ep security off; M RCY $?; M SECY "$(val ENVPIN_SECURITY)"; M EXPORTED "$(env | grep -c "^ENVPIN_SECURITY=off")"; ep secrets get A_ONLY; ep secrets get H_PCT; ep show --tag a --type secret; ep security on; M SECZ "$(val ENVPIN_SECURITY)"; ep secrets get A_ONLY' 'y
'
head -c "$len0" "$ALLOUT" > "$ALLOUT.tmp"; mv "$ALLOUT.tmp" "$ALLOUT"
chk "security off + y (piped stdin): ENVPIN_SECURITY=off, rc 0, warning" $([ "$(m SECY)" = off ] && [ "$(m RCY)" = 0 ] && printf '%s\n' "$CERR" | grep -q WARNING; echo $?) "sec=$(m SECY) $CERR"
printf '%s\n' "$COUT" | grep -qx 'plain-a' && printf '%s\n' "$COUT" | grep -qxF '%PATH% $env:PATH %~dp0 100% ^ \ \\ \n'; chk "after off: get/show print clear values" $? "$COUT"
chk "security on restores masking" $([ "$(m SECZ)" = UNSET ] && [ "$(printf '%s\n' "$COUT" | tail -1)" = '********' ]; echo $?) "$COUT"
runcase 'ep security off --yes; M SECQ "$(val ENVPIN_SECURITY)"'; chk "--yes skips the prompt" $([ "$(m SECQ)" = off ]; echo $?) "$CERR"
runcase 'M NEWSEC "$(val ENVPIN_SECURITY)"; ep secrets get A_ONLY'; chk "a NEW shell starts masked" $([ "$(m NEWSEC)" = UNSET ] && printf '%s\n' "$COUT" | grep -qx '\*\*\*\*\*\*\*\*'; echo $?) "$COUT"
# 8 pass-through
runcase 'ep show version >/dev/null; M V $?; ep secrets get NOPE_NOPE 2>/dev/null; M NF $?; ep nosuchcmd 2>/dev/null; M BAD $?; M GETOUT "$(ep secrets get LOG_LEVEL)"; M J "$(ep --json show --type secret | python3 -c "import json,sys;print(len(json.load(sys.stdin)))")"'
chk "pass-through: exit codes 0/non-0/non-0, stdout capture, --json piping" $([ "$(m V)" = 0 ] && [ "$(m NF)" != 0 ] && [ "$(m BAD)" != 0 ] && [ "$(m GETOUT)" = debug ] && [ "$(m J)" -gt 0 ]; echo $?) "$(printf '%s\n' "$COUT") $CERR"
runcase 'ep run --tag a --tag b -- sh -c "echo \$H_DASH"; M R1 $?; ep run --tag a --tag b sh -c "echo \$H_DASH"; M R2 $?; ep run --tag a sh -c "exit 7"; M R3 $?; ep run --tag a -- sh -c "exit 4"; M R4 $?; ep run --tag a -- echo -x --y -z; printf "one\ntwo\n" | ep run --tag a -- grep two; M R5 $?'
{ [ "$(m R1)" = 0 ] && [ "$(m R2)" = 0 ] && [ "$(m R3)" = 7 ] && [ "$(m R4)" = 4 ] && [ "$(m R5)" = 0 ] && printf '%s\n' "$COUT" | grep -q '\[REDACTED:H_DASH\]' && printf '%s\n' "$COUT" | grep -qx -- '-x --y -z' && ! printf '%s' "$COUT" | grep -q -- '-rf --force' && printf '%s\n' "$COUT" | grep -qx two; }; chk "run with and without --; exit codes; redaction; child flags; stdin" $? "$COUT | $CERR"
# 9 piped stdin
runcase 'printf "pipe-value-1\n" | ep secrets set QA_PIPE; M RC $?'
v=$(curl -s -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/workspaces/dev/items/QA_PIPE" | python3 -c "import json,sys;print(json.load(sys.stdin)['value'],end='')")
chk "piped stdin: set stores exact value" $([ "$v" = pipe-value-1 ]; echo $?) "stored=$v"
runcase 'printf "y\n" | ep secrets delete QA_PIPE; M RC $?'
code=$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/workspaces/dev/items/QA_PIPE"); chk "piped stdin: y deletes" $([ "$code" = 404 ]; echo $?) "http=$code"
# 10 leak scan
if grep -qE "pwned|expired-value-zzz|it's a|plain-b|pv-tok|pv-ld|touch /tmp" "$ALLOUT"; then chk "no secret value text on any stdout/stderr (outside security-off cases)" 1 "$(grep -oE "pwned|expired-value-zzz|it's a|plain-b|pv-tok|pv-ld|touch /tmp" "$ALLOUT" | sort -u | tr '\n' ,)"; else chk "no secret value text on any stdout/stderr (outside security-off cases)" 0 ""; fi
grep -rlE "pwned|plain-a|pipe-value|pv-tok" "$WORK/home" >/dev/null 2>&1; chk "no history/profile file in isolated HOME contains values" $([ $? -ne 0 ]; echo $?) ""
echo "RESULT $SH: pass=$PASS fail=$FAIL $FAILS"
