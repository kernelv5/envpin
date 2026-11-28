// Note editor: Markdown textarea with a live preview (fenced code gets syntax highlighting).

import { h, field } from '../dom.js';
import { api, errorMessage, ApiError } from '../api.js';
import { canWrite, onWipe, holdForm } from '../state.js';
import { toast, banner, pageHeader, spinner, toggle, badge } from '../ui.js';
import { routeHash } from '../router.js';
import { validateItemKey, MAX_VALUE_BYTES } from '../util.js';
import { renderMarkdown } from '../markdown.js';
import { tagsField, descriptionField, expiryField } from './editorparts.js';

export function mountNoteEditor(container, { route }) {
  const ws = route.params.ws;
  const isNew = route.name === 'note-new';
  const origKey = route.params.key || '';
  let alive = true;
  let wipeForm = () => {};
  let releaseForm = () => {};
  let previewTimer = null;
  const unwipe = onWipe(() => {
    alive = false;
    wipeForm();
    releaseForm();
  });

  const backHref = routeHash('notes', { ws });
  const title = isNew ? 'New note' : origKey;
  container.replaceChildren(pageHeader(title, badge(ws, 'ws')), spinner());

  if (isNew && !canWrite(ws)) {
    container.replaceChildren(pageHeader(title, badge(ws, 'ws')), banner("You don't have access"));
  } else if (isNew) {
    buildForm(null);
  } else {
    // Opening a note in the editor is a reveal (logged), same rule as items.
    api.getItem(ws, origKey, { reveal: true }).then((item) => {
      if (!alive) return;
      if (item.type !== 'note') {
        location.replace(routeHash('item-edit', { ws, key: origKey }));
        return;
      }
      buildForm(item);
    }).catch((e) => {
      if (!alive) return;
      container.replaceChildren(pageHeader(title, badge(ws, 'ws')),
        banner(e instanceof ApiError && e.status === 404 ? `"${origKey}" was not found.` : errorMessage(e)),
        h('a', { class: 'btn', href: backHref }, 'Back to notes'));
    });
  }

  function buildForm(item) {
    const readOnly = !canWrite(ws);

    const keyInput = h('input', {
      type: 'text', id: 'n-title', value: item ? item.key : '', disabled: !isNew, autocomplete: 'off', placeholder: 'Title', maxlength: '200',
    });
    const fKey = field('Title', keyInput, { required: true });

    const text = h('textarea', {
      id: 'n-body', class: 'mono md-input', rows: 18, spellcheck: 'false', value: item ? item.value : '', readOnly,
      placeholder: '# Heading\n\nWrite Markdown. Use ```js fences for code.',
    });
    const preview = h('div', { class: 'md-preview', 'aria-live': 'off' });
    const bodyErr = h('div', { class: 'field-error', role: 'alert' });

    function renderPreview() {
      preview.replaceChildren(renderMarkdown(text.value, document));
    }
    text.addEventListener('input', () => {
      clearTimeout(previewTimer);
      previewTimer = setTimeout(renderPreview, 120);
    });
    renderPreview();

    const editorPane = h('div', { class: 'field md-pane' }, h('label', { for: 'n-body' }, 'Markdown', h('span', { class: 'req', 'aria-hidden': 'true' }, ' *')), text, bodyErr);
    const previewPane = h('div', { class: 'field md-pane' }, h('div', { class: 'label', id: 'n-prev-label' }, 'Preview'),
      h('div', { class: 'md-preview-box', role: 'region', 'aria-labelledby': 'n-prev-label' }, preview));

    const sens = toggle('Sensitive (mask in lists and CLI output)', item ? item.sensitive : true);
    sens.input.disabled = readOnly;
    const tags = tagsField(item ? item.tags : [], readOnly);
    const desc = descriptionField(item ? item.description : '', readOnly);
    const exp = expiryField(item ? item.expires_at : null, readOnly);

    const formErr = h('div', { class: 'banner error', role: 'alert', hidden: true });
    const saveBtn = h('button', { type: 'submit', class: 'btn btn-primary' }, 'Save');

    async function save() {
      formErr.hidden = true;
      fKey.error('');
      bodyErr.textContent = '';
      exp.error('');
      let bad = false;
      const key = keyInput.value.trim();
      if (isNew) {
        const m = validateItemKey(key, 'note');
        if (m) { fKey.error(m); bad = true; }
      }
      const value = text.value;
      if (value.trim() === '') { bodyErr.textContent = 'A note cannot be empty.'; bad = true; }
      else if (new TextEncoder().encode(value).length > MAX_VALUE_BYTES) { bodyErr.textContent = 'The note is larger than 1 MB.'; bad = true; }
      const tagList = tags.get();
      if (tagList === null) bad = true;
      const e = exp.get();
      if (!e.ok) { exp.error('Enter a valid date.'); bad = true; }
      if (bad) return;

      saveBtn.disabled = true;
      try {
        await api.putItem(ws, isNew ? key : origKey, {
          value, type: 'note', sensitive: sens.input.checked, tags: tagList,
          description: desc.get().trim(), expires_at: e.value,
        });
        toast(`Saved ${isNew ? key : origKey}`, 'success');
        location.hash = backHref;
      } catch (ex) {
        formErr.textContent = ex instanceof ApiError && ex.status === 401
          ? 'Your session expired. Your changes are kept: sign in in the dialog, then press Save again.'
          : errorMessage(ex);
        formErr.hidden = false;
        formErr.scrollIntoView({ block: 'nearest' });
      } finally {
        saveBtn.disabled = false;
      }
    }

    wipeForm = () => {
      text.value = '';
      preview.replaceChildren();
    };

    const form = h('form', { class: 'card form', novalidate: true, on: { submit: (ev) => { ev.preventDefault(); if (!readOnly) save(); } } },
      readOnly ? banner('You have read-only access to this workspace.', 'info') : null,
      formErr, fKey.el,
      h('div', { class: 'md-split' }, editorPane, previewPane),
      tags.el, desc.el, exp.el, h('div', { class: 'field' }, sens.el),
      h('div', { class: 'form-actions' },
        readOnly ? null : saveBtn,
        h('a', { class: 'btn', href: backHref }, readOnly ? 'Back' : 'Cancel')));

    releaseForm = holdForm(); // a 401 now keeps this form and asks for a login over the page
    container.replaceChildren(pageHeader(title, badge(ws, 'ws')), form);
    (isNew ? keyInput : text).focus();
  }

  return () => {
    alive = false;
    clearTimeout(previewTimer);
    wipeForm();
    releaseForm();
    unwipe();
  };
}
