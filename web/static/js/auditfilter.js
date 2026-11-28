// Audit log filters (no DOM): validation, the request query, the URL form and paging.
// Server rules: internal/api/audit_query.go (parameters up to 256 bytes, "action" may end in
// one "*", result ok|denied|error, limit 1..1000, until not before since).

export const AUDIT_DEFAULT_LIMIT = 200;
export const AUDIT_MAX_LIMIT = 1000;
export const AUDIT_MAX_PARAM = 256;

export const RESULTS = ['ok', 'denied', 'error'];

/** Actions the server records, offered as suggestions (any text is allowed). */
export const KNOWN_ACTIONS = [
  'login', 'logout', 'read', 'reveal', 'write', 'delete', 'history', 'rollback', 'env.load', 'import', 'export',
  'backup', 'restore', 'settings', 'audit', 'token.create', 'token.revoke', 'user.create', 'user.delete', 'user.password',
  'grant', 'revoke', 'workspace.create', 'workspace.delete',
  'token.*', 'user.*', 'workspace.*', 'mcp.*',
];

const TEXT_FIELDS = ['user', 'token', 'workspace', 'key', 'action'];
const FIELD_LABEL = { user: 'User', token: 'Token', workspace: 'Workspace', key: 'Key', action: 'Action' };

export function emptyFilters() {
  return { user: '', token: '', workspace: '', key: '', action: '', result: '', since: '', until: '', limit: AUDIT_DEFAULT_LIMIT };
}

function parseDay(v) {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(v)) return null;
  const [y, m, d] = v.split('-').map(Number);
  const dt = new Date(y, m - 1, d, 0, 0, 0, 0);
  if (Number.isNaN(dt.getTime()) || dt.getFullYear() !== y || dt.getMonth() !== m - 1 || dt.getDate() !== d) return null;
  return dt;
}

/** A date input value ("2026-11-25") to the start of that day in local time, as an RFC 3339 instant. */
export function dayStartISO(v) {
  const dt = parseDay(v);
  return dt ? dt.toISOString() : null;
}

/** A date input value to the last millisecond of that day in local time, as an RFC 3339 instant. */
export function dayEndISO(v) {
  const dt = parseDay(v);
  if (!dt) return null;
  dt.setDate(dt.getDate() + 1);
  return new Date(dt.getTime() - 1).toISOString();
}

function byteLength(s) {
  return new TextEncoder().encode(s).length;
}

/** Returns {field: message} for every invalid filter; an empty object means the filters are fine. */
export function validateFilters(f) {
  const errors = {};
  for (const k of TEXT_FIELDS) {
    const v = String(f[k] ?? '').trim();
    if (byteLength(v) > AUDIT_MAX_PARAM) errors[k] = FIELD_LABEL[k] + ' is too long (at most 256 bytes).';
  }
  const action = String(f.action ?? '').trim();
  if (!errors.action && action.replace(/\*$/, '').includes('*')) errors.action = 'A * is only allowed at the end, for example mcp.*';
  if (f.result && !RESULTS.includes(f.result)) errors.result = 'Choose ok, denied or error.';
  const since = String(f.since ?? '');
  const until = String(f.until ?? '');
  if (since && !parseDay(since)) errors.since = 'Enter a valid date.';
  if (until && !parseDay(until)) errors.until = 'Enter a valid date.';
  if (!errors.since && !errors.until && since && until && until < since) errors.until = 'The end date is before the start date.';
  if (f.limit !== '' && f.limit !== undefined) {
    const n = Number(f.limit);
    if (!Number.isInteger(n) || n < 1 || n > AUDIT_MAX_LIMIT) errors.limit = `Enter a whole number from 1 to ${AUDIT_MAX_LIMIT}.`;
  }
  return errors;
}

/**
 * Filters to the query of GET /audit (empty fields are left out). Dates become local-day
 * boundaries. `until` overrides the end date (the paging cursor, an RFC 3339 time).
 */
export function filtersToQuery(f, { until } = {}) {
  const q = {};
  for (const k of TEXT_FIELDS) {
    const v = String(f[k] ?? '').trim();
    if (v) q[k] = v;
  }
  if (f.result) q.result = f.result;
  const since = f.since ? dayStartISO(f.since) : null;
  if (since) q.since = since;
  const end = until || (f.until ? dayEndISO(f.until) : null);
  if (end) q.until = end;
  const n = Number(f.limit);
  q.limit = Number.isInteger(n) && n >= 1 ? Math.min(n, AUDIT_MAX_LIMIT) : AUDIT_DEFAULT_LIMIT;
  return q;
}

/** Filters to the query part of the page URL (only what differs from the default). */
export function filtersToUrl(f) {
  const q = {};
  for (const k of [...TEXT_FIELDS, 'result', 'since', 'until']) {
    const v = String(f[k] ?? '').trim();
    if (v) q[k] = v;
  }
  if (Number(f.limit) && Number(f.limit) !== AUDIT_DEFAULT_LIMIT) q.limit = String(f.limit);
  return q;
}

/** The page URL's query (URLSearchParams) back to filters. Unknown or invalid values are dropped. */
export function filtersFromUrl(params) {
  const f = emptyFilters();
  for (const k of [...TEXT_FIELDS, 'since', 'until']) f[k] = params.get(k) || '';
  const res = params.get('result') || '';
  f.result = RESULTS.includes(res) ? res : '';
  const n = Number(params.get('limit'));
  if (Number.isInteger(n) && n >= 1 && n <= AUDIT_MAX_LIMIT) f.limit = n;
  if (f.since && !parseDay(f.since)) f.since = '';
  if (f.until && !parseDay(f.until)) f.until = '';
  return f;
}

const TIME_RE = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(\.\d+)?(Z|[+-]\d{2}:\d{2})$/;

/** An RFC 3339 time moved by deltaNs nanoseconds, as UTC with nanosecond precision; null if not parseable. */
export function shiftTime(iso, deltaNs) {
  const m = TIME_RE.exec(String(iso || ''));
  if (!m) return null;
  const sec = Date.parse(m[1] + m[3]);
  if (Number.isNaN(sec)) return null;
  const frac = BigInt((m[2] || '.').slice(1).padEnd(9, '0').slice(0, 9) || '0');
  const total = BigInt(Math.floor(sec / 1000)) * 1000000000n + frac + BigInt(deltaNs);
  const secs = total / 1000000000n;
  const nanos = total % 1000000000n;
  const base = new Date(Number(secs) * 1000).toISOString().slice(0, 19);
  return base + '.' + nanos.toString().padStart(9, '0') + 'Z';
}

/**
 * Appends a page to the events already shown without repeating any (the cursor time itself is
 * included in the next page). Returns {events, added}.
 */
export function mergePage(events, page) {
  const seen = new Set(events.map((e) => e.id));
  const fresh = [];
  for (const e of page) {
    if (seen.has(e.id)) continue;
    seen.add(e.id);
    fresh.push(e);
  }
  return { events: events.concat(fresh), added: fresh.length };
}

/** The cursor for the next page: the time of the last (oldest) event shown, or null. */
export function nextCursor(events) {
  const last = events[events.length - 1];
  return last && last.time ? String(last.time) : null;
}
