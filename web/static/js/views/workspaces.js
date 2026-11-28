// Workspaces: list, switch, create, delete (create/delete are admin-only).

import { h, icon, iconButton, field } from '../dom.js';
import { api, errorMessage } from '../api.js';
import { state, isAdmin } from '../state.js';
import { toast, toastError, confirmDialog, openDialog, badge, banner, emptyState, pageHeader, spinner } from '../ui.js';
import { routeHash } from '../router.js';
import { validateWorkspaceName, formatDate } from '../util.js';
import { refreshWorkspaces } from '../workspaces-store.js';

export function mountWorkspaces(container) {
  let alive = true;
  const admin = isAdmin();
  const results = h('div', null, spinner());

  const createBtn = admin ? h('button', { type: 'button', class: 'btn btn-primary', on: { click: createDialog } }, icon('plus', 16), 'New workspace') : null;
  container.replaceChildren(pageHeader('Workspaces', createBtn), results);

  async function load() {
    try {
      await refreshWorkspaces();
    } catch (e) {
      if (alive) results.replaceChildren(banner(errorMessage(e)));
      return;
    }
    if (!alive) return;
    render();
  }

  function accessBadge(a) {
    return badge(a === 'read-write' ? 'read / write' : a, a === 'read-write' ? 'ok' : a === 'run' ? 'warn' : '');
  }

  function render() {
    const list = state.workspaces;
    if (list.length === 0) {
      results.replaceChildren(emptyState('No workspaces', 'You have not been granted access to any workspace.'));
      return;
    }
    results.replaceChildren(h('div', { class: 'table-wrap' }, h('table', { class: 'table' },
      h('caption', { class: 'sr-only' }, 'Workspaces'),
      h('thead', null, h('tr', null, ['Name', 'Items', 'Access', 'Created', ''].map((t) => h('th', { scope: 'col' }, t || h('span', { class: 'sr-only' }, 'Actions'))))),
      h('tbody', null, list.map((w) => h('tr', null,
        h('td', null, h('a', { class: 'key-link', href: routeHash('items', { ws: w.name }) }, w.name),
          w.name === state.workspace ? [' ', badge('selected', 'ok')] : null),
        h('td', null, String(w.item_count)),
        h('td', null, accessBadge(w.access)),
        h('td', { class: 'nowrap' }, formatDate(w.created_at)),
        h('td', { class: 'col-actions' }, h('div', { class: 'row-actions' },
          h('a', { class: 'btn btn-sm', href: routeHash('items', { ws: w.name }) }, 'Open'),
          admin && w.name !== 'default' ? iconButton('trash', 'Delete workspace ' + w.name, () => remove(w), { danger: true }) : null))))))));
  }

  function createDialog() {
    const input = h('input', { type: 'text', autocomplete: 'off', spellcheck: 'false', autocapitalize: 'off', maxlength: '64', placeholder: 'e.g. staging' });
    const f = field('Name', input, { required: true, hint: 'Lowercase letters, digits and "-", up to 64 characters.' });
    openDialog({
      title: 'New workspace', body: f.el, submitLabel: 'Create',
      onSubmit: async () => {
        const name = input.value.trim();
        const m = validateWorkspaceName(name);
        f.error(m);
        if (m) return false;
        await api.createWorkspace(name);
        toast(`Created workspace ${name}`, 'success');
        await load();
      },
    });
  }

  async function remove(w) {
    const hasItems = w.item_count > 0;
    const ok = await confirmDialog({
      title: 'Delete workspace',
      message: hasItems
        ? `Workspace "${w.name}" still contains ${w.item_count} item${w.item_count === 1 ? '' : 's'}. Deleting it permanently removes all of them (force delete).`
        : `Delete the empty workspace "${w.name}"?`,
      confirmLabel: hasItems ? 'Force delete' : 'Delete',
      danger: true,
      typeToConfirm: hasItems ? w.name : undefined,
    });
    if (!ok) return;
    try {
      await api.deleteWorkspace(w.name, hasItems);
      toast(`Deleted workspace ${w.name}`, 'success');
      if (state.workspace === w.name) state.workspace = '';
      await load();
    } catch (e) {
      toastError(e);
    }
  }

  load();
  return () => {
    alive = false;
  };
}
