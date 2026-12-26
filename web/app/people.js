// People: who can sign in, and which folders each one can open.
import { h, put, icon, iconBtn, btn, busy, api, post, segmented, select, toggle, field, row, section, errorLine, fail, toast, confirm, base, parent, copy, when } from './util.js';
import { S, devices, href, go } from './state.js';
import { panel, beside, wide } from './side.js';
import { chooseFolder } from './choose.js';
import { load } from './cache.js';

const ACCESS = [['read', 'View'], ['share', 'View and share'], ['write', 'Edit'], ['all', 'Edit and share'], ['none', 'No access']];
const accessOf = g => (!g.read ? 'none' : g.write && g.share ? 'all' : g.write ? 'write' : g.share ? 'share' : 'read');
const grant = (path, a) => ({ path, read: a !== 'none', write: a === 'write' || a === 'all', share: a === 'share' || a === 'all' });
const reach = u => { if (u.admin) return 'Every folder'; const p = u.grants.filter(g => g.read).map(g => base(g.path)); return p.length > 3 ? `${p.slice(0, 2).join(', ')} and ${p.length - 2} more` : p.join(', ') || 'No folders yet'; };

// access edits a list of folders with what may be done in each; the closest one counts.
function access(grants, changed) {
  const box = h('div', { class: 'section' });
  const me = devices().find(d => d.this)?.id;
  // a folder that is mounted read-only can't be edited, whatever is chosen here
  const where = g => {
    const up = g.path.includes('/') ? parent(g.path).replaceAll('/', ' / ') : '', note = h('span', { class: 'note' }, up);
    if (g.write) load(me, g.path).then(v => { if (!v.canWrite) put(note, [up, 'Mounted read-only, so nobody can edit it'].filter(Boolean).join('. ')); }, () => {});
    return note;
  };
  const line = g => {
    let note = where(g);
    return h('div', { class: 'row grant' }, icon('folder', 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, base(g.path)), note),
      select(`What ${base(g.path)} is open for`, ACCESS, accessOf(g), v => { Object.assign(g, grant(g.path, v)); const n = where(g); note.replaceWith(n); note = n; changed(grants); }),
      iconBtn('x', `Take ${base(g.path)} off`, () => { grants.splice(grants.indexOf(g), 1); draw(); changed(grants); }, { cls: 'plain' }));
  };
  const draw = () => put(box, grants.map(line),
  h('button', { type: 'button', class: 'row add', onclick: async () => {
    const x = await chooseFolder({ title: 'Add folder', action: 'Add', dev: me, only: true, bad: p => grants.some(g => g.path === p) });
    if (x) { grants.push(grant(x.path, 'read')); draw(); changed(grants); }
  } }, icon('plus', 'lead'), h('span', { class: 'row-text' }, 'Add folder')));
  draw();
  return box;
}

