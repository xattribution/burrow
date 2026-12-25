// The scene "nas" for _mock.mjs: a server with many folders that shows the app in the
// browser, two computers and a phone, and what a household does with them. Pictures come
// from MOCK_MEDIA/<number>.jpg when they are there (see _shots.mjs).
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
  for (const n of ['Desktop', 'Documents', 'Pictures', 'Video editing']) put(pc, n, null, 2);
  f(pc, 'Documents/Project budget.xlsx', 41e3, 1); f(pc, 'Video editing/Canada cut 2.mp4', 6.4e9, 1.2); f(pc, 'Pictures/Poster.png', 9e6, 9, 142);
  f(atlas, 'Documents/Insurance/Canada travel insurance.pdf', 1.1e6, 38); f(pc, 'Pictures/Canada poster.png', 12e6, 5, 16);
  f(phone, 'Camera/PXL_20261224_101522.jpg', 4.4e6, .2, 163);
  f(lap, 'Desktop', null, 3); f(lap, 'Notes', null, 3);

  const ev = (kind, h, ip, detail = '') => ({ ts: t - Math.floor(h * 3600), kind, ip, ua: '', detail });
  const share = (id, p, o) => atlas.shares.push({ id, path: p, dir: atlas.tree.get(p).dir, kind: /jpg$/.test(p) ? 'image' : 'doc', mode: 'link', label: p.split('/').pop(), note: '', created: t - 2 * DAY, expires: t + 5 * DAY, has_password: false, max_downloads: 0, downloads: 0, revoked: false, last_access: 0, ev: [], ...o });
  share('k3vQm8ZtR2pA', 'Photos/Canada 2026', { downloads: 3, has_password: true, ev: [ev('zip', 2, '84.210.14.9'), ev('view', 2.1, '84.210.14.9'), ev('view', 2.4, '84.210.14.9'), ev('password-fail', 26, '193.90.1.77'), ev('download', 27, '193.90.1.77', 'Red boat.jpg')] });
  share('Kit5tY7uW1Ze', 'House/Kitchen plan v3.pdf', { downloads: 1, expires: t + 26 * DAY, created: t - 4 * DAY, ev: [ev('view', 5, '51.174.2.8')] });
  share('Col4aS9dG2Hj', 'Photos/Birthdays', { mode: 'collection', label: 'Lena turns six', created: t - 9 * DAY, expires: t + 21 * DAY, ev: [ev('view', 30, '84.210.14.9'), ev('view', 60, '51.174.2.8')] });
  share('oLd5fG9hJ2sD', 'Documents/Rental agreement 2026.pdf', { created: t - 40 * DAY, expires: t - 10 * DAY });

  w.host = { user: 'mara', admin: true };
  w.joins = [{ id: 'j1', kind: 'mac', created: t - 95, ip: '192.168.1.44' }];
  w.favorites = [['Photos', 'Canada 2026'], ['Documents'], ['Family'], ['House']].map(p => ({ path: p.join('/'), name: p.at(-1), dir: true }));
  const gift = (id, who, o) => ({ id, who, state: 'done', files: 0, files_done: 0, bytes: 0, bytes_done: 0, failed: 0, speed: 0, left: 0, link: '', started: t - 3000, updated: t, saved: [], ...o });
  receive(atlas, 'Mom9xK2vT4Lq', 'Family/Christmas', { label: 'Photos from Mom', expires: 0, sort: 'day', created: t - 60 * DAY, ev: [ev('upload', 49, '93.184.12.8', '12 files')] }, [
    gift('t2', 'Mom', { files: 12, files_done: 12, bytes: 61e6, bytes_done: 61e6, link: 'relay', saved: ['Christmas market', 'b'], updated: t - 49 * 3600 })]);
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
  w.settings = { admin: true, user: 'mara', google: 'mara.lindqvist@example.com', apple: '', two_factor: true, recovery_left: 8, public_url: 'https://netspline.example.com', lan_url: 'https://192.168.1.10:47823', public_ui: false, public_mcp: false, tether: false, stun: 'own', stun_ok: false, admin_cidrs: '', default_expiry_hours: 168, max_upload_mb: 0, excludes: '.DS_Store\nThumbs.db\n@eaDir\n*.tmp', roots: [...atlas.tree.keys()].filter(p => !p.includes('/')).sort().map(name => ({ name, enabled: name !== 'Backups' })) };
  w.remotes = [{ id: 1, name: 'Office', config: { kind: 'smb', host: '192.168.1.20', share: 'Media' }, error: '' }];
  w.stats = { status: { files: 184203, dirs: 11214, bytes: 13.4e12, last_end: t - 2 * 3600, watching: true }, by_root: [['Films', 6.1e12, 1204], ['Backups', 3.4e12, 88], ['Photos', 2.2e12, 121880], ['Projects', 9.1e11, 20411], ['Archive', 5.2e11, 31020], ['Documents', 4.1e10, 9600]].map(([name, bytes, files]) => ({ name, bytes, files })), by_kind: [['video', 7.6e12, 6210], ['archive', 3.6e12, 402], ['image', 2.0e12, 133900], ['other', 1.4e11, 30200], ['doc', 6.1e10, 13491]].map(([name, bytes, files]) => ({ name, bytes, files })) };
  w.google = [{ id: 'google', name: 'Google', on: true, from: 'settings', redirect: 'https://netspline.example.com/signin/google/callback', client_id: '1234.apps.googleusercontent.com', has_secret: true }, { id: 'apple', name: 'Apple', on: false, from: '', redirect: 'https://netspline.example.com/signin/apple/callback', client_id: '' }];
  w.recovery = true; w.moving = 3;
  w.folders = [['Archive', 31020, 5.2e11], ['Backups', 88, 3.4e12], ['Books', 412, 3.1e9], ['Camera uploads', 18204, 9.6e10], ['Documents', 9600, 4.1e10], ['Family', 6120, 6.4e10], ['Films', 1204, 6.1e12], ['House', 318, 2.2e9], ['Music', 14210, 1.1e11], ['Photos', 103676, 2.1e12], ['Projects', 20411, 9.1e11], ['Recipes', 240, 3.2e8], ['Scans', 1880, 1.6e10], ['Work', 3910, 2.4e10]].map(([name, files, bytes]) => ({ name, path: '/data/' + name, ok: true, files, bytes }));
  return w;
}

