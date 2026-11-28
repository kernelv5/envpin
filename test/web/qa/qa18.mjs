// Independent QA run for T18 (import/export, audit, backup/restore screens).
// Usage: BIN=<built envpin binary> node test/web/qa/qa18.mjs      (env: CHROME, SHOTS)
// Starts two servers (S, R) in temp dirs on random ports, drives a real Chrome via CDP, stops only its own PIDs.
import { spawn } from 'node:child_process';
import { createServer } from 'node:net';
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, readdirSync, rmSync, existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { launchChrome, Page, sleep } from '../cdp.mjs';

const BIN = process.env.BIN;
if (!BIN) throw new Error('set BIN');
const WORK = mkdtempSync(join(tmpdir(), 'envpin-qa18run-'));
const SHOTS = process.env.SHOTS || join(WORK, 'shots');
mkdirSync(SHOTS, { recursive: true });
const DL = join(WORK, 'dl');
mkdirSync(DL);
let phase = '';
let fails = 0, total = 0;
const check = (name, cond, detail = '') => {
  total++;
  if (!cond) fails++;
  console.log(`${cond ? 'PASS' : 'FAIL'} [${phase}] ${name}${cond ? '' : ' :: ' + String(detail).slice(0, 400)}`);
};
const procs = [];
const freePort = () => new Promise((res, rej) => { const s = createServer(); s.on('error', rej); s.listen(0, '127.0.0.1', () => { const { port } = s.address(); s.close(() => res(port)); }); });
async function startServer(name) {
  const root = mkdtempSync(join(tmpdir(), `envpin-qa18-${name}-`));
  const appdata = join(root, 'appdata'); mkdirSync(appdata);
  const port = await freePort();
  const env = { ...process.env, HOME: root, USERPROFILE: root, APPDATA: appdata, LOCALAPPDATA: appdata, ENVPIN_CONFIG: join(root, 's.yaml'), ENVPIN_CLIENT_CONFIG: join(root, 'c.yaml') };
  const proc = spawn(BIN, ['server', '--port', String(port), '--data-dir', join(root, 'data'), '--key-file', join(root, 'master.key'), '--config', env.ENVPIN_CONFIG], { env, stdio: 'ignore' });
  procs.push(proc);
  const base = `http://127.0.0.1:${port}`;
  for (let i = 0; i < 80; i++) { try { if ((await fetch(base + '/api/v1/health')).ok) break; } catch {} await sleep(250); }
  const file = join(root, 'data', 'admin-token.txt');
  for (let i = 0; i < 40 && !existsSync(file); i++) await sleep(250);
  const txt = readFileSync(file, 'utf8');
  const pick = (k) => (new RegExp('^' + k + '=(.*)$', 'm').exec(txt) || [])[1]?.trim();
  return { root, port, base, token: pick('admin_token'), password: pick('web_password') };
}
async function api(srv, method, path, body, { token = srv.token, headers = {}, raw = false } = {}) {
  const h = { ...headers };
  if (token) h.Authorization = 'Bearer ' + token;
  if (body !== undefined && !(body instanceof Uint8Array) && typeof body !== 'string') { h['Content-Type'] = 'application/json'; body = JSON.stringify(body); }
  const r = await fetch(srv.base + '/api/v1' + path, { method, headers: h, body });
  const buf = Buffer.from(await r.arrayBuffer());
  const ct = r.headers.get('content-type') || '';
  let json = null;
  if (ct.includes('json')) try { json = JSON.parse(buf.toString('utf8')); } catch {}
  return { status: r.status, json, buf, text: buf.toString('utf8'), headers: r.headers };
}
async function sessionOf(srv, name, pw) {
  const r = await fetch(srv.base + '/api/v1/auth/login', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ username: name, password: pw }) });
  const j = await r.json().catch(() => null);
  const cookie = (r.headers.getSetCookie?.() || []).map((c) => c.split(';')[0]).join('; ');
  return { status: r.status, cookie, csrf: j?.csrf_token, json: j };
}
const sreq = (srv, s, method, path, body, withCsrf = true, extra = {}) => {
  const headers = { Cookie: s.cookie, ...extra };
  if (withCsrf) headers['X-CSRF-Token'] = s.csrf;
  return api(srv, method, path, body, { token: null, headers });
};
const stopAll = () => procs.forEach((p) => { try { p.kill(); } catch {} });

