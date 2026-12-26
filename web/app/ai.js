// AI access: one key per AI, for chosen folders on any of the devices. The device a key is
// made on answers the AI and asks the others, which have the last word about changes. What
// an AI may do is shown and changed in one place (access.js); agents.js has the page of a
// server, where AIs also sign in by themselves and have the drop-off.
import { APP, h, put, icon, btn, busy, api, post, confirm, dialog, segmented, toggle, errorLine, fail, copy, when, ago, empty, plural, toast, cap, row, section, input, field } from './util.js';
import { S, here, go, href } from './state.js';
import { skeleton } from './list.js';
import { split } from './split.js';
import { panel, sideHead } from './side.js';
import { A, askRow, onAsks } from './asks.js';
import { access, canWords, readTools, askAgain } from './access.js';

const ENDS = [[24, '1 day'], [168, '7 days'], [720, '30 days'], [0, 'Never']];
const DID = { search_files: 'Searched', list_directory: 'Listed a folder', file_info: 'Looked at a file\u2019s details', read_text_file: 'Read a file', recent_changes: 'Looked at recent changes', create_share_link: 'Made a link', create_shared_folder: 'Made a shared folder', add_to_shared_folder: 'Added to a shared folder', remove_from_shared_folder: 'Took something out of a shared folder', list_share_links: 'Listed links', revoke_share_link: 'Turned off a link', create_folder: 'Made a folder', write_text_file: 'Wrote a file', move_item: 'Moved an item', delete_item: 'Deleted an item', index_status: 'Checked the index', create_file_drop: 'Made an upload link', list_devices: 'Looked at which devices it can read', share_with_agents: 'Put a copy in the drop-off' };
export const over = k => k.expires > 0 && k.expires * 1000 < Date.now();
export const used = t => (t ? `Last here ${when(t)}` : 'Not here yet');
const truth = 'What an AI reads is sent to the company that runs it.';

// changesRow is this device's own word on AIs that are connected to another one
export function changesRow() {
  const err = errorLine(), t = toggle(false, async (x, el) => { put(err); try { await api('/api/app/ai-change', { method: 'PUT', body: { allowed: x } }); } catch (e) { el.checked = !x; fail(err, e); } }, { 'aria-label': 'AIs added on your other devices may change files here', disabled: true });
  api('/api/app/ai-change').then(v => { t.checked = v.allowed; t.disabled = false; }, () => {});
  return [row('AIs added on your other devices may change files here', t), err];
}

export function aiScreen(main) {
  const head = h('header', { class: 'top' }, h('h1', {}, 'AI access'), btn('Make a key', () => makeKey(read), { cls: 'primary' })), body = h('div', { class: 'content' });
  main.append(head, body);
  const sp = split(body, { view: 'ai' });
  let keys = null, sel, dead = false, changes = null, open = null, seen = '';
  const off = onAsks(() => keys && draw());

  async function read() {
    const t = setTimeout(() => !keys && sp.list(skeleton()), 250);
    try {
      [keys] = await Promise.all([api('/api/tokens'), readTools()]);
      if (!dead) draw();
    } catch (x) { if (!dead && !keys) sp.detail(null), sp.list(empty('The keys couldn\u2019t be read', x.message, btn('Try again', read, { cls: 'primary' }))); } finally { clearTimeout(t); }
  }
  function draw() {
    const item = k => h('a', { class: 'row', href: href('ai', [k.id]), 'data-id': String(k.id) }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, k.name), h('span', { class: 'note' }, over(k) ? `Ended ${when(k.expires)}` : canWords(k.scope))), !over(k) && h('span', { class: 'visits' }, k.last_used ? ago(k.last_used) : 'Not here yet'), icon('chevron', 'go'));
    const live = keys.filter(k => !over(k)), old = keys.filter(over);
    sp.list(A.list.length > 0 && section('Waiting for you', A.list.map(askRow)), live.length ? section(null, live.map(item)) : empty('No AI can read your files', 'A key lets one AI read the folders you pick.'),
      old.length > 0 && section('Ended', old.map(item)), section('', changes ||= h('div', {}, changesRow())));
    pick();
  }
  function pick() {
    if (!keys) return;
    const k = keys.find(x => String(x.id) === sel) || (!sel && sp.wide() ? keys[0] : null);
    sp.mark(k && String(k.id));
    const now = JSON.stringify([sel, k?.id, k?.name, k?.scope]);
    if (now === seen && (sp.has() || !k) || open?.dirty() && String(open.of) === sel) return; // nothing is pulled away from someone who is choosing
    seen = now;
    open = k && keyDetail(k, { again: read, gone: () => { keys = keys.filter(x => x !== k); if (sel) go(href('ai'), true); else draw(); } });
    if (open) open.of = k.id;
    sp.detail(open || (sel ? empty('This key isn\u2019t here any more') : null), 'AI access');
  }
  return { show(r) { sel = r.parts[0]; if (keys) pick(); else { sp.room(); read(); } }, leave() { dead = true; off(); sp.leave(); } };
}

