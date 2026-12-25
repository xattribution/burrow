// The file list: rows or a grid, drawn only for what is on screen, so a folder with
// tens of thousands of files opens and scrolls like one with ten.
import { h, icon, size, shortDate, iconBtn, peerURL } from './util.js';

const coarse = matchMedia('(pointer: coarse)');
const THUMB = new Set(['jpg', 'jpeg', 'png', 'gif', 'webp', 'bmp']);
const byName = new Intl.Collator('en-US', { numeric: true, sensitivity: 'base' });
export const kindIcon = e => (e.dir ? 'folder' : { image: 'image', video: 'video', audio: 'audio', doc: 'doc', archive: 'archive', code: 'code', '3d': '3d' }[e.kind] || 'file');

export function sortEntries(es, { by, desc }) {
  const f = { name: (a, b) => byName.compare(a.name, b.name), mtime: (a, b) => a.mtime - b.mtime, size: (a, b) => a.size - b.size }[by] || ((a, b) => byName.compare(a.name, b.name));
  return [...es].sort((a, b) => (b.dir - a.dir) || (desc ? -1 : 1) * f(a, b) || byName.compare(a.name, b.name));
}

export function thumb(dev, e, cls = 'pic') {
  const box = h('span', { class: `${cls} k-${e.dir ? 'folder' : 'file'}` }, icon(kindIcon(e)), !e.dir && e.ext && h('span', { class: 'ext', 'aria-hidden': 'true' }, e.ext));
  if (!e.dir && THUMB.has(e.ext)) {
    const img = h('img', { alt: '', decoding: 'async', draggable: 'false', src: peerURL(dev, 'thumb', { path: e.path, v: e.mtime }), onload: () => box.classList.add('has'), onerror: () => img.remove() });
    box.append(img);
  }
  return box;
}

export class FileList {
  // on: { open(entry), menu(entry, anchor), select(set), drop(entry) , href(entry), warm(entry) }
  constructor(dev, on) {
    this.dev = dev; this.on = on;
    this.entries = []; this.sel = new Set(); this.active = 0; this.anchor = 0; this.nodes = new Map(); this.picking = false;
    this.canvas = h('div', { class: 'canvas', role: 'rowgroup' });
    this.el = h('div', { class: 'files', role: 'grid', 'aria-multiselectable': 'true', 'aria-label': 'Files' }, this.canvas);
    this.onview = () => { if (!this.raf) this.raf = requestAnimationFrame(() => { this.raf = 0; this.draw(); }); };
    addEventListener('scroll', this.onview, { passive: true });
    this.ro = new ResizeObserver(this.onview);
    this.ro.observe(this.el);
    this.el.addEventListener('keydown', e => this.key(e));
    this.el.addEventListener('click', e => this.click(e));
    // focus can arrive without a key press (a screen reader, a click): follow it
    this.el.addEventListener('focusin', e => { const r = e.target.closest('[data-i]'); if (r && +r.dataset.i !== this.active) { this.active = +r.dataset.i; this.mark(); } });
    this.el.addEventListener('contextmenu', e => {
      const en = this.at(e.target);
      if (!en) return;
      e.preventDefault();
      if (this.touching) return; // holding a finger down selects instead
      this.on.menu(en, { getBoundingClientRect: () => new DOMRect(e.clientX, e.clientY, 0, 0) });
    });
    // press and hold selects on a touch screen
    let hold;
    const stop = () => clearTimeout(hold);
    this.el.addEventListener('pointerdown', e => {
      stop();
      this.touching = e.pointerType === 'touch';
      this.held = false;
      const en = this.at(e.target);
      if (en?.dir) this.on.warm?.(en);
      if (e.pointerType !== 'touch' || !en || e.target.closest('button, .tick')) return;
      hold = setTimeout(() => { this.held = true; this.toggle(en); navigator.vibrate?.(10); }, 450);
    });
    for (const t of ['pointerup', 'pointercancel', 'pointermove']) this.el.addEventListener(t, e => { if (t !== 'pointermove' || Math.abs(e.movementX) + Math.abs(e.movementY) > 6) stop(); });
    this.el.addEventListener('pointerover', e => { const en = e.pointerType === 'mouse' && this.at(e.target); if (en?.dir) { clearTimeout(this.warmT); this.warmT = setTimeout(() => this.on.warm?.(en), 80); } });
  }
  destroy() { removeEventListener('scroll', this.onview); this.ro.disconnect(); cancelAnimationFrame(this.raf); this.dead = true; }

