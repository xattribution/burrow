// Settings for this device and the account.
import { APP, CONNECT, h, put, btn, busy, api, post, confirm, dialog, segmented, toggle, store, size, date, toast, copy, row, section, icon, errorLine, fail, loading } from './util.js';
import { S, here, accountURL, helpURL, refresh, devices } from './state.js';
import { addFolder, folderRow, mine } from './folders.js';
import { renameThis } from './devices.js';
import { outbox, outboxWords } from './outbox.js';
import { host } from './nav.js';
import { serverSettings } from './server.js';

export function setTheme(v) {
  try { if (v === 'system') localStorage.removeItem('burrow.theme'); else localStorage.setItem('burrow.theme', v); } catch { /* applies to this window only */ }
  if (v === 'system') delete document.documentElement.dataset.theme; else document.documentElement.dataset.theme = v;
}
// why it is time for another code
export const NEW_CODE = { used: 'You used the old one to get back in. Make a new one, and the old one stops working.', gone: 'The device that made the old one is no longer on your account. Make a new one, and the old one stops working.' };
const PLAN = a => {
  const u = a.plan?.until ? date(a.plan.until) : '';
  return { trial: `Free trial${u ? `, until ${u}` : ''}`, active: `Paid${u ? `, renews ${u}` : ''}`, past_due: 'Payment didn\u2019t go through', ended: `Ended${u ? ` ${u}` : ''}`, self_hosted: 'Your own server' }[a.plan?.state] || 'Not known right now';
};

export function settingsScreen(main) {
  if (host()) return serverSettings(main);
  const body = h('div', { class: 'content narrow' });
  main.append(h('header', { class: 'top' }, h('h1', {}, 'Settings')), body);
  let shown = '', auto = null, autoErr = '';
  // only the desktop app can start with the computer
  if (S.state.shell) api('/api/app/autostart').then(v => { auto = !!v.on; draw(); }, () => {});

  function draw() {
    const s = S.state, a = s.account || {}, dr = s.drive || {}, r = a.relay || {};
    const key = JSON.stringify([s.device, a, dr, s.folders, s.server, s.version, auto, autoErr, devices().length]);
    if (key === shown) return;
    const had = document.activeElement?.dataset?.k;
    shown = key;
    const url = accountURL();
    const ext = (label, href) => h('a', { class: 'btn', href, target: '_blank', rel: 'noopener' }, h('span', {}, label), icon('open'));
    put(body,
      section('Drive', dr.available
        ? [row(`${APP} drive`, [dr.on && s.shell && btn('Open', () => post('/api/app/show', { drive: true }).catch(x => toast(x.message)), { 'data-k': 'dopen' }), toggle(dr.on, (v, el) => drive(v, el), { 'aria-label': `${APP} drive`, 'data-k': 'drive' })], { note: dr.on && dr.path ? `All your devices, at ${dr.path}` : 'Shows all your devices next to your own disks' }),
          dr.pending > 0 && row(outboxWords(dr).pending, btn('Show', outbox, { 'data-k': 'pend', 'aria-label': 'Show changes still to send' }), { note: 'They\u2019re kept on this device until the other one answers.' }),
          dr.failed > 0 && h('div', { class: 'row' }, icon('warn', 'bad'), h('span', { class: 'row-text bad' }, outboxWords(dr).failed), btn('Show', outbox, { 'data-k': 'fail', 'aria-label': 'Show changes that couldn\u2019t be saved' })),
          dr.error && h('p', { class: 'err in' }, icon('warn'), h('span', {}, dr.error))]
        : row(`${APP} drive`, null, { note: dr.error || 'Not available on this device. Your files are all here in the app.' })),
      section('Folders on this device', mine().map(folderRow), !mine().length && h('p', { class: 'none' }, 'No folders are shared yet'), h('div', { class: 'actions start' }, btn('Add folder', () => addFolder(), { ic: 'plus', 'data-k': 'addf' }))),
      section('Account',
        row(a.email || 'Signed in', null, { note: { google: 'Signed in with Google', apple: 'Signed in with Apple', password: 'Signed in with a password' }[a.provider] }),
        s.server?.own && row('Server', h('span', { class: 'value' }, s.server.address)),
        row('Plan', url && a.plan?.state !== 'self_hosted' && ext('Manage', url), { note: PLAN(a) }),
        r.limit > 0 ? h('div', { class: 'row meter-row' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, `Through ${CONNECT} this month`)), h('span', { class: 'value num' }, `${size(r.used)} of ${size(r.limit)}`),
          h('div', { class: 'meter' + (r.used >= r.limit ? ' full' : ''), role: 'meter', 'aria-label': `Data through ${CONNECT} this month`, 'aria-valuemin': 0, 'aria-valuemax': r.limit, 'aria-valuenow': Math.min(r.used, r.limit), 'aria-valuetext': `${size(r.used)} of ${size(r.limit)}` }, h('span', { style: `width:${Math.min(100, 100 * r.used / r.limit).toFixed(1)}%` })),
          r.used >= r.limit && h('span', { class: 'note' }, 'Used up. Same-network and direct connections aren\u2019t limited.'))
          : r.used > 0 && row(`Through ${CONNECT} this month`, h('span', { class: 'value num' }, size(r.used))),
        row('Recovery code', btn(a.recovery_saved ? 'Make a new one' : 'Make recovery code', () => recovery(), { 'data-k': 'rec' }), { note: a.new_code ? NEW_CODE[a.new_code] : a.recovery_saved ? 'Saved. Making a new one ends the old one.' : a.recovery_exists ? 'None made on this device. A code saved on another device still works. Making one here ends it.' : 'Not saved. If you lose every device, there\u2019s no other way back into this account.', cls: !a.new_code && (a.recovery_saved || a.recovery_exists) ? '' : 'attn' })),
      section('This app',
        row('Name of this device', h('span', { class: 'value' }, here().name, btn('Rename', renameThis, { 'data-k': 'name' }))),
        h('div', { class: 'row wrap' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, 'Appearance')), segmented('Appearance', [['system', 'Same as system'], ['light', 'Light'], ['dark', 'Dark']], document.documentElement.dataset.theme || 'system', setTheme)),
        auto !== null && row('Start with the computer', toggle(auto, async v => { try { const x = await post('/api/app/autostart', { on: v }); auto = !!x.on; autoErr = ''; } catch (x) { autoErr = x?.message || 'That couldn\u2019t be changed.'; shown = ''; draw(); } }, { 'aria-label': 'Start with the computer', 'data-k': 'auto' }), { note: autoErr || `This device\u2019s files can only be reached while ${APP} runs` }),
        helpURL() && row('Help', ext('Open help', helpURL()), { note: `Every feature, with pictures. Opens in the browser, from ${new URL(helpURL()).host}` }),
        s.version && row('Version', h('span', { class: 'value num' }, s.version))),
      section('Leave',
        row('Sign out', btn('Sign out', signOut, { 'data-k': 'out' }), { note: 'Takes this device off the account. Its files stay here.' }),
        url && row('Delete account', ext('Delete account', accountURL('#delete')), { note: 'Opens the account page. No files are deleted.' })));
    if (had) body.querySelector(`[data-k="${had}"]`)?.focus({ preventScroll: true });
  }
  async function drive(on, el) {
    el.disabled = true;
    try { await post('/api/app/drive', { on }); await refresh(); } catch (x) { toast(x.message); el.checked = !on; }
    el.disabled = false;
    shown = ''; draw();
  }
  return { show: draw, update: draw };
}

