// Links: everything that is shared right now, on every device, and who opened it.
import { h, put, icon, api, peerURL, empty, loading, when, plural, base, parent, btn, cap } from './util.js';
import { devices, device, reachable, nameOf, go, href, fileHref } from './state.js';
import { linkView, visits, ends } from './share.js';
import { split } from './split.js';

const KINDS = { view: 'Opened', download: 'Downloaded', zip: 'Downloaded as zip', upload: 'Added a file', incomplete: 'Files arrived incomplete', 'password-fail': 'Wrong password' };
const STATES = { expired: 'Ended', revoked: 'Turned off', 'used-up': 'Download limit reached', missing: 'The file is gone', unavailable: 'Not available' };
let all = null; // [{dev, s, ev}] kept so coming back is instant

export function linksScreen(main) {
  const head = h('header', { class: 'top' }, h('h1', {}, 'Links')), body = h('div', { class: 'content' });
  main.append(head, body);
  const sp = split(body, { view: 'links' });
  let away = [], sel, dead = false, seen = '';

  async function read() {
    const t = !all && setTimeout(() => !all && sp.list(loading()), 250);
    const up = devices().filter(reachable);
    away = devices().filter(d => !reachable(d) && d.kind !== 'web');
    const failed = [];
    const got = await Promise.all(up.map(async d => {
      try { return (await api(peerURL(d.id, 'shares'))).map(s => ({ dev: d.id, s })); } catch (x) { if (x.away) away.push(d); else failed.push(d); return (all || []).filter(r => r.dev === d.id); }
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
  const summary = r => {
    if (!r.ev) return r.s.downloads ? plural(r.s.downloads, 'download') : '';
    const { opened, downloads } = visits(r.ev);
    return opened || downloads ? `${plural(opened, 'visit')}, ${plural(downloads, 'download')}` : 'Not opened yet';
  };
  const item = r => h('a', { class: 'row link-row', href: href('links', [r.dev, r.s.id]), 'data-id': r.s.id, 'aria-current': sel === r.s.id ? 'true' : null }, icon(r.s.dir ? 'folder' : 'link', 'lead'),
    h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, r.s.label || base(r.s.path)), h('span', { class: 'note' }, r.s.state === 'active' ? `${nameOf(r.dev)}. ${ends(r.s)}` : `${nameOf(r.dev)}. ${STATES[r.s.state] || 'Not working'}`)),
    r.s.state === 'active' && h('span', { class: 'num visits' }, summary(r)), icon('chevron', 'go'));

  function draw(failed = []) {
    const live = all.filter(r => r.s.state === 'active'), over = all.filter(r => r.s.state !== 'active').slice(0, 30);
    const miss = [...new Set(away)];
    sp.list(
      miss.length > 0 && h('p', { class: 'missing' }, icon('warn'), h('span', {}, `Links on ${miss.map(d => d.name).join(', ')} aren\u2019t listed and don\u2019t open, because ${miss.length === 1 ? 'it\u2019s' : 'they\u2019re'} not reachable right now.`)),
      failed.length > 0 && h('p', { class: 'missing' }, icon('warn'), h('span', {}, `Links on ${failed.map(d => d.name).join(', ')} couldn\u2019t be read.`)),
      live.length ? h('section', { class: 'group' }, h('h2', {}, 'On'), h('div', { class: 'section' }, live.map(item)))
        : empty('No links are on', 'Open the actions of any file or folder and choose Share link.', btn('Show files', () => go(href('files')), { cls: 'primary' })),
      over.length > 0 && h('section', { class: 'group' }, h('h2', {}, 'Off'), h('div', { class: 'section' }, over.map(item))));
    pick();
  }
  function pick() {
    if (!all) return;
    let r = all.find(x => x.s.id === sel);
    if (!r && sp.wide()) r = all.find(x => x.s.state === 'active');
    sp.mark(r?.s.id);
    if (!r) { seen = ''; sp.detail(sel ? empty('This link isn\u2019t here any more') : null, 'Links'); return; }
    const key = r.s.id + r.s.state + (r.ev?.length ?? '');
    if (key === seen && sp.has()) return; // don't pull a field away from someone typing in it
    seen = key;
    sp.detail(detail(r), 'Links');
  }
  function detail(r) {
    const s = r.s, on = s.state === 'active';
    const name = s.label || base(s.path);
    return h('div', {},
      h('h2', { class: 'd-title', tabindex: -1 }, name),
      h('p', { class: 'fine' }, h('a', { href: s.dir ? fileHref(r.dev, s.path) : fileHref(r.dev, parent(s.path)) }, `${nameOf(r.dev)} / ${(s.dir ? s.path : parent(s.path)).replaceAll('/', ' / ')}`)),
      on && device(r.dev) ? h('div', { class: 'section pad' }, linkView(r.dev, s, { onoff: () => {}, changed: x => { if (x) { r.s = { ...x, state: x.state || 'active' }; seen = r.s.id + r.s.state + (r.ev?.length ?? ''); } else { seen = ''; read(); } } }))
        : h('div', { class: 'section' }, h('div', { class: 'row' }, h('span', { class: 'row-text' }, STATES[s.state] || 'Not working'), s.state === 'revoked' && btn('Turn on again', async () => { await api(peerURL(r.dev, 'shares/' + s.id), { method: 'PATCH', body: { revoked: false } }).catch(() => {}); seen = ''; read(); }))),
      h('h2', {}, 'Visits'),
      h('div', { class: 'section' }, r.ev?.length ? r.ev.slice(0, 50).map(e => h('div', { class: 'row' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, KINDS[e.kind] || cap(e.kind)), h('span', { class: 'note' }, [e.ip && `From ${e.ip}`, e.detail].filter(Boolean).join(', '))), h('span', { class: 'num note' }, when(e.ts))))
        : h('div', { class: 'row' }, h('span', { class: 'note' }, r.ev === null ? 'The visits couldn\u2019t be read.' : r.ev ? 'Nobody has opened it yet.' : 'Loading'))));
  }
  return {
    show(r) { sel = r.parts[1]; if (all) draw(); if (!all || !this.once) { this.once = true; read(); } else if (sel) { const x = all.find(y => y.s.id === sel); if (x && x.ev === undefined) api(peerURL(x.dev, `shares/${x.s.id}/events`, { limit: 200 })).then(ev => { x.ev = ev; pick(); }, () => { x.ev = null; pick(); }); } },
    update() { const k = devices().map(d => d.id + reachable(d)).join(); if (k !== this.k) { this.k = k; if (this.once) read(); } },
    leave() { dead = true; sp.leave(); },
  };
}
