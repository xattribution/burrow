// The door of a server that shows this app in the browser: signing in with the ways it
// offers, taking an invitation, and setting it up when it is new. All on one calm page.
import { APP, h, put, icon, btn, busy, copy, errorLine, fail, field } from './util.js';
import { brandButton } from './welcome.js';

const ask = async (path, body) => {
  let r;
  try { r = await fetch(path, body ? { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-Burrow': '1' }, body: JSON.stringify(body) } : {}); } catch { throw new Error('The server didn\u2019t answer.'); }
  const d = await r.json().catch(() => ({}));
  if (r.ok) return d;
  const m = d.error || 'That didn\u2019t work.';
  throw Object.assign(new Error(m[0].toUpperCase() + m.slice(1) + (/[.?]$/.test(m) ? '' : '.')), { status: r.status, d });
};

// nextStep is the page a device's or an AI's sign-in goes on to. Only the server's own three
// pages are taken, so a link can't send anyone elsewhere. again=1: another person signs in.
export function nextStep() {
  const q = new URLSearchParams(location.search), next = q.get('next') || '';
  if (!/^\/((signin|device)(\?|$)|\?connect=[a-z0-9]{24}$)/.test(next)) return null;
  const [path, query = ''] = next.split(/\?(.*)/s), parts = query.split('&').filter(Boolean), rest = parts.filter(x => x !== 'again=1');
  return { url: path + (rest.length ? '?' + rest.join('&') : ''), again: q.get('again') === '1' || rest.length < parts.length };
}
// goNext leaves for that page, but not twice in a row: it sends back whoever it doesn't know.
export function goNext(next) {
  let last = null;
  try { last = JSON.parse(sessionStorage.getItem('burrow.next')); } catch { /* storage can be off */ }
  if (last?.url === next.url && Date.now() - last.at < 10000) return false;
  try { sessionStorage.setItem('burrow.next', JSON.stringify({ url: next.url, at: Date.now() })); } catch { /* the same */ }
  location.replace(next.url);
  return true;
}
const inHash = k => new URLSearchParams(location.hash.slice(1)).get(k) || '';
const invitation = () => inHash('invite');
export const mailedLink = () => inHash('reset');

const door = (box, title, ...kids) => {
  put(box, h('main', { class: 'gate door', id: 'main' }, h('div', { class: 'gate-in' }, h('img', { class: 'mark-app', src: '/app/icon.svg', alt: '', width: 56, height: 56 }), h('h1', { tabindex: -1 }, title), kids)));
  (box.querySelector('[autofocus]') || box.querySelector('h1')).focus({ preventScroll: true });
  document.title = `${title} \u2013 ${APP}`;
};
const submit = text => h('button', { class: 'btn big primary', type: 'submit' }, h('span', {}, text));
const start = (provider, more, err) => ask('/api/signin/start', { provider, ...more }).then(v => { location.href = v.url; }, x => fail(err, x));

export function signIn(box, site, done) {
  if (site.setup_done === false) { setUp(box, site, done); return; }
  if (invitation()) { invited(box, site, done); return; }
  if (mailedLink()) { fromMail(box, site, done); return; }
  const next = nextStep(), offered = site.connect.signin || {}, brands = offered.providers || [];
  const entered = () => { if (!next || !goNext(next)) done(); };
  const err = errorLine();
  if (offered.setup_for) { mustEnroll(box, offered, entered, () => { put(box); done(); }); return; }
  if (offered.code_for) { // after Google or Apple, for someone with two-factor sign-in
    const code = codeField(), go = submit('Continue');
    door(box, 'Sign in', h('form', { onsubmit: e => {
      e.preventDefault();
      busy(go, async () => { put(err); try { const v = await ask('/api/signin/code', { code: code.value }); if (/^\/(signin|device|\?)/.test(v.next)) location.replace(v.next); else done(); } catch (x) { fail(err, x); code.select(); } });
    } }, field('Username', h('input', { type: 'text', value: offered.code_for, readonly: true })), field('Code from your authenticator app', code), err, go));
    code.focus();
    return;
  }
  const user = h('input', { type: 'text', name: 'user', autocomplete: 'username', autocapitalize: 'none', spellcheck: 'false', required: true, autofocus: !brands.length });
  const pass = h('input', { type: 'password', name: 'password', autocomplete: 'current-password', required: true });
  const code = codeField(), second = field('Code from your authenticator app', code);
  second.hidden = true; code.required = false;
  const go = submit('Sign in');
  const form = h('form', { onsubmit: e => {
    e.preventDefault();
    busy(go, async () => {
      put(err);
      try { await ask('/api/login', { user: user.value, password: pass.value, code: code.value }); entered(); } catch (x) {
        if (x.d?.need_code) { second.hidden = false; code.required = true; code.focus(); return; }
        fail(err, x);
        (second.hidden ? pass : code).select();
      }
    });
  } }, field('Username', user), field('Password', pass), second, err, go);
  door(box, 'Sign in',
    offered.note && h('p', { class: 'err', role: 'alert' }, icon('warn'), h('span', {}, offered.note)),
    brands.length > 0 && [h('div', { class: 'brands' }, brands.map(p => brandButton(p.id, () => start(p.id, { for: 'login', next: next?.url || '/' }, err), `Continue with ${p.name}`))), h('div', { class: 'or' }, h('span', {}, 'or'))],
    form, offered.forgot && btn('Forgot password?', () => forgot(box, user.value, () => signIn(box, site, done)), { cls: 'plain' }));
}
const codeField = () => h('input', { type: 'text', name: 'code', autocomplete: 'one-time-code', inputmode: 'numeric', class: 'mono', placeholder: '000000', required: true });

// authenticator is the form that puts this account into an authenticator app, at the door and
// in Settings. send() turns it on and answers with the recovery codes; more is what else it
// asks for.
export function authenticator(d, send, done, more) {
  const box = h('div', {}), err = errorLine(), code = codeField(), ok = submit('Turn on');
  code.autofocus = true;
  put(box, h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => { put(err); try {
    const codes = (await send(code.value)).recovery_codes, c = btn('Copy codes', () => copy(codes.join('\n'), c), { ic: 'copy', cls: 'copy' });
    put(box, h('p', {}, h('b', {}, 'Save these codes now. Each one signs you in once if the phone is lost.')), h('pre', { class: 'code' }, codes.join('\n')), h('div', { class: 'actions start' }, c), h('div', { class: 'actions foot' }, btn('I saved them', done, { cls: 'primary big' })));
  } catch (x) { fail(err, x); code.select(); } }); } },
  h('div', { class: 'qr-row' }, h('div', { class: 'qr' }, h('img', { src: d.qr, alt: 'QR code for the authenticator app', width: 200, height: 200 }))), h('div', { class: 'field' }, h('span', {}, 'Or type this into the app'), h('code', { class: 'join-code' }, d.secret)),
  field('Code from the app', code), more, err, h('div', { class: 'actions foot' }, ok)));
  return box;
}

