// Shared UI pieces: toasts, <dialog> helpers, chip input, small components.

import { h, icon, iconButton, uid } from './dom.js';
import { errorMessage } from './api.js';
import { validateTag, MAX_TAGS } from './util.js';

// ---------------------------------------------------------------- toasts

export function toast(message, kind = 'info') {
  const host = document.getElementById('toasts');
  if (!host) return;
  const el = h('div', { class: 'toast ' + kind, role: kind === 'error' ? 'alert' : 'status' }, message);
  host.appendChild(el);
  while (host.children.length > 4) host.firstElementChild.remove(); // keep the stack short
  setTimeout(() => el.remove(), kind === 'error' ? 5000 : 2500);
}

export function toastError(err) {
  toast(errorMessage(err), 'error');
}

// ---------------------------------------------------------------- dialogs

/** Closes and removes every open dialog (used on lock so nothing sensitive stays on screen). */
export function closeAllDialogs() {
  for (const d of document.querySelectorAll('dialog')) {
    for (const f of d.querySelectorAll('input, textarea')) f.value = ''; // drop typed/shown secrets
    try {
      d.close();
    } catch {
      // ignore
    }
    d.remove();
  }
}

/**
 * openDialog({title, body, submitLabel, cancelLabel, danger, wide, onSubmit, onClose, hideCancel})
 * The body sits inside a <form>; Enter submits. onSubmit may be async: throwing shows the
 * message inside the dialog, returning false keeps it open, anything else closes it.
 * Returns {el, close, setBusy, error}.
 */
export function openDialog(opts) {
  const titleId = uid('dlg');
  const errEl = h('div', { class: 'banner error', role: 'alert', hidden: true });
  const submit = opts.submitLabel === null ? null : h('button', {
    type: 'submit', class: 'btn ' + (opts.danger ? 'btn-danger' : 'btn-primary'),
  }, opts.submitLabel || 'Save');
  const cancel = opts.hideCancel ? null : h('button', { type: 'button', class: 'btn', on: { click: () => close() } }, opts.cancelLabel || 'Cancel');
  const form = h('form', { class: 'dlg-form', novalidate: true },
    h('div', { class: 'dlg-body' }, errEl, opts.body),
    h('div', { class: 'dlg-footer' }, cancel, submit));
  const dlg = h('dialog', { class: 'dlg' + (opts.wide ? ' wide' : ''), 'aria-labelledby': titleId },
    h('div', { class: 'dlg-header' },
      h('h2', { id: titleId }, opts.title),
      iconButton('x', 'Close', () => close())),
    form);

  let closed = false;
  function close() {
    if (closed) return;
    closed = true;
    if (dlg.open) dlg.close();
    dlg.remove();
    if (opts.onClose) opts.onClose();
  }
  function error(msg) {
    errEl.textContent = msg || '';
    errEl.hidden = !msg;
  }
  function setBusy(b) {
    if (submit) submit.disabled = b;
  }

  dlg.addEventListener('cancel', (e) => {
    e.preventDefault();
    close();
  });
  dlg.addEventListener('click', (e) => {
    if (e.target === dlg) close(); // click on the backdrop
  });
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    if (!opts.onSubmit) return close();
    error('');
    setBusy(true);
    try {
      const r = await opts.onSubmit();
      if (r !== false) close();
    } catch (err) {
      error(errorMessage(err));
    } finally {
      setBusy(false);
    }
  });

  document.body.appendChild(dlg);
  dlg.showModal();
  const first = dlg.querySelector('[autofocus], input:not([type=hidden]):not([disabled]), select, textarea');
  (first || submit || dlg).focus?.();
  return { el: dlg, close, setBusy, error };
}

/**
 * confirmDialog({title, message, confirmLabel, danger, typeToConfirm}) -> Promise<boolean>.
 * With typeToConfirm the confirm button stays disabled until that exact text is typed.
 */
export function confirmDialog(opts) {
  return new Promise((resolve) => {
    let answered = false;
    const done = (v) => {
      if (!answered) {
        answered = true;
        resolve(v);
      }
    };
    const body = h('div', null, h('p', { class: 'dlg-message' }, opts.message));
    let typed = null;
    if (opts.typeToConfirm) {
      typed = h('input', { type: 'text', autocomplete: 'off', 'aria-label': 'Type ' + opts.typeToConfirm + ' to confirm', spellcheck: 'false' });
      body.append(
        h('p', { class: 'field-hint' }, 'Type ', h('strong', null, opts.typeToConfirm), ' to confirm.'),
        typed);
    }
    const dlg = openDialog({
      title: opts.title,
      body,
      submitLabel: opts.confirmLabel || 'Confirm',
      danger: opts.danger,
      onSubmit: () => {
        if (typed && typed.value !== opts.typeToConfirm) return false;
        done(true);
      },
      onClose: () => done(false),
    });
    if (typed) {
      const btn = dlg.el.querySelector('button[type=submit]');
      btn.disabled = true;
      typed.addEventListener('input', () => {
        btn.disabled = typed.value !== opts.typeToConfirm;
      });
    }
  });
}

