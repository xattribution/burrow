// What an AI may do: its two abilities, Files and Drop-off, and the folders. The same on the
// page where an AI that signs in is let in, for a new key, and later for each of them.
import { h, put, icon, btn, row, toggle, api, base, plural, size, peerURL, kindOf } from './util.js';
import { S, here, devices, device, reachable, linkWords, nameOf } from './state.js';
import { cache, load } from './cache.js';

const READ = 1, CHANGE = 2, SEP = '\n', STEP = 200;
const phone = d => ['android', 'ios', 'web'].includes(d.kind);
const within = (p, f) => f === '' || p === f || p.startsWith(f + '/');
const on = m => m === 'on' || m === 'ask';
const COPY = 'share_with_agents'; // comes with both abilities, by the server's own rule

let tools = null;
export const readTools = async () => { tools ||= await api('/api/tokens/tools'); return tools; };
const inGroup = g => (tools || []).filter(t => t.group === g && t.name !== COPY);

// picksOf turns a scope into what is ticked: device and path, to 1 (read) or 2 (change too).
function picksOf(sc) {
  const m = new Map();
  if (!sc) return m;
  const me = here().id, edits = inGroup('edit').some(t => on(sc.tools?.[t.name])), put1 = (dev, path, v) => m.set(dev + SEP + path, v);
  if (!sc.none_here) {
    if (!sc.folders?.length) put1(me, '', edits && !sc.change ? CHANGE : READ);
    for (const f of sc.folders || []) put1(me, f, edits && (!sc.change || sc.change.includes(f)) ? CHANGE : READ);
    if (edits) for (const f of sc.change || []) put1(me, f, CHANGE);
  }
  for (const [dev, l] of Object.entries(sc.devices || {})) for (const f of l) put1(dev, f, READ);
  if (edits) for (const [dev, l] of Object.entries(sc.device_change || {})) for (const f of l) put1(dev, f, CHANGE);
  return m;
}
const split = k => { const i = k.indexOf(SEP); return [k.slice(0, i), k.slice(i + 1)]; };

// canWords says what is ticked: "Can read the folder Taxes on Atlas and use the drop-off"
function say(picks, drop, copies) {
  const by = new Map();
  for (const [k, v] of picks) { const [dev, path] = split(k), o = by.get(dev) || by.set(dev, { r: [], c: [], all: 0 }).get(dev); if (!path) o.all = v; else (v === CHANGE ? o.c : o.r).push(path); }
  const n = l => (l.length === 1 ? `the folder ${base(l[0])}` : plural(l.length, 'folder')), parts = [];
  for (const [dev, { r, c, all }] of by) {
    const at = ` on ${nameOf(dev)}`;
    if (all) parts.push(`${all === CHANGE ? 'read and change' : 'read'} every folder${all === READ && c.length ? ` and change ${n(c)}` : ''}${at}`);
    else if (r.length && c.length) parts.push(`read ${n(r)} and change ${n(c)}${at}`);
    else parts.push(`${c.length ? 'read and change' : 'read'} ${n(r.length ? r : c)}${at}`);
  }
  if (drop) parts.push('use the drop-off');
  else if (copies && picks.size) parts.push('leave copies in the drop-off');
  return parts.length < 2 ? parts[0] || '' : `${parts.slice(0, -1).join(', ')} and ${parts.at(-1)}`;
}
// from before the two were one: a key that only puts copies of its files there
const copies = sc => !!sc && !sc.dropoff && !sc.none_here && on(sc.tools?.[COPY]);
export const canWords = sc => { const s = say(picksOf(sc), sc.dropoff, copies(sc)); return s ? 'Can ' + s : 'Can\u2019t do anything'; };

export const dropWords = d => `Files AIs leave for each other or for you, deleted after ${d.hours === 1 ? 'an hour' : `${d.hours} hours`} at most. Nothing in your folders. Up to ${size(d.space).replace('.0 ', ' ')}.`;

// Each device is asked once whether its person lets AIs change files there.
const allows = new Map();
const mayChange = dev => { if (dev === here().id) return Promise.resolve(true); if (!allows.has(dev)) allows.set(dev, api(peerURL(dev, 'ai-change')).then(v => v.allowed, () => false)); return allows.get(dev); };
export const askAgain = () => allows.clear();

