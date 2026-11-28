// QA T08 round 1b: live checks of /mcp responses, ImportResult shape, WWW-Authenticate on REST 401s.
//   node qa_t08_r1b.cjs --base http://127.0.0.1:PORT --admin <token> [--mcpoff]
// With --mcpoff the server was started with mcp disabled and only the 404 check runs.
const args = {};
for (let i = 2; i < process.argv.length; i++) { const a = process.argv[i]; if (a.startsWith('--')) { if (a === '--mcpoff') args.mcpoff = true; else { args[a.slice(2)] = process.argv[i + 1]; i++; } } }
const BASE = args.base, ADMIN = args.admin;
let pass = 0, failn = 0;
function chk(name, cond, detail) { if (cond) { pass++; console.log('ok    ' + name); } else { failn++; console.log('FAIL  ' + name + (detail ? ' :: ' + detail : '')); } }
async function f(method, p, o = {}) {
  if (o.noauth || (o.token && o.token.startsWith('epk_') && o.token.length < 30)) await throttle();
  const headers = Object.assign(o.noauth ? {} : { Authorization: 'Bearer ' + (o.token || ADMIN) }, o.headers || {});
  const res = await fetch(BASE + p, { method, headers, body: o.body, redirect: 'manual' });
  const buf = Buffer.from(await res.arrayBuffer());
  return { s: res.status, h: res.headers, t: buf.toString('utf8') };
}
// stay under the documented limit of 10 failed auths per minute per IP
let failTimes = [];
async function throttle() { const now = Date.now(); failTimes = failTimes.filter(t => now - t < 61000); if (failTimes.length >= 8) { const w = 61000 - (now - failTimes[0]) + 500; await new Promise(r => setTimeout(r, w)); failTimes = failTimes.filter(t => Date.now() - t < 61000); } failTimes.push(Date.now()); }
const J = r => { try { return JSON.parse(r.t); } catch { return null; } };
const JH = { 'Content-Type': 'application/json' };
const rpc = (obj, o = {}) => f('POST', '/mcp', Object.assign({ body: typeof obj === 'string' ? obj : JSON.stringify(obj), headers: JH }, o));
const isRpcErr = (j, code) => j && j.jsonrpc === '2.0' && 'id' in j && j.error && typeof j.error.code === 'number' && typeof j.error.message === 'string' && (code === undefined || j.error.code === code);
(async () => {
  if (args.mcpoff) {
    let r = await rpc({ jsonrpc: '2.0', id: 1, method: 'tools/list' }); let j = J(r);
    chk('MCP off: POST /mcp -> 404 REST not_found body', r.s === 404 && j && j.error && j.error.code === 'not_found' && !j.jsonrpc, r.s + ' ' + r.t.slice(0, 150));
    chk('MCP off: content-type application/json', /application\/json/.test(r.h.get('content-type') || ''), r.h.get('content-type'));
    r = await f('GET', '/mcp'); chk('MCP off: GET /mcp -> 404 (not web UI)', r.s === 404, r.s + ' ' + r.t.slice(0, 80));
    console.log(`\nR1B-MCPOFF RESULT: ${failn ? 'FAIL' : 'PASS'} ${pass} passed, ${failn} failed`);
    process.exit(failn ? 1 : 0);
  }
  // 200 initialize
  let r = await rpc({ jsonrpc: '2.0', id: 1, method: 'initialize', params: { protocolVersion: '2025-06-18', capabilities: {}, clientInfo: { name: 'qa', version: '1' } } }); let j = J(r);
  chk('200 initialize', r.s === 200 && j && j.jsonrpc === '2.0' && j.id === 1 && j.result && j.result.serverInfo, r.s + ' ' + r.t.slice(0, 150));
  chk('200 content-type application/json', /^application\/json/.test(r.h.get('content-type') || ''), r.h.get('content-type'));
  chk('200 X-Envpin-Version header', !!r.h.get('x-envpin-version'));
  chk('200 body has result and no error (schema: result object)', j && typeof j.result === 'object' && !('error' in j));
  r = await rpc({ jsonrpc: '2.0', id: 'abc', method: 'tools/list' }); j = J(r);
  chk('200 tools/list string id echoed, result.tools array', r.s === 200 && j.id === 'abc' && Array.isArray(j.result.tools) && j.result.tools.length === 5, r.s + ' tools=' + (j && j.result && j.result.tools && j.result.tools.length));
  r = await rpc({ jsonrpc: '2.0', id: 2, method: 'ping' }); j = J(r);
  chk('200 ping -> result {}', r.s === 200 && j.result && Object.keys(j.result).length === 0);
  r = await rpc({ jsonrpc: '2.0', id: 3, method: 'nope/x' }); j = J(r);
  chk('200 unknown method -> JSON-RPC error -32601 (documented: 200 carries result or error)', r.s === 200 && isRpcErr(j, -32601), r.s + ' ' + r.t.slice(0, 120));
  // 202
  r = await rpc({ jsonrpc: '2.0', method: 'notifications/initialized' });
  chk('202 notification, empty body', r.s === 202 && r.t === '', r.s + ' body=' + JSON.stringify(r.t));
  r = await rpc({ jsonrpc: '2.0', id: 9, result: {} });
  chk('202 client response accepted', r.s === 202, r.s);
  // 400
  r = await rpc('{not json'); j = J(r);
  chk('400 malformed JSON -> id null, -32700', r.s === 400 && isRpcErr(j, -32700) && j.id === null, r.s + ' ' + r.t.slice(0, 150));
  chk('400 content-type application/json', /^application\/json/.test(r.h.get('content-type') || ''));
  r = await rpc({ jsonrpc: '1.0', id: 1, method: 'ping' }); j = J(r);
  chk('400 wrong jsonrpc version -> -32600', r.s === 400 && isRpcErr(j, -32600), r.s + ' ' + r.t.slice(0, 120));
  r = await rpc('[{"jsonrpc":"2.0","id":1,"method":"ping"}]'); j = J(r);
  chk('400 batch refused -> -32600', r.s === 400 && isRpcErr(j, -32600), r.s + ' ' + r.t.slice(0, 120));
  r = await rpc({ jsonrpc: '2.0', id: { a: 1 }, method: 'ping' }); j = J(r);
  chk('400 object id -> -32600', r.s === 400 && isRpcErr(j, -32600), r.s + ' ' + r.t.slice(0, 120));
  r = await rpc(''); j = J(r);
  chk('400 empty body', r.s === 400 && isRpcErr(j), r.s + ' ' + r.t.slice(0, 120));
  // 401
  for (const [label, o] of [['no token', { noauth: true }], ['invalid token', { token: 'epk_invalidinvalidinvalid' }]]) {
    r = await rpc({ jsonrpc: '2.0', id: 1, method: 'ping' }, o); j = J(r);
    chk(`401 ${label}: -32001, id null`, r.s === 401 && isRpcErr(j, -32001) && j.id === null, r.s + ' ' + r.t.slice(0, 150));
    chk(`401 ${label}: WWW-Authenticate == Bearer realm="envpin"`, r.h.get('www-authenticate') === 'Bearer realm="envpin"', r.h.get('www-authenticate'));
    chk(`401 ${label}: message matches doc`, j && j.error.message === 'missing, invalid, expired or revoked Bearer token', j && j.error.message);
  }
  r = await rpc({ jsonrpc: '2.0', id: 1, method: 'ping' }, { noauth: true, headers: { Cookie: 'envpin_session=x' } });
  chk('401 cookie-only not accepted', r.s === 401, r.s);
  // 403
  r = await rpc({ jsonrpc: '2.0', id: 1, method: 'ping' }, { headers: { Origin: 'http://evil.example' } }); j = J(r);
  chk('403 Origin mismatch -> -32600', r.s === 403 && isRpcErr(j, -32600), r.s + ' ' + r.t.slice(0, 150));
  r = await rpc({ jsonrpc: '2.0', id: 1, method: 'ping' }, { noauth: true, headers: { Origin: 'http://evil.example' } });
  chk('403 Origin mismatch checked before auth (info)', true, 'status ' + r.s);
  const host = new URL(BASE).host;
  r = await rpc({ jsonrpc: '2.0', id: 1, method: 'ping' }, { headers: { Origin: 'http://' + host } });
  chk('Origin matching Host accepted (200)', r.s === 200, r.s);
  // 405
  for (const m of ['GET', 'DELETE', 'PUT']) {
    r = await f(m, '/mcp'); j = J(r);
    chk(`405 ${m} /mcp: Allow: POST, JSON-RPC error body`, r.s === 405 && r.h.get('allow') === 'POST' && isRpcErr(j, -32600), r.s + ' allow=' + r.h.get('allow') + ' ' + r.t.slice(0, 100));
  }
  r = await f('GET', '/mcp', { noauth: true }); chk('405 GET /mcp without token (method checked first)', r.s === 405, r.s);
  // 413
  const big = '{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"' + 'a'.repeat(1024 * 1024 + 10) + '"}}';
  r = await rpc(big); j = J(r);
  chk('413 oversized body -> JSON-RPC error', r.s === 413 && isRpcErr(j, -32600) && j.id === null, r.s + ' ' + r.t.slice(0, 120));
  chk('413 content-type application/json', /^application\/json/.test(r.h.get('content-type') || ''), r.h.get('content-type'));
  // Run-only token must not see values via tools/list or errors: create run-only token and call get_secret
  r = await f('POST', '/api/v1/tokens', { body: JSON.stringify({ label: 'qa-runonly', run_only: true }), headers: JH }); j = J(r);
  const ro = j && (j.token || j.secret);
  if (ro) {
    await f('POST', '/api/v1/workspaces', { body: JSON.stringify({ name: 'mcpws' }), headers: JH });
    await f('PUT', '/api/v1/workspaces/mcpws/items/K1', { body: JSON.stringify({ value: 'QA-MCP-VALUE-1', type: 'secret', sensitive: true }), headers: JH });
    r = await rpc({ jsonrpc: '2.0', id: 5, method: 'tools/call', params: { name: 'get_secret', arguments: { workspace: 'mcpws', key: 'K1' } } }, { token: ro });
    chk('run-only token get_secret does not leak value', !/QA-MCP-VALUE-1/.test(r.t), r.s + ' ' + r.t.slice(0, 200));
    r = await rpc({ jsonrpc: '2.0', id: 6, method: 'tools/call', params: { name: 'list_items', arguments: { workspace: 'mcpws' } } }, { token: ro });
    chk('run-only list_items has no value', !/QA-MCP-VALUE-1/.test(r.t), r.s + ' ' + r.t.slice(0, 200));
  } else chk('create run-only token', false, JSON.stringify(j));

  // ---- ImportResult
  await f('POST', '/api/v1/workspaces', { body: JSON.stringify({ name: 'imp' }), headers: JH });
  const imp = (q, body) => f('POST', '/api/v1/workspaces/imp/import' + q, { body, headers: JH });
  r = await imp('', '{"A":"1","B":"2"}'); j = J(r);
  console.log('INFO first import: ' + r.t);
  chk('import fresh: required fields workspace/imported/updated/skipped present as arrays', r.s === 200 && j.workspace === 'imp' && ['imported', 'updated', 'skipped'].every(k => Array.isArray(j[k])), r.t);
  chk('import fresh: unchanged/warnings omitted when empty (doc)', !('unchanged' in j) && !('warnings' in j), r.t);
  chk('import fresh: only documented props', Object.keys(j).every(k => ['workspace', 'imported', 'updated', 'skipped', 'unchanged', 'warnings'].includes(k)), r.t);
  r = await imp('?overwrite=true', '{"A":"1","B":"changed"}'); j = J(r);
  console.log('INFO overwrite: ' + r.t);
  chk('import overwrite: A unchanged, B updated, unchanged is string array', r.s === 200 && j.unchanged && j.unchanged.includes('A') && j.updated.includes('B'), r.t);
  r = await imp('?overwrite=true', '{"A":"1","E":""}'); j = J(r);
  console.log('INFO warnings: ' + r.t);
  chk('import with empty value: warnings is string array w/o values', r.s === 200 && Array.isArray(j.warnings) && j.warnings.length > 0 && j.warnings.every(w => typeof w === 'string'), r.t);
  r = await imp('', '{"A":"1"}'); j = J(r);
  chk('import skipped (no overwrite): skipped lists A', r.s === 200 && j.skipped.includes('A'), r.t);
  r = await imp('?overwrite=true', '[{"key":"A","value":"1","type":"note"}]'); j = J(r);
  console.log('INFO type change: ' + r.t);
  chk('import type change -> skipped + warning', r.s === 200 && j.skipped.includes('A') && Array.isArray(j.warnings), r.t);

  // ---- WWW-Authenticate on REST 401
  const ops = [['GET', '/api/v1/ping'], ['GET', '/api/v1/workspaces'], ['POST', '/api/v1/workspaces'], ['GET', '/api/v1/workspaces/imp/items'],
    ['PUT', '/api/v1/workspaces/imp/items/A'], ['POST', '/api/v1/env'], ['GET', '/api/v1/users'], ['GET', '/api/v1/tokens'], ['GET', '/api/v1/settings'],
    ['GET', '/api/v1/server'], ['GET', '/api/v1/audit'], ['POST', '/api/v1/backup'], ['POST', '/api/v1/restore'], ['GET', '/api/v1/workspaces/imp/export'],
    ['POST', '/api/v1/workspaces/imp/import'], ['POST', '/api/v1/auth/logout'], ['GET', '/api/v1/auth/session']];
  for (const [m, p] of ops) {
    for (const [lab, o] of [['no token', { noauth: true }], ['bad token', { token: 'epk_bogusbogusbogus' }]]) {
      r = await f(m, p, Object.assign({ body: m === 'GET' ? undefined : '{}', headers: JH }, o));
      chk(`${m} ${p} ${lab}: 401 with WWW-Authenticate`, r.s === 401 && r.h.get('www-authenticate') === 'Bearer realm="envpin"', r.s + ' wwwa=' + r.h.get('www-authenticate'));
    }
  }
  r = await f('POST', '/api/v1/auth/login', { noauth: true, body: '{"username":"nobody","password":"wrongwrong"}', headers: JH }); j = J(r);
  chk('POST /auth/login bad creds: 401 WITHOUT WWW-Authenticate (per document)', r.s === 401 && !r.h.get('www-authenticate') && j && j.error && j.error.code === 'unauthorized', r.s + ' wwwa=' + r.h.get('www-authenticate') + ' ' + r.t.slice(0, 100));
  r = await f('POST', '/api/v1/auth/login', { noauth: true, body: '{"username":"admin"}', headers: JH });
  chk('POST /auth/login missing password: 401 WITHOUT WWW-Authenticate (per document)', r.s === 401 && !r.h.get('www-authenticate') && J(r) && J(r).error && J(r).error.code === 'unauthorized', r.s + ' wwwa=' + r.h.get('www-authenticate') + ' ' + r.t.slice(0, 100));
  console.log(`\nR1B RESULT: ${failn ? 'FAIL' : 'PASS'} ${pass} passed, ${failn} failed`);
  process.exit(failn ? 1 : 0);
})().catch(e => { console.log('EXCEPTION ' + e.stack); process.exit(2); });
