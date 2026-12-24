// People: who can sign in, and which folders each one can open.
import { h, put, icon, iconBtn, btn, busy, api, post, segmented, select, toggle, field, row, section, errorLine, fail, toast, confirm, base, parent } from './util.js';
import { devices, href, go } from './state.js';
import { panel, beside, wide } from './side.js';
import { chooseFolder } from './choose.js';

const ACCESS = [['read', 'View'], ['share', 'View and share'], ['write', 'Edit'], ['all', 'Edit and share'], ['none', 'No access']];
const accessOf = g => (!g.read ? 'none' : g.write && g.share ? 'all' : g.write ? 'write' : g.share ? 'share' : 'read');
const grant = (path, a) => ({ path, read: a !== 'none', write: a === 'write' || a === 'all', share: a === 'share' || a === 'all' });
const reach = u => { if (u.admin) return 'Every folder'; const p = u.grants.filter(g => g.read).map(g => base(g.path)); return p.length > 3 ? `${p.slice(0, 2).join(', ')} and ${p.length - 2} more` : p.join(', ') || 'No folders yet'; };

// access edits a list of folders with what may be done in each; the closest one counts.
function access(grants, changed) {
  const box = h('div', { class: 'section' });
  const me = devices().find(d => d.this)?.id;
  const draw = () => put(box, grants.map(g => h('div', { class: 'row grant' }, icon('folder', 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, base(g.path)), g.path.includes('/') && h('span', { class: 'note' }, parent(g.path).replaceAll('/', ' / '))),
    select(`What ${base(g.path)} is open for`, ACCESS, accessOf(g), v => { Object.assign(g, grant(g.path, v)); changed(grants); }),
    iconBtn('x', `Take ${base(g.path)} off`, () => { grants.splice(grants.indexOf(g), 1); draw(); changed(grants); }, { cls: 'plain' }))),
  h('button', { type: 'button', class: 'row add', onclick: async () => {
    const x = await chooseFolder({ title: 'Add folder', action: 'Add', dev: me, only: true, bad: p => grants.some(g => g.path === p) });
    if (x) { grants.push(grant(x.path, 'read')); draw(); changed(grants); }
  } }, icon('plus', 'lead'), h('span', { class: 'row-text' }, 'Add folder')));
  draw();
  return box;
}

export function peoplePage(box, again) {
  let users = [], sel = '';
  async function read() { users = await api('/api/users'); }
  function draw() {
    put(box, h('div', { class: 'section' }, users.map(u => h('a', { class: 'row' + (u.disabled ? ' off' : ''), href: href('settings', ['people', String(u.id)]), 'aria-current': String(u.id) === sel && wide() ? 'true' : null }, icon('person', 'lead'),
      h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, u.username), h('span', { class: 'note' }, reach(u))), h('span', { class: 'visits' }, u.disabled ? 'Can\u2019t sign in' : u.admin ? 'Admin' : ''), icon('chevron', 'go')))));
  }
  const save = async (u, body, back) => { try { Object.assign(u, await api('/api/users/' + u.id, { method: 'PATCH', body })); draw(); again(); } catch (x) { toast(x.message); back?.(); } };
  function detail(u) {
    const close = () => go(href('settings', ['people']), true);
    const folders = h('div', {});
    const list = () => put(folders, u.admin ? section('Folders', h('p', { class: 'none' }, 'Admins can open every folder')) : h('section', { class: 'group' }, h('h2', {}, 'Folders'), access(u.grants, g => save(u, { grants: g }))));
    list();
    return h('div', { class: 'person' }, h('header', {}, h('h2', { class: 'd-title', tabindex: -1 }, u.username), iconBtn('x', 'Close', close, { cls: 'plain' })),
      h('div', { class: 'section' }, h('div', { class: 'row wrap' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, 'Role')), segmented('Role', [['', 'Member'], ['admin', 'Admin']], u.admin ? 'admin' : '', v => { u.admin = !!v; list(); save(u, { admin: !!v }); })),
        row('Can sign in', toggle(!u.disabled, v => save(u, { disabled: !v }), { 'aria-label': 'Can sign in' })),
        row('Google', h('span', { class: 'value' }, u.google || 'Not linked')), row('Second step', h('span', { class: 'value' }, u.two_factor ? 'On' : 'Off')),
        row('Password', btn('Set a new one', () => password(u)))),
      folders,
      h('div', { class: 'actions start' }, btn(`Remove ${u.username}`, async () => { if (!await confirm({ title: `Remove ${u.username}?`, text: 'Their links stop working and their devices leave this server. No file is deleted.', action: 'Remove' })) return; try { await api('/api/users/' + u.id, { method: 'DELETE' }); await read(); close(); draw(); again(); } catch (x) { toast(x.message); } }, { cls: 'danger' })));
  }
  const password = u => panel(`New password for ${u.username}`, close => {
    const err = errorLine(), p = h('input', { type: 'text', autocomplete: 'off', minlength: 10, required: true, placeholder: 'At least 10 characters', autofocus: true }), ok = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, 'Set password'));
    return h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => { try { await api('/api/users/' + u.id, { method: 'PATCH', body: { password: p.value } }); close(); toast('Password set'); } catch (x) { fail(err, x); } }); } }, field('Password', p), err, h('div', { class: 'actions foot' }, ok));
  });
  const add = btn('Add person', () => panel('Add person', close => {
    const err = errorLine(), grants = [], name = h('input', { type: 'text', autocomplete: 'off', autocapitalize: 'none', placeholder: 'greta', required: true, autofocus: true }), pass = h('input', { type: 'text', autocomplete: 'off', placeholder: 'At least 10 characters', minlength: 10, required: true }), ok = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, 'Add person'));
    return h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => { try { const u = await post('/api/users', { username: name.value.trim(), password: pass.value, admin: false, grants }); close(); await read(); draw(); again(); go(href('settings', ['people', String(u.id)])); } catch (x) { fail(err, x); } }); } },
      field('Username', name), field('Password', pass), h('div', { class: 'field' }, h('span', {}, 'Folders'), access(grants, () => {})), err, h('div', { class: 'actions foot' }, ok));
  }), { ic: 'plus' });
  return { add, async show(r) {
    sel = r?.parts[1] || '';
    if (!users.length) try { await read(); } catch (x) { toast(x.message); }
    draw();
    const u = users.find(x => String(x.id) === sel);
    beside(u ? detail(u) : null, { page: !!u });
  } };
}
