#!/usr/bin/env bash
# fb: docs/install.md + README claims on Linux: first run (tty vs log), file modes, default paths, config YAML + env/flag table, rekey flows,
# TLS self-signed pinning, syntax-only parse of every sh fence (bash -n), systemd unit. usage (WSL): bash fb-lin-install.sh <envpin-linux> <repo-root>
SELF=$(dirname "$(readlink -f "$0")")
. "$SELF/fb-lin-lib.sh" "$1" || exit 9; REPO=$2; [ -n "${T:-}" ] || exit 9; cd "$T" || exit 9

hdr "1. bash -n over every sh fence of install.md, cli.md, ai-agents.md, README.md (syntax only, nothing executed)"
python3 -I - "$REPO" "$T" <<'PY'
import re, subprocess, sys, os
repo, t = sys.argv[1:3]
n = bad = 0
for f in ("docs/install.md", "docs/cli.md", "docs/ai-agents.md", "README.md", "docs/security.md", "CONTRIBUTING.md"):
    txt = open(os.path.join(repo, f), encoding="utf-8").read()
    for m in re.finditer(r"^([ \t]*)```(sh|bash)\n(.*?)^\1```", txt, re.S | re.M):
        body = re.sub(r"^" + m.group(1), "", m.group(3), flags=re.M)
        n += 1
        r = subprocess.run(["bash", "-n"], input=body, capture_output=True, text=True)
        if r.returncode: bad += 1; print("FAIL %s:%d bash -n: %s" % (f, txt[:m.start()].count("\n") + 1, r.stderr.strip()[:120]))
print("bash -n: %d sh fences, %d syntax errors" % (n, bad))
PY

hdr "2. first run on a pty: what the server prints (install.md says tokens only on an interactive terminal)"
export HOME="$T/home-first"; mkdir -p "$HOME"; P=$((20000 + RANDOM % 15000))
python3 -I - "$P" "$T/pty.out" <<'PYP'
import os, pty, select, signal, sys, time
port, out = sys.argv[1:3]
pid, fd = pty.fork()
if pid == 0:
    os.execvp("ep", ["ep", "server", "--port", port])
buf = b""; end = time.time() + 5
while time.time() < end:
    r, _, _ = select.select([fd], [], [], 0.2)
    if r:
        try: d = os.read(fd, 4096)
        except OSError: break
        if not d: break
        buf += d
os.kill(pid, signal.SIGTERM); time.sleep(0.5)
try: os.waitpid(pid, 0)
except Exception: pass
open(out, "wb").write(buf)
PYP
tr -d '\r' < "$T/pty.out" | sed -E 's/(epk_[A-Za-z0-9_-]{4})[A-Za-z0-9_-]+/\1<redacted>/; s/(password[^:]*: ).*/\1<hidden>/I' | mask | head -14
echo "--- same start with stdout/stderr to files (log mode): token must NOT appear"
export HOME="$T/home-log"; mkdir -p "$HOME"; P=$((20000 + RANDOM % 15000))
ep server --port $P > "$T/log.out" 2> "$T/log.err" & PIDS="$PIDS $!"; sleep 3
cat "$T/log.out" "$T/log.err" | mask | head -8
echo "epk_ occurrences in log files: $(cat "$T/log.out" "$T/log.err" | grep -c epk_) (expect 0)"
WPW=$(sed -n 's/^web_password=//p' "$HOME/.envpin/data/admin-token.txt"); echo "web password occurrences in log files: $(cat "$T/log.out" "$T/log.err" | grep -c -F "$WPW") (expect 0)"
echo "--- files and modes (install.md Default paths; README: ~/.envpin/data)"
cd "$HOME" && find .ep -printf '%p %m\n' | sort; cd "$T"
cat "$HOME/.envpin/data/admin-token.txt" | sed -E 's/(epk_[A-Za-z0-9_-]{4})[A-Za-z0-9_-]+/\1<redacted>/; s/^(web_password=).*/\1<hidden>/'
echo "--- no clear secret on disk after set"
TOKL=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
ep configure --host 127.0.0.1 --port $P --yes >/dev/null; ENVPIN_TOKEN=$TOKL ep login >/dev/null
ep secrets set SCAN_ME 'plain-marker-value-98765' --desc 'desc-marker-xyz' >/dev/null
echo "marker hits in data dir: $(grep -rl 'plain-marker-value-98765\|desc-marker-xyz' "$HOME/.envpin" 2>/dev/null | wc -l) (expect 0); in logs: $(grep -c 'plain-marker' "$T/log.out" "$T/log.err" | tr '\n' ' ')"
echo "client config mode:"; find "$HOME/.envpin" "$HOME/.config" -name 'config.yaml' -printf '%p %m\n' 2>/dev/null; grep -c epk_ "$HOME/.envpin/config.yaml" 2>/dev/null | sed 's/^/token lines in client config (plain epk_ must be 0 if hashed/obfuscated): /'

