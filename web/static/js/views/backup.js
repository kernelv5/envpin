// Backup and restore (admin). A backup is one file, encrypted with a passphrase the admin
// chooses (Argon2id + AES-256-GCM on the server). Restore replaces ALL data after the admin
// types RESTORE. Passphrases are only held in input fields and are cleared after use, on lock
// and when leaving the page; they are never stored.

import { h, icon, field } from '../dom.js';
import { api, errorMessage } from '../api.js';
import { hooks, isAdmin, onWipe } from '../state.js';
import { toast, openDialog, banner, emptyState, pageHeader } from '../ui.js';
import { fileDrop, guardStrayDrops } from '../filedrop.js';
import { saveResponse } from '../download.js';
import { displayText } from '../display.js';
import { checkRestoreFile, formatBytes } from '../files.js';
import {
  validateBackupPassphrase, validateRestorePassphrase, passphraseStrength, passphraseHeaderValue, MIN_PASSPHRASE,
} from '../passphrase.js';

export const RESTORE_WORD = 'RESTORE';

/** What a restore replaces, as shown in the confirmation. */
export const REPLACED = [
  'Workspaces and all of their items',
  'The version history of every item',
  'Users, their passwords and workspace grants',
  'API tokens',
  'Settings',
  'The audit log',
];

