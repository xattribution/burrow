// Sending files to a device: in pieces, with progress, picking up where it stopped
// after a dropped connection, a pause, or closing and dropping the same file again.
import { h, put, icon, iconBtn, btn, api, post, peerURL, size, store, plural, base, say, toast, $ } from './util.js';
import { S, onState, nameOf, device, reachable } from './state.js';

const CHUNK = 4 << 20;
const jobs = [];
let running = 0, open = false;
const done = new Set();
export const running_ = () => jobs;
export const onSent = fn => done.add(fn);

// Unfinished uploads are remembered by what the file is, so the same file goes on
// from the same place. The device forgets them after a week, and so does this.
const memory = () => (store('uploads') || []).filter(m => Date.now() - m.at < 6.5 * 864e5);
const same = (j, m) => m.dev === j.dev && m.dir === j.dir && m.name === j.f.name && m.size === j.f.size && m.mtime === j.f.lastModified;
const remember = j => store('uploads', [...memory().filter(m => !same(j, m)), { id: j.id, dev: j.dev, dir: j.dir, name: j.f.name, size: j.f.size, mtime: j.f.lastModified, at: Date.now() }].slice(-200));
const forget = j => store('uploads', memory().filter(m => !same(j, m)));

export function sendFiles(dev, dir, files) {
  for (const x of files) {
    const f = x.f || x;
    jobs.push({ dev, dir: x.dir || dir, f, off: 0, state: 'waiting', rate: 0 });
  }
  if (!files.length) return;
  say(`Uploading ${plural(files.length, 'file')} to ${nameOf(dev)}`);
  draw(); pump();
}
export function chooseFiles(dev, dir) {
  const i = h('input', { type: 'file', multiple: true, class: 'sr', tabindex: -1, 'aria-hidden': 'true', onchange: () => { sendFiles(dev, dir, [...i.files]); i.remove(); }, oncancel: () => i.remove() });
  document.body.append(i);
  i.click();
}