// ---------------------------------------------------------------- components

/** <span class="badge kind">text</span> */
export function badge(text, kind = '') {
  return h('span', { class: 'badge' + (kind ? ' ' + kind : '') }, text);
}

export function banner(message, kind = 'error') {
  return h('div', { class: 'banner ' + kind, role: kind === 'error' ? 'alert' : 'status' }, message);
}

export function pageHeader(title, ...actions) {
  return h('div', { class: 'page-header' }, h('h1', null, title), h('div', { class: 'page-actions' }, actions));
}

export function emptyState(title, text, ...actions) {
  return h('div', { class: 'empty' }, h('h3', null, title), text ? h('p', null, text) : null, actions);
}

export function spinner(label = 'Loading…') {
  return h('div', { class: 'loading', role: 'status' }, h('span', { class: 'spinner', 'aria-hidden': 'true' }), label);
}

/**
 * Chip input for tags. opts: {id, label, values, max, onChange, placeholder, validate}
 * Returns {el, input, get(), set(list)}. Tags are lowercased, validated and de-duplicated.
 */
export function chipInput(opts = {}) {
  const max = opts.max ?? MAX_TAGS;
  const validate = opts.validate || validateTag;
  let values = [];
  const id = opts.id || uid('chips');
  const list = h('span', { class: 'chips' });
  const err = h('div', { class: 'field-error', role: 'alert', id: id + '-err' });
  const input = h('input', {
    type: 'text', id, class: 'chip-text', autocomplete: 'off', spellcheck: 'false', autocapitalize: 'off',
    placeholder: opts.placeholder || 'Add tag…', 'aria-describedby': id + '-err',
    'aria-label': opts.ariaLabel || null,
  });
  const box = h('div', { class: 'chip-box', on: { click: () => input.focus() } }, list, input);
  const el = h('div', { class: 'chip-field' }, box, err);

  function render() {
    list.replaceChildren(...values.map((t) => h('span', { class: 'chip' },
      h('span', { class: 'chip-label' }, t),
      h('button', {
        type: 'button', class: 'chip-x', 'aria-label': 'Remove tag ' + t, title: 'Remove',
        on: { click: (e) => { e.stopPropagation(); remove(t); } },
      }, icon('x', 12)))));
  }
  function changed() {
    render();
    if (opts.onChange) opts.onChange([...values]);
  }
  function remove(t) {
    values = values.filter((v) => v !== t);
    err.textContent = '';
    changed();
    input.focus();
  }
  function commit() {
    const raw = input.value.trim().toLowerCase();
    if (!raw) {
      err.textContent = '';
      return true;
    }
    const msg = validate(raw);
    if (msg) {
      err.textContent = msg;
      return false;
    }
    if (!values.includes(raw)) {
      if (values.length >= max) {
        err.textContent = 'At most ' + max + ' tags.';
        return false;
      }
      values.push(raw);
    }
    input.value = '';
    err.textContent = '';
    changed();
    return true;
  }
  input.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' || e.key === ',' || e.key === ' ' || e.key === 'Tab') {
      if (input.value.trim() === '') {
        if (e.key === 'Enter') return; // let the form submit
        if (e.key === ',' || e.key === ' ') e.preventDefault();
        return;
      }
      if (e.key !== 'Tab') e.preventDefault();
      commit();
    } else if (e.key === 'Backspace' && input.value === '' && values.length) {
      remove(values[values.length - 1]);
    }
  });
  input.addEventListener('blur', () => {
    if (input.value.trim()) commit();
  });
  input.addEventListener('input', () => {
    if (err.textContent) err.textContent = '';
  });
  if (opts.values) {
    values = [...opts.values];
    render();
  }
  return {
    el, input,
    get: () => (commit(), [...values]),
    pendingError: () => err.textContent,
    set(list2) {
      values = [...list2];
      err.textContent = '';
      render();
    },
  };
}

/** Renders a list of tags as read-only chips; click handler optional. */
export function tagList(tags, onClick) {
  return h('span', { class: 'chips' }, (tags || []).map((t) => (onClick
    ? h('button', { type: 'button', class: 'chip chip-btn', title: 'Filter by ' + t, on: { click: () => onClick(t) } }, t)
    : h('span', { class: 'chip' }, t))));
}

/** A switch-style checkbox: returns {el, input}. */
export function toggle(label, checked, onChange) {
  const input = h('input', { type: 'checkbox', role: 'switch', checked: !!checked });
  if (onChange) input.addEventListener('change', () => onChange(input.checked));
  const el = h('label', { class: 'switch' }, input, h('span', { class: 'switch-track', 'aria-hidden': 'true' }), h('span', { class: 'switch-label' }, label));
  return { el, input };
}

export function selectEl(options, value, props = {}) {
  const sel = h('select', props, options.map(([v, l]) => h('option', { value: v, selected: v === value }, l)));
  sel.value = value;
  return sel;
}
