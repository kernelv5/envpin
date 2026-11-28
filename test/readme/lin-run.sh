#!/usr/bin/env bash
# QA T23 newcomer run on Linux (WSL). usage: lin-run.sh ROOT SHELLNAME(bash|zsh)  -- run under that shell.
# Needs a release server on 127.0.0.1:18923 serving /tmp/qa23/rel (see server.py).
ROOT=$1; SH=${2:-bash}
rm -rf "$ROOT"; mkdir -p "$ROOT"
export HOME="$ROOT/home" XDG_CONFIG_HOME="$ROOT/home/.config"; mkdir -p "$HOME"
export ENVPIN_CONFIG="$HOME/.envpin/server.yaml" ENVPIN_CLIENT_CONFIG="$HOME/.envpin/client.yaml"
export ENVPIN_DOWNLOAD_BASE=http://127.0.0.1:18923/download ENVPIN_VERSION=1.0.0
export ENVPIN_INSTALL_DIR="$ROOT/bin"
echo "== install"
curl -fsSL http://127.0.0.1:18923/install.sh | sh
export PATH="$ROOT/bin:$PATH"
echo "== server"
ep server >"$ROOT/server.out" 2>&1 &
SPID=$!; echo "SERVER_PID=$SPID"
sleep 3; cat "$ROOT/server.out"
echo "== quick start"
ep configure --yes; echo rc=$?
find "$HOME" -name admin-token.txt
TOK=$(sed -n 's/^admin_token=//p' "$(find "$HOME" -name admin-token.txt | head -1)")
echo "$TOK" | ep login; echo rc=$?
ep ping; echo rc=$?
eval "$(ep shell init $SH)"
ep secrets set DB_PASSWORD s3cr3t-value --tag backend; echo rc=$?
ep load --tag backend; echo rc=$?
echo "DB_PASSWORD=[$DB_PASSWORD]"
ep unload; echo "after unload [$DB_PASSWORD]"
[ -n "$USAGE" ] && . "$(dirname "$0")/lin-usage.sh"
kill $SPID 2>/dev/null