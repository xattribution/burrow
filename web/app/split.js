// List and detail: side by side when there is room, one after the other on a phone.
import { h, put, icon, $$ } from './util.js';
import { href } from './state.js';

const roomy = matchMedia('(min-width: 860px)');
export function split(box, { view }) {
  const left = h('div', { class: 'split-list' }), right = h('div', { class: 'split-detail' });
  const el = h('div', { class: 'split' }, left, right);
  box.append(el);
  let shown = null, chosen = false;
  const fit = () => { el.classList.toggle('only-detail', !roomy.matches && chosen && !!shown); el.classList.toggle('single', !shown); document.body.classList.toggle('in-detail', !roomy.matches && chosen && !!shown); };
  roomy.addEventListener('change', fit);
  return {
    wide: () => roomy.matches,
    has: () => !!shown,
    list(...kids) {
      const f = left.contains(document.activeElement) && document.activeElement.getAttribute('href');
      put(left, kids);
      if (f) $$('a', left).find(a => a.getAttribute('href') === f)?.focus({ preventScroll: true });
    },
    detail(node, back) {
      const was = !!shown && chosen;
      shown = node;
      chosen = location.hash.split('?')[0].split('/').length > 2;
      put(right, node && h('a', { class: 'btn plain back', href: href(view) }, icon('back'), h('span', {}, back)), node);
      fit();
      if (!roomy.matches && chosen && node && !was) { scrollTo(0, 0); right.querySelector('.d-title')?.focus({ preventScroll: true }); }
    },
    mark(id) { for (const a of $$('[data-id]', left)) if (a.dataset.id === id && roomy.matches) a.setAttribute('aria-current', 'true'); else a.removeAttribute('aria-current'); },
    leave() { roomy.removeEventListener('change', fit); document.body.classList.remove('in-detail'); },
  };
}
