import assert from 'node:assert/strict';
import test from 'node:test';
import { generatePassword, randomInt, LETTERS, DIGITS, SYMBOLS, MIN_LENGTH, MAX_LENGTH } from '../generator.js';

test('length bounds and option validation', () => {
  const base = { letters: true, digits: true, symbols: true };
  for (const length of [7, 129, 0, -1, 12.5, NaN, '16', undefined]) {
    assert.throws(() => generatePassword({ ...base, length }), RangeError, String(length));
  }
  assert.throws(() => generatePassword({ length: 16, letters: false, digits: false, symbols: false }), /at least one/);
  for (const length of [MIN_LENGTH, 24, MAX_LENGTH]) {
    assert.equal(generatePassword({ ...base, length }).length, length);
  }
});

test('only characters from the selected classes are used, each class at least once', () => {
  const cases = [
    { letters: true, digits: false, symbols: false, set: LETTERS },
    { letters: false, digits: true, symbols: false, set: DIGITS },
    { letters: false, digits: false, symbols: true, set: SYMBOLS },
    { letters: true, digits: true, symbols: false, set: LETTERS + DIGITS },
    { letters: true, digits: true, symbols: true, set: LETTERS + DIGITS + SYMBOLS },
  ];
  for (const c of cases) {
    for (let n = 0; n < 200; n++) {
      const pw = generatePassword({ length: 8, letters: c.letters, digits: c.digits, symbols: c.symbols });
      for (const ch of pw) assert.ok(c.set.includes(ch), `${ch} not in ${c.set}`);
      if (c.letters) assert.ok(/[A-Za-z]/.test(pw), pw);
      if (c.digits) assert.ok(/[0-9]/.test(pw), pw);
      if (c.symbols) assert.ok([...pw].some((ch) => SYMBOLS.includes(ch)), pw);
    }
  }
});

test('uses crypto.getRandomValues, never Math.random', () => {
  const realRandom = Math.random;
  Math.random = () => {
    throw new Error('Math.random must not be used');
  };
  try {
    let calls = 0;
    const fill = (a) => {
      calls++;
      return globalThis.crypto.getRandomValues(a);
    };
    generatePassword({ length: 32, letters: true, digits: true, symbols: true }, fill);
    assert.ok(calls >= 32);
    generatePassword({ length: 32, letters: true, digits: true, symbols: true });
  } finally {
    Math.random = realRandom;
  }
});

test('randomInt rejects the biased tail (rejection sampling)', () => {
  // max=3 -> limit = 2^32 - (2^32 % 3) = 4294967295. 0xFFFFFFFF is rejected, next value used.
  const seq = [0xffffffff, 0xffffffff, 7];
  const fill = (a) => {
    a[0] = seq.shift();
    return a;
  };
  assert.equal(randomInt(3, fill), 7 % 3);
  assert.equal(seq.length, 0);
});

test('randomInt is uniform enough over a small range', () => {
  const max = 7;
  const counts = new Array(max).fill(0);
  const N = 70000;
  for (let i = 0; i < N; i++) counts[randomInt(max)]++;
  for (const c of counts) assert.ok(Math.abs(c - N / max) < 600, JSON.stringify(counts));
});

test('randomInt argument checks', () => {
  assert.equal(randomInt(1), 0);
  for (const bad of [0, -1, 1.5, NaN, 2 ** 32 + 1]) assert.throws(() => randomInt(bad), RangeError);
});

test('generated passwords differ', () => {
  const seen = new Set();
  for (let i = 0; i < 100; i++) seen.add(generatePassword({ length: 24, letters: true, digits: true, symbols: true }));
  assert.equal(seen.size, 100);
});
