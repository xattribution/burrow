// Activity: what changed in the folders and who opened the links, day by day. Changes that
// belong together are one line, with the pictures among them.
import { h, put, icon, api, segmented, select, empty, plural, base, parent, when, btn } from './util.js';
import { devices, href, fileHref } from './state.js';
import { thumb, skeleton } from './list.js';
import { entryOf } from './files.js';
import { cache } from './cache.js';

const VERB = { added: 'added', modified: 'changed', deleted: 'deleted' };
const ALONE = ['password-fail', 'refused', 'mailed', 'mail-failed']; // never one line with a visit
const DID = { view: 'opened', download: 'downloaded', zip: 'downloaded as zip', upload: 'got files', incomplete: 'got only a part of the files' };

export function activityScreen(main) {
  const body = h('div', { class: 'content' });
  main.append(h('header', { class: 'top' }, h('h1', {}, 'Activity')), body);
  const me = devices().find(d => d.this)?.id;
  let kind = '', what = '', days = '7', root = '', seq = 0;
  const list = h('div', {});
  const bar = h('div', { class: 'toolbar' }, segmented('Show', [['', 'All'], ['files', 'Files'], ['links', 'Links']], kind, v => { kind = v; read(); }),
    select('Change', [['', 'All changes'], ['added', 'Added'], ['modified', 'Changed'], ['deleted', 'Deleted']], what, v => { what = v; read(); }),
    select('Time', [['1', 'Last 24 hours'], ['7', 'Last 7 days'], ['30', 'Last 30 days'], ['180', 'Last 180 days']], days, v => { days = v; read(); }),
    select('Folder', [['', 'All folders'], ...(cache.get(me, '')?.entries || []).map(e => [e.path, e.name])], root, v => { root = v; read(); }));
  put(body, bar, list);

  async function read() {
    const n = ++seq, wait = setTimeout(() => n === seq && put(list, skeleton()), 250), since = Math.floor(Date.now() / 1000 - days * 86400);
    try {
      const [ch, ev, sh] = await Promise.all([kind === 'links' ? [] : api('/api/changes?' + new URLSearchParams({ since, root, limit: 1000, ...(what && { kind: what }) })), kind === 'files' || root || what ? [] : api('/api/events?limit=500'), Promise.all([api('/api/shares'), api('/api/app/receives?here=1').then(v => v.receives, () => [])]).then(x => x.flat())]);
      if (n !== seq) return;
      const names = new Map(sh.map(s => [s.id, s]));
      const all = [...group(ch), ...visits(ev.filter(e => e.ts > since), names)].sort((a, b) => b.ts - a.ts);
      const by = new Map();
      for (const x of all) { const d = when(x.ts).split(', ')[0]; if (!by.has(d)) by.set(d, []); by.get(d).push(x); }
      put(list, !all.length ? empty('Nothing happened in this time') : [...by].map(([d, xs]) => h('section', { class: 'group' }, h('h2', {}, d[0].toUpperCase() + d.slice(1)), h('div', { class: 'section' }, xs.map(x => (x.e ? visit(x) : change(x)))))));
    } catch (x) { if (n === seq) put(list, empty('This couldn\u2019t be read', x.message, btn('Try again', read, { cls: 'primary' }))); } finally { clearTimeout(wait); }
  }
  // what the same thing happened to in one folder, close together
  function group(rows) {
    // a folder that came with files in it is told by its files
    const full = new Set(rows.filter(c => c.kind === 'added').map(c => parent(c.path))), out = [];
    for (const c of rows.filter(c => !(c.dir && c.kind === 'added' && full.has(c.path))).sort((a, b) => b.ts - a.ts)) {
      const g = out.find(x => x.kind === c.kind && x.dir === parent(c.path) && x.last - c.ts < 5400);
      if (g) { g.items.push(c); g.last = c.ts; } else out.push({ ts: c.ts, last: c.ts, kind: c.kind, dir: parent(c.path), items: [c] });
    }
    return out;
  }
  // one person at one link, close together
  function visits(rows, names) {
    const out = [];
    for (const e of [...rows].sort((a, b) => b.ts - a.ts)) {
      const g = out.find(x => x.e.share === e.share && x.e.ip === e.ip && (x.e.who === e.who || e.kind === 'mailed') && (x.e.kind === e.kind || !ALONE.includes(x.e.kind) && !ALONE.includes(e.kind)) && x.last - e.ts < 5400);
      if (g) { g.last = e.ts; if (!g.did.includes(e.kind)) g.did.unshift(e.kind); g.who.add(e.who); } else out.push({ ts: e.ts, last: e.ts, e, did: [e.kind], who: new Set([e.who]), s: names.get(e.share) });
    }
    return out;
  }
  const time = ts => h('span', { class: 'visits num' }, when(ts).split(', ')[1]);
  function change(g) {
    const one = g.items.length === 1 && g.items[0], es = g.items.map(entryOf), pics = es.filter(e => e.kind === 'image').slice(0, 7);
    const to = one && g.kind !== 'deleted' ? fileHref(me, g.dir, { see: base(one.path) }) : fileHref(me, g.dir);
    return h('a', { class: 'row act-row', href: to }, one ? thumb(me, g.kind === 'deleted' ? { ...es[0], ext: '', kind: es[0].kind } : es[0]) : h('span', { class: 'pic k-folder' }, icon('folder')),
      h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, one ? `${es[0].name} ${VERB[g.kind]}` : `${plural(g.items.length, 'file')} ${VERB[g.kind]}`), h('span', { class: 'note' }, `In ${g.dir.replaceAll('/', ' / ')}`),
        !one && g.kind !== 'deleted' && pics.length > 1 && h('span', { class: 'pics' }, pics.map(e => thumb(me, e)))), time(g.ts));
  }
  const about = (e, s) => { const n = s?.label || 'a link that is gone'; return { 'password-fail': `Wrong password for ${n}`, refused: `Someone not on the list tried ${n}`, mailed: `Emailed ${n}`, 'mail-failed': `Couldn\u2019t email ${n}` }[e.kind]; };
  const visit = ({ e, s, ts, did, who }) => h('a', { class: 'row act-row', href: href('links', [me, e.share]) }, h('span', { class: 'pic' }, icon(['password-fail', 'refused'].includes(e.kind) ? 'lock' : ['receive', 'drop'].includes(s?.mode) ? 'inbox' : 'link')),
    h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, about(e, s) || `${s?.label || 'A link that is gone'} ${did.map(k => DID[k] || k).join(' and ')}`), h('span', { class: 'note' }, [e.kind === 'mailed' ? `To ${[...who].slice(0, 3).join(', ')}${who.size > 3 ? ` and ${who.size - 3} more` : ''}` : e.who, e.ip && `${e.who ? 'from' : 'Link, from'} ${e.ip}`, e.detail].filter(Boolean).join(', '))), time(ts));
  return { show: read, leave() { seq++; } };
}
