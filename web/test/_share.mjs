// The page behind a link that takes files, in Chromium with real files and folders,
// against a real Burrow.
//
//   node web/test/_share.mjs [name part]
//
// Builds Burrow with go, or uses the program in BURROW_BIN. Needs Playwright with Chromium.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import crypto from 'node:crypto';
import { createRequire } from 'node:module';
import { execSync, spawn } from 'node:child_process';

const need = createRequire(import.meta.url);
let pw;
try { pw = need('playwright'); } catch { pw = createRequire(process.env.NODE_PATH ? process.env.NODE_PATH + '/' : execSync('npm root -g').toString().trim() + '/')('playwright'); }
process.env.NODE_TLS_REJECT_UNAUTHORIZED = '0'; // Burrow's own certificate, on this machine only
process.removeAllListeners('warning');
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'burrow-share-'));
const root = path.join(path.dirname(new URL(import.meta.url).pathname), '..', '..');
const bin = process.env.BURROW_BIN || path.join(tmp, 'burrow');
if (!process.env.BURROW_BIN) execSync(`go build -o ${bin} .`, { cwd: root, stdio: 'inherit' });
const pick = process.argv[2] || '';
let failed = 0, ran = 0, nr = 0;

export const until = async (fn, what, ms = 20000) => { for (const end = Date.now() + ms; Date.now() < end;) { if (await fn()) return; await new Promise(r => setTimeout(r, 50)); } assert.fail('never happened: ' + what); };

class Burrow {
  constructor(dir) { this.dir = dir; this.port = 20000 + Math.floor(Math.random() * 30000); this.url = `https://127.0.0.1:${this.port}`; }
  async start() {
    for (const d of ['data/DOCS', 'drop', 'state']) fs.mkdirSync(path.join(this.dir, d), { recursive: true });
    const env = { ...process.env, BURROW_DATA: this.dir + '/data', BURROW_DROP: this.dir + '/drop', BURROW_STATE: this.dir + '/state', BURROW_ADDR: `127.0.0.1:${this.port}`, BURROW_PUBLIC_ADDR: `127.0.0.1:${this.port + 1}` };
    this.log = '';
    this.p = spawn(bin, [], { env });
    for (const s of [this.p.stdout, this.p.stderr]) s.on('data', b => { this.log += b; });
    await until(() => fetch(this.url + '/healthz').then(r => r.ok, () => false), 'Burrow started: ' + this.log);
  }
  async setup() {
    const r = await this.api('POST', '/api/setup', { user: 'admin', password: 'longenough1', roots: ['DOCS'] });
    assert.equal(r.status, 200, await r.clone().text());
    this.cookie = r.headers.getSetCookie().map(c => c.split(';')[0]).join('; ');
  }
  api(method, p, body) { return fetch(this.url + p, { method, headers: { 'X-Burrow': '1', 'Content-Type': 'application/json', Cookie: this.cookie || '' }, body: body && JSON.stringify(body) }); }
  async link(o) { const s = await (await this.api('POST', '/api/shares', { mode: 'drop', label: 'In', ...o })).json(); assert.ok(s.id, JSON.stringify(s)); return s; }
  stop(sig = 'SIGTERM') { return new Promise(res => { if (this.p.exitCode != null || this.p.signalCode) res(); else { this.p.on('exit', res); this.p.kill(sig); } }); }
}

// what a folder on disk holds: "path" -> sha256, "path/" for a folder
export function tree(dir, at = '', out = {}) {
  for (const d of fs.existsSync(path.join(dir, at)) ? fs.readdirSync(path.join(dir, at), { withFileTypes: true }) : []) {
    const p = at ? at + '/' + d.name : d.name;
    if (d.isDirectory()) { out[p + '/'] = ''; tree(dir, p, out); } else out[p] = crypto.createHash('sha256').update(fs.readFileSync(path.join(dir, p))).digest('hex');
  }
  return out;
}

// a drop of real files and folders, as the system hands it to the browser
export async function drop(p, sel, paths) {
  const b = await p.locator(sel).boundingBox(), cdp = await p.context().newCDPSession(p);
  const data = { items: [], files: paths, dragOperationsMask: 1 };
  for (const type of ['dragEnter', 'dragOver', 'drop']) await cdp.send('Input.dispatchDragEvent', { type, x: b.x + b.width / 2, y: b.y + b.height / 2, data });
}

let browser;
async function test(name, { link = {}, size = [1100, 900], ...opt } = {}, fn) {
  if (!name.includes(pick)) return;
  ran++;
  browser ||= await pw.chromium.launch();
  const dir = path.join(tmp, 't' + ++nr), src = path.join(dir, 'src'), b = new Burrow(path.join(dir, 'b')), errors = [];
  fs.mkdirSync(src, { recursive: true });
  let cx;
  try {
    await b.start(); await b.setup();
    const s = await b.link(link);
    cx = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: size[0], height: size[1] }, ...opt.context });
    const p = await cx.newPage();
    p.setDefaultTimeout(20000);
    p.on('pageerror', e => errors.push(String(e.stack)));
    p.on('console', c => { if (/Content Security|Refused/.test(c.text())) errors.push(c.text()); });
    const put = (n, body = '') => { fs.mkdirSync(path.dirname(path.join(src, n)), { recursive: true }); fs.writeFileSync(path.join(src, n), body); return path.join(src, n); };
    await p.goto(`${b.url}/s/${s.id}`);
    await fn({ p, b, s, src, put, cx, in: path.join(b.dir, 'drop', s.path || 'In'), btn: n => p.getByRole('button', { name: n, exact: true }) });
    assert.deepEqual(errors, []);
    console.log('ok   ' + name);
  } catch (e) { failed++; console.log('FAIL ' + name + '\n     ' + String(e.stack || e).split('\n').slice(0, 9).join('\n     ')); }
  await cx?.close(); await b.stop('SIGKILL');
  fs.rmSync(dir, { recursive: true, force: true });
}

await test('a dropped folder is never called sent', {}, async ({ p, put, src, btn, ...t }) => {
  put('Trip/a.txt', 'a'); put('Trip/sub/b.txt', 'b'); put('note.txt', 'hello');
  await drop(p, '.zone', [src + '/Trip', src + '/note.txt']);
  await btn('Send files').click();
  await p.getByText('sent', { exact: true }).waitFor();
  assert.match(await p.locator('#queue li', { hasText: 'Trip' }).innerText(), /not sent/);
  assert.deepEqual(Object.keys(tree(t.in)), ['note.txt']);
});

await browser?.close();
fs.rmSync(tmp, { recursive: true, force: true });
console.log(`${ran - failed} of ${ran} passed`);
process.exit(failed ? 1 : 0);
