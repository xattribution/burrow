// Links: everything that is shared right now, on every device, and who opened it.
import { h, put, icon, api, peerURL, empty, when, plural, base, parent, btn, cap, segmented, shortDate, iconBtn, toast, confirm, dialog } from './util.js';
import { S, devices, device, here, reachable, offers, carrier, nameOf, go, href, fileHref } from './state.js';
import { contents } from './shared.js';
import { linkView, visits, ends, limits } from './share.js';
import { split } from './split.js';
import { thumb, skeleton } from './list.js';
import { receive } from './receive.js';
import { M, onMoves, watch } from './moves.js';
import { giftList } from './transfers.js';

const KINDS = { view: 'Opened', download: 'Downloaded', zip: 'Downloaded as zip', upload: 'Added a file', incomplete: 'Files arrived incomplete', 'password-fail': 'Wrong password', refused: 'Not on the list', mailed: 'Link emailed', 'mail-failed': 'Email not sent' };
const STATES = { expired: 'Ended', revoked: 'Turned off', 'used-up': 'Download limit reached', missing: 'The file is gone', unavailable: 'Not available' };
let all = null; // [{dev, s, ev}] kept so coming back is instant

export function linksScreen(main) {
  const head = h('header', { class: 'top' }, h('h1', {}, 'Links'), btn('Receive files', () => receive(), { ic: 'inbox' })), body = h('div', { class: 'content' });
  main.append(head, body);
  const sp = split(body, { view: 'links' });
  let away = [], gifts = null, sel, dead = false, seen = '', only = '';

  async function read() {
    const t = !all && setTimeout(() => !all && sp.list(skeleton()), 250);
    const up = devices().filter(d => offers(d) && reachable(d));
    away = devices().filter(d => offers(d) && !reachable(d));
    const failed = [];
    const got = await Promise.all(up.map(async d => {
      try {
        // links that take files have a list of their own, which a device with an older version lacks
        const [ss, rs] = await Promise.all([api(peerURL(d.id, 'shares')), api(peerURL(d.id, 'receives')).then(v => v.receives.map(({ transfers, ...s }) => s), x => { if (x.away) throw x; return []; }), limits(d.id)]);
        return [...ss, ...rs].sort((a, b) => b.created - a.created).map(s => ({ dev: d.id, s }));
      } catch (x) { if (x.away) away.push(d); else failed.push(d); return (all || []).filter(r => r.dev === d.id); }
    }));
    clearTimeout(t);
    if (dead) return;
    const old = new Map((all || []).map(r => [r.dev + r.s.id, r.ev]));
    all = got.flat().map(r => ({ ...r, ev: old.get(r.dev + r.s.id) }));
    draw(failed);
    // visits are a separate question for each link; the list doesn't wait for them
    const todo = all.filter(r => r.s.state === 'active');
    await Promise.all([0, 1, 2, 3].map(async () => { for (let r; (r = todo.shift()) && !dead;) try { r.ev = await api(peerURL(r.dev, `shares/${r.s.id}/events`, { limit: 2000 })); } catch { r.ev = r.ev || null; } }));
    if (!dead) draw(failed);
  }
  const recv = r => r.s.mode === 'receive' || r.s.mode === 'drop';
  const summary = r => {
    const got = r.s.received || (M.receives || []).find(x => x.id === r.s.id)?.received;
    if (recv(r)) return got ? `${plural(got, 'file')} arrived` : 'Nothing yet';
    if (!r.ev) return r.s.downloads ? plural(r.s.downloads, 'download') : '';
    const { opened, downloads } = visits(r.ev);
    return opened || downloads ? [h('span', {}, plural(opened, 'visit')), downloads > 0 && [', ', h('span', {}, plural(downloads, 'download'))]] : 'Not opened yet';
  };
  const on = r => r.s.on_device || r.dev; // where the file is
  const pic = r => (recv(r) ? h('span', { class: 'pic' }, icon('inbox')) : r.s.mode === 'collection' ? h('span', { class: 'pic k-folder' }, icon('folder')) : thumb(on(r), { path: r.s.path, name: base(r.s.path), dir: r.s.dir, ext: r.s.dir ? '' : base(r.s.path).split('.').pop().toLowerCase(), kind: r.s.kind || 'doc', mtime: r.s.created }));
  const item = r => h('a', { class: 'row link-row', href: href('links', [r.dev, r.s.id]), 'data-id': r.s.id, 'aria-current': sel === r.s.id ? 'true' : null }, pic(r),
    h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, r.s.label || base(r.s.path)), h('span', { class: 'note' }, r.s.waiting ? `Waits for ${nameOf(on(r))}` : r.s.mode === 'collection' ? `${plural(r.s.items || 0, 'item')} on ${nameOf(r.dev)}` : `${recv(r) ? 'Into' : 'From'} ${recv(r) ? base(r.s.path) : base(parent(r.s.path)) || base(r.s.path)} on ${nameOf(on(r))}${r.s.owner && S.state.host && r.s.owner !== S.state.host.user ? `, by ${r.s.owner}` : ''}`)),
    r.s.state === 'active' && h('span', { class: 'num visits' }, summary(r)),
    h('span', { class: 'num visits until' }, r.s.state !== 'active' ? STATES[r.s.state] || 'Not working' : r.s.expires ? `Until ${shortDate(r.s.expires)}` : 'No end'), icon('chevron', 'go'));

  function draw(failed = []) {
    const some = all.filter(r => !only || (only === 'in') === recv(r));
    const live = some.filter(r => r.s.state === 'active'), over = some.filter(r => r.s.state !== 'active').slice(0, 30);
    const miss = [...new Set(away)];
    sp.list(
      all.some(recv) && h('div', { class: 'toolbar' }, segmented('Show', [['', 'All'], ['out', 'Sharing'], ['in', 'Receiving']], only, v => { only = v; draw(failed); })),
      failed.length > 0 && h('p', { class: 'missing' }, icon('warn'), h('span', {}, `Links on ${failed.map(d => d.name).join(', ')} couldn\u2019t be read.`)),
      live.length ? h('section', { class: 'group' }, over.length > 0 && h('h2', {}, 'On'), h('div', { class: 'section' }, live.map(item)))
        : empty('No links are on', '', btn('Show files', () => go(href('files')), { cls: 'primary' })),
      over.length > 0 && h('section', { class: 'group' }, h('h2', {}, 'Off'), h('div', { class: 'section' }, over.map(item))),
      miss.filter(d => !carrier() || all.some(r => r.dev === d.id)).map(d => h('p', { class: 'missing' }, `${d.name} is offline, so its links don\u2019t open.`)));
    pick();
  }
  function pick() {
    if (!all) return;
    const r = all.find(x => x.s.id === sel);
    sp.mark(r?.s.id);
    if (!r) { seen = ''; sp.detail(sel ? empty('This link isn\u2019t here any more') : null, 'Links'); return; }
    const key = r.s.id + r.s.state + (r.s.copy || '') + !!r.s.waiting + (r.ev?.length ?? '');
    if (key === seen && sp.has()) return; // don't pull a field away from someone typing in it
    seen = key;
    sp.detail(detail(r), 'Links');
  }
  const change = async (r, body) => { try { await api(peerURL(r.dev, 'shares/' + r.s.id), { method: 'PATCH', body }); } catch (x) { toast(x.message); } seen = ''; read(); };
  async function gone(r) {
    // a shared folder and an older upload link have a folder of their own for what was sent
    const own = r.s.mode === 'collection' || r.s.outside, title = `Delete the link ${r.s.label || base(r.s.path)}?`;
    const v = own ? await dialog(title, close => h('div', {}, h('p', {}, 'Its address never works again. Uploads that are deleted can\u2019t be brought back.'), h('div', { class: 'actions' }, btn('Cancel', () => close()), btn('Delete link and uploads', () => close('all'), { cls: 'danger' }), btn('Delete link, keep uploads', () => close('link'), { cls: 'bad' }))), { cls: 'narrow' })
      : await confirm({ title, text: 'Its address never works again. No file is deleted.', action: 'Delete link' });
    if (!v) return;
    try { await api(peerURL(r.dev, 'shares/' + r.s.id) + (v === 'all' ? '?purge=1' : ''), { method: 'DELETE' }); go(href('links'), true); read(); } catch (x) { toast(x.message); }
  }
  function detail(r) {
    gifts = recv(r) ? giftList(() => (M.receives || []).find(x => x.device === r.dev && x.id === r.s.id)) : null;
    const s = r.s, works = s.state === 'active';
    const name = s.label || base(s.path);
    return h('div', {},
      h('header', {}, h('h2', { class: 'd-title', tabindex: -1 }, name), iconBtn('x', 'Close', () => go(href('links')), { cls: 'plain only-wide' })),
      !recv(r) && s.mode !== 'collection' && h('p', { class: 'fine' }, h('a', { href: s.dir ? fileHref(on(r), s.path) : fileHref(on(r), parent(s.path)) }, `${nameOf(on(r))} / ${(s.dir ? s.path : parent(s.path)).replaceAll('/', ' / ')}`)),
      works && device(r.dev) ? h('div', { class: 'section' }, linkView(r.dev, s, { onoff: () => {}, changed: x => { if (x) { r.s = { ...x, state: x.state || 'active' }; seen = r.s.id + r.s.state + (r.s.copy || '') + !!r.s.waiting + (r.ev?.length ?? ''); } else { seen = ''; read(); } } }))
        : h('div', { class: 'section' }, h('div', { class: 'row' }, h('span', { class: 'row-text' }, STATES[s.state] || 'Not working'), ['revoked', 'expired', 'used-up'].includes(s.state) && btn(s.state === 'expired' ? 'Turn on for 7 days' : 'Turn on again', () => change(r, s.state === 'expired' ? { expires_hours: 168 } : s.state === 'used-up' ? { reset_count: true } : { revoked: false })),
          btn('Delete', () => gone(r), { cls: 'danger' }))),
      gifts?.el,
      s.mode === 'collection' && r.dev === here().id && contents(s),
      h('h2', {}, 'Visits'),
      h('div', { class: 'section' }, r.ev?.length ? r.ev.slice(0, 50).map(e => h('div', { class: 'row' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, KINDS[e.kind] || cap(e.kind)), h('span', { class: 'note' }, [e.who, e.ip && `${e.who ? 'from' : 'From'} ${e.ip}`, e.detail].filter(Boolean).join(', '))), h('span', { class: 'num note' }, when(e.ts))))
        : h('div', { class: 'row' }, h('span', { class: 'note' }, r.ev === null ? 'The visits couldn\u2019t be read.' : r.ev ? 'Nobody has opened it yet.' : 'Loading'))));
  }
  addEventListener('links-changed', read);
  const stop = watch(), off = onMoves(() => gifts?.draw());
  return {
    show(r) { sel = r.parts[1]; if (sel && !all) sp.room(); if (all) draw(); if (!all || !this.once) { this.once = true; read(); } else if (sel) { const x = all.find(y => y.s.id === sel); if (x && x.ev === undefined) api(peerURL(x.dev, `shares/${x.s.id}/events`, { limit: 200 })).then(ev => { x.ev = ev; pick(); }, () => { x.ev = null; pick(); }); } },
    update() { const k = devices().filter(offers).map(d => d.id + reachable(d)).join(); if (k !== this.k) { this.k = k; if (this.once) read(); } },
    leave() { dead = true; stop(); off(); removeEventListener('links-changed', read); sp.leave(); },
  };
}
