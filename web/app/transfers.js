// Transfers: codes with which other people send files here, what is coming in, and
// what is being sent to someone else's code.
import { APP, h, put, icon, btn, iconBtn, busy, api, post, peerURL, dialog, confirm, segmented, toggle, errorLine, fail, copy, size, plural, base, parent, when, toast, empty, loading, info, say, store, cap, kindOf, $ } from './util.js';
import { devices, device, here, reachable, nameOf, go, href, fileHref } from './state.js';
import { M, read, watch, onMoves, isMoving, amount, way, labelOf, sawIt, news, mineIs } from './moves.js';
import { split } from './split.js';
import { miniLink } from './links-drawn.js';
import { pickFolder, pickLocal, pickToSend } from './picker.js';
import { addPath, mine } from './folders.js';
import { ends } from './share.js';

const ENDS = [[24, '1 day'], [168, '7 days'], [720, '30 days'], [-1, 'Never']];
const OVER = { expired: 'Ended', revoked: 'Turned off', missing: 'The folder is gone', unavailable: 'Not available' };
const takes = d => reachable(d) && !['android', 'ios', 'web'].includes(d.kind);
const GB = 2 ** 30;

export function transfersScreen(main) {
  const body = h('div', { class: 'content' });
  main.append(h('header', { class: 'top both' }, h('h1', {}, 'Transfers'), h('div', { class: 'actions' }, btn('Send files', () => sendSheet(), { ic: 'upload' }), btn('Receive files', () => receiveSheet(), { ic: 'download', cls: 'primary' }))), body);
  const sp = split(body, { view: 'transfers' });
  let sel = [], drawn = '', open = null, un;

  const progress = x => isMoving(x) && x.bytes > 0 && h('progress', { max: x.bytes, value: x.bytes_done, 'aria-label': 'Progress' });
  const pct = x => (x.bytes ? `${Math.floor(100 * x.bytes_done / x.bytes)}%` : '');
  const lead = r => r.transfers.find(t => t.state === 'sending') || r.transfers.find(isMoving);
  function rowState(r) {
    const t = lead(r);
    if (t) return t.state === 'sending' ? pct(t) : { looking: 'Starting', paused: 'Paused', waiting: 'Waiting' }[t.state];
    return r.received ? plural(r.received, 'file') : r.state === 'active' ? 'Nothing yet' : '';
  }
  const row = (r, id = `${r.device}/${r.id}`) => h('a', { class: 'row move-row', href: href('transfers', [r.device, r.id]), 'data-id': id, 'aria-current': null }, icon('download', 'lead'),
    h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, labelOf(r)), h('span', { class: 'note' }, r.state === 'active' ? (lead(r) ? `From ${lead(r).who || 'someone'}, to ${nameOf(r.device)}` : `${nameOf(r.device)}. ${ends(r)}`) : `${nameOf(r.device)}. ${OVER[r.state] || 'Not working'}`), lead(r) && progress(lead(r))),
    h('span', { class: 'num visits' }, rowState(r)), icon('chevron', 'go'));
  const sendRow = s => h('a', { class: 'row move-row', href: href('transfers', ['send', s.id]), 'data-id': 'send/' + s.id }, icon('upload', 'lead'),
    h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, picks(s)), h('span', { class: 'note' }, `${s.to ? `To ${s.to}` : 'With a code'}. ${cap(when(s.ended || s.began))}`), progress(s)),
    h('span', { class: 'num visits' }, s.paused ? 'Paused' : { sending: s.waiting ? 'Waiting' : pct(s), done: s.failed_count ? `${plural(s.failed_count, 'file')} missing` : 'Sent', stopped: 'Stopped' }[s.phase] || 'Starting'), icon('chevron', 'go'));

  function draw() {
    if (!M.receives) { sp.list(M.error ? empty('Transfers couldn\u2019t be read', M.error, btn('Try again', read, { cls: 'primary' })) : loading()); return; }
    const live = M.receives.filter(r => r.state === 'active' || r.transfers.some(isMoving)), over = M.receives.filter(r => !live.includes(r)).slice(0, 30);
    const miss = M.missing.map(device).filter(d => d && !['android', 'ios', 'web'].includes(d.kind));
    const key = JSON.stringify([live.map(r => [r.id, labelOf(r), rowState(r), r.expires, lead(r)?.bytes_done]), over.map(r => [r.id, r.state]), M.sends.map(s => [s.id, s.phase, s.paused, s.waiting, s.bytes_done]), miss.map(d => d.id)]);
    if (key !== drawn) {
      drawn = key;
      const any = live.length + over.length + M.sends.length > 0;
      sp.list(
        miss.length > 0 && any && h('p', { class: 'missing' }, icon('warn'), h('span', {}, `What ${miss.map(d => d.name).join(', ')} ${miss.length === 1 ? 'receives isn\u2019t' : 'receive isn\u2019t'} listed, because ${miss.length === 1 ? 'it\u2019s' : 'they\u2019re'} not reachable right now.`)),
        live.length > 0 && h('section', { class: 'group' }, h('h2', {}, 'Receiving'), h('div', { class: 'section' }, live.map(r => row(r)))),
        M.sends.length > 0 && h('section', { class: 'group' }, h('h2', {}, 'Sending'), h('div', { class: 'section' }, M.sends.map(sendRow))),
        over.length > 0 && h('section', { class: 'group' }, h('h2', {}, 'Ended'), h('div', { class: 'section' }, over.map(r => row(r)))),
        !any && empty('Get files from anyone, whatever the size', `Make a link and send it to a friend. A small program or their browser sends the files straight into a folder of yours. They don\u2019t need an account or ${APP}.`, btn('Receive files', () => receiveSheet(), { cls: 'primary' })));
    }
    sawIt(...news().map(n => n.id)); // the list says it all
    pick();
  }
  function pick() {
    let [a, b] = sel;
    if (!b && sp.wide()) { const r = M.receives.find(x => x.transfers.some(isMoving)) || M.receives.find(x => x.state === 'active') || M.receives[0]; if (r) [a, b] = [r.device, r.id]; else if (M.sends[0]) [a, b] = ['send', M.sends[0].id]; }
    const id = b ? `${a}/${b}` : '', x = a === 'send' ? M.sends.find(s => s.id === b) : M.receives.find(r => r.device === a && r.id === b);
    sp.mark(x ? id : undefined);
    if (!x) { open = null; sp.detail(b ? empty('This isn\u2019t here any more') : null, 'Transfers'); return; }
    if (open?.id === id && sp.has()) { open.set(x); return; }
    open = a === 'send' ? sending(x) : receiving(x);
    open.id = id;
    sp.detail(open.el, 'Transfers');
  }
  return {
    show(r) { sel = r.parts; if (!un) { const stop = watch(), off = onMoves(draw); un = () => { stop(); off(); }; } draw(); },
    leave() { un?.(); sp.leave(); },
  };
}
const picks = s => (s.count > 2 ? `${s.names[0]} and ${s.count - 1} more` : s.names.join(' and '));