// keyDetail: one key, or one AI that signed in: what it may do, changed in place, and what it did.
// facts, more and history are what a server adds. saved(scope) comes after a change.
export function keyDetail(k, { again, gone, close, drop, files, facts, more, history, before, saved }) {
  const err = errorLine(), name = input({ value: k.name, maxlength: 80, required: true, oninput: () => touch() });
  const act = h('div', { class: 'section' }, h('p', { class: 'none' }, 'Loading'));
  let dirty = false, extra = {}, hub = !!k.scope.hub, script = !!k.scope.api;
  const touch = () => { dirty = true; foot.hidden = false; what.paint(); if (each.open) drawKit(); };
  askAgain();
  const what = access({ scope: k.scope, drop, files, all: !k.conn, name: () => name.value.trim(), onchange: touch });
  const ok = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, 'Save')), foot = h('div', { class: 'actions foot', hidden: true }, err, ok);
  const mode = t => extra[t.name] || what.scope().tools[t.name] || 'off', words = t => cap(t.name.replaceAll('_', ' '));
  // the tools of what it may do, each by itself
  const offers = t => t.name !== 'share_with_agents' && (t.group === 'edit' ? what.changes() : t.group === 'read' ? what.has.files() : what.links());
  const kit = h('div', { class: 'section' }), each = h('details', { class: 'more', ontoggle: () => each.open && drawKit() }, h('summary', {}, 'Choose each tool'), kit);
  let kitFor = '';
  async function drawKit() {
    const l = (await readTools()).filter(offers), key = l.map(t => t.name + mode(t)).join();
    if (key === kitFor) return;
    kitFor = key;
    put(kit, l.length ? l.map(t => h('div', { class: 'row wrap' }, h('span', { class: 'row-text' }, words(t)), segmented(words(t), [['off', 'Off'], ['ask', 'Ask'], ['on', 'On']], mode(t), v => { extra[t.name] = v; kitFor = l.map(x => x.name + mode(x)).join(); touch(); }))) : h('p', { class: 'none' }, 'Files is off'));
  }
  api(`/api/tokens/${k.id}/activity?limit=100`).then(list => {
    put(act, list.length ? list.map(e => h('div', { class: 'row' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, (e.who ? `${e.who}: ` : '') + (DID[e.tool] || cap(String(e.tool).replaceAll('_', ' '))), e.ok === false && h('span', { class: 'bad' }, '\u00a0(refused)')), (e.device || e.path) && h('span', { class: 'note path' }, [e.device === 'all' ? 'On every device' : e.device && `On ${e.device}`, e.path].filter(Boolean).join(': '))), h('span', { class: 'note num' }, when(e.ts))))
      : h('p', { class: 'none' }, 'Nothing yet'));
  }, x => put(act, h('p', { class: 'none' }, x.message)));
  const el = h('div', {}, close ? sideHead(k.name, close) : h('h2', { class: 'd-title', tabindex: -1 }, k.name),
    what.line,
    !over(k) && h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => {
      put(err);
      const wrong = what.problem();
      if (wrong) { fail(err, wrong); what.focus(); return; }
      const scope = what.scope({ api: script, ...(hub && { hub }), tools: extra }), stop = await before?.(scope);
      if (stop === null) return;
      dirty = false; foot.hidden = true; // what is chosen from here on is a change of its own
      try { await api('/api/tokens/' + k.id, { method: 'PATCH', body: { name: name.value.trim(), scope } }); await saved?.(stop); toast('Saved'); again(); } catch (x) { dirty = true; foot.hidden = false; fail(err, x); }
    }); } }, field('Name', name), what.el, each,
    !k.conn && h('div', { class: 'section' }, drop && row('Several AIs use this key', toggle(hub, v => { hub = v; touch(); }, { 'aria-label': 'Several AIs use this key' })), row('Scripts can use it too', toggle(script, v => { script = v; touch(); }, { 'aria-label': 'Scripts can use it too' }))),
    foot),
    h('div', { class: 'section facts' }, k.conn ? row('Signed in from', h('span', { class: 'value' }, k.from)) : row('Key ends', h('span', { class: 'value num' }, k.expires ? cap(when(k.expires)) : 'Never')),
      row('Last here', h('span', { class: 'value num' }, k.last_used ? cap(when(k.last_used)) + (k.last_ip ? `, from ${k.last_ip}` : '') : 'Not yet')), facts),
    more, h('h2', {}, drop ? 'What it did with files' : 'Activity'), act, history,
    h('div', { class: 'actions start' }, btn('Remove', () => offKey(k, gone), { cls: 'danger' })));
  el.dirty = () => dirty && el.isConnected;
  return el;
}
// a removed key can't be brought back, since only the AI still has it
export async function offKey(k, done) {
  if (!await confirm({ title: `Remove ${k.name}?`, text: k.conn ? 'It is signed out at once, and what it left in the drop-off is deleted.' : `Its key stops working at once${k.agent ? ', and what it left in the drop-off is deleted' : ''}. This can\u2019t be undone.`, action: 'Remove' })) return;
  try {
    if (k.conn && k.agent) await api('/api/ai/agents/' + k.agent, { method: 'DELETE' });
    else if (k.conn) await api('/api/ai/connections/' + k.conn, { method: 'DELETE' });
    else await api('/api/tokens/' + k.id, { method: 'DELETE' });
    toast(`${k.name} is removed`); done();
  } catch (x) { toast(x.message); }
}

