#!/usr/bin/env python3
"""QA (T11 round 3): probe NOT-protected variable names that bash/zsh themselves interpret.
For each candidate: store it as a secret on the real server, `ep load` it in a fresh interactive shell
(pty), then check: did code run (marker file)?  is the shell still alive/usable?  can `ep unload` still
remove it (the hook is a shell function, so variables that restrict functions would break recovery)?"""
import os, pty, sys, time, select, re, subprocess, shutil

sh = sys.argv[1]
Q = "/tmp/qa11"
MK = Q + "/markers"
os.makedirs(MK, exist_ok=True)
base = dict(os.environ, PATH=Q + "/bin:" + os.environ["PATH"], HOME=Q + "/lin/home",
            ENVPIN_CONFIG=Q + "/lin/server.yaml", ENVPIN_CLIENT_CONFIG=Q + "/lin/client.yaml")
for k in ("ENVPIN_SECURITY", "ENVPIN_LOADED", "ENVPIN_HOOK", "ENVPIN_TOKEN"):
    base.pop(k, None)
mk = lambda n: "%s/%s" % (MK, n)

COMMON = [
    ("EDITOR", "touch " + mk("pwn_editor")), ("VISUAL", "touch " + mk("pwn_visual")), ("FCEDIT", "touch " + mk("pwn_fcedit")),
    ("TMPDIR", "/nonexistent-dir"), ("histchars", "@^#"), ("HISTIGNORE", "*"), ("HISTSIZE", "0"),
    ("INPUTRC", "/tmp/qa11/inputrc"), ("TIMEFORMAT", "%R"), ("COLUMNS", "1"), ("LINES", "1"), ("LANG", "xx_XX.nope"),
    ("TERM", "dumb"), ("SHELL", "/bin/false"), ("MANPATH", "/nonexistent"), ("PAGER", "touch " + mk("pwn_pager")),
]
BASH = [
    ("FUNCNEST", "1"), ("FUNCNEST", "2"), ("BASH_XTRACEFD", "1"), ("BASH_XTRACEFD", "2"), ("IGNOREEOF", "1"), ("BASH_COMPAT", "31"),
    ("POSIXLY_CORRECT", "1"), ("FIGNORE", ".txt"), ("HOSTFILE", "/etc/passwd"), ("COMP_WORDBREAKS", "abc"), ("EXECIGNORE", "*"),
    ("auto_resume", "exact"), ("CHILD_MAX", "1"), ("HISTTIMEFORMAT", "%F"), ("BASH_LOADABLES_PATH", "/tmp"), ("PROMPT_DIRTRIM", "1"),
    ("HISTCONTROL", "ignoreboth"), ("OPTERR", "0"), ("GROUPS", "x"), ("BASH_ARGV0", "pwn"), ("TMPDIR", "/proc"),
    ("COPROC", "x"), ("MAPFILE", "x"), ("EPOCHSECONDS", "1"), ("SRANDOM", "1"),
]
ZSH = [
    ("STTY", "-a;touch " + mk("pwn_stty")), ("STTY", "-a"), ("KEYBOARD_HACK", "'"), ("MODULE_PATH", "/tmp/qa11/nomods"),
    ("PERIOD", "1"), ("WORDCHARS", "x"), ("KEYTIMEOUT", "0"), ("TMPPREFIX", "/nonexistent/x"), ("LOGCHECK", "1"),
    ("REPORTTIME", "0"), ("ZLE_REMOVE_SUFFIX_CHARS", "x"), ("HISTCHARS", "@^#"), ("ZSH_COMPDUMP", "/tmp/qa11/zcd"),
    ("precmd_functions", "touch " + mk("pwn_precmd")), ("preexec_functions", "touch " + mk("pwn_preexec")),
    ("chpwd_functions", "touch " + mk("pwn_chpwd")), ("periodic_functions", "x"), ("zshexit_functions", "touch " + mk("pwn_exit")),
    ("TRAPZERR", "touch " + mk("pwn_trap")), ("watch", "all"), ("WATCH", "all"), ("LISTMAX", "0"), ("ZSH_EXECUTION_STRING", "x"),
    ("SAVEHIST", "0"), ("PSVAR", "x"), ("psvar", "x"), ("mailpath", "x"), ("module_path", "/tmp"), ("ZLS_COLORS", "x"),
    ("HISTORY_IGNORE", "*"), ("DIRSTACKSIZE", "1"), ("LISTPROMPT", "$(touch " + mk("pwn_listprompt") + ")"),
    ("MENUPROMPT", "$(touch " + mk("pwn_menuprompt") + ")"), ("SELECTPROMPT", "$(touch " + mk("pwn_selprompt") + ")"),
    ("PS3_", "x"), ("ZBEEP", "x"), ("COMPLETION_WAIT", "x"),
]
cands = COMMON + (BASH if sh == "bash" else ZSH)

