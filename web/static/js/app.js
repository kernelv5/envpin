// App entry: boot, login/lock handling, shell layout (header, nav, footer) and view routing.

import { h, icon, iconButton } from './dom.js';
import { api, setCSRF, clearCSRF, setUnauthorizedHandler, errorMessage, lastRequestAt } from './api.js';
import { state, hooks, wipeState, isAdmin, formsOpen } from './state.js';
import { startRouter, routeHash } from './router.js';
import { createIdleTimer, shouldKeepalive } from './idle.js';
import { flushPendingClear } from './clipboard.js';
import { closeAllDialogs, banner, toast } from './ui.js';
import { reauthDialog } from './reauth.js';
import { parseDuration, formatDuration, cleanVersion } from './util.js';
import { currentTheme, toggleTheme } from './theme.js';
import { refreshWorkspaces, onWorkspacesChanged } from './workspaces-store.js';
import { mountLogin } from './views/login.js';
import { mountItemList } from './views/itemlist.js';
import { mountItemEditor } from './views/editor.js';
import { mountNoteEditor } from './views/noteeditor.js';
import { mountWorkspaces } from './views/workspaces.js';
import { mountUsers } from './views/users.js';
import { mountTokens } from './views/tokens.js';
import { mountSettings } from './views/settings.js';
import { mountImportExport } from './views/importexport.js';
import { mountAudit } from './views/audit.js';
import { mountBackup } from './views/backup.js';

const DEFAULT_IDLE_MS = 15 * 60 * 1000;

const VIEWS = {
  items: (c, ctx) => mountItemList(c, ctx, 'items'),
  'item-new': mountItemEditor,
  'item-edit': mountItemEditor,
  notes: (c, ctx) => mountItemList(c, ctx, 'notes'),
  'note-new': mountNoteEditor,
  'note-edit': mountNoteEditor,
  'import-export': mountImportExport,
  workspaces: mountWorkspaces,
  users: mountUsers,
  tokens: mountTokens,
  audit: mountAudit,
  settings: mountSettings,
  backup: mountBackup,
};

const TITLES = {
  items: 'Items', 'item-new': 'New item', 'item-edit': 'Edit item', notes: 'Notes', 'note-new': 'New note', 'note-edit': 'Edit note',
  'import-export': 'Import / export', workspaces: 'Workspaces', users: 'Users', tokens: 'Tokens', audit: 'Audit log',
  settings: 'Settings', backup: 'Backup / restore',
};

// Which nav entry is highlighted for each route.
const NAV_FOR = { 'item-new': 'items', 'item-edit': 'items', 'note-new': 'notes', 'note-edit': 'notes' };

const root = document.getElementById('root');
let shell = null; // {main, navLinks, wsSelect, themeBtn}
let viewCleanup = null;
let stopRouter = null;
let idle = null;
let locking = false;
let keepaliveTimer = null;
let lastActivity = 0;

const KEEPALIVE_MAX_MS = 60 * 1000; // at most one keepalive per minute
const KEEPALIVE_TICK_MS = 5000;

// ---------------------------------------------------------------- footer

async function loadVersion() {
  const el = document.getElementById('footer-text');
  try {
    const v = await api.version();
    state.serverVersion = v.server;
    el.textContent = 'ep server v' + cleanVersion(v.server);
  } catch {
    el.textContent = 'ep server';
  }
}

// ---------------------------------------------------------------- login / lock

function showLogin(message) {
  shell = null;
  mountLogin(root, {
    message,
    onSuccess: (session) => onLoggedIn(session),
  });
}

function stopView() {
  if (viewCleanup) {
    try {
      viewCleanup();
    } catch {
      // ignore errors while tearing down
    }
    viewCleanup = null;
  }
}

/** Wipes everything held in the browser and returns to the login screen. */
function lock(message, { callLogout = true } = {}) {
  if (locking) return;
  locking = true;
  try {
    // Send the logout first: the request is built synchronously, so it still carries the CSRF
    // token that wipeState()/clearCSRF() below drop.
    if (callLogout) api.logout().catch(() => {});
    if (idle) idle.stop();
    stopKeepalive();
    if (stopRouter) stopRouter();
    stopRouter = null;
    stopView();
    closeAllDialogs();
    flushPendingClear();
    wipeState();
    clearCSRF();
    root.replaceChildren();
    showLogin(message);
  } finally {
    locking = false;
  }
}

async function refreshSession() {
  const info = await api.session();
  state.session = info;
  setCSRF(info.csrf_token);
  const ms = parseDuration(info.idle_timeout);
  if (idle && ms > 0) idle.setTimeoutMs(ms);
}

