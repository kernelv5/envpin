#!/usr/bin/env python3
"""T13 QA on Linux: run_with_secrets checks against a real server.
usage: qa_t13_linux.py /path/to/envpin_linux     (stdlib only; creates and removes its own temp dir)"""
import json, os, random, shutil, signal, subprocess, sys, tempfile, time, urllib.request, urllib.error, re

EXE = sys.argv[1]
fails = []
def check(name, cond, info=''):
    if cond: print('ok    ' + name)
    else: print('FAIL  %s : %s' % (name, info)); fails.append(name)
def info(*a): print('info ', *a)

def start(flags, extra_env=None):
    d = tempfile.mkdtemp(prefix='qa13_')
    for s in ('home', 'data', 'work', 'plant'): os.makedirs(os.path.join(d, s))
    port = random.randint(20000, 40000)
    env = dict(os.environ, HOME=d + '/home', ENVPIN_CONFIG=d + '/server.yaml', ENVPIN_CLIENT_CONFIG=d + '/client.yaml',
               ENVPIN_STORAGE_DATA_DIR=d + '/data', ENVPIN_UNLOCK_KEY_FILE=d + '/master.key', ENVPIN_LISTEN_PORT=str(port))
    env.update(extra_env or {})
    p = subprocess.Popen([EXE, 'server'] + flags, env=env, stdout=open(d + '/server.out', 'w'), stderr=open(d + '/server.err', 'w'))
    base = 'http://127.0.0.1:%d' % port
    for _ in range(60):
        time.sleep(0.25)
        try: urllib.request.urlopen(base + '/api/v1/health'); break
        except Exception: pass
    adm = re.search(r'epk_\S+', open(d + '/data/admin-token.txt').read()).group(0)
    return d, p, base, adm

def http(base, method, path, tok=None, body=None, raw=None, headers=None):
    h = dict(headers or {})
    if tok: h['Authorization'] = 'Bearer ' + tok
    data = raw if raw is not None else (json.dumps(body).encode() if body is not None else None)
    if data is not None: h['Content-Type'] = 'application/json'
    req = urllib.request.Request(base + path, data=data, method=method, headers=h)
    try:
        r = urllib.request.urlopen(req, timeout=120); code, txt = r.status, r.read().decode()
    except urllib.error.HTTPError as e: code, txt = e.code, e.read().decode()
    try: j = json.loads(txt)
    except Exception: j = None
    return code, j, txt

class Ctx: pass

def seed(base, adm):
    c = Ctx(); c.base = base; c.adm = adm
    V = {'SEC_A': 'alphaSecretValue111', 'SEC_B': 'bravoSecretValue222', 'SEC_QUOTE': 'he said "hi" & \'yo\' $HOME `id` ; rm -rf', 'SEC_NL': 'line1secret\nline2secret', 'SEC_UNI': 'p\u00e4ssw\u00f6rd-\u65e5\u672c', 'SEC_OTHER': 'otherWorkspaceSecret999'}
    http(base, 'POST', '/api/v1/workspaces', adm, {'name': 'other'})
    for k in ('SEC_A', 'SEC_B', 'SEC_QUOTE', 'SEC_NL', 'SEC_UNI'): http(base, 'PUT', '/api/v1/workspaces/default/items/' + k, adm, {'value': V[k], 'tags': ['a']})
    http(base, 'PUT', '/api/v1/workspaces/other/items/SEC_OTHER', adm, {'value': V['SEC_OTHER'], 'tags': []})
    http(base, 'PUT', '/api/v1/workspaces/default/items/CFG_PLAIN', adm, {'value': 'plainConfigValue555', 'tags': ['a'], 'sensitive': False})
    code, j, _ = http(base, 'POST', '/api/v1/tokens', adm, {'run_only': True, 'workspaces': ['default'], 'label': 'claude-code laptop'}); c.agent = j['token']
    code, j, _ = http(base, 'POST', '/api/v1/tokens', adm, {'run_only': True, 'workspaces': ['default'], 'label': 'second agent'}); c.agent2 = j['token']; c.agent2_id = j['id']
    c.V = V; return c

