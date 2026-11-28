// Pure helpers for import, export and restore files (no DOM). Limits mirror the server
// (internal/api/importexport.go: 16 MiB, internal/api/backup.go: 64 MiB).

export const MAX_IMPORT_BYTES = 16 * 1024 * 1024;
export const MAX_RESTORE_BYTES = 64 * 1024 * 1024;

export function formatBytes(n) {
  if (!Number.isFinite(n) || n < 0) return '';
  if (n < 1024) return n + ' B';
  if (n < 1024 * 1024) return (n / 1024).toFixed(n < 10 * 1024 ? 1 : 0) + ' KiB';
  return (n / (1024 * 1024)).toFixed(1) + ' MiB';
}

/** "json" when the file name says JSON, otherwise '' so the server detects the format itself. */
export function importFormatFor(name) {
  return /\.json$/i.test(String(name || '')) ? 'json' : '';
}

/** What to call the chosen file in the UI. */
export function importKindLabel(name) {
  return importFormatFor(name) === 'json' ? 'JSON' : '.env (format detected on upload)';
}

/** Returns an error message for a file that cannot be imported, '' when it is fine. */
export function checkImportFile(file) {
  if (!file) return 'Choose a .env or JSON file first.';
  if (file.size === 0) return 'The file is empty.';
  if (file.size > MAX_IMPORT_BYTES) return `The file is ${formatBytes(file.size)}; the limit is 16 MiB.`;
  return '';
}

export function checkRestoreFile(file) {
  if (!file) return 'Choose a backup file first.';
  if (file.size === 0) return 'The file is empty.';
  if (file.size > MAX_RESTORE_BYTES) return `The file is ${formatBytes(file.size)}; the limit is 64 MiB.`;
  return '';
}

/** Query parameters of GET .../export. */
export function exportQuery({ format, tags, type } = {}) {
  return {
    format: format === 'json' ? 'json' : 'env',
    tags: [...(tags || [])],
    type: type === 'secret' || type === 'note' ? type : '',
  };
}

/** Counts per outcome and the non-empty sections of an ImportResult, in display order. */
export function importSections(result) {
  const r = result || {};
  const defs = [
    ['imported', 'Imported', 'ok', 'New items that were created.'],
    ['updated', 'Updated', 'ok', 'Existing items that got a new version.'],
    ['unchanged', 'Unchanged', '', 'Existing items that already had the same value and settings.'],
    ['skipped', 'Skipped', 'warn', 'Existing items that were left alone. Turn on overwrite to replace them.'],
    ['warnings', 'Warnings', 'warn', 'Entries that were left out, and why.'],
  ];
  return defs.map(([id, label, kind, help]) => ({ id, label, kind, help, items: Array.isArray(r[id]) ? r[id] : [] }));
}

/** A file name that is safe to hand to the browser: no path parts or control characters. */
export function safeFilename(name, fallback) {
  // eslint-disable-next-line no-control-regex
  let n = String(name || '').replace(/[\u0000-\u001f\u007f"\\/:*?<>|]+/g, '_').replace(/^[. ]+/, '').slice(0, 120);
  if (!n || /^_+$/.test(n)) n = fallback;
  return n;
}

/** The file name from a Content-Disposition header (quoted, plain or RFC 5987), else fallback. */
export function filenameFromDisposition(header, fallback) {
  const h = String(header || '');
  let name = '';
  const star = /filename\*\s*=\s*(?:UTF-8|utf-8)''([^;]+)/.exec(h);
  if (star) {
    try {
      name = decodeURIComponent(star[1].trim());
    } catch {
      name = '';
    }
  }
  if (!name) {
    const quoted = /filename\s*=\s*"((?:[^"\\]|\\.)*)"/.exec(h);
    if (quoted) name = quoted[1].replace(/\\(.)/g, '$1');
    else {
      const plain = /filename\s*=\s*([^;\s]+)/.exec(h);
      if (plain) name = plain[1];
    }
  }
  return safeFilename(name, fallback);
}
