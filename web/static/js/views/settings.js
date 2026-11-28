// Settings: session timeout and clipboard clear time (admin), server info, backup and restore.

import { h, field } from '../dom.js';
import { api, errorMessage } from '../api.js';
import { state, isAdmin, hooks } from '../state.js';
import { toast, banner, pageHeader, spinner, badge } from '../ui.js';
import { parseDuration } from '../util.js';
import { currentTheme, setTheme } from '../theme.js';
import { DEFAULT_CLEAR_MS } from '../clipboard.js';
import { backupPanel } from './backup.js';

function row(label, value) {
  return [h('dt', null, label), h('dd', null, value)];
}

export function mountSettings(container) {
  let alive = true;

  const themeSel = h('select', { id: 's-theme', on: { change: (e) => setTheme(e.target.value) } },
    h('option', { value: 'light' }, 'Light'), h('option', { value: 'dark' }, 'Dark'));
  themeSel.value = currentTheme();
  const appearance = h('section', { class: 'card' }, h('h2', null, 'Appearance'),
    h('div', { class: 'form' }, field('Theme', themeSel, { hint: 'Saved in this browser only.' }).el));

  if (!isAdmin()) {
    container.replaceChildren(pageHeader('Settings'), appearance,
      banner('Server settings can only be changed by an administrator.', 'info'));
    return;
  }

  const backup = backupPanel();
  const body = h('div', { class: 'stack-lg' }, spinner());
  container.replaceChildren(pageHeader('Settings'), body);

  Promise.all([api.settings(), api.server()]).then(([settings, server]) => {
    if (alive) build(settings, server);
  }).catch((e) => {
    if (alive) body.replaceChildren(banner(errorMessage(e)));
  });

  function build(settings, server) {
    const idleMs = parseDuration(settings.ui_idle_timeout);
    const clipMs = parseDuration(settings.clipboard_clear);
    const idleMin = h('input', { type: 'number', id: 's-idle', min: '1', max: '1440', step: 'any', value: String(Number.isFinite(idleMs) ? +(idleMs / 60000).toFixed(2) : 15), class: 'num' });
    const clipSec = h('input', { type: 'number', id: 's-clip', min: '1', max: '600', step: '1', value: String(Number.isFinite(clipMs) ? Math.round(clipMs / 1000) : DEFAULT_CLEAR_MS / 1000), class: 'num' });
    const fIdle = field('Session timeout (minutes)', idleMin, { hint: 'The web UI locks after this much inactivity.' });
    const fClip = field('Clipboard clear time (seconds)', clipSec, { hint: 'Copied values are removed from the clipboard after this long.' });
    const err = h('div', { class: 'banner error', role: 'alert', hidden: true });
    const save = h('button', { type: 'submit', class: 'btn btn-primary' }, 'Save settings');

    const form = h('form', {
      class: 'form', novalidate: true,
      on: {
        submit: async (e) => {
          e.preventDefault();
          err.hidden = true;
          fIdle.error('');
          fClip.error('');
          // Each field is validated on its own; valid ones are saved even if the other is not
          // (the server keeps the current value of a field that is left out).
          const m = parseFloat(idleMin.value);
          const s = Number(clipSec.value);
          const idleOk = m >= 1 && m <= 1440;
          const clipOk = Number.isInteger(s) && s >= 1 && s <= 600;
          fIdle.error(idleOk ? '' : 'Enter between 1 and 1440 minutes.');
          fClip.error(clipOk ? '' : 'Enter a whole number of seconds between 1 and 600.');
          const payload = {};
          if (idleOk) payload.ui_idle_timeout = Math.round(m * 60) + 's';
          if (clipOk) payload.clipboard_clear = s + 's';
          if (!idleOk && !clipOk) return;
          save.disabled = true;
          try {
            const saved = await api.putSettings(payload);
            if (clipOk) {
              const ms = parseDuration(saved?.clipboard_clear ?? s + 's');
              state.clipboardClearMs = Number.isFinite(ms) ? ms : s * 1000;
            }
            if (idleOk) await hooks.refreshSession();
            toast(idleOk && clipOk ? 'Settings saved' : 'Saved the valid setting; fix the other one to save it too', idleOk && clipOk ? 'success' : 'info');
          } catch (ex) {
            err.textContent = errorMessage(ex);
            err.hidden = false;
          } finally {
            save.disabled = false;
          }
        },
      },
    }, err, fIdle.el, fClip.el, h('div', { class: 'form-actions' }, save));

    const cidrs = (server.allowed_cidrs || []).length ? server.allowed_cidrs.join(', ') : 'any';
    const info = h('dl', { class: 'kv' },
      row('Version', 'v' + String(server.version || '').replace(/^v/i, '')),
      row('Address', h('span', { class: 'mono' }, server.address)),
      row('TLS', server.tls ? badge('enabled', 'ok') : badge('off', 'warn')),
      row('Allowed networks', h('span', { class: 'mono' }, cidrs)),
      row('Unlock mode', server.unlock_mode),
      row('Data directory', h('span', { class: 'mono' }, server.data_dir)),
      row('MCP endpoint', server.mcp_enabled ? badge('enabled', 'ok') : badge('disabled')),
      row('MCP run_with_secrets', server.mcp_allow_run ? badge('allowed', 'warn') : badge('disabled')),
      row('Audit retention', (server.audit_retention_days ?? '') + ' days'));

    body.replaceChildren(
      h('section', { class: 'card' }, h('h2', null, 'Session and clipboard'), form),
      appearance,
      h('section', { class: 'card' }, h('h2', null, 'Server info'), info),
      h('div', { class: 'stack-lg', id: 'backup-section' }, h('h2', { class: 'section-title' }, 'Backup and restore'), backup.el));
  }

  return () => {
    alive = false;
    backup.cleanup();
  };
}