// what the server answers besides the app's own calls
export function answer(w, { app, p, m, body, u, send, err, poke, shareOut }) {
  const tick = (x, k) => { const at = Date.now(); if (x.speed > 0) x[k] = Math.min(x[k === 'done' ? 'total' : 'bytes'], x[k] + x.speed * (at - (x.at || at)) / 1000); x.at = at; };
  if (w.out && !/^\/api\/(login|state|setup|roots\/available|signin\/(start|code|invited))$/.test(p)) return err(401, 'sign in first');
  if (p === '/api/state') return send(200, { version: '2.0.0', setup_done: !w.fresh, needs_key: !!w.fresh, connect: { name: 'Netspline', url: 'https://netspline.example.com', downloads: [{ platform: 'windows', version: '2.0.0', url: 'https://netspline.example.com/get/win.exe', size: '24 MB' }], signin: { providers: [{ id: 'google', name: 'Google' }], ...w.halted } } });
  if (p === '/api/roots/available') return u.searchParams.get('key') === 'log-key' ? send(200, w.settings.roots) : err(403, 'setup key required');
  if (p === '/api/setup') { w.setup = body; w.fresh = w.out = false; return send(200, { ok: true }); }
  if (p === '/api/signin/start') { w.started = body; return send(200, { url: '/#/started' }); }
  if (p === '/api/signin/code') { if (body.code !== '123456') return err(401, 'that code is wrong or was already used'); w.out = false; return send(200, { next: '/' }); }
  if (p === '/api/signin/invited') return send(200, { username: 'greta' });
  if (p === '/api/signin/providers') return send(200, w.google);
  if (p.startsWith('/api/signin/providers/')) { const x = w.google.find(y => y.id === p.split('/').pop()); Object.assign(x, m === 'DELETE' ? { on: false, from: '' } : { on: true, from: 'settings', client_id: body.client_id, has_secret: true }); return send(200, w.google); }
  if (p.startsWith('/api/signin/linked/')) { w.settings.google = ''; }
  if (p.startsWith('/api/signin')) return send(200, { providers: [{ id: 'google', name: 'Google' }], linked: w.settings.google ? [{ id: 'google', name: 'Google', email: w.settings.google, on: true, trusted: false }] : [], password: true, two_factor: w.settings.two_factor, here: true, url: 'https://netspline.example.com', note: '' });
  if (app === 'confirm') { if (body.password !== 'correct horse') return err(403, 'That password is wrong.', { code: 'password' }); w.old = false; return send(200, { ok: true }); }
  if (w.old && m !== 'GET' && (/^\/api\/users/.test(p) || app === 'invites' || /approve$/.test(app))) return err(403, 'Enter your password to go on. You signed in a while ago.', { code: 'password' });
  if (p === '/api/devices') return send(200, w.paired || []);
  if (p === '/api/tether') return send(200, { available: true, running: true, online: true, devices: 1, id: 'x' });
  if (app === 'stun') { w.settings.stun_ok = true; return send(200, { stun_ok: true, stun_note: '' }); }
  if (p === '/api/2fa/start') return send(200, { secret: 'JBSWY3DPEHPK3PXP', qr: 'data:image/png;base64,iVBORw0KGgo=' });
  if (p === '/api/2fa/enable') { if (body.code !== '123456') return err(401, 'that code is wrong'); w.settings.two_factor = true; return send(200, { recovery_codes: ['aaaaa-bbbbb', 'ccccc-ddddd'] }); }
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
  if (p.startsWith('/api/users/')) { const x = w.users.find(y => String(y.id) === p.slice(11)); if (!x) return err(404, 'no such person'); if (m === 'DELETE') w.users = w.users.filter(y => y !== x); else { const { password, ...rest } = body; Object.assign(x, rest); } return send(200, x); }
  if (p === '/api/remotes') return send(200, w.remotes);
  if (p === '/api/stats') return send(200, w.stats);
  if (p === '/api/rescan' || p === '/api/password') return send(200, { ok: true });
  return false;
}
