// The page behind a link that takes files, in Chromium with real files and folders,
// against a real Burrow.
//
//   node web/test/_share.mjs [name part]
//
// LOOK=app takes a server that shows the app, whose visitors see web/visit.html.
// Builds Burrow with go, or uses the program in BURROW_BIN. Needs Playwright with Chromium.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import http2 from 'node:http2';
import https from 'node:https';
import tls from 'node:tls';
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

export const until = async (fn, what, ms = 20000) => { for (const end = Date.now() + ms; Date.now() < end;) { if (await fn()) return; await new Promise(r => setTimeout(r, 50)); } assert.fail('never happened: ' + (typeof what === 'function' ? what() : what)); };

class Burrow {
  constructor(dir) { this.dir = dir; this.port = 10000 + 2 * Math.floor(Math.random() * 11000); /* below what the system gives to outgoing connections */ this.url = `https://127.0.0.1:${this.port}`; }
  async start() {
    for (const d of ['data/DOCS', 'drop', 'state']) fs.mkdirSync(path.join(this.dir, d), { recursive: true });
    fs.mkdirSync(path.join(this.dir, 'programs'), { recursive: true }); fs.writeFileSync(path.join(this.dir, 'programs', 'netspline-send.exe'), 'x');
    const env = { ...process.env, BURROW_SEND_PROGRAMS: this.dir + '/programs', BURROW_DATA: this.dir + '/data', BURROW_DROP: this.dir + '/drop', BURROW_STATE: this.dir + '/state', BURROW_ADDR: `127.0.0.1:${this.port}`, BURROW_PUBLIC_ADDR: `127.0.0.1:${this.port + 1}`, ...(process.env.LOOK === 'app' ? { BURROW_SERVE_CONNECT: `https://localhost:${this.port + 1}` } : {}) };
    this.log = '';
    this.p = spawn(bin, [], { env });
    for (const s of [this.p.stdout, this.p.stderr]) s.on('data', b => { this.log += b; });
    await until(() => fetch(this.url + '/healthz').then(r => r.ok, () => false), () => 'Burrow started: ' + this.log);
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
  if (!name.includes(pick) || process.env.LOOK === 'app' && name.startsWith('web UI')) return;
  ran++;
  browser ||= await pw.chromium.launch({ env: { ...process.env, LC_ALL: 'C.UTF-8' } });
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
  await cx?.unrouteAll({ behavior: 'ignoreErrors' }).catch(() => {}); await cx?.close(); await b.stop('SIGKILL');
  fs.rmSync(dir, { recursive: true, force: true });
}


const sentAll = p => p.getByText(/^Sent .* The receiver has all of it/).waitFor({ timeout: 90000 }).catch(async () => assert.fail('not all sent; the page says: ' + (await p.locator('#drop').innerText()).replace(/\n+/g, ' | ')));
const rnd = n => crypto.randomBytes(n);
const M = 1 << 20;

// A proxy in front of Burrow, to do to the requests what networks do.
async function between(b, { max = 0, buffer = false, rate = 0 } = {}) {
  const key = path.join(tmp, 'key.pem'), cert = path.join(tmp, 'cert.pem');
  if (!fs.existsSync(key)) execSync(`openssl req -x509 -newkey rsa:2048 -nodes -keyout ${key} -out ${cert} -days 2 -subj /CN=x 2>/dev/null`);
  const x = { cut: false, broken: false, n: 0, biggest: 0, socks: new Set(), log: [] };
  const srv = https.createServer({ key: fs.readFileSync(key), cert: fs.readFileSync(cert) }, async (q, r) => {
    x.n++; x.log.push(q.method + ' ' + q.url);
    const len = Number(q.headers['content-length'] || 0);
    x.biggest = Math.max(x.biggest, len);
    if (x.broken && q.method === 'PUT') { q.resume(); r.writeHead(500, { 'Content-Type': 'text/html' }); r.end('<h1>Error</h1>'); return; }
    if (max && len > max) { q.resume(); r.writeHead(413, { 'Content-Type': 'text/html' }); r.end('<h1>Too large</h1>'); return; }
    const out = https.request(b.url + q.url, { method: q.method, headers: q.headers }, a => { r.writeHead(a.statusCode, a.headers); a.pipe(r); });
    out.on('error', () => { if (!r.headersSent) r.writeHead(502, { 'Content-Type': 'text/html' }); r.end(); });
    q.on('error', () => out.destroy()); q.on('aborted', () => out.destroy());
    if (buffer) { const all = []; for await (const c of q) all.push(c); out.end(Buffer.concat(all)); return; }
    if (!rate) { q.pipe(out); return; }
    try { for await (const c of q) { out.write(c); await new Promise(ok => setTimeout(ok, c.length / rate * 1000)); } out.end(); } catch { out.destroy(); }
  });
  srv.on('connection', s => { if (x.cut) { s.destroy(); return; } x.socks.add(s); s.on('close', () => x.socks.delete(s)); s.on('error', () => {}); });
  await new Promise(ok => srv.listen(0, '127.0.0.1', ok));
  x.url = `https://127.0.0.1:${srv.address().port}`;
  x.down = () => { x.cut = true; x.socks.forEach(s => s.destroy()); };
  x.up = () => { x.cut = false; };
  x.close = () => { x.down(); srv.close(); };
  return x;
}

await test('a folder arrives whole: subfolders, an empty folder, empty and hidden files, dates', {}, async ({ p, put, src, btn, s, b, ...t }) => {
  put('Trip/a.txt', 'a'); put('Trip/sub/deep/b.bin', rnd(3 * M)); put('Trip/sub/empty.txt'); put('Trip/.hidden', 'h'); put('Trip/big.bin', rnd(37 * M + 5)); put('note.txt', 'hello');
  put('Trip/n\u00fc \ud83d\ude00.txt', 'names');
  fs.mkdirSync(src + '/Trip/nothing/here', { recursive: true });
  fs.utimesSync(src + '/Trip/a.txt', 1.5e9, 1.5e9);
  await drop(p, '.zone', [src + '/Trip', src + '/note.txt']);
  await until(async () => await p.locator('#up-sum').innerText() === '7 files, 40.0 MB', 'the list').catch(async e => { throw new Error(await p.locator('#drop').innerText()); });
  await btn('Send').click();
  await sentAll(p);
  assert.deepEqual(tree(t.in), tree(src));
  assert.equal(fs.statSync(t.in + '/Trip/a.txt').mtimeMs, 1.5e12);
  const ev = await (await b.api('GET', `/api/shares/${s.id}/events`)).json();
  assert.equal(ev.filter(e => e.kind === 'upload').length, 7);
});
await test('a name that turns the text around says what it is', {}, async ({ p, put, src, btn, ...t }) => {
  put('photo\u202egpj.exe', 'x'); put('b.txt', 'b'); put('F/a:b\u202ec', 'c');
  await drop(p, '.zone', [src + '/photo\u202egpj.exe', src + '/b.txt', src + '/F']);
  await btn('Send').click(); await sentAll(p);
  assert.match(await p.locator('#drop').innerText(), /another name(, because theirs was taken)?: F\/a:b_c as F\/a_b.c\./);
  if (process.env.LOOK === 'app') assert.ok(tree(t.in)['photo_gpj.exe']);
});
await test('a file that can\u2019t be read doesn\u2019t stop the rest, is named, and can be retried', {}, async ({ p, put, src, btn, s, b, ...t }) => {
  for (let i = 0; i < 5; i++) put(`F/${i}.txt`, 'x' + i);
  put('F/gone.txt', 'gone'); put('F/gone.bin', rnd(2 * M));
  await drop(p, '.zone', [src + '/F']);
  await p.locator('#up-sum', { hasText: /^7 files/ }).waitFor();
  fs.rmSync(src + '/F/gone.txt'); fs.rmSync(src + '/F/gone.bin');
  await btn('Send').click();
  await btn('Retry').waitFor();
  assert.match(await p.locator('#up-bad').innerText(), /F\/gone.bin: can.t be read\s+F\/gone.txt: can.t be read/);
  assert.match(await p.locator('#up-line').innerText(), /^5 of 7 files arrived/);
  assert.equal(await p.getByText(/^Sent /).count(), 0);
  const seen = await (await b.api('GET', `/api/shares/${s.id}/sends`)).json();
  assert.deepEqual([seen[0].state, seen[0].got_files, seen[0].files], ['stopped', 5, 7]);
  put('F/gone.txt', 'back'); put('F/gone.bin', rnd(2 * M));
  await btn('Retry').click();
  await sentAll(p);
  assert.deepEqual(tree(t.in), tree(src));
});
await test('the same folder twice, also from another browser: nothing doubled, only what is missing goes', {}, async ({ p, put, src, btn, s, b, cx, ...t }) => {
  for (let i = 0; i < 40; i++) put(`F/d${i % 3}/${i}.txt`, 'x' + i);
  put('F/big.bin', rnd(20 * M));
  await drop(p, '.zone', [src + '/F']); await btn('Send').click(); await sentAll(p);
  const was = tree(t.in);
  put('F/new.txt', 'new');
  const c2 = await cx.browser().newContext({ ignoreHTTPSErrors: true }), q = await c2.newPage();
  await q.goto(`https://localhost:${b.port}/s/${s.id}`);
  const sent = []; q.on('request', r => { if (/send-(piece|bundle)/.test(r.url())) sent.push(r.url()); });
  await drop(q, '.zone', [src + '/F']); await q.getByRole('button', { name: 'Send', exact: true }).click(); await sentAll(q);
  assert.match(await q.locator('#up-more').innerText(), /41 files were there already/);
  assert.equal(sent.length, 1);
  assert.deepEqual(tree(t.in), tree(src));
  assert.equal(Object.keys(tree(t.in)).length, Object.keys(was).length + 1);
  // the receiver deletes one: dropped once more, it is sent again
  fs.rmSync(t.in + '/F/big.bin');
  await q.reload(); await drop(q, '.zone', [src + '/F']); await q.getByRole('button', { name: 'Send', exact: true }).click(); await sentAll(q);
  assert.deepEqual(tree(t.in), tree(src));
  // another file with the same name never replaces the one that is there
  put('F/d0/0.txt', 'other');
  await q.reload(); await drop(q, '.zone', [src + '/F']); await q.getByRole('button', { name: 'Send', exact: true }).click(); await sentAll(q);
  assert.match(await q.locator('#up-more').innerText(), /F\/d0\/0.txt as F\/d0\/0 \(2\).txt/);
  assert.equal(fs.readFileSync(t.in + '/F/d0/0.txt', 'utf8'), 'x0');
  await c2.close();
});
await test('a dead connection, a killed server and a closed page cost nothing', {}, async ({ p, put, src, btn, s, b, cx, ...t }) => {
  for (let i = 0; i < 300; i++) put(`F/s/${i}.txt`, rnd(3000));
  put('F/one.bin', rnd(90 * M)); put('F/two.bin', rnd(50 * M));
  const x = await between(b, { rate: 12 * M });
  await p.goto(`${x.url}/s/${s.id}`);
  await drop(p, '.zone', [src + '/F']); await btn('Send').click();
  const got = async () => (await (await b.api('GET', `/api/shares/${s.id}/sends`)).json())[0]?.got_bytes || 0;
  await until(async () => await got() > 20 * M, 'the first 20 MB');
  x.down();
  await p.locator('#up-line', { hasText: 'The connection was lost' }).waitFor();
  const at = await got();
  await p.waitForTimeout(3000);
  x.up();
  await until(async () => await got() > at + 15 * M, 'going on by itself');
  await b.stop('SIGKILL'); await p.waitForTimeout(1500); await b.start();
  const at2 = await got();
  await until(async () => await got() > at2 + 15 * M, 'going on after the restart');
  await p.close({ runBeforeUnload: false });
  await p.waitForTimeout(300).catch(() => {});
  const at3 = await got();
  assert.ok(at3 < 140 * M, 'not done yet');
  // another address, and a browser that remembers nothing
  const c2 = await cx.browser().newContext({ ignoreHTTPSErrors: true }), q = await c2.newPage();
  await q.goto(`https://localhost:${b.port}/s/${s.id}`);
  let bytes = 0; q.on('request', r => { if (/send-piece/.test(r.url())) bytes += Number(r.headers()['content-length'] || r.postDataBuffer()?.length || 0); });
  await drop(q, '.zone', [src + '/F']); await q.getByRole('button', { name: 'Send', exact: true }).click(); await sentAll(q);
  assert.deepEqual(tree(t.in), tree(src));
  assert.equal(fs.readdirSync(t.in).filter(n => n.startsWith('.burrow')).length, 0, 'nothing is left behind');
  await c2.close(); x.close();
});
await test('something between that refuses large requests, and something that buffers', {}, async ({ p, put, src, btn, s, b, ...t }) => {
  put('F/one.bin', rnd(40 * M)); for (let i = 0; i < 20; i++) put(`F/${i}.bin`, rnd(900000));
  const x = await between(b, { max: M, buffer: true });
  await p.goto(`${x.url}/s/${s.id}`);
  await drop(p, '.zone', [src + '/F']); await btn('Send').click(); await sentAll(p);
  assert.deepEqual(tree(t.in), tree(src));
  x.close();
});
await test('a proxy that fails is asked again, but not hammered', {}, async ({ p, put, src, btn, s, b, ...t }) => {
  put('F/one.bin', rnd(60 * M));
  const x = await between(b);
  await p.goto(`${x.url}/s/${s.id}`);
  x.broken = true;
  await drop(p, '.zone', [src + '/F']); await btn('Send').click();
  await p.locator('#up-line', { hasText: 'The connection was lost' }).waitFor();
  await p.waitForTimeout(8000);
  assert.match(await p.locator('#up-line').innerText(), /The connection was lost/);
  const n = x.log.filter(l => l.startsWith('PUT')).length;
  assert.ok(n < 40, `${n} requests in 8 seconds`);
  x.broken = false;
  await sentAll(p);
  assert.deepEqual(tree(t.in), tree(src));
  x.close();
});
// A proxy that speaks HTTP/2 to the browser, as most do, and passes WebSockets on or not.
async function http2Proxy(b, sockets) {
  await (await between(b)).close(); // makes the certificate
  const x = { put: 0, opened: 0, streams: 0 }, target = new URL(b.url);
  const srv = http2.createSecureServer({ key: fs.readFileSync(path.join(tmp, 'key.pem')), cert: fs.readFileSync(path.join(tmp, 'cert.pem')), allowHTTP1: true }, (q, r) => {
    if (q.method === 'PUT' || /bundle|pack/.test(q.url)) x.put++;
    const h = Object.fromEntries(Object.entries(q.headers).filter(([k]) => k[0] !== ':'));
    const out = https.request(b.url + q.url, { method: q.method, headers: { ...h, host: q.headers[':authority'] || h.host } }, a => { const y = { ...a.headers }; for (const k of ['connection', 'keep-alive', 'transfer-encoding']) delete y[k]; r.writeHead(a.statusCode, y); a.pipe(r); });
    out.on('error', () => { r.writeHead(502); r.end(); }); q.pipe(out);
  });
  srv.on('upgrade', (q, s, first) => {
    x.opened++;
    if (!sockets) { s.end('HTTP/1.1 400 Bad Request\r\n\r\n'); return; }
    const out = tls.connect({ host: target.hostname, port: target.port, rejectUnauthorized: false }, () => { out.write(`${q.method} ${q.url} HTTP/1.1\r\n` + q.rawHeaders.map((v, i) => (i % 2 ? v + '\r\n' : v + ': ')).join('') + '\r\n'); out.write(first); s.pipe(out); out.pipe(s); });
    x.last = s; for (const e of [s, out]) e.on('error', () => { s.destroy(); out.destroy(); });
  });
  await new Promise(ok => srv.listen(0, '127.0.0.1', ok));
  x.url = `https://127.0.0.1:${srv.address().port}`; x.close = () => srv.close();
  return x;
}
for (const sockets of [true, false]) for (const rx of [false, true]) await test(`${rx ? 'code: ' : ''}behind a proxy with HTTP/2, ${sockets ? 'files take lines of their own' : 'and without WebSockets it goes as before'}`, rx ? { link: { mode: 'receive', path: 'DOCS', label: 'For me' } } : { link: { password: 'hunter22' } }, async ({ p, put, src, btn, s, b, ...t }) => {
  put('F/one.bin', rnd(70 * M + 7)); put('F/empty.txt'); for (let i = 0; i < 300; i++) put(`F/s/${i}.txt`, rnd(3000));
  const x = await http2Proxy(b, sockets);
  if (rx) { await p.goto(`${x.url}/send#${s.code.split('@')[0]}`); await p.getByLabel(/Your name/).fill('Bob'); } else { await p.goto(`${x.url}/s/${s.id}`); await p.fill('#pw', 'hunter22'); await btn('Open').click(); }
  await drop(p, '.zone', [src + '/F']);
  await (rx ? p.getByRole('button', { name: /^Send 302/ }) : btn('Send')).click();
  if (sockets) { await until(() => x.opened > 3, 'lines'); x.last.destroy(); }
  if (rx) await p.getByRole('heading', { name: 'Everything is sent' }).waitFor({ timeout: 60000 }); else await sentAll(p);
  assert.deepEqual(tree(rx ? path.join(b.dir, 'data', 'DOCS') : t.in), tree(src));
  if (sockets) assert.equal(x.put, 0, 'nothing over the one connection'); else assert.ok(x.put > 5);
  x.close();
});
await test('a file that changes on the way starts over and says so', {}, async ({ p, put, src, btn, s, b, ...t }) => {
  put('F/log.bin', rnd(60 * M)); put('F/ok.txt', 'ok');
  const x = await between(b, { rate: 12 * M });
  await p.goto(`${x.url}/s/${s.id}`);
  await drop(p, '.zone', [src + '/F']); await btn('Send').click();
  await until(async () => ((await (await b.api('GET', `/api/shares/${s.id}/sends`)).json())[0]?.got_bytes || 0) > 20 * M, 'the first 20 MB');
  put('F/log.bin', rnd(30 * M));
  await sentAll(p);
  assert.match(await p.locator('#up-more').innerText(), /sent from the start: F\/log.bin/);
  assert.deepEqual(tree(t.in), tree(src));
  x.close();
});
await test('a link that is turned off, a password that changes, a full disk: it waits and goes on', { link: { password: 'hunter22' } }, async ({ p, put, src, btn, s, b, cx, ...t }) => {
  put('F/one.bin', rnd(60 * M));
  const x = await between(b, { rate: 10 * M });
  await p.goto(`${x.url}/s/${s.id}`);
  await p.fill('#pw', 'hunter22'); await btn('Open').click();
  await drop(p, '.zone', [src + '/F']); await btn('Send').click();
  const got = async () => (await (await b.api('GET', `/api/shares/${s.id}/sends`)).json())[0]?.got_bytes || 0;
  await until(async () => await got() > 10 * M, 'the first 10 MB');
  await b.api('PATCH', '/api/shares/' + s.id, { revoked: true });
  await p.getByText('This link was turned off or has ended').waitFor();
  await b.api('PATCH', '/api/shares/' + s.id, { revoked: false, password: 'another33' });
  await p.evaluate(() => dispatchEvent(new Event('online')));
  await p.getByText('The password is needed again').waitFor();
  await p.fill('#pw2', 'wrong'); await btn('Go on').click(); await p.getByText('That password is wrong.').waitFor();
  await p.fill('#pw2', 'another33'); await btn('Go on').click();
  await cx.route(/send-piece/, r => r.fulfill({ status: 507, contentType: 'application/json', body: '{"error":"the server is almost out of space; try again later"}' }));
  await p.getByText('The receiver\u2019s disk is full. Sending goes on when there is room.').waitFor();
  await p.waitForTimeout(3000);
  await cx.unrouteAll(); await p.evaluate(() => dispatchEvent(new Event('online')));
  await sentAll(p);
  assert.doesNotMatch(await p.locator('#up-more').innerText(), /minutes? spent waiting/, 'five that wait together wait once');
  assert.deepEqual(tree(t.in), tree(src));
  x.close();
});
await test('what the page before this one began goes on', {}, async ({ p, put, src, btn, s, b, ...t }) => {
  const body = rnd(45 * M), f = put('movie.mkv', body), st = fs.statSync(f), u = `${b.url}/s/${s.id}/upload-`;
  const up = await (await fetch(u + 'start', { method: 'POST', body: JSON.stringify({ name: 'movie.mkv', size: body.length }) })).json();
  await fetch(`${u}part?u=${up.id}&offset=0`, { method: 'PUT', body: body.subarray(0, 33 * M) });
  await p.evaluate(([k, id]) => localStorage.setItem(k, id), [`burrow-up|${b.url}/s/${s.id}/upload|movie.mkv|${body.length}|${Math.floor(st.mtimeMs)}`, up.id]);
  let bytes = 0; p.on('request', r => { if (/send-piece/.test(r.url())) bytes += r.postDataBuffer()?.length || 0; });
  await drop(p, '.zone', [f]); await btn('Send').click(); await sentAll(p);
  assert.deepEqual(tree(t.in), tree(src));
  assert.ok(bytes <= 13 * M, `only the rest was sent, not ${bytes}`);
});
await test('Choose folder: with its empty folders, and pause and resume', {}, async ({ p, btn, s, b, cx, ...t }) => {
  // the picker itself is the system's; the folder it gives is one the page made here
  await p.evaluate(async () => {
    const root = await navigator.storage.getDirectory(), d = await root.getDirectoryHandle('Picked', { create: true });
    await d.getDirectoryHandle('empty', { create: true });
    const w = await (await (await d.getDirectoryHandle('in', { create: true })).getFileHandle('a.bin', { create: true })).createWritable();
    await w.write(new Uint8Array(30 << 20).fill(7)); await w.close();
    window.showDirectoryPicker = async () => d;
  });
  await btn('Choose folder').click();
  await p.locator('#up-sum', { hasText: '1 file, 30.0 MB' }).waitFor();
  await cx.route(/send-piece/, async r => { await new Promise(ok => setTimeout(ok, 500)); await r.continue(); });
  await btn('Send').click(); await btn('Pause').click(); await btn('Resume').waitFor();
  await btn('Resume').click(); await sentAll(p);
  assert.deepEqual(Object.keys(tree(t.in)).sort(), ['Picked/', 'Picked/empty/', 'Picked/in/', 'Picked/in/a.bin']);
});

if (process.env.LOOK === 'app') await test('more than 20 GB: the program is offered with the time each way takes, and leads to its page', { link: { path: 'DOCS', label: 'Films' } }, async ({ p, src, s, btn }) => {
  const f = src + '/film.mov'; fs.writeFileSync(f, ''); fs.truncateSync(f, 21 * 2 ** 30); // takes no room on the disk
  await p.setInputFiles('#files', f);
  await p.locator('#up-program', { hasText: /^Here (about|less).*With the program (about|less).* or less/ }).waitFor();
  await p.getByRole('link', { name: 'Get the program' }).click();
  await p.getByRole('heading', { name: 'Films' }).waitFor(); await p.getByText(/With the .* Send program/).waitFor();
});

// ---- the web UI, signed in ----
const signIn = async (b, cx) => {
  await cx.addCookies(b.cookie.split('; ').map(c => { const i = c.indexOf('='); return { name: c.slice(0, i), value: c.slice(i + 1), url: b.url }; }));
  const p = await cx.newPage(); p.setDefaultTimeout(20000); return p;
};
await test('web UI: a dropped folder, twice, and one that can\u2019t be read', {}, async ({ put, src, b, cx }) => {
  put('F/sub/a.txt', 'a'); put('F/big.bin', rnd(20 * M)); put('F/gone.bin', rnd(2 * M)); fs.mkdirSync(src + '/F/empty');
  const p = await signIn(b, cx), dir = path.join(b.dir, 'data', 'DOCS'), tray = p.locator('.tray');
  await p.goto(b.url + '/?path=DOCS'); await p.getByText('This folder is empty.').waitFor();
  await cx.route(/api\/send\/list/, async r => { fs.rmSync(src + '/F/gone.bin', { force: true }); await r.continue(); });
  await drop(p, '#content', [src + '/F']);
  await tray.getByRole('button', { name: 'Retry' }).waitFor();
  assert.match(await tray.innerText(), /F\/gone.bin: can.t be read/);
  assert.deepEqual(tree(dir), tree(src));
  await p.locator('.files .label', { hasText: 'F' }).waitFor(); // the list shows it without a reload
  await p.reload(); await p.locator('.files').waitFor();
  await drop(p, '#content', [src + '/F']);
  await tray.getByText('Already there').waitFor();
  assert.deepEqual(tree(dir), tree(src));
});
await test('web UI: Add files in a shared folder, and what is arriving through a link', { link: { mode: 'collection', label: 'Box', allow_upload: true } }, async ({ put, src, b, s, cx }) => {
  put('one.bin', rnd(20 * M)); put('two.txt', 'two');
  const p = await signIn(b, cx), into = path.join(b.dir, 'drop', s.path);
  await p.goto(`${b.url}/?view=shares&share=${s.id}`);
  const [fc] = await Promise.all([p.waitForEvent('filechooser'), p.getByRole('button', { name: 'Upload files' }).click()]);
  await fc.setFiles([src + '/one.bin', src + '/two.txt']);
  await p.locator('.tray').getByText('Done').waitFor();
  await p.locator('.panel').getByText('two.txt').first().waitFor();
  assert.deepEqual(tree(into), tree(src));
  await p.getByText('Complete: 2 files').waitFor();
});

// ---- the page behind a code ----
const RX = { link: { mode: 'receive', path: 'DOCS', label: 'For me' } };
const codePage = async (p, base, s, name = 'Bob') => { await p.goto(`${base}/send#${s.code.split('@')[0]}`); await p.getByLabel(/Your name/).fill(name); };
const sent = p => p.getByRole('heading', { name: 'Everything is sent' }).waitFor({ timeout: 90000 }).catch(async () => assert.fail('not all sent; the page says: ' + (await p.locator('main').innerText()).replace(/\n+/g, ' | ')));
await test('code: a folder arrives whole, and what can\u2019t be read is named and can be retried', RX, async ({ p, put, src, btn, s, b }) => {
  const into = path.join(b.dir, 'data', 'DOCS');
  put('Trip/a.txt', 'a'); put('Trip/sub/deep/b.bin', rnd(3 * M)); put('Trip/sub/empty.txt'); put('Trip/.hidden', 'h'); put('Trip/big.bin', rnd(37 * M + 5));
  for (let i = 0; i < 30; i++) put(`Trip/s/${i}.txt`, rnd(3000));
  fs.mkdirSync(src + '/Trip/nothing/here', { recursive: true }); put('Trip/gone.bin', rnd(9 * M)); put('Trip/gone.txt', 'x');
  await codePage(p, b.url, s);
  await drop(p, '.zone', [src + '/Trip']);
  await p.getByRole('button', { name: /^Send 37 files/ }).waitFor();
  const back = ['gone.bin', 'gone.txt'].map(n => [n, fs.readFileSync(src + '/Trip/' + n), fs.rmSync(src + '/Trip/' + n)]);
  await p.getByRole('button', { name: /^Send 37 files/ }).click();
  await p.getByRole('heading', { name: 'Sent, except 2 files' }).waitFor({ timeout: 60000 });
  assert.match(await p.locator('main').innerText(), /Trip\/gone.bin/);
  assert.deepEqual(Object.fromEntries(Object.entries(tree(into)).filter(([n]) => !n.startsWith('.burrow-'))), tree(src));
  for (const [n, body] of back) put('Trip/' + n, body);
  await btn('Retry').click();
  await sent(p);
  assert.deepEqual(tree(into), tree(src));
});
await test('code: on from another browser at another address, nothing doubled, and the same again sends nothing', RX, async ({ p, put, src, s, b, cx }) => {
  const into = path.join(b.dir, 'data', 'DOCS');
  for (let i = 0; i < 300; i++) put(`F/s/${i}.txt`, rnd(3000));
  put('F/one.bin', rnd(90 * M));
  const x = await between(b, { rate: 5 * M }), got = async () => (await (await b.api('GET', '/api/receives')).json()).receives[0].transfers[0]?.bytes_done || 0;
  await codePage(p, x.url, s);
  await drop(p, '.zone', [src + '/F']); await p.getByRole('button', { name: /^Send 301/ }).click();
  await until(async () => await got() > 30 * M, 'the first 30 MB');
  await p.close({ runBeforeUnload: false }); x.close();
  let bytes = 0;
  for (const again of [false, true]) {
    const c2 = await cx.browser().newContext({ ignoreHTTPSErrors: true }), q = await c2.newPage();
    bytes = 0; q.on('request', r => { if (/\/(put|pack)\?/.test(r.url())) bytes += r.postDataBuffer()?.length || 0; });
    await codePage(q, `https://localhost:${b.port}`, s, 'Bob at home');
    await drop(q, '.zone', [src + '/F']); await q.getByRole('button', { name: /^Send 301/ }).click();
    await sent(q);
    assert.deepEqual(tree(into), tree(src));
    assert.ok(again ? bytes === 0 : bytes < 75 * M, `${bytes} bytes were sent`);
    await c2.close();
  }
});
await test('code: something between that refuses large requests, and something that buffers', RX, async ({ p, put, src, s, b }) => {
  put('F/one.bin', rnd(40 * M)); for (let i = 0; i < 20; i++) put(`F/${i}.bin`, rnd(900000));
  const x = await between(b, { max: 3 * M, buffer: true });
  await codePage(p, x.url, s);
  await drop(p, '.zone', [src + '/F']); await p.getByRole('button', { name: /^Send 21/ }).click(); await sent(p);
  assert.deepEqual(tree(path.join(b.dir, 'data', 'DOCS')), tree(src));
  x.close();
});

await browser?.close();
fs.rmSync(tmp, { recursive: true, force: true });
console.log(`${ran - failed} of ${ran} passed`);
process.exit(failed ? 1 : 0);
