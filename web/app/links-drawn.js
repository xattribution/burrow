// How a device is connected, drawn. The line stands for the real link: short and solid
// on the same network, longer and solid when direct, thin while a device is on but nothing has been opened yet, passing through a lock when it goes
// through the Connect server, broken when the device can't be reached.
import { svg } from './util.js';
import { reachable } from './state.js';

const kind = d => (d.this ? 'this' : reachable(d) ? d.link : 'offline');

// miniLink is the small one beside a device's name.
export function miniLink(d, w = 34) {
  const k = kind(d), y = 8;
  if (k === 'this') return svg('svg', { class: 'mini', viewBox: '0 0 8 16', width: 8, height: 16, 'aria-hidden': 'true' }, svg('circle', { cx: 4, cy: y, r: 3.5, class: 'dot' }));
  const end = k === 'home' ? w * .62 : w - 3;
  return svg('svg', { class: 'mini ' + k, viewBox: `0 0 ${k === 'home' ? end + 3 : w} 16`, width: k === 'home' ? end + 3 : w, height: 16, 'aria-hidden': 'true' },
    ...line(k, 3, end, y, w > 60 ? 1.3 : 1), svg('circle', { cx: 3, cy: y, r: 2.5, class: 'dot' }), svg('circle', { cx: end, cy: y, r: 2.5, class: k === 'offline' ? 'dot open' : 'dot' }));
}
function line(k, a, b, y, s = 1) {
  if (k === 'offline') return [svg('path', { d: `M${a + 5} ${y}H${b - 4}`, class: 'ln broken' })];
  if (k !== 'relay') return [svg('path', { d: `M${a} ${y}H${b}`, class: ['home', 'direct'].includes(k) ? 'ln' : 'ln thin' })];
  const m = (a + b) / 2, w = 4.5 * s, t = y - 1.5 * s, r = 2.7 * s;
  return [svg('path', { d: `M${a} ${y}H${m - w - 2}M${m + w + 2} ${y}H${b}`, class: 'ln' }),
    svg('rect', { x: m - w, y: t, width: 2 * w, height: 6.5 * s, rx: 1.5 * s, class: 'dot' }),
    svg('path', { d: `M${m - r} ${t}v${-1.6 * s}a${r} ${r} 0 0 1 ${2 * r} 0v${1.6 * s}`, class: 'ln thin' })];
}

// treeLink is the branch from this device's line to one device in the Devices list.
export function treeLink(d, wide) {
  const k = kind(d), full = wide ? 104 : 46, end = k === 'home' ? Math.round(full * .42) : full, y = 12;
  return svg('svg', { class: 'branch ' + k, viewBox: `0 0 ${end} 24`, width: end, height: 24, 'aria-hidden': 'true' },
    ...line(k, 0, end, y, wide ? 1.5 : 1.150));
}