// mustEnroll: this server asks everyone for an authenticator app, and this person has none
async function mustEnroll(box, { setup_for: who, setup_password }, entered, again) {
  const title = 'Set up an authenticator app', out = btn('Use another username', async () => { await ask('/api/logout', {}).catch(() => {}); again(); }, { cls: 'plain' });
  const pass = setup_password && h('input', { type: 'password', autocomplete: 'current-password', required: true });
  try { door(box, title, h('p', {}, `${who} needs one to sign in here.`), authenticator(await ask('/api/2fa/start', {}), code => ask('/api/2fa/enable', { code, password: pass ? pass.value : '' }), entered, pass && field('Password', pass)), out); } catch (x) { const err = errorLine(); fail(err, x); door(box, title, err, out); }
}

// forgot answers the same whether there is such a person or not
function forgot(box, name, back) {
  const err = errorLine(), user = h('input', { type: 'text', name: 'user', autocomplete: 'username', autocapitalize: 'none', spellcheck: 'false', required: true, autofocus: true, value: name }), go = submit('Send link');
  const cancel = () => btn('Back to sign in', back, { cls: 'plain' });
  door(box, 'Forgot password', h('form', { onsubmit: e => { e.preventDefault(); busy(go, async () => { put(err); try { await ask('/api/signin/forgot', { user: user.value }); door(box, 'Check your email', h('p', {}, 'If ', h('b', {}, user.value.trim()), ' has a recovery email, a link is on its way. It works once, for 30 minutes.'), cancel()); } catch (x) { fail(err, x); } }); } }, field('Username', user), err, go), cancel());
}

// fromMail: the link in that mail. It asks for a new password, or for someone whose password
// is off it only signs in.
async function fromMail(box, site, done) {
  const token = mailedLink(), err = errorLine(), leave = to => history.replaceState(null, '', '/' + to);
  try {
    const v = await ask('/api/signin/reset', { token }), code = codeField(), go = submit(v.password ? 'Set password' : 'Sign in');
    const pass = h('input', { type: 'password', autocomplete: 'new-password', minlength: 10, required: true, placeholder: 'At least 10 characters', autofocus: true });
    door(box, v.password ? 'New password' : 'Sign in', h('form', { onsubmit: e => { e.preventDefault(); busy(go, async () => { put(err); try { await ask('/api/signin/reset', { token, go: true, password: v.password ? pass.value : '', code: v.code ? code.value : '' }); leave(v.password ? '' : '#/settings/sign-in'); done(); } catch (x) { fail(err, x); } }); } },
      field('Username', h('input', { type: 'text', autocomplete: 'username', value: v.username, readonly: true })), v.password && field('New password', pass), v.code && field('Code from your authenticator app', code), err, go));
  } catch (x) { fail(err, x); door(box, 'Link from your email', err, btn('Sign in', () => { leave(''); signIn(box, site, done); }, { cls: 'big' })); }
}

