// Re-login over the page after the server ended the session while an editor form is open.
// The form stays in memory only (never in storage); a real idle lock still wipes it.
//
// Identity rule: the re-login is always for the user who was signed in when the session
// ended (captured before the 401). The username is never read from the input element, so
// changing the page in devtools cannot sign the page in as somebody else; and if the server
// still answers with a different user, the new session is ended and we go to the login screen.

import { h, field } from './dom.js';
import { api, ApiError, errorMessage, setCSRF } from './api.js';
import { state, hooks } from './state.js';
import { openDialog, banner } from './ui.js';

export class IdentityMismatchError extends Error {
  constructor() {
    super('The server signed you in as a different user. You have been signed out.');
    this.name = 'IdentityMismatchError';
  }
}

/**
 * relogin(prev, password, deps) -> SessionInfo. `prev` is {id, name} captured before the
 * session ended. deps: {login(name, password), setCSRF(token), logout(), adopt(info), lock(msg)}.
 * Throws Error('Invalid username or password.') on 401 and IdentityMismatchError when the
 * returned user is not `prev` (the new session is logged out and lock() is called).
 */
export async function relogin(prev, password, deps) {
  let info;
  try {
    info = await deps.login(prev.name, password);
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) throw new Error('Invalid username or password.');
    throw new Error(errorMessage(e));
  }
  if (!info || !info.user || info.user.id !== prev.id) {
    deps.setCSRF(info?.csrf_token || '');
    try {
      await deps.logout();
    } catch {
      // the lock below drops the session on our side regardless
    }
    deps.lock('You were signed out: the server returned a different user.');
    throw new IdentityMismatchError();
  }
  deps.setCSRF(info.csrf_token);
  await deps.adopt(info);
  return info;
}

let inflight = null; // {promise, dlg}

/** Resolves true after a successful re-login, false if the dialog was dismissed. */
export function reauthDialog() {
  if (inflight && inflight.dlg && inflight.dlg.el.isConnected) return inflight.promise;
  // captured now, before anything on the page can be touched
  const prev = { id: state.session?.user?.id, name: state.session?.user?.name };
  const entry = { promise: null, dlg: null };
  entry.promise = new Promise((resolve) => {
    let ok = false;
    // display only: its value is never used
    const user = h('input', {
      type: 'text', name: 'username', value: prev.name || '', readOnly: true, autocomplete: 'username',
    });
    const pass = h('input', { type: 'password', name: 'password', autocomplete: 'current-password' });
    const fUser = field('Username', user);
    const fPass = field('Password', pass, { required: true });
    entry.dlg = openDialog({
      title: 'Session expired',
      submitLabel: 'Sign in',
      cancelLabel: 'Not now',
      body: h('div', null,
        banner('Your session ended. What you typed is still on this page. Sign in again, then repeat the action (for example press Save).', 'info'),
        fUser.el, fPass.el),
      onSubmit: async () => {
        if (!pass.value) {
          fPass.error('Enter your password.');
          return false;
        }
        fPass.error('');
        try {
          await relogin(prev, pass.value, {
            login: (name, pw) => api.login(name, pw),
            setCSRF,
            logout: () => api.logout(),
            adopt: async (info) => {
              state.session = info;
              await hooks.refreshSession();
            },
            lock: (msg) => hooks.lock(msg),
          });
        } finally {
          pass.value = '';
        }
        ok = true;
      },
      onClose: () => {
        pass.value = '';
        if (inflight === entry) inflight = null;
        resolve(ok);
      },
    });
  });
  inflight = entry;
  return entry.promise;
}
