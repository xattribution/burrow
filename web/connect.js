'use strict';
// The person's other devices, when this server is also their Connect server (hosting() in
// app.js). Nothing here runs otherwise. web/test/_API.md lists the calls it makes.

const KIND = {
  windows: ['Windows PC', 'desk'], mac: ['Mac', 'laptop'], linux: ['Linux computer', 'desk'], nas: ['NAS', 'nas'],
  android: ['Android phone', 'phone'], ios: ['iPhone', 'phone'], web: ['Browser', 'desk'],
};
const kindWord = k => (Object.hasOwn(KIND, k) ? KIND[k][0] : 'device');
const aKind = k => (/^[aeiou]/i.test(kindWord(k)) ? 'An ' : 'A ') + kindWord(k);
const kindOf = k => (Object.hasOwn(KIND, k) ? KIND[k][1] : 'desk');
const count = (n, one) => `${n.toLocaleString('en-US')} ${one}${n === 1 ? '' : 's'}`;

const fresh = () => ({ copies: new Map(), state: null, error: '', folders: new Map(), seen: '', drawn: false, reading: null, again: false, stop: new AbortController() });
let C = fresh(); // a new one for each sign-in, so a late answer never reaches the next person
const devices = () => C.state?.devices || [];
const deviceOf = id => devices().find(d => d.id === id);
const others = () => devices().filter(d => !d.this).sort((a, b) => isOn(b) - isOn(a) || a.name.localeCompare(b.name));
const withFiles = d => !['android', 'ios', 'web'].includes(d.kind); // phones open files but serve none
const isOn = d => !!d && (d.this || (d.online && d.link !== 'offline'));
const nasName = () => devices().find(d => d.this)?.name || 'this NAS';
const nameOf = id => (id ? deviceOf(id)?.name || (C.state ? 'a removed device' : 'another device') : nasName());

const HOW = {
  home: ['On your network', 'Files go straight across your own network.'],
  direct: ['Over the internet', 'Files go straight between the device and this NAS.'],
  relay: ['Over the internet', 'The device holds a connection to this NAS, and files go through it.'],
  ready: ['On', 'The connection is made when you open something on it.'],
};
function linkText(d) {
  if (d.this) return 'This server';
  if (isOn(d)) return (HOW[d.link] || HOW.ready)[0];
  if (d.online) return 'On, but out of reach';
  return d.last_seen ? `Off, last seen ${fmtWhen(d.last_seen)}` : 'Off';
}
const linkState = d => h('span', { class: 'onoff ' + (isOn(d) ? 'on' : 'off') }, linkText(d));

// ---------- the name, and signing in for a device ----------
function dressUp() {
  document.title = appName();
  document.documentElement.dataset.connect = '';
  $('link[rel=icon]').href = appIcon();
}

// nextStep is the page a device's or an AI's sign-in goes on to. Only the Connect server's
// own three pages are taken, so a link can't send anyone elsewhere. again=1: another person
// signs in.
function nextStep() {
  const q = new URLSearchParams(location.search), next = q.get('next') || '';
  if (!/^\/((signin|device)(\?|$)|\?connect=[a-z0-9]{24}$)/.test(next)) return null;
  const [path, query = ''] = next.split(/\?(.*)/s);
  const parts = query.split('&').filter(Boolean), rest = parts.filter(x => x !== 'again=1');
  return { url: path + (rest.length ? '?' + rest.join('&') : ''), again: q.get('again') === '1' || rest.length < parts.length };
}
// goNext leaves for that page, but not twice in a row: it sends back whoever it doesn't know.
function goNext(next) {
  let last = null;
  try { last = JSON.parse(sessionStorage.getItem('burrow.next')); } catch { /* storage can be off */ }
  if (last?.url === next.url && Date.now() - last.at < 10000) return false;
  try { sessionStorage.setItem('burrow.next', JSON.stringify({ url: next.url, at: Date.now() })); } catch { /* the same */ }
  location.replace(next.url);
  return true;
}
const hostOf = url => { try { return new URL(url).host; } catch { return url; } };
function signInWhere(next) {
  return h('p', { class: 'where-to' }, h('b', {}, hostOf(ME.connect.url)), next ? h('span', { class: 'muted' }, next.url.startsWith('/?') ? 'Sign in to connect an AI' : 'Sign in to add your device') : null);
}

// ---------- state, kept current by the event stream ----------
let stream = null, poll = null;
async function startConnect() {
  stopConnect();
  const c = C = fresh(), first = readConnect();
  const listen = () => {
    stream = new EventSource('/api/app/events');
    stream.addEventListener('state', () => { readConnect(); readCopies(); });
  };
  listen();
  // a stream can end quietly (sleep, a restart), so the state is also read now and then
  poll = setInterval(() => {
    if (stream.readyState === EventSource.CLOSED) listen();
    if (!document.hidden) readConnect();
  }, 20000);
  first.then(readCopies);
  await Promise.race([first, new Promise(r => setTimeout(r, 1500))]); // the NAS's files don't wait longer than this
  c.drawn = true;
}
function stopConnect() {
  stream?.close();
  clearInterval(poll);
  stream = null;
  C.stop.abort();
  clearTimeout(C.copyTimer);
  $('#tray')?.remove();
  $('dialog[open]')?.close(); // or it lies over the sign-in form
}
function readConnect() {
  const c = C;
  if (c.reading) { c.again = true; return c.reading; }
  c.reading = (async () => {
    let out = false;
    do {
      c.again = false;
      try { c.state = await api('/api/app/state', { quiet: true, signal: AbortSignal.any([c.stop.signal, AbortSignal.timeout(30000)]) }); c.error = ''; } catch (e) {
        c.error = e.name === 'TimeoutError' ? 'The server didn’t answer.' : e.message;
        out = e.status === 401 && !!c.state;
      }
    } while (c.again);
    c.reading = null;
    if (c !== C) return;
    if (out) { boot(); return; } // signed out elsewhere
    for (const d of others()) if (withFiles(d) && isOn(d)) readFolders(d);
    connectChanged();
  })();
  return c.reading;
}
async function readFolders(d) {
  const old = C.folders.get(d.id), c = C;
  if (old?.busy || (old && old.n === d.folders && !old.error && Date.now() - old.at < 60000)) return;
  const f = { ...old, busy: true, n: d.folders, at: Date.now() };
  c.folders.set(d.id, f);
  try {
    f.list = (await api(at(d.id, '/api/ls?path='))).entries;
    f.list.forEach(e => { e.dev = d.id; });
    f.error = '';
  } catch (e) { f.error = e.message; }
  f.busy = false;
  if (c === C) connectChanged();
}
const foldersOf = d => C.folders.get(d.id)?.list || [];

// connectChanged redraws what shows devices, and only when something on it is different.
function connectChanged() {
  const seen = JSON.stringify([devices().map(d => [d.id, d.name, isOn(d), d.link, d.folders, isOn(d) || d.last_seen, foldersOf(d).map(e => e.name), C.folders.get(d.id)?.error]), C.state?.joins, C.state?.alerts, C.error]);
  if (seen === C.seen || !$('#notice')) return;
  const before = C.on;
  C.seen = seen;
  C.on = new Map(devices().map(d => [d.id, isOn(d)]));
  drawNotice();
  if (!C.drawn) return; // the page itself is drawn right after
  dispatchEvent(new Event('connect-state'));
  const s = getState();
  const changed = id => before?.get(id) !== C.on.get(id), cameOrWent = s.dev && changed(s.dev);
  if (s.sel && selDev(s) && changed(selDev(s))) panelFor = ''; // its panel is read again
  const redo = panelFor === '' && s.sel || s.view === 'search' && devices().some(d => changed(d.id));
  if (s.view === 'devices' || (s.view === 'browse' && !s.path && !s.dev) || (cameOrWent && ['browse', 'trash'].includes(s.view)) || redo) route(); else loadNav();
}