let chrome, P, S, R;
const CANARY = 'QAcanary-9f3k2-VALUE';
const CANARY2 = 'QAcanary-7x1m4-OTHER';
const XSS = ['<img src=x onerror=window.__xss=1>', '<script>window.__xss=2</script>', '"><svg onload=window.__xss=3>'];
const toastText = () => P.eval(`[...document.querySelectorAll('#toasts .toast')].map(t => t.textContent).join(' | ')`);
const go = async (hash) => { await P.eval(`location.hash = ${JSON.stringify(hash)}`); await sleep(500); };
async function login(user, pw) {
  await P.waitFor(`!!document.querySelector('input[name=username]')`);
  await P.type('input[name=username]', user);
  await P.type('input[name=password]', pw);
  await P.click('button[type=submit]', 'Sign in');
  await P.waitFor(`!!document.querySelector('.app-header') || !!document.querySelector('.banner.error:not([hidden])')`);
}
async function signOut() { await P.click('button', 'Sign out'); await P.waitFor(`!!document.querySelector('input[name=username]')`); }
async function setFiles(selector, paths) {
  const { result } = await P.t.send('Runtime.evaluate', { expression: `document.querySelector(${JSON.stringify(selector)})` });
  await P.t.send('DOM.setFileInputFiles', { files: paths, objectId: result.objectId });
  await sleep(250);
}
async function waitDownload(re, timeout = 8000) {
  const end = Date.now() + timeout;
  while (Date.now() < end) {
    const f = readdirSync(DL).find((n) => re.test(n) && !n.endsWith('.crdownload'));
    if (f) { await sleep(200); return join(DL, f); }
    await sleep(100);
  }
  throw new Error('no download ' + re);
}
const dlFiles = () => readdirSync(DL).filter((n) => n !== 'downloads.htm');
const clearDL = () => dlFiles().forEach((f) => { try { rmSync(join(DL, f), { force: true }); } catch {} });
const noXSS = async (label) => {
  const r = await P.eval(`({ xss: typeof window.__xss !== 'undefined', inl: document.querySelectorAll('script:not([src])').length, on: [...document.querySelectorAll('*')].filter(e => [...e.attributes].some(a => /^on/i.test(a.name))).length, imgs: document.querySelectorAll('main img, dialog img').length, svgs: document.querySelectorAll('main svg[onload]').length })`);
  check(`XSS none: ${label}`, !r.xss && r.inl === 0 && r.on === 0 && r.imgs === 0 && P.dialogs.length === 0, JSON.stringify(r));
};
const overflow = () => P.eval(`document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1`);
const imp = (f) => setFiles('main input[type=file]', [f]);
const submitImport = async () => { await P.click('button[type=submit]', 'Import'); await P.waitFor(`document.querySelector('.import-result .result-box') || document.querySelector('.banner.error:not([hidden])')`, 10000); await sleep(200); };

async function cleanup() {
  try { chrome?.close(); } catch {}
  stopAll();
  await sleep(1500);
  for (const d of [WORK, S?.root, R?.root]) if (d) try { rmSync(d, { recursive: true, force: true }); } catch {}
}

