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
export function news() {
  const old = seen(), recent = Date.now() / 1000 - 2 * 86400, out = [];
  for (const r of M.receives || []) for (const t of r.transfers) if (t.state === 'done' && t.updated > recent && !old.includes(key(r, t))) out.push({ id: key(r, t), r, t });
  for (const s of M.sends) if (s.ended > recent && !old.includes(s.id + s.ended)) out.push({ id: s.id + s.ended, s });
  for (const c of M.copies) if (c.ended > recent && c.state !== 'canceled' && !old.includes('c' + c.id)) out.push({ id: 'c' + c.id, c });
  return out;
}
export const mineIs = dev => dev === here().id || dev === 'this';
export const placeOf = r => `${base(r.path)} on ${nameOf(r.device === 'this' ? here().id : r.device)}`;
