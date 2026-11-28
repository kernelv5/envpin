// QA T08 round 2: independent schema-conformance + route-set check.
// Usage: NODE_PATH=<deps>/node_modules node qa_t08_r2_conformance.cjs --base http://127.0.0.1:PORT --admin <tok> --webpw <pw> --repo <root>
// Every operation in api/openapi.yaml is exercised with a real request; each live response (status, content type,
// body, key headers) is validated against the documented schema with ajv. Objects are validated strictly:
// undocumented extra properties and missing required properties fail. Request bodies sent are validated against
// the documented request schema first. Probing every documented path with every method is done at the end and the
// resulting route set is compared with the routes registered in Go source and with the document.
const fs = require('fs');
const path = require('path');
const Ajv = require('ajv');
const addFormats = require('ajv-formats');
const YAML = require('yaml');

const args = {};
for (let i = 2; i < process.argv.length; i++) {
  const a = process.argv[i];
  if (a.startsWith('--')) { const nx = process.argv[i + 1]; if (nx && !nx.startsWith('--')) { args[a.slice(2)] = nx; i++; } else args[a.slice(2)] = true; }
}
const BASE = args.base, ADMIN = args.admin, WEBPW = args.webpw, REPO = args.repo;
const fails = [], infos = [];
let nChecks = 0;
function check(cond, ctx, msg) { nChecks++; if (!cond) { fails.push(`${ctx}: ${msg}`); console.log(`FAIL  ${ctx}: ${msg}`); } return !!cond; }
function info(ctx, msg) { infos.push(`${ctx}: ${msg}`); console.log(`INFO  ${ctx}: ${msg}`); }

// ---------- document ----------
const doc = YAML.parse(fs.readFileSync(path.join(REPO, 'api', 'openapi.yaml'), 'utf8'));
const M = ['get', 'put', 'post', 'delete', 'patch', 'options', 'head', 'trace'];
const ops = new Map();
for (const [p, item] of Object.entries(doc.paths)) for (const m of M) if (item[m]) ops.set(`${m.toUpperCase()} ${p}`, { ...item[m], _p: p, _m: m.toUpperCase() });
function ref(r) { let c = doc; for (const s of r.slice(2).split('/')) c = c[s]; return c; }
function deref(n) { while (n && n.$ref) n = ref(n.$ref); return n; }

// OAS 3.0 -> strict JSON schema: nullable -> type union; objects with properties get additionalProperties:false;
// allOf of objects is merged.
function conv(n) {
  if (Array.isArray(n)) return n.map(conv);
  if (!n || typeof n !== 'object') return n;
  if (n.allOf) {
    const m = { type: 'object', properties: {}, required: [], additionalProperties: false };
    for (const s of n.allOf) { const d = deref(s); Object.assign(m.properties, d.properties || {}); m.required.push(...(d.required || [])); }
    for (const k of Object.keys(m.properties)) m.properties[k] = conv(m.properties[k]);
    return m;
  }
  const o = {};
  for (const [k, v] of Object.entries(n)) {
    if (k === 'properties') { o[k] = {}; for (const [pk, pv] of Object.entries(v)) o[k][pk] = conv(pv); }
    else if (['example', 'examples', 'default', 'enum'].includes(k)) o[k] = v;
    else o[k] = conv(v);
  }
  if (o.nullable && o.type) { o.type = [o.type, 'null']; if (o.enum) o.enum = [...o.enum, null]; }
  if (o.type === 'object' && o.properties && o.additionalProperties === undefined) o.additionalProperties = false;
  return o;
}
const comp = { schemas: {} };
for (const [k, v] of Object.entries(doc.components.schemas)) comp.schemas[k] = conv(v);
const ajv = new Ajv({ strict: false, allErrors: true });
addFormats(ajv); ajv.addFormat('binary', true);
function validator(schema) {
  // schema may be {$ref} or inline; wrap with components so refs resolve.
  return ajv.compile({ components: comp, ...conv0(schema) });
}
function conv0(s) { const c = conv(s); return c; }
const vc = new Map();
function vfor(schema) { const k = JSON.stringify(schema); if (!vc.has(k)) vc.set(k, validator(schema)); return vc.get(k); }
function validateBody(schema, data) { const v = vfor(schema); const okk = v(data); return okk ? null : ajv.errorsText(v.errors, { separator: '; ', dataVar: 'body' }); }

// ---------- http ----------
const covered = new Map(); // "METHOD path" -> set of statuses validated
const origin = BASE;
async function raw(method, url, { token, cookie, csrf, headers = {}, body, ctype } = {}) {
  const h = { ...headers };
  if (token) h.Authorization = 'Bearer ' + token;
  if (cookie) h.Cookie = cookie;
  if (csrf) h['X-CSRF-Token'] = csrf;
  let b;
  if (body !== undefined) {
    if (Buffer.isBuffer(body) || typeof body === 'string') { b = body; if (ctype) h['Content-Type'] = ctype; }
    else { b = JSON.stringify(body); h['Content-Type'] = 'application/json'; }
  }
  const r = await fetch(origin + url, { method, headers: h, body: b, redirect: 'manual' });
  const buf = Buffer.from(await r.arrayBuffer());
  const text = buf.toString('utf8'); let json = null; try { json = JSON.parse(text); } catch { }
  return { status: r.status, headers: r.headers, buf, text, json, setCookie: r.headers.getSetCookie ? r.headers.getSetCookie() : [] };
}
// call: tmpl = documented path template; url = concrete path. Validates request body + response against doc.
async function call(label, method, tmpl, url, o = {}) {
  const op = ops.get(`${method} ${tmpl}`);
  if (!check(op, label, `no documented operation ${method} ${tmpl}`)) return null;
  if (o.body !== undefined && !o.skipReqCheck && !o.invalid) {
    const ct = o.ctype || 'application/json';
    const rb = deref(op.requestBody);
    const media = rb && rb.content && rb.content[ct];
    if (check(media, label, `request content type ${ct} is not documented`) && media.schema && ct === 'application/json') {
      const err = validateBody(media.schema, o.body);
      check(!err, label + ' [request body vs schema]', err || '');
    }
  }
  const r = await raw(method, url, o);
  const verdict = validateResponse(label, op, r, o);
  r.json = null; try { r.json = JSON.parse(r.text); } catch { }
  if (!covered.has(`${method} ${tmpl}`)) covered.set(`${method} ${tmpl}`, new Set());
  if (verdict) covered.get(`${method} ${tmpl}`).add(r.status);
  return r;
}
function validateResponse(label, op, r, o) {
  const resp = op.responses && op.responses[String(r.status)];
  if (!check(resp, label, `status ${r.status} not documented for ${op._m} ${op._p} (body: ${r.text.slice(0, 200).replace(/\s+/g, ' ')})`)) return false;
  const d = deref(resp);
  const ct = (r.headers.get('content-type') || '').split(';')[0].trim();
  let good = true;
  if (!d.content) { good = check(r.buf.length === 0, label, `${r.status} documented with no content but body has ${r.buf.length} bytes`) && good; }
  else {
    const keys = Object.keys(d.content);
    if (!check(keys.includes(ct), label, `content-type '${ct}' not among documented ${keys}`)) good = false;
    else if (ct === 'application/json' || ct.endsWith('+json')) {
      let data; try { data = JSON.parse(r.text); } catch (e) { check(false, label, 'body is not JSON: ' + r.text.slice(0, 100)); return false; }
      const sch = d.content[ct].schema;
      if (sch) { const err = validateBody(sch, data); if (!check(!err, label + ` [${r.status} response vs schema]`, (err || '') + ' :: ' + r.text.slice(0, 300))) good = false; }
    }
  }
  for (const [hn, hv] of Object.entries(d.headers || {})) {
    // documented headers: check presence for the ones that are always sent
    if (['WWW-Authenticate', 'Retry-After', 'Allow'].includes(hn)) {
      if (hn === 'WWW-Authenticate' && label.includes('login')) continue;
      check(r.headers.get(hn), label, `documented header ${hn} missing on ${r.status}`);
    }
    if (hn === 'Content-Disposition') check(r.headers.get(hn), label, 'Content-Disposition missing');
  }
  check(r.headers.get('x-envpin-version'), label, 'X-Envpin-Version header missing (documented convention)');
  return good;
}
const J = (r) => r.json;
function errShape(label, r, status, code) {
  check(r.status === status, label, `expected ${status} got ${r.status}: ${r.text.slice(0, 150)}`);
  check(r.json && r.json.error && r.json.error.code === code, label, `expected error.code=${code} got ${r.text.slice(0, 150)}`);
}

