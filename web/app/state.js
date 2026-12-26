// What the app knows: the node's state, kept current by its event stream, and the route.
import { CONNECT, api, when, cap, setAway } from './util.js';

export const S = { state: null, down: false, locked: false };
const subs = new Set();
export const onState = fn => { subs.add(fn); return () => subs.delete(fn); };
const tell = () => subs.forEach(fn => fn());

let inflight = null, again = false;
export function refresh() {
  if (inflight) { again = true; return inflight; }
  inflight = (async () => {
    do {
      again = false;
      try {
        const s = await api('/api/app/state');
        if (s.host) { s.folders = s.host.folders; setAway('The server didn\u2019t answer. Try again in a moment.'); }
        if (s.host && S.state && s.version !== S.state.version) S.newer = s.version;
        S.state = s;
        S.down = S.locked = false;
      } catch (e) {
        if (e.status === 401) { S.site = await site(); S.locked = true; } else if (!e.status) S.down = true;
        else { S.down = !S.state; S.error = e.message; }
      }
      if (again) tell(); // shown before it is read again: on a slow line the next answer can be far away
    } while (again);
    inflight = null;
    tell();
  })();
  return inflight;
}

// A server that shows this app in the browser says how one can sign in there. The program on
// a computer has no such answer: its window is signed in by its icon.
async function site() {
  try { const r = await fetch('/api/state'), v = await r.json(); return v.connect || v.setup_done === false ? { connect: {}, ...v } : null; } catch { return null; }
}

let es = null, timer = null;
export function listen() {
  es?.close();
  es = new EventSource('/api/app/events');
  es.addEventListener('state', refresh);
  es.onopen = () => { if (S.down) refresh(); };
  // the stream can end quietly (sleep, a restart), so the state is also read now and then
  clearInterval(timer);
  timer = setInterval(() => {
    if (es.readyState === EventSource.CLOSED) listen();
    if (!document.hidden) refresh();
  }, 20000);
}
addEventListener('burrow-down', () => { if (!S.down) { S.down = true; tell(); } });
addEventListener('burrow-locked', () => { if (!S.locked) { S.locked = true; tell(); } });
document.addEventListener('visibilitychange', () => { if (!document.hidden && S.state) refresh(); });

export const devices = () => S.state?.devices || [];
export const device = id => devices().find(d => d.id === id);
export const here = () => devices().find(d => d.this) || { id: S.state?.device?.id, name: S.state?.device?.name || 'This device', kind: S.state?.device?.kind, this: true, online: true, link: 'this' };
export const reachable = d => !!d && (d.this || (d.online && d.link !== 'offline'));
// Phones open files and share none yet. They are on or off, and nobody tries to open them.
export const offers = d => !!d && (d.this || d.folders > 0 || !['android', 'ios', 'web'].includes(d.kind));

// this one first, then computers and servers that are on, phones, and what is off
export const inOrder = ds => { const at = d => (d.this ? 0 : !reachable(d) ? 3 : ['android', 'ios'].includes(d.kind) ? 2 : 1); return [...ds].sort((a, b) => at(a) - at(b) || a.name.localeCompare(b.name)); };

// How this app reaches a device. In a browser everything comes through the server that shows
// the app, so the longer of the two ways counts: the server may be next to the device and the
// browser far from both.
const WAYS = ['home', 'tailscale', 'vpn', 'direct', 'relay'];
export function wayTo(d) {
  const w = S.state?.host;
  if (d.this || !WAYS.includes(d.link)) return { link: d.this ? w?.way : d.link, cloudflare: d.this && w?.cloudflare };
  if (!w?.way) return d;
  const at = WAYS[Math.max(WAYS.indexOf(w.way), WAYS.indexOf(d.link))];
  return { link: at, cloudflare: w.way === 'relay' ? w.cloudflare : d.cloudflare };
}
// the app's own server goes by its name, any other one by its address
export const through = () => `Through ${((S.state?.server?.own || S.state?.host) && S.state.server?.address) || CONNECT}`;
export const wayWords = w => (w.link === 'relay' ? (w.cloudflare ? 'Cloudflare' : through()) : { home: 'Home network', tailscale: 'Tailscale', vpn: 'VPN', direct: 'Direct' }[w.link] || '');
// the same where there is only room for a word
export const wayShort = w => ({ home: 'Home', relay: w.cloudflare ? 'Cloudflare' : 'Via server' }[w.link] || wayWords(w));

// linkWords says how a device is connected, in the words used everywhere.
export function linkWords(d) {
  if (d.this || d.link === 'this') return S.state?.host ? 'This server' : 'This device';
  if (reachable(d)) return wayWords(wayTo(d)) || 'On'; // "ready": reachable, the way there isn't known yet
  if (d.online) return 'On, but out of reach from here';
  return d.last_seen ? 'Offline since ' + when(d.last_seen) : 'Offline';
}
export const lastSeen = d => (d.last_seen ? `Last seen ${when(d.last_seen)}` : 'Not seen yet');
export const offWords = d => (d.online ? 'Out of reach' : 'Off');
// carrier: a server of one's own, on whose address links to any device open. limits() in
// share.js says whether it is new enough for that.
export const carrier = () => devices().find(d => d.kind === 'nas' && d.manager);
export const nameOf = id => device(id)?.name || 'a removed device';
export const capLink = d => cap(linkWords(d));

// The account page on the Connect server, for the plan and for deleting the account.
export function accountURL(hash = '') {
  const u = S.state?.account?.url;
  try { return u && ['https:', 'http:'].includes(new URL(u).protocol) ? u + hash : ''; } catch { return ''; }
}

// The wiki (internal/help) is on the server this device uses: the account's, else the chosen
// one, else the build's. The app has no copy. Without a server there is no address.
export function helpURL(page = '') {
  const u = S.state?.server?.help;
  try { return u && ['https:', 'http:'].includes(new URL(u).protocol) ? u + (page && '/' + page) : ''; } catch { return ''; }
}
// ---- routes: #/files/<device>/<folders>?open=<name> ----

export function route() {
  let hash = location.hash.replace(/^#\/?/, '');
  // what the desktop app opens (/open?go=join?code=…) arrives escaped once more
  if (!location.hash.startsWith('#/')) try { hash = decodeURIComponent(hash); } catch { /* as it is */ }
  const [p, q] = hash.split('?');
  const parts = p.split('/').filter(Boolean).map(x => { try { return decodeURIComponent(x); } catch { return x; } });
  return { view: parts[0] || 'files', parts: parts.slice(1), q: new URLSearchParams(q || '') };
}
export function href(view, parts = [], q) {
  const s = q ? new URLSearchParams(Object.entries(q).filter(([, v]) => v)).toString() : '';
  return '#/' + [view, ...parts].map(encodeURIComponent).join('/') + (s ? '?' + s : '');
}
export const fileHref = (dev, path = '', q) => href('files', [dev, ...path.split('/').filter(Boolean)], q);
export function go(to, replace) {
  if (to === location.hash) { dispatchEvent(new HashChangeEvent('hashchange')); return; }
  if (replace) { history.replaceState(history.state, '', to); dispatchEvent(new HashChangeEvent('hashchange')); } else location.hash = to;
}