// card is one transfer. Its numbers change all the time and its buttons don't, so a
// button is never pulled away from under a finger.
function card({ title, state, note, buttons }) {
  const line = h('p', { class: 'num' }), more = h('p', { class: 'note num' }), how = h('p', { class: 'link-words' }), bar = h('progress', { 'aria-label': 'Progress' }), acts = h('div', { class: 'actions start' }), head = h('div', { class: 'move-head' }), extra = h('div', {});
  let key = '', link;
  const el = h('div', { class: 'section pad move' }, head, bar, line, more, how, extra, acts);
  const text = (n, t) => { n.hidden = !t; if (n.textContent !== t) n.textContent = t; };
  return { el, set(x) {
    const st = state(x), k = JSON.stringify([st, title(x), x.failed_count, x.saved, x.paused]);
    if (k !== key) {
      key = k;
      put(head, st.ok && icon('check', 'ok'), h('h3', {}, title(x)), h('span', { class: 'note' + (st.bad ? ' bad' : '') }, st.text));
      put(acts, buttons(x)); acts.hidden = !acts.children.length;
      put(extra, note?.(x));
    }
    const moving = isMoving(x);
    bar.hidden = !moving;
    if (x.bytes > 0) { bar.max = x.bytes; bar.value = x.bytes_done; } else bar.removeAttribute('value');
    text(line, moving && !x.bytes ? 'Looking at the files' : moving || x.bytes_done < x.bytes ? amount(x) : size(x.bytes));
    text(more, x.files ? (x.files_done === x.files ? plural(x.files, 'file') : `${x.files_done.toLocaleString('en-US')} of ${plural(x.files, 'file')}`) : '');
    const l = moving ? x.link : '';
    if (l !== link) { link = l; how.hidden = !l; put(how, l && [miniLink({ online: true, link: l }), h('span', {}, way(l))]); }
  } };
}

