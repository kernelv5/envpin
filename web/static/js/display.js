// Display sanitising for strings an attacker or a careless user controls (keys, usernames,
// token labels, audit details, file names). They are always inserted with textContent, so they
// can never become markup; this additionally removes characters that can disguise text:
// control characters, bidirectional overrides/isolates and zero-width characters.

// eslint-disable-next-line no-control-regex
const HIDDEN = /[\u0000-\u001f\u007f-\u009f\u061c\u200b-\u200f\u2028-\u202e\u2060-\u2069\ufeff]/g;

/** Replaces hidden/control characters with U+FFFD and clips the text to max characters. */
export function displayText(s, max = 0) {
  let out = String(s ?? '').replace(HIDDEN, '\ufffd');
  if (max > 0) {
    const chars = [...out];
    if (chars.length > max) out = chars.slice(0, max).join('') + '…';
  }
  return out;
}