function pump() {
  while (running < 2) {
    const j = jobs.find(x => x.state === 'waiting');
    if (!j) break;
    running++;
    j.state = 'sending';
    run(j).catch(e => { if (j.state !== 'paused' && j.state !== 'canceled') { j.state = 'failed'; j.error = e.away || !e.status ? `The connection to ${nameOf(j.dev)} was lost.` : e.message; } }).finally(() => { running--; draw(); pump(); });
  }
  draw();
}
async function run(j) {
  const u = (p, q) => peerURL(j.dev, 'uploads' + p, q);
  j.error = '';
  if (!j.id) { const m = memory().find(x => same(j, x)); if (m) j.id = m.id; }
  if (j.id) { try { j.off = (await api(u('/' + j.id))).offset; } catch (e) { if (e.status !== 404 && e.status !== 410) throw e; j.id = null; j.off = 0; } }
  if (!j.id) { j.id = (await post(u(''), { dir: j.dir, name: j.f.name, size: j.f.size, mtime: j.f.lastModified, conflict: 'rename' })).id; remember(j); }
  let tries = 0;
  while (j.off < j.f.size) {
    if (j.state !== 'sending') return;
    try {
      const r = await put1(j, u('/' + j.id, { offset: j.off }), j.f.slice(j.off, Math.min(j.off + CHUNK, j.f.size)));
      if (r.status === 409 && r.data.offset != null) { j.off = r.data.offset; continue; }
      if (r.status === 404 || r.status === 410) { forget(j); j.id = null; throw Object.assign(new Error('The device dropped this upload. Try again to start over.'), { status: r.status, final: true }); }
      if (r.status >= 400 && r.status !== 502 && r.status !== 503 && r.status !== 504) throw Object.assign(new Error(r.data.error || `It was refused (error ${r.status}).`), { status: r.status, final: true });
      if (r.status !== 200) throw new Error();
      j.off = r.data.offset; j.part = 0; tries = 0;
    } catch (e) {
      if (j.state !== 'sending') return;
      if (e.final || ++tries > 6) throw e;
      j.part = 0; j.wait = true; draw();
      await new Promise(ok => setTimeout(ok, Math.min(15000, 800 * 2 ** tries)));
      j.wait = false;
      if (j.state !== 'sending') return;
      try { j.off = (await api(u('/' + j.id))).offset; } catch (x) { if (x.status === 404) throw Object.assign(x, { final: true }); }
    }
    draw();
  }
  if (j.state !== 'sending') return;
  const v = await post(u(`/${j.id}/finish`));
  j.state = 'done'; j.saved = v.name || base(v.path || j.f.name);
  forget(j);
  done.forEach(fn => fn(j.dev, j.dir));
  if (!jobs.some(x => x.state === 'waiting' || x.state === 'sending')) { say('Uploads finished'); settle(); }
}
function put1(j, url, blob) {
  return new Promise((ok, no) => {
    const x = j.xhr = new XMLHttpRequest();
    const t0 = performance.now(), from = j.off;
    x.open('PUT', url);
    x.setRequestHeader('X-Burrow', '1');
    x.upload.onprogress = e => {
      j.part = e.loaded;
      const s = (performance.now() - t0) / 1000;
      if (s > .3) j.rate = (j.rate ? j.rate * .7 : 0) + (j.rate ? .3 : 1) * ((j.off + e.loaded - from) / s);
      draw();
    };
    x.onload = () => { let data = {}; try { data = JSON.parse(x.responseText); } catch { /* not JSON */ } ok({ status: x.status, data }); };
    x.onerror = x.onabort = x.ontimeout = () => no(new Error());
    x.send(blob);
  });
}
const act = {
  pause(j) { j.state = 'paused'; j.xhr?.abort(); draw(); },
  resume(j) { j.state = 'waiting'; j.error = ''; pump(); },
  cancel(j) { const had = j.id; j.state = 'canceled'; j.xhr?.abort(); forget(j); jobs.splice(jobs.indexOf(j), 1); if (had) api(peerURL(j.dev, 'uploads/' + had), { method: 'DELETE' }).catch(() => {}); draw(); },
};