// ---- receiving ----

const RX = { looking: { text: 'Starting' }, sending: { text: 'Sending' }, waiting: { text: 'Not heard from right now. It goes on when their computer is back.' }, paused: { text: 'Paused by you' }, stopped: { text: 'Stopped by you' }, left: { text: 'Stopped by the sender' }, done: { text: 'Everything arrived', ok: true } };

function receiving(r) {
  const dev = r.device, inn = h('div', { class: 'moves' }), code = h('div', {}), head = h('div', {}), cards = new Map();
  let codeKey = '', order = '';
  const act = (t, action, label, o = {}, ask) => btn(label, async e => {
    const b = e.currentTarget;
    if (ask && !await confirm(ask)) return;
    await busy(b, async () => { try { await post(peerURL(dev, `receives/${r.id}/transfers/${t.id}`), { action }); await read(); } catch (x) { toast(x.away ? `${nameOf(dev)} didn\u2019t answer.` : x.message); } });
  }, o);
  const one = t => card({
    title: x => x.who || 'Someone', state: x => (x.state === 'done' && x.failed ? { text: `Arrived, except ${plural(x.failed, 'file')}`, bad: true } : RX[x.state] || { text: '' }),
    buttons: x => [
      ['looking', 'sending', 'waiting'].includes(x.state) && act(x, 'pause', 'Pause'), x.state === 'paused' && act(x, 'resume', 'Go on', { cls: 'primary' }),
      isMoving(x) && act(x, 'stop', 'Stop', { cls: 'danger' }, { title: `Stop ${x.who || 'this transfer'}?`, text: 'What arrived so far stays in the folder. You can let it go on later. To keep everyone with this link out, turn the link off.', action: 'Stop' }),
      x.state === 'stopped' && act(x, 'resume', 'Let it go on'),
      x.saved?.length > 0 && show(r, x.saved[0]),
      !isMoving(x) && act(x, 'forget', 'Remove from list')],
  });
  const el = h('div', {}, head, inn, code);
  const self = { el, set(x) {
    r = x;
    const on = r.state === 'active';
    const ck = JSON.stringify([labelOf(r), r.state, r.reach, r.url]);
    if (ck !== codeKey) {
      codeKey = ck;
      put(head, h('h2', { class: 'd-title', tabindex: -1 }, labelOf(r)), h('p', { class: 'fine' }, h('a', { href: fileHref(dev, r.path) }, `${nameOf(dev)} / ${r.path.replaceAll('/', ' / ')}`)));
      put(code, on ? [h('h2', {}, 'Link for the sender'), h('div', { class: 'section pad' }, codeView(dev, r))]
        : h('div', { class: 'section' }, h('div', { class: 'row' }, h('span', { class: 'row-text' }, OVER[r.state] || 'Not working'), ['revoked', 'expired'].includes(r.state) && btn(r.state === 'expired' ? 'Turn on for 7 days' : 'Turn on again', () => patch(dev, r.id, r.state === 'expired' ? { expires_hours: 168 } : { revoked: false })),
          btn('Remove from list', async () => { try { await api(peerURL(dev, 'shares/' + r.id), { method: 'DELETE' }); await read(); go(href('transfers'), true); } catch (x) { toast(x.message); } }))));
    }
    const ts = r.transfers, o = ts.map(t => t.id).join();
    for (const t of ts) { if (!cards.has(t.id)) cards.set(t.id, one(t)); cards.get(t.id).set(t); }
    if (o !== order || !inn.children.length) {
      order = o;
      put(inn, ts.length ? ts.map(t => cards.get(t.id).el) : on && h('p', { class: 'section pad note' }, 'Nobody has sent anything yet. It shows up here as soon as someone starts.'));
    }
  } };
  self.set(r);
  return self;
}
const patch = async (dev, id, body) => { try { await api(peerURL(dev, 'shares/' + id), { method: 'PATCH', body }); await read(); } catch (x) { toast(x.away ? `${nameOf(dev)} didn\u2019t answer.` : x.message); } };

