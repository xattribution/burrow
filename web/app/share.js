// Making a link to a file or folder, and changing one that exists.
import { h, put, icon, iconBtn, btn, busy, api, post, peerURL, segmented, errorLine, fail, copy, when, plural, toast, toggle, say, parent, base, $ } from './util.js';
import { S, nameOf, device, carrier } from './state.js';
import { changed } from './cache.js';
import { panel } from './side.js';
import { folderField, remember } from './choose.js';
import { receive } from './receive.js';
import { M } from './moves.js';
import { thumb } from './list.js';

// reach: links are only as good as the address the device could give them
function reach(url, dev) {
  let n = '';
  try { n = new URL(url).hostname; } catch { return ''; }
  if (n === 'localhost' || n === '[::1]' || /^127\./.test(n)) return `This link only opens on ${nameOf(dev)} itself. It has no address other people can reach right now.`;
  if (/^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|\[f[cde])/.test(n)) return 'This link only opens on your own network.';
  return '';
}
const REACH = { // what the device says of a link that takes files
  offline: () => 'This device isn\u2019t connected to the server right now, so the link doesn\u2019t work yet. It does as soon as the connection is back.',
  old: d => `${nameOf(d)} has an older version that can\u2019t receive files. Update it first.`,
};
const ENDS = [[24, '1 day'], [168, '7 days'], [720, '30 days'], ['date', 'Date'], [-1, 'Never']];
// usual: how long new links last, as the settings of the server say
export const usual = () => { const v = S.state?.host?.link_hours; return v == null ? 168 : v <= 0 ? -1 : ENDS.find(([x]) => x === v) ? v : 168; };
export const visits = ev => ({ opened: ev.filter(e => e.kind === 'view').length, downloads: ev.filter(e => e.kind === 'download' || e.kind === 'zip').length });
export const ends = s => (s.expires ? `Ends ${when(s.expires)}` : 'No end date');

// limits says whether links on a device can be for certain people, and whether it can mail
// them; null where they can't. An older version doesn't know the question.
const known = new Map(), far = new Map();
// linkAt is the device on which links to what is on dev are made: the server, where it can
// lead people to other devices, else dev itself.
async function linkAt(dev) {
  const c = carrier();
  if (!c || c.id === dev) return dev;
  await limits(c.id);
  if (!far.has(c.id)) throw new Error(`${c.name} didn\u2019t answer. Links are made there.`);
  return far.get(c.id) ? c.id : dev;
}
export async function limits(dev) {
  if (known.get(dev)?.at > Date.now() - 6e4) return known.get(dev).v;
  let v = null;
  try { v = await api(peerURL(dev, 'shares/people')); } catch (x) { if (x.away) return null; }
  far.set(dev, !!v?.devices);
  if (!v?.providers?.length) v = null;
  known.set(dev, { v, at: Date.now() });
  return v;
}

