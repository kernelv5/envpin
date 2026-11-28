import assert from 'node:assert/strict';
import test from 'node:test';
import { relogin, IdentityMismatchError } from '../reauth.js';
import { ApiError } from '../api.js';

const prev = { id: 'u-admin', name: 'admin' };

function deps(over = {}) {
  const calls = [];
  return {
    calls,
    login: async (name, pw) => {
      calls.push(['login', name, pw]);
      return { user: { id: 'u-admin', name: 'admin' }, csrf_token: 'csrf-new', idle_timeout: '15m' };
    },
    setCSRF: (t) => calls.push(['setCSRF', t]),
    logout: async () => calls.push(['logout']),
    adopt: async (info) => calls.push(['adopt', info.user.id]),
    lock: (msg) => calls.push(['lock', msg]),
    ...over,
  };
}

test('re-login always uses the username captured before the 401', async () => {
  const d = deps();
  const info = await relogin(prev, 'pw', d);
  assert.deepEqual(d.calls[0], ['login', 'admin', 'pw']);
  assert.equal(info.user.id, 'u-admin');
  assert.deepEqual(d.calls.slice(1), [['setCSRF', 'csrf-new'], ['adopt', 'u-admin']]);
});

test('a different user id in the reply logs out, locks and rejects (never adopted)', async () => {
  const d = deps({
    login: async () => ({ user: { id: 'u-mallory', name: 'mallory' }, csrf_token: 'csrf-evil' }),
  });
  await assert.rejects(relogin(prev, 'pw', d), IdentityMismatchError);
  const names = d.calls.map((c) => c[0]);
  assert.deepEqual(names, ['setCSRF', 'logout', 'lock']);
  assert.equal(d.calls[0][1], 'csrf-evil', 'the logout must carry the new session token');
  assert.ok(!names.includes('adopt'));
});

test('a malformed reply is treated as a mismatch', async () => {
  for (const reply of [null, {}, { user: {} }, { user: { id: '' } }]) {
    const d = deps({ login: async () => reply });
    await assert.rejects(relogin(prev, 'pw', d), IdentityMismatchError);
    assert.ok(d.calls.some((c) => c[0] === 'lock'));
    assert.ok(!d.calls.some((c) => c[0] === 'adopt'));
  }
});

test('a failing logout during a mismatch still locks', async () => {
  const d = deps({
    login: async () => ({ user: { id: 'other' }, csrf_token: 't' }),
    logout: async () => { throw new Error('network'); },
  });
  await assert.rejects(relogin(prev, 'pw', d), IdentityMismatchError);
  assert.ok(d.calls.some((c) => c[0] === 'lock'));
});

test('wrong password gives a friendly message and changes nothing', async () => {
  const d = deps({ login: async () => { throw new ApiError(401, 'unauthorized', 'invalid credentials'); } });
  await assert.rejects(relogin(prev, 'bad', d), /Invalid username or password\./);
  assert.deepEqual(d.calls, []);
});

test('other errors surface their message', async () => {
  const d = deps({ login: async () => { throw new ApiError(429, 'rate_limited', 'too many attempts'); } });
  await assert.rejects(relogin(prev, 'pw', d), /too many attempts/);
});
