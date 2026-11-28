// Real-browser end-to-end run of the T18 screens: import/export, audit log, backup/restore.
// Starts two real envpin servers (A and B) from BIN, drives headless Chrome through the DevTools
// protocol (see cdp.mjs) and stops only the processes it started.
//
// Usage:  BIN=<path to a built envpin binary> node test/web/e2e-t18.mjs
// env:    SHOTS (screenshot dir, default test/web/screenshots/t18), CHROME (chrome.exe path)
// Everything lives in a temp directory (HOME/APPDATA/ENVPIN_* point there); nothing secret is
// written into the repo.
import { spawn } from 'node:child_process';
import { createServer } from 'node:net';
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, readdirSync, rmSync, existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { launchChrome, Page, sleep } from './cdp.mjs';

const BIN = process.env.BIN;
if (!BIN) throw new Error('set BIN to a built envpin binary');
const SHOTS = process.env.SHOTS || 'test/web/screenshots/t18';
mkdirSync(SHOTS, { recursive: true });
const WORK = mkdtempSync(join(tmpdir(), 'envpin-t18-run-'));
const DL = join(WORK, 'downloads');
mkdirSync(DL);

const results = [];
let phase = '';
function record(name, ok, detail = '') {
  results.push({ phase, name, ok, detail });
  console.log(`${ok ? 'PASS' : 'FAIL'} [${phase}] ${name}${detail ? ' :: ' + detail : ''}`);
}
const check = (name, cond, detail) => record(name, !!cond, cond ? '' : String(detail ?? ''));

// ------------------------------------------------------------------ servers
const procs = [];
function freePort() {
  return new Promise((res, rej) => {
    const s = createServer();
    s.listen(0, '127.0.0.1', () => {
      const { port } = s.address();
      s.close(() => res(port));
    });
    s.on('error', rej);
  });
}

async function startServer(name) {
  const root = mkdtempSync(join(tmpdir(), `envpin-t18-${name}-`));
  const appdata = join(root, 'appdata');
  mkdirSync(appdata);
  const port = await freePort();
  const env = {
    ...process.env, HOME: root, USERPROFILE: root, APPDATA: appdata, LOCALAPPDATA: appdata,
    ENVPIN_CONFIG: join(root, 'envpin-server.yaml'), ENVPIN_CLIENT_CONFIG: join(root, 'client.yaml'),
  };
  const proc = spawn(BIN, ['server', '--port', String(port), '--data-dir', join(root, 'data'), '--key-file', join(root, 'master.key'), '--config', env.ENVPIN_CONFIG], { env, stdio: 'ignore' });
  procs.push(proc);
  const base = `http://127.0.0.1:${port}`;
  for (let i = 0; i < 80; i++) {
    try {
      if ((await fetch(base + '/api/v1/health')).ok) break;
    } catch { /* not up yet */ }
    await sleep(250);
  }
  const file = join(root, 'data', 'admin-token.txt');
  for (let i = 0; i < 40 && !existsSync(file); i++) await sleep(250);
  const txt = readFileSync(file, 'utf8');
  const pick = (k) => (new RegExp('^' + k + '=(.*)$', 'm').exec(txt) || [])[1]?.trim();
  return { name, root, port, base, proc, token: pick('admin_token'), password: pick('web_password') };
}

async function api(srv, method, path, body, token = srv.token, headers = {}) {
  const h = { Authorization: 'Bearer ' + token, ...headers };
  if (body !== undefined && !(body instanceof Uint8Array) && typeof body !== 'string') {
    h['Content-Type'] = 'application/json';
    body = JSON.stringify(body);
  }
  const r = await fetch(srv.base + '/api/v1' + path, { method, headers: h, body });
  const ct = r.headers.get('content-type') || '';
  const data = ct.includes('json') ? await r.json().catch(() => null) : await r.text().catch(() => '');
  return { status: r.status, json: ct.includes('json') ? data : null, text: typeof data === 'string' ? data : '' };
}

function stopAll() {
  for (const p of procs) {
    try {
      p.kill();
    } catch { /* already gone */ }
  }
}

// ------------------------------------------------------------------ browser helpers
let chrome;
let P;
let BASE = '';
const toastText = () => P.eval(`[...document.querySelectorAll('#toasts .toast')].map(t => t.textContent).join(' | ')`);
const go = async (hash) => { await P.eval(`location.hash = ${JSON.stringify(hash)}`); await sleep(350); };
const shot = async (name) => { await sleep(150); await P.screenshot(`${SHOTS}/${name}.png`); };

