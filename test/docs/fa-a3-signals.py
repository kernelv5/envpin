#!/usr/bin/env python3
# usage: fa-a3-signals.py <child.py>   (needs envpin on PATH + client configured; env from the .sh wrapper)
import os, pty, signal, subprocess, sys, time, select
child = sys.argv[1]
CMD_COUNT = ['ep', 'run', '--', 'python3', child]
CMD_SLEEP = ['ep', 'run', '--', 'sleep', '30']
S = {'INT': signal.SIGINT, 'TERM': signal.SIGTERM, 'HUP': signal.SIGHUP, 'QUIT': signal.SIGQUIT}

def drain(fd, secs):
    out = b''
    end = time.time() + secs
    while time.time() < end:
        r, _, _ = select.select([fd], [], [], 0.1)
        if r:
            try:
                d = os.read(fd, 4096)
            except OSError:
                break
            if not d: break
            out += d
    return out

def run_pty(cmd, action):
    pid, fd = pty.fork()
    if pid == 0:
        os.execvp(cmd[0], cmd)
    out = drain(fd, 1.5)          # wait for ready
    action(pid, fd)
    out += drain(fd, 4.5)
    deadline = time.time() + 6
    rc = None
    while time.time() < deadline:
        p, st = os.waitpid(pid, os.WNOHANG)
        if p: rc = os.waitstatus_to_exitcode(st); break
        time.sleep(0.1)
    if rc is None:
        os.kill(pid, signal.SIGKILL); os.waitpid(pid, 0); rc = 'TIMEOUT(killed)'
    return rc, out.decode(errors='replace').replace('\r', '').strip().replace('\n', ' | ')

def run_notty(cmd, action):
    p = subprocess.Popen(cmd, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, start_new_session=True)
    time.sleep(1.5)
    action(p.pid)
    try:
        out, _ = p.communicate(timeout=7); rc = p.returncode
    except subprocess.TimeoutExpired:
        p.kill(); out, _ = p.communicate(); rc = 'TIMEOUT(killed)'
    return rc, out.decode(errors='replace').strip().replace('\n', ' | ')

print('=== PTY (terminal) mode; command = python child counting signals (exits 50 after 3 s)')
rc, o = run_pty(CMD_COUNT, lambda pid, fd: os.write(fd, b'\x03'));   print('Ctrl+C (\x03 via pty)       -> ep rc=%s ; %s' % (rc, o))
rc, o = run_pty(CMD_COUNT, lambda pid, fd: os.write(fd, b'\x1c'));   print('Ctrl+\ (\x1c via pty)       -> ep rc=%s ; %s' % (rc, o))
for n, s in S.items():
    rc, o = run_pty(CMD_COUNT, lambda pid, fd, s=s: os.kill(pid, s))
    print('kill -%s <envpin pid>      -> ep rc=%s ; %s' % (n, rc, o))
print('=== PTY mode; command = sleep 30 (dies from signal): exit code 128+n?')
rc, o = run_pty(CMD_SLEEP, lambda pid, fd: os.write(fd, b'\x03'));   print('Ctrl+C                     -> rc=%s %s' % (rc, o))
for n, s in S.items():
    rc, o = run_pty(CMD_SLEEP, lambda pid, fd, s=s: os.kill(pid, s))
    print('kill -%s <envpin pid>      -> rc=%s %s' % (n, rc, o))
print('=== NO TERMINAL (setsid, stdin /dev/null, pipes)')
for n, s in S.items():
    rc, o = run_notty(CMD_COUNT, lambda pid, s=s: os.kill(pid, s))
    print('kill -%s <envpin pid>      -> ep rc=%s ; %s' % (n, rc, o))
for n, s in S.items():
    rc, o = run_notty(CMD_SLEEP, lambda pid, s=s: os.kill(pid, s))
    print('sleep 30: kill -%s <pid>    -> rc=%s %s' % (n, rc, o))
print('=== NO TERMINAL: group-wide signal (kill -INT -- -pgid) reaches child how many times?')
rc, o = run_notty(CMD_COUNT, lambda pid: os.killpg(pid, signal.SIGINT)); print('killpg INT -> ep rc=%s ; %s' % (rc, o))
rc, o = run_notty(CMD_COUNT, lambda pid: os.killpg(pid, signal.SIGTERM)); print('killpg TERM -> ep rc=%s ; %s' % (rc, o))
