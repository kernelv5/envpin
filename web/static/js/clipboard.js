// Clipboard copy with automatic clearing. Values are held only in a closure for the duration
// of the timer and are dropped when it fires or when the session locks.

export const DEFAULT_CLEAR_MS = 20000;

let pending = null; // {text, timer, clipboard}

/**
 * Best-effort clear: if the clipboard still holds `text` (or we are not allowed to read it),
 * overwrite it with "". If it holds something else, leave it alone.
 */
export async function clearIfUnchanged(clipboard, text) {
  let current = text;
  try {
    current = await clipboard.readText();
  } catch {
    // readText denied or unsupported: clear anyway
  }
  if (current === text) {
    try {
      await clipboard.writeText('');
    } catch {
      // nothing more we can do
    }
  }
}

/**
 * copyWithAutoClear(text, ms) -> Promise<void>. Rejects if the clipboard cannot be written.
 * A later copy replaces any pending clear (the clipboard then holds the newer value).
 */
export async function copyWithAutoClear(text, ms = DEFAULT_CLEAR_MS, deps = {}) {
  const clipboard = deps.clipboard || globalThis.navigator?.clipboard;
  const setTimer = deps.setTimer || ((fn, d) => setTimeout(fn, d));
  const clearTimer = deps.clearTimer || ((id) => clearTimeout(id));
  if (!clipboard || typeof clipboard.writeText !== 'function') {
    throw new Error('Clipboard is not available (it requires HTTPS or localhost).');
  }
  await clipboard.writeText(text);
  if (pending) {
    clearTimer(pending.timer);
    pending = null;
  }
  if (!(ms > 0)) return;
  const entry = { text, clipboard, timer: null };
  entry.timer = setTimer(() => {
    if (pending === entry) pending = null;
    clearIfUnchanged(clipboard, text);
  }, ms);
  pending = entry;
}

/** Clears a pending copy now (used when the UI locks). */
export function flushPendingClear(deps = {}) {
  if (!pending) return Promise.resolve();
  const clearTimer = deps.clearTimer || ((id) => clearTimeout(id));
  const { text, clipboard, timer } = pending;
  clearTimer(timer);
  pending = null;
  return clearIfUnchanged(clipboard, text);
}

export function hasPendingClear() {
  return pending !== null;
}
