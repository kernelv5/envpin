// In-memory application state. Nothing here is ever written to localStorage/sessionStorage
// (only the theme name is, in theme.js). Revealed values live in view-local memory and are
// registered here so that locking wipes them.

import { DEFAULT_CLEAR_MS } from './clipboard.js';

export const state = {
  session: null, // SessionInfo (csrf token is kept in api.js)
  serverVersion: '',
  workspaces: [], // [{name,item_count,access,created_at}]
  workspace: '', // currently selected workspace name
  clipboardClearMs: DEFAULT_CLEAR_MS,
};

/** Callbacks the app shell installs for views (kept here to avoid circular imports). */
export const hooks = {
  /** Re-reads the session (idle timeout may have changed) and restarts the idle timer. */
  refreshSession: async () => {},
  /** Wipes everything and shows the login screen with a message (no logout request). */
  lock: () => {},
};

const wipers = new Set();
const formHolds = new Set();

/**
 * An open editor form calls this so that a server-side session loss (HTTP 401) keeps the typed
 * content in memory and asks for a new login over the page, instead of wiping the form.
 * Returns a release function. A real lock (wipeState) drops all holds.
 */
export function holdForm() {
  const token = {};
  formHolds.add(token);
  return () => formHolds.delete(token);
}

export function formsOpen() {
  return formHolds.size;
}

/** Registers a callback that drops sensitive in-memory data; returns an unregister function. */
export function onWipe(fn) {
  wipers.add(fn);
  return () => wipers.delete(fn);
}

/** Clears every registered holder of values and resets the session state. */
export function wipeState() {
  for (const fn of [...wipers]) {
    try {
      fn();
    } catch {
      // keep wiping the rest
    }
  }
  formHolds.clear();
  state.session = null;
  state.workspaces = [];
  state.workspace = '';
}

export function isAdmin() {
  return state.session?.user?.role === 'admin';
}

export function workspaceAccess(name) {
  return state.workspaces.find((w) => w.name === name)?.access || '';
}

export function canWrite(name) {
  return workspaceAccess(name) === 'read-write';
}

/** "run" access never returns values; "read" and "read-write" do. */
export function canRead(name) {
  const a = workspaceAccess(name);
  return a === 'read' || a === 'read-write';
}