try {
  S = await startServer('S');
  R = await startServer('R');
  chrome = await launchChrome({ port: await freePort(), chrome: process.env.CHROME });
  P = new Page(chrome);
  await P.init({ width: 1280, height: 800 });
  await chrome.browser.send('Browser.setDownloadBehavior', { behavior: 'allow', downloadPath: DL });

  // ---------------------------------------------------------------- fixtures
  for (const w of ['dev', 'prod']) await api(S, 'POST', '/workspaces', { name: w });
  const mkUser = async (name, role, grants) => {
    const c = await api(S, 'POST', '/users', { name, password: name + '-password-1', role });
    if (c.status !== 201) return c;
    for (const [w, a] of Object.entries(grants || {})) await api(S, 'POST', `/users/${c.json.id}/grants`, { workspace: w, access: a });
    return c;
  };
  await mkUser('reader', 'user', { dev: 'read' });
  await mkUser('writer', 'user', { dev: 'read-write' });
  const xssUser = await mkUser(XSS[0], 'user', {});
  const xssUser2 = await mkUser('"><svg onload=window.__xss=3>', 'user', {});
  const xssWs = await api(S, 'POST', '/workspaces', { name: '<img src=x onerror=window.__xss=1>' });
  const xssTok = await api(S, 'POST', '/tokens', { label: XSS[1] + XSS[0], workspaces: ['dev'], read_only: true });
  await api(S, 'POST', '/tokens', { label: XSS[2], workspaces: ['dev'], run_only: true });
  await api(S, 'PUT', '/workspaces/dev/items/A_ONE', { value: CANARY, tags: ['x', 'y'] });
  await api(S, 'PUT', '/workspaces/dev/items/A_TWO', { value: CANARY2, tags: ['x'] });
  await api(S, 'PUT', '/workspaces/dev/items/A_THREE', { value: 'three', tags: ['y'] });
  await api(S, 'PUT', '/workspaces/dev/items/NOTE_ONE', { value: '# note body', type: 'note', tags: ['x', 'y'] });
  phase = 'fixtures';
  check('xss-named user/workspace/token creation outcome recorded', true, `user:${xssUser.status} user2:${xssUser2.status} ws:${xssWs.status} tok:${xssTok.status}`);
  console.log(`INFO fixture statuses user:${xssUser.status} user2:${xssUser2.status} ws:${xssWs.status} tok:${xssTok.status}`);

  // ---------------------------------------------------------------- API-level: roles, CSRF
  phase = 'api-roles';
  for (const [u, label] of [['reader', 'read grant'], ['writer', 'read-write grant']]) {
    const s = await sessionOf(S, u, u + '-password-1');
    check(`${u}: login ok`, s.status === 200 && s.csrf, JSON.stringify(s.json));
    for (const [m, p, b] of [['GET', '/audit'], ['GET', '/users'], ['POST', '/backup', { passphrase: 'a-long-passphrase-1' }], ['POST', '/restore', 'xx'], ['GET', '/server'], ['PUT', '/settings', { ui_idle_timeout: '10m' }], ['POST', '/users', { name: 'zz', password: 'zzzzzzzzzz1' }], ['POST', '/workspaces', { name: 'zzz' }]]) {
      const r = await sreq(S, s, m, p, b, true, p === '/restore' ? { 'X-Backup-Passphrase': 'whatever-pass-1' } : {});
      check(`${label}: session ${m} ${p} refused`, r.status === 403, `${r.status} ${r.text.slice(0, 100)}`);
    }
    const tk = await api(S, 'POST', '/tokens', { user: u, workspaces: ['dev'], label: 'qa-' + u }, { token: null, headers: { Cookie: s.cookie, 'X-CSRF-Token': s.csrf } });
    if (tk.status === 201 && tk.json?.token) {
      const a = await api(S, 'GET', '/audit', undefined, { token: tk.json.token });
      check(`${label}: own bearer token cannot read /audit`, a.status === 403, a.status);
    }
  }
  const rd = await sessionOf(S, 'reader', 'reader-password-1');
  const ri = await sreq(S, rd, 'POST', '/workspaces/dev/import', 'ZZ=1\n');
  check('read-only grant: import refused 403', ri.status === 403, ri.status);
  check('read-only grant: nothing imported', (await api(S, 'GET', '/workspaces/dev/items/ZZ')).status === 404);
  const re = await sreq(S, rd, 'GET', '/workspaces/dev/export?format=env');
  check('read-only grant: export allowed (read)', re.status === 200 && re.text.includes(CANARY), re.status);
  const rx = await sreq(S, rd, 'GET', '/workspaces/prod/export?format=env');
  check('reader: export of ungranted workspace refused (404/403)', [403, 404].includes(rx.status), rx.status);

  phase = 'api-csrf';
  const ad = await sessionOf(S, 'admin', S.password);
  check('admin session login', ad.status === 200 && ad.csrf, ad.status);
  for (const [m, p, b] of [['POST', '/workspaces/dev/import', 'CSRF_T=1\n'], ['POST', '/backup', { passphrase: 'a-long-passphrase-1' }], ['POST', '/workspaces', { name: 'csrfws' }], ['PUT', '/workspaces/dev/items/CSRF_I', { value: 'v' }], ['POST', '/users', { name: 'csrfu', password: 'csrfu-password1' }]]) {
    const r1 = await sreq(S, ad, m, p, b, false);
    const r2 = await sreq(S, ad, m, p, b, false, { 'X-CSRF-Token': 'wrong-token' });
    check(`CSRF: ${m} ${p} without header refused`, r1.status === 403 || r1.status === 401, r1.status);
    check(`CSRF: ${m} ${p} with wrong header refused`, r2.status === 403 || r2.status === 401, r2.status);
  }
  check('CSRF: nothing was created by refused requests', (await api(S, 'GET', '/workspaces/dev/items/CSRF_T')).status === 404 && (await api(S, 'GET', '/workspaces/dev/items/CSRF_I')).status === 404);
  check('CSRF: import with correct header works', (await sreq(S, ad, 'POST', '/workspaces/dev/import', 'CSRF_T=1\n')).status === 200);
  const cr = await sreq(S, ad, 'GET', '/audit?limit=5', undefined, false);
  check('GET (safe) with cookie needs no CSRF', cr.status === 200, cr.status);
  const ov = await api(S, 'POST', '/workspaces/dev/import', Buffer.alloc(17 * 1024 * 1024, 65));
  check('oversized import (17 MiB) refused by server with 4xx', ov.status >= 400 && ov.status < 500, ov.status);
  const shortBk = await api(S, 'POST', '/backup', { passphrase: 'short' });
  check('server refuses short backup passphrase', shortBk.status === 400, shortBk.status);

  // ---------------------------------------------------------------- browser: admin import
  await P.goto(S.base + '/');
  await login('admin', S.password);
  phase = 'import';
  const f = (n, c) => { const p = join(WORK, n); writeFileSync(p, c); return p; };
  const envFile = f('mix.env', [
    '# leading comment', '', `export EXP_KEY=${CANARY}`, 'DQ="dq with \\"escaped\\" and $HOME and `tick`"', "SQ='single $HOME `x` \"dq\"'",
    'INLINE=plain # trailing comment', 'UNI=héllo 日本 😀', 'MULTI="line1\nline2"', '  SPACED  =  sp  ', 'EMPTYV=', ''].join('\n'));
  await go('#/w/prod/import-export');
  await P.wait('h1', 'Import / export');
  await imp(envFile);
  await P.type('#imp-tags', 'qa-tag'); await P.key('Enter');
  await submitImport();
  const t1 = await P.text('.import-result');
  const prodItems = (await api(S, 'GET', '/workspaces/prod/items')).json.items;
  const pm = Object.fromEntries(prodItems.map((i) => [i.key, i]));
  console.log('INFO prod keys:', Object.keys(pm).join(','), '| UI:', t1.replace(/\s+/g, ' ').slice(0, 300));
  check('import landed only in chosen workspace prod', !!pm.EXP_KEY && !(await api(S, 'GET', '/workspaces/dev/items/EXP_KEY')).json?.key);
  check('export prefix stripped / value ok', pm.EXP_KEY?.value === CANARY);
  check('double-quoted escapes and $ and backtick preserved', pm.DQ?.value === 'dq with "escaped" and $HOME and `tick`', JSON.stringify(pm.DQ?.value));
  check('single-quoted literal', pm.SQ?.value === 'single $HOME `x` "dq"', JSON.stringify(pm.SQ?.value));
  check('inline comment stripped', pm.INLINE?.value === 'plain', JSON.stringify(pm.INLINE?.value));
  check('unicode intact', pm.UNI?.value === 'héllo 日本 😀', JSON.stringify(pm.UNI?.value));
  check('multi-line quoted value', pm.MULTI?.value === 'line1\nline2', JSON.stringify(pm.MULTI?.value));
  check('spaced key/value trimmed', pm.SPACED?.value === 'sp', JSON.stringify(pm.SPACED?.value));
  check('tags applied', pm.EXP_KEY?.tags?.includes('qa-tag'));
  const apiImported = (await api(S, 'GET', '/workspaces/prod/items')).json.items.length;
  const uiCount = Number((/(\d+)\s*imported/i.exec(t1) || [])[1]);
  check('UI imported count equals items stored', uiCount === apiImported, `ui ${uiCount} api ${apiImported}`);
  check('result screen shows no values', !t1.includes(CANARY) && !t1.includes('single $HOME'), t1.slice(0, 200));

  // JSON flat with XSS in key? (invalid key) and item format
  const jflat = f('flat.json', JSON.stringify({ FLAT_A: 'fa', FLAT_B: 'fb' }));
  await imp(jflat); await submitImport();
  const tj = await P.text('.import-result');
  check('flat JSON: 2 imported shown', /2\s*imported/i.test(tj), tj.replace(/\s+/g, ' ').slice(0, 200));
  check('flat JSON stored', (await api(S, 'GET', '/workspaces/prod/items/FLAT_B')).json?.value === 'fb');
  const jitems = f('items.json', JSON.stringify([
    { key: 'ITEM_X', value: 'ix', type: 'secret', tags: [XSS[0], 'ok-tag'], description: XSS[1] + ' <b>bold</b>' },
    { key: 'NOTE_X', value: '# note <img src=x onerror=window.__xss=1> <script>window.__xss=2</script>\n```js\nalert(1)\n```', type: 'note', tags: ['n'], description: XSS[2] },
    { key: XSS[0], value: 'x' },
  ]));
  await imp(jitems); await submitImport();
  const tji = await P.text('.import-result');
  const errBanner = await P.text('.banner.error:not([hidden])');
  console.log('INFO item-format import UI:', tji.replace(/\s+/g, ' ').slice(0, 250), '| err:', errBanner);
  check('item-format with markup key: all-or-nothing error or literal text (no crash)', tji.length > 0 || errBanner.length > 0);
  await noXSS('import result');
  // retry without the invalid key
  const jitems2 = f('items2.json', JSON.stringify([
    { key: 'ITEM_X', value: 'ix', type: 'secret', tags: ['ok-tag'], description: XSS[1] + ' <b>bold</b>' },
    { key: 'NOTE_X', value: '# note <img src=x onerror=window.__xss=1> <script>window.__xss=2</script>\n```js\nalert(1)\n```', type: 'note', tags: ['n'], description: XSS[2] },
  ]));
  await imp(jitems2); await submitImport();
  await noXSS('import result 2');
  const ix = (await api(S, 'GET', '/workspaces/prod/items/ITEM_X')).json;
  console.log('INFO ITEM_X stored tags/desc:', JSON.stringify(ix?.tags), JSON.stringify(ix?.description));
  check('item-format import stored description', !!ix?.description?.includes('<script>'), JSON.stringify(ix));
  await go('#/w/prod/items'); await P.wait('table, .item-list, main', null, null, 8000); await sleep(600);
  await noXSS('items screen (markup tags/desc)');
  const itemsText = await P.text('main');
  check('items screen shows markup literally', itemsText.includes('<img') || itemsText.includes('ok-tag'), itemsText.slice(0, 200));
  // open the note and the secret editor with markup
  await go('#/w/prod/notes'); await sleep(700); await noXSS('notes list'); await go('#/w/prod/notes/NOTE_X/edit'); await sleep(1200); await noXSS('note editor + preview'); check('note editor shows the note', (await P.eval('document.body.innerText')).includes('NOTE_X') || (await P.eval('document.querySelector("textarea")?.value||""')).includes('note'), 'editor not shown');
  await go('#/w/dev/items'); await sleep(300);

  // overwrite / skipped / unchanged consistency with API
  await go('#/w/prod/import-export');
  const ow = f('ow.env', 'EXP_KEY=' + CANARY + '\nDQ=changed\nBRAND_NEW=1\n');
  await imp(ow); await submitImport();
  const tw = await P.text('.import-result').then((t) => t.replace(/\s+/g, ' '));
  check('no overwrite: 2 skipped 1 imported', /2\s*skipped/i.test(tw) && /1\s*imported/i.test(tw), tw.slice(0, 200));
  check('no overwrite: DQ not changed', (await api(S, 'GET', '/workspaces/prod/items/DQ')).json.value.startsWith('dq with'));
  await imp(f('ow2.env', 'EXP_KEY=' + CANARY + '\nDQ=changed\n'));
  await P.click('label.switch', 'Overwrite existing keys');
  await submitImport();
  const tw2 = await P.text('.import-result').then((t) => t.replace(/\s+/g, ' '));
  check('overwrite: 1 updated 1 unchanged', /1\s*updated/i.test(tw2) && /1\s*unchanged/i.test(tw2), tw2.slice(0, 200));
  check('overwrite: DQ changed in API', (await api(S, 'GET', '/workspaces/prod/items/DQ')).json.value === 'changed');

  // bad & oversize & empty
  const bad = f('bad.env', 'this is =not valid\n1BAD=x\n');
  await imp(bad); await submitImport();
  const eb = await P.text('.banner.error:not([hidden])');
  check('bad file: visible error', eb.length > 0 && !eb.includes('x\n'), eb);
  const badJson = f('bad.json', '{"a": [1,');
  await imp(badJson); await submitImport();
  check('malformed JSON: visible error', (await P.text('.banner.error:not([hidden])')).length > 0);
  const big = f('big.env', 'A=' + 'x'.repeat(17 * 1024 * 1024));
  await imp(big); await sleep(300);
  const fe = await P.text('.field-error');
  check('oversized file: visible error and import disabled', fe.length > 0 && await P.eval(`document.querySelector('main form button[type=submit]').disabled`), fe);

  // ---------------------------------------------------------------- export
  phase = 'export';
  await go('#/w/dev/import-export');
  await P.wait('h1', 'Import / export');
  const exportAndCompare = async (fmt, tags, type, query, re) => {
    clearDL();
    await P.eval(`(() => { const s = document.querySelectorAll('main select'); s[0].value = ${JSON.stringify(fmt)}; s[0].dispatchEvent(new Event('change',{bubbles:true})); s[1].value = ${JSON.stringify(type)}; s[1].dispatchEvent(new Event('change',{bubbles:true})); })()`);
    for (const t of tags) { await P.type('#exp-tags', t); await P.key('Enter'); }
    const before = P.requests.length;
    await P.click('button[type=submit]', 'Export');
    await P.wait('dialog, [role=dialog]');
    const dtxt = await P.text('dialog, [role=dialog]');
    check(`export ${fmt} ${tags}/${type}: clear-text warning + confirmation shown`, /clear text|clear-text/i.test(dtxt) && await P.exists('#exp-ack'), dtxt.slice(0, 120));
    check('no export request before confirmation', !P.requests.slice(before).some((r) => /\/export/.test(r.url)));
    return { before };
  };
  let ctx = await exportAndCompare('env', ['x', 'y'], 'secret', '', /\.env$|envpin/);
  // cancel
  await P.click('button', 'Cancel'); await sleep(400);
  check('cancel: no export request', !P.requests.slice(ctx.before).some((r) => /\/export/.test(r.url)));
  check('cancel: nothing downloaded', dlFiles().length === 0);
  check('cancel: dialog closed', !(await P.exists('dialog[open]')));
  // Escape also cancels
  await P.click('button[type=submit]', 'Export'); await P.wait('#exp-ack'); await P.key('Escape'); await sleep(400);
  check('Escape closes dialog without request', !(await P.exists('#exp-ack')) && !P.requests.slice(ctx.before).some((r) => /\/export/.test(r.url)));
  // confirm
  await P.click('button[type=submit]', 'Export'); await P.wait('#exp-ack');
  await P.click('label.check-line', 'I understand');
  const mid = P.requests.length;
  await P.click('dialog button[type=submit], [role=dialog] button[type=submit]', 'Download');
  const dlf = await waitDownload(/\.env$|envpin/);
  const dlText = readFileSync(dlf, 'utf8');
  const apiEnv = (await api(S, 'GET', '/workspaces/dev/export?format=env&tag=x&tag=y&type=secret')).text;
  console.log('INFO export env:', JSON.stringify(dlText.slice(0, 200)));
  check('env export (tags x AND y, secrets only) equals API export', dlText === apiEnv, `${JSON.stringify(dlText)} vs ${JSON.stringify(apiEnv)}`);
  check('AND filter: only A_ONE', dlText.includes('A_ONE') && !dlText.includes('A_TWO') && !dlText.includes('A_THREE'));
  check('export request made after confirmation with tags', P.requests.slice(mid).some((r) => /\/export\?/.test(r.url) && /tag=x/.test(r.url) && /tag=y/.test(r.url)), JSON.stringify(P.requests.slice(mid).map((r) => r.url)));
  await sleep(500);
  // JSON, type note
  await P.eval(`(() => { const s = document.querySelectorAll('main select'); s[0].value='json'; s[0].dispatchEvent(new Event('change',{bubbles:true})); s[1].value='note'; s[1].dispatchEvent(new Event('change',{bubbles:true})); })()`);
  clearDL();
  await P.click('button[type=submit]', 'Export'); await P.wait('#exp-ack');
  await P.click('label.check-line', 'I understand');
  await P.click('dialog button[type=submit]', 'Download');
  const jf = await waitDownload(/\.json$/);
  const jdl = JSON.parse(readFileSync(jf, 'utf8'));
  const japi = (await api(S, 'GET', '/workspaces/dev/export?format=json&tag=x&tag=y&type=note')).json;
  const strip = (o) => { const c = JSON.parse(JSON.stringify(o)); const walk = (x) => { if (x && typeof x === 'object') { for (const k of Object.keys(x)) { if (/exported_at|^time$/.test(k)) delete x[k]; else walk(x[k]); } } }; walk(c); return c; };
  check('JSON export (tags x,y + note) equals API export', JSON.stringify(strip(jdl)) === JSON.stringify(strip(japi)), JSON.stringify(jdl).slice(0, 200) + ' vs ' + JSON.stringify(japi).slice(0, 200));
  check('JSON note-only content', JSON.stringify(jdl).includes('NOTE_ONE') && !JSON.stringify(jdl).includes('A_ONE'));
  await P.click('button', 'Cancel').catch(() => {});

  // ---------------------------------------------------------------- audit actions (admin)
  phase = 'audit-actions';
  await api(S, 'GET', '/workspaces/dev/items/A_ONE?reveal=true');
  await go('#/audit');
  await P.wait('h1', 'Audit log');
  await P.waitFor(`!document.querySelector('.results .loading') && document.querySelector('.audit-table')`);
  const setF = async (vals) => {
    await P.eval(`(() => { for (const n of ['user','token','workspace','key','action','since','until']) document.querySelector('[name='+n+']').value=''; document.querySelector('[name=limit]').value='500'; document.querySelector('[name=result]').value=''; })()`);
    for (const [n, v] of Object.entries(vals)) await P.eval(`document.querySelector('[name=${n}]').value = ${JSON.stringify(v)}`);
    await P.click('button[type=submit]', 'Apply filters');
    await P.waitFor(`!document.querySelector('.results .loading')`); await sleep(250);
  };
  const rowsOf = () => P.eval(`[...document.querySelectorAll('.audit-table tbody tr')].map(tr => [...tr.children].map(td => td.innerText.trim()))`);
  const hasAct = async (action, extra = {}) => { await setF({ action, ...extra }); const r = await rowsOf(); return r.length; };
  for (const a of ['import', 'export', 'reveal', 'backup', 'login']) {
    if (a === 'backup') continue;
    check(`audit shows '${a}' entries for what was just done`, (await hasAct(a)) > 0);
  }
  const allText = await (async () => { await setF({}); return P.text('main'); })();
  check('audit screen contains no canary secret value', !allText.includes(CANARY) && !allText.includes(CANARY2) && !allText.includes('changed') || !allText.includes(CANARY));
  const apiAll = (await api(S, 'GET', '/audit?limit=1000')).json;
  check('API audit contains no secret value', !JSON.stringify(apiAll).includes(CANARY) && !JSON.stringify(apiAll).includes(CANARY2) && !JSON.stringify(apiAll).includes('single $HOME'));
  await noXSS('audit log (markup user/token/ws)');
  // filters vs API
  const cmp = async (label, vals, q) => {
    await setF(vals);
    const ui = await rowsOf();
    const a = (await api(S, 'GET', '/audit?limit=500&' + q)).json.events;
    check(`audit filter ${label}: UI rows (${ui.length}) == API (${a.length})`, ui.length === a.length && ui.length > 0, `${ui.length} vs ${a.length}`);
    return ui;
  };
  let ui = await cmp('user=reader', { user: 'reader' }, 'user=reader');
  check('user filter narrows to that user', ui.every((r) => r[1].includes('reader')), JSON.stringify(ui[0]));
  ui = await cmp('workspace=prod', { workspace: 'prod' }, 'workspace=prod');
  check('workspace filter narrows', ui.every((r) => r[4].includes('prod')));
  ui = await cmp('key=A_ONE', { key: 'A_ONE' }, 'key=A_ONE');
  check('key filter narrows', ui.every((r) => r[5].includes('A_ONE')));
  ui = await cmp('action=reveal', { action: 'reveal' }, 'action=reveal');
  check('action filter narrows', ui.every((r) => r[6].startsWith('reveal')));
  ui = await cmp('combine workspace=dev+action=import', { workspace: 'dev', action: 'import' }, 'workspace=dev&action=import');
  check('combined narrower than either alone', ui.length <= (await (async () => { await setF({ workspace: 'dev' }); return (await rowsOf()).length; })()));
  await cmp('token label', { token: 'qa-reader' }, 'token=qa-reader').catch(() => {});
  const today = new Date(); const ymd = (d) => d.getFullYear() + '-' + String(d.getMonth() + 1).padStart(2, '0') + '-' + String(d.getDate()).padStart(2, '0');
  await setF({ since: ymd(today) });
  const nSince = (await rowsOf()).length;
  await setF({ since: ymd(new Date(Date.now() + 2 * 86400000)) });
  const nFut = (await rowsOf()).length;
  await setF({ until: ymd(new Date(Date.now() - 2 * 86400000)) });
  const nPast = (await rowsOf()).length;
  check('date filters: since today > 0, future 0, until past 0', nSince > 0 && nFut === 0 && nPast === 0, `${nSince}/${nFut}/${nPast}`);

  // ---------------------------------------------------------------- backup UI
  phase = 'backup';
  await go('#/backup');
  await P.wait('h1', 'Backup / restore');
  const passTypes = await P.eval(`[...document.querySelectorAll('main input')].filter(i => /passphrase/i.test(i.name)).map(i => i.type)`);
  check('all passphrase fields are type=password', passTypes.length === 3 && passTypes.every((t) => t === 'password'), JSON.stringify(passTypes));
  const bkSubmit = async (p1, p2) => {
    await P.type('input[name=backup-passphrase]', p1); await P.type('input[name=backup-passphrase-confirm]', p2 ?? p1);
    await P.click('button[type=submit]', 'Download backup'); await sleep(500);
  };
  clearDL();
  await bkSubmit('', ''); check('backup: empty passphrase refused', dlFiles().length === 0);
  await bkSubmit('short1', 'short1'); check('backup: short passphrase refused', dlFiles().length === 0);
  await bkSubmit('longenough-pass-1', 'longenough-pass-2'); check('backup: mismatch refused', dlFiles().length === 0);
  await bkSubmit(' padded-pass-phrase ', ' padded-pass-phrase '); check('backup: leading/trailing space refused', dlFiles().length === 0);
  const GOOD = 'correct horse battery staple';
  await bkSubmit(GOOD, GOOD);
  const bf = await waitDownload(/\.etb$|backup/);
  const bbytes = readFileSync(bf);
  const hay = [bbytes.toString('latin1'), bbytes.toString('utf16le'), bbytes.toString('base64')].join('\n');
  check('backup file has no clear-text values or names', !hay.includes(CANARY) && !hay.includes(CANARY2) && !hay.includes('A_ONE') && !hay.includes('admin-password'), 'found canary');
  check('backup file is non-trivial binary', bbytes.length > 200);
  check('passphrase fields cleared after backup', await P.eval(`[...document.querySelectorAll('input[type=password]')].every(i => i.value === '')`));
  check('no passphrase in page URL', !(await P.eval('location.href')).includes('correct'));
  const bkCopy = join(WORK, 'keep.etb'); writeFileSync(bkCopy, bbytes);
  // audit entry for backup
  await go('#/audit'); await P.waitFor(`document.querySelector('.audit-table')`);
  check("audit shows 'backup' entry", (await hasAct('backup')) > 0);
  const apiAudit2 = JSON.stringify((await api(S, 'GET', '/audit?limit=1000')).json);
  check('audit has no passphrase', !apiAudit2.includes(GOOD));

  // restore on R (browser): wrong pass then right pass
  phase = 'restore';
  await P.goto(R.base + '/');
  await login('admin', R.password);
  await api(R, 'PUT', '/workspaces/default/items/R_OWN', { value: 'rown' }).catch(() => {});
  await api(R, 'POST', '/workspaces', { name: 'r-only' });
  await go('#/backup'); await P.wait('h1', 'Backup / restore');
  await setFiles('main input[type=file]', [bkCopy]);
  await P.type('input[name=restore-passphrase]', 'definitely the wrong one');
  await P.click('button[type=submit]', 'Restore…');
  await P.wait('#restore-confirm');
  check('destructive confirmation shown before any restore request', !P.requests.some((r) => /\/restore/.test(r.url)));
  await P.type('#restore-confirm', 'RESTORE');
  await P.click('dialog button[type=submit]', 'Restore and replace');
  await sleep(2000);
  const dtext = await P.text('dialog');
  check('wrong passphrase: visible error in dialog', /passphrase|decrypt|wrong|incorrect/i.test(dtext) && await P.exists('.app-header'), dtext.slice(0, 200));
  check('wrong passphrase: data unchanged (r-only exists, no dev ws)', (await api(R, 'GET', '/workspaces')).json.workspaces.some((w) => w.name === 'r-only') && !(await api(R, 'GET', '/workspaces')).json.workspaces.some((w) => w.name === 'dev'));
  check('wrong passphrase: R admin token still valid', (await api(R, 'GET', '/ping')).status === 200);
  await P.key('Escape'); await sleep(300);
  await P.eval(`document.querySelectorAll('dialog').forEach(d => { try { d.close(); } catch {} d.remove(); })`);
  await P.eval(`document.querySelector('input[name=restore-passphrase]').value=''`);
  await P.type('input[name=restore-passphrase]', GOOD);
  await P.click('button[type=submit]', 'Restore…'); await P.wait('#restore-confirm');
  await P.type('#restore-confirm', 'RESTORE');
  await P.click('dialog button[type=submit]', 'Restore and replace');
  await P.waitFor(`!!document.querySelector('input[name=username]')`, 15000);
  const lockMsg = await P.text('body');
  check('restore: login screen with explanation', /restored|sign in/i.test(lockMsg), lockMsg.slice(0, 160));
  check('restore: no passphrase left in inputs', await P.eval(`[...document.querySelectorAll('input')].every(i => !/correct horse|wrong one/.test(i.value))`));
  const wsR = (await api(S === R ? S : R, 'GET', '/workspaces', undefined, { token: S.token })).json?.workspaces?.map((w) => w.name) || [];
  check('restore: S admin token works on R and R data replaced', wsR.includes('dev') && wsR.includes('prod') && !wsR.includes('r-only'), JSON.stringify(wsR));
  const ra = (await api(R, 'GET', '/workspaces/dev/items/A_ONE', undefined, { token: S.token })).json;
  check('restore: values correct via API', ra?.value === CANARY, JSON.stringify(ra));
  check('restore: old R admin token revoked', (await api(R, 'GET', '/ping')).status === 401);
  await login('admin', S.password);
  check('restore: S admin password logs in on R', await P.exists('.app-header'));
  await go('#/w/prod/items'); await sleep(500);
  check('restore: restored items visible in UI', (await P.text('main')).includes('EXP_KEY'));
  await go('#/audit'); await P.waitFor(`document.querySelector('.audit-table')`);
  check("audit on R shows 'restore'", (await hasAct('restore')) > 0);
  await signOut();

  // ---------------------------------------------------------------- non-admin browser
  phase = 'roles-ui';
  await P.goto(S.base + '/');
  await login('writer', 'writer-password-1');
  const navT = await P.text('nav, .app-nav, header');
  check('writer (rw): no Users/Audit/Backup in nav', !/Users|Audit log|Backup/.test(await P.eval(`[...document.querySelectorAll('.nav-link')].map(a=>a.textContent).join('|')`)), navT.slice(0, 200));
  const reqBefore = P.requests.length;
  for (const h of ['#/audit', '#/backup', '#/users']) {
    await go(h); await sleep(400);
    const body = await P.text('main');
    check(`writer: direct nav ${h} -> no access`, /don.t have access|not allowed|forbidden/i.test(body) && !(await P.exists('.audit-table')) && !(await P.exists('input[name=backup-passphrase]')), body.slice(0, 120));
  }
  check('writer: no /audit, /users data requests made', !P.requests.slice(reqBefore).some((r) => /\/api\/v1\/(audit|users|backup)/.test(r.url)), JSON.stringify(P.requests.slice(reqBefore).map((r) => r.url)));
  await go('#/settings'); await sleep(400);
  check('writer: settings has no backup/restore', !/Restore|backup passphrase/i.test(await P.text('main')));
  await go('#/w/dev/import-export'); await sleep(400);
  check('writer (rw): import and export visible', await P.exists('main input[type=file]') && await P.exists('button[type=submit]', 'Export'));
  const wf = f('w.env', 'W_KEY=wv\n'); await imp(wf); await submitImport();
  check('writer: import works', (await api(S, 'GET', '/workspaces/dev/items/W_KEY')).json?.value === 'wv');
  await signOut();
  await login('reader', 'reader-password-1');
  for (const h of ['#/audit', '#/backup', '#/users']) {
    await go(h); await sleep(300);
    check(`reader: direct nav ${h} -> no access`, /don.t have access/i.test(await P.text('main')));
  }
  await go('#/w/dev/import-export'); await sleep(400);
  check('reader: no file input (cannot import)', !(await P.exists('main input[type=file]')));
  check('reader: export offered', await P.exists('button[type=submit]', 'Export'));
  await signOut();

  // ---------------------------------------------------------------- security/layout (admin)
  phase = 'security-layout';
  await login('admin', S.password);
  await go('#/users'); await sleep(700); await noXSS('users screen');
  await go('#/tokens'); await sleep(700); await noXSS('tokens screen');
  await go('#/workspaces'); await sleep(700); await noXSS('workspaces screen');
  await go('#/settings'); await sleep(700);
  check('settings has backup/restore for admin', /Restore/i.test(await P.text('main')));
  const stor = await P.eval(`JSON.stringify([Object.entries(localStorage), Object.entries(sessionStorage)])`);
  check('no secrets/passphrase in web storage', !stor.includes(CANARY) && !stor.includes('correct horse') && !stor.includes(S.password), stor.slice(0, 200));
  check('footer present', /ep server v\d/.test(await P.text('footer, #footer-text')), await P.text('footer, #footer-text'));
  for (const theme of ['light', 'dark']) {
    await P.eval(`document.documentElement.setAttribute('data-theme','${theme}'); try{localStorage.setItem('envpin-theme','${theme}')}catch{}`);
    for (const w of [1280, 768]) {
      await P.setViewport(w, 900); await sleep(200);
      for (const h of ['#/w/dev/import-export', '#/audit', '#/backup', '#/settings']) {
        await go(h); await sleep(500);
        const ov = await overflow();
        const small = await P.eval(`[...document.querySelectorAll('button,input,select')].filter(e=>{const r=e.getBoundingClientRect();return r.width>0&&(r.right>innerWidth+1||r.left<-1)}).length`);
        check(`layout ${theme} ${w}px ${h}: no page overflow / off-screen controls`, ov && small === 0, `ov=${ov} off=${small}`);
        if (w === 768 && h === '#/audit') await P.screenshot(join(SHOTS, `audit-${theme}-768.png`));
      }
    }
  }
  await P.setViewport(1280, 800);
  const cons = P.console.filter((c) => ['error', 'exception', 'log-error'].includes(c.type) && !/Failed to load resource/.test(c.text));
  check('no console errors/exceptions', cons.length === 0, JSON.stringify(cons.slice(0, 4)));
  const csp = P.console.filter((c) => /Content Security Policy|Refused to/i.test(c.text)).length + P.violations.length;
  check('no CSP violations', csp === 0, JSON.stringify(P.violations.slice(0, 3)));
  check('no browser dialogs', P.dialogs.length === 0);
  check('no secrets in console output', !P.console.some((c) => c.text.includes(CANARY) || c.text.includes('correct horse')));
  const csph = (await fetch(S.base + '/')).headers.get('content-security-policy') || '';
  check('CSP header strict (default-src self, no unsafe-inline script, no https: hosts)', /default-src 'self'/.test(csph) && !/script-src[^;]*unsafe-inline/.test(csph) && !/https?:\/\/[a-z]/i.test(csph), csph);
} catch (e) {
  fails++; total++;
  console.log('FAIL [harness] exception: ' + e.stack.split('\n').slice(0, 3).join(' | '));
  try { await P.screenshot(join(SHOTS, 'exception.png')); console.log('shot: ' + join(SHOTS, 'exception.png')); } catch {}
  try { console.log('URL/body at failure:', await P.eval('location.href'), (await P.text('body')).slice(0, 300)); } catch {}
} finally {
  console.log(`\n${total - fails}/${total} checks passed, ${fails} failed`);
  if (process.env.KEEP_SHOTS) console.log('shots in', SHOTS);
  await cleanup();
  process.exit(fails ? 1 : 0);
}
