// Settings for this device and the account.
import { h, put, btn, busy, api, post, confirm, dialog, segmented, toggle, store, size, date, cap, toast, copy, row, section, icon, errorLine, fail, loading } from './util.js';
import { S, here, accountURL, refresh, devices } from './state.js';
import { addFolder, folderRow, mine } from './folders.js';
import { renameThis } from './devices.js';
import { outbox, outboxWords } from './outbox.js';

export function setTheme(v) {
  try { if (v === 'system') localStorage.removeItem('burrow.theme'); else localStorage.setItem('burrow.theme', v); } catch { /* applies to this window only */ }
  if (v === 'system') delete document.documentElement.dataset.theme; else document.documentElement.dataset.theme = v;
}
const PLAN = a => {
  const u = a.plan?.until ? date(a.plan.until) : '';
  return { trial: `Free trial${u ? `, until ${u}` : ''}`, active: `Paid${u ? `, renews ${u}` : ''}`, past_due: 'Payment didn\u2019t go through', ended: `Ended${u ? ` ${u}` : ''}`, self_hosted: 'Your own server' }[a.plan?.state] || 'Not known right now';
};

export function settingsScreen(main) {
  const body = h('div', { class: 'content narrow' });
  main.append(h('header', { class: 'top' }, h('h1', {}, 'Settings')), body);
  let shown = '', auto = null, autoErr = '';
  // only the desktop app can start with the computer
  if (S.state.shell) api('/api/app/autostart').then(v => { auto = !!v.on; draw(); }, () => {});

  function draw() {
    const s = S.state, a = s.account || {}, dr = s.drive || {}, r = a.relay || {};
    const key = JSON.stringify([s.device, a, dr, s.folders, s.version, auto, autoErr, devices().length]);
    if (key === shown) return;
    const had = document.activeElement?.dataset?.k;
    shown = key;
    const url = accountURL();
    const ext = (label, href) => h('a', { class: 'btn', href, target: '_blank', rel: 'noopener' }, h('span', {}, label), icon('open'));
    put(body,
      section('Drive', dr.available
        ? [row('Burrow drive', [dr.on && s.shell && btn('Open', () => post('/api/app/show', { drive: true }).catch(x => toast(x.message)), { 'data-k': 'dopen' }), toggle(dr.on, (v, el) => drive(v, el), { 'aria-label': 'Burrow drive', 'data-k': 'drive' })], { note: dr.on && dr.path ? `All your devices, at ${dr.path}` : 'Shows all your devices next to your own disks' }),
          dr.pending > 0 && row(outboxWords(dr).pending, btn('Show', outbox, { 'data-k': 'pend', 'aria-label': 'Show changes still to send' }), { note: 'They\u2019re kept on this device until the other one answers.' }),
          dr.failed > 0 && h('div', { class: 'row' }, icon('warn', 'bad'), h('span', { class: 'row-text bad' }, outboxWords(dr).failed), btn('Show', outbox, { 'data-k': 'fail', 'aria-label': 'Show changes that couldn\u2019t be saved' })),
          dr.error && h('p', { class: 'err in' }, icon('warn'), h('span', {}, dr.error))]
        : row('Burrow drive', null, { note: dr.error || 'Not available on this device. Your files are all here in the app.' })),
      section('Folders on this device', mine().map(folderRow), row(mine().length ? 'Files stay where they are' : 'No folders are shared yet', btn('Add folder', () => addFolder(), { ic: 'plus', 'data-k': 'addf' }), { cls: 'quiet' })),
      section('Account',
        row(a.email || 'Signed in', null, { note: { google: 'Signed in with Google', apple: 'Signed in with Apple' }[a.provider] }),
        row('Plan', url && a.plan?.state !== 'self_hosted' && ext('Manage', url), { note: PLAN(a) }),
        r.limit > 0 ? h('div', { class: 'row meter-row' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, 'Through Burrow Connect this month')), h('span', { class: 'value num' }, `${size(r.used)} of ${size(r.limit)}`),
          h('div', { class: 'meter' + (r.used >= r.limit ? ' full' : ''), role: 'meter', 'aria-label': 'Data through Burrow Connect this month', 'aria-valuemin': 0, 'aria-valuemax': r.limit, 'aria-valuenow': Math.min(r.used, r.limit), 'aria-valuetext': `${size(r.used)} of ${size(r.limit)}` }, h('span', { style: `width:${Math.min(100, 100 * r.used / r.limit).toFixed(1)}%` })),
          r.used >= r.limit && h('span', { class: 'note' }, 'Used up. Same-network and direct connections aren\u2019t limited.'))
          : r.used > 0 && row('Through Burrow Connect this month', h('span', { class: 'value num' }, size(r.used))),
        row('Recovery code', btn(a.recovery_saved ? 'Make a new one' : 'Make recovery code', () => recovery(), { 'data-k': 'rec' }), { note: a.recovery_saved ? 'Saved. Making a new one ends the old one.' : a.recovery_exists ? 'None made on this device. A code saved on another device still works. Making one here ends it.' : 'Not saved. If you lose every device, there\u2019s no other way back into this account.', cls: a.recovery_saved || a.recovery_exists ? '' : 'attn' })),
      section('This app',
        row('Name of this device', h('span', { class: 'value' }, here().name, btn('Rename', renameThis, { 'data-k': 'name' }))),
        h('div', { class: 'row wrap' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, 'Appearance')), segmented('Appearance', [['system', 'Same as system'], ['light', 'Light'], ['dark', 'Dark']], document.documentElement.dataset.theme || 'system', setTheme)),
        auto !== null && row('Start with the computer', toggle(auto, async v => { try { const x = await post('/api/app/autostart', { on: v }); auto = !!x.on; autoErr = ''; } catch (x) { autoErr = x?.message || 'That couldn\u2019t be changed.'; shown = ''; draw(); } }, { 'aria-label': 'Start with the computer', 'data-k': 'auto' }), { note: autoErr || 'This device\u2019s files can only be reached while Burrow runs' }),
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
  async function signOut() {
    const last = devices().length < 2;
    if (!await confirm({ title: 'Sign out on this device?', text: ['This device leaves the account. Your other devices can\u2019t open its files, and its links stop working. No file is moved or deleted.', last && !S.state.account?.recovery_exists && 'This is the only device on the account and you have no recovery code, so the next sign-in starts a new device list.'].filter(Boolean), action: 'Sign out' })) return;
    try { const v = await post('/api/app/signout'); store('setup', null); if (v?.note) toast(v.note, null, null, 15000); await refresh(); } catch (x) { toast(x.message); }
  }
  return { show: draw, update: draw };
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
        h('div', { class: 'paper', 'aria-hidden': 'true' }, h('h1', {}, 'Burrow recovery code'), h('p', { class: 'code-big' }, code), h('p', {}, S.state.account?.email || ''), h('p', {}, `Made ${cap(date(Date.now() / 1000))}. Gets you back into this account when every device is lost.`)));
      b.focus({ preventScroll: true });
    } catch (x) { put(box, err, h('div', { class: 'actions' }, skip && btn('Later', skip), btn('Try again', () => box.replaceWith(recoveryCode(after, skip)), { cls: 'primary' }))); fail(err, x); }
  })();
  return box;
}
export async function recovery() {
  if ((S.state.account?.recovery_saved || S.state.account?.recovery_exists) && !await confirm({ title: 'Make a new recovery code?', text: 'The one you saved before stops working, also if it was made on another device.', action: 'Make new code', danger: false })) return;
  await dialog('Your recovery code', close => recoveryCode(() => { close(); toast('Recovery code saved'); }), { cls: 'printable' });
}
