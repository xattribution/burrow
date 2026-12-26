// Shared pieces: elements, icons, formatting, requests, dialogs, menus, notices.

// The product's name, from the page's title (index.html): the one place it is written here.
export const APP = document.title;
export const CONNECT = `${APP} Connect`; // the server that finds and relays

export const $ = (s, el = document) => el.querySelector(s);
export const $$ = (s, el = document) => [...el.querySelectorAll(s)];

export function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k === 'class') el.className = v;
    else if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k === 'value') el.value = v;
    else if (v === true) el.setAttribute(k, '');
    else el.setAttribute(k, v);
  }
  add(el, kids);
  return el;
}
function add(el, kids) {
  for (const c of kids.flat(Infinity)) if (c != null && c !== false) el.append(c.nodeType ? c : shown(String(c)));
}
// shown: a name from anywhere can hold signs that turn what follows around, so that an .exe
// reads as .jpg. They show as what the server makes of them in a stranger's upload.
export const shown = s => s.replace(/[\u202a-\u202e\u2066-\u2069]/g, '_');
export function put(el, ...kids) { el.replaceChildren(); add(el, kids); return el; }

const SVGNS = 'http://www.w3.org/2000/svg';
export function svg(tag, attrs, ...kids) {
  const el = document.createElementNS(SVGNS, tag);
  for (const [k, v] of Object.entries(attrs || {})) if (v != null) el.setAttribute(k, v);
  el.append(...kids);
  return el;
}

