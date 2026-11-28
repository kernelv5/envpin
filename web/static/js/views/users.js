// Users (admin): list, add, delete, reset password, grant/revoke workspace access.

import { h, icon, iconButton, field } from '../dom.js';
import { api, errorMessage } from '../api.js';
import { state, isAdmin } from '../state.js';
import { toast, toastError, confirmDialog, openDialog, badge, banner, emptyState, pageHeader, spinner, selectEl } from '../ui.js';
import { validateUserName, formatDate } from '../util.js';
import { refreshWorkspaces } from '../workspaces-store.js';

export function mountUsers(container) {
  if (!isAdmin()) {
    container.replaceChildren(pageHeader('Users'), banner("You don't have access"));
    return;
  }
  let alive = true;
  const results = h('div', null, spinner());
  container.replaceChildren(
    pageHeader('Users', h('button', { type: 'button', class: 'btn btn-primary', on: { click: addDialog } }, icon('plus', 16), 'Add user')),
    results);

  async function load() {
    try {
      const res = await api.users();
      if (alive) render(res.users || []);
    } catch (e) {
      if (alive) results.replaceChildren(banner(errorMessage(e)));
    }
  }

  function grantChips(u) {
    if (u.role === 'admin') return h('span', { class: 'muted' }, 'all workspaces');
    const entries = Object.entries(u.grants || {}).sort(([a], [b]) => a.localeCompare(b));
    if (entries.length === 0) return h('span', { class: 'muted' }, 'none');
    return h('span', { class: 'chips' }, entries.map(([w, a]) => h('span', { class: 'chip' }, w + ' · ' + (a === 'read-write' ? 'read/write' : a))));
  }

  function render(users) {
    if (users.length === 0) {
      results.replaceChildren(emptyState('No users', ''));
      return;
    }
    results.replaceChildren(h('div', { class: 'table-wrap' }, h('table', { class: 'table' },
      h('caption', { class: 'sr-only' }, 'Users'),
      h('thead', null, h('tr', null, ['Name', 'Role', 'Workspace access', 'Web login', 'Created', ''].map((t) => h('th', { scope: 'col' }, t || h('span', { class: 'sr-only' }, 'Actions'))))),
      h('tbody', null, users.map((u) => {
        const self = u.id === state.session?.user?.id || u.name === state.session?.user?.name;
        return h('tr', null,
          h('td', null, h('strong', null, u.name), self ? [' ', badge('you', 'ok')] : null),
          h('td', null, badge(u.role, u.role === 'admin' ? 'warn' : '')),
          h('td', null, grantChips(u)),
          h('td', null, u.has_password ? 'password set' : h('span', { class: 'muted' }, 'token only')),
          h('td', { class: 'nowrap' }, formatDate(u.created_at)),
          h('td', { class: 'col-actions' }, h('div', { class: 'row-actions' },
            u.role === 'admin' ? null : h('button', { type: 'button', class: 'btn btn-sm', on: { click: () => grantsDialog(u) } }, 'Access'),
            h('button', { type: 'button', class: 'btn btn-sm', on: { click: () => passwordDialog(u) } }, 'Reset password'),
            self ? null : iconButton('trash', 'Delete user ' + u.name, () => remove(u), { danger: true }))));
      })))));
  }

  function addDialog() {
    const name = h('input', { type: 'text', autocomplete: 'off', spellcheck: 'false', autocapitalize: 'off', maxlength: '64' });
    const pw = h('input', { type: 'password', autocomplete: 'new-password' });
    const role = selectEl([['user', 'User'], ['admin', 'Admin']], 'user');
    const fName = field('Name', name, { required: true, hint: 'Lowercase letters, digits, ".", "_" and "-".' });
    const fPw = field('Password (optional)', pw, { hint: 'Leave empty for a token-only user, such as an AI agent.' });
    const fRole = field('Role', role);
    openDialog({
      title: 'Add user', body: h('div', null, fName.el, fPw.el, fRole.el), submitLabel: 'Add user',
      onSubmit: async () => {
        const n = name.value.trim();
        const m = validateUserName(n);
        fName.error(m);
        if (m) return false;
        const body = { name: n, role: role.value };
        if (pw.value) body.password = pw.value;
        await api.createUser(body);
        pw.value = '';
        toast(`Added user ${n}`, 'success');
        await load();
      },
      onClose: () => { pw.value = ''; },
    });
  }

  function passwordDialog(u) {
    const pw = h('input', { type: 'password', autocomplete: 'new-password' });
    const f = field('New password', pw, { required: true, hint: 'The user signs in to the web UI with this password.' });
    openDialog({
      title: 'Reset password for ' + u.name, body: f.el, submitLabel: 'Set password',
      onSubmit: async () => {
        if (!pw.value) {
          f.error('Enter a password.');
          return false;
        }
        await api.setPassword(u.id, pw.value);
        pw.value = '';
        toast(`Password updated for ${u.name}`, 'success');
        await load();
      },
      onClose: () => { pw.value = ''; },
    });
  }

  async function remove(u) {
    const ok = await confirmDialog({
      title: 'Delete user',
      message: `Delete user "${u.name}"? Their tokens are revoked immediately.`,
      confirmLabel: 'Delete user', danger: true,
    });
    if (!ok) return;
    try {
      await api.deleteUser(u.id);
      toast(`Deleted user ${u.name}`, 'success');
      await load();
    } catch (e) {
      toastError(e);
    }
  }

  async function grantsDialog(u) {
    let user = u;
    try {
      await refreshWorkspaces();
    } catch (e) {
      return toastError(e);
    }
    const list = h('div', { class: 'grant-list' });
    const wsSel = selectEl(state.workspaces.map((w) => [w.name, w.name]), state.workspaces[0]?.name || '', { 'aria-label': 'Workspace' });
    const accSel = selectEl([['read', 'Read'], ['read-write', 'Read / write']], 'read', { 'aria-label': 'Access' });

    function renderGrants() {
      const entries = Object.entries(user.grants || {}).sort(([a], [b]) => a.localeCompare(b));
      list.replaceChildren(entries.length === 0 ? h('p', { class: 'muted' }, 'No workspace access yet.')
        : h('ul', { class: 'plain-list' }, entries.map(([w, a]) => h('li', { class: 'grant-row' },
          h('span', null, h('strong', null, w), ' ', badge(a === 'read-write' ? 'read / write' : 'read', a === 'read-write' ? 'ok' : '')),
          h('button', { type: 'button', class: 'btn btn-sm btn-danger-outline', 'aria-label': 'Revoke access to ' + w, on: { click: () => revoke(w) } }, 'Revoke')))));
    }
    async function grant() {
      if (!wsSel.value) return;
      try {
        user = await api.grant(user.id, wsSel.value, accSel.value);
        renderGrants();
        load();
      } catch (e) {
        toastError(e);
      }
    }
    async function revoke(w) {
      try {
        user = await api.revoke(user.id, w);
        renderGrants();
        load();
      } catch (e) {
        toastError(e);
      }
    }
    renderGrants();
    openDialog({
      title: 'Workspace access for ' + u.name,
      submitLabel: null, cancelLabel: 'Done',
      body: h('div', null, list,
        h('h3', { class: 'dlg-sub' }, 'Grant access'),
        h('div', { class: 'inline wrap' }, wsSel, accSel,
          h('button', { type: 'button', class: 'btn btn-primary', on: { click: grant } }, 'Grant'))),
    });
  }

  load();
  return () => {
    alive = false;
  };
}