_id = [0]
def tool(c, tok, name, args):
    _id[0] += 1
    code, j, txt = http(c.base, 'POST', '/mcp', tok, {'jsonrpc': '2.0', 'id': _id[0], 'method': 'tools/call', 'params': {'name': name, 'arguments': args}})
    res = (j or {}).get('result') or {}
    text = ''.join(x.get('text', '') for x in res.get('content', []))
    return dict(status=code, err=(j or {}).get('error'), isError=res.get('isError'), text=text, s=res.get('structuredContent') or {}, raw=txt)
def run(c, cmd, tok=None, **kw):
    a = {'command': cmd, 'workspace': 'default'}; a.update(kw); return tool(c, tok or c.agent, 'run_with_secrets', a)
def procs(pattern):
    out = subprocess.run(['pgrep', '-f', pattern], capture_output=True, text=True).stdout.split()
    return [p for p in out if p != str(os.getpid())]
def stop(d, p):
    p.send_signal(signal.SIGTERM)
    try: p.wait(10)
    except Exception: p.kill()
    shutil.rmtree(d, ignore_errors=True)

# =========================== server 1: allow_run, no allowlist, password mode ===========================
MP = 'MasterPw-QA-Zz9!kitchen-sink-4711'
d, p, base, adm = start(['--mcp-allow-run', '--unlock-mode', 'password'], {'ENVPIN_MASTER_PASSWORD': MP, 'ENVPIN_TOKEN': 'epk_SERVERSIDEFAKETOKEN123456789'})
try:
    c = seed(base, adm); V = c.V
    print('--- leak routes / env')
    t = run(c, 'env'); o = t['s'].get('stdout', '')
    check('env dump: child ran', t['s'].get('exit_code') == 0, t['text'])
    check('env dump has no ENVPIN_', not re.search(r'(?im)^envpin_', o), o)
    check('env dump no master password', MP not in o and 'SERVERSIDEFAKETOKEN' not in o)
    for k in ('SEC_A', 'SEC_B', 'SEC_NL', 'SEC_UNI', 'SEC_QUOTE'):
        check('env dump: %s value absent' % k, V[k].split('\n')[0] not in o)
    check('env dump: [REDACTED:SEC_A] present', '[REDACTED:SEC_A]' in o)
    check('env dump: plain CFG_PLAIN visible (non-sensitive)', 'CFG_PLAIN=plainConfigValue555' in o)
    check('env dump: other workspace secret absent', 'SEC_OTHER' not in o)
    t = run(c, 'printenv SEC_A'); check('printenv redacted', t['s'].get('stdout') == '[REDACTED:SEC_A]\n', t['s'])
    t = run(c, "sh -c 'printf %s \"$SEC_A\"'"); check('printf no newline redacted', t['s'].get('stdout') == '[REDACTED:SEC_A]', t['s'])
    t = run(c, "sh -c 'echo $SEC_B >&2'"); check('stderr redacted', t['s'].get('stderr') == '[REDACTED:SEC_B]\n', t['s'])
    t = run(c, "sh -c 'echo \"$SEC_QUOTE\"'"); check('hostile-char secret redacted', 'rm -rf' not in t['s'].get('stdout', '') and 'REDACTED:SEC_QUOTE' in t['s'].get('stdout', ''), t['s'])
    t = run(c, "sh -c 'echo \"$SEC_UNI\"'"); check('unicode secret redacted', V['SEC_UNI'] not in t['s'].get('stdout', ''), t['s'])
    t = run(c, "sh -c 'echo \"$SEC_NL\"'"); check('multi-line secret redacted', 'line1secret' not in t['s'].get('stdout', '') and 'line2secret' not in t['s'].get('stdout', ''), t['s'])
    t = run(c, "python3 -c \"import os,sys,time\nfor ch in os.environ['SEC_A']:\n    sys.stdout.write(ch); sys.stdout.flush(); time.sleep(0.08)\""); 
    check('slow write (python, newline-split command)', t['s'].get('stdout') == '[REDACTED:SEC_A]' or t.get('isError'), t)
    t = run(c, "python3 -c \"import os,sys,time; v=os.environ['SEC_A']; sys.stdout.write(v[:7]); sys.stdout.flush(); time.sleep(0.5); sys.stdout.write(v[7:]); sys.stdout.flush()\"")
    check('slow write split halfway', t['s'].get('stdout') == '[REDACTED:SEC_A]', t['s'] or t)
    t = run(c, "sh -c 'printf %s \"$SEC_A\" | base64'"); info('base64 leak (expected best-effort):', t['s'].get('stdout', '').strip())
    t = run(c, "cat"); check('stdin is closed (cat returns)', t['s'].get('exit_code') == 0, t)
    t = run(c, "sh -c 'kill -9 $$'"); info('child killed by signal ->', t['s'].get('exit_code'), t['s'].get('timed_out'))
    t = run(c, 'sh -c "exit 42"'); check('exit code 42', t['s'].get('exit_code') == 42, t)
    t = run(c, 'pwd', cwd=d + '/work'); check('cwd honoured', t['s'].get('stdout', '').strip() == os.path.realpath(d + '/work'), t['s'])
    t = run(c, 'pwd', cwd='rel/dir'); check('relative cwd rejected', t['isError'])
    t = run(c, 'pwd', cwd='/nonexistent_qa'); check('missing cwd rejected', t['isError'])
    t = run(c, 'pwd', cwd='/etc/passwd'); check('file cwd rejected', t['isError'])
    t = run(c, 'sh -c "echo hi" ; id'); info('semicolon after quoted (no shell):', t['s'].get('stdout'), t['isError'] and t['text'])

    print('--- timeouts and process tree')
    t0 = time.time(); t = run(c, "sh -c 'sleep 8123 & sleep 8124 & wait'", timeout_s=2); dt = time.time() - t0
    check('tree: timed_out', t['s'].get('timed_out') is True, t['s']); check('tree: returned ~2s', 1.8 < dt < 6, dt)
    time.sleep(0.5); left = procs('sleep 812[34]'); check('tree: grandchildren killed', not left, left)
    for x in left: os.kill(int(x), 9)
    t0 = time.time(); t = run(c, "sh -c 'sleep 8125; echo after'", timeout_s=1); dt = time.time() - t0
    check('simple timeout 1s', t['s'].get('timed_out') is True and dt < 5, (t['s'], dt))
    t0 = time.time(); t = run(c, "sh -c 'trap \"\" TERM; sleep 8126'", timeout_s=2); dt = time.time() - t0
    check('SIGTERM-ignoring child still killed (SIGKILL)', t['s'].get('timed_out') is True and dt < 6 and not procs('sleep 8126'), (dt, procs('sleep 8126')))
    t0 = time.time(); t = run(c, "sh -c 'sleep 8127 & echo parent done'", timeout_s=20); dt = time.time() - t0
    left = procs('sleep 8127'); info('parent exits, bg grandchild holds stdout: returned in %.1fs timed_out=%s exit=%s; orphan alive after run: %d' % (dt, t['s'].get('timed_out'), t['s'].get('exit_code'), len(left)))
    for x in left: os.kill(int(x), 9)
    t = run(c, 'sleep 0.2', timeout_s=1); check('fast cmd within timeout', t['s'].get('timed_out') is False, t)

    print('--- output cap')
    t0 = time.time(); t = run(c, "python3 -c \"import sys\nfor i in range(120000): sys.stdout.write('x'*40+'\\n')\"", timeout_s=60); dt = time.time() - t0
    n = len(t['s'].get('stdout', '').encode()); check('stdout capped at ~1MiB', 1000000 < n <= 1048576 + 64 and '[output truncated' in t['s']['stdout'], n); info('time %.1fs' % dt)
    t0 = time.time(); t = run(c, "python3 -c \"import sys\nwhile True: sys.stderr.write('e'*4000)\"", timeout_s=4); dt = time.time() - t0
    check('endless stderr killed at timeout', t['s'].get('timed_out') is True and dt < 12, (dt, t['s'].get('timed_out')))
    check('stderr capped', len(t['s'].get('stderr', '').encode()) <= 1048576 + 64)

    print('--- audit')
    code, j, txt = http(base, 'GET', '/api/v1/audit?limit=1000', adm)
    ev = [e for e in j['events'] if e['action'].startswith('mcp.')]
    check('mcp.run audited with label', any(e['action'] == 'mcp.run' and e['token_label'] == 'claude-code laptop' and re.match(r'cmd=\w+ exit=\d+', e['detail']) for e in ev))
    check('timeout audited', any('timed_out' in e['detail'] for e in ev))
    for k, v in list(V.items()) + [('MP', MP)]:
        check('audit lacks %s' % k, v not in txt)
    check('audit lacks cmd args', 'printf %s' not in txt and '8123' not in txt)
    logs = open(d + '/server.err').read() + open(d + '/server.out').read()
    check('server logs lack values', not any(v in logs for v in list(V.values()) + [MP]))
