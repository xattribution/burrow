// A stand-in for the node, for working on the app without devices. Not part of the
// app: names that start with "_" are left out of the built binary.
//
//   node _mock.mjs [port] [scene]      MOCK_MEDIA=<folder> serves real pictures and clips
//
// Scenes: ready, welcome, approve, check, removed, ended, empty, alone, transfers, nas.
import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';
import crypto from 'node:crypto';
import { fileURLToPath } from 'node:url';
import { nas as household, answer, aiState } from './_nas.mjs';

const APP = path.dirname(path.dirname(fileURLToPath(import.meta.url)));
const MEDIA = process.env.MOCK_MEDIA || '';
const now = () => Math.floor(Date.now() / 1000);
const KIND = { jpg: 'image', png: 'image', heic: 'image', mp4: 'video', mov: 'video', mp3: 'audio', wav: 'audio', pdf: 'doc', docx: 'doc', xlsx: 'doc', txt: 'doc', md: 'doc', zip: 'archive', js: 'code', csv: 'doc', stl: '3d' };
const TYPE = { html: 'text/html; charset=utf-8', js: 'text/javascript', css: 'text/css', svg: 'image/svg+xml', png: 'image/png', jpg: 'image/jpeg', mp4: 'video/mp4', wav: 'audio/wav', mp3: 'audio/mpeg', pdf: 'application/pdf' };
const extOf = n => (n.includes('.') ? n.split('.').pop().toLowerCase() : '');
const CSP = "default-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; script-src 'self'; style-src 'self' 'unsafe-inline'; frame-src 'self'; object-src 'none'; base-uri 'none'";

function crc(b) { let c, r = -1; for (const x of b) { c = (r ^ x) & 255; for (let k = 0; k < 8; k++) c = c & 1 ? (c >>> 1) ^ 0xedb88320 : c >>> 1; r = (r >>> 8) ^ c; } return (r ^ -1) >>> 0; }
export function png(w, h, seed) {
  const raw = Buffer.alloc(h * (w * 3 + 1));
  for (let y = 0; y < h; y++) for (let x = 0; x < w; x++) { const i = y * (w * 3 + 1) + 1 + x * 3, v = y / h > .6 + .08 * Math.sin(x / w * 9 + seed) ? 70 : 170; raw[i] = v + (seed * 37) % 60; raw[i + 1] = v + (seed * 17) % 50; raw[i + 2] = v + (seed * 53) % 70; }
  const ch = (t, d) => { const b = Buffer.concat([Buffer.from(t), d]), o = Buffer.alloc(8 + d.length + 4); o.writeUInt32BE(d.length); b.copy(o, 4); o.writeUInt32BE(crc(b), 8 + d.length); return o; };
  const hd = Buffer.alloc(13); hd.writeUInt32BE(w); hd.writeUInt32BE(h, 4); hd[8] = 8; hd[9] = 2;
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), ch('IHDR', hd), ch('IDAT', zlib.deflateSync(raw)), ch('IEND', Buffer.alloc(0))]);
}
const wav = () => { const n = 8000, b = Buffer.alloc(44 + n); b.write('RIFF'); b.writeUInt32LE(36 + n, 4); b.write('WAVEfmt ', 8); b.writeUInt32LE(16, 16); b.writeUInt16LE(1, 20); b.writeUInt16LE(1, 22); b.writeUInt32LE(8000, 24); b.writeUInt32LE(8000, 28); b.writeUInt16LE(1, 32); b.writeUInt16LE(8, 34); b.write('data', 36); b.writeUInt32LE(n, 40); b.fill(128, 44); return b; };
const pdf = () => { const parts = ['%PDF-1.4\n']; const at = []; const o = s => { at.push(parts.join('').length); parts.push(`${at.length} 0 obj\n${s}\nendobj\n`); }; o('<</Type/Catalog/Pages 2 0 R>>'); o('<</Type/Pages/Kids[3 0 R]/Count 1>>'); o('<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Contents 4 0 R/Resources<</Font<</F 5 0 R>>>>>>'); const t = 'BT /F 24 Tf 72 740 Td (Rental agreement) Tj ET'; o(`<</Length ${t.length}>>stream\n${t}\nendstream`); o('<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>'); const x = parts.join('').length; parts.push(`xref\n0 6\n0000000000 65535 f \n${at.map(a => String(a).padStart(10, '0') + ' 00000 n \n').join('')}trailer<</Size 6/Root 1 0 R>>\nstartxref\n${x}\n%%EOF`); return Buffer.from(parts.join('')); };

