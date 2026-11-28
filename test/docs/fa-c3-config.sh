#!/usr/bin/env bash
. "$(dirname "$0")/fa-lib.sh"; fa_init
P1=$(fa_port); P2=$((P1+1)); P3=$((P1+2))
listens() { ss -ltn | grep -c ":$1 "; }
run() { # run for 2s with given env/args, report ports listening
  "$@" > "$T/o" 2>&1 & p=$!; sleep 2.2; echo "listening: p1=$(listens $P1) p2=$(listens $P2) p3=$(listens $P3)"; kill $p; wait $p 2>/dev/null; sleep 0.5; }
echo "### generate default config (first start), show it"
ep server --port $P3 > "$T/o" 2>&1 & p=$!; sleep 2; kill $p; wait $p 2>/dev/null
sed "s#$HOME#~#g" "$HOME/.envpin/envpin-server.yaml"
echo "### precedence: listen.port in file=P1"
sed -i "s/^\(  *port:\) .*/\1 $P1/" "$HOME/.envpin/envpin-server.yaml"; grep -n "port:" "$HOME/.envpin/envpin-server.yaml"
echo "file only:";            run ep server
echo "file + env(P2):";       ENVPIN_LISTEN_PORT=$P2 run ep server
echo "file + env(P2) + flag(P3):"; ENVPIN_LISTEN_PORT=$P2 run ep server --port $P3
echo "file + flag(P3):";      run ep server --port $P3
echo "ENVPIN_CONFIG moves the config path:"
cp "$HOME/.envpin/envpin-server.yaml" "$T/alt.yaml"; sed -i "s/^\(  *port:\) .*/\1 $P2/" "$T/alt.yaml"
ENVPIN_CONFIG="$T/alt.yaml" run ep server
echo "--config beats ENVPIN_CONFIG:"; ENVPIN_CONFIG="$T/alt.yaml" run ep server --config "$HOME/.envpin/envpin-server.yaml"
echo "### env list comma-separated + bool; invalid values"
ENVPIN_LISTEN_ALLOWED_CIDRS=10.0.0.0/8,192.168.1.0/24 ENVPIN_MCP_ENABLED=false run ep server --port $P3
ENVPIN_LISTEN_PORT=notanumber ep server 2>&1 | head -2
ENVPIN_UNLOCK_MODE=bogus ep server --port $P3 2>&1 | head -2
echo "### ENVPIN_STORAGE_DATA_DIR / key file / client config env"
ENVPIN_STORAGE_DATA_DIR="$T/dd" ENVPIN_UNLOCK_KEY_FILE="$T/kk.key" run ep server --port $P3
ls "$T/dd" "$T/kk.key" 2>&1 | head -5
ENVPIN_CLIENT_CONFIG="$T/cc.yaml" ep configure --yes --host 127.0.0.1 --port $P3 2>&1 | tail -1; ls "$T/cc.yaml"; stat -c %a "$T/cc.yaml"
echo "### client config contents (token redacted) ~/.envpin/config.yaml"
ls "$HOME/.envpin"
echo "### configure --yes when server down"
ep configure --yes --host 127.0.0.1 --port $P3 2>&1 | tail -2
