#!/usr/bin/env bash
T=$(mktemp -d /tmp/fc.XXXXXX); case "$T" in /tmp/fc.??????) ;; *) echo bad; exit 9;; esac
export HOME="$T/home"; mkdir -p "$HOME" "$T/bin"
for v in $(env | grep -o '^ENVPIN_[A-Z_]*'); do unset $v; done
cp /tmp/fc-envpin "$T/bin/ep"; export PATH="$T/bin:$PATH"
PORT=$((20000 + RANDOM % 15000)); PIDS=""
cl() { for p in $PIDS; do kill "$p" 2>/dev/null; done; sleep 1; case "$T" in /tmp/fc.??????) rm -rf "$T";; esac; }
trap cl EXIT
ep server --port $PORT > "$T/s.out" 2>&1 &
PIDS="$!"
for i in $(seq 1 40); do sleep 0.25; curl -s -o /dev/null http://127.0.0.1:$PORT/api/v1/version && break; done
B=http://127.0.0.1:$PORT
ADM=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
printf '127.0.0.1\n%s\n' $PORT | ep configure >/dev/null 2>&1
ENVPIN_TOKEN=$ADM ep login >/dev/null 2>&1
ep workspace new w1 >/dev/null; ep user add bob >/dev/null; ep user add carol >/dev/null
tk() { grep -o 'epk_[A-Za-z0-9_-]*' | head -1; }
BOB=$(ep token create --user bob | tk); CAR=$(ep token create --user carol | tk)
BOBN=$(ep token create --user bob --workspace w1 | tk)
id_of() { curl -s -H "Authorization: Bearer $1" $B/api/v1/tokens | python3 -I -c 'import json,sys; j=json.load(sys.stdin); l=j.get("tokens",j); print(" ".join(x["id"]+":"+str(x.get("label")) for x in l))'; }
echo "bob sees: $(id_of $BOB)"; echo "carol sees: $(id_of $CAR)"
CID=$(id_of $CAR | awk '{print $1}' | cut -d: -f1); BID=$(id_of $BOB | awk '{print $1}' | cut -d: -f1)
code() { curl -s -o /dev/null -w "%{http_code}" -X DELETE -H "Authorization: Bearer $1" $B/api/v1/tokens/$2; echo; }
echo "bob deletes carol's token $CID -> $(code $BOB $CID)"
echo "narrowed bob token deletes its owner's other token -> $(code $BOBN $BID)"
echo "admin deletes carol's token -> $(code $ADM $CID)"
BID2=$(id_of $BOB | tr ' ' '\n' | sed -n 2p | cut -d: -f1)
echo "bob deletes own token $BID2 -> $(code $BOB $BID2)"