// show opens the folder where the files are: in the system's own window on this device
export const show = (r, name) => (mineIs(r.device) ? btn('Show in folder', () => post('/api/app/show', { receive: r.id, name }).catch(x => toast(x.message)), { ic: 'folder' })
  : btn('Show files', () => go(fileHref(r.device, r.path)), { ic: 'folder' }));

const REACH = {
  address: 'The link leads to this device\u2019s own address. It only works for people who can reach that address.',
  offline: `This device isn\u2019t connected to the server right now, so the link doesn\u2019t work yet. It does as soon as the connection is back.`,
  old: d => `${nameOf(d)} has an older version that can\u2019t receive with a code. Update it first.`,
};
function codeView(dev, r) {
  const st = h('p', { class: 'fine', role: 'status' }), err = errorLine();
  const facts = x => put(st, [ends(x), x.max_bytes > 0 && `up to ${size(x.max_bytes)}`].filter(Boolean).join(', '));
  facts(r);
  const save = async body => { put(err); try { r = { ...r, ...await api(peerURL(dev, 'shares/' + r.id), { method: 'PATCH', body }) }; facts(r); say('Saved'); } catch (x) { fail(err, x.away ? new Error(`${nameOf(dev)} didn\u2019t answer, so that wasn\u2019t saved.`) : x); } };
  const c = btn('Copy link', () => copy(r.url, c), { ic: 'copy', cls: 'primary copy' }), c2 = btn('Copy code', () => copy(r.code, c2), {});
  const bad = REACH[r.reach], left = r.expires ? Math.round((r.expires - r.created) / 3600) : -1;
  const off = btn('Turn off', () => busy(off, async () => { await patch(dev, r.id, { revoked: true }); toast('Link turned off', 'Undo', () => patch(dev, r.id, { revoked: false })); }), { ic: 'stop', cls: 'danger' });
  return h('div', { class: 'link-view' },
    h('div', { class: 'qr-row' }, h('div', { class: 'qr' }, h('img', { src: peerURL(dev, `shares/${r.id}/qr.png`, { size: 480 }), alt: 'QR code for this link', width: 168, height: 168 })),
      h('div', { class: 'qr-side' }, h('p', {}, 'Send this link to the person with the files. It opens a page that tells them what to do.'), h('output', { class: 'join-code' }, r.code), st,
        bad ? h('p', { class: 'err' }, icon('warn'), h('span', {}, typeof bad === 'function' ? bad(dev) : bad)) : h('p', { class: 'fine' }, `${nameOf(dev)} has to be on while they send. It stays awake for it.`),
        h('div', { class: 'actions start' }, c, c2, navigator.share && btn('Send', () => navigator.share({ title: 'Send me your files', url: r.url }).catch(() => {}), { ic: 'upload' })))),
    err, limits({ ends: ENDS.find(([v]) => v === left)?.[0] ?? null, max: r.max_bytes }, save).el,
    h('div', { class: 'actions spread' }, off));
}
// limits: how long, and how much. With a code they are saved as they change.
function limits(init, save) {
  let end = init.ends;
  const max = h('input', { type: 'number', min: 1, step: 'any', inputmode: 'decimal', 'aria-label': 'How many gigabytes', placeholder: 'Gigabytes, like 250', value: init.max ? +(init.max / GB).toFixed(2) : '', onchange: () => max.value > 0 && save?.({ max_bytes: Math.round(max.value * GB) }) });
  max.hidden = !init.max;
  return {
    el: h('div', { class: 'opts' },
      h('div', { class: 'opt' }, h('div', { class: 'row wrap' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, 'Ends after')), segmented('Ends after', ENDS, end, v => { end = v; save?.({ expires_hours: v }); }))),
      h('div', { class: 'opt' }, h('div', { class: 'row' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, 'Size limit', info('size limit', 'The link takes no more than this many gigabytes in all.'))), toggle(init.max > 0, v => { max.hidden = !v; if (v) max.focus(); else { max.value = ''; save?.({ max_bytes: 0 }); } }, { 'aria-label': 'Size limit' })), max)),
    read: () => ({ expires_hours: end, max_bytes: max.value > 0 ? Math.round(max.value * GB) : 0 }),
  };
}