function drawNotice() {
  const el = $('#notice'), key = JSON.stringify(C.state?.joins || []);
  if (el.dataset.joins === key) return; // keeps the focus, and isn't read out again
  el.dataset.joins = key;
  put(el, (C.state?.joins || []).map(j => h('div', { class: 'notice', role: 'status' }, icon(kindOf(j.kind)),
    h('span', {}, h('b', {}, `${aKind(j.kind)} wants to join your account.`), ' ', h('span', { class: 'muted' }, `Asked ${fmtWhen(j.created)}`)),
    h('button', { class: 'btn primary', type: 'button', onclick: () => reviewJoin(j) }, 'Review'))));
}

// ---------- side bar, path bar, file panel ----------
function deviceNav(link, s) {
  const waiting = (C.state?.joins || []).length;
  const list = others().filter(withFiles);
  return [
    h('h3', {}, 'Devices'),
    link([h('span', { class: 'hide-s' }, 'All devices'), h('span', { class: 'mobile-only' }, 'Devices')], 'devices', { view: 'devices' }, s.view === 'devices', waiting ? h('span', { class: 'count num', title: `${waiting} waiting to join` }, waiting) : null),
    list.map(d => {
      const a = link(d.name, kindOf(d.kind), { view: 'browse', dev: d.id }, s.view === 'browse' && s.dev === d.id && !s.path,
        h('span', { class: 'onoff ' + (isOn(d) ? 'on' : 'off'), title: linkText(d) }, h('span', { class: 'sr' }, isOn(d) ? 'On' : 'Off')));
      const all = isOn(d) ? foldersOf(d) : [], here = f => s.view === 'browse' && s.dev === d.id && (s.path === f.path || s.path.startsWith(f.path + '/'));
      // with many devices their folders would push Links and Settings out of sight
      const held = unfolded === d.id; // something is dragged over it
      const open = all.length > 0 && (held ? 'open' : localGet('fold.' + d.id) || (list.length > 2 && s.dev !== d.id ? 'shut' : 'open')) === 'open';
      const shown = !open ? [] : all.length > 7 && !held ? all.filter((f, i) => i < 6 || here(f)) : all;
      const fold = all.length ? h('button', { type: 'button', class: 'iconbtn fold', 'aria-expanded': String(open), 'aria-label': `Folders on ${d.name}`, onclick: () => { localSet('fold.' + d.id, open ? 'shut' : 'open'); loadNav(); } }, icon('chevron')) : null;
      return h('div', { class: 'lib dev' + (isOn(d) ? '' : ' away'), 'data-unfold': d.id }, h('div', { class: 'devrow' }, a, fold),
        shown.map(f => takesDrops(link(f.name, 'folder', { view: 'browse', dev: d.id, path: f.path }, here(f)), f.path, d.id)),
        open && shown.length < all.length ? link(`${all.length - shown.length} more`, 'plus', { view: 'browse', dev: d.id }, false) : null);
    })];
}
// moreNav is the button for a phone, where the bar holds All files, Devices, Links and this.
// Its menu lies outside the bar, which is drawn again whenever something changes.
function moreNav(links) {
  const list = links.filter(Boolean), menu = $('#more-menu'), on = list.find(a => a.getAttribute('aria-current'));
  for (const a of list) a.classList.add('hide-s');
  const fill = () => put(menu, list.map(a => { const c = a.cloneNode(true); c.classList.remove('hide-s'); c.addEventListener('click', e => { e.preventDefault(); show(false); a.click(); }); return c; }));
  const show = open => { if (open) fill(); else put(menu); menu.hidden = !open; b.setAttribute('aria-expanded', String(open)); };
  const b = h('button', { type: 'button', class: 'more mobile-only', 'aria-expanded': String(!menu.hidden), 'aria-controls': 'more-menu', 'aria-label': on ? `More, now ${on.textContent}` : 'More', 'data-current': on ? '' : null,
    onclick: () => show(menu.hidden) }, icon('more'), 'More');
  if (!menu.hidden) fill();
  return b;
}
const closeMore = back => {
  const menu = $('#more-menu');
  if (!menu || menu.hidden) return;
  menu.hidden = true;
  put(menu);
  $('.more')?.setAttribute('aria-expanded', 'false');
  if (back) $('.more')?.focus();
};
addEventListener('click', e => { if (!e.target.closest('.more, .more-menu')) closeMore(); });
addEventListener('keydown', e => { if (e.key === 'Escape' && $('#more-menu')?.hidden === false) { e.stopImmediatePropagation(); closeMore(true); } }, true);

function deviceCrumb(s) {
  const inner = [icon(kindOf(deviceOf(s.dev)?.kind)), h('span', { class: 'crumb-dev', title: nameOf(s.dev) }, nameOf(s.dev))];
  return s.path ? h('a', { href: browseHref('', s.dev), onclick: e => { e.preventDefault(); nav({ path: '', sel: '' }); } }, inner) : h('b', { 'aria-current': 'page' }, inner);
}
const onDevice = dev => [h('dt', {}, 'On'), h('dd', {}, nameOf(dev))];

// ---------- copying to another device ----------
// The server does it, so the page can be closed. Every open page shows the same copies.
const copyControl = e => h('div', { class: 'row' }, h('button', { class: 'btn', type: 'button', onclick: () => pickPlace(e) }, icon('folder'), 'Copy to…'));

async function copyInto(from, to, more) {
  try { await api('/api/app/copy', { method: 'POST', body: { from, to, more } }); } catch (x) {
    const li = h('li', { class: 'copy' }, h('b', { class: 'label' }, from.path.split('/').pop()), h('p', { class: 'err' }, x.message),
      x.folder && h('button', { class: 'btn', type: 'button', onclick: () => { li.remove(); copyInto(from, to, true); } }, 'Copy what\u2019s missing'));
    uploadTray().append(li);
    return;
  }
  readCopies();
}

// Dragging something over a device in the side bar for a moment shows its folders.
let unfolded = '', over = '', overSince = null;
document.addEventListener('dragover', ev => {
  const id = ev.target.closest?.('[data-unfold]')?.dataset.unfold || '';
  if (id === over) return;
  over = id;
  clearTimeout(overSince);
  if (id && id !== unfolded) overSince = setTimeout(() => { unfolded = id; loadNav(); }, 500);
});
for (const end of ['drop', 'dragend']) document.addEventListener(end, () => { clearTimeout(overSince); over = ''; if (unfolded) { unfolded = ''; loadNav(); } });