function time(s) { return s < 60 ? 'less than a minute left' : s < 3600 ? `${Math.round(s / 60)} min left` : `${(s / 3600).toFixed(1)} h left`; }
let raf = 0;
function draw() { if (!raf) raf = requestAnimationFrame(() => { raf = 0; paint(); }); }
function paint() {
  let t = $('.tray');
  const saved = (S.state?.saves || []).filter(s => !hiddenSaves.has(s.id));
  if (!jobs.length && !saved.length) { t?.remove(); return; }
  if (!t) { t = h('section', { class: 'tray', 'aria-label': 'Transfers' }, h('header', {}), h('ul', {})); ($('#status') || document.body).append(t); }
  const left = jobs.filter(j => j.state === 'sending' || j.state === 'waiting'), bad = jobs.filter(j => j.state === 'failed');
  const total = left.reduce((n, j) => n + j.f.size, 0), sent = left.reduce((n, j) => n + j.off + (j.part || 0), 0);
  const rate = jobs.filter(j => j.state === 'sending').reduce((n, j) => n + j.rate, 0);
  const saving = saved.filter(s => s.state === 'saving'), lost = saved.filter(s => s.state === 'failed');
  const title = !jobs.length ? (saving.length ? `Downloading ${plural(saving.length, 'file')}` : lost.length ? `${plural(lost.length, 'download')} stopped` : `${plural(saved.length, 'file')} in Downloads`) : left.length ? `Uploading ${plural(left.length, 'file')}` : bad.length ? `${plural(bad.length, 'upload')} stopped` : jobs.some(j => j.state === 'paused') ? 'Paused' : `${plural(jobs.length, 'file')} uploaded`;
  // Only what changed is replaced, so a button is never pulled away mid-press.
  const hd = $('header', t), idle = !left.length && !saving.length, hk = [idle, open].join();
  if (hd.dataset.k !== hk) {
    const had = hd.contains(document.activeElement);
    hd.dataset.k = hk;
    put(hd, h('b', {}), h('span', { class: 'note num grow' }),
      iconBtn('down', open ? 'Hide transfers' : 'Show transfers', () => { open = !open; draw(); }, { cls: 'plain' + (open ? '' : ' flip'), 'aria-expanded': String(open) }),
      idle && iconBtn('x', 'Clear transfers', () => { (S.state?.saves || []).forEach(s => hiddenSaves.add(s.id)); jobs.splice(0, jobs.length, ...jobs.filter(j => j.state === 'paused')); draw(); }, { cls: 'plain' }));
    if (had) $('button', hd).focus();
  }
  $('b', hd).textContent = title;
  const all = $('.tray > progress') || h('progress', { 'aria-label': 'Everything together' });
  all.hidden = !left.length || open; all.max = total || 1; all.value = sent;
  if (!all.parentNode) hd.after(all);
  $('.note', hd).textContent = left.length && rate ? time((total - sent) / rate) : '';
  const ul = $('ul', t);
  ul.hidden = !open;
  const show = [...jobs].sort((x, y) => rank(x) - rank(y)).slice(0, 60);
  const els = show.map(j => {
    if (j.drawn !== j.state) { j.drawn = j.state; j.el = item(j); }
    const n = $('.note', j.el), p = $('progress', j.el);
    if (j.state !== 'failed' && n.textContent !== line(j)) n.textContent = line(j);
    if (p) p.value = j.off + (j.part || 0);
    return j.el;
  });
  for (const s of saved) els.push(saveItem(s));
  if (els.length !== ul.children.length || els.some((e, i) => ul.children[i] !== e)) ul.replaceChildren(...els);
}
// Downloads in the desktop app are done by the program, which reports them in its state.
const hiddenSaves = new Set(), saveEls = new Map();
function saveItem(s) {
  let r = saveEls.get(s.id);
  if (r?.state !== s.state) {
    r = { state: s.state, el: h('li', {}, h('div', { class: 'up-text' }, h('span', { class: 'up-name' }, s.name), h('span', { class: 'note num' + (s.state === 'failed' ? ' bad' : '') })),
      s.state === 'saving' && h('progress', { max: s.total > 0 ? s.total : null, 'aria-label': `${s.name} progress` }),
      s.state === 'done' && btn('Show', () => post('/api/app/show', { save: s.id }).catch(x => toast(x.message)))) };
    saveEls.set(s.id, r);
    if (s.state === 'done') say(`${s.name} is in Downloads`);
  }
  $('.note', r.el).textContent = s.state === 'failed' ? s.error : s.state === 'done' ? 'In Downloads' : s.total > 0 ? `${size(s.done)} of ${size(s.total)}` : size(s.done);
  const p = $('progress', r.el);
  if (p && s.total > 0) { p.max = s.total; p.value = s.done; }
  return r.el;
}
onState(() => { if (S.state?.saves?.length) draw(); });
const item = j => h('li', {}, h('div', { class: 'up-text' }, h('span', { class: 'up-name' }, j.f.name), h('span', { class: 'note num' + (j.state === 'failed' ? ' bad' : '') }, j.state === 'failed' && icon('warn'), line(j))),
  (j.state === 'sending' || j.state === 'paused') && h('progress', { max: j.f.size || 1, 'aria-label': `${j.f.name} progress` }),
  j.state === 'done' ? icon('check', 'ok') : h('span', { class: 'up-act' },
    j.state === 'failed' ? btn('Try again', () => act.resume(j)) : j.state === 'paused' ? btn('Resume', () => act.resume(j)) : j.state === 'sending' ? btn('Pause', () => act.pause(j)) : null,
    iconBtn('x', `Cancel ${j.f.name}`, () => act.cancel(j), { cls: 'plain' })));
