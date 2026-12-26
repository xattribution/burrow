// What is being received and sent with codes: asked every two seconds while it is on
// screen. Otherwise only about this device, when it says that something changed, and now
// and then about the others if one of them has a code out: asking wakes the connection.
import { api, peerURL, plural, store, base } from './util.js';
import { S, onState, here, nameOf } from './state.js';

export const M = { receives: null, sends: [], copies: [], missing: [], error: '' };
const subs = new Set();
export const onMoves = fn => { subs.add(fn); return () => subs.delete(fn); };

let asking = null, again = false, timer = 0, watched = 0, asked = 0;
const far = () => (M.receives || []).filter(r => !mineIs(r.device));
const others = () => watched || (store('receives-far') && Date.now() - asked > (far().some(r => r.transfers.some(isMoving)) ? 4000 : 120000));
export function read() {
  if (asking) { again = true; return asking; }
  asking = (async () => {
    do {
      again = false;
      try {
        const all = others(), me = here().id;
        const server = S.state?.host; // it copies between devices; sending with a code is for the program on a computer
        const [r, s, c] = await Promise.all([api(all || server ? '/api/app/receives' + (all ? '' : '?here=1') : peerURL(me, 'receives')), server ? { sends: [] } : api('/api/app/sends'), server ? api('/api/app/copy') : []]);
        M.sends = s.sends; M.copies = c; M.error = '';
        if (all) { asked = Date.now(); M.receives = r.receives; M.missing = r.missing; store('receives-far', far().some(x => x.state === 'active') || null); } else M.receives = [...r.receives.map(x => ({ device: me, ...x })), ...far()].sort((a, b) => b.created - a.created);
      } catch (x) { M.error = x.message; }
    } while (again);
    asking = null;
    subs.forEach(fn => fn());
    plan();
  })();
  return asking;
}
export const isMoving = x => ['looking', 'sending', 'connecting', 'waiting', 'paused'].includes(x.state || x.phase);
const busy = () => M.sends.some(isMoving) || M.copies.some(c => !c.ended) || (M.receives || []).some(r => r.transfers.some(isMoving));
function plan() {
  clearTimeout(timer);
  const wait = document.hidden ? (busy() ? 15000 : 0) : watched ? 2000 : busy() ? 5000 : 0;
  if (wait) timer = setTimeout(read, wait);
}
// watch keeps it fresh while a screen shows it
export function watch() { watched++; read(); return () => { watched--; plan(); }; }
document.addEventListener('visibilitychange', () => { if (!document.hidden && M.receives) read(); });
onState(() => { if (S.state?.phase === 'ready') read(); });

// ---- words ----

export const timeLeft = s => (!(s > 0) ? '' : s < 60 ? 'less than a minute left' : s < 5400 ? `${plural(Math.round(s / 60), 'minute')} left` : s < 172800 ? `${plural(Math.round(s / 3600), 'hour')} left` : `${plural(Math.round(s / 86400), 'day')} left`);
export const labelOf = r => r.label || base(r.path);

// ---- what arrived, until someone has seen it ----

const seen = () => store('moves-seen') || [];
export function sawIt(...ids) { if (ids.length) store('moves-seen', [...seen(), ...ids].slice(-500)); }
const key = (r, t) => `${r.id}/${t.id}/${t.files_done}`;
// stands: something is missing and nothing has come for a quarter of an hour, whether the
// sender is away or still trying
const STILL = 15 * 60, moved = new Map();
function stands(r, t) {
  if (!['waiting', 'sending'].includes(t.state)) { moved.delete(r.id + t.id); return false; }
  const now = Date.now() / 1000, was = moved.get(r.id + t.id);
  if (was?.done !== t.bytes_done + t.files_done) moved.set(r.id + t.id, { done: t.bytes_done + t.files_done, at: t.state === 'waiting' ? t.updated : now });
  return now - moved.get(r.id + t.id).at > STILL;
}
export function newsLine({ r, t, s: x, c, still, ask, text }) {
  if (text) return text;
  if (ask) return ask.title;
  const part = t && `${t.files_done.toLocaleString('en-US')} of ${plural(t.files, 'file')} arrived in ${placeOf(r)}`;
  if (still) return `${t.who || 'Someone'} hasn\u2019t sent anything for a while. ${part}`;
  if (r) return t.state === 'left' ? `${t.who || 'Someone'} stopped sending. ${part}` : `${t.who || 'Someone'} sent ${plural(t.files_done, 'file')} to ${placeOf(r)}${t.failed ? `, except ${plural(t.failed, 'file')}` : ''}`;
  if (c) return c.state === 'done' && !c.skipped ? `${c.to.split('/').pop()} is copied` : `${c.to.split('/').pop()} couldn\u2019t be copied whole`;
  return x.phase === 'done' ? (x.failed_count ? `Sent, except ${plural(x.failed_count, 'file')}` : `${x.names[0]}${x.count > 1 ? ` and ${x.count - 1} more` : ''} ${x.count > 1 ? 'are' : 'is'} sent`) : 'Sending stopped';
}

// The same as a notification of the system, where the person allowed it for this browser and
// isn't looking. Browsers on phones only show those of a service worker, which this has none of.
export const canNotify = () => 'Notification' in window && window.isSecureContext && !S.state?.shell && !/Android|iPhone|iPad/.test(navigator.userAgent);
export const notifies = () => canNotify() && Notification.permission === 'granted' && !!store('notify');
export async function setNotify(on) {
  if (on && await Notification.requestPermission() !== 'granted') throw new Error('Notifications are blocked for this page in the browser\u2019s own settings.');
  store('notify', on || null);
}
export function announce(all, open) {
  const told = store('moves-told') || [], fresh = all.filter(n => !told.includes(n.id));
  if (!fresh.length) return;
  store('moves-told', [...told, ...fresh.map(n => n.id)].slice(-500));
  if (!notifies() || document.hasFocus()) return;
  for (const n of fresh.slice(0, 3)) { const x = new Notification(newsLine(n), { tag: n.id, icon: '/app/icon.svg' }); x.onclick = () => { focus(); open(n); x.close(); }; }
}
export function news() {
  const old = seen(), recent = Date.now() / 1000 - 2 * 86400, out = [];
  for (const r of M.receives || []) for (const t of r.transfers) {
    const still = stands(r, t), id = key(r, t) + (still ? `/still/${t.bytes_done}` : t.state === 'left' ? '/left' : '');
    if ((still || t.state === 'done' || t.state === 'left') && t.updated > recent && !old.includes(id)) out.push({ id, r, t, still });
  }
  for (const s of M.sends) if (s.ended > recent && !old.includes(s.id + s.ended)) out.push({ id: s.id + s.ended, s });
  for (const c of M.copies) if (c.ended > recent && c.state !== 'canceled' && !old.includes('c' + c.id)) out.push({ id: 'c' + c.id, c });
  return out;
}
export const mineIs = dev => dev === here().id || dev === 'this';
export const placeOf = r => `${base(r.path)} on ${nameOf(r.device === 'this' ? here().id : r.device)}`;
