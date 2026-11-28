#!/usr/bin/env bash
# QA for `ep run` on Linux. Usage: run_linux.sh /path/to/ep
set -u
E=${1:-/tmp/qa_envpin}
QA=$(mktemp -d /tmp/qa_run.XXXXXX)
export HOME=$QA/home XDG_CONFIG_HOME=$QA/home/.config; mkdir -p $HOME
export ENVPIN_CONFIG=$QA/server.yaml ENVPIN_CLIENT_CONFIG=$QA/client.yaml
export ENVPIN_STORAGE_DATA_DIR=$QA/data ENVPIN_UNLOCK_KEY_FILE=$QA/master.key
PORT=$((20000 + RANDOM % 20000)); export ENVPIN_LISTEN_PORT=$PORT
$E server >$QA/server.out 2>$QA/server.err & SRV=$!
trap 'kill $SRV 2>/dev/null; wait $SRV 2>/dev/null; rm -rf $QA' EXIT
for i in $(seq 50); do curl -fs http://127.0.0.1:$PORT/api/v1/health >/dev/null && break; sleep 0.2; done
export ENVPIN_SERVER=http://127.0.0.1:$PORT
ADM=$(grep -o 'epk_[A-Za-z0-9_-]*' $QA/data/admin-token.txt | head -1)
put() { # key value tags(json) extra(json fragment)
  python3 - "$@" <<PY | curl -fs -X PUT -H "Authorization: Bearer $ADM" -H 'Content-Type: application/json' --data-binary @- http://127.0.0.1:$PORT/api/v1/workspaces/default/items/$1 >/dev/null || echo "PUT $1 failed"
import json,sys
k,v,tags=sys.argv[1:4]; d={"value":v,"tags":json.loads(tags)}
if len(sys.argv)>4: d.update(json.loads(sys.argv[4]))
print(json.dumps(d))
PY
}
V_A='alphaSecretValue111'; V_AB='abSecretValue333'; V_B='bravoSecretValue222'
V_QUOTE=$'he said "hi" & \'yo\' `tick` $HOME %PATH% ; rm -rf \\ \\n'
V_NL=$'line1secret\nline2secret\r\nline3secret'
V_UNI='p?ssw?rd-??-??-?'
V_SHORT=abc
V_BIG=$(python3 -c "import random,string;random.seed(1);print(''.join(random.choice(string.ascii_letters+string.digits+'!@#\$%^&*') for _ in range(100000)))")
put SEC_A "$V_A" '["a"]'; put SEC_B "$V_B" '["b"]'; put SEC_AB "$V_AB" '["a","b"]'
put SEC_NONE untaggedSecretValue444 '[]'; put SEC_QUOTE "$V_QUOTE" '["a"]'; put SEC_NL "$V_NL" '["a"]'
put SEC_UNI "$V_UNI" '["a"]'; put SEC_SHORT "$V_SHORT" '["a"]'; printf %s "$V_BIG" > $QA/big.txt; python3 -c "import json;print(json.dumps({\"value\":open(\"$QA/big.txt\").read(),\"tags\":[\"big\"]}))" | curl -fs -X PUT -H "Authorization: Bearer $ADM" -H "Content-Type: application/json" --data-binary @- http://127.0.0.1:$PORT/api/v1/workspaces/default/items/SEC_BIG >/dev/null || echo PUT BIG failed
put CFG_PLAIN plainConfigValue555 '["a"]' '{"sensitive":false}'
put SEC_EXPIRED expiredSecretValue666 '["a"]' '{"expires_at":"2020-01-01T00:00:00Z"}'
TOK=$(curl -fs -X POST -H "Authorization: Bearer $ADM" -H 'Content-Type: application/json' -d '{"run_only":true,"label":"qa"}' http://127.0.0.1:$PORT/api/v1/tokens | python3 -c 'import json,sys;print(json.load(sys.stdin)["token"])')
export ENVPIN_TOKEN=$TOK
pass=0; fail=0
ok() { if [ "$2" = 1 ]; then pass=$((pass+1)); echo "PASS $1"; else fail=$((fail+1)); echo "FAIL $1"; fi; }
has() { case $2 in *"$1"*) return 0;; *) return 1;; esac; }   # has needle haystack
noleak() { local name=$1 out=$2; shift 2; local bad=0; for v in "$@"; do has "$v" "$out" && bad=1; done; ok "$name no leak" $((1-bad)); }

