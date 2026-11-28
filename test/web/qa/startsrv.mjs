// Starts a fresh server for manual/e2e use. Usage: BIN=... node startsrv.mjs <outfile.json>; prints JSON with pid/base/token/password then stays alive until killed.
import { spawn } from 'node:child_process';
import { createServer } from 'node:net';
import { mkdtempSync, mkdirSync, readFileSync, writeFileSync, existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const port = await new Promise((res) => { const s = createServer(); s.listen(0, '127.0.0.1', () => { const p = s.address().port; s.close(() => res(p)); }); });
const root = mkdtempSync(join(tmpdir(), 'envpin-qar2-'));
const appdata = join(root, 'appdata'); mkdirSync(appdata);
const env = { ...process.env, HOME: root, USERPROFILE: root, APPDATA: appdata, LOCALAPPDATA: appdata, ENVPIN_CONFIG: join(root, 's.yaml'), ENVPIN_CLIENT_CONFIG: join(root, 'c.yaml') };
const proc = spawn(process.env.BIN, ['server', '--port', String(port), '--data-dir', join(root, 'data'), '--key-file', join(root, 'master.key'), '--config', env.ENVPIN_CONFIG], { env, stdio: 'ignore' });
const base = `http://127.0.0.1:${port}`;
for (let i = 0; i < 80; i++) { try { if ((await fetch(base + '/api/v1/health')).ok) break; } catch {} await sleep(250); }
const file = join(root, 'data', 'admin-token.txt');
for (let i = 0; i < 40 && !existsSync(file); i++) await sleep(250);
const txt = readFileSync(file, 'utf8');
const pick = (k) => (new RegExp('^' + k + '=(.*)$', 'm').exec(txt) || [])[1]?.trim();
writeFileSync(process.argv[2], JSON.stringify({ pid: proc.pid, wrapper: process.pid, root, base, token: pick('admin_token'), password: pick('web_password') }));
setInterval(() => {}, 1e6);
