#!/usr/bin/env bash
. "$(dirname "$0")/fa-lib.sh"; fa_init
fa_start_server
setv() { printf '%s\n' "$2" | ep secrets set "$1" "${@:3}" >/dev/null 2>&1; }
setv LONGSEC 'longsecret-Value-12345'
setv FOURB 'abcd'
setv THREEB 'xyz'
setv PLAINV 'plainvalue-visible-99' --plain
setv SPACEY 'pre fix-value-z'
echo "### redaction rules"
ep run -- bash -c 'echo "long=$LONGSEC"; echo "four=$FOURB"; echo "three=$THREEB"; echo "plain=$PLAINV"; echo "b64=$(printf %s "$LONGSEC" | base64)"; echo "rev=$(printf %s "$LONGSEC" | rev)"; echo "split=${LONGSEC:0:8} ${LONGSEC:8}"; echo "err=$LONGSEC" >&2; echo "tok=$ENVPIN_TOKEN" | cut -c1-20; echo "urlenc=$(printf %s "$SPACEY" | sed "s/ /%20/g")"; echo "spacey=$SPACEY"' 2>&1
echo "### L1 worst case: 200 secrets sharing a 100-char prefix, output = that prefix repeated"
A=$(printf 'A%.0s' $(seq 1 100))
for i in $(seq 1 200); do setv "SH_$i" "${A}$(printf '%03d' $i)"; done
start=$(date +%s.%N)
ep run -- bash -c 'head -c 10000000 /dev/zero | tr "\0" A' | wc -c
end=$(date +%s.%N); echo "A*10MB elapsed: $(echo "$end - $start" | bc)"