// audience: whoever has the link, or a list of email addresses. With a link it is saved as it
// changes; an address that is typed and not added yet still counts when one is made.
function audience({ can, limited, people = [] }, save) {
  let only = !!limited, mail = false, list = [...people];
  const err = errorLine(), rows = h('div', { class: 'people' });
  const field = h('input', { type: 'text', inputmode: 'email', autocomplete: 'off', autocapitalize: 'none', spellcheck: 'false', 'aria-label': 'Email address', placeholder: 'mom@gmail.com', onkeydown: e => { if (e.key === 'Enter' || e.key === ',') { e.preventDefault(); add(); } }, onchange: () => save && add() }); // before Make link it would move the button from under the pointer
  const mailing = h('div', { class: 'row' }, h('span', { class: 'row-text' }, 'Email them the link'), toggle(false, v => { mail = v; }, { 'aria-label': 'Email them the link' }));
  const part = h('div', { class: 'only' }, rows, field, err, mailing);
  const draw = () => {
    part.hidden = !only; mailing.hidden = !!save || !can?.mail;
    put(rows, list.map(a => h('div', { class: 'row' }, h('span', { class: 'row-text' }, a), iconBtn('x', `Remove ${a}`, () => { list = list.filter(x => x !== a); draw(); field.focus(); keep(); }, { cls: 'plain' }))));
  };
  // one after the other, each with all of the list; what couldn't be saved is taken back
  let sure = list, turn = Promise.resolve();
  const keep = () => { turn = turn.then(async () => { const now = list; if (!save) return; if (await save({ people: now })) sure = now; else { list = sure; draw(); } }); };
  function add() {
    put(err);
    const typed = field.value.split(/[\s,;<>]+/).filter(Boolean), bad = typed.find(x => !/^[^@"()]+@[^@"()]+\.[^@"()]+$/.test(x));
    if (!typed.length) return true;
    if (bad) { fail(err, `${bad} isn\u2019t an email address.`); return false; }
    list = [...new Set([...list, ...typed.map(x => x.toLowerCase())])]; field.value = ''; draw();
    keep();
    return true;
  }
  const el = h('div', { class: 'field', hidden: !can && !limited }, h('span', {}, 'Who can open it'),
    segmented('Who can open it', [['', 'Anyone with the link'], ['only', 'Only these people']], only ? 'only' : '', v => { only = !!v; draw(); if (only) field.focus(); save?.(only ? { people: list } : { anyone: true }); }), part);
  draw();
  return {
    el,
    can(v) { can = v; el.hidden = !can && !only; draw(); },
    read() {
      if (!only) return {};
      if (!can) throw new Error('Links on that device can\u2019t be for certain people. Choose Anyone with the link, or another device.');
      if (!add()) throw new Error('Check the email address.');
      if (!list.length) { field.focus(); throw new Error('Add an email address first.'); }
      return { people: list, ...(mail && can.mail && { mail_people: true }) };
    },
  };
}

export async function shareSheet(dev, e) {
  let made = null, can = null, at = dev;
  await panel('Share link', close => {
    const box = h('div', { class: 'share' });
    const what = () => h('div', { class: 'what' }, thumb(dev, e), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, e.name), h('span', { class: 'note' }, [nameOf(dev), ...parent(e.path).split('/').filter(Boolean)].join(' / '))));
    const draw = async () => {
      let live = [];
      try {
        at = await linkAt(dev);
        const [mine, theirs] = await Promise.all([dev, ...(at !== dev ? [at] : [])].map(d => api(peerURL(d, 'shares', { active: 1, path: e.path, ...(d !== dev && { device: dev }) })).catch(() => [])));
        live = [...(theirs || []).filter(s => !s.pushed).map(s => [at, s]), ...mine.filter(s => s.mode === 'link' && !s.on_device).map(s => [dev, s])];
      } catch { /* the form says what's wrong when it is used */ }
      can = await limits(at);
      if (live.length) put(box, what(), linkView(...live[0], { another: () => put(box, form()), onoff: () => { made = true; put(box, form()); } })); else put(box, form());
    };
    const form = () => {
      const o = options({ ends: usual(), own: true, can, keep: at !== dev && { on: ['android', 'ios'].includes(device(dev)?.kind), at } });
      const err = errorLine();
      const b = btn('Make link', () => busy(b, async () => {
        put(err);
        try {
          const v = o.read();
          at = await linkAt(dev);
          const s = await post(peerURL(at, 'shares'), { path: e.path, mode: 'link', ...(at !== dev && { device: dev }), ...v });
          made = s;
          say('Link made');
          put(box, what(), linkView(at, { ...s, typed: v.password }, { onoff: () => put(box, form()) }));
          $('.copy', box)?.focus();
        } catch (x) { fail(err, x.away ? new Error(`${nameOf(dev)} didn\u2019t answer.`) : x); }
      }), { ic: 'link', cls: 'primary big', autofocus: true });
      return [what(), o.el, err, h('div', { class: 'actions foot' }, b)];
    };
    const t = setTimeout(() => put(box, form()), 700); // don't wait long to learn about older links
    draw().finally(() => clearTimeout(t));
    return box;
  });
  if (made) changed(dev, parent(e.path));
}