// One set, 24 px grid, 1.75 px stroke. A leading "!" marks a filled shape.
const ICONS = {
  files: 'M3.5 17V7A1.5 1.5 0 0 1 5 5.5h4l2 2h8A1.5 1.5 0 0 1 20.5 9v8a1.5 1.5 0 0 1-1.5 1.5H5A1.5 1.5 0 0 1 3.5 17z',
  menu: 'M4.5 7h15M4.5 12h15M4.5 17h15',
  look: 'M12 20.5a8.5 8.5 0 1 0 0-17 8.5 8.5 0 0 0 0 17zM12 3.5v17M15 5v14M18 7.5v9',
  swap: 'M7.5 4.5v15M4 16l3.5 3.5L11 16M16.5 19.5v-15M13 8l3.5-3.5L20 8',
  net: 'M12 8.5a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5zM5.5 20.5a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5zM18.5 20.5a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5zM12 8.5v3.5M5.5 15.5V12h13v3.5',
  bell: 'M6.5 16.5V11a5.5 5.5 0 0 1 11 0v5.5l1.5 1.5H5zM10 20.5h4',
  mail: 'M4.5 6h15A1.5 1.5 0 0 1 21 7.5v9a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 16.5v-9A1.5 1.5 0 0 1 4.5 6zM3.5 7.5l8.5 6 8.5-6',
  clock: 'M12 20.5a8.5 8.5 0 1 0 0-17 8.5 8.5 0 0 0 0 17zM12 7.5V12l3 2',
  person: 'M12 11.5A3.75 3.75 0 1 0 12 4a3.75 3.75 0 0 0 0 7.5zM5 20c.4-3.6 3.2-5.5 7-5.5s6.6 1.9 7 5.5',
  star: 'M12 4l2.5 5.1 5.5.8-4 3.9.95 5.6L12 16.7l-4.95 2.7L8 13.8 4 9.9l5.5-.8z',
  inbox: 'M4 13.5l2.3-7.4A1.5 1.5 0 0 1 7.7 5h8.6a1.5 1.5 0 0 1 1.4 1.1l2.3 7.4V18a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 18zM4 13.5h4.5a3.5 3.5 0 0 0 7 0H20',
  server: 'M5.5 4.5h13A1.5 1.5 0 0 1 20 6v3.5a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 9.5V6a1.5 1.5 0 0 1 1.5-1.5zM5.5 13h13a1.5 1.5 0 0 1 1.5 1.5V18a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 18v-3.5A1.5 1.5 0 0 1 5.5 13zM7.5 7.75h.01M7.5 16.25h.01',
  shield: 'M12 3.5l7 2.8v5.2c0 4.3-2.9 7.5-7 9-4.1-1.5-7-4.7-7-9V6.3z',
  chart: 'M5 19.5V13M10 19.5V5M15 19.5V9.5M20 19.5V15',
  pause: 'M9 6v12M15 6v12', play: 'M8.5 5.5l9.5 6.5-9.5 6.5z',
  file: 'M7 3.5h6.5L18.5 8.5V19a1.5 1.5 0 0 1-1.5 1.5H7A1.5 1.5 0 0 1 5.5 19V5A1.5 1.5 0 0 1 7 3.5zM13.5 3.5v5h5',
  image: 'M5.5 4.5h13a1.5 1.5 0 0 1 1.5 1.5v12a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 18V6a1.5 1.5 0 0 1 1.5-1.5zM4 16l4.5-4.5 4 4 2.5-2.5 5 4.5M15.2 9h.01',
  video: 'M4.5 6h10A1.5 1.5 0 0 1 16 7.5v9a1.5 1.5 0 0 1-1.5 1.5h-10A1.5 1.5 0 0 1 3 16.5v-9A1.5 1.5 0 0 1 4.5 6zM16 10.5l5-2.5v8l-5-2.5',
  audio: 'M9 17.5V6l10-2v11.5M9 17.5a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0zM19 15.5a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0z',
  doc: 'M7 3.5h6.5L18.5 8.5V19a1.5 1.5 0 0 1-1.5 1.5H7A1.5 1.5 0 0 1 5.5 19V5A1.5 1.5 0 0 1 7 3.5zM13.5 3.5v5h5M9 12.5h6M9 16h4',
  archive: 'M4 5h16v4H4zM5.5 9v9A1.5 1.5 0 0 0 7 19.5h10a1.5 1.5 0 0 0 1.5-1.5V9M10 12.5h4',
  code: 'M8.5 7.5L4 12l4.5 4.5M15.5 7.5L20 12l-4.5 4.5',
  '3d': 'M12 3.5l7.5 4.25v8.5L12 20.5l-7.5-4.25v-8.5zM4.5 7.75L12 12l7.5-4.25M12 12v8.5',
  search: 'M10.75 17a6.25 6.25 0 1 0 0-12.5 6.25 6.25 0 0 0 0 12.5zM15.3 15.3L20 20',
  link: 'M10 14.2a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1M14 9.8a4 4 0 0 0-5.7 0l-3 3A4 4 0 0 0 11 18.5l1-1',
  devices: 'M4.5 5h12A1.5 1.5 0 0 1 18 6.5V9M12 16H4.5A1.5 1.5 0 0 1 3 14.5v-8A1.5 1.5 0 0 1 4.5 5M7 19.5h5M16.5 11.5h3A1.5 1.5 0 0 1 21 13v5.5a1.5 1.5 0 0 1-1.5 1.5h-3a1.5 1.5 0 0 1-1.5-1.5V13a1.5 1.5 0 0 1 1.5-1.5z',
  key: 'M8 19.5a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM10.9 12.6L19.5 4M15.5 8l3 3',
  gear: 'M12 15.2a3.2 3.2 0 1 0 0-6.4 3.2 3.2 0 0 0 0 6.4zM10.3 3.5h3.4l.5 2.4 1.7 1 2.3-.8 1.7 2.9-1.8 1.6v2l1.8 1.6-1.7 2.9-2.3-.8-1.7 1-.5 2.4h-3.4l-.5-2.4-1.7-1-2.3.8-1.7-2.9 1.8-1.6v-2L4.1 9l1.7-2.9 2.3.8 1.7-1z',
  chevron: 'M9.5 6l6 6-6 6', back: 'M14.5 6l-6 6 6 6', up: 'M12 19V5.5M6.5 11L12 5.5l5.5 5.5', down: 'M6 9.5l6 6 6-6',
  x: 'M6.5 6.5l11 11M17.5 6.5l-11 11',
  check: 'M5 12.5l4.5 4.5L19 7.5',
  download: 'M12 4v11M7.5 10.5L12 15l4.5-4.5M5 19.5h14',
  upload: 'M12 15V4M7.5 8.5L12 4l4.5 4.5M5 19.5h14',
  copy: 'M10 8.5h8.5A1.5 1.5 0 0 1 20 10v8.5a1.5 1.5 0 0 1-1.5 1.5H10a1.5 1.5 0 0 1-1.5-1.5V10A1.5 1.5 0 0 1 10 8.5zM5.5 15.5A1.5 1.5 0 0 1 4 14V5.5A1.5 1.5 0 0 1 5.5 4H14a1.5 1.5 0 0 1 1.5 1.5',
  trash: 'M4.5 7h15M9.5 7V5A1.5 1.5 0 0 1 11 3.5h2A1.5 1.5 0 0 1 14.5 5v2M6.5 7l.8 12a1.5 1.5 0 0 0 1.5 1.5h6.4a1.5 1.5 0 0 0 1.5-1.5l.8-12M10.3 11v5.5M13.7 11v5.5',
  edit: 'M4.5 19.5l.8-3.8L16 5l3 3L8.3 18.7zM13.5 7.5l3 3',
  move: 'M3.5 17V7A1.5 1.5 0 0 1 5 5.5h4l2 2h8A1.5 1.5 0 0 1 20.5 9v8a1.5 1.5 0 0 1-1.5 1.5H5A1.5 1.5 0 0 1 3.5 17zM9 13h6M12.5 10.5L15 13l-2.5 2.5',
  plus: 'M12 5v14M5 12h14',
  newfolder: 'M3.5 17V7A1.5 1.5 0 0 1 5 5.5h4l2 2h8A1.5 1.5 0 0 1 20.5 9v8a1.5 1.5 0 0 1-1.5 1.5H5A1.5 1.5 0 0 1 3.5 17zM12 10.5v5M9.5 13h5',
  more: '!M12 7.5a1.6 1.6 0 1 0 0-3.2 1.6 1.6 0 0 0 0 3.2zM12 13.6a1.6 1.6 0 1 0 0-3.2 1.6 1.6 0 0 0 0 3.2zM12 19.7a1.6 1.6 0 1 0 0-3.2 1.6 1.6 0 0 0 0 3.2z',
  list: 'M8.5 6.5H20M8.5 12H20M8.5 17.5H20M4.5 6.5h.01M4.5 12h.01M4.5 17.5h.01',
  grid: 'M5 4.5h4.5V9H5zM14.5 4.5H19V9h-4.5zM5 14.5h4.5V19H5zM14.5 14.5H19V19h-4.5z',
  help: 'M12 20.5a8.5 8.5 0 1 0 0-17 8.5 8.5 0 0 0 0 17zM9.6 9.7a2.4 2.4 0 1 1 3.4 2.2c-.7.3-1 .8-1 1.6M12 16.4h.01',
  sort: 'M8 5v14M4.5 15.5L8 19l3.5-3.5M16 19V5M12.5 8.5L16 5l3.5 3.5',
  lock: 'M7 10.5h10A1.5 1.5 0 0 1 18.5 12v6.5A1.5 1.5 0 0 1 17 20H7a1.5 1.5 0 0 1-1.5-1.5V12A1.5 1.5 0 0 1 7 10.5zM8.5 10.5V7.5a3.5 3.5 0 0 1 7 0v3',
  warn: 'M12 4.5l8.5 15h-17zM12 10.5v4M12 17h.01',
  stop: 'M12 20.5a8.5 8.5 0 1 0 0-17 8.5 8.5 0 0 0 0 17zM6 6l12 12',
  open: 'M13.5 4.5h6v6M19.5 4.5L11 13M17.5 13.5V18a1.5 1.5 0 0 1-1.5 1.5H6A1.5 1.5 0 0 1 4.5 18V8A1.5 1.5 0 0 1 6 6.5h4.5',
  print: 'M7 9V4.5h10V9M7 16.5H5.5A1.5 1.5 0 0 1 4 15v-4.5A1.5 1.5 0 0 1 5.5 9h13a1.5 1.5 0 0 1 1.5 1.5V15a1.5 1.5 0 0 1-1.5 1.5H17M7 14h10v5.5H7z',
  retry: 'M19 5v4.5h-4.5M19 9.5A7.5 7.5 0 1 0 19.5 13',
  restore: 'M5 5v4.5h4.5M5 9.5A7.5 7.5 0 1 1 4.5 13',
  desk: 'M5 4.5h14A1.5 1.5 0 0 1 20.5 6v8.5A1.5 1.5 0 0 1 19 16H5a1.5 1.5 0 0 1-1.5-1.5V6A1.5 1.5 0 0 1 5 4.5zM12 16v3.5M8.5 19.5h7',
  laptop: 'M6.5 5.5h11A1.5 1.5 0 0 1 19 7v8.5H5V7a1.5 1.5 0 0 1 1.5-1.5zM2.5 18.5h19',
  phone: 'M8.5 3.5h7A1.5 1.5 0 0 1 17 5v14a1.5 1.5 0 0 1-1.5 1.5h-7A1.5 1.5 0 0 1 7 19V5a1.5 1.5 0 0 1 1.5-1.5zM10.8 17.7h2.4',
  nas: 'M6 3.5h12A1.5 1.5 0 0 1 19.5 5v14a1.5 1.5 0 0 1-1.5 1.5H6A1.5 1.5 0 0 1 4.5 19V5A1.5 1.5 0 0 1 6 3.5zM8.5 7v7M12 7v7M15.5 7v7M8.5 17.3h.01',
  drive: 'M4.5 13.5h15V18a1.5 1.5 0 0 1-1.5 1.5H6A1.5 1.5 0 0 1 4.5 18zM4.5 13.5l2.2-8h10.6l2.2 8M16.2 16.5h.01',
  globe: 'M12 20.5a8.5 8.5 0 1 0 0-17 8.5 8.5 0 0 0 0 17zM3.5 12h17M12 3.5c5 5 5 12 0 17M12 3.5c-5 5-5 12 0 17',
};
// The one drawn in color: a folder, its back and its front.
const folderIcon = cls => svg('svg', { viewBox: '0 0 24 24', class: `icon folder ${cls}`, 'aria-hidden': 'true' },
  svg('path', { class: 'f-back', d: 'M2.5 6.7c0-1.2.9-2.1 2.1-2.1h4c.6 0 1.1.2 1.5.6l1.5 1.5h7.8c1.2 0 2.1.9 2.1 2.1V14h-19z' }),
  svg('path', { class: 'f-front', d: 'M2.5 10.5c0-1.1.8-1.9 1.9-1.9h15.2c1.1 0 1.9.8 1.9 1.9v6.8c0 1.2-.9 2.1-2.1 2.1H4.6c-1.2 0-2.1-.9-2.1-2.1z' }));
