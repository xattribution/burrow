// Transfers: what is on its way right now, on any device, what waits for files to arrive,
// and what is done. What this page itself uploads is in the frame's own place as well.
import { h, menu, put, icon, btn, iconBtn, busy, post, api, peerURL, size, plural, base, parent, when, date, ago, empty, toast, cap, errorLine, fail, field, store } from './util.js';
import { nameOf, here, go, href, fileHref, through } from './state.js';
import { skeleton } from './list.js';
import { M, read, watch, onMoves, labelOf, sawIt, news, mineIs, timeLeft } from './moves.js';
import { host } from './nav.js';
import { receive } from './receive.js';
import { panel } from './side.js';
import { pickToSend } from './picker.js';
import { moveTo } from './actions.js';
import { shareSheet } from './share.js';
import { newShared } from './shared.js';

const RUN = ['looking', 'sending', 'connecting', 'counting', 'copying', 'queued', 'waiting', 'paused'];
const words = names => (names.length > 1 ? `${names[0]} and ${names.length - 1} more` : names[0]);
const quiet = fn => async (...a) => { try { await fn(...a); await read(); } catch (x) { toast(x.away ? 'That device didn\u2019t answer.' : x.message); } };

// One shape for a copy between devices, for files someone sends, and for files sent away.
function ofCopy(c) {
  const from = c.from_device || here().id, link = c.to_device === 'link', to = link ? here().id : c.to_device || here().id; // link: the copy that a link to another device keeps
  return { id: 'c' + c.id, state: { copying: 'sending', canceled: 'stopped' }[c.state] || c.state, dir: c.files > 1 || !/\.\w+$/.test(c.to), name: base(c.to), line: link ? `From ${nameOf(from)} for a link` : `From ${nameOf(from)} to ${base(parent(c.to)) || base(c.to)} on ${nameOf(to)}`,
    bytes: c.total, done: c.done, files: c.files, files_done: c.files_done, speed: c.speed, left: c.left, link: c.link, away: c.away, ended: c.ended, error: c.error, bad: c.problems || [], lost: c.skipped, to: link ? href('links', [to, c.to.split('/')[0]]) : fileHref(to, parent(c.to)),
    again: !link && 'Try again', act: a => (a === 'stop' || a === 'forget' ? api('/api/app/copy/' + c.id, { method: 'DELETE' })
      : a === 'again' ? post('/api/app/copy', { from: { device: c.from_device || '', path: c.from }, to: { device: c.to_device || '', path: c.to }, more: true }).then(() => api('/api/app/copy/' + c.id, { method: 'DELETE' }))
        : post('/api/app/copy/' + c.id, { action: a })) };
}
function ofGift(r, t) {
  const one = t.files === 1 && t.saved?.length === 1 && /\.\w+$/.test(t.saved[0]);
  return { id: r.id + t.id, state: t.state, dir: !one, name: t.saved?.length && !RUN.includes(t.state) ? words(t.saved) : labelOf(r), line: `From ${t.who || 'someone'} to ${base(r.path)} on ${nameOf(r.device)}`,
    bytes: t.bytes, done: t.bytes_done, files: t.files, files_done: t.files_done, speed: t.speed, left: t.left, link: t.link, ended: t.updated, lost: t.failed, why: { stopped: 'Stopped by you', left: 'Stopped by the sender' }[t.state], to: r.outside ? '' : fileHref(r.device, r.path),
    got: t.state === 'done' && !r.outside && t.saved?.length && { r, t }, fixed: r.mode === 'drop', again: t.state === 'stopped' && 'Let it go on', act: a => post(peerURL(r.device, `receives/${r.id}/transfers/${t.id}`), { action: a === 'again' ? 'resume' : a }) };
}
const ofSend = s => ({ id: 's' + s.id, state: s.ended ? (s.phase === 'done' && !s.failed_count ? 'done' : 'stopped') : s.paused ? 'paused' : s.waiting ? 'waiting' : s.phase, theirs: s.paused === 'there', dir: s.count > 1, name: s.count > 2 ? `${s.names[0]} and ${s.count - 1} more` : s.names.join(' and '), line: s.to ? `To ${s.to}` : 'To someone with a code',
  bytes: s.bytes, done: s.bytes_done, files: s.files, files_done: s.files_done, speed: s.speed, left: s.left, link: s.link, note: s.waiting && `${s.waiting} Trying again. Nothing that was sent is lost.`, ended: s.ended, error: s.error, bad: (s.failed || []).map(f => ({ path: f.path, error: f.why })), lost: s.failed_count, again: 'Try again',
  act: a => post('/api/app/sends/' + s.id, { action: a === 'again' ? 'retry' : a }) });
