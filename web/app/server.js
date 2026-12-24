// Settings of a server that shows this app: what an owner sets once, in groups, each on its
// own page, and all of them found by typing.
import { h, put, icon, api, post, btn, busy, segmented, toggle, field, size, plural, when, row, section, empty, loading, errorLine, fail, toast, confirm, cap } from './util.js';
import { S, refresh, here, href, go, helpURL } from './state.js';
import { setTheme, recovery } from './settings.js';
import { renameThis } from './devices.js';
import { peoplePage } from './people.js';
import { panel, beside } from './side.js';

const theme = () => document.documentElement.dataset.theme || 'system';
const LOOK = [['system', 'Same as system'], ['light', 'Light'], ['dark', 'Dark']];
const EXPIRY = [['24', '1 day'], ['168', '7 days'], ['720', '30 days'], ['0', 'Never']];
const n = (c, one, many) => (c ? plural(c, one, many) : 'None');

// id, title, icon, what it is set to, words it is also found by, admins only
const PAGES = [
  ['You', [
    ['sign-in', 'Signing in', 'lock', c => [c.st.user, c.st.google && 'Google', c.st.two_factor && 'two-factor'].filter(Boolean).join(', '), 'password google apple two-factor authenticator code username sign out'],
    ['look', 'Appearance', 'look', () => LOOK.find(l => l[0] === theme())[1], 'theme dark light'],
    ['recovery', 'Recovery code', 'shield', () => (S.state.account?.recovery_saved ? 'Saved' : 'Not saved'), 'lost devices way back']]],
  ['People and access', [
    ['people', 'People', 'person', c => plural(c.users.length, 'person', 'people'), 'users accounts folder access rights invite admin', true],
    ['ai', 'AI access', 'key', c => n(c.tokens.length, 'key'), 'mcp token api claude scripts scopes'],
    ['networks', 'Allowed networks', 'shield', c => c.st.admin_cidrs || 'Any network', 'ip range cidr admin access', true]]],
  ['This server', [
    ['folders', 'Folders', 'files', c => `${c.st.roots.filter(r => r.enabled).length} of ${c.st.roots.length} shown`, 'libraries hidden names excludes patterns', true],
    ['nas', 'Connected NAS', 'nas', c => n(c.remotes.length, 'connected', 'connected'), 'smb samba remote share another server', true],
    ['storage', 'Storage and index', 'chart', c => `${size(c.stats.status.bytes)} in ${plural(c.stats.status.files, 'file')}`, 'overview size scan rescan types'],
    ['links', 'New links', 'link', c => `End after ${EXPIRY.find(e => +e[0] === c.st.default_expiry_hours)?.[1] || `${c.st.default_expiry_hours} hours`}`, 'default expiry size limit upload', true]]],
  ['Reaching it', [
    ['address', 'Addresses', 'globe', c => c.st.public_url.replace(/^https:\/\//, ''), 'public home url name proxy lan', true],
    ['direct', 'Direct connections', 'swap', c => ({ own: 'On, own port', helper: 'On, with a helper', off: 'Off' }[c.st.stun]), 'stun udp relay phones tether away', true],
    ['about', 'About', 'server', () => S.state.version, 'version help name']]],
];

export function serverSettings(main) {
  const admin = S.state.host.admin;
  const pages = PAGES.map(([t, ps]) => [t, ps.filter(p => admin || !p[5])]).filter(([, ps]) => ps.length);
  const flat = pages.flatMap(([, ps]) => ps);
  const index = h('div', { class: 'set-index' }), pane = h('div', { class: 'set-page' });
  const find = h('input', { type: 'search', placeholder: 'Search settings', 'aria-label': 'Search settings', autocomplete: 'off', oninput: () => { if (at && main.clientWidth < 720 && find.value) go(href('settings'), true); else draw(); } });
  main.append(h('div', { class: 'settings' }, h('div', { class: 'set-left' }, h('header', { class: 'top' }, h('h1', {}, 'Settings')), index), pane));
  // the field at the top searches what is on screen: here the settings
  const bar = document.querySelector('.bar'), files = bar?.firstChild;
  if (bar) bar.replaceChildren(h('label', { class: 'search' }, icon('search'), find, h('kbd', { 'aria-hidden': 'true' }, '/')));
  let c = null, at = '', page = null, dead = false;

  async function read() {
    const get = (p, or) => api(p).catch(() => or);
    const [st, users, tokens, remotes, stats] = await Promise.all([api('/api/settings'), admin ? get('/api/users', []) : [], get('/api/tokens', []), admin ? get('/api/remotes', []) : [], get('/api/stats', { status: {}, by_root: [], by_kind: [] })]);
    c = { st, users, tokens, remotes, stats };
  }
  function draw() {
    const q = find.value.trim().toLowerCase();
    main.classList.toggle('on-page', !!at);
    const item = ([id, title, ic, value]) => h('a', { class: 'row', href: id === 'ai' ? href('ai') : href('settings', [id]), 'aria-current': id === at ? 'true' : null }, icon(ic, 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, title), h('span', { class: 'note' }, value(c))), icon('chevron', 'go'));
    const got = pages.map(([t, ps]) => [t, ps.filter(([, title, , value, words]) => !q || `${title} ${value(c)} ${words}`.toLowerCase().includes(q))]).filter(([, ps]) => ps.length);
    put(index, got.length ? got.map(([t, ps]) => h('section', { class: 'group' }, h('h2', {}, t), h('div', { class: 'section' }, ps.map(item)))) : h('p', { class: 'none' }, `Nothing in Settings is called \u201c${find.value.trim()}\u201d`));
  }
  // set saves one value at once and says so next to it
  const set = async (body, el) => {
    const say = el?.closest('.field, .row')?.querySelector('.saved');
    try { await api('/api/settings', { method: 'PUT', body }); Object.assign(c.st, body); if (say) { say.textContent = 'Saved'; setTimeout(() => { say.textContent = ''; }, 2500); } draw(); } catch (x) { toast(x.message); }
  };
  const saved = () => h('span', { class: 'saved', role: 'status' });
  const line = (label, key, attrs) => { const f = h('input', { type: 'text', autocomplete: 'off', spellcheck: 'false', value: c.st[key] || '', onchange: () => set({ [key]: f.value.trim() }, f), ...attrs }); return h('label', { class: 'field' }, h('span', {}, label, saved()), f); };
  const onoff = (label, key) => row(label, [saved(), toggle(c.st[key], (v, el) => set({ [key]: v }, el), { 'aria-label': label })]);

  const VIEW = {
    'sign-in': signing,
    look: () => section('', h('div', { class: 'row wrap' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, 'Theme')), segmented('Theme', LOOK, theme(), v => { setTheme(v); draw(); }))),
    recovery: () => section('', row('Recovery code', btn(S.state.account?.recovery_saved ? 'Make a new one' : 'Make recovery code', () => recovery().then(draw)), { note: S.state.account?.recovery_saved ? 'Saved. Making a new one ends the old one.' : 'The only way back in if every device is lost.' })),
    networks: () => line('Settings and files can be opened from', 'admin_cidrs', { placeholder: '192.168.1.0/24, 100.64.0.0/10', class: 'mono' }),
    folders: () => [section('Shown to people and devices', c.st.roots.map(r => { const t = toggle(r.enabled, v => { r.enabled = v; set({ roots: c.st.roots.filter(x => x.enabled).map(x => x.name) }, t); }, { 'aria-label': r.name }); return h('div', { class: 'row' }, icon('folder', 'lead'), h('span', { class: 'row-text' }, r.name), t); })),
      (() => { const f = h('textarea', { rows: 6, class: 'mono', spellcheck: 'false', onchange: () => set({ excludes: f.value }, f) }, c.st.excludes); return h('label', { class: 'field' }, h('span', {}, 'Names to leave out everywhere, one on each line', saved()), f); })()],
    nas,
    storage,
    links: () => [h('div', { class: 'field' }, h('span', {}, 'New links end after', saved()), segmented('New links end after', EXPIRY, String(c.st.default_expiry_hours), v => set({ default_expiry_hours: +v }, pane.querySelector('.seg')))),
      line('Largest file people can send, in MB', 'max_upload_mb', { type: 'number', min: 0, placeholder: 'No limit', value: c.st.max_upload_mb || '' })],
    address: () => [line('Address for links and for everyone outside', 'public_url', { placeholder: 'https://files.example.com', inputmode: 'url' }), line('Address at home', 'lan_url', { placeholder: 'https://192.168.1.10:47823', inputmode: 'url' }),
      section('Also open from outside', onoff('This app under every address', 'public_ui'), onoff('AI access', 'public_mcp'))],
    direct: () => [h('div', { class: 'field' }, h('span', {}, 'Finding a direct way between devices', saved()), segmented('Finding a direct way', [['own', 'Own port'], ['helper', 'With a helper'], ['off', 'Off']], c.st.stun, v => { set({ stun: v }, pane.querySelector('.seg')); show(); })),
      c.st.stun === 'helper' && line('Helper', 'stun_helper', { placeholder: 'stun.example.com:3478', class: 'mono' }),
      c.st.stun !== 'off' && row('Reachable from outside', [h('span', { class: 'value' }, c.st.stun_ok ? 'Yes' : 'No'), btn('Check again', e => busy(e.currentTarget, () => new Promise(ok => setTimeout(ok, 700))))]),
      section('', onoff('Paired phones without a port forward', 'tether'))],
    about: () => section('', row('Name of this server', h('span', { class: 'value' }, here().name, btn('Rename', renameThis))), row('Version', h('span', { class: 'value num' }, S.state.version)), helpURL() && h('a', { class: 'row', href: helpURL(), target: '_blank', rel: 'noopener' }, h('span', { class: 'row-text' }, 'Help'), icon('open', 'go'))),
  };

  function signing() {
    const way = (label, on, unlink) => row(label, btn(on ? 'Unlink' : 'Link', () => {}, { 'aria-label': `${on ? 'Unlink' : 'Link'} ${label}` }), { note: on || 'Not linked' });
    const change = btn('Change', () => panel('Change password', close => {
      const err = errorLine(), a = h('input', { type: 'password', autocomplete: 'current-password', required: true, autofocus: true }), b = h('input', { type: 'password', autocomplete: 'new-password', minlength: 10, placeholder: 'At least 10 characters', required: true }), ok = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, 'Change password'));
      return h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => { try { await post('/api/password', { current: a.value, new: b.value }); close(); toast('Password changed'); } catch (x) { fail(err, x); } }); } }, field('Password now', a), field('New password', b), err, h('div', { class: 'actions foot' }, ok));
    }));
    return [section('', row('Username', h('span', { class: 'value' }, c.st.user)), row('Password', change)),
      section('Sign in with', way('Google', c.st.google), way('Apple', c.st.apple)),
      section('Second step', row('Authenticator app', btn(c.st.two_factor ? 'Turn off' : 'Set up', () => {}), { note: c.st.two_factor ? `On, ${plural(c.st.recovery_left, 'recovery code')} left` : 'Off' })),
      h('div', { class: 'actions start' }, btn('Sign out', async () => { await post('/api/logout').catch(() => {}); refresh(); }, { cls: 'danger' }))];
  }
  function nas() {
    const add = () => panel('Connect a NAS', close => {
      const err = errorLine(), f = {}, box = h('div', {}), ok = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, 'Connect'));
      let kind = 'smb';
      const inp = (k, label, a = {}) => field(label, f[k] = h('input', { type: 'text', autocomplete: 'off', spellcheck: 'false', ...a }));
      const fields = () => put(box, kind === 'smb' ? [inp('host', 'Address', { placeholder: '192.168.1.20' }), inp('share', 'Shared folder', { placeholder: 'Media' }), inp('user', 'Username'), inp('password', 'Password', { type: 'password', autocomplete: 'new-password' })] : [inp('url', 'Address', { placeholder: 'https://burrow.example.com' }), inp('token', 'Key made in its AI access', { type: 'password' })]);
      fields();
      return h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => { try { await post('/api/remotes', { kind, ...Object.fromEntries(Object.entries(f).map(([k, i]) => [k, i.value.trim()])) }); close(); await read(); draw(); show(); } catch (x) { fail(err, x); } }); } },
        field('Name', f.name = h('input', { type: 'text', placeholder: 'Office NAS', required: true, autofocus: true })), h('div', { class: 'field' }, h('span', {}, 'What it is'), segmented('What it is', [['smb', 'Shared folder (SMB)'], ['burrow', 'Burrow']], kind, v => { kind = v; fields(); })), box, err, h('div', { class: 'actions foot' }, ok));
    });
    return [section('', c.remotes.length ? c.remotes.map(r => row(r.name, btn('Remove', async () => { if (!await confirm({ title: `Remove ${r.name}?`, text: 'Its folders disappear from here. No file on it is touched.', action: 'Remove' })) return; await api('/api/remotes/' + r.id, { method: 'DELETE' }).catch(x => toast(x.message)); await read(); draw(); show(); }, { 'aria-label': `Remove ${r.name}` }), { ic: 'nas', note: r.error || `${r.config.host || r.config.url}, ${r.config.share || 'all folders'}` })) : h('p', { class: 'none' }, 'Nothing is connected')), h('div', { class: 'actions start' }, btn('Connect a NAS', add, { ic: 'plus' }))];
  }
  function storage() {
    const s = c.stats, KIND = { image: 'Pictures', video: 'Video', audio: 'Audio', doc: 'Documents', archive: 'Archives', code: 'Code', '3d': '3D models', other: 'Other' };
    const bars = (rows, name) => { const max = Math.max(1, ...rows.map(r => r.bytes)); return h('div', { class: 'bars' }, rows.map(r => h('div', {}, h('span', {}, name(r)), h('span', { class: 'meter', 'aria-hidden': 'true' }, h('span', { style: `width:${(100 * r.bytes / max).toFixed(1)}%` })), h('span', { class: 'num' }, size(r.bytes)), h('span', { class: 'num note' }, plural(r.files, 'file'))))); };
    return [section('Folders', bars(s.by_root, r => r.name)), section('Kinds of files', bars(s.by_kind, r => KIND[r.name] || r.name)),
      section('Index', row('Last full look', admin && btn('Look now', e => busy(e.currentTarget, () => post('/api/rescan').then(() => toast('Looking through every folder'), x => toast(x.message)))), { note: `${cap(when(s.status.last_end))}, ${s.status.watching ? 'changes in between show at once' : 'changes show after the next one'}` }))];
  }

  async function show(r) {
    const id = r ? r.parts[0] || '' : at, p = flat.find(x => x[0] === id);
    if (!c) { const t = setTimeout(() => put(index, loading()), 250); try { await read(); } catch (x) { put(index, empty('Settings couldn\u2019t be read', x.message, btn('Try again', () => show(r), { cls: 'primary' }))); return; } finally { clearTimeout(t); } if (dead) return; }
    at = p ? id : '';
    if (id !== 'people') beside(null);
    draw();
    if (!p) { put(pane); page = null; return; }
    if (id === 'people' && page?.id === 'people') { page.show(r); return; }
    const back = h('a', { class: 'btn plain back', href: href('settings') }, icon('back'), h('span', {}, 'Settings'));
    const box = h('div', { class: 'content' });
    page = id === 'people' ? { id, ...peoplePage(box, async () => { await read(); draw(); }) } : { id };
    put(pane, back, h('header', { class: 'top' }, h('h2', { class: 'd-title', tabindex: -1 }, p[1]), page.add), box);
    if (id === 'people') page.show(r); else put(box, VIEW[id]());
  }
  return { show, update() {}, title: () => flat.find(x => x[0] === at)?.[1] || 'Settings', leave() { dead = true; beside(null); if (bar && files) bar.replaceChildren(files); } };
}