// inShared finds a folder of this computer among the shared ones, as the library names it.
function inShared(p) {
  const low = here().kind === 'windows' ? s => s.toLowerCase() : s => s;
  for (const f of mine()) {
    const root = f.path.replace(/[\\/]+$/, '');
    if (low(p) === low(root)) return f.name;
    if (low(p).startsWith(low(root)) && /[\\/]/.test(p[root.length] || '')) return [f.name, ...p.slice(root.length).split(/[\\/]/).filter(Boolean)].join('/');
  }
  return '';
}

export async function receiveSheet(start) {
  const can = devices().filter(takes), last = store('receive-to');
  let dev = start?.dev || (can.some(d => d.id === last?.dev) ? last.dev : here().id), at = start?.path || (last?.dev === dev ? last.path : ''), made = null;
  await dialog('Receive files', close => {
    const box = h('div', { class: 'share' }), err = errorLine(), where = h('div', {});
    const o = limits({ ends: 168 });
    const name = h('input', { type: 'text', maxlength: 80, autocomplete: 'off', id: 'rx-name' });
    let own = false;
    name.addEventListener('input', () => { own = !!name.value; });
    const b = btn('Make link', () => busy(b, async () => {
      put(err);
      try {
        made = await post(peerURL(dev, 'shares'), { mode: 'receive', path: at, label: name.value.trim(), ...o.read() });
        store('receive-to', { dev, path: at });
        read();
        say('Link made');
        put(box, codeView(dev, made), h('div', { class: 'actions' }, btn('Done', () => close(), {})));
        $('.copy', box)?.focus();
      } catch (x) { fail(err, x.away ? new Error(`${nameOf(dev)} didn\u2019t answer. Turn it on and try again.`) : x); }
    }), { ic: 'link', cls: 'primary big' });
    function place() {
      if (!own) name.value = at ? base(at) : '';
      b.disabled = !at;
      put(where, h('div', { class: 'section fill' }, h('button', { type: 'button', class: 'row', onclick: choose, autofocus: true }, icon('folder', 'lead'),
        h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, at ? at.replaceAll('/', ' / ') : 'Choose a folder'), h('span', { class: 'note' }, at ? `On ${nameOf(dev)}` : 'Files people send land there')), h('span', { class: 'value' }, at ? 'Change' : ''), icon('chevron', 'go'))));
    }
    async function choose() {
      const p = await pickPlace(dev);
      if (p) { ({ dev, path: at } = p); put(err); place(); }
      $('button', where)?.focus();
    }
    place();
    put(box, h('p', {}, `Make a link for someone who has files for you. They don\u2019t need ${APP} or an account, and the files can be of any size.`), where,
      h('label', { class: 'field' }, h('span', {}, 'What the sender sees'), name), o.el, err, h('div', { class: 'wide-act' }, b), h('p', { class: 'fine' }, 'The link only lets people add files. They can\u2019t see or change anything.'));
    return box;
  });
  if (made) go(href('transfers', [dev, made.id]));
}
// pickPlace: a device, then one of its folders
async function pickPlace(dev) {
  const can = devices().filter(takes);
  if (can.length > 1) {
    dev = await dialog('On which device?', close => h('div', { class: 'section fill' }, can.map(d => h('button', { type: 'button', class: 'row', onclick: () => close(d.id) }, icon(kindOf(d.kind).icon, 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, d.name), h('span', { class: 'note' }, d.this ? 'This device' : kindOf(d.kind).word)), icon('chevron', 'go')))), { cls: 'narrow' });
    if (!dev) return null;
  }
  if (dev !== here().id) { const path = await pickFolder({ title: `Folder on ${nameOf(dev)}`, dev, start: '', action: 'Receive here', bad: p => !p }); return path ? { dev, path } : null; }
  const p = await pickLocal({ title: 'Choose where files go', action: 'Receive here' });
  if (!p) return null;
  let path = inShared(p);
  if (!path) {
    if (!await confirm({ title: `Share ${p.split(/[\\/]/).filter(Boolean).pop()} with your devices?`, text: `Files can only be received in a folder that\u2019s on your ${APP} drive. Your other devices will see it too. Whoever sends sees nothing of it.`, action: 'Share it', danger: false })) return null;
    try { path = (await addPath(p)) || inShared(p); } catch (x) { toast(x.message); return null; }
  }
  return path ? { dev, path } : null;
}

// ---- sending ----

