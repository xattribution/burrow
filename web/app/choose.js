// Choosing a folder on any device: the ones used last, a search over all of them, one level
// at a time, and a new folder where it is needed. The same everywhere a folder is asked for.
import { h, put, icon, iconBtn, btn, api, post, peerURL, busy, loading, errorLine, fail, base, parent, kindOf, store } from './util.js';
import { devices, device, reachable, nameOf, here } from './state.js';
import { cache, load, changed } from './cache.js';
import { panel } from './side.js';
import { host } from './nav.js';
import { anywhere } from './folders.js';

export const holds = d => !['android', 'ios', 'web'].includes(d.kind); // phones have no folders to choose

const last = () => (store('folders-used') || []).filter(x => reachable(device(x.dev)));
export const usedLast = () => last()[0];
export const remember = x => store('folders-used', [x, ...(store('folders-used') || []).filter(y => y.dev !== x.dev || y.path !== x.path)].slice(0, 4));
export const placeWords = x => (x.path ? x.path.split('/').join(' / ') : 'All folders');

// only: stay on one device. bad(path) says where it can't go. Resolves to { dev, path }.
export function chooseFolder({ title, action = 'Choose', dev, path = '', only, bad }) {
  return panel(title, close => {
    let cur = dev ? { dev, path } : { dev: '', path: '' }, seq = 0, t;
    const list = h('ul', { class: 'pick-list', 'aria-label': 'Folders' }), err = errorLine();
    const up = iconBtn('up', 'Up one folder', () => show(cur.path ? { dev: cur.dev, path: parent(cur.path) } : { dev: '', path: '' }), { cls: 'plain' });
    const where = h('span', { class: 'pick-where', 'aria-live': 'polite' });
    const ok = btn(action, () => { if (!only) remember(cur); close(cur); }, { cls: 'primary big' });
    const fresh = btn('New folder', name, { ic: 'newfolder', cls: 'plain' });
    const find = h('input', { type: 'search', placeholder: 'Search folders', 'aria-label': 'Search folders', autocomplete: 'off', spellcheck: 'false', oninput: () => { clearTimeout(t); t = setTimeout(search, 160); } });
    const item = (x, label, ic, note) => h('li', {}, h('button', { type: 'button', onclick: () => { find.value = ''; show(x); } }, icon(ic || 'folder'), h('span', {}, label, note && h('span', { class: 'note' }, note)), icon('chevron', 'go')));

    async function show(x) {
      const n = ++seq, wait = setTimeout(() => n === seq && put(list, h('li', {}, loading())), 200);
      put(err);
      try {
        const dirs = x.dev ? (cache.get(x.dev, x.path) || await load(x.dev, x.path)).entries.filter(e => e.dir) : null;
        if (n !== seq) return;
        const had = list.contains(document.activeElement);
        cur = x;
        up.disabled = !x.dev || only && !x.path;
        put(where, x.path ? base(x.path) : x.dev ? nameOf(x.dev) : 'All devices');
        const label = x.path ? `${action} ${base(x.path)}` : action;
        put(ok, h('span', {}, only && !/ (in|to)$/.test(action) ? action : x.path ? label : 'Choose a folder'));
        ok.disabled = !x.path || !!bad?.(x.path); fresh.hidden = !x.path;
        if (dirs) put(list, dirs.length ? dirs.map(e => item({ dev: x.dev, path: e.path }, e.name)) : h('li', { class: 'none' }, 'No folders in here'));
        else {
          const old = last();
          put(list, old.length > 0 && [h('li', { class: 'pick-head' }, 'Used last'), old.map(y => item(y, base(y.path), 'folder', nameOf(y.dev)))],
            h('li', { class: 'pick-head' }, 'Devices'), devices().filter(d => reachable(d) && holds(d)).map(d => item({ dev: d.id, path: '' }, d.name, kindOf(d.kind).icon)),
            !host() && h('li', {}, h('button', { type: 'button', onclick: async () => { const p = await anywhere(); if (p) show({ dev: here().id, path: p }); } }, icon('plus'), h('span', {}, 'Another folder on this device'))));
        }
        list.scrollTop = 0;
        if (had) (list.querySelector('button') || up).focus();
      } catch (e) { if (n === seq) fail(err, e); } finally { clearTimeout(wait); }
    }
    async function search() {
      const q = find.value.trim(), n = ++seq;
      if (!q) { show(cur); return; }
      try {
        const v = await api('/api/app/search?' + new URLSearchParams({ q }));
        if (n !== seq) return;
        const got = v.results.filter(r => r.dir && base(r.path).toLowerCase().includes(q.toLowerCase()) && (!only || r.device === dev)).slice(0, 40);
        put(list, got.length ? got.map(r => item({ dev: r.device, path: r.path }, r.name, 'folder', [nameOf(r.device), ...parent(r.path).split('/').filter(Boolean)].join(' / '))) : h('li', { class: 'none' }, 'No folder has that name'));
      } catch (e) { if (n === seq) fail(err, e); }
    }
    function name() {
      const f = h('input', { type: 'text', placeholder: 'Name', 'aria-label': 'Name of the new folder', autocomplete: 'off', maxlength: 255 });
      const go = h('button', { type: 'submit', class: 'btn' }, h('span', {}, 'Create'));
      const li = h('li', {}, h('form', { class: 'pick-new', onsubmit: e => { e.preventDefault(); const v = f.value.trim(); if (!v) return; busy(go, async () => {
        const to = `${cur.path}/${v}`;
        try { await post(peerURL(cur.dev, 'fs/mkdir'), { path: to }); changed(cur.dev, cur.path); await load(cur.dev, cur.path); show({ dev: cur.dev, path: to }); } catch (x) { fail(err, x); f.focus(); }
      }); }, onkeydown: e => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); li.remove(); fresh.focus(); } } }, icon('folder'), f, go));
      if (!list.querySelector('.pick-new')) list.prepend(li);
      list.scrollTop = 0;
      list.querySelector('.pick-new input').focus();
    }
    show(cur);
    return h('div', { class: 'pick' }, h('label', { class: 'search' }, icon('search'), find), h('div', { class: 'pick-bar' }, up, where, fresh), list, err, h('div', { class: 'actions foot' }, ok));
  }, { cls: 'choosing' });
}
export async function pickFolder({ title, dev, start, action, bad }) {
  const x = await chooseFolder({ title, action, dev, path: start, only: true, bad });
  return x && x.path;
}

// folderField shows the folder something will go to, and changes it.
export function folderField(x, onchange, only) {
  const b = h('button', { type: 'button', class: 'folder-field', onclick: async () => {
    const y = await chooseFolder({ title: 'Save in', action: 'Save in', dev: x?.dev || here().id, path: x?.note ? '' : x?.path, only });
    if (y) { x = y; draw(); onchange(y); }
  } });
  const draw = () => put(b, icon('folder'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, x ? base(x.path) : 'Choose a folder'), x && h('span', { class: 'note' }, x.note || [nameOf(x.dev), ...parent(x.path).split('/').filter(Boolean)].join(' / '))), h('span', { class: 'change' }, 'Change'));
  draw();
  return b;
}
