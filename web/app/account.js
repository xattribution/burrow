// Settings, Signing in: one's own ways in, the second step, the way back in by mail, and for
// admins what everyone has to do and the keys that make Google's and Apple's buttons work.
import { h, put, icon, btn, busy, api, post, row, section, field, errorLine, fail, toast, plural, copy, toggle, segmented, select } from './util.js';
import { refresh, href } from './state.js';
import { panel } from './side.js';
import { authenticator } from './signin.js';

export function signingPage(box, st, admin, again) {
  const err = errorLine(), err2 = errorLine();
  let v = null, providers = [];
  const trouble = (x, at = err) => fail(at, x);

  async function read() {
    [v, providers] = await Promise.all([api('/api/signin').catch(() => ({ providers: [], linked: [], password: true, two_factor: st.two_factor, here: false, recovery: '', mail: false, rules: { required: false, counts: false, passwords: true } })), admin ? api('/api/signin/providers').catch(() => []) : []]);
    draw();
  }
  // leave goes to Google or Apple; the way back leads to this page
  const leave = (id, what, at = err) => { put(err); put(err2); try { sessionStorage.setItem('burrow.linking', '1'); } catch { /* storage can be off */ } return post('/api/signin/start', { provider: id, for: what }).then(x => { location.href = x.url; }, x => { trouble(x, at); draw(); }); };
  function draw() {
    if (v.note) trouble(new Error(v.note));
    const { rules } = v, up = v.linked.filter(l => l.on), host = v.url && new URL(v.url).host;
    const act = (path, opts) => async e => { put(err); await busy(e.currentTarget, async () => { try { v = await api('/api/signin/linked/' + path, opts); again(); draw(); } catch (x) { trouble(x); } }); };
    const adding = p => (v.here ? h('button', { type: 'button', class: 'row add', onclick: e => busy(e.currentTarget, () => leave(p.id, 'link')) }, icon('plus', 'lead'), h('span', { class: 'row-text' }, `Add ${p.id === 'apple' ? 'an' : 'a'} ${p.name} account`))
      : h('a', { class: 'row add', href: v.url + '/?view=settings' }, icon('plus', 'lead'), h('span', { class: 'row-text' }, `Add ${p.id === 'apple' ? 'an' : 'a'} ${p.name} account at ${host}`)));
    // the account used last is the one they can get into
    const prove = (what, at) => { const l = [...up].sort((a, b) => b.used - a.used)[0]; if (l && v.here) leave(l.id, what, at); else { trouble(new Error(l ? `Open ${host} to change this.` : 'Add your Google or Apple account first.'), at); draw(); } };
    const only = v.providers.map(p => p.name).join(' and ') || 'Google and Apple';
    const which = (label, on, what, back, at) => h('div', { class: 'row wrap' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, label), h('span', { class: 'note' }, `Without a password you can only sign in at ${host}`)),
      segmented(label, [['too', 'Password too'], ['only', `Only ${only}`]], on ? 'too' : 'only', x => (x === 'only' ? prove(what, at) : back())));
    put(box, section('', row('Username', h('span', { class: 'value' }, st.user)),
      v.password ? row('Password', btn('Change', password, { 'aria-label': 'Change password' })) : rules.passwords && !v.linked.length && row('Password', btn('Set', password, { 'aria-label': 'Set a password' }), { note: 'None yet' }),
      v.linked.length > 0 && rules.passwords && which('Sign in with', v.password, 'no-password', async () => { await password(); draw(); }, err),
      v.mail ? row('Recovery email', btn(v.recovery ? 'Change' : 'Add', recovery, { 'aria-label': v.recovery ? 'Change the recovery email' : 'Add a recovery email' }), { note: v.recovery || 'None' }) : admin && row('Recovery email', h('a', { class: 'btn', href: href('settings', ['email']) }, 'Set up email first'))), err,
      v.providers.length + v.linked.length > 0 && section('Google and Apple', v.linked.map(l => row(l.email || l.name, btn('Remove', act(l.key, { method: 'DELETE' }), { 'aria-label': `Remove ${l.email || l.name}` }), { note: l.on ? l.name : `${l.name} is turned off on this server`, ic: 'person', cls: 'account address' })), v.providers.map(adding)),
      section('Second step', row('Authenticator app', !v.two_factor ? btn('Set up', stepOn, { 'aria-label': 'Set up an authenticator app' }) : !rules.required && btn('Turn off', stepOff, { 'aria-label': 'Turn off the authenticator app' }), { note: v.two_factor ? `On, ${plural(st.recovery_left, 'recovery code')} left` : 'Off' }),
        v.two_factor && (!rules.required || rules.counts) && up.map(l => row(`${l.email || l.name} is enough without the code`, toggle(l.trusted, on => trust(l, on), { 'aria-label': `${l.email || l.name} is enough without the code` }), { cls: 'address' }))),
      v.asking && section('Confirming changes to sign-in, people and email', asking()),
      admin && providers.length > 0 && section('For everyone on this server',
        h('div', { class: 'row wrap' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, 'Authenticator app'), h('span', { class: 'note' }, 'Whoever has none sets it up at their next sign-in')), segmented('Authenticator app for everyone', [['', 'Optional'], ['yes', 'Required']], rules.required ? 'yes' : '', x => rule({ required: !!x }))),
        rules.required && row('Google and Apple sign-ins count', toggle(rules.counts, x => rule({ counts: x }), { 'aria-label': 'Google and Apple sign-ins count' })),
        row('Others confirm with', select('Others confirm with', [['', 'What they choose'], ['pin', 'A PIN or stronger'], ['proof', 'How they sign in']], rules.asking || '', x => rule({ asking: x })), { cls: 'choice' }),
        (up.length > 0 || !rules.passwords) && which('Everyone signs in with', rules.passwords, 'no-passwords', () => rule({ passwords: true }), err2),
        providers.map(p => h('button', { type: 'button', class: 'row', onclick: () => provider(p) }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, `${p.name} sign-in`), h('span', { class: 'note' + (p.error ? ' bad' : '') }, p.error || (p.on ? 'On' : 'Not set up'))), icon('chevron', 'go')))), err2,
      h('div', { class: 'actions start' }, btn('Sign out', async () => { await post('/api/logout').catch(() => {}); refresh(); }, { cls: 'danger' })));
  }
  // asking is how one confirms what could lock someone out. The way until now is asked for once.
  function asking() {
    const { way, ways } = v.asking, on = [...new Set(v.linked.filter(l => l.on).map(l => l.name))].join(' or ');
    const NAME = { provider: on, password: 'Password', code: 'Authenticator app', pin: 'PIN', ok: 'OK only' };
    const set = async body => { put(err); try { v = await api('/api/signin/asking', { method: 'PUT', body }); return true; } catch (x) { if (body.pin) throw x; trouble(x); } finally { draw(); } };
    return [row('Confirm with', select('Confirm with', [...(way ? [] : [['', 'Not set']]), ...ways.map(w => [w, NAME[w]])], way, x => { if (x === 'pin') pin(set).then(draw); else if (x) set({ way: x }); }),
      { cls: 'choice', note: way === 'ok' && 'Anyone at a browser where you are signed in can lock you out' }), way === 'pin' && row('PIN', btn('Change', () => pin(set), { 'aria-label': 'Change PIN' }))];
  }
  const pin = set => form('PIN', 'Save', close => {
    const [a, fa] = pass('4 to 8 digits', 'off', { inputmode: 'numeric', pattern: '[0-9]{4,8}', minlength: 4, maxlength: 8, autofocus: true });
    return [[fa], async () => { await set({ way: 'pin', pin: a.value }); close(); toast('PIN saved'); }];
  });
  async function rule(body) { put(err2); try { v.rules = await api('/api/signin/rules', { method: 'PUT', body }); } catch (x) { trouble(x, err2); } draw(); }
  // recovery takes a new address once the code sent there was typed
  function recovery() {
    return panel('Recovery email', close => {
      const e1 = errorLine(), inn = h('div', {}), to = h('input', { type: 'email', autocomplete: 'email', required: true, autofocus: true, placeholder: v.recovery || 'mara@example.com' }), go = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, 'Send code'));
      const kept = x => { v = x; close(); draw(); again(); };
      return put(inn, h('form', { onsubmit: e => { e.preventDefault(); busy(go, async () => { put(e1); try { const { sent } = await api('/api/signin/recovery', { method: 'PUT', body: { email: to.value } }); typed(sent); } catch (x) { fail(e1, x); } }); } }, field('Email', to), e1,
        h('div', { class: 'actions foot' }, go, v.recovery && btn('Remove', async () => { put(e1); try { kept(await api('/api/signin/recovery', { method: 'DELETE' })); } catch (x) { fail(e1, x); } }, { cls: 'danger big' }))));
      function typed(sent) {
        const e2 = errorLine(), code = h('input', { type: 'text', inputmode: 'numeric', autocomplete: 'one-time-code', class: 'mono', placeholder: '000000', required: true }), ok = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, 'Save'));
        put(inn, h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => { put(e2); try { kept(await post('/api/signin/recovery/code', { code: code.value })); toast('Recovery email saved'); } catch (x) { fail(e2, x); code.select(); } }); } }, field(`Code sent to ${sent}`, code), e2, h('div', { class: 'actions foot' }, ok)));
        code.focus();
      }
    });
  }
  const pass = (label, auto, more) => { const f = h('input', { type: 'password', autocomplete: auto, required: true, ...more }); return [f, field(label, f)]; };
  const form = (title, name, make) => panel(title, close => {
    const e1 = errorLine(), ok = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, name)), [kids, run] = make(close);
    return h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => { put(e1); try { await run(close); } catch (x) { fail(e1, x); } }); } }, kids, e1, h('div', { class: 'actions foot' }, ok));
  });

  function password() {
    return form(v.password ? 'Change password' : 'Set a password', v.password ? 'Change password' : 'Set password', close => {
      const [a, fa] = pass('Password now', 'current-password', { autofocus: true }), [b, fb] = pass('New password', 'new-password', { minlength: 10, placeholder: 'At least 10 characters' });
      return [[v.password && fa, fb], async () => { await post('/api/password', { current: v.password ? a.value : '', new: b.value }, { guess: true }); close(); toast(v.password ? 'Password changed' : 'Password set'); read(); again(); }];
    });
  }
  async function stepOn() {
    let d;
    try { d = await post('/api/2fa/start'); } catch (x) { trouble(x); return; }
    panel('Authenticator app', close => {
      return authenticator(d, async code => { const r = await post('/api/2fa/enable', { code }, { guess: true }); read(); again(); return r; }, () => close());
    });
  }
  function stepOff() {
    form('Turn off the second step', 'Turn off', close => {
      const code = h('input', { type: 'text', autocomplete: 'one-time-code', class: 'mono', placeholder: '000000', required: true, autofocus: true });
      return [[field('Code from the app, or a recovery code', code)], async () => { await post('/api/2fa/disable', { code: code.value }, { guess: true }); close(); toast('Turned off'); read(); again(); }];
    });
  }
  async function trust(l, on) {
    if (!on) { try { v = await api('/api/signin/linked/' + l.key, { method: 'PATCH', body: { trusted: false } }); } catch (x) { trouble(x); } draw(); return; }
    await form(`${l.email || l.name} without the code`, 'Allow', close => {
      const code = h('input', { type: 'text', inputmode: 'numeric', autocomplete: 'one-time-code', class: 'mono', placeholder: '000000', required: true, autofocus: true });
      return [[field('Code from your authenticator app', code)], async () => { v = await api('/api/signin/linked/' + l.key, { method: 'PATCH', body: { trusted: true, code: code.value } }); close(); }];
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
