// Hash router: "#/w/dev/items?tag=a&tag=b". The selected workspace lives in the URL hash.

/** Route table: [name, pattern]. More specific patterns first. */
export const ROUTES = [
  ['items', '/w/:ws/items'],
  ['item-new', '/w/:ws/items/new'],
  ['item-edit', '/w/:ws/items/:key/edit'],
  ['notes', '/w/:ws/notes'],
  ['note-new', '/w/:ws/notes/new'],
  ['note-edit', '/w/:ws/notes/:key/edit'],
  ['import-export', '/w/:ws/import-export'],
  ['workspaces', '/workspaces'],
  ['users', '/users'],
  ['tokens', '/tokens'],
  ['audit', '/audit'],
  ['settings', '/settings'],
  ['backup', '/backup'],
];

function safeDecode(s) {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
}

/** parseHash("#/w/dev/items?tag=a") -> {path:"/w/dev/items", query:URLSearchParams} */
export function parseHash(hash) {
  let h = String(hash || '');
  if (h.startsWith('#')) h = h.slice(1);
  const q = h.indexOf('?');
  const path = q < 0 ? h : h.slice(0, q);
  const query = new URLSearchParams(q < 0 ? '' : h.slice(q + 1));
  return { path: path || '/', query };
}

/** matchRoute(path) -> {name, params} or null. Params are URL-decoded. */
export function matchRoute(path, routes = ROUTES) {
  const segs = path.split('/').filter((s, i) => i === 0 || s !== '').slice(1);
  for (const [name, pattern] of routes) {
    const pat = pattern.split('/').slice(1);
    if (pat.length !== segs.length) continue;
    const params = {};
    let ok = true;
    for (let i = 0; i < pat.length; i++) {
      if (pat[i][0] === ':') params[pat[i].slice(1)] = safeDecode(segs[i]);
      else if (pat[i] !== segs[i]) {
        ok = false;
        break;
      }
    }
    if (ok) return { name, params };
  }
  return null;
}

/** buildHash('/w/:ws/items', {ws:'dev'}, {tag:['a','b']}) -> "#/w/dev/items?tag=a&tag=b" */
export function buildHash(pattern, params = {}, query = {}) {
  const path = pattern.replace(/:(\w+)/g, (_, k) => encodeURIComponent(params[k] ?? ''));
  const qs = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) {
    if (Array.isArray(v)) v.forEach((x) => qs.append(k, x));
    else if (v !== undefined && v !== null && v !== '') qs.append(k, v);
  }
  const s = qs.toString();
  return '#' + path + (s ? '?' + s : '');
}

export function routeHash(name, params = {}, query = {}) {
  const r = ROUTES.find(([n]) => n === name);
  if (!r) throw new Error('unknown route ' + name);
  return buildHash(r[1], params, query);
}

export function navigate(name, params = {}, query = {}) {
  location.hash = routeHash(name, params, query);
}

/** Updates the query part without triggering a route change (filters in the URL). */
export function replaceQuery(query) {
  const { path } = parseHash(location.hash);
  const qs = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) {
    if (Array.isArray(v)) v.forEach((x) => qs.append(k, x));
    else if (v !== undefined && v !== null && v !== '') qs.append(k, v);
  }
  const s = qs.toString();
  history.replaceState(null, '', '#' + path + (s ? '?' + s : ''));
}

export function current() {
  const { path, query } = parseHash(location.hash);
  const m = matchRoute(path);
  return { path, query, route: m };
}

/** Starts listening; calls onRoute({path, query, route}) now and on every hash change. */
export function startRouter(onRoute) {
  const fire = () => onRoute(current());
  window.addEventListener('hashchange', fire);
  fire();
  return () => window.removeEventListener('hashchange', fire);
}