export function world(scene = 'ready') {
  const t = now(), DAY = 86400;
  const dev = (id, name, kind, o = {}) => ({ id, name, kind, manager: kind !== 'nas', this: false, online: true, last_seen: t, link: 'home', folders: 2, tree: new Map(), trash: new Map(), shares: [], receives: [], up: new Map(), slow: 0, ...o });
  const ds = [
    dev('d-desk', 'Studio PC', 'windows', { this: true, link: 'this', folders: 3 }),
    dev('d-nas', 'Attic NAS', 'nas', { link: 'home', folders: 4 }),
    dev('d-mac', 'Mara\u2019s MacBook Pro 16-inch (work and photo editing)', 'mac', { link: 'direct' }),
    dev('d-phone', 'Pixel 10 Pro Fold', 'android', { link: 'relay', folders: 1 }),
    dev('d-lap', 'Kitchen laptop', 'linux', { online: false, link: 'offline', last_seen: t - 19 * 3600 }),
  ];
  const put = (d, p, size, age) => { const segs = p.split('/'); for (let i = 1; i < segs.length; i++) { const f = segs.slice(0, i).join('/'); if (!d.tree.has(f)) d.tree.set(f, { dir: true, size: 0, mtime: t - (i * 3 + 2) * DAY }); } if (size == null) d.tree.set(p, { dir: true, size: 0, mtime: t - (age ?? 20) * DAY }); else d.tree.set(p, { dir: false, size, mtime: Math.floor(t - age * DAY) }); };
  const [desk, nas, mac, phone, lap] = ds;
  for (let i = 1; i <= 46; i++) put(desk, `Photos/Norway 2026/DSC_${4100 + i * 3}.jpg`, 3.1e6 + i * 71234, 30 + i / 20);
  put(desk, 'Photos/Norway 2026/Ferry crossing.mp4', 48.2e6, 29); put(desk, 'Photos/Norway 2026/RAW'); put(desk, 'Photos/Norway 2026/Route notes.txt', 2104, 28);
  put(desk, 'Photos/Norway 2026/DSC_4107_edited_final_for_print_100x70cm_adobe_rgb_16bit_v3_Mara_approved.png', 41.7e6, 12);
  put(desk, 'Photos/Garden/Tomatoes in July.jpg', 2.2e6, 170); put(desk, 'Photos/Cover.jpg', 1.1e6, 3); put(desk, 'Photos/Birthdays/Emil turns 6.jpg', 2e6, 90);
  put(desk, 'Documents/Rental agreement 2026.pdf', 412000, 61); put(desk, 'Documents/Budget.xlsx', 88210, .2); put(desk, 'Documents/Letter to the housing association about the stairwell, second draft with comments.docx', 41200, 5);
  put(desk, 'Documents/Interview.wav', 8044, 8); put(desk, 'Documents/export.js', 5120, 9); put(desk, 'Documents/Broken picture.jpg', 5120, 9); put(desk, 'Documents/Taxes/2025/Return.pdf', 912000, 240); put(desk, 'Documents/Empty folder', null, 2);
  put(desk, 'Projects/Lamp/base.stl', 9.4e6, 4); put(desk, 'Projects/Lamp/README.md', 1800, 4);
  for (let i = 0; i < 12000; i++) put(nas, `Camera archive/IMG_${String(i).padStart(5, '0')}.jpg`, 2e6 + i * 97 % 4e6, 400 + i / 30);
  put(nas, 'Films/The Long Winter (2019).mp4', 7.9e9, 300); put(nas, 'Films/Trailers', null, 299); put(nas, 'Backups/2026-11.zip', 212e9, 25); put(nas, 'Music/Trio/01 Opening.mp3', 9.1e6, 800); put(nas, 'Music/Trio/02 Budget blues.mp3', 8.1e6, 800);
  put(mac, 'Work/Client decks/Autumn budget.pdf', 6e6, 6); put(mac, 'Work/Notes.md', 3010, 1); put(mac, 'Shared/Recipes/Rye bread.txt', 912, 44);
  put(phone, 'DCIM/PXL_20261220_101522.jpg', 4.4e6, 4);
  put(lap, 'Recipes/Plum cake.pdf', 220000, 90); put(lap, 'Household/Boiler manual.pdf', 3.1e6, 900);
  const share = (d, id, p, o = {}) => d.shares.push({ id, path: p, dir: d.tree.get(p).dir, mode: 'link', label: p.split('/').pop(), note: '', created: t - 2 * DAY, expires: t + 5 * DAY, has_password: false, max_downloads: 0, downloads: 0, revoked: false, last_access: 0, ev: [], ...o });
  const ev = (kind, h, ip, detail = '') => ({ ts: t - Math.floor(h * 3600), kind, ip, ua: '', detail });
  share(desk, 'k3vQm8ZtR2pA', 'Photos/Norway 2026', { downloads: 3, last_access: t - 7200, has_password: true, ev: [ev('zip', 2, '84.210.14.9'), ev('view', 2.1, '84.210.14.9'), ev('password-fail', 2.2, '84.210.14.9'), ev('download', 26, '2a02:2121:4a::17', 'DSC_4103.jpg'), ev('view', 26.1, '2a02:2121:4a::17'), ev('download', 27, '2a02:2121:4a::17', 'DSC_4106.jpg'), ev('view', 30, '193.90.1.77')] });
  share(nas, 'pW7bN4xYc1Lk', 'Films/The Long Winter (2019).mp4', { expires: 0, max_downloads: 5, downloads: 1, ev: [ev('download', 40, '51.174.2.8'), ev('view', 40.1, '51.174.2.8')] });
  share(desk, 'oLd5fG9hJ2sD', 'Documents/Rental agreement 2026.pdf', { created: t - 40 * DAY, expires: t - 10 * DAY });
  const w = { scene, ds, t, joins: [], tokens: [], drive: { available: true, on: true, path: 'B:\\', error: '', pending: 0, failed: 0 }, online: true, phase: 'ready', recovery: false, email: 'mara.lindqvist@example.com', signin: {}, approve: {}, plan: { state: 'trial', until: t + 21 * DAY }, relay: { used: 38.4 * 2 ** 30, limit: 100 * 2 ** 30 }, name: 'Studio PC', subs: new Set(), log: [], failPut: 0, folderPaths: { Photos: 'D:\\Photos', Documents: 'C:\\Users\\Mara\\Documents', Projects: 'C:\\Users\\Mara\\Projects' }, manager: true };
  w.tokens.push({ id: 1, name: 'Claude on Studio PC', created: t - 6 * DAY, last_used: t - 5400, last_ip: '127.0.0.1', expires: t + 24 * DAY, scope: { tools: { search_files: 'on', read_text_file: 'on', list_directory: 'on' }, folders: ['Documents', 'Projects'], devices: { 'd-nas': ['Films', 'Music'], 'd-lap': ['Recipes'] }, api: false }, act: [{ ts: t - 5200, tool: 'list_directory', device: 'Attic NAS', path: 'Films', ok: true }, { ts: t - 5300, tool: 'search_files', device: 'all', path: 'budget', ok: true }, { ts: t - 5350, tool: 'list_devices', path: '', ok: true }, { ts: t - 5400, tool: 'read_text_file', path: 'Projects/Lamp/README.md', ok: true }, { ts: t - 5460, tool: 'search_files', path: '', ok: true }, { ts: t - 9000, tool: 'read_text_file', path: 'Photos/Cover.jpg', ok: false }] });
  w.sends = [];
  if (scene === 'transfers') {
    // files coming in: one under way, one done, one with nothing yet, one turned off
    receive(desk, 'rcvMovies001', 'Projects', { label: 'Movies from Jonas', code: 'BS-7K2M-XQ9D-4TWA-HN5R-C8VE-30PZ', max_bytes: 300e9 },
      [transfer({ id: '5f0c1d2e3a4b5c6d', who: 'Jonas', state: 'sending', files: 1204, files_done: 316, bytes: 212e9, bytes_done: 58.3e9, speed: 41.7e6, link: 'direct', saved: ['Wedding raw', 'Final cut.mov'] }), transfer({ id: '0a1b2c3d4e5f6071', who: 'Jonas\u2019s old laptop, the one in the studio', state: 'waiting', files: 12, files_done: 3, bytes: 9.2e9, bytes_done: 2.1e9, started: t - 5 * 3600 })]);
    receive(nas, 'rcvScans0002', 'Backups', { label: 'Scans', code: 'BS-Q41R-0ZKT-8M3C-VY7H-2E9S-NA6W', created: t - 3 * DAY },
      [transfer({ id: '9988776655443322', who: 'Aunt Greta', state: 'done', files: 88, files_done: 88, bytes: 1.9e9, bytes_done: 1.9e9, started: t - 2 * DAY, saved: ['Album 1961'] })]);
    receive(nas, 'rcvEmpty0003', 'Films', { label: 'Films', code: 'BS-ZR8P-5J2V-KD0X-61MC-T7QN-B4EH', expires: 0 }, []);
    receive(desk, 'rcvEnded0004', 'Documents', { label: 'Documents', code: 'BS-3HT6-W9FA-C27K-PX1E-0RVM-8DJY', created: t - 20 * DAY, expires: t - 13 * DAY }, []);
    const out = o => ({ id: 's' + (w.sends.length + 1), names: ['Drone footage'], count: 1, who: 'Studio PC', began: t - 1200, ended: 0, phase: 'sending', to: 'Mia\u2019s PC', note: '', files: 41, bytes: 88e9, files_done: 11, bytes_done: 23.1e9, before: 4e9, speed: 11.2e6, left: 0, link: 'relay', paused: '', waiting: '', failed: [], failed_count: 0, error: '', ...o });
    w.sends.push(out({ names: ['Contracts.zip', 'Plans'], count: 2, phase: 'done', files: 230, files_done: 230, bytes: 310e6, bytes_done: 310e6, before: 0, speed: 0, link: 'home', began: t - DAY, ended: t - DAY + 40, failed_count: 1, failed: [{ path: 'Plans/~lock.dwg', why: 'you aren\'t allowed to read it' }] }));
    w.sends.push(out({ names: ['Backup 2024.vhdx'], phase: 'stopped', files: 1, files_done: 0, bytes: 512e9, bytes_done: 120e9, speed: 0, ended: t - 3600, error: 'This code has taken as much as it may. Ask the person who gave it to you to raise the limit.' }));
    w.sends.push(out({}));
  }
  w.server = { address: 'connect.example', own: false, default: true, providers: null, error: '' };
  if (scene === 'welcome' || scene === 'approve' || scene === 'removed') { w.phase = scene; w.ds = [desk]; desk.tree = new Map(); desk.shares = []; desk.folders = 0; w.folderPaths = {}; w.tokens = []; }
  if (scene === 'approve') w.approve = { code: '482913', opened: true, error: '' };
  if (scene === 'check') { w.phase = scene; w.newCode = 'used'; w.folderPaths = {}; desk.tree = new Map(); desk.shares = []; w.ds = [desk, nas, lap]; }
  if (scene === 'ended') { w.plan = { state: 'ended', until: t - 22 * DAY }; for (const d of [mac, phone]) Object.assign(d, { link: 'offline' }); }
  if (scene === 'alone') w.ds = [desk];
  if (scene === 'empty') { w.ds = [desk, nas]; desk.tree = new Map(); desk.shares = []; nas.shares = []; desk.folders = 0; w.folderPaths = {}; w.tokens = []; }
  if (scene === 'nas') household(w, dev, put, t, receive);
  return w;
}

