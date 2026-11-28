import assert from 'node:assert/strict';
import test from 'node:test';
import {
  MAX_IMPORT_BYTES, MAX_RESTORE_BYTES, formatBytes, importFormatFor, importKindLabel, checkImportFile, checkRestoreFile,
  exportQuery, importSections, safeFilename, filenameFromDisposition,
} from '../files.js';
import { displayText } from '../display.js';

test('format is only forced for .json files', () => {
  for (const [name, want] of [['a.json', 'json'], ['A.JSON', 'json'], ['.env', ''], ['prod.env', ''], ['x.txt', ''], ['notes', ''], ['e.json.env', ''], ['', ''], [undefined, '']]) {
    assert.equal(importFormatFor(name), want, String(name));
  }
  assert.match(importKindLabel('a.json'), /JSON/);
  assert.match(importKindLabel('.env'), /\.env/);
});

test('import and restore file checks use the server limits', () => {
  assert.ok(checkImportFile(null));
  assert.ok(checkImportFile({ name: 'a', size: 0 }));
  assert.equal(checkImportFile({ name: 'a', size: 1 }), '');
  assert.equal(checkImportFile({ name: 'a', size: MAX_IMPORT_BYTES }), '');
  assert.match(checkImportFile({ name: 'a', size: MAX_IMPORT_BYTES + 1 }), /16 MiB/);
  assert.ok(checkRestoreFile(undefined));
  assert.ok(checkRestoreFile({ size: 0 }));
  assert.equal(checkRestoreFile({ size: MAX_RESTORE_BYTES }), '');
  assert.match(checkRestoreFile({ size: MAX_RESTORE_BYTES + 1 }), /64 MiB/);
});

test('formatBytes', () => {
  for (const [n, want] of [[0, '0 B'], [1023, '1023 B'], [1024, '1.0 KiB'], [20 * 1024, '20 KiB'], [3 * 1024 * 1024, '3.0 MiB']]) assert.equal(formatBytes(n), want);
  assert.equal(formatBytes(-1), '');
  assert.equal(formatBytes(NaN), '');
});

test('export query', () => {
  assert.deepEqual(exportQuery({}), { format: 'env', tags: [], type: '' });
  assert.deepEqual(exportQuery({ format: 'json', tags: ['a', 'b'], type: 'note' }), { format: 'json', tags: ['a', 'b'], type: 'note' });
  assert.deepEqual(exportQuery({ format: 'xml', type: 'weird' }), { format: 'env', tags: [], type: '' });
  const tags = ['x'];
  exportQuery({ tags }).tags.push('y');
  assert.deepEqual(tags, ['x'], 'tags are copied');
});

test('import result sections keep the server lists, including unchanged and warnings', () => {
  const s = importSections({ imported: ['A'], updated: ['B', 'C'], unchanged: ['D'], skipped: [], warnings: ['E: empty value, skipped'] });
  assert.deepEqual(s.map((x) => [x.id, x.items.length]), [['imported', 1], ['updated', 2], ['unchanged', 1], ['skipped', 0], ['warnings', 1]]);
  assert.deepEqual(importSections({}).map((x) => x.items.length), [0, 0, 0, 0, 0]);
  assert.deepEqual(importSections(null).map((x) => x.items.length), [0, 0, 0, 0, 0]);
  assert.equal(importSections({ imported: 'nope' })[0].items.length, 0);
});

test('file names from the server are made safe', () => {
  assert.equal(filenameFromDisposition('attachment; filename="envpin-dev.env"', 'x'), 'envpin-dev.env');
  assert.equal(filenameFromDisposition('attachment; filename=envpin-backup-20260101T000000Z.etb', 'x'), 'envpin-backup-20260101T000000Z.etb');
  assert.equal(filenameFromDisposition("attachment; filename*=UTF-8''na%C3%AFve.json", 'x'), 'na\u00efve.json');
  assert.equal(filenameFromDisposition('attachment; filename="../../etc/passwd"', 'x'), '_.._etc_passwd');
  assert.equal(filenameFromDisposition('attachment; filename="a\\"b.env"', 'x'), 'a_b.env');
  assert.equal(filenameFromDisposition('', 'fallback.env'), 'fallback.env');
  assert.equal(filenameFromDisposition(null, 'fallback.env'), 'fallback.env');
  assert.equal(filenameFromDisposition('attachment; filename=""', 'fallback.env'), 'fallback.env');
  assert.equal(safeFilename('C:\\x\\y.env', 'f'), 'C_x_y.env');
  assert.equal(safeFilename('..', 'f'), 'f');
  assert.equal(safeFilename('a\u0000b\nc', 'f'), 'a_b_c');
  assert.equal(safeFilename('x'.repeat(500), 'f').length, 120);
});

test('displayText hides control and bidi characters and clips', () => {
  assert.equal(displayText('plain DB_URL'), 'plain DB_URL');
  assert.equal(displayText('a\u202Eb'), 'a\ufffdb');
  assert.equal(displayText('a\nb\tc\u0000'), 'a\ufffdb\ufffdc\ufffd');
  assert.equal(displayText('x\u200By\u2066'), 'x\ufffdy\ufffd');
  assert.equal(displayText(null), '');
  assert.equal(displayText(42), '42');
  assert.equal(displayText('abcdef', 3), 'abc…');
  assert.equal(displayText('\u{1F600}\u{1F600}\u{1F600}', 2), '\u{1F600}\u{1F600}…');
  assert.equal(displayText('<script>alert(1)</script>'), '<script>alert(1)</script>', 'text is not altered, only inserted as text');
});
