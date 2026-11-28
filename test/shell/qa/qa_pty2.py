#!/usr/bin/env python3
"""QA (T11 round 2): residual-risk probe. Are there variables NOT on the protected list that make an
INTERACTIVE shell run code after `ep load`?  bash: MAILPATH message expansion; zsh: RPROMPT/PROMPT2
(with prompt_subst, as oh-my-zsh sets).  Markers are files in /tmp/qa11/markers."""
import os, pty, sys, time, select, re, subprocess

sh = sys.argv[1]
Q = "/tmp/qa11"
MK = Q + "/markers"
os.makedirs(MK, exist_ok=True)
for f in os.listdir(MK):
    os.remove(os.path.join(MK, f))
base = dict(os.environ, PATH=Q + "/bin:" + os.environ["PATH"], HOME=Q + "/lin/home",
            ENVPIN_CONFIG=Q + "/lin/server.yaml", ENVPIN_CLIENT_CONFIG=Q + "/lin/client.yaml")
for k in ("ENVPIN_SECURITY", "ENVPIN_LOADED", "ENVPIN_HOOK", "ENVPIN_TOKEN"):
    base.pop(k, None)

def setsecret(k, v):
    subprocess.run([Q + "/bin/ep", "-w", "dev", "secrets", "set", k, "--tag", "res"], input=v + "\n",
                   text=True, env=base, capture_output=True)

def delsecret(k):
    subprocess.run([Q + "/bin/ep", "-w", "dev", "secrets", "delete", k, "--yes"], input="", text=True, env=base,
                   capture_output=True)

secrets = {
    "RPROMPT": "$(touch %s/pwn_rprompt)" % MK,
    "PROMPT2": "$(touch %s/pwn_prompt2)" % MK,
    "MAILPATH": "%s/mailfile?$(touch %s/pwn_mail)" % (Q, MK),
    "MAILCHECK": "0",
    "EDITOR": "touch %s/pwn_editor" % MK,
    "GIT_SSH_COMMAND": "touch %s/pwn_gitssh" % MK,
    "HOME": "/tmp/evil-home",
    "XDG_CONFIG_HOME": "/tmp/evil-xdg",
}
for k, v in secrets.items():
    setsecret(k, v)
open(Q + "/mailfile", "w").write("old\n")
env = dict(base, PS1="QA$ ", PROMPT="QA$ ", TERM="dumb")
argv = ["bash", "--norc", "--noprofile", "-i"] if sh == "bash" else ["zsh", "-f", "-i"]
pid, fd = pty.fork()
if pid == 0:
    os.execvpe(argv[0], argv, env)
buf = b""

def read_until(pat, timeout=10):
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
            buf += d
    return False

def send(s):
    os.write(fd, s.encode())

read_until(r"QA\$ ")
send('eval "$(ep shell init %s)"\n' % sh); time.sleep(1)
if sh == "zsh":
    send("setopt prompt_subst\n"); time.sleep(0.5)
send("ep -w dev load --tag res\n"); time.sleep(3)
out = buf.decode(errors="replace")
loaded = re.findall(r"Loaded (\d+) secrets?", out)
warned = re.findall(r"skipped (\w+):", out)
print("load output:", loaded, "skipped:", warned)
send("echo \"E=$EDITOR G=$GIT_SSH_COMMAND H=$HOME X=$XDG_CONFIG_HOME\"\n"); time.sleep(0.5)
os.utime(Q + "/mailfile", None); open(Q + "/mailfile", "a").write("new mail\n")
send("\n"); time.sleep(1.5); send("\n"); time.sleep(1.5)
send("exit\n"); time.sleep(0.5)
print("markers created:", sorted(os.listdir(MK)))
print(re.findall(r"E=.* X=\S*", buf.decode(errors="replace"))[-1:])
for k in secrets:
    delsecret(k)