const isOver = j => ['done', 'failed', 'canceled'].includes(j.state);
async function readCopies() {
  const c = C;
  if (!c.state) return; // the devices' names come with it
  clearTimeout(c.copyTimer);
  const turn = c.copyTurn = (c.copyTurn || 0) + 1; // only the newest answer counts
  let list = null;
  try { list = await api('/api/app/copy', { quiet: true, signal: c.stop.signal }); } catch { /* asked again below */ }
  if (c !== C || turn !== c.copyTurn) return;
  for (const j of (list || []).reverse()) drawCopy(j);
  if (list) for (const [id, r] of c.copies) if (!isOver(r.j) && !list.some(j => j.id === id)) drawCopy({ ...r.j, state: 'failed', error: 'The NAS was restarted, which ended this copy.' });
  if ([...c.copies.values()].some(r => !isOver(r.j))) c.copyTimer = setTimeout(readCopies, list ? 800 : 4000);
}
function trayClosed() {
  for (const [id, r] of C.copies) {
    if (isOver(r.j)) { C.copies.delete(id); api('/api/app/copy/' + encodeURIComponent(id), { method: 'DELETE', quiet: true }).catch(() => {}); } else r.hidden = true; // comes back when it ends
  }
}
function drawCopy(j) {
  let r = C.copies.get(j.id);
  if (!r) {
    r = { j: {}, el: h('li', { class: 'copy' }), marks: [] };
    const place = (dev, path) => [nameOf(dev || ''), ...path.split('/')].join(' / ');
    r.bar = h('progress', { max: 1, value: 0, 'aria-label': 'Copied so far' });
    r.text = h('p', {});
    r.stop = h('button', { class: 'btn', type: 'button', 'aria-label': `Cancel copying ${j.from.split('/').pop()}`, onclick: async () => {
      r.stop.disabled = true;
      try { await api('/api/app/copy/' + encodeURIComponent(j.id), { method: 'DELETE' }); } catch { r.stop.disabled = false; }
      readCopies();
    } }, 'Cancel');
    r.el.append(h('b', { class: 'label' }, j.to.split('/').pop()), r.stop, h('p', { class: 'muted' }, `From ${place(j.from_device, parentOf(j.from))} to ${place(j.to_device, parentOf(j.to))}`), r.bar, r.text);
    C.copies.set(j.id, r);
  }
  const was = r.j, over = isOver(j);
  r.j = j;
  if (r.hidden && !over) return;
  r.hidden = false;
  if (!r.el.isConnected) uploadTray().append(r.el);
  if (was.state && isOver(was)) return;
  r.bar.max = j.total || 1; r.bar.value = j.state === 'done' ? r.bar.max : j.done;
  r.bar.hidden = r.stop.hidden = over;
  const text = copyText(j, r);
  r.text.setAttribute('aria-live', j.state === 'copying' ? 'off' : 'polite'); // or every step is read out
  r.text.className = j.state === 'failed' ? 'err' : j.state === 'waiting' ? '' : 'muted';
  if (r.text.textContent !== text) r.text.textContent = text;
  if (!over) return;
  if (j.problems?.length) {
    const more = j.skipped - j.problems.length;
    r.el.append(h('details', {}, h('summary', {}, 'What was left out'), h('ul', {}, j.problems.map(p => h('li', {}, h('b', {}, p.path || j.from.split('/').pop()), ' ', p.error)), more > 0 ? h('li', { class: 'muted' }, `and ${count(more, 'more file')}`) : null)));
  }
  if (!was.state) return; // it ended before this page was opened
  searchAgain();
  const s = getState();
  if (s.view === 'browse' && s.dev === (j.to_device || '') && s.path === parentOf(j.to)) route();
}
function copyText(j, r) {
  const stays = j.files_done ? ` ${count(j.files_done, 'file')} already copied ${j.files_done === 1 ? 'stays' : 'stay'} there.` : '';
  switch (j.state) {
    case 'queued': return 'Waits for other copies to finish';
    case 'counting': return 'Counting files';
    case 'waiting': return `${nameOf(j.away)} is away. This goes on when it’s back.`;
    case 'done': return `Copied ${count(j.files_done, 'file')}, ${fmtSize(j.done)}${j.skipped ? `. ${count(j.skipped, 'file')} left out` : ''}`;
    case 'canceled': return 'Canceled.' + stays;
    case 'failed': return j.error + stays;
  }
  if (j.total && j.done === j.total) return 'Finishing';
  return `${fmtSize(j.done)} of ${fmtSize(j.total)}${j.files > 1 ? `, ${j.files_done.toLocaleString('en-US')} of ${count(j.files, 'file')}` : ''}${timeLeft(j, r)}`;
}
// timeLeft goes by the last 15 seconds.
function timeLeft(j, r) {
  const t = Date.now();
  r.marks = r.marks.filter(m => t - m[0] < 15000 && m[1] <= j.done);
  r.marks.push([t, j.done]);
  const [t0, d0] = r.marks[0];
  if (t - t0 < 4000 || j.done <= d0) return '';
  const s = (j.total - j.done) / ((j.done - d0) / (t - t0)) / 1000;
  return s < 60 ? ', less than a minute left' : s < 5400 ? `, ${count(Math.round(s / 60), 'minute')} left` : `, ${count(Math.round(s / 3600), 'hour')} left`;
}

// pickPlace asks for the folder e is copied into, on any device.
function pickPlace(e) {
  const from = { device: e.dev || '', path: e.path };
  dialog(`Copy ${e.name}`, close => {
    let at0 = null, seq = 0; // the place shown: { dev, path }, null for the list of devices
    const where = h('div', { class: 'pick-at' }), list = h('div', { class: 'pick' }), note = h('p', { class: 'muted', role: 'status' }), err = h('p', { class: 'err', role: 'alert' });
    const name = h('input', { name: 'as', autocomplete: 'off', spellcheck: 'false' }), as = h('label', { class: 'field', hidden: true }, h('span', {}, 'Something with that name is already there. Copy it as'), name);
    const go = h('button', { class: 'btn primary', type: 'submit', disabled: true }, 'Copy here');
    const make = h('button', { class: 'btn', type: 'button', onclick: newFolder }, icon('plus'), 'New folder');
    // a folder of that name is there already, maybe from a copy that didn't end
    const fill = h('button', { class: 'btn', type: 'button', hidden: true, onclick: () => send(e.name, true) }, 'Copy what\u2019s missing');
    const line = (ic, text, extra, onclick) => h('button', { type: 'button', onclick, disabled: !onclick }, icon(ic, ic === 'folder' ? 'k-folder' : ''), h('span', { class: 'label' }, text), extra);
    const top = () => {
      at0 = null; seq++;
      put(where, h('b', {}, 'Choose a device'));
      put(note); put(err);
      go.disabled = as.hidden = make.hidden = fill.hidden = true;
      const all = [devices().find(d => d.this) || { name: nasName(), kind: 'nas', this: true }, ...others().filter(withFiles)];
      put(list, all.map(d => line(kindOf(d.kind), d.name, isOn(d) ? null : h('span', { class: 'muted' }, 'Off'), isOn(d) ? () => open(d.this ? '' : d.id, '') : null)));
    };
    const free = (n, taken) => { // "Notes (2).txt"
      const dot = e.dir ? -1 : n.lastIndexOf('.'), [a, b] = dot > 0 ? [n.slice(0, dot), n.slice(dot)] : [n, ''];
      for (let i = 2; ; i++) if (!taken.has(`${a} (${i})${b}`.toLowerCase())) return `${a} (${i})${b}`;
    };
    async function open(dev, path) {
      const mine = ++seq;
      at0 = { dev, path };
      go.disabled = as.hidden = make.hidden = fill.hidden = true;
      put(err); put(note, 'Opening…');
      const up = h('button', { class: 'iconbtn', type: 'button', 'aria-label': 'Back', onclick: () => (path ? open(dev, parentOf(path)) : top()) }, icon('chevron', 'back'));
      put(where, up, h('b', {}, [nameOf(dev), ...path.split('/').filter(Boolean)].join(' / ')));
      up.focus();
      let d;
      try { d = await api(at(dev, '/api/ls?path=' + encodeURIComponent(path))); } catch (x) {
        if (mine === seq) { put(list); put(note); put(err, x.message); }
        return;
      }
      if (mine !== seq) return;
      const inside = dev === from.device && (path === from.path || path.startsWith(from.path + '/')), dirs = d.entries.filter(x => x.dir);
      const taken = new Set(d.entries.map(x => x.name.toLowerCase()));
      put(list, dirs.map(x => line('folder', x.name, null, () => open(dev, x.path))));
      go.disabled = !path || !d.can_write || inside;
      make.hidden = !path || !d.can_write;
      as.hidden = go.disabled || !taken.has(e.name.toLowerCase());
      fill.hidden = as.hidden || !e.dir || !dirs.some(x => x.name === e.name);
      name.value = as.hidden ? e.name : free(e.name, taken);
      put(note, inside ? 'This is inside the folder you’re copying.' : path && !d.can_write ? 'You can’t change this folder.' : dirs.length ? null : path ? 'No folders in here.' : 'No folders are shared here.');
    }
    function newFolder() {
      const n = h('input', { 'aria-label': 'New folder name', placeholder: 'Folder name', autocomplete: 'off' });
      const { dev, path } = at0;
      const save = async () => {
        if (!n.value.trim()) return;
        try { open(dev, (await api(at(dev, '/api/fs/mkdir'), { method: 'POST', body: { path: path + '/' + n.value.trim() } })).path); } catch (x) { put(err, x.message); }
      };
      n.addEventListener('keydown', k => { if (k.key === 'Enter') { k.preventDefault(); save(); } });
      put(note, h('span', { class: 'row' }, n, h('button', { class: 'btn', type: 'button', onclick: save }, 'Create')));
      make.hidden = true;
      n.focus();
    }
    const f = h('form', { class: 'dstack' }, where, list, note, as, err, h('div', { class: 'row' }, go, fill, make, h('button', { class: 'btn', type: 'button', onclick: close }, 'Cancel')));
    f.addEventListener('submit', ev => { ev.preventDefault(); if (!go.disabled) send(name.value.trim()); });
    async function send(n, more) {
      if (!at0) return;
      go.disabled = fill.disabled = true; put(err);
      try {
        await api('/api/app/copy', { method: 'POST', body: { from, to: { device: at0.dev, path: at0.path + '/' + n }, more } });
        close();
        readCopies();
      } catch (x) { put(err, x.message); go.disabled = fill.disabled = false; if (x.status === 409) as.hidden = false; }
    }
    top();
    return f;
  });
}