SH=${SH:-bash}
echo "shell=$SH"
# 1. env of children by tags
out=$($E run --tag a -- env 2>$QA/err1); rc=$?
ok "tag a rc=0" $([ $rc = 0 ] && echo 1 || echo 0)
has 'SEC_A=[REDACTED:SEC_A]' "$out" && has 'SEC_AB=[REDACTED:SEC_AB]' "$out" && ! has 'SEC_B=' "$out" && ! has 'SEC_NONE=' "$out" ; ok "tag a injects a-tagged only" $((! $? ? 1:0))
has 'CFG_PLAIN=plainConfigValue555' "$out"; ok "non-sensitive shown" $((!$? ? 1:0))
has SEC_EXPIRED "$out"; ok "expired not injected" $(( $? ? 1:0 ))
has 'skipped expired secret SEC_EXPIRED' "$(cat $QA/err1)"; ok "expired warning on stderr" $((!$? ? 1:0))
noleak "env tag a" "$out$(cat $QA/err1)" "$V_A" "$V_AB" "$V_NL" "$V_UNI" "$TOK"
out=$($E run --tag a --tag b -- env 2>/dev/null)
has SEC_AB= "$out" && ! has SEC_A= "$out" && ! has SEC_B= "$out"; ok "tags AND" $((!$? ? 1:0))
out=$($E run --tag nonexist -- env 2>/dev/null); has SEC_ "$out"; ok "nonexistent tag -> none" $(( $? ? 1:0 ))
# 2. exit codes
for c in 0 1 42 255; do $E run --tag a -- sh -c "exit $c" 2>/dev/null; ok "exit $c" $([ $? = $c ] && echo 1 || echo 0); done
$E run -- nosuchcmd_zz 2>$QA/e127; rc=$?; ok "not found 127" $([ $rc = 127 ] && echo 1 || echo 0); cat $QA/e127
echo 'x' > $QA/noexec; chmod 644 $QA/noexec; $E run -- $QA/noexec 2>$QA/e126; rc=$?; ok "not executable 126 (rc=$rc)" $([ $rc = 126 ] && echo 1 || echo 0); cat $QA/e126
$E run -- $QA 2>$QA/e126b; rc=$?; ok "directory 126 (rc=$rc)" $([ $rc = 126 ] && echo 1 || echo 0); cat $QA/e126b
$E run --tag a -- sh -c 'kill -9 $$' 2>/dev/null; ok "SIGKILL child -> 137" $([ $? = 137 ] && echo 1 || echo 0)
$E run --tag a -- sh -c 'kill -TERM $$' 2>/dev/null; ok "SIGTERM child -> 143" $([ $? = 143 ] && echo 1 || echo 0)
# usage
# D28: "--" is optional; the command and everything after it go to the child unchanged
out=$($E run --tag a echo hi --tag b -- x 2>/dev/null); rc=$?; ok "no -- : command runs with its own args unchanged (rc=$rc)" $([ $rc = 0 ] && [ "$out" = "hi --tag b -- x" ] && echo 1 || echo 0)
out=$($E run --tag a -- echo hi --tag b -- x 2>/dev/null); ok "with -- : args unchanged" $([ "$out" = "hi --tag b -- x" ] && echo 1 || echo 0)
out=$($E run --tag a -- sh -c "printf %s\\\\n \"\$@\"" sh --watch -x "a b" 2>/dev/null | tr "\n" "|"); ok "child argv with flags/spaces intact ($out)" $([ "$out" = "--watch|-x|a b|" ] && echo 1 || echo 0)
out=$($E run --tag a sh -c "printf %s\\\\n \"\$@\"" sh --watch -x "a b" 2>/dev/null | tr "\n" "|"); ok "no --: child argv with flags/spaces intact ($out)" $([ "$out" = "--watch|-x|a b|" ] && echo 1 || echo 0)
$E run -- --weird-cmd 2>$QA/u0; ok "leading -- then dash-command -> 127 not usage error" $([ $? = 127 ] && echo 1 || echo 0)
$E run --tag a 2>$QA/u2; rc=$?; ok "--tag only: no command given (rc=$rc)" $([ $rc != 0 ] && has "no command given" "$(cat $QA/u2)" && echo 1 || echo 0)
$E run -- 2>$QA/u3; rc=$?; ok "-- only: no command given (rc=$rc)" $([ $rc != 0 ] && has "no command given" "$(cat $QA/u3)" && echo 1 || echo 0)
# 3. hostile / many output ways, stdout + stderr
cat > $QA/dump.py <<'PY'
import os,sys,time
o=sys.stdout.buffer; e=sys.stderr.buffer
for k in ['SEC_A','SEC_AB','SEC_QUOTE','SEC_NL','SEC_UNI','ENVPIN_TOKEN']:
    v=os.environ[k].encode()
    o.write(b'echo '+v+b'\n'); o.flush()
    o.write(b'nonl:'+v); o.flush(); o.write(b'\n'); o.flush()
    e.write(b'err '+v+b'\n'); e.flush()
    for b in b'bytewise '+v+b'\n':
        o.write(bytes([b])); o.flush()
    h=len(v)//2; o.write(v[:h]); o.flush(); time.sleep(0.02); o.write(v[h:]+b'\n'); o.flush()
    # split across stderr writes
    e.write(v[:3]); e.flush(); e.write(v[3:]+b'\n'); e.flush()
    # both streams interleaved halves
    o.write(v[:h]); o.flush(); e.write(b'X'); e.flush(); o.write(v[h:]+b'\n'); o.flush()
