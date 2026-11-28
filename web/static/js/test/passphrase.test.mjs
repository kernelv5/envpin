import assert from 'node:assert/strict';
import test from 'node:test';
import {
  validateBackupPassphrase, validateRestorePassphrase, passphraseStrength, passphraseHeaderValue, MIN_PASSPHRASE, MAX_PASSPHRASE,
} from '../passphrase.js';

test('backup passphrase length counts characters, not bytes', () => {
  assert.equal(MIN_PASSPHRASE, 8);
  assert.equal(MAX_PASSPHRASE, 1024);
  assert.ok(validateBackupPassphrase(''));
  assert.ok(validateBackupPassphrase('1234567'));
  assert.equal(validateBackupPassphrase('12345678'), '');
  assert.equal(validateBackupPassphrase('é'.repeat(8)), '');
  assert.equal(validateBackupPassphrase('\u{1F600}'.repeat(8)), '', 'astral characters count once');
  assert.ok(validateBackupPassphrase('\u{1F600}'.repeat(7)));
  assert.equal(validateBackupPassphrase('x'.repeat(1024)), '');
  assert.ok(validateBackupPassphrase('x'.repeat(1025)));
  assert.ok(validateBackupPassphrase(undefined));
});

test('no leading or trailing space and no control characters', () => {
  for (const bad of [' leading-space', 'trailing-space ', '\tleading-tab-1', 'trailing-nl-1\n', '\u00a0nbsp-leading', 'ideographic-end\u3000', 'mid\ndle-newline', 'tab\tinside-1', 'nul\u0000inside-1', 'del\u007finside-1', 'c1\u0085inside-1']) {
    assert.ok(validateBackupPassphrase(bad), JSON.stringify(bad));
  }
  for (const ok of ['inner spaces are fine', 'sp\u00e4ce-ok-\u65e5\u672c\u8a9e', 'tr\u00e8s-long-phrase']) assert.equal(validateBackupPassphrase(ok), '', ok);
  // U+FEFF is not white space for the server (Go's unicode.IsSpace), so it is allowed
  assert.equal(validateBackupPassphrase('\ufeffbom-leading'), '');
});

test('restore passphrase: any length, same character rules', () => {
  assert.ok(validateRestorePassphrase(''));
  assert.equal(validateRestorePassphrase('short'), '');
  assert.ok(validateRestorePassphrase(' padded '));
  assert.ok(validateRestorePassphrase('line\nbreak'));
  assert.ok(validateRestorePassphrase('x'.repeat(1025)));
});

test('header value carries the UTF-8 bytes, one character per byte', () => {
  assert.equal(passphraseHeaderValue('abc'), 'abc');
  const v = passphraseHeaderValue('p\u00e4ss \u65e5');
  assert.ok([...v].every((c) => c.charCodeAt(0) <= 0xff), 'every character fits in a header byte');
  assert.equal(Buffer.from(v, 'latin1').toString('utf8'), 'p\u00e4ss \u65e5');
  assert.equal(passphraseHeaderValue(''), '');
  assert.equal(passphraseHeaderValue(null), '');
});

test('strength hint', () => {
  assert.equal(passphraseStrength('').score, 0);
  assert.equal(passphraseStrength('password').score, 1);
  assert.equal(passphraseStrength('Password123').score, 1, 'common words stay weak when short');
  assert.equal(passphraseStrength('aaaaaaaa').score, 1);
  assert.ok(passphraseStrength('abcdefgh').score <= 2);
  const mid = passphraseStrength('kT9#mQ2x').score;
  assert.ok(mid >= 2, 'mixed 8 characters: ' + mid);
  assert.equal(passphraseStrength('correct horse battery staple').score, 4);
  assert.ok(passphraseStrength('correct horse battery staple').score > passphraseStrength('correct').score);
  for (const p of ['a', 'x'.repeat(2000), '\u65e5\u672c\u8a9e\u306e\u30d1\u30b9']) {
    const s = passphraseStrength(p);
    assert.ok(s.score >= 0 && s.score <= 4 && Number.isFinite(s.bits), p.slice(0, 10));
  }
  assert.equal(passphraseStrength('x'.repeat(2000)).score, 1, 'repeating one character is weak');
});
