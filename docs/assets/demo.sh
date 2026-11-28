#!/usr/bin/env bash
# Source of docs/assets/demo.gif: configure -> load -> run, with the REAL envpin binary.
#
# This script starts a throwaway ep server (temp HOME and data dir, so nothing of yours is
# touched and the first-run credentials never reach the screen), then "types" the commands below
# and runs each one for real. Only throwaway demo values are used. Linux only (needs bash 4+,
# util-linux `script` and a free port 7700).
#
# Re-record (asciinema 3.x and agg from https://github.com/asciinema):
#
#   go build -o /tmp/ep ./cmd/ep
#   ENVPIN_BIN=/tmp/ep asciinema rec --window-size 88x28 --overwrite \
#       -c "bash docs/assets/demo.sh" /tmp/demo.cast
#   agg --theme github-dark --font-family "DejaVu Sans Mono" --font-size 16 \
#       --last-frame-duration 3 /tmp/demo.cast docs/assets/demo.gif
#
# Environment: ENVPIN_BIN (path to the binary, default: envpin from PATH), DEMO_PORT (default 7700).

set -u

BIN=${ENVPIN_BIN:-$(command -v ep || true)}
PORT=${DEMO_PORT:-7700}
[ -x "$BIN" ] || { echo "set ENVPIN_BIN to an envpin binary" >&2; exit 1; }

WORK=$(mktemp -d)
SERVER_PID=
cleanup() {
  [ -n "$SERVER_PID" ] && kill "$SERVER_PID" 2>/dev/null
  rm -rf "$WORK"
}
trap cleanup EXIT

# --- setup (not part of the recording's story): isolated HOME, `ep` on PATH, hidden server ---
export HOME="$WORK/home"
mkdir -p "$HOME" "$WORK/bin" "$WORK/project"
ln -s "$(readlink -f "$BIN")" "$WORK/bin/ep"
export PATH="$WORK/bin:$PATH"
unset ENVPIN_TOKEN ENVPIN_SERVER ENVPIN_WORKSPACE ENVPIN_CONFIG ENVPIN_CLIENT_CONFIG ENVPIN_HOOK ENVPIN_LOADED
cd "$WORK/project" || exit 1

ep server --port "$PORT" >"$WORK/server.log" 2>&1 </dev/null &
SERVER_PID=$!
for _ in $(seq 1 100); do
  curl -fs "http://127.0.0.1:$PORT/api/v1/health" >/dev/null 2>&1 && break
  sleep 0.1
done
curl -fs "http://127.0.0.1:$PORT/api/v1/health" >/dev/null 2>&1 || { echo "server did not start" >&2; exit 1; }

# --- the "typed terminal" ---
prompt() { printf '\033[1;32m$\033[0m '; }

# typed <text> [delay]: show text as if typed
typed() {
  local s=$1 i
  for ((i = 0; i < ${#s}; i++)); do
    printf '%s' "${s:i:1}"
    sleep "${2:-0.017}"
  done
}

# step <shown command> [actual command]: type the command, press Enter, run it for real.
step() {
  prompt
  sleep 0.25
  typed "$1"
  sleep 0.35
  printf '\n'
  eval "${2:-$1}"
  sleep "${PAUSE:-0.6}"
}

comment() {
  prompt
  printf '\033[2m'
  typed "$1" 0.01
  printf '\033[0m\n'
  sleep 0.3
}

DEMO_SECRET='s3cr3t-value-for-demo' # throwaway demo value

clear
comment '# ep server is already running (first-run credentials are in ~/.envpin/data)'
sleep 0.4
step 'ep configure --host 127.0.0.1 --port 7700 --yes' "ep configure --host 127.0.0.1 --port $PORT --yes"
step 'grep -o "epk_[^ ]*" ~/.envpin/data/admin-token.txt | ep login'
# The hidden prompt needs a real terminal: run it under `script`, and type the value (and its
# confirmation) after a delay so it is not echoed. The value never appears on screen.
step 'ep secrets set DB_PASSWORD --tag backend' \
  "(sleep 1.0; printf '%s\n' \"\$DEMO_SECRET\"; sleep 0.7; printf '%s\n' \"\$DEMO_SECRET\") | script -qec 'ep secrets set DB_PASSWORD --tag backend' /dev/null"
step 'ep secrets set LOG_LEVEL debug --plain --tag backend'
step 'ep show --tag backend'
step 'eval "$(ep shell init bash)"'
step 'ep load --tag backend'
step 'echo "LOG_LEVEL=$LOG_LEVEL"'
step 'ep unload'
step 'echo "LOG_LEVEL=${LOG_LEVEL:-<unset>}"'
PAUSE=1.5 step "ep run --tag backend -- sh -c 'echo \"connecting with \$DB_PASSWORD\"'"
prompt
sleep 0.5