export function icon(name, cls = '') {
  if (name === 'folder') return folderIcon(cls);
  const d = ICONS[name] || ICONS.file;
  const fill = d[0] === '!';
  return svg('svg', { viewBox: '0 0 24 24', class: `icon ${fill ? 'solid ' : ''}${cls}`, 'aria-hidden': 'true' }, svg('path', { d: fill ? d.slice(1) : d }));
}

export const KIND = {
  windows: { word: 'Windows PC', icon: 'desk' }, mac: { word: 'Mac', icon: 'laptop' }, linux: { word: 'Linux computer', icon: 'desk' },
  nas: { word: 'NAS', icon: 'nas' }, android: { word: 'Android phone', icon: 'phone' }, ios: { word: 'iPhone or iPad', icon: 'phone' }, web: { word: 'Browser', icon: 'globe' },
};
export const kindOf = k => KIND[k] || { word: 'Device', icon: 'desk' };

// ---- formatting ----

export function size(n) {
  if (n == null) return '';
  if (n < 1000) return plural(n, 'byte');
  const u = ['KB', 'MB', 'GB', 'TB', 'PB'];
  let i = -1;
  do { n /= 1024; i++; } while (n >= 999.5 && i < u.length - 1);
  return (n >= 99.5 || i === 0 ? n.toFixed(0) : n.toFixed(1)) + ' ' + u[i];
}
export const plural = (n, one, many = one + 's') => `${n.toLocaleString('en-US')} ${n === 1 ? one : many}`;

