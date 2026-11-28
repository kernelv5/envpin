// A small, safe Markdown renderer.
//
// Safety design: the parser produces a plain-data AST that has no "raw HTML" node. The
// renderer builds DOM nodes with createElement/createTextNode only, so every text run is
// inserted as text (escaped by construction). Raw HTML in the source is shown literally.
// Links are limited to http, https and mailto; images are never loaded (shown as links).
//
// Supported: headings, paragraphs, fenced code (with highlighting), blockquotes, nested
// ordered/unordered lists, horizontal rules, **bold**, *italic*, ~~strike~~, `code`, links.

import { highlightToNodes } from './highlight.js';

const MAX_DEPTH = 10; // nesting limit for quotes and inline spans (keeps recursion bounded)
const WINDOW = 1000; // how far ahead to look for a closing delimiter (keeps parsing linear-ish)
export const MAX_PREVIEW_CHARS = 200000;

/** Returns a normalized safe URL for http(s)/mailto, or null for anything else. */
export function safeUrl(u) {
  // Browsers ignore tabs/newlines/control characters inside URLs ("java\tscript:"), so strip
  // them first and only accept what remains if it starts with an allowed scheme.
  // eslint-disable-next-line no-control-regex
  const cleaned = String(u).replace(/[\u0000-\u0020\u007f-\u009f\u200b-\u200f\u2028\u2029\ufeff]/g, '');
  if (/^mailto:[^\s]+$/i.test(cleaned)) return cleaned;
  if (/^https?:\/\/[^/?#]+/i.test(cleaned)) {
    try {
      const p = new URL(cleaned);
      if (p.protocol === 'http:' || p.protocol === 'https:') return p.href;
    } catch {
      return null;
    }
  }
  return null;
}

// ---------------------------------------------------------------- inline

const ESCAPABLE = '\\`*_{}[]()#+-.!~<>|';

function isSpace(ch) {
  return ch === undefined || ch === '' || /\s/.test(ch);
}
function isWordChar(ch) {
  return ch !== undefined && /[\p{L}\p{N}]/u.test(ch);
}

/** Finds the closing delimiter for an emphasis run opened at `start`; -1 if none. */
function findClose(s, delim, from) {
  const limit = Math.min(s.length, from + WINDOW);
  const win = s.slice(from, limit);
  let idx = from;
  for (;;) {
    const p = win.indexOf(delim, idx - from);
    if (p < 0) return -1;
    idx = from + p;
    const before = s[idx - 1];
    const after = s[idx + delim.length];
    let ok = idx > from && !isSpace(before);
    if (ok && delim.length === 1) {
      // a lone * or _ must not be part of a longer run
      if (before === delim || after === delim) ok = false;
    }
    if (ok && delim[0] === '_' && isWordChar(after)) ok = false; // snake_case stays literal
    if (ok) return idx;
    idx += delim.length;
  }
}

function parseLink(s, i, depth) {
  // s[i] === '[' ; returns {end, children, href} or null
  const limit = Math.min(s.length, i + WINDOW);
  let level = 0;
  let j = i;
  for (; j < limit; j++) {
    const c = s[j];
    if (c === '\\') {
      j++;
      continue;
    }
    if (c === '[') level++;
    else if (c === ']') {
      level--;
      if (level === 0) break;
    }
  }
  if (j >= limit || s[j] !== ']' || s[j + 1] !== '(') return null;
  let k = j + 2;
  let paren = 1;
  const lim2 = Math.min(s.length, k + WINDOW);
  for (; k < lim2; k++) {
    if (s[k] === '(') paren++;
    else if (s[k] === ')') {
      paren--;
      if (paren === 0) break;
    }
  }
  if (k >= lim2 || s[k] !== ')') return null;
  const target = s.slice(j + 2, k).trim();
  const url = target.split(/\s+/)[0] || '';
  return {
    end: k + 1,
    text: s.slice(i + 1, j),
    href: safeUrl(url.replace(/^<|>$/g, '')),
  };
}

export function parseInline(s, depth = 0) {
  const out = [];
  let buf = '';
  const flush = () => {
    if (buf) {
      out.push({ t: 'text', v: buf });
      buf = '';
    }
  };
  let i = 0;
  const n = s.length;
  while (i < n) {
    const c = s[i];

    if (c === '\\' && i + 1 < n && ESCAPABLE.includes(s[i + 1])) {
      buf += s[i + 1];
      i += 2;
      continue;
    }
    if (c === '\\' && s[i + 1] === '\n') {
      flush();
      out.push({ t: 'br' });
      i += 2;
      continue;
    }
    if (c === ' ' && s[i + 1] === ' ') {
      const hb = /^ {2,}\n/.exec(s.slice(i, i + 64));
      if (hb) {
        // two or more trailing spaces then newline = hard break
        flush();
        out.push({ t: 'br' });
        i += hb[0].length;
        continue;
      }
    }
    if (c === '`') {
      let k = i;
      while (s[k] === '`') k++;
      const run = s.slice(i, k);
      const win = s.slice(k, Math.min(n, k + WINDOW));
      let from = 0;
      let found = -1;
      for (;;) {
        const p = win.indexOf(run, from);
        if (p < 0) break;
        if (win[p + run.length] === '`') {
          // longer run: skip all of it
          let q = p;
          while (win[q] === '`') q++;
          from = q;
          continue;
        }
        found = p;
        break;
      }
      if (found >= 0) {
        flush();
        let code = win.slice(0, found).replace(/\n/g, ' ');
        if (code.length > 2 && code.startsWith(' ') && code.endsWith(' ')) code = code.slice(1, -1);
        out.push({ t: 'code', v: code });
        i = k + found + run.length;
      } else {
        buf += run;
        i = k;
      }
      continue;
    }
    if (depth < MAX_DEPTH) {
      if (c === '[' || (c === '!' && s[i + 1] === '[')) {
        const image = c === '!';
        const start = image ? i + 1 : i;
        const link = parseLink(s, start, depth);
        if (link) {
          flush();
          let children = parseInline(link.text, depth + 1);
          if (image) children = [{ t: 'text', v: link.text ? link.text : 'image' }];
          out.push({ t: 'link', href: link.href, children });
          i = link.end;
          continue;
        }
      }
      if ((c === '*' || c === '_' || c === '~') && !isSpace(s[i + 1])) {
        let delim = null;
        if (s.startsWith('**', i) || s.startsWith('__', i) || s.startsWith('~~', i)) delim = c + c;
        else if (c !== '~') delim = c;
        const prev = s[i - 1];
        const openOk = delim && !(c === '_' && isWordChar(prev));
        if (openOk) {
          const close = findClose(s, delim, i + delim.length);
          if (close > 0) {
            flush();
            const inner = parseInline(s.slice(i + delim.length, close), depth + 1);
            const t = delim === '~~' ? 'del' : delim.length === 2 ? 'strong' : 'em';
            out.push({ t, children: inner });
            i = close + delim.length;
            continue;
          }
        }
      }
    }
    buf += c;
    i++;
  }
  flush();
  return out;
}

// ---------------------------------------------------------------- blocks

const FENCE_RE = /^ {0,3}(`{3,}|~{3,})[ \t]*([^\s`]*)[^`]*$/;
const HEADING_RE = /^ {0,3}(#{1,6})[ \t]+(.*?)(?:[ \t]+#+)?[ \t]*$/;
const HR_RE = /^ {0,3}([-*_])(?:[ \t]*\1){2,}[ \t]*$/;
const QUOTE_RE = /^ {0,3}> ?(.*)$/;
const LIST_RE = /^( *)([-*+]|\d{1,9}[.)])[ \t]+(.*)$/;

function startsBlock(line) {
  return FENCE_RE.test(line) || HEADING_RE.test(line) || HR_RE.test(line) || QUOTE_RE.test(line) || LIST_RE.test(line);
}

function parseBlocks(lines, depth) {
  const blocks = [];
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    if (line.trim() === '') {
      i++;
      continue;
    }

    let m = FENCE_RE.exec(line);
    if (m) {
      const fence = m[1];
      const body = [];
      i++;
      while (i < lines.length) {
        const t = lines[i].trim();
        if (t.length >= fence.length && t[0] === fence[0] && /^(`+|~+)$/.test(t) && t.startsWith(fence)) {
          i++;
          break;
        }
        body.push(lines[i]);
        i++;
      }
      blocks.push({ t: 'code', lang: m[2] || '', v: body.join('\n') });
      continue;
    }

    m = HEADING_RE.exec(line);
    if (m) {
      blocks.push({ t: 'h', n: m[1].length, children: parseInline(m[2]) });
      i++;
      continue;
    }

    if (HR_RE.test(line)) {
      blocks.push({ t: 'hr' });
      i++;
      continue;
    }

    if (QUOTE_RE.test(line) && depth < MAX_DEPTH) {
      const inner = [];
      while (i < lines.length) {
        const q = QUOTE_RE.exec(lines[i]);
        if (q) inner.push(q[1]);
        else if (lines[i].trim() !== '' && !startsBlock(lines[i])) inner.push(lines[i]); // lazy continuation
        else break;
        i++;
      }
      blocks.push({ t: 'quote', children: parseBlocks(inner, depth + 1) });
      continue;
    }

    if (LIST_RE.test(line)) {
      const res = parseList(lines, i);
      blocks.push(res.list);
      i = res.next;
      continue;
    }

    // paragraph
    const para = [line];
    i++;
    while (i < lines.length && lines[i].trim() !== '' && !startsBlock(lines[i])) {
      para.push(lines[i]);
      i++;
    }
    blocks.push({ t: 'p', children: parseInline(para.map((l) => l.replace(/^[ \t]+/, '')).join('\n')) });
  }
  return blocks;
}

