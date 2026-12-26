// A stand-in for Burrow, for working on the web UI without one. Not part of the program:
// names that start with "_" are left out of the built binary.
//
//   node _mock.mjs [port] [scene]     MOCK_WEB=<folder> serves another copy of web/
//
// Scenes: off (a Burrow as it always was), on (also the Connect server), alone (on, with
// no other device yet), failed (on was asked for, but Connect didn't start).
// Answers have the shapes of api.go, users.go, shares.go and appapi.go; _API.md has the ones
// that don't exist in Go yet.
import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { png } from '../app/test/_mock.mjs';

const WEB = process.env.MOCK_WEB || path.dirname(path.dirname(fileURLToPath(import.meta.url)));
const now = () => Math.floor(Date.now() / 1000);
const TYPE = { html: 'text/html; charset=utf-8', js: 'text/javascript', css: 'text/css', svg: 'image/svg+xml', woff2: 'font/woff2' };
const KIND = { jpg: 'image', png: 'image', mp4: 'video', mp3: 'audio', pdf: 'doc', docx: 'doc', xlsx: 'doc', txt: 'doc', md: 'doc', zip: 'archive', js: 'code', stl: '3d', psd: 'image' };
const CSP = "default-src 'self'; img-src 'self' data: blob:; media-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; frame-src 'self'; object-src 'none'; base-uri 'none'";
const parent = p => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '');
const base = p => p.slice(p.lastIndexOf('/') + 1);
const QR = 'data:image/png;base64,' + png(120, 120, 3).toString('base64');

// A tree is a map of path to size; folders end in "/".
function tree(def) {
  const files = new Map();
  let i = 0;
  for (const [p, size] of Object.entries(def)) {
    const dir = p.endsWith('/'), at = dir ? p.slice(0, -1) : p;
    const parts = at.split('/');
    parts.slice(0, -1).forEach((_, n) => { const d = parts.slice(0, n + 1).join('/'); if (!files.has(d)) files.set(d, { dir: true, size: 0, mtime: now() - 86400 * (3 + ++i) }); });
    files.set(at, { dir, size, mtime: now() - 3600 * (5 + 7 * ++i) });
  }
  return { files, trash: [], uploads: new Map(), jobs: new Map() };
}
const entry = (p, f) => { const ext = f.dir || !base(p).includes('.') ? '' : base(p).split('.').pop().toLowerCase(); return { path: p, name: base(p), dir: f.dir, size: f.size, mtime: f.mtime, kind: f.dir ? 'folder' : KIND[ext] || '', ext, ...(f.shared && { shared: f.shared }), ...(f.fav && { fav: true }), ...(f.remote && { remote: f.remote }) }; };

const NAS = () => tree({
  'BACKUPS/': 0, 'DOCUMENTS/Taxes/2025 return.pdf': 482113, 'DOCUMENTS/Taxes/Receipts/': 0, 'DOCUMENTS/House/Mortgage statement.pdf': 188200, 'DOCUMENTS/House/Kitchen quote.xlsx': 24110, 'DOCUMENTS/Notes.txt': 1204, 'DOCUMENTS/Travel insurance.docx': 88012,
  'MEDIA/Movies/Family 2019.mp4': 2814749767, 'MEDIA/Music/Road trip.mp3': 8123456, 'PHOTOS/2026 Norway/fjord.jpg': 4812400, 'PHOTOS/2026 Norway/ferry.jpg': 3911200, 'PHOTOS/2026 Norway/cabin.jpg': 5120400, 'PHOTOS/Kids/first day.jpg': 2201000,
  'PRINTS/bracket v3.stl': 912000, 'PRINTS/gridfinity bin.stl': 412000, 'PROJECTS/burrow/README.md': 5120, 'PROJECTS/garden plan.pdf': 2100500, 'Studio NAS/': 0,
});
const PC = () => tree({
  'Desktop/Norway itinerary.docx': 64120, 'Desktop/screenshot.png': 310221, 'Documents/Invoices/Norway ferry 118.pdf': 80221, 'Documents/Invoices/Invoice 119.pdf': 81090, 'Documents/Budget.xlsx': 41200, 'Pictures/Norway raw/DSC_0041.jpg': 14812400, 'Pictures/Norway raw/DSC_0042.jpg': 15812400, 'Projects/site/index.js': 9120,
});
const MAC = () => tree({ 'Documents/Letter.docx': 20120, 'Movies/norway cut.mp4': 911222333, 'Work/': 0 });