function deviceAway(s, e) {
  put($('#sub'), s.view === 'browse' ? crumbBar(s) : [h('b', {}, 'Recently deleted'), trashDevice(s)]);
  CURRENT = [];
  closePanel(false);
  const d = deviceOf(s.dev);
  if (!C.state) { put($('#content'), noState()); return; }
  const off = d && !isOn(d);
  put($('#content'), h('div', { class: 'empty' },
    h('b', {}, !d ? 'That device isn’t on your account.' : off ? `${d.name} is ${d.online ? 'out of reach' : 'off'}.` : `Couldn’t open this on ${d.name}.`),
    off ? [h('p', {}, d.last_seen ? `Last seen ${fmtWhen(d.last_seen)}. ` : '', 'Its files show up here as soon as it’s on.')] : d ? h('p', {}, e.message) : null,
    h('button', { class: 'btn', type: 'button', onclick: () => (d ? route() : nav({ dev: '', path: '', sel: '' })) }, d ? 'Try again' : 'Show all files')));
}

const noState = () => h('div', { class: 'empty' }, h('b', {}, 'Your devices can’t be shown right now.'), h('p', {}, C.error || 'Still waiting for an answer.'),
  h('button', { class: 'btn', type: 'button', onclick: () => readConnect().then(route) }, 'Try again'));

// A device can take seconds to answer. Until then the page says what is being opened, so
// that nothing is done to the file or folder shown before.
function showWaiting(s, seq) {
  if (seq !== routeSeq) return;
  if (['browse', 'trash'].includes(s.view) && SHOWN !== placeOf(s)) {
    if (s.view === 'browse') put($('#sub'), crumbBar(s));
    CURRENT = [];
    SHOWN = '';
    closePanel(false);
    put($('#content'), h('div', { class: 'empty', role: 'status' }, `Waiting for ${nameOf(s.dev)}…`));
  } else if (s.sel && panelFor !== selDev(s) + ':' + s.sel) { panelFor = ''; panelWaiting(s.sel); }
}
const panelWaiting = path => panelShell(path.split('/').pop(), h('p', { class: 'muted', role: 'status' }, 'Opening…'));

// downloadFrom asks first: a link to a device that is off would leave the page for an error.
async function downloadFrom(ev, e) {
  if (ev.ctrlKey || ev.metaKey || ev.shiftKey) return;
  ev.preventDefault();
  const a = ev.currentTarget;
  a.parentNode.nextElementSibling?.matches('.err') && a.parentNode.nextElementSibling.remove();
  try { await api(at(e.dev, '/api/info?path=' + encodeURIComponent(e.path))); location.assign(a.href); } catch (x) { a.parentNode.after(h('p', { class: 'err', role: 'alert' }, x.message)); }
}

// ---------- every device's folders: the first page ----------
function deviceHead(d, extra) {
  const name = d.this ? h('span', { class: 'dev-name' }, d.name) : h('a', { href: browseHref('', d.id), onclick: e => { e.preventDefault(); nav({ view: 'browse', dev: d.id, path: '', q: '', sel: '' }); } }, d.name);
  return h('h2', { class: 'dev-head', id: 'on-' + (d.this ? '' : d.id) }, icon(kindOf(d.kind)), name, extra || linkState(d));
}
async function viewEverything(s, seq) {
  const own = await api('/api/ls?path=');
  if (seq !== routeSeq) return;
  const me = devices().find(d => d.this) || { name: 'NAS', kind: 'nas', this: true };
  put($('#sub'), crumbBar(s), h('span', { class: 'grow' }), addButton());
  const there = others().filter(withFiles);
  CURRENT = [...own.entries, ...there.flatMap(d => (isOn(d) ? foldersOf(d) : []))];
  const tiles = list => { const t = fileTable(list, { search: false }); t.classList.add('tiles'); return t; };
  const none = (text, ...more) => h('p', { class: 'dev-none' }, text, ...more);
  put($('#content'), h('div', { class: 'everything' },
    h('section', {}, deviceHead(me), own.entries.length ? tiles(own.entries)
      : none(ME.admin ? 'No libraries are enabled. Pick folders in Settings.' : 'No folders are shared with you yet. Ask an admin for access.')),
    there.map(d => {
      const f = C.folders.get(d.id);
      return h('section', { class: isOn(d) ? '' : 'away' }, deviceHead(d),
        !isOn(d) ? none('Its folders show up here when it’s on.')
          : f?.list?.length ? tiles(f.list)
            : f?.list ? none('No folders are shared on it. Choose them in the app there.')
              : f?.error ? none(`${d.name} didn’t answer. `, h('a', { href: '#', onclick: e => { e.preventDefault(); readFolders(d); } }, 'Try again')) : none('Reading its folders…'));
    }),
    !there.length && C.state ? h('section', {}, h('h2', { class: 'dev-head' }, icon('devices'), 'Your computers and phones'),
      none('Files on your computers show up here once they’re added.'), h('div', { class: 'row dev-pad' }, addButton('primary'))) : null));
}
const addButton = (cls = '') => h('button', { class: 'btn ' + cls, type: 'button', onclick: () => nav({ view: 'devices', tab: 'add', dev: '', sel: '' }) }, icon('plus'), 'Add device');