const day = t => { const d = new Date(t * 1000); return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`; };

// options: how long, password, a limit, a message. With a link they are saved as they change.
export function options(init, save) {
  let end = init.ends, until = init.until;
  const on = (label, field, was, off) => {
    field.hidden = !was;
    return h('div', { class: 'opt' }, h('div', { class: 'row' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, label)), toggle(was, v => { field.hidden = !v; if (v) field.focus(); else { field.value = ''; save?.(off); } }, { 'aria-label': label })), field);
  };
  const pw = h('input', { type: 'text', autocomplete: 'off', spellcheck: 'false', autocapitalize: 'off', 'aria-label': 'Password for this link', placeholder: init.pw ? 'Type a new password' : 'Type a password', maxlength: 72, value: init.typed || '', onchange: () => pw.value && save?.({ password: pw.value }) });
  const max = init.receive
    ? h('input', { type: 'number', min: 1, step: 1, inputmode: 'numeric', 'aria-label': 'Size limit in GB', value: init.bytes ? init.bytes / 2 ** 30 : '', placeholder: '50 GB', onchange: () => max.value > 0 && save?.({ max_bytes: max.value * 2 ** 30 }) })
    : h('input', { type: 'number', min: 1, step: 1, inputmode: 'numeric', 'aria-label': 'How many downloads', value: init.max || '', placeholder: '10', onchange: () => max.value > 0 && save?.({ max_downloads: Math.floor(+max.value) }) });
  const note = h('textarea', { rows: 2, 'aria-label': 'Message', placeholder: init.receive ? 'All the ones from the lake, please' : 'The photos from our week at the lake', onchange: () => note.value && save?.({ note: note.value }) }, init.note || '');
  const slug = init.own && h('input', { type: 'text', class: 'mono', autocomplete: 'off', autocapitalize: 'none', spellcheck: 'false', 'aria-label': 'Address of this link', placeholder: 'lake-photos', minlength: 6, maxlength: 64, pattern: '[A-Za-z0-9][A-Za-z0-9_\\-]{5,63}' });
  const date = h('input', { type: 'date', 'aria-label': 'End date', hidden: end !== 'date', value: until ? day(until) : '', min: day(Date.now() / 1000), onchange: () => { until = Math.floor(new Date(date.value + 'T23:59:00') / 1000); if (until) save?.({ expires_at: until }); } });
  const who = !init.code && audience(init, save);
  let keep = !!init.keep?.on;
  return {
    can: v => who.can(v),
    el: h('div', {}, who && who.el,
      h('div', { class: 'field' }, h('span', {}, 'Ends after'), segmented('Ends after', ENDS, end, v => { v = isNaN(v) ? v : +v; end = v; date.hidden = v !== 'date'; if (v === 'date') date.focus(); else save?.({ expires_hours: v }); }), date),
      h('div', { class: 'opts' }, !init.code && on('Password', pw, !!init.pw, { password: '' }),
        init.receive ? on('Size limit', max, init.bytes > 0, { max_bytes: 0 }) : !init.plain && on('Download limit', max, init.max > 0, { max_downloads: 0 }),
        init.keep && h('div', { class: 'opt' }, h('div', { class: 'row' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, `Keep a copy on ${nameOf(init.keep.at)}`)), toggle(keep, v => { keep = v; save?.({ keep: v }); }, { 'aria-label': `Keep a copy on ${nameOf(init.keep.at)}` }))),
        on('Message', note, !!init.note, { note: '' }), slug && on('Address', slug, false))),
    read: () => ({ ...(who && who.read()), ...(end === 'date' && until ? { expires_at: until } : { expires_hours: end === 'date' ? 168 : end }), password: pw.value, note: note.value, ...(init.keep && { keep }), ...(slug?.value && { slug: slug.value.trim() }), ...(init.receive ? { max_bytes: max.value > 0 ? max.value * 2 ** 30 : 0 } : { max_downloads: max.value > 0 ? Math.floor(+max.value) : 0 }) }),
  };
}

// away: why a link to another device doesn't open everywhere yet, or its copy isn't whole
export const away = s => (s.waiting ? `waits for ${nameOf(s.on_device)}` : s.copy === 'failed' ? `the copy didn\u2019t work: ${s.copy_error || 'try again'}` : s.copy === 'copying' && 'being copied');

// linkView shows one working link: the address, its limits, the QR code, off. s.typed is the
// password as it was just made; later nobody can read it again.
export function linkView(dev, s, { another, onoff, changed: tell }) {
  const recv = s.mode === 'receive' || s.mode === 'drop';
  const state = h('p', { class: 'note', role: 'status' });
  const on = s.on_device || dev;
  const facts = x => put(state, [x.expires && ends(x), away(x), !(x.keep && (!x.copy || x.copy === 'copying')) && !x.waiting && device(on)?.kind !== 'nas' && `${recv ? 'takes files' : 'opens'} while ${nameOf(on)} is on`, x.has_password && 'password needed', x.limited && (x.people?.length ? `for ${plural(x.people.length, 'person', 'people')}` : 'nobody can open it yet'), x.max_downloads && `${plural(Math.max(0, x.max_downloads - x.downloads), 'download')} left`].filter(Boolean).join(', '));
  facts(s);
  const err = errorLine();
  const save = async body => {
    put(err);
    try {
      const v = await api(peerURL(dev, 'shares/' + s.id), { method: 'PATCH', body });
      if (body.path != null && v.path !== body.path) throw new Error(`${nameOf(dev)} has an older version that can\u2019t change the folder. Update it first.`);
      s = { ...s, limited: false, people: [], ...v }; facts(s); say('Saved'); tell?.(s);
      return true;
    } catch (x) { fail(err, x.away ? new Error(`${nameOf(dev)} didn\u2019t answer, so that wasn\u2019t saved.`) : x); }
  };
  const left = s.expires ? (s.expires - s.created) / 3600 : -1;
  const near = ENDS.find(([v]) => v === Math.round(left))?.[0];
  const o = options({ ends: near ?? 'date', until: s.expires, pw: s.has_password, typed: s.typed, max: s.max_downloads, bytes: s.max_bytes, note: s.note, receive: recv, code: s.mode === 'receive', plain: s.mode === 'collection', can: known.get(dev)?.v, limited: s.limited, people: s.people, keep: s.on_device && !s.pushed && { on: s.keep, at: dev } }, save);
  const named = s.mode !== 'link' && h('input', { type: 'text', value: s.label, autocomplete: 'off', maxlength: 100, onchange: () => named.value.trim() && save({ label: named.value.trim() }) });
  const c = btn('Copy link', () => copy(s.url, c), { ic: 'copy', cls: 'primary copy' });
  const warn = recv && REACH[s.reach]?.(dev) || reach(s.url, dev) || s.tailnet && 'Opens only in your Tailscale network.';
  return h('div', { class: 'link-view' },
    h('output', { class: 'url' }, s.url.replace(/^https:\/\//, '')),
    h('div', { class: 'actions start' }, c, navigator.share && btn('Send', () => navigator.share({ title: s.label, url: s.url }).catch(() => {}), { ic: 'upload' }), turnOff(dev, s, () => { onoff?.(); tell?.(null); })),
    warn ? h('p', { class: 'err' }, icon('warn'), h('span', {}, warn)) : state, err,
    named && h('label', { class: 'field' }, h('span', {}, 'Name'), named),
    recv && h('div', { class: 'field' }, h('span', {}, 'Save in'), folderField({ dev, path: s.path, note: s.outside && `Uploads of ${nameOf(dev)}` }, async x => {
      remember(x);
      const had = !s.outside && ((M.receives || []).find(r => r.id === s.id) || s).received > 0; // the list knows what came since
      if (await save({ path: x.path }) && had) toast(`New files go to ${base(x.path)}`, 'Move the others too', () => save({ path: x.path, move: true }));
    }, true)),
    o.el,
    h('div', { class: 'qr-row' }, h('div', { class: 'qr' }, h('img', { src: peerURL(dev, `shares/${s.id}/qr.png`, { size: 480 }), alt: 'QR code for this link', width: 132, height: 132 })), another ? btn('Make another link', another) : recv && btn('Make another like this', () => receive({ like: { ...s, ends: near ?? 168 } }))));
}
export function turnOff(dev, s, after) {
  const b = btn('Turn off', () => busy(b, async () => {
    try {
      await api(peerURL(dev, 'shares/' + s.id), { method: 'PATCH', body: { revoked: true } });
      after?.();
      toast('Link turned off', 'Undo', async () => { try { await api(peerURL(dev, 'shares/' + s.id), { method: 'PATCH', body: { revoked: false } }); toast('The link works again'); after?.(); } catch (x) { toast(x.message); } });
    } catch (x) { toast(x.away ? `${nameOf(dev)} didn\u2019t answer. The link is still on.` : x.message); }
  }), { cls: 'danger' });
  return b;
}
