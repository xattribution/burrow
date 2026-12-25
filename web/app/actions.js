// What can be done with files, the same from every list and from the viewer.
import { h, post, api, peerURL, dialog, btn, busy, errorLine, fail, toast, plural, base, parent, say, size, when, menu, copy } from './util.js';
import { S, device, nameOf, reachable, go, fileHref } from './state.js';
import { cache, changed } from './cache.js';
import { shareSheet } from './share.js';
import { pickFolder, chooseFolder } from './choose.js';
import { host, favorites, readFavorites } from './nav.js';
import { receive } from './receive.js';
import { addTo } from './shared.js';
import { read } from './moves.js';

export async function newFolder(dev, path) {
  await dialog('New folder', close => nameForm('Name', '', 'Create', async name => {
    await post(peerURL(dev, 'fs/mkdir'), { path: path + '/' + name });
    changed(dev, path);
    close();
    say(`Created ${name}`);
  }, close), { cls: 'narrow' });
}
export async function rename(dev, e) {
  await dialog(e.dir ? 'Rename folder' : 'Rename file', close => nameForm('Name', e.name, 'Rename', async name => {
    if (name !== e.name) {
      await moveOne(dev, e.path, parent(e.path) + '/' + name);
      changed(dev, parent(e.path));
    }
    close();
  }, close), { cls: 'narrow' });
}
function nameForm(label, value, action, run, close) {
  const err = errorLine();
  const f = h('input', { type: 'text', value, autocomplete: 'off', spellcheck: 'false', required: true, maxlength: 255, autofocus: true });
  const go = h('button', { class: 'btn primary', type: 'submit' }, h('span', {}, action));
  // the name without its ending is what people change
  setTimeout(() => { const dot = value.lastIndexOf('.'); f.focus(); f.setSelectionRange(0, dot > 0 ? dot : value.length); });
  return h('form', { onsubmit: e => {
    e.preventDefault();
    const name = f.value.trim();
    if (!name) return;
    if (/[/\\]/.test(name)) { fail(err, 'A name can\u2019t contain / or \\.'); return; }
    busy(go, async () => { try { err.replaceChildren(); await run(name); } catch (x) { fail(err, x); f.focus(); } });
  } }, h('label', { class: 'field' }, h('span', {}, label), f), err, h('div', { class: 'actions' }, btn('Cancel', () => close()), go));
}

// Moving between two disks copies in the background; wait for it and say how it went.
async function moveOne(dev, from, to) {
  const r = await post(peerURL(dev, 'fs/move'), { from, to });
  if (!r.job) return r;
  for (;;) {
    await new Promise(ok => setTimeout(ok, 800));
    const j = await api(peerURL(dev, 'jobs/' + r.job));
    if (j.state === 'failed') throw new Error(j.error || 'It couldn\u2019t be moved.');
    if (j.state === 'done') return r;
    if (j.total) toast(`Moving ${base(from)}: ${size(j.done)} of ${size(j.total)}`);
  }
}
export async function moveTo(dev, es) {
  const from = parent(es[0].path);
  const dest = await pickFolder({ title: es.length === 1 ? `Move ${es[0].name}` : `Move ${plural(es.length, 'item')}`, dev, start: from, action: 'Move here', bad: p => p === from || es.some(e => p === e.path || p.startsWith(e.path + '/')) });
  if (dest != null) await moveInto(dev, es, dest);
}
export async function moveInto(dev, es, dest) {
  const from = parent(es[0].path);
  const done = [], bad = [];
  for (const e of es) {
    try { await moveOne(dev, e.path, dest + '/' + e.name); done.push(e); } catch (x) { bad.push([e, x]); }
  }
  changed(dev, from); changed(dev, dest);
  if (bad.length) { trouble(`${done.length} of ${es.length} moved`, bad); return; }
  toast(`Moved ${es.length === 1 ? es[0].name : plural(es.length, 'item')} to ${base(dest)}`, 'Undo', async () => {
    try { for (const e of done) await moveOne(dev, dest + '/' + e.name, e.path); toast('Moved back'); } catch (x) { toast(x.message); }
    changed(dev, from); changed(dev, dest);
  });
}
function trouble(title, bad) {
  dialog(title, close => h('div', {}, h('ul', { class: 'problems' }, bad.map(([e, x]) => h('li', {}, h('b', {}, e.name), h('span', {}, x.message || x)))), h('div', { class: 'actions' }, btn('Close', () => close(), { cls: 'primary' }))), { cls: 'narrow' });
}

export async function remove(dev, es) {
  const dirs = new Set(es.map(e => parent(e.path)));
  const gone = new Set(es.map(e => e.path));
  // taken off the list at once; put back if the device refuses
  for (const d of dirs) cache.edit(dev, d, list => list.filter(e => !gone.has(e.path)));
  let res = [];
  try {
    for (let i = 0; i < es.length; i += 500) res = res.concat(await post(peerURL(dev, 'fs/delete'), { paths: es.slice(i, i + 500).map(e => e.path) }));
  } catch (x) { dirs.forEach(d => changed(dev, d)); toast(x.away ? `${nameOf(dev)} didn\u2019t answer. Nothing was deleted.` : x.message); return false; }
  dirs.forEach(d => changed(dev, d));
  const ok = res.filter(r => r.ok), bad = res.filter(r => !r.ok);
  if (bad.length) trouble(`${plural(ok.length, 'item')} deleted, ${bad.length} not`, bad.map(r => [{ name: base(r.path) }, new Error(r.error)]));
  if (ok.length) {
    toast(`Deleted ${ok.length === 1 ? base(ok[0].path) : plural(ok.length, 'item')}`, 'Undo', async () => {
      const lost = [];
      for (const r of ok) try { await post(peerURL(dev, `trash/${r.trash_id}/restore`)); } catch (x) { lost.push([{ name: base(r.path) }, x]); }
      dirs.forEach(d => changed(dev, d));
      if (lost.length) trouble('Not everything could be put back', lost); else toast('Put back');
    });
  }
  return ok.length > 0;
}

