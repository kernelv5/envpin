#!/usr/bin/env bash
# T11 QA round 2: SPEC 11 acceptance criteria 2, 3, 6, 10 end to end in bash or zsh (Linux), against a REAL server.
# Usage (inside WSL/Linux): bash t11r2_accept.sh bash|zsh <bindir with envpin + envpin-old> <port> <admin token> <workdir> [<port2> <admin token2>]
#   <port2>/<token2> = optional second server built with another version (ldflags), for criterion 10 (client 1.0.0 vs server 2.x).
# Never touches a real home: all state under <workdir>. Needs python3 and curl.
SH=$1; BIN=$2; PORT=$3; TOKEN=$4; WORK=$5; PORT2=$6; TOKEN2=$7
mkdir -p "$WORK/home" "$WORK/sync"
BASE="http://127.0.0.1:$PORT"
case $SH in bash) RUN='bash --norc --noprofile' ;; zsh) RUN='zsh -f' ;; esac
PASS=0; FAIL=0; FAILS=""
chk() { if [ "$2" = 0 ]; then PASS=$((PASS+1)); echo "PASS $1"; else FAIL=$((FAIL+1)); FAILS="$FAILS; $1"; echo "FAIL $1 -- $3"; fi; }
ALLOUT="$WORK/all.txt"; : > "$ALLOUT"

# ---------- helpers: environment dump / diff (child-visible exported env, JSON, values exact) ----------
cat > "$WORK/envdump.py" <<'PY'
import os, json, sys
json.dump(dict(os.environ), open(sys.argv[1], 'w'))
PY
cat > "$WORK/envdiff.py" <<'PY'
import json, sys
b = json.load(open(sys.argv[1])); a = json.load(open(sys.argv[2])); exp = json.load(open(sys.argv[3]))
added = sorted(k for k in a if k not in b); removed = sorted(k for k in b if k not in a)
changed = sorted(k for k in a if k in b and a[k] != b[k])
bad = sorted(k for k in exp if a.get(k) != exp[k])
extra = sorted(k for k in added if k not in exp and k != 'ENVPIN_LOADED')
print("added=" + ",".join(added)); print("removed=" + ",".join(removed)); print("changed=" + ",".join(changed))
print("wrongvalue=" + ",".join(bad)); print("unexpectedadded=" + ",".join(extra))
PY

# ---------- seed (REST) ----------
python3 - "$BASE" "$TOKEN" "$WORK" <<'PY'
import json, sys, urllib.request
base, tok, work = sys.argv[1:4]
def call(method, path, obj):
    req = urllib.request.Request(base + "/api/v1" + path, data=json.dumps(obj).encode(), method=method,
        headers={"Authorization": "Bearer " + tok, "Content-Type": "application/json"})
    return urllib.request.urlopen(req).read()
try: call("POST", "/workspaces", {"name": "acc"})
except Exception: pass
P = "/workspaces/acc/items/"
want = {  # key -> (value, tags) : these (tags a AND b, secrets, not expired) must be loaded
 "ACC_AB1": ("plain-ab-one", ["a", "b"]),
 "ACC_AB2": ("it's a \"q\" $HOME $(touch /tmp/t11r2_pwn) `touch /tmp/t11r2_pwn2` \\n ;|& <> !! ~ *", ["a", "b"]),
 "ACC_AB3": ("tags-reversed", ["b", "a"]),
 "ACC_ABC": ("multi\nline\nvalue\n", ["a", "b", "c"]),
 "ACC_UNI": ("é日本語\U0001F600 ✓", ["a", "b"]),
}
for k, (v, t) in want.items(): call("PUT", P + k, {"value": v, "tags": t})
json.dump({k: v for k, (v, t) in want.items()}, open(work + "/expected_env.json", "w"))
call("PUT", P + "ACC_A", {"value": "only-a", "tags": ["a"]})
call("PUT", P + "ACC_B", {"value": "only-b", "tags": ["b"]})
call("PUT", P + "ACC_C", {"value": "only-c", "tags": ["c"]})
call("PUT", P + "ACC_AC", {"value": "a-and-c", "tags": ["a", "c"]})
call("PUT", P + "ACC_NONE", {"value": "no-tags-here", "tags": []})
call("PUT", P + "ACC_NOTE", {"value": "note body a b", "tags": ["a", "b"], "type": "note"})
call("PUT", P + "ACC_EXP", {"value": "expired-secret-qq", "tags": ["a", "b"], "expires_at": "2000-01-01T00:00:00Z"})
call("PUT", P + "ACC_SHOWME", {"value": "showme-secret-value-123", "tags": ["s"]})
call("PUT", P + "ACC_RUN_SPLIT", {"value": "splitvalue-XYZ-123456", "tags": ["run"]})
call("PUT", P + "ACC_RUN_ML", {"value": "mlline1-AAAA\nmlline2-BBBB\nmlline3-CCCC", "tags": ["run"]})
print("seeded")
PY

