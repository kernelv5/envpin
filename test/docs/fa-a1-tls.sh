#!/usr/bin/env bash
# A.1: tls.enabled comment vs behaviour of non-loopback address, with/without --tls
. "$(dirname "$0")/fa-lib.sh"; fa_init
P=$(fa_port)
echo "== flag: --address 0.0.0.0 no --tls"
timeout 5 ep server --address 0.0.0.0 --port $P 2>&1 | sed "s#$HOME#~#g" | head -5; echo "rc=${PIPESTATUS[0]}"
echo "== config file: listen.address 0.0.0.0, tls.enabled false"
mkdir -p "$HOME/.envpin"
cat > "$T/c.yaml" <<Y
listen:
  address: 0.0.0.0
  port: $P
tls:
  enabled: false
Y
timeout 5 ep server --config "$T/c.yaml" 2>&1 | sed "s#$HOME#~#g" | head -5; echo "rc=${PIPESTATUS[0]}"
echo "== env ENVPIN_LISTEN_ADDRESS=0.0.0.0 no tls"
ENVPIN_LISTEN_ADDRESS=0.0.0.0 timeout 5 ep server --port $P 2>&1 | head -3; echo "rc=${PIPESTATUS[0]}"
echo "== env + ENVPIN_TLS_ENABLED=true"
ENVPIN_TLS_ENABLED=true ENVPIN_LISTEN_ADDRESS=0.0.0.0 timeout 4 ep server --port $P > "$T/o1" 2>&1 & 
sleep 2.5; curl -sk -o /dev/null -w "https code=%{http_code}\n" https://127.0.0.1:$P/api/v1/version; wait
echo "== flag: --address 0.0.0.0 --tls"
ep server --address 0.0.0.0 --tls --port $P > "$T/o2" 2>&1 & PIDS="$PIDS $!"
sleep 3; curl -sk -o /dev/null -w "https code=%{http_code}\n" https://127.0.0.1:$P/api/v1/version
curl -s -o /dev/null -w "plain http code=%{http_code}\n" http://127.0.0.1:$P/api/v1/version
grep -i "fingerprint\|tls\|listen" "$T/o2" | sed "s#$HOME#~#g" | head
ls "$HOME/.envpin/data/tls" 2>&1
echo "== ::1 address no tls / 127.0.0.2"
timeout 3 ep server --address 127.0.0.2 --port $P 2>&1 | head -2; echo "rc=${PIPESTATUS[0]}"
timeout 3 ep server --address ::1 --port $P 2>&1 | head -2; echo "rc=${PIPESTATUS[0]}"
timeout 3 ep server --address localhost --port $P 2>&1 | head -2; echo "rc=${PIPESTATUS[0]}"
