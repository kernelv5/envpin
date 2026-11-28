// REST client for /api/v1. Auth is a HttpOnly session cookie (invisible to JS) plus the CSRF
// token from SessionInfo, sent as X-CSRF-Token on every non-GET request. The CSRF token
// lives only in memory.

const BASE = '/api/v1';

export class ApiError extends Error {
  constructor(status, code, message) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
  }
}

/** Text to show a person for an error. 403 is always the plain "no access" message. */
export function errorMessage(err) {
  if (err instanceof ApiError) {
    if (err.status === 403) return "You don't have access";
    if (err.status === 401) return 'Your session has expired. Please sign in again.';
    return err.message || 'Request failed (' + err.status + ')';
  }
  return (err && err.message) || 'Something went wrong';
}

let csrfToken = '';
let lastRequest = 0;
let onUnauthorized = () => {};

/** Time (ms since epoch) of the most recent request sent, used to schedule session keepalives. */
export function lastRequestAt() {
  return lastRequest;
}
export function setCSRF(token) {
  csrfToken = token || '';
}
export function clearCSRF() {
  csrfToken = '';
}
export function setUnauthorizedHandler(fn) {
  onUnauthorized = fn;
}

function seg(s) {
  return encodeURIComponent(s);
}

function buildQuery(query) {
  if (!query) return '';
  const qs = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) {
    if (Array.isArray(v)) v.forEach((x) => qs.append(k, x));
    else if (v !== undefined && v !== null && v !== '' && v !== false) qs.append(k, v === true ? 'true' : String(v));
  }
  const s = qs.toString();
  return s ? '?' + s : '';
}

/**
 * request(method, path, {body, rawBody, contentType, headers, query, noAuthRedirect, raw}) -> parsed
 * JSON (or null for 204; the Response when raw). body is sent as JSON, rawBody as it is. Throws ApiError. A 401 calls the unauthorized handler (back to the
 * login screen) unless noAuthRedirect is set.
 */
export async function request(method, path, opts = {}) {
  const headers = { Accept: 'application/json' };
  const init = { method, headers, credentials: 'same-origin', cache: 'no-store', redirect: 'error' };
  if (method !== 'GET' && method !== 'HEAD') {
    headers['X-CSRF-Token'] = csrfToken;
    if (opts.rawBody !== undefined) {
      // raw bytes (an uploaded file): sent exactly as they are, never re-encoded
      headers['Content-Type'] = opts.contentType || 'application/octet-stream';
      init.body = opts.rawBody;
    } else if (opts.body !== undefined) {
      headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(opts.body);
    }
  }
  if (opts.headers) Object.assign(headers, opts.headers);
  let res;
  lastRequest = Date.now();
  try {
    res = await fetch(BASE + path + buildQuery(opts.query), init);
  } catch {
    throw new ApiError(0, 'network', 'Cannot reach the server.');
  }
  if (res.ok) {
    if (opts.raw) return res;
    if (res.status === 204) return null;
    try {
      return await res.json();
    } catch {
      return null;
    }
  }
  let code = '';
  let message = '';
  try {
    const body = await res.json();
    code = body?.error?.code || '';
    message = body?.error?.message || '';
  } catch {
    // non-JSON error body
  }
  const err = new ApiError(res.status, code, message || res.statusText);
  if (res.status === 401 && !opts.noAuthRedirect) onUnauthorized(err);
  throw err;
}

const get = (p, query, o) => request('GET', p, { ...o, query });

export const api = {
  // anonymous / session
  version: () => get('/version', null, { noAuthRedirect: true }),
  login: (username, password) => request('POST', '/auth/login', { body: { username, password }, noAuthRedirect: true }),
  logout: () => request('POST', '/auth/logout', { noAuthRedirect: true }),
  session: () => get('/auth/session', null, { noAuthRedirect: true }),
  // Lightweight request that refreshes the server-side idle timer while the person is active.
  keepalive: () => get('/auth/session'),

  // workspaces
  workspaces: () => get('/workspaces'),
  createWorkspace: (name) => request('POST', '/workspaces', { body: { name } }),
  deleteWorkspace: (name, force) => request('DELETE', '/workspaces/' + seg(name), { query: { force } }),

  // items. Lists are always fetched masked; values come only from getItem(reveal).
  listItems: (ws, { tags, type, search } = {}) =>
    get('/workspaces/' + seg(ws) + '/items', { tag: tags || [], type, search, mask: true }),
  getItem: (ws, key, { reveal } = {}) =>
    get('/workspaces/' + seg(ws) + '/items/' + seg(key), reveal ? { reveal: true } : null),
  putItem: (ws, key, body) => request('PUT', '/workspaces/' + seg(ws) + '/items/' + seg(key), { body }),
  deleteItem: (ws, key) => request('DELETE', '/workspaces/' + seg(ws) + '/items/' + seg(key)),
  versions: (ws, key) => get('/workspaces/' + seg(ws) + '/items/' + seg(key) + '/versions', { mask: true }),
  rollback: (ws, key, version) =>
    request('POST', '/workspaces/' + seg(ws) + '/items/' + seg(key) + '/rollback', { body: { version } }),

  // users
  users: () => get('/users'),
  createUser: (body) => request('POST', '/users', { body }),
  deleteUser: (id) => request('DELETE', '/users/' + seg(id)),
  setPassword: (id, password) => request('POST', '/users/' + seg(id) + '/password', { body: { password } }),
  grant: (id, workspace, access) => request('POST', '/users/' + seg(id) + '/grants', { body: { workspace, access } }),
  revoke: (id, workspace) => request('DELETE', '/users/' + seg(id) + '/grants/' + seg(workspace)),

  // tokens
  tokens: () => get('/tokens'),
  createToken: (body) => request('POST', '/tokens', { body }),
  revokeToken: (id) => request('DELETE', '/tokens/' + seg(id)),

  // settings and server info (admin)
  settings: () => get('/settings'),
  putSettings: (body) => request('PUT', '/settings', { body }),
  server: () => get('/server'),

  // import / export (clear text; the UI confirms before an export is downloaded)
  importItems: (ws, bytes, { overwrite, tags, format } = {}) =>
    request('POST', '/workspaces/' + seg(ws) + '/import', { rawBody: bytes, query: { format, overwrite, tag: tags || [] } }),
  /** Resolves to the Response; the caller streams it into a download. */
  exportItems: (ws, { format, tags, type } = {}) =>
    get('/workspaces/' + seg(ws) + '/export', { format, tag: tags || [], type }, { raw: true }),

  // audit log (admin)
  audit: (query) => get('/audit', query),

  // backup and restore (admin). Resolves to the Response for backup; restore answers 204.
  backup: (passphrase) => request('POST', '/backup', { body: { passphrase }, raw: true }),
  restore: (file, passphraseHeader) =>
    request('POST', '/restore', { rawBody: file, headers: { 'X-Backup-Passphrase': passphraseHeader } }),
};
