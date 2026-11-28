#!/usr/bin/env bash
# T24 docs QA, Linux side (run inside WSL): bash /mnt/c/.../test/docs/lin-all.sh /mnt/c/.../etq24-linux
# Everything lives under one mktemp dir with its own HOME. Only PIDs this script starts are killed.
set -u
SRC=$1
T=$(mktemp -d /tmp/t24lin.XXXXXX)
case "$T" in /tmp/t24lin.??????) ;; *) echo "bad tmp"; exit 9;; esac
export HOME="$T/home"; mkdir -p "$HOME" "$T/bin" "$T/ed dir"
unset $(env | grep -o '^ENVPIN_[A-Z_]*') 2>/dev/null
cp "$SRC" "$T/bin/ep"; chmod +x "$T/bin/ep"
export PATH="$T/bin:$PATH"
PIDS=""
cleanup() { for p in $PIDS; do kill "$p" 2>/dev/null; done; sleep 1; case "$T" in /tmp/t24lin.??????) rm -rf "$T";; esac; }
trap cleanup EXIT
hdr() { echo; echo "=== $*"; }
PORT=$((20000 + RANDOM % 15000))
cd "$T"
hdr "server first run (stdout to file, not a tty)"
ep server --port $PORT > "$T/server.out" 2> "$T/server.err" & PIDS="$PIDS $!"
sleep 2
sed "s#$HOME#~#g" "$T/server.out"
echo "--- paths from install.md default-paths table"
for f in .envpin/envpin-server.yaml .envpin/data .envpin/data/envpin.db .envpin/data/admin-token.txt .envpin/master.key; do printf '%s ' "$f"; stat -c '%a' "$HOME/$f" 2>&1; done
grep -c 'admin_token=epk_' "$T/server.out" | sed 's/^/admin token in server.out (expect 0): /'
TOK=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
hdr "configure/login/ping/status"
printf '127.0.0.1\n%s\n' $PORT | ep configure
ENVPIN_TOKEN=$TOK ep login
ep ping; ep status; ep show version
stat -c '%a client config' "$HOME/.envpin/config.yaml"
grep -c "$TOK" "$HOME/.envpin/config.yaml" | sed 's/^/token stored in client config (1 expected): /'
ep workspace new dev; ep workspace select dev
hdr "hostile values via set (piped) and API"
set_val() { printf '%s' "$2" | ep secrets set "$1" --tag hostile >/dev/null; }
set_val Q_SINGLE "it's a 'test' value"
set_val Q_DOUBLE 'say "hello" there'
set_val Q_DOLLAR 'cost $HOME $(whoami) ${PATH}'
set_val Q_BACKTICK 'back`id`tick'
set_val Q_UNICODE 'värde-日本語-🔑-ok'
set_val Q_SEMI 'a;b&&c|d>e<f*g?h'
set_val Q_BACKSLASH 'back\\slash\n'
curl -s -X PUT -H "Authorization: Bearer $TOK" -H 'Content-Type: application/json' -d '{"value":"line1\nline2\nline3","type":"secret","sensitive":true,"tags":["hostile"]}' "http://127.0.0.1:$PORT/api/v1/workspaces/dev/items/Q_NEWLINE" -o /dev/null -w 'newline put: %{http_code}\n'
ep secrets set LOG_LEVEL debug --plain --tag backend >/dev/null
ep secrets set DB_PASSWORD 'p@ss-w0rd-long-enough' --tag backend --tag postgres >/dev/null
ep show --tag hostile
for SH in bash zsh; do
  hdr "$SH: hook load/unload/security/run"
  cat > "$T/hook-$SH.sh" <<'INNER'