  set(entries, { grid, sort, locked, keep }) {
    const act = this.entries[this.active]?.path;
    const had = keep && this.el.contains(document.activeElement);
    this.grid = grid; this.locked = locked;
    this.entries = sortEntries(entries, sort);
    this.index = new Map(this.entries.map((e, i) => [e.path, i]));
    if (keep) this.sel = new Set([...this.sel].filter(p => this.index.has(p))); else this.sel.clear();
    this.active = keep ? Math.min(this.index.get(act) ?? this.active, Math.max(0, this.entries.length - 1)) : 0;
    this.nodes.clear();
    this.canvas.replaceChildren();
    this.el.classList.toggle('grid', grid);
    this.el.setAttribute('aria-rowcount', this.entries.length);
    this.draw();
    if (had) this.focus(this.active);
    this.on.select(this.sel);
  }
  get chosen() { return this.entries.filter(e => this.sel.has(e.path)); }
  at(t) { const r = t.closest?.('[data-i]'); return r && this.entries[+r.dataset.i]; }

  measure() {
    const w = this.canvas.clientWidth;
    if (this.grid) {
      const min = w < 560 ? 150 : 168, gap = w < 560 ? 12 : 20;
      const cols = Math.max(2, Math.floor((w + gap) / (min + gap)));
      const cw = (w - gap * (cols - 1)) / cols;
      return { cols, cw, gap, rh: Math.round(cw * 0.7) + 52 + gap };
    }
    return { cols: 1, cw: w, gap: 0, rh: coarse.matches || w < 560 ? 60 : 48 };
  }
  draw() {
    if (this.dead || !this.el.isConnected) return;
    const m = this.m = this.measure(), n = this.entries.length;
    if (!m.cw) return;
    const total = Math.ceil(n / m.cols) * m.rh - m.gap;
    this.canvas.style.height = Math.max(0, total) + 'px';
    const top = this.canvas.getBoundingClientRect().top;
    const a = Math.max(0, (Math.floor(-top / m.rh) - 5) * m.cols);
    const b = Math.min(n, (Math.ceil((innerHeight - top) / m.rh) + 5) * m.cols);
    for (const [i, el] of this.nodes) if ((i < a || i >= b) && !el.contains(document.activeElement)) { el.remove(); this.nodes.delete(i); }
    let prev = null;
    for (let i = a; i < b; i++) {
      let el = this.nodes.get(i);
      if (!el) { el = this.row(this.entries[i], i); this.nodes.set(i, el); if (prev) prev.after(el); else this.canvas.prepend(el); }
      const x = (i % m.cols) * (m.cw + m.gap), y = Math.floor(i / m.cols) * m.rh;
      el.style.transform = `translate(${x}px,${y}px)`;
      el.style.width = m.cw + 'px';
      el.style.height = m.rh - m.gap + 'px';
      prev = el;
    }
    this.mark();
  }
  row(e, i) {
    const a = h('a', { class: 'fname', href: this.on.href(e), tabindex: -1, draggable: 'false' }, e.name);
    const kids = [
      h('span', { class: 'tick', role: 'presentation' }, icon('check')),
      thumb(this.dev, e),
      h('span', { class: 'names', role: 'gridcell' }, a, e.shared > 0 && h('span', { class: 'shared' }, icon('link'), h('span', { class: 'sr' }, 'Has a link'))),
      h('span', { class: 'date num', role: 'gridcell' }, shortDate(e.mtime)),
      h('span', { class: 'size num', role: 'gridcell' }, e.dir ? '' : size(e.size)),
      h('span', { class: 'act', role: 'gridcell' }, iconBtn('more', `Actions for ${e.name}`, ev => { ev.stopPropagation(); this.on.menu(e, ev.currentTarget); }, { cls: 'plain', tabindex: -1, 'aria-haspopup': 'menu' })),
    ];
    const el = h('div', { class: 'file', role: 'row', 'data-i': i, 'aria-rowindex': i + 1, tabindex: -1 }, kids);
    if (e.dir && this.on.drop) el.dataset.drop = e.path;
    if (this.on.drag && !coarse.matches) { el.draggable = true; el.addEventListener('dragstart', ev => this.on.drag(ev, this.sel.has(e.path) ? this.chosen : [e])); }
    return el;
  }
  mark() {
    this.el.classList.toggle('picking', this.sel.size > 0 || this.picking);
    for (const [i, el] of this.nodes) {
      const on = this.sel.has(this.entries[i]?.path);
      el.setAttribute('aria-selected', on);
      el.classList.toggle('seen', !!this.seen && this.entries[i]?.path === this.seen);
      el.tabIndex = i === this.active ? 0 : -1;
    }
  }
  // look marks the one that is shown beside the list. open puts it there, which can leave the
  // list less room: the row stays where it was on the screen.
  look(path, open) {
    this.seen = path;
    const i = this.index.get(path), was = this.nodes.has(i) && this.inView(i) && this.nodes.get(i).getBoundingClientRect().top;
    open?.();
    this.draw();
    if (was) { const m = this.m; scrollBy(0, this.canvas.getBoundingClientRect().top + Math.floor(i / m.cols) * m.rh - was); this.draw(); }
    if (i != null && !(this.nodes.has(i) && this.inView(i))) { const m = this.m || this.measure(); scrollBy(0, this.canvas.getBoundingClientRect().top + Math.floor(i / m.cols) * m.rh - innerHeight / 2); this.draw(); }
    this.mark();
  }
  inView(i) { const r = this.nodes.get(i).getBoundingClientRect(); return r.top >= 60 && r.bottom <= innerHeight; }
  busy(e) { const el = this.nodes.get(this.index.get(e.path)); el?.classList.add('busy'); }