async function login(user, pw) {
  await P.waitFor(`!!document.querySelector('input[name=username]')`);
  await P.type('input[name=username]', user);
  await P.type('input[name=password]', pw);
  await P.click('button[type=submit]', 'Sign in');
  await P.waitFor(`!!document.querySelector('.app-header') || !!document.querySelector('.banner.error:not([hidden])')`);
}
async function signOut() {
  await P.click('button', 'Sign out');
  await P.waitFor(`!!document.querySelector('input[name=username]')`);
}
async function openApp(srv) {
  BASE = srv.base;
  await P.goto(BASE + '/');
}
async function setFiles(selector, paths) {
  const { result } = await P.t.send('Runtime.evaluate', { expression: `document.querySelector(${JSON.stringify(selector)})` });
  if (!result.objectId) throw new Error('no element for ' + selector);
  await P.t.send('DOM.setFileInputFiles', { files: paths, objectId: result.objectId });
  await sleep(200);
}
async function clearDownloads() {
  for (const f of readdirSync(DL)) rmSync(join(DL, f), { force: true });
}
async function waitDownload(re, timeout = 8000) {
  const end = Date.now() + timeout;
  while (Date.now() < end) {
    const f = readdirSync(DL).find((n) => re.test(n) && !n.endsWith('.crdownload'));
    if (f) {
      await sleep(150);
      return join(DL, f);
    }
    await sleep(100);
  }
  throw new Error('no download matching ' + re + ' in ' + readdirSync(DL).join(','));
}
async function hookBlobUrls() {
  await P.eval(`(() => { if (window.__blob) return; window.__blob = { made: [], revoked: [] };
    const mk = URL.createObjectURL.bind(URL), rv = URL.revokeObjectURL.bind(URL);
    URL.createObjectURL = (b) => { const u = mk(b); window.__blob.made.push(u); return u; };
    URL.revokeObjectURL = (u) => { window.__blob.revoked.push(u); return rv(u); }; })()`);
}
const noOverflow = () => P.eval(`document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1 && document.body.scrollWidth <= document.documentElement.clientWidth + 1`);
async function unlabeled() {
  return P.eval(`[...document.querySelectorAll('input,select,textarea')].filter(e => e.type !== 'hidden' && !e.id).length`);
}
async function noAccessibleName() {
  return P.eval(`[...document.querySelectorAll('input,select,textarea')].filter(e => e.type !== 'hidden' && !(e.labels && e.labels.length) && !e.getAttribute('aria-label')).map(e => e.tagName + '#' + e.id)`);
}
async function noXSS(label) {
  const r = await P.eval(`({ xss: typeof window.__xss !== 'undefined', inline: document.querySelectorAll('script:not([src])').length,
    imgs: document.querySelectorAll('main img, dialog img').length, on: [...document.querySelectorAll('*')].filter(e => [...e.attributes].some(a => /^on/i.test(a.name))).length })`);
  check(`XSS: nothing executed or injected (${label})`, !r.xss && r.inline === 0 && r.imgs === 0 && r.on === 0 && P.dialogs.length === 0, JSON.stringify(r));
}
async function closeDialogs() {
  await P.eval(`document.querySelectorAll('dialog').forEach(d => { try { d.close(); } catch {} d.remove(); })`).catch(() => {});
}
async function step(name, fn) {
  try {
    await closeDialogs();
    await fn();
  } catch (e) {
    record(name + ' (exception)', false, e.message.split('\n')[0]);
  }
}
const rows = () => P.eval(`[...document.querySelectorAll('.audit-table tbody tr')].map(tr => [...tr.children].map(td => td.innerText.trim()))`);
const rowTimes = () => P.eval(`[...document.querySelectorAll('.audit-table tbody tr time')].map(t => t.getAttribute('datetime'))`);
async function applyAudit(values) {
  // every call starts from empty filters, then sets the given ones
  await P.eval(`(() => { for (const n of ['user', 'token', 'workspace', 'key', 'action', 'since', 'until']) document.querySelector('[name=' + n + ']').value = ''; document.querySelector('[name=limit]').value = '200'; document.querySelector('[name=result]').value = ''; })()`);
  for (const [name, v] of Object.entries(values)) {
    if (name === 'result') await P.select('select[name=result]', v);
    else await P.eval(`(() => { const e = document.querySelector('[name=${name}]'); e.value = ${JSON.stringify(v)}; })()`);
  }
  await P.click('button[type=submit]', 'Apply filters');
  await P.waitFor(`!document.querySelector('.results .loading')`);
  await sleep(150);
}
async function resetAudit() {
  await P.click('button', 'Reset');
  await P.waitFor(`!document.querySelector('.results .loading')`);
  await sleep(150);
}

// ------------------------------------------------------------------ fixtures
const CANARY = 'Zq7-t18-canary-A';
const XSS_TITLE = '<img src=x onerror=window.__xss=1>';
const PASSPHRASE = 'p\u00e4ssw\u00f6rd-\u65e5\u672c\u8a9e-ok';
const files = {
  env: join(WORK, 'prod.env'), env2: join(WORK, 'prod2.env'), utf16le: join(WORK, 'utf16.env'), json: join(WORK, 'items.json'),
  bad: join(WORK, 'bad.env'), empty: join(WORK, 'empty.env'), big: join(WORK, 'big.env'), notBackup: join(WORK, 'notabackup.etb'),
};
writeFileSync(files.env, `# comment\nexport API_KEY=${CANARY}\nDB_URL="postgres://u:p@h/db"\nEMPTY=\nGREETING='hello world'\n`);
writeFileSync(files.env2, `API_KEY=${CANARY}\nDB_URL=changed-value\nNEW_ONE=1\n`);
writeFileSync(files.utf16le, Buffer.concat([Buffer.from([0xff, 0xfe]), Buffer.from('UTF16_KEY=h\u00e9llo w\u00f6rld \u65e5\u672c\nSECOND=two\n', 'utf16le')]));
writeFileSync(files.json, JSON.stringify([
  { key: 'JSON_SECRET', value: 'jv1', type: 'secret', sensitive: true, tags: ['j'] },
  { key: XSS_TITLE, value: '# a note', type: 'note', tags: ['n'] },
]));
writeFileSync(files.bad, '1BAD=x\nOK=1\n');
writeFileSync(files.empty, '');
writeFileSync(files.big, 'A'.repeat(17 * 1024 * 1024));
writeFileSync(files.notBackup, 'this is not a backup');

let A;
let B;
const cleanup = async () => {
  try { chrome?.proc.removeAllListeners('exit'); chrome?.close(); } catch { /* ignore */ }
  stopAll();
  await sleep(1500);
  try { rmSync(WORK, { recursive: true, force: true }); } catch { /* ignore */ }
  for (const s of [A, B]) if (s) try { rmSync(s.root, { recursive: true, force: true }); } catch { /* ignore */ }
};

