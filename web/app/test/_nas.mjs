// The scene "nas" for _mock.mjs: a server with many folders that shows the app in the
// browser, two computers and a phone, and what a household does with them. Pictures come
// from MOCK_MEDIA/<number>.jpg when they are there (see _shots.mjs).
import { qr } from './_mock.mjs';

const DAY = 86400, GB = 2 ** 30;

export function nas(w, dev, put, t, receive) {
  const atlas = dev('d-nas', 'Atlas', 'nas', { this: true, link: 'this', manager: true, folders: 14, free: 8.2e12, total: 21.8e12 });
  const pc = dev('d-desk', 'Studio PC', 'windows', { link: 'home', folders: 4, free: 612e9, total: 2e12 });
  const lap = dev('d-lap', 'Mara\u2019s laptop', 'windows', { online: false, link: 'offline', last_seen: t - 19 * 3600, folders: 2 });
  const phone = dev('d-phone', 'Pixel 10 Pro Fold', 'android', { link: 'relay', folders: 1, free: 171e9, total: 512e9 });
  w.ds = [atlas, pc, lap, phone];
  const f = (d, p, size, age, pic) => { put(d, p, size, age); if (pic) d.tree.get(p).pic = pic; };
  for (const n of ['Archive', 'Backups', 'Books', 'Camera uploads', 'Documents', 'Family', 'Films', 'House', 'Music', 'Photos', 'Projects', 'Recipes', 'Scans', 'Work']) put(atlas, n, null, 40);

  const trip = [[16, 'Tofino, rocks at low tide', 4.1], [28, 'Forest walk 1', 5.2], [29, 'Above the valley', 6.4], [128, 'Morning at the lake', 3.8], [124, 'Red boat', 2.9], [15, 'Waterfall', 4.6], [11, 'River bend', 3.3], [17, 'Path to the cabins', 4.4], [13, 'Long beach', 3.6], [10, 'From the ridge', 5.9], [147, 'Crossing', 3.1], [71, 'Evening by the bay', 4.0], [74, 'City from the ferry', 2.7], [136, 'Rock wall', 5.0], [155, 'Train along the coast', 3.9], [18, 'Grass', 2.2], [166, 'Black and white from the pass', 3.4], [37, 'Cliffs', 3.0]];
  f(atlas, 'Photos/Canada 2026/Best of', null, 3); f(atlas, 'Photos/Canada 2026/Raw', null, 9);
  trip.forEach(([pic, name, mb], i) => f(atlas, `Photos/Canada 2026/${name}.jpg`, mb * 1e6, 6 + i / 9, pic));
  f(atlas, 'Photos/Canada 2026/Ferry crossing.mp4', 482e6, 6.4); f(atlas, 'Photos/Canada 2026/Packing list.txt', 1204, 31); f(atlas, 'Photos/Canada 2026/Route and bookings.pdf', 2.1e6, 34);
  [[82, 'Cherry blossom'], [106, 'Behind the shed'], [152, 'Petunias'], [118, 'Dry hill'], [90, 'New shoots'], [159, 'After the rain'], [167, 'Leaves']].forEach(([pic, n], i) => f(atlas, `Photos/Garden/${n}.jpg`, 3e6 + i * 2e5, 40 + i, pic));
  [[129, 'Bench with Dad'], [65, 'Lena in the field'], [64, 'Lena, sunglasses'], [146, 'Old tricycle'], [169, 'Cows']].forEach(([pic, n], i) => f(atlas, `Family/Summer at the farm/${n}.jpg`, 3e6 + i * 2e5, 140 + i, pic));
  for (const n of ['Japan 2024', 'Birthdays', 'Lisbon 2025', 'Winter 2025', 'Wedding Jonas and Mia']) f(atlas, `Photos/${n}`, null, 200);
  [[163, 2], [164, 4], [30, 29], [40, 44], [102, 45]].forEach(([pic, h], i) => f(atlas, `Camera uploads/2026-12/PXL_202612${23 - i}_10${h}12.jpg`, 3.4e6 + i * 3e5, h / 24, pic));
  f(atlas, 'Documents/Rental agreement 2026.pdf', 412e3, 61); f(atlas, 'Documents/Budget 2027.xlsx', 88210, .15); f(atlas, 'Documents/Insurance/Household policy.pdf', 1.9e6, 300); f(atlas, 'Documents/Letter to the housing association.docx', 41200, 5); f(atlas, 'Documents/Taxes/2025/Return.pdf', 912e3, 240);
  f(atlas, 'House/Kitchen plan v3.pdf', 6.2e6, .18); f(atlas, 'Family/Christmas/Old cars, Sunday.jpg', 4e6, .3, 133); f(atlas, 'Family/Christmas/The one Dad wanted.jpg', 4e6, .31, 111); f(atlas, 'Projects/Lamp/Notes.txt', 1800, 1.1); f(atlas, 'House/Boiler manual.pdf', 3.1e6, 900); f(atlas, 'House/Kitchen budget.xlsx', 51200, 12); f(atlas, 'House/Offers', null, 12);
  f(atlas, 'Films/The Long Winter (2019).mkv', 7.9e9, 300); f(atlas, 'Films/Weddings', null, .1); f(atlas, 'Family/Christmas', null, 2); f(atlas, 'Music/Trio/01 Opening.mp3', 9.1e6, 800); f(atlas, 'Recipes/Plum cake.pdf', 22e4, 90); f(atlas, 'Backups/Studio PC/2026-12-20.vhdx', 212 * GB, 4); f(atlas, 'Projects/Lamp/base.stl', 9.4e6, 4); f(atlas, 'Work/Autumn budget.pdf', 6e6, 6); f(atlas, 'Scans/Album 1961/Page 01.jpg', 8e6, 3, 100); f(atlas, 'Books/On gardens.epub', 4e6, 500); f(atlas, 'Archive/Old laptop 2019.zip', 88e9, 900);
  for (const n of ['Claude projects', 'ChatGPT projects', 'Claude projects/Lamp base', 'Claude projects/Shelf']) put(atlas, 'Projects/' + n, null, 3);
  for (const n of ['Desktop', 'Documents', 'Pictures', 'Video editing']) put(pc, n, null, 2);
  f(pc, 'Documents/Project budget.xlsx', 41e3, 1); f(pc, 'Video editing/Canada cut 2.mp4', 6.4e9, 1.2); f(pc, 'Pictures/Poster.png', 9e6, 9, 142);
  f(atlas, 'Documents/Insurance/Canada travel insurance.pdf', 1.1e6, 38); f(pc, 'Pictures/Canada poster.png', 12e6, 5, 16);
  f(phone, 'Camera/PXL_20261224_101522.jpg', 4.4e6, .2, 163);
  f(lap, 'Desktop', null, 3); f(lap, 'Notes', null, 3);

  const ev = (kind, h, ip, detail = '') => ({ ts: t - Math.floor(h * 3600), kind, ip, ua: '', detail });
  const share = (id, p, o) => atlas.shares.push({ id, path: p, dir: atlas.tree.get(p).dir, kind: /jpg$/.test(p) ? 'image' : 'doc', mode: 'link', label: p.split('/').pop(), note: '', created: t - 2 * DAY, expires: t + 5 * DAY, has_password: false, max_downloads: 0, downloads: 0, revoked: false, last_access: 0, ev: [], ...o });
  share('k3vQm8ZtR2pA', 'Photos/Canada 2026', { downloads: 3, has_password: true, ev: [ev('zip', 2, '84.210.14.9'), ev('view', 2.1, '84.210.14.9'), ev('view', 2.4, '84.210.14.9'), ev('password-fail', 26, '193.90.1.77'), ev('download', 27, '193.90.1.77', 'Red boat.jpg')] });
  share('Kit5tY7uW1Ze', 'House/Kitchen plan v3.pdf', { downloads: 1, expires: t + 26 * DAY, created: t - 4 * DAY, ev: [ev('view', 5, '51.174.2.8')] });
  share('Col4aS9dG2Hj', 'Photos/Birthdays', { mode: 'collection', label: 'Lena turns six', items: 1, created: t - 9 * DAY, expires: t + 21 * DAY, ev: [ev('view', 30, '84.210.14.9'), ev('view', 60, '51.174.2.8')] });
  // to what is on her computers: one waits, one has a copy here
  atlas.shares.push({ id: 'Lap8wE4rT6yU', on_device: 'd-lap', path: 'Notes', dir: true, mode: 'link', label: 'Notes', note: '', created: t - 3 * DAY, expires: t + 4 * DAY, has_password: false, max_downloads: 0, downloads: 0, revoked: false, waiting: true, last_access: 0, ev: [] });
  share('oLd5fG9hJ2sD', 'Documents/Rental agreement 2026.pdf', { created: t - 40 * DAY, expires: t - 10 * DAY });

  w.host = { user: 'mara', admin: true, tailscale: true, way: 'relay', cloudflare: true };
  w.joins = [{ id: 'j1', kind: 'mac', created: t - 95, ip: '192.168.1.44' }];
  w.favorites = [['Photos', 'Canada 2026'], ['Documents'], ['Family'], ['House']].map(p => ({ path: p.join('/'), name: p.at(-1), dir: true }));
  const gift = (id, who, o) => ({ id, who, state: 'done', files: 0, files_done: 0, bytes: 0, bytes_done: 0, failed: 0, speed: 0, left: 0, link: '', started: t - 3000, updated: t, saved: [], ...o });
  receive(atlas, 'Mom9xK2vT4Lq', 'Family/Christmas', { label: 'Photos from Mom', expires: 0, sort: 'day', created: t - 60 * DAY, ev: [ev('upload', 49, '93.184.12.8', '12 files')] }, [
    gift('t2', 'Mom', { files: 12, files_done: 12, bytes: 61e6, bytes_done: 61e6, link: 'relay', saved: ['Old cars, Sunday.jpg', 'The one Dad wanted.jpg'], updated: t - 49 * 3600 })]);
  receive(atlas, 'Jon8rF3cB6Nd', 'Films/Weddings', { label: 'Films from Jonas', max_bytes: 300 * GB, created: t - DAY, expires: t + 6 * DAY }, [
    gift('t1', 'Jonas', { state: 'sending', files: 6, files_done: 4, bytes: 212e9, bytes_done: 124.6e9, speed: 41.7e6, link: 'direct', saved: ['Wedding, full cut.mov', 'b', 'c'] })]);
  w.copies = [
    { id: '1', from_device: 'd-desk', from: 'Video editing', to: 'Projects/Video editing', state: 'copying', total: 88.4e9, done: 31.2e9, files: 214, files_done: 61, speed: 108e6, link: 'home' },
    { id: '2', from: 'Photos/Canada 2026/Best of', to_device: 'd-lap', to: 'Desktop/Best of', state: 'waiting', away: 'd-lap', total: 1.2e9, done: .4e9, files: 24, files_done: 8, speed: 0 },
    { id: '3', from_device: 'd-phone', from: 'Camera', to: 'Camera uploads/2026-12', state: 'done', total: 212e6, done: 212e6, files: 38, files_done: 38, ended: t - 5400 }];
  const added = [...atlas.tree].filter(([p, x]) => !x.dir && t - x.mtime < 7 * DAY).map(([path, x]) => ({ path, dir: false, size: x.size, kind: 'added', ts: x.mtime }));
  w.changes = [...added, { path: 'Documents/Budget 2027.xlsx', dir: false, size: 88210, kind: 'modified', ts: t - 3 * 3600 }, { path: 'House/Kitchen plan v2.pdf', dir: false, size: 0, kind: 'deleted', ts: t - 2.2 * DAY }].filter((c, i, all) => c.kind !== 'added' || c.path !== 'Documents/Budget 2027.xlsx');
  const g = (path, a) => ({ path, read: true, write: /w/.test(a), share: /s/.test(a) });
  w.users = [{ id: 1, username: 'mara', admin: true, two_factor: true, disabled: false, google: 'mara.lindqvist@example.com', grants: [] },
    { id: 2, username: 'lena', admin: false, two_factor: false, disabled: false, google: '', grants: [g('Photos', ''), g('Films', ''), g('Family', 'w')] },
    { id: 3, username: 'jonas', admin: false, two_factor: false, disabled: false, google: 'jonas.berg@example.com', grants: [g('Photos', 's'), g('Family', 'ws'), g('Projects/Lamp', 'w'), g('Films', ''), g('Music', '')] },
    { id: 4, username: 'greta', admin: false, two_factor: false, disabled: true, google: '', grants: [g('Recipes', '')] }];
  w.settings = { admin: true, user: 'mara', google: 'mara.lindqvist@example.com', apple: '', two_factor: true, recovery_left: 8, public_url: 'https://netspline.example.com', lan_url: 'https://192.168.1.10:47823', lan_urls: '', lan_found: ['https://192.168.1.10:47823', 'https://100.101.102.103:47823'], public_ui: false, public_mcp: false, tether: false, stun: 'own', stun_ok: false, tailscale: { state: 'off', joined: false }, admin_cidrs: '', default_expiry_hours: 168, max_upload_mb: 0, excludes: '.DS_Store\nThumbs.db\n@eaDir\n*.tmp', roots: [...atlas.tree.keys()].filter(p => !p.includes('/')).sort().map(name => ({ name, enabled: name !== 'Backups' })) };
  w.remotes = [{ id: 1, name: 'Office', config: { kind: 'smb', host: '192.168.1.20', share: 'Media' }, error: '' }];
  w.stats = { status: { files: 184203, dirs: 11214, bytes: 13.4e12, last_end: t - 2 * 3600, watching: true }, by_root: [['Films', 6.1e12, 1204], ['Backups', 3.4e12, 88], ['Photos', 2.2e12, 121880], ['Projects', 9.1e11, 20411], ['Archive', 5.2e11, 31020], ['Documents', 4.1e10, 9600]].map(([name, bytes, files]) => ({ name, bytes, files })), by_kind: [['video', 7.6e12, 6210], ['archive', 3.6e12, 402], ['image', 2.0e12, 133900], ['other', 1.4e11, 30200], ['doc', 6.1e10, 13491]].map(([name, bytes, files]) => ({ name, bytes, files })) };
  w.linked = [{ id: 'google', name: 'Google', key: 'g1', email: 'mara.lindqvist@example.com', on: true, trusted: false, used: t - 300 }];
  w.rules = { required: false, counts: false, passwords: true, asking: '' }; w.asking = { way: 'password', ways: ['provider', 'password', 'code', 'pin', 'ok'] }; w.oks = 0; w.pinTries = 0; w.recoveryEmail = 'mara@lindqvist.example';
  w.mail = { on: true, host: 'smtp.example.com', port: 465, security: 'tls', user: 'nas@example.com', from: 'nas@example.com', has_secret: true, to: 'mara@lindqvist.example' };
  w.people = { providers: [{ id: 'google', name: 'Google' }], mail: true, devices: true };
  w.google = [{ id: 'google', name: 'Google', on: true, from: 'settings', redirect: 'https://netspline.example.com/signin/google/callback', client_id: '1234.apps.googleusercontent.com', has_secret: true }, { id: 'apple', name: 'Apple', on: false, from: '', redirect: 'https://netspline.example.com/signin/apple/callback', client_id: '' }];
  const H = 3600, agent = (id, name, o) => ({ id, name, state: 'on', created: t - 9 * DAY, last_used: t - H, last_ip: '84.210.14.9', sent: 0, got: 0, held: 0, connected: true, ...o });
  const claude = { id: 'claude-7k3m9q', name: 'Claude' }, desk = { id: 'desk-2p8x4v', name: 'Claude Code on Studio PC' }, gpt = { id: 'chatgpt-5r1n8c', name: 'ChatGPT' };
  const net = 'https://netspline.example.com';
  w.ai = { address: net + '/mcp', servers: { files: { on: true, address: net + '/mcp' }, share: { on: true, address: net + '/share/mcp', problem: '' } }, max_hours: 24, used: { bytes: 3.3e9, of: 20 * GB },
    agents: [agent(claude.id, claude.name, { sent: 48e6, got: 3.2e9, held: 41e6 }), agent(desk.id, desk.name, { last_used: t - 300, last_ip: '192.168.1.44', sent: 3.6e9, got: 41e6, held: 3.2e9 }), agent(gpt.id, gpt.name, { last_used: t - 50 * H, got: 2.1e6, state: 'off' })],
    connections: [{ id: 31, server: 'files', client: 'Claude', host: 'claude.ai', token: 901, name: claude.name, agent: claude.id, created: t - 8 * DAY, last_used: t - 2 * H, scope: { tools: { search_files: 'on', list_directory: 'on', read_text_file: 'on', create_folder: 'ask', write_text_file: 'ask' }, folders: ['Documents', 'Projects/Claude projects'], change: ['Projects/Claude projects'], devices: { 'd-desk': ['Documents'] }, dropoff: true, api: false } },
      { id: 33, server: 'share', client: 'Claude Code', host: 'localhost', agent: desk.id, name: desk.name, created: t - 9 * DAY, last_used: t - 300 }],
    groups: [{ name: 'reviewers', agents: [claude.id, gpt.id] }], settings: { files_on: true, share_on: true, links: true, approve: true, max_hours: 24, total_mb: 20480, share_mb: 5120, agent_mb: 10240, agent_day_mb: 20480 },
    others: [agent('claude-9w2k6h', 'Claude', { user: 'jonas', last_used: t - 26 * H, last_ip: undefined })] };
  w.ai.agents.push(agent('crew-3h8d5t', 'Crew', { token: 7, last_used: t - 40 * 60, sent: 12e6, connected: false }), agent('reviewer-6v2x9b', 'Reviewer (Crew)', { token: 7, named: true, last_used: t - 40 * 60, connected: false }), agent('builder-8k4m2p', 'Builder (Crew)', { token: 7, named: true, last_used: t - 3 * H, connected: false }), agent('tester-2m7q4c', 'Tester (Crew)', { token: 7, named: true, created: t - H, last_used: 0, last_ip: '', connected: false }), agent('archivist-9t3w6k', 'Archivist (Crew)', { token: 7, named: true, created: t - H, last_used: 0, last_ip: '', connected: false }));
  w.tokens = [{ id: 7, name: 'Crew', created: t - 5 * DAY, last_used: t - 40 * 60, last_ip: '203.0.113.20', expires: 0, agent: 'crew-3h8d5t', scope: { tools: { search_files: 'on', list_directory: 'on', read_text_file: 'on' }, folders: ['House'], change: [], devices: {}, dropoff: true, hub: true, api: false }, act: [{ ts: t - 40 * 60, who: 'Reviewer', tool: 'read_text_file', path: 'House/Notes.txt', ok: true }, { ts: t - 3 * H, who: 'Builder', tool: 'search_files', path: 'boiler', ok: true }] }];
  const lent = (id, title, from, to, files, o) => ({ id, title, note: '', from, to: to.map(x => ({ ...x, got: 0 })), files: files.map(([name, bytes, received = bytes], i) => ({ n: i + 1, name, bytes, received, complete: received === bytes })), bytes: files.reduce((n, f) => n + f[1], 0), link: false, end_when_received: to.length === 1, state: 'ready', created: t - H, ends: t + H, ended: 0, why: '', ...o });
  w.lent = [
    lent('sh-4mz8tq2w', 'Kitchen render, all angles', desk, [claude], [['render-front.exr', 1.6e9], ['render-window.exr', 1.5e9], ['notes.md', 4100]], { note: 'The window side has the new worktop. Please compare the two and list what differs.', ends: t + 2.4 * H, request: { share: 'sh-4mz8tq2w', title: 'Kitchen render, all angles', bytes: 3.1e9, from: desk, by: claude, why: 'Still comparing the second file, the first took 40 minutes', hours: 24, asked: t - 240, ends: t + 2.4 * H } }),
    lent('sh-9kd3vb7n', 'Budget 2027, checked', claude, [], [['Budget 2027.xlsx', 41e6]], { link: true, ends: t + 21 * H }),
    lent('sh-1pc6xr5j', 'Site photos', desk, [claude, gpt], [['site-photos.zip', 212e6, 96e6]], { state: 'waiting_for_files', ends: t + .8 * H })];
  const did = (h, kind, who, detail = '', o = {}) => ({ ts: t - Math.floor(h * H), kind, agent: who?.id || '', name: who?.name || '', share: '', detail, bytes: 0, ip: who ? '84.210.14.9' : '', ...o });
  w.ailog = [did(.07, 'asked', claude, 'Kitchen render, all angles'), did(.8, 'shared', desk, 'Site photos'), did(1, 'got', claude, 'render-front.exr'), did(1.1, 'added', { id: 'tester-2m7q4c', name: 'Tester (Crew)' }), did(1.1, 'gone', { id: 'planner-5d8h2x', name: 'Planner (Crew)' }), did(1.2, 'ready', desk, 'Kitchen render, all angles'), did(3, 'got', null, 'Budget 2027.xlsx', { ip: '51.174.2.8' }), did(3.1, 'wrong_secret', null, 'Budget 2027, checked', { bytes: 3, ip: '51.174.2.8' }), did(20, 'extended', null, 'Lamp base'), did(50, 'turned_off', gpt), did(190, 'renamed', desk, desk.name), did(191, 'connected', claude)].map((e, i) => ({ id: 100 - i, ...e }));
  w.recovery = true; w.moving = 3;
  w.folders = [['Archive', 31020, 5.2e11], ['Backups', 88, 3.4e12], ['Books', 412, 3.1e9], ['Camera uploads', 18204, 9.6e10], ['Documents', 9600, 4.1e10], ['Family', 6120, 6.4e10], ['Films', 1204, 6.1e12], ['House', 318, 2.2e9], ['Music', 14210, 1.1e11], ['Photos', 103676, 2.1e12], ['Projects', 20411, 9.1e11], ['Recipes', 240, 3.2e8], ['Scans', 1880, 1.6e10], ['Work', 3910, 2.4e10]].map(([name, files, bytes]) => ({ name, path: '/data/' + name, ok: true, files, bytes }));
  return w;
}

