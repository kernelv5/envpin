import assert from 'node:assert/strict';
import test from 'node:test';
import { tokenize, supportedLanguages } from '../highlight.js';

const join = (toks) => toks.map((t) => t.text).join('');
const types = (code, lang) => tokenize(code, lang).filter((t) => t.type !== 'plain').map((t) => `${t.type}:${t.text}`);

test('tokens always reassemble to the exact input (every language, odd input)', () => {
  const samples = [
    '',
    'const a = "unterminated\nnext',
    '/* open comment',
    "'''python triple",
    '# c\nx = 1 # tail\n"s" \'t\'',
    'a#b $# ${x#y}',
    '日本語 "文字列" 123',
    '\\\\ "esc \\" quote" ``',
    '<script>alert(1)</script> & "q"',
    'x'.repeat(5000),
  ];
  for (const lang of [...supportedLanguages, 'unknown', '']) {
    for (const s of samples) assert.equal(join(tokenize(s, lang)), s, `${lang}: ${JSON.stringify(s.slice(0, 20))}`);
  }
});

test('javascript', () => {
  assert.deepEqual(types('const x = "a"; // hi\nlet n = 42;', 'js'), [
    'keyword:const',
    'string:"a"',
    'comment:// hi',
    'keyword:let',
    'number:42',
  ]);
  assert.deepEqual(types('/* a */ return true', 'javascript'), ['comment:/* a */', 'keyword:return', 'literal:true']);
});

test('python', () => {
  assert.deepEqual(types('def f(x): # c\n  return None', 'py'), ['keyword:def', 'comment:# c', 'keyword:return', 'literal:None']);
  assert.deepEqual(types('"""doc\nstring""" + 1', 'python'), ['string:"""doc\nstring"""', 'number:1']);
});

test('go and shell and sql', () => {
  assert.deepEqual(types('func main() { s := `raw` }', 'go'), ['keyword:func', 'string:`raw`']);
  assert.deepEqual(types('export A="b" # c', 'bash'), ['keyword:export', 'string:"b"', 'comment:# c']);
  assert.deepEqual(types('SELECT * FROM t -- x', 'sql'), ['keyword:SELECT', 'keyword:FROM', 'comment:-- x']);
});

test('shell: # only starts a comment at the start of a word', () => {
  assert.deepEqual(types('echo a#b $#', 'sh'), ['keyword:echo']);
  assert.deepEqual(types('# top', 'sh'), ['comment:# top']);
});

test('json and yaml keys', () => {
  assert.deepEqual(types('{"a": "b", "n": 1, "t": true}', 'json'), [
    'key:"a"', 'string:"b"', 'key:"n"', 'number:1', 'key:"t"', 'literal:true',
  ]);
  assert.deepEqual(types('name: "x"\n# c\nok: yes', 'yaml'), ['string:"x"', 'comment:# c', 'literal:yes']);
});

test('numbers need a word boundary', () => {
  assert.deepEqual(types('abc123 0x1F 3.14', 'js'), ['number:0x1F', 'number:3.14']);
});

test('unknown language is a single plain token', () => {
  assert.deepEqual(tokenize('const x = 1', 'brainfuck'), [{ type: 'plain', text: 'const x = 1' }]);
  assert.deepEqual(tokenize('', 'js'), []);
});

test('large input finishes quickly', () => {
  const big = 'const a = "x"; // c\n'.repeat(50000);
  const t0 = Date.now();
  tokenize(big, 'js');
  assert.ok(Date.now() - t0 < 3000);
});
