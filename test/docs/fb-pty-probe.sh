#!/usr/bin/env bash
# fb: probe how to drive a pty prompt in WSL. usage: bash fb-pty-probe.sh <envpin-linux>
SELF=$(dirname "$(readlink -f "$0")")
. "$SELF/fb-lin-lib.sh" "$1" || exit 9; [ -n "${T:-}" ] || exit 9; cd "$T" || exit 9
fresh p
echo "--- A: script with delayed input, 10s timeout"
{ sleep 2; echo "ptyval-9999"; sleep 3; } | timeout 10 script -qec "ep secrets set DB_PASSWORD" /dev/null; echo "rc=$?"
echo "--- B: python pty"
timeout 20 python3 - <<'PY'
import pty, os, time, select
pid, fd = pty.fork()
if pid == 0:
    os.execvp("ep", ["ep", "secrets", "set", "DB_PASSWORD2"])
buf = b""
def rd(t=2):
    global buf
    end = time.time() + t
    while time.time() < end:
        r, _, _ = select.select([fd], [], [], 0.2)
        if r:
            try: d = os.read(fd, 4096)
            except OSError: return
            if not d: return
            buf += d
rd(2); os.write(fd, b"ptyval-8888\n"); rd(3)
print(buf.decode(errors="replace"))
PY
