// Audit log (admin): filter form and a newest-first table. "Load more" moves the end of the
// time range to the time of the oldest event shown. The log never contains secret values.

import { h, field } from '../dom.js';
import { api, errorMessage } from '../api.js';
import { state, isAdmin } from '../state.js';
import { badge, banner, emptyState, pageHeader, spinner, selectEl } from '../ui.js';
import { replaceQuery } from '../router.js';
import { displayText } from '../display.js';
import {
  KNOWN_ACTIONS, AUDIT_MAX_LIMIT, emptyFilters, validateFilters, filtersToQuery, filtersToUrl, filtersFromUrl,
  mergePage, nextCursor, shiftTime,
} from '../auditfilter.js';

function localTime(iso) {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return displayText(iso, 40);
  const opts = { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', second: '2-digit' };
  if (d.getFullYear() !== new Date().getFullYear()) opts.year = 'numeric';
  return d.toLocaleString(undefined, opts);
}

function utcTime(iso) {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  return d.toISOString().replace('T', ' ').replace(/\.\d+Z$/, '') + ' UTC';
}

function resultBadge(r) {
  return badge(displayText(r, 16), r === 'ok' ? 'ok' : r === 'denied' ? 'warn' : r === 'error' ? 'danger' : '');
}

export function mountAudit(container, { query }) {
  const header = pageHeader('Audit log');
  if (!isAdmin()) {
    container.replaceChildren(header, emptyState("You don't have access", ''));
    return;
  }

  let alive = true;
  let loadSeq = 0;
  let events = [];
  let more = false;
  let applied = filtersFromUrl(query); // the filters the shown events belong to

  // ---- filter form
  const inputs = {};
  const text = (name, label, props = {}, hint) => {
    const input = h('input', { type: 'text', name, autocomplete: 'off', spellcheck: 'false', autocapitalize: 'off', value: applied[name], ...props });
    inputs[name] = field(label, input, { hint });
    return inputs[name];
  };
  const actionList = h('datalist', { id: 'audit-actions' }, KNOWN_ACTIONS.map((a) => h('option', { value: a })));
  const wsList = h('datalist', { id: 'audit-workspaces' }, state.workspaces.map((w) => h('option', { value: w.name })));

  text('user', 'User');
  text('token', 'Token', {}, 'Label or ID');
  text('workspace', 'Workspace', { list: 'audit-workspaces' });
  text('key', 'Key');
  text('action', 'Action', { list: 'audit-actions' }, 'Ends with * for a prefix, e.g. token.*');
  const result = selectEl([['', 'Any'], ['ok', 'ok'], ['denied', 'denied'], ['error', 'error']], applied.result, { name: 'result' });
  inputs.result = field('Result', result);
  const since = h('input', { type: 'date', name: 'since', value: applied.since });
  const until = h('input', { type: 'date', name: 'until', value: applied.until });
  inputs.since = field('From', since, { hint: 'Your local time' });
  inputs.until = field('To', until, { hint: 'Your local time' });
  const limit = h('input', { type: 'number', name: 'limit', min: '1', max: String(AUDIT_MAX_LIMIT), step: '1', class: 'num', value: String(applied.limit) });
  inputs.limit = field('Events per page', limit);

  const applyBtn = h('button', { type: 'submit', class: 'btn btn-primary' }, 'Apply filters');
  const resetBtn = h('button', { type: 'button', class: 'btn btn-ghost', on: { click: reset } }, 'Reset');

  const form = h('form', { class: 'card audit-filters', novalidate: true, 'aria-label': 'Audit log filters', on: { submit: onApply } },
    h('div', { class: 'audit-grid' }, ['user', 'token', 'workspace', 'key', 'action', 'result', 'since', 'until', 'limit'].map((k) => inputs[k].el)),
    h('div', { class: 'form-actions' }, applyBtn, resetBtn),
    actionList, wsList);

  const results = h('div', { class: 'results', 'aria-live': 'polite' });
  container.replaceChildren(header, form, results);

  function readForm() {
    return {
      user: inputs.user.input.value.trim(), token: inputs.token.input.value.trim(), workspace: inputs.workspace.input.value.trim(),
      key: inputs.key.input.value.trim(), action: inputs.action.input.value.trim(), result: result.value,
      since: since.value, until: until.value, limit: limit.value.trim() === '' ? '' : Number(limit.value),
    };
  }

  function writeForm(f) {
    for (const k of ['user', 'token', 'workspace', 'key', 'action']) inputs[k].input.value = f[k];
    result.value = f.result;
    since.value = f.since;
    until.value = f.until;
    limit.value = String(f.limit);
  }

  function showErrors(errors) {
    for (const k of Object.keys(inputs)) inputs[k].error(errors[k] || '');
    return Object.keys(errors).length > 0;
  }

  function onApply(e) {
    e.preventDefault();
    const f = readForm();
    if (showErrors(validateFilters(f))) return;
    if (f.limit === '') f.limit = emptyFilters().limit;
    applied = f;
    replaceQuery(filtersToUrl(f));
    load();
  }

  function reset() {
    applied = emptyFilters();
    writeForm(applied);
    showErrors({});
    replaceQuery({});
    load();
  }

  // ---- loading
  async function load() {
    const seq = ++loadSeq;
    events = [];
    more = false;
    results.replaceChildren(spinner('Loading events…'));
    let page;
    try {
      page = (await api.audit(filtersToQuery(applied))).events || [];
    } catch (e) {
      if (alive && seq === loadSeq) results.replaceChildren(banner(errorMessage(e)));
      return;
    }
    if (!alive || seq !== loadSeq) return;
    events = page;
    more = page.length >= Number(filtersToQuery(applied).limit);
    render();
  }

  async function loadMore(btn) {
    const seq = loadSeq;
    const cursor = nextCursor(events);
    if (!cursor) return;
    btn.disabled = true;
    btn.textContent = 'Loading…';
    const limitN = Number(filtersToQuery(applied).limit);
    try {
      let page = (await api.audit(filtersToQuery(applied, { until: cursor }))).events || [];
      let merged = mergePage(events, page);
      if (merged.added === 0 && page.length > 0) {
        // every event of this page is already shown (a whole page shares one instant): step past it
        const before = shiftTime(cursor, -1);
        if (before) {
          page = (await api.audit(filtersToQuery(applied, { until: before }))).events || [];
          merged = mergePage(events, page);
        }
      }
      if (!alive || seq !== loadSeq) return;
      events = merged.events;
      more = page.length >= limitN && merged.added > 0;
      render();
    } catch (e) {
      if (!alive || seq !== loadSeq) return;
      btn.disabled = false;
      btn.textContent = 'Load more';
      results.prepend(banner(errorMessage(e)));
    }
  }

  function render() {
    if (events.length === 0) {
      results.replaceChildren(emptyState('No events', 'No audit events match these filters.'));
      return;
    }
    const head = ['Time', 'User', 'Token', 'IP', 'Workspace', 'Key', 'Action', 'Result', 'Detail'];
    const hide = new Set(['Token', 'IP', 'Detail']); // folded under other cells on a tablet
    const rows = events.map((ev) => {
      const tokenText = ev.token_label || ev.token_id || '';
      return h('tr', null,
        h('td', { class: 'nowrap' }, h('time', { datetime: ev.time, title: utcTime(ev.time) }, localTime(ev.time))),
        h('td', { class: 'nowrap' }, h('span', { class: 'audit-user' }, displayText(ev.user, 64)),
          h('div', { class: 'narrow-meta' }, tokenText ? h('span', { class: 'chip' }, displayText(tokenText, 40)) : null, h('span', { class: 'mono muted' }, displayText(ev.ip, 45)))),
        h('td', { class: 'narrow-hide' }, tokenText ? h('span', { class: 'chip' }, displayText(tokenText, 40)) : h('span', { class: 'muted' }, '—')),
        h('td', { class: 'narrow-hide mono nowrap' }, displayText(ev.ip, 45)),
        h('td', { class: 'nowrap' }, ev.workspace ? h('span', { class: 'mono' }, displayText(ev.workspace, 64)) : h('span', { class: 'muted' }, '—')),
        h('td', { class: 'key-cell' }, ev.key ? h('span', { class: 'mono key-text' }, displayText(ev.key, 120)) : h('span', { class: 'muted' }, '—')),
        h('td', { class: 'nowrap' }, h('span', { class: 'mono' }, displayText(ev.action, 64)),
          ev.detail ? h('div', { class: 'narrow-meta' }, h('span', { class: 'muted audit-detail', title: displayText(ev.detail) }, displayText(ev.detail, 160))) : null),
        h('td', { class: 'nowrap' }, resultBadge(ev.result)),
        h('td', { class: 'narrow-hide desc-cell' }, ev.detail ? h('span', { title: displayText(ev.detail) }, displayText(ev.detail, 160)) : h('span', { class: 'muted' }, '—')));
    });
    const loadMoreBtn = more ? h('button', { type: 'button', class: 'btn', on: { click: (e) => loadMore(e.currentTarget) } }, 'Load more') : null;
    results.replaceChildren(
      h('div', { class: 'count' }, `Showing ${events.length} event${events.length === 1 ? '' : 's'}, newest first.${more ? '' : ' That is all of them.'}`),
      h('div', { class: 'table-wrap' }, h('table', { class: 'table compact audit-table' },
        h('caption', { class: 'sr-only' }, 'Audit events, newest first'),
        h('thead', null, h('tr', null, head.map((t) => h('th', { scope: 'col', class: hide.has(t) ? 'narrow-hide' : '' }, t)))),
        h('tbody', null, rows))),
      loadMoreBtn ? h('div', { class: 'load-more' }, loadMoreBtn) : null);
  }

  load();
  return () => {
    alive = false;
  };
}
