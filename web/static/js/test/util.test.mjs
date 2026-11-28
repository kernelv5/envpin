import assert from 'node:assert/strict';
import test from 'node:test';
import {
  validateTag, validateWorkspaceName, validateUserName, validateItemKey, parseDuration, formatDuration,
  dateInputToISO, isoToDateInput, isExpired, relativeTime, cleanVersion,
} from '../util.js';
import { matchRoute, parseHash, buildHash, routeHash } from '../router.js';

test('tags', () => {
  for (const ok of ['a', 'prod', 'my-tag_1', '0', 'x'.repeat(64)]) assert.equal(validateTag(ok), '', ok);
  for (const bad of ['', 'Prod', 'a b', 'a/b', 'é', 'a.b', 'x'.repeat(65), '<b>']) assert.notEqual(validateTag(bad), '', bad);
});

test('workspace and user names', () => {
  for (const ok of ['default', 'dev-1', 'a']) assert.equal(validateWorkspaceName(ok), '');
  for (const bad of ['', 'Dev', 'a_b', 'a b', 'x'.repeat(65)]) assert.notEqual(validateWorkspaceName(bad), '', bad);
  for (const ok of ['alice', 'ai-agent', 'a.b_c', '1abc']) assert.equal(validateUserName(ok), '');
  for (const bad of ['', 'Alice', '-a', '.a', 'a b']) assert.notEqual(validateUserName(bad), '', bad);
});

test('item keys', () => {
  for (const ok of ['DB_PASSWORD', '_x', 'a1']) assert.equal(validateItemKey(ok, 'secret'), '', ok);
  for (const bad of ['', '1A', 'A-B', 'A B', 'é']) assert.notEqual(validateItemKey(bad, 'secret'), '', bad);
  for (const ok of ['Meeting notes', 'Ünïcode 日本', 'a-b']) assert.equal(validateItemKey(ok, 'note'), '', ok);
  for (const bad of ['', 'a/b', 'x'.repeat(201), 'a\nb']) assert.notEqual(validateItemKey(bad, 'note'), '', JSON.stringify(bad));
});

test('parseDuration', () => {
  const cases = [
    ['15m', 900000], ['15m0s', 900000], ['1h30m', 5400000], ['900s', 900000], ['1.5h', 5400000],
    ['250ms', 250], ['0', 0], ['24h', 86400000], [' 20s ', 20000],
  ];
  for (const [s, ms] of cases) assert.equal(parseDuration(s), ms, s);
  for (const bad of ['', 'abc', '15', '1d', 'm', '-5m', '1h-2m', null, undefined, 5]) assert.ok(Number.isNaN(parseDuration(bad)), String(bad));
});

test('formatDuration', () => {
  assert.equal(formatDuration(900000), '15m');
  assert.equal(formatDuration(5400000), '1h30m');
  assert.equal(formatDuration(20000), '20s');
  assert.equal(formatDuration(0), '0s');
});

test('date helpers round-trip in local time', () => {
  const iso = dateInputToISO('2026-12-31');
  assert.ok(iso);
  assert.equal(isoToDateInput(iso), '2026-12-31');
  assert.equal(dateInputToISO(''), null);
  assert.equal(dateInputToISO('2026-02-31'), null);
  assert.equal(dateInputToISO('nope'), null);
  assert.equal(isoToDateInput(null), '');
  assert.equal(isoToDateInput('garbage'), '');
});

test('isExpired', () => {
  const now = Date.parse('2026-06-01T00:00:00Z');
  assert.equal(isExpired({ expires_at: null }, now), false);
  assert.equal(isExpired({ expires_at: '2026-05-31T00:00:00Z' }, now), true);
  assert.equal(isExpired({ expires_at: '2026-06-02T00:00:00Z' }, now), false);
  assert.equal(isExpired({ expires_at: '2030-01-01T00:00:00Z', expired: true }, now), true);
});

test('relativeTime and cleanVersion', () => {
  const now = Date.parse('2026-06-01T12:00:00Z');
  assert.equal(relativeTime('2026-06-01T11:55:00Z', now), '5 minutes ago');
  assert.equal(relativeTime('2026-06-01T15:00:00Z', now), 'in 3 hours');
  assert.equal(relativeTime('2026-06-01T12:00:10Z', now), 'just now');
  assert.equal(relativeTime('bad', now), '');
  assert.equal(cleanVersion('v1.0.0'), '1.0.0');
  assert.equal(cleanVersion('1.0.0'), '1.0.0');
});

test('router: matching, decoding, building', () => {
  assert.deepEqual(matchRoute('/w/dev/items'), { name: 'items', params: { ws: 'dev' } });
  assert.deepEqual(matchRoute('/w/dev/items/new'), { name: 'item-new', params: { ws: 'dev' } });
  assert.deepEqual(matchRoute('/w/dev/items/DB_PASS/edit'), { name: 'item-edit', params: { ws: 'dev', key: 'DB_PASS' } });
  assert.deepEqual(matchRoute('/w/dev/notes/My%20note%2Fx/edit'), { name: 'note-edit', params: { ws: 'dev', key: 'My note/x' } });
  assert.deepEqual(matchRoute('/users'), { name: 'users', params: {} });
  assert.equal(matchRoute('/nope'), null);
  assert.equal(matchRoute('/'), null);
  assert.equal(matchRoute('/w/dev'), null);
  assert.equal(matchRoute('/w/%E0%A4%A/items').name, 'items'); // bad escape does not throw

  const { path, query } = parseHash('#/w/dev/items?tag=a&tag=b&type=note&q=x%20y');
  assert.equal(path, '/w/dev/items');
  assert.deepEqual(query.getAll('tag'), ['a', 'b']);
  assert.equal(query.get('q'), 'x y');
  assert.equal(parseHash('').path, '/');

  assert.equal(buildHash('/w/:ws/items', { ws: 'dev' }, { tag: ['a', 'b'], type: 'note', q: '' }), '#/w/dev/items?tag=a&tag=b&type=note');
  assert.equal(routeHash('note-edit', { ws: 'dev', key: 'a b/c' }), '#/w/dev/notes/a%20b%2Fc/edit');
});
