#!/usr/bin/env bash
. "$(dirname "$0")/fa-lib.sh"; fa_init
fa_start_server
S=http://127.0.0.1:$PORT
printf 'rekey-secret-value-1\n' | ep secrets set RK >/dev/null 2>&1
echo "### rekey while server runs"
ENVPIN_NEW_MASTER_PASSWORD='use-a-long-passphrase' ep server rekey --to password 2>&1 | head -3; echo "rc=${PIPESTATUS[0]}"
kill $SP; wait $SP 2>/dev/null; sleep 1
echo "### rekey to password"
ENVPIN_NEW_MASTER_PASSWORD='use-a-long-passphrase' ep server rekey --to password 2>&1 | head -4; echo "rc=${PIPESTATUS[0]}"
echo "salt visible in db? meta: $(grep -a -c 'argon\|salt' $HOME/.envpin/data/envpin.db)"
echo "### start without password, no terminal"
timeout 5 ep server --port $PORT < /dev/null 2>&1 | head -3; echo "rc=${PIPESTATUS[0]}"
echo "### wrong password"
ENVPIN_MASTER_PASSWORD=nope timeout 8 ep server --port $PORT 2>&1 | head -3
echo "### right password via env"
ENVPIN_MASTER_PASSWORD='use-a-long-passphrase' ep server --port $PORT > "$T/s2.out" 2>&1 & SP=$!; PIDS="$PIDS $SP"; sleep 3
ep secrets get RK 2>&1; ENVPIN_TOKEN=$TOK ep run -- sh -c 'echo $RK' 2>&1
grep -c 'use-a-long' "$T/s2.out"
kill $SP; wait $SP 2>/dev/null; sleep 1
echo "### back to keyfile with new --key-file"
ENVPIN_MASTER_PASSWORD='use-a-long-passphrase' ep server rekey --to keyfile --key-file "$T/new.key" 2>&1 | head -3; ls -l "$T/new.key" | cut -c1-10
ENVPIN_UNLOCK_KEY_FILE="$T/new.key" ep server --port $PORT > "$T/s3.out" 2>&1 & SP=$!; PIDS="$PIDS $SP"; sleep 3; ep secrets get RK 2>&1; kill $SP; wait $SP 2>/dev/null