const transfer = o => ({ id: '', who: '', state: 'sending', files: 0, bytes: 0, files_done: 0, bytes_done: 0, failed: 0, speed: 0, left: 0, link: '', started: now() - 1400, updated: now(), saved: [], ...o });
function receive(d, id, p, o = {}, transfers = []) {
  const s = { id, path: p, dir: true, mode: 'receive', label: p.split('/').pop(), note: '', created: now() - 3600, expires: now() + 7 * 86400, revoked: false, code: 'BS-9C4T-ME7Z-X02K-RHV5-DQ8A-J31N', reach: 'connect', max_bytes: 0, transfers, ...o };
  d.receives.unshift(s);
  return s;
}
// What moves gets on by itself, as it would by the time of the next question.
const tick = x => {
  const at = Date.now(), dt = (at - (x.tick || at)) / 1000;
  x.tick = at;
  if ((x.state || x.phase) !== 'sending' || x.paused) return Object.assign(x, { left: 0 });
  x.bytes_done = Math.min(x.bytes, Math.round(x.bytes_done + x.speed * dt)); x.files_done = Math.max(x.files_done, Math.floor(x.files * x.bytes_done / x.bytes));
  x.left = Math.ceil((x.bytes - x.bytes_done) / x.speed);
  if (x.bytes_done === x.bytes) { x.files_done = x.files; x.speed = x.left = 0; if (x.state) x.state = 'done'; else { x.phase = 'done'; x.ended = now(); } }
  return x;
};