  changed() { this.mark(); this.on.select(this.sel); }
  toggle(e, range) {
    const i = this.index.get(e.path);
    if (range) { const [a, b] = [this.anchor, i].sort((x, y) => x - y); for (let k = a; k <= b; k++) this.sel.add(this.entries[k].path); } else {
      if (this.sel.has(e.path)) this.sel.delete(e.path); else this.sel.add(e.path);
      this.anchor = i;
    }
    this.active = i;
    this.changed();
  }
  clear() { this.sel.clear(); this.picking = false; this.changed(); }
  all() { this.entries.forEach(e => this.sel.add(e.path)); this.changed(); }
  click(ev) {
    if (this.held) { this.held = false; ev.preventDefault(); return; }
    const e = this.at(ev.target);
    if (!e || ev.target.closest('button')) return;
    const link = ev.target.closest('a');
    if (link && (ev.ctrlKey || ev.metaKey) && !ev.target.closest('.tick') && e.dir && !this.sel.size) return; // open in a new tab
    ev.preventDefault();
    this.active = this.index.get(e.path);
    if (ev.target.closest('.tick') || ev.shiftKey || ev.ctrlKey || ev.metaKey || this.picking || (this.sel.size && coarse.matches)) { this.toggle(e, ev.shiftKey); return; }
    this.mark();
    this.on.open(e);
  }
  focus(i) {
    if (!this.entries.length) return;
    this.active = Math.max(0, Math.min(this.entries.length - 1, i));
    const m = this.m || this.measure();
    // bring it into view first: it may not be drawn yet
    const y = this.canvas.getBoundingClientRect().top + Math.floor(this.active / m.cols) * m.rh;
    const low = innerHeight - (parseInt(getComputedStyle(document.body).getPropertyValue('--bottom')) || 0) - 16;
    if (y < 72) scrollBy(0, y - 72); else if (y + m.rh > low) scrollBy(0, y + m.rh - low);
    this.draw();
    this.nodes.get(this.active)?.focus({ preventScroll: true });
  }
  key(ev) {
    if (ev.target.closest('button') && ev.key !== 'Escape') return;
    const e = this.entries[this.active], c = this.m?.cols || 1;
    if (!e) return;
    const page = Math.max(1, Math.floor(innerHeight / (this.m?.rh || 48)) - 2) * c;
    const step = { ArrowDown: c, ArrowUp: -c, ArrowRight: this.grid ? 1 : 0, ArrowLeft: this.grid ? -1 : 0, PageDown: page, PageUp: -page, Home: -1e9, End: 1e9 }[ev.key];
    if (step) {
      ev.preventDefault();
      const to = this.active + step;
      if (Math.abs(step) === c && (to < 0 || to >= this.entries.length)) return;
      if (ev.shiftKey && !this.sel.size) this.anchor = this.active;
      this.focus(to);
      if (ev.shiftKey) this.toggle(this.entries[this.active], true); else { this.mark(); this.on.move?.(this.entries[this.active]); }
      return;
    }
    const k = ev.key;
    const act = {
      Enter: () => this.on.open(e, true), ' ': () => this.toggle(e, ev.shiftKey), Escape: () => (this.sel.size || this.picking ? this.clear() : this.on.shut?.()),
      Delete: () => this.on.del?.(this.sel.size ? this.chosen : [e]), F2: () => this.on.rename?.(e), Backspace: () => this.on.up?.(),
      ContextMenu: () => this.on.menu(e, this.nodes.get(this.active)), a: (ev.ctrlKey || ev.metaKey) && (() => this.all()),
    }[k];
    if (k === 'F10' && ev.shiftKey) { ev.preventDefault(); this.on.menu(e, this.nodes.get(this.active)); return; }
    if (act) { ev.preventDefault(); act(); return; }
    if (k.length === 1 && !ev.ctrlKey && !ev.metaKey && !ev.altKey && k !== '/') { // type to jump
      clearTimeout(this.typeT);
      this.typed = (this.typed || '') + k.toLowerCase();
      this.typeT = setTimeout(() => { this.typed = ''; }, 700);
      const n = this.entries.length, from = this.active + (this.typed.length === 1 ? 1 : 0);
      for (let j = 0; j < n; j++) { const at = (from + j) % n; if (this.entries[at].name.toLowerCase().startsWith(this.typed)) { this.focus(at); break; } }
    }
  }
}