const everything = () => [...(M.receives || []).flatMap(r => r.transfers.map(t => ofGift(r, t))), ...M.copies.map(ofCopy), ...M.sends.map(ofSend)];

function pace(x) {
  const there = `${size(x.done)} of ${size(x.bytes)}`;
  if (x.state === 'paused' && !x.done) return x.theirs ? 'Paused by the other side' : 'Paused';
  if (x.state === 'paused') return x.theirs ? `Paused by the other side at ${there}` : `Paused at ${there}`;
  if (x.state === 'waiting') return x.note || `Waiting for ${x.away ? nameOf(x.away) : 'the sender'}, ${there} are there`;
  if (!x.bytes) return x.state === 'sending' && x.files ? `${x.files_done} of ${plural(x.files, 'file')}` : 'Looking at the files';
  return [there, x.speed > 0 && `${size(x.speed)}/s`, x.speed > 0 && timeLeft(x.left || (x.bytes - x.done) / x.speed)].filter(Boolean).join(', ');
}
const way = x => (x.link === 'relay' ? `${through()}, no direct way was found` : '');
const pic = x => h('span', { class: `pic k-${x.dir ? 'folder' : 'file'}` }, icon(x.dir ? 'folder' : 'file'));

// Rows keep their elements while the numbers change, so no button is pulled from under a finger.
export function rows() {
  const els = new Map();
  function running(x) {
    const k = [x.state, x.name, x.line, way(x), x.theirs].join('|');
    let r = els.get(x.id);
    if (r?.k !== k) {
      const does = a => quiet(() => x.act(a));
      const p = h('progress', { 'aria-label': `${x.name} progress` }), note = h('span', { class: 'note num' });
      const stop = quiet(async () => { await x.act('stop'); toast(`Stopped ${x.name}`); });
      r = { k, p, note, el: h('div', { class: 'row job' }, pic(x),
        h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, x.name), h('span', { class: 'note' }, x.line), p, note, way(x) && h('span', { class: 'note' }, way(x))),
        !x.fixed && [x.state === 'paused' ? !x.theirs && iconBtn('play', `Go on with ${x.name}`, does('resume'), { cls: 'plain' }) : iconBtn('pause', `Pause ${x.name}`, does('pause'), { cls: 'plain' }),
          iconBtn('x', `Stop ${x.name}`, stop, { cls: 'plain' })]) };
      els.set(x.id, r);
    }
    if (x.bytes) { r.p.max = x.bytes; r.p.value = x.done; } else r.p.removeAttribute('value');
    const t = pace(x);
    if (r.note.textContent !== t) r.note.textContent = t;
    return r.el;
  }
  function ended(x) {
    const k = [x.state, x.name, x.line, x.lost, x.error, x.ended, x.done].join('|');
    let r = els.get(x.id);
    if (r?.k === k) return r.el;
    const trouble = x.error || (x.lost ? `${x.state === 'done' ? 'Done' : 'Stopped'}, except ${plural(x.lost, 'file')}` : ''), fine = x.state === 'done' && !trouble;
    r = { k, el: h('div', { class: 'row over' }, pic(x), h('span', { class: 'row-text' }, x.bad?.length ? h('button', { type: 'button', class: 'row-label', onclick: () => problems(x) }, x.name) : x.to ? h('a', { class: 'row-label', href: x.to }, x.name) : h('span', { class: 'row-label' }, x.name),
      h('span', { class: 'note' }, x.line), trouble && h('span', { class: 'note bad' }, trouble)),
    !trouble && h('span', { class: 'visits num' }, fine ? size(x.done) : x.why || 'Stopped', h('span', {}, cap(ago(x.ended)))),
    !fine && !x.bad?.length && x.again && btn(x.again, e => busy(e.currentTarget, quiet(() => x.act('again')))),
    x.got ? iconBtn('more', `Actions for ${x.name}`, e => arrived(x, e.currentTarget), { cls: 'plain', 'aria-haspopup': 'menu' })
      : !x.fixed && iconBtn('x', `Take ${x.name} off the list`, quiet(() => x.act('forget')), { cls: 'plain' })) };
    els.set(x.id, r);
    return r.el;
  }
  return x => (RUN.includes(x.state) ? running(x) : ended(x));
}
// arrived: what can be done with files that came in, where they are now
async function arrived(x, at) {
  const { r, t } = x.got;
  let es;
  try { const v = await api(peerURL(r.device, 'ls', { path: r.path })); es = v.entries.filter(e => t.saved.includes(e.name)); } catch (y) { toast(y.away ? `${nameOf(r.device)} didn\u2019t answer.` : y.message); return; }
  const all = es.length && !(x.fixed && r.sort) && t.saved.length < 50; // of more than that only the first are known
  menu(at, [['Show in folder', 'files', () => go(fileHref(r.device, r.path))],
    all && [`Move ${es.length === 1 ? es[0].name : plural(es.length, 'item')}`, 'move', () => moveTo(r.device, es)],
    all && (es.length === 1 || r.device === here().id && host()) && [`Make a link to ${es.length === 1 ? es[0].name : 'them'}`, 'link', () => (es.length === 1 ? shareSheet(r.device, es[0]) : newShared(es, t.who))],
    !x.fixed && ['Take off the list', 'x', quiet(() => x.act('forget')), { sep: true }]], x.name);
}
const problems = x => panel(`Missing from ${x.name}`, close => h('div', {}, h('ul', { class: 'problems' }, x.bad.map(f => h('li', {}, h('b', {}, f.path || x.name), h('span', {}, f.error)))),
  h('div', { class: 'actions foot' }, btn(x.again, e => busy(e.currentTarget, quiet(async () => { await x.act('again'); close(); })), { cls: 'primary big' }))));

