// Files: every device's folders, one folder, search over all devices, and what was deleted.
import { APP, h, put, icon, api, btn, iconBtn, segmented, menu, store, empty, peerURL, post, plural, size, when, base, parent, toast, confirm, $, say, kindOf, ago, cap, select } from './util.js';
import { S, devices, device, reachable, offers, linkWords, lastSeen, nameOf, go, href, fileHref, refresh, inOrder } from './state.js';
import { cache, load, warm, onChange, changed } from './cache.js';
import { FileList, plainRow, skeleton, ghosts, thumb } from './list.js';
import { fileMenu, newFolder, remove, rename, moveTo, moveInto, copyInto, download } from './actions.js';
import { shareSheet } from './share.js';
import { openViewer, closeViewer } from './viewer.js';
import { chooseFiles, onSent, drag } from './uploads.js';
import { host, favorites, favoritesComing, addMenu } from './nav.js';
import { wide, beside } from './side.js';
import { preview } from './preview.js';
import { receive } from './receive.js';
import { addFolder } from './folders.js';
import { addDevice } from './devices.js';

export const prefs = { grid: store('grid') === true, sort: store('sort') || { by: 'name', desc: false } };

export function searchBox() {
  let t;
  const run = v => { clearTimeout(t); if (v) go(href('search', [], { q: v }), route0() === 'search'); else if (route0() === 'search') history.length > 1 ? go(back) : go(href('files')); };
  const f = h('input', { id: 'q', type: 'search', placeholder: 'Search all devices', 'aria-label': 'Search all devices', autocomplete: 'off', spellcheck: 'false', enterkeyhint: 'search',
    oninput: () => { clearTimeout(t); t = setTimeout(() => run(f.value.trim()), 160); },
    onkeydown: e => { if (e.key === 'Enter') run(f.value.trim()); if (e.key === 'Escape' && f.value) { e.preventDefault(); f.value = ''; run(''); } } });
  return h('label', { class: 'search' }, icon('search'), f, h('kbd', { 'aria-hidden': 'true' }, '/'));
}
const route0 = () => location.hash.split(/[/?]/)[1] || 'files';
let back = '#/files'; // where search was started from

const sleeping = (d, retry) => h('div', { class: 'empty' },
  h('span', { class: 'dev-big' }, icon(kindOf(d.kind).icon)),
  h('h2', {}, d.online ? `${d.name} can\u2019t be reached from here` : `${d.name} is offline`),
  h('p', {}, d.online ? 'It\u2019s on, but no connection got through.' : lastSeen(d)),
  h('div', { class: 'actions' }, btn('Try again', async e => { e.currentTarget.setAttribute('aria-disabled', 'true'); await refresh(); retry(); }, { ic: 'retry' })));

const bare = d => empty(`${d.name} shares no folders`, '', btn('Show device', () => go(href('devices', [d.id])), { cls: 'primary' }));

