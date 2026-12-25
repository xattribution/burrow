// Making a link to a file or folder, and changing one that exists.
import { h, put, icon, btn, busy, api, post, peerURL, segmented, errorLine, fail, copy, when, plural, toast, toggle, say, parent, base, $ } from './util.js';
import { S, nameOf, device } from './state.js';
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

export async function shareSheet(dev, e) {
  let made = null;
  await panel('Share link', close => {
    const box = h('div', { class: 'share' });
    const what = () => h('div', { class: 'what' }, thumb(dev, e), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, e.name), h('span', { class: 'note' }, [nameOf(dev), ...parent(e.path).split('/').filter(Boolean)].join(' / '))));
    const draw = async () => {
      let live = [];
      try { live = (await api(peerURL(dev, 'shares', { path: e.path, active: 1 }))).filter(s => s.mode === 'link'); } catch { /* the form says what's wrong when it is used */ }
      if (live.length) put(box, what(), linkView(dev, live[0], { another: () => put(box, form()), onoff: () => { made = true; put(box, form()); } })); else put(box, form());
    };
    const form = () => {
      const o = options({ ends: usual(), own: true });
      const err = errorLine();
      const b = btn('Make link', () => busy(b, async () => {
        put(err);
        try {
          const v = o.read(), s = await post(peerURL(dev, 'shares'), { path: e.path, mode: 'link', ...v });
          made = s;
          say('Link made');
          put(box, what(), linkView(dev, { ...s, typed: v.password }, { onoff: () => put(box, form()) }));
          $('.copy', box)?.focus();
        } catch (x) { fail(err, x.away ? new Error(`${nameOf(dev)} didn\u2019t answer. Links are made on the device that has the file.`) : x); }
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
  return {
    el: h('div', {},
      h('div', { class: 'field' }, h('span', {}, 'Ends after'), segmented('Ends after', ENDS, end, v => { v = isNaN(v) ? v : +v; end = v; date.hidden = v !== 'date'; if (v === 'date') date.focus(); else save?.({ expires_hours: v }); }), date),
      h('div', { class: 'opts' }, !init.code && on('Password', pw, !!init.pw, { password: '' }),
        init.receive ? on('Size limit', max, init.bytes > 0, { max_bytes: 0 }) : !init.plain && on('Download limit', max, init.max > 0, { max_downloads: 0 }),
        on('Message', note, !!init.note, { note: '' }), slug && on('Address', slug, false))),
    read: () => ({ ...(end === 'date' && until ? { expires_at: until } : { expires_hours: end === 'date' ? 168 : end }), password: pw.value, note: note.value, ...(slug?.value && { slug: slug.value.trim() }), ...(init.receive ? { max_bytes: max.value > 0 ? max.value * 2 ** 30 : 0 } : { max_downloads: max.value > 0 ? Math.floor(+max.value) : 0 }) }),
  };
}

// linkView shows one working link: the address, its limits, the QR code, off. s.typed is the
// password as it was just made; later nobody can read it again.
export function linkView(dev, s, { another, onoff, changed: tell }) {
  const recv = s.mode === 'receive' || s.mode === 'drop';
  const state = h('p', { class: 'note', role: 'status' });
  const facts = x => put(state, [x.expires && ends(x), device(dev)?.kind !== 'nas' && `${recv ? 'takes files' : 'opens'} while ${nameOf(dev)} is on`, x.has_password && 'password needed', x.max_downloads && `${plural(Math.max(0, x.max_downloads - x.downloads), 'download')} left`].filter(Boolean).join(', '));
  facts(s);
  const err = errorLine();
  const save = async body => {
    put(err);
    try {
      const v = await api(peerURL(dev, 'shares/' + s.id), { method: 'PATCH', body });
      if (body.path != null && v.path !== body.path) throw new Error(`${nameOf(dev)} has an older version that can\u2019t change the folder. Update it first.`);
      s = { ...s, ...v }; facts(s); say('Saved'); tell?.(s);
      return true;
    } catch (x) { fail(err, x.away ? new Error(`${nameOf(dev)} didn\u2019t answer, so that wasn\u2019t saved.`) : x); }
  };
  const left = s.expires ? (s.expires - s.created) / 3600 : -1;
  const near = ENDS.find(([v]) => v === Math.round(left))?.[0];
  const o = options({ ends: near ?? 'date', until: s.expires, pw: s.has_password, typed: s.typed, max: s.max_downloads, bytes: s.max_bytes, note: s.note, receive: recv, code: s.mode === 'receive', plain: s.mode === 'collection' }, save);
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
