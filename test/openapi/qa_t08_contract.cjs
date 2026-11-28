// QA T08 contract test: drives the REAL server through every documented operation of
// api/openapi.yaml and validates every actual response (status, content type, headers, JSON body)
// against the documented schema. Also checks the document against the router source.
//
// Usage (needs ajv, ajv-formats, yaml resolvable, e.g. NODE_PATH=<dir with node_modules>):
//   node qa_t08_contract.cjs --base http://127.0.0.1:PORT --admin <token> --webpw <pw> --repo <repo root> [--full401]
// --full401 also checks the 401 response of every operation (in batches, waiting out the
// 10-failures-per-minute rate limit), then triggers 429. Without it only a sample runs.
// Secrets are never written to disk by this script.
const fs = require('fs');
const path = require('path');
const Ajv = require('ajv');
const addFormats = require('ajv-formats');
const YAML = require('yaml');

const args = {};
for (let i = 2; i < process.argv.length; i++) {
  const a = process.argv[i];
  if (a.startsWith('--')) { const k = a.slice(2); const nxt = process.argv[i + 1]; if (nxt && !nxt.startsWith('--')) { args[k] = nxt; i++; } else args[k] = true; }
}
const BASE = args.base, ADMIN = args.admin, WEBPW = args.webpw, REPO = args.repo;
const failures = [];
const notes = [];
const observed = new Map(); // "METHOD template status" -> count
let nCalls = 0;
function fail(ctx, msg) { failures.push(`${ctx}: ${msg}`); console.log(`FAIL  ${ctx}: ${msg}`); }
function ok(msg) { console.log(`ok    ${msg}`); }

// ---------- load spec ----------
const specPath = path.join(REPO, 'api', 'openapi.yaml');
const specBytes = fs.readFileSync(specPath);
const doc = YAML.parse(specBytes.toString('utf8'));
const METHODS = ['get', 'put', 'post', 'delete', 'patch', 'options', 'head', 'trace'];
const ops = new Map(); // "METHOD template" -> op
for (const [p, item] of Object.entries(doc.paths)) for (const m of METHODS) if (item[m]) ops.set(`${m.toUpperCase()} ${p}`, Object.assign({ _path: p, _method: m.toUpperCase(), _pathParams: item.parameters || [] }, item[m]));

// ---------- schema machinery ----------
function resolveRef(ref) {
  let cur = doc;
  for (const seg of ref.slice(2).split('/')) cur = cur[seg.replace(/~1/g, '/').replace(/~0/g, '~')];
  return cur;
}
function deref(node) { while (node && node.$ref) node = resolveRef(node.$ref); return node; }
function strictify(node, seen = new Set()) {
  if (Array.isArray(node)) return node.map(n => strictify(n, seen));
  if (!node || typeof node !== 'object') return node;
  if (node.allOf) { // merge object allOf so additionalProperties:false works
    const merged = { type: 'object', properties: {}, required: [] };
    for (const sub of node.allOf) {
      const s = strictifyNoAP(deref(sub));
      Object.assign(merged.properties, s.properties || {});
      merged.required.push(...(s.required || []));
    }
    for (const k of Object.keys(merged.properties)) merged.properties[k] = strictify(merged.properties[k]);
    merged.additionalProperties = false;
    return merged;
  }
  const out = {};
  for (const [k, v] of Object.entries(node)) {
    if (k === 'properties') { out[k] = {}; for (const [pk, pv] of Object.entries(v)) out[k][pk] = strictify(pv); }
    else if (k === 'example' || k === 'examples' || k === 'default' || k === 'enum') out[k] = v;
    else out[k] = strictify(v);
  }
  if (out.type === 'object' && out.properties && out.additionalProperties === undefined) out.additionalProperties = false;
  return out;
}
function strictifyNoAP(node) {
  const n = deref(node);
  if (n.allOf) return strictify(n);
  const out = JSON.parse(JSON.stringify(n));
  if (out.properties) for (const k of Object.keys(out.properties)) out.properties[k] = strictify(out.properties[k]);
  return out;
}
const strictComponents = { schemas: {} };
for (const [name, s] of Object.entries(doc.components.schemas)) strictComponents.schemas[name] = strictify(s);
const ajv = new Ajv({ strict: false, allErrors: true, validateFormats: true });
addFormats(ajv);
ajv.addFormat('binary', true);
const vcache = new Map();
function validatorFor(schemaNode) {
  const key = JSON.stringify(schemaNode);
  if (vcache.has(key)) return vcache.get(key);
  const s = Object.assign({}, strictify(schemaNode), { components: strictComponents });
  const v = ajv.compile(s);
  vcache.set(key, v);
  return v;
}
function validate(schemaNode, data, ctx) {
  const v = validatorFor(schemaNode);
  if (!v(data)) { fail(ctx, 'schema: ' + v.errors.map(e => `${e.instancePath || '/'} ${e.message}${e.params && e.params.additionalProperty ? ' (' + e.params.additionalProperty + ')' : ''}`).join('; ')); return false; }
  return true;
}

// ---------- check: every example in the doc is valid against its schema ----------
function checkExamples() {
  let n = 0;
  const walk = (node, trail) => {
    if (!node || typeof node !== 'object') return;
    if (node.schema && (node.example !== undefined || node.examples)) {
      const exs = node.example !== undefined ? { example: node.example } : Object.fromEntries(Object.entries(node.examples).map(([k, v]) => [k, v.value]));
      for (const [k, val] of Object.entries(exs)) {
        n++;
        // response examples are validated strictly; request ones too
        validate(node.schema, val, `example ${trail}#${k}`);
      }
    }
    for (const [k, v] of Object.entries(node)) if (k !== 'schema') walk(v, trail + '/' + k);
  };
  walk(doc.paths, 'paths'); walk(doc.components.responses, 'components.responses');
  ok(`validated ${n} documented examples against their schemas`);
}

