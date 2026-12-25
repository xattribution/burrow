// The frame's own parts: where one can go, the folders of every device one step away, and
// what can be added.
import { h, put, icon, api, btn, iconBtn, menu, kindOf, store, parent, $, $$ } from './util.js';
import { kindIcon } from './list.js';
import { newShared } from './shared.js';
import { S, devices, reachable, href, fileHref, route, helpURL, offWords, inOrder, wayTo, wayShort, wayWords } from './state.js';
import { cache, load, onChange } from './cache.js';
import { chooseFiles } from './uploads.js';
import { newFolder } from './actions.js';
import { receive } from './receive.js';
import { chooseFolder } from './choose.js';
import { addDevice } from './devices.js';
import { A } from './asks.js';
import { news } from './moves.js';

export const host = () => S.state?.host; // set when a server shows this app in the browser
const NAV = () => [['files', 'Files', 'files'], ['links', 'Links', 'link'], ['transfers', 'Transfers', 'swap'], ['devices', 'Devices', 'devices'],
  host() ? ['activity', 'Activity', 'clock'] : ['ai', 'AI access', 'key'], ['settings', 'Settings', 'gear']];

export function navEl() {
  const items = NAV();
  // five fit on a phone; the rest are behind More
  const link = ([v, t, ic]) => h('a', { href: href(v), 'data-view': v, class: v === 'activity' || v === 'ai' ? 'later' : v === 'settings' ? 'last' : '' }, h('span', { class: 'nav-ic' }, icon(ic), h('span', { class: 'badge', hidden: true })), h('span', { class: 'nav-t' }, t), v === 'transfers' && h('span', { class: 'moving num', hidden: true }));
  return h('nav', { class: 'nav', 'aria-label': 'Main' },
    btn('New', e => addMenu(e.currentTarget), { ic: 'plus', cls: 'new', 'aria-haspopup': 'menu' }),
    h('div', { class: 'nav-links' }, items.slice(0, -1).map(link)),
    h('div', { class: 'places', id: 'places' }),
    h('div', { id: 'status', role: 'region', 'aria-label': 'What is running' }),
    link(items.at(-1)),
    h('button', { type: 'button', class: 'nav-more', 'data-view': 'more', onclick: e => menu(e.currentTarget, [
      ...items.slice(4).map(([v, t, ic]) => [t, ic, () => { location.hash = href(v); }]),
      ['Recently deleted', 'trash', () => { location.hash = href('trash'); }],
      helpURL() && ['Help', 'help', () => open(helpURL(), '_blank', 'noopener')]]) }, h('span', { class: 'nav-ic' }, icon('menu'), h('span', { class: 'badge', hidden: true })), h('span', { class: 'nav-t' }, 'More')));
}
let marked = '';
// news below the folders takes room from them, and must not hide the one that is open
const roomFor = new ResizeObserver(() => { marked = ''; navState(route().view); });
export const keepMarked = () => roomFor.observe($('#places'));
export function navState(view) {
  const r = route(), cur = { search: 'files', trash: 'files', ai: host() ? 'settings' : 'ai' }[view] || view, roomy = matchMedia('(min-width: 1100px)').matches;
  // one place is marked: the folder itself among the favorites, else the shared folder it is in, else the screen
  const leaves = roomy ? $$('#places a') : [], find = to => leaves.filter(a => a.getAttribute('href') === to).at(-1);
  const twig = view === 'trash' ? find(href('trash')) : view === 'files' && r.parts.length ? find(fileHref(r.parts[0], r.parts.slice(1).join('/'))) || find(fileHref(r.parts[0], r.parts[1] || '')) : null;
  for (const a of $$('.nav [data-view]')) {
    const more = a.dataset.view === 'more' && ['activity', 'ai', 'settings'].includes(cur);
    if ((a.dataset.view === cur || more) && !twig) a.setAttribute('aria-current', 'page'); else a.removeAttribute('aria-current');
    // what waits for an answer: devices that want to join, and AIs, which are in Settings here
    const v = a.dataset.view, b = $('.badge', a), ais = v === 'more' || v === (host() ? 'settings' : 'ai'), fresh = v === 'transfers' && view !== 'transfers' && !roomy, n = fresh ? news().length : v === 'devices' ? S.state?.joins?.length || 0 : ais ? A.list.length : 0;
    if (!b) continue;
    b.hidden = !n;
    put(b, n, h('span', { class: 'sr' }, fresh ? ' ended' : ais ? ' waiting for an answer' : ' waiting to join'));
  }
  for (const a of $$('#places a')) if (a === twig) a.setAttribute('aria-current', 'page'); else a.removeAttribute('aria-current');
  // where one is stays in view in a long list of folders
  const box = $('#places'), now = twig?.getAttribute('href') || '';
  if (now !== marked) { marked = now; if (now && box) { const a = twig.getBoundingClientRect(), b = box.getBoundingClientRect(); if (a.top < b.top) box.scrollTop -= b.top - a.top + 8; else if (a.bottom > b.bottom) box.scrollTop += a.bottom - b.bottom + 8; } }
  const moving = $('.moving'), k = S.state?.moving || 0;
  if (moving) { moving.hidden = !k; put(moving, k, h('span', { class: 'sr' }, ' on the way')); }
}