// giftList: what came in through one link, on its detail
export function giftList(find) {
  const row = rows(), el = h('div', {});
  const draw = () => {
    const r = find(), xs = (r?.transfers || []).map(t => ofGift(r, t)), els = xs.map(row);
    if (els.length !== el.querySelectorAll('.row').length || els.some((e, i) => el.querySelectorAll('.row')[i] !== e)) put(el, els.length > 0 && [h('h2', {}, 'Transfers'), h('div', { class: 'section' }, els)]);
  };
  draw();
  return { el, draw };
}

export function transfersScreen(main) {
  const body = h('div', { class: 'content' });
  main.append(h('header', { class: 'top' }, h('h1', {}, 'Transfers'), h('div', { class: 'toolbar' }, !host() && btn('Send files', () => sendFiles(), { ic: 'upload' }), btn('Receive files', () => receive(), { ic: 'inbox' }))), body);
  const row = rows(), lists = new Map();
  let drawn = '', un, wait;

  function draw() {
    if (!M.receives) { if (M.error) put(body, empty('Transfers couldn\u2019t be read', M.error, btn('Try again', read, { cls: 'primary' }))); return; }
    clearTimeout(wait);
    const all = everything(), now = all.filter(x => RUN.includes(x.state)), over = all.filter(x => !RUN.includes(x.state)).sort((a, b) => b.ended - a.ended);
    const open = M.receives.filter(r => r.state === 'active');
    const parts = { now: now.map(row), over: over.map(row) };
    for (const k of ['now', 'over']) {
      const el = lists.get(k) || h('div', { class: 'section' });
      lists.set(k, el);
      if (parts[k].length !== el.children.length || parts[k].some((e, i) => el.children[i] !== e)) el.replaceChildren(...parts[k]);
    }
    const key = JSON.stringify([!now.length, !over.length, open.map(r => [r.id, labelOf(r), r.path, r.expires]), M.missing]);
    if (key !== drawn) {
      drawn = key;
      const off = M.missing.map(nameOf);
      put(body, !all.length && !open.length && empty('Nothing is on its way'),
        now.length > 0 && h('section', { class: 'group' }, h('h2', {}, 'On the way'), lists.get('now')),
        open.length > 0 && h('section', { class: 'group' }, h('h2', {}, 'Waiting for files'), h('div', { class: 'section' }, open.map(r => h('a', { class: 'row', href: href('links', [r.device, r.id]) }, h('span', { class: 'pic' }, icon('inbox')),
          h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, labelOf(r)), h('span', { class: 'note' }, `Into ${base(r.path)} on ${nameOf(r.device)}`)), h('span', { class: 'visits num' }, r.expires ? `Until ${date(r.expires)}` : 'No end'), icon('chevron', 'go'))))),
        over.length > 0 && h('section', { class: 'group' }, h('h2', {}, 'Done'), lists.get('over')),
        off.map(n => h('p', { class: 'missing' }, `${n} is offline, so what it receives isn\u2019t listed.`)));
    }
    sawIt(...news().map(n => n.id)); // the list says it all
  }
  return {
    show(r) {
      const [a, b] = r.parts;
      if (b && a !== 'send') { go(href('links', [a, b]), true); return; }
      if (!un) { wait = setTimeout(() => !M.receives && put(body, skeleton()), 250); const stop = watch(), off = onMoves(draw); un = () => { stop(); off(); }; }
      draw();
    },
    leave() { clearTimeout(wait); un?.(); },
  };
}

