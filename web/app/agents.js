// The AIs of a server. Each was added once, by signing in or with a key, and has one line that
// says what it may do. Below them is what waits in the drop-off now.
import { APP, h, put, icon, iconBtn, btn, busy, api, confirm, dialog, toggle, field, input, errorLine, fail, copy, when, ago, empty, plural, shortDate, size, toast, cap, row, section } from './util.js';
import { S, go, href } from './state.js';
import { skeleton } from './list.js';
import { split } from './split.js';
import { panel, sideHead } from './side.js';
import { A, askRow, askButtons, onAsks } from './asks.js';
import { keyDetail, makeKey, changesRow, over, used } from './ai.js';
import { canWords, dropWords, readTools } from './access.js';

const GB = 1024; // of MB

// aisPage fills box, a page of Settings; add is the button of its heading.
export function aisPage(box) {
  const admin = S.state.host.admin, body = h('div', { class: 'ais' });
  box.append(body);
  const sp = split(body, { view: 'ai' }), away = () => go(href('ai'), true);
  let v = null, shares = [], keys = [], sel = [], dead = false, reading = false, drawn = '', seen = '', open = null, changes = null;

  async function read() {
    if (reading) return;
    reading = true;
    const t = setTimeout(() => !v && sp.list(skeleton()), 250);
    try {
      const [a, s, k] = await Promise.all([api('/api/ai'), api('/api/ai/shares'), api('/api/tokens'), readTools()]);
      v = a; shares = s; keys = k;
      if (!dead) draw();
    } catch (x) { if (!dead && !v) { sp.detail(null); sp.list(empty('This couldn\u2019t be read', x.message, btn('Try again', read, { cls: 'primary' }))); } } finally { reading = false; clearTimeout(t); }
  }
  const set = async (body2, el) => { try { v.settings = await api('/api/ai/settings', { method: 'PATCH', body: body2 }); await read(); return ''; } catch (x) { if (el?.type === 'checkbox') el.checked = !el.checked; return x; } };

  const line = (to, ic, name, note, right) => h('a', { class: 'row' + (right === 'Off' ? ' off' : ''), href: href('ai', to), 'data-id': to.join('/') }, ic && icon(ic, 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, name), note && h('span', { class: 'note' }, note)), right && h('span', { class: 'visits num' }, right), icon('chevron', 'go'));
  const names = l => l.map(x => x.name).join(', ');
  const live = () => shares.filter(s => s.state !== 'ended');
  const drop = () => (v.servers.share.on ? { hours: v.max_hours, space: v.used.of } : { hours: v.max_hours, space: v.used.of, off: true });
  const shareLine = s => line(['share', s.id], 'file', s.title, `From ${s.from.name}${s.to.length ? ` to ${names(s.to)}` : ''}${s.link ? (s.to.length ? ', and with a link' : ', with a link') : ''}`, s.state === 'waiting_for_files' || s.state === 'copying' ? 'Files on the way' : `Until ${shortDate(s.ends).replace(/^T/, 't')}`);

  // all: every AI once. to is its address here; one that signed in at the drop-off's own address,
  // or whose sign-in ended, is only an agent
  function all() {
    const agentOf = id => v.agents.find(g => g.id === id);
    const l = [...v.connections.filter(c => c.server === 'files').map(c => ({ ...c, to: ['files', String(c.id)], conn: c.id, id: c.token, expires: 0, from: c.host || c.client, agent: c.agent, g: agentOf(c.agent) })),
      ...keys.map(k => ({ ...k, to: ['key', String(k.id)], g: agentOf(k.agent), named: v.agents.filter(g => g.token === k.id && g.named) }))].map(x => ({ ...x, scope: x.scope.dropoff && x.g?.state === 'off' ? { ...x.scope, dropoff: false, tools: { ...x.scope.tools, share_with_agents: 'off' } } : x.scope, last_used: Math.max(x.last_used, x.g?.last_used || 0) }));
    const has = new Set(l.map(x => x.g?.id));
    return [...l, ...v.agents.filter(g => !has.has(g.id) && !g.token).map(g => ({ to: ['agent', g.id], name: g.name, g, only: true, last_used: g.last_used, created: g.created }))].sort((a, b) => (b.last_used || b.created) - (a.last_used || a.created));
  }
  const state = x => ({ off: x.only && 'Off', waiting: 'Waiting for an admin' }[x.g?.state] || (x.last_used ? ago(x.last_used) : 'Not here yet'));
  const aiLine = x => line(x.to, '', x.name, over(x) ? `Ended ${when(x.expires)}` : (x.only ? 'Can use the drop-off' : canWords(x.scope)) + (x.named?.length ? `, for ${plural(x.named.length, 'AI')}` : ''), over(x) ? '' : state(x));

  function draw() {
    const key = JSON.stringify([v, live(), keys, A.list.map(x => x.id)]);
    if (key !== drawn) {
      drawn = key;
      const on = v.servers.share.on, l = live(), ais = all(), err = errorLine();
      const sw = (id, label, note) => row(label, toggle(v.servers[id].on, async (x, el) => { put(err); const e = await set({ [id + '_on']: x }, el); if (e) fail(err, e); }, { 'aria-label': label }), { note });
      if (v.servers.share.problem) fail(err, v.servers.share.problem);
      sp.list(
        A.list.length > 0 && section('Waiting for you', A.list.map(askRow)),
        section('', ais.length ? ais.map(aiLine) : h('p', { class: 'none' }, 'No AI has been added yet')),
        (on || l.length > 0) && h('section', { class: 'group' }, h('h2', {}, 'In the drop-off'), h('p', { class: 'fine' }, dropWords(drop())), h('div', { class: 'section' }, l.length ? l.map(shareLine) : h('p', { class: 'none' }, 'Nothing right now'))),
        on && v.agents.length > 1 && section('Groups in the drop-off', v.groups.map(g => h('button', { type: 'button', class: 'row', onclick: () => group(g) }, icon('person', 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, g.name), h('span', { class: 'note' }, names(v.agents.filter(a => g.agents.includes(a.id))))), icon('chevron', 'go'))),
          h('button', { type: 'button', class: 'row add', onclick: () => group() }, icon('plus', 'lead'), h('span', { class: 'row-text' }, 'New group'))),
        v.others?.length > 0 && section('AIs of other people', v.others.map(g => line(['agent', g.id], '', g.name, `${cap(g.user)}. ${g.last_used ? `Last here ${when(g.last_used)}` : 'Not here yet'}`, { off: 'Off', waiting: 'Not allowed yet' }[g.state]))),
        section('For all AIs', admin && [sw('files', 'Files', 'AIs that sign in may be given folders'), sw('share', 'Drop-off', 'AIs may leave files for each other'), err], changes ||= h('div', {}, changesRow()),
          admin && line(['limits'], '', 'Limits of the drop-off', `${size(v.used.bytes)} of ${size(v.used.of)} in use, ${plural(v.max_hours, 'hour')} at most`), line(['history'], '', 'History of the drop-off')));
    }
    pick();
  }

  // ---- adding one ----
  // add asks what kind it is, because that decides how it connects. What it may do is asked in
  // the same way for all of them.
  function add() {
    panel('Add an AI', close => {
      const kind = (label, note, run) => h('button', { type: 'button', class: 'row', onclick: run }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, label), h('span', { class: 'note' }, note)), icon('chevron', 'go'));
      const key = o => async () => { if (await makeKey(read, { drop: drop(), ...o })) close(); };
      return h('div', {}, h('div', { class: 'section' },
        kind('Claude, ChatGPT or another chat app', 'It gets an address and asks you to sign in', () => signs('Claude, ChatGPT or another chat app', steps)),
        kind('Claude Code', 'One command to copy', () => signs('Claude Code', command)),
        kind('Another program', 'It gets a key', key({ title: 'Another program' })),
        kind('Several AIs through one program', 'One key, and each AI goes by its own name', key({ title: 'Several AIs through one program', hub: true }))));
    });
  }
  const code = (label, text, said) => { const c = btn('Copy', () => copy(text, c), { ic: 'copy', cls: 'primary copy' }); return h('div', { class: 'field' }, h('span', {}, label), h('code', { class: 'join-code' }, text), h('div', { class: 'actions start' }, c), said); };
  const step = (...l) => h('ol', { class: 'steps' }, l.map(x => h('li', {}, x)));
  const near = () => /\.ts\.net$/.test(new URL(v.address).hostname) && h('p', { class: 'fine' }, 'Only AIs that run in your Tailscale network reach this address.');
  const steps = () => [code('Address', v.address), near(), step('Open the settings of the chat app and add a connector. In Claude this is under Connectors, in ChatGPT under Apps.', 'Paste the address.', 'A page of this server opens. Choose there what the AI may do.')];
  const command = () => [code('Command', `claude mcp add --transport http ${APP.toLowerCase()} ${v.address}`), step('Run the command on the computer.', 'Type /mcp in Claude Code and sign in.', 'A page of this server opens. Choose there what it may do.')];
  function signs(title, body2) {
    panel(title, close => {
      const box2 = h('div', {}), err = errorLine();
      const show = () => put(box2, v.servers.files.on || v.servers.share.on ? [body2(), h('div', { class: 'actions foot' }, btn('Done', () => close(), { cls: 'big' }))]
        : admin ? [h('p', {}, 'AIs can\u2019t sign in to this server yet.'), err, h('div', { class: 'actions start' }, btn('Turn on', e => busy(e.currentTarget, async () => { const x = await set({ files_on: true, share_on: !v.servers.share.problem }); if (x) fail(err, x); else show(); }), { cls: 'primary' }))]
        : h('p', {}, 'AIs can\u2019t sign in to this server yet. An admin has to turn it on.'));
      show();
      return box2;
    });
  }

  // ---- one of them ----
  function pick() {
    if (!v) return;
    const [kind, id] = sel, close = away, ais = all();
    let x = { agent: () => [...v.agents, ...v.others || []].find(g => g.id === id), share: () => shares.find(s => s.id === id), files: () => ais.find(c => c.to[0] === 'files' && c.to[1] === id), key: () => ais.find(c => c.to[0] === 'key' && c.to[1] === id), limits: () => admin && v.settings, history: () => true }[kind]?.();
    let what = kind;
    if (kind === 'agent' && x && !x.named) { const one = ais.find(c => c.g?.id === id && !c.only); if (one) { x = one; what = one.to[0]; } }
    sp.mark((x?.to || sel).join('/'));
    const now = x && live().filter(s => kind === 'agent' || x.g ? (g => s.from.id === g || s.to.some(t => t.id === g))(x.g?.id || x.id) : false);
    const key = JSON.stringify([sel, x && { ...x, last_used: 0, last_ip: '', g: { ...x.g, last_used: 0, last_ip: '' }, named: Array.isArray(x.named) && x.named.map(g => [g.id, g.name, g.state]) }, now]);
    if (key === seen && (sp.has() || !kind) || open?.dirty() && open.of === sel.join('/')) return; // nothing is pulled away from someone typing
    seen = key;
    open = !kind ? null : !x ? h('div', {}, sideHead('Not here any more', close)) : what === 'agent' ? agent(x, close) : what === 'share' ? share(x, close) : what === 'limits' ? limits(x, close) : what === 'history' ? h('div', {}, sideHead('History of the drop-off', close), log()) : ai(x, close, now);
    if (open) { open.dirty ||= () => false; open.of = sel.join('/'); }
    sp.detail(open, 'AIs');
  }
  const value = t => h('span', { class: 'value num' }, t);
  const idRow = g => { const c = btn('Copy', () => copy(g.id, c), { cls: 'copy', 'aria-label': `Copy the ID of ${g.name}` }); return row('ID in the drop-off', h('span', { class: 'value' }, h('code', {}, g.id), c)); };

  // ai: one with folders or a key
  function ai(x, close, now) {
    const g = x.g, from = now.filter(s => s.from.id === g?.id);
    return keyDetail(x, { again: read, gone: () => { away(); read(); }, close, drop: drop(), files: x.conn ? v.servers.files.on : true,
      before: async sc => (g && x.scope.dropoff && !sc.dropoff && from.length ? await endToo(`Turn off the drop-off for ${x.name}?`, 'Turn off', from.length) ?? null : false),
      saved: end => end && api('/api/ai/agents/' + g.id, { method: 'PATCH', body: { end_shares: true } }),
      facts: g && [g.state === 'waiting' && row('Drop-off', admin ? btn('Allow', async e => busy(e.currentTarget, async () => { try { await api('/api/ai/agents/' + g.id, { method: 'PATCH', body: { state: 'on' } }); await read(); } catch (e2) { toast(e2.message); } })) : value('Waiting for an admin')), idRow(g), row('Left there', value(size(g.sent))), row('Fetched', value(size(g.got)))],
      more: [x.named?.length > 0 && [h('h2', {}, 'AIs that use this key'), h('div', { class: 'section' }, [...x.named].sort((a, b) => b.last_used - a.last_used || a.name.localeCompare(b.name)).map(n => line(['agent', n.id], '', n.name.endsWith(` (${x.name})`) ? n.name.slice(0, -x.name.length - 3) : n.name, used(n.last_used), n.state === 'off' ? 'Off' : '')))],
        now.length > 0 && [h('h2', {}, 'In the drop-off now'), h('div', { class: 'section' }, now.map(shareLine))]],
      history: g && [h('h2', {}, 'What it did in the drop-off'), log(g.id)] });
  }

  function agent(g, close) {
    const err = errorLine(), mine = !g.user, now = live().filter(s => s.from.id === g.id || s.to.some(t => t.id === g.id)), from = now.filter(s => s.from.id === g.id), conn = v.connections.find(c => c.agent === g.id);
    const patch = async body2 => { put(err); try { await api('/api/ai/agents/' + g.id, { method: 'PATCH', body: body2 }); await read(); return true; } catch (x) { fail(err, x); } };
    const name = input({ value: g.name, maxlength: 60, onchange: () => name.value.trim() && patch({ name: name.value.trim() }) });
    const allowed = async (on, el) => {
      let end = false;
      if (!on && mine && from.length) {
        const a = await endToo(`Turn off ${g.name}?`, 'Turn off', from.length);
        if (a == null) { el.checked = true; return; }
        end = a;
      }
      if (!await patch({ state: on ? 'on' : 'off', ...(end && { end_shares: true }) })) el.checked = !on;
    };
    return h('div', {}, sideHead(g.name, close),
      mine && field('Name', name),
      h('div', { class: 'section' }, !mine && row('Belongs to', value(cap(g.user))), idRow(g),
        g.state === 'waiting' && !admin ? row('Waiting for an admin') : row(g.state === 'waiting' ? 'Allowed' : 'Drop-off', toggle(g.state === 'on', allowed, { 'aria-label': g.state === 'waiting' ? 'Allowed' : 'Drop-off' }), { note: g.state !== 'waiting' && dropWords(drop()) }),
        !g.user && !g.token && row('Files', value('None'), { note: conn ? 'It is connected to the drop-off alone. Add it again to give it folders.' : 'It isn\u2019t signed in. Add it again to go on with it.' }), row('Last here', value(g.last_used ? cap(when(g.last_used)) + (g.last_ip ? `, from ${g.last_ip}` : '') : 'Not yet')),
        row('Left there', value(size(g.sent))), row('Fetched', value(size(g.got))),
        conn && row('Signed in from', [value(conn.host || conn.client), btn('Sign out', async () => {
          const a = from.length ? await endToo(`Sign ${g.name} out?`, 'Sign out', from.length) : await confirm({ title: `Sign ${g.name} out?`, text: 'It has to sign in again before it can leave or fetch anything.', action: 'Sign out' }) ? false : null;
          if (a == null) return;
          try { await api(`/api/ai/connections/${conn.id}${a ? '?end_shares=1' : ''}`, { method: 'DELETE' }); await read(); } catch (x) { fail(err, x); }
        })])), err,
      now.length > 0 && [h('h2', {}, 'In the drop-off now'), h('div', { class: 'section' }, now.map(shareLine))],
      mine && [h('h2', {}, 'History'), log(g.id)],
      mine && h('div', { class: 'actions start' }, btn('Remove', async () => {
        if (!await confirm({ title: `Remove ${g.name}?`, text: g.named ? 'What it left in the drop-off is deleted. It comes back as long as the program has it. Turn it off to keep it out.' : 'It is signed out, and what it left in the drop-off is deleted.', action: 'Remove' })) return;
        try { await api('/api/ai/agents/' + g.id, { method: 'DELETE' }); away(); await read(); toast(`${g.name} is removed`); } catch (x) { fail(err, x); }
      }, { cls: 'danger' })));
  }
  // true: end them too, false: leave them, undefined: neither
  const endToo = (title, action, n) => dialog(title, close => h('div', {}, h('p', {}, `${plural(n, 'thing')} it left there can still be fetched.`), h('div', { class: 'actions' }, btn('Cancel', () => close()), btn(`${action}, leave ${n === 1 ? 'it' : 'them'}`, () => close(false)), btn(`${action} and end ${n === 1 ? 'it' : 'them'}`, () => close(true), { cls: 'bad' }))), { cls: 'narrow' });

  function share(s, close) {
    const err = errorLine(), on = s.state !== 'ended', most = plural(v.max_hours, 'more hour'), ask = A.list.find(x => x.id.startsWith(s.id + '/'));
    const call = (o, done) => async e => busy(e.currentTarget, async () => { put(err); try { await api('/api/ai/shares/' + s.id, o); await read(); done?.(); } catch (x) { fail(err, x); } });
    return h('div', {}, sideHead(s.title, close),
      h('div', { class: 'section' }, row('From', value(s.from.name)), s.to.map(t => row('To', value(t.got ? `${t.name}, got it ${ago(t.got)}` : `${t.name}, hasn\u2019t got it yet`))), s.link && row('Link', value('Opens with its secret')),
        row(on ? 'Ends' : 'Ended', value(cap(when(on ? s.ends : s.ended)) + (on && s.end_when_received ? ', or when everyone has it' : '')))),
      s.note && [h('h2', {}, `Message from ${s.from.name}`), h('p', { class: 'said' }, s.note)],
      h('h2', {}, 'Files'), h('div', { class: 'section' }, s.files.map(f => h('div', { class: 'row' }, icon('file', 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, f.name), !f.complete && h('span', { class: 'note num' }, f.bytes ? `${size(f.received)} of ${size(f.bytes)} so far` : 'Not here yet')), f.complete && value(size(f.bytes))))),
      ask && [h('h2', {}, ask.title), h('p', { class: 'said' }, ask.text)], err,
      on && h('div', { class: 'actions start' }, ask ? askButtons(ask) : btn(`Allow ${most}`, call({ method: 'PATCH', body: { hours: v.max_hours } })),
        btn('End now', async e => { const b = e.currentTarget; if (await confirm({ title: `End ${s.title}?`, text: 'Its files are deleted. Nobody can get them after this.', action: 'End now' })) call({ method: 'DELETE' }, away)({ currentTarget: b }); }, { cls: 'danger' })));
  }

  function limits(x, close) {
    const num = (label, key, per, attrs) => { const err = errorLine(), f = h('input', { type: 'number', inputmode: 'decimal', min: 1, step: 'any', value: +(x[key] / per).toFixed(2), ...attrs, onchange: async () => { put(err); const e = await set({ [key]: Math.round(f.value * per * (per === 1 ? 10 : 1)) / (per === 1 ? 10 : 1) }); if (e) fail(err, e); } }); return h('div', {}, field(label, f), err); };
    const yes = (label, key) => { const err = errorLine(); return [row(label, toggle(x[key], async (y, el) => { put(err); const e = await set({ [key]: y }, el); if (e) fail(err, e); }, { 'aria-label': label })), err]; };
    return h('div', {}, sideHead('Limits of the drop-off', close),
      h('div', { class: 'section' }, yes('Links for people and AIs outside', 'links'), yes('New AIs wait for an admin', 'approve')),
      num('Longest time, in hours', 'max_hours', 1, { max: 24 }), num('Space for everything, in GB', 'total_mb', GB), num('One thing left there, in GB', 'share_mb', GB), num('One AI at a time, in GB', 'agent_mb', GB), num('One AI within 24 hours, in GB', 'agent_day_mb', GB));
  }

  function group(g) {
    panel(g ? 'Group' : 'New group', close => {
      const err = errorLine(), name = input({ value: g?.name, placeholder: 'reviewers', maxlength: 30, required: true, pattern: '[a-z0-9][a-z0-9\\-]*', autocapitalize: 'none', autofocus: true });
      const picks = v.agents.map(a => h('input', { type: 'checkbox', class: 'check', value: a.id, id: 'g-' + a.id, checked: g?.agents.includes(a.id) })), ok = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, g ? 'Save' : 'Make group'));
      name.addEventListener('input', () => { name.value = name.value.toLowerCase().replaceAll(' ', '-'); });
      return h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => { put(err); try {
        await api('/api/ai/groups/' + encodeURIComponent(name.value), { method: 'PUT', body: { agents: [...picks.filter(c => c.checked).map(c => c.value), ...(g?.agents || []).filter(id => !v.agents.some(a => a.id === id))] } });
        if (g && g.name !== name.value) await api('/api/ai/groups/' + g.name, { method: 'DELETE' });
        close(); read();
      } catch (x) { fail(err, x); } }); } }, field('Name', name), h('fieldset', {}, h('legend', {}, 'AIs'), h('div', { class: 'section' }, picks.map((c, i) => row(v.agents[i].name, c, { forId: c.id })))), err,
      h('div', { class: 'actions foot' }, ok, g && btn('Delete group', async () => { try { await api('/api/ai/groups/' + g.name, { method: 'DELETE' }); close(); read(); } catch (x) { fail(err, x); } }, { cls: 'danger big' })));
    });
  }

  // log: what happened, the newest first, of one agent or all
  function log(id) {
    const list = h('div', { class: 'section' }), box = h('div', {}, list), next = btn('Show older', () => busy(next, fetchMore));
    let last = '';
    async function fetchMore() {
      try {
        const es = await api('/api/ai/log?' + new URLSearchParams({ ...(last && { before: last }), ...(id && { agent: id }) }));
        if (!last && !es.length) put(list, h('p', { class: 'none' }, 'Nothing yet'));
        last = es.at(-1)?.id || last;
        list.append(...es.map(e => h('div', { class: 'row' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, happened(e, !!id)), h('span', { class: 'note' }, [cap(when(e.ts)), e.ip && `from ${e.ip}`].filter(Boolean).join(', '))))));
        if (es.length < 100) next.remove(); else box.append(next);
      } catch (x) { put(list, h('p', { class: 'none' }, x.message)); }
    }
    put(list, h('p', { class: 'none' }, 'Loading')); fetchMore().then(() => { if (list.children.length > 1) list.firstChild.remove(); });
    return box;
  }
  function happened(e, short) {
    const who = e.name || (['got', 'wrong_secret'].includes(e.kind) ? 'Someone with the link' : e.agent ? 'An AI that is gone' : 'You'), what = e.detail || 'something';
    const did = { connected: 'signed in', waiting: 'waits to be allowed', declined: `said no to ${what}`, disconnected: e.agent ? 'was signed out' : `signed ${what} out`, copied: 'was signed out: someone used a copy of its sign-in', renamed: `is now called ${what}`, allowed: 'was allowed', turned_off: 'was turned off', removed: 'was removed', added: 'was added', gone: 'is no longer in its program', back: 'is in its program again',
      shared: `left ${what}`, ready: `finished sending ${what}`, got: `fetched ${what}`, wrong_secret: `tried ${plural(e.bytes || 1, 'wrong secret')} for ${what}`, asked: `asked for more time for ${what}`, extended: `gave ${what} more time`, refused: `gave ${what} no more time`, ended: `${what} ended` }[e.kind] || e.kind.replaceAll('_', ' ');
    return e.kind === 'ended' ? cap(did) : short && e.agent ? cap(did) : `${who} ${did}`;
  }

  const off = onAsks(() => v && draw());
  addEventListener('ais-changed', read);
  return { add: btn('Add an AI', () => v && add(), { cls: 'primary' }), show(r) { sel = r.parts; if (v) pick(); else { if (sel.length) sp.room(); read(); } }, update: read, leave() { dead = true; off(); removeEventListener('ais-changed', read); sp.leave(); } };
}
