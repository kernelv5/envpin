// Form pieces shared by the item editor and the note editor.

import { h, field } from '../dom.js';
import { chipInput } from '../ui.js';
import { MAX_DESCRIPTION, MAX_TAGS, dateInputToISO, isoToDateInput } from '../util.js';

export function tagsField(values, readOnly) {
  const chips = chipInput({ id: 'e-tags', values, max: MAX_TAGS, ariaLabel: null });
  if (readOnly) chips.input.disabled = true;
  const el = h('div', { class: 'field' },
    h('label', { for: 'e-tags' }, 'Tags'),
    chips.el,
    h('div', { class: 'field-hint' }, `Lowercase letters, digits, "-" and "_". Press Enter or comma to add. Up to ${MAX_TAGS}.`));
  return {
    el,
    /** Returns the tags, or null when the pending text is not a valid tag. */
    get() {
      const tags = chips.get();
      return chips.pendingError() ? null : tags;
    },
  };
}

export function descriptionField(value, readOnly) {
  const input = h('textarea', { id: 'e-desc', rows: 2, maxlength: String(MAX_DESCRIPTION), value: value || '', readOnly });
  const counter = h('div', { class: 'field-hint counter', 'aria-live': 'off' });
  const f = field('Description', input);
  const update = () => {
    counter.textContent = `${[...input.value].length}/${MAX_DESCRIPTION}`;
  };
  input.addEventListener('input', update);
  update();
  f.el.append(counter);
  return {
    el: f.el,
    input,
    get: () => input.value,
    error: f.error,
  };
}

export function expiryField(iso, readOnly) {
  const input = h('input', { type: 'date', id: 'e-exp', value: isoToDateInput(iso), disabled: readOnly });
  const clear = h('button', { type: 'button', class: 'btn btn-ghost btn-sm', disabled: readOnly, on: { click: () => { input.value = ''; } } }, 'No expiry');
  const f = field('Expires', h('div', { class: 'inline' }, input, clear));
  // `field` attaches aria to its input argument, i.e. the wrapper; point the label at the date input.
  f.el.querySelector('label').setAttribute('for', 'e-exp');
  const original = iso || null;
  return {
    el: f.el,
    error: f.error,
    /** Returns {ok, value}: value is an RFC 3339 string or null (no expiry). */
    get() {
      if (!input.value) return { ok: true, value: null };
      // an unchanged date keeps the exact stored instant
      if (original && isoToDateInput(original) === input.value) return { ok: true, value: original };
      const v = dateInputToISO(input.value);
      return v ? { ok: true, value: v } : { ok: false, value: null };
    },
  };
}