def run(cmd, inp=""):
    return subprocess.run(cmd, input=inp, text=True, env=base, capture_output=True)

def setsecret(k, v):
    run([Q + "/bin/ep", "-w", "dev", "secrets", "set", k, "--tag", "exo"], v + "\n")

def delsecret(k):
    run([Q + "/bin/ep", "-w", "dev", "secrets", "delete", k, "--yes"])

open(Q + "/inputrc", "w").write('"x": "touch %s\\n"\n' % mk("pwn_inputrc"))

def session(k):
    env = dict(base, PS1="QA$ ", PROMPT="QA$ ", TERM="dumb")
    env.pop(k, None)
    argv = ["bash", "--norc", "--noprofile", "-i"] if sh == "bash" else ["zsh", "-f", "-i"]
    pid, fd = pty.fork()
    if pid == 0:
        os.execvpe(argv[0], argv, env)
    buf = [b""]

    def pump(t):
        end = time.time() + t
        while time.time() < end:
            r, _, _ = select.select([fd], [], [], 0.1)
            if r:
                try:
                    d = os.read(fd, 8192)
                except OSError:
                    return False
                if not d:
                    return False
                buf[0] += d
        return True

    def send(s, t=0.8):
        os.write(fd, s.encode())
        return pump(t)

    pump(1.0)
    send('eval "$(ep shell init %s)"\n' % sh)
    if sh == "zsh":
        send("setopt prompt_subst\n", 0.4)
    buf[0] = b""
    send("ep -w dev load --tag exo\n", 2.5)
    loadout = buf[0].decode(errors="replace")
    send("\n", 0.5); send("\n", 0.5)
    buf[0] = b""
    send("echo ALIVE=$((20+22))\n", 0.8)
    alive = "ALIVE=42" in buf[0].decode(errors="replace")
    buf[0] = b""
    send("ep unload\n", 2.0)
    unl = buf[0].decode(errors="replace")
    send('echo "LOADED=<${ENVPIN_LOADED-gone}> V=<${%s-unset}>"\n' % k, 0.8)
    t = buf[0].decode(errors="replace")
    m = re.findall(r"LOADED=<([^>]*)> V=<([^>]*)>", t)
    recovered = bool(m) and m[-1][0] == "gone" and m[-1][1] == "unset"
    try:
        send("exit\n", 0.5)
        os.close(fd)
    except OSError:
        pass
    try:
        os.waitpid(pid, os.WNOHANG)
    except OSError:
        pass
    loaded = bool(re.search(r"Loaded 1 secret", loadout))
    skipped = bool(re.search(r"skipped %s:|already set" % re.escape(k), loadout))
    return loaded, skipped, alive, recovered

for k, v in cands:
    for f in os.listdir(MK):
        os.remove(os.path.join(MK, f))
    setsecret(k, v)
    loaded, skipped, alive, recovered = session(k)
    marks = sorted(os.listdir(MK))
    flag = ""
    if marks:
        flag = "  <== CODE RAN: %s" % marks
    elif loaded and (not alive or not recovered):
        flag = "  <== BREAKS SESSION (alive=%s unload_recovers=%s)" % (alive, recovered)
    print("%-22s %-28s loaded=%-5s skipped=%-5s alive=%-5s recovered=%-5s%s" % (k, v[:26], loaded, skipped, alive, recovered, flag))
    delsecret(k)