/** Builds the two cards. Returns {el, cleanup}. */
export function backupPanel() {
  let alive = true;
  const stopGuard = guardStrayDrops();

  // ------------------------------------------------------------ backup
  const pass = h('input', { type: 'password', name: 'backup-passphrase', autocomplete: 'new-password', spellcheck: 'false' });
  const confirm = h('input', { type: 'password', name: 'backup-passphrase-confirm', autocomplete: 'new-password', spellcheck: 'false' });
  const fPass = field('Backup passphrase', pass, { required: true, hint: `At least ${MIN_PASSPHRASE} characters; a long phrase of several words is best. No space at the start or end.` });
  const fConfirm = field('Repeat the passphrase', confirm, { required: true });
  const segs = [1, 2, 3, 4].map(() => h('span', { class: 'meter-seg' }));
  const meterText = h('span', { class: 'meter-text', 'aria-live': 'polite' });
  const meter = h('div', { class: 'meter-row' }, h('span', { class: 'meter', 'aria-hidden': 'true' }, segs), meterText);
  const backupErr = h('div', { class: 'banner error', role: 'alert', hidden: true });
  const backupOk = h('div', { class: 'banner success', role: 'status', hidden: true });
  const backupBtn = h('button', { type: 'submit', class: 'btn btn-primary' }, icon('database', 16), 'Download backup');

  function updateMeter() {
    const s = passphraseStrength(pass.value);
    segs.forEach((el, i) => {
      el.className = 'meter-seg' + (i < s.score ? ' on s' + s.score : '');
    });
    meterText.textContent = pass.value ? s.label + (s.score <= 2 ? ' (a hint only)' : '') : '';
  }
  pass.addEventListener('input', () => {
    updateMeter();
    if (fPass.input.getAttribute('aria-invalid') === 'true') fPass.error(validateBackupPassphrase(pass.value));
  });
  confirm.addEventListener('input', () => {
    if (fConfirm.input.getAttribute('aria-invalid') === 'true') fConfirm.error(confirm.value === pass.value ? '' : 'The passphrases do not match.');
  });

  function clearBackupFields() {
    pass.value = '';
    confirm.value = '';
    updateMeter();
  }

  async function doBackup(e) {
    e.preventDefault();
    backupErr.hidden = true;
    backupOk.hidden = true;
    const msg = validateBackupPassphrase(pass.value);
    fPass.error(msg);
    fConfirm.error(!msg && confirm.value !== pass.value ? 'The passphrases do not match.' : '');
    if (msg || confirm.value !== pass.value) return;
    backupBtn.disabled = true;
    try {
      const res = await api.backup(pass.value);
      const name = await saveResponse(res, 'envpin-backup.etb');
      clearBackupFields();
      if (!alive) return;
      backupOk.textContent = `Downloaded ${name}. Keep the passphrase somewhere safe: without it the backup cannot be restored, and it cannot be recovered.`;
      backupOk.hidden = false;
      toast('Backup downloaded', 'success');
    } catch (ex) {
      if (!alive) return;
      backupErr.textContent = errorMessage(ex);
      backupErr.hidden = false;
    } finally {
      if (alive) backupBtn.disabled = false;
    }
  }

  const backupCard = h('section', { class: 'card', 'aria-labelledby': 'bk-h' },
    h('h2', { id: 'bk-h' }, 'Create a backup'),
    h('p', { class: 'muted' }, 'One file with everything on this server: workspaces, items and their history, users, tokens, settings and the audit log. It is encrypted with the passphrase below; the file itself contains no clear text.'),
    h('form', { class: 'form', novalidate: true, on: { submit: doBackup } },
      backupErr, backupOk,
      fPass.el, meter, fConfirm.el,
      h('div', { class: 'form-actions' }, backupBtn)));

  // ------------------------------------------------------------ restore
  let restoreFile = null;
  const restoreInfo = h('div', { class: 'file-info', hidden: true });
  const restoreFileErr = h('div', { class: 'field-error', role: 'alert' });
  const rPass = h('input', { type: 'password', name: 'restore-passphrase', autocomplete: 'off', spellcheck: 'false' });
  const fRPass = field('Passphrase of the backup', rPass, { required: true });
  const drop = fileDrop({
    title: 'Drop a backup file here, or choose one',
    hint: 'An .etb file made by Download backup or ep backup. Up to 64 MiB.',
    ariaLabel: 'Backup file to restore',
    onFile: (f, info) => {
      setRestoreFile(f);
      if (info.extra > 0) toast('Only one file can be restored. Using ' + displayText(f.name, 60), 'info');
      drop.clear();
    },
  });

  function setRestoreFile(f) {
    const msg = checkRestoreFile(f);
    restoreFileErr.textContent = msg;
    restoreFile = msg ? null : f;
    renderRestoreFile();
  }

  function renderRestoreFile() {
    if (!restoreFile) {
      restoreInfo.hidden = true;
      restoreInfo.replaceChildren();
      return;
    }
    restoreInfo.hidden = false;
    restoreInfo.replaceChildren(
      icon('database', 18),
      h('span', { class: 'file-name mono', title: displayText(restoreFile.name) }, displayText(restoreFile.name, 80)),
      h('span', { class: 'muted' }, formatBytes(restoreFile.size)),
      h('button', { type: 'button', class: 'btn btn-sm btn-ghost', on: { click: () => { restoreFile = null; restoreFileErr.textContent = ''; renderRestoreFile(); } } }, 'Remove'));
  }

  function onRestore(e) {
    e.preventDefault();
    const fmsg = checkRestoreFile(restoreFile);
    restoreFileErr.textContent = fmsg;
    const pmsg = validateRestorePassphrase(rPass.value);
    fRPass.error(pmsg);
    if (fmsg || pmsg) return;
    confirmRestore();
  }

  function confirmRestore() {
    const typed = h('input', { type: 'text', id: 'restore-confirm', autocomplete: 'off', spellcheck: 'false', autocapitalize: 'off' });
    const fileName = displayText(restoreFile.name, 80);
    const dlg = openDialog({
      title: 'Replace all data with this backup?',
      submitLabel: 'Restore and replace all data', danger: true, wide: true,
      body: h('div', null,
        banner('This cannot be undone. Everything on this server is deleted and replaced by the contents of the backup.', 'error'),
        h('p', null, 'Restoring ', h('strong', { class: 'mono' }, fileName), ' replaces:'),
        h('ul', { class: 'replace-list' }, REPLACED.map((t) => h('li', null, t))),
        h('p', null, 'Every session ends, including yours: you will sign in again with an account that exists in the backup. API tokens that are not in the backup stop working. Take a fresh backup first if you may need the current data.'),
        h('div', { class: 'field' },
          h('label', { for: 'restore-confirm' }, 'Type ', h('strong', null, RESTORE_WORD), ' to confirm'),
          typed)),
      onSubmit: async () => {
        if (typed.value !== RESTORE_WORD) return false;
        await api.restore(restoreFile, passphraseHeaderValue(rPass.value));
        // The server cleared every session: wipe this page and show the login screen.
        restoreFile = null;
        rPass.value = '';
        hooks.lock('The backup was restored and all sessions were ended. Sign in with an account from the restored data.');
      },
    });
    const submit = dlg.el.querySelector('button[type=submit]');
    submit.disabled = true;
    typed.addEventListener('input', () => {
      submit.disabled = typed.value !== RESTORE_WORD;
    });
  }

  const restoreCard = h('section', { class: 'card', 'aria-labelledby': 'rs-h' },
    h('h2', { id: 'rs-h' }, 'Restore from a backup'),
    banner('Restoring replaces all data on this server with the backup. You will be asked to confirm.', 'warn'),
    h('form', { class: 'form', novalidate: true, on: { submit: onRestore } },
      drop.el, restoreFileErr, restoreInfo,
      fRPass.el,
      h('div', { class: 'form-actions' }, h('button', { type: 'submit', class: 'btn btn-danger-outline' }, 'Restore…'))));

  const unwipe = onWipe(() => {
    pass.value = '';
    confirm.value = '';
    rPass.value = '';
    restoreFile = null;
  });

  return {
    el: h('div', { class: 'stack-lg' }, backupCard, restoreCard),
    cleanup() {
      alive = false;
      pass.value = '';
      confirm.value = '';
      rPass.value = '';
      restoreFile = null;
      stopGuard();
      unwipe();
    },
  };
}

export function mountBackup(container) {
  const header = pageHeader('Backup / restore');
  if (!isAdmin()) {
    container.replaceChildren(header, emptyState("You don't have access", ''));
    return;
  }
  const panel = backupPanel();
  container.replaceChildren(header, panel.el);
  return panel.cleanup;
}
