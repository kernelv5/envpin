// A tiny syntax highlighter: strings, comments, numbers, keywords and literals for a handful
// of common languages. Pure: tokenize() returns plain data; the caller builds DOM nodes, so
// the code text is never interpreted as HTML. Concatenating the token texts always gives
// back the input exactly.

const words = (s) => new Set(s.split(/\s+/).filter(Boolean));

const JS_KW = words(`async await break case catch class const continue debugger default delete do else export extends
  finally for from function if import in instanceof let new of return static super switch this throw try typeof var void
  while with yield interface type enum implements namespace declare readonly public private protected abstract as`);
const PY_KW = words(`and as assert async await break class continue def del elif else except finally for from global if
  import in is lambda nonlocal not or pass raise return try while with yield match case`);
const GO_KW = words(`break case chan const continue default defer else fallthrough for func go goto if import interface
  map package range return select struct switch type var`);
const SH_KW = words(`if then else elif fi for while until do done case esac in function select time export local readonly
  return exit break continue unset source alias echo cd set shift trap eval exec`);
const SQL_KW = words(`select from where insert into values update set delete create table drop alter add column index
  primary key foreign references join inner outer left right on group by order having limit offset union all distinct as
  and or not null is in like between exists case when then else end begin commit rollback grant revoke view default
  unique constraint check`);
const RUST_KW = words(`as async await break const continue crate dyn else enum extern fn for if impl in let loop match mod
  move mut pub ref return self Self static struct super trait type unsafe use where while`);
const JAVA_KW = words(`abstract boolean break byte case catch char class const continue default do double else enum extends
  final finally float for if implements import instanceof int interface long new package private protected public return
  short static super switch this throw throws try void volatile while var record namespace using string bool struct
  foreach internal override virtual readonly sealed fn`);
const C_KW = words(`auto break case char const continue default do double else enum extern float for goto if inline int
  long register return short signed sizeof static struct switch typedef union unsigned void volatile while class
  namespace template typename public private protected new delete using bool true false nullptr`);
const NONE = new Set();

const LIT_COMMON = words('true false null nil None True False undefined NaN Infinity');
const LIT_JSON = words('true false null');

const C_LIKE = { line: ['//'], block: ['/*', '*/'], quotes: ['"', "'"] };

const LANGS = {
  js: { ...C_LIKE, quotes: ['"', "'", '`'], kw: JS_KW, lit: LIT_COMMON },
  json: { line: [], block: null, quotes: ['"'], kw: NONE, lit: LIT_JSON, keys: true },
  py: { line: ['#'], block: null, quotes: ['"', "'"], kw: PY_KW, lit: LIT_COMMON, triple: true },
  go: { ...C_LIKE, quotes: ['"', "'", '`'], kw: GO_KW, lit: LIT_COMMON },
  sh: { line: ['#'], block: null, quotes: ['"', "'"], kw: SH_KW, lit: LIT_COMMON },
  sql: { line: ['--'], block: ['/*', '*/'], quotes: ["'", '"'], kw: SQL_KW, lit: LIT_COMMON, ci: true },
  rust: { ...C_LIKE, kw: RUST_KW, lit: LIT_COMMON },
  java: { ...C_LIKE, kw: JAVA_KW, lit: LIT_COMMON },
  c: { ...C_LIKE, kw: C_KW, lit: LIT_COMMON },
  yaml: { line: ['#'], block: null, quotes: ['"', "'"], kw: NONE, lit: words('true false null yes no on off ~'), keys: true },
  ini: { line: ['#', ';'], block: null, quotes: ['"', "'"], kw: NONE, lit: LIT_COMMON },
};

const ALIASES = {
  js: 'js', javascript: 'js', jsx: 'js', mjs: 'js', ts: 'js', typescript: 'js', tsx: 'js',
  json: 'json', jsonc: 'json',
  py: 'py', python: 'py',
  go: 'go', golang: 'go',
  sh: 'sh', bash: 'sh', shell: 'sh', zsh: 'sh', console: 'sh', powershell: 'sh', ps1: 'sh', dockerfile: 'sh',
  env: 'ini', dotenv: 'ini', ini: 'ini', toml: 'ini', conf: 'ini', properties: 'ini',
  sql: 'sql', postgres: 'sql', mysql: 'sql',
  rust: 'rust', rs: 'rust',
  java: 'java', kotlin: 'java', cs: 'java', csharp: 'java', scala: 'java', swift: 'java',
  c: 'c', h: 'c', cpp: 'c', 'c++': 'c', cc: 'c',
  yaml: 'yaml', yml: 'yaml',
};