finally:
    stop(d, p)

# =========================== server 2: allowlist ===========================
d, p, base, adm = start(['--mcp-allow-run'], {'ENVPIN_MCP_RUN_ALLOWLIST': 'echo,printenv,git status'})
try:
    c = seed(base, adm)
    print('--- allowlist (linux)')
    marker = d + '/work/pwned'
    t = run(c, 'echo hello'); check('allowed echo', t['s'].get('stdout') == 'hello\n', t)
    t = run(c, 'echo $SEC_A'); check('no variable expansion: literal', t['s'].get('stdout') == '$SEC_A\n', t['s'])
    t = run(c, 'echo hi; touch ' + marker); check('echo hi; touch -> literal text, no shell', t['s'].get('stdout') == 'hi; touch %s\n' % marker and not os.path.exists(marker), t['s'])
    t = run(c, 'echo hi && touch ' + marker); check('&& not interpreted', not os.path.exists(marker) and '&&' in t['s'].get('stdout', ''), t)
    t = run(c, 'echo hi | touch ' + marker); check('| not interpreted', not os.path.exists(marker), t)
    t = run(c, 'echo hi > ' + marker); check('> redirect not interpreted', not os.path.exists(marker) and '>' in t['s'].get('stdout', ''), t)
    t = run(c, 'echo $(touch %s)' % marker); check('$() not executed', not os.path.exists(marker) and t['s'].get('stdout', '').startswith('$(touch'), t['s'])
    t = run(c, 'echo `touch %s`' % marker); check('backticks not executed', not os.path.exists(marker), t['s'])
    t = run(c, 'echo hi\ntouch ' + marker); check('newline -> just more args to echo', not os.path.exists(marker) and t['s'].get('stdout') == 'hi touch %s\n' % marker, t['s'])
    t = run(c, 'echo hi\x00touch'); check('NUL rejected', t['isError'])
    for bad in ('echox hi', './echo hi', '/bin/echo hi', '/usr/bin/echo hi', 'ECHO hi', 'whoami', 'sh -c id', 'bash -c id', 'env echo hi', '/usr/bin/id', 'echo;id', 'echo&&id', 'echo|id', '$(echo) hi', 'e""cho; id x', '../../bin/echo hi', 'git', 'git log', 'git  push', 'git "status x"', 'git -C / status', 'printenvx'):
        t = run(c, bad); denied = bool(t['isError']) and ('allowlist' in t['text'] or 'invalid' in t['text'] or 'not found' in t['text'])
        check('denied: %r' % bad, denied or bad.startswith('e""cho'), t['text'] or t['s'])
    t = run(c, 'e""cho quote-split'); check('quote-split of allowed word runs only echo', t['s'].get('stdout') == 'quote-split\n', t)
    t = run(c, "ech\\o bs"); check('backslash-escape of allowed word', t['s'].get('stdout') == 'bs\n', t)
    t = run(c, 'git status'); check('git status entry matches (not denied by allowlist)', 'allowlist' not in t['text'], t)
    t = run(c, 'printenv SEC_B'); check('allowed printenv redacts', t['s'].get('stdout') == '[REDACTED:SEC_B]\n', t['s'])
    t = run(c, 'printenv', tok=c.agent2); check('agent2 printenv full dump redacted', 'bravoSecretValue222' not in t['s'].get('stdout', '') and 'alphaSecretValue111' not in t['s'].get('stdout', ''))
    # cwd planting
    plant = d + '/plant/echo'; open(plant, 'w').write('#!/bin/sh\necho PLANTED\n'); os.chmod(plant, 0o755)
    t = run(c, 'echo real', cwd=d + '/plant'); check('cwd-planted echo not executed', t['s'].get('stdout') == 'real\n', t['s'])
    t = run(c, './echo x', cwd=d + '/plant'); check('./echo in cwd denied by allowlist', t['isError'])
    # run-only/other ws
    t = tool(c, c.agent, 'run_with_secrets', {'command': 'echo hi', 'workspace': 'other'}); check('other ws denied', t['isError'])
    t = tool(c, c.agent, 'get_secret', {'workspace': 'default', 'key': 'SEC_A'}); check('run-only get_secret denied (linux)', t['isError'] and 'alphaSecretValue111' not in t['raw'])
    # revoke isolation
    code, _, _ = http(base, 'GET', '/api/v1/tokens', adm)
    code, j, _ = http(base, 'GET', '/api/v1/tokens', adm); aid = [x['id'] for x in j['tokens'] if x['label'] == 'claude-code laptop'][0]
    code, _, _ = http(base, 'DELETE', '/api/v1/tokens/' + aid, adm); check('revoke 204', code == 204, code)
    t = run(c, 'echo hi'); check('revoked agent -> 401', t['status'] == 401, t['status'])
    t = run(c, 'echo hi', tok=c.agent2); check('agent2 unaffected', t['s'].get('stdout') == 'hi\n', t)
    # Origin
    code, j, _ = http(base, 'POST', '/mcp', c.agent2, {'jsonrpc': '2.0', 'id': 1, 'method': 'ping'}, headers={'Origin': 'http://evil.example'}); check('Origin evil -> 403', code == 403, code)
    code, j, _ = http(base, 'POST', '/mcp', c.agent2, {'jsonrpc': '2.0', 'id': 1, 'method': 'ping'}, headers={'Origin': base}); check('Origin same -> 200', code == 200, code)
    code, j, txt = http(base, 'GET', '/api/v1/audit?limit=1000', adm)
    ev = [e for e in j['events'] if e['action'] == 'mcp.run']
    check('allowlist denial audited w/ label', any(e['result'] == 'denied' and 'not in allowlist' in e['detail'] and e['token_label'] == 'claude-code laptop' for e in ev))
    check('audit has no touch/marker args', 'touch' not in txt and 'pwned' not in txt)
finally:
    stop(d, p)

# =========================== server 3: allow_run false ===========================
d, p, base, adm = start([])
try:
    c = seed(base, adm)
    marker = d + '/work/ran'
    t = run(c, 'touch ' + marker); check('disabled: isError', t['isError'] and 'disabled' in t['text'], t); check('disabled: not executed', not os.path.exists(marker))
    t = run(c, 'touch ' + marker, tok=adm); check('disabled for admin too', t['isError'] and not os.path.exists(marker))
finally:
    stop(d, p)

print('FAILS: %d %s' % (len(fails), '; '.join(fails)))
sys.exit(1 if fails else 0)