// The wording is English; whether a clock shows 14:00 or 2:00 PM follows the person's system.
const h12 = !['h23', 'h24'].includes(new Intl.DateTimeFormat(undefined, { hour: 'numeric' }).resolvedOptions().hourCycle);
const clock = d => d.toLocaleTimeString('en-US', { hour: 'numeric', minute: '2-digit', hour12: h12 });
const dayStart = d => new Date(d.getFullYear(), d.getMonth(), d.getDate());
function dayWord(d) {
  const n = Math.round((dayStart(d) - dayStart(new Date())) / 864e5);
  if (n === 0) return 'today';
  if (n === -1) return 'yesterday';
  if (n === 1) return 'tomorrow';
  const o = { month: 'short', day: 'numeric' };
  if (d.getFullYear() !== new Date().getFullYear() && Math.abs(n) > 180) o.year = 'numeric';
  return d.toLocaleDateString('en-US', o);
}
export function when(t) { // "today, 2:14 PM"
  if (!t) return '';
  const d = new Date(t * 1000);
  return `${dayWord(d)}, ${clock(d)}`;
}
export function shortDate(t) { // for a column: the time today, else the date
  if (!t) return '';
  const d = new Date(t * 1000), w = dayWord(d);
  return w === 'today' ? clock(d) : w[0].toUpperCase() + w.slice(1);
}
export const date = t => { const w = dayWord(new Date(t * 1000)); return w; };
export const cap = s => s && s[0].toUpperCase() + s.slice(1);
export const base = p => p.slice(p.lastIndexOf('/') + 1);
export const parent = p => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '');

