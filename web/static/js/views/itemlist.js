// Shared list screen for Items (secrets, any type via filter) and Notes (type=note).
// Values: lists are fetched masked. The eye icon fetches one value with reveal=true and shows
// it for that row only; navigation, re-hiding or locking drops it from memory.

import { h, icon, iconButton } from '../dom.js';
import { api, errorMessage, ApiError } from '../api.js';
import { state, canWrite, onWipe, workspaceAccess } from '../state.js';
import {
  toast, toastError, confirmDialog, openDialog, badge, banner, chipInput, tagList, emptyState, pageHeader, spinner, selectEl,
} from '../ui.js';
import { replaceQuery, routeHash } from '../router.js';
import { copyWithAutoClear } from '../clipboard.js';
import { isExpired, formatDate, formatDateTime } from '../util.js';

function filtersFromQuery(query, kind) {
  let type;
  if (kind === 'notes') type = 'note';
  else {
    const q = query.get('type');
    type = q === 'all' ? '' : q === 'note' || q === 'secret' ? q : 'secret';
  }
  return { tags: query.getAll('tag'), type, search: query.get('q') || '' };
}

function filtersToQuery(f, kind) {
  return {
    tag: f.tags,
    type: kind === 'items' ? (f.type === 'secret' ? undefined : f.type === '' ? 'all' : f.type) : undefined,
    q: f.search,
  };
}

