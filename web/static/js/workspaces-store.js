// Loads the workspace list into shared state (also drives the header switcher).

import { api } from './api.js';
import { state } from './state.js';

const listeners = new Set();

export function onWorkspacesChanged(fn) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

export async function refreshWorkspaces() {
  const res = await api.workspaces();
  state.workspaces = (res.workspaces || []).slice().sort((a, b) => a.name.localeCompare(b.name));
  for (const fn of [...listeners]) fn();
  return state.workspaces;
}
