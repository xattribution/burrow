// Signing in to a server that shows this app in the browser: the ways it offers on one page.
import { h, put, busy, errorLine, fail, field } from './util.js';
import { brandButton } from './welcome.js';

export function signIn(box, site, done) {
  const err = errorLine(), ways = site.connect.providers || ['password'], brands = ways.filter(w => w === 'google' || w === 'apple');
  const next = new URLSearchParams(location.search).get('next') || '/';
  const user = h('input', { type: 'text', name: 'user', autocomplete: 'username', autocapitalize: 'none', spellcheck: 'false', required: true, autofocus: !brands.length });
  const pass = h('input', { type: 'password', name: 'password', autocomplete: 'current-password', required: true });
  const code = h('input', { type: 'text', name: 'code', autocomplete: 'one-time-code', inputmode: 'numeric', class: 'mono', placeholder: '000000' });
  const second = field('Code from your authenticator app', code);
  second.hidden = true;
  const go = h('button', { class: 'btn big primary', type: 'submit' }, h('span', {}, 'Sign in'));
  const form = h('form', { onsubmit: e => {
    e.preventDefault();
    busy(go, async () => {
      put(err);
      const r = await fetch('/api/login', { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-Burrow': '1' }, body: JSON.stringify({ user: user.value, password: pass.value, code: code.value }) }).catch(() => null);
      const d = r ? await r.json().catch(() => ({})) : {};
      if (r?.ok) { if (next !== '/' && /^\/(signin|device)(\?|$)/.test(next)) location.replace(next); else done(); return; }
      if (d.need_code) { second.hidden = false; code.required = true; code.focus(); return; }
      fail(err, r ? d.error || 'Signing in didn\u2019t work.' : 'The server didn\u2019t answer.');
      pass.select();
    });
  } }, field('Username', user), field('Password', pass), second, err, go);
  const url = b => `/api/signin/${b}?` + new URLSearchParams({ next });
  put(box, h('main', { class: 'gate door', id: 'main' }, h('div', { class: 'gate-in' }, h('img', { class: 'mark-app', src: '/app/icon.svg', alt: '', width: 56, height: 56 }), h('h1', { tabindex: -1 }, 'Sign in'),
    brands.length > 0 && h('div', { class: 'brands' }, brands.map(b => brandButton(b, () => { location.href = url(b); }))),
    brands.length > 0 && ways.includes('password') && h('div', { class: 'or' }, h('span', {}, 'or')),
    ways.includes('password') ? form : err)));
}