PY
$E run --tag a -- python3 $QA/dump.py >$QA/o.txt 2>$QA/e.txt; rc=$?
ok "dump rc" $([ $rc = 0 ] && echo 1 || echo 0)
O=$(cat $QA/o.txt; cat $QA/e.txt)
noleak "dump" "$O" "$V_A" "$V_AB" "$V_QUOTE" "$V_NL" "$V_UNI" "$TOK"
for k in SEC_A SEC_AB SEC_QUOTE SEC_NL SEC_UNI ENVPIN_TOKEN; do has "[REDACTED:$k]" "$O"; ok "marker $k" $((!$? ? 1:0)); done
# shell echo/printf of the variable
$SH -c "$E run --tag a -- sh -c 'echo \"\$SEC_QUOTE\"; printf %s \"\$SEC_UNI\"; echo \"\$SEC_NL\" >&2'" >$QA/o2.txt 2>$QA/e2.txt
O=$(cat $QA/o2.txt $QA/e2.txt); noleak "sh echo/printf" "$O" "$V_QUOTE" "$V_UNI" "$V_NL"
# big
$E run --tag big -- sh -c 'printf %s "$SEC_BIG"; echo; echo "$SEC_BIG" >&2' >$QA/o3.txt 2>$QA/e3.txt; rc=$?
O=$(cat $QA/o3.txt $QA/e3.txt); noleak "1MB" "$O" "$V_BIG"; has '[REDACTED:SEC_BIG]' "$O"; ok "1MB marker rc=$rc" $((!$? && rc==0 ? 1:0))
# short secret (D12): SEC_SHORT=abc injected but not redacted
out=$($E run --tag a -- sh -c 'echo $SEC_SHORT' 2>/dev/null); ok "short value passes through (D12: 'abc')" $([ "$out" = abc ] && echo 1 || echo 0)
# 3b. one oversize secret (768KB) and no tags
head -c 786432 /dev/zero | tr "\0" "H" > $QA/huge.txt; python3 -c "import json;print(json.dumps({\"value\":open(\"$QA/huge.txt\").read(),\"tags\":[\"huge\"]}))" | curl -fs -X PUT -H "Authorization: Bearer $ADM" -H "Content-Type: application/json" --data-binary @- http://127.0.0.1:$PORT/api/v1/workspaces/default/items/SEC_HUGE >/dev/null; echo "huge put rc=$?"
$E run -- true; echo "run with 768KB secret in scope, no tags: rc=$?"
$E run --tag a -- true; echo "run --tag a: rc=$?"
out=$(printf 'hello\nworld\n' | $E run --tag a -- sh -c 'read l; echo "got:$l secret=$SEC_A"; cat' 2>/dev/null); echo "$out" | head -3
has 'got:hello secret=[REDACTED:SEC_A]' "$out" && has world "$out"; ok "stdin passthrough" $((!$? ? 1:0))
# 5. parent env unchanged / shell
before=$(env | sort); $E run --tag a -- true 2>/dev/null; after=$(env | sort); ok "parent env unchanged" $([ "$before" = "$after" ] && echo 1 || echo 0)
[ -z "${SEC_A+x}" ]; ok "SEC_A unset in shell" $((!$? ? 1:0))
# 6. signals
$E run --tag a -- sh -c 'trap "echo child-got-TERM; exit 7" TERM; echo ready; while :; do sleep 0.1; done' >$QA/sig.out 2>&1 & P=$!
sleep 1.5; kill -TERM $P; wait $P; rc=$?; ok "SIGTERM forwarded, child exit 7 (rc=$rc)" $([ $rc = 7 ] && has child-got-TERM "$(cat $QA/sig.out)" && echo 1 || echo 0)
# SIGINT to envpin alone (like a harness): child?
# no controlling terminal (harness-like): kill -INT <envpin pid> must stop the run, child exit 9 propagated
setsid $E run --tag a -- sh -c 'trap "echo child-got-INT; exit 9" INT; echo ready; while :; do sleep 0.1; done' >$QA/sigi.out 2>&1 </dev/null & P=$!
sleep 1.5; kill -INT $P; wait $P; rc=$?; ok "no-tty: SIGINT to envpin pid -> child exit 9 (rc=$rc)" $([ $rc = 9 ] && echo 1 || echo 0)
true
cat $QA/sigi.out
# process-group SIGINT (like a terminal Ctrl-C)
setsid $E run --tag a -- sh -c 'trap "echo child-got-INT; exit 9" INT; echo ready; while :; do sleep 0.1; done' >$QA/sigg.out 2>&1 & P=$!
sleep 1.5; kill -INT -- -$P; wait $P; rc=$?; ok "group SIGINT -> child exit 9 propagated (rc=$rc)" $([ $rc = 9 ] && echo 1 || echo 0)
# 7. server log / db
grep -c . $QA/server.out >/dev/null
all="$(cat $QA/server.out $QA/server.err 2>/dev/null)"
noleak "server logs" "$all" "$V_A" "$V_AB" "$V_NL" "$V_UNI"
bad=0; for v in "$V_A" "$V_AB" "$V_B" untaggedSecretValue444 expiredSecretValue666 plainConfigValue555; do grep -aqF -- "$v" $QA/data/* 2>/dev/null && bad=1; done
ok "no secret value in data dir files" $((1-bad))
bad=0; grep -aqF -- "$TOK" $QA/data/* 2>/dev/null && bad=1; ok "token not stored in clear" $((1-bad))
echo "pass=$pass fail=$fail"