// signOut says first what it costs: when the devices that stay can't let anyone in, only
// the recovery code gets back.
export async function signOut() {
  const a = S.state.account || {}, title = 'Sign out on this device?', base = 'This device leaves the account. Your other devices can\u2019t open its files, and its links stop working. No file is moved or deleted.';
  if (a.last_manager && !a.recovery_exists) {
    const v = await dialog(title, close => h('div', {}, h('p', {}, base),
      h('p', {}, h('b', {}, 'You\u2019d have no way back into this account.'), ' None of the devices that stay can approve a new one, and you have no recovery code.'),
      h('div', { class: 'actions' }, btn('Sign out anyway', () => close('out'), { cls: 'danger' }), S.state.phase === 'ready' && btn('Make recovery code', () => close('code'), { cls: 'primary', autofocus: true }))), { cls: 'narrow' });
    if (v === 'code') { if (await recovery()) return signOut(); return; }
    if (v !== 'out') return;
  } else if (!await confirm({ title, text: [base, a.last_manager ? 'None of the devices that stay can approve a new one. Your recovery code is the only way back into this account, so make sure you have it.'
    : devices().length < 2 && 'This is the only device on the account, so the next sign-in starts a new device list.'].filter(Boolean), action: 'Sign out' })) return;
  try {
    const v = await post('/api/app/signout', a.last_manager ? { last_manager: true } : {});
    store('setup', null);
    if (v?.note) toast(v.note, null, null, 15000);
    await refresh();
  } catch (x) {
    await refresh();
    if (x.code === 'last_manager' && !a.last_manager) return signOut(); // another device left meanwhile: ask again, with what that means
    toast(x.message);
  }
}

// recoveryCode shows a new code once. after() runs when the person says it is saved.
export function recoveryCode(after, skip) {
  const box = h('div', { class: 'recovery' }, loading('Making your code'));
  const err = errorLine();
  (async () => {
    try {
      const { code } = await post('/api/app/recovery');
      // the prefix, then groups short enough to check against paper
      const c = btn('Copy', () => copy(code, c), { ic: 'copy', cls: 'copy' });
      const b = btn('I saved it', () => busy(b, async () => { try { await post('/api/app/recovery/saved'); await refresh(); after(); } catch (x) { fail(err, x); } }), { cls: 'primary' });
      put(box, h('code', { class: 'code-big', 'aria-label': 'Recovery code' }, code.split('-').map((g, i) => [i ? '-' : '', h('span', {}, g)])),
        h('div', { class: 'actions start' }, c, btn('Print', () => print(), { ic: 'print' })),
        h('p', { class: 'fine' }, 'Keep it on paper or in a password manager, not only on this device. Anyone who has it and your sign-in can open your account. It isn\u2019t shown again.'),
        err, h('div', { class: 'actions' }, skip && btn('Later', skip), b),
        h('div', { class: 'paper', 'aria-hidden': 'true' }, h('h1', {}, `${APP} recovery code`), h('p', { class: 'code-big' }, code), h('p', {}, S.state.account?.email || ''), h('p', {}, `Made ${date(Date.now() / 1000)}. Gets you back into this account when every device is lost.`)));
      b.focus({ preventScroll: true });
    } catch (x) { put(box, err, h('div', { class: 'actions' }, skip && btn('Later', skip), btn('Try again', () => box.replaceWith(recoveryCode(after, skip)), { cls: 'primary' }))); fail(err, x); }
  })();
  return box;
}
// recovery reports whether a new code was saved.
export async function recovery() {
  const a = S.state.account || {};
  if ((a.recovery_saved || a.recovery_exists) && !a.new_code && !await confirm({ title: 'Make a new recovery code?', text: 'The one you saved before stops working, also if it was made on another device.', action: 'Make new code', danger: false })) return false;
  return dialog('Your recovery code', close => recoveryCode(() => { close(true); toast('Recovery code saved'); }), { cls: 'printable' });
}
