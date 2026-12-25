// Sending files and folders to a device, with progress. send.js does the sending: it
// goes on after a dropped connection for as long as the app is open, and the same folder
// dropped again sends only what is missing.
import { h, put, icon, iconBtn, btn, post, peerURL, size, store, plural, base, say, toast, $ } from './util.js';
import { S, onState, nameOf, device, reachable } from './state.js';
import { Send, readDrop, readFolder, readFiles, time } from './send.js';

const jobs = []; // one for each time something was dropped or chosen
let open = false;
const done = new Set();
export const onSent = fn => done.add(fn);
const me = () => { let w = store('sender'); if (!w) store('sender', w = Math.random().toString(36).slice(2)); return w; };

// into: a shared folder instead, { name, url(action), after() }
function sendList(dev, dir, list, into) {
  if (!list.items.length && !list.dirs.length && !list.bad.length) return;
  const s = new Send({ who: me(), headers: { 'X-Burrow': '1' }, changed: draw, url: (a, q) => (into ? into.url(a) + '?' + new URLSearchParams(q) : peerURL(dev, 'send/' + a, { dir, ...q })), single: into ? null : { dev, dir, url: (p, q) => peerURL(dev, p.slice(1), q) } });
  s.add(list);
  const top = [...new Set([...s.items.map(i => i.path), ...s.dirs, ...s.lost.map(l => l.path)].map(p => p.split('/')[0]))];
  jobs.push({ dev, dir, s, into, name: top.length === 1 ? top[0] : plural(s.items.length, 'file'), waiting: true });
  say(`Uploading ${plural(s.items.length, 'file')} to ${into?.name || nameOf(dev)}`);
  draw(); pump();
}
export const busyUploads = () => jobs.some(j => j.waiting || j.s.running);
export function chooseFiles(dev, dir, folder, into) {
  if (folder && window.showDirectoryPicker) { window.showDirectoryPicker().then(d => readFolder(d)).then(l => sendList(dev, dir, l, into), e => { if (e.name !== 'AbortError') toast(e.message); }); return; }
  const i = h('input', { type: 'file', multiple: true, class: 'sr', tabindex: -1, 'aria-hidden': 'true', onchange: () => { sendList(dev, dir, readFiles(i.files), into); i.remove(); }, oncancel: () => i.remove() });
  if (folder) i.webkitdirectory = true;
  document.body.append(i);
  i.click();
}

// one at a time to each device
function pump() {
  for (const j of jobs) {
    if (!j.waiting || jobs.some(x => x.dev === j.dev && x.s.running)) continue;
    j.waiting = false;
    let seen = 0;
    const look = setInterval(() => { if (j.s.arrived > seen) { seen = j.s.arrived; told(j); } }, 3000);
    j.s.run().finally(() => {
      clearInterval(look);
      told(j);
      if (j.s.state === 'done' && !jobs.some(x => x.waiting || x.s.running)) { say('Uploads finished'); settle(); }
      draw(); pump();
    });
  }
  draw();
}
const told = j => (j.into ? j.into.after() : done.forEach(fn => fn(j.dev, j.dir)));
const act = {
  pause(j) { j.waiting = false; j.s.pause(); draw(); pump(); },
  resume(j) { j.waiting = true; pump(); },
  cancel(j) { jobs.splice(jobs.indexOf(j), 1); j.waiting = false; j.s.cancel().catch(() => {}).finally(pump); draw(); },
};
const stateOf = j => (j.waiting ? 'waiting' : j.s.running ? 'sending' : j.s.state === 'idle' ? 'paused' : j.s.state);

