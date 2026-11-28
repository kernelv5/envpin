// Minimal Chrome DevTools Protocol driver (node built-ins only; node >= 22 has global WebSocket).
import { spawn } from 'node:child_process';
import { mkdtempSync, writeFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

class Conn {
  constructor(url) {
    this.ws = new WebSocket(url);
    this.id = 0;
    this.pending = new Map();
    this.handlers = [];
    this.ready = new Promise((res, rej) => {
      this.ws.addEventListener('open', res);
      this.ws.addEventListener('error', rej);
    });
    this.ws.addEventListener('message', (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && this.pending.has(m.id)) {
        const { res, rej } = this.pending.get(m.id);
        this.pending.delete(m.id);
        m.error ? rej(new Error(m.error.message)) : res(m.result);
      } else if (m.method) {
        for (const h of this.handlers) h(m.method, m.params);
      }
    });
  }
  send(method, params = {}) {
    const id = ++this.id;
    this.ws.send(JSON.stringify({ id, method, params }));
    return new Promise((res, rej) => this.pending.set(id, { res, rej }));
  }
  on(h) { this.handlers.push(h); }
}

export async function launchChrome({ port = 9333, width = 1280, height = 800, chrome } = {}) {
  const exe = chrome || 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
  const dir = mkdtempSync(join(tmpdir(), 'envpin-qa-chrome-'));
  const proc = spawn(exe, [
    '--headless=new', `--remote-debugging-port=${port}`, `--user-data-dir=${dir}`, '--no-first-run',
    '--no-default-browser-check', '--disable-gpu', '--disable-extensions', `--window-size=${width},${height}`, 'about:blank',
  ], { stdio: 'ignore' });
  let version;
  for (let i = 0; i < 60; i++) {
    try { version = await (await fetch(`http://127.0.0.1:${port}/json/version`)).json(); break; } catch { await sleep(250); }
  }
  if (!version) throw new Error('chrome did not start');
  const list = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  const page = list.find((t) => t.type === 'page');
  const browser = new Conn(version.webSocketDebuggerUrl);
  const tab = new Conn(page.webSocketDebuggerUrl);
  await Promise.all([browser.ready, tab.ready]);
  return { proc, dir, browser, tab, port, close() { try { proc.kill(); } catch {} setTimeout(() => { try { rmSync(dir, { recursive: true, force: true }); } catch {} }, 1500); } };
}