export function world(scene = 'off') {
  const T = now(), on = scene === 'on' || scene === 'alone';
  const nas = NAS();
  nas.files.get('Studio NAS').remote = 'smb';
  nas.files.get('DOCUMENTS/Taxes').fav = true;
  nas.files.get('PHOTOS/2026 Norway').shared = 1;
  nas.trash.push({ id: 't1', path: 'DOCUMENTS/Old lease.pdf', name: 'Old lease.pdf', dir: false, size: 210400, deleted: T - 86400 * 2, user: 'jared' });
  const pc = PC();
  pc.trash.push({ id: 'p1', path: 'Desktop/draft.docx', name: 'draft.docx', dir: false, size: 20400, deleted: T - 7200 });
  const share = (id, o) => ({ id, path: '', dir: false, mode: 'link', label: '', note: '', created: T - 86400 * 9, expires: T + 86400 * 5, has_password: false, max_downloads: 0, downloads: 3, revoked: false, last_access: T - 5400, allow_upload: false, quick: false, state: 'active', url: 'https://burrow.example.com/s/' + id, owner_id: 1, owner: 'jared', ...o });
  const dev = (id, name, kind, o) => ({ id, name, kind, manager: kind !== 'nas', this: false, online: true, link: 'ready', last_seen: T - 20, folders: 0, ...o });
  return {
    scene, on, setup: true, signed: true, user: 'jared', admin: true, password: 'correct horse battery', twofa: null, two_factor: true, recovery_left: 8,
    connect: on ? { name: 'Netspline', url: 'https://netspline.example.com', home: 'https://192.168.5.10:47823', downloads: [
      { platform: 'windows', version: '1.4.0', url: 'https://downloads.example.com/Netspline-setup.exe', size: '24 MB', sha256: 'ab12' }, { platform: 'mac', version: '1.4.0', url: 'https://downloads.example.com/Netspline.dmg', size: '31 MB', sha256: 'cd34' },
      { platform: 'linux', version: '', url: '', size: '', sha256: '' }, { platform: 'android', version: '1.4.0', url: 'https://downloads.example.com/netspline.apk', size: '18 MB', sha256: 'ef56' }] }
      : scene === 'failed' ? { url: 'https://netspline.example.com', error: 'BURROW_PUBLIC_ADDR is off, so there is no port to serve it on.' } : null,
    trees: { '': nas, pc, mac: MAC() },
    devices: !on ? [] : [dev('nas', 'NAS', 'nas', { this: true, manager: true, link: 'this', folders: 7 })].concat(scene === 'alone' ? [] : [
      dev('pc', 'Office PC', 'windows', { link: 'home', folders: 4 }), dev('mac', 'MacBook Air', 'mac', { link: 'relay', folders: 3 }),
      dev('den', 'Den PC', 'windows', { online: false, link: 'offline', last_seen: T - 86400 * 3, folders: 2 }), dev('px', 'Pixel 9', 'android')]),
    with: !on ? null : { here: true, note: '', code_for: '', need: '', started: [], linked: [{ id: 'google', name: 'Google', email: 'jared@example.com', created: T, used: T, trusted: false, on: true }], providers: [
      { id: 'google', name: 'Google', on: true, from: 'settings', redirect: 'https://netspline.example.com/signin/google/callback', client_id: '1234.apps.googleusercontent.com', has_secret: true },
      { id: 'apple', name: 'Apple', on: false, from: '', redirect: 'https://netspline.example.com/signin/apple/callback', client_id: '', has_secret: false }] },
    joins: [], copies: [], copyStep: 0.34, stale: false, streams: new Set(), log: [], opened: [], slow: {},
    shares: [share('k3Jx9QpLm2', { path: 'PHOTOS/2026 Norway', label: 'Norway photos', dir: true }), share('taxes-2025', { path: 'DOCUMENTS/Taxes/2025 return.pdf', label: 'Tax return for Dana', has_password: true, max_downloads: 5, downloads: 1, expires: T + 7200 }),
      share('c8Wq1', { mode: 'collection', label: 'Trip box', path: 'Trip box', dir: true, items: 1, allow_upload: true, expires: 0, downloads: 0 }), share('d0Pz7', { mode: 'drop', label: 'Photos from Mom', path: 'Photos from Mom', dir: true, expires: 0, downloads: 0 }), share('old44', { path: 'DOCUMENTS/Notes.txt', label: 'Notes', state: 'revoked', revoked: true })],
    users: [{ id: 1, username: 'jared', admin: true, disabled: false, created: T - 86400 * 400, two_factor: true, grants: [] }, { id: 2, username: 'anna', admin: false, disabled: false, created: T - 86400 * 90, two_factor: false, grants: [{ path: 'PHOTOS', read: true, write: false, share: true }] }],
    tokens: [{ id: 1, name: 'Claude Code', created: T - 86400 * 30, last_used: T - 3600, last_ip: '192.168.5.40', expires: 0, scope: { tools: { search_files: 'ask', read_text_file: 'ask' }, folders: ['DOCUMENTS'], api: false } }],
    phones: [{ id: 'ph1', user_id: 1, user: 'jared', name: 'Jared’s Pixel', platform: 'android', model: 'Pixel 9', app_version: '2.1', created: T - 86400 * 60, last_seen: T - 900, last_ip: '192.168.5.61', last_via: 'lan' }],
    remotes: [{ id: 1, name: 'Studio NAS', config: { kind: 'smb', host: '192.168.5.30', share: 'studio', user: 'jared' } }],
    settings: { public_url: 'https://burrow.example.com', lan_url: '', default_expiry_hours: 168, max_upload_mb: 20480, excludes: '.DS_Store\n@eaDir', admin_cidrs: '', public_ui: false, public_mcp: false, public_addr: ':47824', tether: false, data_dir: '/data', drop_dir: '/drop', scan_hours: 6 },
  };
}
const TOOLS = [['search_files', 'read', 'Search files. By name.'], ['read_text_file', 'read', 'Read a text file.'], ['create_share_link', 'share', 'Make a link.'], ['move_item', 'edit', 'Move or rename.'], ['rescan', 'admin', 'Scan again.']].map(([name, group, description]) => ({ name, group, description }));

