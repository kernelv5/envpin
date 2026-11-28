#!/usr/bin/env bash
# C: cli.md prose truths (masking, expiry, load safety, exit codes, version compat, workspace rules)
. "$(dirname "$0")/fa-lib.sh"; fa_init
export GOCACHE=/tmp/gocache GOPATH=/tmp/gopath GOFLAGS=-buildvcs=false
fa_start_server
S=http://127.0.0.1:$PORT
setv() { printf '%s\n' "$2" | ep secrets set "$1" "${@:3}" >/dev/null 2>&1; }
echo "### masking: first 4 chars + ********; <12 chars fully masked; plain clear"
setv M11 '12345678901'; setv M12 '123456789012'; setv M20 'abcdefghijklmnopqrst'; setv PL 'clear-val' --plain
ep show 2>&1
ep show --json 2>&1 | python3 -c "import sys,json; [print(i['key'],repr(i['value']),i.get('masked')) for i in json.load(sys.stdin)['items']]"
ep secrets history M20 2>&1 | head -3
echo "### expiry: YYYY-MM-DD valid through that day (UTC)"
TODAY=$(date -u +%F); YEST=$(date -u -d yesterday +%F)
setv EXP_TODAY 'val-today-123456' --expires $TODAY
setv EXP_YEST 'val-yest-123456' --expires $YEST
setv EXP_RFC 'val-rfc-123456' --expires 2020-01-31T18:00:00Z
ep show 2>&1 | grep EXP
echo "-- run skip warning"; ep run -- bash -c 'echo "T=$EXP_TODAY Y=$EXP_YEST R=$EXP_RFC"' 2>&1
echo "### secrets set update keeps tags/desc/expiry unless flag"
setv KEEP v1-value-12345 --tag a --tag b --desc "dd" --expires 2030-01-01
setv KEEP v2-value-12345
ep show --search KEEP 2>&1; ep show --json | python3 -c "import sys,json; [print(i['key'],i['tags'],i['description'],i['expires_at'],i['version']) for i in json.load(sys.stdin)['items'] if i['key']=='KEEP']"
setv KEEP v3-value-12345 --desc "" --expires "" --tag c
ep show --json | python3 -c "import sys,json; [print(i['key'],i['tags'],repr(i.get('description')),i['expires_at'],i['version']) for i in json.load(sys.stdin)['items'] if i['key']=='KEEP']"
echo "### key names / lengths"
ep secrets set 1BAD x 2>&1 | head -2; echo "rc=$?"
setv "$(printf 'K%.0s' $(seq 1 256))" x-long-value-1; echo "256 ok: $(ep show --json | python3 -c 'import sys,json; print(any(len(i["key"])==256 for i in json.load(sys.stdin)["items"]))')"
printf 'x\n' | ep secrets set "$(printf 'K%.0s' $(seq 1 257))" 2>&1 | tail -1
echo "### desc 500 chars"
printf 'x\n' | ep secrets set D500 --desc "$(printf 'd%.0s' $(seq 1 501))" 2>&1 | tail -1
echo "### workspace names"
ep workspace new "$(printf 'a%.0s' $(seq 1 64))" 2>&1 | tail -1
ep workspace new "$(printf 'a%.0s' $(seq 1 65))" 2>&1 | tail -1
ep workspace new Upper 2>&1 | tail -1
ep workspace new default 2>&1 | tail -1
ep workspace delete default 2>&1 | tail -1
ep workspace list 2>&1 | head -4
echo "### generate --length bounds"
ep generate --length 7 2>&1 | tail -1; ep generate --length 129 2>&1 | tail -1; echo "default len: $(ep generate | tr -d '\n' | wc -c)"; echo "no symbols alnum: $(ep generate --length 128 | grep -c '^[A-Za-z0-9]*$')"
echo "### history keeps last 10"
for i in $(seq 1 13); do setv HIST "histvalue-$i-xxxx"; done; ep secrets history HIST 2>&1 | grep -c histvalue; ep secrets history HIST 2>&1 | head -3
echo "### tags AND"
setv T1 'tagval-111111' --tag x --tag y; setv T2 'tagval-222222' --tag x
ep show --tag x --tag y 2>&1 | grep -c '^T[12]'
echo "### exit codes"
ep run -- sh -c 'exit 7'; echo "run exit7 -> $?"
ep run -- nonexistent-cmd-zz 2>&1 | head -1; ep run -- nonexistent-cmd-zz >/dev/null 2>&1; echo "not found -> $?"
ep run -- "$T" >/dev/null 2>&1; echo "dir -> $?"
ep run -- sh -c 'kill -9 $$' >/dev/null 2>&1; echo "killed by 9 -> $?"
ep secrets get NOPE 2>&1; echo "secrets get missing -> $?"
envpin bogus 2>&1 | head -1; ep bogus >/dev/null 2>&1; echo "unknown cmd -> $?"
ep secrets rollback HIST 2>&1 | tail -1
ENVPIN_SERVER=http://127.0.0.1:1 ep ping 2>&1; echo "ping unreachable -> $?"
echo "### ping/status output"
ep ping 2>&1; ep status 2>&1; ep show version 2>&1
echo "### version compat: build older and newer-major clients"
cd /path/to/envpin
for V in 0.9.0 2.0.0 1.5.3; do go build -ldflags "-X github.com/kernelv5/envpin/internal/version.Version=$V" -o "$T/envpin-$V" ./cmd/ep; echo "-- client $V"; ENVPIN_TOKEN=$TOK "$T/envpin-$V" show version 2>&1; echo "rc=$?"; done