// ---------- search on the other devices ----------
// Each device that is on is asked at the same time and drawn when it answers. Results are
// kept for a minute: choosing a row draws the page again.
let asking = null;
function searchAgain() { if (asking) for (const f of asking.found.values()) f.at = 0; } // after a change on a device
function searchDevices(s, seq, terms, own, all) {
  const nas = [...CURRENT];
  const key = JSON.stringify([s.q, s.kind, s.sort]);
  const there = s.within ? [] /* a library of this server */ : others().filter(withFiles);
  if (asking?.key !== key) { asking?.stop.abort(); asking = { key, stop: new AbortController(), found: new Map() }; }
  const mine = asking;
  for (const d of there) if (!isOn(d)) mine.found.delete(d.id); // what it had can't be opened now
  const boxes = there.map(d => ({ d, el: h('section', {}) }));
  const jump = h('nav', { class: 'jump', 'aria-label': 'Results on each device' });
  const total = f => (f.list ? f.total.toLocaleString('en-US') : f.error ? '–' : '…');
  const draw = () => {
    if (seq !== routeSeq) return;
    CURRENT = [...nas, ...boxes.flatMap(({ d }) => mine.found.get(d.id)?.list || [])];
    for (const { d, el } of boxes) {
      const f = mine.found.get(d.id);
      put(el, deviceHead(d, f?.list ? h('span', { class: 'num muted' }, count(f.total, 'result') + (f.total > f.list.length ? `, first ${f.list.length} shown` : '')) : isOn(d) ? h('span') : null),
        !f ? h('p', { class: 'dev-none' }, `${d.name} is ${d.online ? 'out of reach' : 'off'}, so it wasn’t searched.`)
          : f.list ? fileTable(f.list, { search: true, terms }) || h('p', { class: 'dev-none' }, 'Nothing matches here.')
            : f.error ? h('p', { class: 'dev-none err' }, `${d.name} couldn’t be searched: ${f.error}`)
              : h('p', { class: 'dev-none' }, 'Searching…'));
    }
    put(jump, [[nasName(), '', all.toLocaleString('en-US')], ...boxes.filter(({ d }) => mine.found.has(d.id)).map(({ d }) => [d.name, d.id, total(mine.found.get(d.id))])]
      .map(([name, id, n]) => h('button', { type: 'button', class: 'btn', onclick: () => document.getElementById('on-' + id)?.scrollIntoView({ block: 'start' }) }, h('span', { class: 'dev-name' }, name), h('span', { class: 'num muted' }, n))));
  };
  const me = devices().find(d => d.this) || { name: 'NAS', kind: 'nas', this: true };
  put($('#content'), h('div', { class: 'everything found' }, there.some(isOn) ? jump : null,
    h('section', {}, deviceHead(me, h('span')), own || h('p', { class: 'dev-none' }, `Nothing matches “${s.q}”${s.kind || s.within ? ' with these filters' : ''}. Every word has to appear somewhere in the path.`)),
    boxes.map(b => b.el)));
  for (const d of there.filter(isOn)) {
    const old = mine.found.get(d.id);
    if (old && (old.busy && old.at || !old.error && Date.now() - old.at < 60000)) continue;
    const f = { ...old, busy: true, at: Date.now() }; // what was found stays until the new answer
    mine.found.set(d.id, f);
    api(at(d.id, '/api/search?' + new URLSearchParams({ q: s.q, kind: s.kind, sort: s.sort, limit: 100 })), { signal: mine.stop.signal }).then(r => {
      r.entries.forEach(e => { e.dev = d.id; });
      Object.assign(f, { busy: false, error: '', list: r.entries, total: r.total });
    }, e => Object.assign(f, { busy: false, error: e.message, list: null })).then(() => mine === asking && mine.found.get(d.id) === f && f.redraw());
  }
  for (const f of mine.found.values()) f.redraw = draw; // an answer draws the newest page, not the one that asked
  draw();
}

function trashDevice(s) {
  const list = others().filter(withFiles);
  if (!list.length) return null;
  return h('select', { 'aria-label': 'Device', onchange: e => nav({ dev: e.target.value, tab: '', sel: '' }) },
    h('option', { value: '' }, nasName()), list.map(d => h('option', { value: d.id, selected: s.dev === d.id }, d.name)));
}

// ---------- Devices ----------
async function viewDevices(s, seq) {
  const st = await settings();
  if (seq !== routeSeq) return;
  CURRENT = [];
  put($('#sub'), h('b', {}, 'Devices'), h('span', { class: 'grow' }), addButton('primary'));
  const list = [...devices().filter(d => d.this), ...others()];
  const alert = (C.state?.alerts || []).find(a => a.about === 'list');
  const line = (text, action, go) => h('p', { class: 'advice' }, h('span', {}, text), h('button', { class: 'btn', type: 'button', onclick: go }, action));
  const cell = d => {
    const f = foldersOf(d), pc = !d.this && withFiles(d);
    if (!pc) return d.this ? count(d.folders, 'folder') : 'Shares no files';
    if (!isOn(d) || !f.length) return d.folders ? count(d.folders, 'folder') : 'None';
    return f.slice(0, 3).map((e, i) => [i ? ', ' : '', h('a', { href: browseHref(e.path, d.id), onclick: ev => { ev.preventDefault(); ev.stopPropagation(); nav({ view: 'browse', dev: d.id, path: e.path, sel: '' }); } }, e.name)]).concat(f.length > 3 ? ` and ${f.length - 3} more` : []);
  };
  put($('#content'),
    !C.state ? noState() : null,
    alert ? h('p', { class: 'advice err' }, alert.text) : null,
    st.two_factor ? null : line('Anyone with your password could add a device from anywhere. Turn on two-factor sign-in.', 'Set it up', () => toSetting('two-factor')),
    ME.admin && ME.connect.home === '' ? line('Computers at home don’t know this NAS’s address on your network, so their files take the way through your proxy.', 'Set home address', () => toSetting('home-address')) : null,
    list.length ? h('table', { class: 'files devs' },
      h('thead', {}, h('tr', {}, h('th', {}, 'Device'), h('th', { class: 'hide-s' }, 'Connection'), h('th', { class: 'hide-s' }, 'Folders'))),
      h('tbody', {}, list.map(d => h('tr', { 'aria-selected': s.dev === d.id ? 'true' : 'false', onclick: ev => { if (!ev.target.closest('a')) nav({ dev: d.id, tab: '' }, true); } },
        h('td', { class: 'name' }, h('span', {}, icon(kindOf(d.kind)), h('a', { class: 'label', href: '?view=devices&dev=' + encodeURIComponent(d.id), onclick: ev => { ev.preventDefault(); nav({ dev: d.id, tab: '' }, true); } }, d.name)),
          h('span', { class: 'where' }, d.this ? hostOf(ME.connect.url) : kindWord(d.kind)), h('span', { class: 'where phone-line' }, linkState(d))),
        h('td', { class: 'hide-s' }, linkState(d)),
        h('td', { class: 'hide-s muted' }, cell(d)))))) : null,
    C.state && list.length < 2 ? h('div', { class: 'empty' }, h('b', {}, 'Only this NAS so far.'), h('p', {}, 'Add a computer to open its files here, and the NAS’s files on it.')) : null);
}
// toSetting opens Settings at one section.
function toSetting(id) {
  nav({ view: 'settings', dev: '', tab: '', sel: '' });
  const until = Date.now() + 4000;
  const look = () => { const el = document.getElementById(id); if (el) el.scrollIntoView({ block: 'start' }); else if (Date.now() < until) setTimeout(look, 60); };
  look();
}

let devPanel = null; // { key, el }: what the panel shows, so that events don't wipe it
function openDevicePanel(s) {
  const d = deviceOf(s.dev), key = s.tab === 'add' ? 'add' : JSON.stringify([d && { ...d, last_seen: isOn(d) ? 0 : d.last_seen }, foldersOf(d || {}).map(e => e.name)]);
  if (devPanel?.key === key && devPanel.el.isConnected) return;
  // someone typing a new name keeps the panel they are typing in
  if (devPanel?.id === s.dev && s.tab !== 'add' && devPanel.el.isConnected && devPanel.el.contains(document.activeElement) && document.activeElement.matches('input')) return;
  const el = s.tab === 'add' ? addDevice() : d ? devicePanel(d) : h('p', { class: 'muted' }, C.state ? 'It’s not on your account any more.' : 'Your devices can’t be shown right now.');
  devPanel = { key, el, id: s.dev };
  panelShell(s.tab === 'add' ? 'Add a device' : d ? d.name : C.state ? 'Device not found' : 'Device', el);
}
function devicePanel(d) {
  const err = h('p', { class: 'err', role: 'alert' });
  const files = withFiles(d) && !d.this, list = isOn(d) ? foldersOf(d) : [];
  return h('div', { class: 'dstack' },
    h('dl', { class: 'facts' },
      h('dt', {}, 'Kind'), h('dd', {}, kindWord(d.kind).replace(/^d/, 'D')),
      d.this ? [h('dt', {}, 'Address'), h('dd', {}, hostOf(ME.connect.url))]
        : [h('dt', {}, 'Connection'), h('dd', {}, h('span', { class: 'withinfo' }, linkState(d), isOn(d) ? info((HOW[d.link] || HOW.ready)[1]) : null))],
      withFiles(d) && !list.length ? [h('dt', {}, 'Folders'), h('dd', {}, d.folders ? String(d.folders) : 'None')] : null,
      d.this ? null : [h('dt', {}, 'Can add devices'), h('dd', {}, d.manager ? 'Yes' : 'No')]),
    files ? [
      list.length ? h('div', { class: 'devfolders' }, list.map(e => h('a', { href: browseHref(e.path, d.id), onclick: ev => { ev.preventDefault(); nav({ view: 'browse', dev: d.id, path: e.path, sel: '' }); } }, icon('folder', 'k-folder'), e.name))) : null,
      isOn(d) ? h('div', { class: 'row' }, h('button', { class: 'btn', type: 'button', onclick: () => nav({ view: 'trash', dev: d.id, tab: '' }) }, icon('trash'), 'Recently deleted')) : null] : null,
    d.this ? (ME.admin ? renameNAS(d) : null)
      : h('div', { class: 'row' }, h('button', { class: 'btn danger', type: 'button', onclick: async ev => {
        const b = ev.currentTarget;
        if (!b.dataset.armed) { b.dataset.armed = '1'; b.textContent = `Remove ${d.name}`; return; }
        b.disabled = true;
        try { await api('/api/app/devices/' + encodeURIComponent(d.id), { method: 'DELETE' }); await readConnect(); nav({ dev: '' }, true); } catch (x) { err.textContent = x.message; b.disabled = false; }
      } }, 'Remove device'), info('It’s signed out and can’t open your files any more, and you can’t open its files here. Nothing on it is deleted, including what it copied.')),
    err);
}
function renameNAS(d) {
  const err = h('span', { class: 'err' }), saved = h('span', { class: 'saved' });
  const f = h('form', { class: 'dstack' },
    h('label', { class: 'field' }, h('span', {}, 'Name', info('What people see on their computers and phones, on every account.')), h('input', { name: 'name', value: d.name, required: true, maxlength: 60, autocomplete: 'off' })),
    h('div', { class: 'row' }, h('button', { class: 'btn primary', type: 'submit' }, 'Rename'), saved, err));
  f.addEventListener('submit', async ev => {
    ev.preventDefault();
    err.textContent = '';
    try { await api('/api/app/device', { method: 'PATCH', body: { name: f.elements.name.value.trim() } }); saved.textContent = 'Saved'; document.activeElement?.blur(); await readConnect(); } catch (x) { err.textContent = x.message; }
  });
  return f;
}

