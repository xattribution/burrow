// The search field. The index and the search itself are fetched when the field is first
// used; everything else on these pages is plain HTML.
const box = document.querySelector('.find'), q = document.getElementById('q'), list = document.getElementById('results'), said = document.getElementById('said');
let ready, at = -1;

const load = () => (ready ||= Promise.all([import(box.dataset.code), fetch(box.dataset.index).then(r => { if (!r.ok) throw new Error(); return r.json(); })])
  .then(([m, data]) => { const ix = m.prepare(data); return s => m.search(ix, s); })
  .catch(() => { ready = null; return null; }));

function el(tag, attrs, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, v);
  e.append(...kids);
  return e;
}
const base = new URL(box.dataset.index, location).pathname.replace(/search\.json$/, '');

function item(r, i) {
  const sentence = el('span', { class: 'line' });
  let from = 0;
  for (const [a, b] of r.marks) { sentence.append(r.text.slice(from, a), el('mark', {}, r.text.slice(a, b))); from = b; }
  sentence.append(r.text.slice(from));
  const e = el('a', { href: base + r.url, role: 'option', id: 'r' + i, tabindex: '-1', 'aria-selected': 'false' },
    el('span', { class: 'name' }, el('b', {}, r.head || r.title), el('span', {}, r.head ? r.title : r.section)), sentence);
  e.addEventListener('pointermove', () => pick(i));
  e.addEventListener('click', () => { close(); q.blur(); });
  return e;
}
function pick(i) {
  if (i === at) return;
  const all = list.querySelectorAll('[role=option]');
  all[at]?.setAttribute('aria-selected', 'false');
  at = i;
  const e = all[at];
  if (e) { e.setAttribute('aria-selected', 'true'); e.scrollIntoView({ block: 'nearest' }); q.setAttribute('aria-activedescendant', e.id); } else q.removeAttribute('aria-activedescendant');
}
function close() { list.hidden = true; q.setAttribute('aria-expanded', 'false'); at = -1; q.removeAttribute('aria-activedescendant'); }

let turn = 0;
async function run() {
  const s = q.value.trim(), n = ++turn;
  if (!s) { list.replaceChildren(); close(); said.textContent = ''; return; }
  const find = await load();
  if (n !== turn) return;
  at = -1;
  q.removeAttribute('aria-activedescendant');
  const got = find ? find(s) : null;
  if (got?.length) {
    list.setAttribute('role', 'listbox');
    list.setAttribute('aria-label', 'Results');
    list.replaceChildren(...got.map(item));
    pick(0);
  } else {
    list.removeAttribute('role');
    list.replaceChildren(el('p', {}, got ? `Nothing found for \u201c${s}\u201d. Try fewer words, or ` : 'The search couldn\u2019t be loaded. You can ', el('a', { href: base }, 'look through all help'), '.'));
  }
  list.hidden = false;
  list.scrollTop = 0;
  q.setAttribute('aria-expanded', String(!!got?.length));
  said.textContent = got?.length ? `${got.length} ${got.length === 1 ? 'result' : 'results'}` : list.textContent;
}

q.addEventListener('focus', () => { load(); if (q.value.trim()) run(); });
q.addEventListener('input', run);
q.addEventListener('keydown', e => {
  const n = list.hidden ? 0 : list.querySelectorAll('[role=option]').length;
  if (e.key === 'ArrowDown' && n) { e.preventDefault(); pick((at + 1) % n); }
  else if (e.key === 'ArrowUp' && n) { e.preventDefault(); pick((at - 1 + n) % n); }
  else if (e.key === 'Enter') { e.preventDefault(); if (n) list.querySelectorAll('[role=option]')[Math.max(at, 0)].click(); }
  else if (e.key === 'Escape') { if (!list.hidden) { e.preventDefault(); close(); } else if (q.value) q.value = ''; else q.blur(); }
});
document.addEventListener('pointerdown', e => { if (!box.contains(e.target)) close(); });
box.addEventListener('focusout', e => { if (e.relatedTarget && !box.contains(e.relatedTarget)) close(); });
document.addEventListener('keydown', e => {
  if (e.defaultPrevented || e.target.closest('input, textarea')) return;
  if ((e.key === '/' && !e.ctrlKey && !e.metaKey && !e.altKey) || (e.key.toLowerCase() === 'k' && (e.ctrlKey || e.metaKey))) { e.preventDefault(); q.focus(); q.select(); }
});

// a link can carry a question: /help?q=stop+sharing
const asked = new URLSearchParams(location.search).get('q');
if (asked) { q.value = asked; q.focus(); run(); }

// the heading being read is marked in "On this page"
const here = [...document.querySelectorAll('.here a')];
if (here.length) {
  const heads = here.map(a => document.getElementById(a.hash.slice(1)));
  const mark = () => {
    let i = heads.findLastIndex(x => x.getBoundingClientRect().top < 140);
    if (scrollY > 0 && innerHeight + scrollY >= document.documentElement.scrollHeight - 2) i = heads.length - 1;
    here.forEach((a, k) => (k === i ? a.setAttribute('aria-current', 'true') : a.removeAttribute('aria-current')));
  };
  addEventListener('scroll', mark, { passive: true });
  mark();
}
// where you are in the contents, without moving the page itself
const cur = document.querySelector('.contents [aria-current]');
if (cur) { const c = cur.closest('.contents'); c.scrollTop = Math.max(0, cur.offsetTop - c.clientHeight / 2); }
