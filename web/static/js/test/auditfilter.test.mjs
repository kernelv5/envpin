import assert from 'node:assert/strict';
import test from 'node:test';
import {
  emptyFilters, validateFilters, filtersToQuery, filtersToUrl, filtersFromUrl, dayStartISO, dayEndISO,
  shiftTime, mergePage, nextCursor, AUDIT_DEFAULT_LIMIT, AUDIT_MAX_LIMIT,
} from '../auditfilter.js';

const f = (over) => ({ ...emptyFilters(), ...over });

test('empty filters give only the default limit', () => {
  assert.deepEqual(filtersToQuery(emptyFilters()), { limit: AUDIT_DEFAULT_LIMIT });
  assert.deepEqual(filtersToUrl(emptyFilters()), {});
});

test('filters become the server query (trimmed, empty left out)', () => {
  const q = filtersToQuery(f({ user: ' alice ', token: 'ci', workspace: 'dev', key: 'DB_URL', action: 'token.*', result: 'denied', limit: 50 }));
  assert.deepEqual(q, { user: 'alice', token: 'ci', workspace: 'dev', key: 'DB_URL', action: 'token.*', result: 'denied', limit: 50 });
  assert.equal(filtersToQuery(f({ user: '   ' })).user, undefined);
});

test('limit is clamped and defaults when blank or invalid', () => {
  assert.equal(filtersToQuery(f({ limit: 5000 })).limit, AUDIT_MAX_LIMIT);
  assert.equal(filtersToQuery(f({ limit: '' })).limit, AUDIT_DEFAULT_LIMIT);
  assert.equal(filtersToQuery(f({ limit: 0 })).limit, AUDIT_DEFAULT_LIMIT);
  assert.equal(filtersToQuery(f({ limit: 'abc' })).limit, AUDIT_DEFAULT_LIMIT);
});

test('dates are local-day boundaries and the cursor overrides until', () => {
  const q = filtersToQuery(f({ since: '2026-03-10', until: '2026-03-12' }));
  assert.equal(q.since, new Date(2026, 2, 10, 0, 0, 0, 0).toISOString());
  assert.equal(q.until, new Date(2026, 2, 12, 23, 59, 59, 999).toISOString());
  const c = filtersToQuery(f({ since: '2026-03-10', until: '2026-03-12' }), { until: '2026-03-11T08:00:00.123456789Z' });
  assert.equal(c.until, '2026-03-11T08:00:00.123456789Z');
  assert.equal(c.since, q.since);
  assert.equal(filtersToQuery(f({ until: '' }), { until: 'X' }).until, 'X');
});

test('day boundaries handle bad input and DST days', () => {
  assert.equal(dayStartISO('2026-02-30'), null);
  assert.equal(dayEndISO('nope'), null);
  assert.equal(dayStartISO(''), null);
  // the end of a day is one millisecond before the start of the next, whatever the day's length
  assert.equal(new Date(dayEndISO('2026-03-29')).getTime() + 1, new Date(2026, 2, 30).getTime());
});

test('validation mirrors the server rules', () => {
  assert.deepEqual(validateFilters(f({ action: 'mcp.*' })), {});
  assert.deepEqual(validateFilters(f({ action: '*' })), {});
  assert.ok(validateFilters(f({ action: 'mc*p' })).action);
  assert.ok(validateFilters(f({ action: '*.read' })).action);
  assert.ok(validateFilters(f({ action: 'a**' })).action);
  assert.ok(validateFilters(f({ user: 'x'.repeat(257) })).user);
  assert.deepEqual(validateFilters(f({ user: 'x'.repeat(256) })), {});
  assert.ok(validateFilters(f({ key: 'é'.repeat(129) })).key, 'limit is in bytes');
  assert.ok(validateFilters(f({ result: 'boom' })).result);
  assert.ok(validateFilters(f({ since: '2026-13-01' })).since);
  assert.ok(validateFilters(f({ until: '2026-04-31' })).until);
  assert.ok(validateFilters(f({ since: '2026-05-02', until: '2026-05-01' })).until);
  assert.deepEqual(validateFilters(f({ since: '2026-05-01', until: '2026-05-01' })), {});
  for (const bad of [0, -1, 1001, 1.5, 'x']) assert.ok(validateFilters(f({ limit: bad })).limit, String(bad));
  for (const ok of [1, 200, 1000, '']) assert.deepEqual(validateFilters(f({ limit: ok })), {}, String(ok));
});

test('filters round-trip through the page URL', () => {
  const orig = f({ user: 'bob', action: 'read', result: 'ok', since: '2026-01-02', until: '2026-01-03', limit: 20 });
  const url = filtersToUrl(orig);
  assert.deepEqual(filtersFromUrl(new URLSearchParams(url)), orig);
  const dirty = filtersFromUrl(new URLSearchParams('result=bad&since=2026-99-99&limit=99999&user=x'));
  assert.equal(dirty.result, '');
  assert.equal(dirty.since, '');
  assert.equal(dirty.limit, AUDIT_DEFAULT_LIMIT);
  assert.equal(dirty.user, 'x');
});

test('shiftTime keeps nanosecond precision and normalises to UTC', () => {
  assert.equal(shiftTime('2026-11-25T22:00:00.123456789Z', -1), '2026-11-25T22:00:00.123456788Z');
  assert.equal(shiftTime('2026-11-25T22:00:00Z', -1), '2026-11-25T21:59:59.999999999Z');
  assert.equal(shiftTime('2026-11-25T22:00:00.5Z', 0), '2026-11-25T22:00:00.500000000Z');
  assert.equal(shiftTime('2026-11-25T23:00:00.000000000+01:00', -1), '2026-11-25T21:59:59.999999999Z');
  assert.equal(shiftTime('2026-11-25T22:00:00.1234567891234Z', 0), '2026-11-25T22:00:00.123456789Z');
  assert.equal(shiftTime('garbage', -1), null);
  assert.equal(shiftTime('', -1), null);
});

test('paging: pages merge without repeats and the cursor is the oldest event time', () => {
  const ev = (id, time) => ({ id, time });
  const first = [ev('c', '2026-01-03T00:00:00Z'), ev('b', '2026-01-02T00:00:00Z')];
  assert.equal(nextCursor(first), '2026-01-02T00:00:00Z');
  assert.equal(nextCursor([]), null);
  // "until" is inclusive, so the next page repeats the cursor event
  const second = [ev('b', '2026-01-02T00:00:00Z'), ev('a', '2026-01-01T00:00:00Z')];
  const m = mergePage(first, second);
  assert.deepEqual(m.events.map((e) => e.id), ['c', 'b', 'a']);
  assert.equal(m.added, 1);
  const again = mergePage(m.events, second);
  assert.equal(again.added, 0);
  assert.equal(again.events.length, 3);
  // repeated ids inside one page are added once
  assert.equal(mergePage([], [ev('x', 't'), ev('x', 't')]).added, 1);
});
