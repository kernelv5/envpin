#!/usr/bin/env bash
# QA T10 round 2 (Linux): ESC handling pipe vs TTY (script(1)), exact bytes, copy generation marker with a fake xclip.
# Usage: bash qa_t10_linux2.sh /tmp/qa10r2-envpin [port]
EXE=${1:?exe}; PORT=${2:-17820}
T=$(mktemp -d /tmp/qa10lin2.XXXXXX); export HOME=$T/home; mkdir -p $HOME
export ENVPIN_CONFIG=$T/server.yaml ENVPIN_CLIENT_CONFIG=$T/client.yaml ENVPIN_LISTEN_PORT=$PORT
unset XDG_CACHE_HOME
fail=0
chk() { if [ "$2" = 0 ]; then echo "PASS $1"; else echo "FAIL $1 $3"; fail=$((fail+1)); fi; }
"$EXE" server >$T/s.out 2>$T/s.err &
SP=$!
trap 'kill $SP 2>/dev/null; pkill -f "$EXE __clipboard-clear" 2>/dev/null; rm -rf $T' EXIT
sleep 3
D=$(dirname $(find $HOME -name admin-token.txt | head -1)); TOK=$(grep -o 'epk_[A-Za-z0-9_-]*' $D/admin-token.txt | head -1)
unset ENVPIN_LISTEN_PORT
"$EXE" configure --host 127.0.0.1 --port $PORT --yes >/dev/null; echo "$TOK" | "$EXE" login >/dev/null
ESC=$'\e'
"$EXE" secrets set H_ESC "${ESC}[2Jabcdefghijklmn" >/dev/null
"$EXE" secrets set H_ESC2 "plainprefix-${ESC}[31mred${ESC}[0m-tail-tail" >/dev/null
"$EXE" secrets set H_PLAIN "visible${ESC}[31mRED${ESC}[0m${ESC}[2Jend" --plain >/dev/null
# pipe mode
for sec in "" off; do
  ENVPIN_SECURITY=$sec "$EXE" show | grep -q "$ESC"; [ $? = 1 ]; chk "show sec=$sec no raw ESC" $?
  ENVPIN_SECURITY=$sec "$EXE" secrets history H_ESC | grep -q "$ESC"; [ $? = 1 ]; chk "history sec=$sec no raw ESC" $?
done
"$EXE" secrets get H_ESC | grep -q "$ESC"; [ $? = 1 ]; chk "get masked piped: no raw ESC" $?
"$EXE" secrets get H_ESC | grep -q '\\x1b\[2J'; chk "get masked piped: visible \\x1b" $?
[ "$(ENVPIN_SECURITY=off "$EXE" secrets get H_ESC2)" = "plainprefix-${ESC}[31mred${ESC}[0m-tail-tail" ]; chk "\$(get) security off: exact bytes incl ESC" $?
ENVPIN_SECURITY=off "$EXE" secrets get H_ESC2 | od -c | head -3
[ "$("$EXE" secrets get H_PLAIN)" = "visible${ESC}[31mRED${ESC}[0m${ESC}[2Jend" ]; chk "\$(get) plain item: exact bytes" $?
[ "$(ENVPIN_SECURITY=off "$EXE" secrets get H_ESC --json | python3 -c 'import sys,json;print(json.load(sys.stdin)["value"],end="")')" = "${ESC}[2Jabcdefghijklmn" ]; chk "get --json exact" $?
ENVPIN_SECURITY=off "$EXE" secrets get H_ESC2 > $T/f.out; [ "$(cat $T/f.out)" = "plainprefix-${ESC}[31mred${ESC}[0m-tail-tail" ]; chk "redirect to file: exact bytes" $?
# TTY mode via script(1)
tty() { script -qec "$1" /dev/null; }
out=$(ENVPIN_SECURITY=off tty "$EXE secrets get H_ESC2" | tr -d '\r'); echo "TTY get off: $out" | od -c | head -2
printf '%s' "$out" | grep -q "$ESC"; [ $? = 1 ]; chk "TTY get security off: no raw ESC" $?
printf '%s' "$out" | grep -q 'plainprefix-\\x1b\[31mred\\x1b\[0m-tail-tail'; chk "TTY get security off: sanitized text" $?
out=$(tty "$EXE secrets get H_PLAIN" | tr -d '\r'); printf '%s' "$out" | grep -q "$ESC"; [ $? = 1 ]; chk "TTY get plain: no raw ESC" $?
printf '%s' "$out" | grep -q 'visible\\x1b\[31mRED'; chk "TTY get plain: sanitized text" $?
out=$(tty "$EXE secrets get H_ESC" | tr -d '\r'); printf '%s' "$out" | grep -q "$ESC"; [ $? = 1 ]; chk "TTY get masked: no raw ESC" $?
out=$(ENVPIN_SECURITY=off tty "$EXE show" | tr -d '\r'); printf '%s' "$out" | grep -q "$ESC"; [ $? = 1 ]; chk "TTY show off: no raw ESC" $?
out=$(ENVPIN_SECURITY=off tty "$EXE secrets history H_ESC2" | tr -d '\r'); printf '%s' "$out" | grep -q "$ESC"; [ $? = 1 ]; chk "TTY history off: no raw ESC" $?
# fake clipboard (xclip)
mkdir -p $T/bin; cat > $T/bin/xclip <<EOF
#!/bin/sh
case "\$*" in
  *-in*) cat > $T/clip ;;
  *-out*) cat $T/clip 2>/dev/null ;;