let raf = 0;
function draw() { if (!raf) raf = requestAnimationFrame(() => { raf = 0; paint(); }); }
function paint() {
  let t = $('.tray');
  const saved = (S.state?.saves || []).filter(s => !hiddenSaves.has(s.id));
  if (!jobs.length && !saved.length) { t?.remove(); return; }
  if (!t) { t = h('section', { class: 'tray', 'aria-label': 'Transfers' }, h('header', {}), h('ul', {})); ($('#status') || document.body).append(t); }
  const left = jobs.filter(j => ['sending', 'waiting'].includes(stateOf(j))), bad = jobs.reduce((n, j) => n + (stateOf(j) === 'failed' ? j.s.failed.length || 1 : 0), 0);
  const total = left.reduce((n, j) => n + j.s.bytes, 0), sent = left.reduce((n, j) => n + j.s.sent, 0), files = l => plural(l.reduce((n, j) => n + j.s.items.length, 0), 'file');
  const rate = left.reduce((n, j) => n + (j.s.running ? j.s.rate : 0), 0);
  const saving = saved.filter(s => s.state === 'saving'), lost = saved.filter(s => s.state === 'failed');
  const title = !jobs.length ? (saving.length ? `Downloading ${plural(saving.length, 'file')}` : lost.length ? `${plural(lost.length, 'download')} stopped` : `${plural(saved.length, 'file')} in Downloads`) : left.length ? `Uploading ${files(left)}` : bad ? `${plural(bad, 'file')} not uploaded` : jobs.some(j => stateOf(j) === 'paused') ? 'Paused' : `${files(jobs)} uploaded`;
  // Only what changed is replaced, so a button is never pulled away mid-press.
  const hd = $('header', t), idle = !left.length && !saving.length, hk = [idle, open].join();
  if (hd.dataset.k !== hk) {
    const had = hd.contains(document.activeElement);
    hd.dataset.k = hk;
    put(hd, h('b', {}), h('span', { class: 'note num grow' }),
      iconBtn('down', open ? 'Hide transfers' : 'Show transfers', () => { open = !open; draw(); }, { cls: 'plain' + (open ? '' : ' flip'), 'aria-expanded': String(open) }),
      idle && iconBtn('x', 'Clear transfers', () => { (S.state?.saves || []).forEach(s => hiddenSaves.add(s.id)); jobs.splice(0, jobs.length, ...jobs.filter(j => stateOf(j) === 'paused')); draw(); }, { cls: 'plain' }));
    if (had) $('button', hd).focus();
  }
  $('b', hd).textContent = title;
  const all = $('.tray > progress') || h('progress', { 'aria-label': 'Everything together' });
  all.hidden = !left.length || open; all.max = total || 1; all.value = sent;
  if (!all.parentNode) hd.after(all);
  $('.note', hd).textContent = left.length && rate ? time((total - sent) / rate) + ' left' : '';
  const ul = $('ul', t);
  ul.hidden = !open;
  const show = [...jobs].sort((x, y) => rank(x) - rank(y)).slice(0, 60);
  const els = show.map(j => {
    const st = stateOf(j) + j.s.failed.length;
    if (j.drawn !== st) { j.drawn = st; j.el = item(j); }
    const n = $('.note', j.el), p = $('progress', j.el);
    if (n.textContent !== line(j)) n.textContent = line(j);
    if (p) { p.max = j.s.bytes || 1; p.value = j.s.sent; }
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
const item = j => { const st = stateOf(j), bad = j.s.failed; return h('li', {}, h('div', { class: 'up-text' }, h('span', { class: 'up-name' }, j.name), h('span', { class: 'note num' + (st === 'failed' ? ' bad' : '') }, line(j)),
  bad.length > 0 && st !== 'sending' && h('ul', { class: 'up-bad note' }, bad.slice(0, 50).map(f => h('li', {}, `${f.path}: ${f.error}`)), bad.length > 50 && h('li', {}, `and ${bad.length - 50} more`))),
  (st === 'sending' || st === 'paused') && h('progress', { max: 1, 'aria-label': `${j.name} progress` }),
  st === 'done' ? icon('check', 'ok') : h('span', { class: 'up-act' },
    st === 'failed' ? btn('Try again', () => act.resume(j)) : st === 'paused' ? btn('Resume', () => act.resume(j)) : st === 'sending' ? btn('Pause', () => act.pause(j)) : null,
    iconBtn('x', `Cancel ${j.name}`, () => act.cancel(j), { cls: 'plain' }))); };
// When everything arrived, the panel leaves by itself after a while, unless it is being used.
let tidy;
function settle() {
  clearTimeout(tidy);
  tidy = setTimeout(() => {
    const t = $('.tray');
    if (!t || jobs.some(j => stateOf(j) !== 'done')) return;
    if (t.matches(':hover, :focus-within')) { settle(); return; }
    jobs.length = 0; draw();
  }, 8000);
}
const rank = j => ({ failed: 0, sending: 1, paused: 2, waiting: 3, done: 4 }[stateOf(j)]);
const line = j => {
  const s = j.s, n = s.items.length, many = n > 1 ? `${s.arrived.toLocaleString('en-US')} of ${plural(n, 'file')}, ` : '', there = s.items.filter(i => i.skipped).length, renamed = s.items.filter(i => i.state === 'done' && i.saved);
  return {
    waiting: () => `Waiting, ${size(s.bytes)}`, paused: () => `Paused at ${size(s.sent)} of ${size(s.bytes)}`,
    failed: () => s.fail || `${s.arrived.toLocaleString('en-US')} of ${plural(n + s.lost.length, 'file')} uploaded`,
    sending: () => (s.trouble ? (s.trouble.text.startsWith('The connection') ? 'Reconnecting' : s.trouble.text) : `${many}${size(s.sent)} of ${size(s.bytes)}`),
    done: () => (renamed.length === 1 ? `Saved as ${renamed[0].saved}` : renamed.length ? `${plural(renamed.length, 'file')} saved with a number, because the name was taken` : there ? (there === n ? 'Already there' : `${there.toLocaleString('en-US')} of ${n.toLocaleString('en-US')} were there already`) : (j.into ? `In ${j.into.name}` : `On ${nameOf(j.dev)}`)),
  }[stateOf(j)]();
};

addEventListener('beforeunload', e => { if (busyUploads()) e.preventDefault(); });
addEventListener('online', () => jobs.forEach(j => j.s.hurry()));
// a computer that sleeps stops sending
let wake = null;
const holdScreen = async () => {
  const on = jobs.some(j => j.s.running);
  try {
    if (on && !wake && !document.hidden) wake = await navigator.wakeLock?.request('screen');
    if (!on && wake) { await wake.release(); wake = null; }
  } catch { wake = null; }
};
document.addEventListener('visibilitychange', () => { wake = null; holdScreen(); jobs.forEach(j => j.s.hurry()); });
setInterval(() => { if (jobs.length || wake) holdScreen(); }, 5000);

// ---- dropping files onto a folder ----

// Files of the list can be dragged too: to another folder, which moves them, to another
// device, which copies them, or out of the window.
const DRAG = 'application/x-netspline';
let dragged = null; // { dev, may(target), drop(target) }
export function drag(ev, what, url) {
  dragged = what;
  ev.dataTransfer.setData(DRAG, '1');
  ev.dataTransfer.effectAllowed = 'copyMove';
  if (url) { ev.dataTransfer.setData('DownloadURL', url); ev.dataTransfer.setData('text/uri-list', url.slice(url.indexOf('http'))); }
}

export function guardDrops() {
  let on = null, hint = null;
  const mine = e => [...(e.dataTransfer?.types || [])].includes(DRAG);
  const isFiles = e => mine(e) || [...(e.dataTransfer?.types || [])].includes('Files');
  const clear = () => { on?.classList.remove('drop-on'); on = null; hint?.remove(); hint = null; };
  const target = e => { const t = e.target.closest?.('[data-drop]'); const dev = t?.closest('[data-dev]')?.dataset.dev; return t && dev && !$('dialog[open]') && reachable(device(dev)) ? { t, dev, dir: t.dataset.drop } : null; };
  addEventListener('dragover', e => {
    if (!isFiles(e)) return;
    e.preventDefault(); // a missed drop would otherwise open the file over the app
    const x = target(e);
    if (mine(e) && x && !dragged.may(x)) { e.dataTransfer.dropEffect = 'none'; clear(); return; }
    e.dataTransfer.dropEffect = !x ? 'none' : mine(e) && x.dev === dragged.dev ? 'move' : 'copy';
    if (x?.t === on) return;
    clear();
    if (!x) return;
    on = x.t;
    on.classList.add('drop-on');
    hint = h('div', { class: 'toast hint' }, icon('upload'), h('span', {}, `${!mine(e) ? 'Upload' : x.dev === dragged.dev ? 'Move' : 'Copy'} to ${base(x.dir)} on ${nameOf(x.dev)}`));
    ($('#status') || document.body).prepend(hint);
  });
  addEventListener('dragleave', e => { if (!e.relatedTarget) clear(); });
  addEventListener('drop', e => {
    if (!isFiles(e)) return;
    e.preventDefault();
    const x = target(e);
    clear();
    if (!x) return;
    if (mine(e)) { if (dragged.may(x)) dragged.drop(x); return; }
    readDrop(e.dataTransfer).then(l => sendList(x.dev, x.dir, l), () => toast('The dropped files couldn\u2019t be read.'));
  });
}
