// QA T08 r1c: provoke /mcp 429 with 10+ failed auths, compare with the document (Retry-After "60", JSON-RPC error -32002, id null).
//   node qa_t08_mcp429.cjs --base http://127.0.0.1:PORT --admin <token> --repo <repo>
const fs = require('fs'), path = require('path');
const a = {}; for (let i = 2; i < process.argv.length; i += 2) a[process.argv[i].slice(2)] = process.argv[i + 1];
const YAML = require('yaml');
const doc = YAML.parse(fs.readFileSync(path.join(a.repo, 'api', 'openapi.yaml'), 'utf8'));
const d429 = doc.paths['/mcp'].post.responses['429'];
let pass = 0, failn = 0;
const chk = (n, c, d) => { if (c) { pass++; console.log('ok    ' + n); } else { failn++; console.log('FAIL  ' + n + (d ? ' :: ' + d : '')); } };
const rpc = (tok) => fetch(a.base + '/mcp', { method: 'POST', headers: Object.assign({ 'Content-Type': 'application/json' }, tok ? { Authorization: 'Bearer ' + tok } : {}), body: '{"jsonrpc":"2.0","id":1,"method":"ping"}' }).then(async r => ({ s: r.status, h: r.headers, t: await r.text() }));
(async () => {
  let got = null, n = 0;
  for (let i = 0; i < 14 && !got; i++) { const r = await rpc('epk_badbadbadbad' + i); n++; if (r.s === 429) got = r; else if (r.s !== 401) chk('failed auth #' + i + ' is 401', false, r.s); }
  chk('429 reached on /mcp after failed auths (after ' + n + ' requests)', !!got);
  if (got) {
    let j; try { j = JSON.parse(got.t); } catch {}
    chk('429 documented for POST /mcp', !!d429);
    chk('429 Retry-After == documented example "' + d429.headers['Retry-After'].schema.example + '"', got.h.get('retry-after') === d429.headers['Retry-After'].schema.example, got.h.get('retry-after'));
    chk('429 content-type application/json', /^application\/json/.test(got.h.get('content-type') || ''), got.h.get('content-type'));
    chk('429 body JSON-RPC error code -32002', j && j.jsonrpc === '2.0' && j.error && j.error.code === -32002 && typeof j.error.message === 'string', got.t.slice(0, 200));
    chk('429 body id null', j && j.id === null, got.t.slice(0, 200));
    chk('429 has X-Envpin-Version', !!got.h.get('x-envpin-version'));
    const v = await rpc(a.admin); chk('blocked IP: valid admin token also 429 on /mcp', v.s === 429, v.s);
  }
  console.log(`\nMCP429 RESULT: ${failn ? 'FAIL' : 'PASS'} ${pass} passed, ${failn} failed`);
  process.exit(failn ? 1 : 0);
})();