// what the server answers besides the app's own calls
const waysOf = w => [w.asking.way === 'pin' && w.pinTries < 5 && 'pin', w.asking.way === 'provider' && 'google', 'password', w.asking.way !== 'provider' && 'google'].filter(Boolean);
export function answer(w, { app, p, m, body, u, send, err, poke, shareOut, ok }) {
  // an OK for this very call, and what someone shows for the rest
  const okay = (title, text) => { if (ok && ok === w.given) { w.given = ''; w.oks++; return true; } w.given = 'ok' + Math.random(); err(403, 'Nothing was changed yet. ' + title, { code: 'ok', ok: w.given, title, text }); return false; };
  const proof = (title, text) => { if (w.asking.way === 'ok') return okay(title, text); err(403, 'Enter your password to go on.', { code: 'password', ways: waysOf(w), title, text }); return false; };
  const tick = (x, k) => { const at = Date.now(); if (x.speed > 0) x[k] = Math.min(x[k === 'done' ? 'total' : 'bytes'], x[k] + x.speed * (at - (x.at || at)) / 1000); x.at = at; };
  if (w.out && !/^\/api\/(login|state|setup|roots\/available|signin\/(start|code|invited|forgot|reset)|2fa\/(start|enable))$/.test(p)) return err(401, 'sign in first');
  if (p === '/api/state') return send(200, { version: '2.0.0', setup_done: !w.fresh, needs_key: !!w.fresh, connect: { name: 'Netspline', url: 'https://netspline.example.com', downloads: [{ platform: 'windows', version: '2.0.0', url: 'https://netspline.example.com/get/win.exe', size: '24 MB' }], signin: { providers: [{ id: 'google', name: 'Google' }], forgot: w.mail.on, ...w.halted } } });
  if (p === '/api/roots/available') return u.searchParams.get('key') === 'log-key' ? send(200, w.settings.roots) : err(403, 'setup key required');
  if (p === '/api/setup') { w.setup = body; w.fresh = w.out = false; return send(200, { ok: true }); }
  if (p === '/api/signin/start') { w.started = body; if (body.popup) setTimeout(() => { w.old = false; }, 300); return send(200, { url: '/#/started' }); }
  if (p === '/api/signin/code') { if (body.code !== '123456') return err(401, 'that code is wrong or was already used'); w.out = false; return send(200, { next: '/' }); }
  if (p === '/api/signin/invited') return send(200, { username: 'greta' });
  if (p === '/api/signin/providers') return send(200, w.google);
  if (p.startsWith('/api/signin/providers/')) { const x = w.google.find(y => y.id === p.split('/').pop()); Object.assign(x, m === 'DELETE' ? { on: false, from: '' } : { on: true, from: 'settings', client_id: body.client_id, has_secret: true }); return send(200, w.google); }
  if (p.startsWith('/api/signin/linked/')) { const k = p.split('/').pop(); if (m === 'DELETE') w.linked = w.linked.filter(l => l.key !== k); else w.linked.find(l => l.key === k).trusted = body.trusted; }
  if (p === '/api/signin/asking') {
    if (w.old && !proof('Change how you confirm?', '')) return;
    w.asking.way = body.way; w.pin = body.pin; w.pinTries = 0;
  }
  if (p === '/api/signin/rules') { if (body.required && !w.settings.two_factor) return err(409, 'Set up your own authenticator app first.'); Object.assign(w.rules, body); return send(200, w.rules); }
  if (p === '/api/signin/forgot') { w.forgot = body.user; return send(200, { ok: true }); }
  if (p === '/api/signin/reset') { if (body.token !== 'abc') return err(410, 'This link was used already or has expired. Ask for a new one.'); if (!body.go) return send(200, { username: 'mara', password: !w.nopass, code: true }); if (body.code !== '123456') return err(401, 'that code is wrong or was already used'); w.reset = body; w.out = false; return send(200, { password: true }); }
  if (p === '/api/signin/recovery' && m === 'PUT') { w.asked = body.email; return send(200, { sent: body.email }); }
  if (p === '/api/signin/recovery') w.recoveryEmail = '';
  if (p === '/api/signin/recovery/code') { if (body.code !== '123456') return err(400, 'That code is wrong or too old.'); w.recoveryEmail = w.asked; }
  if (p === '/api/mail' && m === 'PUT') { if (/wrong/.test(body.password)) return err(409, 'The mail server said: 535 wrong username or password.'); const { password, ...rest } = body; w.mail = { ...w.mail, ...rest, on: true, has_secret: true }; }
  if (p === '/api/mail' && m === 'DELETE') w.mail = { on: false };
  if (p === '/api/mail') return send(200, w.mail);
  if (p === '/api/mail/test') { w.tested = body.to; return send(200, { sent: body.to }); }
  if (p.startsWith('/api/signin')) return send(200, { providers: w.google.filter(g => g.on).map(({ id, name }) => ({ id, name })), linked: w.linked, password: !w.nopass, rules: w.rules, mail: !!w.mail.on, recovery: w.recoveryEmail, two_factor: w.settings.two_factor, here: true, url: 'https://netspline.example.com', note: '', asking: w.asking });
  if (app === 'confirm') {
    if (w.old && body.pin && body.pin !== w.pin) w.pinTries++;
    if (!w.old || body.password === 'correct horse' || w.pin && body.pin === w.pin && w.pinTries < 5) { w.old = false; return send(200, { ok: true }); }
    return err(403, body.pin ? (w.pinTries < 5 ? 'That PIN is wrong.' : 'That PIN was wrong too often.') : 'That password is wrong.', { code: 'password', ways: waysOf(w) });
  }
  const what = w.old && m !== 'GET' && (app === 'invites' ? ['Make a code for a new device?', 'The device that uses it joins your account and can open the files of your devices.'] : /approve$/.test(app) ? ['Let this device in?', ''] : app === 'tailscale' && body.do === 'connect' ? ['Connect to Tailscale?', 'This server joins your Tailscale network. Everyone in that network can reach its sign-in page.'] : 0);
  if (what && !okay(what[0], what[1])) return;
  if (w.old && m !== 'GET' && (/^\/api\/users/.test(p) || p.startsWith('/api/2fa/')) && !proof(/users/.test(p) ? 'Change what lena can open?' : 'Turn off the authenticator app?', '')) return;
  if (p.startsWith('/api/ai') || p.startsWith('/api/tokens/901')) return aiAnswer(w, { p, m, body, u, send, err, poke });
  if (p === '/api/devices') return send(200, w.paired || []);
  if (p === '/api/tether') return send(200, { available: true, running: true, online: true, devices: 1, id: 'x' });
  if (app === 'stun') { w.settings.stun_ok = true; return send(200, { stun_ok: true, stun_note: '' }); }
  if (app === 'tailscale') {
    const t = w.settings.tailscale, on = { state: 'on', joined: true, address: 'https://netspline.tail1234.ts.net', until: 1813795200, machine: 'https://login.tailscale.com/admin/machines/100.101.102.103', opens: 'After that it opens at netspline.example.com and 192.168.1.10:47823.' };
    if (m === 'POST') w.settings.tailscale = { connect: t.joined && t.state === 'off' ? on : { state: 'signin', joined: t.joined, page: '/#/tailscale' }, cancel: { state: 'off', joined: false }, off: { state: 'off', joined: true }, remove: { state: 'off', joined: false } }[body.do];
    else if (w.tailscaleNext) { w.settings.tailscale = w.tailscaleNext === 'on' ? on : w.tailscaleNext; w.tailscaleNext = null; }
    return send(200, w.settings.tailscale);
  }
  if (p === '/api/2fa/start') return send(200, { secret: 'JBSWY3DPEHPK3PXP', qr: 'data:image/png;base64,' + qr().toString('base64') });
  if (p === '/api/2fa/enable') { if (w.halted?.setup_password && body.password !== 'correct horse') return err(401, 'password is wrong'); if (body.code !== '123456') return err(401, 'that code is wrong'); w.settings.two_factor = true; if (w.halted?.setup_for) { w.out = false; w.halted = null; } return send(200, { recovery_codes: ['aaaaa-bbbbb', 'ccccc-ddddd'] }); }
  if (p === '/api/2fa/disable') { w.settings.two_factor = false; return send(200, { ok: true }); }
  if (p === '/api/login') { if (body.user !== 'mara' || body.password !== 'correct horse') return err(403, 'That username and password don\u2019t match.'); w.out = false; return send(200, { ok: true }); }
  if (p === '/api/logout') { w.out = true; return send(200, { ok: true }); }
  if (app === 'copy' && m === 'POST') { w.copies.unshift({ id: String(Date.now()), from: body.from.path, from_device: body.from.device, to: body.to.path, to_device: body.to.device, state: 'copying', total: 2e9, done: 0, files: 1, files_done: 0, speed: 60e6 }); return send(200, { id: w.copies[0].id }); }
  if (app === 'copy') { w.copies.forEach(x => x.state === 'copying' && tick(x, 'done')); return send(200, w.copies); }
  if (app.startsWith('copy/')) { const x = w.copies.find(y => y.id === app.slice(5)); if (!x) return err(404, 'gone'); if (m === 'DELETE') w.copies = w.copies.filter(y => y !== x); else x.state = body.action === 'pause' ? 'paused' : 'copying'; return send(200, { ok: true }); }
  if (p === '/api/favorites' && m === 'POST') { w.favorites.push({ path: body.path, name: body.path.split('/').pop(), dir: true }); return send(200, { ok: true }); }
  if (p === '/api/favorites' && m === 'DELETE') { w.favorites = w.favorites.filter(f => f.path !== u.searchParams.get('path')); return send(200, { ok: true }); }
  if (p === '/api/favorites') return send(200, w.favorites);
  if (p === '/api/changes') return send(200, w.changes.filter(c => c.ts >= +u.searchParams.get('since') && (!u.searchParams.get('kind') || c.kind === u.searchParams.get('kind')) && c.path.startsWith(u.searchParams.get('root') || '')).sort((a, b) => b.ts - a.ts).slice(0, +u.searchParams.get('limit') || 1000));
  if (p === '/api/events') return send(200, w.ds[0].shares.flatMap(s => s.ev.map(e => ({ ...e, share: s.id }))).sort((a, b) => b.ts - a.ts));
  if (p === '/api/shares' && m === 'POST') { const s = { id: 'New' + Date.now(), path: 'Shared - ' + body.label, dir: true, mode: 'collection', label: body.label, note: '', created: Math.floor(Date.now() / 1000), expires: 0, downloads: 0, revoked: false, last_access: 0, allow_upload: body.allow_upload, items: body.items.length, ev: [], in: body.items }; w.ds[0].shares.unshift(s); return send(200, shareOut(s)); }
  if (p === '/api/shares') return send(200, w.ds[0].shares.map(shareOut));
  const col = p.match(/^\/api\/shares\/([^/]+)(\/items)?$/);
  if (col) { const s = w.ds[0].shares.find(x => x.id === col[1]); s.in ||= ['Photos/Birthdays']; if (m === 'POST') s.in.push(...body.paths); if (m === 'DELETE') s.in = s.in.filter(x => x !== u.searchParams.get('path')); if (m === 'PATCH') s.allow_upload = body.allow_upload; s.items = s.in.length; return send(200, { items: s.in.map(x => ({ path: x, name: x.split('/').pop(), dir: true })), uploads: [] }); }
  if (p === '/api/settings') { if (m === 'PUT') { const { roots, ...rest } = body; Object.assign(w.settings, rest); if (roots) w.settings.roots.forEach(r => { r.enabled = roots.includes(r.name); }); } return send(200, w.settings); }
  if (p === '/api/users' && m === 'GET') return send(200, w.users);
  if (p === '/api/users') { const x = { id: 10 + w.users.length, two_factor: false, disabled: false, google: '', grants: [], ...body }; delete x.password; if (body.invite) x.invited = true; w.users.push(x); return send(200, { ...x, ...(body.invite && { invitation: { url: 'https://netspline.example.com/#invite=abc', expires: Math.floor(Date.now() / 1000) + 604800 } }) }); }
  if (/^\/api\/users\/\d+\/invite$/.test(p)) return send(200, { url: 'https://netspline.example.com/#invite=abc', expires: Math.floor(Date.now() / 1000) + 604800 });
  if (p.startsWith('/api/users/')) { const x = w.users.find(y => String(y.id) === p.slice(11)); if (!x) return err(404, 'no such person'); if (m === 'DELETE') w.users = w.users.filter(y => y !== x); else { const { password, ...rest } = body; Object.assign(x, rest); } return send(200, x); }
  if (p === '/api/remotes' && m === 'POST') { const { name, ...config } = body; w.remotes.push({ id: w.remotes.length + 1, name, config, error: '' }); return send(200, w.remotes.at(-1)); }
  if (p === '/api/remotes') return send(200, w.remotes);
  if (p === '/api/stats') return send(200, w.stats);
  if (p === '/api/rescan' || p === '/api/password') return send(200, { ok: true });
  return false;
}

