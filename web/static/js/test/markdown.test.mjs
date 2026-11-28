import assert from 'node:assert/strict';
import test from 'node:test';
import { renderMarkdown, safeUrl, parseMarkdown } from '../markdown.js';
import { doc, toHTML, tags, elements } from './fakedom.mjs';

const md = (s) => renderMarkdown(s, doc);
const html = (s) => toHTML(md(s));

test('raw HTML is shown literally, never as elements', () => {
  const payloads = [
    '<img src=x onerror=alert(1)>',
    '<script>alert(1)</script>',
    '<svg onload=alert(1)>',
    'text <b>bold</b> and <a href="javascript:alert(1)">x</a>',
    '<iframe src="javascript:alert(1)"></iframe>',
  ];
  for (const p of payloads) {
    const frag = md(p);
    const t = tags(frag);
    for (const bad of ['img', 'script', 'svg', 'iframe', 'b']) assert.ok(!t.has(bad), `${p} produced <${bad}>`);
    const out = toHTML(frag);
    assert.ok(!out.includes('<img'), out);
    assert.ok(!out.includes('<script'), out);
    assert.ok(out.includes('&lt;'), out);
  }
  assert.equal(html('<img src=x onerror=alert(1)>'), '<p>&lt;img src=x onerror=alert(1)&gt;</p>');
});

test('no element ever carries event-handler or style attributes', () => {
  const src = '# t\n\n**b** *i* ~~s~~ `c` [l](https://a.example/?x=1)\n\n- a\n- b\n\n> q\n\n```js\nconst a = "x";\n```';
  const frag = md(src);
  const walk = (n) => {
    for (const k of Object.keys(n.attrs || {})) assert.ok(!/^on/i.test(k) && k !== 'style' && k !== 'src', k);
    (n.children || []).forEach(walk);
  };
  walk(frag);
});

test('safeUrl allows only http, https and mailto', () => {
  const ok = [
    ['https://example.com/a?b=c#d', 'https://example.com/a?b=c#d'],
    ['http://example.com', 'http://example.com/'],
    ['HTTPS://EXAMPLE.com/x', 'https://example.com/x'],
    ['mailto:a@b.example', 'mailto:a@b.example'],
  ];
  for (const [i, o] of ok) assert.equal(safeUrl(i), o, i);
  const bad = [
    'javascript:alert(1)',
    'JaVaScRiPt:alert(1)',
    'java\tscript:alert(1)',
    'java\nscript:alert(1)',
    ' javascript:alert(1)',
    '\u0001javascript:alert(1)',
    'data:text/html,<script>alert(1)</script>',
    'vbscript:msgbox(1)',
    'file:///etc/passwd',
    '//evil.example/x',
    '/relative',
    '#/w/default/items',
    'ftp://example.com',
    'https://',
    'mailto:',
    '',
  ];
  for (const b of bad) assert.equal(safeUrl(b), null, JSON.stringify(b));
});

test('links: safe ones get rel=noopener noreferrer, unsafe ones lose the anchor', () => {
  const good = md('[docs](https://example.com/docs)');
  const a = elements(good, 'a');
  assert.equal(a.length, 1);
  assert.equal(a[0].attrs.href, 'https://example.com/docs');
  assert.equal(a[0].attrs.rel, 'noopener noreferrer');
  assert.equal(a[0].attrs.target, '_blank');

  for (const src of [
    '[x](javascript:alert(1))',
    '[x](JAVASCRIPT:alert(1))',
    '[x](java\tscript:alert(1))',
    '[x](data:text/html;base64,PHNjcmlwdD4=)',
    '[x](/relative)',
    '[x](#frag)',
  ]) {
    const frag = md(src);
    assert.equal(elements(frag, 'a').length, 0, src);
    assert.ok(toHTML(frag).includes('x'), src);
  }
});

test('images are never rendered as <img>', () => {
  const frag = md('![alt](https://example.com/a.png) ![x](javascript:alert(1))');
  assert.ok(!tags(frag).has('img'));
});