// ---- requests ----

export class ApiError extends Error {
  constructor(msg, status, data) { super(msg); this.status = status; this.data = data || {}; this.code = this.data.code || ''; }
  // the device a request was for didn't answer
  get away() { return this.status === 502 || this.status === 503 || this.status === 504; }
}
const sentence = s => { s = cap(String(s).trim()); return /[.?]$/.test(s) ? s : s + '.'; };

let again = null;
export const askAgainWith = fn => { again = fn; };
// The server's own page and the program on a computer lose their other end in different ways.
export let away = `${APP} isn\u2019t running on this device. Start it, then try again.`;
export const setAway = t => { away = t; };

export async function api(path, opts = {}) {
  const { method = 'GET', body, signal, ok } = opts;
  const o = { method, signal, headers: { 'X-Burrow': '1', ...(ok && { 'X-Burrow-OK': ok }) } };
  if (body !== undefined) { o.body = JSON.stringify(body); o.headers['Content-Type'] = 'application/json'; }
  let r;
  try { r = await fetch(path, o); } catch (e) {
    if (e.name === 'AbortError') throw e;
    dispatchEvent(new Event('burrow-down'));
    throw new ApiError(away, 0);
  }
  let data = null;
  try { data = await r.json(); } catch { /* an empty answer */ }
  if (r.status === 401 && !opts.guess) dispatchEvent(new Event('burrow-locked')); // guess: a wrong password is no lost session
  // what outlasts a session asks once more: for an OK to this very call, or who sits here.
  // asked: the page has just asked the same thing itself
  if (r.status === 403 && (data?.code === 'password' || data?.code === 'ok') && !opts.sure && again) {
    if (data.code === 'ok' && opts.asked || await again(data)) return api(path, { ...opts, sure: true, ok: data.ok });
    throw new ApiError('Nothing was changed.', 403, {});
  }
  // a NAS behind Cloudflare can't keep a request open for minutes, so it says when to ask again
  if (r.status === 503 && data?.code === 'saving') { await new Promise(ok => setTimeout(ok, 1000)); return api(path, opts); }
  if (!r.ok) throw new ApiError(sentence(data?.error || `That didn\u2019t work (error ${r.status})`), r.status, data);
  return data;
}
export const post = (p, body = {}, opts = {}) => api(p, { method: 'POST', body, ...opts });
export const peerURL = (dev, path, q) => `/api/peer/${encodeURIComponent(dev)}/api/${path}` + (q ? '?' + new URLSearchParams(q) : '');

export function store(key, val) {
  try {
    if (val === undefined) return JSON.parse(localStorage.getItem('burrow.' + key));
    if (val === null) localStorage.removeItem('burrow.' + key); else localStorage.setItem('burrow.' + key, JSON.stringify(val));
  } catch { /* storage can be off */ }
  return null;
}

// ---- small controls ----

