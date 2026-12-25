// The AIs of a server: the two addresses an AI signs in at, the agents that hand files to
// one another, what is on its way between them, and what may read the person's own files.
import { APP, h, put, icon, iconBtn, btn, busy, api, confirm, dialog, toggle, field, input, errorLine, fail, copy, when, ago, empty, loading, plural, shortDate, size, toast, cap, row, section } from './util.js';
import { S, go, href } from './state.js';
import { split } from './split.js';
import { panel, sideHead } from './side.js';
import { A, askRow, askButtons, onAsks } from './asks.js';
import { readTools, keyDetail, makeKey, canText, over } from './ai.js';

const SERVERS = [['files', `${APP} Files`, 'Reads the folders you choose', 'netspline-files'], ['share', `${APP} Share`, 'Hands files from one AI to another', 'netspline-share']];
const used = t => (t ? `Last used ${when(t)}` : 'Not used yet');
const GB = 1024; // of MB

export function aisScreen(main) {
  const admin = S.state.host.admin, body = h('div', { class: 'content ais' });
  main.append(h('header', { class: 'top' }, h('div', { class: 'place' }, h('nav', { class: 'crumbs', 'aria-label': 'Place' }, h('a', { class: 'iconbtn plain up', href: href('settings'), 'aria-label': 'Back' }, icon('back')), h('ol', {}, h('li', {}, h('a', { href: href('settings') }, 'Settings')))), h('h1', {}, 'AIs')), btn('Make a key', () => makeKey(read), { ic: 'key' })), body);
  const sp = split(body, { view: 'ai' }), away = () => go(href('ai'), true);
  let v = null, shares = [], keys = [], sel = [], dead = false, reading = false, drawn = '', seen = '', more = false;

  async function read() {
    if (reading) return;
    reading = true;
    const t = setTimeout(() => !v && sp.list(loading()), 250);
    try {
      const [a, s, k] = await Promise.all([api('/api/ai'), api('/api/ai/shares'), api('/api/tokens'), readTools()]);
      v = a; shares = s; keys = k;
      if (!dead) draw();
    } catch (x) { if (!dead && !v) { sp.detail(null); sp.list(empty('This couldn\u2019t be read', x.message, btn('Try again', read, { cls: 'primary' }))); } } finally { reading = false; clearTimeout(t); }
  }
  const set = async (body2, el) => { try { v.settings = await api('/api/ai/settings', { method: 'PATCH', body: body2 }); await read(); return ''; } catch (x) { if (el?.type === 'checkbox') el.checked = !el.checked; return x; } };

  const line = (to, ic, name, note, right) => h('a', { class: 'row' + (right === 'Off' ? ' off' : ''), href: href('ai', to), 'data-id': to.join('/') }, icon(ic, 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, name), note && h('span', { class: 'note' }, note)), right && h('span', { class: 'visits num' }, right), icon('chevron', 'go'));
  const names = l => l.map(x => x.name).join(', ');
  const live = () => shares.filter(s => s.state !== 'ended');
  const connections = () => [...v.connections.filter(c => c.server === 'files').map(c => ({ ...c, conn: c.id, id: c.token, expires: 0, from: c.host || c.client })), ...keys];
  const shareLine = s => line(['share', s.id], 'file', s.title, `From ${s.from.name}${s.to.length ? ` to ${names(s.to)}` : ''}${s.link ? (s.to.length ? ', and by link' : ', by link') : ''}`, s.state === 'waiting_for_files' || s.state === 'copying' ? 'Files on the way' : `Until ${shortDate(s.ends)}`);

  function draw() {
    const key = JSON.stringify([v, live(), keys, A.list.map(x => x.id)]);
    if (key !== drawn) {
      drawn = key;
      const on = v.servers.share.on, l = live(), files = connections();
      sp.list(
        A.list.length > 0 && section('Waiting for you', A.list.map(askRow)),
        section('Addresses for Claude, ChatGPT and other AIs', SERVERS.map(server), commands()),
        (on || v.agents.length > 0) && section('Agents', v.agents.length ? v.agents.map(g => line(['agent', g.id], 'person', g.name, used(g.last_used), { off: 'Off', waiting: 'Waiting for an admin' }[g.state])) : h('p', { class: 'none' }, 'No AI has signed in yet')),
        (on || l.length > 0) && section('On its way between agents', l.length ? l.map(shareLine) : h('p', { class: 'none' }, 'Nothing right now')),
        section('Can open your files', files.length ? files.map(k => line([k.conn ? 'files' : 'key', String(k.conn || k.id)], 'key', k.name, over(k) ? `Ended ${when(k.expires)}` : `${canText(k)}. ${used(k.last_used)}`)) : h('p', { class: 'none' }, 'No AI can')),
        v.agents.length > 0 && section('Groups', v.groups.map(g => h('button', { type: 'button', class: 'row', onclick: () => group(g) }, icon('person', 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, g.name), h('span', { class: 'note' }, names(v.agents.filter(a => g.agents.includes(a.id))))), icon('chevron', 'go'))),
          h('button', { type: 'button', class: 'row add', onclick: () => group() }, icon('plus', 'lead'), h('span', { class: 'row-text' }, 'New group'))),
        v.others?.length > 0 && section('Agents of other people', v.others.map(g => line(['agent', g.id], 'person', g.name, `${cap(g.user)}. ${used(g.last_used)}`, { off: 'Off', waiting: 'Not allowed yet' }[g.state]))),
        section('', admin && line(['limits'], 'shield', 'Limits', `${size(v.used.bytes)} of ${size(v.used.of)} in use, ${plural(v.max_hours, 'hour')} at most`), line(['history'], 'clock', 'History')));
    }
    pick();
  }
  function server([id, name, does]) {
    const s = v.servers[id], err = errorLine(), c = iconBtn('copy', `Copy the address of ${name}`, async () => { await copy(s.address); toast('Address copied'); }, { cls: 'plain', disabled: !s.on });
    if (s.problem) fail(err, new Error(s.problem));
    return [h('div', { class: 'row' + (s.on ? '' : ' off') }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, name), h('span', { class: 'note' }, does), h('span', { class: 'note mono' }, new URL(s.address).origin, h('wbr'), new URL(s.address).pathname)), c,
      admin ? toggle(s.on, async (x, el) => { const e = await set({ [id + '_on']: x }, el); if (e) fail(err, e); }, { 'aria-label': name }) : !s.on && h('span', { class: 'visits' }, 'Off')), err];
  }
  // commands: a connector added on claude.ai is one agent for all of Claude; this makes one of a computer
  function commands() {
    const on = SERVERS.filter(([id]) => v.servers[id].on);
    return on.length > 0 && h('details', { class: 'more', open: more, ontoggle: e => { more = e.target.open; } }, h('summary', {}, 'Claude Code as an agent of its own'), on.map(([id, name, , tag]) => {
      const cmd = `claude mcp add --transport http ${tag} ${v.servers[id].address}`;
      return h('div', { class: 'address' }, h('code', { class: 'join-code' }, cmd), iconBtn('copy', `Copy the command for ${name}`, async () => { await copy(cmd); toast('Command copied'); }, { cls: 'plain' }));
    }), h('p', { class: 'fine' }, 'Then type /mcp in Claude Code to sign in.'));
  }

  function pick() {
    if (!v) return;
    const [kind, id] = sel;
    sp.mark(sel.join('/'));
    const close = away, find = { agent: () => [...v.agents, ...v.others || []].find(g => g.id === id), share: () => shares.find(s => s.id === id), files: () => connections().find(c => String(c.conn) === id), key: () => connections().find(c => !c.conn && String(c.id) === id), limits: () => admin && v.settings, history: () => true }[kind];
    const x = find?.(), key = JSON.stringify([sel, x, kind === 'agent' && live().filter(s => s.from.id === id || s.to.some(t => t.id === id))]);
    if (key === seen && (sp.has() || !kind)) return; // nothing is pulled away from someone typing
    seen = key;
    sp.detail(!kind ? null : !x ? h('div', {}, sideHead('Not here any more', close)) : kind === 'agent' ? agent(x, close) : kind === 'share' ? share(x, close) : kind === 'limits' ? limits(x, close) : kind === 'history' ? h('div', {}, sideHead('History', close), log()) : keyDetail(x, { again: read, gone: () => { away(); read(); }, close }), 'AIs');
  }
  const value = t => h('span', { class: 'value num' }, t);

  function agent(g, close) {
    const err = errorLine(), mine = !g.user, now = live().filter(s => s.from.id === g.id || s.to.some(t => t.id === g.id)), from = now.filter(s => s.from.id === g.id), conn = v.connections.find(c => c.agent === g.id);
    const patch = async body2 => { put(err); try { await api('/api/ai/agents/' + g.id, { method: 'PATCH', body: body2 }); await read(); return true; } catch (x) { fail(err, x); } };
    const name = input({ value: g.name, maxlength: 60, onchange: () => name.value.trim() && patch({ name: name.value.trim() }) }), c = btn('Copy', () => copy(g.id, c), { cls: 'copy', 'aria-label': `Copy the ID of ${g.name}` });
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
      h('div', { class: 'section' }, !mine && row('Belongs to', value(cap(g.user))), row('ID', h('span', { class: 'value' }, h('code', {}, g.id), c)),
        g.state === 'waiting' && !admin ? row('Waiting for an admin') : row(g.state === 'waiting' ? 'Allowed' : 'On', toggle(g.state === 'on', allowed, { 'aria-label': g.state === 'waiting' ? 'Allowed' : 'On' })),
        row('Last used', value(g.last_used ? cap(when(g.last_used)) + (g.last_ip ? `, from ${g.last_ip}` : '') : 'Not yet')),
        row('Shared', value(size(g.sent))), row('Got', value(size(g.got))),
        conn && row('Signed in from', [value(conn.host || conn.client), btn('Sign out', async () => {
          const a = from.length ? await endToo(`Sign ${g.name} out?`, 'Sign out', from.length) : await confirm({ title: `Sign ${g.name} out?`, text: 'It has to sign in again before it can share or get anything.', action: 'Sign out' }) ? false : null;
          if (a == null) return;
          try { await api(`/api/ai/connections/${conn.id}${a ? '?end_shares=1' : ''}`, { method: 'DELETE' }); await read(); } catch (x) { fail(err, x); }
        })])), err,
      now.length > 0 && [h('h2', {}, 'On its way'), h('div', { class: 'section' }, now.map(shareLine))],
      mine && [h('h2', {}, 'History'), log(g.id)],
      mine && h('div', { class: 'actions start' }, btn('Remove', async () => {
        if (!await confirm({ title: `Remove ${g.name}?`, text: 'It is signed out, and the files it shared are deleted.', action: 'Remove' })) return;
        try { await api('/api/ai/agents/' + g.id, { method: 'DELETE' }); away(); await read(); toast(`${g.name} is removed`); } catch (x) { fail(err, x); }
      }, { cls: 'danger' })));
  }
  // true: end them too, false: leave them, undefined: neither
  const endToo = (title, action, n) => dialog(title, close => h('div', {}, h('p', {}, `${plural(n, 'thing')} it shared can still be fetched.`), h('div', { class: 'actions' }, btn('Cancel', () => close()), btn(`${action}, leave ${n === 1 ? 'it' : 'them'}`, () => close(false)), btn(`${action} and end ${n === 1 ? 'it' : 'them'}`, () => close(true), { cls: 'bad' }))), { cls: 'narrow' });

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
    return h('div', {}, sideHead('Limits', close),
      h('div', { class: 'section' }, yes('Links for people and AIs outside', 'links'), yes('New agents wait for an admin', 'approve')),
      num('Longest time, in hours', 'max_hours', 1, { max: 24 }), num('Space for everything, in GB', 'total_mb', GB), num('One share, in GB', 'share_mb', GB), num('One agent at a time, in GB', 'agent_mb', GB), num('One agent within 24 hours, in GB', 'agent_day_mb', GB));
  }

  function group(g) {
    panel(g ? 'Group' : 'New group', close => {
      const err = errorLine(), name = input({ value: g?.name, placeholder: 'reviewers', maxlength: 30, required: true, pattern: '[a-z0-9][a-z0-9\\-]*', autocapitalize: 'none', autofocus: true });
      const picks = v.agents.map(a => h('input', { type: 'checkbox', class: 'check', value: a.id, id: 'g-' + a.id, checked: g?.agents.includes(a.id) })), ok = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, g ? 'Save' : 'Make group'));
      name.addEventListener('input', () => { name.value = name.value.toLowerCase().replaceAll(' ', '-'); });
      return h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => { put(err); try {
        await api('/api/ai/groups/' + encodeURIComponent(name.value), { method: 'PUT', body: { agents: picks.filter(c => c.checked).map(c => c.value) } });
        if (g && g.name !== name.value) await api('/api/ai/groups/' + g.name, { method: 'DELETE' });
        close(); read();
      } catch (x) { fail(err, x); } }); } }, field('Name', name), h('fieldset', {}, h('legend', {}, 'Agents'), h('div', { class: 'section' }, picks.map((c, i) => row(v.agents[i].name, c, { forId: c.id })))), err,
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
    const who = e.name || (['got', 'wrong_secret'].includes(e.kind) ? 'Someone with the link' : e.agent ? 'An agent that is gone' : 'You'), what = e.detail || 'something';
    const did = { connected: 'signed in', waiting: 'waits to be allowed', declined: `said no to ${what}`, disconnected: e.agent ? 'was signed out' : `signed ${what} out`, copied: 'was signed out: someone used a copy of its sign-in', renamed: `is now called ${what}`, allowed: 'was allowed', turned_off: 'was turned off', removed: 'was removed',
      shared: `shared ${what}`, ready: `finished sending ${what}`, got: `got ${what}`, wrong_secret: `tried ${plural(e.bytes || 1, 'wrong secret')} for ${what}`, asked: `asked for more time for ${what}`, extended: `gave ${what} more time`, refused: `gave ${what} no more time`, ended: `${what} ended` }[e.kind] || e.kind.replaceAll('_', ' ');
    return e.kind === 'ended' ? cap(did) : short && e.agent ? cap(did) : `${who} ${did}`;
  }

  const off = onAsks(() => v && draw());
  addEventListener('ais-changed', read);
  return { title: () => 'AIs', show(r) { sel = r.parts; if (v) pick(); else { if (sel.length) sp.room(); read(); } }, update: read, leave() { dead = true; off(); removeEventListener('ais-changed', read); sp.leave(); } };
}