// ---------- HTTP ----------
const SECRET_MARKERS = []; // values that must never show up in errors/audit
async function call(o) {
  // o: {op:'GET /api/v1/x/{id}', params:{}, query:{}, tok, cookie, csrf, body (json), raw (Buffer/string), ctype, headers, expect (status), expectCode, label, noAuth, binary:true}
  const op = ops.get(o.op);
  const ctx = `${o.label || o.op} [want ${o.expect}]`;
  if (!op) { fail(ctx, 'operation not in document'); return null; }
  let p = op._path;
  for (const [k, v] of Object.entries(o.params || {})) p = p.replace(`{${k}}`, encodeURIComponent(v));
  if (/\{/.test(p)) fail(ctx, 'unfilled path param ' + p);
  const qs = [];
  for (const [k, v] of Object.entries(o.query || {})) for (const x of [].concat(v)) qs.push(`${encodeURIComponent(k)}=${encodeURIComponent(x)}`);
  const url = BASE + p + (qs.length ? '?' + qs.join('&') : '');
  const headers = Object.assign({}, o.headers || {});
  if (o.tok) headers['Authorization'] = 'Bearer ' + o.tok;
  if (o.cookie) headers['Cookie'] = o.cookie;
  if (o.csrf) headers['X-CSRF-Token'] = o.csrf;
  let body;
  if (o.body !== undefined) { body = JSON.stringify(o.body); headers['Content-Type'] = 'application/json'; }
  else if (o.raw !== undefined) { body = o.raw; if (o.ctype) headers['Content-Type'] = o.ctype; }
  let res, buf;
  nCalls++;
  try {
    res = await fetch(url, { method: op._method, headers, body, redirect: 'manual' });
    buf = Buffer.from(await res.arrayBuffer());
  } catch (e) { fail(ctx, 'transport error: ' + (e.cause && e.cause.code || e.message)); return null; }
  const status = res.status;
  const key = `${op._method} ${op._path} ${status}`;
  observed.set(key, (observed.get(key) || 0) + 1);
  if (o.expect !== undefined && status !== o.expect) fail(ctx, `got status ${status}: ${buf.toString('utf8').slice(0, 200)}`);
  // documented?
  const rdef = op.responses[String(status)];
  if (!rdef) { fail(ctx, `status ${status} is not documented for ${op._method} ${op._path}`); }
  const ct = (res.headers.get('content-type') || '');
  const r = { status, ct, buf, headers: res.headers, text: buf.toString('utf8') };
  // version + cache headers
  if (!res.headers.get('x-envpin-version')) fail(ctx, 'missing X-Envpin-Version');
  if (!res.headers.get('x-content-type-options')) fail(ctx, 'missing X-Content-Type-Options');
  if (rdef) {
    const rd = deref(rdef);
    const content = rd.content || {};
    if (status === 204 || Object.keys(content).length === 0) {
      if (buf.length) fail(ctx, `status ${status} documents no body but got ${buf.length} bytes`);
    } else {
      const base = ct.split(';')[0].trim();
      const media = Object.keys(content);
      if (!media.includes(base)) fail(ctx, `content-type "${ct}" not among documented ${JSON.stringify(media)}`);
      else {
        const sch = content[base].schema;
        if (base === 'application/json') {
          let j; try { j = JSON.parse(r.text); r.json = j; } catch (e) { fail(ctx, 'body is not JSON'); }
          if (j !== undefined && sch) validate(sch, j, ctx);
        } else if (base === 'application/yaml' || base === 'text/plain') {
          if (sch && sch.type !== 'string') fail(ctx, 'unexpected schema for text');
        }
      }
    }
    for (const [hn, hd] of Object.entries(rd.headers || {})) {
      const d = deref(hd);
      if (!res.headers.has(hn) && !(hn.toLowerCase() === 'set-cookie' && res.headers.getSetCookie().length)) fail(ctx, `documented header ${hn} absent`);
      else if (d && d.schema && d.schema.example !== undefined && hn !== 'Set-Cookie' && res.headers.get(hn) !== String(d.schema.example)) fail(ctx, `header ${hn}=${res.headers.get(hn)} differs from documented example ${d.schema.example}`);
    }
  }
  if (r.status >= 400 && r.json && r.json.error) {
    if (o.expectCode && r.json.error.code !== o.expectCode) fail(ctx, `error code ${r.json.error.code}, want ${o.expectCode}`);
    for (const m of SECRET_MARKERS) if (r.text.includes(m)) fail(ctx, 'error body echoes a submitted value: ' + m);
  }
  if (status === 401 && rdef) {
    const docHas = !!(deref(rdef).headers || {})['WWW-Authenticate'];
    const has = !!res.headers.get('www-authenticate');
    if (has && !docHas) fail(ctx, '401 carries WWW-Authenticate but the document does not state it');
    if (!has && docHas) fail(ctx, '401 lacks WWW-Authenticate although the document states it');
    if (has && res.headers.get('www-authenticate') !== 'Bearer realm="envpin"') fail(ctx, 'WWW-Authenticate value ' + res.headers.get('www-authenticate'));
  }
  // request body must satisfy documented request schema when we think it is valid
  if (o.body !== undefined && o.validReq !== false && op.requestBody) {
    const cj = deref(op.requestBody).content['application/json'];
    if (cj && o.expect && o.expect < 300) validate(cj.schema, o.body, ctx + ' (request)');
  }
  return r;
}
const bigJSON = (field, n = 70000) => '{"' + field + '":"' + 'x'.repeat(n) + '"}';
const sleep = ms => new Promise(r => setTimeout(r, ms));
const X = (op, o) => call(Object.assign({ op }, o));

(async () => {
  // =========== static checks ===========
  checkExamples();

  // error enum vs wire constants
  const wireSrc = fs.readFileSync(path.join(REPO, 'internal', 'wire', 'wire.go'), 'utf8');
  const wireCodes = [...wireSrc.matchAll(/Code\w+\s*=\s*"([a-z_]+)"/g)].map(m => m[1]).sort();
  const docCodes = [...doc.components.schemas.ErrorDetail.properties.code.enum].sort();
  if (JSON.stringify(wireCodes) !== JSON.stringify(docCodes)) fail('error codes', `wire=${wireCodes} doc=${docCodes}`); else ok('error code enum equals internal/wire constants: ' + wireCodes.join(','));
  // codes mapped to statuses in docs responses
  const statusToCode = { 400: 'bad_request', 401: 'unauthorized', 403: 'forbidden', 404: 'not_found', 405: 'method_not_allowed', 409: 'conflict', 413: 'too_large', 429: 'rate_limited', 500: 'internal' };
  for (const [name, r] of Object.entries(doc.components.responses)) {
    const ex = r.content['application/json'].example.error.code;
    const want = { BadRequest: 'bad_request', Unauthorized: 'unauthorized', Forbidden: 'forbidden', NotFound: 'not_found', Conflict: 'conflict', TooLarge: 'too_large', RateLimited: 'rate_limited', Internal: 'internal' }[name];
    if (ex !== want) fail('components.responses.' + name, `example code ${ex}`);
  }
  // each op's response keys map to the matching shared response
  for (const [k, op] of ops) for (const [st, r] of Object.entries(op.responses)) {
    if (r.$ref) { const nm = r.$ref.split('/').pop(); const want = { 400: 'BadRequest', 401: 'Unauthorized', 403: 'Forbidden', 404: 'NotFound', 409: 'Conflict', 413: 'TooLarge', 429: 'RateLimited', 500: 'Internal' }[st]; if (nm !== want) fail(k, `status ${st} -> ${nm}`); }
  }

  // reverse route check: router source <-> document
  const apiDir = path.join(REPO, 'internal', 'api');
  const routeSet = new Set();
  for (const f of fs.readdirSync(apiDir)) {
    if (!f.endsWith('.go') || f.endsWith('_test.go')) continue;
    const src = fs.readFileSync(path.join(apiDir, f), 'utf8');
    for (const m of src.matchAll(/(?:HandleFunc|\bh)\(\s*"(GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS)\s*(\/api\/v1\/[^"]*)"\s*\)?|(?:HandleFunc|\bh)\(\s*"(GET|POST|PUT|DELETE)\s*"\s*\+\s*apiPrefix\s*\+\s*"([^"]*)"/g)) {
      if (m[1]) routeSet.add(`${m[1]} ${m[2]}`); else routeSet.add(`${m[3]} /api/v1/${m[4]}`);
    }
  }
  // /mcp is mounted in internal/app/app.go and accepts POST only (other methods -> documented 405)
  const appSrc = fs.readFileSync(path.join(REPO, 'internal', 'app', 'app.go'), 'utf8');
  if (/mux\.Handle\(\s*"\/mcp"/.test(appSrc)) routeSet.add('POST /mcp'); else fail('route coverage', 'no /mcp mount found in internal/app/app.go');
  const docSet = new Set(ops.keys());
  for (const r of routeSet) if (!docSet.has(r)) fail('route coverage', `served but undocumented: ${r}`);
  for (const d of docSet) if (!routeSet.has(d)) fail('route coverage', `documented but not served (by source): ${d}`);
  ok(`router source has ${routeSet.size} routes, document has ${docSet.size} operations`);
  // path params declared match
  for (const [k, op] of ops) {
    const ph = [...op._path.matchAll(/\{(\w+)\}/g)].map(m => m[1]);
    const declared = [...op._pathParams, ...(op.parameters || [])].map(deref).filter(p => p.in === 'path').map(p => p.name);
    if (JSON.stringify(ph.sort()) !== JSON.stringify(declared.sort())) fail(k, `path params ${ph} vs declared ${declared}`);
  }

  // =========== live: unauthenticated & basic ===========
  const raw = await fetch(BASE + '/api/v1/openapi.yaml');
  const rawBuf = Buffer.from(await raw.arrayBuffer());
  if (!rawBuf.equals(specBytes)) fail('openapi.yaml', 'served bytes differ from api/openapi.yaml'); else ok('GET /api/v1/openapi.yaml serves exactly the file bytes');
  if ((raw.headers.get('content-type') || '') !== 'application/yaml') fail('openapi.yaml', 'content-type ' + raw.headers.get('content-type'));

  await X('GET /api/v1/openapi.yaml', { expect: 200 });
  await X('GET /api/v1/health', { expect: 200 });
  const ver = await X('GET /api/v1/version', { expect: 200 });
  if (ver && ver.json && ver.json.api !== 'v1') fail('version', 'api != v1');
  const sv = doc.paths['/api/v1/version'].get.responses['200'].content['application/json'].example;
  if (ver && ver.json && (ver.json.server !== sv.server || ver.json.min_cli !== sv.min_cli)) notes.push(`version example (${sv.server}/${sv.min_cli}) differs from live (${ver.json.server}/${ver.json.min_cli})`);
  const pg = await X('GET /api/v1/ping', { tok: ADMIN, expect: 200 });
  if (pg && pg.json && pg.json.version && pg.json.version !== doc.info.version) notes.push(`info.version ${doc.info.version} vs server ${pg.json.version}`);
  // HEAD/405 fallbacks
  for (const [m, u, st, cd] of [['GET', '/api/v1/nope', 404, 'not_found'], ['DELETE', '/api/v1/health', 405, 'method_not_allowed'], ['PUT', '/api/v1/workspaces', 405, 'method_not_allowed'], ['POST', '/api/v1/ping', 405, 'method_not_allowed']]) {
    const rr = await fetch(BASE + u, { method: m, headers: { Authorization: 'Bearer ' + ADMIN } });
    const j = await rr.json().catch(() => null);
    if (rr.status !== st) fail(`${m} ${u}`, `status ${rr.status} want ${st}`);
    else if (!j || !validatorFor({ $ref: '#/components/schemas/Error' })(j) || j.error.code !== cd) fail(`${m} ${u}`, 'bad error body ' + JSON.stringify(j));
    else if (st === 405 && !rr.headers.get('allow')) fail(`${m} ${u}`, 'no Allow header');
    else ok(`${m} ${u} -> ${st} ${cd}${st === 405 ? ' Allow=' + rr.headers.get('allow') : ''}`);
  }

  // =========== users / workspaces / grants ===========
  const PW_ALICE = 'Alice-Pass-qa08!';
  SECRET_MARKERS.push(PW_ALICE, 'QA08-VALUE-ONE', 'QA08-VALUE-TWO', 'QA08-VALUE-THREE', 'QA08-PASSPHRASE');
  let r;
  r = await X('POST /api/v1/users', { tok: ADMIN, body: { name: 'alice', password: PW_ALICE }, expect: 201 });
  if (r && r.json && (r.json.role !== 'user' || r.json.has_password !== true || JSON.stringify(r.json.grants) !== '{}')) fail('createUser alice', 'unexpected body ' + r.text);
  await X('POST /api/v1/users', { tok: ADMIN, body: { name: 'bob', role: 'user' }, expect: 201 });
  r = await X('POST /api/v1/users', { tok: ADMIN, body: { name: 'carol', role: 'admin', password: PW_ALICE }, expect: 201 });
  await X('POST /api/v1/users', { tok: ADMIN, body: { name: 'alice' }, expect: 409, expectCode: 'conflict' });
  await X('POST /api/v1/users', { tok: ADMIN, body: { name: 'Bad Name!' }, expect: 400, expectCode: 'bad_request' });
  await X('POST /api/v1/users', { tok: ADMIN, body: { name: 'dave', role: 'root' }, expect: 400, expectCode: 'bad_request' });
  await X('POST /api/v1/users', { tok: ADMIN, raw: '{not json', ctype: 'application/json', expect: 400, expectCode: 'bad_request' });
  await X('POST /api/v1/users', { tok: ADMIN, raw: '{"name":"x","extra":1}', ctype: 'application/json', expect: 400, expectCode: 'bad_request' });
  await X('POST /api/v1/users', { tok: ADMIN, raw: JSON.stringify({ name: 'big', password: 'x'.repeat(70000) }), ctype: 'application/json', expect: 413, expectCode: 'too_large' });
  r = await X('GET /api/v1/users', { tok: ADMIN, expect: 200 });
  if (r && r.json && !r.json.users.find(u => u.name === 'admin')) fail('listUsers', 'no admin user');

  for (const n of ['dev', 'other', 'imp', 'scratch', 'scratch2']) await X('POST /api/v1/workspaces', { tok: ADMIN, body: { name: n }, expect: 201 });
  r = await X('POST /api/v1/workspaces', { tok: ADMIN, body: { name: 'dev' }, expect: 409, expectCode: 'conflict' });
  await X('POST /api/v1/workspaces', { tok: ADMIN, body: { name: 'Bad_Name' }, expect: 400, expectCode: 'bad_request' });
  await X('POST /api/v1/workspaces', { tok: ADMIN, raw: bigJSON('name'), ctype: 'application/json', expect: 413 });

  await X('POST /api/v1/users/{id}/grants', { params: { id: 'alice' }, tok: ADMIN, body: { workspace: 'dev', access: 'read-write' }, expect: 200 });
  await X('POST /api/v1/users/{id}/grants', { params: { id: 'bob' }, tok: ADMIN, body: { workspace: 'dev', access: 'read' }, expect: 200 });
  r = await X('POST /api/v1/users/{id}/grants', { params: { id: 'bob' }, tok: ADMIN, body: { workspace: 'imp', access: 'read' }, expect: 200 });
  await X('POST /api/v1/users/{id}/grants', { params: { id: 'bob' }, tok: ADMIN, body: { workspace: 'dev', access: 'write' }, expect: 400 });
  await X('POST /api/v1/users/{id}/grants', { params: { id: 'bob' }, tok: ADMIN, body: { workspace: 'nope', access: 'read' }, expect: 404 });
  await X('POST /api/v1/users/{id}/grants', { params: { id: 'ghost' }, tok: ADMIN, body: { workspace: 'dev', access: 'read' }, expect: 404 });
  await X('POST /api/v1/users/{id}/grants', { params: { id: 'bob' }, tok: ADMIN, raw: bigJSON('name'), ctype: 'application/json', expect: 413 });
  r = await X('GET /api/v1/users/{id}/grants', { params: { id: 'bob' }, tok: ADMIN, expect: 200 });
  if (r && r.json && r.json.dev !== 'read') fail('listUserGrants', 'bob/dev != read');
  await X('GET /api/v1/users/{id}/grants', { params: { id: 'ghost' }, tok: ADMIN, expect: 404 });
  await X('DELETE /api/v1/users/{id}/grants/{ws}', { params: { id: 'bob', ws: 'imp' }, tok: ADMIN, expect: 200 });
  await X('DELETE /api/v1/users/{id}/grants/{ws}', { params: { id: 'bob', ws: 'imp' }, tok: ADMIN, expect: 404 });
  await X('DELETE /api/v1/users/{id}/grants/{ws}', { params: { id: 'ghost', ws: 'imp' }, tok: ADMIN, expect: 404 });

  // =========== tokens ===========
  const mk = async (body, expect = 201, tok = ADMIN, label) => X('POST /api/v1/tokens', { tok, body, expect, label });
  const tRun = (await mk({ workspaces: ['dev', 'imp'], run_only: true, ttl: '24h', label: 'qa run-only' })).json;
  const tRO = (await mk({ read_only: true, label: 'qa read-only' })).json;
  const tAlice = (await mk({ user: 'alice', label: 'alice rw' })).json;
  const tBob = (await mk({ user: 'bob', ttl: '1h' })).json;
  const tNoExp = (await mk({ ttl: '0', label: 'no expiry' })).json;
  if (!tRun || !tRO || !tAlice || !tBob || !tNoExp) { console.log('cannot continue without tokens'); finish(); return; }
  if (tRun.expires_at === null) fail('createToken run-only', 'no default expiry');
  if (tNoExp.expires_at !== null) fail('createToken ttl 0', 'expires_at should be null');
  if (!/^epk_/.test(tRun.token)) fail('createToken', 'token does not start with epk_');
  if (tRun.run_only !== true || JSON.stringify(tRun.workspaces) !== '["dev","imp"]') fail('createToken', 'flags/workspaces not echoed');
  const ex = doc.paths['/api/v1/tokens'].post.requestBody.content['application/json'].example; // documented request example must work
  await mk(ex, 201, ADMIN, 'createToken (documented request example)');
  await mk({ ttl: 'soon' }, 400);
  await mk({ ttl: '-5h' }, 400);
  await mk({ label: 'x'.repeat(101) }, 400);
  await mk({ workspaces: ['nonexistent'] }, 400);
  await mk({ user: 'ghost' }, 404);
  await mk({ user: 'alice', workspaces: ['dev'], read_only: true }, 201, ADMIN, 'createToken for alice narrowed');
  await mk({ label: 'by narrowed' }, 403, tRO.token);
  await mk({ label: 'by run' }, 403, tRun.token);
  await mk({ user: 'admin' }, 403, tAlice.token); // non-admin for someone else
  await mk({ workspaces: ['other'] }, 403, tAlice.token); // beyond own grants
  r = await mk({ workspaces: ['dev'], label: 'alice own' }, 201, tAlice.token, 'createToken by non-admin for self');
  const aliceOwn = r && r.json;
  await X('POST /api/v1/tokens', { tok: ADMIN, raw: bigJSON('name'), ctype: 'application/json', expect: 413 });

  r = await X('GET /api/v1/tokens', { tok: ADMIN, expect: 200 });
  if (r && r.json) for (const t of r.json.tokens) if ('token' in t || 'hash' in t) fail('listTokens', 'leaks token/hash');
  r = await X('GET /api/v1/tokens', { tok: tAlice.token, expect: 200 });
  if (r && r.json && r.json.tokens.some(t => t.user !== 'alice')) fail('listTokens non-admin', 'sees other users tokens');
  await X('GET /api/v1/tokens', { tok: tRO.token, expect: 403 });
  await X('GET /api/v1/tokens', { tok: tRun.token, expect: 403 });
  // ping flags
  r = await X('GET /api/v1/ping', { tok: tRun.token, expect: 200 });
  if (r && r.json && !(r.json.run_only === true && r.json.token_label === 'qa run-only')) fail('ping run-only', r.text);
  r = await X('GET /api/v1/ping', { tok: tRO.token, expect: 200 });
  if (r && r.json && r.json.read_only !== true) fail('ping read-only', r.text);
  r = await X('GET /api/v1/ping', { tok: tAlice.token, expect: 200 });
  if (r && r.json && r.json.role !== 'user') fail('ping alice', r.text);

  // =========== items ===========
  const A = ADMIN, I = (k, o) => Object.assign({ params: { ws: 'dev', key: k } }, o);
  const V1 = 'QA08-VALUE-ONE', V2 = 'QA08-VALUE-TWO', V3 = 'QA08-VALUE-THREE';
  r = await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('API_KEY', { tok: A, body: { value: V1, tags: ['backend', 'prod'], description: 'qa item' }, expect: 201 }));
  if (r && r.json && (r.json.sensitive !== true || r.json.type !== 'secret' || r.json.version !== 1 || r.json.updated_by !== 'admin')) fail('putItem defaults', r.text);
  r = await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('API_KEY', { tok: A, body: { value: V2, tags: ['backend', 'prod'], description: 'qa item' }, expect: 200 }));
  if (r && r.json && r.json.version !== 2) fail('putItem update', 'version ' + (r.json && r.json.version));
  r = await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('API_KEY', { tok: A, body: { value: V3 + 'xxxxxxxx', tags: ['backend', 'prod'], description: 'qa item' }, query: { mask: 'true' }, expect: 200 }));
  if (r && r.json && !(r.json.masked === true && /^\*{8}$|^QA08\*{8}$/.test(r.json.value))) fail('putItem mask', r.text);
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('LOG_LEVEL', { tok: A, body: { value: 'debug', sensitive: false, tags: ['backend'] }, expect: 201 }));
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('OLD_KEY', { tok: A, body: { value: V1, expires_at: '2020-01-01T00:00:00Z' }, expect: 201 }));
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('FUTURE_KEY', { tok: A, body: { value: V1, expires_at: '2099-01-01T00:00:00Z', tags: ['x'] }, expect: 201 }));
  const note = 'Meeting notes';
  r = await X('PUT /api/v1/workspaces/{ws}/items/{key}', I(note, { tok: A, body: { value: '# Notes\n\nüñí ✓ "quoted" `tick` $HOME\n', type: 'note', sensitive: false }, expect: 201 }));
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('bad key', { tok: A, body: { value: V1 }, expect: 400 }));
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('K1', { tok: A, body: { value: V1, type: 'blob' }, expect: 400 }));
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('K1', { tok: A, body: { value: 'a\u0000b' }, expect: 400 }));
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('K1', { tok: A, body: { value: '' }, expect: 400 }));
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('K1', { tok: A, body: { value: V1, tags: ['Bad Tag'] }, expect: 400 }));
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('K1', { tok: A, body: { value: V1 }, query: { mask: 'maybe' }, expect: 400, validReq: false }));
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('K1', { tok: A, body: { value: V1, description: 'd'.repeat(501) }, expect: 400 }));
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('K1', { tok: A, raw: JSON.stringify({ value: 'v'.repeat(1048577) }), ctype: 'application/json', expect: 400 }));
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('K1', { tok: A, raw: JSON.stringify({ value: 'v'.repeat(9 * 1024 * 1024) }), ctype: 'application/json', expect: 413 }));
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', { params: { ws: 'nope', key: 'K1' }, tok: A, body: { value: V1 }, expect: 404 });
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('K1', { tok: tRO.token, body: { value: V1 }, expect: 403 }));
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('K1', { tok: tRun.token, body: { value: V1 }, expect: 403 }));
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('K1', { tok: tBob.token, body: { value: V1 }, expect: 403 }));
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', { params: { ws: 'other', key: 'K1' }, tok: tAlice.token, body: { value: V1 }, expect: 404 });
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('ALICE_KEY', { tok: tAlice.token, body: { value: V1 }, expect: 201 }));

  r = await X('GET /api/v1/workspaces/{ws}/items', { params: { ws: 'dev' }, tok: A, expect: 200 });
  if (r && r.json) {
    if (r.json.count !== r.json.items.length) fail('listItems', 'count != items.length');
    const ok_ = r.json.items.find(i => i.key === 'OLD_KEY'); if (!ok_ || ok_.expired !== true) fail('listItems', 'expired flag missing on OLD_KEY');
    const n = r.json.items.find(i => i.key === note); if (!n || n.value.indexOf('"quoted" `tick` $HOME') < 0) fail('listItems', 'note value not round-tripped');
    const ak = r.json.items.find(i => i.key === 'API_KEY'); if (!ak || ak.value !== V3 + 'xxxxxxxx') fail('listItems', 'API_KEY value wrong (put mask=true must not change stored value)');
    if (!ak || ak.version !== 3) fail('listItems', 'API_KEY version ' + (ak && ak.version));
  }
  r = await X('GET /api/v1/workspaces/{ws}/items', { params: { ws: 'dev' }, tok: A, query: { mask: 'true' }, expect: 200 });
  if (r && r.json) { const ak = r.json.items.find(i => i.key === 'API_KEY'); const ll = r.json.items.find(i => i.key === 'LOG_LEVEL'); if (!ak || ak.value !== 'QA08********' || ak.masked !== true) fail('listItems mask', 'API_KEY ' + (ak && ak.value)); if (!ll || ll.value !== 'debug' || ll.masked) fail('listItems mask', 'non-sensitive masked'); }
  r = await X('GET /api/v1/workspaces/{ws}/items', { params: { ws: 'dev' }, tok: A, query: { tag: ['backend', 'prod'] }, expect: 200 });
  if (r && r.json && !(r.json.count === 1 && r.json.items[0].key === 'API_KEY')) fail('listItems tag AND', r.text.slice(0, 200));
  r = await X('GET /api/v1/workspaces/{ws}/items', { params: { ws: 'dev' }, tok: A, query: { tag: 'backend' }, expect: 200 });
  if (r && r.json && r.json.count !== 2) fail('listItems tag single', 'count ' + r.json.count);
  r = await X('GET /api/v1/workspaces/{ws}/items', { params: { ws: 'dev' }, tok: A, query: { type: 'note' }, expect: 200 });
  if (r && r.json && !(r.json.count === 1 && r.json.items[0].type === 'note')) fail('listItems type', r.text.slice(0, 200));
  r = await X('GET /api/v1/workspaces/{ws}/items', { params: { ws: 'dev' }, tok: A, query: { search: 'qa item' }, expect: 200 });
  if (r && r.json && r.json.count !== 1) fail('listItems search description', 'count ' + r.json.count);
  r = await X('GET /api/v1/workspaces/{ws}/items', { params: { ws: 'dev' }, tok: A, query: { search: V3 }, expect: 200 });
  if (r && r.json && r.json.count !== 0) fail('listItems search value', 'search matched a value');
  await X('GET /api/v1/workspaces/{ws}/items', { params: { ws: 'dev' }, tok: A, query: { type: 'blob' }, expect: 400 });
  await X('GET /api/v1/workspaces/{ws}/items', { params: { ws: 'dev' }, tok: A, query: { mask: 'x' }, expect: 400 });
  await X('GET /api/v1/workspaces/{ws}/items', { params: { ws: 'dev' }, tok: tRun.token, expect: 403, expectCode: 'forbidden' });
  await X('GET /api/v1/workspaces/{ws}/items', { params: { ws: 'nope' }, tok: A, expect: 404 });
  await X('GET /api/v1/workspaces/{ws}/items', { params: { ws: 'other' }, tok: tAlice.token, expect: 404 });
  await X('GET /api/v1/workspaces/{ws}/items', { params: { ws: 'dev' }, tok: tRO.token, expect: 200 });
  await X('GET /api/v1/workspaces/{ws}/items', { params: { ws: 'dev' }, tok: tBob.token, expect: 200 });

  r = await X('GET /api/v1/workspaces/{ws}/items/{key}', I('API_KEY', { tok: A, expect: 200 }));
  if (r && r.json && r.json.value !== V3 + 'xxxxxxxx') fail('getItem', 'wrong value');
  r = await X('GET /api/v1/workspaces/{ws}/items/{key}', I('API_KEY', { tok: A, query: { mask: 'true' }, expect: 200 }));
  r = await X('GET /api/v1/workspaces/{ws}/items/{key}', I('API_KEY', { tok: A, query: { reveal: 'true' }, expect: 200 }));
  await X('GET /api/v1/workspaces/{ws}/items/{key}', I('API_KEY', { tok: A, query: { reveal: 'true', mask: 'true' }, expect: 400 }));
  await X('GET /api/v1/workspaces/{ws}/items/{key}', I('API_KEY', { tok: A, query: { reveal: 'perhaps' }, expect: 400 }));
  r = await X('GET /api/v1/workspaces/{ws}/items/{key}', I(note, { tok: A, expect: 200 }));
  if (r && r.json && r.json.key !== note) fail('getItem note', 'key ' + r.json.key);
  await X('GET /api/v1/workspaces/{ws}/items/{key}', I('NOPE', { tok: A, expect: 404 }));
  await X('GET /api/v1/workspaces/{ws}/items/{key}', { params: { ws: 'nope', key: 'X' }, tok: A, expect: 404 });
  await X('GET /api/v1/workspaces/{ws}/items/{key}', I('API_KEY', { tok: tRun.token, expect: 403 }));
  await X('GET /api/v1/workspaces/{ws}/items/{key}', I('API_KEY', { tok: tRun.token, query: { reveal: 'true' }, expect: 403 }));
  await X('GET /api/v1/workspaces/{ws}/items/{key}', I('API_KEY', { tok: tRO.token, expect: 200 }));
  await X('GET /api/v1/workspaces/{ws}/items/{key}', I('API_KEY', { tok: tBob.token, expect: 200 }));

  r = await X('GET /api/v1/workspaces/{ws}/items/{key}/versions', I('API_KEY', { tok: A, expect: 200 }));
  if (r && r.json && !(r.json.versions.length === 3 && r.json.versions[0].version === 3 && r.json.key === 'API_KEY')) fail('versions', 'order/len ' + r.text.slice(0, 300));
  r = await X('GET /api/v1/workspaces/{ws}/items/{key}/versions', I('API_KEY', { tok: A, query: { mask: 'true' }, expect: 200 }));
  if (r && r.json && r.json.versions.some(v => v.value.includes('QA08-VALUE-ONE'))) fail('versions mask', 'value visible');
  await X('GET /api/v1/workspaces/{ws}/items/{key}/versions', I('API_KEY', { tok: A, query: { mask: 'zzz' }, expect: 400 }));
  await X('GET /api/v1/workspaces/{ws}/items/{key}/versions', I('NOPE', { tok: A, expect: 404 }));
  await X('GET /api/v1/workspaces/{ws}/items/{key}/versions', I('API_KEY', { tok: tRun.token, expect: 403 }));

  r = await X('POST /api/v1/workspaces/{ws}/items/{key}/rollback', I('API_KEY', { tok: A, body: { version: 1 }, expect: 200 }));
  if (r && r.json && !(r.json.version === 4 && r.json.value === V1)) fail('rollback', r.text.slice(0, 200));
  await X('POST /api/v1/workspaces/{ws}/items/{key}/rollback', I('API_KEY', { tok: A, body: { version: 2 }, query: { mask: 'true' }, expect: 200 }));
  await X('POST /api/v1/workspaces/{ws}/items/{key}/rollback', I('API_KEY', { tok: A, body: { version: 0 }, expect: 400, validReq: false }));
  await X('POST /api/v1/workspaces/{ws}/items/{key}/rollback', I('API_KEY', { tok: A, body: { version: 99 }, expect: 404 }));
  await X('POST /api/v1/workspaces/{ws}/items/{key}/rollback', I('NOPE', { tok: A, body: { version: 1 }, expect: 404 }));
  await X('POST /api/v1/workspaces/{ws}/items/{key}/rollback', I('API_KEY', { tok: tRO.token, body: { version: 1 }, expect: 403 }));
  await X('POST /api/v1/workspaces/{ws}/items/{key}/rollback', I('API_KEY', { tok: tRun.token, body: { version: 1 }, expect: 403 }));
  await X('POST /api/v1/workspaces/{ws}/items/{key}/rollback', I('API_KEY', { tok: A, raw: bigJSON('name'), ctype: 'application/json', expect: 413 }));

  // =========== env ===========
  const envReq = (b, tok, expect, label) => X('POST /api/v1/env', { tok, body: b, expect, label });
  r = await envReq({ workspace: 'dev', shell: 'bash', tags: ['prod'] }, A, 200, 'env bash');
  if (r && r.json && !(r.json.count === 1 && r.json.keys[0] === 'API_KEY' && /^export API_KEY=/.test(r.json.script))) fail('env bash', r.text.slice(0, 200));
  for (const sh of ['zsh', 'powershell']) { r = await envReq({ workspace: 'dev', shell: sh }, A, 200, 'env ' + sh); if (r && r.json && !r.json.script) fail('env ' + sh, 'empty script'); }
  r = await envReq({ workspace: 'dev', shell: 'json' }, A, 200, 'env json');
  if (r && r.json) {
    if (!r.json.vars || r.json.vars.length !== r.json.count || 'script' in r.json) fail('env json', 'vars/script shape ' + r.text.slice(0, 200));
    if (!(r.json.skipped || []).includes('OLD_KEY')) fail('env json', 'expired key not in skipped');
    if (r.json.keys.includes(note)) fail('env json', 'note exported');
  }
  r = await envReq({ workspace: 'dev', shell: 'json', purpose: 'run' }, tRun.token, 200, 'env run-only run json');
  if (r && r.json && !(r.json.vars && r.json.count >= 1)) fail('env run', r.text.slice(0, 200));
  r = await envReq({ shell: 'json', purpose: 'run' }, A, 200, 'env default workspace');
  if (r && r.json && r.json.workspace !== 'default') fail('env default ws', r.text);
  await envReq({ workspace: 'dev', shell: 'bash', purpose: 'run' }, tRun.token, 403, 'env run-only bash');
  await envReq({ workspace: 'dev', shell: 'json' }, tRun.token, 403, 'env run-only load');
  await envReq({ workspace: 'dev', shell: 'json', purpose: 'load' }, tRun.token, 403, 'env run-only load json');
  await envReq({ workspace: 'other', shell: 'json', purpose: 'run' }, tRun.token, 404, 'env run-only ws out of scope');
  await envReq({ workspace: 'dev', shell: 'json', purpose: 'run' }, tRO.token, 200, 'env read-only run');
  await envReq({ workspace: 'dev', shell: 'fish' }, A, 400, 'env bad shell');
  await envReq({ workspace: 'dev', shell: 'bash', purpose: 'sing' }, A, 400, 'env bad purpose');
  await envReq({ workspace: 'nope', shell: 'bash' }, A, 404, 'env missing ws');
  await envReq({ workspace: 'other', shell: 'bash' }, tAlice.token, 404, 'env alice invisible ws');
  await X('POST /api/v1/env', { tok: A, raw: JSON.stringify({ workspace: 'dev', shell: 'bash', tags: ['a'.repeat(70000)] }), ctype: 'application/json', expect: 413 });

  // =========== import / export ===========
  const imp = (o) => X('POST /api/v1/workspaces/{ws}/import', Object.assign({ params: { ws: 'imp' } }, o));
  r = await imp({ tok: A, raw: 'DB_HOST=db.internal\nDB_PASSWORD="QA08-VALUE-ONE"\nEMPTY=\n', ctype: 'text/plain', expect: 200, label: 'import .env' });
  if (r && r.json && !(JSON.stringify(r.json.imported) === '["DB_HOST","DB_PASSWORD"]' && r.json.warnings && r.json.warnings.length === 1 && !('unchanged' in r.json))) fail('import .env', r.text);
  r = await imp({ tok: A, raw: 'DB_HOST=db.internal\n', ctype: 'text/plain', expect: 200, label: 'import again (skipped)' });
  if (r && r.json && JSON.stringify(r.json.skipped) !== '["DB_HOST"]') fail('import skipped', r.text);
  r = await imp({ tok: A, raw: 'DB_HOST=db.internal\n', ctype: 'text/plain', query: { overwrite: 'true' }, expect: 200, label: 'import overwrite same (unchanged)' });
  if (r && r.json && JSON.stringify(r.json.unchanged) !== '["DB_HOST"]') fail('import unchanged', r.text);
  r = await imp({ tok: A, body: { DB_HOST: 'db2.internal' }, query: { overwrite: 'true', tag: ['imported', 'qa'] }, expect: 200, label: 'import flat json overwrite+tags' });
  if (r && r.json && JSON.stringify(r.json.updated) !== '["DB_HOST"]') fail('import updated', r.text);
  r = await imp({ tok: A, body: [{ key: 'NOTE_ONE', value: '# hi', type: 'note', sensitive: false, tags: ['n'] }, { key: 'LOG_LEVEL', value: 'info', sensitive: false }], expect: 200, label: 'import item list' });
  r = await imp({ tok: A, body: [{ key: 'NOTE_ONE', value: 'x' }], query: { overwrite: 'true' }, expect: 200, label: 'import type conflict' });
  if (r && r.json && !((r.json.skipped||[]).includes('NOTE_ONE') && r.json.warnings && r.json.warnings.length)) fail('import type conflict', r.text);
  const ex1 = await X('GET /api/v1/workspaces/{ws}/export', { params: { ws: 'imp' }, tok: A, query: { format: 'json' }, expect: 200, label: 'export json' });
  if (ex1 && ex1.json) {
    r = await X('POST /api/v1/workspaces/{ws}/import', { params: { ws: 'scratch' }, tok: A, raw: ex1.text, ctype: 'application/json', expect: 200, label: 'import export-document' });
    if (r && r.json && r.json.imported.length !== ex1.json.count) fail('import document', 'count mismatch ' + r.text);
    r = await X('POST /api/v1/workspaces/{ws}/import', { params: { ws: 'scratch2' }, tok: A, raw: ex1.text, ctype: 'application/json', query: { format: 'json' }, expect: 200, label: 'import export-document explicit format' });
  }
  await imp({ tok: A, raw: 'GOOD=1\n1BAD=2\n', ctype: 'text/plain', expect: 400, label: 'import invalid key' });
  r = await imp({ tok: A, body: [{ key: 'MASKED', value: 'QA0********', masked: true }], expect: 400, label: 'import masked' });
  await imp({ tok: A, body: { A: 1 }, expect: 400, label: 'import flat non-string' });
  await imp({ tok: A, raw: '{broken', ctype: 'application/json', expect: 400, label: 'import broken json' });
  await imp({ tok: A, raw: 'A=b', ctype: 'text/plain', query: { format: 'xml' }, expect: 400, label: 'import bad format' });
  await imp({ tok: A, raw: 'A=b', ctype: 'text/plain', query: { overwrite: 'maybe' }, expect: 400, label: 'import bad overwrite' });
  await imp({ tok: A, raw: 'A=b', ctype: 'text/plain', query: { tag: 'Bad Tag' }, expect: 400, label: 'import bad tag' });
  await imp({ tok: A, raw: '', ctype: 'text/plain', expect: 400, label: 'import empty body' });
  // UTF-16 LE with BOM
  const u16 = Buffer.concat([Buffer.from([0xff, 0xfe]), Buffer.from('UTF16_KEY=v\u00e9lue\r\n', 'utf16le')]);
  r = await imp({ tok: A, raw: u16, ctype: 'text/plain', expect: 200, label: 'import UTF-16 LE' });
  await imp({ tok: A, raw: Buffer.alloc(17 * 1024 * 1024, 'A'), ctype: 'text/plain', expect: 413, label: 'import 17MiB' });
  await X('POST /api/v1/workspaces/{ws}/import', { params: { ws: 'nope' }, tok: A, raw: 'A=b', ctype: 'text/plain', expect: 404 });
  await imp({ tok: tRO.token, raw: 'A=b', ctype: 'text/plain', expect: 403, label: 'import read-only token' });
  await imp({ tok: tRun.token, raw: 'A=b', ctype: 'text/plain', expect: 403, label: 'import run-only token' });
  await X('POST /api/v1/workspaces/{ws}/import', { params: { ws: 'dev' }, tok: tBob.token, raw: 'A=b', ctype: 'text/plain', expect: 403, label: 'import read grant' });

  const exp = (q, tok = A, expect = 200, label) => X('GET /api/v1/workspaces/{ws}/export', { params: { ws: 'imp' }, tok, query: q, expect, label });
  r = await exp({}, A, 200, 'export default env');
  if (r) { if (!/^text\/plain; charset=utf-8$/.test(r.ct)) fail('export env', 'ct ' + r.ct); if (r.headers.get('content-disposition') !== 'attachment; filename="envpin-imp.env"') fail('export env', 'CD ' + r.headers.get('content-disposition')); if (!/note\(s\) not exported/.test(r.text)) fail('export env', 'no note warning comment'); if (!/DB_PASSWORD=QA08-VALUE-ONE/.test(r.text)) fail('export env', 'missing value'); }
  r = await exp({ format: 'json' }, A, 200, 'export json');
  if (r) { if (r.headers.get('content-disposition') !== 'attachment; filename="envpin-imp.json"') fail('export json', 'CD ' + r.headers.get('content-disposition')); }
  await exp({ format: 'json', type: 'note' }, A, 200, 'export json notes');
  await exp({ format: 'env', tag: ['imported', 'qa'] }, A, 200, 'export tags');
  await exp({ format: 'yaml' }, A, 400, 'export bad format');
  await exp({ type: 'blob' }, A, 400, 'export bad type');
  await exp({}, tRun.token, 403, 'export run-only');
  await exp({}, tRO.token, 200, 'export read-only');
  await X('GET /api/v1/workspaces/{ws}/export', { params: { ws: 'nope' }, tok: A, expect: 404 });
  await X('GET /api/v1/workspaces/{ws}/export', { params: { ws: 'other' }, tok: tAlice.token, expect: 404 });

  // =========== delete items ===========
  await X('DELETE /api/v1/workspaces/{ws}/items/{key}', I('ALICE_KEY', { tok: tBob.token, expect: 403 }));
  await X('DELETE /api/v1/workspaces/{ws}/items/{key}', I('ALICE_KEY', { tok: tRO.token, expect: 403 }));
  await X('DELETE /api/v1/workspaces/{ws}/items/{key}', I('ALICE_KEY', { tok: tRun.token, expect: 403 }));
  await X('DELETE /api/v1/workspaces/{ws}/items/{key}', I('ALICE_KEY', { tok: tAlice.token, expect: 204 }));
  await X('DELETE /api/v1/workspaces/{ws}/items/{key}', I('ALICE_KEY', { tok: A, expect: 404 }));
  await X('DELETE /api/v1/workspaces/{ws}/items/{key}', { params: { ws: 'nope', key: 'K' }, tok: A, expect: 404 });
  await X('DELETE /api/v1/workspaces/{ws}/items/{key}', I(note, { tok: A, expect: 204, label: 'delete note with space' }));

  // =========== settings / server ===========
  r = await X('GET /api/v1/settings', { tok: A, expect: 200 });
  const s0 = r && r.json;
  r = await X('PUT /api/v1/settings', { tok: A, body: { ui_idle_timeout: '30m', clipboard_clear: '45s' }, expect: 200 });
  if (r && r.json && !(r.json.ui_idle_timeout === '30m' && r.json.clipboard_clear === '45s')) fail('putSettings', r.text);
  r = await X('PUT /api/v1/settings', { tok: A, body: {}, expect: 200, label: 'putSettings empty keeps' });
  if (r && r.json && !(r.json.ui_idle_timeout === '30m')) fail('putSettings empty', r.text);
  await X('PUT /api/v1/settings', { tok: A, body: { ui_idle_timeout: '10s' }, expect: 400 });
  await X('PUT /api/v1/settings', { tok: A, body: { ui_idle_timeout: '25h' }, expect: 400 });
  await X('PUT /api/v1/settings', { tok: A, body: { clipboard_clear: '11m' }, expect: 400 });
  await X('PUT /api/v1/settings', { tok: A, body: { clipboard_clear: 'abc' }, expect: 400 });
  await X('PUT /api/v1/settings', { tok: A, body: { bogus: 1 }, expect: 400, validReq: false });
  await X('PUT /api/v1/settings', { tok: A, raw: bigJSON('name'), ctype: 'application/json', expect: 413 });
  await X('PUT /api/v1/settings', { tok: tAlice.token, body: { ui_idle_timeout: '30m' }, expect: 403 });
  await X('PUT /api/v1/settings', { tok: tRO.token, body: { ui_idle_timeout: '30m' }, expect: 403 });
  if (s0) await X('PUT /api/v1/settings', { tok: A, body: s0, expect: 200, label: 'restore settings' });
  await X('GET /api/v1/settings', { tok: tAlice.token, expect: 403 });
  await X('GET /api/v1/settings', { tok: tRun.token, expect: 403 });
  r = await X('GET /api/v1/server', { tok: A, expect: 200 });
  if (r && r.json && r.json.address !== new URL(BASE).host) notes.push(`server.address ${r.json.address} vs ${new URL(BASE).host}`);
  await X('GET /api/v1/server', { tok: tAlice.token, expect: 403 });
  await X('GET /api/v1/server', { tok: tRO.token, expect: 403 });

  // =========== workspaces list ===========
  r = await X('GET /api/v1/workspaces', { tok: A, expect: 200 });
  if (r && r.json && !r.json.workspaces.every(w => w.access === 'read-write')) fail('listWorkspaces admin', 'access ' + r.text.slice(0, 300));
  r = await X('GET /api/v1/workspaces', { tok: tRun.token, expect: 200 });
  if (r && r.json && !(r.json.workspaces.length === 2 && r.json.workspaces.every(w => w.access === 'run'))) fail('listWorkspaces run-only', r.text.slice(0, 300));
  r = await X('GET /api/v1/workspaces', { tok: tRO.token, expect: 200 });
  if (r && r.json && !r.json.workspaces.every(w => w.access === 'read')) fail('listWorkspaces read-only', r.text.slice(0, 300));
  r = await X('GET /api/v1/workspaces', { tok: tAlice.token, expect: 200 });
  if (r && r.json && !(r.json.workspaces.length === 1 && r.json.workspaces[0].name === 'dev' && r.json.workspaces[0].access === 'read-write')) fail('listWorkspaces alice', r.text.slice(0, 300));

  // =========== audit (before cookie/backup so the log has content) ===========
  r = await X('GET /api/v1/audit', { tok: A, expect: 200 });
  const aud = r && r.json;
  if (aud) {
    if (aud.count !== aud.events.length) fail('audit', 'count != events.length');
    for (let i = 1; i < aud.events.length; i++) if (aud.events[i - 1].time < aud.events[i].time) { fail('audit', 'not newest-first'); break; }
    const txt = r.text;
    for (const m of [V1, V2, V3, PW_ALICE, tRun.token, tAlice.token, tBob.token, ADMIN, 'xxxxxxxx']) if (txt.includes(m)) fail('audit', 'leaks sensitive text: ' + m.slice(0, 6) + '...');
    const acts = new Set(aud.events.map(e => e.action));
    for (const a of ['write', 'read', 'reveal', 'history', 'rollback', 'env.load', 'env.run', 'import', 'export', 'user.create', 'token.create', 'workspace.create', 'grant']) if (!acts.has(a)) notes.push(`audit: action ${a} not seen`);
    if (!aud.events.some(e => e.result === 'denied')) notes.push('audit: no denied event seen');
  }
  r = await X('GET /api/v1/audit', { tok: A, query: { limit: 3 }, expect: 200 });
  if (r && r.json && r.json.events.length !== 3) fail('audit limit', 'len ' + r.json.events.length);
  r = await X('GET /api/v1/audit', { tok: A, query: { limit: 5000 }, expect: 200, label: 'audit limit 5000 clamp' });
  if (r && r.json && r.json.events.length > 1000) fail('audit clamp', 'more than 1000');
  r = await X('GET /api/v1/audit', { tok: A, query: { action: 'env.*' }, expect: 200 });
  if (r && r.json && !(r.json.events.length && r.json.events.every(e => e.action.startsWith('env.')))) fail('audit action prefix', 'events ' + (r.json && r.json.events.length));
  r = await X('GET /api/v1/audit', { tok: A, query: { action: 'reveal', result: 'denied' }, expect: 200 });
  if (r && r.json && !r.json.events.every(e => e.action === 'reveal' && e.result === 'denied')) fail('audit filters', 'mismatch');
  r = await X('GET /api/v1/audit', { tok: A, query: { user: 'alice', workspace: 'dev', key: 'ALICE_KEY' }, expect: 200 });
  if (r && r.json && !r.json.events.every(e => e.user === 'alice' && e.workspace === 'dev' && e.key === 'ALICE_KEY')) fail('audit user/ws/key filters', 'mismatch');
  r = await X('GET /api/v1/audit', { tok: A, query: { token: tRun.id }, expect: 200 });
  if (r && r.json && !(r.json.events.length && r.json.events.every(e => e.token_id === tRun.id))) fail('audit token filter', 'by id');
  r = await X('GET /api/v1/audit', { tok: A, query: { token: 'qa run-only' }, expect: 200 });
  if (r && r.json && !(r.json.events.length && r.json.events.every(e => e.token_label === 'qa run-only'))) fail('audit token filter', 'by label');
  const today = new Date().toISOString().slice(0, 10);
  r = await X('GET /api/v1/audit', { tok: A, query: { since: today, until: today }, expect: 200, label: 'audit bare dates' });
  if (r && r.json && !r.json.events.length) fail('audit until bare date', 'whole day should be included');
  await X('GET /api/v1/audit', { tok: A, query: { since: new Date(Date.now() - 3600e3).toISOString(), until: new Date().toISOString() }, expect: 200, label: 'audit rfc3339' });
  await X('GET /api/v1/audit', { tok: A, query: { since: '2099-01-01' }, expect: 200, label: 'audit future since' });
  await X('GET /api/v1/audit', { tok: A, query: { since: '2026-02-01', until: '2026-01-01' }, expect: 400 });
  await X('GET /api/v1/audit', { tok: A, query: { since: 'yesterday' }, expect: 400 });
  await X('GET /api/v1/audit', { tok: A, query: { limit: 0 }, expect: 400 });
  await X('GET /api/v1/audit', { tok: A, query: { limit: 'many' }, expect: 400 });
  await X('GET /api/v1/audit', { tok: A, query: { result: 'maybe' }, expect: 400 });
  await X('GET /api/v1/audit', { tok: A, query: { action: 'a*b' }, expect: 400 });
  await X('GET /api/v1/audit', { tok: tAlice.token, expect: 403 });
  await X('GET /api/v1/audit', { tok: tRun.token, expect: 403 });
  await X('GET /api/v1/audit', { tok: tRO.token, expect: 403 });

  // =========== auth: login / session / logout / cookie+CSRF ===========
  const login = (u, p, expect, label) => X('POST /api/v1/auth/login', { body: { username: u, password: p }, expect, label });
  r = await login('alice', PW_ALICE, 200, 'login alice');
  let cookie, csrf;
  if (r && r.json) {
    const sc = r.headers.getSetCookie()[0] || '';
    cookie = sc.split(';')[0]; csrf = r.json.csrf_token;
    if (!/HttpOnly/i.test(sc) || !/SameSite=Strict/i.test(sc) || !/^envpin_session=/.test(sc)) fail('login cookie', sc.replace(/=[^;]+/, '=<redacted>'));
    if (r.json.user.name !== 'alice' || 'password_hash' in r.json.user) fail('login body', 'user');
  }
  r = await X('GET /api/v1/auth/session', { cookie, expect: 200 });
  await X('GET /api/v1/auth/session', { tok: tAlice.token, expect: 403, label: 'session via token' });
  await X('POST /api/v1/auth/logout', { tok: tAlice.token, expect: 403, label: 'logout via token' });
  await X('POST /api/v1/auth/logout', { cookie, expect: 403, label: 'logout cookie without CSRF' });
  await X('POST /api/v1/workspaces', { cookie, csrf: 'wrong', body: { name: 'zzz' }, expect: 403, label: 'cookie wrong CSRF' });
  await X('POST /api/v1/workspaces', { cookie, csrf, body: { name: 'zzz' }, expect: 403, label: 'cookie+CSRF non-admin' });
  await X('GET /api/v1/workspaces', { cookie, expect: 200, label: 'GET with cookie, no CSRF needed' });
  r = await X('POST /api/v1/auth/logout', { cookie, csrf, expect: 204 });
  if (r && !/envpin_session=/.test(r.headers.getSetCookie().join(';'))) fail('logout', 'no clearing Set-Cookie');
  await X('GET /api/v1/auth/session', { cookie, expect: 401, label: 'session after logout (401 counts toward rate limit)' });
  await login('alice', 'x'.repeat(70000), 413, 'login 413').catch(() => 0);
  await X('POST /api/v1/auth/login', { raw: '{bad', ctype: 'application/json', expect: 400, label: 'login malformed' });
  await X('POST /api/v1/auth/login', { raw: '{"username":"a"}', ctype: 'application/json', expect: 401, label: 'login missing password -> 401? (counts)' });
  // admin web session: full cookie+CSRF round trip on an admin-only mutation
  r = await login('admin', WEBPW, 200, 'login admin');
  if (r && r.json) {
    const c2 = r.headers.getSetCookie()[0].split(';')[0], cs2 = r.json.csrf_token;
    await X('POST /api/v1/workspaces', { cookie: c2, csrf: cs2, body: { name: 'viacookie' }, expect: 201, label: 'admin cookie+CSRF create ws' });
    await X('POST /api/v1/workspaces', { cookie: c2, body: { name: 'nocsrf' }, expect: 403, label: 'admin cookie no CSRF' });
    r = await X('GET /api/v1/auth/session', { cookie: c2, expect: 200 });
    await X('DELETE /api/v1/workspaces/{ws}', { params: { ws: 'viacookie' }, cookie: c2, csrf: cs2, expect: 204, label: 'admin cookie delete ws' });
    await X('POST /api/v1/auth/logout', { cookie: c2, csrf: cs2, expect: 204 });
  }

  // =========== users: password, delete ===========
  await X('POST /api/v1/users/{id}/password', { params: { id: 'bob' }, tok: A, body: { password: 'Bob-new-pass-1' }, expect: 204 });
  await X('POST /api/v1/users/{id}/password', { params: { id: 'bob' }, tok: A, body: { password: '' }, expect: 400 });
  await X('POST /api/v1/users/{id}/password', { params: { id: 'ghost' }, tok: A, body: { password: 'xxxxxxxx' }, expect: 404 });
  await X('POST /api/v1/users/{id}/password', { params: { id: 'bob' }, tok: A, raw: bigJSON('name'), ctype: 'application/json', expect: 413 });
  await X('POST /api/v1/users/{id}/password', { params: { id: 'bob' }, tok: tAlice.token, body: { password: 'xxxxxxxx' }, expect: 403 });
  await login('bob', 'Bob-new-pass-1', 200, 'login with reset password');
  await X('GET /api/v1/users', { tok: tAlice.token, expect: 403 });
  await X('GET /api/v1/users', { tok: tRO.token, expect: 403 });
  await X('POST /api/v1/users', { tok: tAlice.token, body: { name: 'zed' }, expect: 403 });
  await X('DELETE /api/v1/users/{id}', { params: { id: 'carol' }, tok: tAlice.token, expect: 403 });
  await X('DELETE /api/v1/users/{id}', { params: { id: 'admin' }, tok: A, expect: 409, label: 'delete self' });
  await X('DELETE /api/v1/users/{id}', { params: { id: 'ghost' }, tok: A, expect: 404 });
  await X('DELETE /api/v1/users/{id}', { params: { id: 'carol' }, tok: A, expect: 204 });
  await X('DELETE /api/v1/users/{id}', { params: { id: 'bob' }, tok: A, expect: 204 });
  // last-admin 409: carol (admin) token deletes admin? create a second admin to try deleting the first via second
  r = await X('POST /api/v1/users', { tok: A, body: { name: 'root2', role: 'admin' }, expect: 201 });
  const t2 = (await X('POST /api/v1/tokens', { tok: A, body: { user: 'root2', label: 'root2' }, expect: 201 })).json;
  // (r1 fix: the original admin must stay, tokens tRO/tNoExp belong to it)
  if (t2) { await X('DELETE /api/v1/users/{id}', { params: { id: 'root2' }, tok: ADMIN, expect: 204, label: 'delete second admin (admin stays)' });
    await X('GET /api/v1/ping', { tok: t2.token, expect: 401, label: 'deleted admin token dead' }); }

  // =========== workspace delete ===========
  const AD = ADMIN2 || ADMIN;
  await X('DELETE /api/v1/workspaces/{ws}', { params: { ws: 'imp' }, tok: AD, expect: 409, label: 'delete non-empty' });
  await X('DELETE /api/v1/workspaces/{ws}', { params: { ws: 'imp' }, tok: AD, query: { force: 'true' }, expect: 204 });
  await X('DELETE /api/v1/workspaces/{ws}', { params: { ws: 'scratch' }, tok: AD, expect: 409 });
  await X('DELETE /api/v1/workspaces/{ws}', { params: { ws: 'scratch2' }, tok: AD, query: { force: 'true' }, expect: 204 });
  await X('DELETE /api/v1/workspaces/{ws}', { params: { ws: 'scratch' }, tok: AD, query: { force: 'true' }, expect: 204 });
  await X('DELETE /api/v1/workspaces/{ws}', { params: { ws: 'scratch' }, tok: AD, expect: 404 });
  await X('DELETE /api/v1/workspaces/{ws}', { params: { ws: 'default' }, tok: AD, expect: 400, label: 'delete default' });
  await X('DELETE /api/v1/workspaces/{ws}', { params: { ws: 'other' }, tok: AD, query: { force: 'perhaps' }, expect: 400 });
  await X('DELETE /api/v1/workspaces/{ws}', { params: { ws: 'other' }, tok: tAlice.token, expect: 403 });
  await X('DELETE /api/v1/workspaces/{ws}', { params: { ws: 'other' }, tok: tRO.token, expect: 403 });
  await X('POST /api/v1/workspaces', { tok: tAlice.token, body: { name: 'aw' }, expect: 403 });
  await X('POST /api/v1/workspaces', { tok: tRO.token, body: { name: 'aw' }, expect: 403 });

  // =========== token revoke ===========
  await X('DELETE /api/v1/tokens/{id}', { params: { id: tNoExp.id }, tok: tAlice.token, expect: 403, label: 'revoke not own' });
  await X('DELETE /api/v1/tokens/{id}', { params: { id: aliceOwn.id }, tok: tRO.token, expect: 403, label: 'revoke by narrowed' });
  await X('DELETE /api/v1/tokens/{id}', { params: { id: aliceOwn.id }, tok: tAlice.token, expect: 204, label: 'revoke own' });
  await X('GET /api/v1/ping', { tok: aliceOwn.token, expect: 401, label: 'revoked token (401)' });
  await X('DELETE /api/v1/tokens/{id}', { params: { id: aliceOwn.id }, tok: AD, expect: 404 });
  await X('DELETE /api/v1/tokens/{id}', { params: { id: tNoExp.id }, tok: AD, expect: 204, label: 'admin revoke any' });

  // =========== backup / restore ===========
  const PP = 'QA08-PASSPHRASE-ok';
  r = await X('POST /api/v1/backup', { tok: AD, body: { passphrase: PP }, expect: 200 });
  const blob = r && r.buf;
  if (r) {
    if (!/^attachment; filename="envpin-backup-\d{8}T\d{6}Z\.etb"$/.test(r.headers.get('content-disposition') || '')) fail('backup', 'Content-Disposition ' + r.headers.get('content-disposition'));
    if (r.ct !== 'application/octet-stream') fail('backup', 'ct ' + r.ct);
    for (const m of ['QA08-VALUE', 'alice', 'API_KEY', 'epk_', 'envpin']) if (r.buf.includes(Buffer.from(m))) fail('backup', 'clear text visible in backup: ' + m);
  }
  await X('POST /api/v1/backup', { tok: AD, body: { passphrase: 'short' }, expect: 400 });
  await X('POST /api/v1/backup', { tok: AD, body: { passphrase: ' leading-space-pass' }, expect: 400 });
  await X('POST /api/v1/backup', { tok: AD, body: { passphrase: 'x'.repeat(1025) }, expect: 400 });
  await X('POST /api/v1/backup', { tok: AD, body: { passphrase: 'ok-pass-12345\tx' }, expect: 400 });
  await X('POST /api/v1/backup', { tok: AD, body: {}, expect: 400, validReq: false });
  await X('POST /api/v1/backup', { tok: AD, raw: bigJSON('name'), ctype: 'application/json', expect: 413 });
  await X('POST /api/v1/backup', { tok: tAlice.token, body: { passphrase: PP }, expect: 403 });
  await X('POST /api/v1/backup', { tok: tRO.token, body: { passphrase: PP }, expect: 403 });
  await X('POST /api/v1/backup', { tok: tRun.token, body: { passphrase: PP }, expect: 403 });
  const rs = (o) => X('POST /api/v1/restore', o);
  await rs({ tok: AD, raw: blob, ctype: 'application/octet-stream', headers: { 'X-Backup-Passphrase': 'wrong-passphrase!' }, expect: 400, label: 'restore wrong passphrase' });
  await rs({ tok: AD, raw: blob, ctype: 'application/octet-stream', expect: 400, label: 'restore no header' });
  await rs({ tok: AD, raw: Buffer.from('garbage-not-a-backup'), ctype: 'application/octet-stream', headers: { 'X-Backup-Passphrase': PP }, expect: 400, label: 'restore garbage' });
  await rs({ tok: AD, raw: '', ctype: 'application/octet-stream', headers: { 'X-Backup-Passphrase': PP }, expect: 400, label: 'restore empty' });
  await rs({ tok: AD, raw: Buffer.alloc(65 * 1024 * 1024, 1), ctype: 'application/octet-stream', headers: { 'X-Backup-Passphrase': PP }, expect: 413, label: 'restore 65MiB' });
  await rs({ tok: tAlice.token, raw: blob, ctype: 'application/octet-stream', headers: { 'X-Backup-Passphrase': PP }, expect: 403, label: 'restore non-admin' });
  await rs({ tok: tRO.token, raw: blob, ctype: 'application/octet-stream', headers: { 'X-Backup-Passphrase': PP }, expect: 403, label: 'restore read-only' });
  // make a change, then restore and verify it reverts
  await X('PUT /api/v1/workspaces/{ws}/items/{key}', I('AFTER_BACKUP', { tok: AD, body: { value: V1 }, expect: 201 }));
  await rs({ tok: AD, raw: blob, ctype: 'application/octet-stream', headers: { 'X-Backup-Passphrase': PP }, expect: 204, label: 'restore ok' });
  r = await X('GET /api/v1/workspaces/{ws}/items/{key}', I('AFTER_BACKUP', { tok: AD, expect: 404, label: 'post-restore: later item gone' }));
  r = await X('GET /api/v1/workspaces/{ws}/items/{key}', I('API_KEY', { tok: AD, expect: 200, label: 'post-restore: item present' }));
  const au2 = await X('GET /api/v1/audit', { tok: AD, query: { action: 'restore' }, expect: 200 });
  if (au2 && au2.json && !au2.json.events.length) fail('restore audit', 'no restore event in audit');

  // =========== 401 + 429 phase ===========
  const unauth = [...ops.keys()].filter(k => !(ops.get(k).security && ops.get(k).security.length === 0));
  const sample = args.full401 ? unauth : unauth.filter(k => ['GET /api/v1/ping', 'GET /api/v1/users', 'POST /api/v1/env'].includes(k));
  const paramsFor = (op) => Object.fromEntries([...op._path.matchAll(/\{(\w+)\}/g)].map(m => [m[1], 'x']));
  let batch = 4;
  for (const k of sample) {
    if (batch >= 8) { console.log('  (waiting 62s for the failed-auth window)'); await sleep(62000); batch = 0; }
    const op = ops.get(k);
    if (k === 'POST /api/v1/auth/login') { await login('nobody', 'wrong-password', 401, 'login bad credentials'); batch++; continue; }
    await call({ op: k, params: paramsFor(op), tok: k.includes('/health') ? undefined : undefined, body: op.requestBody ? {} : undefined, expect: 401, label: '401 ' + k, validReq: false });
    batch++;
  }
  await X('GET /api/v1/ping', { tok: 'epk_notarealtoken', expect: 401, label: '401 bad token' }).catch(() => 0);
  // 429: hammer until blocked
  console.log('  (waiting 62s, then triggering 429)'); await sleep(62000);
  let got429 = null;
  for (let i = 0; i < 14 && !got429; i++) {
    const rr = await X('GET /api/v1/ping', { tok: 'epk_bad' + i, label: 'rate limit probe ' + i });
    if (rr && rr.status === 429) got429 = rr;
  }
  if (!got429) fail('rate limit', 'never got 429 after 14 failures');
  else {
    if (got429.headers.get('retry-after') !== '60') fail('429', 'Retry-After ' + got429.headers.get('retry-after'));
    // blocked IP: even a valid token / login is refused on documented ops
    await X('GET /api/v1/workspaces', { tok: ADMIN2 || ADMIN, expect: 429, label: '429 on another op while blocked' });
    await X('POST /api/v1/auth/login', { body: { username: 'x', password: 'y' }, expect: 429, label: '429 login' });
    await X('POST /api/v1/env', { tok: ADMIN2 || ADMIN, body: { shell: 'json' }, expect: 429, label: '429 env' });
    await X('GET /api/v1/health', { expect: 200, label: 'health unaffected while blocked' });
  }
  finish();
})().catch(e => { console.log('SCRIPT ERROR', e); failures.push('script error ' + e.message); finish(); });
let ADMIN2;

function finish() {
  // coverage report
  const gaps = [];
  for (const [k, op] of ops) for (const st of Object.keys(op.responses)) {
    if (!observed.has(`${op._method} ${op._path} ${st}`)) gaps.push(`${op._method} ${op._path} ${st}`);
  }
  console.log(`\n${nCalls} calls; ${observed.size} distinct (operation,status) pairs observed; documented-but-not-exercised: ${gaps.length}`);
  const byStatus = {};
  for (const g of gaps) { const st = g.split(' ').pop(); (byStatus[st] = byStatus[st] || []).push(g.replace(/ \d+$/, '')); }
  for (const [st, l] of Object.entries(byStatus)) console.log(`  not exercised ${st}: ${l.join(', ')}`);
  for (const n of [...new Set(notes)]) console.log('NOTE  ' + n);
  console.log(`\nRESULT: ${failures.length ? 'FAIL' : 'PASS'} (${failures.length} failures)`);
  for (const f of failures) console.log('  - ' + f);
  process.exitCode = failures.length ? 1 : 0;
}