// show opens the folder where the files are: in the system's own window on this device
export const show = (r, name) => (!host() && mineIs(r.device) ? btn('Show in folder', () => post('/api/app/show', { receive: r.id, name }).catch(x => toast(x.message)))
  : btn('Show', () => go(fileHref(r.device, r.path))));

// ---- sending with someone else's code, from the program on a computer ----

export async function sendFiles() {
  const paths = [];
  const made = await panel('Send files', close => {
    const err = errorLine(), list = h('div', {});
    const code = h('input', { type: 'text', autocomplete: 'off', autocapitalize: 'off', spellcheck: 'false', autofocus: true, placeholder: 'https://\u2026/send#BS-7K2M', required: true });
    const who = h('input', { type: 'text', maxlength: 60, autocomplete: 'off', value: store('send-as') || here().name });
    const b = h('button', { type: 'submit', class: 'btn primary big' }, icon('upload'), h('span', {}, 'Send'));
    function draw() {
      b.disabled = !paths.length;
      put(list, paths.map((p, i) => h('div', { class: 'row' }, icon(p.dir ? 'folder' : 'file', 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, p.name), h('span', { class: 'note path' }, p.path)), iconBtn('x', `Leave out ${p.name}`, () => { paths.splice(i, 1); draw(); }, { cls: 'plain' }))),
        h('button', { type: 'button', class: 'row add', onclick: async () => { for (const p of await pickToSend() || []) if (!paths.some(q => q.path === p.path)) paths.push(p); draw(); (paths.length ? b : list.querySelector('button')).focus(); } }, icon('plus', 'lead'), h('span', { class: 'row-text' }, paths.length ? 'Add more' : 'Choose files and folders')));
    }
    draw();
    return h('form', { onsubmit: e => { e.preventDefault(); busy(b, async () => {
      put(err);
      try { const v = await post('/api/app/sends', { code: code.value, paths: paths.map(p => p.path), who: who.value.trim() }); store('send-as', who.value.trim() === here().name ? null : who.value.trim()); await read(); close(v); } catch (x) { fail(err, x); }
    }); } },
    field('Code or link', code), h('div', { class: 'field' }, h('span', {}, 'Files on this device'), list), field('Your name', who), err, h('div', { class: 'actions foot' }, b));
  });
  if (made) go(href('transfers'));
}
