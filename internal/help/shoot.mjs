// Takes the wiki's pictures from the real pages and works out where the marks go.
//
//   node internal/help/shoot.mjs            what is new or has changed
//   node internal/help/shoot.mjs --all      everything
//   node internal/help/shoot.mjs share      the ones whose name has "share" in it
//   node internal/help/shoot.mjs --check    everything, without writing: is each mark's target still there?
//
// A picture is described in shots/<name>.json; README.md explains it. The result is
// img/<name>.json with the marks and up to four pictures next to it. Needs Playwright with
// Chromium (NODE_PATH or a global install), and Go for pictures of the website.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import crypto from 'node:crypto';
import http from 'node:http';
import net from 'node:net';
import { execFileSync, spawn } from 'node:child_process';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';

const HERE = path.dirname(fileURLToPath(import.meta.url)), ROOT = path.join(HERE, '../..');
const args = process.argv.slice(2), ALL = args.includes('--all'), CHECK = args.includes('--check'), PICK = args.filter(a => !a.startsWith('--'));
process.setMaxListeners(40); // each program started here is ended on exit
const TMP = fs.mkdtempSync(path.join(os.tmpdir(), 'help-'));
const die = m => { throw new Error(m); };

// The same moment and the same "random" names every time, so a picture only changes when
// the app does.
process.env.TZ = 'America/New_York';
const NOW = Date.parse('2026-10-14T10:24:00-04:00');
Date.now = () => NOW;
let seed = 7;
Math.random = () => (seed = (seed * 16807) % 2147483647) / 2147483647;

const list = fs.readdirSync(path.join(HERE, 'shots')).filter(f => f.endsWith('.json')).map(f => f.slice(0, -5)).sort();
const recipeOf = n => crypto.createHash('sha256').update(fs.readFileSync(path.join(HERE, 'shots', n + '.json'))).digest('hex').slice(0, 12);
const stale = n => { try { return JSON.parse(fs.readFileSync(path.join(HERE, 'img', n + '.json'))).recipe !== recipeOf(n); } catch { return true; } };
const todo = list.filter(n => (PICK.length ? PICK.some(p => n.includes(p)) : ALL || CHECK || stale(n)));
if (!todo.length) { console.log('Nothing to do. --all takes every picture again.'); process.exit(); }

const pw = (() => { try { return createRequire(import.meta.url)('playwright'); } catch { return createRequire((process.env.NODE_PATH || execFileSync('npm', ['root', '-g']).toString().trim()) + '/')('playwright'); } })();
const browser = await pw.chromium.launch();

// ---- made-up photos: skies, hills and water, drawn here so none has to be kept ----

async function photos(dir) {
  fs.mkdirSync(dir);
  fs.copyFileSync(path.join(HERE, 'shots/qr.png'), path.join(dir, 'qr.png'));
  const p = await browser.newPage({ viewport: { width: 640, height: 480 } });
  const looks = [['#f3c9a5', '#8fa9c9', '#4c6078', '#26323f'], ['#cfe3f2', '#86aac0', '#3f6b63', '#1f3b38'], ['#e8dccb', '#b9a99a', '#6f7f63', '#38452f'], ['#263850', '#48617f', '#1c2a3c', '#0f1822'], ['#f0e2d8', '#d59b84', '#7d5a68', '#3a2f45'], ['#dbe9ee', '#a9c3cd', '#5f8797', '#2b4a57'], ['#f6e7b9', '#c9b27a', '#718a55', '#34482c']];
  for (const [i, [sky, far, mid, near]] of looks.entries()) {
    const hill = (y, h, n, f) => { let d = `M0 480L0 ${y}`; for (let x = 0; x <= 640; x += 40) d += `L${x} ${(y - h * Math.abs(Math.sin(x / 640 * n + i * 1.7)) - h * .3 * Math.sin(x / 47 + i)).toFixed(0)}`; return `<path d="${d}L640 480Z" fill="${f}" stroke="${f}" stroke-width="14" stroke-linejoin="round"/>`; };
    await p.setContent(`<style>body{margin:0}</style><svg width="640" height="480"><defs><linearGradient id="s" x1="0" y1="0" x2="0" y2="1"><stop stop-color="${far}"/><stop offset=".7" stop-color="${sky}"/></linearGradient></defs><rect width="640" height="480" fill="url(#s)"/><circle cx="${150 + i * 57}" cy="${120 + (i % 3) * 30}" r="${26 + i * 2}" fill="#fff" opacity=".75"/>${hill(300, 120, 4 + i % 3, far)}${hill(350, 80, 6 + i % 2, mid)}<rect y="372" width="640" height="108" fill="${sky}" opacity=".55"/>${hill(430, 40, 3 + i % 4, near)}</svg>`);
    await p.screenshot({ path: path.join(dir, `p${i}.jpg`), type: 'jpeg', quality: 86 });
  }
  await p.close();
}
await photos(path.join(TMP, 'media'));
process.env.MOCK_MEDIA = path.join(TMP, 'media');
const { serve, world } = await import(path.join(ROOT, 'web/app/test/_mock.mjs'));

// ---- where a picture is taken ----

const mix = (to, from) => { for (const [k, v] of Object.entries(from || {})) { if (v && typeof v === 'object' && !Array.isArray(v) && to[k] && typeof to[k] === 'object') mix(to[k], v); else to[k] = v; } return to; };

// home makes the test world into a household: its files have names made to break layouts.
function home(w) {
  const by = Object.fromEntries(w.ds.map(d => [d.id, d])), gone = (d, re) => { for (const k of d?.tree.keys() || []) if (re.test(k)) d.tree.delete(k); };
  if (by['d-mac']) by['d-mac'].name = 'Mara\u2019s MacBook';
  if (by['d-phone']) Object.assign(by['d-phone'], { name: 'Pixel 10', folders: 0, tree: new Map() }); // a phone has no files for others
  gone(by['d-desk'], /^Documents\/(Letter to|Empty|Broken|export)|adobe_rgb/);
  const d = by['d-desk'];
  if (d?.tree.has('Documents')) for (const [n, size, days] of [['Insurance.pdf', 731000, 34], ['Letter to the bank.docx', 41200, 5], ['Packing list.txt', 1804, 9]]) d.tree.set('Documents/' + n, { dir: false, size, mtime: NOW / 1000 - days * 86400 });
  return w;
}

