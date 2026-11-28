#!/usr/bin/env bash
# QA T10 Linux smoke. Usage: bash qa_t10_linux.sh /tmp/envpin-linux [port]
EXE=${1:?exe}; PORT=${2:-17790}
T=$(mktemp -d /tmp/qa10lin.XXXXXX); export HOME=$T/home; mkdir -p $HOME
export ENVPIN_CONFIG=$T/server.yaml ENVPIN_CLIENT_CONFIG=$T/client.yaml ENVPIN_LISTEN_PORT=$PORT
fail=0
chk() { if [ "$2" = 0 ]; then echo "PASS $1"; else echo "FAIL $1 $3"; fail=$((fail+1)); fi; }
t() { local n=$1; shift; if "$@"; then chk "$n" 0; else chk "$n" 1; fi; }
"$EXE" server >$T/s.out 2>$T/s.err &
SP=$!
trap 'kill $SP 2>/dev/null; rm -rf $T' EXIT
sleep 3
D=$(ls -d $HOME/.local/share/envpin/data $HOME/.envpin/data 2>/dev/null | head -1); [ -z "$D" ] && D=$(dirname $(find $HOME -name admin-token.txt | head -1))
TOK=$(grep -o 'epk_[A-Za-z0-9_-]*' $D/admin-token.txt | head -1)
unset ENVPIN_LISTEN_PORT
"$EXE" configure --host 127.0.0.1 --port $PORT --yes >/dev/null
echo "$TOK" | "$EXE" login >/dev/null; chk "login" $?
"$EXE" secrets set DB_PASSWORD 's3cretpassword12' --tag backend --tag postgres --desc "Main DB" >$T/o 2>&1; chk "set" $? "$(cat $T/o)"
[ "$("$EXE" secrets get DB_PASSWORD)" = 's3cr********' ]; chk "get masked" $?
"$EXE" secrets set K11 abcdefghijk >/dev/null; [ "$("$EXE" secrets get K11)" = '********' ]; chk "11 chars fully masked" $?
"$EXE" secrets set K12 abcdefghijkl >/dev/null; [ "$("$EXE" secrets get K12)" = 'abcd********' ]; chk "12 chars masked prefix" $?
"$EXE" secrets set LOG_LEVEL debug --plain >/dev/null; [ "$("$EXE" secrets get LOG_LEVEL)" = 'debug' ]; chk "plain clear" $?
[ "$(ENVPIN_SECURITY=off "$EXE" secrets get DB_PASSWORD)" = 's3cretpassword12' ]; chk "security off clear" $?
"$EXE" show > $T/show; cat $T/show; grep -q 's3cretpassword12' $T/show; [ $? = 1 ]; chk "show no clear" $?
"$EXE" show --tag backend --tag postgres | grep -q DB_PASSWORD; chk "show tags AND" $?
"$EXE" show --search 's3cretpassword12' | grep -q 'No items'; chk "search never matches value" $?
"$EXE" secrets set EXPD v1234567890123 --expires 2020-01-01 2>/dev/null; "$EXE" show | grep -q 'EXPD.*2020-01-01 (expired)'; chk "expired flag" $?
printf 'hidden-prompt-val-123\n' | "$EXE" secrets set PIPED 2>/dev/null; [ "$(ENVPIN_SECURITY=off "$EXE" secrets get PIPED)" = 'hidden-prompt-val-123' ]; chk "prompt via stdin" $?
"$EXE" secrets set DB_PASSWORD 'newerpassword123' >/dev/null; "$EXE" secrets history DB_PASSWORD | tee $T/h; [ "$(grep -cE '^[0-9]+ ' $T/h)" = 2 ]; chk "history 2" $?
"$EXE" secrets rollback DB_PASSWORD --version 1 | grep -q 'now version 3'; chk "rollback -> v3" $?
[ "$(ENVPIN_SECURITY=off "$EXE" secrets get DB_PASSWORD)" = 's3cretpassword12' ]; chk "rollback value" $?
printf 'n\n' | "$EXE" secrets delete K11 >/dev/null 2>&1; "$EXE" secrets get K11 >/dev/null 2>&1; chk "delete n keeps" $?
printf 'y\n' | "$EXE" secrets delete K11 >/dev/null 2>&1; "$EXE" secrets get K11 >/dev/null 2>&1; [ $? != 0 ]; chk "delete y removes" $?
"$EXE" secrets set 'H_HOSTILE' "a'b\"c\$HOME\`x;rm -rf /" >/dev/null; [ "$(ENVPIN_SECURITY=off "$EXE" secrets get H_HOSTILE)" = "a'b\"c\$HOME\`x;rm -rf /" ]; chk "hostile roundtrip" $?
# ESC in value, table output
"$EXE" secrets set H_ESC $'\e[2Jabcdefghijklmn' >/dev/null; "$EXE" show | grep -q $'\e'; [ $? = 1 ]; chk "show masked: no raw ESC" $?
ENVPIN_SECURITY=off "$EXE" show | grep -q $'\e'; [ $? = 1 ]; chk "show security off: no raw ESC" $?
# generate
for n in 8 128; do [ "$("$EXE" generate --length $n | tr -d '\n' | wc -c)" = $n ]; chk "generate $n" $?; done
for n in 7 129; do "$EXE" generate --length $n >/dev/null 2>&1; [ $? != 0 ]; chk "generate $n rejected" $?; done
"$EXE" generate --length 64 --symbols | grep -q '[^A-Za-z0-9]'; chk "generate --symbols" $?
"$EXE" generate --save GEN1 --length 40 > $T/g; ! grep -qE '[A-Za-z0-9]{30,}' $T/g; chk "generate --save prints no password" $?
[ "$(ENVPIN_SECURITY=off "$EXE" secrets get GEN1 | tr -d '\n' | wc -c)" = 40 ]; chk "generate --save stored" $?
"$EXE" show --json | grep -q 's3cretpassword12'; [ $? = 1 ]; chk "show --json masked" $?
# editor (sh script)
cat > $T/ed.sh <<'EOF'
#!/bin/sh
echo "$1" > "$FAKE_LOG"
ls -l "$1" | cut -c1-10 > "$FAKE_LOG.perm"
if [ -n "$FAKE_FAIL" ]; then exit 3; fi
cp "$FAKE_BODY" "$1"
EOF
chmod +x $T/ed.sh; mkdir -p $T/tmpd; printf '# Note\nline hunter2-xyz\n' > $T/body
export FAKE_LOG=$T/path FAKE_BODY=$T/body
TMPDIR=$T/tmpd EDITOR=$T/ed.sh "$EXE" notes add "My note" --tag n >$T/o 2>&1; chk "notes add" $? "$(cat $T/o)"
[ "$(cat $T/path.perm)" = "-rw-------" ]; chk "note temp 0600" $? "$(cat $T/path.perm)"
[ -z "$(ls -A $T/tmpd)" ]; chk "temp dir empty after" $?
[ "$(ENVPIN_SECURITY=off "$EXE" secrets get "My note")" = "$(cat $T/body)" ]; chk "note body stored" $?
FAKE_FAIL=1 TMPDIR=$T/tmpd EDITOR=$T/ed.sh "$EXE" notes add "Fail note" >$T/o 2>&1; [ $? != 0 ]; chk "editor failure -> error" $?
"$EXE" secrets get "Fail note" >/dev/null 2>&1; [ $? != 0 ]; chk "failed note not saved" $?
[ -z "$(ls -A $T/tmpd)" ]; chk "temp dir empty after failure" $?
printf 'new text\n' > $T/body; TMPDIR=$T/tmpd EDITOR=$T/ed.sh "$EXE" notes edit "My note" | grep -q 'version 2'; chk "notes edit" $?
# clipboard
if command -v xclip >/dev/null || command -v xsel >/dev/null || command -v wl-copy >/dev/null; then echo "clipboard tool present"; else
  "$EXE" copy DB_PASSWORD >$T/o 2>&1; echo "copy without clipboard tool -> code $? : $(cat $T/o)"; fi
# run-only token
RO=$("$EXE" token create --user admin --run-only --json | grep -o 'epk_[A-Za-z0-9_-]*')
ENVPIN_TOKEN=$RO "$EXE" secrets get DB_PASSWORD >$T/o 2>&1; [ $? != 0 ] && ! grep -q 's3cr' $T/o; chk "run-only get denied no values" $?
ENVPIN_TOKEN=$RO ENVPIN_SECURITY=off "$EXE" show >$T/o 2>&1; ! grep -q 's3cr' $T/o; chk "run-only show no values" $?
echo "fail=$fail"