eval "$(ep shell init SHELLNAME)"
ep load --tag hostile --verbose
printf '[%s]\n' "$Q_SINGLE" "$Q_DOUBLE" "$Q_DOLLAR" "$Q_BACKTICK" "$Q_UNICODE" "$Q_SEMI" "$Q_BACKSLASH" "$Q_NEWLINE"
echo "LOADED=$ENVPIN_LOADED"
ep unload
echo "after unload Q_SINGLE=[${Q_SINGLE-unset}] LOADED=[${ENVPIN_LOADED-unset}]"
ep -w dev load --tag backend --tag postgres
echo "DB_PASSWORD set: ${DB_PASSWORD:+yes}"; ep unload
ep security
ep security off --yes
ep secrets get DB_PASSWORD
ep security on
ep secrets get DB_PASSWORD
ep security off <<< y
echo "after <<< y: ENVPIN_SECURITY=${ENVPIN_SECURITY-unset}"
ep security on
echo "-- run"; command -v base64; echo "PATH=$PATH" | cut -c1-80
ep run --tag backend -- sh -c 'echo "pw=$DB_PASSWORD lvl=$LOG_LEVEL"'
ep run --tag backend sh -c 'echo "nodash pw=$DB_PASSWORD"'
ep run -- sh -c 'exit 7'; echo "exit=$?"
ep run -- no-such-cmd-xyz; echo "exit=$?"
ep run -- sh -c 'echo "b64:$(printf %s "$DB_PASSWORD" | base64)"'
echo "-- load protection"
PATH_BEFORE=$PATH
ep secrets set PATH /tmp/evil --tag prot >/dev/null; ep secrets set ENVPIN_X v1234567890 --tag prot >/dev/null; ep secrets set HOME /tmp/x --tag prot >/dev/null
ep load --tag prot; [ "$PATH" = "$PATH_BEFORE" ] && echo "PATH unchanged"
INNER
  sed -i "s/SHELLNAME/$SH/" "$T/hook-$SH.sh"
  $SH "$T/hook-$SH.sh" 2>&1
done
hdr "bash: pipeline subshell warning (L10 / doc claim)"
bash -c 'eval "$(ep shell init bash)"; echo y | ep security off; echo "SEC=${ENVPIN_SECURITY-unset}"' 2>&1
hdr "completion"
bash -c 'source <(ep completion bash); type _envpin >/dev/null 2>&1 && echo bash-completion-ok'
zsh -c 'autoload -U compinit; compinit -u -d "$HOME/.zcd" 2>/dev/null; source <(ep completion zsh); echo zsh-source-rc=$?' 2>&1 | tail -3
hdr "import/export 50-line roundtrip + docs examples"
mkdir -p "$T/files"; cd "$T/files"
for i in $(seq 1 50); do echo "IMP_KEY_$i=value-$i-abcdef"; done > big.env
ep workspace new imp >/dev/null
ep -w imp import big.env
ep -w imp export --yes -o out.env >/dev/null; grep -c '^IMP_KEY' out.env
diff <(grep '^IMP_KEY' big.env | sort) <(grep '^IMP_KEY' out.env | sort) && echo roundtrip-identical
stat -c '%a out.env' out.env
ep -w imp export --yes -o out.env; echo "exit=$?"
ep -w imp export --yes -o out.env --force | tail -1
ep export 2>&1 </dev/null | tail -2
hdr "backup/restore"
ENVPIN_BACKUP_PASSPHRASE='backup-pass-1' ep backup -o "$T/files/n.etb"; stat -c '%a n.etb' n.etb
ENVPIN_BACKUP_PASSPHRASE='backup-pass-1' ep restore "$T/files/n.etb" --yes; ep ping | tail -1
hdr "agent flow (Route B) with run-only token"
ep workspace new ai-agent >/dev/null; ep user add ai-agent; ep user grant ai-agent ai-agent --read
printf '%s' 'agent-db-secret-9' | ep -w ai-agent secrets set DB_PASSWORD >/dev/null
printf '%s' 'agent-stripe-key-9' | ep -w ai-agent secrets set STRIPE_KEY --tag stripe >/dev/null
ep -w ai-agent secrets set LOG_LEVEL verbose --plain --tag backend >/dev/null
AGENT=$(ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label "claude-code laptop" | grep -o 'epk_[A-Za-z0-9_-]*')
( export ENVPIN_TOKEN=$AGENT; export ENVPIN_WORKSPACE=ai-agent
  ep run --tag backend -- sh -c 'echo "lvl=$LOG_LEVEL"'
  ep run -- sh -c 'echo "$DB_PASSWORD $STRIPE_KEY"'
  ep run -- sh -c 'echo "$ENVPIN_TOKEN" | cut -c1-30'
  ep secrets get DB_PASSWORD; ep show; ep export --yes
  ENVPIN_SERVER=http://127.0.0.1:$PORT ep ping | tail -1 )
hdr "notes + EDITOR with args and spaces"
cat > "$T/ed dir/ed.sh" <<'INNER'
#!/bin/sh
echo "ARGS: $*" >> "$EDLOG"
for last; do :; done
echo "edited-by-fake" >> "$last"
INNER
chmod +x "$T/ed dir/ed.sh"; cp "$T/ed dir/ed.sh" "$T/bin/fakeed"
export EDLOG="$T/edlog.txt"
EDITOR="fakeed --wait" ep notes add ideas
EDITOR="'$T/ed dir/ed.sh' --flag value" ep notes add "spaced note" --tag ops
EDITOR="\"$T/ed dir/ed.sh\" -x" ep notes edit ideas
EDITOR="$T/ed dir/ed.sh" ep notes add "unquoted"
EDITOR="$T/ed dir/ed.sh --wait" ep notes edit ideas; echo "exit=$?"
VISUAL="fakeed --visual" EDITOR=nonexist ep notes edit ideas
sed "s#/tmp/t24lin.[A-Za-z0-9]*#TMP#g" "$EDLOG"
ls /tmp/envpin-note* 2>/dev/null | wc -l | sed 's/^/leftover note temp files: /'
ep show --type note
hdr "copy with FAKE xclip (not the real clipboard)"
cat > "$T/bin/xclip" <<'INNER'
#!/bin/sh
F="$(dirname "$0")/../fakeclip.txt"
case "$*" in *-in*) cat > "$F";; *-out*) cat "$F" 2>/dev/null;; esac
INNER
chmod +x "$T/bin/xclip"
DISPLAY=:99 ep copy DB_PASSWORD
echo "fake clipboard now: $(cat "$T/fakeclip.txt")"
echo "(waiting 22s for the auto-clear helper)"; sleep 22
echo "fake clipboard after 22s: [$(cat "$T/fakeclip.txt")]"
hdr "audit (no values)"
curl -s -H "Authorization: Bearer $TOK" "http://127.0.0.1:$PORT/api/v1/audit?limit=1000" > "$T/audit.json"
python3 - "$T/audit.json" <<'PY'
import json,sys
d=json.load(open(sys.argv[1]));ev=d['events']
print(len(ev),'events')
for e in ev:
    if e['action'] in ('reveal','copy','clipboard') or 'copy' in e['action']: print(e['action'],e['result'],e.get('key'),e.get('detail'),e.get('token_label'))
