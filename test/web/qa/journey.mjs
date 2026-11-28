// QA round 2 end-to-end journey in ONE browser session on a clean server.
// Usage: SRV=<json from startsrv.mjs> node test/web/qa/journey.mjs   (env: CHROME)
import { readFileSync, writeFileSync, mkdtempSync, mkdirSync, readdirSync, rmSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { launchChrome, Page, sleep } from '../cdp.mjs';

const S = JSON.parse(readFileSync(process.env.SRV, 'utf8'));
const WORK = mkdtempSync(join(tmpdir(), 'envpin-qar2-journey-'));
const DL = join(WORK, 'dl'); mkdirSync(DL);
const freePort = () => new Promise((res) => { const s = createServer(); s.listen(0, '127.0.0.1', () => { const p = s.address().port; s.close(() => res(p)); }); });
let fails = 0, total = 0;
const check = (name, cond, detail = '') => { total++; if (!cond) fails++; console.log(`${cond ? 'PASS' : 'FAIL'} ${name}${cond ? '' : ' :: ' + String(detail).slice(0, 400)}`); };
async function api(method, path, body, token = S.token, raw = false) {
  const h = { Authorization: 'Bearer ' + token };
  if (body !== undefined && typeof body !== 'string') { h['Content-Type'] = 'application/json'; body = JSON.stringify(body); }
  const r = await fetch(S.base + '/api/v1' + path, { method, headers: h, body });
  const text = await r.text(); let json = null; try { json = JSON.parse(text); } catch {}
  return { status: r.status, json, text };
}
const CANARY = 'JRNY-canary-value-Q7x91';
const CANARY2 = 'JRNY-env-import-Z33k';
const PASS = 'journey backup passphrase 1';
let chrome, P;
const go = async (h) => { await P.eval(`location.hash = ${JSON.stringify(h)}`); await sleep(500); };
const toasts = () => P.eval(`[...document.querySelectorAll('#toasts .toast')].map(t => t.textContent).join(' | ')`);
const rowExpr = (key) => `[...document.querySelectorAll('tbody tr')].find(r => r.querySelector('.key-link')?.textContent === ${JSON.stringify(key)})`;
async function rowClick(key, label) {
  await P.eval(`(() => { const r = ${rowExpr(key)}; const b = [...r.querySelectorAll('button, a')].find(e => (e.getAttribute('aria-label')||'').includes(${JSON.stringify(label)})); b.scrollIntoView({block:'center'}); b.setAttribute('data-qa-click','1'); })()`);
  await P.click('[data-qa-click="1"]');
  await P.eval(`document.querySelectorAll('[data-qa-click]').forEach(e => e.removeAttribute('data-qa-click'))`);
}
const waitRows = () => P.waitFor(`document.querySelector('.results table, .results .empty, .results .banner')`);
async function setFiles(selector, paths) {
  const { result } = await P.t.send('Runtime.evaluate', { expression: `document.querySelector(${JSON.stringify(selector)})` });
  await P.t.send('DOM.setFileInputFiles', { files: paths, objectId: result.objectId });
  await sleep(250);
}
async function waitDownload(re, timeout = 10000) {
  const end = Date.now() + timeout;
  while (Date.now() < end) { const f = readdirSync(DL).find((n) => re.test(n) && !n.endsWith('.crdownload')); if (f) { await sleep(300); return join(DL, f); } await sleep(150); }
  throw new Error('no download ' + re);
}
async function login(user, pw) {
  await P.waitFor(`!!document.querySelector('input[name=username]')`);
  await P.type('input[name=username]', user); await P.type('input[name=password]', pw);
  await P.click('button[type=submit]', 'Sign in');
  await P.waitFor(`!!document.querySelector('.app-header') || !!document.querySelector('.banner.error:not([hidden])')`);
}
async function newItem(ws, key, value, extra = {}) {
  await go(`#/w/${ws}/items/new`); await P.wait('#e-key');
  await P.type('#e-key', key); await P.type('#e-value', value);
  if (extra.tag) { await P.type('#e-tags', extra.tag); await P.key('Enter'); }
  if (extra.desc) await P.type('#e-desc', extra.desc);
  await P.click('button[type=submit]', 'Save');
  await P.waitFor(`!location.hash.includes('/new')`);
}
try {
  chrome = await launchChrome({ port: await freePort(), chrome: process.env.CHROME });
  P = new Page(chrome);
  await P.init({ width: 1280, height: 800 });
  await chrome.browser.send('Browser.setDownloadBehavior', { behavior: 'allow', downloadPath: DL });
  await P.goto(S.base + '/');
  await login('admin', S.password);
  check('J0 first-run admin login via bootstrap password', await P.exists('.app-header'));

  // 1 workspace
  await go('#/workspaces'); await P.wait('table.table');
  await P.click('button', 'New workspace'); await P.type('dialog[open] input', 'jrny');
  await P.click('dialog[open] button[type=submit]');
  await P.waitFor(`[...document.querySelectorAll('tbody tr')].some(r => r.innerText.includes('jrny'))`);
  check('J1 workspace jrny created in UI', true);

  // 2 secrets + note
  await newItem('jrny', 'API_KEY', CANARY, { tag: 'prod', desc: 'api key' });
  await newItem('jrny', 'DB_URL', 'postgres://u:p@h/db', { tag: 'prod' });
  await go('#/w/jrny/notes'); await waitRows();
  await P.click('a', 'New note'); await P.wait('#n-title');
  await P.type('#n-title', 'Runbook'); await P.type('#n-body', '# Title\n\n```js\nconst a = 1;\n```\n');
  await sleep(400);
  check('J2 note live preview + highlighting', await P.eval(`!!document.querySelector('.md-preview h1') && document.querySelectorAll('.md-preview pre code span').length >= 1`));
  await P.type('#e-tags', 'docs'); await P.key('Enter');
  await P.click('button[type=submit]', 'Save');
  await P.waitFor(`location.hash.includes('/notes') && !location.hash.includes('/new')`);
  const items0 = (await api('GET', '/workspaces/jrny/items')).json.items;
  check('J2 secrets and note stored via UI', ['API_KEY', 'DB_URL', 'Runbook'].every((k) => items0.some((i) => i.key === k)), JSON.stringify(items0.map((i) => i.key)));
  check('J2 note type=note', items0.find((i) => i.key === 'Runbook')?.type === 'note');

  // 3 import .env
  const envf = join(WORK, 'imp.env'); writeFileSync(envf, `# c\nexport IMP_ONE=${CANARY2}\nIMP_TWO="two words"\n`);
  await go('#/w/jrny/import-export'); await P.wait('h1', 'Import / export');
  await setFiles('main input[type=file]', [envf]);
  await P.click('button[type=submit]', 'Import');
  await P.waitFor(`document.querySelector('.import-result .result-box') || document.querySelector('.banner.error:not([hidden])')`, 10000);
  const ir = await P.text('.import-result');
  check('J3 import result: 2 imported, no value shown', /2\s*imported/i.test(ir) && !ir.includes(CANARY2), ir.replace(/\s+/g, ' '));
  check('J3 imported value stored', (await api('GET', '/workspaces/jrny/items/IMP_ONE')).json?.value === CANARY2);

  // 4 export
  await P.click('button[type=submit]', 'Export'); await P.wait('#exp-ack');
  check('J4 export warning shown', /clear text|clear-text/i.test(await P.text('dialog')));
  await P.click('label.check-line', 'I understand');
  await P.click('dialog button[type=submit]', 'Download');
  const ef = await waitDownload(/\.env$|envpin/);
  const et = readFileSync(ef, 'utf8');
  check('J4 export downloaded with all keys', ['API_KEY', 'DB_URL', 'IMP_ONE', 'IMP_TWO'].every((k) => et.includes(k)) && et.includes(CANARY), et.slice(0, 120));

  // 5 reveal
  await go('#/w/jrny/items'); await waitRows();
  await rowClick('API_KEY', 'Reveal value');
  await P.waitFor(`${rowExpr('API_KEY')}.innerText.includes(${JSON.stringify(CANARY)})`);
  check('J5 reveal shows value', true);
  await rowClick('API_KEY', 'Hide value');

  // 6 user with read grant + run-only token
  await go('#/users'); await P.wait('table.table');
  await P.click('button', 'Add user');
  await P.type('dialog[open] input[type=text]', 'jreader'); await P.type('dialog[open] input[type=password]', 'jreader-password-1');
  await P.click('dialog[open] button[type=submit]');
  await P.waitFor(`[...document.querySelectorAll('tbody tr')].some(r => r.innerText.startsWith('jreader'))`);
  await P.eval(`(() => { const r = [...document.querySelectorAll('tbody tr')].find(r => r.innerText.trim().startsWith('jreader')); const b = [...r.querySelectorAll('button')].find(b => (b.textContent + (b.getAttribute('aria-label')||'')).includes('Access')); b.setAttribute('data-qa-click','1'); })()`);
  await P.click('[data-qa-click="1"]'); await P.wait('dialog[open] select');
  await P.eval(`(() => { const ss = [...document.querySelectorAll('dialog[open] select')]; const w = ss.find(s => [...s.options].some(o => o.value === 'jrny')); w.value = 'jrny'; w.dispatchEvent(new Event('change',{bubbles:true})); const a = ss.find(s => [...s.options].some(o => o.value === 'read')); if (a) { a.value = 'read'; a.dispatchEvent(new Event('change',{bubbles:true})); } })()`);
  const gb = await P.eval(`[...document.querySelectorAll('dialog[open] button')].map(b => b.textContent.trim()).join('|')`);
  console.log('INFO grant dialog buttons:', gb);
  await P.click('dialog[open] button', 'Grant');
  await sleep(700);
  await P.click('dialog[open] button', 'Done'); await sleep(400);
  const users = (await api('GET', '/users')).json.users;
  const jr = users.find((u) => u.name === 'jreader');
  const grants = (await api('GET', `/users/${jr.id}`)).json;
  console.log('INFO jreader record:', JSON.stringify(grants).slice(0, 300));
  const sess = await fetch(S.base + '/api/v1/auth/login', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ username: 'jreader', password: 'jreader-password-1' }) });
  const sj = await sess.json(); const ck = (sess.headers.getSetCookie() || []).map((c) => c.split(';')[0]).join('; ');
  const rdItems = await fetch(S.base + '/api/v1/workspaces/jrny/items', { headers: { Cookie: ck } });
  check('J6 user jreader has access to jrny (read grant effective)', rdItems.status === 200, rdItems.status);
  const rdPut = await fetch(S.base + '/api/v1/workspaces/jrny/items/ZZ', { method: 'PUT', headers: { Cookie: ck, 'X-CSRF-Token': sj.csrf_token, 'Content-Type': 'application/json' }, body: '{"value":"x"}' });
  check('J6 read grant refuses writes', rdPut.status === 403, rdPut.status);

  await go('#/tokens'); await P.waitFor(`document.querySelector('.empty, table.table')`);
  await P.click('button', 'Create token'); await P.wait('dialog[open] select');
  await P.select('dialog[open] select', 'jreader');
  await P.click('dialog[open] .check-grid label.switch', 'jrny');
  await P.click('dialog[open] label.switch', 'Run-only');
  await P.type('dialog[open] input[placeholder*="claude-code"]', 'journey-run');
  await P.click('dialog[open] button[type=submit]');
  await P.wait('input.token-out');
  const tok = await P.eval(`document.querySelector('input.token-out').value`);
  check('J6 run-only token created and shown once', /^epk_/.test(tok));
  await P.click('dialog[open] button', 'I have copied it'); await sleep(300);
  const rl = (await api('GET', '/tokens')).json.tokens.find((t) => t.label === 'journey-run');
  check('J6 token record run_only', rl?.run_only === true, JSON.stringify(rl));
  const ro = await api('GET', '/workspaces/jrny/items/API_KEY', undefined, tok);
  check('J6 run-only token never sees values via item GET', !ro.text.includes(CANARY), ro.status + ' ' + ro.text.slice(0, 100));
  const ro2 = await api('GET', '/workspaces/jrny/export?format=env', undefined, tok);
  check('J6 run-only token cannot export', !ro2.text.includes(CANARY), ro2.status);

  // 7 audit
  await go('#/audit'); await P.wait('.audit-table'); await sleep(500);
  const audText = await P.text('.audit-table');
  for (const a of ['reveal', 'import', 'export', 'login']) check(`J7 audit shows ${a}`, new RegExp(a, 'i').test(audText));
  check('J7 audit shows token create/user/write rows', /token/i.test(audText) && /user/i.test(audText) && /write|put|create/i.test(audText), audText.slice(0, 200));
  check('J7 audit has no values', ![CANARY, CANARY2, 'postgres://', tok].some((v) => audText.includes(v)));
  const rawAudit = (await api('GET', '/audit?limit=1000')).text;
  check('J7 audit API has no values/token', ![CANARY, CANARY2, 'postgres://u:p', tok].some((v) => rawAudit.includes(v)));

  // 8 backup
  await go('#/backup'); await P.wait('h2', 'Create a backup');
  await P.type('input[name=backup-passphrase]', PASS); await P.type('input[name=backup-passphrase-confirm]', PASS);
  await P.click('button[type=submit]', 'Download backup');
  const bf = await waitDownload(/^envpin-backup-.*\.etb$/);
  const bb = readFileSync(bf);
  check('J8 backup downloaded, no clear text', bb.length > 100 && !bb.toString('latin1').includes(CANARY) && !bb.toString('latin1').includes('API_KEY'));
  const bcopy = join(WORK, 'keep.etb'); writeFileSync(bcopy, bb);

  // 9 change data
  await api('PUT', '/workspaces/jrny/items/API_KEY', { value: 'CHANGED-after-backup' });
  await api('DELETE', '/workspaces/jrny/items/DB_URL');
  await api('POST', '/workspaces', { name: 'afterbackup' });
  check('J9 data changed', (await api('GET', '/workspaces/jrny/items/API_KEY')).json?.value === 'CHANGED-after-backup');

  // 10 restore
  await go('#/backup'); await P.wait('h2', 'Restore from a backup');
  await setFiles('main input[type=file]', [bcopy]);
  await P.type('input[name=restore-passphrase]', PASS);
  await P.click('button[type=submit]', 'Restore…'); await P.wait('dialog[open]');
  await P.type('dialog[open] input', 'RESTORE');
  await P.click('dialog[open] button[type=submit]');
  await sleep(3000);
  const hasLogin = await P.exists('input[name=username]');
  const shell = await P.exists('.app-header');
  console.log('INFO after restore: loginShown=', hasLogin, 'shellShown=', shell, 'toasts=', await toasts(), 'hash=', await P.eval('location.hash'));
  check('J10 session behaves sanely after restore (login screen with message OR still usable, no broken shell)', hasLogin || shell);
  if (hasLogin) { console.log('INFO login text:', (await P.text('.login-card')).replace(/\s+/g, ' ').slice(0, 200)); }
  // data back (via API with admin token, which survives restore if it is in the backup)
  const back = await api('GET', '/workspaces/jrny/items/API_KEY');
  check('J10 API_KEY restored to original value', back.json?.value === CANARY, back.status + ' ' + back.text.slice(0, 120));
  check('J10 DB_URL restored', (await api('GET', '/workspaces/jrny/items/DB_URL')).json?.value === 'postgres://u:p@h/db');
  check('J10 imported keys + note present', (await api('GET', '/workspaces/jrny/items/IMP_ONE')).json?.value === CANARY2 && (await api('GET', '/workspaces/jrny/items/Runbook')).json?.type === 'note');
  check('J10 post-backup workspace gone', (await api('GET', '/workspaces/afterbackup/items')).status === 404);
  const tl = await api('GET', '/tokens');
  check('J10 run-only token record restored', tl.json?.tokens?.some((t) => t.label === 'journey-run'), tl.text.slice(0, 100));
  // log in again in the browser and check UI
  if (!hasLogin && shell) { await P.click('button', 'Sign out').catch(() => {}); }
  await P.goto(S.base + '/'); await login('admin', S.password);
  check('J10 admin can log in again after restore', await P.exists('.app-header'));
  await go('#/w/jrny/items'); await waitRows();
  check('J10 UI lists restored items', (await P.text('.results')).includes('API_KEY') && (await P.text('.results')).includes('DB_URL'));
  await go('#/audit'); await P.wait('.audit-table');
  check('J10 audit page still loads after restore', true);

  // D: network/console/csp/cookies
  const origins = [...new Set(P.requests.map((r) => { try { const u = new URL(r.url); return u.protocol === 'http:' || u.protocol === 'https:' ? u.origin : u.protocol + '(' + r.url.slice(0, 40) + ')'; } catch { return r.url.slice(0, 20); } }))];
  console.log('INFO origins seen:', JSON.stringify(origins));
  check('D third-party requests: none (only server origin / data: / blob:)', origins.every((o) => o === S.base || /^(data|blob|about):/.test(o)), JSON.stringify(origins));
  const errs = P.console.filter((c) => /error|exception/.test(c.type) && !/status of 40[0-9]|status of 50|Failed to load resource/.test(c.text));
  console.log('INFO console entries:', JSON.stringify(P.console.slice(0, 20)));
  check('D console errors: none (excluding resource 4xx logs)', errs.length === 0, JSON.stringify(errs));
  check('D CSP violations: none', P.violations.length === 0, JSON.stringify(P.violations));
  const c = (await P.cookies()).find((x) => x.name === 'envpin_session');
  check('D cookie HttpOnly + SameSite=Strict', c && c.httpOnly && c.sameSite === 'Strict', JSON.stringify(c));
  const r1 = await fetch(S.base + '/api/v1/auth/login', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ username: 'admin', password: S.password }) });
  const j1 = await r1.json(); const ck2 = (r1.headers.getSetCookie() || []).map((x) => x.split(';')[0]).join('; ');
  const sc = r1.headers.getSetCookie().join(' ');
  check('D Set-Cookie HttpOnly; SameSite=Strict', /HttpOnly/i.test(sc) && /SameSite=Strict/i.test(sc), sc);
  const noCsrf = await fetch(S.base + '/api/v1/workspaces', { method: 'POST', headers: { Cookie: ck2, 'Content-Type': 'application/json' }, body: '{"name":"csrfx"}' });
  const badCsrf = await fetch(S.base + '/api/v1/workspaces', { method: 'POST', headers: { Cookie: ck2, 'X-CSRF-Token': 'nope', 'Content-Type': 'application/json' }, body: '{"name":"csrfx"}' });
  const okCsrf = await fetch(S.base + '/api/v1/workspaces', { method: 'POST', headers: { Cookie: ck2, 'X-CSRF-Token': j1.csrf_token, 'Content-Type': 'application/json' }, body: '{"name":"csrfx"}' });
  check('D CSRF: missing/wrong header refused, correct accepted', noCsrf.status === 403 && badCsrf.status === 403 && okCsrf.status === 201, `${noCsrf.status}/${badCsrf.status}/${okCsrf.status}`);
  const root = await fetch(S.base + '/');
  const csp = root.headers.get('content-security-policy') || '';
  check('D CSP header present and strict', /default-src 'self'/.test(csp) && !/unsafe-inline'?\s*;?[^;]*script/.test(csp.split(';').find((d) => d.trim().startsWith('script-src')) || ''), csp);
} catch (e) {
  fails++; console.log('FAIL journey exception :: ' + e.message.split('\n')[0]);
} finally {
  console.log(`${total - fails}/${total} journey checks passed`);
  try { chrome?.close(); } catch {}
  await sleep(1800);
  try { rmSync(WORK, { recursive: true, force: true }); } catch {}
  process.exit(fails ? 1 : 0);
}
