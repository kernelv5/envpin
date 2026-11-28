#!/usr/bin/env python3
"""QA: signal behaviour of `ep run` on Linux. Usage: python3 signals_linux.py /path/to/ep
Starts its own server in a temp dir. Counts how many times the child receives each signal."""
import os, pty, re, select, shutil, signal, subprocess, sys, tempfile, time, json, urllib.request, fcntl, termios

E = sys.argv[1] if len(sys.argv) > 1 else "/tmp/qa_envpin"
QA = tempfile.mkdtemp(prefix="qa_sig.")
port = 20000 + os.getpid() % 20000
env = dict(os.environ, HOME=QA + "/h", ENVPIN_CONFIG=QA + "/s.yaml", ENVPIN_CLIENT_CONFIG=QA + "/c.yaml",
           ENVPIN_STORAGE_DATA_DIR=QA + "/d", ENVPIN_UNLOCK_KEY_FILE=QA + "/k", ENVPIN_LISTEN_PORT=str(port))
os.makedirs(env["HOME"])
srv = subprocess.Popen([E, "server"], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, start_new_session=True)
passed = failed = 0


def check(name, ok, extra=""):
    global passed, failed
    if ok:
        passed += 1; print("PASS", name)
    else:
        failed += 1; print("FAIL", name, extra)


def cleanup():
    try:
        os.killpg(srv.pid, signal.SIGTERM)
    except Exception:
        pass
    subprocess.call("pkill -f %s/ 2>/dev/null" % QA, shell=True)
    shutil.rmtree(QA, ignore_errors=True)