export function peoplePage(box, again) {
  let users = [], sel = '', passwords = true;
  async function read() { const v = await Promise.all([api('/api/users'), api('/api/signin').catch(() => null)]); users = v[0]; passwords = v[1]?.rules?.passwords !== false; }
  function draw() {
    put(box, h('div', { class: 'section' }, users.map(u => h('a', { class: 'row' + (u.disabled ? ' off' : ''), href: href('settings', ['people', String(u.id)]), 'aria-current': String(u.id) === sel && wide() ? 'true' : null }, icon('person', 'lead'),
      h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, u.username), h('span', { class: 'note' }, reach(u))), h('span', { class: 'visits' }, u.disabled ? 'Can\u2019t sign in' : u.invited ? 'Invited' : u.admin ? 'Admin' : ''), icon('chevron', 'go')))));
  }
  const save = async (u, body, back, asked) => { try { Object.assign(u, await api('/api/users/' + u.id, { method: 'PATCH', body, asked })); draw(); again(); } catch (x) { toast(x.message); back?.(); } };
  function detail(u) {
    const again_ = () => beside(detail(u), { page: true });
    const close = () => go(href('settings', ['people']), true);
    const folders = h('div', {});
    const list = () => put(folders, u.admin ? section('Folders', h('p', { class: 'none' }, 'Admins can open every folder')) : h('section', { class: 'group' }, h('h2', {}, 'Folders'), access(u.grants, g => save(u, { grants: g }))));
    list();
    return h('div', { class: 'person' }, h('header', {}, h('h2', { class: 'd-title', tabindex: -1 }, u.username), iconBtn('x', 'Close', close, { cls: 'plain' })),
      h('div', { class: 'section' }, h('div', { class: 'row wrap' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, 'Role')), segmented('Role', [['', 'Member'], ['admin', 'Admin']], u.admin ? 'admin' : '', async v => { await save(u, { admin: !!v }); again_(); })),
        row('Can sign in', toggle(!u.disabled, (v, el) => save(u, { disabled: !v }, () => { el.checked = !v; }), { 'aria-label': 'Can sign in' })),
        !u.invited && row('Google', h('span', { class: 'value' }, u.google || 'Not linked')), u.apple && row('Apple', h('span', { class: 'value' }, u.apple)),
        !u.invited && row('Second step', [h('span', { class: 'value' }, u.two_factor ? 'On' : 'Off'), u.two_factor && u.username !== S.state.host?.user && btn('Turn off', async () => { if (await confirm({ title: `Turn off the second step of ${u.username}?`, text: 'For someone who lost their phone. They sign in with the password alone until they set it up again.', action: 'Turn off' })) await save(u, { reset_2fa: true }, null, true).then(again_); }, { 'aria-label': `Turn off the second step of ${u.username}` })]),
        u.invited && row('Invitation', btn('New link', () => invite(u)), { note: 'They haven\u2019t used it yet' }),
        !passwords && !u.invited && u.username !== S.state.host?.user && row('Lost their account', btn('New invitation', async () => { if (await confirm({ title: `New invitation for ${u.username}?`, text: 'Their accounts here, sessions and devices end. The link lets them choose another Google or Apple account.', action: 'Make link' })) await invite(u, true); })),
        passwords && u.username !== S.state.host?.user && row('Password', btn('Set a new one', () => password(u), { 'aria-label': `Set a new password for ${u.username}` }))),
      folders,
      h('div', { class: 'actions start' }, btn(`Remove ${u.username}`, async () => { if (!await confirm({ title: `Remove ${u.username}?`, text: 'Their links stop working and their devices leave this server. No file is deleted.', action: 'Remove' })) return; try { await api('/api/users/' + u.id, { method: 'DELETE', asked: true }); await read(); close(); draw(); again(); } catch (x) { toast(x.message); } }, { cls: 'danger' })));
  }
  // invite makes a new link; the one before ends
  const linkOf = (v, close) => { const c = btn('Copy link', () => copy(v.url, c), { ic: 'copy', cls: 'primary copy' }); return h('div', {}, h('output', { class: 'url' }, v.url.replace(/^https:\/\//, '')), h('div', { class: 'actions start' }, c), h('p', { class: 'note' }, `Works once, until ${when(v.expires)}`)); };
  const invite = async (u, asked) => { try { const v = await post(`/api/users/${u.id}/invite`, {}, { asked }); panel(`Invitation for ${u.username}`, close => linkOf(v, close)); } catch (x) { toast(x.message); } };
  const password = u => panel(`New password for ${u.username}`, close => {
    const err = errorLine(), p = h('input', { type: 'text', autocomplete: 'off', minlength: 10, required: true, placeholder: 'At least 10 characters', autofocus: true }), ok = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, 'Set password'));
    return h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => { try { await api('/api/users/' + u.id, { method: 'PATCH', body: { password: p.value } }); close(); toast('Password set'); } catch (x) { fail(err, x); } }); } }, field('Password', p), err, h('div', { class: 'actions foot' }, ok));
  });
  const add = btn('Add person', () => { if (sel) { addEventListener('hashchange', () => adding(), { once: true }); go(href('settings', ['people']), true); } else adding(); }, { ic: 'plus' });
  const adding = () => panel('Add person', close => {
    // with Google or Apple set up here, someone can choose their own account for it
    const ways = (S.state.host?.ways || []).map(w => ({ google: 'Google', apple: 'Apple' }[w])).filter(Boolean);
    let how = ways.length ? 'invite' : 'password';
    const box = h('div', {});
    const err = errorLine(), grants = [], name = h('input', { type: 'text', autocomplete: 'off', autocapitalize: 'none', placeholder: 'greta', required: true, autofocus: true }), pass = h('input', { type: 'text', autocomplete: 'off', placeholder: 'At least 10 characters', minlength: 10, required: true }), ok = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, 'Add person'));
    const pw = field('Password', pass), fit = () => { pw.hidden = pass.disabled = how === 'invite'; };
    fit();
    return put(box, h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => { try { const u = await post('/api/users', { username: name.value.trim(), ...(how === 'invite' ? { invite: true } : { password: pass.value }), admin: false, grants }); await read(); draw(); again(); if (u.invitation) put(box, linkOf(u.invitation, close)); else { close(); go(href('settings', ['people', String(u.id)])); } } catch (x) { fail(err, x); } }); } },
      field('Username', name), ways.length > 0 && passwords && h('div', { class: 'field' }, h('span', {}, 'Signs in with'), segmented('Signs in with', [['invite', ways.join(' or ')], ['password', 'A password']], how, v => { how = v; fit(); })), pw, h('div', { class: 'field' }, h('span', {}, 'Folders'), access(grants, () => {})), err, h('div', { class: 'actions foot' }, ok)));
  });
  return { add, async show(r) {
    sel = r?.parts[1] || '';
    if (!users.length) try { await read(); } catch (x) { toast(x.message); }
    draw();
    const u = users.find(x => String(x.id) === sel);
    beside(u ? detail(u) : null, { page: !!u });
  } };
}