// When everything arrived, the panel leaves by itself after a while, unless it is being used.
let tidy;
function settle() {
  clearTimeout(tidy);
  tidy = setTimeout(() => {
    const t = $('.tray');
    if (!t || jobs.some(j => j.state !== 'done')) return;
    if (t.matches(':hover, :focus-within')) { settle(); return; }
    jobs.length = 0; draw();
  }, 8000);
}
const rank = j => ({ failed: 0, sending: 1, paused: 2, waiting: 3, done: 4 }[j.state]);
const line = j => ({
  waiting: () => `Waiting, ${size(j.f.size)}`, paused: () => `Paused at ${size(j.off)} of ${size(j.f.size)}`, failed: () => j.error,
  sending: () => (j.wait ? 'Reconnecting' : `${size(j.off + (j.part || 0))} of ${size(j.f.size)}`), done: () => (j.saved && j.saved !== j.f.name ? `Saved as ${j.saved}` : `On ${nameOf(j.dev)}`),
}[j.state]());

addEventListener('beforeunload', e => { if (jobs.some(j => j.state === 'sending' || j.state === 'waiting')) e.preventDefault(); });
addEventListener('online', () => jobs.filter(j => j.state === 'failed' && !j.id).forEach(act.resume));

// ---- dropping files onto a folder ----

export function guardDrops() {
  let on = null, hint = null;
  const isFiles = e => [...(e.dataTransfer?.types || [])].includes('Files');
  const clear = () => { on?.classList.remove('drop-on'); on = null; hint?.remove(); hint = null; };
  const target = e => { const t = e.target.closest?.('[data-drop]'); const dev = t?.closest('[data-dev]')?.dataset.dev; return t && dev && !$('dialog[open]') && reachable(device(dev)) ? { t, dev, dir: t.dataset.drop } : null; };
  addEventListener('dragover', e => {
    if (!isFiles(e)) return;
    e.preventDefault(); // a missed drop would otherwise open the file over the app
    const x = target(e);
    e.dataTransfer.dropEffect = x ? 'copy' : 'none';
    if (x?.t === on) return;
    clear();
    if (!x) return;
    on = x.t;
    on.classList.add('drop-on');
    hint = h('div', { class: 'toast hint' }, icon('upload'), h('span', {}, `Upload to ${base(x.dir)} on ${nameOf(x.dev)}`));
    ($('#status') || document.body).prepend(hint);
  });
  addEventListener('dragleave', e => { if (!e.relatedTarget) clear(); });
  addEventListener('drop', async e => {
    if (!isFiles(e)) return;
    e.preventDefault();
    const x = target(e);
    clear();
    if (!x) return;
    // the entries have to be taken before this handler gives way
    const items = [...e.dataTransfer.items].filter(i => i.kind === 'file').map(i => i.webkitGetAsEntry?.() || i.getAsFile()).filter(Boolean);
    try {
      const files = [], dirs = [];
      const walk = async (en, dir) => {
        if (en instanceof File) { files.push({ f: en, dir }); return; }
        if (en.isFile) { files.push({ f: await new Promise((ok, no) => en.file(ok, no)), dir }); return; }
        const sub = dir + '/' + en.name, rd = en.createReader();
        dirs.push(sub);
        for (let b; (b = await new Promise((ok, no) => rd.readEntries(ok, no))).length;) for (const c of b) await walk(c, sub);
      };
      for (const it of items) await walk(it, x.dir);
      for (const d of dirs) await post(peerURL(x.dev, 'fs/mkdir'), { path: d, parents: true });
      if (dirs.length) done.forEach(fn => fn(x.dev, x.dir));
      sendFiles(x.dev, x.dir, files);
    } catch (err) { toast(err.status ? err.message : 'The dropped files couldn\u2019t be read.'); }
  });
}
