// Making a link to a file or folder, and changing one that exists.
import { h, put, icon, btn, busy, api, post, peerURL, dialog, segmented, errorLine, fail, copy, when, plural, toast, toggle, info, say, parent, $ } from './util.js';
import { nameOf, how } from './state.js';
import { changed } from './cache.js';


// reach: links are only as good as the address the device could give them
function reach(url, dev) {
  let n = '';
  try { n = new URL(url).hostname; } catch { return ''; }
  if (n === 'localhost' || n === '[::1]' || /^127\./.test(n)) return `This link only opens on ${nameOf(dev)} itself. It has no address other people can reach right now.`;
  if (/^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|\[f[cde])/.test(n)) return 'This link only opens on your own network.';
  return '';
}
const ENDS = [[24, '1 day'], [168, '7 days'], [720, '30 days'], [-1, 'Never']];
export const visits = ev => ({ opened: ev.filter(e => e.kind === 'view').length, downloads: ev.filter(e => e.kind === 'download' || e.kind === 'zip').length });
export const ends = s => (s.expires ? `Ends ${when(s.expires)}` : 'No end date');

export async function shareSheet(dev, e) {
  let made = null;
  await dialog(`Share ${e.name}`, close => {
    const box = h('div', { class: 'share' });
    const draw = async () => {
      let live = [];
      try { live = (await api(peerURL(dev, 'shares', { path: e.path, active: 1 }))).filter(s => s.mode === 'link'); } catch { /* the form says what's wrong when it is used */ }
      if (live.length) put(box, linkView(dev, live[0], { another: () => put(box, form()), onoff: () => { made = true; put(box, form()); } })); else put(box, form());
    };
    const form = () => {
      const o = options({ ends: 168 });
      const err = errorLine();
      const b = btn('Make link', () => busy(b, async () => {
        put(err);
        try {
          const s = await post(peerURL(dev, 'shares'), { path: e.path, mode: 'link', ...o.read() });
          made = s;
          say('Link made');
          put(box, linkView(dev, s, { onoff: () => put(box, form()) }));
          $('.copy', box)?.focus();
        } catch (x) { fail(err, x.away ? new Error(`${nameOf(dev)} didn\u2019t answer. Links are made on the device that has the file.`) : x); }
      }), { ic: 'link', cls: 'primary big', autofocus: true });
      return [b, h('p', { class: 'fine' }, `Anyone with the link can open ${e.dir ? 'this folder and everything in it' : 'this file'}, while ${nameOf(dev)} is on. `, how('make-link')), err, o.el];
    };
    const t = setTimeout(() => put(box, form()), 700); // don't wait long to learn about older links
    draw().finally(() => clearTimeout(t));
    return box;
  });
  if (made) changed(dev, parent(e.path));
}

// options: how long, password, download limit. With a link they are saved as they change.
function options(init, save) {
  let end = init.ends;
  const pw = h('input', { type: 'text', autocomplete: 'off', spellcheck: 'false', autocapitalize: 'off', 'aria-label': 'Password for this link', placeholder: init.pw ? 'A password is set' : 'Type a password', maxlength: 72, onchange: () => pw.value && save?.({ password: pw.value }) });
  const max = h('input', { type: 'number', min: 1, step: 1, inputmode: 'numeric', 'aria-label': 'How many downloads', value: init.max || '', placeholder: '10', onchange: () => max.value > 0 && save?.({ max_downloads: Math.floor(+max.value) }) });
  const extra = (label, tip, field, on, off) => {
    field.hidden = !on;
    return h('div', { class: 'opt' }, h('div', { class: 'row' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, label, tip && info(label.toLowerCase(), tip))), toggle(on, v => { field.hidden = !v; if (v) field.focus(); else { field.value = ''; save?.(off); } }, { 'aria-label': label })), field);
  };
  const cur = ENDS.find(x => x[0] === end);
  return {
    el: h('div', { class: 'opts' },
      h('div', { class: 'opt' }, h('div', { class: 'row wrap' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, 'Ends after')), segmented('Ends after', ENDS, cur ? end : null, v => { end = v; save?.({ expires_hours: v }); }))),
      extra('Password', '', pw, !!init.pw, { password: '' }),
      extra('Download limit', 'The link stops working after this many downloads.', max, init.max > 0, { max_downloads: 0 })),
    read: () => ({ expires_hours: end, password: pw.value, max_downloads: max.value > 0 ? Math.floor(+max.value) : 0 }),
  };
}

// linkView shows one working link: QR code, copy, its limits, off.
export function linkView(dev, s, { another, onoff, changed: tell }) {
  const state = h('p', { class: 'fine', role: 'status' });
  const facts = x => put(state, [ends(x), x.has_password && 'password needed', x.max_downloads && `${plural(Math.max(0, x.max_downloads - x.downloads), 'download')} left`].filter(Boolean).join(', '));
  facts(s);
  const err = errorLine();
  const save = async body => {
    put(err);
    try { s = await api(peerURL(dev, 'shares/' + s.id), { method: 'PATCH', body }); facts(s); say('Saved'); tell?.(s); } catch (x) { fail(err, x.away ? new Error(`${nameOf(dev)} didn\u2019t answer, so that wasn\u2019t saved.`) : x); }
  };
  const left = s.expires ? (s.expires - s.created) / 3600 : -1;
  const near = ENDS.find(([v]) => v === Math.round(left))?.[0];
  const o = options({ ends: near ?? null, pw: s.has_password, max: s.max_downloads }, save);
  const url = h('output', { class: 'url' }, s.url.replace(/^https:\/\//, ''));
  const c = btn('Copy link', () => copy(s.url, c), { ic: 'copy', cls: 'primary copy' });
  return h('div', { class: 'link-view' },
    h('div', { class: 'qr-row' },
      h('div', { class: 'qr' }, h('img', { src: peerURL(dev, `shares/${s.id}/qr.png`, { size: 480 }), alt: 'QR code for this link', width: 168, height: 168 })),
      h('div', { class: 'qr-side' }, url, state, reach(s.url, dev) ? h('p', { class: 'err' }, icon('warn'), h('span', {}, reach(s.url, dev))) : h('p', { class: 'fine' }, `Opens while ${nameOf(dev)} is on.`),
        h('div', { class: 'actions start' }, c, navigator.share && btn('Send', () => navigator.share({ title: s.label, url: s.url }).catch(() => {}), { ic: 'upload' })))),
    err, o.el,
    h('div', { class: 'actions spread' }, turnOff(dev, s, () => { onoff?.(); tell?.(null); }), another && btn('Make another link', another)));
}
export function turnOff(dev, s, after) {
  const b = btn('Turn off', () => busy(b, async () => {
    try {
      await api(peerURL(dev, 'shares/' + s.id), { method: 'PATCH', body: { revoked: true } });
      after?.();
      toast('Link turned off', 'Undo', async () => { try { await api(peerURL(dev, 'shares/' + s.id), { method: 'PATCH', body: { revoked: false } }); toast('The link works again'); after?.(); } catch (x) { toast(x.message); } });
    } catch (x) { toast(x.away ? `${nameOf(dev)} didn\u2019t answer. The link is still on.` : x.message); }
  }), { ic: 'stop', cls: 'danger' });
  return b;
}
