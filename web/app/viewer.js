// Looking at one file in place, with the ones beside it one key, tap or swipe away.
import { h, put, iconBtn, btn, peerURL, loading, size, when, say, icon } from './util.js';
import { go, nameOf } from './state.js';
import { download, remove, fileMenu } from './actions.js';
import { shareSheet } from './share.js';
import { kindIcon } from './list.js';

const TEXT_MAX = 2 << 20;
// The same rules the device uses to decide what a browser can show.
export function previewKind(e) {
  const has = (...x) => x.includes(e.ext);
  if (e.kind === 'image' && has('jpg', 'jpeg', 'png', 'gif', 'webp', 'svg', 'avif', 'bmp')) return 'image';
  if (e.kind === 'video' && has('mp4', 'webm', 'm4v', 'mov')) return 'video';
  if (e.kind === 'audio' && has('mp3', 'm4a', 'ogg', 'opus', 'wav', 'flac', 'aac')) return 'audio';
  if (e.ext === 'pdf') return 'pdf';
  if (e.kind === 'code' || has('txt', 'md', 'csv', 'log')) return 'text';
  return '';
}

let v = null;
export function closeViewer(silent) { v?.shut(silent); }

// items: [{dev, e}]. at(item) is the address of one, so a preview can be reloaded and
// sent on; out is where closing leads. Without at (search) the address stays.
export function openViewer(items, i, { canWrite, at, out, gone }) {
  if (v) { v.to(i, items); return; }
  const back = document.activeElement;
  const stage = h('div', { class: 'stage' }), name = h('h2', { id: 'v-name' }), meta = h('span', { class: 'note num' });
  const prev = iconBtn('back', 'Previous', () => step(-1), { cls: 'nav-prev' }), next = iconBtn('chevron', 'Next', () => step(1), { cls: 'nav-next' });
  const more = iconBtn('more', 'More actions', ev => fileMenu(cur().dev, cur().e, ev.currentTarget, { canWrite, canShare: true }), { cls: 'plain', 'aria-haspopup': 'menu' });
  const d = h('dialog', { class: 'viewer', tabindex: -1, 'aria-labelledby': 'v-name' },
    h('header', {}, iconBtn('x', 'Close', () => leave(), { cls: 'plain' }), h('div', { class: 'v-title' }, name, meta),
      btn('Share', () => shareSheet(cur().dev, cur().e), { ic: 'link', cls: 'shrink' }),
      btn('Download', () => download(cur().dev, [cur().e]), { ic: 'download', cls: 'shrink' }),
      canWrite && btn('Delete', drop, { ic: 'trash', cls: 'shrink only-wide' }), more),
    stage, prev, next);
  const cur = () => items[i];
  let ctl, done = false;

  async function drop() {
    const x = cur();
    if (!await remove(x.dev, [x.e])) return;
    items = items.filter(y => y !== x);
    if (!items.length) { leave(); return; }
    i = Math.min(i, items.length - 1);
    if (at) go(at(cur()), true); else show();
  }
  function step(n) {
    const j = i + n;
    if (j < 0 || j >= items.length) return;
    i = j;
    if (at) history.replaceState(history.state, '', at(cur()));
    show();
  }
  function show() {
    const { dev, e } = cur(), kind = previewKind(e), src = peerURL(dev, 'raw', { path: e.path });
    ctl?.abort();
    ctl = new AbortController();
    name.textContent = name.title = e.name;
    meta.textContent = `${items.length > 1 ? `${(i + 1).toLocaleString('en-US')} of ${items.length.toLocaleString('en-US')}, ` : ''}${size(e.size)}`;
    prev.disabled = i === 0; next.disabled = i === items.length - 1;
    say(`${e.name}, ${i + 1} of ${items.length}`);
    const bad = () => put(stage, none(e, `${nameOf(dev)} didn\u2019t send this file, or it\u2019s damaged.`));
    const wait = setTimeout(() => stage.classList.add('waiting'), 250);
    const ready = () => { clearTimeout(wait); stage.classList.remove('waiting'); };
    ready();
    const token = ctl.signal;
    const swap = el => { if (!token.aborted) { ready(); put(stage, el); } };
    if (kind === 'image') {
      const img = h('img', { alt: e.name, class: 'shot', src });
      // the last picture stays until this one can be drawn
      img.decode().then(() => swap(img), () => { if (!token.aborted) { ready(); bad(); } });
      const t = setTimeout(() => stage.classList.add('waiting'), 250);
      token.addEventListener('abort', () => clearTimeout(t));
      img.addEventListener('load', () => clearTimeout(t));
      for (const n of [i + 1, i - 1]) { const y = items[n]; if (y && previewKind(y.e) === 'image' && y.e.size < 30e6) new Image().src = peerURL(y.dev, 'raw', { path: y.e.path }); }
    } else if (kind === 'video') swap(h('video', { src, controls: true, playsinline: true, autoplay: true, 'aria-label': e.name, onerror: () => !token.aborted && put(stage, none(e, 'This browser can\u2019t play this kind of video.')) }));
    else if (kind === 'audio') swap(h('div', { class: 'player' }, icon('audio'), h('b', {}, e.name), h('audio', { src, controls: true, autoplay: true, 'aria-label': e.name, onerror: () => !token.aborted && put(stage, none(e, 'This browser can\u2019t play this kind of audio.')) })));
    else if (kind === 'pdf' && navigator.pdfViewerEnabled !== false) pdf(e, src, token, swap, bad);
    else if (kind === 'text') text(e, src, token, swap);
    else swap(none(e, kind === 'pdf' ? 'This window can\u2019t show PDF files.' : ''));
  }
  // a frame can't say why it stayed empty, so the first bytes are looked at before
  async function pdf(e, src, signal, swap, bad) {
    try {
      const r = await fetch(src, { signal, headers: { Range: 'bytes=0-4' } });
      if (!r.ok) throw new Error();
      if (/deny/i.test(r.headers.get('X-Frame-Options') || '')) { swap(none(e, 'PDF files can\u2019t be shown in this window. Download it to read it.')); return; }
      swap(h('iframe', { src: src + '#view=FitH', title: e.name }));
    } catch (x) { if (x.name !== 'AbortError' && !signal.aborted) bad(); }
  }
  async function text(e, src, signal, swap) {
    try {
      if (e.size > TEXT_MAX) { swap(none(e, 'This text file is too large to show here.')); return; }
      const r = await fetch(src, { signal });
      if (!r.ok) throw new Error();
      const body = await r.text();
      swap(body.includes('\0') ? none(e, 'This doesn\u2019t look like text.') : h('pre', { tabindex: 0, 'aria-label': e.name }, body || h('span', { class: 'note' }, 'This file is empty.')));
    } catch (x) { if (x.name !== 'AbortError') swap(none(e, `${nameOf(cur().dev)} didn\u2019t send this file.`)); }
  }
  const none = (e, why) => h('div', { class: 'none' }, icon(kindIcon(e)), h('h3', {}, e.name), h('p', {}, why || 'There\u2019s no preview for this kind of file.'), h('p', { class: 'note' }, `${size(e.size)}, changed ${when(e.mtime)}`), btn('Download', () => download(cur().dev, [e]), { ic: 'download', cls: 'primary' }));

  function leave() { if (at) go(out, true); shut(!!at); }
  function shut() {
    if (done) return;
    done = true;
    ctl?.abort();
    v = null;
    put(stage);
    if (d.open) d.close();
    d.remove();
    if (gone) gone(cur()); else if (back?.isConnected) back.focus({ preventScroll: true });
  }
  d.addEventListener('cancel', ev => { ev.preventDefault(); leave(); });
  d.addEventListener('keydown', ev => {
    if (ev.target.closest('video, audio, pre, .menu') && !['Escape'].includes(ev.key)) return;
    if (ev.key === 'ArrowLeft') step(-1); else if (ev.key === 'ArrowRight') step(1);
    else if (ev.key === 'Delete' && canWrite) drop(); else return;
    ev.preventDefault();
  });
  let sx = null, sy;
  stage.addEventListener('touchstart', ev => { sx = ev.touches.length === 1 && (window.visualViewport?.scale || 1) < 1.05 && !ev.target.closest('video, audio, pre') ? ev.touches[0].clientX : null; sy = ev.touches[0].clientY; }, { passive: true });
  stage.addEventListener('touchend', ev => {
    if (sx == null) return;
    const dx = ev.changedTouches[0].clientX - sx, dy = ev.changedTouches[0].clientY - sy;
    if (Math.abs(dx) > 50 && Math.abs(dx) > 2 * Math.abs(dy)) step(dx < 0 ? 1 : -1);
  });
  document.body.append(d);
  d.showModal();
  d.focus();
  v = { shut, to(n, list) { if (list[n].e.path === cur().e.path) { items = list; i = n; return; } items = list; i = n; show(); } };
  show();
}