// ---------- scenario ----------
(async () => {
  // validator self-test: the checker must be able to fail
  const good = { key: 'K', value: 'v', type: 'secret', sensitive: true, tags: [], expires_at: null, version: 1, created_at: '2020-01-01T00:00:00Z', updated_at: '2020-01-01T00:00:00Z' };
  const IT = { $ref: '#/components/schemas/Item' };
  check(validateBody(IT, good) === null, 'selftest good item', 'should validate');
  check(validateBody(IT, { ...good, extra: 1 }), 'selftest extra property', 'extra property must be rejected');
  const { tags, ...nt } = good; check(validateBody(IT, nt), 'selftest missing required', 'missing required must be rejected');
  check(validateBody(IT, { ...good, description: null }), 'selftest null non-nullable', 'null description must be rejected');
  check(validateBody(IT, { ...good, created_at: 'yesterday' }), 'selftest bad date-time', 'bad date must be rejected');
  check(validateBody({ $ref: '#/components/schemas/CreatedToken' }, { id: 1 }), 'selftest allOf', 'bad token must be rejected');
  const A = ADMIN;
  let r;
  // --- Health group (public)
  r = await call('health', 'GET', '/api/v1/health', '/api/v1/health'); check(J(r).status === 'ok', 'health', 'status');
  r = await call('version', 'GET', '/api/v1/version', '/api/v1/version'); check(J(r).tls === false, 'version', 'tls should be false on loopback http');
  r = await raw('GET', '/api/v1/openapi.yaml');
  const op = ops.get('GET /api/v1/openapi.yaml'); validateResponse('openapi.yaml', op, r, {});
  covered.set('GET /api/v1/openapi.yaml', new Set([r.status]));
  check(Buffer.compare(r.buf, fs.readFileSync(path.join(REPO, 'api', 'openapi.yaml'))) === 0, 'openapi.yaml', 'served bytes differ from api/openapi.yaml');
  console.log('      served content-type: ' + r.headers.get('content-type'));
  r = await call('ping', 'GET', '/api/v1/ping', '/api/v1/ping', { token: A }); check(J(r).role === 'admin', 'ping', 'role admin');
  r = await call('ping noauth', 'GET', '/api/v1/ping', '/api/v1/ping'); errShape('ping noauth', r, 401, 'unauthorized');

  // --- Workspaces
  r = await call('createWorkspace', 'POST', '/api/v1/workspaces', '/api/v1/workspaces', { token: A, body: { name: 'dev' } }); check(r.status === 201, 'createWorkspace', 'status ' + r.status);
  await call('createWorkspace2', 'POST', '/api/v1/workspaces', '/api/v1/workspaces', { token: A, body: { name: 'scratch' } });
  r = await call('createWorkspace dup', 'POST', '/api/v1/workspaces', '/api/v1/workspaces', { token: A, body: { name: 'dev' } }); errShape('createWorkspace dup', r, 409, 'conflict');
  for (const bad of [{ name: 'Bad Name!' }, {}, { name: '' }, { name: 'x'.repeat(65) }, { name: 5 }]) {
    r = await call('createWorkspace invalid ' + JSON.stringify(bad).slice(0, 25), 'POST', '/api/v1/workspaces', '/api/v1/workspaces', { token: A, body: bad, invalid: true }); errShape('createWorkspace invalid', r, 400, 'bad_request');
  }
  r = await call('createWorkspace not json', 'POST', '/api/v1/workspaces', '/api/v1/workspaces', { token: A, body: '{nope', ctype: 'application/json', invalid: true }); errShape('createWorkspace not json', r, 400, 'bad_request');
  r = await call('createWorkspace 413', 'POST', '/api/v1/workspaces', '/api/v1/workspaces', { token: A, body: JSON.stringify({ name: 'a'.repeat(70000) }), ctype: 'application/json', invalid: true }); errShape('createWorkspace 413', r, 413, 'too_large');
  r = await call('listWorkspaces', 'GET', '/api/v1/workspaces', '/api/v1/workspaces', { token: A }); check(J(r).workspaces.some(w => w.name === 'dev'), 'listWorkspaces', 'dev missing');

  // --- Users
  r = await call('createUser alice', 'POST', '/api/v1/users', '/api/v1/users', { token: A, body: { name: 'alice', password: 'Alice-Pass-r2-1', role: 'user' } });
  const aliceId = J(r).id;
  r = await call('createUser bob', 'POST', '/api/v1/users', '/api/v1/users', { token: A, body: { name: 'bob' } });
  const bobId = J(r).id; check(J(r).has_password === false, 'createUser bob', 'has_password should be false');
  r = await call('createUser dup', 'POST', '/api/v1/users', '/api/v1/users', { token: A, body: { name: 'alice' } }); errShape('createUser dup', r, 409, 'conflict');
  for (const bad of [{ name: 'UPPER' }, {}, { name: 'z', role: 'root' }, { name: 'q', password: 7 }]) {
    r = await call('createUser invalid', 'POST', '/api/v1/users', '/api/v1/users', { token: A, body: bad, invalid: true }); errShape('createUser invalid ' + JSON.stringify(bad), r, 400, 'bad_request');
  }
  r = await call('listUsers', 'GET', '/api/v1/users', '/api/v1/users', { token: A }); check(J(r).users.length >= 3, 'listUsers', 'count');
  r = await call('setUserPassword', 'POST', '/api/v1/users/{id}/password', `/api/v1/users/${bobId}/password`, { token: A, body: { password: 'Bob-Pass-r2-1' } }); check(r.status === 204, 'setUserPassword', 'status');
  r = await call('setUserPassword 404', 'POST', '/api/v1/users/{id}/password', '/api/v1/users/nobody/password', { token: A, body: { password: 'abcdefgh1' } }); errShape('setUserPassword 404', r, 404, 'not_found');
  r = await call('setUserPassword invalid', 'POST', '/api/v1/users/{id}/password', `/api/v1/users/${bobId}/password`, { token: A, body: {}, invalid: true }); errShape('setUserPassword invalid', r, 400, 'bad_request');
  r = await call('grantWorkspace', 'POST', '/api/v1/users/{id}/grants', `/api/v1/users/${aliceId}/grants`, { token: A, body: { workspace: 'dev', access: 'read-write' } }); check(J(r).grants.dev === 'read-write', 'grantWorkspace', 'grant missing');
  await call('grantWorkspace scratch', 'POST', '/api/v1/users/{id}/grants', `/api/v1/users/${aliceId}/grants`, { token: A, body: { workspace: 'scratch', access: 'read' } });
  r = await call('grantWorkspace invalid', 'POST', '/api/v1/users/{id}/grants', `/api/v1/users/${aliceId}/grants`, { token: A, body: { workspace: 'dev', access: 'write' }, invalid: true }); errShape('grant invalid', r, 400, 'bad_request');
  r = await call('grantWorkspace 404', 'POST', '/api/v1/users/{id}/grants', `/api/v1/users/${aliceId}/grants`, { token: A, body: { workspace: 'nows', access: 'read' } }); check([400, 404].includes(r.status), 'grant missing ws', 'status ' + r.status);
  r = await call('listUserGrants', 'GET', '/api/v1/users/{id}/grants', `/api/v1/users/${aliceId}/grants`, { token: A }); check(J(r).scratch === 'read', 'listUserGrants', 'scratch grant');
  r = await call('revokeGrant', 'DELETE', '/api/v1/users/{id}/grants/{ws}', `/api/v1/users/${aliceId}/grants/scratch`, { token: A }); check(!('scratch' in J(r).grants), 'revokeGrant', 'still granted');

  // --- Items
  const base = '/api/v1/workspaces/dev/items';
  const T = '/api/v1/workspaces/{ws}/items';
  r = await call('putItem create', 'PUT', T + '/{key}', base + '/DB_PASSWORD', { token: A, body: { value: 'pw\'"$`\né中', tags: ['backend', 'prod'], description: 'Main', expires_at: null } }); check(r.status === 201, 'putItem create', 'status');
  r = await call('putItem update', 'PUT', T + '/{key}', base + '/DB_PASSWORD', { token: A, body: { value: 'v2-secret', sensitive: true, type: 'secret', tags: ['backend', 'prod'], expires_at: '2099-01-01T00:00:00Z' } }); check(r.status === 200 && J(r).version === 2, 'putItem update', 'status/version ' + r.status);
  r = await call('putItem mask', 'PUT', T + '/{key}', base + '/DB_PASSWORD?mask=true', { token: A, body: { value: 'v3-secret-value', tags: ['backend', 'prod'] } }); check(J(r).masked === true, 'putItem mask', 'masked flag');
  r = await call('putItem plain', 'PUT', T + '/{key}', base + '/LOG_LEVEL', { token: A, body: { value: 'debug', sensitive: false, tags: ['backend'] } });
  r = await call('putItem note', 'PUT', T + '/{key}', base + '/Meeting%20notes', { token: A, body: { value: '# md\n- a', type: 'note', sensitive: false } });
  r = await call('putItem expired', 'PUT', T + '/{key}', base + '/OLD_KEY', { token: A, body: { value: 'x', expires_at: '2001-01-01T00:00:00Z' } });
  check(J(r) && (J(r).expired === true || r.status >= 400), 'putItem expired', 'expired flag expected ' + r.text.slice(0, 120));
  for (const bad of [{}, { value: 5 }, { value: 'a\u0000b' }, { value: 'x', type: 'blob' }, { value: 'x', tags: 'a' }, { value: 'x', description: 'd'.repeat(501) }, { value: 'x', expires_at: 'tomorrow' }, { value: 'x', tags: ['UPPER'] }]) {
    r = await call('putItem invalid', 'PUT', T + '/{key}', base + '/K1', { token: A, body: bad, invalid: true }); errShape('putItem invalid ' + JSON.stringify(bad).slice(0, 40), r, 400, 'bad_request');
  }
  r = await call('putItem 404 ws', 'PUT', T + '/{key}', '/api/v1/workspaces/nows/items/K', { token: A, body: { value: 'x' } }); errShape('putItem 404 ws', r, 404, 'not_found');
  r = await call('putItem value 1MiB+1', 'PUT', T + '/{key}', base + '/BIG', { token: A, body: { value: 'x'.repeat(1048577) }, skipReqCheck: true }); errShape('putItem value >1MiB', r, 400, 'bad_request');
  r = await call('putItem 413', 'PUT', T + '/{key}', base + '/BIG', { token: A, body: { value: 'x'.repeat(20 * 1024 * 1024) }, skipReqCheck: true }); errShape('putItem huge body', r, 413, 'too_large');
  r = await call('listItems', 'GET', T, base, { token: A }); check(J(r).count === J(r).items.length && J(r).count >= 3, 'listItems', 'count');
  r = await call('listItems filters', 'GET', T, base + '?tag=backend&tag=prod&type=secret&search=DB&mask=true', { token: A }); check(J(r).items.length === 1 && J(r).items[0].masked === true, 'listItems filters', r.text.slice(0, 200));
  r = await call('listItems badtype', 'GET', T, base + '?type=blob', { token: A }); errShape('listItems badtype', r, 400, 'bad_request');
  r = await call('listItems 404', 'GET', T, '/api/v1/workspaces/nows/items', { token: A }); errShape('listItems 404', r, 404, 'not_found');
  r = await call('getItem', 'GET', T + '/{key}', base + '/DB_PASSWORD', { token: A }); check(J(r).value === 'v3-secret-value', 'getItem', 'value');
  r = await call('getItem mask', 'GET', T + '/{key}', base + '/DB_PASSWORD?mask=true', { token: A }); check(J(r).masked === true && J(r).value !== 'v3-secret-value', 'getItem mask', 'not masked ' + J(r).value);
  r = await call('getItem reveal', 'GET', T + '/{key}', base + '/DB_PASSWORD?reveal=true', { token: A }); check(J(r).value === 'v3-secret-value', 'getItem reveal', 'value');
  r = await call('getItem mask+reveal', 'GET', T + '/{key}', base + '/DB_PASSWORD?reveal=true&mask=true', { token: A }); errShape('getItem mask+reveal', r, 400, 'bad_request');
  r = await call('getItem note key', 'GET', T + '/{key}', base + '/Meeting%20notes', { token: A }); check(J(r).key === 'Meeting notes' && J(r).type === 'note', 'getItem note', r.text.slice(0, 100));
  r = await call('getItem 404', 'GET', T + '/{key}', base + '/NOPE', { token: A }); errShape('getItem 404', r, 404, 'not_found');
  r = await call('getItemVersions', 'GET', T + '/{key}/versions', base + '/DB_PASSWORD/versions', { token: A }); check(J(r).versions.length === 3 && J(r).versions[0].version === 3, 'versions', 'newest first ' + r.text.slice(0, 200));
  r = await call('versions mask', 'GET', T + '/{key}/versions', base + '/DB_PASSWORD/versions?mask=true', { token: A });
  r = await call('versions 404', 'GET', T + '/{key}/versions', base + '/NOPE/versions', { token: A }); errShape('versions 404', r, 404, 'not_found');
  r = await call('rollbackItem', 'POST', T + '/{key}/rollback', base + '/DB_PASSWORD/rollback', { token: A, body: { version: 1 } }); check(J(r).version === 4, 'rollback', 'new version ' + J(r).version);
  r = await call('rollback mask', 'POST', T + '/{key}/rollback', base + '/DB_PASSWORD/rollback?mask=true', { token: A, body: { version: 2 } });
  for (const bad of [{}, { version: 0 }, { version: 'a' }, { version: 999 }]) {
    r = await call('rollback invalid', 'POST', T + '/{key}/rollback', base + '/DB_PASSWORD/rollback', { token: A, body: bad, invalid: true }); check([400, 404].includes(r.status) && r.json && r.json.error, 'rollback invalid ' + JSON.stringify(bad), `status ${r.status} ${r.text.slice(0, 100)}`);
  }

  // --- Env
  const E = '/api/v1/env';
  for (const shell of ['bash', 'zsh', 'powershell']) {
    r = await call('env ' + shell, 'POST', E, E, { token: A, body: { workspace: 'dev', tags: ['backend'], shell } }); check(typeof J(r).script === 'string' && J(r).count >= 1, 'env ' + shell, r.text.slice(0, 120));
  }
  r = await call('env json run', 'POST', E, E, { token: A, body: { workspace: 'dev', shell: 'json', purpose: 'run' } }); check(Array.isArray(J(r).vars) && J(r).vars.length >= 1, 'env json', 'vars');
  r = await call('env default ws', 'POST', E, E, { token: A, body: { shell: 'bash' } });
  r = await call('env skipped (expired)', 'POST', E, E, { token: A, body: { workspace: 'dev', shell: 'json' } }); check((J(r).skipped || []).includes('OLD_KEY'), 'env skipped', 'OLD_KEY should be skipped ' + r.text.slice(0, 200));
  for (const bad of [{}, { shell: 'fish' }, { shell: 'bash', purpose: 'x' }, { shell: 'json', purpose: 'run', tags: 'a' }]) {
    r = await call('env invalid', 'POST', E, E, { token: A, body: bad, invalid: true }); errShape('env invalid ' + JSON.stringify(bad), r, 400, 'bad_request');
  }
  r = await call('env 404', 'POST', E, E, { token: A, body: { workspace: 'nows', shell: 'bash' } }); errShape('env 404', r, 404, 'not_found');

  // --- Import / export
  const I = '/api/v1/workspaces/{ws}/import', X = '/api/v1/workspaces/{ws}/export';
  r = await call('import env', 'POST', I, '/api/v1/workspaces/scratch/import?tag=imp', { token: A, body: 'DB_HOST=db.internal\nEMPTY=\nQ="a b"\n', ctype: 'text/plain' }); check(J(r).imported.includes('DB_HOST') && (J(r).warnings || []).length >= 1, 'import env', r.text.slice(0, 200));
  r = await call('import env again', 'POST', I, '/api/v1/workspaces/scratch/import', { token: A, body: 'DB_HOST=db2\n', ctype: 'text/plain' }); check(J(r).skipped.includes('DB_HOST'), 'import skip', r.text);
  r = await call('import overwrite', 'POST', I, '/api/v1/workspaces/scratch/import?overwrite=true', { token: A, body: 'DB_HOST=db2\n', ctype: 'text/plain' }); check(J(r).updated.includes('DB_HOST'), 'import overwrite', r.text);
  r = await call('import unchanged', 'POST', I, '/api/v1/workspaces/scratch/import?overwrite=true', { token: A, body: 'DB_HOST=db2\n', ctype: 'text/plain' }); check((J(r).unchanged || []).includes('DB_HOST'), 'import unchanged', r.text);
  r = await call('import flat json', 'POST', I, '/api/v1/workspaces/scratch/import', { token: A, body: { FLAT_A: '1', FLAT_B: 'two' } }); check(J(r).imported.length === 2, 'import flat', r.text);
  r = await call('import items json', 'POST', I, '/api/v1/workspaces/scratch/import', { token: A, body: [{ key: 'LOG', value: 'info', sensitive: false, tags: ['x'], expires_at: null }, { key: 'N1', value: 'text', type: 'note' }] }); check(J(r).imported.length === 2, 'import items', r.text);
  r = await call('import doc json', 'POST', I, '/api/v1/workspaces/scratch/import?format=json', { token: A, body: { workspace: 'x', count: 1, items: [{ key: 'DOC_K', value: 'v', version: 3, created_at: '2020-01-01T00:00:00Z' }] }, skipReqCheck: true }); check(J(r).imported.includes('DOC_K'), 'import doc', r.text);
  for (const [lbl, body, ct] of [['non-string flat', { A: 1 }, 'application/json'], ['masked', [{ key: 'M', value: 'a***', masked: true }], 'application/json'], ['bad env line', 'not a valid line\n', 'text/plain'], ['empty array item', [{ value: 'x' }], 'application/json'], ['bad json', '{"a":', 'application/json']]) {
    r = await call('import invalid ' + lbl, 'POST', I, '/api/v1/workspaces/scratch/import', { token: A, body, ctype: ct, invalid: true, skipReqCheck: true }); errShape('import invalid ' + lbl, r, 400, 'bad_request');
  }
  r = await call('import format enum', 'POST', I, '/api/v1/workspaces/scratch/import?format=xml', { token: A, body: 'A=1', ctype: 'text/plain' }); errShape('import bad format', r, 400, 'bad_request');
  r = await call('import 404', 'POST', I, '/api/v1/workspaces/nows/import', { token: A, body: 'A=1', ctype: 'text/plain' }); errShape('import 404', r, 404, 'not_found');
  r = await call('import 413', 'POST', I, '/api/v1/workspaces/scratch/import', { token: A, body: Buffer.alloc(16 * 1024 * 1024 + 1, 0x61), ctype: 'text/plain' }); errShape('import 16MiB+1', r, 413, 'too_large');
  r = await call('import 16MiB ok-ish', 'POST', I, '/api/v1/workspaces/scratch/import', { token: A, body: 'BIGOK=' + 'a'.repeat(900 * 1024) + '\n', ctype: 'text/plain' }); check(r.status === 200, 'import ~900KB', 'status ' + r.status + ' ' + r.text.slice(0, 120));
  r = await call('export env', 'GET', X, '/api/v1/workspaces/scratch/export', { token: A }); check(/DB_HOST=db2/.test(r.text) && /attachment/.test(r.headers.get('content-disposition') || '') && /envpin-scratch\.env/.test(r.headers.get('content-disposition') || ''), 'export env', (r.headers.get('content-disposition') || '') + ' ' + r.text.slice(0, 120));
  r = await call('export json', 'GET', X, '/api/v1/workspaces/scratch/export?format=json&tag=imp&type=secret', { token: A }); check(/envpin-scratch\.json/.test(r.headers.get('content-disposition') || ''), 'export json', 'filename ' + r.headers.get('content-disposition'));
  r = await call('export json all', 'GET', X, '/api/v1/workspaces/scratch/export?format=json', { token: A });
  // round trip: export document imports back (oneOf ImportDocument)
  r = await call('export bad format', 'GET', X, '/api/v1/workspaces/scratch/export?format=xml', { token: A }); errShape('export bad format', r, 400, 'bad_request');
  r = await call('export 404', 'GET', X, '/api/v1/workspaces/nows/export', { token: A }); errShape('export 404', r, 404, 'not_found');

  // --- Tokens
  r = await call('createToken full', 'POST', '/api/v1/tokens', '/api/v1/tokens', { token: A, body: {} }); const fullTok = J(r).token, fullId = J(r).id;
  check(/^epk_/.test(fullTok || ''), 'createToken', 'token prefix');
  r = await call('createToken runonly', 'POST', '/api/v1/tokens', '/api/v1/tokens', { token: A, body: { user: 'alice', workspaces: ['dev'], run_only: true, ttl: '1h', label: 'qa run' } }); const runTok = J(r).token, runId = J(r).id;
  check(J(r).run_only === true && J(r).expires_at, 'createToken runonly', r.text.slice(0, 200));
  r = await call('createToken readonly', 'POST', '/api/v1/tokens', '/api/v1/tokens', { token: A, body: { user: 'alice', read_only: true, ttl: '0', label: 'ro' } }); const roTok = J(r).token, roId = J(r).id; check(J(r).expires_at === null, 'createToken ttl 0', 'expires_at null expected');
  for (const bad of [{ ttl: 'banana' }, { label: 'l'.repeat(101) }, { workspaces: 'dev' }, { run_only: 'yes' }]) {
    r = await call('createToken invalid', 'POST', '/api/v1/tokens', '/api/v1/tokens', { token: A, body: bad, invalid: true }); errShape('createToken invalid ' + JSON.stringify(bad).slice(0, 30), r, 400, 'bad_request');
  }
  r = await call('createToken 404 user', 'POST', '/api/v1/tokens', '/api/v1/tokens', { token: A, body: { user: 'ghost' } }); errShape('createToken 404', r, 404, 'not_found');
  r = await call('listTokens', 'GET', '/api/v1/tokens', '/api/v1/tokens', { token: A }); check(J(r).tokens.length >= 4 && !/epk_/.test(r.text), 'listTokens', 'plain token leaked or count');
  r = await call('ping runonly', 'GET', '/api/v1/ping', '/api/v1/ping', { token: runTok }); check(J(r).run_only === true && J(r).token_label === 'qa run', 'ping runonly', r.text);
  r = await call('ping readonly', 'GET', '/api/v1/ping', '/api/v1/ping', { token: roTok }); check(J(r).read_only === true, 'ping readonly', r.text);
  r = await call('runonly listItems 403', 'GET', T, base, { token: runTok }); errShape('runonly listItems', r, 403, 'forbidden'); check(!/s3cr3t|v3-secret/.test(r.text), 'runonly', 'no values');
  r = await call('runonly getItem 403', 'GET', T + '/{key}', base + '/DB_PASSWORD', { token: runTok }); errShape('runonly getItem', r, 403, 'forbidden');
  r = await call('runonly env json run', 'POST', E, E, { token: runTok, body: { workspace: 'dev', shell: 'json', purpose: 'run' } }); check(r.status === 200, 'runonly env run', r.status);
  r = await call('runonly env load 403', 'POST', E, E, { token: runTok, body: { workspace: 'dev', shell: 'bash' } }); errShape('runonly env load', r, 403, 'forbidden');
  r = await call('runonly listWorkspaces', 'GET', '/api/v1/workspaces', '/api/v1/workspaces', { token: runTok }); check(J(r).workspaces.every(w => w.access === 'run'), 'runonly access=run', r.text);
  r = await call('readonly putItem 403', 'PUT', T + '/{key}', base + '/RO', { token: roTok, body: { value: 'x' } }); errShape('readonly put', r, 403, 'forbidden');
  r = await call('nonadmin users 403', 'GET', '/api/v1/users', '/api/v1/users', { token: roTok }); errShape('nonadmin users', r, 403, 'forbidden');
  r = await call('nonadmin settings 403', 'GET', '/api/v1/settings', '/api/v1/settings', { token: roTok }); errShape('nonadmin settings', r, 403, 'forbidden');
  r = await call('nonadmin audit 403', 'GET', '/api/v1/audit', '/api/v1/audit', { token: roTok }); errShape('nonadmin audit', r, 403, 'forbidden');
  r = await call('nonadmin server 403', 'GET', '/api/v1/server', '/api/v1/server', { token: roTok }); errShape('nonadmin server', r, 403, 'forbidden');
  r = await call('nonadmin backup 403', 'POST', '/api/v1/backup', '/api/v1/backup', { token: roTok, body: { passphrase: 'abcdefgh1' } }); errShape('nonadmin backup', r, 403, 'forbidden');
  r = await call('readonly listTokens 200 or 403', 'GET', '/api/v1/tokens', '/api/v1/tokens', { token: roTok });
  r = await call('logout with token 403', 'POST', '/api/v1/auth/logout', '/api/v1/auth/logout', { token: A }); errShape('logout token', r, 403, 'forbidden');
  r = await call('session with token 403', 'GET', '/api/v1/auth/session', '/api/v1/auth/session', { token: A }); errShape('session token', r, 403, 'forbidden');
  r = await call('revokeToken', 'DELETE', '/api/v1/tokens/{id}', `/api/v1/tokens/${roId}`, { token: A }); check(r.status === 204, 'revokeToken', r.status);
  r = await call('revoked token 401', 'GET', '/api/v1/ping', '/api/v1/ping', { token: roTok }); errShape('revoked', r, 401, 'unauthorized'); check((r.headers.get('www-authenticate') || '').startsWith('Bearer'), 'revoked', 'WWW-Authenticate');
  r = await call('revokeToken 404', 'DELETE', '/api/v1/tokens/{id}', '/api/v1/tokens/tok_nope', { token: A }); errShape('revokeToken 404', r, 404, 'not_found');

  // --- Settings / server / audit
  r = await call('getSettings', 'GET', '/api/v1/settings', '/api/v1/settings', { token: A });
  r = await call('putSettings', 'PUT', '/api/v1/settings', '/api/v1/settings', { token: A, body: { ui_idle_timeout: '30m', clipboard_clear: '20s' } }); check(J(r).ui_idle_timeout === '30m', 'putSettings', r.text);
  r = await call('putSettings empty', 'PUT', '/api/v1/settings', '/api/v1/settings', { token: A, body: {} }); check(J(r).ui_idle_timeout === '30m', 'putSettings empty keeps', r.text);
  for (const bad of [{ ui_idle_timeout: '30s' }, { ui_idle_timeout: '25h' }, { clipboard_clear: '500ms' }, { clipboard_clear: '11m' }, { ui_idle_timeout: 'zzz' }, { ui_idle_timeout: 5 }]) {
    r = await call('putSettings invalid', 'PUT', '/api/v1/settings', '/api/v1/settings', { token: A, body: bad, invalid: true }); errShape('putSettings invalid ' + JSON.stringify(bad), r, 400, 'bad_request');
  }
  r = await call('getServerInfo', 'GET', '/api/v1/server', '/api/v1/server', { token: A });
  // audit: generate > 1000 audited reads
  const reads = []; for (let i = 0; i < 1010; i++) reads.push(raw('GET', base + '/LOG_LEVEL', { token: A }));
  for (let i = 0; i < reads.length; i += 100) await Promise.all(reads.slice(i, i + 100));
  r = await call('listAudit default', 'GET', '/api/v1/audit', '/api/v1/audit', { token: A }); check(J(r).count === 200 && J(r).events.length === 200, 'audit default limit', `count=${J(r).count} events=${J(r).events.length}`);
  r = await call('listAudit limit', 'GET', '/api/v1/audit', '/api/v1/audit?limit=3&action=read&result=ok&user=admin&workspace=dev&key=LOG_LEVEL', { token: A }); check(J(r).events.length === 3, 'audit limit 3', J(r).events.length);
  r = await call('listAudit 1000', 'GET', '/api/v1/audit', '/api/v1/audit?limit=1000', { token: A }); check(J(r).events.length === 1000, 'audit limit 1000', J(r).events.length);
  r = await call('listAudit 5000', 'GET', '/api/v1/audit', '/api/v1/audit?limit=5000', { token: A }); check(J(r).events.length === 1000, 'audit clamp', J(r).events.length);
  r = await call('listAudit prefix', 'GET', '/api/v1/audit', '/api/v1/audit?action=env.*&since=2000-01-01&until=2999-12-31', { token: A }); check(J(r).events.every(e => e.action.startsWith('env.')) && J(r).count >= 1, 'audit env.*', r.text.slice(0, 150));
  r = await call('listAudit token filter', 'GET', '/api/v1/audit', `/api/v1/audit?token=${runId}`, { token: A });
  for (const q of ['limit=0', 'limit=-1', 'limit=abc', 'result=bogus', 'since=garbage', 'until=2000-01-01&since=2020-01-01']) {
    r = await call('listAudit bad ' + q, 'GET', '/api/v1/audit', '/api/v1/audit?' + q, { token: A }); errShape('audit ' + q, r, 400, 'bad_request');
  }
  r = await call('listAudit never has values', 'GET', '/api/v1/audit', '/api/v1/audit?limit=1000', { token: A }); check(!/v3-secret|v2-secret|Alice-Pass|Bob-Pass|epk_/.test(r.text), 'audit', 'value/token leaked in audit');

  // --- Cookie session
  r = await call('login', 'POST', '/api/v1/auth/login', '/api/v1/auth/login', { body: { username: 'alice', password: 'Alice-Pass-r2-1' } });
  const sc = r.setCookie.find(c => c.startsWith('envpin_session=')); check(sc && /HttpOnly/i.test(sc) && /SameSite=Strict/i.test(sc), 'login cookie', String(sc));
  const cookie = sc ? sc.split(';')[0] : ''; const csrf = J(r).csrf_token;
  r = await call('login bad pw', 'POST', '/api/v1/auth/login', '/api/v1/auth/login', { body: { username: 'alice', password: 'wrongwrong' } }); errShape('login bad', r, 401, 'unauthorized'); check(!r.headers.get('www-authenticate'), 'login 401', 'must not carry WWW-Authenticate');
  r = await call('login not json', 'POST', '/api/v1/auth/login', '/api/v1/auth/login', { body: '{bad', ctype: 'application/json', invalid: true }); errShape('login not json', r, 400, 'bad_request');
  r = await call('login missing password', 'POST', '/api/v1/auth/login', '/api/v1/auth/login', { body: { username: 'alice' }, invalid: true }); info('login missing password', `status ${r.status} (schema requires password; documented 400 = bad body)`);
  r = await call('getSession', 'GET', '/api/v1/auth/session', '/api/v1/auth/session', { cookie }); check(J(r).csrf_token === csrf && J(r).user.name === 'alice', 'getSession', r.text.slice(0, 200));
  r = await call('cookie write no csrf', 'PUT', T + '/{key}', base + '/CK', { cookie, body: { value: 'x' } }); errShape('cookie no csrf', r, 403, 'forbidden');
  r = await call('cookie write csrf', 'PUT', T + '/{key}', base + '/CK', { cookie, csrf, body: { value: 'x' } }); check(r.status === 201, 'cookie put', r.status);
  r = await call('cookie delete', 'DELETE', T + '/{key}', base + '/CK', { cookie, csrf }); check(r.status === 204, 'deleteItem 204', r.status);
  r = await call('deleteItem 404', 'DELETE', T + '/{key}', base + '/CK', { token: A }); errShape('deleteItem 404', r, 404, 'not_found');
  r = await call('logout no csrf', 'POST', '/api/v1/auth/logout', '/api/v1/auth/logout', { cookie }); errShape('logout no csrf', r, 403, 'forbidden');
  r = await call('logout', 'POST', '/api/v1/auth/logout', '/api/v1/auth/logout', { cookie, csrf }); check(r.status === 204 && r.setCookie.some(c => /envpin_session=;|Max-Age=0|Max-Age=-1|expires=/i.test(c)), 'logout', r.status + ' ' + r.setCookie);
  r = await call('session after logout', 'GET', '/api/v1/auth/session', '/api/v1/auth/session', { cookie }); errShape('session after logout', r, 401, 'unauthorized');

  // --- MCP
  const mcp = async (label, body, o = {}) => {
    const rr = await call(label, 'POST', '/mcp', '/mcp', { token: o.token === undefined ? A : o.token, body, headers: o.headers, ctype: o.ctype, skipReqCheck: o.skipReqCheck, invalid: o.invalid });
    return rr;
  };
  r = await mcp('mcp initialize', { jsonrpc: '2.0', id: 1, method: 'initialize', params: { protocolVersion: '2025-03-26', capabilities: {}, clientInfo: { name: 'qa', version: '1' } } }); check(J(r).result, 'mcp initialize', r.text.slice(0, 200));
  r = await mcp('mcp tools/list', { jsonrpc: '2.0', id: 'abc', method: 'tools/list' }); check(J(r).id === 'abc' && J(r).result.tools.length === 5, 'mcp tools/list', r.text.slice(0, 200));
  r = await mcp('mcp ping', { jsonrpc: '2.0', id: 3, method: 'ping' });
  r = await mcp('mcp tools/call', { jsonrpc: '2.0', id: 4, method: 'tools/call', params: { name: 'list_workspaces', arguments: {} } });
  r = await mcp('mcp tools/call unknown', { jsonrpc: '2.0', id: 5, method: 'tools/call', params: { name: 'nope', arguments: {} } }); check(J(r).error, 'mcp unknown tool', r.text.slice(0, 200));
  r = await mcp('mcp unknown method', { jsonrpc: '2.0', id: 6, method: 'bogus' }); check(J(r).error && J(r).error.code === -32601, 'mcp unknown method', r.text.slice(0, 200));
  r = await mcp('mcp notification', { jsonrpc: '2.0', method: 'notifications/initialized' }); check(r.status === 202 && r.buf.length === 0, 'mcp notification 202', r.status);
  r = await mcp('mcp batch', [{ jsonrpc: '2.0', id: 1, method: 'ping' }], { skipReqCheck: true, invalid: true }); check(r.status === 400, 'mcp batch', r.status);
  r = await mcp('mcp parse error', '{bad', { ctype: 'application/json', invalid: true }); check(r.status === 400 && J(r).error.code === -32700, 'mcp parse', r.text.slice(0, 150));
  r = await mcp('mcp invalid request', { id: 1 }, { invalid: true }); check(r.status === 400 && J(r).error.code === -32600, 'mcp invalid req', r.text.slice(0, 150));
  r = await mcp('mcp no token', { jsonrpc: '2.0', id: 1, method: 'ping' }, { token: null }); check(r.status === 401 && J(r).error.code === -32001 && r.headers.get('www-authenticate') === 'Bearer realm="envpin"', 'mcp 401', r.status + r.text.slice(0, 100));
  r = await mcp('mcp bad origin', { jsonrpc: '2.0', id: 1, method: 'ping' }, { headers: { Origin: 'http://evil.example' } }); check(r.status === 403, 'mcp origin 403', r.status);
  r = await mcp('mcp 413', '{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"' + 'a'.repeat(1100000) + '"}}', { ctype: 'application/json', invalid: true }); check(r.status === 413, 'mcp 413', r.status);
  for (const m of ['GET', 'DELETE', 'PUT']) { r = await raw(m, '/mcp', { token: A }); check(r.status === 405 && r.headers.get('allow') === 'POST' && r.json && r.json.jsonrpc === '2.0' && r.json.error, 'mcp ' + m + ' 405', r.status + ' ' + r.headers.get('allow') + ' ' + r.text.slice(0, 100)); const e = validateBody(ops.get('POST /mcp').responses['405'].content['application/json'].schema, r.json); check(!e, 'mcp ' + m + ' 405 schema', e || ''); }

  // --- Backup / restore
  const B = '/api/v1/backup', R = '/api/v1/restore';
  for (const pp of ['short', 'x'.repeat(7), 'x'.repeat(1025), ' leadingspace1', 'trailing1 ', 'ctrl\u0001char12']) {
    r = await call('backup invalid ' + pp.length, 'POST', B, B, { token: A, body: { passphrase: pp }, invalid: true }); errShape('backup invalid passphrase len ' + pp.length, r, 400, 'bad_request');
  }
  r = await call('backup missing', 'POST', B, B, { token: A, body: {}, invalid: true }); errShape('backup missing', r, 400, 'bad_request');
  r = await call('backup 8', 'POST', B, B, { token: A, body: { passphrase: 'x'.repeat(8) } }); check(r.status === 200 && /attachment/.test(r.headers.get('content-disposition') || '') && /envpin-backup-.*\.etb/.test(r.headers.get('content-disposition') || ''), 'backup 8', r.headers.get('content-disposition'));
  r = await call('backup 1024', 'POST', B, B, { token: A, body: { passphrase: 'y'.repeat(1024) } }); check(r.status === 200, 'backup 1024', r.status);
  const bk1024 = r.buf;
  r = await call('createBackup', 'POST', B, B, { token: A, body: { passphrase: 'Backup-Pass-r2' } }); const bk = r.buf;
  check(bk.length > 0 && !bk.toString('latin1').includes('v3-secret-value') && !bk.toString('latin1').includes('DB_PASSWORD'), 'backup file', 'plaintext leaked in backup');
  r = await call('restore wrong pass', 'POST', R, R, { token: A, body: bk, ctype: 'application/octet-stream', headers: { 'X-Backup-Passphrase': 'Wrong-Pass-xx' } }); check(r.status === 400 && r.json && r.json.error, 'restore wrong passphrase', r.status + ' ' + r.text.slice(0, 150));
  r = await call('restore corrupt', 'POST', R, R, { token: A, body: Buffer.from('garbage data not a backup'), ctype: 'application/octet-stream', headers: { 'X-Backup-Passphrase': 'Backup-Pass-r2' } }); errShape('restore corrupt', r, 400, 'bad_request');
  r = await call('restore short pass hdr', 'POST', R, R, { token: A, body: bk, ctype: 'application/octet-stream', headers: { 'X-Backup-Passphrase': 'short' } }); errShape('restore short passphrase', r, 400, 'bad_request');
  r = await call('restore no pass hdr', 'POST', R, R, { token: A, body: bk, ctype: 'application/octet-stream' }); errShape('restore no passphrase', r, 400, 'bad_request');
  r = await call('restore 413', 'POST', R, R, { token: A, body: Buffer.alloc(64 * 1024 * 1024 + 1), ctype: 'application/octet-stream', headers: { 'X-Backup-Passphrase': 'Backup-Pass-r2' } }); errShape('restore 64MiB+1', r, 413, 'too_large');
  // make a change after backup, restore, confirm rolled back
  await raw('PUT', base + '/AFTER_BACKUP', { token: A, body: { value: 'x' } });
  r = await call('restoreBackup', 'POST', R, R, { token: A, body: bk, ctype: 'application/octet-stream', headers: { 'X-Backup-Passphrase': 'Backup-Pass-r2' } }); check(r.status === 204, 'restoreBackup', r.status + ' ' + r.text.slice(0, 150));
  r = await raw('GET', base + '/AFTER_BACKUP', { token: A }); check(r.status === 404, 'restore rolled back', 'AFTER_BACKUP status ' + r.status);
  r = await raw('GET', base + '/DB_PASSWORD', { token: A }); check(r.status === 200, 'restore kept data', r.status);
  r = await call('revoked admin sessions after restore', 'GET', '/api/v1/auth/session', '/api/v1/auth/session', { cookie }); errShape('session cleared', r, 401, 'unauthorized');

  // --- Deletes
  r = await call('deleteWorkspace nonempty 409', 'DELETE', '/api/v1/workspaces/{ws}', '/api/v1/workspaces/scratch', { token: A }); errShape('deleteWorkspace nonempty', r, 409, 'conflict');
  r = await call('deleteWorkspace force=maybe', 'DELETE', '/api/v1/workspaces/{ws}', '/api/v1/workspaces/scratch?force=maybe', { token: A }); errShape('deleteWorkspace force=maybe', r, 400, 'bad_request');
  r = await call('deleteWorkspace default 409/400', 'DELETE', '/api/v1/workspaces/{ws}', '/api/v1/workspaces/default?force=true', { token: A }); check([400, 409].includes(r.status) && r.json && r.json.error, 'delete default', r.status + ' ' + r.text.slice(0, 100));
  r = await call('deleteWorkspace force', 'DELETE', '/api/v1/workspaces/{ws}', '/api/v1/workspaces/scratch?force=true', { token: A }); check(r.status === 204, 'deleteWorkspace force', r.status);
  r = await call('deleteWorkspace 404', 'DELETE', '/api/v1/workspaces/{ws}', '/api/v1/workspaces/scratch', { token: A }); errShape('deleteWorkspace 404', r, 404, 'not_found');
  r = await call('deleteItem', 'DELETE', T + '/{key}', base + '/LOG_LEVEL', { token: A }); check(r.status === 204, 'deleteItem', r.status);
  r = await call('deleteUser last admin', 'DELETE', '/api/v1/users/{id}', '/api/v1/users/admin', { token: A }); errShape('deleteUser self/last admin', r, 409, 'conflict');
  r = await call('deleteUser', 'DELETE', '/api/v1/users/{id}', `/api/v1/users/${bobId}`, { token: A }); check(r.status === 204, 'deleteUser', r.status);
  r = await call('deleteUser 404', 'DELETE', '/api/v1/users/{id}', `/api/v1/users/${bobId}`, { token: A }); errShape('deleteUser 404', r, 404, 'not_found');
  r = await call('revokeGrant 404', 'DELETE', '/api/v1/users/{id}/grants/{ws}', `/api/v1/users/${aliceId}/grants/scratch`, { token: A }); check([404, 200].includes(r.status), 'revokeGrant again', r.status);
  r = await call('revokeToken full', 'DELETE', '/api/v1/tokens/{id}', `/api/v1/tokens/${fullId}`, { token: A }); check(r.status === 204, 'revokeToken', r.status);

  // 405 / 404 shape via documented fallbacks
  r = await raw('PATCH', '/api/v1/ping', { token: A }); errShape('PATCH ping 405', r, 405, 'method_not_allowed'); check(r.headers.get('allow') === 'GET, HEAD' || r.headers.get('allow') === 'GET', '405 Allow', r.headers.get('allow'));
  r = await raw('GET', '/api/v1/nothing', { token: A }); errShape('unknown 404', r, 404, 'not_found');

  // ---------- coverage ----------
  const missing = [];
  for (const k of ops.keys()) { const c = covered.get(k); if (!c || ![...c].some(s => s >= 200 && s < 300)) missing.push(k); }
  console.log(`\nOPERATIONS covered with a validated 2xx: ${ops.size - missing.length}/${ops.size}`);
  if (missing.length) console.log('NOT covered (2xx): ' + missing.join(', '));
  check(missing.length === 0, 'coverage', 'operations without a validated success: ' + missing.join(', '));
  // statuses documented but never observed (informational)
  const unobs = [];
  for (const [k, o] of ops) for (const s of Object.keys(o.responses)) if (!(covered.get(k) || new Set()).has(Number(s))) unobs.push(`${k} ${s}`);
  console.log(`documented (op,status) pairs never observed: ${unobs.length}`);
  fs.writeFileSync(path.join(process.env.QA_OUT || '.', 'qa_t08_r2_unobserved.txt'), unobs.join('\n'));

  await routes();
  console.log(`\nRESULT: ${nChecks} assertions, ${fails.length} failed, ${infos.length} info`);
  fails.forEach(f => console.log('  FAIL ' + f));
  process.exit(fails.length ? 1 : 0);
})().catch(e => { console.log('HARNESS ERROR ' + (e.stack || e)); process.exit(2); });

