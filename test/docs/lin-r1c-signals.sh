#!/usr/bin/env bash
# T24 QA 1c: cli.md exit-code/signal claims for `ep run` (Linux). usage (WSL): bash lin-r1c-signals.sh <envpin-linux>
set -u
SRC=$1
T=$(mktemp -d /tmp/t24c.XXXXXX); case "$T" in /tmp/t24c.??????) ;; *) exit 9;; esac
export HOME="$T/home"; mkdir -p "$HOME" "$T/bin"
unset $(env | grep -o '^ENVPIN_[A-Z_]*') 2>/dev/null
cp "$SRC" "$T/bin/ep"; chmod +x "$T/bin/ep"; export PATH="$T/bin:$PATH"
PIDS=""; cleanup() { for p in $PIDS; do kill "$p" 2>/dev/null; done; sleep 1; case "$T" in /tmp/t24c.??????) rm -rf "$T";; esac; }; trap cleanup EXIT
PORT=$((20000 + RANDOM % 15000))
ep server --port $PORT > "$T/s.out" 2>&1 & PIDS=$!
sleep 2
TOK=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
printf '127.0.0.1\n%s\n' $PORT | ep configure >/dev/null; ENVPIN_TOKEN=$TOK ep login >/dev/null
printf '%s' 'sig-secret-1234' | ep secrets set SIGSEC >/dev/null
ep run -- sh -c 'exit 7'; echo "exit 7 -> $?"
ep run -- no-such-cmd; echo "not found -> $?"
ep run -- /tmp; echo "dir -> $?"
ep run -- sh -c 'kill -9 $$'; echo "child SIGKILLs itself -> $? (doc: 128+9=137)"
for SIG in TERM INT HUP QUIT; do
  ep run -- sh -c "trap 'echo child-got-$SIG; exit 4$([ $SIG = TERM ] && echo 2 || echo 3)' $SIG; echo ready; while true; do sleep 0.2; done" > "$T/o.$SIG" 2>&1 & P=$!
  sleep 2; kill -$SIG $P; wait $P; echo "SIG$SIG to ep run -> exit $? ; child said: $(tr '\n' ' ' < "$T/o.$SIG")"
done
echo "-- Ctrl+C-like: SIGINT to process group is not testable without a tty (NOT RUN)"
