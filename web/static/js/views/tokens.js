// Tokens: create (shown once), list with last-used time, revoke.

import { h, icon, iconButton, field } from '../dom.js';
import { api, errorMessage } from '../api.js';
import { state, isAdmin } from '../state.js';
import { toast, toastError, confirmDialog, openDialog, badge, banner, emptyState, pageHeader, spinner, selectEl, toggle } from '../ui.js';
import { formatDateTime, relativeTime, parseDuration } from '../util.js';
import { copyWithAutoClear } from '../clipboard.js';
import { refreshWorkspaces } from '../workspaces-store.js';

const TTL_PRESETS = [
  ['1h', '1 hour'], ['8h', '8 hours'], ['24h', '24 hours (default)'], ['72h', '3 days'],
  ['168h', '7 days'], ['720h', '30 days'], ['0', 'Never expires'], ['custom', 'Custom…'],
];

export function mountTokens(container) {
  let alive = true;
  const admin = isAdmin();
  const results = h('div', null, spinner());
  container.replaceChildren(
    pageHeader('Tokens', h('button', { type: 'button', class: 'btn btn-primary', on: { click: createDialog } }, icon('plus', 16), 'Create token')),
    results);

  async function load() {
    try {
      const res = await api.tokens();
      if (alive) render(res.tokens || []);
    } catch (e) {
      if (alive) results.replaceChildren(banner(errorMessage(e)));
    }
  }

  function render(tokens) {
    if (tokens.length === 0) {
      results.replaceChildren(emptyState('No tokens', 'Create a token for the CLI, a script or an AI agent.'));
      return;
    }
    results.replaceChildren(h('div', { class: 'table-wrap' }, h('table', { class: 'table' },
      h('caption', { class: 'sr-only' }, 'Tokens'),
      h('thead', null, h('tr', null, ['Label', 'User', 'Workspaces', 'Restrictions', 'Expires', 'Last used', ''].map((t) => h('th', { scope: 'col' }, t || h('span', { class: 'sr-only' }, 'Actions'))))),
      h('tbody', null, tokens.map((t) => {
        const expired = t.expires_at && Date.parse(t.expires_at) <= Date.now();
        return h('tr', null,
          h('td', null, h('strong', null, t.label || '(no label)')),
          h('td', null, t.user),
          h('td', null, t.workspaces && t.workspaces.length
            ? h('span', { class: 'chips' }, t.workspaces.map((w) => h('span', { class: 'chip' }, w)))
            : h('span', { class: 'muted' }, 'all of the user’s')),
          h('td', null, h('span', { class: 'chips' },
            t.read_only ? badge('read-only') : null, t.run_only ? badge('run-only', 'warn') : null,
            !t.read_only && !t.run_only ? h('span', { class: 'muted' }, '—') : null)),
          h('td', { class: 'nowrap' }, t.expires_at
            ? [h('span', { class: expired ? 'danger-text' : '', title: formatDateTime(t.expires_at) }, relativeTime(t.expires_at)), expired ? [' ', badge('Expired', 'danger')] : null]
            : h('span', { class: 'muted' }, 'never')),
          h('td', { class: 'nowrap' }, t.last_used_at
            ? h('span', { title: formatDateTime(t.last_used_at) }, relativeTime(t.last_used_at))
            : h('span', { class: 'muted' }, 'never')),
          h('td', { class: 'col-actions' }, iconButton('trash', 'Revoke token ' + (t.label || t.id), () => revoke(t), { danger: true })));
      })))));
  }

  async function revoke(t) {
    const ok = await confirmDialog({
      title: 'Revoke token',
      message: `Revoke "${t.label || t.id}" (user ${t.user})? Anything using it stops working on its next request.`,
      confirmLabel: 'Revoke', danger: true,
    });
    if (!ok) return;
    try {
      await api.revokeToken(t.id);
      toast('Token revoked', 'success');
      await load();
    } catch (e) {
      toastError(e);
    }
  }

  async function createDialog() {
    let users = [];
    try {
      await refreshWorkspaces();
      if (admin) users = (await api.users()).users || [];
    } catch (e) {
      return toastError(e);
    }

    const userSel = admin ? selectEl(users.map((u) => [u.name, u.name + (u.role === 'admin' ? ' (admin)' : '')]),
      state.session?.user?.name && users.some((u) => u.name === state.session.user.name) ? state.session.user.name : users[0]?.name || '') : null;
    const fUser = admin ? field('User', userSel, { hint: 'The token acts as this user, never with more access.' }) : null;

    const wsChecks = state.workspaces.map((w) => ({ name: w.name, t: toggle(w.name, false) }));
    const wsBox = h('div', { class: 'check-grid', role: 'group', 'aria-labelledby': 'tk-ws-label' }, wsChecks.map((c) => c.t.el));
    const fWs = h('div', { class: 'field' },
      h('div', { class: 'label', id: 'tk-ws-label' }, 'Workspaces'),
      wsBox,
      h('div', { class: 'field-hint' }, 'Select none to allow all workspaces the user can access.'));

    const ro = toggle('Read-only (cannot write)', false);
    const run = toggle('Run-only (can inject secrets into a process, never read values)', false);
    const ttlSel = selectEl(TTL_PRESETS, '24h');
    const ttlCustom = h('input', { type: 'text', placeholder: 'e.g. 36h or 90m', hidden: true, autocomplete: 'off', 'aria-label': 'Custom lifetime' });
    ttlSel.addEventListener('change', () => { ttlCustom.hidden = ttlSel.value !== 'custom'; if (!ttlCustom.hidden) ttlCustom.focus(); });
    const fTtl = field('Lifetime', h('div', { class: 'stack' }, ttlSel, ttlCustom), { hint: 'Go duration: 90m, 24h, 720h. "0" never expires.' });
    const label = h('input', { type: 'text', maxlength: '100', placeholder: 'e.g. claude-code laptop', autocomplete: 'off' });
    const fLabel = field('Label', label);

    openDialog({
      title: 'Create token', submitLabel: 'Create token', wide: true,
      body: h('div', null, fUser ? fUser.el : null, fWs, h('div', { class: 'field' }, ro.el), h('div', { class: 'field' }, run.el), fTtl.el, fLabel.el),
      onSubmit: async () => {
        let ttl = ttlSel.value;
        if (ttl === 'custom') {
          ttl = ttlCustom.value.trim();
          if (Number.isNaN(parseDuration(ttl))) {
            fTtl.error('Enter a duration such as 90m or 24h.');
            return false;
          }
        }
        fTtl.error('');
        const body = { ttl, label: label.value.trim() };
        if (userSel) body.user = userSel.value;
        const selected = wsChecks.filter((c) => c.t.input.checked).map((c) => c.name);
        if (selected.length) body.workspaces = selected;
        if (ro.input.checked) body.read_only = true;
        if (run.input.checked) body.run_only = true;
        const created = await api.createToken(body);
        showToken(created);
        await load();
      },
    });
  }

  /** The plain token is shown once, here only, and dropped from the DOM when the dialog closes. */
  function showToken(created) {
    const out = h('input', { type: 'text', readOnly: true, class: 'mono token-out', 'aria-label': 'New token', value: created.token, spellcheck: 'false', autocomplete: 'off' });
    const copyBtn = h('button', {
      type: 'button', class: 'btn btn-primary',
      on: {
        click: async () => {
          try {
            await copyWithAutoClear(out.value, state.clipboardClearMs);
            toast(state.clipboardClearMs > 0 ? `Copied. The clipboard clears in ${Math.round(state.clipboardClearMs / 1000)} s.` : 'Copied.');
          } catch (e) {
            toastError(e);
          }
        },
      },
    }, icon('copy', 16), 'Copy token');
    created = null; // the only other reference to the plain token
    openDialog({
      title: 'Token created',
      body: h('div', null,
        banner('Copy this token now. It is shown only once and cannot be retrieved later; if you lose it, revoke it and create a new one.', 'warn'),
        h('div', { class: 'inline token-row' }, out, copyBtn)),
      submitLabel: null, cancelLabel: 'I have copied it',
      onClose: () => { out.value = ''; },
    });
    out.select();
  }

  load();
  return () => {
    alive = false;
  };
}
