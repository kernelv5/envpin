#!/bin/bash
# T25 (lead), Linux part: criterion 1 (build -> server -> configure -> login -> ping) from a clean state.
# Run on Linux, or from Windows through WSL with the WSL path of this file.
set -u
export GOCACHE=/tmp/gocache GOPATH=/tmp/gopath GOFLAGS=-buildvcs=false
REPO=$(cd "$(dirname "$0")/../.." && pwd)
ROOT=$(mktemp -d /tmp/t25-linux.XXXXXXXX) || exit 1
SRV_PID=""
cleanup() {
  [ -n "$SRV_PID" ] && kill "$SRV_PID" 2>/dev/null
  case "$ROOT" in /tmp/t25-linux.????????) rm -rf -- "$ROOT" ;; esac
}
trap cleanup EXIT
export HOME="$ROOT/home"; mkdir -p "$HOME"
export ENVPIN_CLIENT_CONFIG="$ROOT/client.yaml"
unset ENVPIN_TOKEN ENVPIN_SERVER ENVPIN_WORKSPACE ENVPIN_SECURITY
cd "$REPO" || exit 1
go build -o "$ROOT/ep" ./cmd/ep || { echo "FAIL build"; exit 1; }
E="$ROOT/ep"
PORT=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()')
START=$(date +%s.%N)
"$E" server --port "$PORT" --data-dir "$ROOT/data" --key-file "$ROOT/master.key" --config "$ROOT/server.yaml" >"$ROOT/out.log" 2>"$ROOT/err.log" &
SRV_PID=$!
for i in $(seq 1 100); do curl -fsS "http://127.0.0.1:$PORT/api/v1/health" >/dev/null 2>&1 && break; sleep 0.1; done
TOKEN=$(grep -o 'epk_[A-Za-z0-9_-]\{43\}' "$ROOT/data/admin-token.txt" | head -1)
"$E" configure --yes --port "$PORT" >/dev/null 2>&1; C=$?
ENVPIN_TOKEN="$TOKEN" "$E" login >/dev/null 2>&1; L=$?
PING=$("$E" ping 2>&1); P=$?
END=$(date +%s.%N)
echo "configure=$C login=$L ping=$P elapsed=$(echo "$END - $START" | bc)s"
echo "$PING"
PERM_TOK=$(stat -c %a "$ROOT/data/admin-token.txt"); PERM_KEY=$(stat -c %a "$ROOT/master.key"); PERM_CFG=$(stat -c %a "$ENVPIN_CLIENT_CONFIG")
echo "perms admin-token.txt=$PERM_TOK master.key=$PERM_KEY client.yaml=$PERM_CFG"
if [ $C -eq 0 ] && [ $L -eq 0 ] && [ $P -eq 0 ] && echo "$PING" | grep -q 'status: *ok' && [ "$PERM_TOK" = 600 ] && [ "$PERM_KEY" = 600 ] && [ "$PERM_CFG" = 600 ]; then
  echo "PASS C1 linux: server-configure-login-ping, owner-only files"
else
  echo "FAIL C1 linux"
fi
"$E" show version 2>&1 | tr '\n' ' '; echo
