// Backup passphrase rules and a strength hint (no DOM). The rules are the server's
// (internal/api/backup.go): 8 to 1024 characters, no leading or trailing white space, no control
// characters (the passphrase travels in an HTTP header on restore, which cannot carry them).

export const MIN_PASSPHRASE = 8;
export const MAX_PASSPHRASE = 1024;

// Go's unicode.IsSpace (what strings.TrimSpace removes) and unicode.IsControl (category Cc).
const EDGE_SPACE = /^[\t-\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]|[\t-\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]$/;
// eslint-disable-next-line no-control-regex
const CONTROL = /[\u0000-\u001f\u007f-\u009f]/;

function shared(p) {
  const n = [...p].length;
  if (n > MAX_PASSPHRASE) return `Use at most ${MAX_PASSPHRASE} characters.`;
  if (EDGE_SPACE.test(p)) return 'The passphrase must not start or end with a space.';
  if (CONTROL.test(p)) return 'The passphrase must not contain control characters (tabs or line breaks).';
  return '';
}

/** Error message for a new backup passphrase, '' when valid. */
export function validateBackupPassphrase(p) {
  p = String(p ?? '');
  if ([...p].length < MIN_PASSPHRASE) return `Use at least ${MIN_PASSPHRASE} characters.`;
  return shared(p);
}

/** Checks for a passphrase typed to restore: any length (it is whatever the backup was made with). */
export function validateRestorePassphrase(p) {
  p = String(p ?? '');
  if (p === '') return 'Enter the passphrase the backup was made with.';
  return shared(p);
}

/**
 * The passphrase as an HTTP header value. Browsers send header characters above U+00FF as an
 * error, and U+0080..U+00FF as Latin-1 bytes; the server reads the raw bytes as UTF-8. So the
 * UTF-8 bytes go out as one character per byte.
 */
export function passphraseHeaderValue(p) {
  let out = '';
  for (const b of new TextEncoder().encode(String(p ?? ''))) out += String.fromCharCode(b);
  return out;
}

const COMMON = ['password', 'passw0rd', '12345678', '123456789', 'qwertyui', 'qwerty123', 'letmein1', 'iloveyou', 'admin123', 'envpin1'];

/**
 * A rough strength hint: {score 0..4, label, bits}. It estimates entropy from the length, the
 * character classes used and repeated characters. It is advice only; the server accepts any
 * passphrase that follows the rules.
 */
export function passphraseStrength(p) {
  p = String(p ?? '');
  const chars = [...p];
  if (chars.length === 0) return { score: 0, label: '', bits: 0 };
  const lower = p.toLowerCase();
  if (COMMON.some((c) => lower.includes(c)) && chars.length < 16) return { score: 1, label: 'Very weak: a common password', bits: 10 };
  let pool = 0;
  if (/[a-z]/.test(p)) pool += 26;
  if (/[A-Z]/.test(p)) pool += 26;
  if (/[0-9]/.test(p)) pool += 10;
  if (/[ -/:-@[-`{-~]/.test(p)) pool += 33;
  if (/[^\u0000-\u007f]/.test(p)) pool += 100;
  if (pool === 0) pool = 10;
  const distinct = new Set(chars).size;
  const effective = distinct + Math.min(chars.length - distinct, distinct) * 0.25; // repeats add little
  const bits = Math.round(effective * Math.log2(pool));
  if (bits < 28) return { score: 1, label: 'Weak', bits };
  if (bits < 45) return { score: 2, label: 'Fair', bits };
  if (bits < 64) return { score: 3, label: 'Good', bits };
  return { score: 4, label: 'Strong', bits };
}