export async function download(dev, es) {
  if (S.state?.shell) { // the desktop window can't save files itself; the program puts them in Downloads
    for (const e of es) try { await post('/api/app/save', { device: dev, path: e.path, zip: e.dir }); } catch (x) { toast(x.message); return; }
    return;
  }
  for (const [i, e] of es.entries()) {
    if (i) await new Promise(ok => setTimeout(ok, 700)); // browsers drop downloads started together
    const a = h('a', { href: e.dir ? peerURL(dev, 'zip', { path: e.path }) : peerURL(dev, 'raw', { path: e.path, dl: 1 }), download: e.dir ? e.name + '.zip' : e.name, class: 'sr' });
    document.body.append(a); a.click(); a.remove();
  }
  say(es.length === 1 ? `Downloading ${es[0].name}` : `Downloading ${plural(es.length, 'item')}`);
}

async function details(dev, e) {
  const list = h('dl', { class: 'facts' });
  const fact = (k, v) => v && list.append(h('div', {}, h('dt', {}, k), h('dd', {}, v)));
  fact('On', nameOf(dev));
  fact('Folder', parent(e.path).replaceAll('/', ' / ') || e.name);
  fact('Changed', when(e.mtime));
  if (!e.dir) fact('Size', size(e.size));
  const p = dialog(e.name, close => h('div', {}, list, h('div', { class: 'actions' }, btn('Close', () => close(), { cls: 'primary' }))), { cls: 'narrow' });
  try {
    const i = await api(peerURL(dev, 'info', { path: e.path }));
    if (e.dir) fact('Holds', `${plural(i.items || 0, 'item')}, ${size(i.total_size || 0)}`);
    const live = (i.shares || []).filter(s => s.state === 'active').length;
    if (live) fact('Links', plural(live, 'active link'));
  } catch { /* what the list knew is still shown */ }
  return p;
}

// copyTo copies to any folder on any device; it runs on the server or the program, page or no page
async function copyTo(dev, e) {
  const x = await chooseFolder({ title: `Copy ${e.name}`, action: 'Copy to' });
  if (x) await copyInto(dev, [e], x.dev, x.path);
}
export async function copyInto(dev, es, to, path) {
  const at = id => (device(id)?.this ? '' : id);
  for (const e of es) {
    const send = more => post('/api/app/copy', { from: { device: at(dev), path: e.path }, to: { device: at(to), path: `${path}/${e.name}` }, more });
    const said = () => toast(`Copying ${e.name} to ${base(path)}`, 'Show', () => go('#/transfers'));
    try { await send(false); said(); read(); } catch (x) {
      // a folder of that name is there already, maybe from a copy that didn't end
      if (x.data?.folder) toast(`${base(path)} has a folder ${e.name} already`, 'Copy what\u2019s missing', () => send(true).then(said, y => toast(y.message))); else toast(x.message);
    }
  }
}
async function favorite(e, on) {
  try { await api('/api/favorites' + (on ? '' : '?' + new URLSearchParams({ path: e.path })), on ? { method: 'POST', body: { path: e.path } } : { method: 'DELETE' }); await readFavorites(); } catch (x) { toast(x.message); }
}

export function fileMenu(dev, e, at, { canWrite, canShare, onopen, top, reveal }) {
  const d = device(dev), on = reachable(d);
  menu(at, [
    on && onopen && ['Open', 'open', onopen],
    reveal && ['Show in folder', 'files', () => go(fileHref(dev, parent(e.path)))],
    on && canShare && ['Share link', 'link', () => shareSheet(dev, e)],
    on && host() && d?.this && canShare && ['Add to shared folder', 'plus', () => addTo(e)],
    on && canWrite && e.dir && ['Receive files here', 'inbox', () => receive({ dev, path: e.path })],
    on && [e.dir ? 'Download as zip' : 'Download', 'download', () => download(dev, [e])],
    host() && d?.this && (favorites().some(f => f.path === e.path) ? ['Take off favorites', 'star', () => favorite(e, false)] : ['Add to favorites', 'star', () => favorite(e, true)]),
    ['Copy path', 'copy', () => copy(e.path).then(() => toast('Path copied'))],
    ['Details', 'list', () => details(dev, e)],
    on && canWrite && !top && ['Rename', 'edit', () => rename(dev, e), { sep: true }],
    on && canWrite && !top && ['Move', 'move', () => moveTo(dev, [e])],
    on && host() && !top && ['Copy to', 'copy', () => copyTo(dev, e)],
    on && canWrite && !top && ['Delete', 'trash', () => remove(dev, [e]), { danger: true }],
  ], e.name);
}
