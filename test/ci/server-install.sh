#!/usr/bin/env bash
# Real run of `ep server install|status|stop|start|reset-admin|uninstall` on Linux (systemd
# user service) and macOS (launchd agent). Meant for a disposable machine such as a CI
# runner: it registers a real auto-start entry for the current user and removes it again.
# It refuses to run where an envpin server is already installed.
#
# Usage: test/ci/server-install.sh            (from anywhere; needs go, curl)
set -u

REPO=$(cd "$(dirname "$0")/../.." && pwd)
ROOT="$HOME/ep ci $$"   # under HOME, with a space in the path on purpose
PORT=${EP_CI_PORT:-17711}
BIN="$ROOT/bin/ep"
CFG="$ROOT/server.yaml"
fails=0

ok()  { printf 'ok   - %s\n' "$1"; }
bad() { printf 'FAIL - %s\n' "$1"; [ $# -gt 1 ] && printf '%s\n' "$2" | sed 's/epk_[A-Za-z0-9_-]\{43\}/epk_<hidden>/g; s/^/       /'; fails=$((fails + 1)); }
check() { if [ "$1" = 0 ]; then ok "$2"; else bad "$2" "${3:-}"; fi; }
has() { case "$1" in *"$2"*) return 0 ;; *) return 1 ;; esac; }

if [ "$(uname -s)" = Linux ] && [ -z "${XDG_RUNTIME_DIR:-}" ]; then
  export XDG_RUNTIME_DIR="/run/user/$(id -u)"
fi

mkdir -p "$ROOT/bin" || exit 1
(cd "$REPO" && go build -o "$BIN" ./cmd/ep) || { echo "FAIL build"; exit 1; }

cleanup() {
  "$BIN" server uninstall </dev/null >/dev/null 2>&1
  case "$ROOT" in "$HOME/ep ci "*) rm -rf -- "$ROOT" ;; esac
}

pre=$("$BIN" server status </dev/null 2>&1)
if has "$pre" "Auto-start:  yes"; then
  echo "ABORT: an envpin server is already installed for this user; not touching it."
  rm -rf -- "$ROOT"
  exit 2
fi
trap cleanup EXIT

cat > "$CFG" <<EOF
listen:
  address: 127.0.0.1
  port: $PORT
storage:
  data_dir: $ROOT/data
unlock:
  mode: keyfile
  key_file: $ROOT/master.key
EOF
export ENVPIN_CLIENT_CONFIG="$ROOT/client.yaml"
unset ENVPIN_TOKEN ENVPIN_SERVER ENVPIN_WORKSPACE ENVPIN_CONFIG
token() { sed -n 's/^admin_token=//p' "$ROOT/data/admin-token.txt" 2>/dev/null; }

out=$("$BIN" server 2>&1 </dev/null); rc=$?
{ [ $rc = 0 ] && has "$out" "Auto-start:  not installed" && has "$out" "ep server install"; }
check $? "bare 'ep server' shows status and the command list" "$out"

out=$("$BIN" server install --dry-run --config "$CFG" 2>&1 </dev/null); rc=$?
{ [ $rc = 0 ] && has "$out" "Dry run" && [ ! -e "$ROOT/data" ]; }
check $? "install --dry-run changes nothing" "$out"

out=$("$BIN" server install --config "$CFG" 2>&1 </dev/null); rc=$?
{ [ $rc = 0 ] && has "$out" "envpin is installed and running" && has "$out" "http://127.0.0.1:$PORT"; }
check $? "install registers, starts and reports" "$out"
T1=$(token)
{ [ -n "$T1" ] && ! has "$out" "$T1"; }
check $? "credentials are in the file and not printed to a non-terminal" "$out"

out=$("$BIN" server status 2>&1 </dev/null)
{ has "$out" "Server:      running" && has "$out" "Auto-start:  yes" && has "$out" ":$PORT" && has "$out" "$CFG"; }
check $? "status (no flags) finds the installed server and its config" "$out"

