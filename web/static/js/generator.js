// Password generator. Randomness comes only from crypto.getRandomValues (never Math.random),
// and index selection uses rejection sampling so every character is equally likely.

export const MIN_LENGTH = 8;
export const MAX_LENGTH = 128;

export const LETTERS = 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ';
export const DIGITS = '0123456789';
export const SYMBOLS = '!@#$%^&*()-_=+[]{};:,.<>?/~';

function defaultFill(arr) {
  return globalThis.crypto.getRandomValues(arr);
}

/**
 * Returns an unbiased random integer in [0, max). `fill` fills a Uint32Array with random
 * values (defaults to crypto.getRandomValues); it is injectable for tests.
 */
export function randomInt(max, fill = defaultFill) {
  if (!Number.isInteger(max) || max < 1 || max > 0x100000000) throw new RangeError('max out of range');
  if (max === 1) return 0;
  const range = 0x100000000; // 2^32 values from a Uint32
  const limit = range - (range % max); // accept only values below the largest multiple of max
  const buf = new Uint32Array(1);
  for (;;) {
    fill(buf);
    if (buf[0] < limit) return buf[0] % max;
  }
}

function shuffle(arr, fill) {
  for (let i = arr.length - 1; i > 0; i--) {
    const j = randomInt(i + 1, fill);
    [arr[i], arr[j]] = [arr[j], arr[i]];
  }
}

/**
 * generatePassword({length, letters, digits, symbols}) -> string.
 * Length must be an integer 8-128 and at least one class must be enabled. Every enabled class
 * contributes at least one character.
 */
export function generatePassword(opts, fill = defaultFill) {
  const { length, letters, digits, symbols } = opts;
  if (!Number.isInteger(length) || length < MIN_LENGTH || length > MAX_LENGTH) {
    throw new RangeError(`length must be between ${MIN_LENGTH} and ${MAX_LENGTH}`);
  }
  const classes = [];
  if (letters) classes.push(LETTERS);
  if (digits) classes.push(DIGITS);
  if (symbols) classes.push(SYMBOLS);
  if (classes.length === 0) throw new Error('select at least one character type');

  const all = classes.join('');
  const out = [];
  for (const c of classes) out.push(c[randomInt(c.length, fill)]); // one guaranteed per class
  while (out.length < length) out.push(all[randomInt(all.length, fill)]);
  shuffle(out, fill);
  return out.join('');
}
