// QA T08 extra checks (round 1): contract points not covered by qa_t08_contract.cjs.
//   node qa_t08_extra.cjs --base http://127.0.0.1:PORT --admin <token> --repo <repo root>
const fs = require('fs'), path = require('path');
const args = {};
for (let i = 2; i < process.argv.length; i++) { const a = process.argv[i]; if (a.startsWith('--')) { args[a.slice(2)] = process.argv[i + 1]; i++; } }
const BASE = args.base, ADMIN = args.admin, REPO = args.repo;
const spec = fs.readFileSync(path.join(REPO, 'api', 'openapi.yaml'));
let pass = 0, failn = 0;
function chk(name, cond, detail) { if (cond) { pass++; console.log('ok    ' + name); } else { failn++; console.log('FAIL  ' + name + (detail ? ' :: ' + detail : '')); } }
const H = (extra) => Object.assign({ Authorization: 'Bearer ' + ADMIN }, extra || {});
async function f(method, p, o = {}) {
  const res = await fetch(BASE + p, { method, headers: o.noauth ? (o.headers || {}) : H(o.headers), body: o.body, redirect: 'manual' });
  const buf = Buffer.from(await res.arrayBuffer());
  return { s: res.status, h: res.headers, buf, t: buf.toString('utf8') };
}
const J = (r) => { try { return JSON.parse(r.t); } catch { return null; } };
const sleep = ms => new Promise(r => setTimeout(r, ms));
(async () => {
  // served doc
  let r = await f('GET', '/api/v1/openapi.yaml', { noauth: true });
  chk('openapi.yaml public (no token) 200', r.s === 200, r.s);
  chk('openapi.yaml byte-identical to file', r.buf.equals(spec));
  chk('openapi.yaml has X-Envpin-Version', !!r.h.get('x-envpin-version'));
  r = await f('HEAD', '/api/v1/openapi.yaml', { noauth: true });
  chk('HEAD openapi.yaml status (info)', true, 'status ' + r.s);
  r = await f('POST', '/api/v1/openapi.yaml', { noauth: true });
  let j = J(r);
  chk('POST openapi.yaml -> 405 method_not_allowed + Allow', r.s === 405 && j && j.error && j.error.code === 'method_not_allowed' && r.h.get('allow'), r.s + ' ' + r.t.slice(0, 120));
  // X-Envpin-Version on every response kind
  for (const [m, p, noauth] of [['GET', '/api/v1/health', true], ['GET', '/api/v1/nope', true], ['GET', '/api/v1/ping', true], ['DELETE', '/api/v1/health', true], ['GET', '/', true], ['POST', '/mcp', true], ['GET', '/mcp', true]]) {
    r = await f(m, p, { noauth }); chk(`X-Envpin-Version on ${m} ${p} (${r.s})`, !!r.h.get('x-envpin-version'));
  }
  // 405 on documented paths for wrong method
  for (const [m, p] of [['PUT', '/api/v1/health'], ['POST', '/api/v1/version'], ['PATCH', '/api/v1/workspaces'], ['PUT', '/api/v1/tokens'], ['POST', '/api/v1/audit'], ['GET', '/api/v1/backup'], ['GET', '/api/v1/restore'], ['PUT', '/api/v1/env'], ['PATCH', '/api/v1/settings'], ['POST', '/api/v1/server']]) {
    r = await f(m, p); j = J(r);
    chk(`${m} ${p} -> 405 method_not_allowed`, r.s === 405 && j && j.error && j.error.code === 'method_not_allowed' && !!r.h.get('allow'), r.s + ' ' + r.t.slice(0, 100));
  }
  // error body shape: exactly {error:{code,message}}
  for (const [m, p, body] of [['GET', '/api/v1/nope'], ['GET', '/api/v1/workspaces/zz/items'], ['POST', '/api/v1/workspaces', '{bad']]) {
    r = await f(m, p, { body, headers: body ? { 'Content-Type': 'application/json' } : {} }); j = J(r);
    chk(`error shape ${m} ${p} (${r.s})`, j && Object.keys(j).join() === 'error' && Object.keys(j.error).sort().join() === 'code,message', r.t.slice(0, 120));
  }
  // audit default limit 200: create >200 events then GET with no limit
  await f('POST', '/api/v1/workspaces', { body: '{"name":"aud"}', headers: { 'Content-Type': 'application/json' } });
  await f('PUT', '/api/v1/workspaces/aud/items/K', { body: '{"value":"v"}', headers: { 'Content-Type': 'application/json' } });
  for (let i = 0; i < 230; i++) await f('GET', '/api/v1/workspaces/aud/items/K');
  r = await f('GET', '/api/v1/audit'); j = J(r);
  chk('audit default limit = 200', j && j.events.length === 200 && j.count === 200, j && j.events.length);
  r = await f('GET', '/api/v1/audit?limit=1000'); j = J(r);
  chk('audit limit=1000 returns up to 1000 (>200)', j && j.events.length > 200 && j.events.length <= 1000, j && j.events.length);
  r = await f('GET', '/api/v1/audit?limit=1001'); j = J(r);
  chk('audit limit=1001 clamped (<=1000)', r.s === 200 && j && j.events.length <= 1000, r.s);
  for (const res of ['ok', 'denied', 'error']) { r = await f('GET', '/api/v1/audit?result=' + res); j = J(r); chk('audit result=' + res + ' accepted, all match', r.s === 200 && j.events.every(e => e.result === res), r.s); }
  r = await f('GET', '/api/v1/audit?result=OK'); chk('audit result=OK (uppercase) -> 400 (enum is lowercase)', r.s === 400, r.s);
  // backup passphrase length 8-1024
  const bk = (pp) => f('POST', '/api/v1/backup', { body: JSON.stringify({ passphrase: pp }), headers: { 'Content-Type': 'application/json' } });
  chk('backup passphrase 7 chars -> 400', (await bk('a'.repeat(7))).s === 400);
  r = await bk('a'.repeat(8)); chk('backup passphrase 8 chars -> 200', r.s === 200, r.s);
  const blob8 = r.buf;
  r = await bk('a'.repeat(1024)); chk('backup passphrase 1024 chars -> 200', r.s === 200, r.s);
  const blob1024 = r.buf;
  chk('backup passphrase 1025 chars -> 400', (await bk('a'.repeat(1025))).s === 400);
  chk('backup passphrase unicode 8 runes (>8 bytes) -> 200', (await bk('pässwörd')).s === 200);
  r = await f('POST', '/api/v1/backup', { body: JSON.stringify({ passphrase: 'a'.repeat(8) }), headers: { 'Content-Type': 'application/json' } });
  chk('backup response content-type octet-stream', (r.h.get('content-type') || '') === 'application/octet-stream', r.h.get('content-type'));
  // restore header contract
  const rs = (pp, body, extra) => f('POST', '/api/v1/restore', { body, headers: Object.assign(pp === undefined ? {} : { 'X-Backup-Passphrase': pp, 'Content-Type': 'application/octet-stream' }, extra || {}) });
  r = await rs(undefined, blob8); j = J(r); chk('restore without header -> 400 bad_request', r.s === 400 && j && j.error.code === 'bad_request', r.s + ' ' + r.t.slice(0, 100));
  r = await rs('a'.repeat(7), blob8); chk('restore header passphrase 7 chars -> 400', r.s === 400, r.s);
  r = await rs('a'.repeat(1025), blob8); chk('restore header passphrase 1025 chars -> 400 (doc maxLength 1024)', r.s === 400, r.s);
  r = await f('POST', '/api/v1/restore', { body: JSON.stringify({ passphrase: 'a'.repeat(8), data: blob8.toString('base64') }), headers: { 'Content-Type': 'application/json', 'X-Backup-Passphrase': 'a'.repeat(8) } });
  chk('restore with JSON body (not raw) -> 400', r.s === 400, r.s);
  r = await rs('a'.repeat(1024), blob1024); chk('restore 1024-char passphrase header round trip -> 204', r.s === 204, r.s + ' ' + r.t.slice(0, 100));
  r = await f('GET', '/api/v1/ping'); chk('after restore admin token still valid (token in backup)', r.s === 200, r.s);
  r = await rs('a'.repeat(8), blob8, { 'Content-Type': 'multipart/form-data; boundary=x' });
  chk('restore content-type multipart with raw bytes does not crash (info)', true, 'status ' + r.s);
  r = await f('POST', '/api/v1/restore', { body: blob8, headers: { 'X-Backup-Passphrase': 'a'.repeat(8) } });
  chk('restore with no Content-Type still ok -> 204 (info)', true, 'status ' + r.s);
  // 64 MiB boundary: exactly 64MiB not 413 (400 garbage), 64MiB+1 -> 413
  r = await rs('a'.repeat(8), Buffer.alloc(64 * 1024 * 1024, 7)); chk('restore exactly 64 MiB garbage -> 400 (not 413)', r.s === 400, r.s);
  r = await rs('a'.repeat(8), Buffer.alloc(64 * 1024 * 1024 + 1, 7)); j = J(r); chk('restore 64 MiB + 1 -> 413 too_large', r.s === 413 && j && j.error.code === 'too_large', r.s);
  // import 16 MiB boundary
  const imp = (body, ct) => f('POST', '/api/v1/workspaces/aud/import', { body, headers: { 'Content-Type': ct } });
  const big = (n) => { const line = 'A'.repeat(99) + '\n'; return Buffer.from('K=v\n' + line.repeat(Math.floor((n - 4) / line.length))); };
  const exact = Buffer.alloc(16 * 1024 * 1024, 0x0a); // 16 MiB of blank lines: valid, empty import
  r = await imp(exact, 'text/plain'); chk('import exactly 16 MiB -> not 413 (info status)', r.s !== 413, r.s + ' ' + r.t.slice(0, 100));
  r = await imp(Buffer.alloc(16 * 1024 * 1024 + 1, 0x0a), 'text/plain'); j = J(r); chk('import 16 MiB + 1 -> 413 too_large', r.s === 413 && j && j.error.code === 'too_large', r.s);
  // import shapes
  const jt = 'application/json';
  r = await imp('{"FLAT_A":"1","FLAT_B":"2"}', jt); j = J(r); chk('import flat JSON {"KEY":"value"}', r.s === 200 && j.imported.length === 2, r.t.slice(0, 150));
  r = await imp('[{"key":"ITEM_A","value":"1","sensitive":false,"tags":["t"]}]', jt); j = J(r); chk('import item-format array', r.s === 200 && j.imported[0] === 'ITEM_A', r.t.slice(0, 150));
  r = await imp('{"FLAT_A":"1"}', jt); j = J(r); chk('import result: required imported/skipped/updated arrays; unchanged/warnings omitted when empty (per document)', r.s === 200 && ['imported', 'skipped', 'updated'].every(k => Array.isArray(j[k])) && ['unchanged', 'warnings'].every(k => !(k in j) || (Array.isArray(j[k]) && j[k].length > 0)), r.t.slice(0, 200));
  r = await f('POST', '/api/v1/workspaces/aud/import?overwrite=true', { body: '{"FLAT_A":"1"}', headers: { 'Content-Type': jt } }); j = J(r); chk('overwrite same value -> unchanged lists it', j && j.unchanged.includes('FLAT_A'), r.t.slice(0, 200));
  r = await imp('EMPTY_V=\nOK_V=1\n', 'text/plain'); j = J(r); chk('empty value -> warnings non-empty', r.s === 200 && j.warnings.length >= 1, r.t.slice(0, 200));
  // 429 Retry-After
  let got = null; for (let i = 0; i < 14 && !got; i++) { const x = await f('GET', '/api/v1/ping', { headers: { Authorization: 'Bearer epk_bad' + i } }); if (x.s === 429) got = x; }
  j = got && J(got);
  chk('429 reached after repeated bad tokens', !!got);
  if (got) { chk('429 has Retry-After: 60', got.h.get('retry-after') === '60', got.h.get('retry-after')); chk('429 body shape rate_limited', j && j.error.code === 'rate_limited' && typeof j.error.message === 'string'); chk('429 has X-Envpin-Version', !!got.h.get('x-envpin-version')); }
  console.log(`\nEXTRA RESULT: ${failn ? 'FAIL' : 'PASS'} ${pass} passed, ${failn} failed`);
  process.exitCode = failn ? 1 : 0;
})().catch(e => { console.log('SCRIPT ERROR', e); process.exitCode = 2; });