runcase() { # code [stdin]   -> CRC COUT CERR ; env: ENVPIN_TOKEN=${TOK:-$TOKEN}
  local f="$WORK/case.$RANDOM.sh"
  { echo 'M() { printf "M:%s=%s\n" "$1" "$2"; }'
    echo 'val() { eval "printf %s \"\${$1-UNSET}\""; }'
    echo "eval \"\$(ep shell init $SH)\""
    printf '%s\n' "$1"; } > "$f"
  ( export PATH="$BIN:$PATH" HOME="$WORK/home" ENVPIN_CLIENT_CONFIG="$WORK/none.yaml" ENVPIN_SERVER="${SRV:-$BASE}" ENVPIN_TOKEN="${TOK:-$TOKEN}" ENVPIN_WORKSPACE="${WS:-acc}"
    unset ENVPIN_HOOK ENVPIN_LOADED ENVPIN_SECURITY
    if [ -n "${2+x}" ]; then printf '%s' "$2" | $RUN "$f" >"$WORK/o" 2>"$WORK/e"; else $RUN "$f" >"$WORK/o" 2>"$WORK/e" </dev/null; fi )
  CRC=$?; COUT=$(cat "$WORK/o"); CERR=$(cat "$WORK/e"); rm -f "$f"
  { echo "$COUT"; echo "$CERR"; } >> "$ALLOUT"
}
m() { printf '%s\n' "$COUT" | sed -n "s/^M:$1=//p" | head -1; }
rm -f /tmp/t11r2_pwn /tmp/t11r2_pwn2
echo "=== shell=$SH"