async function onLoggedIn(session) {
  state.session = session;
  setCSRF(session.csrf_token);
  let idleMs = parseDuration(session.idle_timeout);
  if (!(idleMs > 0)) idleMs = DEFAULT_IDLE_MS;

  try {
    await refreshWorkspaces();
  } catch (e) {
    if (state.session) {
      // a 401 has already sent us to the login screen; anything else is shown here
      root.replaceChildren(h('main', { class: 'login-wrap' }, h('div', { class: 'login-card' }, banner(errorMessage(e)),
        h('button', { type: 'button', class: 'btn', on: { click: () => lock('') } }, 'Back to sign in'))));
    }
    return;
  }
  if (isAdmin()) {
    try {
      const s = await api.settings();
      const ms = parseDuration(s.clipboard_clear);
      if (Number.isFinite(ms)) state.clipboardClearMs = ms;
    } catch {
      // keep the default
    }
  }

  buildShell();
  idle = createIdleTimer({
    timeoutMs: idleMs,
    // read the current timeout at expiry: it may have been changed in Settings since login
    onExpire: () => lock(`Locked after ${formatDuration(idle.getTimeoutMs())} of inactivity. Sign in to continue.`),
  });
  idle.start();
  startKeepalive();
  stopRouter = startRouter(onRoute);
}

// Activity resets the idle timer; coming back to a hidden tab re-checks at once.
function onActivity() {
  lastActivity = Date.now();
  if (idle) idle.reset();
}
for (const ev of ['mousemove', 'mousedown', 'keydown', 'wheel', 'touchstart', 'scroll', 'click']) {
  window.addEventListener(ev, onActivity, { passive: true, capture: true });
}
document.addEventListener('visibilitychange', () => {
  if (!document.hidden && idle && state.session) idle.check();
});

// Keepalive: the server's idle clock only moves on API requests, the UI's on mouse/keyboard
// activity. While the person is active (and nothing else was sent for a while) a tiny
// GET /auth/session keeps the two in step, so a long edit never ends in a 401 on Save.
// The interval is at most a minute, and shorter when the configured timeout is short.
function startKeepalive() {
  stopKeepalive();
  keepaliveTimer = setInterval(keepaliveTick, KEEPALIVE_TICK_MS);
}

function stopKeepalive() {
  if (keepaliveTimer !== null) clearInterval(keepaliveTimer);
  keepaliveTimer = null;
}

function keepaliveTick() {
  if (!state.session || locking || !idle) return;
  if (!shouldKeepalive({ now: Date.now(), lastActivity, lastRequest: lastRequestAt(), timeoutMs: idle.getTimeoutMs(), maxMs: KEEPALIVE_MAX_MS })) return;
  api.keepalive().then((info) => {
    const ms = parseDuration(info.idle_timeout);
    if (ms > 0 && ms !== idle.getTimeoutMs()) idle.setTimeoutMs(ms);
  }).catch(() => {}); // a 401 is handled by the unauthorized handler
}

// ---------------------------------------------------------------- shell

function defaultWorkspace() {
  const names = state.workspaces.map((w) => w.name);
  if (names.includes(state.workspace)) return state.workspace;
  if (names.includes('default')) return 'default';
  return names[0] || '';
}

function navItems() {
  const ws = state.workspace || defaultWorkspace();
  const items = [];
  if (ws) {
    items.push(['items', 'Items', 'key', routeHash('items', { ws })]);
    items.push(['notes', 'Notes', 'note', routeHash('notes', { ws })]);
    items.push(['import-export', 'Import / export', 'upload', routeHash('import-export', { ws })]);
  }
  items.push(['workspaces', 'Workspaces', 'folder', routeHash('workspaces')]);
  if (isAdmin()) items.push(['users', 'Users', 'users', routeHash('users')]);
  items.push(['tokens', 'Tokens', 'token', routeHash('tokens')]);
  if (isAdmin()) items.push(['audit', 'Audit log', 'list', routeHash('audit')]);
  items.push(['settings', 'Settings', 'settings', routeHash('settings')]);
  if (isAdmin()) items.push(['backup', 'Backup / restore', 'database', routeHash('backup')]);
  return items;
}

