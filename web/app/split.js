// List and detail: the list on the page, the detail on the sheet beside it, or one after
// the other on a phone.
import { h, put, icon, $$ } from './util.js';
import { href } from './state.js';
import { beside, wide, sideEl } from './side.js';

export function split(box, { view }) {
  const left = h('div', { class: 'split-list' });
  box.append(left);
  let shown = null, was = false;
  return {
    wide,
    has: () => !!shown,
    list(...kids) {
      const f = left.contains(document.activeElement) && document.activeElement.getAttribute('href');
      put(left, kids);
      if (f) $$('a', left).find(a => a.getAttribute('href') === f)?.focus({ preventScroll: true });
    },
    detail(node, back) {
      shown = node;
      const chosen = location.hash.split('?')[0].split('/').length > 2;
      beside(node && h('div', {}, h('a', { class: 'btn plain back', href: href(view) }, icon('back'), h('span', {}, back)), node), { page: chosen });
      if (!wide() && chosen && node && !was) sideEl().querySelector('.d-title')?.focus({ preventScroll: true });
      was = chosen && !!node;
    },
    mark(id) { for (const a of $$('[data-id]', left)) if (a.dataset.id === id && wide()) a.setAttribute('aria-current', 'true'); else a.removeAttribute('aria-current'); },
    // room keeps the detail's place while it is still being read
    room() { if (wide() && !shown) beside(h('div', {})); },
    leave() { beside(null); },
  };
}