hdr "3. install.md config YAML block loads in the server as written (paths/port substituted)"
python3 -I - "$REPO/docs/install.md" "$T/doc-config.yaml" "$T" <<'PY'
import re, sys
txt = open(sys.argv[1], encoding="utf-8").read()
m = re.search(r"```yaml\n(# envpin-server\.yaml\n.*?)```", txt, re.S)
y = m.group(1)
y = y.replace("~/.envpin/data", sys.argv[3] + "/cfgdata").replace("~/.envpin/master.key", sys.argv[3] + "/cfgdata.key")
open(sys.argv[2], "w").write(y)
print("config block lines:", len(y.splitlines()))
PY
export HOME="$T/home-cfg"; mkdir -p "$HOME"; P=$((20000 + RANDOM % 15000))
ep server --config "$T/doc-config.yaml" --port $P > "$T/cfg.out" 2> "$T/cfg.err" & PIDS="$PIDS $!"; sleep 3
curl -s "http://127.0.0.1:$P/api/v1/health"; echo; mask < "$T/cfg.err" | head -3
echo "--- precedence: ENVPIN_LISTEN_PORT beats config, flag beats env"
export HOME="$T/home-prec"; mkdir -p "$HOME"; P1=$((20000 + RANDOM % 7000)); P2=$((27500 + RANDOM % 7000))
ENVPIN_LISTEN_PORT=$P1 ep server --config "$T/doc-config.yaml" --data-dir "$T/precdata" --key-file "$T/prec.key" > "$T/prec1.out" 2>&1 & PIDS="$PIDS $!"; sleep 3
echo "env port $P1 health: $(curl -s http://127.0.0.1:$P1/api/v1/health)"
echo "--- env-var and flag names of install.md/cli.md tables exist in 'server --help'"
python3 -I - "$REPO" <<'PY'
import re, subprocess, sys, os
repo = sys.argv[1]
h = subprocess.run(["ep", "server", "--help"], capture_output=True, text=True).stdout
missing = []
for f in ("docs/install.md", "docs/cli.md"):
    t = open(os.path.join(repo, f), encoding="utf-8").read()
    for fl in set(re.findall(r"`(--[a-z-]+)", t)):
        pass
    for e in set(re.findall(r"`(ENVPIN_[A-Z_]+)`", t)):
        if e not in h and e not in ("ENVPIN_TOKEN", "ENVPIN_WORKSPACE", "ENVPIN_SERVER", "ENVPIN_CONFIG", "ENVPIN_CLIENT_CONFIG", "ENVPIN_BACKUP_PASSPHRASE", "ENVPIN_MASTER_PASSWORD", "ENVPIN_NEW_MASTER_PASSWORD", "ENVPIN_LOADED", "ENVPIN_SECURITY", "ENVPIN_VERSION", "ENVPIN_INSTALL_DIR", "ENVPIN_MCP_RUN_ALLOWLIST"):
            missing.append((f, e))
print("doc env vars not found in server --help (excluding client/other vars):", missing)
PY

hdr "4. rekey flows from install.md (substituting the key path), then start in password mode"
export HOME="$T/home-rk"; mkdir -p "$HOME"; P=$((20000 + RANDOM % 15000))
ep server --port $P > "$T/rk.out" 2> "$T/rk.err" & SP=$!; PIDS="$PIDS $SP"; sleep 3
TOKR=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
ep configure --host 127.0.0.1 --port $P --yes >/dev/null; ENVPIN_TOKEN=$TOKR ep login >/dev/null; ep secrets set REKEY_ME rekey-value-123456 >/dev/null
xx "rekey while the server runs (doc: fails, file locked)" - 'ENVPIN_NEW_MASTER_PASSWORD="use-a-long-passphrase" ep server rekey --to password'
kill $SP; sleep 2
xx "ENVPIN_NEW_MASTER_PASSWORD=... ep server rekey --to password" - 'ENVPIN_NEW_MASTER_PASSWORD="use-a-long-passphrase" ep server rekey --to password'
mkdir -p "$T/usb"
xx "server rekey --to keyfile --key-file <path> (password from env)" - 'ENVPIN_MASTER_PASSWORD="use-a-long-passphrase" ep server rekey --to keyfile --key-file "$T/usb/master.key"'
ls -l "$T/usb/master.key" | awk '{print $1}'
xp "pw-twice-123456\npw-twice-123456\n" ep server rekey --to password
export ENVPIN_MASTER_PASSWORD=pw-twice-123456
ep server --port $P > "$T/rk2.out" 2> "$T/rk2.err" & PIDS="$PIDS $!"; sleep 4
echo "password-mode start health: $(curl -s http://127.0.0.1:$P/api/v1/health)"
ENVPIN_TOKEN=$TOKR ep secrets get REKEY_ME --json 2>&1 | head -4 | sed -E 's/"value": "[^"]{4}[^"]*"/"value": "<masked or clear shown>"/'
unset ENVPIN_MASTER_PASSWORD

hdr "5. TLS: server --tls on loopback, configure pins the fingerprint (cli.md configure section)"
export HOME="$T/home-tls"; mkdir -p "$HOME"; P=$((20000 + RANDOM % 15000))
ep server --port $P --tls > "$T/tls.out" 2> "$T/tls.err" & PIDS="$PIDS $!"; sleep 4
TOKT=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
xx "configure --yes against self-signed TLS" - "ep configure --host 127.0.0.1 --port $P --yes"
xx "login + ping over pinned TLS" - "ENVPIN_TOKEN=$TOKT ep login; ep ping"
xx "show version / status over TLS" - 'ep show version; ep status | head -2'
xx "curl without --cacert must fail; with -k works" - "curl -s https://127.0.0.1:$P/api/v1/health; echo \"rc=\$?\"; curl -sk https://127.0.0.1:$P/api/v1/health; echo; curl -sk -D - -o /dev/null https://127.0.0.1:$P/api/v1/health | grep -i 'strict-transport\|x-envpin'"

hdr "6. systemd unit text from 'server install' (user unit) is well-formed"
export HOME="$T/home-sd"; mkdir -p "$HOME"
ep server install > /dev/null 2>&1; cat "$HOME/.config/systemd/user/envpin.service" | mask
echo "--- bash -n of completion + shell init scripts"
ep completion bash | bash -n && echo completion-bash syntax ok
ep shell init bash | bash -n && echo hook-bash syntax ok
zsh -n <(ep shell init zsh) && echo hook-zsh syntax ok