function buildShell() {
  const wsSelect = h('select', { id: 'ws-select', 'aria-label': 'Workspace', on: { change: onWorkspaceSwitch } });
  const themeBtn = iconButton('moon', 'Switch theme', () => {
    toggleTheme();
    updateThemeBtn();
  });
  const user = state.session.user;
  const header = h('header', { class: 'app-header' },
    h('a', { class: 'brand', href: routeHash('workspaces'), 'aria-label': 'envpin home' }, h('span', { class: 'logo', 'aria-hidden': 'true' }), h('span', { class: 'brand-name' }, 'envpin')),
    h('div', { class: 'ws-switch' }, h('label', { for: 'ws-select' }, 'Workspace'), wsSelect),
    h('div', { class: 'spacer' }),
    themeBtn,
    h('span', { class: 'user-chip', title: 'Signed in as ' + user.name }, h('span', { class: 'user-name' }, user.name), h('span', { class: 'badge' + (user.role === 'admin' ? ' warn' : '') }, user.role)),
    h('button', { type: 'button', class: 'btn btn-sm', 'aria-label': 'Sign out', on: { click: () => lock('You signed out.') } }, icon('lock', 14), 'Sign out'));
  const nav = h('nav', { class: 'side-nav', 'aria-label': 'Main' });
  const main = h('main', { class: 'main', id: 'main', tabindex: '-1' });
  root.replaceChildren(h('div', { class: 'shell' }, header, h('div', { class: 'shell-body' }, nav, main)));
  shell = { main, nav, wsSelect, themeBtn, navLinks: new Map() };
  updateThemeBtn();
  renderWorkspaceSelect();
}

onWorkspacesChanged(() => {
  if (shell) {
    renderWorkspaceSelect();
    renderNav(shell.activeNav);
  }
});

function updateThemeBtn() {
  if (!shell) return;
  const dark = currentTheme() === 'dark';
  const label = dark ? 'Switch to light theme' : 'Switch to dark theme';
  shell.themeBtn.replaceChildren(icon(dark ? 'sun' : 'moon'));
  shell.themeBtn.setAttribute('aria-label', label);
  shell.themeBtn.setAttribute('title', label);
}

function renderWorkspaceSelect() {
  const sel = shell.wsSelect;
  const names = state.workspaces.map((w) => w.name);
  sel.replaceChildren(...names.map((n) => h('option', { value: n }, n)));
  sel.value = names.includes(state.workspace) ? state.workspace : '';
  sel.disabled = names.length === 0;
}

function renderNav(active) {
  if (!shell) return;
  shell.activeNav = active;
  shell.nav.replaceChildren(...navItems().map(([name, label, ic, href]) => h('a', {
    class: 'nav-link', href, 'aria-current': name === active ? 'page' : null,
  }, icon(ic, 18), h('span', null, label))));
}

function onWorkspaceSwitch(e) {
  const ws = e.target.value;
  if (!ws) return;
  state.workspace = ws;
  const cur = location.hash;
  const section = /\/notes(\/|\?|$)/.test(cur) ? 'notes' : /\/import-export/.test(cur) ? 'import-export' : 'items';
  location.hash = routeHash(section, { ws });
}

// ---------------------------------------------------------------- routing

function onRoute({ path, query, route }) {
  if (!state.session || !shell) return;
  stopView();
  if (!route) {
    const ws = defaultWorkspace();
    location.replace(ws ? routeHash('items', { ws }) : routeHash('workspaces'));
    return;
  }
  if (route.params.ws) state.workspace = route.params.ws;
  renderWorkspaceSelect();
  renderNav(NAV_FOR[route.name] || route.name);
  document.title = (TITLES[route.name] || 'envpin') + ' · envpin';
  const view = VIEWS[route.name];
  shell.main.replaceChildren();
  try {
    const cleanup = view(shell.main, { route, query, path });
    viewCleanup = typeof cleanup === 'function' ? cleanup : null;
  } catch (e) {
    shell.main.replaceChildren(banner(errorMessage(e)));
  }
  window.scrollTo(0, 0);
}

// ---------------------------------------------------------------- boot

async function boot() {
  hooks.refreshSession = refreshSession;
  hooks.lock = (message) => lock(message, { callLogout: false });
  setUnauthorizedHandler(() => {
    if (!state.session) return;
    if (formsOpen() > 0) {
      // an editor holds unsaved input: keep it in memory and ask for a login over the page
      reauthDialog().then((ok) => {
        if (ok) toast('Signed in again. Repeat your action (for example press Save).', 'success');
      });
      return;
    }
    lock('Your session has expired. Please sign in again.', { callLogout: false });
  });
  loadVersion();
  let session;
  try {
    session = await api.session();
  } catch (e) {
    if (e.status === 401) return showLogin();
    root.replaceChildren(h('main', { class: 'login-wrap' }, h('div', { class: 'login-card' },
      banner(errorMessage(e)), h('button', { type: 'button', class: 'btn', on: { click: boot } }, 'Retry'))));
    return;
  }
  await onLoggedIn(session);
}

boot();
