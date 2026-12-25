// Settings of a server that shows this app: what an owner sets once, in groups, each on its
// own page, and all of them found by typing.
import { h, put, icon, api, post, btn, busy, segmented, toggle, field, size, plural, when, row, section, empty, errorLine, fail, toast, confirm, cap, copy } from './util.js';
import { S, here, href, go, helpURL } from './state.js';
import { setTheme } from './settings.js';
import { signingPage } from './account.js';
import { renameThis } from './devices.js';
import { peoplePage } from './people.js';
import { aisPage } from './agents.js';
import { tailPage, tailValue } from './tailscale.js';
import { panel, beside } from './side.js';
import { A } from './asks.js';
import { canNotify, notifies, setNotify } from './moves.js';

// pages with a sheet of their own beside them
const OWN = { people: peoplePage, ai: aisPage };
const theme = () => document.documentElement.dataset.theme || 'system';
const LOOK = [['system', 'Same as system'], ['light', 'Light'], ['dark', 'Dark']];
const EXPIRY = [['24', '1 day'], ['168', '7 days'], ['720', '30 days'], ['0', 'Never']];
const n = (c, one, many) => (c ? plural(c, one, many) : 'None');

// id, title, icon, what it is set to, words it is also found by, admins only
const PAGES = [
  ['You', [
    ['sign-in', 'Signing in', 'lock', c => [c.st.user, c.st.google && 'Google', c.st.apple && 'Apple', c.st.two_factor && 'two-factor'].filter(Boolean).join(', '), 'password google apple two-factor authenticator code username sign out recovery email required everyone'],
    ['look', 'Appearance', 'look', () => LOOK.find(l => l[0] === theme())[1], 'theme dark light'],
    ...(canNotify() ? [['notices', 'Notifications', 'bell', () => (notifies() ? 'On in this browser' : 'Off'), 'alerts messages transfers']] : [])]],
  ['People and access', [
    ['people', 'People', 'person', c => plural(c.users.length, 'person', 'people'), 'users accounts folder access rights invite admin', true],
    ['ai', 'AIs', 'key', c => (A.list.length ? `${plural(A.list.length, 'question')} for you` : [S.state.host.ai?.files && 'Files on', S.state.host.ai?.share && 'Share on', c.tokens.length && plural(c.tokens.length, 'key')].filter(Boolean).join(', ') || 'Off'), 'ai access mcp token api key claude chatgpt agents groups share scripts scopes limits'],
    ['networks', 'Allowed networks', 'shield', c => c.st.admin_cidrs || 'Any network', 'ip range cidr admin access', true]]],
  ['This server', [
    ['folders', 'Folders', 'files', c => `${c.st.roots.filter(r => r.enabled).length} of ${c.st.roots.length} shown`, 'libraries hidden names excludes patterns', true],
    ['nas', 'Connected NAS', 'nas', c => n(c.remotes.length, 'connected', 'connected'), 'smb samba remote share another server', true],
    ['storage', 'Storage and index', 'chart', c => { const sum = k => c.stats.by_root.reduce((n, r) => n + r[k], 0); return `${size(sum('bytes'))} in ${plural(sum('files'), 'file')}`; }, 'overview size scan rescan types'],
    ['links', 'New links', 'link', c => (!c.st.default_expiry_hours ? 'No end' : `End after ${EXPIRY.find(e => +e[0] === c.st.default_expiry_hours)?.[1] || `${c.st.default_expiry_hours} hours`}`), 'default expiry size limit upload', true]]],
  ['Reaching it', [
    ['address', 'Addresses', 'globe', c => c.st.public_url.replace(/^https:\/\//, '') || 'Not set', 'public home url name proxy lan tailscale vpn', true],
    ['tailscale', 'Tailscale', 'net', c => tailValue(c.st.tailscale), 'vpn tailnet ts.net private network https', true],
    ['email', 'Email', 'mail', c => (c.mail.error ? 'Needs a look' : c.mail.on ? c.mail.from : 'Not set up'), 'mail smtp server recovery forgot password send test', true],
    ['direct', 'Direct connections', 'swap', c => ({ own: 'On, own port', helper: 'On, with a helper', off: 'Off' }[c.st.stun]), 'stun udp relay phones tether away', true],
    ['about', 'About', 'server', () => S.state.version, 'version help name']]],
];

export function serverSettings(main) {
  const admin = S.state.host.admin;
  const pages = PAGES.map(([t, ps]) => [t, ps.filter(p => (admin || !p[5]) && (p[0] !== 'tailscale' || S.state.host.tailscale))]).filter(([, ps]) => ps.length);
  const flat = pages.flatMap(([, ps]) => ps);
  const warn = h('div', {}), index = h('div', { class: 'set-index' }), pane = h('div', { class: 'set-page' });
  const find = h('input', { type: 'search', placeholder: 'Search settings', 'aria-label': 'Search settings', autocomplete: 'off', oninput: () => { if (at && main.clientWidth < 720 && find.value) go(href('settings'), true); else draw(); } });
  main.append(h('div', { class: 'settings' }, h('div', { class: 'set-left' }, h('header', { class: 'top' }, h('h1', {}, 'Settings')), warn, index), pane));
  // the field at the top searches what is on screen: here the settings
  const bar = document.querySelector('.bar'), files = bar?.firstChild;
  if (bar) bar.replaceChildren(h('label', { class: 'search' }, icon('search'), find, h('kbd', { 'aria-hidden': 'true' }, '/')));
  let c = null, at = '', page = null, dead = false;

  async function read() {
    const get = (p, or) => api(p).catch(() => or);
    const [st, users, tokens, remotes, stats, mail] = await Promise.all([api('/api/settings'), admin ? get('/api/users', []) : [], get('/api/tokens', []), admin ? get('/api/remotes', []) : [], get('/api/stats', { status: {}, by_root: [], by_kind: [] }), admin ? get('/api/mail', {}) : {}]);
    c = { st, users, tokens, remotes, stats, mail };
  }
  function draw() {
    const q = find.value.trim().toLowerCase();
    main.classList.toggle('on-page', !!at);
    const item = ([id, title, ic, value]) => h('a', { class: 'row', href: id === 'ai' ? href('ai') : href('settings', [id]), 'aria-current': id === at ? 'true' : null }, icon(ic, 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, title), h('span', { class: 'note' }, c ? value(c) : '\u00a0')), icon('chevron', 'go'));
    const got = pages.map(([t, ps]) => [t, ps.filter(([, title, , value, words]) => !q || `${title} ${c ? value(c) : ''} ${words}`.toLowerCase().includes(q))]).filter(([, ps]) => ps.length);
    const pr = c && !q && !at && c.st.unnamed_proxies, line = pr && btn('Copy line', () => copy(pr.line, line), { cls: 'copy' });
    put(warn, pr && h('div', { class: 'notice in' }, icon('warn'), h('p', {}, h('b', {}, `A proxy at ${pr.addresses.join(', ')} isn\u2019t named.`), ' Everyone who comes through it counts as one visitor. Add this line to the container\u2019s settings: ', h('code', {}, pr.line)), line));
    put(index, got.length ? got.map(([t, ps]) => h('section', { class: 'group' }, h('h2', {}, t), h('div', { class: 'section' }, ps.map(item)))) : h('p', { class: 'none' }, `Nothing in Settings is called \u201c${find.value.trim()}\u201d`));
  }
  // set saves one value at once and says so next to it
  const set = async (body, el) => {
    const say = el?.closest('.field, .row')?.querySelector('.saved');
    try { const v = await api('/api/settings', { method: 'PUT', body }); if (body.roots) delete v.roots; Object.assign(c.st, v); if (say) { say.textContent = 'Saved'; setTimeout(() => { say.textContent = ''; }, 2500); } draw(); return true; } catch (x) { toast(x.message); if (el?.type === 'checkbox') el.checked = !el.checked; return false; }
  };
  const saved = () => h('span', { class: 'saved', role: 'status' });
  const line = (label, key, attrs) => { const f = h('input', { type: 'text', autocomplete: 'off', spellcheck: 'false', value: c.st[key] || '', onchange: () => set({ [key]: attrs?.type === 'number' ? +f.value || 0 : f.value.trim() }, f), ...attrs }); return h('label', { class: 'field' }, h('span', {}, label, saved()), f); };
  const onoff = (label, key) => row(label, [saved(), toggle(c.st[key], (v, el) => set({ [key]: v }, el), { 'aria-label': label })]);

  const VIEW = {
    'sign-in': signing,
    look: () => section('', h('div', { class: 'row wrap' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, 'Theme')), segmented('Theme', LOOK, theme(), v => { setTheme(v); draw(); }))),
    notices: () => { const err = errorLine(); return [section('', row('Transfers that end or stand still, and questions from AIs', toggle(notifies(), async (v, el) => { put(err); try { await setNotify(v); } catch (x) { el.checked = false; fail(err, x); } draw(); }, { 'aria-label': 'Transfers and questions from AIs' }))), err]; },
    networks: () => line('Settings and files can be opened from', 'admin_cidrs', { placeholder: '192.168.1.0/24, 100.64.0.0/10', class: 'mono' }),
    folders: () => [section('Shown to people and devices', c.st.roots.map(r => { const t = toggle(r.enabled, v => { r.enabled = v; set({ roots: c.st.roots.filter(x => x.enabled).map(x => x.name) }, t); }, { 'aria-label': r.name }); return h('div', { class: 'row' }, icon('folder', 'lead'), h('span', { class: 'row-text' }, r.name), t); })),
      (() => { const f = h('textarea', { rows: 6, class: 'mono', spellcheck: 'false', onchange: () => set({ excludes: f.value }, f) }, c.st.excludes); return h('label', { class: 'field' }, h('span', {}, 'Names to leave out everywhere, one on each line', saved()), f); })()],
    nas,
    storage,
    links: () => [h('div', { class: 'field' }, h('span', {}, 'New links end after', saved()), segmented('New links end after', EXPIRY, String(c.st.default_expiry_hours), v => set({ default_expiry_hours: +v }, pane.querySelector('.seg')))),
      line('Largest file people can send, in MB', 'max_upload_mb', { type: 'number', min: 0, placeholder: 'No limit', value: c.st.max_upload_mb || '' })],
    address: () => [section('', row('For your devices and this app', h('span', { class: 'value' }, S.state.account.url.replace(/^https:\/\/|\/account$/g, '')))), line('Address for links and for everyone outside', 'public_url', { placeholder: 'https://files.example.com', inputmode: 'url' }), homes(), found(),
      section('Also open from outside', onoff('This app under every address', 'public_ui'), onoff('AI keys', 'public_mcp'))],
    email,
    direct: () => [h('div', { class: 'field' }, h('span', {}, 'Finding a direct way between devices', saved()), segmented('Finding a direct way', [['own', 'Own port'], ['helper', 'With a helper'], ['off', 'Off']], c.st.stun, async v => { if (await set({ stun: v }, pane.querySelector('.seg'))) show(); })),
      c.st.stun === 'helper' && line('Helper', 'stun_helper', { placeholder: 'stun.example.com:3478', class: 'mono' }),
      c.st.stun !== 'off' && row(c.st.stun === 'own' ? 'Reached from outside' : 'Helper answers', [h('span', { class: 'value' }, c.st.stun_ok ? 'Yes' : c.st.stun === 'own' ? 'Not yet' : 'No'), btn('Check', e => busy(e.currentTarget, async () => { try { Object.assign(c.st, { stun_note: '' }, await post('/api/app/stun')); show(); } catch (x) { toast(x.message); } }))], { note: c.st.stun_note || (c.st.stun === 'own' ? 'Port 3478, UDP' : 'It sees only the public addresses of the two sides') }),
      section('', onoff('Paired phones without a port forward', 'tether'), c.st.tether && tether())],
    tailscale: () => (c.st.tailscale ? tailPage(c.st.tailscale, v => { c.st.tailscale = v; draw(); }) : null),
    about: () => section('', row('Name of this server', h('span', { class: 'value' }, here().name, admin && btn('Rename', () => renameThis().then(show)))), row('Version', h('span', { class: 'value num' }, S.state.version)), helpURL() && h('a', { class: 'row', href: helpURL(), target: '_blank', rel: 'noopener' }, h('span', { class: 'row-text' }, 'Help'), icon('open', 'go'))),
  };

  const homes = () => { const f = h('textarea', { rows: 3, class: 'mono', spellcheck: 'false', autocomplete: 'off', placeholder: 'https://192.168.1.10:47823\nhttps://100.101.102.103:47823', onchange: () => set({ lan_urls: f.value }, f) }, c.st.lan_urls ?? c.st.lan_url); return h('label', { class: 'field' }, h('span', {}, 'Addresses at home and in a VPN, one on each line', saved()), f); };
  const found = () => c.st.lan_found?.length > 0 && section('Found by itself', c.st.lan_found.map(u => row(u.replace(/^https:\/\//, ''))));

  function signing() { const box = h('div', {}); signingPage(box, c.st, admin, () => read().then(draw, () => {})); return box; }
  // email signs in to the mail server before anything is kept
  function email() {
    const m = c.mail, f = {}, err = errorLine(), e2 = errorLine(), ports = { tls: 465, starttls: 587, none: 25 };
    let how = m.security || 'tls';
    const inp = (k, label, v, a = {}) => field(label, f[k] = h('input', { type: 'text', autocomplete: 'off', spellcheck: 'false', value: v || '', ...a }));
    const ok = h('button', { type: 'submit', class: 'btn primary' }, h('span', {}, 'Save'));
    const form = h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => { put(err); try { c.mail = await api('/api/mail', { method: 'PUT', body: { host: f.host.value, port: +f.port.value || 0, security: how, user: f.user.value, password: f.password.value, from: f.from.value } }); toast('Email is on'); draw(); show(); } catch (x) { fail(err, x); } }); } },
      inp('host', 'Mail server', m.host, { required: true, placeholder: 'smtp.example.com', inputmode: 'url' }),
      h('div', { class: 'field' }, h('span', {}, 'Encryption'), segmented('Encryption', [['tls', 'TLS'], ['starttls', 'STARTTLS'], ['none', 'None, at home only']], how, v => { if (+f.port.value === ports[how]) f.port.value = ports[v]; how = v; })),
      inp('port', 'Port', m.port || ports[how], { inputmode: 'numeric', required: true }), inp('user', 'Username', m.user), inp('password', 'Password', '', { type: 'password', autocomplete: 'new-password', placeholder: m.has_secret ? 'Saved' : '' }), inp('from', 'Mails come from', m.from, { required: true, placeholder: 'nas@example.com' }), err,
      h('div', { class: 'actions start' }, ok, m.on && btn('Turn off', async () => { put(err); try { c.mail = await api('/api/mail', { method: 'DELETE' }); draw(); show(); } catch (x) { fail(err, x); } }, { cls: 'danger' })));
    if (m.error) fail(err, new Error(m.error));
    const to = h('input', { type: 'email', autocomplete: 'email', required: true, value: m.to || '', placeholder: 'mara@example.com' }), send = h('button', { type: 'submit', class: 'btn' }, h('span', {}, 'Send a test'));
    return [form, m.on && h('form', { class: 'group', onsubmit: e => { e.preventDefault(); busy(send, async () => { put(e2); try { toast(`Sent to ${(await post('/api/mail/test', { to: to.value })).sent}`); } catch (x) { fail(e2, x); } }); } }, field('Test goes to', to), e2, h('div', { class: 'actions start' }, send))];
  }
  const tether = () => { const v = h('span', { class: 'value' }, ''); api('/api/tether').then(t => put(v, !t.available ? t.error : !t.running ? t.error || 'Starting' : t.online ? `Reachable, ${plural(t.devices, 'phone')}` : 'Looking for a relay'), x => put(v, x.message)); return row('Now', v); };
  function nas() {
    const add = () => panel('Connect a NAS', close => {
      const err = errorLine(), f = {}, box = h('div', {}), ok = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, 'Connect'));
      let kind = 'smb';
      const inp = (k, label, a = {}) => field(label, f[k] = h('input', { type: 'text', autocomplete: 'off', spellcheck: 'false', ...a }));
      const more = kids => h('details', { class: 'more' }, h('summary', {}, 'More'), kids);
      // finder signs in there and lists what it shares
      const finder = () => {
        const list = h('div', { class: 'section' }), b = btn('Find shared folders', () => busy(b, async () => {
          put(err);
          try { const names = await post('/api/remotes/shares', values()); put(list, names.length ? names.map(n => h('button', { type: 'button', class: 'row', onclick: () => { f.share.value = n; put(list); } }, icon('folder', 'lead'), h('span', { class: 'row-text' }, n))) : h('p', { class: 'none' }, 'It shares no folders with this username')); } catch (x) { fail(err, x); }
        }), { ic: 'search' });
        return [h('div', { class: 'actions start' }, b), list];
      };
      const values = () => { const { port, ...v } = Object.fromEntries(Object.entries(f).map(([k, i]) => [k, i.value.trim()])); return { kind, ...v, ...(+port > 0 && { port: +port }) }; };
      const fields = () => put(box, kind === 'smb' ? [inp('host', 'Address', { placeholder: '192.168.1.20' }), inp('user', 'Username'), inp('password', 'Password', { type: 'password', autocomplete: 'new-password' }), inp('share', 'Shared folder', { placeholder: 'Media' }), finder(), more([inp('folder', 'Start in this folder of it', { placeholder: 'Photos/2026' }), inp('port', 'Port', { inputmode: 'numeric', placeholder: '445' }), inp('domain', 'Domain', { placeholder: 'WORKGROUP' })])] : [inp('url', 'Address', { placeholder: 'https://burrow.example.com' }), inp('token', 'Key made in its AI access', { type: 'password' }), more([inp('folder', 'Start in this folder of it', { placeholder: 'Photos/2026' }), inp('pin', 'Fingerprint of its certificate', { class: 'mono' })])]);
      fields();
      return h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => { try { await post('/api/remotes', values()); close(); await read(); draw(); show(); } catch (x) { fail(err, x); } }); } },
        field('Name', f.name = h('input', { type: 'text', placeholder: 'Office NAS', required: true, autofocus: true })), h('div', { class: 'field' }, h('span', {}, 'What it is'), segmented('What it is', [['smb', 'Shared folder (SMB)'], ['burrow', 'Burrow']], kind, v => { kind = v; for (const k of Object.keys(f)) if (k !== 'name') delete f[k]; fields(); })), box, err, h('div', { class: 'actions foot' }, ok));
    });
    return [section('', c.remotes.length ? c.remotes.map(r => row(r.name, btn('Remove', async () => { if (!await confirm({ title: `Remove ${r.name}?`, text: 'Its folders disappear from here. No file on it is touched.', action: 'Remove' })) return; await api('/api/remotes/' + r.id, { method: 'DELETE' }).catch(x => toast(x.message)); await read(); draw(); show(); }, { 'aria-label': `Remove ${r.name}` }), { ic: 'nas', note: r.error || `${r.config.host || r.config.url}, ${r.config.share || 'all folders'}` })) : h('p', { class: 'none' }, 'Nothing is connected')), h('div', { class: 'actions start' }, btn('Connect a NAS', add, { ic: 'plus' }))];
  }
  function storage() {
    const s = c.stats, KIND = { image: 'Pictures', video: 'Video', audio: 'Audio', doc: 'Documents', archive: 'Archives', code: 'Code', '3d': '3D models', other: 'Other' };
    const bars = (rows, name) => { const max = Math.max(1, ...rows.map(r => r.bytes)); return h('div', { class: 'bars' }, rows.map(r => h('div', {}, h('span', {}, name(r)), h('span', { class: 'meter', 'aria-hidden': 'true' }, h('span', { style: `width:${(100 * r.bytes / max).toFixed(1)}%` })), h('span', { class: 'num' }, size(r.bytes)), h('span', { class: 'num note' }, plural(r.files, 'file'))))); };
    return [section('Folders', bars(s.by_root, r => r.name)), section('Kinds of files', bars(s.by_kind, r => KIND[r.name] || r.name)),
      section('Index', row(s.status.scanning ? 'Scanning now' : 'Last scan', admin && btn('Scan now', e => busy(e.currentTarget, () => post('/api/rescan').then(() => toast('Scanning every folder'), x => toast(x.message)))), { note: s.status.error || (s.status.last_end ? cap(when(s.status.last_end)) : 'Not finished yet') }),
        (!s.status.watching || s.status.watch_note) && row('Changes made by other programs', h('span', { class: 'value' }, 'Shown after a scan'), { note: s.status.watch_note }))];
  }

  const top = (p, add) => [h('a', { class: 'btn plain back', href: href('settings') }, icon('back'), h('span', {}, 'Settings')), h('header', { class: 'top' }, h('h2', { class: 'd-title', tabindex: -1 }, p[1]), add)];
  async function show(r) {
    const id = !r ? at : r.view === 'ai' ? 'ai' : r.parts[0] || '', p = flat.find(x => x[0] === id);
    if (!c) { main.classList.toggle('on-page', !!p); if (OWN[id] && r.parts[id === 'ai' ? 0 : 1]) beside(h('div', {}), { page: true }); at = p ? id : ''; draw(); if (p) put(pane, ...top(p)); try { await read(); } catch (x) { put(index, empty('Settings couldn\u2019t be read', x.message, btn('Try again', () => show(r), { cls: 'primary' }))); return; } if (dead) return; }
    at = p ? id : '';
    if (page?.id !== id) { page?.leave?.(); if (!OWN[id]) beside(null); }
    draw();
    if (!p) { put(pane); page = null; return; }
    if (OWN[id] && page?.id === id) { if (r) page.show(r); return; }
    const box = h('div', { class: 'content' });
    page = { id, ...OWN[id]?.(box, async () => { await read(); draw(); }) };
    put(pane, ...top(p, page.add), box);
    if (OWN[id]) page.show(r); else put(box, VIEW[id]());
  }
  return { show, update() { page?.update?.(); }, title: () => flat.find(x => x[0] === at)?.[1] || 'Settings', leave() { dead = true; page?.leave?.(); beside(null); if (bar && files) bar.replaceChildren(files); } };
}
