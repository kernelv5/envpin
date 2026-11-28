#!/usr/bin/env python3
"""QA extras for `ep run` signals: timeout(1) wrapper, Ctrl-Z/fg, stray-tty detection. Usage: python3 signals_extra_linux.py /path/to/ep"""
import os, pty, re, select, shutil, signal, subprocess, sys, tempfile, time, json, urllib.request

E = sys.argv[1] if len(sys.argv) > 1 else "/tmp/qa_envpin"
QA = tempfile.mkdtemp(prefix="qa_sig2.")
port = 20000 + os.getpid() % 20000
env = dict(os.environ, HOME=QA + "/h", ENVPIN_CONFIG=QA + "/s.yaml", ENVPIN_CLIENT_CONFIG=QA + "/c.yaml",
           ENVPIN_STORAGE_DATA_DIR=QA + "/d", ENVPIN_UNLOCK_KEY_FILE=QA + "/k", ENVPIN_LISTEN_PORT=str(port))
os.makedirs(env["HOME"])
srv = subprocess.Popen([E, "server"], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, start_new_session=True)
passed = failed = 0


def check(name, ok, extra=""):
    global passed, failed
    if ok: passed += 1; print("PASS", name)
    else: failed += 1; print("FAIL", name, extra)


def alive(pid):
    try:
        os.kill(pid, 0)
        return "Z" not in open("/proc/%d/stat" % pid).read().split(")")[-1].split()[0]
    except Exception:
        return False


try:
    base = "http://127.0.0.1:%d" % port
    for _ in range(100):
        try: urllib.request.urlopen(base + "/api/v1/health"); break
        except Exception: time.sleep(0.1)
    adm = re.search(r"epk_[A-Za-z0-9_-]+", open(QA + "/d/admin-token.txt").read()).group(0)
    r = urllib.request.Request(base + "/api/v1/workspaces/default/items/SIGSEC", method="PUT",
                               data=json.dumps({"value": "signalSecretValue-12345", "tags": ["s"]}).encode(),
                               headers={"Authorization": "Bearer " + adm, "Content-Type": "application/json"})
    urllib.request.urlopen(r)
    cenv = dict(env, ENVPIN_SERVER=base, ENVPIN_TOKEN=adm)
    open(QA + "/k.py", "w").write('''
import time, subprocess, os, sys
gc = subprocess.Popen(["sleep", "97"])
print("ready gc=%d" % gc.pid, flush=True)
time.sleep(60)
''')

    # timeout(1) with no tty: SIGTERM -> ep -> whole tree; exit 124
    out = QA + "/o1"
    f = open(out, "w")
    t0 = time.time()
    p = subprocess.Popen(["timeout", "2", E, "run", "--tag", "s", "--", "python3", QA + "/k.py"], env=cenv, stdin=subprocess.DEVNULL, stdout=f, stderr=subprocess.STDOUT, start_new_session=True)
    rc = p.wait(timeout=15); txt = open(out).read()
    gc = int(re.search(r"gc=(\d+)", txt).group(1)); time.sleep(0.3)
    check("notty: timeout 2 ep run -> rc 124 in ~2s", rc == 124 and time.time() - t0 < 6, (rc, time.time() - t0))
    check("notty: timeout kills the whole tree (grandchild gone)", not alive(gc))
    subprocess.call(["kill", "-9", str(gc)], stderr=subprocess.DEVNULL)

    # timeout -s INT with no tty
    f = open(out, "w")
    p = subprocess.Popen(["timeout", "-s", "INT", "2", E, "run", "--tag", "s", "--", "python3", QA + "/k.py"], env=cenv, stdin=subprocess.DEVNULL, stdout=f, stderr=subprocess.STDOUT, start_new_session=True)
    rc = p.wait(timeout=15); txt = open(out).read()
    gc = int(re.search(r"gc=(\d+)", txt).group(1)); time.sleep(0.3)
    check("notty: timeout -s INT stops child (rc 124)", rc == 124, rc)
    subprocess.call(["kill", "-9", str(gc)], stderr=subprocess.DEVNULL)

    # setsid from a pty: stdio is a tty of ANOTHER session -> must still be detected as no-controlling-tty
    def pty_bash(steps, timeout=25):
        pid, fd = pty.fork()
        if pid == 0:
            os.execvpe("bash", ["bash", "--norc", "--noprofile", "-i"], dict(cenv, PS1="$ ", TERM="dumb"))
        buf = ""; si = 0; t0 = time.time()
        while time.time() - t0 < timeout:
            if select.select([fd], [], [], 0.2)[0]:
                try: d = os.read(fd, 65536)
                except OSError: break
                if not d: break
                buf += d.decode("utf8", "replace")
            if si < len(steps) and re.search(steps[si][0], buf):
                a = steps[si][1]
                (a(pid, fd) if callable(a) else os.write(fd, a)); si += 1; buf += "\n<<STEP%d>>\n" % si; time.sleep(0.2)
        try: os.kill(pid, 9)
        except Exception: pass
        return buf

    cmd = "setsid %s run --tag s -- python3 %s/k.py > %s/o3 2>&1 < /dev/null &\n" % (E, QA, QA)
    txt = pty_bash([(r"\$ ", cmd.encode()), (r"\[1\]", lambda pid, fd: time.sleep(2)), (r"STEP2", ("pkill -INT -f '%s run' ; sleep 1; echo END\n" % E).encode()), (r"END", b"exit\n")])
    time.sleep(0.5)
    o3 = open(QA + "/o3").read() if os.path.exists(QA + "/o3") else ""
    m = re.search(r"gc=(\d+)", o3)
    if m:
        check("setsid under a pty: kill -INT <pid> stops the tree (own-group mode)", not alive(int(m.group(1))), txt[-300:])
        subprocess.call(["kill", "-9", m.group(1)], stderr=subprocess.DEVNULL)
    else:
        check("setsid under a pty: child started", False, o3 + txt[-300:])

    # Ctrl-Z and fg in interactive shell: group stops, resumes, completes
    steps = [(r"\$ ", ("%s run --tag s -- python3 -c 'import time; print(\"go\",flush=True); time.sleep(4); print(\"fin SIGSEC\",flush=True)'\n" % E).encode()),
             (r"go", lambda pid, fd: (time.sleep(0.5), os.write(fd, b"\x1a"))),
             (r"Stopped", b"fg\n"),
             (r"fin \S+", b"echo RC=$?\n"), (r"RC=\d+", b"exit\n")]
    txt = pty_bash(steps)
    check("bash -i: Ctrl-Z then fg resumes and completes (rc 0)", "Stopped" in txt and "fin " in txt and "RC=0" in txt, txt[-400:])
finally:
    try: os.killpg(srv.pid, signal.SIGTERM)
    except Exception: pass
    subprocess.call("pkill -9 -f 'k[.]py' 2>/dev/null; pkill -9 -f 'sleep 9[7]' 2>/dev/null", shell=True)
    shutil.rmtree(QA, ignore_errors=True)
    print("pass=%d fail=%d" % (passed, failed))