/** High level page driver with console/dialog/network capture. */
export class Page {
  constructor(chrome) {
    this.c = chrome;
    this.t = chrome.tab;
    this.console = []; // {type,text}
    this.violations = []; // CSP / security log entries
    this.dialogs = [];
    this.requests = []; // {url,method}
    this.heapChunks = [];
    this.t.on((m, p) => this.onEvent(m, p));
  }
  onEvent(m, p) {
    if (m === 'Runtime.consoleAPICalled') {
      this.console.push({ type: p.type, text: p.args.map((a) => a.value ?? a.description ?? '').join(' ') });
    } else if (m === 'Runtime.exceptionThrown') {
      this.console.push({ type: 'exception', text: p.exceptionDetails.exception?.description || p.exceptionDetails.text });
    } else if (m === 'Log.entryAdded') {
      const e = p.entry;
      this.console.push({ type: 'log-' + e.level, text: e.text + (e.url ? ' @' + e.url : '') });
      if (/content security policy|CSP|Refused to/i.test(e.text)) this.violations.push(e.text);
    } else if (m === 'HeapProfiler.addHeapSnapshotChunk') {
      this.heapChunks.push(p.chunk);
    } else if (m === 'Page.javascriptDialogOpening') {
      this.dialogs.push(p);
      this.t.send('Page.handleJavaScriptDialog', { accept: false }).catch(() => {});
    } else if (m === 'Network.requestWillBeSent') {
      this.requests.push({ url: p.request.url, method: p.request.method });
    } else if (m === 'Security.securityPolicyViolation' || (m === 'Audits.issueAdded' && /ContentSecurityPolicy|Mixed|Cors|Cookie.*Issue/.test(p.issue.code))) {
      this.violations.push(JSON.stringify(p).slice(0, 300));
    }
  }
  async init({ width = 1280, height = 800, mobile = false } = {}) {
    for (const d of ['Page', 'Runtime', 'Log', 'Network', 'DOM']) await this.t.send(d + '.enable');
    await this.t.send('Audits.enable').catch(() => {});
    await this.setViewport(width, height);
  }
  async setViewport(width, height) {
    await this.t.send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile: false });
  }
  async grantClipboard(origin) {
    await this.c.browser.send('Browser.grantPermissions', { origin, permissions: ['clipboardReadWrite', 'clipboardSanitizedWrite'] });
  }
  async goto(url) {
    await this.t.send('Page.navigate', { url });
    await sleep(300);
    await this.waitFor('document.readyState === "complete"');
  }
  async eval(expr) {
    const r = await this.t.send('Runtime.evaluate', { expression: expr, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error('eval error: ' + (r.exceptionDetails.exception?.description || r.exceptionDetails.text) + '\n' + expr.slice(0, 200));
    return r.result.value;
  }
  async waitFor(expr, timeout = 8000) {
    const end = Date.now() + timeout;
    let last;
    while (Date.now() < end) {
      try { last = await this.eval(expr); if (last) return last; } catch (e) { last = e.message; }
      await sleep(100);
    }
    throw new Error('timeout waiting for: ' + expr.slice(0, 160) + ' (last=' + String(last).slice(0, 100) + ')');
  }
  /** JS expression that finds an element: sel (css), optional text (substring of textContent/aria-label), optional within (css) */
  findExpr(sel, text, within) {
    return `(() => { const root = ${within ? `document.querySelector(${JSON.stringify(within)})` : 'document'}; if (!root) return null;
      let els = [...root.querySelectorAll(${JSON.stringify(sel)})].filter(e => { const r = e.getBoundingClientRect(); return r.width > 0 && r.height > 0; });
      ${text ? `const t = ${JSON.stringify(text)}; els = els.filter(e => (e.textContent || '').includes(t) || (e.getAttribute('aria-label') || '').includes(t) || (e.value || '') === t || (e.getAttribute('title')||'').includes(t));` : ''}
      return els[0] || null; })()`;
  }
  async exists(sel, text, within) {
    return this.eval(`!!${this.findExpr(sel, text, within)}`);
  }
  async wait(sel, text, within, timeout = 8000) {
    await this.waitFor(`!!${this.findExpr(sel, text, within)}`, timeout);
  }
  async waitGone(sel, text, within, timeout = 8000) {
    await this.waitFor(`!${this.findExpr(sel, text, within)}`, timeout);
  }
  /** Real mouse click at the centre of the element (fails when covered). */
  async click(sel, text, within) {
    await this.wait(sel, text, within);
    let pt;
    for (let i = 0; i < 60; i++) {
      pt = await this.eval(`(() => { const e = ${this.findExpr(sel, text, within)}; e.scrollIntoView({block:'center', inline:'center'});
        const r = e.getBoundingClientRect(); const x = r.left + r.width/2, y = r.top + r.height/2;
        const top = document.elementFromPoint(x, y); return { x, y, ok: top === e || e.contains(top) || (top && top.contains(e)), top: top ? top.tagName + '.' + top.className : null }; })()`);
      // a transient toast may sit on top for a few seconds; wait it out (recorded in this.toastCovers)
      if (!pt.ok && /toast/.test(pt.top || '')) { this.toastCovers = (this.toastCovers || 0) + 1; await sleep(100); continue; }
      break;
    }
    if (!pt.ok) throw new Error(`click target covered: ${sel} ${text || ''} by ${pt.top}`);
    for (const type of ['mouseMoved', 'mousePressed', 'mouseReleased']) {
      await this.t.send('Input.dispatchMouseEvent', { type, x: pt.x, y: pt.y, button: 'left', clickCount: 1, buttons: type === 'mousePressed' ? 1 : 0 });
    }
    await sleep(120);
  }
  async focus(sel, text, within) {
    await this.wait(sel, text, within);
    await this.eval(`(() => { const e = ${this.findExpr(sel, text, within)}; e.scrollIntoView({block:'center'}); e.focus(); if (e.select && e.tagName !== 'SELECT') e.select(); return true; })()`);
  }
  /** Replaces the contents of an input via real text insertion. */
  async type(sel, text, { within, append = false } = {}) {
    await this.focus(sel, null, within);
    if (!append) await this.t.send('Input.dispatchKeyEvent', { type: 'keyDown', key: 'Delete', code: 'Delete', windowsVirtualKeyCode: 46 }).catch(() => {});
    if (text) await this.t.send('Input.insertText', { text });
    await sleep(60);
  }
  async key(key, { text } = {}) {
    const codes = { Enter: 13, Tab: 9, Backspace: 8, Escape: 27, ',': 188 };
    const vk = codes[key];
    await this.t.send('Input.dispatchKeyEvent', { type: 'keyDown', key, code: key, windowsVirtualKeyCode: vk, text: text ?? (key === 'Enter' ? '\r' : key === ',' ? ',' : undefined) });
    await this.t.send('Input.dispatchKeyEvent', { type: 'keyUp', key, code: key, windowsVirtualKeyCode: vk });
    await sleep(80);
  }
  async select(sel, value, within) {
    await this.wait(sel, null, within);
    await this.eval(`(() => { const e = ${this.findExpr(sel, null, within)}; e.value = ${JSON.stringify(value)}; e.dispatchEvent(new Event('change', {bubbles:true})); return e.value; })()`);
    await sleep(100);
  }
  async setChecked(sel, checked, within) {
    const cur = await this.eval(`${this.findExpr(sel, null, within)}.checked`);
    if (cur !== checked) await this.eval(`${this.findExpr(sel, null, within)}.closest('label').setAttribute('data-qa-click','1')`).then(() => this.click('[data-qa-click="1"]')).then(() => this.eval(`document.querySelectorAll('[data-qa-click]').forEach(e => e.removeAttribute('data-qa-click'))`));
  }
  async text(sel = 'body') { return this.eval(`document.querySelector(${JSON.stringify(sel)})?.innerText ?? ''`); }
  async screenshot(file) {
    const r = await this.t.send('Page.captureScreenshot', { format: 'png', captureBeyondViewport: false });
    writeFileSync(file, Buffer.from(r.data, 'base64'));
  }
  /** Takes a V8 heap snapshot (after a GC) and reports, for each needle, whether it occurs in any heap string. */
  async heapHas(needles) {
    this.heapChunks = [];
    await this.t.send('HeapProfiler.enable');
    await this.t.send('HeapProfiler.collectGarbage');
    await this.t.send('HeapProfiler.takeHeapSnapshot', { reportProgress: false });
    const text = this.heapChunks.join('');
    this.heapChunks = [];
    return needles.map((n) => text.includes(n));
  }
  async cookies() {
    return (await this.t.send('Network.getAllCookies')).cookies;
  }
}