export function serve(w, port = 0) {
  const count = () => { w.drive.failed = w.outbox.filter(o => o.state === 'failed').length; w.drive.pending = w.outbox.length - w.drive.failed; };
  w.outbox ||= [];
  count();
  const poke = () => w.subs.forEach(r => r.write('event: state\ndata: {}\n\n'));
  const entry = (d, p) => { const f = d.tree.get(p), name = p.split('/').pop(), ext = f.dir ? '' : extOf(name); return { path: p, name, dir: f.dir, size: f.size, mtime: f.mtime, kind: f.dir ? 'folder' : KIND[ext] || '', ext, shared: d.shares.filter(s => s.path === p && !s.revoked && (!s.expires || s.expires > now())).length || undefined }; };
  const inside = (p, dir) => p.startsWith(dir + '/');
  const kids = (d, dir) => [...d.tree.keys()].filter(p => (dir ? inside(p, dir) && !p.slice(dir.length + 1).includes('/') : !p.includes('/'))).map(p => entry(d, p)).sort((a, b) => b.dir - a.dir || a.name.localeCompare(b.name));
  const state = () => ({ version: w.version || '2.0.0', platform: 'windows', online: w.online, phase: w.phase, leaving: !!w.leaving, alerts: [w.alert && { about: w.about || (/recovery code/i.test(w.alert) ? 'recovery' : 'list'), text: w.alert }, w.links && { about: 'links', text: w.links }].filter(Boolean), device: { id: 'd-desk', name: w.name, kind: 'windows' }, signin: w.signin, approve: w.approve,
    account: { email: w.email, provider: w.provider || 'google', plan: w.plan, relay: w.relay, recovery_saved: w.recovery, recovery_exists: w.recovery || !!w.elsewhere, manager: w.manager, last_manager: w.manager && w.ds.length > 1 && !w.ds.some(d => !d.this && d.manager), new_code: w.newCode || '', url: w.server.address ? `https://${w.server.address}/account` : '' }, server: { ...w.server, help: w.server.address ? `https://${w.server.address}/help` : '' },
    shell: !!w.shell, ...(w.host && { host: { ...w.host, favorites: w.favorites.length, link_hours: 168, ai: aiState(w), ways: ['google'], folders: w.folders }, moving: w.moving }), saves: w.saves || [], devices: ['ready', 'check'].includes(w.phase) ? w.ds.map(({ id, name, kind, manager, this: me, online, last_seen, link, cloudflare, folders, free, total }) => ({ id, name: me && !w.host ? w.name : name, ...(total && { free, total }), kind, manager, this: me, online, last_seen, link, cloudflare, folders })) : [], joins: w.joins,
    folders: w.host ? undefined : w.folders || Object.entries(w.folderPaths).map(([name, p]) => ({ name, path: p, ok: true, files: [...w.ds[0].tree].filter(([q, f]) => inside(q, name) && !f.dir).length, bytes: [...w.ds[0].tree].filter(([q]) => inside(q, name)).reduce((n, [, f]) => n + f.size, 0) })), drive: w.drive });
  const shareState = s => (s.revoked ? 'revoked' : s.expires && s.expires < now() ? 'expired' : s.max_downloads && s.downloads >= s.max_downloads ? 'used-up' : 'active');
  const shareOut = ({ ev, ...s }) => ({ ...s, state: shareState(s), url: w.host ? `https://netspline.example.com/s/${s.id}` : `https://connect.example/l#quiet-otter-41.links.example/${s.id}` });
  const receiveOut = s => { const ts = s.transfers.map(x => { const { tick: _, ...o } = tick(x); return o; }), done = ts.reduce((n, x) => n + x.files_done, 0); return { ...s, transfers: ts, state: shareState(s), url: `https://${w.host ? 'netspline.example.com' : 'connect.example'}/send#${s.code}`, received: done, received_bytes: ts.reduce((n, x) => n + x.bytes_done, 0) }; };
  const TOOLS = [['search_files', 'read'], ['list_directory', 'read'], ['file_info', 'read'], ['read_text_file', 'read'], ['recent_changes', 'read'], ['list_share_links', 'read'], ['index_status', 'read'], ['create_share_link', 'share'], ['revoke_share_link', 'share'], ['create_folder', 'edit'], ['write_text_file', 'edit'], ['move_item', 'edit'], ['delete_item', 'edit'], ['create_file_drop', 'admin']].map(([name, group]) => ({ name, group, description: '' }));

  const srv = http.createServer(async (q, r) => {
    const u = new URL(q.url, 'http://x'), p = decodeURIComponent(u.pathname), m = q.method;
    const send = (code, v) => { r.writeHead(code, { 'Content-Type': 'application/json' }); r.end(JSON.stringify(v)); };
    const err = (code, msg, more) => send(code, { error: msg, ...more });
    const chunks = [];
    try { for await (const c of q) chunks.push(c); } catch { return; }
    const raw = Buffer.concat(chunks);
    let body = {};
    if ((q.headers['content-type'] || '').includes('json')) try { body = JSON.parse(raw); } catch { /* keep {} */ }
    w.log.push(`${m} ${p}`);
    if (m !== 'GET' && q.headers['x-burrow'] !== '1') return err(403, 'missing header');
    const file = f => { if (!fs.existsSync(f)) { r.writeHead(404); r.end(); return; } r.writeHead(200, { 'Content-Type': TYPE[extOf(f)] || 'application/octet-stream', 'Content-Security-Policy': CSP, 'Cache-Control': 'no-cache' }); r.end(fs.readFileSync(f)); };
    if (p === '/') return file(path.join(APP, 'index.html'));
    if (p === '/app/send.js') return file(path.join(APP, '..', 'send.js'));
    if (p.startsWith('/app/')) return file(path.join(APP, path.normalize(p.slice(4))));
    if (w.host && answer(w, { app: p.startsWith('/api/app/') ? p.slice(9) : '', p, m, body, u, send, err, poke, shareOut, ok: q.headers['x-burrow-ok'] }) !== false) return;
    if (p === '/api/app/state') return send(200, state());
    if (p === '/api/app/events') { r.writeHead(200, { 'Content-Type': 'text/event-stream' }); r.write('event: state\ndata: {}\n\n'); w.subs.add(r); q.on('close', () => w.subs.delete(r)); return; }
    const app = p.startsWith('/api/app/') ? p.slice(9) : '';
    if (app === 'signin' && m === 'POST') { w.phase = 'signin'; w.signin = { url: 'https://connect.example/signin?device=x', user_code: '', error: '' }; send(200, { url: w.signin.url }); return poke(); }
    if (app === 'signin') { w.phase = 'welcome'; w.signin = {}; send(200, { ok: true }); return poke(); }
    if (app === 'server') {
      if (m === 'DELETE') { w.server = { address: 'connect.example', own: false, default: true, providers: null, error: '' }; send(200, { ok: true }); return poke(); }
      if (w.askDelay) await new Promise(ok => setTimeout(ok, w.askDelay));
      if (r.destroyed || q.socket.destroyed) { w.gaveUp = true; return; }
      if (!/^[a-z0-9.-]+(:\d+)?$/.test(body.address)) return err(400, 'Type only the server\u2019s name, like connect.example.com');
      if (/off/.test(body.address)) return err(400, `No server found at ${body.address}. Check the address, and that the server is running`);
      w.server = { ...w.server, address: body.address, own: true, providers: w.offers || ['google'], error: '' }; send(200, { ok: true }); return poke();
    }
    if (app === 'join' || app === 'recover') { if (!/^B[JR]-[A-Z0-9-]{8,}/.test(body.code)) return err(400, 'That code isn\u2019t right. Check it and try again.'); w.phase = app === 'recover' ? 'check' : 'ready'; send(200, { ok: true }); return poke(); }
    if (app === 'check') { const o = w.ds.filter(d => !d.this).map(d => d.id); if (`${[...body.devices].sort()}` !== `${o.sort()}`) return err(409, 'The list of devices just changed. Look at it again.'); w.phase = 'ready'; send(200, { ok: true }); return poke(); }
    if (app === 'startover') { w.phase = 'ready'; send(200, { ok: true }); return poke(); }
    if (app.startsWith('joins/')) {
      const [, id, verb] = app.split('/'), j = w.joins.find(x => x.id === id);
      if (!j) return err(404, 'That device isn\u2019t waiting any more');
      if (verb === 'open') return send(200, { ok: true });
      if (verb === 'approve' && body.code !== '482913') return err(400, 'Those digits don\u2019t match. Check the new device and try again');
      w.joins = w.joins.filter(x => x !== j);
      if (verb === 'approve') w.ds.push({ ...world('alone').ds[0], id: 'd-new', name: 'Guest room Mac', kind: 'mac', this: false, link: 'ready', tree: new Map(), shares: [], folders: 0 });
      send(200, { ok: true }); return poke();
    }
    if (app === 'invites') return send(200, { code: 'BJ-7Q2M-XK9D-4TWA-HN5R-C8VE-30PZ-6JYB@a4f19c02d7e8', expires: now() + 3600 * (body.hours || 1), qr: 'data:image/png;base64,' + qr().toString('base64') });
    if (app === 'device') { w.name = body.name; send(200, { ok: true }); return poke(); }
    if (app.startsWith('devices/')) { w.ds = w.ds.filter(d => d.id !== app.slice(8)); if (app.slice(8) === w.codeBy) w.recovery = false; if (w.phase === 'check' && w.ds.length < 2) w.phase = 'ready'; send(200, { ok: true }); return poke(); }
    if (app === 'recovery') { send(200, { code: 'BR-4N8T-Q2XV-9KDM-7HCR-W5PA-E3JZ-YB6S' }); return poke(); }
    if (app === 'recovery/saved') { w.recovery = true; w.newCode = ''; if (/recovery code/i.test(w.alert || '')) w.alert = ''; send(200, { ok: true }); return poke(); }
    if (app === 'browse') {
      const home = '/home/mara', at = (u.searchParams.get('path') || home).replace('C:\\Users\\Mara', home).replaceAll('\\', '/'), places = ['Desktop', 'Documents', 'Downloads', 'Pictures'].map(n => ({ name: n, path: `${home}/${n}` }));
      const T = { '/': ['home', 'mnt'], '/home': ['mara'], [home]: ['Desktop', 'Documents', 'Downloads', 'Music', 'Pictures', 'Projects'], [home + '/Pictures']: ['Garden', 'Norway 2026', 'Scans from the old family albums, box three'] };
      const F = { [home]: [['Contracts.zip', 41e6]], [home + '/Pictures']: [['Cover.jpg', 1.1e6], ['Poster final.tif', 380e6]] };
      const dirs = (T[at] || []).map(n => ({ name: n, path: path.join(at, n) }));
      // a Windows computer's paths, for pictures of one: C:\Users\Mara stands for the home folder
      if (w.win) { const at2 = at.replace(/^\/home\/mara$/, 'C:\\Users\\Mara').replace(/^\/home\/mara\//, 'C:\\Users\\Mara\\').replaceAll('/', '\\'), v = x => ({ ...x, path: x.path.replace('/home/mara', 'C:\\Users\\Mara').replaceAll('/', '\\') }); return send(200, { path: at2, parent: 'C:\\Users', places: places.map(v), dirs: dirs.map(v) }); }
      return send(200, { path: at, parent: at === '/' ? '' : path.dirname(at), places, dirs, ...(u.searchParams.get('files') === '1' && { files: (F[at] || []).map(([n, size]) => ({ name: n, path: path.join(at, n), size })) }) });
    }
    if (app === 'folders') { const n = body.path.split(/[\\/]/).pop(); if (w.folderPaths[n]) return err(400, `That folder is already shared as ${n}`); w.folderPaths[n] = body.path; const d = w.ds[0]; d.tree.set(n, { dir: true, size: 0, mtime: now() }); d.folders++; send(200, { name: n }); return poke(); }
    if (app.startsWith('folders/')) { const n = app.slice(8); delete w.folderPaths[n]; const d = w.ds[0]; for (const k of [...d.tree.keys()]) if (k === n || inside(k, n)) d.tree.delete(k); send(200, { ok: true }); return poke(); }
    if (app === 'autostart') { if (m === 'POST') w.auto = body.on; return send(200, { on: !!w.auto }); }
    if (app === 'open') { w.opened = body.url; return send(200, { ok: true }); }
    if (app === 'show') { w.shown = body; return send(200, { ok: true }); }
    if (app === 'save') { const s = { id: 1 + (w.saves ||= []).length, name: body.path.split('/').pop() + (body.zip ? '.zip' : ''), done: 1e6, total: 4e6, state: 'saving', error: '' }; w.saves.push(s); send(200, { id: s.id }); return poke(); }
    if (app === 'approval') { const k = w.approve.ask; if (!(k === 'confirm' && /^(yes|no)$/.test(body.answer)) && !(k === 'again' && body.answer === 'again')) return err(400, 'There is nothing to answer right now'); w.answers = [...(w.answers || []), body.answer]; w.approve = { ...w.approve, ask: '' }; send(200, { ok: true }); return poke(); }
    if (app === 'drive/outbox') return send(200, w.outbox);
    if (app.startsWith('drive/outbox/')) { const o = w.outbox.find(x => x.id === app.slice(13)); if (!o) return err(400, 'that change is gone'); (w.settled ||= []).push(`${body.action} ${o.id}`); if (body.action === 'retry') Object.assign(o, { state: 'sending', error: '' }); else w.outbox = w.outbox.filter(x => x !== o); count(); send(200, { ok: true }); return poke(); }
    if (app === 'drive') { w.drive.on = body.on; send(200, { ok: true }); return poke(); }
    if (app === 'notice') { w.links = ''; send(200, { ok: true }); return poke(); }
    if (app === 'signout') { w.out = body; if (!body.last_manager && state().account.last_manager) return err(409, 'No other device can approve new ones', { code: 'last_manager' }); w.phase = 'welcome'; send(200, { ok: true }); return poke(); }
    if (app === 'receives') { const on = w.ds.filter(d => d.this || d.link !== 'offline'); return send(200, { receives: on.flatMap(d => d.receives.map(s => ({ device: d.id, ...receiveOut(s) }))).sort((a, b) => b.created - a.created), missing: w.ds.filter(d => !on.includes(d)).map(d => d.id) }); }
    if (app === 'sends' && m === 'GET') return send(200, { sends: [...w.sends].reverse().map(x => { const { tick: _, ...o } = tick(x); return o; }) });
    if (app === 'sends') {
      if (!/BS(-?[0-9A-Z]{4}){6}/i.test(body.code)) return err(400, 'That isn\u2019t a code for sending files. Copy the whole code or link again');
      if (!body.paths?.length) return err(400, 'Choose files or folders to send');
      const x = { id: 's' + (w.sends.length + 1), names: body.paths.slice(0, 5).map(q => q.split(/[\\/]/).pop()), count: body.paths.length, who: body.who || w.name, began: now(), ended: 0, phase: 'sending', to: 'Mia\u2019s PC', note: '', files: 40, bytes: 4e9, files_done: 0, bytes_done: 0, before: 0, speed: 60e6, left: 67, link: 'direct', paused: '', waiting: '', failed: [], failed_count: 0, error: '' };
      w.sends.push(x); return send(200, x);
    }
    if (app.startsWith('sends/')) {
      const x = w.sends.find(y => y.id === app.slice(6)), a = body.action; if (!x) return err(404, 'That isn\u2019t here any more');
      if (['pause', 'resume', 'stop'].includes(a) !== !x.ended) return err(409, 'That can\u2019t be done now');
      if (a === 'forget') w.sends = w.sends.filter(y => y !== x);
      if (a === 'pause' || a === 'resume') x.paused = a === 'pause' ? 'here' : '';
      if (a === 'stop') Object.assign(x, { phase: 'stopped', ended: now(), speed: 0 });
      if (a === 'retry') Object.assign(x, { retried: true, phase: 'sending', ended: 0, error: '', speed: 20e6, tick: 0 });
      return send(200, x);
    }
    if (app === 'ai-change') { if (m === 'PUT') w.ds[0].aiChange = body.allowed; return send(200, { allowed: !!w.ds[0].aiChange }); }
    if (app === 'search') {
      const ws = u.searchParams.get('q').toLowerCase().split(/\s+/), out = [], missing = [];
      for (const d of w.ds) { if (!d.this && d.link === 'offline') { missing.push(d.id); continue; } let n = 0; for (const k of d.tree.keys()) if (n < 100 && ws.every(x => (w.host ? k.split('/').pop() : k).toLowerCase().includes(x))) { out.push({ device: d.id, ...entry(d, k) }); n++; } }
      return send(200, { results: out, missing });
    }
    if (p === '/api/tokens/tools') return send(200, TOOLS);
    if (p === '/api/tokens' && m === 'GET') return send(200, w.tokens.map(({ act, ...k }) => k));
    if (p === '/api/tokens') {
      // the node's own rules, so a scope that would mean too much fails here as well
      const sc = body.scope, far = Object.entries(sc.devices || {}), knows = (d, f) => d.tree.get(f)?.dir;
      if (far.some(([id, fs]) => { const d = w.ds.find(x => x.id === id); return !d || d.this || ['android', 'ios', 'web'].includes(d.kind) || !fs.length || !fs.every(f => knows(d, f)); })) return err(400, 'choose the folders on each device');
      if (!sc.folders.every(f => knows(w.ds[0], f)) || (sc.none_here && (sc.folders.length || !far.length && !sc.dropoff))) return err(400, 'choose at least one folder');
      const k = { id: w.tokens.length + 5, name: body.name, created: now(), last_used: 0, last_ip: '', scope: body.scope, act: [] }; k.expires = body.expires_hours > 0 ? now() + body.expires_hours * 3600 : 0; w.tokens.unshift(k); if (w.ai && body.scope.dropoff) { k.agent = 'key-' + k.id; w.ai.agents.push({ id: k.agent, name: k.name, state: 'on', created: now(), last_used: 0, last_ip: '', sent: 0, got: 0, held: 0, connected: false, token: k.id }); } return send(200, { token: 'brw_q8Lr2vXzT6mNp4KsYd1cWbEa9HfJg3Uo', name: k.name, mcp_url: 'http://127.0.0.1:47825/mcp', scope: k.scope, expires: k.expires, ...(w.ai && !w.settings.public_mcp && { closed: true }) });
    }
    if (p.startsWith('/api/tokens/')) { const [id, what] = p.slice(12).split('/'), k = w.tokens.find(x => String(x.id) === id); if (!k) return err(404, 'no such token'); if (what === 'activity') return send(200, k.act); if (m === 'PATCH') { Object.assign(k, body); w.patched = body; return send(200, { ok: true }); } w.tokens = w.tokens.filter(x => x !== k); return send(200, { ok: true }); }

    const pm = p.match(/^\/api\/peer\/([^/]+)\/api\/(.*)$/);
    if (!pm) return err(404, 'not found');
    const d = w.ds.find(x => x.id === pm[1]), c = pm[2], at = u.searchParams.get('path') || '';
    if (!d) return err(404, 'That device isn\u2019t on this account');
    if (!d.this && (d.link === 'offline' || d.mute)) return err(503, `${d.name} isn\u2019t reachable right now`);
    if (d.slow) await new Promise(ok => setTimeout(ok, d.slow));
    if (c === 'ls') { if (at && !d.tree.get(at)?.dir) return err(404, 'can\u2019t open this folder'); return send(200, { path: at, entries: kids(d, at), can_share: !!at, can_write: !!at && at !== w.readOnly, ...(!at && { writable: kids(d, at).filter(e => e.path !== w.readOnly).map(e => e.path) }) }); }
    if (c === 'ai-change') return send(200, { allowed: !!d.aiChange });
    if (c === 'info') { const e = d.tree.has(at) && entry(d, at); if (!e) return err(404, 'not found'); const all = [...d.tree].filter(([k]) => inside(k, at)); return send(200, { entry: e, shares: d.shares.filter(s => s.path === at).map(shareOut), items: all.length, total_size: all.reduce((n, [, f]) => n + f.size, 0) }); }
    if (c === 'raw' || c === 'thumb') {
      const f = d.tree.get(at); if (!f || at.includes('Broken')) return err(404, 'not found');
      const x = extOf(at), n = [...at].reduce((a, ch) => (a * 31 + ch.charCodeAt(0)) % 997, 7);
      const media = MEDIA && fs.readdirSync(MEDIA).filter(y => extOf(y) === (x === 'png' ? 'jpg' : x)).sort();
      let b = f.data, type = TYPE[x] || 'text/plain; charset=utf-8';
      if (!b && f.pic && MEDIA && fs.existsSync(path.join(MEDIA, f.pic + '.jpg'))) b = fs.readFileSync(path.join(MEDIA, f.pic + '.jpg'));
      if (!b && media?.length) { b = fs.readFileSync(path.join(MEDIA, media[n % media.length])); type = TYPE[extOf(media[0])]; }
      if (!b) b = KIND[x] === 'image' ? png(160, 120, n) : x === 'wav' ? wav() : x === 'pdf' ? pdf() : Buffer.from(x === 'js' ? "// Writes the lamp's parts list.\nimport { parts } from './lamp.js';\n\nfor (const p of parts) console.log(p.name, p.count);\n" : 'Day 1  Bergen to Flåm, 170 km\nDay 2  Flåm, rest day\nDay 3  Ferry at 09:40, be there half an hour early\n');
      if (KIND[x] === 'image') type = b[0] === 137 ? 'image/png' : 'image/jpeg';
      const h = { 'X-Frame-Options': 'SAMEORIGIN', 'Content-Type': type, 'Content-Disposition': u.searchParams.get('dl') ? `attachment; filename*=UTF-8''${encodeURIComponent(at.split('/').pop())}` : 'inline', 'Accept-Ranges': 'bytes' };
      const rg = /bytes=(\d+)-(\d*)/.exec(q.headers.range || '');
      if (rg) { const a = +rg[1], z = rg[2] ? +rg[2] : b.length - 1; r.writeHead(206, { ...h, 'Content-Range': `bytes ${a}-${z}/${b.length}`, 'Content-Length': z - a + 1 }); return r.end(b.subarray(a, z + 1)); }
      r.writeHead(200, { ...h, 'Content-Length': b.length }); return r.end(b);
    }
    if (c === 'zip') { r.writeHead(200, { 'Content-Type': 'application/zip', 'Content-Disposition': 'attachment; filename="folder.zip"' }); return r.end(Buffer.from('PK\x05\x06' + '\0'.repeat(18), 'latin1')); }
    if (c === 'fs/mkdir') { if (d.tree.has(body.path)) { if (body.parents) return send(200, entry(d, body.path)); return err(409, 'something with that name is already there'); } d.tree.set(body.path, { dir: true, size: 0, mtime: now() }); return send(200, entry(d, body.path)); }
    const shift = (a, b) => { for (const [k, f] of [...d.tree]) if (k === a || inside(k, a)) { d.tree.delete(k); d.tree.set(b + k.slice(a.length), f); } };
    if (c === 'fs/move') { if (!d.tree.has(body.from)) return err(404, 'not found'); if (d.tree.has(body.to)) return err(409, 'something with that name is already there'); shift(body.from, body.to); return send(200, { path: body.to }); }
    if (c === 'fs/delete') return send(200, body.paths.map(x => { if (!d.tree.has(x)) return { path: x, ok: false, error: 'not found', code: 404 }; const id = 't' + d.trash.size + Date.now(), f = d.tree.get(x), keep = [...d.tree].filter(([k]) => k === x || inside(k, x)); keep.forEach(([k]) => d.tree.delete(k)); d.trash.set(id, { id, path: x, name: x.split('/').pop(), dir: f.dir, size: f.size, deleted: now(), keep }); return { path: x, ok: true, trash_id: id }; }));
    if (c === 'trash') return send(200, [...d.trash.values()].map(({ keep, ...x }) => x));
    if (c.startsWith('trash/')) { const [, id, verb] = c.split('/'), x = d.trash.get(id); if (!x) return err(404, 'not in the trash'); if (verb === 'restore') x.keep.forEach(([k, f]) => d.tree.set(k, f)); d.trash.delete(id); return send(200, { path: x.path }); }
    if (c === 'shares/people') return w.people ? send(200, w.people) : err(404, 'not found');
    if (c === 'shares' && m === 'GET') return send(200, d.shares.map(shareOut).filter(s => (!at || s.path === at && (s.on_device || '') === (u.searchParams.get('device') || '')) && (!u.searchParams.get('active') || s.state === 'active')));
    if (c === 'receives') return send(200, { receives: d.receives.map(receiveOut) });
    const rt = c.match(/^receives\/([^/]+)\/transfers\/([^/]+)$/);
    if (rt) {
      const s = d.receives.find(x => x.id === rt[1]), x = s?.transfers.find(y => y.id === rt[2]); if (!x) return err(404, 'that transfer isn\u2019t here any more');
      if (body.action === 'forget' && x.state === 'sending') return err(409, 'it is still going on; stop it first');
      if (body.action === 'forget') s.transfers = s.transfers.filter(y => y !== x);
      else x.state = { pause: 'paused', stop: 'stopped', resume: 'sending' }[body.action];
      send(200, x); return poke();
    }
    if (c === 'shares' && body.mode === 'receive') { if (!d.tree.get(body.path)?.dir) return err(400, 'can\u2019t receive files there'); const { transfers, ...s } = receiveOut(receive(d, Math.random().toString(36).slice(2, 14), body.path, { created: now(), note: body.note || '', sort: body.sort || '', max_bytes: body.max_bytes || 0, ...(body.label && { label: body.label }), expires: body.expires_at ? body.expires_at : body.expires_hours < 0 ? 0 : now() + (body.expires_hours || 168) * 3600 })); return send(200, s); }
    if (c === 'shares') { const f = (body.device ? w.ds.find(x => x.id === body.device) : d).tree.get(body.path); if (!f) return err(400, 'can\u2019t share that'); const s = { id: Math.random().toString(36).slice(2, 14), path: body.path, dir: f.dir, mode: body.mode || 'link', label: body.label || body.path.split('/').pop(), note: body.note || '', sort: body.sort, max_bytes: body.max_bytes, ...(body.device && { on_device: body.device, keep: !!body.keep, copy: body.keep ? 'copying' : undefined }), created: now(), expires: body.expires_at || (body.expires_hours < 0 ? 0 : now() + body.expires_hours * 3600), has_password: !!body.password, ...(body.people && { limited: true, people: body.people }), mailed: body.mail_people, max_downloads: body.max_downloads, downloads: 0, revoked: false, last_access: 0, ev: [] }; d.shares.unshift(s); return send(200, shareOut(s)); }
    if (c.startsWith('shares/')) {
      const [, id, what] = c.split('/'), code = d.receives.find(x => x.id === id), s = code || d.shares.find(x => x.id === id); if (!s) return err(404, 'share not found');
      if (m === 'DELETE') { if (u.searchParams.get('purge')) w.purged = id; d.receives = d.receives.filter(x => x !== s); d.shares = d.shares.filter(x => x !== s); return send(200, { ok: true }); }
      if (code) for (const k of ['label', 'note', 'max_bytes']) if (body[k] != null) s[k] = body[k];
      if (what === 'events') return send(200, s.ev);
      if (what === 'qr.png') { r.writeHead(200, { 'Content-Type': 'image/png' }); return r.end(qr()); }
      if (body.expires_hours != null) s.expires = body.expires_hours < 0 ? 0 : now() + body.expires_hours * 3600;
      if (body.expires_at) s.expires = body.expires_at;
      for (const k of ['note', 'max_bytes', 'path', 'keep']) if (body[k] != null) s[k] = body[k];
      if (body.people) Object.assign(s, { limited: true, people: body.people });
      if (body.anyone) { delete s.limited; delete s.people; }
      if (body.password != null) s.has_password = !!body.password;
      if (body.max_downloads != null) s.max_downloads = body.max_downloads;
      if (body.revoked != null) s.revoked = body.revoked;
      return send(200, code ? receiveOut(s) : shareOut(s));
    }
    if (c === 'uploads') { const id = 'u' + Math.random().toString(36).slice(2, 10); d.up.set(id, { ...body, off: 0, parts: [] }); return send(200, { id, offset: 0, size: body.size }); }
    if (c.startsWith('uploads/')) {
      const [, id, fin] = c.split('/'), x = d.up.get(id); if (!x) return err(404, 'no such upload');
      if (m === 'DELETE') { d.up.delete(id); return send(200, { ok: true }); }
      if (m === 'GET') return send(200, { id, offset: x.off, size: x.size });
      if (fin) { let n = x.name; for (let i = 2; d.tree.has(`${x.dir}/${n}`); i++) n = x.name.replace(/(\.[^.]*)?$/, ` (${i})$1`); const data = Buffer.concat(x.parts); d.tree.set(`${x.dir}/${n}`, { dir: false, size: x.size, mtime: Math.floor(x.mtime / 1000), data }); d.up.delete(id); return send(200, { path: `${x.dir}/${n}`, name: n, size: x.size }); }
      if (w.failPut > 0) { w.failPut--; return q.socket.destroy(); }
      if (w.putDelay) await new Promise(ok => setTimeout(ok, w.putDelay));
      if (+u.searchParams.get('offset') !== x.off) return err(409, 'wrong offset', { offset: x.off });
      x.parts.push(raw); x.off += raw.length; return send(200, { offset: x.off, size: x.size });
    }
    err(404, 'not found');
  });
  return new Promise(ok => srv.listen(port, '127.0.0.1', () => ok({ w, poke, port: srv.address().port, url: `http://127.0.0.1:${srv.address().port}/`, close: () => { w.subs.forEach(s => s.end()); srv.closeAllConnections(); srv.close(); } })));
}
// something with the look of a QR code; it doesn't scan
export function qr() {
  if (MEDIA && fs.existsSync(path.join(MEDIA, 'qr.png'))) return fs.readFileSync(path.join(MEDIA, 'qr.png'));
  return png(132, 132, 3);
}
if (process.argv[1] === fileURLToPath(import.meta.url)) { const s = await serve(world(process.argv[3]), +process.argv[2] || 47999); console.log(s.url); }

// ---- the page behind a code's link, and the window of the sending program ----

const ROOT = path.join(APP, '../..'), PAGE = path.join(ROOT, 'internal/sendpage'), WINDOW = path.join(ROOT, 'desktop/send');
export const CODE = 'BS-000G-40R4-0M30-E209-185G-R3EZ'; // the bytes 0 to 13; the last one checks them
export const HANDLE = crypto.createHash('sha256').update(Buffer.concat([Buffer.from('burrow-v1 receive handle'), Buffer.from([...Array(14).keys()])])).digest('hex').slice(0, 32);
const PAGEKEY = crypto.createHash('sha256').update(Buffer.concat([Buffer.from('burrow-v1 receive page'), Buffer.from([...Array(14).keys()])])).digest('base64url');
const LOOK = path.join(PAGE, '..', 'look'); // what sendpage.Asset puts in front of send.css
const asset = f => { const n = path.basename(f), at = path.join(n.endsWith('.woff2') ? LOOK : PAGE, n); if (n === 'send.css') return [TYPE.css, Buffer.concat([path.join(LOOK, 'page.css'), at].map(x => fs.readFileSync(x)))]; if (n.endsWith('.woff2')) return ['font/woff2', fs.readFileSync(at)]; return fs.existsSync(at) && TYPE[extOf(n)] ? [TYPE[extOf(n)], fs.readFileSync(at)] : null; };
const listen = srv => new Promise(ok => srv.listen(0, '127.0.0.1', () => ok({ url: `http://127.0.0.1:${srv.address().port}`, close: () => { srv.closeAllConnections(); srv.close(); } })));

// sendPage: with here it is the device itself, which takes files as receive.go does;
// otherwise a Connect server in front of one. s: { here, programs, online, page, state,
// info, got: Map of path to bytes, beats, drop: how many requests to break off }
export function sendPage(s) {
  Object.assign(s, { got: new Map(), of: new Map(), open: new Map(), beats: [], log: [] });
  const sha = b => crypto.createHash('sha256').update(b).digest(), UNIT = 2 << 20;
  return listen(http.createServer(async (q, r) => {
    const u = new URL(q.url, 'http://x'), parts = u.pathname.split('/').slice(1), chunks = [];
    const send = (code, v, h = {}) => { r.writeHead(code, { 'Content-Type': 'application/json', ...h }); r.end(JSON.stringify(v)); };
    try { for await (const c of q) chunks.push(c); } catch { return; }
    const b = Buffer.concat(chunks);
    s.log.push(q.method + ' ' + u.pathname);
    if (u.pathname === '/send') {
      const list = (s.programs || []).map(([system, file, size]) => `<data hidden value="${file}" data-system="${system}" data-size="${size}"></data>`).join('');
      const html = fs.readFileSync(path.join(PAGE, 'page.html'), 'utf8').replace('{{.Name}}', 'Netspline').replace('{{.Base}}', 'netspline-send').replace('{{if .Here}} data-here{{end}}', s.here ? ' data-here' : '').replace(/\{\{range[^]*\{\{end\}\}/, list);
      r.writeHead(200, { 'Content-Type': TYPE.html, 'Content-Security-Policy': "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; font-src 'self'" }); return r.end(html);
    }
    if (parts[1] === 'page') { const a = asset(parts[2]); if (!a) return send(404, {}); r.writeHead(200, { 'Content-Type': a[0] }); return r.end(a[1]); }
    if (parts[1] === 'get') { r.writeHead(200, { 'Content-Type': 'application/octet-stream' }); return r.end('program'); }
    if (parts[0] !== 'send' || parts[1] !== HANDLE || s.online === false) return send(404, { error: 'nobody', code: 'nobody' });
    if (s.state) return send(410, { error: 'gone' }, { 'X-Burrow-Code-State': s.state });
    if (!parts[2]) return send(200, { online: true, page: s.here ? '' : s.page || '', ...(s.here && { name: 'Movies', note: '', left: -1, ends: 0, ...s.info }) });
    if (q.headers['x-burrow-code'] !== PAGEKEY) return send(401, { error: 'wrong code' });
    if (parts[2] === 'beat') { const v = JSON.parse(b); s.beats.push(v); return s.stop ? send(410, { error: 'stopped' }) : send(200, { paused: !!s.paused }); }
    if (s.paused) return send(423, { error: 'paused' });
    if (s.drop > 0 && ['put', 'pack'].includes(parts[2])) { s.drop--; return q.socket.destroy(); }
    const name = f => { for (let n = 1; ; n++) { const p = n > 1 ? `${f.p} (${n})` : f.p; if ((s.of.get(p) ?? f.k) === f.k) return p; } }; // by path and key, like receive.go
    const has = f => s.got.get(name(f))?.length === f.s, keep = (f, d) => { const p = name(f); s.of.set(p, f.k); s.got.set(p, d); };
    if (parts[2] === 'check') return send(200, { files: JSON.parse(b).files.map(f => (/~/.test(f.p) ? { err: 'can\u2019t have that name' } : { done: has(f) })) });
    if (parts[2] === 'open') return send(200, { files: JSON.parse(b).files.map(f => { const id = s.open.size + 1; s.open.set(id, { f, units: new Map() }); return { id, have: [] }; }) });
    if (parts[2] === 'put') {
      const x = s.open.get(+u.searchParams.get('f')); if (x?.f.k !== u.searchParams.get('k')) return send(409, { error: 'open it again' }); let n = +u.searchParams.get('n');
      for (let at = 0; at < b.length; n++) { const len = Math.min(UNIT, x.f.s - n * UNIT), d = b.subarray(at + 32, at + 32 + len); if (!sha(d).equals(b.subarray(at, at + 32))) return send(422, { error: 'damaged' }); x.units.set(n, d); at += 32 + len; }
      const done = x.units.size === Math.ceil(x.f.s / UNIT);
      if (done) keep(x.f, Buffer.concat([...x.units].sort((p, o) => p[0] - o[0]).map(y => y[1])));
      return send(200, { done });
    }
    if (parts[2] === 'pack') {
      const out = [];
      for (let at = 0; at < b.length;) { const n = b.readUInt32BE(at), h = JSON.parse(b.subarray(at + 4, at + 4 + n)); at += 4 + n; const d = b.subarray(at, at + h.s); at += h.s; if (sha(d).toString('hex') !== h.h) return send(422, { error: 'damaged' }); keep(h, d); out.push({}); }
      return send(200, { files: out });
    }
    return send(404, {});
  }));
}

// sendWindow: desktop/send without the window around it. s.view is what ui.go says.
export function sendWindow(s) {
  s.did = [];
  s.view = { product: 'Netspline', code: '', who: 'Bob Example', picks: [], last: '', ask: false, run: null, ...s.view };
  return listen(http.createServer((q, r) => {
    const u = new URL(q.url, 'http://x'), send = (type, b) => { r.writeHead(200, { 'Content-Type': type }); r.end(b); }, v = s.view, val = u.searchParams.get('v') || '';
    if (u.pathname === '/') return send(TYPE.html, fs.readFileSync(path.join(WINDOW, 'window.html')));
    if (u.pathname === '/window.js') return send(TYPE.js, fs.readFileSync(path.join(WINDOW, 'window.js')));
    if (u.pathname === '/wails/runtime.js') return send(TYPE.js, '');
    if (u.pathname.startsWith('/send/page/')) return send(...asset(u.pathname));
    let problem = '';
    if (u.pathname.startsWith('/do/')) {
      const what = u.pathname.slice(4); s.did.push(val ? `${what} ${val}` : what);
      if (what === 'code') { if (/BS(-?\w{4}){6}/.test(val)) v.code = CODE + '@connect.example.com'; else if (val) problem = 'That isn\u2019t the whole code. Copy it again, from BS- to the end, or copy the link.'; }
      if (what === 'who') v.who = val;
      if (what === 'files') v.picks.push({ name: 'Final cut.mov', path: 'D:\\Video\\Final cut.mov', dir: false });
      if (what === 'folder') v.picks.push({ name: 'Wedding raw', path: 'D:\\Video\\Wedding raw', dir: true });
      if (what === 'drop') v.picks.splice(+val, 1);
      if (what === 'forget') v.last = '';
      if (what === 'last') { v.last = ''; v.code = CODE; v.picks = [{ name: 'Wedding raw', path: 'D:\\Wedding raw', dir: true }]; }
      if (what === 'start') v.run = { ...RUN };
      if (what === 'pause') Object.assign(v.run, { paused: 'here', title: 'Paused' });
      if (what === 'resume') Object.assign(v.run, { paused: '', title: RUN.title });
      if (what === 'stop') Object.assign(v.run, { phase: 'stopped', ended: true, title: 'Stopped', detail: 'Send the same files again to go on where it stopped.' });
      if (what === 'more') v.run = null;
      if (what === 'stay') v.ask = false;
    }
    return send('application/json', JSON.stringify({ problem, view: v }));
  }));
}
export const RUN = { phase: 'sending', to: 'Movies', note: '', files: 1204, bytes: 212e9, files_done: 316, bytes_done: 58.3e9, link: 'direct', paused: '', waiting: '', failed: [], failed_count: 0, title: 'Sending to \u201cMovies\u201d', detail: '54.30 GB of 197.44 GB, 39.8 MB/s, about 61 minutes left', count: '316 of 1204 files', way: 'directly, from computer to computer', ended: false };
