// Pure helpers (no DOM): validation rules mirroring SPEC 3, durations, dates.

export const MAX_TAGS = 20;
export const MAX_DESCRIPTION = 500;
export const MAX_VALUE_BYTES = 1 << 20;

const TAG_RE = /^[a-z0-9_-]{1,64}$/;
const WS_RE = /^[a-z0-9-]{1,64}$/;
const SECRET_KEY_RE = /^[A-Za-z_][A-Za-z0-9_]*$/;
const USER_RE = /^[a-z0-9][a-z0-9._-]{0,63}$/;

/** Returns an error message, or '' when the tag is valid. */
export function validateTag(tag) {
  if (!TAG_RE.test(tag)) return 'Tags may only contain a-z, 0-9, "-" and "_" (1-64 characters).';
  return '';
}

export function validateWorkspaceName(name) {
  if (!WS_RE.test(name)) return 'Use 1-64 lowercase letters, digits or "-".';
  return '';
}

export function validateUserName(name) {
  if (!USER_RE.test(name)) return 'Use lowercase letters, digits, ".", "_" or "-", starting with a letter or digit (max 64).';
  return '';
}

/** Secrets need an env-var name; notes use a free title (1-200 chars, no "/"). */
export function validateItemKey(key, type) {
  if (type === 'note') {
    const n = [...key].length;
    if (n < 1 || n > 200) return 'A note title must be 1-200 characters.';
    if (key.includes('/')) return 'A note title must not contain "/".';
    // eslint-disable-next-line no-control-regex
    if (/[\u0000-\u001f\u007f-\u009f]/.test(key)) return 'A note title must not contain control characters.';
    return '';
  }
  if (key.length < 1 || key.length > 256 || !SECRET_KEY_RE.test(key)) {
    return 'A secret key must be a valid environment variable name: letters, digits and "_", not starting with a digit.';
  }
  return '';
}

/**
 * Parses a Go-style duration ("15m", "1h30m", "900s", "1.5h", "250ms") into milliseconds.
 * Returns NaN when it is not a valid duration. "0" is 0.
 */
export function parseDuration(s) {
  if (typeof s !== 'string') return NaN;
  s = s.trim();
  if (s === '0') return 0;
  if (!/^(?:\d+(?:\.\d+)?(?:ns|us|µs|μs|ms|s|m|h))+$/.test(s)) return NaN;
  const unit = { ns: 1e-6, us: 1e-3, 'µs': 1e-3, 'μs': 1e-3, ms: 1, s: 1000, m: 60000, h: 3600000 };
  let total = 0;
  for (const m of s.matchAll(/(\d+(?:\.\d+)?)(ns|us|µs|μs|ms|s|m|h)/g)) total += parseFloat(m[1]) * unit[m[2]];
  return Math.round(total);
}

/** "15m", "1h30m", "45s" style text from milliseconds, for display. */
export function formatDuration(ms) {
  if (!Number.isFinite(ms) || ms <= 0) return '0s';
  let s = Math.round(ms / 1000);
  const h = Math.floor(s / 3600);
  s -= h * 3600;
  const m = Math.floor(s / 60);
  s -= m * 60;
  return (h ? h + 'h' : '') + (m ? m + 'm' : '') + (s || (!h && !m) ? s + 's' : '');
}

/** A <input type=date> value ("2026-12-31") to an RFC 3339 instant: end of that day, local time. */
export function dateInputToISO(v) {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(v)) return null;
  const [y, m, d] = v.split('-').map(Number);
  const dt = new Date(y, m - 1, d, 23, 59, 59);
  if (Number.isNaN(dt.getTime()) || dt.getDate() !== d) return null;
  return dt.toISOString();
}

/** RFC 3339 instant to the local "YYYY-MM-DD" for <input type=date>; '' for null/invalid. */
export function isoToDateInput(iso) {
  if (!iso) return '';
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return '';
  const p = (n) => String(n).padStart(2, '0');
  return `${dt.getFullYear()}-${p(dt.getMonth() + 1)}-${p(dt.getDate())}`;
}

export function isExpired(item, now = Date.now()) {
  if (item.expired) return true;
  if (!item.expires_at) return false;
  const t = Date.parse(item.expires_at);
  return !Number.isNaN(t) && t <= now;
}

export function formatDateTime(iso) {
  if (!iso) return '';
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return '';
  return dt.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
}

export function formatDate(iso) {
  if (!iso) return '';
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return '';
  return dt.toLocaleDateString(undefined, { dateStyle: 'medium' });
}

/** "5 minutes ago", "in 3 hours", "just now". */
export function relativeTime(iso, now = Date.now()) {
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return '';
  const diff = Math.round((t - now) / 1000);
  const abs = Math.abs(diff);
  if (abs < 45) return 'just now';
  const units = [['day', 86400], ['hour', 3600], ['minute', 60]];
  for (const [name, secs] of units) {
    if (abs >= secs) {
      const n = Math.round(abs / secs);
      const label = `${n} ${name}${n === 1 ? '' : 's'}`;
      return diff < 0 ? `${label} ago` : `in ${label}`;
    }
  }
  return 'just now';
}

/** Strips a leading "v" so "v1.0.0" and "1.0.0" both display as "1.0.0". */
export function cleanVersion(v) {
  return String(v || '').replace(/^v/i, '');
}