export function btn(label, onclick, { ic, cls = '', type = 'button', ...rest } = {}) {
  return h('button', { type, class: 'btn ' + cls, onclick, ...rest }, ic && icon(ic), h('span', {}, label));
}
export function iconBtn(ic, label, onclick, { cls = '', ...rest } = {}) {
  return h('button', { type: 'button', class: 'iconbtn ' + cls, 'aria-label': label, onclick, ...rest }, icon(ic));
}
// busy runs fn with the button disabled, so nothing is sent twice.
export async function busy(b, fn) {
  if (b.getAttribute('aria-disabled') === 'true') return;
  b.setAttribute('aria-disabled', 'true');
  const t = setTimeout(() => b.classList.add('working'), 250);
  try { return await fn(); } finally { clearTimeout(t); b.classList.remove('working'); b.removeAttribute('aria-disabled'); }
}
export function segmented(label, options, value, onchange) {
  const name = 'seg' + Math.random().toString(36).slice(2);
  return h('div', { class: 'seg', role: 'radiogroup', 'aria-label': label }, options.map(([v, text, ic]) =>
    h('label', {}, h('input', { type: 'radio', name, value: v, checked: v === value, onchange: () => onchange(v) }),
      h('span', {}, ic ? [icon(ic), h('span', { class: 'sr' }, text)] : text))));
}
export function toggle(checked, onchange, attrs = {}) {
  return h('input', { type: 'checkbox', role: 'switch', class: 'switch', checked, onchange: e => onchange(e.target.checked, e.target), ...attrs });
}

// place puts a floating box under (or over) what opened it, inside the window.
function place(box, at, gap = 4) {
  const r = at.getBoundingClientRect ? at.getBoundingClientRect() : at;
  const w = box.offsetWidth, ht = box.offsetHeight;
  let x = r.width === 0 ? r.left : Math.max(r.left, r.right - w) === r.left ? r.left : r.right - w;
  x = Math.min(Math.max(8, x), innerWidth - w - 8);
  let y = r.bottom + gap;
  if (y + ht > innerHeight - 8) y = Math.max(8, r.top - gap - ht);
  box.style.left = x + 'px';
  box.style.top = y + 'px';
}

// menu opens a list of actions: [label, icon, fn, {danger, checked, sep}]. On a phone it is a bottom sheet.
export function menu(at, items, title) {
  $('.menu')?.hidePopover?.();
  const back = document.activeElement;
  const m = h('div', { class: 'menu', role: 'menu', popover: 'auto', 'aria-label': title || 'Actions' },
    title && h('div', { class: 'menu-title', 'aria-hidden': 'true' }, title),
    items.filter(Boolean).map(([label, ic, fn, o = {}]) => h('button', {
      type: 'button', role: o.checked == null ? 'menuitem' : 'menuitemradio', 'aria-checked': o.checked == null ? null : String(o.checked), tabindex: -1,
      class: (o.danger ? 'danger ' : '') + (o.sep ? 'sep' : ''),
      onclick: () => { m.hidePopover(); fn(); },
    }, o.checked == null ? icon(ic) : o.checked ? icon('check') : h('span', { class: 'icon' }), h('span', {}, label))));
  (at.closest?.('dialog') || document.body).append(m);
  const btns = $$('button', m);
  m.addEventListener('keydown', e => {
    const i = btns.indexOf(document.activeElement);
    const to = { ArrowDown: (i + 1) % btns.length, ArrowUp: (i - 1 + btns.length) % btns.length, Home: 0, End: btns.length - 1 }[e.key];
    if (to != null) { e.preventDefault(); btns[to].focus(); }
    if (e.key === 'Tab') { e.preventDefault(); m.hidePopover(); }
    e.stopPropagation();
  });
  m.addEventListener('toggle', e => {
    if (e.newState !== 'closed') return;
    const had = m.contains(document.activeElement) || document.activeElement === document.body;
    m.remove();
    if (had && back?.isConnected) back.focus({ preventScroll: true });
  });
  m.showPopover();
  if (!matchMedia('(max-width: 700px)').matches) place(m, at);
  btns[0]?.focus({ preventScroll: true });
}

// dialog shows a modal. body(close) returns its contents. Resolves when it closes.
// Over the viewer it takes the viewer's own place, so there is never a second one on top.
// typing: Escape in a field with something typed in it leaves the field. The next one closes
// what the field is in, and what was typed there is gone.
export function typing(e) {
  const f = e.target;
  if (e.key !== 'Escape' || e.defaultPrevented || !f.matches?.('textarea, input:not([type=checkbox], [type=radio], [type=button], [type=submit])') || f.value === f.defaultValue) return false;
  e.preventDefault(); e.stopPropagation();
  f.blur();
  return true;
}