const canRetry = s => s.ended > 0 && (s.phase !== 'done' || s.failed_count > 0);
function sending(s) {
  const c = card({
    title: picks,
    state: x => (x.phase === 'done' ? (x.failed_count ? { text: `Sent, except ${plural(x.failed_count, 'file')}`, bad: true } : { text: 'Everything is sent', ok: true }) : x.phase === 'stopped' ? { text: x.error || 'Stopped', bad: !!x.error }
      : x.paused ? { text: x.paused === 'there' ? 'Paused by the other side. It goes on when they let it.' : 'Paused' } : { text: x.waiting ? `${x.waiting} Trying again. Nothing that was sent is lost.` : x.phase === 'sending' ? 'Sending' : 'Starting' }),
    note: x => x.failed?.length > 0 && h('ul', { class: 'problems' }, x.failed.slice(0, 50).map(f => h('li', {}, h('b', {}, f.path), h('span', {}, f.why)))),
    buttons: x => [!x.ended && x.paused !== 'there' && act(x.paused ? 'resume' : 'pause', x.paused ? 'Go on' : 'Pause', x.paused ? { cls: 'primary' } : {}), !x.ended && act('stop', 'Stop', { cls: 'danger' }),
      canRetry(x) && act('retry', 'Try again', { cls: 'primary', ic: 'retry' }), x.ended > 0 && act('forget', 'Remove from list')],
  });
  const act = (action, label, o = {}) => btn(label, e => busy(e.currentTarget, async () => { try { await post('/api/app/sends/' + s.id, { action }); await read(); if (action === 'forget') go(href('transfers'), true); } catch (x) { toast(x.message); } }), o);
  const to = h('h2', { class: 'd-title', tabindex: -1 }), by = h('p', { class: 'fine' });
  const self = { el: h('div', {}, to, by, c.el), set(x) {
    s = x;
    const t = x.to ? `To ${x.to}` : 'Sending with a code';
    if (to.textContent !== t) to.textContent = t;
    const n = [`Started ${when(x.began)}`, x.who && `as ${x.who}`].filter(Boolean).join(' ') + (x.note ? `. ${x.note}` : '');
    if (by.textContent !== n) by.textContent = n;
    c.set(x);
  } };
  self.set(s);
  return self;
}

export async function sendSheet() {
  let made = null;
  const paths = [];
  await dialog('Send files', close => {
    const err = errorLine(), list = h('div', {});
    const code = h('input', { type: 'text', autocomplete: 'off', autocapitalize: 'off', spellcheck: 'false', autofocus: true, placeholder: 'BS-', required: true });
    const who = h('input', { type: 'text', maxlength: 60, autocomplete: 'off', value: store('send-as') || here().name });
    const b = h('button', { type: 'submit', class: 'btn primary' }, h('span', {}, 'Send'));
    function draw() {
      b.disabled = !paths.length;
      put(list, h('div', { class: 'section fill' }, paths.map((p, i) => h('div', { class: 'row' }, icon(p.dir ? 'folder' : 'file', 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, p.name), h('span', { class: 'note path', title: p.path }, p.path)), iconBtn('x', `Leave out ${p.name}`, () => { paths.splice(i, 1); draw(); }, { cls: 'plain' }))),
        h('button', { type: 'button', class: 'row', onclick: async () => { for (const p of await pickToSend() || []) if (!paths.some(q => q.path === p.path)) paths.push(p); draw(); (paths.length ? b : $('button', list)).focus(); } }, icon('plus', 'lead'), h('span', { class: 'row-text' }, paths.length ? 'Add more' : 'Choose files and folders'))));
    }
    draw();
    return h('form', { onsubmit: e => { e.preventDefault(); busy(b, async () => {
      put(err);
      try { made = await post('/api/app/sends', { code: code.value, paths: paths.map(p => p.path), who: who.value.trim() }); store('send-as', who.value.trim() === here().name ? null : who.value.trim()); await read(); close(); } catch (x) { fail(err, x); }
    }); } },
    h('p', {}, 'To someone who gave you a code or a link for it.'),
    h('label', { class: 'field' }, h('span', {}, 'Code or link'), code), h('div', { class: 'field' }, h('span', {}, 'Files on this device'), list), h('label', { class: 'field' }, h('span', {}, 'Your name, for the other side'), who), err,
    h('div', { class: 'actions' }, btn('Cancel', () => close()), b));
  });
  if (made) go(href('transfers', ['send', made.id]));
}