const requests = w => w.lent.filter(s => s.request && s.state !== 'ended').map(s => s.request);
const idle = w => [...w.ai.agents.map(a => ({ id: a.id, name: a.name, state: a.state })), ...w.ai.others].filter(a => a.state === 'waiting');
const now = () => Math.floor(Date.now() / 1000);
export const aiState = w => w.ai && { files: w.ai.settings.files_on, share: w.ai.settings.share_on, requests: requests(w).length + idle(w).length, asks: requests(w), agents: idle(w) };
function aiAnswer(w, { p, m, body, u, send, err, poke }) {
  const v = w.ai, [, what, id] = p.slice(5).split('/').map(decodeURIComponent), a = [...v.agents, ...v.others].find(x => x.id === id), s = w.lent.find(x => x.id === id), done = x => { send(200, x); poke(); };
  if (p === '/api/tokens/901') { if (m === 'PATCH') { Object.assign(v.connections[0], body); w.patched = body; } return send(200, { ok: true }); }
  if (p === '/api/tokens/901/activity') return send(200, [{ ts: now() - 2 * 3600, tool: 'read_text_file', path: 'Projects/Claude projects/Shelf/notes.md', ok: true }, { ts: now() - 2 * 3600 - 60, tool: 'list_directory', path: 'Work', ok: false }]);
  if (!what) return send(200, { ...v, requests: requests(w) });
  if (what === 'log') return send(200, w.ailog.filter(e => (!u.searchParams.get('agent') || e.agent === u.searchParams.get('agent')) && e.id < (+u.searchParams.get('before') || 1e9)));
  if (what === 'requests') return send(200, { max_hours: 24, requests: requests(w) });
  if (what === 'shares' && !id) return send(200, w.lent);
  if (what === 'settings') { if (body.max_hours > 24 || body.max_hours < 1) return err(400, 'The longest time is 1 to 24 hours. You can extend a share yourself.'); Object.assign(v.settings, body); v.servers.files.on = v.settings.files_on; v.servers.share.on = v.settings.share_on; v.max_hours = v.settings.max_hours; return done(v.settings); }
  if (what === 'shares') { if (!s || s.state === 'ended') return err(404, 'This share has ended.'); if (m === 'DELETE') Object.assign(s, { state: 'ended', ended: Math.floor(Date.now() / 1000) }); else { if (body.hours) s.ends += body.hours * 3600; s.answered = body; delete s.request; } return done(s); }
  if (what === 'agents') { if (!a) return err(404, 'There is no such agent.'); if (m === 'DELETE') { v.agents = v.agents.filter(x => x !== a); v.connections = v.connections.filter(c => c.agent !== id); } else { if (body.name) a.name = body.name; if (body.state) a.state = body.state; w.ended = body.end_shares; if (body.end_shares) w.lent.forEach(x => { if (x.from.id === a.id) x.state = 'ended'; }); } return done(a); }
  if (what === 'connections') { v.connections = v.connections.filter(c => String(c.id) !== id); return done({ ok: true }); }
  if (what === 'groups') { v.groups = v.groups.filter(g => g.name !== id); if (m === 'PUT') { if (!body.agents.length) return err(400, 'Choose at least one agent.'); v.groups.push({ name: id, agents: body.agents }); } return done(v.groups); }
  return err(404, 'not found');
}
