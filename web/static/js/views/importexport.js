// Import / export for one workspace: upload a .env or JSON file, download an export.
// Values never reach the page: an import sends the file's bytes and shows only key names;
// an export is streamed into a download and is never rendered.

import { h, icon, field } from '../dom.js';
import { api, errorMessage } from '../api.js';
import { workspaceAccess, onWipe } from '../state.js';
import { toast, openDialog, badge, banner, chipInput, emptyState, pageHeader, selectEl, toggle } from '../ui.js';
import { routeHash } from '../router.js';
import { refreshWorkspaces } from '../workspaces-store.js';
import { fileDrop, guardStrayDrops } from '../filedrop.js';
import { saveResponse, readFileBytes } from '../download.js';
import { displayText } from '../display.js';
import {
  checkImportFile, formatBytes, importFormatFor, importKindLabel, importSections, exportQuery,
} from '../files.js';

const MAX_LISTED = 200; // keys shown per result section

export function mountImportExport(container, { route }) {
  const ws = route.params.ws;
  const access = workspaceAccess(ws);
  const canImport = access === 'read-write';
  const canExport = access === 'read' || access === 'read-write';
  const header = pageHeader('Import / export', badge(ws, 'ws'));

  if (!access) {
    container.replaceChildren(header, emptyState("You don't have access", `There is no workspace "${displayText(ws, 64)}" that you can use.`));
    return;
  }
  if (!canImport && !canExport) {
    container.replaceChildren(header, banner('Your access to this workspace is run-only: secrets can be injected into a process with "ep run" or by an AI agent, but they cannot be imported or exported here.', 'info'));
    return;
  }

  let alive = true;
  let file = null; // the chosen File (a handle: its bytes are read only when importing)
  let importing = false;
  const stopGuard = guardStrayDrops();
  const unwipe = onWipe(() => {
    file = null;
    alive = false;
  });

  const sections = [];

  // ------------------------------------------------------------ import
  if (canImport) {
    const fileInfo = h('div', { class: 'file-info', hidden: true });
    const fileErr = h('div', { class: 'field-error', role: 'alert' });
    const result = h('div', { class: 'import-result', 'aria-live': 'polite' });
    const importBtn = h('button', { type: 'submit', class: 'btn btn-primary', disabled: true }, icon('upload', 16), 'Import');
    const chips = chipInput({ id: 'imp-tags', placeholder: 'Add tag…' });
    const overwrite = toggle('Overwrite existing keys', false);
    const err = h('div', { class: 'banner error', role: 'alert', hidden: true });

    const drop = fileDrop({
      title: 'Drop a .env or JSON file here, or choose one',
      hint: 'Up to 16 MiB. .env files, {"KEY":"value"}, a list of items, or an export document.',
      ariaLabel: 'File to import (.env or JSON)',
      onFile: (f, info) => {
        setFile(f);
        if (info.extra > 0) toast('Only one file is imported at a time. Using ' + displayText(f.name, 60), 'info');
        drop.clear();
      },
    });

    function setFile(f) {
      result.replaceChildren();
      err.hidden = true;
      const msg = checkImportFile(f);
      fileErr.textContent = msg;
      if (msg) {
        file = null;
      } else {
        file = f;
      }
      renderFile();
    }

    function renderFile() {
      if (!file) {
        fileInfo.hidden = true;
        fileInfo.replaceChildren();
        importBtn.disabled = true;
        return;
      }
      fileInfo.hidden = false;
      fileInfo.replaceChildren(
        icon('note', 18),
        h('span', { class: 'file-name mono', title: displayText(file.name) }, displayText(file.name, 80)),
        h('span', { class: 'muted' }, formatBytes(file.size) + ' · ' + importKindLabel(file.name)),
        h('button', { type: 'button', class: 'btn btn-sm btn-ghost', on: { click: () => { file = null; fileErr.textContent = ''; renderFile(); } } }, 'Remove'));
      importBtn.disabled = importing;
    }

    async function doImport(e) {
      e.preventDefault();
      if (importing) return;
      err.hidden = true;
      const msg = checkImportFile(file);
      if (msg) {
        fileErr.textContent = msg;
        return;
      }
      const tags = chips.get();
      if (chips.pendingError()) return;
      importing = true;
      importBtn.disabled = true;
      importBtn.replaceChildren(icon('upload', 16), 'Importing…');
      result.replaceChildren();
      try {
        let bytes = await readFileBytes(file);
        let res;
        try {
          res = await api.importItems(ws, bytes, { overwrite: overwrite.input.checked, tags, format: importFormatFor(file.name) });
        } finally {
          bytes = null; // the file content is not kept
        }
        if (!alive) return;
        file = null;
        renderFile();
        renderResult(res);
        const n = (res.imported || []).length + (res.updated || []).length;
        toast(n ? `Imported ${n} item${n === 1 ? '' : 's'}` : 'Nothing new was imported', n ? 'success' : 'info');
        refreshWorkspaces().catch(() => {});
      } catch (ex) {
        if (!alive) return;
        err.textContent = errorMessage(ex);
        err.hidden = false;
      } finally {
        importing = false;
        if (alive) {
          importBtn.replaceChildren(icon('upload', 16), 'Import');
          importBtn.disabled = !file;
        }
      }
    }

    function renderResult(res) {
      const secs = importSections(res);
      const total = secs.reduce((n, s) => n + s.items.length, 0);
      const counts = h('div', { class: 'result-counts' }, secs.filter((s) => s.id !== 'warnings').map((s) =>
        h('span', { class: 'result-count' }, h('strong', null, String(s.items.length)), ' ' + s.label.toLowerCase())));
      const body = [h('h3', null, 'Result'), counts];
      if (total === 0) body.push(banner('The file has no entries to import.', 'info'));
      for (const s of secs) {
        if (s.items.length === 0) continue;
        const shown = s.items.slice(0, MAX_LISTED);
        const list = s.id === 'warnings'
          ? h('ul', { class: 'plain-list warn-list' }, shown.map((w) => h('li', null, displayText(w, 300))))
          : h('span', { class: 'chips key-chips' }, shown.map((k) => h('span', { class: 'chip mono' }, displayText(k, 80))));
        body.push(h('section', { class: 'result-section', 'data-result': s.id },
          h('h4', null, s.label + ' ', badge(String(s.items.length), s.kind)),
          h('p', { class: 'field-hint' }, s.help),
          list,
          s.items.length > shown.length ? h('p', { class: 'muted' }, `…and ${s.items.length - shown.length} more`) : null));
      }
      body.push(h('div', { class: 'form-actions' }, h('a', { class: 'btn', href: routeHash('items', { ws }) }, 'Open items')));
      result.replaceChildren(h('div', { class: 'card-inset result-box' }, body));
    }

    sections.push(h('section', { class: 'card', 'aria-labelledby': 'imp-h' },
      h('h2', { id: 'imp-h' }, 'Import'),
      h('p', { class: 'muted' }, 'Add secrets to ', h('strong', null, ws), ' from a file. The import is all or nothing: if one entry is invalid, nothing is written.'),
      h('form', { class: 'form', novalidate: true, on: { submit: doImport } },
        err,
        drop.el, fileErr, fileInfo,
        h('div', { class: 'field import-opts' },
          h('label', { for: 'imp-tags' }, 'Tags added to every imported item'),
          chips.el,
          h('div', { class: 'field-hint' }, 'Optional. Press Enter or comma after each tag.')),
        h('div', { class: 'field' }, overwrite.el,
          h('div', { class: 'field-hint' }, 'Off: keys that already exist are skipped. On: they get a new version (an item\'s type is never changed, and identical items are left alone).')),
        h('div', { class: 'form-actions' }, importBtn)),
      result));
  } else {
    sections.push(h('section', { class: 'card' }, h('h2', null, 'Import'),
      banner('You have read access to this workspace, so you can export it but not import into it. Ask an administrator for read / write access.', 'info')));
  }

  // ------------------------------------------------------------ export
  if (canExport) {
    const format = selectEl([['env', '.env file'], ['json', 'JSON (item format)']], 'env');
    const type = selectEl([['', 'Secrets and notes'], ['secret', 'Secrets only'], ['note', 'Notes only']], '');
    const chips = chipInput({ id: 'exp-tags', placeholder: 'Add tag…' });
    const fFormat = field('Format', format, { hint: '.env holds secrets only (notes are left out). JSON keeps types, tags, descriptions and expiry, and can be imported again.' });
    const fType = field('Type', type);

    function startExport(e) {
      e.preventDefault();
      const tags = chips.get();
      if (chips.pendingError()) return;
      confirmExport(exportQuery({ format: format.value, tags, type: type.value }));
    }

    sections.push(h('section', { class: 'card', 'aria-labelledby': 'exp-h' },
      h('h2', { id: 'exp-h' }, 'Export'),
      h('p', { class: 'muted' }, 'Download items of ', h('strong', null, ws), ' as a file. Run-only access cannot export.'),
      banner('An export contains real secret values in clear text. You will be asked to confirm before it downloads.', 'warn'),
      h('form', { class: 'form', novalidate: true, on: { submit: startExport } },
        h('div', { class: 'form-row' }, fFormat.el, fType.el),
        h('div', { class: 'field' }, h('label', { for: 'exp-tags' }, 'Only items with all of these tags'), chips.el,
          h('div', { class: 'field-hint' }, 'Optional. Leave empty to export everything that matches the type.')),
        h('div', { class: 'form-actions' }, h('button', { type: 'submit', class: 'btn btn-primary' }, icon('upload', 16), 'Export…')))));
  }

  function confirmExport(q) {
    const ack = h('input', { type: 'checkbox', id: 'exp-ack' });
    const ackLabel = h('label', { class: 'check-line', for: 'exp-ack' }, ack, h('span', null, 'I understand that this file contains my secrets in clear text.'));
    const scope = [
      ['Workspace', ws],
      ['Format', q.format === 'json' ? 'JSON' : '.env'],
      ['Type', q.type === 'secret' ? 'secrets only' : q.type === 'note' ? 'notes only' : 'secrets and notes'],
      ['Tags', q.tags.length ? q.tags.join(', ') : 'any'],
    ];
    const dlg = openDialog({
      title: 'Download clear-text secrets?',
      submitLabel: 'Download', danger: true,
      body: h('div', null,
        banner('The file will contain the real values of your secrets, unencrypted. Anyone who gets the file can read them. Store it somewhere safe and delete it when you are done. The export is recorded in the audit log.', 'warn'),
        h('dl', { class: 'kv export-scope' }, scope.flatMap(([k, v]) => [h('dt', null, k), h('dd', null, displayText(v, 120))])),
        h('div', { class: 'field' }, ackLabel)),
      onSubmit: async () => {
        if (!ack.checked) {
          dlg.error('Tick the box to confirm.');
          return false;
        }
        const res = await api.exportItems(ws, q);
        const name = await saveResponse(res, `envpin-${ws}.${q.format}`);
        toast('Downloaded ' + name, 'success');
      },
    });
    const submit = dlg.el.querySelector('button[type=submit]');
    submit.disabled = true;
    ack.addEventListener('change', () => {
      submit.disabled = !ack.checked;
    });
    // the dialog moves focus to the first input: that is the checkbox, which is what we want
  }

  container.replaceChildren(header, h('div', { class: 'stack-lg' }, sections));

  return () => {
    alive = false;
    file = null;
    stopGuard();
    unwipe();
  };
}
