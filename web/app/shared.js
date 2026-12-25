// Shared folders: files and folders from anywhere on this server behind one link, and what
// the people who have it add. Nothing is copied into one, except what is uploaded to it.
import { h, put, icon, iconBtn, btn, busy, api, post, errorLine, fail, field, toggle, toast, say, size, base, cap, parent, plural, when } from './util.js';
import { S, here, nameOf } from './state.js';
import { panel } from './side.js';
import { options, linkView, usual, limits } from './share.js';
import { thumb } from './list.js';
import { chooseFiles } from './uploads.js';

// es: what it holds from the start
export async function newShared(es, from) {
  es = [es || []].flat();
  const can = await limits(here().id);
  return panel('Shared folder', close => {
    const box = h('div', { class: 'share' }), err = errorLine(), o = options({ ends: usual(), can, plain: true });
    const name = h('input', { type: 'text', placeholder: 'Lena turns six', autocomplete: 'off', maxlength: 100, required: true, autofocus: true, value: from ? `From ${from}` : null });
    let add = false;
    const go = h('button', { class: 'btn primary big', type: 'submit' }, icon('link'), h('span', {}, 'Make link'));
    put(box, h('form', { onsubmit: ev => { ev.preventDefault(); busy(go, async () => {
      put(err);
      try {
        const v = o.read(), s = await post('/api/shares', { mode: 'collection', label: name.value.trim(), allow_upload: add, items: es.map(e => e.path), ...v });
        say('Link made'); dispatchEvent(new Event('links-changed'));
        put(box, linkView(here().id, { ...s, typed: v.password }, { onoff: () => close() }), contents(s));
        box.querySelector('.copy')?.focus();
      } catch (x) { fail(err, x); }
    }); } }, field('Name', name), es.length > 0 && h('div', { class: 'field' }, h('span', {}, 'Holds'), es.map(e => h('div', { class: 'row' }, thumb(here().id, e), h('span', { class: 'row-text' }, e.name)))),
    o.el, S.state.host?.admin && h('div', { class: 'opts' }, h('div', { class: 'opt' }, h('div', { class: 'row' }, h('span', { class: 'row-text' }, 'People can add files'), toggle(false, v => { add = v; }, { 'aria-label': 'People can add files' })))),
    err, h('div', { class: 'actions foot' }, go)));
    return box;
  });
}

// addTo puts a file or folder into one that exists, or into a new one.
export function addTo(e) {
  return panel('Add to shared folder', close => {
    const list = h('div', { class: 'section' }), err = errorLine();
    const line = (ic, text, note, run) => h('button', { type: 'button', class: 'row', onclick: run }, icon(ic, 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, text), note && h('span', { class: 'note' }, note)));
    api('/api/shares?active=1').then(ss => put(list, ss.filter(s => s.mode === 'collection' && !s.quick).map(s => line('folder', s.label, plural(s.items || 0, 'item'), async () => {
      try { await post(`/api/shares/${s.id}/items`, { paths: [e.path] }); close(); toast(`${e.name} is in ${s.label}`); dispatchEvent(new Event('links-changed')); } catch (x) { fail(err, x); }
    })), line('plus', 'New shared folder', '', () => { close(); newShared(e); })), x => fail(err, x));
    return h('div', {}, list, err);
  });
}

// contents of a shared folder, on its link's detail
export function contents(s) {
  const box = h('div', { class: 'contents' }), err = errorLine();
  let add = s.allow_upload;
  // what others send, looked at again while it comes in; only this part is drawn again
  const came = h('div', {});
  const look = async () => {
    const l = await api(`/api/shares/${s.id}/sends`).catch(() => []);
    put(came, l.length > 0 && [h('h2', {}, 'Sent by others'), h('div', { class: 'section' }, l.map(sent))]);
    if (l.some(x => x.state === 'sending')) setTimeout(() => (box.isConnected ? look() : 0), 3000); else if (coming) read();
    coming = l.some(x => x.state === 'sending');
  };
  let coming = false;
  const sent = x => { const some = `${x.got_files.toLocaleString('en-US')} of ${plural(x.files, 'file')}, ${size(x.got_bytes)} of ${size(x.bytes)}`; return h('div', { class: 'row' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, x.state === 'done' ? `${plural(x.files, 'file')}, ${size(x.bytes)}` : x.state === 'sending' ? 'On the way' : 'Incomplete'), h('span', { class: 'note num' + (x.state === 'stopped' ? ' bad' : '') }, x.state === 'done' ? cap(when(x.updated)) : some), x.state === 'sending' && h('progress', { max: x.bytes || 1, value: x.got_bytes, 'aria-label': 'Files on the way' }))); };
  const call = async (path, opts) => { try { await api(`/api/shares/${s.id}${path && '/' + path}`, opts); read(); } catch (x) { fail(err, x); } };
  const line = (e, note, label, run) => h('div', { class: 'row' }, e.own ? h('span', { class: 'pic' }, icon(e.dir ? 'folder' : 'file')) : thumb(here().id, e), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, e.name), h('span', { class: 'note' + (e.missing ? ' bad' : '') }, note)), iconBtn('x', label, run, { cls: 'plain' }));
  const show = all => put(box, h('h2', {}, 'Contents'), h('div', { class: 'section' }, all.length ? all : h('p', { class: 'none' }, 'Nothing in it yet')), err,
        came,
        S.state.host?.admin && [h('div', { class: 'actions start' }, btn('Upload files', () => chooseFiles(here().id, base(s.path), false, into()), { ic: 'upload' }), btn('Upload folder', () => chooseFiles(here().id, base(s.path), true, into()), { ic: 'files' })),
          h('div', { class: 'row' }, h('span', { class: 'row-text' }, 'People can add files'), toggle(add, on => { add = on; call('', { method: 'PATCH', body: { allow_upload: on } }); }, { 'aria-label': 'People can add files' }))]);
  async function read() {
    try {
      const v = await api(`/api/shares/${s.id}/items`);
      const all = [...v.items.map(e => line(e, e.missing ? 'Gone, or no longer yours to share' : parent(e.path).replaceAll('/', ' / ') || nameOf(here().id), `Take ${e.name} out`, () => call('items?path=' + encodeURIComponent(e.path), { method: 'DELETE' }))),
        ...v.uploads.map(e => line({ ...e, own: true }, e.dir ? 'Uploaded' : `Uploaded, ${size(e.size)}`, `Delete ${e.name}`, () => call('uploads?name=' + encodeURIComponent(e.name), { method: 'DELETE' })))];
      show(all);
    } catch (x) { put(box, err); fail(err, x); }
  }
  const into = () => ({ name: s.label, url: a => `/api/shares/${s.id}/send/${a}`, after: read });
  // the room it needs is there before it is read
  show(Array.from({ length: s.items || 1 }, () => h('div', { class: 'row', 'aria-hidden': 'true' }, h('span', { class: 'pic' }), h('span', { class: 'row-text' }, h('span', {}, '\u00a0'), h('span', { class: 'note' }, '\u00a0')))));
  read(); look();
  return box;
}
