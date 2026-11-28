// Item (secret) editor: key, value, type, sensitive, tags, description, expiry, generator.

import { h, field, icon } from '../dom.js';
import { api, errorMessage, ApiError } from '../api.js';
import { canWrite, onWipe, holdForm } from '../state.js';
import { toast, banner, pageHeader, spinner, selectEl, toggle, badge } from '../ui.js';
import { navigate, routeHash } from '../router.js';
import { validateItemKey, MAX_VALUE_BYTES } from '../util.js';
import { generatePassword, MIN_LENGTH, MAX_LENGTH } from '../generator.js';
import { tagsField, descriptionField, expiryField } from './editorparts.js';

export function mountItemEditor(container, { route }) {
  const ws = route.params.ws;
  const isNew = route.name === 'item-new';
  const origKey = route.params.key || '';
  let alive = true;
  let wipeForm = () => {};
  let releaseForm = () => {};
  const unwipe = onWipe(() => {
    alive = false;
    wipeForm();
    releaseForm();
  });

  const backHref = routeHash('items', { ws });
  const title = isNew ? 'New item' : 'Edit ' + origKey;
  container.replaceChildren(pageHeader(title, badge(ws, 'ws')), spinner());

  if (isNew && !canWrite(ws)) {
    container.replaceChildren(pageHeader(title, badge(ws, 'ws')), banner("You don't have access"));
  } else if (isNew) {
    buildForm(null);
  } else {
    // Editing needs the real value: reveal=true (recorded in the audit log as a reveal).
    api.getItem(ws, origKey, { reveal: true }).then((item) => {
      if (!alive) return;
      if (item.type === 'note') {
        location.replace(routeHash('note-edit', { ws, key: origKey }));
        return;
      }
      buildForm(item);
    }).catch((e) => {
      if (!alive) return;
      container.replaceChildren(pageHeader(title, badge(ws, 'ws')),
        banner(e instanceof ApiError && e.status === 404 ? `"${origKey}" was not found.` : errorMessage(e)),
        h('a', { class: 'btn', href: backHref }, 'Back to items'));
    });
  }

  function buildForm(item) {
    const readOnly = !canWrite(ws);

    // key + type
    const keyInput = h('input', {
      type: 'text', id: 'e-key', class: 'mono', value: item ? item.key : '', disabled: !isNew, autocomplete: 'off',
      spellcheck: 'false', autocapitalize: 'off', placeholder: 'e.g. DATABASE_URL',
    });
    const fKey = field('Key', keyInput, { required: true, hint: 'A valid environment variable name.' });
    const typeSel = selectEl([['secret', 'Secret'], ['note', 'Note']], 'secret', { id: 'e-type', disabled: !isNew });
    typeSel.addEventListener('change', () => {
      if (typeSel.value === 'note') navigate('note-new', { ws }); // notes have their own editor
    });
    const fType = field('Type', typeSel);

    // value
    let multiline = !!item && item.value.includes('\n');
    let valueEl = null;
    const valueHost = h('div', { class: 'value-host' });
    const showBtn = h('button', { type: 'button', class: 'btn btn-sm', 'aria-pressed': 'false' });
    const multiBtn = h('button', { type: 'button', class: 'btn btn-sm', 'aria-pressed': 'false' });
    let shown = false;

    function makeValueEl(text) {
      const common = { id: 'e-value', autocomplete: 'off', spellcheck: 'false', autocapitalize: 'off', value: text, readOnly };
      return multiline
        ? h('textarea', { ...common, rows: 6, class: 'mono' })
        : h('input', { ...common, type: shown ? 'text' : 'password', class: 'mono', autocomplete: 'new-password' });
    }
    function mountValue(text) {
      valueEl = makeValueEl(text);
      valueHost.replaceChildren(valueEl);
      showBtn.disabled = multiline;
      showBtn.textContent = multiline ? 'Shown (multi-line)' : shown ? 'Hide' : 'Show';
      showBtn.setAttribute('aria-pressed', String(shown));
      multiBtn.textContent = multiline ? 'Single line' : 'Multi-line';
      multiBtn.setAttribute('aria-pressed', String(multiline));
    }
    showBtn.addEventListener('click', () => {
      shown = !shown;
      mountValue(valueEl.value);
    });
    multiBtn.addEventListener('click', () => {
      multiline = !multiline;
      mountValue(valueEl.value);
    });
    mountValue(item ? item.value : '');
    const fValueLabel = h('label', { for: 'e-value' }, 'Value', h('span', { class: 'req', 'aria-hidden': 'true' }, ' *'));
    const valueErr = h('div', { class: 'field-error', role: 'alert' });
    const fValue = h('div', { class: 'field' }, fValueLabel, valueHost,
      h('div', { class: 'inline wrap' }, readOnly ? null : [showBtn, multiBtn]), valueErr);

    // generator
    const lenNum = h('input', { type: 'number', id: 'g-len-n', min: String(MIN_LENGTH), max: String(MAX_LENGTH), value: '24', class: 'num' });
    const lenRange = h('input', { type: 'range', id: 'g-len', min: String(MIN_LENGTH), max: String(MAX_LENGTH), value: '24', 'aria-label': 'Password length' });
    lenRange.addEventListener('input', () => { lenNum.value = lenRange.value; });
    lenNum.addEventListener('input', () => {
      const n = parseInt(lenNum.value, 10);
      if (n >= MIN_LENGTH && n <= MAX_LENGTH) lenRange.value = String(n);
    });
    const gLetters = toggle('Letters', true);
    const gDigits = toggle('Digits', true);
    const gSymbols = toggle('Symbols', true);
    const genErr = h('div', { class: 'field-error', role: 'alert' });
    const genBtn = h('button', { type: 'button', class: 'btn', on: { click: generate } }, icon('wand', 16), 'Generate');
    function generate() {
      genErr.textContent = '';
      const length = parseInt(lenNum.value, 10);
      try {
        const pw = generatePassword({
          length, letters: gLetters.input.checked, digits: gDigits.input.checked, symbols: gSymbols.input.checked,
        });
        multiline = false;
        shown = true; // show the result so the person can see what was generated
        mountValue(pw);
        valueErr.textContent = '';
      } catch (e) {
        genErr.textContent = e instanceof RangeError ? `Length must be between ${MIN_LENGTH} and ${MAX_LENGTH}.` : e.message;
      }
    }
    const generator = readOnly ? null : h('details', { class: 'generator card-inset' },
      h('summary', null, 'Password generator'),
      h('div', { class: 'gen-grid' },
        h('div', { class: 'field' }, h('label', { for: 'g-len-n' }, 'Length (' + MIN_LENGTH + '–' + MAX_LENGTH + ')'),
          h('div', { class: 'inline' }, lenRange, lenNum)),
        h('div', { class: 'gen-toggles' }, gLetters.el, gDigits.el, gSymbols.el),
        h('div', null, genBtn)),
      genErr);

    // sensitive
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
      valueErr.textContent = '';
      desc.error('');
      exp.error('');
      let bad = false;
      const key = keyInput.value.trim();
      if (isNew) {
        const m = validateItemKey(key, 'secret');
        if (m) { fKey.error(m); bad = true; }
      }
      const value = valueEl.value;
      if (value === '') { valueErr.textContent = 'A value is required.'; bad = true; }
      else if (new TextEncoder().encode(value).length > MAX_VALUE_BYTES) { valueErr.textContent = 'The value is larger than 1 MB.'; bad = true; }
      const tagList = tags.get();
      if (tagList === null) bad = true;
      const e = exp.get();
      if (!e.ok) { exp.error('Enter a valid date.'); bad = true; }
      if (bad) return;

      const body = {
        value, type: 'secret', sensitive: sens.input.checked, tags: tagList,
        description: desc.get().trim(), expires_at: e.value,
      };
      saveBtn.disabled = true;
      try {
        await api.putItem(ws, isNew ? key : origKey, body);
        wipeForm();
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
      if (valueEl) valueEl.value = '';
    };

    const form = h('form', { class: 'card form', novalidate: true, on: { submit: (ev) => { ev.preventDefault(); if (!readOnly) save(); } } },
      readOnly ? banner('You have read-only access to this workspace.', 'info') : null,
      formErr,
      h('div', { class: 'form-row' }, fKey.el, fType.el),
      fValue, generator, h('div', { class: 'field' }, sens.el),
      tags.el, desc.el, exp.el,
      h('div', { class: 'form-actions' },
        readOnly ? null : saveBtn,
        h('a', { class: 'btn', href: backHref }, readOnly ? 'Back' : 'Cancel')));

    releaseForm = holdForm(); // a 401 now keeps this form and asks for a login over the page
    container.replaceChildren(pageHeader(title, badge(ws, 'ws')), form);
    (isNew ? keyInput : valueEl).focus();
  }

  return () => {
    alive = false;
    wipeForm();
    releaseForm();
    unwipe();
  };
}