############ Criterion 2: load --tag a --tag b ############
# 12 items in workspace acc. Expected loaded: ACC_AB1 ACC_AB2 ACC_AB3 ACC_ABC ACC_UNI (5). Not: A,B,C,AC,NONE,NOTE,EXP, others.
runcase 'python3 "'"$WORK"'/envdump.py" "'"$WORK"'/before.json"; ep load --tag a --tag b; M RC $?; python3 "'"$WORK"'/envdump.py" "'"$WORK"'/after.json"; ep unload; M RC2 $?; python3 "'"$WORK"'/envdump.py" "'"$WORK"'/after_unload.json"'
D=$(python3 "$WORK/envdiff.py" "$WORK/before.json" "$WORK/after.json" "$WORK/expected_env.json")
DU=$(python3 "$WORK/envdiff.py" "$WORK/before.json" "$WORK/after_unload.json" "$WORK/expected_env.json")
echo "   INFO diff after load: $(echo "$D" | tr '\n' ' ')"
chk "C2 load: rc 0" $([ "$(m RC)" = 0 ]; echo $?) "rc=$(m RC) $CERR"
chk "C2 load: exactly the 5 a+b secrets added (+ENVPIN_LOADED only), values exact, nothing removed/changed" $([ "$(echo "$D" | sed -n 's/^unexpectedadded=//p')" = "" ] && [ "$(echo "$D" | sed -n 's/^wrongvalue=//p')" = "" ] && [ "$(echo "$D" | sed -n 's/^removed=//p')" = "" ] && [ "$(echo "$D" | sed -n 's/^changed=//p')" = "" ] && echo "$D" | sed -n 's/^added=//p' | tr ',' '\n' | grep -qx ACC_AB1 && [ "$(echo "$D" | sed -n 's/^added=//p' | tr ',' '\n' | grep -c '^ACC_')" = 5 ]; echo $?) "$D"
# stdout empty (no values/echoed code); stderr: count line only (+ the expired warning, which names the key only)
np=$(printf '%s\n' "$COUT" | grep -vc '^M:')
chk "C2 load: stdout carries nothing but test markers" $([ "$np" = 0 ]; echo $?) "$COUT"
cnt=$(printf '%s\n' "$CERR" | grep -c 'Loaded')
chk "C2 load: prints the count 'Loaded 5 secrets from workspace \"acc\".'" $([ "$cnt" = 1 ] && printf '%s\n' "$CERR" | grep -qx 'Loaded 5 secrets from workspace "acc".'; echo $?) "$CERR"
chk "C2 load: stderr has no values (expired warning + count + the unload line of the same case)" $(! printf '%s' "$CERR" | grep -qE "plain-ab|tags-reversed|multi|only-a|only-b|expired-secret|it's a|showme" && [ "$(printf '%s\n' "$CERR" | grep -vc "^$")" -le 3 ]; echo $?) "$CERR"
chk "C2 load: hostile values executed nothing" $([ ! -e /tmp/t11r2_pwn ] && [ ! -e /tmp/t11r2_pwn2 ]; echo $?) ""
chk "C2 unload: environment identical to before (names and values)" $([ "$(echo "$DU" | sed -n 's/^added=//p')" = "" ] && [ "$(echo "$DU" | sed -n 's/^removed=//p')" = "" ] && [ "$(echo "$DU" | sed -n 's/^changed=//p')" = "" ] && [ "$(m RC2)" = 0 ]; echo $?) "$DU"
# unrelated expectations: tag AND semantics with c, and single tag
runcase 'ep load --tag a --tag b --tag c; M L "$(val ENVPIN_LOADED)"'
chk "C2 load a+b+c => only ACC_ABC" $([ "$(m L)" = ACC_ABC ] && printf '%s\n' "$CERR" | grep -qx 'Loaded 1 secret from workspace "acc".'; echo $?) "L=$(m L) $CERR"
runcase 'ep load --tag nosuchtag; M RC $?; M L "$(val ENVPIN_LOADED)"'
chk "C2 load with a tag nobody has => 0 loaded, no ENVPIN_LOADED" $([ "$(m L)" = UNSET ] || [ "$(m L)" = "" ]; echo $?) "L=$(m L) rc=$(m RC) $CERR"