# One command connects: host, port, then the token, as a person would type them.
printf '127.0.0.1
%s
%s
' "$PORT" "$T1" | "$BIN" configure >/dev/null 2>&1
out=$("$BIN" ping 2>&1)
has "$out" "status: ok"; check $? "ep configure sets the address and logs in with the first-run token" "$out"

out=$("$BIN" server install --config "$CFG" 2>&1 </dev/null); rc=$?
check $rc "install again is harmless" "$out"

out=$("$BIN" server stop 2>&1 </dev/null); rc=$?
st=$("$BIN" server status 2>&1 </dev/null)
{ [ $rc = 0 ] && has "$st" "Server:      not running" && has "$st" "Auto-start:  yes"; }
check $? "stop stops it and keeps the auto-start" "$out
$st"

out=$("$BIN" server start 2>&1 </dev/null); rc=$?
st=$("$BIN" server status 2>&1 </dev/null)
{ [ $rc = 0 ] && has "$st" "Server:      running"; }
check $? "start starts it again" "$out
$st"

out=$("$BIN" server reset-admin --yes 2>&1 </dev/null); rc=$?
T2=$(token)
{ [ $rc = 0 ] && [ -n "$T2" ] && [ "$T1" != "$T2" ] && ! has "$out" "$T2"; }
check $? "reset-admin issues a new token (server stopped and started again)" "$out"
out=$("$BIN" ping 2>&1)
has "$out" "token valid: no"; check $? "the old token is rejected" "$out"
ENVPIN_TOKEN="$T2" "$BIN" login >/dev/null 2>&1
out=$("$BIN" ping 2>&1)
has "$out" "status: ok"; check $? "the new token works" "$out"

out=$("$BIN" server uninstall 2>&1 </dev/null); rc=$?
st=$("$BIN" server status --config "$CFG" 2>&1 </dev/null)
{ [ $rc = 0 ] && has "$st" "Server:      not running" && has "$st" "Auto-start:  not installed" && [ -f "$ROOT/data/envpin.db" ]; }
check $? "uninstall removes the auto-start and keeps the data" "$out
$st"

