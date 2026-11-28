"""Drive `ep export` on a real pseudo-terminal (Linux). usage: pty_confirm.py <input|EOF|NONE> args...
Prints the terminal transcript and exit code. Needs the env from /tmp/qa15/env.sh."""
import os
import pty
import select
import sys
import time

inp = sys.argv[1]
args = [os.environ.get("ET_BIN", "/tmp/qa15/ep")] + sys.argv[2:]
pid, fd = pty.fork()
if pid == 0:
    os.execv(args[0], args)
buf = b""
sent = False
deadline = time.time() + 15
while time.time() < deadline:
    r, _, _ = select.select([fd], [], [], 0.5)
    if r:
        try:
            d = os.read(fd, 4096)
        except OSError:
            break
        if not d:
            break
        buf += d
    if not sent and inp != "NONE" and (b"?" in buf or b"[y/N]" in buf or b"(y/N)" in buf):
        time.sleep(0.2)
        if inp == "EOF":
            os.write(fd, b"\x04")
        else:
            os.write(fd, inp.encode() + b"\n")
        sent = True
    try:
        p, st = os.waitpid(pid, os.WNOHANG)
        if p:
            # drain
            try:
                while True:
                    r, _, _ = select.select([fd], [], [], 0.2)
                    if not r:
                        break
                    d = os.read(fd, 4096)
                    if not d:
                        break
                    buf += d
            except OSError:
                pass
            print(buf.decode(errors="replace"))
            print("EXIT", os.waitstatus_to_exitcode(st))
            sys.exit(0)
    except ChildProcessError:
        break
print(buf.decode(errors="replace"))
print("TIMEOUT")
os.kill(pid, 9)

