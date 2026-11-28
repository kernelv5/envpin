#!/usr/bin/env bash
# B: redaction rules/limits, L1, L7, L8
. "$(dirname "$0")/fa-lib.sh"; fa_init
fa_start_server
S=http://127.0.0.1:$PORT
setv() { printf '%s\n' "$2" | ep secrets set "$1" "${@:3}" >/dev/null 2>&1; }
setv LONGSEC 'longsecret-Value-12345'
setv FOURB 'abcd'
setv THREEB 'xyz'
setv PLAINV 'plainvalue-visible-99' --plain
setv SPACEY 'pre fix-value-z'
echo "### redaction rules"
ep run -- sh -c 'echo "long=$LONGSEC"; echo "four=$FOURB"; echo "three=$THREEB"; echo "plain=$PLAINV"; echo "b64=$(printf %s "$LONGSEC" | base64)"; echo "rev=$(printf %s "$LONGSEC" | rev)"; echo "split=${LONGSEC:0:8} ${LONGSEC:8}"; echo "err=$LONGSEC" >&2; echo "tok=$ENVPIN_TOKEN" | cut -c1-20; echo "urlenc=$(printf %s "$SPACEY" | sed "s/ /%20/g")"; echo "spacey=$SPACEY"' 2>&1
echo "### L1 perf: 10MB, 200 secrets (doc: ~0.18 s); and hostile prefix repeat"
for i in $(seq 1 200); do setv "BULK_$i" "bulkvalue-$i-$(printf '%08d' $i)-zzzzzzzzzz"; done
start=$(date +%s.%N)
ep run -- sh -c 'head -c 10000000 /dev/urandom | base64 -w 76 | head -c 10000000' | wc -c
end=$(date +%s.%N); echo "random 10MB elapsed: $(echo "$end - $start" | bc)"
start=$(date +%s.%N)
ep run -- sh -c 'yes bulkvalue-1-0000000 | head -c 10000000' | wc -c
end=$(date +%s.%N); echo "hostile (repeated long secret prefix) 10MB elapsed: $(echo "$end - $start" | bc)"
start=$(date +%s.%N)
ep run -- sh -c 'i=0; while [ $i -lt 100000 ]; do printf "bulkvalue-"; i=$((i+1)); done | head -c 10000000' | wc -c
end=$(date +%s.%N); echo "hostile2 (prefix without suffix) elapsed: $(echo "$end - $start" | bc)"
echo "### L7: SIGKILL of ep run: direct child dies, grandchild lives"
cat > "$T/gc.sh" <<'G'
#!/bin/sh
sh -c 'sleep 40 & echo $! > '"$1"'.gc; wait' &
echo $$ > "$1.child"
sleep 40
G
chmod +x "$T/gc.sh"
ep run -- "$T/gc.sh" "$T/p" > /dev/null 2>&1 & EP=$!
sleep 2; kill -9 $EP; sleep 1
CP=$(cat "$T/p.child"); GP=$(cat "$T/p.gc")
if kill -0 $CP 2>/dev/null; then echo "direct child ALIVE"; kill $CP; else echo "direct child dead"; fi
if kill -0 $GP 2>/dev/null; then echo "grandchild ALIVE"; kill $GP; else echo "grandchild dead"; fi
echo "### L8: 200-char key; key= filter"
LK=$(printf 'K%.0s' $(seq 1 200))
setv "$LK" 'v-for-long-key'
curl -s -H "Authorization: Bearer $TOK" "$S/api/v1/audit?key=$LK&limit=5" | head -c 200; echo
curl -s -H "Authorization: Bearer $TOK" "$S/api/v1/audit?action=write&limit=1000" | python3 -c "
import sys,json
ev=json.load(sys.stdin)['events']
ks=[len(e.get('key','')) for e in ev]; print('max key len in audit:', max(ks))"
curl -s -H "Authorization: Bearer $TOK" "$S/api/v1/audit?key=BULK_5&limit=5" | python3 -c "import sys,json; print('exact short key filter count:', json.load(sys.stdin)['count'])"