// plainRows draws a short list (search results, a device's folders) with the same looks.
export function plainRow(dev, e, { href, open, note, menu, right, label }) {
  return h('div', { class: 'file plain' }, thumb(dev, e),
    h('span', { class: 'names' }, h('a', { class: 'fname', href, onclick: ev => { if (ev.ctrlKey || ev.metaKey) return; ev.preventDefault(); open(); } }, label || e.name), note && h('span', { class: 'note' }, note)),
    right != null && h('span', { class: 'size num' }, right),
    menu ? h('span', { class: 'act' }, iconBtn('more', `Actions for ${e.name}`, ev => menu(e, ev.currentTarget), { cls: 'plain', 'aria-haspopup': 'menu' })) : icon('chevron', 'go'));
}
// ghosts keep the room of rows whose number is known
export const ghosts = (n, two) => Array.from({ length: n }, () => h('div', { class: 'file plain ghost', 'aria-hidden': 'true' }, h('span', { class: 'pic' }), h('span', { class: 'names' }, h('span', { class: 'fname' }, '\u00a0'), two && h('span', { class: 'note' }, '\u00a0'))));
export function skeleton(n = 8) { return h('div', { class: 'skeleton', 'aria-hidden': 'true' }, Array.from({ length: n }, () => h('div', {}, h('span', {}), h('span', {})))); }