// site runs the real Connect server, with the developer sign-in and made-up keys for the
// others, so its pages are the ones people see.
const SESSION = 'a-session-only-for-the-pictures', LINKS = 'links.example', EMAIL = 'mara.lindqvist@example.com';
let connectBin, siteURL;
const connect = () => connectBin ||= (execFileSync('go', ['build', '-o', path.join(TMP, 'connect'), './cmd/burrow-connect'], { cwd: ROOT, stdio: 'inherit' }), path.join(TMP, 'connect'));
async function site() {
  if (siteURL) return siteURL;
  const key = path.join(TMP, 'apple.p8'), port = 47931;
  fs.writeFileSync(key, crypto.generateKeyPairSync('ec', { namedCurve: 'P-256' }).privateKey.export({ type: 'pkcs8', format: 'pem' }));
  const c = spawn(connect(), { env: { PATH: process.env.PATH, HOME: TMP, BURROW_CONNECT_DEV: '1', BURROW_CONNECT_DATA: TMP, BURROW_CONNECT_HTTP_ADDR: `127.0.0.1:${port}`, BURROW_CONNECT_URL: `http://127.0.0.1:${port}`, BURROW_CONNECT_GOOGLE_CLIENT_ID: 'x', BURROW_CONNECT_GOOGLE_CLIENT_SECRET: 'x', BURROW_CONNECT_APPLE_SERVICES_ID: 'x', BURROW_CONNECT_APPLE_TEAM_ID: 'x', BURROW_CONNECT_APPLE_KEY_ID: 'x', BURROW_CONNECT_APPLE_KEY_FILE: key, BURROW_CONNECT_STRIPE_KEY: 'x', BURROW_CONNECT_STRIPE_WEBHOOK_SECRET: 'x', BURROW_CONNECT_STRIPE_PRICE_MONTHLY: 'x', BURROW_CONNECT_STRIPE_PRICE_YEARLY: 'x', BURROW_CONNECT_LINKS_DOMAIN: LINKS }, stdio: ['ignore', 'pipe', 'pipe'] });
  let said = '';
  c.stdout.on('data', b => { said += b; }); c.stderr.on('data', b => { said += b; });
  process.on('exit', () => c.kill());
  siteURL = `http://127.0.0.1:${port}`;
  for (let i = 0; i < 100; i++) { try { if ((await fetch(siteURL + '/healthz')).ok) return siteURL; } catch { /* not yet */ } await new Promise(r => setTimeout(r, 100)); }
  die('the Connect server didn\u2019t start:\n' + said);
}

// program builds and starts the program that has the files, with the wiki's own environment.
let built;
function program(args, env) {
  built ||= (execFileSync('go', ['build', '-tags', 'nowiki', '-o', path.join(TMP, 'burrow'), '.'], { cwd: ROOT, stdio: 'inherit' }), path.join(TMP, 'burrow'));
  const c = spawn(built, args, { env: { PATH: process.env.PATH, HOME: TMP, TZ: process.env.TZ, ...env }, stdio: ['pipe', 'pipe', 'pipe'] });
  c.said = '';
  c.stdout.on('data', b => { c.said += b; }); c.stderr.on('data', b => { c.said += b; });
  process.on('exit', () => c.kill());
  return c;
}
async function until(what, fn) {
  for (let i = 0; i < 150; i++) { try { const v = await fn(); if (v) return v; } catch { /* not yet */ } await new Promise(r => setTimeout(r, 100)); }
  die(`waited too long for ${what}`);
}

// guest runs a real server with a few files and makes a link there: what the person who
// got the link sees. "share" in the description is the link; without one of its options
// it is a plain one.
let guestAt;
async function guest(share) {
  if (!guestAt) guestAt = (async () => {
    const dir = path.join(TMP, 'guest'), at = 'http://127.0.0.1:47932', lib = path.join(dir, 'lib', 'Photos', 'Norway 2026'), t = NOW / 1000;
    fs.mkdirSync(lib, { recursive: true });
    fs.mkdirSync(path.join(lib, 'Day hikes'));
    ['Bergen harbor.jpg', 'Ferry crossing.jpg', 'Fjord at noon.jpg', 'Red cabin.jpg', 'Stave church.jpg'].forEach((n, i) => { const f = path.join(lib, n); fs.copyFileSync(path.join(TMP, 'media', `p${i}.jpg`), f); fs.utimesSync(f, t - 86400 * (90 - i), t - 86400 * (90 - i)); });
    fs.writeFileSync(path.join(lib, 'Route notes.txt'), 'Day 1  Bergen to Flåm, 170 km\nDay 2  Flåm, rest day\n');
    for (const n of ['Route notes.txt', 'Day hikes']) fs.utimesSync(path.join(lib, n), t - 86400 * 84, t - 86400 * 84);
    const c = program([], { BURROW_DATA: path.join(dir, 'lib'), BURROW_STATE: path.join(dir, 'state'), BURROW_DROP: path.join(dir, 'drop'), BURROW_ADDR: '127.0.0.1:47932', BURROW_PUBLIC_ADDR: '127.0.0.1:47933', BURROW_TETHER_BIN: 'none', BURROW_SERVE_CONNECT: 'https://netspline.example.com' });
    const probe = await browser.newContext({ ignoreHTTPSErrors: true });
    const s = at.replace('http:', 'https:');
    await until('the server: ' + c.said, async () => (await probe.request.get(s + '/healthz')).ok());
    const call = async (m, p, data) => { const r = await probe.request.fetch(s + p, { method: m, data, headers: { 'X-Burrow': '1' } }); if (!r.ok()) die(`${m} ${p}: ${await r.text()}`); return r.json(); };
    await call('POST', '/api/setup', { user: 'mara', password: 'only-for-pictures', roots: ['Photos'] });
    return { s, call };
  })();
  const { s, call } = await guestAt, v = await call('POST', '/api/shares', { path: 'Photos/Norway 2026', mode: 'link', expires_hours: -1, ...share });
  return s + '/s/' + v.id;
}

