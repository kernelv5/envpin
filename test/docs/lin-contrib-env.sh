#!/usr/bin/env bash
# CONTRIBUTING.md "run from source tree" env vars: does anything land in HOME? usage: bash lin-contrib-env.sh <envpin-lin>
set -u
T=$(mktemp -d /tmp/t24r1b.XXXXXX); case "$T" in /tmp/t24r1b.??????) ;; *) exit 9;; esac
export HOME="$T/home"; mkdir -p "$HOME"
cp "$1" "$T/ep"; chmod +x "$T/ep"
PIDS=""; cleanup() { for p in $PIDS; do kill "$p" 2>/dev/null; done; sleep 1; case "$T" in /tmp/t24r1b.??????) rm -rf "$T";; esac; }; trap cleanup EXIT
unset $(env | grep -o '^ENVPIN_[A-Z_]*') 2>/dev/null
export TMP_ET=$(mktemp -d /tmp/t24r1b.XXXXXX)
export ENVPIN_CONFIG="$TMP_ET/envpin-server.yaml" ENVPIN_CLIENT_CONFIG="$TMP_ET/client.yaml"
export ENVPIN_STORAGE_DATA_DIR="$TMP_ET/data" ENVPIN_UNLOCK_KEY_FILE="$TMP_ET/master.key"
"$T/ep" server --port 7800 > "$T/s.out" 2>&1 & PIDS=$!
sleep 2; cat "$T/s.out" | sed "s#$TMP_ET#TMP_ET#g" | head -8
TOK=$(sed -n 's/^admin_token=//p' "$TMP_ET/data/admin-token.txt")
printf '127.0.0.1\n7800\n' | "$T/ep" configure >/dev/null; ENVPIN_TOKEN=$TOK "$T/ep" login; "$T/ep" ping | head -1
echo "files in fake HOME: $(find "$HOME" -type f | wc -l)"; echo "files in TMP_ET:"; (cd $TMP_ET && find . -type f)
kill $PIDS; PIDS=""; sleep 1
case "$TMP_ET" in /tmp/t24r1b.??????) rm -rf "$TMP_ET";; esac
