#!/usr/bin/env python3
"""QA: what happens to the child when envpin dies abnormally (no controlling tty). Usage (run without a tty, e.g. under setsid):
    setsid -w python3 signals_orphan_linux.py /path/to/ep < /dev/null
Asserts: SIGKILL of envpin / of its group kills the direct child (Pdeathsig, Linux); SIGUSR1 is ignored by envpin.
Reports INFO for grandchildren (not covered by Pdeathsig)."""
import os, re, shutil, signal, subprocess, sys, tempfile, time

E = sys.argv[1] if len(sys.argv) > 1 else "/tmp/qa_envpin"
QA = tempfile.mkdtemp(prefix="qa_sig3.")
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


def start(label, argv, **kw):
    out = QA + "/o_" + label
    p = subprocess.Popen(argv, env=cenv, stdin=subprocess.DEVNULL, stdout=open(out, "w"), stderr=subprocess.STDOUT, start_new_session=True, **kw)
    m = None
    for _ in range(100):
        m = re.search(r"ready pid=(\d+)(?: gc=(\d+))?", open(out).read())
        if m: break
        time.sleep(0.1)
    assert m, open(out).read()
    return p, int(m.group(1)), int(m.group(2) or 0)


try:
    base = "http://127.0.0.1:%d" % port
    import urllib.request
    for _ in range(100):
        try: urllib.request.urlopen(base + "/api/v1/health"); break
        except Exception: time.sleep(0.1)
    adm = re.search(r"epk_[A-Za-z0-9_-]+", open(QA + "/d/admin-token.txt").read()).group(0)
    cenv = dict(env, ENVPIN_SERVER=base, ENVPIN_TOKEN=adm)
    open(QA + "/stubborn.py", "w").write('import signal,time,os\nsignal.signal(signal.SIGTERM, signal.SIG_IGN)\nprint("ready pid=%d" % os.getpid(), flush=True)\ntime.sleep(40)\n')
    open(QA + "/gc.py", "w").write('import signal,time,os,subprocess\nsignal.signal(signal.SIGTERM, signal.SIG_IGN)\ng=subprocess.Popen(["sleep","96"])\nprint("ready pid=%d gc=%d" % (os.getpid(), g.pid), flush=True)\ntime.sleep(40)\n')

    # 1: timeout -k 1 1 ep run -- <child ignoring SIGTERM>
    p, kid, _ = start("a", ["timeout", "-k", "1", "1", E, "run", "--", "python3", QA + "/stubborn.py"])
    p.wait(timeout=30); time.sleep(0.5)
    check("timeout -k 1 1 ep run -- <child ignoring SIGTERM>: child stopped", not alive(kid), "child orphaned")
    if alive(kid): os.kill(kid, 9)
    # 2: SIGKILL of envpin pid only
    p, kid, _ = start("b", [E, "run", "--", "python3", QA + "/stubborn.py"])
    os.kill(p.pid, signal.SIGKILL); p.wait(timeout=10); time.sleep(0.5)
    check("SIGKILL envpin pid -> direct child killed", not alive(kid))
    if alive(kid): os.kill(kid, 9)
    # 3: SIGKILL of envpin's group (child is in its own group in this mode)
    p, kid, _ = start("c", [E, "run", "--", "python3", QA + "/stubborn.py"])
    os.killpg(p.pid, signal.SIGKILL); p.wait(timeout=10); time.sleep(0.5)
    check("SIGKILL envpin group -> direct child killed", not alive(kid))
    if alive(kid): os.kill(kid, 9)
    # 4: grandchild: INFO only (Pdeathsig covers the direct child)
    p, kid, gc = start("d", [E, "run", "--", "python3", QA + "/gc.py"])
    os.kill(p.pid, signal.SIGKILL); p.wait(timeout=10); time.sleep(0.5)
    check("SIGKILL ep -> direct child killed (with grandchild)", not alive(kid))
    print("INFO: grandchild after SIGKILL of envpin: %s (documented: not covered)" % ("STILL RUNNING" if alive(gc) else "stopped"))
    if alive(gc): os.kill(gc, 9)
    # 5: SIGQUIT / SIGHUP / SIGTERM forwarded and the child (ignoring TERM only) behaviour
    for sig, name in ((signal.SIGQUIT, "SIGQUIT"), (signal.SIGHUP, "SIGHUP")):
        p, kid, _ = start("e" + name, [E, "run", "--", "python3", QA + "/stubborn.py"])
        os.kill(p.pid, sig); rc = p.wait(timeout=10); time.sleep(0.3)
        check("%s to envpin pid -> child stopped, rc %d" % (name, 128 + sig), not alive(kid) and rc == 128 + sig, (rc, alive(kid)))
        if alive(kid): os.kill(kid, 9)
    # 6: SIGUSR1: envpin ignores it (Go default); expect still running
    p, kid, _ = start("f", [E, "run", "--", "python3", QA + "/stubborn.py"])
    os.kill(p.pid, signal.SIGUSR1); time.sleep(1.0)
    check("SIGUSR1: envpin and child still running (signal ignored)", p.poll() is None and alive(kid))
    os.kill(p.pid, signal.SIGKILL); p.wait(timeout=10); time.sleep(0.3)
    if alive(kid): os.kill(kid, 9)
    # 7: long run is not killed early by Pdeathsig thread semantics (heavy output + redaction, many goroutines)
    open(QA + "/long.py", "w").write('import time,sys\nt=time.time()\nprint("ready pid=0",flush=True)\nn=0\nwhile time.time()-t<12:\n    sys.stdout.write("x"*4000+"\\n"); n+=1\n    if n%50==0: time.sleep(0.01)\nprint("LONGDONE",flush=True)\n')
    p = subprocess.Popen([E, "run", "--", "python3", QA + "/long.py"], env=cenv, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, start_new_session=True)
    out = p.communicate(timeout=60)[0]
    check("12 s heavy-output child finishes normally (not killed by Pdeathsig)", p.returncode == 0 and b"LONGDONE" in out, p.returncode)
finally:
    try: os.killpg(srv.pid, signal.SIGTERM)
    except Exception: pass
    subprocess.call("pkill -9 -f 'stubborn[.]py' 2>/dev/null; pkill -9 -f 'gc[.]py' 2>/dev/null; pkill -9 -f 'sleep 9[0-9]' 2>/dev/null", shell=True)
    shutil.rmtree(QA, ignore_errors=True)
    print("pass=%d fail=%d" % (passed, failed))
    sys.exit(1 if failed else 0)