// ---------- B. route sets ----------
async function routes() {
  console.log('\n--- route enumeration');
  const docSet = new Set(ops.keys());
  // source
  const src = new Set();
  const walk = (d) => fs.readdirSync(d, { withFileTypes: true }).flatMap(e => e.isDirectory() ? walk(path.join(d, e.name)) : [path.join(d, e.name)]);
  for (const f of walk(path.join(REPO, 'internal')).filter(f => f.endsWith('.go') && !f.endsWith('_test.go'))) {
    const t = fs.readFileSync(f, 'utf8');
    for (const m of t.matchAll(/(?:HandleFunc|Handle|h)\(\s*"(GET|POST|PUT|DELETE|PATCH) "\s*\+\s*apiPrefix\s*\+\s*"([^"]+)"/g)) src.add(`${m[1]} /api/v1/${m[2]}`);
    for (const m of t.matchAll(/(?:HandleFunc|Handle|h)\(\s*"(GET|POST|PUT|DELETE|PATCH) (\/api\/v1\/[^"]*)"/g)) src.add(`${m[1]} ${m[2]}`);
    if (/mux\.Handle\("\/mcp"/.test(t)) src.add('POST /mcp');
  }
  const srcOnly = [...src].filter(x => !docSet.has(x)), docOnly = [...docSet].filter(x => !src.has(x));
  console.log(`source routes: ${src.size}, documented ops: ${docSet.size}`);
  check(srcOnly.length === 0, 'routes source vs doc', 'registered in source but undocumented: ' + srcOnly);
  check(docOnly.length === 0, 'routes doc vs source', 'documented but not found in source: ' + docOnly);
  // probe: every documented path x every method, NO credentials (no state is mutated)
  const concrete = (p) => p.replace('{ws}', 'dev').replace('{key}', 'K').replace('{id}', 'x');
  const methods = ['GET', 'POST', 'PUT', 'DELETE', 'PATCH', 'OPTIONS', 'HEAD'];
  const live = new Set(); let headNotes = [];
  for (const [p, item] of Object.entries(doc.paths)) {
    for (const m of methods) {
      const documented = !!item[m.toLowerCase()];
      const r = await raw(m, concrete(p), { body: ['POST', 'PUT', 'PATCH'].includes(m) ? '{}' : undefined, ctype: 'application/json' });
      const is405 = r.status === 405;
      if (!documented) {
        if (m === 'HEAD' && item.get) { if (!is405) headNotes.push(p); continue; } // HEAD rides on GET
        if (p === '/mcp') { check(is405 && r.headers.get('allow') === 'POST', `405 ${m} ${p}`, `status ${r.status} allow ${r.headers.get('allow')}`); continue; }
        if (!check(is405, `undocumented ${m} ${p}`, `expected 405 got ${r.status}`)) continue;
        const j = (() => { try { return JSON.parse(r.text); } catch { return null; } })();
        if (m !== 'HEAD') check(j && j.error && j.error.code === 'method_not_allowed', `405 shape ${m} ${p}`, r.text.slice(0, 100));
        check(r.headers.get('allow'), `405 Allow ${m} ${p}`, 'Allow header missing');
        const allowed = (r.headers.get('allow') || '').split(/,\s*/).filter(x => x && x !== 'HEAD').sort().join(',');
        const want = M.filter(x => item[x]).map(x => x.toUpperCase()).sort().join(',');
        check(allowed === want, `Allow list ${p}`, `got ${allowed} want ${want}`);
      } else {
        if (check(!is405 && r.status !== 404, `documented ${m} ${p}`, `status ${r.status}`)) live.add(`${m} ${p}`);
      }
    }
  }
  check([...live].sort().join('|') === [...docSet].sort().join('|'), 'probed route set == documented set', `probed ${live.size} vs ${docSet.size}`);
  console.log(`probed live routes: ${live.size}/${docSet.size}`);
  if (headNotes.length) info('HEAD', `HEAD is accepted on ${headNotes.length} GET paths (Go ServeMux implicit); not documented (e.g. ${headNotes[0]})`);
  // unknown path under api: 404 json; trailing slash variant
  let r = await raw('GET', '/api/v1/ping/');
  info('trailing slash', `GET /api/v1/ping/ -> ${r.status} ${r.text.slice(0, 80)}`);
  r = await raw('GET', '/api/v1/');
  check(r.status === 404, 'GET /api/v1/ is 404', r.status);
}