function parseList(lines, start) {
  const items = []; // {indent, ordered, num, text}
  let i = start;
  while (i < lines.length) {
    const line = lines[i];
    if (line.trim() === '') {
      // a single blank line continues the list only if more list content follows
      let j = i + 1;
      while (j < lines.length && lines[j].trim() === '') j++;
      if (j < lines.length && (LIST_RE.test(lines[j]) || /^ {2,}\S/.test(lines[j])) && j - i <= 2) {
        i = j;
        continue;
      }
      break;
    }
    const m = LIST_RE.exec(line);
    if (m) {
      items.push({ indent: m[1].length, ordered: /\d/.test(m[2]), num: parseInt(m[2], 10), text: m[3] });
      i++;
      continue;
    }
    if (items.length && !startsBlock(line)) {
      items[items.length - 1].text += '\n' + line.trim();
      i++;
      continue;
    }
    break;
  }

  const rootIndent = items[0].indent;
  const newList = (it) => ({ t: 'list', ordered: it.ordered, start: it.ordered ? it.num : 1, items: [] });
  const root = newList(items[0]);
  const stack = [{ indent: rootIndent, list: root }];
  for (const it of items) {
    let top = stack[stack.length - 1];
    if (it.indent > top.indent && top.list.items.length && stack.length < MAX_DEPTH) {
      const parent = top.list.items[top.list.items.length - 1];
      const sub = newList(it);
      parent.sub = parent.sub || [];
      parent.sub.push(sub);
      top = { indent: it.indent, list: sub };
      stack.push(top);
    } else {
      while (stack.length > 1 && it.indent < top.indent) {
        stack.pop();
        top = stack[stack.length - 1];
      }
    }
    top.list.items.push({ children: parseInline(it.text), sub: null });
  }
  return { list: root, next: i };
}