export function dialog(title, body, { cls = '', onclose, label } = {}) {
  const v = $('.viewer[open]');
  if (v && !$('dialog[open]:not(.viewer)')) return inside(v, title, body, { cls, onclose, label });
  const back = document.activeElement;
  const id = 'd' + Math.random().toString(36).slice(2);
  const d = h('dialog', { class: 'dialog ' + cls, 'aria-labelledby': title ? id : null, 'aria-label': title ? null : label });
  const close = v => { d.returnValue = ''; d.result = v; d.close(); };
  const inner = h('div', { class: 'dialog-in' },
    title && h('header', {}, h('h2', { id }, title), iconBtn('x', 'Close', () => close(), { cls: 'plain' })));
  add(inner, [body(close, d)]);
  d.append(inner);
  // a press that starts and ends outside the box closes it
  let down = false;
  d.addEventListener('keydown', typing);
  d.addEventListener('pointerdown', e => { down = e.target === d; });
  d.addEventListener('click', e => { if (e.target === d && down) close(); });
  document.body.append(d);
  d.showModal();
  if (!d.contains(document.activeElement) || document.activeElement.closest('header')) {
    const f = $('[autofocus], .dialog-in > :not(header) :is(input, button, select, textarea, a[href])', d);
    f?.focus();
  }
  return new Promise(done => d.addEventListener('close', () => {
    keepToast(d);
    d.remove();
    onclose?.();
    if (back?.isConnected) back.focus({ preventScroll: true });
    done(d.result);
  }, { once: true }));
}

function inside(v, title, body, { cls, onclose, label }) {
  $('.dialog', v)?.done();
  const back = document.activeElement, id = 'd' + Math.random().toString(36).slice(2), rest = [...v.children];
  return new Promise(done => {
    const el = h('section', { class: 'dialog ' + cls, role: 'group', 'aria-labelledby': title ? id : null, 'aria-label': title ? null : label, onkeydown: e => e.stopPropagation() });
    const close = r => {
      if (gone) return;
      gone = true;
      v.removeEventListener('cancel', esc, true); v.removeEventListener('close', shut);
      el.remove(); rest.forEach(x => { x.inert = false; });
      onclose?.();
      if (back?.isConnected) back.focus({ preventScroll: true });
      done(r);
    };
    let gone = false;
    const esc = e => { e.preventDefault(); e.stopImmediatePropagation(); close(); }, shut = () => close();
    el.done = shut;
    add(el, [h('div', { class: 'dialog-in' }, title && h('header', {}, h('h2', { id }, title), iconBtn('x', 'Close', () => close(), { cls: 'plain' })), body(close, el))]);
    v.addEventListener('cancel', esc, true); v.addEventListener('close', shut);
    rest.forEach(x => { x.inert = true; });
    v.append(el);
    $('[autofocus], .dialog-in > :not(header) :is(input, button, select, textarea, a[href])', el)?.focus();
  });
}

export function confirm({ title, text, action, danger = true, typed }) {
  return dialog(title, close => {
    const field = typed && h('input', { type: 'text', autocomplete: 'off', autocapitalize: 'off', spellcheck: 'false', id: 'typed' });
    const go = h('button', { class: 'btn ' + (danger ? 'bad' : 'primary'), type: 'submit', autofocus: !typed, disabled: !!typed }, action);
    field?.addEventListener('input', () => { go.disabled = field.value.trim().toLowerCase() !== typed.trim().toLowerCase(); });
    return h('form', { onsubmit: e => { e.preventDefault(); close(true); } },
      [].concat(text).filter(Boolean).map(t => h('p', {}, t)),
      typed && h('label', { class: 'field' }, h('span', {}, `Type ${typed} to confirm`), field),
      h('div', { class: 'actions' }, btn('Cancel', () => close(false)), go));
  }, { cls: 'narrow' });
}

// keepToast moves a message out of a dialog that is about to go away.
export function keepToast(d) { const t = $('.toast:not(.news)', d); if (t) ($('#status') || document.body).prepend(t); }