// account signs a real device in to the real Connect server, so its account page has one.
let member;
async function account(p) {
  const at = await site(), as = u => u.replace(/\/signin\?/, '/signin/dev?') + '&as=' + encodeURIComponent(EMAIL);
  member ||= (async () => {
    const c = program(['app', '--shell'], { BURROW_STATE: path.join(TMP, 'member'), BURROW_CONNECT_URL: at, BURROW_TETHER_BIN: 'none', BURROW_NAME: 'Studio PC' });
    const { url } = await until('the app: ' + c.said, () => JSON.parse(c.said.split('\n').find(l => l.startsWith('{'))));
    const cx = await browser.newContext(), here = new URL(url).origin, w = await cx.newPage();
    await w.goto(url);
    const call = async (m, q, data) => { const r = await cx.request.fetch(here + '/api/app/' + q, { method: m, data, headers: { 'X-Burrow': '1' } }); if (!r.ok()) die(`${m} ${q}: ${await r.text()}`); return r.json(); };
    await call('POST', 'signin', { provider: 'dev' });
    const st = await until('the sign-in', async () => (await call('GET', 'state')).signin?.url);
    await w.goto(as(st));
    await w.getByRole('button', { name: 'Sign in this device' }).click();
    await until('the account', async () => (await call('GET', 'state')).phase === 'ready');
    await cx.close();
  })();
  await member;
  await p.goto(at + '/signin/dev?as=' + encodeURIComponent(EMAIL));
}

// login runs a Connect server of one's own that takes passwords. "new": nobody has a
// login yet. "mara": she has one, and "signin" opens the page as her. "google": her account
// came from Google, which needs a real one, so it is written into the database instead.
const own = {}, PASSWORD = 'only-for-pictures';
async function login(p, who, signin, open) {
  const s = await (own[who] ||= (async () => {
    const n = Object.keys(own).length, at = `http://127.0.0.1:${47940 + n}`, dir = path.join(TMP, 'login-' + who);
    fs.mkdirSync(dir);
    const env = { PATH: process.env.PATH, HOME: TMP, BURROW_CONNECT_DATA: dir, BURROW_CONNECT_URL: at, BURROW_CONNECT_HTTP_ADDR: at.slice(7), BURROW_CONNECT_HEALTH_ADDR: `127.0.0.1:${47950 + n}`, ...(who === 'google' && { BURROW_CONNECT_PASSWORDS: '1', BURROW_CONNECT_GOOGLE_CLIENT_ID: 'x', BURROW_CONNECT_GOOGLE_CLIENT_SECRET: 'x' }) };
    const bin = connect(), run = (...a) => /#(\S+)/.exec(execFileSync(bin, a, { env }).toString())[1], c = spawn(bin, { env, stdio: 'ignore' });
    process.on('exit', () => c.kill());
    await until('the Connect server for logins', async () => (await fetch(at + '/healthz')).ok);
    if (who === 'mara') {
      const w = await browser.newPage();
      await w.goto(at + '/setup#' + run('invite'));
      await w.fill('#username', 'mara'); await w.fill('#password', PASSWORD); await w.click('button[type=submit]');
      await w.waitForURL('**/account*');
      await w.close();
    }
    if (who === 'google') {
      const { DatabaseSync } = await import('node:sqlite'), db = new DatabaseSync(path.join(dir, 'connect.db')), now = Math.floor(performance.timeOrigin / 1000);
      db.prepare('INSERT INTO accounts(id,iss,sub,provider,email,created,trial_end) VALUES(?,?,?,?,?,?,?)').run('00112233445566778899', 'https://accounts.google.com', '1', 'google', EMAIL, now, now);
      db.prepare('INSERT INTO web_sessions(hash,account,created,expires) VALUES(?,?,?,?)').run(crypto.createHash('sha256').update(SESSION).digest('hex'), '00112233445566778899', now + 3600, now + 7200);
      db.close();
    }
    return { at, run };
  })());
  if (signin && who === 'google') await p.context().addCookies([{ name: 'burrow_session', value: SESSION, url: s.at }]);
  else if (signin) {
    await p.goto(s.at + '/signin');
    await p.fill('#username', 'mara'); await p.fill('#password', PASSWORD); await p.click('button[type=submit]');
    await p.waitForURL('**/account');
  }
  await p.goto(s.at + open.replace('{reset}', () => s.run('reset-password', 'mara')));
}