esac
EOF
chmod +x $T/bin/xclip; export PATH=$T/bin:$PATH DISPLAY=:99
echo "clipboard_clear: 6s" >> $ENVPIN_CLIENT_CONFIG
"$EXE" secrets set CLIPK "CLIPSECRET-linux-value-12345" >/dev/null
M=$HOME/.cache/envpin/clipboard-gen
[ ! -e $M ]; chk "no marker before copy" $?
"$EXE" copy CLIPK >$T/o 2>&1; chk "copy (fake xclip)" $? "$(cat $T/o)"; cat $T/o
[ "$(cat $T/clip)" = "CLIPSECRET-linux-value-12345" ]; chk "clipboard holds value" $?
[ -f $M ]; chk "marker in ~/.cache/envpin/clipboard-gen" $?
[ "$(stat -c %a $M)" = 600 ]; chk "marker mode 0600" $? "$(stat -c %a $M)"
[ "$(stat -c %a $(dirname $M))" = 700 ]; chk "marker dir mode 0700 (info)" $? "$(stat -c %a $(dirname $M))"
grep -qE '^[0-9a-f]{32}$' $M; chk "marker is a nonce" $?
! grep -q 'CLIPSECRET' $M; chk "marker has no value" $?
ps -eo args | grep '[_]_clipboard-clear' | head -2
! ps -eo args | grep '[_]_clipboard-clear' | grep -q CLIPSECRET; chk "helper argv has no value" $?
M1=$(cat $M); sleep 3
"$EXE" copy CLIPK >/dev/null 2>&1; M2=$(cat $M); [ "$M1" != "$M2" ]; chk "second copy rotates nonce" $?
sleep 4   # t=7 after first copy: first helper (6s) has fired; second copy is only 4s old
[ "$(cat $T/clip)" = "CLIPSECRET-linux-value-12345" ]; chk "second copy not cleared by first helper" $? "clip=[$(cat $T/clip)]"
sleep 4   # 8s after second copy: its helper (6s) cleared it
[ -z "$(cat $T/clip)" ]; chk "second copy cleared after its own 6s" $? "clip=[$(cat $T/clip)]"
echo "foreign" > $T/clip; "$EXE" copy CLIPK >/dev/null 2>&1; sleep 1; echo "user-copied" > $T/clip; sleep 7
[ "$(cat $T/clip)" = "user-copied" ]; chk "foreign clipboard content not cleared" $?
echo "fail=$fail"
