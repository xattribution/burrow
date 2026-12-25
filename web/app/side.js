// The sheet beside the list: a preview, what is known about the chosen row, or a form such
// as making a link. The files stay in view next to it. Without room for two it is a page of
// its own, with a way back.
import { h, put, icon, iconBtn, dialog, typing, $ } from './util.js';

const roomy = matchMedia('(min-width: 860px)');
export const wide = () => roomy.matches;
const base = h('div', { class: 'side-base split-detail' });
const el = h('aside', { class: 'side', hidden: true, 'aria-label': 'Details' }, base);
const forms = []; // open ones, the last on top
let shown = false, paged = false, lay = '', at = 0;

export const sideEl = () => el;
function fit() {
  const top = forms.at(-1);
  const on = !!top || shown && (roomy.matches || paged), page = on && !roomy.matches;
  for (const f of forms) f.el.hidden = f !== top;
  base.hidden = !!top || !shown;
  el.hidden = !on;
  const now = on ? (page ? 'page' : 'beside') : '';
  if (now === lay) return;
  if (page) at = scrollY;
  const was = lay;
  lay = now;
  document.body.classList.toggle('has-side', now === 'beside');
  document.body.classList.toggle('side-page', page);
  if (page) scrollTo(0, 0); else if (was === 'page') scrollTo(0, at);
}
roomy.addEventListener('change', fit);

// beside shows a node under any open form. page: worth a page of its own when there is no room.
export function beside(node, { page = false } = {}) {
  put(base, node);
  shown = !!node; paged = page;
  fit();
}
export const formOpen = () => forms.length > 0;
// a form closes when one goes elsewhere, but not one that asks to stay
export function closeForms() { for (const f of [...forms].reverse()) if (!f.keep) f.close(); }

// panel has the shape of dialog(): body(close) returns the contents, and it resolves when closed.
export function panel(title, body, { onclose, cls = '', keep = false } = {}) {
  if ($('dialog[open]') || !el.isConnected) return dialog(title, body, { onclose, cls });
  const back = document.activeElement;
  return new Promise(done => {
    const id = 'p' + Math.random().toString(36).slice(2), inner = forms.length > 0;
    const close = v => {
      const i = forms.indexOf(f);
      if (i < 0) return;
      forms.splice(i, 1);
      f.el.remove(); fit(); onclose?.();
      if (back?.isConnected) back.focus({ preventScroll: true });
      done(v);
    };
    const f = { close, keep, el: h('section', { class: 'panel ' + cls, 'aria-labelledby': id, onkeydown: e => { if (typing(e)) $('h2', f.el).focus({ preventScroll: true }); else if (e.key === 'Escape' && !e.defaultPrevented) { e.preventDefault(); e.stopPropagation(); close(); } } }) };
    put(f.el, h('header', {}, inner && iconBtn('back', 'Back', () => close(), { cls: 'plain' }), h('h2', { id, tabindex: -1 }, title), !inner && iconBtn('x', 'Close', () => close(), { cls: 'plain' })), h('div', { class: 'panel-in' }, body(close)));
    forms.push(f); el.append(f.el); fit();
    if (!f.el.contains(document.activeElement)) ($('[autofocus]', f.el) || $('h2', f.el)).focus({ preventScroll: true });
  });
}
export const sideHead = (title, close, ic) => h('header', {}, ic && icon(ic, 'lead'), h('h2', { class: 'd-title', tabindex: -1 }, title), close && iconBtn('x', 'Close', close, { cls: 'plain only-wide' }));