// invited: someone without a password picks the Google or Apple account they will use here
async function invited(box, site, done) {
  const err = errorLine(), invite = invitation(), brands = site.connect.signin?.providers || [];
  const over = () => { history.replaceState(null, '', '/'); signIn(box, site, done); };
  try {
    const { username } = await ask('/api/signin/invited', { invite });
    door(box, `Welcome, ${username}`, h('div', { class: 'brands' }, brands.map(p => brandButton(p.id, () => start(p.id, { for: 'invite', invite }, err), `Continue with ${p.name}`))), err);
  } catch (x) { fail(err, x); door(box, 'Invitation', err, btn('Sign in', over, { cls: 'big' })); }
}

// setUp: the first person. A new server asks for the key from its log, unless the browser
// runs on the server itself.
async function setUp(box, site, done, key = '') {
  const err = errorLine();
  if (site.needs_key && !key) {
    const f = h('input', { type: 'text', class: 'mono', autocomplete: 'off', spellcheck: 'false', required: true, autofocus: true, placeholder: 'From the server\u2019s log' }), go = submit('Continue');
    door(box, `Set up ${APP}`, h('form', { onsubmit: e => { e.preventDefault(); busy(go, async () => { put(err); try { await ask('/api/roots/available?key=' + encodeURIComponent(f.value.trim())); setUp(box, site, done, f.value.trim()); } catch (x) { fail(err, x.status === 403 ? new Error('That key is wrong.') : x); f.select(); } }); } }, field('Setup key', f), err, go));
    return;
  }
  const roots = await ask('/api/roots/available?key=' + encodeURIComponent(key)).catch(() => []);
  const user = h('input', { type: 'text', autocomplete: 'username', autocapitalize: 'none', spellcheck: 'false', placeholder: 'mara', required: true, autofocus: true });
  const pass = h('input', { type: 'password', autocomplete: 'new-password', minlength: 10, required: true, placeholder: 'At least 10 characters' });
  const picks = roots.map(r => h('input', { type: 'checkbox', class: 'check', value: r.name, checked: true }));
  const go = submit('Finish');
  door(box, `Set up ${APP}`, h('form', { onsubmit: e => {
    e.preventDefault();
    busy(go, async () => { put(err); try { await ask('/api/setup', { user: user.value.trim(), password: pass.value, public_url: '', roots: picks.filter(p => p.checked).map(p => p.value), key }); done(); } catch (x) { fail(err, x); } });
  } }, field('Username', user), field('Password', pass),
  h('fieldset', {}, h('legend', {}, 'Folders to show'), roots.length ? h('div', { class: 'section' }, picks.map(p => h('label', { class: 'row' }, icon('folder', 'lead'), h('span', { class: 'row-text' }, p.value), p))) : h('p', { class: 'note' }, 'No folders are mounted at /data yet.')), err, go));
}

// ---- once more, for what outlasts a session ----

// confirmAgain asks who sits at the browser, because they signed in a while ago. need says
// what someone without a password shows instead. util.js calls it and repeats the request.
export function againForm(close, { error, data }) {
  const err = errorLine(), need = data.need || '';
  if (need === 'google' || need === 'apple') {
    const name = need === 'google' ? 'Google' : 'Apple';
    return h('div', {}, h('p', {}, error), h('div', { class: 'brands' }, brandButton(need, () => start(need, { for: 'confirm' }, err), `Continue with ${name}`)), err);
  }
  const f = need === 'code' ? codeField() : h('input', { type: 'password', autocomplete: 'current-password', required: true });
  f.autofocus = true;
  const go = h('button', { class: 'btn primary', type: 'submit' }, h('span', {}, 'Continue'));
  return h('form', { onsubmit: e => { e.preventDefault(); busy(go, async () => { put(err); try { await ask('/api/app/confirm', { password: f.value }); close(true); } catch (x) { fail(err, x); f.select(); } }); } },
    field(need === 'code' ? 'Code from your authenticator app' : 'Password', f), err, h('div', { class: 'actions' }, btn('Cancel', () => close(false)), go));
}
export { ask, start };
