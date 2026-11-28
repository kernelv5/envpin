// Login screen: username + password -> SessionInfo.

import { h, field } from '../dom.js';
import { api, errorMessage, ApiError } from '../api.js';

/** mountLogin(container, {message, onSuccess(sessionInfo)}) */
export function mountLogin(container, opts) {
  const user = h('input', { type: 'text', name: 'username', autocomplete: 'username', autocapitalize: 'off', spellcheck: 'false', required: true });
  const pass = h('input', { type: 'password', name: 'password', autocomplete: 'current-password', required: true });
  const fUser = field('Username', user);
  const fPass = field('Password', pass);
  const err = h('div', { class: 'banner error', role: 'alert', hidden: true });
  const info = opts.message ? h('div', { class: 'banner info', role: 'status' }, opts.message) : null;
  const btn = h('button', { type: 'submit', class: 'btn btn-primary btn-block' }, 'Sign in');

  const form = h('form', {
    class: 'login-card', novalidate: true,
    on: {
      submit: async (e) => {
        e.preventDefault();
        err.hidden = true;
        fUser.error('');
        fPass.error('');
        if (!user.value.trim()) return fUser.error('Enter your username.');
        if (!pass.value) return fPass.error('Enter your password.');
        btn.disabled = true;
        btn.textContent = 'Signing in…';
        try {
          const session = await api.login(user.value.trim(), pass.value);
          pass.value = '';
          await opts.onSuccess(session);
        } catch (ex) {
          pass.value = '';
          err.textContent = ex instanceof ApiError && ex.status === 401 ? 'Invalid username or password.' : errorMessage(ex);
          err.hidden = false;
          pass.focus();
        } finally {
          btn.disabled = false;
          btn.textContent = 'Sign in';
        }
      },
    },
  },
  h('div', { class: 'login-brand' }, h('span', { class: 'logo', 'aria-hidden': 'true' }), h('h1', null, 'envpin')),
  h('p', { class: 'login-sub' }, 'Sign in to your secrets server'),
  info, err, fUser.el, fPass.el, btn);

  container.replaceChildren(h('main', { class: 'login-wrap' }, form));
  user.focus();
  return () => {
    pass.value = '';
  };
}