print(sorted(set(e['action'] for e in ev)))
txt=open(sys.argv[1]).read()
for v in ['p@ss-w0rd-long-enough','agent-db-secret-9','edited-by-fake','backup-pass-1']:
    print('value in audit?',v, v in txt)
PY
hdr "values on disk (client side)"
grep -rl -e 'p@ss-w0rd-long-enough' -e 'agent-db-secret-9' -e 'edited-by-fake' "$HOME/.envpin" 2>/dev/null | sed "s#$HOME#~#g"
hdr "server install --dry-run"
ep server install --dry-run 2>&1 | sed "s#$HOME#~#g" | head -30
hdr "rekey (stop server first, per install.md)"
kill $(echo $PIDS | awk '{print $1}'); PIDS=""; sleep 2
ENVPIN_NEW_MASTER_PASSWORD='use-a-long-passphrase' ep server rekey --to password; echo "exit=$?"
ENVPIN_MASTER_PASSWORD='use-a-long-passphrase' ep server --port $PORT > "$T/server2.out" 2>&1 & PIDS="$!"; sleep 2; head -4 "$T/server2.out" | sed "s#$HOME#~#g"
ep ping | head -1
kill $PIDS; PIDS=""; sleep 2
ENVPIN_MASTER_PASSWORD=wrongwrong ep server --port $((PORT+1)) 2>&1 | head -3
ENVPIN_MASTER_PASSWORD='use-a-long-passphrase' ep server rekey --to keyfile --key-file "$T/newkey/master.key"; echo "exit=$?"
ENVPIN_UNLOCK_KEY_FILE="$T/newkey/master.key" ep server --port $PORT > "$T/server3.out" 2>&1 & PIDS="$!"; sleep 2
ep ping | head -1; ep -w dev show --tag hostile | head -3
kill $PIDS; PIDS=""; sleep 1
hdr "non-loopback without TLS refuses; with TLS + CIDR"
ep server --address 0.0.0.0 --port $((PORT+2)) 2>&1 | head -3
ENVPIN_UNLOCK_KEY_FILE="$T/newkey/master.key" ep server --address 0.0.0.0 --tls --allowed-cidrs 10.0.0.0/8 --port $((PORT+3)) > "$T/server4.out" 2>&1 & PIDS="$!"; sleep 3
sed "s#$HOME#~#g" "$T/server4.out" | head -8
curl -sk -o /dev/null -w 'https from loopback (allowed): %{http_code}\n' https://127.0.0.1:$((PORT+3))/api/v1/health
WSLIP=$(hostname -I | awk '{print $1}')
curl -sk -m 5 -o /dev/null -w "https from non-loopback IP $WSLIP (CIDR 10.0.0.0/8 only): %{http_code}\n" https://$WSLIP:$((PORT+3))/api/v1/health
ep configure --host 127.0.0.1 --port $((PORT+3)) --yes
ep ping | head -3
grep -i tls_fingerprint "$HOME/.envpin/config.yaml" | cut -c1-40
hdr "done"