/** parseMarkdown(src) -> block AST (plain data). */
export function parseMarkdown(src) {
  const text = String(src).replace(/\r\n?/g, '\n').replace(/\t/g, '    ');
  return parseBlocks(text.split('\n'), 0);
}

// ---------------------------------------------------------------- rendering

function renderInline(nodes, parent, doc) {
  for (const nd of nodes) {
    switch (nd.t) {
      case 'text':
        parent.appendChild(doc.createTextNode(nd.v));
        break;
      case 'br':
        parent.appendChild(doc.createElement('br'));
        break;
      case 'code': {
        const el = doc.createElement('code');
        el.appendChild(doc.createTextNode(nd.v));
        parent.appendChild(el);
        break;
      }
      case 'strong':
      case 'em':
      case 'del': {
        const el = doc.createElement(nd.t);
        renderInline(nd.children, el, doc);
        parent.appendChild(el);
        break;
      }
      case 'link': {
        if (!nd.href) {
          // unsafe or relative target: keep the text, drop the link
          renderInline(nd.children, parent, doc);
          break;
        }
        const a = doc.createElement('a');
        a.setAttribute('href', nd.href);
        a.setAttribute('rel', 'noopener noreferrer');
        a.setAttribute('target', '_blank');
        renderInline(nd.children, a, doc);
        parent.appendChild(a);
        break;
      }
      default:
        break;
    }
  }
}

