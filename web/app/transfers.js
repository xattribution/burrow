// Transfers: what is on its way right now, on any device, what waits for files to arrive,
// and what is done. What this page itself uploads is in the frame's own place as well.
import { h, put, icon, btn, iconBtn, api, post, peerURL, size, plural, base, parent, when, ago, empty, loading, CONNECT, toast } from './util.js';
import { nameOf, here, href, fileHref } from './state.js';
import { receive } from './receive.js';

const RUN = ['looking', 'sending', 'connecting', 'counting', 'copying', 'queued', 'waiting', 'paused'];
const left = s => (!(s > 0) ? '' : s < 60 ? 'less than a minute left' : s < 7200 ? `${plural(Math.round(s / 60), 'minute')} left` : `${plural(Math.round(s / 3600), 'hour')} left`);
const words = names => (names.length > 1 ? `${names[0]} and ${names.length - 1} more` : names[0]);

export function transfersScreen(main) {
  const body = h('div', { class: 'content' });
  main.append(h('header', { class: 'top' }, h('h1', {}, 'Transfers'), btn('Receive files', () => receive(), { ic: 'inbox', cls: 'primary' })), body);
  let dead = false, timer, drawn = '', els = new Map();

  async function read() {
    clearTimeout(timer);
    const [r, c] = await Promise.all([api('/api/app/receives').catch(() => ({ receives: [] })), api('/api/app/copy').catch(() => [])]);
    if (dead) return;
    draw(r.receives, c);
    timer = setTimeout(read, document.hidden ? 15000 : 1500);
  }
  // one shape for a copy between devices and for files someone sends
  const ofCopy = c => ({ id: 'c' + c.id, state: c.state === 'copying' ? 'sending' : c.state, dir: c.files > 1, name: base(c.to.path), line: `From ${nameOf(c.from.device || here().id)} to ${base(parent(c.to.path)) || base(c.to.path)} on ${nameOf(c.to.device || here().id)}`,
    bytes: c.total, done: c.done, files: c.files, files_done: c.files_done, speed: c.speed, link: c.link, away: c.away, error: c.error, ended: c.ended, to: fileHref(c.to.device || here().id, parent(c.to.path)),
    act: a => (a === 'stop' || a === 'forget' ? api('/api/app/copy/' + c.id, { method: 'DELETE' }) : post('/api/app/copy/' + c.id, { action: a })) });
  const ofGift = (r, t) => ({ id: r.id + t.id, state: t.state, dir: true, name: t.saved?.length ? words(t.saved) : r.label, line: `From ${t.who} to ${base(r.path)} on ${nameOf(r.device)}`,
    bytes: t.bytes, done: t.bytes_done, files: t.files, files_done: t.files_done, speed: t.speed, link: t.link, ended: t.state === 'done' ? t.updated : 0, to: fileHref(r.device, r.path),
    act: a => post(peerURL(r.device, `receives/${r.id}/transfers/${t.id}`), { action: a }) });

  const pace = x => (x.state === 'paused' ? `Paused at ${size(x.done)} of ${size(x.bytes)}` : x.state === 'waiting' ? (x.away ? `Waiting for ${nameOf(x.away)}, ${size(x.done)} of ${size(x.bytes)} are there` : `Waiting for the sender, ${size(x.done)} of ${size(x.bytes)} are there`)
    : x.state === 'counting' || x.state === 'queued' ? 'Starting' : [`${size(x.done)} of ${size(x.bytes)}`, x.speed > 0 && `${size(x.speed)}/s`, left((x.bytes - x.done) / x.speed)].filter(Boolean).join(', '));
  const way = x => (x.link === 'relay' ? `Through ${CONNECT}, no direct way was found` : '');
  function running(x) {
    let r = els.get(x.id);
    if (r?.state !== x.state) {
      const does = a => () => x.act(a).then(read, e => toast(e.message));
      const p = h('progress', { 'aria-label': `${x.name} progress` }), note = h('span', { class: 'note num' }), pct = h('b', { class: 'num pct' });
      r = { state: x.state, p, note, pct, el: h('div', { class: 'row job' }, icon(x.dir ? 'folder' : 'file', 'lead'),
        h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, x.name), h('span', { class: 'note' }, x.line), p, note, way(x) && h('span', { class: 'note' }, way(x))), pct,
        x.state === 'paused' ? iconBtn('play', `Go on with ${x.name}`, does('resume'), { cls: 'plain' }) : iconBtn('pause', `Pause ${x.name}`, does('pause'), { cls: 'plain' }),
        iconBtn('x', `Stop ${x.name}`, does('stop'), { cls: 'plain' })) };
      els.set(x.id, r);
    }
    r.p.max = x.bytes || 1; r.p.value = x.done; r.note.textContent = pace(x); r.pct.textContent = x.bytes ? `${Math.floor(100 * x.done / x.bytes)}%` : '';
    return r.el;
  }
  const ended = x => h('div', { class: 'row' }, icon(x.dir ? 'folder' : 'file', 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, x.name), h('span', { class: 'note' }, x.line), x.error ? h('span', { class: 'note bad' }, icon('warn'), x.error) : h('span', { class: 'note num' }, x.state === 'done' ? `${plural(x.files, 'file')}, ${size(x.bytes)}, ${ago(x.ended)}` : 'Stopped')),
    h('a', { class: 'btn', href: x.to }, 'Show'), iconBtn('x', `Take ${x.name} off the list`, () => x.act('forget').then(read, e => toast(e.message)), { cls: 'plain' }));
  function draw(receives, copies) {
    const all = [...receives.flatMap(r => r.transfers.map(t => ofGift(r, t))), ...copies.map(ofCopy)];
    const now = all.filter(x => RUN.includes(x.state)), over = all.filter(x => !RUN.includes(x.state)).sort((a, b) => b.ended - a.ended);
    const open = receives.filter(r => r.state === 'active');
    const rows = now.map(running), key = JSON.stringify([now.map(x => x.id + x.state), over.map(x => x.id + x.state), open.map(r => [r.id, r.label, r.received])]);
    if (key === drawn) return;
    drawn = key;
    put(body, !all.length && !open.length && empty('Nothing is on its way', '', btn('Receive files', () => receive(), { ic: 'inbox', cls: 'primary' })),
      now.length > 0 && h('section', { class: 'group' }, h('h2', {}, 'On the way'), h('div', { class: 'section' }, rows)),
      open.length > 0 && h('section', { class: 'group' }, h('h2', {}, 'Waiting for files'), h('div', { class: 'section' }, open.map(r => h('a', { class: 'row', href: href('links', [r.device, r.id]) }, h('span', { class: 'pic' }, icon('inbox')),
        h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, r.label), h('span', { class: 'note' }, `Into ${base(r.path)} on ${nameOf(r.device)}`)), h('span', { class: 'visits num' }, r.expires ? `Until ${when(r.expires).split(',')[0]}` : 'No end'), icon('chevron', 'go'))))),
      over.length > 0 && h('section', { class: 'group' }, h('h2', {}, 'Done'), h('div', { class: 'section' }, over.map(ended))));
  }
  const wait = setTimeout(() => !drawn && !dead && put(body, loading()), 250);
  return { show: () => read().finally(() => clearTimeout(wait)), leave() { dead = true; clearTimeout(timer); } };
}