test('code blocks escape HTML and keep the text exactly', () => {
  const out = html('```html\n<img src=x onerror=alert(1)>\n<script>alert(1)</script>\n```');
  assert.ok(!out.includes('<img'));
  assert.ok(!out.includes('<script'));
  assert.ok(out.includes('&lt;img src=x onerror=alert(1)&gt;'));
  assert.ok(out.startsWith('<pre><code class="language-html">'), out);
});

test('inline code escapes HTML', () => {
  assert.equal(html('use `<b>x</b>` here'), '<p>use <code>&lt;b&gt;x&lt;/b&gt;</code> here</p>');
});

test('fenced code is highlighted with spans and keeps content', () => {
  const frag = md('```js\nconst x = "a<b"; // note <i>\n```');
  const out = toHTML(frag);
  assert.ok(out.includes('<span class="tok-keyword">const</span>'), out);
  assert.ok(out.includes('<span class="tok-string">&quot;a&lt;b&quot;</span>'), out);
  assert.ok(out.includes('<span class="tok-comment">// note &lt;i&gt;</span>'), out);
});

test('language names are sanitized in the class attribute', () => {
  const out = html('```"><script>alert(1)</script>\ncode\n```');
  assert.ok(!out.includes('<script'));
});

test('basic blocks and inline formatting', () => {
  const cases = [
    ['# Title', '<h1>Title</h1>'],
    ['###### Six', '<h6>Six</h6>'],
    ['plain text', '<p>plain text</p>'],
    ['**bold** and *it* and ~~gone~~', '<p><strong>bold</strong> and <em>it</em> and <del>gone</del></p>'],
    ['---', '<hr></hr>'],
    ['> quoted', '<blockquote><p>quoted</p></blockquote>'],
    ['- a\n- b', '<ul><li>a</li><li>b</li></ul>'],
    ['1. a\n2. b', '<ol><li>a</li><li>b</li></ol>'],
    ['- a\n  - b\n- c', '<ul><li>a<ul><li>b</li></ul></li><li>c</li></ul>'],
    ['a\\*b\\*', '<p>a*b*</p>'],
    ['DB_PASSWORD and my_var_name stay literal', '<p>DB_PASSWORD and my_var_name stay literal</p>'],
    ['2 * 3 * 4', '<p>2 * 3 * 4</p>'],
  ];
  for (const [src, want] of cases) assert.equal(html(src), want, src);
});

test('unterminated constructs do not throw', () => {
  for (const s of ['**open', '[a](', '[a](b', '`x', '```js\nno end', '> > > >', '- ', '![', '~~', '_', '*', '\\']) {
    assert.doesNotThrow(() => md(s), s);
  }
});

test('deep nesting and pathological input stay bounded', () => {
  assert.doesNotThrow(() => md('>'.repeat(50000) + ' x'));
  assert.doesNotThrow(() => md('*a '.repeat(30000)));
  assert.doesNotThrow(() => md('['.repeat(30000)));
  assert.doesNotThrow(() => md('**'.repeat(30000)));
  const start = Date.now();
  md('`'.repeat(1) + 'a '.repeat(100000));
  assert.ok(Date.now() - start < 3000);
});

test('AST has no raw-html node type', () => {
  const walk = (nodes, acc = new Set()) => {
    for (const n of nodes) {
      acc.add(n.t);
      if (n.children) walk(n.children, acc);
      if (n.items) for (const it of n.items) walk(it.children, acc);
    }
    return acc;
  };
  const types = walk(parseMarkdown('<b>x</b>\n\n# h\n\n- a\n\n> q\n\n```\nc\n```\n\n**s** `c` [l](https://x.example)'));
  for (const t of types) assert.ok(['p', 'h', 'hr', 'quote', 'list', 'code', 'text', 'br', 'strong', 'em', 'del', 'link'].includes(t), t);
});

test('very long input is truncated with a notice', () => {
  const out = html('a'.repeat(250000));
  assert.ok(out.includes('Preview truncated'));
});