function renderList(list, parent, doc) {
  const el = doc.createElement(list.ordered ? 'ol' : 'ul');
  if (list.ordered && list.start !== 1) el.setAttribute('start', String(list.start));
  for (const it of list.items) {
    const li = doc.createElement('li');
    renderInline(it.children, li, doc);
    if (it.sub) for (const s of it.sub) renderList(s, li, doc);
    el.appendChild(li);
  }
  parent.appendChild(el);
}

function renderBlocks(blocks, parent, doc) {
  for (const b of blocks) {
    switch (b.t) {
      case 'p': {
        const el = doc.createElement('p');
        renderInline(b.children, el, doc);
        parent.appendChild(el);
        break;
      }
      case 'h': {
        const el = doc.createElement('h' + b.n);
        renderInline(b.children, el, doc);
        parent.appendChild(el);
        break;
      }
      case 'hr':
        parent.appendChild(doc.createElement('hr'));
        break;
      case 'quote': {
        const el = doc.createElement('blockquote');
        renderBlocks(b.children, el, doc);
        parent.appendChild(el);
        break;
      }
      case 'list':
        renderList(b, parent, doc);
        break;
      case 'code': {
        const pre = doc.createElement('pre');
        const code = doc.createElement('code');
        const lang = b.lang.toLowerCase().replace(/[^a-z0-9+#_-]/g, '');
        if (lang) code.setAttribute('class', 'language-' + lang);
        code.appendChild(highlightToNodes(b.v, lang, doc));
        pre.appendChild(code);
        parent.appendChild(pre);
        break;
      }
      default:
        break;
    }
  }
}

/**
 * renderMarkdown(src, doc) -> DocumentFragment. `doc` is a Document (or a compatible fake in
 * tests). Input beyond MAX_PREVIEW_CHARS is cut off with a notice.
 */
export function renderMarkdown(src, doc = globalThis.document) {
  const frag = doc.createDocumentFragment();
  let text = String(src);
  let truncated = false;
  if (text.length > MAX_PREVIEW_CHARS) {
    text = text.slice(0, MAX_PREVIEW_CHARS);
    truncated = true;
  }
  renderBlocks(parseMarkdown(text), frag, doc);
  if (truncated) {
    const p = doc.createElement('p');
    p.setAttribute('class', 'md-truncated');
    p.appendChild(doc.createTextNode('Preview truncated: the note is longer than ' + MAX_PREVIEW_CHARS + ' characters.'));
    frag.appendChild(p);
  }
  return frag;
}