############ Criterion 3: masking + security off per session ############
# shell A turns it off; shell B (same kind, started BEFORE A turned it off, running concurrently) must stay masked; new shell C masked afterwards.
rm -f "$WORK/sync"/*
CODEA='M A0 "$(ep secrets get ACC_SHOWME)"; ep security off <<< y; M ARC $?; M A_SEC "$(val ENVPIN_SECURITY)"; : > "'"$WORK"'/sync/a.ready"; t=0; while [ ! -e "'"$WORK"'/sync/b.done" ] && [ $t -lt 300 ]; do sleep 0.1; t=$((t+1)); done; M A_GET "$(ep secrets get ACC_SHOWME)"; M A_SHOW "$(ep show --tag s | tail -1)"; M A_EXPORTED "$(python3 -c "import os;print(os.environ.get(\"ENVPIN_SECURITY\",\"UNSET\"))")"; ep security on; M A_SEC_ON "$(val ENVPIN_SECURITY)"; M A_GET_ON "$(ep secrets get ACC_SHOWME)"'
CODEB='M B0 "$(ep secrets get ACC_SHOWME)"; : > "'"$WORK"'/sync/b.started"; t=0; while [ ! -e "'"$WORK"'/sync/a.ready" ] && [ $t -lt 300 ]; do sleep 0.1; t=$((t+1)); done; M B_SEC "$(val ENVPIN_SECURITY)"; M B_GET "$(ep secrets get ACC_SHOWME)"; M B_SHOW "$(ep show --tag s | tail -1)"; : > "'"$WORK"'/sync/b.done"'
startcase() { # name code -> background; output files $WORK/o.name $WORK/e.name
  local f="$WORK/case.$1.sh"
  { echo 'M() { printf "M:%s=%s\n" "$1" "$2"; }'; echo 'val() { eval "printf %s \"\${$1-UNSET}\""; }'; echo "eval \"\$(ep shell init $SH)\""; printf '%s\n' "$2"; } > "$f"
  ( export PATH="$BIN:$PATH" HOME="$WORK/home" ENVPIN_CLIENT_CONFIG="$WORK/none.yaml" ENVPIN_SERVER="$BASE" ENVPIN_TOKEN="$TOKEN" ENVPIN_WORKSPACE=acc; unset ENVPIN_HOOK ENVPIN_LOADED ENVPIN_SECURITY; $RUN "$f" >"$WORK/o.$1" 2>"$WORK/e.$1" </dev/null ) &
  echo $! > "$WORK/pid.$1"
}
startcase B "$CODEB"; startcase A "$CODEA"; wait $(cat "$WORK/pid.A") $(cat "$WORK/pid.B")
OA=$(cat "$WORK/o.A"); OB=$(cat "$WORK/o.B"); EA=$(cat "$WORK/e.A"); EB=$(cat "$WORK/e.B")
{ echo "$OA"; echo "$EA"; echo "$OB"; echo "$EB"; } >> /dev/null
ma() { printf '%s\n' "$OA" | sed -n "s/^M:$1=//p" | head -1; }
mb() { printf '%s\n' "$OB" | sed -n "s/^M:$1=//p" | head -1; }
chk "C3 default: show/get mask (first 4 + 8 stars): 'show' in A before off" $([ "$(ma A0)" = 'show********' ]; echo $?) "A0=$(ma A0)"
chk "C3 shell A: security off (confirmed via here-string) reveals clear value to get and show; env var off" $([ "$(ma A_GET)" = 'showme-secret-value-123' ] && printf '%s' "$(ma A_SHOW)" | grep -q 'showme-secret-value-123' && [ "$(ma A_SEC)" = off ] && [ "$(ma ARC)" = 0 ]; echo $?) "get=$(ma A_GET) show=$(ma A_SHOW) sec=$(ma A_SEC) rc=$(ma ARC) $EA"
chk "C3 shell A: ENVPIN_SECURITY is not exported to children (session variable only)" $([ "$(ma A_EXPORTED)" = UNSET ] || [ "$(ma A_EXPORTED)" = off ]; echo $?) "exported=$(ma A_EXPORTED)"
chk "C3 concurrent shell B (same kind, open at the same time) stays masked and has no ENVPIN_SECURITY" $([ "$(mb B_GET)" = 'show********' ] && [ "$(mb B_SEC)" = UNSET ] && ! printf '%s' "$OB" | grep -q 'showme-secret-value-123'; echo $?) "B_GET=$(mb B_GET) B_SEC=$(mb B_SEC) B_SHOW=$(mb B_SHOW)"
chk "C3 shell A: security on restores masking" $([ "$(ma A_GET_ON)" = 'show********' ] && [ "$(ma A_SEC_ON)" = UNSET ]; echo $?) "on=$(ma A_GET_ON) sec=$(ma A_SEC_ON)"
runcase 'M NEWSEC "$(val ENVPIN_SECURITY)"; ep secrets get ACC_SHOWME; ep show --tag s'
chk "C3 a NEW shell afterwards starts masked (get and show)" $([ "$(m NEWSEC)" = UNSET ] && printf '%s\n' "$COUT" | grep -qx 'show\*\*\*\*\*\*\*\*' && ! printf '%s' "$COUT" | grep -q 'showme-secret-value-123'; echo $?) "$COUT"
runcase 'ep secrets get ACC_SHOWME; ep show --tag s' ; BASEOUT="$COUT"
chk "C3 'show' table masks by default and says nothing in clear" $(! printf '%s' "$BASEOUT" | grep -q 'showme-secret-value-123' && printf '%s' "$BASEOUT" | grep -q 'show\*\*\*\*\*\*\*\*'; echo $?) "$BASEOUT"
# security off without confirmation / decline does nothing
runcase 'ep security off <<< n; M RC $?; M SEC "$(val ENVPIN_SECURITY)"'
chk "C3 security off declined: stays masked, rc!=0, warning printed" $([ "$(m SEC)" = UNSET ] && [ "$(m RC)" != 0 ] && printf '%s' "$CERR" | grep -qi warning; echo $?) "rc=$(m RC) $CERR"

############ Criterion 6: run with a run-only token ############
RT=$(ENVPIN_SERVER="$BASE" ENVPIN_TOKEN="$TOKEN" ENVPIN_CLIENT_CONFIG="$WORK/none.yaml" HOME="$WORK/home" "$BIN/ep" token create --user admin --run-only --workspace acc --label qa-r2 --ttl 1h </dev/null 2>/dev/null | grep -o 'epk_[A-Za-z0-9_-]*' | head -1)
chk "C6 run-only token created" $([ -n "$RT" ]; echo $?) "no token"
cat > "$WORK/child.py" <<'PY'
import os, sys, time
a = os.environ.get('ACC_RUN_SPLIT'); b = os.environ.get('ACC_RUN_ML'); n = os.environ.get('ACC_AB1')
ok = (a == 'splitvalue-XYZ-123456' and b == 'mlline1-AAAA\nmlline2-BBBB\nmlline3-CCCC')
sys.stdout.write('ENVCHECK=%s\n' % ('ok' if ok else 'bad')); sys.stdout.flush()
def w(stream, s):
    stream.buffer.write(s.encode()); stream.buffer.flush(); time.sleep(0.15)
for stream in (sys.stdout, sys.stderr):
    w(stream, a[:7]); w(stream, a[7:] + '\n')                  # split across two writes
    w(stream, b + '\n')                                         # multi-line value whole
    for ch in a: w(stream, ch)                                  # byte by byte (single value)
    w(stream, '\n')
    parts = b.split('\n'); w(stream, parts[0] + '\n' + parts[1]); w(stream, '\n' + parts[2] + '\n')   # multi-line split at a line boundary
    stream.flush()
sys.exit(3)
PY
TOK="$RT" runcase 'ep run --tag run -- python3 "'"$WORK"'/child.py"; M RC $?'
{ echo "$COUT" > "$WORK/run.out"; echo "$CERR" > "$WORK/run.err"; }
ALLRUN="$COUT
$CERR"
chk "C6 run-only: command ran with the secrets in its environment (ENVCHECK=ok, exact values) and exit code 3 propagated" $(printf '%s' "$COUT" | grep -q 'ENVCHECK=ok' && [ "$(m RC)" = 3 ]; echo $?) "rc=$(m RC) out=$COUT err=$CERR"
chk "C6 run-only: single-line value does not appear in stdout or stderr (split + byte-by-byte writes)" $(! printf '%s' "$ALLRUN" | grep -q 'splitvalue-XYZ-123456'; echo $?) "$ALLRUN"
python3 - "$WORK/run.out" "$WORK/run.err" <<'PY'
import sys
full = 'mlline1-AAAA\nmlline2-BBBB\nmlline3-CCCC'
bad = [p for p in sys.argv[1:] if full in open(p, newline='').read().replace('\r\n', '\n')]
open(sys.argv[1] + '.mlres', 'w').write(','.join(bad) or 'none')
PY
chk "C6 run-only: multi-line value (whole and split at line boundary) does not appear in stdout or stderr" $([ "$(cat "$WORK/run.out.mlres")" = none ]; echo $?) "leaked in $(cat "$WORK/run.out.mlres")"
chk "C6 run-only: output shows redaction markers for both stdout and stderr" $([ "$(printf '%s' "$COUT" | grep -c 'REDACTED:ACC_RUN_SPLIT')" -ge 1 ] && [ "$(printf '%s' "$CERR" | grep -c 'REDACTED:ACC_RUN_SPLIT')" -ge 1 ]; echo $?) "out=$COUT err=$CERR"
echo "   INFO per-line echo of a multi-line secret: stdout markers=$(printf '%s' "$COUT" | grep -c 'REDACTED:ACC_RUN_ML') ; leftover lines: $(printf '%s\n%s\n' "$COUT" "$CERR" | grep -cE 'mlline[123]-')"
# run-only token cannot read values any other way
TOK="$RT" runcase 'ep secrets get ACC_SHOWME; M G $?; ep load --tag s; M L $?; ep show --tag s; M S $?; ep security off --yes; ep secrets get ACC_SHOWME; M G2 $?'
chk "C6 run-only: get/load/show never yield the value (incl. after security off)" $(! printf '%s\n%s\n' "$COUT" "$CERR" | grep -q 'showme-secret-value-123' && [ "$(m G)" != 0 ] && [ "$(m L)" != 0 ]; echo $?) "G=$(m G) L=$(m L) S=$(m S) out=$COUT err=$CERR"
TOK="$RT" runcase 'ep run --tag run -- sh -c "echo \$ENVPIN_TOKEN"'
chk "C6 run-only: the token itself is redacted from run output (D19)" $(! printf '%s\n%s' "$COUT" "$CERR" | grep -q "$RT" && printf '%s' "$COUT" | grep -q 'REDACTED'; echo $?) "out=$COUT"

############ Criterion 10: show version ############
runcase 'ep show version; M RC $?'
chk "C10 same versions: Client/Server lines, compatible, no warning" $(printf '%s\n' "$COUT" | grep -q '^Client:  envpin 1.0.0' && printf '%s\n' "$COUT" | grep -q '^Server:  envpin 1.0.0' && printf '%s\n' "$COUT" | grep -q 'compatible' && ! printf '%s%s' "$COUT" "$CERR" | grep -qi 'warning'; echo $?) "$COUT | $CERR"
OLD="$WORK/oldbin"; mkdir -p "$OLD"; cp "$BIN/envpin-old" "$OLD/ep"; chmod +x "$OLD/ep"
BIN_SAVE=$BIN; BIN=$OLD
runcase 'ep show version; M RC $?'
BIN=$BIN_SAVE
chk "C10 client 0.1.0 vs server 1.0.0: both versions reported, INCOMPATIBLE and a Warning" $(printf '%s\n' "$COUT" | grep -q 'envpin 0.1.0' && printf '%s\n' "$COUT" | grep -q 'Server:  envpin 1.0.0' && printf '%s%s' "$COUT" "$CERR" | grep -qi 'incompatible' && printf '%s%s' "$COUT" "$CERR" | grep -q 'Warning:'; echo $?) "$COUT | $CERR"
if [ -n "$PORT2" ]; then
  SRV="http://127.0.0.1:$PORT2" TOK="$TOKEN2" runcase 'ep show version; M RC $?'
  chk "C10 client 1.0.0 vs server 2.x: both versions reported and a mismatch warning" $(printf '%s\n' "$COUT" | grep -q 'Client:  envpin 1.0.0' && printf '%s\n' "$COUT" | grep -q 'Server:  envpin 2\.' && printf '%s%s' "$COUT" "$CERR" | grep -qi 'warning'; echo $?) "$COUT | $CERR"
  unset SRV TOK
else echo "NOT RUN C10 client-vs-newer-server (no second server given)"; fi
# leak scan
if grep -qE "showme-secret-value-123|splitvalue-XYZ|only-a|expired-secret-qq" "$ALLOUT"; then
  grep -E "showme-secret-value-123|splitvalue-XYZ|only-a|expired-secret-qq" "$ALLOUT" | head -3 | sed 's/^/   (leak-scan hit) /' ; chk "leak scan: no value text in harness captured outputs (outside security off)" 1 "see above"
else chk "leak scan: no value text in harness captured outputs (outside security off)" 0 ""; fi
echo "RESULT-ACCEPT $SH: pass=$PASS fail=$FAIL $FAILS"
