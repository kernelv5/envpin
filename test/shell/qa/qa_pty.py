#!/usr/bin/env python3
"""QA (T11): drive an INTERACTIVE bash/zsh (real pty) through the hook:
hidden-input prompt of a passthrough command, the security-off [y/N] prompt, completion."""
import os, pty, sys, time, select, re

sh = sys.argv[1]
Q = "/tmp/qa11"
env = dict(os.environ, PATH=Q + "/bin:" + os.environ["PATH"], HOME=Q + "/lin/home",
           ENVPIN_CONFIG=Q + "/lin/server.yaml", ENVPIN_CLIENT_CONFIG=Q + "/lin/client.yaml",
           PS1="QA$ ", PROMPT="QA$ ", TERM="dumb")
for k in ("ENVPIN_SECURITY", "ENVPIN_LOADED", "ENVPIN_HOOK", "ENVPIN_TOKEN"):
    env.pop(k, None)
argv = ["bash", "--norc", "--noprofile", "-i"] if sh == "bash" else ["zsh", "-f", "-i"]
pid, fd = pty.fork()
if pid == 0:
    os.execvpe(argv[0], argv, env)
buf = b""

def read_until(pat, timeout=15):
    global buf
    end = time.time() + timeout
    while time.time() < end:
        if re.search(pat, buf.decode(errors="replace")):
            return True
        r, _, _ = select.select([fd], [], [], 0.2)
        if r:
            try:
                d = os.read(fd, 4096)
            except OSError:
                return False
            if not d:
                return False
            buf += d
    return False

def send(s):
    os.write(fd, s.encode())

def mark():
    global buf
    buf = b""

results = []
def check(name, ok, detail=""):
    results.append(ok)
    print(("PASS " if ok else "FAIL ") + name + ("" if ok else " -- " + detail))

read_until(r"QA\$ ")
mark(); send('eval "$(ep shell init %s)"\n' % sh); read_until(r"QA\$ ")
# 1. interactive hidden prompt through passthrough
mark(); send("ep -w dev secrets set TTYKEY --tag t9\n")
got = read_until(r"(?i)value|secret.*:")
check("tty: 'secrets set' prompts through the hook", got, buf.decode(errors="replace"))
send("tty-secret-777\n"); read_until(r"Confirm value", 5); send("tty-secret-777\n"); ok = read_until(r"QA\$ ")
out = buf.decode(errors="replace")
check("tty: typed value is not echoed", "tty-secret-777" not in out.replace("\r", "").split("\n", 1)[-1] if ok else False, out)
print("   transcript:", out.replace("\r", "").strip().replace("\n", " | ")[:200])
# 2. security off with a real tty confirmation
mark(); send("ep security off\n"); got = read_until(r"\[y/N\]")
check("tty: security off shows warning + [y/N] prompt", got and "WARNING" in buf.decode(errors="replace"), buf.decode(errors="replace"))
send("y\n"); read_until(r"QA\$ ")
mark(); send('echo SEC=[$ENVPIN_SECURITY]\n'); read_until(r"SEC=\[off\]")
check("tty: answering y sets ENVPIN_SECURITY=off in the interactive shell", "SEC=[off]" in buf.decode(errors="replace"), buf.decode(errors="replace"))
read_until(r"QA\$ ")
mark(); send("ep -w dev secrets get TTYKEY\n"); read_until(r"QA\$ ")
check("tty: get shows clear value while off", "tty-secret-777" in buf.decode(errors="replace").split("\n", 1)[-1], buf.decode(errors="replace"))
mark(); send("ep security on\n"); read_until(r"QA\$ ")
mark(); send("ep -w dev secrets get TTYKEY\n"); read_until(r"QA\$ ")
check("tty: masked after security on", "tty-secret-777" not in buf.decode(errors="replace").split("\n", 1)[-1], buf.decode(errors="replace"))
# 3. load in the interactive shell, then Ctrl-C at the confirm prompt
mark(); send("ep -w dev load --tag a --tag b\n"); read_until(r"QA\$ ")
out = buf.decode(errors="replace")
check("tty: load prints the count line", 'Loaded 7 secrets from workspace "dev".' in out, out)
mark(); send("echo N=$(env | grep -c '^AB_')\n"); read_until(r"N=\d+\r?\nQA\$ ")
check("tty: 7 AB_ vars exported in interactive shell", "N=7" in buf.decode(errors="replace"), buf.decode(errors="replace"))
mark(); send("ep unload\n"); read_until(r"QA\$ ")
mark(); send("ep security off\n"); read_until(r"\[y/N\]"); send("\x03"); time.sleep(0.5)
mark(); send('echo "SEC2=<${ENVPIN_SECURITY}> HOOK=<${ENVPIN_HOOK}>"\n'); read_until(r"SEC2=<[^$]*> HOOK=<[^$]*>")
t = buf.decode(errors="replace")
check("tty: Ctrl-C at prompt leaves masking on and no ENVPIN_HOOK left", "SEC2=<> HOOK=<>" in t, t)
# 4. bash completion alongside the hook (real TAB)
if sh == "bash":
    mark(); send(". /usr/share/bash-completion/bash_completion\n"); read_until(r"QA\$ ")
    mark(); send('source <(ep completion bash)\n'); read_until(r"QA\$ ")
    mark(); send("envpin sec\t\t"); time.sleep(1.5); read_until(r"secur", 3)
    t = buf.decode(errors="replace")
    check("tty: bash TAB completion works with the hook (ep sec<TAB><TAB>)", "secrets" in t and "security" in t, t)
    send("\x15")
send("exit\n"); time.sleep(0.3)
sys.exit(0 if all(results) else 1)
