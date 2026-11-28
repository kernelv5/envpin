import assert from 'node:assert/strict';
import test from 'node:test';
import { createIdleTimer, shouldKeepalive } from '../idle.js';
import { copyWithAutoClear, flushPendingClear, hasPendingClear, clearIfUnchanged } from '../clipboard.js';

function fakeClock() {
  const c = { t: 0, timers: new Map(), id: 0 };
  c.now = () => c.t;
  c.setTimer = (fn, ms) => {
    c.timers.set(++c.id, { fn, at: c.t + ms });
    return c.id;
  };
  c.clearTimer = (id) => c.timers.delete(id);
  c.advance = (ms) => {
    const end = c.t + ms;
    for (;;) {
      let next = null;
      for (const [id, tm] of c.timers) if (tm.at <= end && (!next || tm.at < next[1].at)) next = [id, tm];
      if (!next) break;
      c.timers.delete(next[0]);
      c.t = next[1].at;
      next[1].fn();
    }
    c.t = end;
  };
  return c;
}

test('idle timer expires after the timeout without activity', () => {
  const c = fakeClock();
  let expired = 0;
  const t = createIdleTimer({ timeoutMs: 60000, onExpire: () => expired++, now: c.now, setTimer: c.setTimer, clearTimer: c.clearTimer });
  t.start();
  c.advance(59000);
  assert.equal(expired, 0);
  c.advance(2000);
  assert.equal(expired, 1);
  c.advance(120000);
  assert.equal(expired, 1, 'only fires once');
});

test('activity resets the idle timer', () => {
  const c = fakeClock();
  let expired = 0;
  const t = createIdleTimer({ timeoutMs: 60000, onExpire: () => expired++, now: c.now, setTimer: c.setTimer, clearTimer: c.clearTimer });
  t.start();
  c.advance(50000);
  t.reset();
  c.advance(50000);
  assert.equal(expired, 0);
  c.advance(11000);
  assert.equal(expired, 1);
});

test('check() locks immediately when the page wakes after a long sleep', () => {
  const c = fakeClock();
  let expired = 0;
  const t = createIdleTimer({ timeoutMs: 60000, onExpire: () => expired++, now: c.now, setTimer: c.setTimer, clearTimer: c.clearTimer });
  t.start();
  c.t += 3600000; // timers did not run (suspended)
  t.check();
  assert.equal(expired, 1);
});

test('stop() cancels; setTimeoutMs restarts the countdown', () => {
  const c = fakeClock();
  let expired = 0;
  const t = createIdleTimer({ timeoutMs: 1000, onExpire: () => expired++, now: c.now, setTimer: c.setTimer, clearTimer: c.clearTimer });
  t.start();
  t.stop();
  c.advance(10000);
  assert.equal(expired, 0);
  t.start();
  t.setTimeoutMs(5000);
  c.advance(4000);
  assert.equal(expired, 0);
  c.advance(1500);
  assert.equal(expired, 1);
});

function fakeClipboard({ allowRead = true } = {}) {
  const cb = { value: '', writes: [] };
  cb.writeText = async (t) => {
    cb.value = t;
    cb.writes.push(t);
  };
  cb.readText = async () => {
    if (!allowRead) throw new Error('denied');
    return cb.value;
  };
  return cb;
}
const flush = () => new Promise((r) => setImmediate(r));

test('clipboard is cleared after the delay when still holding the value', async () => {
  const c = fakeClock();
  const cb = fakeClipboard();
  await copyWithAutoClear('s3cret', 20000, { clipboard: cb, setTimer: c.setTimer, clearTimer: c.clearTimer });
  assert.equal(cb.value, 's3cret');
  assert.ok(hasPendingClear());
  c.advance(19999);
  await flush();
  assert.equal(cb.value, 's3cret');
  c.advance(2);
  await flush();
  assert.equal(cb.value, '');
  assert.ok(!hasPendingClear());
});

test('clipboard is left alone if the user copied something else', async () => {
  const c = fakeClock();
  const cb = fakeClipboard();
  await copyWithAutoClear('s3cret', 20000, { clipboard: cb, setTimer: c.setTimer, clearTimer: c.clearTimer });
  cb.value = 'something else';
  c.advance(20001);
  await flush();
  assert.equal(cb.value, 'something else');
});

test('when readText is denied the clipboard is cleared anyway', async () => {
  const c = fakeClock();
  const cb = fakeClipboard({ allowRead: false });
  await copyWithAutoClear('s3cret', 20000, { clipboard: cb, setTimer: c.setTimer, clearTimer: c.clearTimer });
  c.advance(20001);
  await flush();
  assert.equal(cb.value, '');
});

test('a second copy replaces the pending clear; flushPendingClear clears now', async () => {
  const c = fakeClock();
  const cb = fakeClipboard();
  const deps = { clipboard: cb, setTimer: c.setTimer, clearTimer: c.clearTimer };
  await copyWithAutoClear('one', 20000, deps);
  c.advance(10000);
  await copyWithAutoClear('two', 20000, deps);
  c.advance(15000); // 'one' timer would have fired by now
  await flush();
  assert.equal(cb.value, 'two');
  await flushPendingClear({ clearTimer: c.clearTimer });
  assert.equal(cb.value, '');
  assert.ok(!hasPendingClear());
});

test('unavailable clipboard rejects with a clear error', async () => {
  await assert.rejects(copyWithAutoClear('x', 1000, { clipboard: null }), /Clipboard is not available/);
  const cb = fakeClipboard();
  await clearIfUnchanged(cb, 'x'); // no throw, value '' != 'x' so untouched
  assert.deepEqual(cb.writes, []);
});

test('getTimeoutMs reflects the current timeout (used in the lock message)', () => {
  const c = fakeClock();
  const t = createIdleTimer({ timeoutMs: 900000, onExpire: () => {}, now: c.now, setTimer: c.setTimer, clearTimer: c.clearTimer });
  assert.equal(t.getTimeoutMs(), 900000);
  t.setTimeoutMs(60000);
  assert.equal(t.getTimeoutMs(), 60000);
});

test('keepalive rule: only while active, at most once a minute, sooner for short timeouts', () => {
  const base = { timeoutMs: 900000, maxMs: 60000 };
  // idle (no activity since the last request): never
  assert.equal(shouldKeepalive({ ...base, now: 500000, lastActivity: 100, lastRequest: 200 }), false);
  // active but a request went out 30 s ago: not yet
  assert.equal(shouldKeepalive({ ...base, now: 130000, lastActivity: 125000, lastRequest: 100000 }), false);
  // active and 60 s since the last request: yes
  assert.equal(shouldKeepalive({ ...base, now: 160000, lastActivity: 155000, lastRequest: 100000 }), true);
  // 1 minute timeout: every 20 s so the server session cannot lapse
  assert.equal(shouldKeepalive({ timeoutMs: 60000, maxMs: 60000, now: 121000, lastActivity: 119000, lastRequest: 100000 }), true);
  assert.equal(shouldKeepalive({ timeoutMs: 60000, maxMs: 60000, now: 115000, lastActivity: 114000, lastRequest: 100000 }), false);
});