export function filesScreen(main) {
  const head = h('header', { class: 'top' }), bar = h('div', { class: 'progress', hidden: true }), body = h('div', { class: 'content' });
  main.append(bar, head, body);
  let view = null, seq = 0, cur = null;

  function show(r, { restore }) {
    back = location.hash;
    const [dev, ...segs] = r.parts, path = segs.join('/');
    const open = r.q.get('open');
    if (cur && cur.dev === dev && cur.path === path && view) { view.viewer?.(open); if (!open) view.see?.(r.q.get('see')); return; }
    const n = ++seq;
    const done = () => { bar.hidden = true; };
    const place = v => { view?.leave?.(); view = v; cur = { dev, path }; done(); scrollTo(0, restore); v.after?.(restore); document.title = `${title()} \u2013 ${APP}`; if (open) v.viewer?.(open); else if (r.q.get('see')) v.see?.(r.q.get('see')); };
    if (!dev) { place(home(head, body)); return; }
    const d = device(dev);
    if (!d) { place(plain('Files', empty('That device isn\u2019t on your account any more', '', btn('Show all files', () => go(href('files')), { cls: 'primary' })))); return; }
    if (!offers(d)) { place(plain(d, bare(d))); return; }
    const known = cache.get(dev, path);
    // its name and the room for its actions are there from the start
    if (!known && !view) { crumbs(head, d, path); head.append(h('div', { class: 'toolbar' })); }
    if (known) place(folder(head, body, d, path, known));
    if (!known && !reachable(d)) { place(plain(d, sleeping(d, () => { cur = null; show(r, { restore: 0 }); }), path)); return; }
    const t = known ? 0 : setTimeout(() => {
      if (n !== seq) return;
      if (view) bar.hidden = false; else put(body, h('div', { class: 'section list-section' }, !prefs.grid && h('div', { class: 'cols' }, h('span', {})), skeleton()));
    }, 180);
    if (reachable(d)) load(dev, path).then(v => {
      if (n !== seq) return;
      if (known) view.fresh(v); else place(folder(head, body, d, path, v));
    }).catch(x => {
      if (n !== seq) return;
      done();
      if (known) { view.stale?.(); return; }
      if (x.away) { refresh(); place(plain(d, sleeping({ ...d, link: 'offline' }, () => { cur = null; show(r, { restore: 0 }); }), path)); return; }
      place(plain(d, x.status === 404 || x.status === 403
        ? empty('This folder isn\u2019t here any more', 'It may have been moved, renamed or deleted.', btn(path.includes('/') ? 'Open the folder above' : `Show ${d.name}`, () => go(fileHref(dev, parent(path))), { cls: 'primary' }))
        : empty('This folder couldn\u2019t be opened', x.message, btn('Try again', () => { cur = null; show(r, { restore: 0 }); }, { cls: 'primary' })), path));
    }).finally(() => clearTimeout(t));
  }
  const plain = (d, el, path = '') => { if (typeof d === 'string') put(head, h('h1', {}, d)); else crumbs(head, d, path); put(body, el); return { kind: 'plain', dev: d.id }; };
  const title = () => (cur?.path ? base(cur.path) : cur?.dev ? nameOf(cur.dev) : 'Files');
  return {
    show, title, leave() { view?.leave?.(); closeViewer(true); },
    update() {
      if (!cur) return;
      const d = device(cur.dev);
      // a device that came back shows its files without being asked
      if (view.kind === 'plain' && d && offers(d) && reachable(d) && !view.tried) { cur = null; const r = { parts: location.hash.replace(/^#\/?/, '').split('?')[0].split('/').slice(1).map(decodeURIComponent), q: new URLSearchParams() }; show(r, { restore: 0 }); view && (view.tried = true); return; }
      view.update?.();
    },
  };
}

function crumbs(head, d, path) {
  const segs = path ? path.split('/') : [];
  const items = [h('li', {}, h('a', { href: href('files') }, 'Files')), h('li', {}, h('a', { href: fileHref(d.id) }, d.name)),
    ...segs.map((s, i) => h('li', {}, h('a', { href: fileHref(d.id, segs.slice(0, i + 1).join('/')) }, s)))];
  const last = items.pop();
  const up = segs.length > 1 ? fileHref(d.id, segs.slice(0, -1).join('/')) : segs.length ? fileHref(d.id) : href('files');
  put(head, h('div', { class: 'place in' },
    h('nav', { class: 'crumbs', 'aria-label': 'Folder' }, h('a', { class: 'iconbtn plain up', href: up, 'aria-label': 'Up one folder' }, icon('back')), h('ol', {}, items)),
    h('h1', {}, last.textContent)));
}

// ---- all devices ----

function home(head, body) {
  put(head, h('h1', {}, 'Files'), btn('New', e => addMenu(e.currentTarget), { ic: 'plus', cls: 'primary only-slim', 'aria-haspopup': 'menu' }));
  const recent = h('section', { class: 'group recent', hidden: true }), fav = h('section', { class: 'group slim-only', hidden: true });
  latest(recent);
  let shown = '';
  const parts = new Map();
  const unwatch = onChange((dev, path) => path === '' && parts.get(dev)?.fill());
  function part(d) {
    const list = h('div', { class: 'section folders' });
    const name = h('h2', {}, icon(kindOf(d.kind).icon), h('a', { href: fileHref(d.id) }, d.name), h('span', { class: 'link-words num' }, d.free ? `${size(d.free)} free` : linkWords(d)));
    const rows = v => {
      if (!v.entries.length) {
        put(list, h('div', { class: 'row' }, h('span', { class: 'row-text' }, h('span', { class: 'note' }, d.this ? 'No folders chosen yet' : `No folders are shared on ${d.name}`)), d.this && btn('Choose a folder', () => addFolder(), { cls: 'primary' })));
        return;
      }
      const lost = d.this ? (S.state.folders || []).filter(f => !f.ok) : [];
      put(list, v.entries.map(e => {
        const f = d.this && S.state.folders?.find(x => x.name === e.name);
        return plainRow(d.id, e, { href: fileHref(d.id, e.path), open: () => go(fileHref(d.id, e.path)), note: f ? (f.files ? `${plural(f.files, 'file')}, ${size(f.bytes)}` : '\u00a0') : null });
      }), lost.filter(f => !v.entries.some(e => e.name === f.name)).map(f => h('div', { class: 'file plain gone' }, h('span', { class: 'pic' }, icon('warn')), h('span', { class: 'names' }, h('span', { class: 'fname' }, f.name), h('span', { class: 'note' }, 'Not found. Its disk may be disconnected.')))));
    };
    const fill = async () => {
      const known = cache.get(d.id, '');
      if (known) rows(known);
      if (!reachable(d)) { list.hidden = !known; return; }
      if (!known) put(list, ghosts(d.folders || 2, d.this));
      try { rows(await load(d.id, '')); } catch (x) {
        if (!known) put(list, h('div', { class: 'row' }, h('span', { class: 'row-text' }, h('span', { class: 'note' }, x.away ? `${d.name} didn\u2019t answer` : x.message)), btn('Try again', fill)));
      }
    };
    fill();
    return { el: h('section', { class: 'group' + (reachable(d) ? '' : ' off') }, name, list), fill };
  }
  function draw() {
    const ds = inOrder(devices());
    const key = JSON.stringify([ds.map(d => [d.id, d.name, d.link, d.online, d.last_seen, d.folders, d.free]), S.state.folders, favorites().map(f => f.path), favoritesComing()]);
    if (key === shown) return;
    shown = key;
    const had = document.activeElement?.getAttribute?.('href');
    parts.clear();
    const me = ds.find(d => d.this)?.id;
    fav.hidden = !favorites().length && !favoritesComing();
    put(fav, h('h2', {}, 'Favorites'), h('div', { class: 'section folders' }, ghosts(favoritesComing()), favorites().map(e => { const to = e.dir ? fileHref(me, e.path) : fileHref(me, parent(e.path), { open: e.name }); return plainRow(me, e, { href: to, open: () => go(to) }); })));
    put(body, recent, fav, h('div', { class: 'homes' }, ds.filter(offers).map(d => { const p = part(d); parts.set(d.id, p); return p.el; })),
      ds.length < 2 && h('div', { class: 'alone' }, btn('Add device', () => addDevice(), { ic: 'plus' })));
    if (had && document.activeElement === document.body) body.querySelector(`a[href="${CSS.escape(had)}"]`)?.focus({ preventScroll: true });
  }
  draw();
  return { kind: 'home', update: draw, leave: unwatch };
}

// latest: what was added last, as pictures and names, so what just arrived is one tap away.
let news = null; // kept, so coming back moves nothing
async function latest(box) {
  if (!host()) return;
  const show = tiles => { box.hidden = !tiles.length; put(box, h('h2', {}, 'Latest'), h('ul', { class: 'strip' }, tiles)); };
  show(news ? news() : Array.from({ length: 8 }, () => h('li', { class: 'tile ghost', 'aria-hidden': 'true' }, h('span', { class: 'pic' }), h('span', { class: 'fname' }, '\u00a0'), h('span', { class: 'note' }, '\u00a0'))));
  const dev = devices().find(d => d.this)?.id;
  let rows;
  const since = Math.floor(Date.now() / 1000 - 30 * 86400), gone = new Map();
  try {
    const [added, deleted] = await Promise.all(['added', 'deleted'].map(kind => api('/api/changes?' + new URLSearchParams({ since, kind, limit: kind === 'added' ? 60 : 1000 }))));
    for (const c of deleted) gone.set(c.path, Math.max(c.ts, gone.get(c.path) || 0));
    const lost = c => { for (let p = c.path; p; p = parent(p)) if (gone.get(p) >= c.ts) return true; };
    rows = added.filter(c => !lost(c)); // what came and went again is no news
  } catch { if (!news) show([]); return; }
  rows = rows.filter(c => !c.dir).slice(0, 8);
  // a server that was just set up has seen nothing arrive yet: then what is newest by its date
  if (rows.length < 8) try { rows.push(...(await api('/api/search?' + new URLSearchParams({ sort: 'newest', after: since, limit: 40 }))).entries.filter(e => !e.dir && !rows.some(c => c.path === e.path)).slice(0, 8 - rows.length).map(e => ({ ...e, ts: e.mtime }))); } catch { /* what arrived is enough */ }
  news = () => rows.map(c => {
    const e = entryOf(c), to = fileHref(dev, parent(c.path), { open: e.name });
    return h('li', { class: 'tile' }, thumb(dev, e), h('a', { class: 'fname', href: to }, e.name), h('span', { class: 'note' }, cap(ago(c.ts))));
  });
  show(news());
}
// entryOf makes a list entry of a recorded change, which has only a path
const KINDS = { image: 'jpg jpeg png gif webp heic', video: 'mp4 mov mkv', audio: 'mp3 wav flac m4a', doc: 'pdf docx xlsx txt md odt', archive: 'zip 7z tar gz' };
export function entryOf(c) {
  const name = base(c.path), ext = name.includes('.') ? name.split('.').pop().toLowerCase() : '';
  return { path: c.path, name, ext, dir: c.dir, size: c.size, mtime: c.ts, kind: Object.keys(KINDS).find(k => KINDS[k].split(' ').includes(ext)) || '' };
}

// ---- one folder ----

function folder(head, body, d, path, first) {
  let data = first, picking = false, seen = '';
  const dev = d.id, top = !path;
  const live = () => reachable(device(dev));
  crumbs(head, d, path);
  const list = new FileList(dev, {
    href: e => (e.dir ? fileHref(dev, e.path) : fileHref(dev, path, { open: e.name })),
    open: (e, full) => { if (e.dir) { list.busy(e); go(fileHref(dev, e.path)); } else if (!full && wide() && seen !== e.name) go(fileHref(dev, path, { see: e.name }), true); else go(fileHref(dev, path, { open: e.name })); },
    shut: () => { if (seen) go(fileHref(dev, path), true); },
    move: e => { if (seen && !e.dir) go(fileHref(dev, path, { see: e.name }), true); },
    menu: (e, at) => {
      if (list.sel.has(e.path) && list.sel.size > 1) { many(at); return; }
      fileMenu(dev, e, at, { canWrite: data.canWrite, canShare: true, top, onopen: () => list.on.open(e, true) });
    },
    select: () => tools(), warm: e => live() && warm(dev, e.path), up: () => go(path ? (path.includes('/') ? fileHref(dev, parent(path)) : fileHref(dev)) : href('files')),
    del: es => data.canWrite && live() && kill(es), rename: e => data.canWrite && live() && rename(dev, e), drop: data.canWrite,
    drag: (ev, es) => drag(ev, { dev, may: x => x.dir && (x.dev === dev ? data.canWrite && !top && x.dir !== path && !es.some(e => x.dir === e.path || x.dir.startsWith(e.path + '/')) : !!host()), drop: x => (x.dev === dev ? moveInto(dev, es, x.dir).then(() => list.clear()) : copyInto(dev, es, x.dev, x.dir)) },
      es.length === 1 && !es[0].dir && `application/octet-stream:${es[0].name.replaceAll(':', '_')}:${new URL(peerURL(dev, 'raw', { path: es[0].path, dl: 1 }), location.href)}`),
  });
  const cols = h('div', { class: 'cols' });
  const bar = h('div', { class: 'toolbar', role: 'toolbar', 'aria-label': 'Folder actions', onkeydown: e => { if (e.key === 'Escape' && (list.sel.size || list.picking)) { e.preventDefault(); list.clear(); } } });
  const note = h('div', {}), holder = h('div', { class: 'section list-section' });
  const kill = async es => { if (await remove(dev, es)) list.clear() };
  const many = at => { const es = list.chosen; menu(at, [['Download', 'download', () => download(dev, es)], data.canWrite && ['Move', 'move', () => moveTo(dev, es)], data.canWrite && ['Delete', 'trash', () => kill(es), { danger: true, sep: true }]], plural(es.length, 'item')); };

  function tools() {
    const n = list.sel.size, on = live(), w = data.canWrite && on;
    const focus = bar.contains(document.activeElement) && document.activeElement.dataset.k;
    bar.classList.toggle('selecting', n > 0 || list.picking);
    if (n || list.picking) {
      const es = list.chosen;
      put(bar, iconBtn('x', 'Clear selection', () => list.clear(), { cls: 'plain', 'data-k': 'clear' }), h('b', { class: 'num', role: 'status' }, `${n.toLocaleString('en-US')} selected`), h('span', { class: 'grow' }),
        n < data.entries.length && btn('Select all', () => list.all(), { cls: 'plain only-wide', 'data-k': 'all' }),
        on && n === 1 && btn('Share', () => shareSheet(dev, es[0]), { ic: 'link', 'data-k': 'share' }),
        on && n > 0 && btn('Download', () => download(dev, es), { ic: 'download', 'data-k': 'dl' }),
        w && n > 0 && !top && btn('Move', () => moveTo(dev, es), { ic: 'move', 'data-k': 'mv' }),
        w && n > 0 && !top && btn('Delete', () => kill(es), { ic: 'trash', cls: 'danger', 'data-k': 'del' }));
    } else {
      put(bar, data.entries.length > 1 && iconBtn('sort', 'Sort', e => sortMenu(e.currentTarget), { 'data-k': 'sort', cls: 'sort-btn' }),
        data.entries.length > 0 && segmented('Layout', [['list', 'List', 'list'], ['grid', 'Grid', 'grid']], prefs.grid ? 'grid' : 'list', v => { prefs.grid = v === 'grid'; store('grid', prefs.grid); redraw(); }),
        data.entries.length > 0 && matchMedia('(pointer: coarse)').matches && iconBtn('check', 'Select', () => { list.picking = true; list.changed(); }, { 'data-k': 'pick' }),
        w && btn('New folder', () => newFolder(dev, path), { ic: 'newfolder', 'data-k': 'new', cls: 'shrink' }),
        w && btn('Receive files', () => receive({ dev, path }), { ic: 'inbox', 'data-k': 'rec', cls: 'shrink roomy' }),
        w && btn('Upload', () => chooseFiles(dev, path), { ic: 'upload', cls: 'primary', 'data-k': 'up' }),
        w && btn('New', e => addMenu(e.currentTarget), { ic: 'plus', cls: 'primary only-slim', 'aria-haspopup': 'menu', 'data-k': 'add' }));
    }
    if (focus) (bar.querySelector(`[data-k="${focus}"]`) || bar.querySelector('button'))?.focus({ preventScroll: true });
  }
  const setSort = (by, desc) => { prefs.sort = { by, desc }; store('sort', prefs.sort); redraw(); };
  const SORTS = [['name', 'Name', false], ['mtime', 'Newest first', true], ['mtime', 'Oldest first', false], ['size', 'Largest first', true]];
  const sortMenu = at => menu(at, SORTS.map(([by, t, desc]) => [t, '', () => setSort(by, desc), { checked: prefs.sort.by === by && prefs.sort.desc === desc }]), 'Sort by');
  const colBtn = (by, t, cls) => {
    const on = prefs.sort.by === by;
    return h('button', { type: 'button', class: cls + (on ? ' on' : ''), 'data-by': by, 'aria-label': `Sort by ${t.toLowerCase()}${on ? (prefs.sort.desc ? ', now descending' : ', now ascending') : ''}`,
      onclick: () => { setSort(by, on ? !prefs.sort.desc : by !== 'name'); cols.querySelector(`[data-by=${by}]`)?.focus(); } }, t, on && icon('down', prefs.sort.desc ? '' : 'flip'));
  };
  function redraw(keep = true) {
    const has = data.entries.length > 0;
    put(cols, !prefs.grid && has && [h('span', { class: 'c0' }), colBtn('name', 'Name', 'c1'), colBtn('mtime', 'Changed', 'date'), colBtn('size', 'Size', 'size'), h('span', { class: 'act' })]);
    holder.classList.toggle('as-grid', prefs.grid && has);
    if (has) { if (!list.el.isConnected) put(holder, cols, list.el); } else {
      put(holder, top ? empty(`No folders are shared on ${d.name}`, '', d.this && btn('Choose a folder', () => addFolder(), { cls: 'primary' }))
        : empty('This folder is empty', data.canWrite && live() ? 'Drop files here or upload them.' : '', data.canWrite && live() && btn('Upload', () => chooseFiles(dev, path), { ic: 'upload', cls: 'primary' })));
    }
    list.set(data.entries, { grid: prefs.grid, sort: prefs.sort, keep });
    tools();
  }
  function status() {
    const dd = device(dev), on = live();
    put(note, !on && h('div', { class: 'notice in' }, icon('warn'), h('p', {}, h('b', {}, dd ? `${dd.name} is offline.` : 'This device was removed.'), ` This is the list from ${when(data.at)}. Files open again when it\u2019s on.`)));
    body.classList.toggle('off', !on);
  }
  const same = (a, b) => a.length === b.length && a.every((x, i) => x.path === b[i].path && x.size === b[i].size && x.mtime === b[i].mtime && x.shared === b[i].shared);
  const fresh = v => { const eq = same(v.entries, data.entries) && v.canWrite === data.canWrite; data = v; list.on.drop = v.canWrite; dropZone(); if (!eq) redraw(); if (seen && !v.entries.some(e => e.name === seen)) go(fileHref(dev, path), true); };
  const again = () => load(dev, path).then(v => !dead && fresh(v)).catch(() => {});
  let dead = false;
  const unwatch = onChange((dv, p, read) => { if (dv !== dev || p !== path) return; const c = cache.get(dev, path); if (c) fresh(c); if (read) again(); });
  const dropZone = () => { if (data.canWrite && live()) { body.dataset.drop = path; body.dataset.dev = dev; } else { delete body.dataset.drop; delete body.dataset.dev; } };

  head.append(bar);
  put(body, note, holder);
  status(); dropZone();
  redraw(false);
  let wasLive = live();
  return {
    kind: 'folder', fresh, stale: status,
    update() { status(); dropZone(); const now = live(); if (now !== wasLive) { wasLive = now; tools(); if (now) again(); } },
    viewer(name) {
      if (!name) { closeViewer(true); return; }
      const files = list.entries.filter(e => !e.dir), i = files.findIndex(e => e.name === name);
      if (i < 0) { toast(`${name} isn\u2019t in this folder any more`); go(fileHref(dev, path), true); return; }
      openViewer(files.map(e => ({ dev, e })), i, { canWrite: data.canWrite && !top, at: x => fileHref(dev, path, { open: x.e.name }), out: x => fileHref(dev, path, wide() ? { see: x.e.name } : null),
        gone: x => { const k = list.index.get(x.e.path); if (k != null) list.focus(k); } });
    },
    see(name) {
      const e = name && list.entries.find(x => !x.dir && x.name === name);
      seen = e ? name : '';
      list.look(e?.path, () => beside(e ? preview(dev, e, { canWrite: data.canWrite && !top, open: () => go(fileHref(dev, path, { open: e.name })), close: () => go(fileHref(dev, path), true) }) : null));
    },
    leave() { dead = true; beside(null); unwatch(); list.destroy(); delete body.dataset.drop; body.classList.remove('off'); },
  };
}

// ---- search ----

export function searchScreen(main) {
  const head = h('header', { class: 'top' }), body = h('div', { class: 'content', 'aria-live': 'off' }), bar = h('div', { class: 'progress', hidden: true });
  main.append(bar, head, body);
  let ctl, last = null, results = [], got = null, kind = '', dev = '', age = '', folder = '', order = '';
  const KIND = [['', 'Any kind'], ['folder', 'Folders'], ['image', 'Pictures'], ['video', 'Video'], ['audio', 'Audio'], ['doc', 'Documents'], ['archive', 'Archives'], ['code', 'Code'], ['3d', '3D models']];
  let folders = [];
  const ORDER = { new: (a, b) => b.mtime - a.mtime, old: (a, b) => a.mtime - b.mtime, big: (a, b) => b.size - a.size, name: (a, b) => a.name.localeCompare(b.name) };
  const filters = () => h('div', { class: 'toolbar' }, select('Kind', KIND, kind, v => { kind = v; draw(last, got); }), select('Device', [['', 'All devices'], ...inOrder(devices()).map(d => [d.id, d.name])], dev, v => { dev = v; folder = ''; draw(last, got); }), folders.length > 1 && select('Folder', [['', 'All folders'], ...folders.map(f => [f, f])], folder, v => { folder = v; draw(last, got); }),
    select('Order', [['', 'Best match'], ['new', 'Newest first'], ['old', 'Oldest first'], ['big', 'Largest first'], ['name', 'Name']], order, v => { order = v; draw(last, got); }),
    select('Changed', [['', 'Any time'], ['7', 'Last 7 days'], ['30', 'Last 30 days'], ['365', 'Last year']], age, v => { age = v; draw(last, got); }));
  const mark = (name, q) => { const i = name.toLowerCase().indexOf(q.toLowerCase()); return i < 0 ? name : [name.slice(0, i), h('b', {}, name.slice(i, i + q.length)), name.slice(i + q.length)]; };
  function draw(q, all) {
    got = all;
    folders = dev ? [...new Set((all.results || []).filter(r => r.device === dev).map(r => r.path.split('/')[0]))].sort() : [];
    const d = { ...all, results: (all.results || []).filter(r => (!folder || r.path.split('/')[0] === folder) && (!kind || (r.dir ? 'folder' : r.kind) === kind) && (!dev || r.device === dev) && (!age || r.mtime > Date.now() / 1000 - age * 86400)) };
    if (order) d.results.sort(ORDER[order]);
    const groups = new Map();
    for (const r of d.results) { if (!groups.has(r.device)) groups.set(r.device, []); groups.get(r.device).push(r); }
    results = d.results || [];
    const files = results.filter(r => !r.dir);
    const missing = (d.missing || []).map(id => device(id)).filter(Boolean);
    const n = results.length;
    say(n ? `${plural(n, 'result')}` : 'Nothing found');
    put(body, filters(),
      !n && empty(`Nothing found for \u201c${q}\u201d`, 'Search looks at file and folder names, not inside files.'),
      [...groups].map(([dev, es]) => h('section', { class: 'group' }, h('h2', {}, icon(kindOf(device(dev)?.kind).icon), nameOf(dev), h('span', { class: 'link-words num' }, plural(es.length, 'result') + (es.length >= 100 ? ' shown' : ''))),
        h('div', { class: 'section found' }, es.map(e => { const el = plainRow(dev, e, { label: mark(e.name, q),
          href: e.dir ? fileHref(dev, e.path) : fileHref(dev, parent(e.path), { open: e.name }), note: parent(e.path).replaceAll('/', ' / '), right: e.dir ? '' : size(e.size),
          open: () => (e.dir ? go(fileHref(dev, e.path)) : wide() ? look(el, dev, e, () => view(files, files.indexOf(e), q)) : view(files, files.indexOf(e), q)),
          menu: (x, at) => fileMenu(dev, x, at, { canWrite: true, canShare: true, reveal: true, top: !x.path.includes('/'), onopen: () => (x.dir ? go(fileHref(dev, x.path)) : view(files, files.indexOf(x), q)) }),
        }); return el; })))),
      missing.map(m => h('p', { class: 'missing' }, `${m.name} is offline, so its files aren\u2019t searched.`)));
  }
  function look(el, dev, e, open) {
    const was = body.querySelector('.seen'), off = () => { body.querySelector('.seen')?.classList.remove('seen'); beside(null); };
    if (was === el) { open(); return; }
    was?.classList.remove('seen'); el.classList.add('seen');
    beside(preview(dev, e, { canWrite: true, open, close: off }));
  }
  const view = (files, i, q) => openViewer(files.map(e => ({ dev: e.device, e })), i, { canWrite: true, out: href('search', [], { q }) });
  const unwatch = onChange((dv, p, read) => { if (read && last) run(last, true); });
  async function run(q, quiet) {
    ctl?.abort();
    ctl = new AbortController();
    const t = setTimeout(() => { bar.hidden = false; if (!last) put(body, skeleton()); }, 200);
    try {
      const d = await api('/api/app/search?' + new URLSearchParams({ q }), { signal: ctl.signal });
      last = q;
      const y = scrollY;
      draw(q, d);
      if (quiet) scrollTo(0, y);
      bar.hidden = true;
    } catch (x) {
      if (x.name === 'AbortError') return;
      bar.hidden = true;
      put(body, empty('Search didn\u2019t work', x.message, btn('Try again', () => run(q), { cls: 'primary' })));
    } finally { clearTimeout(t); }
  }
  return {
    show(r) {
      const q = r.q.get('q') || '';
      if (!head.firstChild) put(head, h('h1', {}, 'Search'));
      const f = $('#q');
      if (document.activeElement !== f || !f.value) { f.value = q; if (!f.dataset.used) f.focus(); }
      closeViewer(true);
      if (q) run(q); else put(body);
    },
    leave() { ctl?.abort(); unwatch(); closeViewer(true); beside(null); const f = $('#q'); if (f) f.value = ''; },
  };
}

// ---- recently deleted ----

export function trashScreen(main) {
  const head = h('header', { class: 'top' }), body = h('div', { class: 'content narrow' });
  main.append(head, body);
  // one device, or every one that can be reached
  async function show(r) {
    const only = r.parts[0], ds = only ? [device(only)].filter(Boolean) : devices().filter(d => reachable(d) && !['android', 'ios', 'web'].includes(d.kind));
    put(head, h('div', { class: 'place' }, only && h('nav', { class: 'crumbs', 'aria-label': 'Place' }, h('a', { class: 'iconbtn plain up', href: href('devices', [only]), 'aria-label': 'Back' }, icon('back')), h('ol', {}, h('li', {}, h('a', { href: href('devices', [only]) }, ds[0]?.name || 'Devices')))), h('h1', {}, 'Recently deleted')));
    const t = setTimeout(() => put(body, skeleton(4)), 200);
    const got = await Promise.all(ds.map(async d => { try { return { d, items: await api(peerURL(d.id, 'trash')) }; } catch (x) { return { d, x }; } }));
    clearTimeout(t);
    const full = got.filter(g => g.x && only || g.items?.length);
    put(body, !full.length && empty('Nothing here', 'Deleted files wait here for 30 days.'), full.map(({ d, items, x }) => x ? empty(x.away ? `${d.name} can\u2019t be reached right now` : 'This list couldn\u2019t be opened', x.away ? '' : x.message, btn('Try again', () => show(r), { cls: 'primary' }))
      : h('section', { class: 'group' }, !only && h('h2', {}, icon(kindOf(d.kind).icon), d.name), h('div', { class: 'section' }, items.map(x => item(d.id, x, () => show(r)))))));
  }
  const item = (dev, x, again) => h('div', { class: 'row' }, icon(x.dir ? 'folder' : 'file', 'lead'),
    h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, x.name), h('span', { class: 'note' }, `${parent(x.path).replaceAll('/', ' / ')}. Goes for good ${when(x.deleted + 30 * 86400).split(',')[0]}`)),
    btn('Put back', async () => { try { const v = await post(peerURL(dev, `trash/${x.id}/restore`)); changed(dev, parent(x.path)); toast(`${base(v.path)} is back`); again(); } catch (e) { toast(e.message); } }),
    iconBtn('trash', `Delete ${x.name} for good`, async () => {
      if (!await confirm({ title: `Delete ${x.name} for good?`, text: 'It can\u2019t be brought back after this.', action: 'Delete for good' })) return;
      try { await api(peerURL(dev, `trash/${x.id}`), { method: 'DELETE' }); again(); } catch (e) { toast(e.message); }
    }, { cls: 'plain' }));
  return { show };
}

onSent((dev, path) => changed(dev, path));
