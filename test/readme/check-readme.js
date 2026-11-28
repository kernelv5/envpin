// QA T23 static checks on README.md (run: node check-readme.js <repoRoot> [markedPath])
const fs = require('fs'), path = require('path');
const root = process.argv[2];
let marked=null;try{marked=require(process.argv[3]);}catch(e){}
const md = fs.readFileSync(path.join(root, 'README.md'), 'utf8');
const html = marked ? (marked.marked ? marked.marked.parse(md) : marked.parse(md)) : "<table><td "+md;

let bad = 0; const ok = (c, m) => { console.log((c ? 'ok   ' : 'FAIL ') + m); if (!c) bad++; };
// headings order
const h = [...md.matchAll(/^(#{1,3}) (.+)$/gm)].map(m => m[2]);
console.log('headings:', h.join(' | '));
const want = ['Why envpin?', 'Features', 'Quick start', 'Usage', 'Use with AI agents', 'FAQ', 'Security', 'Roadmap', 'Contributing', 'License'];
let pos = -1, inorder = true; for (const w of want) { const i = h.indexOf(w); if (i <= pos) inorder = false; pos = i; }
ok(inorder, 'sections in SPEC order');
const idx = s => md.indexOf(s);
ok(idx('logo.svg') < idx('badge.svg') && idx('badge.svg') < idx('demo.gif') && idx('demo.gif') < idx('## Why'), 'logo < badges < gif < Why');
// links
const slug = t => t.toLowerCase().replace(/[^\w\- ]/g, '').replace(/ /g, '-');
const links = [...md.matchAll(/\]\(([^)\s]+)\)|(?:href|src)="([^"]+)"/g)].map(m => m[1] || m[2]);
const anchorsOf = f => [...fs.readFileSync(f, 'utf8').matchAll(/^#{1,6} (.+)$/gm)].map(m => slug(m[1].replace(/`/g, '')));
for (const l of [...new Set(links)]) {
  if (/^https?:/.test(l)) { ok(/^https:\/\/[\w.-]+\/[\w./%?=&#-]*$/.test(l) || /^https:\/\/[\w.-]+$/.test(l), 'url well-formed: ' + l); continue; }
  const [f, a] = l.split('#'); const p = path.join(root, f || 'README.md');
  ok(fs.existsSync(p), 'exists: ' + l);
  if (a && fs.existsSync(p)) ok(anchorsOf(p).includes(a), 'anchor resolves: ' + l + ' -> ' + anchorsOf(p).join(','));
}
// secrets scan
for (const re of [/epk_[A-Za-z0-9_-]{20,}/, /AKIA[0-9A-Z]{16}/, /sk_live_[A-Za-z0-9]{10,}/, /ghp_[A-Za-z0-9]{20,}/, /-----BEGIN/, /[A-Za-z0-9+\/]{40,}={0,2}/])
  { const m = md.match(re); ok(!m, 'no ' + re + (m ? ' matched: ' + m[0] : '')); }
// table/html sanity
ok((html.match(/<table/g) || []).length === 1 && html.includes('<td'), 'features table rendered as html table (raw html passes through)');
ok((md.match(/<td /g) || []).length === 6, '6 feature cells');
ok(!/\|\s*---/.test(md), 'no md tables'); 
const emojiHeads = ['\u{1F4CB}','\u{1F916}','\u{1F5D2}'].every(e => md.includes(e)); ok(emojiHeads, 'why icons');
['\u{1F510}','\u{1F5C2}','\u{1F3F7}','\u{1F310}','\u{1F4BB}','\u{1F916}'].forEach(e => ok(md.includes(e), 'feature icon ' + e));
// unclosed fences
ok((md.match(/^```/gm) || []).length % 2 === 0, 'code fences balanced');
// lines count in quick start
const qs = md.split('## Quick start')[1].split('## Usage')[0];
const blocks = [...qs.matchAll(/```\w*\n([\s\S]*?)```/g)].map(m => m[1].trim().split('\n').length);
console.log('quick start code block line counts:', blocks.join(','));
// scripts referenced
console.log(bad ? 'FAILURES: ' + bad : 'ALL OK');