try:
    base = "http://127.0.0.1:%d" % port
    for _ in range(100):
        try:
            urllib.request.urlopen(base + "/api/v1/health"); break
        except Exception:
            time.sleep(0.1)
    adm = re.search(r"epk_[A-Za-z0-9_-]+", open(QA + "/d/admin-token.txt").read()).group(0)

    def api(m, p, body=None):
        r = urllib.request.Request(base + p, method=m, data=json.dumps(body).encode() if body is not None else None,
                                   headers={"Authorization": "Bearer " + adm, "Content-Type": "application/json"})
        return json.load(urllib.request.urlopen(r))

    api("PUT", "/api/v1/workspaces/default/items/SIGSEC", {"value": "signalSecretValue-12345", "tags": ["s"]})
    tok = api("POST", "/api/v1/tokens", {"run_only": True})["token"]
    cenv = dict(env, ENVPIN_SERVER=base, ENVPIN_TOKEN=tok)

    # child: counts INT/TERM/HUP, optional grandchild, runs `secs` seconds then prints counts.
    open(QA + "/c.py", "w").write('''
import signal, time, sys, os, subprocess
n = {"INT": 0, "TERM": 0, "HUP": 0, "QUIT": 0}
mode = sys.argv[1]            # "count": handle all signals; "die": default dispositions
secs = float(sys.argv[2])
if mode == "count":
    for name in n:
        signal.signal(getattr(signal, "SIG" + name), lambda s, f, name=name: n.__setitem__(name, n[name] + 1) or print("GOT", name, n[name], flush=True))
gc = subprocess.Popen(["sleep", "100"]) if len(sys.argv) > 3 and sys.argv[3] == "gc" else None
print("ready pid=%d pgid=%d gc=%s secret=%s" % (os.getpid(), os.getpgrp(), gc.pid if gc else 0, os.environ.get("SIGSEC")), flush=True)
t = time.time()
while time.time() - t < secs:
    time.sleep(0.05)
print("done INT=%d TERM=%d HUP=%d QUIT=%d" % (n["INT"], n["TERM"], n["HUP"], n["QUIT"]), flush=True)
sys.exit(int(os.environ.get("KID_EXIT", "0")))
''')

    def counts(text):
        m = re.search(r"done INT=(\d+) TERM=(\d+) HUP=(\d+) QUIT=(\d+)", text)
        return tuple(map(int, m.groups())) if m else None

    def alive(pid):
        try:
            os.kill(pid, 0)
            # zombie?
            return "Z" not in open("/proc/%d/stat" % pid).read().split(")")[-1].split()[0]
        except Exception:
            return False

    def wait_ready(path, timeout=10):
        t = time.time()
        while time.time() - t < timeout:
            s = open(path).read() if os.path.exists(path) else ""
            m = re.search(r"ready pid=(\d+) pgid=(\d+) gc=(\d+)", s)
            if m:
                return tuple(map(int, m.groups()))
            time.sleep(0.05)
        return None

    # ---------- no controlling terminal (setsid, redirected stdio) ----------
    def notty(kind, mode="count", secs=3, gc=False, kid_exit=0, target="pid"):
        out = QA + "/out_%s" % kind
        open(out, "w").close()
        f = open(out, "w")
        args = [E, "run", "--tag", "s", "--", "python3", QA + "/c.py", mode, str(secs)] + (["gc"] if gc else [])
        p = subprocess.Popen(args, env=dict(cenv, KID_EXIT=str(kid_exit)), stdin=subprocess.DEVNULL, stdout=f, stderr=subprocess.STDOUT, start_new_session=True)
        info = wait_ready(out)
        assert info, open(out).read()
        return p, info, out

    def send(p, how, sig):
        if how == "pid":
            os.kill(p.pid, sig)
        else:
            os.killpg(p.pid, sig)  # envpin leads its own session/group

    for how in ("pid", "group"):
        p, info, out = notty("int_" + how)
        check("notty: child in own pgid != envpin pgid (%s)" % how, info[1] != os.getpgid(p.pid) and info[1] == info[0])
        send(p, how, signal.SIGINT)
        rc = p.wait(timeout=15); txt = open(out).read()
        check("notty: kill -INT %s -> child gets exactly 1 SIGINT" % how, counts(txt) == (1, 0, 0, 0), txt)
        check("notty: exit code propagated (0) after SIGINT %s" % how, rc == 0, rc)
        check("notty: secret redacted in output", "signalSecretValue" not in txt)
        # TERM
        p, info, out = notty("term_" + how)
        send(p, how, signal.SIGTERM)
        rc = p.wait(timeout=15); txt = open(out).read()
        check("notty: kill -TERM %s -> exactly 1 SIGTERM" % how, counts(txt) == (0, 1, 0, 0), txt)
        # HUP
        p, info, out = notty("hup_" + how)
        send(p, how, signal.SIGHUP)
        rc = p.wait(timeout=15); txt = open(out).read()
        check("notty: kill -HUP %s -> exactly 1 SIGHUP" % how, counts(txt) == (0, 0, 1, 0), txt)

    # SIGTERM stops the whole tree (grandchild), exit code 128+15
    for how in ("pid", "group"):
        p, info, out = notty("tree_" + how, mode="die", secs=60, gc=True)
        gcpid = info[2]
        check("notty: grandchild running before TERM", alive(gcpid))
        send(p, how, signal.SIGTERM)
        rc = p.wait(timeout=15); time.sleep(0.3)
        check("notty: SIGTERM %s stops child+grandchild" % how, not alive(info[0]) and not alive(gcpid), "child=%s gc=%s" % (alive(info[0]), alive(gcpid)))
        check("notty: exit code 143 after SIGTERM %s" % how, rc == 143, rc)
        subprocess.call(["kill", "-9", str(gcpid)], stderr=subprocess.DEVNULL)
    # SIGINT kills a default-disposition tree, exit code 130
    p, info, out = notty("treeint", mode="die", secs=60, gc=True)
    send(p, "pid", signal.SIGINT); rc = p.wait(timeout=15); time.sleep(0.3)
    check("notty: SIGINT (default disp.) -> exit 130, tree stopped", rc == 130 and not alive(info[0]) and not alive(info[2]), "rc=%s" % rc)
    subprocess.call(["kill", "-9", str(info[2])], stderr=subprocess.DEVNULL)
    # SIGHUP default disposition
    p, info, out = notty("huptree", mode="die", secs=60, gc=True)
    send(p, "pid", signal.SIGHUP); rc = p.wait(timeout=15); time.sleep(0.3)
    check("notty: SIGHUP (default disp.) -> exit 129, tree stopped", rc == 129 and not alive(info[0]) and not alive(info[2]), "rc=%s" % rc)
    subprocess.call(["kill", "-9", str(info[2])], stderr=subprocess.DEVNULL)

    # exit codes, no tty
    for c in (0, 1, 42, 255):
        p, info, out = notty("exit%d" % c, secs=0.5, kid_exit=c)
        check("notty: exit code %d" % c, p.wait(timeout=15) == c)
    r = subprocess.run([E, "run", "--", "nosuchcmd_zz"], env=cenv, stdin=subprocess.DEVNULL, capture_output=True, start_new_session=True)
    check("notty: not found -> 127", r.returncode == 127, r.returncode)
    open(QA + "/noexec", "w").write("x")
    r = subprocess.run([E, "run", "--", QA + "/noexec"], env=cenv, stdin=subprocess.DEVNULL, capture_output=True, start_new_session=True)
    check("notty: not executable -> 126", r.returncode == 126, r.returncode)
    r = subprocess.run([E, "run", "--", QA], env=cenv, stdin=subprocess.DEVNULL, capture_output=True, start_new_session=True)
    check("notty: directory -> 126 'is a directory'", r.returncode == 126 and b"is a directory" in r.stderr, r)
    r = subprocess.run([E, "run", "--tag", "s", "--", "sh", "-c", "kill -9 $$"], env=cenv, stdin=subprocess.DEVNULL, capture_output=True, start_new_session=True)
    check("notty: child SIGKILLed -> 137", r.returncode == 137, r.returncode)
    # stdin passthrough with no tty (own pgrp must not break reads)
    r = subprocess.run([E, "run", "--tag", "s", "--", "sh", "-c", "read l; echo got:$l:$SIGSEC"], env=cenv, input=b"hello\n", capture_output=True, start_new_session=True)
    check("notty: stdin pipe passthrough + redaction", b"got:hello:[REDACTED:SIGSEC]" in r.stdout, r.stdout)
    # piping to head, no tty
    t0 = time.time()
    r = subprocess.run("%s run --tag s -- sh -c 'seq 1 200000; echo $SIGSEC' | head -2" % E, shell=True, env=cenv, stdin=subprocess.DEVNULL, capture_output=True, start_new_session=True, timeout=30)
    check("notty: pipe to head works, <10s", r.stdout == b"1\n2\n" and time.time() - t0 < 10, (r.stdout, time.time() - t0))

    # KNOWN LIMITS (reported, not asserted as pass/fail of fix): SIGKILL on envpin, and SIGKILL of its group
    p, info, out = notty("kill9", mode="die", secs=30)
    os.killpg(p.pid, signal.SIGKILL); p.wait(timeout=10); time.sleep(0.3)
    orphan = alive(info[0])
    print("INFO: notty, SIGKILL of envpin's process group -> child group %s" % ("STILL RUNNING (orphaned)" if orphan else "stopped"))
    if orphan:
        os.kill(info[0], signal.SIGKILL)
    # SIGTERM to the envpin group (harness cleanup style)
    p, info, out = notty("gterm", mode="count", secs=3)
    os.killpg(p.pid, signal.SIGTERM); p.wait(timeout=15)
    check("notty: group SIGTERM -> child gets exactly 1", counts(open(out).read()) == (0, 1, 0, 0), open(out).read())
    # QUIT, no tty: forwarded exactly once
    for how in ("pid", "group"):
        p, info, out = notty("quit_" + how)
        send(p, how, signal.SIGQUIT)
        rc = p.wait(timeout=15); txt = open(out).read()
        check("notty: kill -QUIT %s -> exactly 1 SIGQUIT" % how, counts(txt) == (0, 0, 0, 1), txt)
        p, info, out = notty("quitdie_" + how, mode="die", secs=60)
        send(p, how, signal.SIGQUIT)
        rc = p.wait(timeout=15)
        check("notty: SIGQUIT %s (default disp.) -> exit 131, child gone" % how, rc == 131 and not alive(info[0]), rc)

    # ---------- with a pty ----------
    def pty_run(argv, steps, timeout=20):
        """Run argv with a controlling pty. steps: list of (wait_regex, bytes_to_send|callable). Returns (output, exit status)."""
        pid, fd = pty.fork()
        if pid == 0:
            os.execvpe(argv[0], argv, dict(cenv, TERM="dumb", PS1="$ "))
        buf = b""
        t0 = time.time()
        si = 0
        while time.time() - t0 < timeout:
            r, _, _ = select.select([fd], [], [], 0.2)
            if r:
                try:
                    d = os.read(fd, 65536)
                except OSError:
                    break
                if not d:
                    break
                buf += d
            if si < len(steps) and re.search(steps[si][0], buf.decode("utf8", "replace")):
                act = steps[si][1]
                if callable(act):
                    act(pid, fd)
                else:
                    os.write(fd, act)
                si += 1
                buf += b"\n<<STEP%d>>\n" % si
                time.sleep(0.2)
        try:
            _, st = os.waitpid(pid, os.WNOHANG)
        except ChildProcessError:
            st = 0
        # drain
        try:
            while select.select([fd], [], [], 0.3)[0]:
                d = os.read(fd, 65536)
                if not d: break
                buf += d
        except OSError:
            pass
        # wait for exit
        for _ in range(100):
            try:
                w, st = os.waitpid(pid, os.WNOHANG)
                if w: break
            except ChildProcessError:
                break
            time.sleep(0.1)
        else:
            os.kill(pid, 9); st = -1
        return buf.decode("utf8", "replace"), st

    argv = [E, "run", "--tag", "s", "--", "python3", QA + "/c.py", "count", "3"]
    txt, st = pty_run(argv, [(r"ready pid", b"\x03")])
    check("pty: Ctrl-C char -> child gets exactly 1 SIGINT", counts(txt) == (1, 0, 0, 0), txt)
    check("pty: exit status 0 after Ctrl-C handled", os.WIFEXITED(st) and os.WEXITSTATUS(st) == 0, st)
    check("pty: secret redacted", "signalSecretValue" not in txt)
    argv = [E, "run", "--tag", "s", "--", "python3", QA + "/c.py", "die", "60", "gc"]
    txt, st = pty_run(argv, [(r"ready pid", b"\x03")])
    check("pty: Ctrl-C default disposition -> exit 130", os.WIFEXITED(st) and os.WEXITSTATUS(st) == 130, (st, txt))
    m = re.search(r"gc=(\d+)", txt)
    if m:
        time.sleep(0.3)
        check("pty: Ctrl-C reaches grandchild too (same fg group)", not alive(int(m.group(1))), "gc alive")
        subprocess.call(["kill", "-9", m.group(1)], stderr=subprocess.DEVNULL)
    # SIGTERM with pty: forwarded once
    def killterm(pid, fd):
        m = re.search(r"", "")
        os.kill(pid, signal.SIGTERM)
    argv = [E, "run", "--tag", "s", "--", "python3", QA + "/c.py", "count", "3"]
    txt, st = pty_run(argv, [(r"ready pid", killterm)])
    check("pty: SIGTERM to envpin pid -> child gets exactly 1 SIGTERM", counts(txt) == (0, 1, 0, 0), txt)
    # exit codes with pty
    for c in (1, 42):
        txt, st = pty_run([E, "run", "--tag", "s", "--", "sh", "-c", "exit %d" % c], [])
        check("pty: exit code %d" % c, os.WIFEXITED(st) and os.WEXITSTATUS(st) == c, st)
    txt, st = pty_run([E, "run", "--", "nosuchcmd_zz"], [])
    check("pty: not found -> 127", os.WIFEXITED(st) and os.WEXITSTATUS(st) == 127, st)
    txt, st = pty_run([E, "run", "--tag", "s", "--", "sh", "-c", "kill -9 $$"], [])
    check("pty: child SIGKILLed -> 137", os.WIFEXITED(st) and os.WEXITSTATUS(st) == 137, st)
    # SIGHUP with pty: INFO only (ep does not catch it in terminal mode)
    def killhup(pid, fd):
        os.kill(pid, signal.SIGHUP)
    txt, st = pty_run([E, "run", "--tag", "s", "--", "python3", QA + "/c.py", "count", "3"], [(r"ready pid", killhup)])
    check("pty: kill -HUP <envpin pid> -> child gets exactly 1 SIGHUP, envpin survives", counts(txt) == (0, 0, 1, 0), (st, txt))
    def killquit(pid, fd):
        os.kill(pid, signal.SIGQUIT)
    txt, st = pty_run([E, "run", "--tag", "s", "--", "python3", QA + "/c.py", "count", "3"], [(r"ready pid", killquit)])
    check("pty: kill -QUIT <envpin pid> -> child gets exactly 1 SIGQUIT", counts(txt) == (0, 0, 0, 1), (st, txt))
    txt, st = pty_run([E, "run", "--tag", "s", "--", "python3", QA + "/c.py", "count", "3"], [(r"ready pid", b"\x1c")])
    print("INFO: pty, Ctrl-\\ (terminal SIGQUIT to whole fg group) -> child saw %s (2 = documented double delivery)" % (counts(txt),))
    txt, st = pty_run([E, "run", "--tag", "s", "--", "python3", QA + "/c.py", "die", "60"], [(r"ready pid", killhup)])
    check("pty: kill -HUP <envpin pid>, default disp. -> exit 129 (child no longer orphaned)", os.WIFEXITED(st) and os.WEXITSTATUS(st) == 129, (st, txt))
    m = re.search(r"pid=(\d+)", txt)
    if m:
        time.sleep(0.3)
        check("pty: child gone after HUP", not alive(int(m.group(1))))
    subprocess.call("pkill -9 -f %s/c.py" % QA, shell=True)

    # ---------- interactive bash with job control ----------
    sh = ["bash", "--norc", "--noprofile", "-i"]
    steps = [
        (r"\$ ", ("%s run --tag s -- python3 %s/c.py count 5 &\n" % (E, QA)).encode()),
        (r"ready pid", b"fg\n"),
        (r"fg|python3", lambda pid, fd: (time.sleep(0.5), os.write(fd, b"\x03"))),
        (r"done INT=1", b"echo RC=$?\n"),
        (r"RC=\d+\s*\r?\n.*\$ ", b"exit\n"),
    ]
    txt, st = pty_run(sh, steps, timeout=25)
    check("bash -i: bg job, fg, Ctrl-C -> child 1 SIGINT", counts(txt) == (1, 0, 0, 0), txt)
    check("bash -i: returned to prompt with rc=0", "RC=0" in txt, txt)
    steps = [
        (r"\$ ", ("%s run -- sleep 100 &\n" % E).encode()),
        (r"\[1\]", b"fg\n"),
        (r"sleep 100", lambda pid, fd: (time.sleep(1.0), os.write(fd, b"\x03"))),
        (r"\^C", b"echo RC=$?\n"),
        (r"RC=\d+", b"exit\n"),
    ]
    txt, st = pty_run(sh, steps, timeout=25)
    m = re.search(r"RC=(\d+)", txt)
    check("bash -i: `ep run -- sleep 100 &; fg; Ctrl-C` -> rc 130", m is not None and m.group(1) == "130", txt)
    time.sleep(0.3)
    check("bash -i: sleep 100 gone", subprocess.run("pgrep -f '^sleep 10[0]'", shell=True, capture_output=True).returncode != 0)
    # bg job stays running while shell idle, then `kill %1` (SIGTERM to envpin pid in terminal mode)
    steps = [
        (r"\$ ", ("%s run --tag s -- python3 %s/c.py die 30 &\n" % (E, QA)).encode()),
        (r"ready pid", b"kill %1\n"),
        (r"Terminated|Done|\$ \s*$", b"sleep 1; jobs; echo END\n"),
        (r"END", b"exit\n"),
    ]
    txt, st = pty_run(sh, steps, timeout=25)
    time.sleep(0.3)
    check("bash -i: `kill %1` on bg envpin job stops the child", subprocess.run("pgrep -f 'python3 %s/[c].py'" % QA, shell=True, capture_output=True).returncode != 0, txt)
    subprocess.call("pkill -9 -f %s/c.py" % QA, shell=True)
    # piping in interactive shell
    steps = [(r"\$ ", ("%s run --tag s -- sh -c 'seq 1 200000; echo $SIGSEC' | head -2; echo PIPEDONE\n" % E).encode()), (r"PIPEDONE\s", b"exit\n")]
    txt, st = pty_run(sh, steps, timeout=25)
    check("bash -i: `ep run -- seq | head -2` works", "\r\n1\r\n2\r\n" in txt and "PIPEDONE" in txt, txt[-300:])
    # interactive: stdin read through the terminal
    steps = [(r"\$ ", ("%s run --tag s -- sh -c 'read l; echo got:$l:$SIGSEC'\n" % E).encode()),
             (r"read l", lambda pid, fd: (time.sleep(1.0), os.write(fd, b"typed-input\n"))), (r"got:\S+\s", b"exit\n")]
    txt, st = pty_run(sh, steps, timeout=15)
    check("bash -i: terminal stdin reaches the child", "got:typed-input:[REDACTED:SIGSEC]" in txt, txt[-300:])
finally:
    cleanup()
    print("pass=%d fail=%d" % (passed, failed))
    sys.exit(1 if failed else 0)