export function serve(w, port = 0) {
  const poke = () => { for (const r of w.streams) r.write('event: state\ndata: {}\n\n'); };
  const srv = http.createServer(async (req, res) => {
    const u = new URL(req.url, 'http://x'), q = u.searchParams;
    const chunks = [];
    for await (const c of req) chunks.push(c);
    const raw = Buffer.concat(chunks);
    let body = {};
    try { body = JSON.parse(raw); } catch { /* not JSON */ }
    const send = (code, v) => { if (res.headersSent) return; res.writeHead(code, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' }); res.end(JSON.stringify(v)); };
    const ok = () => send(200, { ok: true }), no = (code, error, more) => send(code, { error, ...more });
    const file = (name, type, extra) => { try { const b = fs.readFileSync(path.join(WEB, name)); res.writeHead(200, { 'Content-Type': type, 'Cache-Control': 'no-cache', ...extra }); res.end(b); } catch { res.writeHead(404); res.end('404 page not found'); } };
    let p = u.pathname;
    if (p === '/' && u.searchParams.has('connect')) return file('aiconsent.html', 'text/html; charset=utf-8', { 'Content-Security-Policy': "default-src 'none'; connect-src 'self'; img-src 'self' data:; font-src 'self'; style-src 'self' 'nonce-NONCE'; script-src 'nonce-NONCE'; form-action 'none'; frame-ancestors 'none'; base-uri 'none'" });
    if (p.startsWith('/app/')) return file(p.slice(1), TYPE[p.split('.').pop()] || 'application/octet-stream');
    if (p === '/back') { res.writeHead(200, { 'Content-Type': 'text/plain' }); return res.end('back at the program'); }
    if (p === '/') return file('index.html', TYPE.html, { 'Content-Security-Policy': CSP });
    if (p === '/favicon.svg') return file('favicon.svg', TYPE.svg);
    if (p === '/assets/page.css') { res.writeHead(200, { 'Content-Type': TYPE.css }); return res.end(Buffer.concat(['app/tokens.css', '../internal/look/page.css'].map(f => fs.readFileSync(path.join(WEB, f))))); }
    if (p.endsWith('.woff2') && base(p).startsWith('nunito')) return file('app/' + base(p), 'font/woff2');
    if (p.startsWith('/assets/')) return file(base(p), TYPE[p.split('.').pop()] || 'application/octet-stream');
    if (p === '/signin' || p === '/device') { res.writeHead(200, { 'Content-Type': TYPE.html }); return res.end(`<title>consent</title><p id="consent">${u.search.replace(/[<>&]/g, '')}</p>`); }
    if (!p.startsWith('/api/')) { res.writeHead(404); return res.end(); }
    w.log.push(req.method + ' ' + req.url);
    if (req.method !== 'GET' && req.headers['x-burrow'] !== '1') return no(403, 'missing X-Burrow header');
    const m = req.method, is = (method, re) => m === method && p.match(re);

    if (p === '/api/state') {
      const c = w.connect && (w.connect.error ? (w.signed && w.admin ? w.connect : null) : w.signed ? { ...w.connect, home: w.admin ? w.connect.home : undefined } : { name: w.connect.name, url: w.connect.url });
      if (c && w.with && c.name) c.signin = { providers: w.with.providers.filter(x => x.on).map(({ id, name }) => ({ id, name })), ...(w.with.note && { note: w.with.note }), ...(w.with.code_for && { code_for: w.with.code_for }) };
      return send(200, { setup_done: w.setup, signed_in: w.signed && w.setup, version: '1.5.0', ...(w.setup ? {} : { needs_key: false }), ...(w.signed && w.setup ? { user: w.user, admin: w.admin, public_url: w.settings.public_url } : {}), ...(c ? { connect: c } : {}) });
    }
    if (p === '/api/roots/available') return send(200, [{ name: 'DOCUMENTS', enabled: false }, { name: 'PHOTOS', enabled: false }]);
    if (p === '/api/setup') { w.setup = w.signed = true; return ok(); }
    if (p === '/api/login') {
      if (body.password !== w.password) return no(401, 'wrong username or password');
      if (w.twofa && !body.code) return no(401, 'enter the code from your authenticator app', { need_code: true });
      if (w.twofa && body.code !== w.twofa) return no(401, 'that code is wrong or was already used');
      w.signed = true; w.stale = false; w.user = body.user; return ok();
    }
    // ---- Google and Apple (signinwith.go) ----
    const G = w.with;
    if (G && p === '/api/signin/start') { G.started.push(body); return send(200, { url: '/device?for=' + body.for + '&provider=' + body.provider }); }
    if (G && p === '/api/signin/invited') return body.invite === 'good' ? send(200, { username: 'anna' }) : no(410, 'This invitation was used already or has expired. Ask whoever runs this server for a new one.');
    if (G && p === '/api/signin/code') { if (body.code !== '123456') return no(401, 'that code is wrong or was already used'); w.signed = true; G.code_for = ''; return send(200, { next: '/' }); }
    if (p === '/api/logout') { w.signed = false; return ok(); }
    if (!w.signed) return no(401, 'sign in required');

    if (G && w.stale && G.need && m !== 'GET' && (/^\/api\/signin\/(linked|providers)/.test(p) || p === '/api/app/invites')) return no(403, 'Sign in with Google again to go on. You signed in a while ago.', { code: 'password', need: G.need });
    if (G && p === '/api/signin/providers') return send(200, G.providers);
    if (G && p.startsWith('/api/signin/providers/')) { const v = G.providers.find(x => x.id === base(p)); Object.assign(v, m === 'DELETE' ? { on: false, from: '', client_id: '', has_secret: false } : { on: true, from: 'settings', client_id: body.client_id, has_secret: true }); return send(200, G.providers); }
    if (G && p.startsWith('/api/signin')) {
      if (m === 'DELETE') G.linked = G.linked.filter(l => l.id !== base(p));
      if (m === 'PATCH') { if (body.trusted && body.code !== '123456') return no(401, 'that code is wrong or was already used'); G.linked.find(l => l.id === base(p)).trusted = body.trusted; }
      return send(200, { providers: G.providers.filter(x => x.on).map(({ id, name }) => ({ id, name })), linked: G.linked, password: !G.need, two_factor: w.two_factor, here: G.here, url: w.connect.url, note: G.note });
    }
    if (G && p === '/api/users' && m === 'POST' && body.invite) return send(200, { id: 9, username: body.username, invitation: { url: 'https://netspline.example.com/#invite=good', expires: now() + 7 * 86400 } });

    // ---- section 5: the account's devices ----
    const lasts = (/^\/api\/users/.test(p) || /^\/api\/tokens(\/\d+)?$/.test(p) || p === '/api/devices/pair') && (m === 'POST' || m === 'PATCH') || p === '/api/settings' && m === 'PUT' && (body.public_ui || body.public_mcp);
    if (w.on && w.stale && lasts) return no(403, 'Enter your password to go on. You signed in a while ago.', { code: 'password' });
    if (p.startsWith('/api/app/') || p.startsWith('/api/peer/')) {
      if (!w.on) return no(404, 'not found');
      const again = () => { if (!w.stale) return false; if (!body.password) no(403, 'Type your password again', { code: 'password' }); else if (body.password !== w.password) no(403, 'That password is wrong', { code: 'password' }); else { w.stale = false; return false; } return true; };
      let x;
      if (p === '/api/app/state') { const user = w.user, devices = w.devices; if (w.slowState) await new Promise(r => setTimeout(r, w.slowState)); if (user !== w.user) return send(200, { devices, joins: [], alerts: [] }); }
      if (p === '/api/app/state') return w.broken ? no(503, w.broken) : send(200, { version: '1.5.0', platform: 'nas', online: true, phase: 'ready', alert: w.alert || '', alert_about: w.alert ? 'list' : '', alerts: w.alert ? [{ about: 'list', text: w.alert }] : [], leaving: false, server: {}, device: { name: w.devices[0].name, kind: 'nas', id: 'nas' }, approve: { code: '', opened: false, error: '', ask: false, waiting: false },
        account: { email: w.user, provider: 'password', plan: '', relay: {}, recovery_saved: false, recovery_exists: false, manager: true, last_manager: false, new_code: '', url: '' }, devices: w.devices, joins: w.joins, shell: false, saves: [], drive: { available: false, on: false, path: '', error: '', pending: 0, failed: 0 } });
      if (p === '/api/app/events') { res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-store' }); res.write('event: state\ndata: {}\n\n'); w.streams.add(res); req.on('close', () => w.streams.delete(res)); res.on('close', () => w.streams.delete(res)); return; }
      if ((x = is('POST', /^\/api\/app\/joins\/([^/]+)\/open$/))) { w.opened.push(x[1]); return ok(); }
      if ((x = is('POST', /^\/api\/app\/joins\/([^/]+)\/approve$/))) {
        const j = w.joins.find(y => y.id === x[1]);
        if (!j) return no(404, 'That device stopped asking');
        if (again()) return;
        if (body.code !== j.digits) return no(400, 'Those aren’t the digits the new device shows');
        w.joins = w.joins.filter(y => y !== j); w.devices.push({ id: j.id, name: j.name, kind: j.kind, manager: true, this: false, online: true, link: 'ready', last_seen: now(), folders: 3 }); w.trees[j.id] = MAC(); poke(); if (w.lateAnswer) await new Promise(r => setTimeout(r, w.lateAnswer)); return ok(); // the news can come before the answer
      }
      if ((x = is('DELETE', /^\/api\/app\/joins\/([^/]+)$/))) { w.joins = w.joins.filter(y => y.id !== x[1]); ok(); poke(); return; }
      if (is('POST', /^\/api\/app\/confirm$/)) { if (again()) return; return ok(); }
      if (is('POST', /^\/api\/app\/invites$/)) { if (again()) return; return send(200, { code: 'BJ-7KQ4-M2XW-9TRC-HV5P-3NDE@a81f20c4#netspline.example.com', expires: now() + 3600 * (body.hours || 1), qr: QR }); }
      if ((x = is('DELETE', /^\/api\/app\/devices\/([^/]+)$/))) { if (x[1] === 'nas') return no(403, 'This NAS runs the account, so it stays on it.'); w.devices = w.devices.filter(d => d.id !== x[1]); ok(); poke(); return; }
      if (is('PATCH', /^\/api\/app\/device$/)) { if (!w.admin) return no(403, 'admins only'); w.devices[0].name = body.name; ok(); poke(); return; }
      if (p === '/api/app/copy' && m === 'POST') {
        const side = o => ({ d: w.devices.find(y => y.id === (o.device || 'nas')), t: w.trees[o.device], path: o.path }), a = side(body.from), b = side(body.to);
        if (!a.d || !b.d) return no(404, 'That device isn’t on this account.');
        if (!a.d.online || !b.d.online) return no(503, 'That device is asleep, off or not connected.');
        if (!a.t.files.has(a.path)) return no(404, 'That file or folder isn’t there any more, or you can’t open it.');
        const both = b.t.files.get(b.path)?.dir && a.t.files.get(a.path).dir;
        if (b.t.files.has(b.path) && !(both && body.more)) return send(409, { error: 'Something with that name is already there.', ...(both && { folder: true }) });
        const all = [...a.t.files].filter(([k]) => k === a.path || k.startsWith(a.path + '/')), files = all.filter(([, v]) => !v.dir);
        w.copies.push({ id: 'c' + (w.copies.length + 1), from: a.path, to: b.path, move: false, state: 'copying', total: files.reduce((n, [, v]) => n + v.size, 0), done: 0, files: files.length, files_done: 0, started: now(), ...(body.from.device && { from_device: body.from.device }), ...(body.to.device && { to_device: body.to.device }),
          put: () => { for (const [k, v] of all) b.t.files.set(b.path + k.slice(a.path.length), { ...v, shared: 0, fav: false }); } });
        send(200, { id: w.copies.at(-1).id }); poke(); return;
      }
      if (p === '/api/app/copy') {
        for (const j of w.copies) {
          if (j.ended) continue;
          const gone = [j.from_device, j.to_device].find(id => id && !w.devices.find(d => d.id === id).online);
          j.state = gone ? 'waiting' : 'copying'; j.away = gone;
          if (gone) continue;
          j.done = Math.min(j.total, j.done + Math.round(j.total * w.copyStep)); j.files_done = Math.floor(j.files * j.done / j.total);
          if (j.done === j.total) { j.state = 'done'; j.ended = now(); if (w.leftOut) Object.assign(j, { problems: w.leftOut, skipped: w.leftOut.length, files_done: j.files - w.leftOut.length }); j.put(); }
        }
        return send(200, [...w.copies].reverse());
      }
      if ((x = is('DELETE', /^\/api\/app\/copy\/([^/]+)$/))) { const j = w.copies.find(y => y.id === x[1]); if (!j) return no(404, 'That copy isn’t there any more.'); if (j.ended) w.copies = w.copies.filter(y => y !== j); else { j.state = 'canceled'; j.ended = now(); } return ok(); }
      if ((x = p.match(/^\/api\/peer\/([^/]+)(\/api\/.*)$/))) {
        const d = w.devices.find(y => y.id === x[1]);
        if (!d) return no(404, 'That device isn’t on your account any more');
        if (!/^\/api\/(ls|search|info|raw|thumb|zip|uploads|fs|trash|jobs|ai-change)(\/|$)/.test(x[2])) return no(404, 'not found');
        if (!d.online) return no(503, 'That device is off or out of reach');
        if (w.slow[d.id]) await new Promise(r => setTimeout(r, w.slow[d.id]));
        return files(w.trees[d.this ? '' : d.id], x[2], true);
      }
      return no(404, 'not found');
    }
    return files(w.trees[''], p, false);

    // files answers for this server and, one level down, for another device: the same handlers.
    function files(t, p, far) {
      const at = q.get('path') || '', f = t.files.get(at);
      const add = (path, size, dir) => { t.files.set(path, { dir, size, mtime: now() }); return entry(path, t.files.get(path)); };
      const under = path => [...t.files.keys()].filter(k => k === path || k.startsWith(path + '/'));
      if (p === '/api/ls') {
        if (at && !f) return no(404, 'can\'t open this folder');
        const es = [...t.files].filter(([k]) => parent(k) === at && k !== at && (k !== '' )).map(([k, v]) => entry(k, v)).sort((a, b) => b.dir - a.dir || a.name.localeCompare(b.name));
        return send(200, { path: at, entries: es, can_share: !!at, can_write: !!at });
      }
      if (p === '/api/search') {
        const words = (q.get('q') || '').toLowerCase().split(/\s+/).filter(Boolean), kind = q.get('kind'), root = q.get('root');
        const es = [...t.files].map(([k, v]) => entry(k, v)).filter(e => words.every(x => e.path.toLowerCase().includes(x)) && (!kind || e.kind === kind) && (!root || e.path.startsWith(root)));
        return send(200, { entries: es, total: es.length, took_ms: 2.4 });
      }
      if (p === '/api/info') {
        if (!f) return no(404, 'not found');
        const e = entry(at, f), kids = under(at).filter(k => !t.files.get(k).dir);
        return send(200, { entry: e, shares: far ? [] : w.shares.filter(s => s.path === at), can_read: true, can_share: true, can_change: at.includes('/'), preview: { image: 'image', video: 'video', audio: 'audio' }[e.kind] || (e.ext === 'txt' || e.ext === 'md' ? 'text' : ''), ...(e.dir ? { items: kids.length, total_size: kids.reduce((n, k) => n + t.files.get(k).size, 0) } : {}) });
      }
      if (p === '/api/raw' || p === '/api/thumb' || p === '/api/zip') { const img = KIND[at.split('.').pop()] === 'image'; res.writeHead(f ? 200 : 404, { 'Content-Type': img ? 'image/png' : 'text/plain; charset=utf-8', ...(far ? { 'Content-Security-Policy': "sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'" } : {}) }); return res.end(img ? png(p === '/api/thumb' ? 64 : 640, p === '/api/thumb' ? 64 : 420, at.length) : 'Call the plumber.\nBook the ferry.\n'); }
      if (p === '/api/fs/mkdir') { if (t.files.has(body.path) && !body.parents) return no(409, 'that name is taken'); return send(200, add(body.path, 0, true)); }
      if (p === '/api/fs/move') {
        if (t.files.has(body.to)) return no(409, 'that name is taken');
        for (const k of under(body.from)) { t.files.set(body.to + k.slice(body.from.length), t.files.get(k)); t.files.delete(k); }
        return send(200, { path: body.to });
      }
      if (p === '/api/fs/delete') return send(200, body.paths.map(x => { const v = t.files.get(x); under(x).forEach(k => t.files.delete(k)); const id = 'x' + t.trash.length; t.trash.unshift({ id, path: x, name: base(x), dir: v.dir, size: v.size, deleted: now(), user: w.user }); return { path: x, ok: true, trash_id: id }; }));
      if (p === '/api/trash') return send(200, t.trash);
      let x;
      if ((x = is2('POST', /^\/api\/trash\/([^/]+)\/restore$/))) { const i = t.trash.find(y => y.id === x[1]); t.trash = t.trash.filter(y => y !== i); return send(200, add(i.path, i.size, i.dir)); }
      if ((x = is2('DELETE', /^\/api\/trash\/([^/]+)$/))) { t.trash = t.trash.filter(y => y.id !== x[1]); return ok(); }
      if (p === '/api/uploads') { const id = 'u' + (t.uploads.size + 1); t.uploads.set(id, { ...body, offset: 0 }); return send(200, { id, offset: 0 }); }
      if ((x = is2('PUT', /^\/api\/uploads\/([^/]+)$/))) { const up = t.uploads.get(x[1]); up.offset += raw.length; return send(200, { offset: up.offset }); }
      if ((x = is2('GET', /^\/api\/uploads\/([^/]+)$/))) return send(200, t.uploads.get(x[1]));
      if ((x = is2('POST', /^\/api\/uploads\/([^/]+)\/finish$/))) { const up = t.uploads.get(x[1]); return send(200, add(up.dir + '/' + up.name, up.size, false)); }
      if (far) return no(404, 'not found');
      return rest(p);
      function is2(method, re) { return m === method && p.match(re); }
    }

    function rest(p) {
      const T = now(), st = w.settings, live = { scanning: false, phase: '', scanned_dirs: 0, last_start: T - 1260, last_end: T - 1200, last_duration_ms: 8421, files: 184220, dirs: 12044, bytes: 9.4e12, watching: true, watches: 12044 };
      const mine = { user: w.user, admin: w.admin, two_factor: w.two_factor, recovery_left: w.recovery_left, public_url: st.public_url, default_expiry_hours: st.default_expiry_hours, max_upload_mb: st.max_upload_mb, roots: [], excludes: '', admin_cidrs: '', public_ui: false, public_mcp: false, public_addr: '', tether: false, data_dir: '', drop_dir: '', lan_url: '', scan_hours: 0 };
      let x;
      if (p === '/api/favorites') { if (m === 'GET') return send(200, [...w.trees[''].files].filter(([, v]) => v.fav).map(([k, v]) => entry(k, v))); const f = w.trees[''].files.get(body.path || q.get('path')); f.fav = m === 'POST'; return ok(); }
      if (p === '/api/status') return send(200, w.admin ? live : { scanning: false, scanned_dirs: 0, last_end: live.last_end });
      if (p === '/api/stats') return send(200, { by_kind: [{ name: 'video', files: 812, bytes: 6.1e12 }, { name: 'image', files: 90211, bytes: 2.2e12 }, { name: 'doc', files: 8123, bytes: 4e10 }], by_root: [{ name: 'MEDIA', files: 2031, bytes: 6.3e12 }, { name: 'PHOTOS', files: 90400, bytes: 2.3e12 }, { name: 'DOCUMENTS', files: 9012, bytes: 5e10 }], changes_7d: [4, 19, 0, 33, 12, 8, 21], active_shares: 4, status: live });
      if (p === '/api/rescan') return ok();
      if (p === '/api/changes') return send(200, [{ id: 3, ts: T - 600, kind: 'added', path: 'PHOTOS/2026 Norway/cabin.jpg', dir: false, size: 5120400 }, { id: 2, ts: T - 5000, kind: 'modified', path: 'DOCUMENTS/Notes.txt', dir: false, size: 1204 }, { id: 1, ts: T - 90000, kind: 'deleted', path: 'DOCUMENTS/Old lease.pdf', dir: false, size: 0 }].filter(c => !q.get('kind') || c.kind === q.get('kind')));
      if (p === '/api/events' || /\/events$/.test(p)) return send(200, [{ ts: T - 5400, kind: 'view', ip: '203.0.113.9', ua: 'Firefox', detail: '', share: 'k3Jx9QpLm2' }, { ts: T - 5300, kind: 'download', ip: '203.0.113.9', ua: 'Firefox', detail: 'fjord.jpg', share: 'k3Jx9QpLm2' }]);
      if (p === '/api/settings') { if (m === 'PUT') { Object.assign(st, body); if (body.lan_url && w.connect) w.connect.home = body.lan_url; } return send(200, w.admin ? { ...mine, ...st, roots: ['BACKUPS', 'DOCUMENTS', 'MEDIA', 'PHOTOS', 'PRINTS', 'PROJECTS'].map(name => ({ name, enabled: true })) } : mine); }
      if (p === '/api/password') { if (body.current !== w.password) return no(401, 'current password is wrong'); w.password = body.new; return ok(); }
      if (p === '/api/tether') return send(200, { available: true, on: st.tether, running: false, online: false, devices: 0 });
      if (p === '/api/2fa/start') return send(200, { secret: 'JBSWY3DPEHPK3PXP', uri: '', qr: QR });
      if (p === '/api/2fa/enable') { w.two_factor = true; return send(200, { recovery_codes: ['aaaa-bbbb', 'cccc-dddd'] }); }
      if (p === '/api/2fa/disable') { w.two_factor = false; return ok(); }
      if (p === '/api/tokens/tools') return send(200, TOOLS);
      if (p.startsWith('/api/ai/asks/')) {
        if (!w.ask) return no(410, 'This request is over. Start again in the program that asked.');
        if (m === 'GET') return send(200, { server_name: w.ask.server === 'files' ? 'Netspline' : 'Netspline drop-off', user: w.user, before: [], waits: false, share_on: true, files: w.ask.server === 'files', dropoff: true, max_hours: 24, space: 20 * 2 ** 30, ...w.ask });
        if (body.allow && w.stale) return no(403, 'Enter your password to go on. You signed in a while ago.', { code: 'password' });
        w.answered = body;
        return send(200, { redirect: '/back?' + (body.allow ? 'code=x' : 'error=access_denied') });
      }
      if (p === '/api/tokens') { if (m === 'GET') return send(200, w.tokens); if (body.scope.none_here && (body.scope.folders.length || !Object.keys(body.scope.devices || {}).length)) return no(400, 'choose at least one folder'); const t = { id: w.tokens.length + 1, name: body.name, created: T, last_used: 0, last_ip: '', expires: 0, scope: body.scope }; w.tokens.unshift(t); return send(200, { token: 'brw_0Y3kq8Zr5vJt', name: t.name, mcp_url: st.public_url + '/mcp', scope: t.scope, expires: 0 }); }
      if ((x = p.match(/^\/api\/tokens\/(\d+)$/))) { const t = w.tokens.find(y => y.id === +x[1]); if (m === 'DELETE') w.tokens = w.tokens.filter(y => y !== t); else Object.assign(t, body); return ok(); }
      if (p === '/api/users') { if (m === 'GET') return send(200, w.users); const n = { id: w.users.length + 1, username: body.username, admin: body.admin, disabled: false, created: T, two_factor: false, grants: body.grants }; w.users.push(n); return send(200, n); }
      if ((x = p.match(/^\/api\/users\/(\d+)$/))) { const n = w.users.find(y => y.id === +x[1]); if (m === 'DELETE') { w.users = w.users.filter(y => y !== n); return ok(); } const { password, reset_2fa, ...keep } = body; Object.assign(n, keep); return send(200, n); }
      if (p === '/api/devices/pair') return send(200, { id: 'pair1', qr: QR, link: 'burrow://pair?x=1', expires: T + 300, lan: 'https://192.168.5.10:47823', public: st.public_url });
      if (p.startsWith('/api/devices/pair/')) return m === 'GET' ? send(200, { status: 'waiting' }) : ok();
      if (p === '/api/devices') return send(200, w.phones);
      if (p.startsWith('/api/devices/')) { w.phones = []; return ok(); }
      if (p === '/api/remotes') return m === 'GET' ? send(200, w.remotes) : send(200, { id: 2, name: body.name, config: { kind: body.kind } });
      if (p.startsWith('/api/remotes/')) return ok();
      if (p === '/api/shares') { if (m === 'GET') return send(200, w.shares); const s = { ...w.shares[0], id: body.slug || 'n' + w.shares.length + 'Zk41', path: body.path || body.label, label: body.label || base(body.path || ''), mode: body.mode, note: body.note, downloads: 0, last_access: 0, items: (body.items || []).length, has_password: !!body.password }; s.url = st.public_url + '/s/' + s.id; w.shares.unshift(s); return send(200, s); }
      if ((x = p.match(/^\/api\/shares\/([^/]+)\/items$/))) return send(200, { items: [entry('DOCUMENTS/Notes.txt', w.trees[''].files.get('DOCUMENTS/Notes.txt'))], uploads: [], upload_folder: 'drop/Trip box' });
      if (/^\/api\/shares\/[^/]+\/qr\.png$/.test(p)) { res.writeHead(200, { 'Content-Type': 'image/png' }); return res.end(png(100, 100, 1)); }
      if ((x = p.match(/^\/api\/shares\/([^/]+)$/))) { const s = w.shares.find(y => y.id === x[1]); if (m === 'DELETE') w.shares = w.shares.filter(y => y !== s); else { Object.assign(s, body); s.state = s.revoked ? 'revoked' : 'active'; } return send(200, s); }
      return no(404, 'not found: ' + p);
    }
  });
  return new Promise(done => srv.listen(port, '127.0.0.1', () => done({ url: `http://127.0.0.1:${srv.address().port}`, poke, close: () => { srv.closeAllConnections(); srv.close(); } })));
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const w = world(process.argv[3] || 'on');
  if (w.on) w.joins.push({ id: 'j1', kind: 'windows', created: now() - 40, ip: '192.168.5.77', digits: '482913', name: 'Kitchen PC' });
  console.log((await serve(w, Number(process.argv[2]) || 8790)).url);
}