// makeKey: a name, what it may do and when it ends. hub: for a program that several AIs use.
export async function makeKey(done, { drop, hub, title = 'Make a key' } = {}) {
  let v = null;
  try { await readTools(); } catch (x) { toast(x.message); return; }
  askAgain();
  await panel(title, close => {
    const err = errorLine(), box = h('div', {});
    let end = hub ? 0 : 720;
    const name = input({ placeholder: hub ? 'The program\u2019s name' : 'Claude on my laptop', required: true, maxlength: 80, autofocus: true, oninput: () => what.paint() });
    const what = access({ drop, all: true, name: () => name.value.trim(), onchange: () => put(err) });
    const ok = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, 'Make key'));
    put(box, h('form', { onsubmit: e => {
      e.preventDefault();
      const wrong = what.problem();
      if (wrong) { fail(err, wrong); what.focus(); return; }
      busy(ok, async () => {
        try {
          const scope = what.scope(hub ? { hub: true } : {});
          v = await post('/api/tokens', { name: name.value.trim(), scope, expires_hours: end });
          put(box, result(v, !!scope.devices, close, hub));
          box.querySelector('.copy').focus();
        } catch (x) { fail(err, x); }
      });
    } }, field('Name', name), what.el,
    h('div', { class: 'opts' }, h('div', { class: 'row wrap' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, 'Key ends after')), segmented('Key ends after', ENDS, end, x => { end = x; }))),
    h('p', { class: 'fine' }, truth), h('div', { class: 'actions foot' }, what.line, err, ok)));
    return box;
  });
  if (v) done();
  return !!v;
}
const local = u => { try { return ['127.0.0.1', 'localhost', '[::1]'].includes(new URL(u).hostname); } catch { return false; } };
// closedRow: the address takes no keys yet, which an admin changes for the whole server
function closedRow(v) {
  const err = errorLine(), line = row('Keys don\u2019t work at this address yet', !S.state.host?.admin ? null : btn('Turn on', e => busy(e.currentTarget, async () => { put(err); try { await api('/api/settings', { method: 'PUT', body: { public_mcp: true } }); v.closed = false; box.remove(); toast('Keys work there now'); } catch (x) { fail(err, x); } })),
    { note: S.state.host?.admin ? 'After that all keys of this server work from the internet too' : 'An admin turns on AI keys under Settings, Addresses' }), box = h('div', { class: 'section' }, line, err);
  return box;
}
function result(v, elsewhere, close, hub) {
  const c = btn('Copy key', () => copy(v.token, c), { ic: 'copy', cls: 'primary copy' }), c2 = btn('Copy address', () => copy(v.mcp_url, c2), { ic: 'copy' }),
    c3 = btn('Copy configuration', () => copy(JSON.stringify({ mcpServers: { [APP.toLowerCase()]: { type: 'http', url: v.mcp_url, headers: { Authorization: 'Bearer ' + v.token } } } }, null, 2), c3), { ic: 'code' });
  return h('div', { class: 'made' }, h('p', {}, h('b', {}, 'Copy the key now. It isn\u2019t shown again.')),
    h('div', { class: 'field' }, h('span', {}, 'Key'), h('code', { class: 'join-code' }, v.token), h('div', { class: 'actions start' }, c)),
    h('div', { class: 'field' }, h('span', {}, 'Server address (MCP)'), h('code', { class: 'join-code' }, v.mcp_url), h('div', { class: 'actions start' }, c2, c3)),
    v.closed && closedRow(v),
    local(v.mcp_url) && h('p', { class: 'fine' }, 'This address works for AI apps that run on this device.'),
    hub && h('div', { class: 'field' }, h('span', {}, 'Header with the name of the AI that calls'), h('code', { class: 'join-code' }, `${APP}-Agent`)),
    elsewhere && h('p', { class: 'fine' }, `Keep ${here().name} on. The AI reaches your other devices through it.`),
    h('div', { class: 'actions' }, btn('Done', () => close())));
}