/** Names of the languages that get highlighting (for docs/tests). */
export const supportedLanguages = Object.keys(ALIASES);

function langFor(lang) {
  const key = ALIASES[String(lang || '').trim().toLowerCase()];
  return key ? LANGS[key] : null;
}

const NUM_RE = /^(?:0[xX][0-9a-fA-F_]+|0[bB][01_]+|\d[\d_]*(?:\.\d+)?(?:[eE][+-]?\d+)?)/;
const IDENT_RE = /^[A-Za-z_$][A-Za-z0-9_$]*/;
const IDENT_CHAR = /[A-Za-z0-9_$]/;

/**
 * tokenize(code, lang) -> [{type, text}] with type one of
 * 'plain' | 'comment' | 'string' | 'number' | 'keyword' | 'literal' | 'key'.
 * Unknown languages yield a single plain token.
 */
export function tokenize(code, lang) {
  const def = langFor(lang);
  if (!def || code === '') return code === '' ? [] : [{ type: 'plain', text: code }];

  const out = [];
  const push = (type, text) => {
    if (!text) return;
    const last = out[out.length - 1];
    if (last && last.type === type) last.text += text;
    else out.push({ type, text });
  };

  let i = 0;
  const n = code.length;
  while (i < n) {
    const rest = code.slice(i, i + 3);
    const ch = code[i];

    // comments
    if (def.block && code.startsWith(def.block[0], i)) {
      const end = code.indexOf(def.block[1], i + def.block[0].length);
      const stop = end < 0 ? n : end + def.block[1].length;
      push('comment', code.slice(i, stop));
      i = stop;
      continue;
    }
    const lc = def.line.find((p) => code.startsWith(p, i));
    if (lc && commentAllowed(def, code, i, lc)) {
      let stop = code.indexOf('\n', i);
      if (stop < 0) stop = n;
      push('comment', code.slice(i, stop));
      i = stop;
      continue;
    }

    // strings
    if (def.triple && (rest === '"""' || rest === "'''")) {
      const end = code.indexOf(rest, i + 3);
      const stop = end < 0 ? n : end + 3;
      push('string', code.slice(i, stop));
      i = stop;
      continue;
    }
    if (def.quotes.includes(ch)) {
      const stop = scanString(code, i, ch, ch !== '`');
      const text = code.slice(i, stop);
      let type = 'string';
      if (def.keys && /^[ \t]*:/.test(code.slice(stop, stop + 40))) type = 'key';
      push(type, text);
      i = stop;
      continue;
    }

    // numbers (only at a word boundary)
    if (ch >= '0' && ch <= '9' && (i === 0 || !IDENT_CHAR.test(code[i - 1]))) {
      const m = NUM_RE.exec(code.slice(i, i + 64));
      if (m) {
        push('number', m[0]);
        i += m[0].length;
        continue;
      }
    }

    // identifiers: keywords / literals / yaml & ini bare keys
    const im = IDENT_RE.exec(code.slice(i, i + 128));
    if (im) {
      const word = im[0];
      const probe = def.ci ? word.toLowerCase() : word;
      if (def.kw.has(probe)) push('keyword', word);
      else if (def.lit.has(word)) push('literal', word);
      else push('plain', word);
      i += word.length;
      continue;
    }
    // any other character
    push('plain', ch);
    i++;
  }
  return out;
}

// '#' starts a comment in shell/yaml/ini only at the start of a word, so "a#b" and "$#" stay plain.
function commentAllowed(def, code, i, prefix) {
  if (prefix !== '#' && prefix !== ';') return true;
  if (i === 0) return true;
  const prev = code[i - 1];
  return prev === ' ' || prev === '\t' || prev === '\n' || prev === '\r' || prev === ';';
}

function scanString(code, start, quote, stopAtNewline) {
  let i = start + 1;
  const n = code.length;
  while (i < n) {
    const c = code[i];
    if (c === '\\') {
      i += 2;
      continue;
    }
    if (c === quote) return i + 1;
    if (stopAtNewline && c === '\n') return i; // unterminated: stop at end of line
    i++;
  }
  return n;
}

/**
 * Builds a DocumentFragment-like list of nodes from tokens using the given document.
 * Only textContent is used, so the code can never inject markup.
 */
export function highlightToNodes(code, lang, doc) {
  const frag = doc.createDocumentFragment();
  for (const t of tokenize(code, lang)) {
    if (t.type === 'plain') {
      frag.appendChild(doc.createTextNode(t.text));
    } else {
      const span = doc.createElement('span');
      span.setAttribute('class', 'tok-' + t.type);
      span.appendChild(doc.createTextNode(t.text));
      frag.appendChild(span);
    }
  }
  return frag;
}