// ---------- the password again ----------
// Letting a device in outlives this browser's session, so the server asks for the password
// when the session is more than a few minutes old. needPassword shows the field and tells
// whether e was that; the caller sends again with the value of field().
function passwordAgain() {
  const input = h('input', { type: 'password', name: 'again', autocomplete: 'current-password' });
  const label = h('span', {}, `Password for ${ME.user}`, info('Asked because you signed in a while ago. Adding a device lasts longer than this sign-in.'));
  const el = h('label', { class: 'field', hidden: true }, label, input);
  return {
    el,
    value: () => (el.hidden || !input.value ? {} : { password: input.value }),
    asked: e => {
      if (e.code !== 'password') return false;
      if (providerName(e.need)) { // they have no password; the caller shows why
        if (!el.nextElementSibling?.matches('.providers')) el.after(providerButtons([{ id: e.need, name: providerName(e.need) }], { for: 'confirm', next: '/' + location.search }));
        return false;
      }
      if (e.need === 'code') { label.textContent = 'Authenticator code'; input.type = 'text'; input.autocomplete = 'one-time-code'; }
      const first = el.hidden;
      el.hidden = false; input.required = true; input.value = ''; input.focus();
      return first;
    },
  };
}

// confirmPassword is the same for calls without such a field, in a dialog. api() makes the
// call again when it says true.
let confirming = null;
function confirmPassword(need) {
  return (confirming ||= new Promise(done => {
    let ok = false;
    dialog(providerName(need) ? `Sign in with ${providerName(need)} again` : need === 'code' ? 'Enter your code' : 'Enter your password', close => {
      if (providerName(need)) {
        const no = h('p', { class: 'err', role: 'alert' });
        return h('div', { class: 'dstack' }, h('p', {}, 'You signed in a while ago, and this lasts longer than your sign-in. Come back here and do it again afterwards.'), providerButtons([{ id: need, name: providerName(need) }], { for: 'confirm', next: '/' + location.search }, no), no);
      }
      const err = h('p', { class: 'err', role: 'alert' }), input = h('input', { type: need === 'code' ? 'text' : 'password', name: 'again', autocomplete: need === 'code' ? 'one-time-code' : 'current-password', required: true, autofocus: true });
      const f = h('form', { class: 'dstack' },
        h('p', {}, 'You signed in a while ago, and this lasts longer than your sign-in.'),
        h('label', { class: 'field' }, h('span', {}, need === 'code' ? 'Authenticator code' : `Password for ${ME.user}`), input), err,
        h('div', { class: 'row' }, h('button', { class: 'btn primary', type: 'submit' }, 'Go on'), h('button', { class: 'btn', type: 'button', onclick: close }, 'Cancel')));
      f.addEventListener('submit', async ev => {
        ev.preventDefault();
        err.textContent = '';
        try { await api('/api/app/confirm', { method: 'POST', body: { password: input.value }, asks: true }); ok = true; close(); } catch (x) { err.textContent = x.message; input.select(); }
      });
      return f;
    }, () => { confirming = null; done(ok); });
  }));
}

