// Settings, Signing in: one's own ways in, the second step, and for admins the keys from
// Google and Apple that make their buttons work.
import { h, put, icon, btn, busy, api, post, row, section, field, errorLine, fail, toast, plural, copy, toggle } from './util.js';
import { refresh } from './state.js';
import { panel } from './side.js';
import { start } from './signin.js';

export function signingPage(box, st, admin, again) {
  const err = errorLine();
  let v = null, providers = [];
  const trouble = x => fail(err, x);

  async function read() {
    [v, providers] = await Promise.all([api('/api/signin').catch(() => ({ providers: [], linked: [], password: true, two_factor: st.two_factor, here: false })), admin ? api('/api/signin/providers').catch(() => []) : []]);
    draw();
  }
  function draw() {
    if (v.note) trouble(new Error(v.note));
    const linked = id => v.linked.find(l => l.id === id);
    const act = (path, opts) => async e => { put(err); await busy(e.currentTarget, async () => { try { v = await api('/api/signin/linked/' + path, opts); again(); draw(); } catch (x) { trouble(x); } }); };
    const way = p => {
      const l = linked(p.id);
      return row(p.name, l ? btn('Unlink', act(p.id, { method: 'DELETE' }), { 'aria-label': `Unlink ${p.name}` })
        : v.here ? btn('Link', () => { put(err); sessionStorage.setItem('burrow.linking', '1'); return start(p.id, { for: 'link' }, err); }, { 'aria-label': `Link ${p.name}` })
          : h('a', { class: 'btn', href: v.url + '/?view=settings' }, `Link at ${new URL(v.url).host}`), { note: l ? l.email || 'Linked' : 'Not linked' });
    };
    put(box, section('', row('Username', h('span', { class: 'value' }, st.user)), row('Password', btn(v.password ? 'Change' : 'Set', password, { 'aria-label': v.password ? 'Change password' : 'Set a password' }), { note: v.password ? null : 'None yet' })), err,
      v.providers.length > 0 && section('Sign in with', v.providers.map(way)),
      section('Second step', row('Authenticator app', btn(v.two_factor ? 'Turn off' : 'Set up', v.two_factor ? stepOff : stepOn, { 'aria-label': v.two_factor ? 'Turn off the authenticator app' : 'Set up an authenticator app' }), { note: v.two_factor ? `On, ${plural(st.recovery_left, 'recovery code')} left` : 'Off' }),
        v.two_factor && v.linked.filter(l => l.on).map(l => row(`${l.name} is enough without the code`, toggle(l.trusted, on => trust(l, on), { 'aria-label': `${l.name} is enough without the code` })))),
      admin && providers.length > 0 && section('Google and Apple on this server', providers.map(p => h('button', { type: 'button', class: 'row', onclick: () => provider(p) }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, p.name), h('span', { class: 'note' + (p.error ? ' bad' : '') }, p.error || (p.on ? 'On' : 'Not set up'))), icon('chevron', 'go')))),
      h('div', { class: 'actions start' }, btn('Sign out', async () => { await post('/api/logout').catch(() => {}); refresh(); }, { cls: 'danger' })));
  }
  const pass = (label, auto, more) => { const f = h('input', { type: 'password', autocomplete: auto, required: true, ...more }); return [f, field(label, f)]; };
  const form = (title, name, make) => panel(title, close => {
    const e1 = errorLine(), ok = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, name)), [kids, run] = make(close);
    return h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => { put(e1); try { await run(close); } catch (x) { fail(e1, x); } }); } }, kids, e1, h('div', { class: 'actions foot' }, ok));
  });

  function password() {
    form(v.password ? 'Change password' : 'Set a password', v.password ? 'Change password' : 'Set password', close => {
      const [a, fa] = pass('Password now', 'current-password', { autofocus: true }), [b, fb] = pass('New password', 'new-password', { minlength: 10, placeholder: 'At least 10 characters' });
      return [[v.password && fa, fb], async () => { await post('/api/password', { current: v.password ? a.value : '', new: b.value }, { guess: true }); close(); toast(v.password ? 'Password changed' : 'Password set'); read(); again(); }];
    });
  }
  async function stepOn() {
    let d;
    try { d = await post('/api/2fa/start'); } catch (x) { trouble(x); return; }
    panel('Authenticator app', close => {
      const inn = h('div', {}), e1 = errorLine(), code = h('input', { type: 'text', inputmode: 'numeric', autocomplete: 'one-time-code', class: 'mono', placeholder: '000000', required: true, autofocus: true }), [pw, fpw] = pass('Password', 'current-password');
      const ok = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, 'Turn on'));
      put(inn, h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => { put(e1); try {
        const r = await post('/api/2fa/enable', { code: code.value, password: v.password ? pw.value : '' }, { guess: true });
        const codes = r.recovery_codes, c = btn('Copy codes', () => copy(codes.join('\n'), c), { ic: 'copy', cls: 'copy' });
        put(inn, h('p', {}, h('b', {}, 'Save these codes now. Each one signs you in once if the phone is lost.')), h('pre', { class: 'code' }, codes.join('\n')), h('div', { class: 'actions start' }, c), h('div', { class: 'actions foot' }, btn('I saved them', () => close(), { cls: 'primary big' })));
        read(); again();
      } catch (x) { fail(e1, x); code.select(); } }); } },
      h('div', { class: 'qr-row' }, h('div', { class: 'qr' }, h('img', { src: d.qr, alt: 'QR code for the authenticator app', width: 200, height: 200 }))), h('div', { class: 'field' }, h('span', {}, 'Or type this into the app'), h('code', { class: 'join-code' }, d.secret)),
      field('Code from the app', code), v.password && fpw, e1, h('div', { class: 'actions foot' }, ok)));
      return inn;
    });
  }
  function stepOff() {
    form('Turn off the second step', 'Turn off', close => {
      const code = h('input', { type: 'text', autocomplete: 'one-time-code', class: 'mono', placeholder: '000000', required: true, autofocus: true }), [pw, fpw] = pass('Password', 'current-password');
      return [[field('Code from the app, or a recovery code', code), v.password && fpw], async () => { await post('/api/2fa/disable', { code: code.value, password: v.password ? pw.value : '' }, { guess: true }); close(); toast('Turned off'); read(); again(); }];
    });
  }
  async function trust(l, on) {
    if (!on) { try { v = await api('/api/signin/linked/' + l.id, { method: 'PATCH', body: { trusted: false } }); } catch (x) { trouble(x); } draw(); return; }
    await form(`Sign in with ${l.name} alone`, 'Allow', close => {
      const code = h('input', { type: 'text', inputmode: 'numeric', autocomplete: 'one-time-code', class: 'mono', placeholder: '000000', required: true, autofocus: true });
      return [[field('Code from your authenticator app', code)], async () => { v = await api('/api/signin/linked/' + l.id, { method: 'PATCH', body: { trusted: true, code: code.value } }); close(); }];
    });
    draw();
  }
  function provider(p) {
    const env = p.from === 'env', google = p.id === 'google';
    panel(p.name, close => {
      const e1 = errorLine(), f = {}, ok = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, 'Save'));
      const inp = (key, label, value, more) => field(label, f[key] = h('input', { type: 'text', autocomplete: 'off', spellcheck: 'false', value: value || '', disabled: env, ...more }));
      const c = btn('Copy address', () => copy(p.redirect, c), { ic: 'copy', cls: 'copy' });
      return h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => { put(e1); try { providers = await api('/api/signin/providers/' + p.id, { method: 'PUT', body: Object.fromEntries(Object.entries(f).map(([k, i]) => [k, i.value.trim()])) }); close(); toast(`${p.name} is on`); read(); again(); } catch (x) { fail(e1, x); } }); } },
        h('div', { class: 'field' }, h('span', {}, google ? 'Authorized redirect URI, for Google' : 'Return URL, for Apple'), h('code', { class: 'join-code' }, p.redirect), h('div', { class: 'actions start' }, c)),
        google ? [inp('client_id', 'Client ID', p.client_id, { placeholder: '1234.apps.googleusercontent.com' }), inp('secret', 'Client secret', '', { type: 'password', autocomplete: 'new-password', placeholder: p.has_secret ? 'Saved' : '' })]
          : [inp('client_id', 'Services ID', p.client_id, { placeholder: 'com.example.netspline' }), inp('team_id', 'Team ID', p.team_id), inp('key_id', 'Key ID', p.key_id), field('Key file (.p8)', f.key = h('textarea', { rows: 4, class: 'mono', spellcheck: 'false', disabled: env, placeholder: p.has_secret ? 'Saved' : '-----BEGIN PRIVATE KEY-----' }))],
        p.error && h('p', { class: 'err' }, icon('warn'), h('span', {}, p.error)), e1,
        env ? h('p', { class: 'fine' }, 'Set in the container\u2019s settings, so it is changed there.')
          : h('div', { class: 'actions foot' }, ok, p.from && btn('Turn off', async () => { put(e1); try { providers = await api('/api/signin/providers/' + p.id, { method: 'DELETE' }); close(); toast(`${p.name} is off`); read(); again(); } catch (x) { fail(e1, x); } }, { cls: 'danger big' })));
    });
  }
  read();
}