# Full removal. It deletes the per-user envpin folders, so it runs on CI runners only.
if [ "${CI:-}" = true ]; then
  "$BIN" server install --config "$CFG" </dev/null >/dev/null 2>&1

  # ep upgrade, --rollback and --clean, for real: the installed server is stopped, backed up,
  # upgraded to a build stamped 9.9.9 from a local release site, started, rolled back, cleaned.
  REL="$ROOT/rel"; RP=$((PORT + 1))
  os=$(cd "$REPO" && go env GOOS); arch=$(cd "$REPO" && go env GOARCH)
  mkdir -p "$REL/download/v9.9.9" "$REL/stage"
  (cd "$REPO" && go build -ldflags "-X github.com/kernelv5/envpin/internal/version.Version=9.9.9" -o "$REL/stage/ep" ./cmd/ep)
  A="envpin_9.9.9_${os}_${arch}.tar.gz"
  (cd "$REL/stage" && tar -czf "$REL/download/v9.9.9/$A" ep)
  python3 -c 'import hashlib,sys; print(hashlib.sha256(open(sys.argv[1],"rb").read()).hexdigest()+"  "+sys.argv[2])' \
    "$REL/download/v9.9.9/$A" "$A" > "$REL/download/v9.9.9/envpin_9.9.9_checksums.txt"
  printf '{"tag_name":"v9.9.9"}' > "$REL/latest"
  python3 -m http.server "$RP" --bind 127.0.0.1 --directory "$REL" >/dev/null 2>&1 &
  SITE=$!
  sleep 2
  export ENVPIN_API_URL="http://127.0.0.1:$RP/latest" ENVPIN_DOWNLOAD_BASE="http://127.0.0.1:$RP/download"
  BEFORE=$("$BIN" --version | awk '{print $2}')
  srvver() { curl -fsS -m 3 "http://127.0.0.1:$PORT/api/v1/version" 2>/dev/null; }
  "$BIN" secret set UPG_CHECK value-before-upgrade --plain >/dev/null 2>&1

  out=$("$BIN" upgrade --check 2>&1 </dev/null); rc=$?
  { [ $rc = 0 ] && has "$out" "A newer version of envpin is available: 9.9.9"; }
  check $? "upgrade --check finds the newer release" "$out"

  out=$("$BIN" upgrade 2>&1 </dev/null); rc=$?
  { [ $rc != 0 ] && has "$out" "--yes" && has "$("$BIN" --version)" "envpin $BEFORE "; }
  check $? "upgrade without a terminal asks for --yes and changes nothing" "$out"

  out=$("$BIN" upgrade --yes 2>&1 </dev/null); rc=$?
  { [ $rc = 0 ] && has "$("$BIN" --version)" "envpin 9.9.9 " && has "$(srvver)" '"9.9.9"' \
      && [ "$("$BIN" secret get UPG_CHECK 2>/dev/null)" = value-before-upgrade ] \
      && [ -f "$HOME/.envpin/upgrade-backup/backup.json" ] && has "$out" "ep upgrade --rollback" && has "$out" "ep upgrade --clean"; }
  check $? "upgrade stops the server, backs up, replaces the program and starts the new server" "$out"

  "$BIN" secret set UPG_CHECK value-after-upgrade --plain >/dev/null 2>&1
  out=$("$BIN" upgrade --rollback --yes 2>&1 </dev/null); rc=$?
  { [ $rc = 0 ] && has "$("$BIN" --version)" "envpin $BEFORE " && has "$(srvver)" "\"$BEFORE\"" \
      && [ "$("$BIN" secret get UPG_CHECK 2>/dev/null)" = value-before-upgrade ]; }
  check $? "upgrade --rollback puts the old program and data back and restarts the server" "$out"

  out=$("$BIN" upgrade --clean --yes 2>&1 </dev/null); rc=$?
  { [ $rc = 0 ] && [ ! -e "$HOME/.envpin/upgrade-backup" ]; }
  check $? "upgrade --clean deletes the backup" "$out"

  kill "$SITE" 2>/dev/null
  unset ENVPIN_API_URL ENVPIN_DOWNLOAD_BASE
  out=$("$BIN" uninstall --purge --dry-run 2>&1 </dev/null); rc=$?
  { [ $rc = 0 ] && has "$out" "Dry run: nothing was changed." && [ -f "$ROOT/data/envpin.db" ] && [ -x "$BIN" ]; }
  check $? "uninstall --purge --dry-run lists and changes nothing" "$out"

  out=$("$BIN" uninstall --purge 2>&1 </dev/null); rc=$?
  { [ $rc != 0 ] && [ -f "$ROOT/data/envpin.db" ] && [ -x "$BIN" ]; }
  check $? "uninstall --purge without the confirmation changes nothing" "$out"

  out=$("$BIN" uninstall --purge --yes 2>&1 </dev/null); rc=$?
  { [ $rc = 0 ] && [ ! -e "$BIN" ] && [ ! -e "$ROOT/data" ] && [ ! -e "$ROOT/master.key" ] && [ ! -e "$CFG" ] \
      && [ ! -e "$ROOT/client.yaml" ] && [ ! -e "$HOME/.envpin" ] && [ -d "$ROOT/bin" ] \
      && ! curl -fsS -m 3 "http://127.0.0.1:$PORT/api/v1/version" >/dev/null 2>&1; }
  check $? "uninstall --purge removes the server, the program, the data and the config" "$out"
fi

echo
if [ "$fails" = 0 ]; then echo "server-install: all checks passed"; else echo "server-install: $fails check(s) FAILED"; exit 1; fi