// ---------- adding a device ----------
const PLATFORMS = [['windows', 'Windows'], ['mac', 'Mac'], ['linux', 'Linux'], ['android', 'Android']];
function addDevice() {
  let known = C.state && new Set(devices().map(d => d.id));
  const el = h('div', { class: 'dstack add' });
  const got = p => (ME.connect.downloads || []).find(d => d.platform === p && d.url && /^https:\/\//.test(d.url));
  const apps = h('div', { class: 'apps' }, PLATFORMS.map(([p, name]) => {
    const d = got(p);
    return d ? h('a', { class: 'btn', href: d.url, rel: 'noopener' }, icon(kindOf(p)), h('span', {}, name, h('span', { class: 'muted num' }, [d.version, d.size].filter(Boolean).join(', '))), icon('download'))
      : h('span', { class: 'btn', 'aria-disabled': 'true' }, icon(kindOf(p)), h('span', {}, name, h('span', { class: 'muted' }, 'Not available yet')));
  }));
  const way = h('div', {});
  const seg = h('div', { class: 'seg', role: 'group', 'aria-label': 'How to add it' });
  const show = v => {
    put(seg, [['signin', 'Sign in on it'], ['code', 'Use a code']].map(([k, l]) => h('button', { type: 'button', 'aria-pressed': k === v ? 'true' : 'false', onclick: () => show(k) }, l)));
    put(way, v === 'signin' ? bySignIn() : byCode());
  };
  show('signin');
  put(el, h('h3', {}, `1. Get ${appName()} on it`), apps, h('h3', {}, '2. Add it to your account'), seg, way);
  const onState = () => {
    if (!el.isConnected) { removeEventListener('connect-state', onState); return; }
    if (!known) { known = C.state && new Set(devices().map(d => d.id)); return; }
    const n = devices().find(d => !known.has(d.id));
    if (!n) return;
    removeEventListener('connect-state', onState);
    put(el, h('p', { role: 'status' }, h('b', {}, `${n.name} was added.`)),
      h('div', { class: 'row' }, h('button', { class: 'btn primary', type: 'button', onclick: () => (withFiles(n) ? nav({ view: 'browse', dev: n.id, path: '', tab: '', sel: '' }) : nav({ dev: n.id, tab: '' })) }, withFiles(n) ? 'Show its files' : 'Show device'),
        h('button', { class: 'btn', type: 'button', onclick: () => { put(el); devPanel = null; openDevicePanel(getState()); } }, 'Add another')));
  };
  addEventListener('connect-state', onState);
  return el;
}
function bySignIn() {
  const host = hostOf(ME.connect.url);
  return h('div', { class: 'dstack' },
    h('dl', { class: 'facts big' },
      h('dt', {}, 'Choose'), h('dd', {}, h('b', {}, 'Use my own server')),
      h('dt', {}, 'Address'), h('dd', {}, h('b', { class: 'mono' }, host), ' ', h('button', { class: 'btn', type: 'button', onclick: e => copy(host, e.currentTarget) }, 'Copy')),
      h('dt', {}, 'Username'), h('dd', {}, h('b', {}, ME.user))),
    h('p', { class: 'muted' }, 'When it asks to join, this page shows it at the top.'));
}
function byCode() {
  const box = h('div', { class: 'dstack' }), err = h('p', { class: 'err', role: 'alert' }), pw = passwordAgain();
  const f = h('form', { class: 'dstack' }, pw.el, err,
    h('div', { class: 'row' }, h('button', { class: 'btn primary', type: 'submit' }, 'Show code'), info('A code adds one device without signing in on it. Whoever has it gets into your account, so show it to nobody. It works once, for an hour.')));
  f.addEventListener('submit', async ev => {
    ev.preventDefault();
    const b = f.querySelector('button[type=submit]');
    err.textContent = ''; b.disabled = true;
    try { shown(await api('/api/app/invites', { method: 'POST', body: { hours: 1, ...pw.value() }, asks: true })); } catch (x) { if (!pw.asked(x)) err.textContent = x.message; }
    b.disabled = false;
  });
  const shown = v => put(box,
    h('div', { class: 'qr' }, h('img', { src: v.qr, alt: 'QR code that adds a device' })),
    h('p', {}, `Scan it with the phone, or paste the code into ${appName()} on a computer.`),
    h('div', { class: 'secret' }, v.code),
    h('div', { class: 'row' }, h('button', { class: 'btn', type: 'button', onclick: e => copy(v.code, e.currentTarget) }, 'Copy code'), h('span', { class: 'muted num' }, `Works once, until ${new Date(v.expires * 1000).toLocaleTimeString('en-US', { hour: '2-digit', minute: '2-digit', hour12: false })}`)));
  put(box, f);
  return box;
}

// dialog is for a step that has to be finished or refused. body(close) returns its contents.
function dialog(title, body, onclose) {
  const back = document.activeElement;
  const d = h('dialog', { class: 'dlg', 'aria-label': title });
  const close = () => d.close();
  d.append(h('div', { class: 'panel-head' }, h('h2', {}, title), h('button', { class: 'iconbtn', type: 'button', 'aria-label': 'Close', onclick: close }, icon('x'))), h('div', { class: 'panel-body' }, body(close)));
  d.addEventListener('close', () => { d.remove(); onclose?.(); if (back?.isConnected) back.focus({ preventScroll: true }); });
  document.body.append(d);
  d.showModal();
  return d;
}

// reviewJoin: the person types the digits the new device shows. Opening it is what makes
// them appear there.
function reviewJoin(j) {
  if ($('dialog[open]')) return;
  let sent = false; // the digits are on their way or were right: the request ends by that, and the last step still has to show
  const err = h('p', { class: 'err', role: 'alert' }), pw = passwordAgain();
  const digits = h('input', { name: 'digits', class: 'digits', inputmode: 'numeric', autocomplete: 'off', maxlength: 7, placeholder: '000000', disabled: true, 'aria-label': 'The six digits on the new device' });
  const yes = h('button', { class: 'btn primary', type: 'submit', disabled: true }, 'Approve');
  digits.addEventListener('input', () => { digits.value = digits.value.replace(/\D/g, '').slice(0, 6); yes.disabled = digits.value.length !== 6; });
  let watch;
  const d = dialog(`${aKind(j.kind)} wants to join`, close => {
    const f = h('form', { class: 'dstack' },
      h('p', {}, h('b', {}, 'Go on only if it’s yours and in front of you.'), ' It will be able to open, change and delete your files.'),
      h('label', { class: 'field' }, h('span', {}, 'Six digits on the new device'), digits), pw.el, err,
      h('dl', { class: 'facts' }, h('dt', {}, 'Asked'), h('dd', {}, fmtWhen(j.created)), j.ip ? [h('dt', {}, 'From'), h('dd', { class: 'mono' }, j.ip)] : null),
      h('div', { class: 'row' }, yes, h('button', { class: 'btn danger', type: 'button', onclick: async () => {
        try { await api('/api/app/joins/' + encodeURIComponent(j.id), { method: 'DELETE' }); close(); readConnect(); } catch (x) { err.textContent = x.message; }
      } }, 'Don’t allow')));
    f.addEventListener('submit', async ev => {
      ev.preventDefault();
      err.textContent = ''; yes.disabled = sent = true;
      try {
        await api(`/api/app/joins/${encodeURIComponent(j.id)}/approve`, { method: 'POST', body: { code: digits.value, ...pw.value() }, asks: true });
        // This stays until it is closed: the new device asks whether it was said here, with
        // these digits, and that question is what stops a false device list.
        const done = h('button', { class: 'btn primary', type: 'button', onclick: close }, 'Done');
        put(f.parentNode, h('p', { role: 'status' }, h('b', {}, 'Approved.')), h('div', { class: 'digits out' }, digits.value),
          h('p', {}, 'Tap Yes on the new device if it shows the same digits. If it shows others, tap No there.'), h('div', { class: 'row' }, done));
        done.focus();
        readConnect();
      } catch (x) {
        yes.disabled = sent = false;
        if (pw.asked(x)) return;
        err.textContent = x.message;
        if (x.code !== 'password') { digits.select(); digits.focus(); }
      }
    });
    return f;
  }, () => removeEventListener('connect-state', watch));
  api(`/api/app/joins/${encodeURIComponent(j.id)}/open`, { method: 'POST', body: {} }).then(() => { digits.disabled = false; digits.focus(); }, x => { err.textContent = x.message; });
  watch = () => { if (!sent && C.state && !(C.state.joins || []).some(x => x.id === j.id)) d.close(); };
  addEventListener('connect-state', watch);
}

// ---------- signing in with Google or Apple ----------
const providerName = id => ({ google: 'Google', apple: 'Apple' })[id];
async function toProvider(body, err) {
  try { location.assign((await api('/api/signin/start', { method: 'POST', body, quiet: true })).url); } catch (x) { if (err) err.textContent = x.message; }
}
// body says what for (signinwith.go): login, link, confirm or invite
function providerButtons(list, body, err) {
  return h('div', { class: 'providers row' }, list.map(p => h('button', { class: 'btn', type: 'button', onclick: () => toProvider({ ...body, provider: p.id }, err) }, 'Continue with ' + p.name)));
}
const gateHead = text => [h('h1', {}, h('img', { src: appIcon(), alt: '' }), appName()), h('p', { class: 'where-to' }, h('b', {}, hostOf(ME.connect.url)), h('span', { class: 'muted' }, text))];

// After Google or Apple, for someone with two-factor sign-in.
function codeScreen(next, user) {
  const err = h('p', { class: 'err', role: 'alert' });
  const f = h('form', {}, gateHead('Signing in as ' + user),
    h('label', { class: 'field' }, h('span', {}, 'Authenticator code'), h('input', { name: 'code', autocomplete: 'one-time-code', inputmode: 'numeric', class: 'mono', required: true, autofocus: true }), h('small', { class: 'muted' }, 'From your authenticator app, or a recovery code.')),
    err, h('div', { class: 'row' }, h('button', { class: 'btn primary', type: 'submit' }, 'Sign in'),
      h('button', { class: 'btn', type: 'button', onclick: () => { delete ME.connect.signin.code_for; loginScreen(next); } }, 'Back')));
  f.addEventListener('submit', async e => {
    e.preventDefault();
    err.textContent = '';
    try { location.replace((await api('/api/signin/code', { method: 'POST', body: { code: f.code.value }, quiet: true })).next); } catch (x) { err.textContent = x.message; f.code.select(); }
  });
  gate(f);
}

async function inviteScreen(invite) {
  const err = h('p', { class: 'err', role: 'alert' });
  try {
    const { username } = await api('/api/signin/invited', { method: 'POST', body: { invite }, quiet: true });
    gate(h('form', {}, gateHead('You’re invited as ' + username), h('p', {}, 'Choose the account you’ll sign in with here.'), err, providerButtons(ME.connect.signin?.providers || [], { for: 'invite', invite }, err)));
  } catch (x) {
    gate(h('form', {}, gateHead('Invitation'), h('p', { role: 'alert' }, x.message), h('button', { class: 'btn', type: 'button', onclick: () => { history.replaceState(null, '', '/'); $('#app').replaceChildren(); boot(); } }, 'Go to sign-in')));
  }
}
addEventListener('hashchange', () => { if (hosting() && location.hash.startsWith('#invite=')) boot(); });

const invitationBox = v => h('div', { class: 'dstack' }, h('p', {}, 'Send this link to them. Whoever opens it first gets the account.'), h('div', { class: 'secret' }, v.url),
  h('div', { class: 'row' }, h('button', { class: 'btn', type: 'button', onclick: e => copy(v.url, e.currentTarget) }, 'Copy link'), h('span', { class: 'muted num' }, 'Works once, until ' + fullDate(v.expires))));

// A person's own accounts at Google and Apple.
function linkedSection() {
  const box = h('div', { class: 'stack' }), err = h('p', { class: 'err', role: 'alert' });
  const act = (path, opts) => async () => { err.textContent = ''; try { draw(await api('/api/signin/linked/' + path, opts)); } catch (x) { err.textContent = x.message; } };
  const trust = l => {
    if (l.trusted) return h('button', { class: 'btn', type: 'button', onclick: act(l.id, { method: 'PATCH', body: { trusted: false } }) }, 'Ask for the code again');
    const code = h('input', { name: 'trust', autocomplete: 'one-time-code', inputmode: 'numeric', class: 'mono', placeholder: 'Code', 'aria-label': 'Authenticator code' });
    return h('div', { class: 'row' }, code, h('button', { class: 'btn', type: 'button', onclick: () => act(l.id, { method: 'PATCH', body: { trusted: true, code: code.value } })() }, 'Skip the code with ' + l.name));
  };
  const draw = s => {
    err.textContent = s.note || '';
    const more = s.providers.filter(p => !s.linked.some(l => l.id === p.id));
    if (!s.linked.length && !more.length && !s.note) { box.closest('.signin-linked').hidden = true; return; }
    put(box, s.linked.map(l => h('div', { class: 'stack' },
      h('div', { class: 'row' }, h('b', {}, l.name), h('span', {}, l.email), l.on ? null : h('span', { class: 'muted' }, 'Off on this server'),
        h('button', { class: 'btn', type: 'button', onclick: act(l.id, { method: 'DELETE' }) }, 'Unlink')),
      s.two_factor ? trust(l) : null)),
      s.here ? h('div', { class: 'row' }, more.map(p => h('button', { class: 'btn', type: 'button', onclick: () => { err.textContent = ''; toProvider({ provider: p.id, for: 'link' }, err); } }, 'Link ' + p.name)))
        : more.length ? h('p', {}, 'Link ' + more.map(p => p.name).join(' or ') + ' at ', h('a', { href: s.url + '/?view=settings' }, hostOf(s.url)), '.') : null,
      err);
  };
  const el = h('div', { class: 'signin-linked' }, h('h2', {}, 'Google and Apple'), box);
  api('/api/signin').then(draw, x => { err.textContent = x.message; put(box, err); });
  return el;
}

// The server's own registration with them, for admins.
function providersSection() {
  const box = h('div', { class: 'stack' });
  const form = p => {
    const err = h('span', { class: 'err', role: 'alert' }), env = p.from === 'env';
    const field = (label, name, value, o) => h('label', { class: 'field' }, h('span', {}, label), h('input', { name, value: value || '', disabled: env, autocomplete: 'off', spellcheck: 'false', ...o }));
    const secret = (label, name, o) => field(label, name, '', { type: 'password', autocomplete: 'new-password', placeholder: p.has_secret ? 'Saved' : '', ...o });
    const f = h('form', { class: 'stack' }, h('h3', {}, `Sign-in with ${p.name}: ${p.on ? 'on' : 'off'}`),
      h('div', { class: 'field' }, h('span', {}, 'Redirect address'), h('div', { class: 'secret' }, p.redirect)),
      h('div', { class: 'row' }, h('button', { class: 'btn', type: 'button', onclick: e => copy(p.redirect, e.currentTarget) }, 'Copy redirect address')),
      h('div', { class: 'grid2' }, p.id === 'google' ? [field('Client ID', 'client_id', p.client_id), secret('Client secret', 'secret')]
        : [field('Services ID', 'client_id', p.client_id), field('Team ID', 'team_id', p.team_id), field('Key ID', 'key_id', p.key_id),
          h('label', { class: 'field' }, h('span', {}, 'Key file (.p8)'), h('textarea', { name: 'key', rows: 3, class: 'mono', disabled: env, spellcheck: 'false', placeholder: p.has_secret ? 'Saved' : '' }))]),
      p.error ? h('p', { class: 'err' }, p.error) : null,
      env ? h('p', { class: 'muted' }, 'Set in the container’s settings.')
        : h('div', { class: 'row' }, h('button', { class: 'btn primary', type: 'submit' }, 'Save'), p.from ? h('button', { class: 'btn danger', type: 'button', onclick: () => go({ method: 'DELETE' }) }, 'Turn off') : null, err));
    const go = async opts => { err.textContent = ''; try { draw(await api('/api/signin/providers/' + p.id, opts)); } catch (x) { err.textContent = x.message; } };
    f.addEventListener('submit', e => { e.preventDefault(); go({ method: 'PUT', body: Object.fromEntries(new FormData(f)) }); });
    return f;
  };
  const draw = list => put(box, list.map(form));
  api('/api/signin/providers').then(draw, x => put(box, h('p', { class: 'err' }, x.message)));
  return [h('h2', {}, 'Sign-in with Google and Apple'), box];
}

// ---------- settings and tokens ----------
function connectSection(c) {
  return [h('h2', {}, 'Connect ', info('This Burrow also signs in your computers and phones. The address comes from BURROW_SERVE_CONNECT in the container’s settings.')),
    h('dl', { class: 'facts' }, h('dt', {}, 'Address'), h('dd', { class: 'mono' }, c.url || 'Not set')),
    c.error ? h('p', { class: 'err', role: 'alert' }, h('b', {}, 'Connect didn’t start. '), c.error)
      : h('div', { class: 'row' }, h('button', { class: 'btn', type: 'button', onclick: () => nav({ view: 'devices', dev: '', tab: '' }) }, icon('devices'), 'Show devices'))];
}
const deviceScopes = sc => Object.entries(sc.devices || {}).map(([id, list]) => `${list.join(', ')} on ${nameOf(id)}`).join(' · ') || null;

// devicePicks chooses folders on other devices for a token. What was chosen before stays
// chosen while its device is off, and a device that left the account drops out.
function devicePicks(chosen) {
  const known = !!C.state; // when not, everything stays as it was chosen
  const rows = others().filter(withFiles).map(d => {
    const box = h('div', { class: 'checks' }), had = chosen[d.id] || [];
    const draw = names => put(box, [...new Set([...had, ...names])].map(n => h('label', {}, h('input', { type: 'checkbox', name: 'far', value: n, checked: had.includes(n), 'data-dev': d.id }), n)),
      isOn(d) ? null : h('p', { class: 'muted' }, `${d.name} is off. Its folders can be picked when it’s on.`));
    draw(isOn(d) ? foldersOf(d).map(e => e.name) : []);
    return h('div', { class: 'far' }, h('b', {}, d.name), box);
  });
  const el = h('div', { class: 'field' }, h('span', {}, 'Folders on other devices', info('Read only, whatever the tools above allow. This NAS asks the device, so the device has to be on.')),
    rows.length ? rows : h('p', { class: 'muted' }, known ? 'No other device shares files.' : 'Your devices can’t be shown right now. What was chosen before stays chosen.'));
  const read = () => {
    if (!known) return chosen;
    const out = {};
    for (const c of el.querySelectorAll('input[name=far]:checked')) (out[c.dataset.dev] ||= []).push(c.value);
    return out;
  };
  return { el, read };
}
