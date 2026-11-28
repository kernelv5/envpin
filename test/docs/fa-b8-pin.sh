#!/usr/bin/env bash
. "$(dirname "$0")/fa-lib.sh"; fa_init
PORT=$(fa_port)
ep server --tls --port $PORT > $T/s.out 2>&1 & SP=$!; PIDS="$SP"; sleep 3
FP=$(sed -n 's/.*SHA-256 fingerprint: *//p' $T/s.out | head -1); echo "server fp=${FP:0:16}.."
TOK=$(sed -n 's/^admin_token=//p' $HOME/.envpin/data/admin-token.txt)
echo "--- configure --yes (new self-signed): pins"
ep configure --yes --host 127.0.0.1 --port $PORT 2>&1 | sed 's/[0-9a-f]\{64\}/<fp>/' | tail -3
grep -c tls_fingerprint $HOME/.envpin/config.yaml
ENVPIN_TOKEN=$TOK ep login 2>&1 | tail -1; ep ping 2>&1 | head -1
echo "--- new certificate on server"
kill $SP; wait $SP 2>/dev/null; sleep 1; rm -rf $HOME/.envpin/data/tls
ep server --tls --port $PORT > $T/s2.out 2>&1 & SP=$!; PIDS="$PIDS $SP"; sleep 3
FP2=$(sed -n 's/.*SHA-256 fingerprint: *//p' $T/s2.out | head -1); [ "$FP" != "$FP2" ] && echo "cert changed"
ep ping 2>&1 | head -2 | cut -c1-250
echo "--- configure --yes refuses replacing pinned:"; ep configure --yes --host 127.0.0.1 --port $PORT 2>&1 | tail -2 | cut -c1-250
echo "--- piped input refuses:"; echo y | ep configure --host 127.0.0.1 --port $PORT 2>&1 | tail -2 | cut -c1-250
echo "--- --trust-fingerprint with wrong fp:"; ep configure --host 127.0.0.1 --port $PORT --trust-fingerprint $(printf 'a%.0s' $(seq 1 64)) 2>&1 | tail -1 | cut -c1-200
echo "--- --trust-fingerprint with right fp:"; printf '127.0.0.1\n%s\n' $PORT | ep configure --trust-fingerprint $FP2 2>&1 | tail -1 | cut -c1-200
ep ping 2>&1 | head -1
