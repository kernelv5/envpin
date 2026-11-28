# fb: shared helpers for the Linux example runners (source me). Sets T, HOME, PATH shims, fake clipboard.
# usage: . fb-lin-lib.sh <envpin-linux-binary> ; then fresh <name> ; ex <label> <stdin-or-> <command...>
set -u
unset WAYLAND_DISPLAY; export DISPLAY=:99
for v in $(env | grep -o '^ENVPIN_[A-Z_]*'); do unset $v; done
SRC=$1
T=$(mktemp -d /tmp/fbl.XXXXXX); case "$T" in /tmp/fbl.??????) ;; *) echo bad tmp; exit 9;; esac
mkdir -p "$T/bin"
cp "$SRC" "$T/bin/ep"; chmod +x "$T/bin/ep"
# stubs so nothing real runs
for n in npm go code; do printf '#!/bin/sh\necho "stub-%s $*; DB_PASSWORD_set=${DB_PASSWORD:+yes}"\n' $n > "$T/bin/$n"; chmod +x "$T/bin/$n"; done
printf '#!/bin/sh\ncat > "$FBCLIP"\n' > "$T/bin/xclip"; printf '#!/bin/sh\ncat "$FBCLIP"\n' > "$T/bin/xsel"; chmod +x "$T/bin/xclip" "$T/bin/xsel"
export FBCLIP="$T/clip.txt"
export PATH="$T/bin:$PATH"
[ "$(command -v ep)" = "$T/bin/ep" ] || { echo "envpin not from temp"; exit 9; }
PIDS=""
cleanup() { for p in $PIDS; do kill "$p" 2>/dev/null; done; sleep 1; case "$T" in /tmp/fbl.??????) rm -rf "$T";; esac; }
trap cleanup EXIT
OKN=0; FAILN=0
hdr() { echo; echo "=== $*"; }
mask() { sed -E 's/epk_[A-Za-z0-9_-]{8,}/epk_<redacted>/g; s#/tmp/fbl\.[A-Za-z0-9]{6}#<T>#g'; }
fresh() { # fresh <name> : brand-new HOME + server on a random port, client configured and logged in
  for p in $PIDS; do kill "$p" 2>/dev/null; done; PIDS=""; sleep 1
  export HOME="$T/home-$1"; mkdir -p "$HOME"; rm -f "$HOME/.fbignore"
  PORT=$((20000 + RANDOM % 15000)); export PORT
  W="$T/work-$1"; mkdir -p "$W"; cd "$W" || exit 9; case "$PWD" in /tmp/fbl.*/work-*) ;; *) echo "bad cwd"; exit 9;; esac
  ep server --port $PORT ${SRVARGS:-} > "$T/server-$1.out" 2> "$T/server-$1.err" & PIDS="$PIDS $!"
  for i in 1 2 3 4 5 6 7 8 9 10; do sleep 1; [ -f "$HOME/.envpin/data/admin-token.txt" ] && curl -s "http://127.0.0.1:$PORT/api/v1/health" | grep -q ok && break; done
  TOK=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt"); export TOK
  ep configure --host 127.0.0.1 --port $PORT --yes > /dev/null
  ENVPIN_TOKEN=$TOK ep login > /dev/null
  echo "[fresh $1: port $PORT, token len ${#TOK}]"
}
# xx <label> <stdin text or -> <command string>; runs in the current shell (so hook functions work), 20 s timeout via background watchdog
xx() {
  local label=$1 in=$2; shift 2
  echo; echo "--- [$label] \$ $*"
  local out rc
  if [ "$in" = "-" ]; then out=$(eval "$*" 2>&1 < /dev/null); rc=$?; else out=$(printf '%b' "$in" | eval "$*" 2>&1); rc=$?; fi
  printf '%s\n' "$out" | mask | head -${FBLINES:-12}
  echo "[rc=$rc]"
}
# exs: same but runs in the CURRENT shell (needed for load/unload/security hook functions)
exs() {
  local label=$1 in=$2; shift 2
  echo; echo "--- [$label] (current shell) \$ $*"
  if [ "$in" = "-" ]; then eval "$*" > "$T/o.txt" 2>&1 < /dev/null; else eval "$*" > "$T/o.txt" 2>&1 <<< "$(printf '%b' "$in")"; fi
  local rc=$?; mask < "$T/o.txt" | head -${FBLINES:-12}; echo "[rc=$rc]"
}
# xp <stdin text> <command string>: run in a real pty via script(1); output masked
xp() {
  local in=$1; shift
  echo; echo "--- [pty] \$ $*"
  { sleep 1; printf '%b' "$in" | while IFS= read -r l; do printf '%s
' "$l"; sleep 1; done; sleep 1; } | script -qec "$*" /dev/null 2>&1 | tr -d '' | mask | head -${FBLINES:-14}
  echo "[rc=${PIPESTATUS[1]}]"
}
