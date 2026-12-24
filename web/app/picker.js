// Choosing a folder: on one of the devices' shared folders, or anywhere on this
// computer when picking what to share.
import { h, put, icon, api, dialog, btn, iconBtn, loading, errorLine, fail, base, parent, size, plural } from './util.js';
import { load, cache } from './cache.js';

// With many, files are listed too, and any number of both can be ticked in any folder.
function chooser({ title, read, start, action, bad, places, many }) {
  return dialog(title, close => {
    let cur = null, seq = 0;
    const list = h('ul', { class: 'pick-list', 'aria-label': 'Folders' });
    const side = places && h('ul', { class: 'pick-places', 'aria-label': 'Places' });
    const up = iconBtn('back', 'Up one folder', () => show(cur.parent), { cls: 'plain' });
    const where = h('span', { class: 'pick-where', 'aria-live': 'polite' });
    const err = errorLine();
    const ticked = new Map(); // path to what it is
    const ok = btn(action, () => close(many ? [...ticked.values()] : cur.path), { cls: 'primary' });
    const count = () => { ok.disabled = !ticked.size; ok.firstChild.textContent = ticked.size ? `Add ${plural(ticked.size, 'item')}` : action; };
    const tick = (d, dir) => h('input', { type: 'checkbox', class: 'check', checked: ticked.has(d.path), 'aria-label': dir ? `Choose the folder ${d.name}` : null, onchange: e => { if (e.target.checked) ticked.set(d.path, { name: d.name, path: d.path, dir }); else ticked.delete(d.path); count(); } });
    const file = d => h('li', {}, h('label', { class: 'pick-file' }, tick(d, false), icon('file'), h('span', {}, d.name), h('small', { class: 'note num' }, size(d.size))));
    const item = (d, ic = 'folder', box = false) => h('li', { class: box ? 'pick-many' : null }, box && tick(d, true), h('button', { type: 'button', onclick: () => show(d.path) }, icon(ic), h('span', {}, d.name)));
    async function show(path) {
      const n = ++seq;
      const t = setTimeout(() => n === seq && put(list, h('li', {}, loading())), 200);
      try {
        const v = await read(path);
        if (n !== seq) return;
        const had = list.contains(document.activeElement);
        cur = v;
        put(err);
        put(list, v.dirs.length || v.files?.length ? [v.dirs.map(d => item(d, 'folder', many)), (v.files || []).map(file)] : h('li', { class: 'none' }, many ? 'Nothing in here' : 'No folders in here'));
        if (side) put(side, (v.places || []).map(p => { const li = item(p, 'folder'); if (p.path === v.path) li.firstChild.setAttribute('aria-current', 'true'); return li; }));
        put(where, v.name);
        where.title = v.path;
        up.disabled = v.parent == null;
        if (many) count(); else ok.disabled = !v.path || !!bad?.(v.path);
        list.scrollTop = 0;
        if (had) (list.querySelector('button') || up).focus();
      } catch (x) { if (n === seq) { fail(err, x); if (!cur) put(list); } } finally { clearTimeout(t); }
    }
    up.disabled = ok.disabled = true;
    show(start);
    return h('div', { class: 'pick' + (side ? ' with-places' : '') }, h('div', { class: 'pick-bar' }, up, where), side, list, err,
      h('div', { class: 'actions' }, btn('Cancel', () => close()), ok));
  }, { cls: 'wide' });
}

export function pickFolder({ title, dev, start, action, bad }) {
  return chooser({ title, start, action, bad: p => bad?.(p), read: async path => {
    const v = cache.get(dev, path) || await load(dev, path);
    return { path, name: path ? base(path) : 'All folders', parent: path ? parent(path) : null, dirs: v.entries.filter(e => e.dir) };
  } });
}

// pickToSend: files and folders of this computer, as [{name, path, dir}]
export const pickToSend = () => pickLocal({ title: 'Choose files and folders', action: 'Add', many: true });

export function pickLocal({ title = 'Choose a folder', action = 'Add this folder', many = false } = {}) {
  return chooser({ title, start: '', action, places: true, many, read: async path => {
    const v = await api('/api/app/browse?' + new URLSearchParams({ path, ...(many && { files: 1 }) }));
    const name = v.places?.find(p => p.path === v.path)?.name || v.path.split(/[\\/]/).filter(Boolean).pop() || 'This device';
    return { path: v.path, name, parent: v.parent || null, dirs: v.dirs || [], files: v.files, places: v.places };
  } });
}