export function mountItemList(container, { route, query }, kind) {
  const ws = route.params.ws;
  const isNotes = kind === 'notes';
  const filters = filtersFromQuery(query, kind);
  const write = canWrite(ws);
  const revealed = new Map(); // key -> value, this view only
  let alive = true;
  let loadSeq = 0;
  let searchTimer = null;

  const unwipe = onWipe(() => {
    revealed.clear();
    alive = false;
  });

  // ---- header
  const newBtn = write
    ? h('a', { class: 'btn btn-primary', href: routeHash(isNotes ? 'note-new' : 'item-new', { ws }) }, icon('plus', 16), isNotes ? 'New note' : 'New item')
    : null;
  const header = pageHeader(isNotes ? 'Notes' : 'Items', badge(ws, 'ws'), newBtn);

  // ---- filters
  const search = h('input', {
    type: 'search', id: 'f-search', value: filters.search, placeholder: isNotes ? 'Title, tags, description' : 'Key, tags, description',
    autocomplete: 'off', spellcheck: 'false',
  });
  const typeSel = isNotes ? null : selectEl([['secret', 'Secrets'], ['note', 'Notes'], ['', 'All']], filters.type, { id: 'f-type' });
  const chips = chipInput({
    id: 'f-tags', values: filters.tags, placeholder: 'Add tag filter…',
    onChange: (tags) => {
      filters.tags = tags;
      refresh();
    },
  });
  const clearBtn = h('button', { type: 'button', class: 'btn btn-ghost', on: { click: clearFilters } }, 'Clear filters');

  function clearFilters() {
    filters.tags = [];
    filters.search = '';
    search.value = '';
    chips.set([]);
    if (typeSel) {
      filters.type = 'secret';
      typeSel.value = 'secret';
    }
    refresh();
  }

  search.addEventListener('input', () => {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      filters.search = search.value.trim();
      refresh();
    }, 250);
  });
  if (typeSel) {
    typeSel.addEventListener('change', () => {
      filters.type = typeSel.value;
      refresh();
    });
  }

  const filterBar = h('div', { class: 'filter-bar card' },
    h('div', { class: 'field grow' }, h('label', { for: 'f-search' }, 'Search'), search),
    typeSel ? h('div', { class: 'field' }, h('label', { for: 'f-type' }, 'Type'), typeSel) : null,
    h('div', { class: 'field grow' }, h('label', { for: 'f-tags' }, 'Tags (all must match)'), chips.el),
    h('div', { class: 'field' }, clearBtn));

  const results = h('div', { class: 'results', 'aria-live': 'polite' });
  container.replaceChildren(header, filterBar, results);

  // ---- loading
  function refresh() {
    replaceQuery(filtersToQuery(filters, kind));
    return load();
  }

  async function load() {
    const seq = ++loadSeq;
    if (workspaceAccess(ws) === 'run') {
      results.replaceChildren(banner('Your access to this workspace is run-only: use "ep run" or an AI agent to inject its secrets. Values cannot be listed here.', 'info'));
      return;
    }
    results.replaceChildren(spinner());
    let list;
    try {
      list = await api.listItems(ws, { tags: filters.tags, type: filters.type, search: filters.search });
    } catch (e) {
      if (seq !== loadSeq || !alive) return;
      results.replaceChildren(
        banner(e instanceof ApiError && e.status === 404 ? `Workspace "${ws}" was not found.` : errorMessage(e)),
        h('button', { type: 'button', class: 'btn', on: { click: load } }, 'Retry'));
      return;
    }
    if (seq !== loadSeq || !alive) return;
    render(list.items || []);
  }

  function render(items) {
    // drop revealed values of rows that are no longer listed
    for (const k of [...revealed.keys()]) if (!items.some((i) => i.key === k)) revealed.delete(k);
    const filtered = filters.tags.length || filters.search || (!isNotes && filters.type !== 'secret');
    if (items.length === 0) {
      results.replaceChildren(filtered
        ? emptyState('No matches', 'No ' + (isNotes ? 'notes' : 'items') + ' match these filters.', clearBtnClone())
        : emptyState(isNotes ? 'No notes yet' : 'No items yet',
          write ? (isNotes ? 'Create a Markdown note for this workspace.' : 'Add your first secret to this workspace.') : 'This workspace is empty.',
          newBtn ? h('a', { class: 'btn btn-primary', href: newBtn.getAttribute('href') }, isNotes ? 'New note' : 'New item') : null));
      return;
    }
    // [label, class]; narrow-hide columns are dropped on tablets (their facts move into the key cell)
    const head = isNotes
      ? [['Title'], ['Tags'], ['Description', 'narrow-hide'], ['Updated'], ['']]
      : [['Key'], ['Value'], ['Type', 'narrow-hide'], ['Tags'], ['Expires', 'narrow-hide'], ['']];
    const table = h('table', { class: 'table' },
      h('caption', { class: 'sr-only' }, isNotes ? 'Notes' : 'Items'),
      h('thead', null, h('tr', null, head.map(([t, cls]) => h('th', { scope: 'col', class: t === '' ? 'col-actions' : cls || null }, t || h('span', { class: 'sr-only' }, 'Actions'))))),
      h('tbody', null, items.map((it) => (isNotes ? noteRow(it) : itemRow(it)))));
    results.replaceChildren(
      h('p', { class: 'count' }, items.length + (items.length === 1 ? ' result' : ' results')),
      h('div', { class: 'table-wrap' }, table));
  }

  function clearBtnClone() {
    return h('button', { type: 'button', class: 'btn', on: { click: clearFilters } }, 'Clear filters');
  }

  function addTagFilter(t) {
    if (!filters.tags.includes(t)) {
      filters.tags.push(t);
      chips.set(filters.tags);
      refresh();
    }
  }

  // ---- rows
  function expiryCell(it) {
    if (!it.expires_at) return h('td', { class: 'muted narrow-hide' }, '—');
    return h('td', { class: 'narrow-hide' },
      h('span', { class: isExpired(it) ? 'danger-text' : '' }, formatDate(it.expires_at)),
      isExpired(it) ? [' ', badge('Expired', 'danger')] : null);
  }

  function editHref(it) {
    return routeHash(it.type === 'note' ? 'note-edit' : 'item-edit', { ws, key: it.key });
  }

  function keyCell(it) {
    return h('td', { class: 'key-cell' },
      h('a', { class: 'mono key-link', href: editHref(it), title: it.key }, it.key),
      it.description ? h('div', { class: 'desc', title: it.description }, it.description) : null,
      // shown on tablets only, where the Type and Expires columns are hidden
      h('div', { class: 'narrow-meta' },
        it.type === 'note' ? badge('note', 'note') : null,
        it.type !== 'note' && !it.sensitive ? badge('clear text', 'warn') : null,
        it.expires_at ? h('span', { class: isExpired(it) ? 'danger-text' : 'muted' }, (isExpired(it) ? 'Expired ' : 'Expires ') + formatDate(it.expires_at)) : null));
  }

  function actions(it, extra) {
    return h('td', { class: 'col-actions' }, h('div', { class: 'row-actions' },
      extra,
      iconButton('history', 'Version history of ' + it.key, () => showHistory(it)),
      write ? h('a', { class: 'icon-btn', href: editHref(it), 'aria-label': 'Edit ' + it.key, title: 'Edit' }, icon('edit')) : null,
      write ? iconButton('trash', 'Delete ' + it.key, () => remove(it), { danger: true }) : null));
  }

  function itemRow(it) {
    const isNote = it.type === 'note';
    const valueText = h('span', { class: 'mono value-text' });
    const eye = h('button', { type: 'button', class: 'icon-btn', 'aria-pressed': 'false' });
    const showEye = it.sensitive && !isNote;

    function update() {
      const shown = revealed.has(it.key);
      if (isNote) valueText.textContent = 'Markdown note';
      else if (shown) valueText.textContent = revealed.get(it.key);
      else valueText.textContent = it.value;
      valueText.classList.toggle('revealed', shown);
      valueText.classList.toggle('muted', isNote);
      eye.replaceChildren(icon(shown ? 'eye-off' : 'eye'));
      const label = (shown ? 'Hide value of ' : 'Reveal value of ') + it.key;
      eye.setAttribute('aria-label', label);
      eye.setAttribute('title', label);
      eye.setAttribute('aria-pressed', shown ? 'true' : 'false');
    }
    eye.addEventListener('click', async () => {
      if (revealed.has(it.key)) {
        revealed.delete(it.key);
        return update();
      }
      eye.disabled = true;
      try {
        const full = await api.getItem(ws, it.key, { reveal: true });
        if (alive) revealed.set(it.key, full.value);
      } catch (e) {
        toastError(e);
      } finally {
        eye.disabled = false;
        if (alive) update();
      }
    });
    update();

    const copyBtn = iconButton('copy', 'Copy value of ' + it.key, async () => {
      try {
        let v = revealed.get(it.key);
        if (v === undefined) {
          if (!it.sensitive && !it.masked) v = it.value;
          else v = (await api.getItem(ws, it.key, { reveal: true })).value;
        }
        await copyWithAutoClear(v, state.clipboardClearMs);
        v = null;
        toast(state.clipboardClearMs > 0
          ? `Copied. The clipboard clears in ${Math.round(state.clipboardClearMs / 1000)} s.` : 'Copied.');
      } catch (e) {
        toastError(e);
      }
    });

    return h('tr', null,
      keyCell(it),
      h('td', { class: 'value-cell' }, h('div', { class: 'value-wrap' }, valueText, showEye ? eye : null),
        !it.sensitive ? h('span', { class: 'sr-only' }, 'not sensitive') : null),
      h('td', { class: 'narrow-hide' }, badge(it.type, it.type === 'note' ? 'note' : 'secret'), it.sensitive ? null : [' ', badge('clear text', 'warn')]),
      h('td', null, tagList(it.tags, addTagFilter)),
      expiryCell(it),
      actions(it, copyBtn));
  }

  function noteRow(it) {
    return h('tr', null,
      h('td', { class: 'key-cell' }, h('a', { class: 'key-link', href: editHref(it), title: it.key }, it.key),
        it.description ? h('div', { class: 'narrow-meta muted', title: it.description }, it.description) : null),
      h('td', null, tagList(it.tags, addTagFilter)),
      h('td', { class: 'desc-cell narrow-hide' }, it.description || h('span', { class: 'muted' }, '—')),
      h('td', { class: 'nowrap', title: formatDateTime(it.updated_at) }, formatDate(it.updated_at),
        isExpired(it) ? [' ', badge('Expired', 'danger')] : null),
      actions(it, null));
  }

  // ---- actions
  async function remove(it) {
    const ok = await confirmDialog({
      title: 'Delete ' + (isNotes || it.type === 'note' ? 'note' : 'item'),
      message: `Delete "${it.key}" from workspace "${ws}"? Its version history is deleted too. This cannot be undone.`,
      confirmLabel: 'Delete', danger: true,
    });
    if (!ok) return;
    try {
      await api.deleteItem(ws, it.key);
      revealed.delete(it.key);
      toast(`Deleted ${it.key}`, 'success');
      load();
    } catch (e) {
      toastError(e);
    }
  }

  function showHistory(it) {
    const body = h('div', null, spinner());
    const dlg = openDialog({ title: 'History: ' + it.key, body, wide: true, submitLabel: null, cancelLabel: 'Close' });

    async function loadVersions() {
      try {
        const res = await api.versions(ws, it.key);
        const vs = res.versions || [];
        if (!alive) return dlg.close();
        body.replaceChildren(vs.length === 0 ? h('p', { class: 'muted' }, 'No history.') : h('div', { class: 'table-wrap' },
          h('table', { class: 'table compact' },
            h('thead', null, h('tr', null, ['Version', 'Value', 'Changed', 'By', ''].map((t) => h('th', { scope: 'col' }, t || h('span', { class: 'sr-only' }, 'Actions'))))),
            h('tbody', null, vs.map((v, idx) => h('tr', null,
              h('td', null, 'v' + v.version, idx === 0 ? [' ', badge('current', 'ok')] : null),
              h('td', { class: 'mono value-cell' }, h('div', { class: 'value-wrap' }, h('span', { class: 'value-text' }, v.type === 'note' ? 'Markdown note' : v.value))),
              h('td', { class: 'nowrap' }, formatDateTime(v.updated_at)),
              h('td', null, v.updated_by || ''),
              h('td', { class: 'col-actions' }, idx > 0 && write
                ? h('button', { type: 'button', class: 'btn btn-sm', on: { click: () => rollback(v) } }, icon('rollback', 14), 'Roll back')
                : null)))))));
      } catch (e) {
        body.replaceChildren(banner(errorMessage(e)));
      }
    }

    async function rollback(v) {
      const ok = await confirmDialog({
        title: 'Roll back',
        message: `Restore "${it.key}" to version ${v.version}? This creates a new version with that value.`,
        confirmLabel: 'Roll back',
      });
      if (!ok) return;
      try {
        await api.rollback(ws, it.key, v.version);
        toast(`Rolled back ${it.key} to v${v.version}`, 'success');
        revealed.delete(it.key);
        await loadVersions();
        load();
      } catch (e) {
        toastError(e);
      }
    }
    loadVersions();
  }

  load();

  return () => {
    alive = false;
    clearTimeout(searchTimer);
    revealed.clear();
    unwipe();
  };
}