// access: drop is { hours, space } where there is a drop-off. files: false where the server has
// them off, only: nothing but the drop-off is asked for. all: a key can also have every folder of this device. name() is for the sentence.
export function access({ scope, drop, files = true, all = false, only = false, name = () => 'It', onchange }) {
  const picks = picksOf(scope), old = scope || null, lit = new Set(); // rows on the page, to be painted again
  const groupOf = g => inGroup(g).map(t => old?.tools?.[t.name]).filter(on), had = { edit: groupOf('edit'), share: groupOf('share') };
  let useFiles = files && (!old || picks.size > 0), useDrop = !!drop && (old ? !!old.dropoff : true), links = had.share.length > 0;
  let ask = !(had.edit.length + had.share.length) || [...had.edit, ...had.share].includes('ask');
  const line = h('p', { class: 'can', 'aria-live': 'polite' });

  const get = (dev, path) => picks.get(dev + SEP + path) || 0;
  const above = (dev, path) => { let v = 0; for (let p = path; p; ) { p = p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : ''; v = Math.max(v, get(dev, p)); } return v; };
  const below = (dev, path) => [...picks.keys()].map(split).filter(([d, p]) => d === dev && p !== path && within(p, path)).map(([, p]) => p);
  function set(dev, path, v) {
    const k = dev + SEP + path;
    picks.delete(k);
    if (v > above(dev, path)) picks.set(k, v);
    for (const p of below(dev, path)) if (get(dev, p) <= v) picks.delete(dev + SEP + p); // this covers it now
    chosen();
  }
  function paint() {
    for (const r of lit) r.paint();
    const mine = [...picks.keys()].some(k => split(k)[0] === here().id);
    linkBox.disabled = !mine; linkBox.checked = links && mine;
    askBox.disabled = !(linkBox.checked || [...picks.values()].includes(CHANGE)); askBox.checked = ask && !askBox.disabled;
    const s = say(useFiles ? picks : new Map(), useDrop, copies(old));
    put(line, s ? `${name() || 'It'} can ${s}.` : '');
  }

  const chosen = () => { paint(); onchange?.(); };

  // ---- the tree ----
  // item is one folder, or a device. inside() gives what is in it, when it is first opened.
  function item(it) {
    const { dev, path, label, ic, depth, change, open, tick = true } = it;
    const kids = h('ul', { hidden: true, role: 'group' }), sub = h('span', { class: 'note' }, it.note);
    const box = (v, word) => h('label', { class: 'may' }, h('input', { type: 'checkbox', class: 'check', tabindex: -1, 'aria-label': `${word} ${label}`, onchange: e => set(dev, path, e.target.checked ? v : v === CHANGE ? READ : 0) }));
    const a = tick && box(READ, 'Read'), b = tick && change && box(CHANGE, 'Change');
    const head = h('button', { type: 'button', class: 'fold-line', 'aria-expanded': open ? 'false' : null, tabindex: -1, onclick: () => flip() }, icon('chevron', open ? 'go' : 'go none'), icon(ic || 'folder', 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, label), sub));
    const el = h('li', {}, h('div', { class: 'leafrow' }, head, a || h('span', { class: 'may' }), b || h('span', { class: 'may' })), kids);
    el.style.setProperty('--depth', depth);
    let read = false;
    async function flip(want = kids.hidden) {
      if (!open) return;
      kids.hidden = !want; head.setAttribute('aria-expanded', String(want)); me.paint();
      if (!want || read) return;
      read = true;
      const t = setTimeout(() => put(kids, h('li', { class: 'none' }, 'Loading')), 200);
      try { fill(kids, await open()); } catch (x) { read = false; put(kids, h('li', { class: 'none' }, x.message, btn('Try again', () => flip(true), { cls: 'plain' }))); } finally { clearTimeout(t); }
    }
    const me = { el, paint() {
      if (!el.isConnected) return;
      const own = get(dev, path), top = above(dev, path), v = Math.max(own, top), in1 = v ? [] : below(dev, path);
      if (a) { const i = a.firstChild; i.checked = v >= READ; i.disabled = top >= READ; i.indeterminate = !v && in1.length > 0; }
      if (b) { const i = b.firstChild; i.checked = v >= CHANGE; i.disabled = top >= CHANGE; }
      const names = in1.map(p => base(p));
      const fixed = it.fixed && !(kids.hidden && names.length); // closed, it says what is ticked inside
      sub.classList.toggle('whole', !!fixed);
      put(sub, fixed ? it.fixed : !path && own ? 'Every folder, new ones too' : names.length ? `${names.slice(0, 2).join(', ')}${names.length > 2 ? ` and ${names.length - 2} more` : ''}` : it.note || null);
    } };
    lit.add(me);
    el.flip = flip;
    return el;
  }
  function fill(ul, list, from = 0) {
    if (!from) put(ul, !list.length && h('li', { class: 'none' }, 'No folders in here'));
    ul.append(...list.slice(from, from + STEP).map(item));
    if (list.length > from + STEP) { const li = h('li', { class: 'none' }, btn(`Show ${Math.min(STEP, list.length - from - STEP)} more`, () => { li.remove(); fill(ul, list, from + STEP); ul.children[from + STEP]?.querySelector('button').focus(); }, { cls: 'plain' })); ul.append(li); }
    paint(); one();
  }
  const folder = (dev, change, depth) => async path => {
    const v = cache.get(dev, path) || await load(dev, path), ok = path ? v.canWrite : null;
    return v.entries.filter(e => e.dir).map(e => { const can = change && (ok ?? (!v.writable || v.writable.includes(e.name))); return { dev, path: e.path, label: e.name, depth, change: can, open: () => folder(dev, can, depth + 1)(e.path) }; });
  };
  function deviceItem(d) {
    const kept = () => below(d.id, '').map(p => ({ dev: d.id, path: p, label: base(p), note: p.includes('/') ? p : '', depth: 1, change: get(d.id, p) === CHANGE }));
    const o = { dev: d.id, path: '', label: d.name, ic: kindOf(d.kind).icon, depth: 0, tick: d.this && all, change: true, note: d.this ? '' : reachable(d) ? '' : linkWords(d), open: async () => {
      if (!reachable(d)) { const k = kept(); if (!k.length) throw new Error(`${linkWords(d)}. Its folders can be ticked when it can be reached.`); return k; }
      const may = await mayChange(d.id);
      if (!may) o.fixed = 'Only reading, until changes are allowed on the device itself';
      return folder(d.id, may, 1)('');
    } };
    return o;
  }
  const tree = h('ul', { class: 'tree', 'aria-label': 'Folders', onkeydown: keys, onfocusin: e => one(e.target) });
  const rows = () => [...tree.querySelectorAll('.leafrow')].filter(r => r.offsetParent);
  // one row can be reached with Tab; the arrows go from there
  function one(at) {
    const r = at?.closest?.('.leafrow') || tree.querySelector('.leafrow [tabindex="0"]')?.closest('.leafrow') || tree.querySelector('.leafrow');
    if (!r) return;
    for (const x of tree.querySelectorAll('[tabindex="0"]')) if (!r.contains(x)) x.tabIndex = -1;
    for (const x of r.querySelectorAll('button, input')) x.tabIndex = 0;
  }
  function keys(e) {
    const r = e.target.closest('.leafrow'), head = r?.querySelector('.fold-line'), li = r?.parentElement;
    if (!r || e.altKey || e.ctrlKey || e.metaKey) return;
    const all1 = rows(), i = all1.indexOf(r), nth = [...r.querySelectorAll('button, input')].indexOf(e.target);
    const go = to => { if (!to) return; const l = [...to.querySelectorAll('button, input')]; one(to); (l[nth] && !l[nth].disabled ? l[nth] : l[0]).focus(); };
    if (e.key === 'ArrowDown') go(all1[i + 1]); else if (e.key === 'ArrowUp') go(all1[i - 1]);
    else if (e.key === 'ArrowRight' && head.getAttribute('aria-expanded') === 'false') li.flip(true);
    else if (e.key === 'ArrowLeft') { if (head.getAttribute('aria-expanded') === 'true') li.flip(false); else go(li.parentElement.closest('li')?.querySelector('.leafrow')); }
    else return;
    e.preventDefault();
  }
  let seq = 0, wait;
  const find = h('input', { type: 'search', placeholder: 'Find a folder', 'aria-label': 'Find a folder', autocomplete: 'off', spellcheck: 'false', oninput: () => { clearTimeout(wait); wait = setTimeout(search, 160); }, onkeydown: e => { if (e.key === 'Enter') e.preventDefault(); } });
  function plain() {
    lit.clear();
    const l = devices().filter(d => d.this || !phone(d));
    for (const dev of new Set([...picks.keys()].map(k => split(k)[0]))) if (!device(dev)) l.push({ id: dev, name: nameOf(dev), kind: '', online: false, link: 'offline' });
    put(tree, l.map(d => item(deviceItem(d))));
    [...tree.children].forEach((el, i) => { if (l[i].this && !old) el.flip(true); });
    paint(); one();
  }
  async function search() {
    const q = find.value.trim(), n = ++seq;
    if (!q) { plain(); return; }
    try {
      const v = await api('/api/app/search?' + new URLSearchParams({ q, kind: 'folder' })), got = v.results.filter(r => r.dir && base(r.path).toLowerCase().includes(q.toLowerCase()));
      const may = new Map(await Promise.all([...new Set(got.map(r => r.device))].map(async d => [d, await mayChange(d)])));
      if (n !== seq) return;
      lit.clear();
      fill(tree, got.map(r => ({ dev: r.device, path: r.path, label: r.name || base(r.path), note: [nameOf(r.device), ...r.path.split('/').slice(0, -1)].join(' / '), depth: 0, change: may.get(r.device) })));
      if (!got.length) put(tree, h('li', { class: 'none' }, 'No folder has that name'));
    } catch (x) { if (n === seq) put(tree, h('li', { class: 'none' }, x.message)); }
  }

  // ---- around it ----
  const linkBox = toggle(links, x => { links = x; chosen(); }, { 'aria-label': 'Make links' }), askBox = toggle(ask, x => { ask = x; onchange?.(); }, { 'aria-label': 'Ask before each change or link' });
  const inner = h('div', { class: 'files-in', hidden: !useFiles }, h('label', { class: 'search' }, icon('search'), find),
    h('div', { class: 'tree-head', 'aria-hidden': 'true' }, h('span', {}, 'Read'), h('span', {}, 'Change')), tree,
    h('div', { class: 'section' }, row('Make links', linkBox, { note: 'Web links to these files, for people' }), row('Ask before each change or link', askBox)));
  const el = h('div', { class: 'access' },
    drop && h('div', { class: 'ability' }, row('Drop-off', drop.off ? h('span', { class: 'value' }, 'Off on this server') : !only && toggle(useDrop, x => { useDrop = x; chosen(); }, { 'aria-label': 'Drop-off' }), { note: dropWords(drop) })),
    !only && h('div', { class: 'ability' }, row('Files', files ? toggle(useFiles, x => { useFiles = x; inner.hidden = !x; chosen(); }, { 'aria-label': 'Files' }) : h('span', { class: 'value' }, 'Off on this server'), { note: 'Your own files, in the folders you tick' }), inner));
  if (drop?.off) useDrop = false;
  const mounted = new Promise(done => { const see = () => (el.isConnected ? done() : requestAnimationFrame(see)); see(); });
  mounted.then(plain);

  return { el, line, paint,
    changes: () => useFiles && [...picks.values()].includes(CHANGE), links: () => useFiles && linkBox.checked,
    has: { files: () => useFiles, drop: () => useDrop },
    focus: () => (useFiles ? tree.querySelector('input:not(:disabled), button') : el.querySelector('input'))?.focus(),
    // problem is what is missing before this can be saved
    problem: () => (useFiles && !picks.size ? `Tick a folder${drop && !drop.off ? ', or turn Files off' : ''}.` : !useFiles && !useDrop ? 'Turn on Files or Drop-off.' : ''),
    // scope is what the server is sent. A tool set by itself stays, as long as its group does.
    scope(more = {}) {
      const me = here().id, t = {}, mine = useFiles ? picks : new Map(), out = { folders: [], api: false, ...more };
      const l = [...mine].map(([k, v]) => [...split(k), v]), here1 = l.filter(([d]) => d === me), edit = l.some(([, , v]) => v === CHANGE), share = links && here1.length > 0;
      const want = { read: mine.size ? 'on' : 'off', edit: edit ? (ask ? 'ask' : 'on') : 'off', share: share ? (ask ? 'ask' : 'on') : 'off' };
      for (const g of ['read', 'edit', 'share']) {
        const was = inGroup(g).map(x => old?.tools?.[x.name] || 'off'), sum = was.includes('ask') ? 'ask' : was.includes('on') ? 'on' : 'off';
        for (const x of inGroup(g)) t[x.name] = old && (g === 'read' ? sum !== 'off' && want.read !== 'off' : sum === want[g]) ? old.tools[x.name] || 'off' : want[g];
      }
      if (on(old?.tools?.[COPY]) && here1.length) t[COPY] = old.tools[COPY];
      for (const x of inGroup('admin')) if (on(old?.tools?.[x.name]) && here1.length) t[x.name] = old.tools[x.name];
      Object.assign(t, more.tools); out.tools = t;
      const every = here1.some(([, p]) => !p);
      if (!every) out.folders = here1.map(([, p]) => p);
      if (!here1.length) out.none_here = true;
      const ch = here1.filter(([, , v]) => v === CHANGE).map(([, p]) => p);
      out.change = ch.includes('') || (here1.length && ch.length === here1.length && !every) ? null : ch; // all of them
      for (const [dev, p, v] of l) if (dev !== me) { ((out.devices ||= {})[dev] ||= []).push(p); if (v === CHANGE) ((out.device_change ||= {})[dev] ||= []).push(p); }
      if (useDrop) out.dropoff = true;
      return out;
    } };
}