try {
  A = await startServer('A');
  check('server A started with admin credentials', A.token && A.password, 'no admin-token.txt');
  chrome = await launchChrome({ port: await freePort(), chrome: process.env.CHROME });
  P = new Page(chrome);
  // a crashed browser would leave every pending DevTools call hanging: fail fast instead
  chrome.proc.on('exit', (code) => {
    console.log('FAIL [harness] chrome exited unexpectedly, code ' + code);
    stopAll();
    process.exit(3);
  });
  setTimeout(() => {
    console.log('FAIL [harness] overall time limit (10 min) reached');
    stopAll();
    try { chrome.proc.removeAllListeners('exit'); chrome.proc.kill(); } catch { /* ignore */ }
    process.exit(4);
  }, 10 * 60 * 1000).unref();
  await P.init({ width: 1280, height: 800 });
  await chrome.browser.send('Browser.setDownloadBehavior', { behavior: 'allow', downloadPath: DL });

  // fixtures through the API
  for (const ws of ['dev', 'staging']) await api(A, 'POST', '/workspaces', { name: ws });
  await api(A, 'POST', '/users', { name: 'viewer', password: 'viewer-pass-123' });
  const viewerId = (await api(A, 'GET', '/users')).json.users.find((u) => u.name === 'viewer').id;
  await api(A, 'POST', `/users/${viewerId}/grants`, { workspace: 'dev', access: 'read' });
  await api(A, 'PUT', '/workspaces/staging/items/STAGING_KEY', { value: 's1' });

  await openApp(A);
  await login('admin', A.password);
  await hookBlobUrls();

  // ================================================================ IMPORT
  phase = 'import';
  await step('import screen', async () => {
    await go('#/w/dev/import-export');
    await P.wait('h1', 'Import / export');
    check('no placeholder text', !(await P.text('main')).toLowerCase().includes('coming soon'));
    check('import and export cards present', (await P.eval(`[...document.querySelectorAll('main h2')].map(h => h.textContent).join(',')`)) === 'Import,Export');
    check('workspace badge shown', await P.exists('.badge.ws', 'dev'));
    check('nav highlights Import / export', await P.eval(`document.querySelector('.nav-link[aria-current=page]')?.textContent.includes('Import / export')`));
    check('import button disabled until a file is chosen', await P.eval(`document.querySelector('.import-opts').closest('form').querySelector('button[type=submit]').disabled`));
    check('every control has an id', (await unlabeled()) === 0);
    check('every control has an accessible name', (await noAccessibleName()).length === 0, JSON.stringify(await noAccessibleName()));
    check('drop zone is keyboard reachable (real file input)', await P.eval(`!!document.querySelector('label.dropzone input[type=file]')`));
  });

  await step('import .env with tags', async () => {
    await setFiles('main input[type=file]', [files.env]);
    check('chosen file is listed with its name and size', (await P.text('.file-info')).includes('prod.env'), await P.text('.file-info'));
    check('import enabled after choosing a file', !(await P.eval(`document.querySelector('.import-opts').closest('form').querySelector('button[type=submit]').disabled`)));
    await P.type('#imp-tags', 'imported');
    await P.key('Enter');
    await P.type('#imp-tags', 'team-a');
    await P.key(',');
    check('tag chips added', (await P.eval(`[...document.querySelectorAll('#imp-tags')].length`)) === 1 && (await P.text('.chip-field')).includes('team-a'));
    await shot('import-ready-light-1280');
    await P.click('button[type=submit]', 'Import');
    await P.wait('.result-box');
    const t = await P.text('.import-result');
    check('result lists imported keys', ['API_KEY', 'DB_URL', 'GREETING'].every((k) => t.includes(k)), t);
    check('empty value is reported as a warning', /EMPTY: empty value, skipped/.test(t), t);
    check('result counts shown', /3\s+imported/.test(t) && /0\s+updated/.test(t) && /0\s+unchanged/.test(t), t);
    check('toast confirms', (await toastText()).includes('Imported 3 items'), await toastText());
    check('file selection cleared after success', (await P.eval(`document.querySelector('.file-info').hidden`)));
    await shot('import-result-light-1280');
    const items = (await api(A, 'GET', '/workspaces/dev/items')).json.items;
    const byKey = Object.fromEntries(items.map((i) => [i.key, i]));
    check('items stored with values', byKey.API_KEY?.value === CANARY && byKey.DB_URL?.value === 'postgres://u:p@h/db' && byKey.GREETING?.value === 'hello world', JSON.stringify(items.map((i) => i.key)));
    check('extra tags added to every item', ['API_KEY', 'DB_URL', 'GREETING'].every((k) => byKey[k]?.tags.includes('imported') && byKey[k].tags.includes('team-a')), JSON.stringify(byKey.API_KEY?.tags));
    check('imported items are sensitive secrets', byKey.API_KEY?.type === 'secret' && byKey.API_KEY?.sensitive === true);
  });

  await step('import again: skipped, then overwrite: updated / unchanged', async () => {
    await setFiles('main input[type=file]', [files.env]);
    await P.click('button[type=submit]', 'Import');
    await P.waitFor(`document.querySelector('.import-result')?.innerText.includes('Skipped')`);
    let t = await P.text('.import-result');
    check('existing keys are skipped without overwrite', /3\s+skipped/.test(t) && /0\s+imported/.test(t), t);
    check('skipped help text points at overwrite', t.includes('overwrite'));
    // overwrite with a changed file
    await setFiles('main input[type=file]', [files.env2]);
    await P.click('label.switch', 'Overwrite existing keys');
    check('overwrite toggle is on', await P.eval(`document.querySelector('.import-opts').closest('form').querySelector('input[role=switch]').checked`));
    await P.click('button[type=submit]', 'Import');
    await P.waitFor(`document.querySelector('.import-result')?.innerText.includes('NEW_ONE')`);
    t = await P.text('.import-result');
    check('overwrite: one imported, one updated, one unchanged', /1\s+imported/.test(t) && /1\s+updated/.test(t) && /1\s+unchanged/.test(t), t);
    const sect = (id) => P.eval(`document.querySelector('[data-result=${id}]')?.innerText ?? ''`);
    check('updated section names DB_URL', (await sect('updated')).includes('DB_URL'));
    check('unchanged section names API_KEY', (await sect('unchanged')).includes('API_KEY'));
    const db = (await api(A, 'GET', '/workspaces/dev/items/DB_URL')).json;
    check('DB_URL got a new version with the new value', db.value === 'changed-value' && db.version === 2, JSON.stringify({ v: db.version }));
    await P.click('label.switch', 'Overwrite existing keys'); // back off
  });

  await step('import UTF-16 files (chooser and drag and drop)', async () => {
    await setFiles('main input[type=file]', [files.utf16le]);
    await P.click('button[type=submit]', 'Import');
    await P.waitFor(`document.querySelector('.import-result')?.innerText.includes('UTF16_KEY')`);
    const t = await P.text('.import-result');
    check('UTF-16LE file imported', /2\s+imported/.test(t) && t.includes('SECOND'), t);
    const v = (await api(A, 'GET', '/workspaces/dev/items/UTF16_KEY')).json.value;
    check('UTF-16LE value decoded correctly (non-ASCII intact)', v === 'h\u00e9llo w\u00f6rld \u65e5\u672c', JSON.stringify(v));
    // UTF-16BE through a synthetic drop event on the drop zone
    await P.eval(`(() => {
      const text = 'BE_KEY=b\\u00e9\\nBE_TWO=2\\n'; const bytes = [0xfe, 0xff];
      for (const ch of text) { const c = ch.charCodeAt(0); bytes.push(c >> 8, c & 255); }
      const dt = new DataTransfer(); dt.items.add(new File([new Uint8Array(bytes)], 'be.env'));
      const z = document.querySelector('label.dropzone');
      z.dispatchEvent(new DragEvent('dragenter', { dataTransfer: dt, bubbles: true, cancelable: true }));
      window.__dragClass = z.className;
      z.dispatchEvent(new DragEvent('drop', { dataTransfer: dt, bubbles: true, cancelable: true }));
    })()`);
    check('drop zone highlights while dragging', (await P.eval('window.__dragClass')).includes('drag'));
    check('dropped file is listed', (await P.text('.file-info')).includes('be.env'), await P.text('.file-info'));
    check('drop zone highlight removed after drop', !(await P.eval(`document.querySelector('label.dropzone').className`)).includes('drag'));
    await P.click('button[type=submit]', 'Import');
    await P.waitFor(`document.querySelector('.import-result')?.innerText.includes('BE_KEY')`);
    const be = (await api(A, 'GET', '/workspaces/dev/items/BE_KEY')).json.value;
    check('UTF-16BE dropped file imported with its value', be === 'b\u00e9', JSON.stringify(be));
    // a file dropped outside the drop zone must not navigate away
    const prevented = await P.eval(`(() => { const dt = new DataTransfer(); dt.items.add(new File(['x'], 'x.txt')); const ev = new DragEvent('drop', { dataTransfer: dt, bubbles: true, cancelable: true }); document.body.dispatchEvent(ev); return ev.defaultPrevented; })()`);
    check('a stray file drop is cancelled (no navigation away)', prevented === true);
  });

  await step('import JSON with a hostile note title', async () => {
    await setFiles('main input[type=file]', [files.json]);
    check('JSON file is labelled JSON', (await P.text('.file-info')).includes('JSON'), await P.text('.file-info'));
    await P.click('button[type=submit]', 'Import');
    await P.waitFor(`document.querySelector('.import-result')?.innerText.includes('JSON_SECRET')`);
    const t = await P.text('.import-result');
    check('JSON import lists the secret and the note', t.includes('JSON_SECRET') && t.includes(XSS_TITLE), t);
    await noXSS('import result');
    const note = (await api(A, 'GET', '/workspaces/dev/items?type=note')).json.items.find((i) => i.key === XSS_TITLE);
    check('note stored with its type', note && note.type === 'note' && note.tags.includes('n'));
  });

  await step('invalid, empty and oversized files', async () => {
    await setFiles('main input[type=file]', [files.bad]);
    await P.click('button[type=submit]', 'Import');
    await P.waitFor(`!document.querySelector('.import-opts').closest('form').querySelector('.banner.error').hidden`);
    const e = await P.text('.import-opts');
    const err = await P.eval(`document.querySelector('.import-opts').closest('form').querySelector('.banner.error').innerText`);
    check('invalid .env shows the server error (nothing imported)', /nothing was imported/.test(err) && /line 1/.test(err), err);
    check('nothing from an invalid file was written', (await api(A, 'GET', '/workspaces/dev/items/OK')).status === 404);
    check('error never contains a value', !err.includes('x=') );
    await setFiles('main input[type=file]', [files.empty]);
    check('empty file is refused client-side', (await P.text('main')).includes('The file is empty.'), '');
    check('import disabled for an empty file', await P.eval(`document.querySelector('.import-opts').closest('form').querySelector('button[type=submit]').disabled`));
    await setFiles('main input[type=file]', [files.big]);
    check('file over 16 MiB is refused client-side', (await P.text('main')).includes('16 MiB'), '');
    check('import disabled for an oversized file', await P.eval(`document.querySelector('.import-opts').closest('form').querySelector('button[type=submit]').disabled`));
    void e;
  });

  // ================================================================ EXPORT
  phase = 'export';
  await step('export .env with confirmation', async () => {
    await go('#/w/dev/import-export');
    await P.wait('h2', 'Export');
    await clearDownloads();
    await P.click('button[type=submit]', 'Export…');
    await P.wait('dialog[open]');
    const d = await P.text('dialog[open]');
    check('dialog warns about CLEAR-TEXT secrets', /clear text/i.test(d) && /unencrypted/i.test(d), d);
    check('dialog states the scope', d.includes('dev') && d.includes('.env'), d);
    check('Download is disabled until the box is ticked', await P.eval(`document.querySelector('dialog[open] button[type=submit]').disabled`));
    check('checkbox is the focused control', await P.eval(`document.activeElement?.id === 'exp-ack'`));
    await shot('export-dialog-light-1280');
    await P.click('dialog[open] button', 'Cancel');
    await P.waitGone('dialog');
    await sleep(600);
    check('cancel downloads nothing', readdirSync(DL).length === 0);
    check('no export request was made on cancel', (await api(A, 'GET', '/audit?action=export')).json.events.length === 0);
    await P.click('button[type=submit]', 'Export…');
    await P.wait('dialog[open]');
    await P.click('dialog[open] label.check-line');
    check('Download is enabled after ticking', !(await P.eval(`document.querySelector('dialog[open] button[type=submit]').disabled`)));
    await P.click('dialog[open] button[type=submit]', 'Download');
    const f = await waitDownload(/^envpin-dev\.env$/);
    const txt = readFileSync(f, 'utf8');
    check('.env file downloaded with the server file name', true);
    check('.env content has the real values', txt.includes(`API_KEY=${CANARY}`) && txt.includes('GREETING='), txt.slice(0, 200));
    check('.env export leaves notes out', !txt.includes('<img'), txt);
    await P.waitGone('dialog');
    check('toast names the file', (await toastText()).includes('envpin-dev.env'), await toastText());
    const blob = await P.eval('window.__blob');
    check('object URL was created and revoked', blob.made.length >= 1 && blob.made.every((u) => blob.revoked.includes(u)), JSON.stringify(blob));
    check('no secret in web storage', (await P.eval(`JSON.stringify([Object.keys(localStorage), Object.keys(sessionStorage)])`)).replace('envpin-theme', '') === '[[],[]]');
    const [inHeap] = await P.heapHas([CANARY]);
    check('exported secret value is not left in the page heap', !inHeap);
  });

  await step('export JSON with tag AND filter and type filter', async () => {
    await go('#/w/dev/import-export');
    await P.wait('h2', 'Export');
    await clearDownloads();
    await P.eval(`(() => { const s = [...document.querySelectorAll('main select')]; s[0].value = 'json'; s[0].dispatchEvent(new Event('change', {bubbles:true})); s[1].value = 'secret'; })()`);
    await P.type('#exp-tags', 'imported');
    await P.key('Enter');
    await P.type('#exp-tags', 'j');
    await P.key('Enter');
    await P.click('button[type=submit]', 'Export…');
    await P.wait('dialog[open]');
    const d = await P.text('dialog[open]');
    check('dialog lists JSON, secrets only and both tags', d.includes('JSON') && d.includes('secrets only') && d.includes('imported, j'), d);
    await P.click('dialog[open] label.check-line');
    await P.click('dialog[open] button[type=submit]', 'Download');
    const f = await waitDownload(/^envpin-dev\.json$/);
    const doc = JSON.parse(readFileSync(f, 'utf8'));
    const keys = doc.items.map((i) => i.key).sort();
    // every item imported through the form carries "imported" (the tag chips stay filled between
    // imports), only JSON_SECRET also has "j": the filter is an AND
    check('JSON export is filtered by tags (AND)', JSON.stringify(keys) === JSON.stringify(['JSON_SECRET']), JSON.stringify(keys));
    check('JSON export has real values and metadata', doc.items[0]?.value === 'jv1' && doc.items[0].tags.includes('imported') && doc.items[0].tags.includes('j'), JSON.stringify(doc.items[0]));
    check('JSON export document names the workspace', doc.workspace === 'dev' && doc.count === 1);
    await P.waitGone('dialog');
  });

  await step('export notes only (no tags)', async () => {
    await go('#/workspaces'); // a fresh form: the previous step left tags in the chip field
    await go('#/w/dev/import-export');
    await P.wait('h2', 'Export');
    await clearDownloads();
    await P.eval(`(() => { const s = [...document.querySelectorAll('main select')]; s[0].value = 'json'; s[1].value = 'note'; })()`);
    await P.click('button[type=submit]', 'Export…');
    await P.wait('dialog[open]');
    await P.click('dialog[open] label.check-line');
    await P.click('dialog[open] button[type=submit]', 'Download');
    const doc = JSON.parse(readFileSync(await waitDownload(/^envpin-dev\.json$/), 'utf8'));
    check('notes-only export has only the note', doc.items.length === 1 && doc.items[0].type === 'note' && doc.items[0].key === XSS_TITLE, JSON.stringify(doc.items.map((i) => i.key)));
    await P.waitGone('dialog');
    await clearDownloads();
    // round trip: the JSON export imports again unchanged
    const rt = await api(A, 'POST', '/workspaces/staging/import?overwrite=true', readFileSync(files.json), A.token, { 'Content-Type': 'application/json' });
    check('(API) an item-format file imports into another workspace', rt.status === 200, JSON.stringify(rt.json));
    const audit = (await api(A, 'GET', '/audit?action=export')).json.events;
    check('exports are in the audit log (without values)', audit.length >= 3 && audit.every((e) => !JSON.stringify(e).includes(CANARY) && e.result === 'ok'), JSON.stringify(audit.map((e) => e.detail)));
  });

  // ================================================================ read-only user
  phase = 'access';
  await step('read-only user: export only, no admin screens', async () => {
    await signOut();
    await login('viewer', 'viewer-pass-123');
    await go('#/w/dev/import-export');
    await P.wait('h1', 'Import / export');
    const t = await P.text('main');
    check('read-only: import is explained, not offered', /read access/i.test(t) && !(await P.exists('label.dropzone')), t.slice(0, 300));
    check('read-only: export is offered', await P.exists('button[type=submit]', 'Export…'));
    check('no Audit log or Backup in the nav', !(await P.text('.side-nav')).match(/Audit log|Backup/));
    await go('#/audit');
    check('audit log: "You don\'t have access"', (await P.text('main')).includes("You don't have access"), await P.text('main'));
    await go('#/backup');
    check('backup page: "You don\'t have access"', (await P.text('main')).includes("You don't have access"));
    await go('#/settings');
    await sleep(300);
    check('settings has no backup section for non-admins', !(await P.exists('#backup-section')));
    await go('#/w/staging/import-export');
    await sleep(300);
    check('workspace without access is refused', (await P.text('main')).includes("You don't have access"), await P.text('main'));
    await signOut();
  });

  // events for the audit tests
  const vtok = (await api(A, 'POST', '/tokens', { user: 'viewer', label: 'viewer-tok', ttl: '1h' })).json.token;
  const denied = await api(A, 'POST', '/workspaces/dev/import', 'X=1\n', vtok);
  check('(API) read-only token cannot import (denied event for the audit test)', denied.status === 403, denied.status);
  const xtok = (await api(A, 'POST', '/tokens', { label: XSS_TITLE, ttl: '1h' })).json.token;
  await api(A, 'GET', '/workspaces/dev/items', undefined, xtok);
  for (let i = 0; i < 40; i++) await api(A, 'GET', '/workspaces/dev/items/API_KEY');

  // ================================================================ AUDIT
  phase = 'audit';
  await step('audit screen and filters', async () => {
    await login('admin', A.password);
    await go('#/audit');
    await P.wait('.audit-table');
    check('no placeholder text', !(await P.text('main')).toLowerCase().includes('coming soon'));
    const head = await P.eval(`[...document.querySelectorAll('.audit-table thead th')].map(t => t.textContent)`);
    check('table columns', JSON.stringify(head) === JSON.stringify(['Time', 'User', 'Token', 'IP', 'Workspace', 'Key', 'Action', 'Result', 'Detail']), JSON.stringify(head));
    const times = await rowTimes();
    check('newest first', times.every((t, i) => i === 0 || Date.parse(times[i - 1]) >= Date.parse(t)), 'order');
    check('time has a UTC tooltip', await P.eval(`/ UTC$/.test(document.querySelector('.audit-table time').title)`));
    check('time is shown in local format', await P.eval(`document.querySelector('.audit-table time').textContent.length > 8`));
    check('filter form has every filter', (await P.eval(`[...document.querySelectorAll('.audit-filters [name]')].map(e => e.name).join(',')`)) === 'user,token,workspace,key,action,result,since,until,limit');
    check('every control has an id and a name', (await unlabeled()) === 0 && (await noAccessibleName()).length === 0, JSON.stringify(await noAccessibleName()));
    await shot('audit-light-1280');

    await applyAudit({ user: 'viewer' });
    let r = await rows();
    check('filter by user', r.length > 0 && r.every((x) => x[1].startsWith('viewer')), JSON.stringify(r.slice(0, 2)));
    check('URL keeps the filter', (await P.eval('location.hash')).includes('user=viewer'));
    await resetAudit();
    check('reset clears the URL filter', !(await P.eval('location.hash')).includes('user='));

    await applyAudit({ workspace: 'dev', action: 'import' });
    r = await rows();
    check('filter by workspace and action', r.length >= 5 && r.every((x) => x[6].startsWith('import') && x[4].startsWith('dev')), `${r.length} rows`);
    await applyAudit({ action: 'import', result: 'error' });
    r = await rows();
    check('filter by result=error', r.length >= 1 && r.every((x) => x[7] === 'error'), JSON.stringify(r));
    check('error detail is shown', r.some((x) => x[8].length > 0));
    await applyAudit({ action: 'import', result: 'denied' });
    r = await rows();
    check('denied event of the read-only token is listed with its label', r.length >= 1 && r.some((x) => x[2].includes('viewer-tok') && x[7] === 'denied'), JSON.stringify(r));
    await applyAudit({ token: 'viewer-tok' });
    r = await rows();
    check('filter by token label', r.length >= 1 && r.every((x) => x[2].includes('viewer-tok')), JSON.stringify(r.slice(0, 2)));
    await applyAudit({ action: 'token.*' });
    r = await rows();
    check('prefix filter token.*', r.length >= 2 && r.every((x) => x[6].startsWith('token.')), JSON.stringify(r.map((x) => x[6])));
    await applyAudit({ key: 'API_KEY' });
    r = await rows();
    check('filter by key', r.length >= 40 && r.every((x) => x[5] === 'API_KEY'), `${r.length}`);
    await resetAudit();

    // dates
    const day = (d) => { const x = new Date(); x.setDate(x.getDate() + d); return `${x.getFullYear()}-${String(x.getMonth() + 1).padStart(2, '0')}-${String(x.getDate()).padStart(2, '0')}`; };
    await applyAudit({ since: day(1) });
    check('a start date in the future finds nothing', (await P.text('.results')).includes('No events'), await P.text('.results'));
    await resetAudit();
    await applyAudit({ until: day(-1) });
    check('an end date in the past finds nothing', (await P.text('.results')).includes('No events'), await P.text('.results'));
    await resetAudit();
    await applyAudit({ since: day(0), until: day(0) });
    check('today only finds today\'s events', (await rows()).length > 0);
    await resetAudit();

    // validation
    const before = P.requests.filter((q) => q.url.includes('/api/v1/audit')).length;
    await applyAudit({ action: 'a*b' });
    check('invalid action shows a field error', (await P.text('.audit-filters')).includes('only allowed at the end'), await P.text('.audit-filters'));
    await applyAudit({ action: '', since: day(0), until: day(-3) });
    check('end before start shows a field error', (await P.text('.audit-filters')).includes('before the start'), await P.text('.audit-filters'));
    await applyAudit({ since: '', until: '' });
    await applyAudit({ limit: '5000' });
    check('limit above 1000 shows a field error', (await P.text('.audit-filters')).includes('1 to 1000'), await P.text('.audit-filters'));
    check('invalid filters send no request', P.requests.filter((q) => q.url.includes('/api/v1/audit')).length === before + 1, `${P.requests.filter((q) => q.url.includes('/api/v1/audit')).length} vs ${before}`);
    await resetAudit();
  });

  await step('audit "load more" pages through every event exactly once', async () => {
    await go('#/audit');
    await P.wait('.audit-table');
    await applyAudit({ action: 'read', limit: '7' });
    check('first page has the requested size and a Load more button', (await rows()).length === 7 && (await P.exists('button', 'Load more')));
    let guard = 0;
    while ((await P.exists('button', 'Load more')) && guard++ < 20) {
      await P.click('button', 'Load more');
      await P.waitFor(`!document.querySelector('.load-more button')?.disabled`);
      await sleep(120);
    }
    const times = await rowTimes();
    const all = (await api(A, 'GET', '/audit?action=read&limit=1000')).json.events;
    check('loaded every event: same count as the API', times.length === all.length, `${times.length} vs ${all.length}`);
    check('same order as the API (newest first), no repeats', JSON.stringify(times.map((t) => Date.parse(t))) === JSON.stringify(all.map((e) => Date.parse(e.time))), 'order differs');
    check('end of list is stated', (await P.text('.count')).includes('That is all'), await P.text('.count'));
    check('Load more is gone at the end', !(await P.exists('button', 'Load more')));
    await resetAudit();
  });

  await step('audit shows hostile strings as plain text', async () => {
    await applyAudit({ token: XSS_TITLE });
    const r = await rows();
    check('token label with markup is listed literally', r.length >= 1 && r[0][2].includes('<img src=x'), JSON.stringify(r.slice(0, 1)));
    await noXSS('audit log');
    await applyAudit({ action: 'import', workspace: 'dev', key: XSS_TITLE });
    await noXSS('audit log, key filter');
    await resetAudit();
  });

  // ================================================================ BACKUP
  phase = 'backup';
  await step('backup form validation and strength', async () => {
    await go('#/backup');
    await P.wait('h2', 'Create a backup');
    check('no placeholder text', !(await P.text('main')).toLowerCase().includes('coming soon'));
    check('both cards present', (await P.eval(`[...document.querySelectorAll('main h2')].map(h => h.textContent).join('|')`)) === 'Create a backup|Restore from a backup');
    check('every control has an id and name', (await unlabeled()) === 0 && (await noAccessibleName()).length === 0, JSON.stringify(await noAccessibleName()));
    await P.click('button[type=submit]', 'Download backup');
    check('empty passphrase refused', (await P.text('main')).includes('at least 8 characters'));
    await P.type('input[name=backup-passphrase]', 'short');
    await P.type('input[name=backup-passphrase-confirm]', 'short');
    await P.click('button[type=submit]', 'Download backup');
    check('7 characters or fewer refused', (await P.text('main')).includes('at least 8 characters'));
    await P.type('input[name=backup-passphrase]', ' leading space ok');
    await P.click('button[type=submit]', 'Download backup');
    check('leading space refused', (await P.text('main')).includes('must not start or end with a space'), await P.text('main'));
    check('meter shows a hint', (await P.text('.meter-row')).length > 0);
    await P.type('input[name=backup-passphrase]', 'correct horse battery staple');
    check('long phrase is rated Strong', (await P.text('.meter-row')).includes('Strong'), await P.text('.meter-row'));
    await P.type('input[name=backup-passphrase-confirm]', 'correct horse battery stapl');
    await P.click('button[type=submit]', 'Download backup');
    check('mismatch refused', (await P.text('main')).includes('do not match'));
    await clearDownloads();
    check('nothing was downloaded for invalid input', readdirSync(DL).length === 0);
  });

  await step('backup download (ASCII passphrase, heap check)', async () => {
    const ascii = 'Zq7-t18-pass-ASCII-9981';
    await clearDownloads();
    await P.type('input[name=backup-passphrase]', ascii);
    await P.type('input[name=backup-passphrase-confirm]', ascii);
    await P.click('button[type=submit]', 'Download backup');
    const f = await waitDownload(/^envpin-backup-\d{8}T\d{6}Z\.etb$/);
    const bytes = readFileSync(f);
    check('backup file downloaded with the server file name', bytes.length > 100);
    const asText = bytes.toString('latin1');
    check('backup file holds no clear text', !asText.includes(CANARY) && !asText.includes('API_KEY') && !asText.includes('postgres://'));
    check('success message shown and fields cleared', (await P.text('main')).includes('Downloaded envpin-backup') && (await P.eval(`document.querySelector('input[name=backup-passphrase]').value + document.querySelector('input[name=backup-passphrase-confirm]').value`)) === '');
    const au = (await api(A, 'GET', '/audit?action=backup')).json.events;
    check('backup is in the audit log without the passphrase', au.length >= 1 && !JSON.stringify(au).includes(ascii), JSON.stringify(au));
    const [inHeap] = await P.heapHas([ascii]);
    check('passphrase is not left in the page heap', !inHeap);
    check('no secret in web storage', (await P.eval(`JSON.stringify([Object.keys(localStorage), Object.keys(sessionStorage)])`)).replace('envpin-theme', '') === '[[],[]]');
  });

  await step('backup download (Unicode passphrase, used for the restore)', async () => {
    await clearDownloads();
    await P.type('input[name=backup-passphrase]', PASSPHRASE);
    await P.type('input[name=backup-passphrase-confirm]', PASSPHRASE);
    await P.click('button[type=submit]', 'Download backup');
    const f = await waitDownload(/^envpin-backup-\d{8}T\d{6}Z\.etb$/);
    writeFileSync(join(WORK, 'backup.etb'), readFileSync(f));
    check('second backup downloaded', readFileSync(join(WORK, 'backup.etb')).length > 100);
  });

  await step('settings shows backup and restore', async () => {
    await go('#/settings');
    await P.wait('#backup-section');
    check('settings has the backup and restore cards', (await P.eval(`document.querySelectorAll('#backup-section section.card').length`)) === 2);
    check('settings has no duplicate ids', (await P.eval(`(() => { const ids = [...document.querySelectorAll('[id]')].map(e => e.id); return ids.length === new Set(ids).size; })()`)));
  });

  // ================================================================ RESPONSIVE / THEME
  phase = 'layout';
  const screens = [['import-export', '#/w/dev/import-export'], ['audit', '#/audit'], ['backup', '#/backup'], ['settings', '#/settings']];
  for (const theme of ['light', 'dark']) {
    const wantDark = theme === 'dark';
    const isDark = await P.eval(`document.documentElement.getAttribute('data-theme') === 'dark' || (!document.documentElement.getAttribute('data-theme') && matchMedia('(prefers-color-scheme: dark)').matches)`);
    if (isDark !== wantDark) await P.click('header .icon-btn[aria-label^="Switch"]');
    for (const width of [1280, 768]) {
      await P.setViewport(width, 900);
      for (const [name, hash] of screens) {
        await step(`${name} ${theme} ${width}`, async () => {
          await go(hash);
          await sleep(400);
          if (name === 'import-export') {
            await setFiles('main input[type=file]', [files.env]);
            await P.click('button[type=submit]', 'Import');
            await P.waitFor(`!!document.querySelector('.result-box')`);
          }
          check(`${name} ${theme} ${width}px: no page overflow`, await noOverflow(), await P.eval(`document.documentElement.scrollWidth + ' > ' + document.documentElement.clientWidth`));
          if (name === 'audit') check(`audit ${theme} ${width}px: table is inside its scroll container`, await P.eval(`document.querySelector('.table-wrap').getBoundingClientRect().right <= document.documentElement.clientWidth + 1`));
          await shot(`${name}-${theme}-${width}`);
        });
      }
    }
  }
  await P.setViewport(1280, 800);
  if (await P.eval(`document.documentElement.getAttribute('data-theme') === 'dark'`)) await P.click('header .icon-btn[aria-label^="Switch"]');

  // ================================================================ RESTORE INTO A SECOND SERVER
  phase = 'restore';
  B = await startServer('B');
  check('server B started', B.token && B.password);
  const bItemsBefore = (await api(B, 'GET', '/workspaces')).json.workspaces.map((w) => w.name);
  check('server B starts empty (only the default workspace)', JSON.stringify(bItemsBefore) === '["default"]', JSON.stringify(bItemsBefore));
  await api(B, 'PUT', '/workspaces/default/items/B_ONLY', { value: 'b-secret' });

  await step('restore dialog, wrong passphrase, success', async () => {
    await P.t.send('Network.clearBrowserCookies');
    await openApp(B);
    await login('admin', B.password);
    await go('#/backup');
    await P.wait('h2', 'Restore from a backup');
    await shot('restore-light-1280');
    // validation
    await P.click('button[type=submit]', 'Restore…');
    check('restore without a file is refused', (await P.text('main')).includes('Choose a backup file first.'), await P.text('main'));
    const restoreInput = `document.querySelector('main input[type=file]')`;
    const { result } = await P.t.send('Runtime.evaluate', { expression: restoreInput });
    await P.t.send('DOM.setFileInputFiles', { files: [join(WORK, 'backup.etb')], objectId: result.objectId });
    await sleep(200);
    check('chosen backup file is listed', (await P.text('.file-info')).includes('backup.etb'), await P.text('main'));
    await P.click('button[type=submit]', 'Restore…');
    check('restore without a passphrase is refused', (await P.text('main')).includes('Enter the passphrase'), await P.text('main'));
    check('no dialog before the checks pass', !(await P.exists('dialog[open]')));

    // wrong passphrase
    await P.type('input[name=restore-passphrase]', 'definitely-the-wrong-one');
    await P.click('button[type=submit]', 'Restore…');
    await P.wait('dialog[open]');
    const d = await P.text('dialog[open]');
    check('destructive dialog lists what is replaced', ['Workspaces', 'version history', 'Users', 'tokens', 'Settings', 'audit log'].every((w) => d.toLowerCase().includes(w.toLowerCase())), d);
    check('dialog says it cannot be undone and sessions end', /cannot be undone/i.test(d) && /session/i.test(d), d);
    check('dialog names the file', d.includes('backup.etb'));
    check('confirm button disabled until RESTORE is typed', await P.eval(`document.querySelector('dialog[open] button[type=submit]').disabled`));
    await P.type('dialog[open] input', 'restore');
    check('lower case "restore" does not unlock it', await P.eval(`document.querySelector('dialog[open] button[type=submit]').disabled`));
    await shot('restore-dialog-light-1280');
    await P.type('dialog[open] input', 'RESTORE');
    check('typing RESTORE unlocks it', !(await P.eval(`document.querySelector('dialog[open] button[type=submit]').disabled`)));
    await P.click('dialog[open] button[type=submit]');
    await P.waitFor(`!document.querySelector('dialog[open] .banner.error').hidden`);
    check('wrong passphrase: error shown in the dialog', (await P.text('dialog[open] .banner.error')).includes('wrong passphrase or corrupted backup'), await P.text('dialog[open] .banner.error'));
    check('wrong passphrase: still signed in and data untouched', (await api(B, 'GET', '/workspaces/default/items/B_ONLY')).json?.value === 'b-secret' && await P.exists('.app-header'));
    await P.click('dialog[open] button', 'Cancel');
    await P.waitGone('dialog');

    // not a backup file
    await P.t.send('DOM.setFileInputFiles', { files: [files.notBackup], objectId: (await P.t.send('Runtime.evaluate', { expression: restoreInput })).result.objectId });
    await sleep(200);
    await P.click('button[type=submit]', 'Restore…');
    await P.wait('dialog[open]');
    await P.type('dialog[open] input', 'RESTORE');
    await P.click('dialog[open] button[type=submit]');
    await P.waitFor(`!document.querySelector('dialog[open] .banner.error').hidden`);
    check('a file that is not a backup is refused with a clear message', (await P.text('dialog[open] .banner.error')).includes('not an ep backup file'), await P.text('dialog[open] .banner.error'));
    await P.click('dialog[open] button', 'Cancel');
    await P.waitGone('dialog');

    // correct passphrase (non-ASCII, sent as UTF-8 bytes in the header)
    await P.t.send('DOM.setFileInputFiles', { files: [join(WORK, 'backup.etb')], objectId: (await P.t.send('Runtime.evaluate', { expression: restoreInput })).result.objectId });
    await sleep(200);
    await P.type('input[name=restore-passphrase]', PASSPHRASE);
    await P.click('button[type=submit]', 'Restore…');
    await P.wait('dialog[open]');
    await P.type('dialog[open] input', 'RESTORE');
    await P.click('dialog[open] button[type=submit]');
    await P.waitFor(`!!document.querySelector('input[name=username]')`, 15000);
    const msg = await P.text('.login-card');
    check('restore ends the session and shows the login screen with an explanation', /restored/i.test(msg) && /sessions were ended/i.test(msg), msg);
    check('no dialog is left open', !(await P.exists('dialog[open]')));
    check('no passphrase left in any input', (await P.eval(`[...document.querySelectorAll('input[type=password]')].every(i => i.value === '')`)));
    await shot('restore-done-light-1280');

    // sign in with the credentials of server A
    await login('admin', B.password);
    check('server B\'s old password no longer works', await P.eval(`!!document.querySelector('.banner.error:not([hidden])')`));
    await login('admin', A.password);
    check('server A\'s admin signs in on server B', await P.exists('.app-header'), await P.text('body'));
    await go('#/w/dev/items');
    await P.waitFor(`document.querySelector('.results table, .results .empty')`);
    const t = await P.text('.results');
    check('restored items are visible on server B', t.includes('API_KEY') && t.includes('DB_URL'), t.slice(0, 300));
    const list = (await api(B, 'GET', '/workspaces', undefined, A.token)).json.workspaces.map((w) => w.name).sort();
    check('server B now has A\'s workspaces and not its own data', JSON.stringify(list) === JSON.stringify(['default', 'dev', 'staging']), JSON.stringify(list));
    check('B\'s own item is gone', (await api(B, 'GET', '/workspaces/default/items/B_ONLY', undefined, A.token)).status === 404);
    const v = (await api(B, 'GET', '/workspaces/dev/items/UTF16_KEY', undefined, A.token)).json?.value;
    check('values survived the round trip (read with A\'s admin token)', v === 'h\u00e9llo w\u00f6rld \u65e5\u672c', JSON.stringify(v));
    check('B\'s original admin token stopped working', (await api(B, 'GET', '/workspaces')).status === 401);
    check('the viewer user was restored', (await api(B, 'GET', '/users', undefined, A.token)).json.users.some((u) => u.name === 'viewer'));
    const ev = (await api(B, 'GET', '/audit?action=restore', undefined, A.token)).json.events;
    check('restore is recorded in the audit log', ev.length === 1 && ev[0].result === 'ok', JSON.stringify(ev));
    await go('#/audit');
    await P.wait('.audit-table');
    await applyAudit({ action: 'restore' });
    check('audit screen on B shows the restore event', (await rows()).length === 1);
  });

  phase = 'final';
  const bad = P.console.filter((c) => c.type === 'exception' || (c.type === 'error' && !/Failed to load resource/.test(c.text)));
  check('no JavaScript exceptions or console errors', bad.length === 0, JSON.stringify(bad.slice(0, 3)));
  check('no CSP violations', P.violations.length === 0, JSON.stringify(P.violations.slice(0, 3)));
  check('no browser dialogs (alert/confirm/prompt)', P.dialogs.length === 0);
  check('no secrets in web storage at the end', (await P.eval(`JSON.stringify([Object.keys(localStorage), Object.keys(sessionStorage)])`)).replace('envpin-theme', '') === '[[],[]]');
} catch (e) {
  record('script error', false, e.stack || e.message);
} finally {
  const failed = results.filter((r) => !r.ok);
  console.log(`\n${results.length - failed.length}/${results.length} checks passed`);
  for (const f of failed) console.log('  FAIL', `[${f.phase}]`, f.name, '::', f.detail);
  writeFileSync(join(WORK, 'results.json'), JSON.stringify(results, null, 1));
  if (process.env.RESULTS) writeFileSync(process.env.RESULTS, JSON.stringify(results, null, 1));
  await cleanup();
  process.exit(failed.length ? 1 : 0);
}
