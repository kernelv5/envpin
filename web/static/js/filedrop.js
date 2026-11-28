// A file chooser with drag and drop. The <input type=file> is the real control (keyboard and
// screen readers use it); the surrounding label is the drop target.

import { h, icon } from './dom.js';

/**
 * fileDrop({title, hint, ariaLabel, accept, onFile(file, info)}) -> {el, input, clear()}.
 * info.extra is the number of further files that were dropped and ignored.
 */
export function fileDrop(opts) {
  const input = h('input', { type: 'file', class: 'sr-only', 'aria-label': opts.ariaLabel || opts.title, accept: opts.accept || null });
  const el = h('label', { class: 'dropzone' },
    input,
    icon('upload', 28),
    h('span', { class: 'dropzone-title' }, opts.title),
    h('span', { class: 'dropzone-hint' }, opts.hint || ''));

  let depth = 0;
  const setActive = (on) => el.classList.toggle('drag', on);

  el.addEventListener('dragenter', (e) => {
    e.preventDefault();
    depth += 1;
    setActive(true);
  });
  el.addEventListener('dragover', (e) => {
    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy';
  });
  el.addEventListener('dragleave', () => {
    depth = Math.max(0, depth - 1);
    if (depth === 0) setActive(false);
  });
  el.addEventListener('drop', (e) => {
    e.preventDefault();
    depth = 0;
    setActive(false);
    const files = e.dataTransfer ? [...e.dataTransfer.files] : [];
    if (files.length) opts.onFile(files[0], { extra: files.length - 1 });
  });
  input.addEventListener('change', () => {
    const f = input.files && input.files[0];
    if (f) opts.onFile(f, { extra: 0 });
  });

  return {
    el, input,
    clear() {
      input.value = '';
    },
  };
}

/**
 * Stops the browser from opening a file that is dropped outside a drop zone (which would leave
 * the app and lose its in-memory session). Returns the function that removes the guard.
 */
export function guardStrayDrops() {
  const stop = (e) => {
    if (e.dataTransfer && [...(e.dataTransfer.types || [])].includes('Files')) e.preventDefault();
  };
  window.addEventListener('dragover', stop);
  window.addEventListener('drop', stop);
  return () => {
    window.removeEventListener('dragover', stop);
    window.removeEventListener('drop', stop);
  };
}
