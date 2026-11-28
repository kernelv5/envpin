#!/usr/bin/env bash
# T24 QA 1c: SIGINT forwarding by `ep run` (bg jobs ignore SIGINT, so a python launcher restores the default first). usage (WSL): bash lin-r1c-sigint.sh <envpin-linux>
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
printf '%s\n' 127.0.0.1 $PORT | ep configure >/dev/null 2>&1; ENVPIN_TOKEN=$TOK ep login >/dev/null
setsid -w python3 - "$T" <<'PY'
import os,signal,subprocess,sys,time
T=sys.argv[1]
def pre(): signal.signal(signal.SIGINT, signal.SIG_DFL)
for name in ("INT","TERM"):
    sig=getattr(signal,"SIG"+name)
    p=subprocess.Popen(["ep","run","--","sh","-c","grep -E 'SigIgn|SigCgt' /proc/$$/status; trap 'echo child-got-%s; exit 44' %s; echo ready; while true; do sleep 0.2; done" % (name,name)],stdout=open(T+"/o."+name,"w"),stderr=subprocess.STDOUT,preexec_fn=pre)
    time.sleep(2)
    me=[l for l in open("/proc/%d/status"%p.pid) if l.startswith(("SigIgn","SigCgt"))]
    p.send_signal(sig)
    try: rc=p.wait(timeout=8)
    except Exception: p.kill(); rc="TIMEOUT(killed)"
    print("SIG"+name,"to ep run -> exit",rc,"; ep run:",[x.strip() for x in me],"; child said:",open(T+"/o."+name).read().split())
PY
