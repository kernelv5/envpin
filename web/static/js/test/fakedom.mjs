// Minimal DOM stand-in for tests: just enough for markdown.js / highlight.js. toHTML()
// serializes with proper escaping, so tests can assert on what a real browser would parse.

class Node {
  constructor() {
    this.children = [];
  }
  appendChild(c) {
    if (c instanceof Fragment) {
      this.children.push(...c.children);
      c.children = [];
    } else {
      this.children.push(c);
    }
    return c;
  }
}
class Fragment extends Node {}
class Text extends Node {
  constructor(t) {
    super();
    this.text = String(t);
  }
}
class Element extends Node {
  constructor(tag) {
    super();
    this.tag = tag.toLowerCase();
    this.attrs = {};
  }
  setAttribute(k, v) {
    this.attrs[k] = String(v);
  }
}

export const doc = {
  createElement: (t) => new Element(t),
  createTextNode: (t) => new Text(t),
  createDocumentFragment: () => new Fragment(),
};

const esc = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

export function toHTML(n) {
  if (n instanceof Text) return esc(n.text);
  const inner = n.children.map(toHTML).join('');
  if (n instanceof Fragment) return inner;
  const attrs = Object.entries(n.attrs)
    .map(([k, v]) => ` ${k}="${esc(v)}"`)
    .join('');
  return `<${n.tag}${attrs}>${inner}</${n.tag}>`;
}

/** All element tag names in the tree (to prove no unexpected elements exist). */
export function tags(n, acc = new Set()) {
  if (n instanceof Element) acc.add(n.tag);
  for (const c of n.children) tags(c, acc);
  return acc;
}

export function elements(n, tag, acc = []) {
  if (n instanceof Element && n.tag === tag) acc.push(n);
  for (const c of n.children) elements(c, tag, acc);
  return acc;
}