// nas runs the program the way it runs on a NAS, with two people and links: "nas" is also its
// own Connect server (BURROW_SERVE_CONNECT) and has real devices that joined over the network,
// "burrow" is one without that line. "who": mara, an admin; "nobody": nobody is signed in;
// "new": a server before its first setup. "asking" shows the computer that waits to be let in.
const NAS = 'https://netspline.example.com', NAS_PORT = 47934, AT_HOME = 'https://127.0.0.1:47935', FRESH = 'https://127.0.0.1:47936', PLAIN = 'https://127.0.0.1:47938';
let freshUp, wayUp;
const up = {}, seats = {};
const clock = () => Math.floor((performance.timeOrigin + performance.now()) / 1000);
function files(dir, all) {
  let n = 0;
  for (const f of all) {
    const at = path.join(dir, f), t = clock() - 86400 * (3 + 5 * n++) - 3000 * n;
    if (f.endsWith('/')) { fs.mkdirSync(at, { recursive: true }); continue; }
    fs.mkdirSync(path.dirname(at), { recursive: true });
    if (/\.jpg$/.test(f)) fs.copyFileSync(path.join(TMP, 'media', `p${n % 7}.jpg`), at); else fs.writeFileSync(at, Buffer.alloc(9000 + 41113 * (n % 9), 'All good.\n'));
    fs.utimesSync(at, t, t);
  }
  fs.mkdirSync(dir, { recursive: true });
  const age = d => { for (const e of fs.readdirSync(d, { withFileTypes: true })) if (e.isDirectory()) { age(path.join(d, e.name)); const t = clock() - 86400 * (2 + 3 * n++) - 4000 * n; fs.utimesSync(path.join(d, e.name), t, t); } };
  age(dir);
}
// way is a proxy that only knows the NAS's name: how browsers and devices reach it here.
const way = () => wayUp ||= new Promise(ok => {
  const s = http.createServer((q, r) => r.writeHead(502).end());
  s.on('connect', (q, sock) => { const to = net.connect(NAS_PORT, '127.0.0.1', () => { sock.write('HTTP/1.1 200 OK\r\n\r\n'); to.pipe(sock); sock.pipe(to); }); for (const x of [to, sock]) x.on('error', () => { to.destroy(); sock.destroy(); }); });
  s.listen(0, '127.0.0.1', () => ok('http://127.0.0.1:' + s.address().port));
});
const outside = async o => browser.newContext({ ...o, ignoreHTTPSErrors: true, proxy: { server: await way(), bypass: '127.0.0.1' } });
async function nas(plain) {
  const dir = path.join(TMP, plain ? 'plain' : 'nas'), HOME = plain ? PLAIN : AT_HOME, crt = path.join(dir, 'crt.pem'), key = path.join(dir, 'key.pem'), lib = path.join(dir, 'lib');
  files(lib, ['Documents/House/Insurance.pdf', 'Documents/House/Floor plan.pdf', 'Documents/Taxes/2025 return.pdf', 'Documents/Packing list Norway.txt', 'Films/Summer 2024.mp4', 'Films/Norway from the ferry.mp4', 'Music/Road trip/01 Harbor lights.mp3', 'Photos/Norway 2026/Bergen harbor.jpg', 'Photos/Norway 2026/Ferry crossing.jpg', 'Photos/Norway 2026/Fjord at noon.jpg', 'Photos/Norway 2026/Red cabin.jpg', 'Photos/Garden/First tulips.jpg', 'Backups/', 'Drop/']);
  execFileSync('openssl', ['req', '-x509', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:prime256v1', '-nodes', '-days', '30', '-subj', '/CN=pictures', '-addext', `subjectAltName=DNS:${NAS.slice(8)},IP:127.0.0.1`, '-keyout', key, '-out', crt], { stdio: 'ignore' });
  const c = program([], { BURROW_DATA: lib, BURROW_STATE: path.join(dir, 'state'), BURROW_DROP: path.join(lib, 'Drop'), BURROW_ADDR: HOME.slice(8), BURROW_PUBLIC_ADDR: plain ? 'off' : `127.0.0.1:${NAS_PORT}`, BURROW_TETHER_BIN: 'none', BURROW_TLS_CERT: crt, BURROW_TLS_KEY: key, ...(!plain && { BURROW_SERVE_CONNECT: NAS }) });
  const cx = await browser.newContext({ ignoreHTTPSErrors: true });
  const caller = (cx, base) => async (m, q, data) => { const r = await cx.request.fetch(base + q, { method: m, data, headers: { 'X-Burrow': '1' } }); if (!r.ok()) die(`${m} ${q}: ${await r.text()}`); return r.json(); };
  await until('the NAS: ' + c.said, async () => (await cx.request.get(HOME + '/healthz')).ok());
  const call = caller(cx, HOME);
  await call('POST', '/api/setup', { user: 'mara', password: PASSWORD, public_url: 'https://share.example.com', roots: ['Documents', 'Films', 'Music', 'Photos'] });
  await call('PUT', '/api/settings', { lan_url: 'https://192.168.1.20:47823' });
  if (!plain) await call('PATCH', '/api/app/device', { name: 'Attic NAS' });
  await call('POST', '/api/users', { username: 'jonas', password: PASSWORD, grants: [{ path: 'Photos', read: true, share: true }, { path: 'Music', read: true, write: true }] });
  const share = o => call('POST', '/api/shares', { mode: 'link', expires_hours: 168, ...o });
  await share({ path: 'Photos/Norway 2026', note: 'Our week in Norway' });
  await share({ path: 'Documents/House/Insurance.pdf', password: 'for-dana', max_downloads: 5, expires_hours: 24 * 30 });
  await share({ mode: 'collection', label: 'Trip box', items: ['Photos/Norway 2026', 'Documents/Packing list Norway.txt'], allow_upload: true });
  await share({ mode: 'drop', label: 'Photos from Grandma', expires_hours: -1 });
  if (plain) return { call };
  const node = async (name, all, port) => {
    const home = path.join(dir, name.replace(/\W/g, ''));
    files(home, all);
    const c = program(['app', '--shell'], { BURROW_STATE: path.join(home, '.state'), BURROW_CONNECT_URL: NAS, BURROW_TETHER_BIN: 'none', HTTPS_PROXY: await way(), SSL_CERT_FILE: crt, ...(port && { BURROW_ADDR: `127.0.0.1:${port}`, BURROW_LAN_URL: `https://127.0.0.1:${port}` }) });
    const { url } = await until(name, () => JSON.parse(c.said.split('\n').find(l => l.startsWith('{'))));
    const cx = await browser.newContext(), w = await cx.newPage();
    await w.goto(url);
    await w.close();
    const call = caller(cx, new URL(url).origin);
    const ready = () => until(name + ' on the account', async () => { const s = await call('GET', '/api/app/state'); return s.phase === 'ready' && s.online; });
    return { call, home, ready };
  };
  for (const [name, all, port] of [['Studio PC', ['Designs/Poster v4.pdf', 'Designs/Logo sketches.jpg', 'Documents/Norway route.txt', 'Documents/Budget 2026.xlsx', 'Pictures/Norway raw/DSC_0041.jpg', 'Pictures/Norway raw/DSC_0042.jpg'], 47937], ['Mara\u2019s MacBook', ['Movies/Norway cut.mp4', 'Work/Offer Lindholm.docx']], ['Pixel 10', []]]) {
    const d = await node(name, all, port);
    await d.call('POST', '/api/app/join', { code: (await call('POST', '/api/app/invites', { hours: 1 })).code });
    await d.ready();
    await d.call('PATCH', '/api/app/device', { name });
    for (const f of new Set(all.map(f => f.split('/')[0]))) await d.call('POST', '/api/app/folders', { path: path.join(d.home, f) });
  }
  const ask = await node('Kitchen laptop', []);
  const signin = async () => { await ask.call('POST', '/api/app/signin', {}); return until('the address to sign in at', async () => (await ask.call('GET', '/api/app/state')).signin?.url); };
  const w = await seated(false);
  await w.goto(await signin());
  await w.getByRole('button', { name: 'Sign in this device' }).click();
  await until('the request to join', async () => (await call('GET', '/api/app/state')).joins?.length);
  await w.context().close();
  const other = await node('Den PC', []);
  return { call, signin: async () => { await other.call('POST', '/api/app/signin', {}); return until('the address to sign in at', async () => (await other.call('GET', '/api/app/state')).signin?.url); } };
}
// seated is a page in which mara is signed in, not too long ago.
async function seated(plain, p) {
  p ||= await (await outside()).newPage();
  let seat = seats[plain];
  if (!seat || clock() - seat.at > 300) {
    const cx = await outside(), w = await cx.newPage();
    await w.goto(plain ? PLAIN : NAS);
    if (plain) { await w.fill('input[name=user]', 'mara'); await w.fill('input[name=password]', PASSWORD); await w.click('button[type=submit]'); await w.locator('#nav').waitFor(); } else {
      await w.getByLabel('Username').fill('mara'); await w.getByLabel('Password', { exact: true }).fill(PASSWORD); await w.getByRole('button', { name: 'Sign in', exact: true }).click(); await w.locator('.nav').waitFor();
    }
    seat = seats[plain] = { at: clock(), cookies: await cx.cookies() };
    await cx.close();
  }
  await p.context().addCookies(seat.cookies);
  return p;
}
async function selfHosted(p, cfg) {
  if (cfg.who === 'new') {
    await (freshUp ||= (async () => {
      const dir = path.join(TMP, 'fresh');
      files(path.join(dir, 'lib'), ['Documents/', 'Films/', 'Music/', 'Photos/']);
      const c = program([], { BURROW_DATA: path.join(dir, 'lib'), BURROW_STATE: path.join(dir, 'state'), BURROW_DROP: path.join(dir, 'drop'), BURROW_ADDR: FRESH.slice(8), BURROW_PUBLIC_ADDR: 'off', BURROW_TETHER_BIN: 'none' });
      const probe = await browser.newContext({ ignoreHTTPSErrors: true });
      await until('the new server: ' + c.said, async () => (await probe.request.get(FRESH + '/healthz')).ok());
    })());
    return p.goto(FRESH);
  }
  const plain = cfg.from === 'burrow', s = await (up[plain] ||= nas(plain));
  if (cfg.who !== 'nobody') await seated(plain, p);
  // The program has the real time, the pictures always the same one. The devices run here,
  // so they all say they are Linux and at this machine's own address.
  await p.addInitScript(({ by, asking }) => {
    const kinds = { 'Studio PC': 'windows', 'Mara\u2019s MacBook': 'mac', 'Pixel 10': 'android' }, json = Response.prototype.json;
    const walk = v => {
      if (typeof v === 'number') return Number.isInteger(v) && v > 17e8 && v < 21e8 ? v + by : v;
      if (v === '127.0.0.1') return '192.168.1.34';
      if (!v || typeof v !== 'object') return v;
      if (Array.isArray(v)) return v.map(walk);
      const o = Object.fromEntries(Object.entries(v).map(([k, x]) => [k, walk(x)]));
      if (kinds[o.name] && o.kind) o.kind = kinds[o.name];
      if (o.joins) o.joins = asking ? o.joins.map(j => ({ ...j, kind: 'windows', created: Math.floor(Date.now() / 1000) - 60 })) : [];
      return o;
    };
    Response.prototype.json = async function () { return walk(await json.call(this)); };
  }, { by: Math.floor(NOW / 1000) - clock(), asking: !!cfg.asking });
  await p.goto(cfg.open === '{signin}' ? await s.signin() : (plain ? PLAIN : NAS) + '/' + (cfg.open || ''));
}

async function step(p, s, m) {
  const [[verb, v]] = Object.entries(s);
  switch (verb) {
    case 'click': return p.locator(v).first().click();
    case 'hover': return p.locator(v).first().hover();
    case 'fill': return p.locator(v[0]).first().fill(v[1]);
    case 'press': return p.keyboard.press(v);
    case 'wait': return p.locator(v).first().waitFor();
    case 'scroll': return p.locator(v).first().scrollIntoViewIfNeeded();
    case 'world': mix(m.w, v); return m.poke();
    case 'files': { // a click on v[0], and the made-up files the system's window then hands over: [name, bytes]
      const [w] = await Promise.all([p.waitForEvent('filechooser'), p.locator(v[0]).first().click()]);
      return w.setFiles(v.slice(1).map(([name, size]) => ({ name, mimeType: 'application/octet-stream', buffer: Buffer.alloc(size) })));
    }
    case 'run': return p.evaluate(v);
  }
  die(`don\u2019t know the step ${verb}`);
}

// ---- marks ----

// look runs in the page: where the targets are, and what a mark may not lie on.
function look({ marks, crop, pad }) {
  const r4 = r => ({ x: r.left, y: r.top, w: r.width, h: r.height });
  const seen = (el, r) => {
    const x = r.left + r.width / 2, y = r.top + r.height / 2;
    if (r.width < 1 || r.height < 1 || x < 0 || y < 0 || x > innerWidth || y > innerHeight) return false;
    const at = [x, r.left + 2, r.right - 2].map(v => document.elementFromPoint(v, y)); // small buttons reach further than one sees, over the words around them
    return at.some(e => e && (el.contains(e) || e.contains(el)));
  };
  const keep = [], soft = [];
  const walk = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  for (let n; (n = walk.nextNode());) {
    if (!n.data.trim() || n.parentElement.closest('.sr, script, style')) continue;
    const g = document.createRange(); g.selectNodeContents(n);
    for (const r of g.getClientRects()) if (seen(n.parentElement, r)) keep.push(r4(r));
  }
  for (const el of document.querySelectorAll('svg, img, input, select, textarea')) { const r = el.getBoundingClientRect(); if (seen(el, r) || (el.matches('input') && r.width > 0 && getComputedStyle(el).opacity !== '0')) keep.push(r4(r)); }
  for (const el of document.querySelectorAll('button, a.btn, .seg, .opts, .iconbtn')) { const r = el.getBoundingClientRect(); if (seen(el, r)) soft.push(r4(r)); }
  const pen = document.createElement('canvas').getContext('2d');
  pen.font = '700 14px ' + getComputedStyle(document.body).fontFamily;
  const box = crop.map(el => el.getBoundingClientRect()), P = [].concat(pad), [t, ri, b, l] = P.length === 4 ? P : [P[0], P[0], P[0], P[0]];
  let x0 = Math.min(...box.map(r => r.left)) - l, y0 = Math.min(...box.map(r => r.top)) - t, x1 = Math.max(...box.map(r => r.right)) + ri, y1 = Math.max(...box.map(r => r.bottom)) + b;
  x0 = Math.max(0, Math.floor(x0)); y0 = Math.max(0, Math.floor(y0)); x1 = Math.min(innerWidth, Math.ceil(x1)); y1 = Math.min(innerHeight, Math.ceil(y1));
  return {
    crop: { x: x0, y: y0, w: x1 - x0, h: y1 - y0 }, keep, soft,
    marks: marks.map(({ el, text }) => { const r = el.getBoundingClientRect(); return { ...r4(r), r: parseFloat(getComputedStyle(el).borderTopLeftRadius) || 0, seen: seen(el, r), tw: text ? pen.measureText(text).width : 0 }; }),
  };
}

const over = (a, b, by = 0) => a.x < b.x + b.w + by && b.x < a.x + a.w + by && a.y < b.y + b.h + by && b.y < a.y + a.h + by;
function crosses(l, r, by = 0) { // does the line run through the box
  const n = Math.ceil(Math.hypot(l[2] - l[0], l[3] - l[1]) / 3);
  for (let i = 0; i <= n; i++) { const x = l[0] + (l[2] - l[0]) * i / n, y = l[1] + (l[3] - l[1]) * i / n; if (x > r.x - by && x < r.x + r.w + by && y > r.y - by && y < r.y + r.h + by) return true; }
  return false;
}

// place finds each number a free spot near its target: not on words or pictures, not on
// what any mark points at, and with a clear line from one to the other.
function place(name, seenPage, marks) {
  const { crop } = seenPage, local = r => ({ ...r, x: r.x - crop.x, y: r.y - crop.y });
  const keep = seenPage.keep.map(local), soft = seenPage.soft.map(local);
  const want = seenPage.marks.map((m, i) => {
    const t = local(m);
    // the ring keeps off the words around its target: closer if it must
    const strikes = g => keep.some(k => { const o = { x: t.x - g, y: t.y - g, w: t.w + 2 * g, h: t.h + 2 * g }; return over(k, o, 1.5) && !(k.x > t.x - 1 && k.y > t.y - 1 && k.x + k.w < t.x + t.w + 1 && k.y + k.h < t.y + t.h + 1) && !(k.x < t.x && k.y < t.y && k.x + k.w > t.x + t.w && k.y + k.h > t.y + t.h); });
    const gap = [marks[i].gap ?? 4, 3, 2, 1, 0].find(g => g <= (marks[i].gap ?? 4) && !strikes(g)) ?? 0;
    if (!m.seen) die(`${name}: ${marks[i].target} is covered or out of sight`);
    const ring = { x: Math.round(t.x - gap), y: Math.round(t.y - gap), w: Math.round(t.w + 2 * gap), h: Math.round(t.h + 2 * gap) };
    ring.r = Math.min(Math.round(m.r ? m.r + gap : 8), ring.h / 2, ring.w / 2);
    // a target at the very edge of the window keeps its ring inside
    const cut = Math.max(2 - ring.x, 2 - ring.y, ring.x + ring.w - crop.w + 2, ring.y + ring.h - crop.h + 2);
    if (cut > Math.max(gap, 0) + 8) die(`${name}: ${marks[i].target} isn\u2019t all in the crop (${cut} pixels short); widen it`);
    if (cut > 0) { const x = Math.max(2, ring.x), y = Math.max(2, ring.y); ring.w = Math.min(crop.w - 2, ring.x + ring.w) - x; ring.h = Math.min(crop.h - 2, ring.y + ring.h) - y; ring.x = x; ring.y = y; }
    return { ...marks[i], ring, bw: m.tw ? Math.ceil(m.tw) + 24 : 26, bh: 26 };
  });
  const put = order => {
    const done = [];
    for (const i of order) {
      const m = want[i], R = m.ring;
      let best = null;
      for (let y = 8; y + m.bh <= crop.h - 8; y += 3) for (let x = 8; x + m.bw <= crop.w - 8; x += 3) {
        const b = { x, y, w: m.bw, h: m.bh };
        if (over(b, R, 14)) continue;
        // from the nearest edge of one to the nearest edge of the other, straight if it can be
        const cx = x + m.bw / 2, cy = y + m.bh / 2, inset = Math.min(R.r, 10);
        const ex = Math.min(Math.max(cx, R.x + Math.min(inset, R.w / 2)), R.x + R.w - Math.min(inset, R.w / 2)), ey = Math.min(Math.max(cy, R.y + Math.min(inset, R.h / 2)), R.y + R.h - Math.min(inset, R.h / 2));
        const side = x + m.bw <= R.x ? 'left' : x >= R.x + R.w ? 'right' : y < R.y ? 'top' : 'bottom';
        const at = side === 'left' ? [R.x - 5, ey] : side === 'right' ? [R.x + R.w + 5, ey] : side === 'top' ? [ex, R.y - 5] : [ex, R.y + R.h + 5];
        if (m.side && m.side !== side && !(m.side === 'top' && y + m.bh <= R.y) && !(m.side === 'bottom' && y >= R.y + R.h)) continue;
        const sx = Math.min(Math.max(at[0], x + 13), x + m.bw - 13), sy = cy, dx = at[0] - sx, dy = at[1] - sy, n = Math.hypot(dx, dy) || 1;
        const out = side === 'left' || side === 'right' ? Math.min(13 / Math.max(Math.abs(dy / n), .001), (side === 'left' ? x + m.bw - sx : sx - x) / Math.max(Math.abs(dx / n), .001)) : 13 / Math.max(Math.abs(dy / n), .001);
        const line = [sx + dx / n * (Math.min(out, 60) + 3), sy + dy / n * (Math.min(out, 60) + 3), ...at].map(Math.round);
        const len = Math.hypot(line[2] - line[0], line[3] - line[1]);
        if (len < 14 || len > 260) continue;
        const slant = Math.min(Math.abs(dx), Math.abs(dy)) / n;
        let cost = Math.abs(len - 24) + slant * 40;
        if (best && cost >= best.cost) continue;
        for (const s of soft) if (over(b, s, 2)) cost += 50;
        if (best && cost >= best.cost) continue;
        if (keep.some(k => over(b, k, m.tw ? 13 : 5) || (!inside(k, R) && crosses(line, k, 5)))) continue;
        if (want.some((o, k) => k !== i && (over(b, o.ring, 6) || crosses(line, o.ring, 4)))) continue;
        if (done.some(o => over(b, o.badge, 10) || crosses(line, o.badge, 6) || crosses(o.line, b, 6) || crosses(line, box(o.line), 0) && crosses(o.line, box(line), 0))) continue;
        best = { cost, badge: { ...b, r: 13 }, line };
      }
      if (!best) return { stuck: i };
      done.push({ i, ...best });
    }
    return { done: done.sort((a, b) => a.i - b.i), cost: done.reduce((n, d) => n + d.cost, 0) };
  };
  const inside = (k, R) => k.x >= R.x - 1 && k.y >= R.y - 1 && k.x + k.w <= R.x + R.w + 1 && k.y + k.h <= R.y + R.h + 1;
  const box = l => ({ x: Math.min(l[0], l[2]), y: Math.min(l[1], l[3]), w: Math.abs(l[0] - l[2]), h: Math.abs(l[1] - l[3]) });
  let order = want.map((_, i) => i), stuck;
  for (let n = 0; n < want.length + 1; n++) { // the one without a place goes first next time
    const v = put(order);
    if (v.done) return want.map((m, i) => ({ n: m.n || 0, label: m.label || '', ring: m.ring, badge: v.done[i].badge, line: v.done[i].line }));
    stuck = v.stuck;
    order = [stuck, ...order.filter(i => i !== stuck)];
  }
  die(`${name}: there is no free spot near ${want[stuck].target}${want[stuck].side ? ` on the ${want[stuck].side}` : ''}. Widen the crop, or give the marks other sides`);
}

// ---- one picture ----

async function take(name, cfg, size, tone) {
  const label = `${name} (${size}, ${tone})`, slim = size === 'narrow';
  seed = 7;
  const [w, h] = cfg.size || (size === 'wide' ? [1120, 900] : [372, 820]);
  const cx = await (/^(nas|burrow)$/.test(cfg.from) ? outside : o => browser.newContext(o))({ viewport: { width: w, height: h }, deviceScaleFactor: 2, colorScheme: tone, reducedMotion: 'reduce', timezoneId: process.env.TZ, locale: 'en-US', ignoreHTTPSErrors: cfg.from === 'guest', bypassCSP: !!cfg.css });
  const p = await cx.newPage();
  p.setDefaultTimeout(6000);
  await p.clock.setFixedTime(NOW);
  for (const [at, v] of Object.entries(cfg.answer || {})) await p.route('**' + at + '*', r => r.fulfill({ json: v })); // what a server would say about a device there isn't
  let m;
  try {
    if (cfg.from === 'site') await p.goto(await site() + cfg.open);
    else if (cfg.from === 'guest') await p.goto(await guest(cfg.share) + (cfg.open || ''));
    else if (/^(nas|burrow)$/.test(cfg.from)) await selfHosted(p, cfg);
    else if (cfg.from === 'login') await login(p, cfg.who, cfg.signin, cfg.open);
    else if (cfg.from === 'account') { await account(p); await p.goto(await site() + (cfg.open || '/account')); }
    else {
      const wo = mix(home(world(cfg.scene || 'ready')), cfg.world);
      if (cfg.devices) wo.ds = wo.ds.filter(d => cfg.devices.includes(d.id));
      m = await serve(wo);
      if (cfg.store) await p.addInitScript(v => { for (const [k, x] of Object.entries(v)) localStorage.setItem('burrow.' + k, JSON.stringify(x)); }, cfg.store);
      await p.goto(m.url + (cfg.open || ''));
    }
    for (const s of cfg.do || []) await step(p, s, m);
    const crop = [];
    for (const c of [].concat(cfg.crop || 'body')) { const l = p.locator(c).first(); await l.waitFor(); crop.push(await l.elementHandle()); }
    const marks = [];
    for (const k of cfg.marks || []) {
      const l = p.locator(k.target).first();
      try { await l.waitFor(); } catch { die(`${label}: nothing matches ${k.target}`); }
      marks.push({ el: await l.elementHandle(), text: [k.n, k.label].filter(Boolean).join('  ').replace(/^\d+$/, '') });
    }
    // a dialog stands on the plain page, not on a darkened copy of what was behind it
    const dialog = await crop[0].evaluate(el => !!el.closest('dialog'));
    if (dialog) await p.addStyleTag({ content: '#app, .toast { visibility: hidden } dialog::backdrop { background: var(--page) !important } .dialog { box-shadow: none !important; }' + (slim ? '.dialog { width: calc(100vw - 24px) !important; margin: auto !important; border-radius: var(--r-section) !important; }' : '') });
    await p.mouse.move(1, 1);
    if (cfg.css) await p.addStyleTag({ content: cfg.css });
    await p.evaluate(async focus => { if (!focus) document.activeElement?.blur(); await document.fonts.ready; await Promise.all([...document.images].map(i => i.complete || new Promise(ok => { i.onload = i.onerror = ok; }))); }, !!cfg.focus);
    await p.waitForTimeout(450);
    const v = await p.evaluate(look, { marks, crop, pad: cfg.pad ?? 24 });
    const png = await p.screenshot({ clip: { x: v.crop.x, y: v.crop.y, width: v.crop.w, height: v.crop.h } });
    return { png, w: v.crop.w, h: v.crop.h, marks: place(label, v, cfg.marks || []) };
  } catch (e) {
    const f = path.join(os.tmpdir(), `help-${name}-${size}.png`);
    await p.screenshot({ path: f }).catch(() => {});
    throw new Error(`${label}: ${e.message}\n  what it looked like: ${f}`);
  } finally { await cx.close(); m?.close(); }
}

// A picture from the phone app's own tests (docs in README.md): the test leaves the screen
// and a list of what is on it, and the marks are placed on that.
function phone(name, cfg, tone) {
  const dir = process.env.HELP_ANDROID || path.join(ROOT, 'android/app/build/outputs/roborazzi/netspline'), at = path.join(dir, cfg.screen);
  const png = fs.readFileSync(at + (tone === 'dark' ? '-dark' : '') + '.png'), s = JSON.parse(fs.readFileSync(at + (tone === 'dark' ? '-dark' : '') + '.json')), k = s.scale;
  const nodes = s.nodes.map(n => ({ ...n, x: n.x / k, y: n.y / k, w: n.w / k, h: n.h / k }));
  const [x, y, w, h] = cfg.area || [0, 0, png.readUInt32BE(16) / k, png.readUInt32BE(20) / k];
  const near = nodes.filter(n => n.w > 0 && n.w * n.h < w * h * .6); // not what fills the whole window
  const find = t => { const [how, v] = [t.slice(0, t.indexOf('=')), t.slice(t.indexOf('=') + 1)]; const is = same => nodes.find(n => (how === 'text' ? (same ? n.text === v : n.text.startsWith(v)) : how === 'desc' ? n.desc === v : how === 'button' ? n.click && (n.text === v || n.desc === v) : die(`${name}: a phone\u2019s target is text=, desc= or button=, not ${t}`))); return is(true) || is(false) || die(`${name}: nothing matches ${t}`); };
  return { png, cut: [x * k, y * k, w * k, h * k], w, h, marks: place(name, { crop: { x, y, w, h }, keep: near.filter(n => n.text || n.desc || n.click).flatMap(n => (n.lines?.length ? n.lines.map(l => { const [x, y, w, h] = l.map(v => v / k); return { x, y, w, h }; }) : [n])), soft: [], marks: (cfg.marks || []).map(m => ({ ...find(m.target), r: 12, seen: true, tw: m.label ? m.label.length * 8.2 + (m.n ? 14 : 0) : 0 })) }, cfg.marks || []) };
}

const enc = await browser.newPage();
async function webp({ png, cut }) { // the smaller of lossless and very good
  const b64 = await enc.evaluate(async ([s, cut]) => {
    const i = new Image(); i.src = 'data:image/png;base64,' + s; await i.decode();
    const [x, y, w, h] = cut || [0, 0, i.width, i.height], c = document.createElement('canvas'); c.width = w; c.height = h; c.getContext('2d').drawImage(i, -x, -y);
    const get = q => new Promise(ok => c.toBlob(ok, 'image/webp', q)), [a, b] = [await get(1), await get(.8)], best = a.size < b.size * 1.15 ? a : b;
    return new Promise(ok => { const r = new FileReader(); r.onload = () => ok(r.result.split(',')[1]); r.readAsDataURL(best); });
  }, [png.toString('base64'), cut]);
  return Buffer.from(b64, 'base64');
}

let bad = 0, bytes = 0;
for (const name of todo) {
  try {
    const { narrow, ...cfg } = JSON.parse(fs.readFileSync(path.join(HERE, 'shots', name + '.json')));
    const out = { name, recipe: recipeOf(name) }, files = [];
    for (const [size, c] of cfg.from === 'android' || narrow === false ? [['wide', cfg]] : [['wide', cfg], ['narrow', { ...cfg, size: undefined, ...narrow }]]) {
      for (const tone of ['light', 'dark']) {
        if (CHECK && tone === 'dark') continue;
        const v = cfg.from === 'android' ? phone(name, c, tone) : await take(name, c, size, tone);
        if (out[size] && v.marks.some((m, i) => ['x', 'y', 'w', 'h'].some(k => Math.abs(m.ring[k] - out[size].marks[i].ring[k]) > 2))) die(`${name} (${size}): things are in other places in dark than in light, so the marks would point at the wrong ones`);
        out[size] ||= { w: Math.round(v.w), h: Math.round(v.h), marks: v.marks };
        if (!CHECK) files.push([`${name}-${size}-${tone}.webp`, await webp(v)]);
      }
    }
    if (!CHECK) for (const f of ['wide', 'narrow'].filter(z => !out[z]).flatMap(z => [`${name}-${z}-light.webp`, `${name}-${z}-dark.webp`])) fs.rmSync(path.join(HERE, 'img', f), { force: true }); // a size it no longer has
    for (const [f, b] of files) { fs.writeFileSync(path.join(HERE, 'img', f), b); bytes += b.length; }
    if (!CHECK) fs.writeFileSync(path.join(HERE, 'img', name + '.json'), JSON.stringify(out, null, 1) + '\n');
    console.log(`ok   ${name}${files.length ? `  ${files.map(f => (f[1].length / 1024).toFixed(0)).join(' + ')} KB` : ''}`);
  } catch (e) { bad++; console.log(`FAIL ${e.message}`); }
}
// a recipe that is gone takes its pictures along
if (!CHECK) for (const f of fs.readdirSync(path.join(HERE, 'img'))) if (!list.some(n => f === n + '.json' || new RegExp(`^${n}-(wide|narrow)-(light|dark)\\.webp$`).test(f))) { fs.rmSync(path.join(HERE, 'img', f)); console.log(`gone ${f}`); }
await browser.close();
fs.rmSync(TMP, { recursive: true, force: true });
if (bytes) console.log(`${(bytes / 1024).toFixed(0)} KB written`);
process.exit(bad ? 1 : 0);