export function say(text) { const l = $('#live'); l.textContent = ''; setTimeout(() => { l.textContent = text; }, 30); }

// toast: one line with at most one action. It has a place of its own in the frame (#status,
// with what is running), so it never lies over something in use. Errors stay longer.
let toastTimer;
export function toast(text, action, fn, ms) {
  $('.toast:not(.news, .hint)')?.remove();
  clearTimeout(toastTimer);
  const t = h('div', { class: 'toast' }, h('span', {}, text),
    action && h('button', { type: 'button', class: 'btn', onclick: () => { t.remove(); fn(); } }, action),
    iconBtn('x', 'Close', () => t.remove(), { cls: 'plain' }));
  // a modal makes the page behind it untouchable, so the message goes on top of it
  ($$('dialog[open]').pop() || $('#status') || document.body).prepend(t);
  say(text + (action ? `. ${action} is available.` : ''));
  const arm = () => { clearTimeout(toastTimer); toastTimer = setTimeout(() => t.remove(), ms || (action ? 10000 : 6000)); };
  for (const ev of ['pointerenter', 'focusin']) t.addEventListener(ev, () => clearTimeout(toastTimer));
  for (const ev of ['pointerleave', 'focusout']) t.addEventListener(ev, arm);
  arm();
}

export async function copy(text, b, done = 'Copied') {
  let ok = true;
  try { await navigator.clipboard.writeText(text); } catch {
    const t = h('textarea', { class: 'sr', readonly: true }, text);
    (b?.closest('dialog') || document.body).append(t);
    t.select();
    ok = document.execCommand('copy');
    t.remove();
    b?.focus();
  }
  if (b) {
    const s = $('span', b) || b, old = b.dataset.label || (b.dataset.label = s.textContent);
    s.textContent = ok ? done : 'Couldn\u2019t copy';
    clearTimeout(b.t);
    b.t = setTimeout(() => { s.textContent = old; }, 1600);
  }
  say(ok ? done : 'Couldn\u2019t copy. Select the text and copy it yourself.');
}

// loading shows nothing for a moment, so quick answers never flash a spinner.
export const loading = (text = 'Loading') => h('div', { class: 'loading', role: 'status' }, h('span', { class: 'spinner' }), h('span', {}, text));

export function empty(title, text, ...actions) {
  return h('div', { class: 'empty' }, h('h2', {}, title), text && h('p', {}, text), actions.some(Boolean) && h('div', { class: 'actions' }, actions));
}
// field: a label above a control
export const field = (label, control, ...extra) => h('label', { class: 'field' }, h('span', {}, label), control, extra);
export const input = (attrs = {}) => h('input', { type: 'text', autocomplete: 'off', spellcheck: 'false', ...attrs });
export function select(label, options, value, onchange) {
  const el = h('select', { 'aria-label': label, onchange: () => onchange?.(el.value) }, options.map(([v, t]) => h('option', { value: v }, t)));
  el.value = value;
  return el;
}
export function ago(t) { // for lists of what happened
  const s = Date.now() / 1000 - t;
  return s < 90 ? 'just now' : s < 3600 ? `${Math.round(s / 60)} min ago` : s < 6 * 3600 ? `${plural(Math.round(s / 3600), 'hour')} ago` : when(t);
}
export function section(title, ...kids) {
  return h('section', { class: 'group' }, title && h('h2', {}, title), h('div', { class: 'section' }, kids));
}
// row: label on the left, control on the right
export function row(label, control, { note, ic, cls = '', forId } = {}) {
  return h(forId ? 'label' : 'div', { class: 'row ' + cls, for: forId }, ic && icon(ic, 'lead'),
    h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, label), note && h('span', { class: 'note' }, note)), ...[control].flat());
}
// digitsOut shows six digits large, the same way on both devices.
export const digitsOut = code => h('div', { class: 'digits-out', role: 'img', 'aria-label': `The digits are ${[...code].join(' ')}` }, [...code].map((d, i) => h('span', { class: i === 3 ? 'gap' : '' }, d)));
export function errorLine() { return h('p', { class: 'err', role: 'alert' }); }
export function fail(el, e) { put(el, icon('warn'), h('span', {}, e.message || String(e))); }