export function addMenu(at) {
  const r = route(), here = r.view === 'files' && r.parts.length > 1 ? { dev: r.parts[0], path: r.parts.slice(1).join('/') } : null;
  const where = async (title, action) => here || chooseFolder({ title, action });
  menu(at, [
    ['Upload files', 'upload', async () => { const x = await where('Upload to', 'Upload to'); if (x) chooseFiles(x.dev, x.path); }],
    ['Upload folder', 'files', async () => { const x = await where('Upload to', 'Upload to'); if (x) chooseFiles(x.dev, x.path, true); }],
    ['New folder', 'newfolder', async () => { const x = await where('New folder in', 'Create in'); if (x) newFolder(x.dev, x.path); }],
    ['Receive files', 'inbox', () => receive(here || {}), { sep: true }],
    host() && ['Shared folder', 'link', () => newShared()],
    ['Add device', 'devices', () => addDevice(), { sep: true }],
  ]);
}

// ---- the folders of every device ----

// A device shows its folders from the first time one goes into it, or when it is opened here:
// all of them at once would be the page Files a second time.
const open = store('tree') || {};
let favs = store('favorites'), drawn = '';
export async function readFavorites() {
  if (!host()) return;
  try { favs = await api('/api/favorites'); store('favorites', favs); drawTree(); } catch { /* the folders are there anyway */ }
}
// favorites are null until they are read; the state says how many to keep room for
export const favorites = () => favs || [];
export const favoritesComing = () => (favs ? 0 : host()?.favorites || 0);
// topFolders are known for this device before its folders are read
export const topFolders = d => cache.get(d.id, '')?.entries || (d.this && S.state.folders || []).filter(f => f.ok).map(f => ({ path: f.name, name: f.name }));
export function drawTree() {
  const box = $('#places');
  if (!box) return;
  const ds = inOrder(devices()).filter(d => d.this || d.folders > 0);
  const me = ds.find(d => d.this)?.id, r = route();
  if (r.view === 'files' && r.parts[0]) open[r.parts[0]] ??= true;
  const twig = (dev, path, name) => h('a', { class: 'leaf', href: fileHref(dev, path), 'data-dev': dev, 'data-drop': path }, icon('folder'), h('span', {}, name));
  const key = JSON.stringify([ds.map(d => [d.id, d.name, d.link, d.cloudflare, wayShort(wayTo(d)), d.online, d.last_seen, d.folders, topFolders(d).map(e => e.name)]), open, favorites().map(f => f.path), favoritesComing()]);
  if (key === drawn && box.firstChild) return;
  drawn = key;
  const room = n => Array.from({ length: n }, () => h('span', { class: 'leaf ghost', 'aria-hidden': 'true' }));
  put(box,
    favs?.length || favoritesComing() ? h('div', { class: 'branch-of' }, h('h3', {}, 'Favorites'), room(favoritesComing()), favorites().map(f => (f.dir ? twig(me, f.path, f.name) : h('a', { class: 'leaf', href: fileHref(me, parent(f.path), { open: f.name }) }, icon(kindIcon(f)), h('span', {}, f.name))))) : null,
    ds.map(d => {
      const on = reachable(d), way = on && wayTo(d), out = on && open[d.id], list = topFolders(d);
      if (on && !cache.get(d.id, '')) load(d.id, '').then(drawTree, () => {});
      return h('div', { class: 'branch-of' + (on ? '' : ' off') },
        h('div', { class: 'stem' }, h('a', { href: fileHref(d.id) }, icon(kindOf(d.kind).icon), h('span', {}, d.name)),
          way && wayShort(way) && h('span', { class: 'note way' }, h('span', { 'aria-hidden': 'true' }, wayShort(way)), h('span', { class: 'sr' }, wayWords(way))),
          on ? iconBtn('chevron', out ? `Hide the folders of ${d.name}` : `Show the folders of ${d.name}`, () => { open[d.id] = !out; store('tree', open); drawTree(); }, { cls: 'plain fold', 'aria-expanded': String(!!out) })
            : h('span', { class: 'note' }, offWords(d))),
        out && (list.length || cache.get(d.id, '') ? list.map(e => twig(d.id, e.path, e.name)) : room(d.folders || 0)));
    }),
    h('a', { class: 'leaf bin', href: href('trash') }, icon('trash'), h('span', {}, 'Recently deleted')));
  navState(route().view);
}
onChange((dev, path) => { if (!path) setTimeout(drawTree); });
