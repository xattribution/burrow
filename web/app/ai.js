// AI access: one key per AI, for chosen folders on any of the devices. The device a key
// is made on answers the AI and asks the others. Other devices are only ever read;
// changing files is for this device alone, and only when the person turns it on.
import { APP, h, put, icon, iconBtn, btn, busy, api, post, confirm, dialog, field, segmented, toggle, errorLine, fail, copy, when, empty, plural, toast, base, cap, row, section } from './util.js';
import { S, here, devices, device, reachable, linkWords, nameOf, go, href } from './state.js';
import { skeleton } from './list.js';
import { load } from './cache.js';
import { split } from './split.js';
import { panel, sideHead } from './side.js';
import { chooseFolder } from './choose.js';
import { A, askRow, onAsks } from './asks.js';
import { addFolder } from './folders.js';

const ENDS = [[24, '1 day'], [168, '7 days'], [720, '30 days'], [0, 'Never']];
const DID = { search_files: 'Searched', list_directory: 'Listed a folder', file_info: 'Looked at a file\u2019s details', read_text_file: 'Read a file', recent_changes: 'Looked at recent changes', create_share_link: 'Made a link', create_shared_folder: 'Made a shared folder', add_to_shared_folder: 'Added to a shared folder', remove_from_shared_folder: 'Took something out of a shared folder', list_share_links: 'Listed links', revoke_share_link: 'Turned off a link', create_folder: 'Made a folder', write_text_file: 'Wrote a file', move_item: 'Moved an item', delete_item: 'Deleted an item', index_status: 'Checked the index', create_file_drop: 'Made an upload link', list_devices: 'Looked at which devices it can read' };
let tools = null;
const group = name => tools?.find(t => t.name === name)?.group;
const does = sc => { const on = Object.entries(sc.tools || {}).filter(([, m]) => m === 'on' || m === 'ask').map(([n]) => group(n)); return { edit: on.includes('edit'), share: on.includes('share'), read: on.length > 0 }; };
export const over = k => k.expires > 0 && k.expires * 1000 < Date.now();
export const canText = k => { const d = does(k.scope), n = Object.keys(k.scope.devices || {}).length + (k.scope.none_here ? 0 : 1); return (d.edit ? 'Can read and change files' : d.read ? 'Can only read' : 'Can\u2019t do anything') + (n > 1 ? ` on ${plural(n, 'device')}` : ''); };
const hasFiles = d => !['android', 'ios', 'web'].includes(d.kind);
const truth = 'What an AI reads is sent to the company that runs it. Turning a key off stops it from reading more. It can\u2019t take back what was read.';

export const readTools = async () => { tools ||= await api('/api/tokens/tools'); };

export function aiScreen(main) {
  const head = h('header', { class: 'top' }, h('h1', {}, 'AI access'), btn('Make a key', () => makeKey(read), { ic: 'plus', cls: 'primary' })), body = h('div', { class: 'content' });
  main.append(head, body);
  const sp = split(body, { view: 'ai' });
  let keys = null, sel, dead = false;
  const off = onAsks(() => keys && draw());

  async function read() {
    const t = setTimeout(() => !keys && sp.list(skeleton()), 250);
    try {
      [keys] = await Promise.all([api('/api/tokens'), readTools()]);
      if (!dead) draw();
    } catch (x) { if (!dead && !keys) sp.detail(null), sp.list(empty('The keys couldn\u2019t be read', x.message, btn('Try again', read, { cls: 'primary' }))); } finally { clearTimeout(t); }
  }
  function draw() {
    const item = k => h('a', { class: 'row', href: href('ai', [k.id]), 'data-id': String(k.id) }, icon('key', 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, k.name), h('span', { class: 'note' }, over(k) ? `Ended ${when(k.expires)}` : `${canText(k)}. ${k.last_used ? `Last used ${when(k.last_used)}` : 'Not used yet'}`)), icon('chevron', 'go'));
    const live = keys.filter(k => !over(k)), old = keys.filter(over);
    sp.list(A.list.length > 0 && section('Waiting for you', A.list.map(askRow)), live.length ? section(null, live.map(item)) : empty('No AI can read your files', 'A key lets one AI read the folders you pick.'),
      old.length > 0 && section('Ended', old.map(item)));
    pick();
  }
  function pick() {
    if (!keys) return;
    const k = keys.find(x => String(x.id) === sel) || (!sel && sp.wide() ? keys[0] : null);
    sp.mark(k && String(k.id));
    sp.detail(k ? keyDetail(k, { again: read, gone: () => { keys = keys.filter(x => x !== k); if (sel) go(href('ai'), true); else draw(); } }) : sel ? empty('This key isn\u2019t here any more') : null, 'AI access');
  }
  return { show(r) { sel = r.parts[0]; if (keys) pick(); else { sp.room(); read(); } }, leave() { dead = true; off(); sp.leave(); } };
}

// keyDetail: what one key, or one AI that signed in, may do and did
export function keyDetail(k, { again, gone, close }) {
  const d = does(k.scope), folders = k.scope.folders || [];
  const place = (name, list, can) => h('div', { class: 'row' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, name), h('span', { class: 'note' }, can)), h('span', { class: 'value' }, list));
  const can = d.edit ? `Read, change and delete${d.share ? ', make links' : ''}` : d.read ? (d.share ? 'Read, make links' : 'Read only') : 'No access';
  const act = h('div', { class: 'section' }, h('div', { class: 'row' }, h('span', { class: 'note' }, 'Loading')));
  api(`/api/tokens/${k.id}/activity?limit=100`).then(list => {
    put(act, list.length ? list.map(e => h('div', { class: 'row' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, DID[e.tool] || cap(String(e.tool).replaceAll('_', ' ')), e.ok === false && h('span', { class: 'bad' }, '\u00a0(refused)')), (e.device || e.path) && h('span', { class: 'note path' }, [e.device === 'all' ? 'On every device' : e.device && `On ${e.device}`, e.path].filter(Boolean).join(': '))), h('span', { class: 'note num' }, when(e.ts))))
      : h('div', { class: 'row' }, h('span', { class: 'note' }, 'It hasn\u2019t done anything yet.')));
  }, x => put(act, h('div', { class: 'row' }, h('span', { class: 'note' }, x.message))));
  return h('div', {}, close ? sideHead(k.name, close) : h('h2', { class: 'd-title', tabindex: -1 }, k.name),
    h('div', { class: 'section' }, k.conn ? row('Signed in from', h('span', { class: 'value' }, k.from)) : row('Ends', h('span', { class: 'value num' }, k.expires ? cap(when(k.expires)) : 'Never')),
      k.last_used > 0 && row('Last used', h('span', { class: 'value num' }, cap(when(k.last_used)) + (k.last_ip ? `, from ${k.last_ip}` : '')))),
    h('h2', {}, 'Folders it can read'),
    h('div', { class: 'section' }, !k.scope.none_here && place(here().name, folders.length ? folders.join(', ') : 'Every folder', can),
      Object.entries(k.scope.devices || {}).map(([id, list]) => place(cap(nameOf(id)), list.join(', '), !device(id) ? 'Not on your account any more, so not read' : reachable(device(id)) ? 'Read only' : `Read only. ${linkWords(device(id))}`))),
    h('div', { class: 'actions start' }, !over(k) && btn('Change', () => changeKey(k, again), { ic: 'edit' }), btn(over(k) ? 'Remove' : k.conn ? 'Disconnect' : 'Turn off', () => offKey(k, gone), { ic: 'stop', cls: 'danger' })),
    h('h2', {}, 'Activity'), act);
}
// changeKey: the name, the folders on any device, and each tool by itself
export function changeKey(k, done) {
  return panel(k.conn ? `Change ${k.name}` : 'Change key', close => {
    const err = errorLine(), sc = structuredClone(k.scope), me = here(), name = h('input', { type: 'text', autocomplete: 'off', maxlength: 80, required: true, value: k.name });
    let every = !sc.none_here && !sc.folders.length;
    const places = [...sc.folders.map(path => ({ dev: me.id, path })), ...Object.entries(sc.devices || {}).flatMap(([dev, l]) => l.map(path => ({ dev, path })))];
    const list = h('div', { class: 'section' }), kit = h('div', { class: 'section' });
    const line = (label, note, off) => h('div', { class: 'row' }, icon('folder', 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, label), note && h('span', { class: 'note' }, note)), iconBtn('x', `Take ${label} off`, off, { cls: 'plain' }));
    const add = (label, run) => h('button', { type: 'button', class: 'row add', onclick: run }, icon('plus', 'lead'), h('span', { class: 'row-text' }, label));
    const draw = () => { const had = list.contains(document.activeElement); put(list, every && line(`Every folder on ${me.name}`, '', () => { every = false; draw(); }),
      places.filter(x => !every || x.dev !== me.id).map(x => line(base(x.path), [cap(nameOf(x.dev)), ...x.path.split('/').slice(0, -1)].join(' / ') + (x.dev === me.id ? '' : ', read only'), () => { places.splice(places.indexOf(x), 1); draw(); })),
      add('Add folder', async () => { const x = await chooseFolder({ title: 'Add folder', action: 'Add' }); if (x && !places.some(y => y.dev === x.dev && y.path === x.path)) { if (x.dev === me.id) every = false; places.push(x); draw(); } }),
      !every && !k.conn && add(`Add every folder on ${me.name}`, () => { every = true; draw(); })); if (had) list.querySelector('.add').focus(); };
    const mode = t => sc.tools[t.name] || 'off', words = t => cap(t.name.replaceAll('_', ' '));
    const some = g => tools.some(t => t.group === g && mode(t) !== 'off');
    const whole = (label, g) => tools.some(t => t.group === g) && row(label, toggle(some(g), on => { for (const t of tools) if (t.group === g) sc.tools[t.name] = !on ? 'off' : g === 'read' ? 'on' : 'ask'; each(); }, { 'aria-label': label }));
    const each = () => { const at = document.activeElement?.getAttribute('aria-label'); put(kit, whole('Read files', 'read'), whole('Make links', 'share'), whole('Change files', 'edit'),
      h('details', { class: 'more', open: shown, ontoggle: e => { shown = e.target.open; } }, h('summary', {}, 'Choose each tool'), h('div', { class: 'section' }, tools.map(t => h('div', { class: 'row wrap' }, h('span', { class: 'row-text' }, words(t)), segmented(words(t), [['off', 'Off'], ['ask', 'Ask'], ['on', 'On']], mode(t), v => { sc.tools[t.name] = v; for (const [l, g] of [['Read files', 'read'], ['Make links', 'share'], ['Change files', 'edit']]) { const s = kit.querySelector(`[aria-label="${l}"]`); if (s) s.checked = some(g); } })))))); if (at) kit.querySelector(`[aria-label="${at}"]`)?.focus(); };
    let shown = false;
    draw(); each();
    const ok = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, 'Save'));
    return h('form', { onsubmit: e => { e.preventDefault(); busy(ok, async () => {
      put(err);
      const far = {};
      sc.folders = every ? [] : places.filter(x => x.dev === me.id).map(x => x.path);
      for (const x of places) if (x.dev !== me.id) (far[x.dev] ||= []).push(x.path);
      if (Object.keys(far).length) sc.devices = far; else delete sc.devices;
      sc.none_here = !every && !sc.folders.length;
      if (sc.none_here && !sc.devices) { fail(err, new Error('Pick at least one folder.')); return; }
      if (!sc.none_here) delete sc.none_here;
      try { await api('/api/tokens/' + k.id, { method: 'PATCH', body: { name: name.value.trim(), scope: sc } }); close(); toast('Saved'); done(); } catch (x) { fail(err, x); }
    }); } }, field('Name', name), h('div', { class: 'field' }, h('span', {}, 'Folders'), list), h('div', { class: 'field' }, h('span', {}, 'What it can do'), kit),
    !k.conn && h('div', { class: 'section' }, row('Scripts can use it too', toggle(sc.api, v => { sc.api = v; }, { 'aria-label': 'Scripts can use it too' }))), err, h('div', { class: 'actions foot' }, ok));
  });
}
// a turned-off key can't be brought back, since only the AI still has it
export async function offKey(k, done) {
  if (k.conn) {
    if (!await confirm({ title: `Disconnect ${k.name}?`, text: 'It is signed out, and what it handed to other agents from your files ends.', action: 'Disconnect' })) return;
    try { await api('/api/ai/connections/' + k.conn, { method: 'DELETE' }); toast(`${k.name} is disconnected`); done(); } catch (x) { toast(x.message); }
    return;
  }
  if (!over(k) && !await dialog(`Turn off ${k.name}?`, close => h('div', {}, h('p', {}, 'It stops working at once and can\u2019t be turned back on. You can make a new key later.'), h('div', { class: 'actions' }, btn('Cancel', () => close()), btn('Turn off', () => close(true), { cls: 'bad' }))), { cls: 'narrow' })) return;
  try { await api('/api/tokens/' + k.id, { method: 'DELETE' }); toast(`${k.name} is off`); done(); } catch (x) { toast(x.message); }
}

export async function makeKey(done) {
  let v = null;
  await panel('Make a key', close => {
    const err = errorLine(), box = h('div', {}), me = here().name;
    const name = h('input', { type: 'text', autocomplete: 'off', placeholder: 'Claude on my laptop', required: true, maxlength: 80, autofocus: true });
    let edit = false, share = false, end = 720, ids = 0;
    const groups = []; // [{ dev: '' for this one, checks }]
    const go1 = h('button', { type: 'submit', class: 'btn primary big' }, h('span', {}, 'Make key'));
    const picks = (dev, names) => {
      const checks = names.map(n => h('input', { type: 'checkbox', class: 'check', value: n, id: `f-${ids++}`, onchange: fit }));
      groups.push({ dev, checks });
      return checks.map(c => row(c.value, c, { ic: 'folder', forId: c.id }));
    };
    const chosen = dev => (groups.find(g => g.dev === dev)?.checks || []).filter(c => c.checked).map(c => c.value);
    const said = (text, control) => h('div', { class: 'row' }, h('span', { class: 'row-text' }, h('span', { class: 'note' }, text)), control);
    const part = (title, ...rows) => h('fieldset', {}, h('legend', {}, title), h('div', { class: 'opts' }, rows));

    // This device's folders come with what may be done to them: that never applies elsewhere.
    const only = `Only on ${me}. Other devices are always read-only.`;
    const change = toggle(false, x => { edit = x; }, { 'aria-label': `It may change files on ${me}` }), links = toggle(false, x => { share = x; }, { 'aria-label': `It may make links on ${me}` });
    function fit() { put(err); const none = !chosen('').length; for (const t of [change, links]) { t.disabled = none; if (none) t.checked = false; } if (none) edit = share = false; }
    const mine = (S.state.folders || []).filter(f => f.ok).map(f => f.name);
    const local = part(`Folders on ${me} it may read`, mine.length ? picks('', mine) : said('No folders are shared here yet', btn('Choose a folder', async () => { close(); await addFolder(); })));
    const others = devices().filter(d => !d.this && hasFiles(d)).map(d => {
      const rows = h('div', { class: 'opts' }), el = h('fieldset', {}, h('legend', {}, `Folders on ${d.name}`), rows);
      const read = async () => {
        if (!reachable(d)) { put(rows, said(`${linkWords(d)}. Its folders can be picked when it can be reached.`)); return; }
        put(rows, said('Reading its folders'));
        try {
          const names = (await load(d.id, '')).entries.filter(e => e.dir).map(e => e.name);
          put(rows, names.length ? picks(d.id, names) : said('No folders are shared on it'));
        } catch (x) { put(rows, said(x.away ? `${d.name} didn\u2019t answer, so its folders can\u2019t be picked right now.` : x.message, btn('Try again', read))); }
      };
      read();
      return el;
    });
    fit();
    put(box, h('form', { onsubmit: e => {
      e.preventDefault();
      const folders = chosen(''), far = {};
      for (const g of groups) if (g.dev && chosen(g.dev).length) far[g.dev] = chosen(g.dev);
      const elsewhere = Object.keys(far).length > 0;
      if (!folders.length && !elsewhere) { fail(err, 'Pick at least one folder.'); groups.find(g => g.checks.length)?.checks[0].focus(); return; }
      busy(go1, async () => {
        try {
          tools ||= await api('/api/tokens/tools');
          const on = {};
          for (const t of tools) if (t.group === 'read' || (edit && t.group === 'edit') || (share && t.group === 'share')) on[t.name] = t.group === 'read' ? 'on' : 'ask';
          const scope = { tools: on, folders, api: false };
          if (elsewhere) scope.devices = far;
          if (!folders.length) scope.none_here = true; // an empty list alone would mean every folder here
          v = await post('/api/tokens', { name: name.value.trim(), scope, expires_hours: end });
          put(box, result(v, elsewhere, close));
          box.querySelector('.copy').focus();
        } catch (x) { fail(err, x); }
      });
    } },
    h('label', { class: 'field' }, h('span', {}, 'Which AI is it for'), name), local,
    mine.length > 0 && h('div', { class: 'opts' },
      row(['Change files', null], change, { note: only }),
      row(['Make links', null], links, { note: only })),
    others,
    h('div', { class: 'opts' }, h('div', { class: 'row wrap' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, 'Key ends after')), segmented('Key ends after', ENDS, end, x => { end = x; }))),
    h('p', { class: 'fine' }, truth), err, h('div', { class: 'actions foot' }, go1)));
    return box;
  });
  if (v) done();
}
const local = u => { try { return ['127.0.0.1', 'localhost', '[::1]'].includes(new URL(u).hostname); } catch { return false; } };
function result(v, elsewhere, close) {
  const c = btn('Copy key', () => copy(v.token, c), { ic: 'copy', cls: 'primary copy' }), c2 = btn('Copy address', () => copy(v.mcp_url, c2), { ic: 'copy' }),
    c3 = btn('Copy configuration', () => copy(JSON.stringify({ mcpServers: { [APP.toLowerCase()]: { type: 'http', url: v.mcp_url, headers: { Authorization: 'Bearer ' + v.token } } } }, null, 2), c3), { ic: 'code' });
  return h('div', { class: 'made' }, h('p', {}, h('b', {}, 'Copy the key now. It isn\u2019t shown again.')),
    h('div', { class: 'field' }, h('span', {}, 'Key'), h('code', { class: 'join-code' }, v.token), h('div', { class: 'actions start' }, c)),
    h('div', { class: 'field' }, h('span', {}, 'Server address (MCP)'), h('code', { class: 'join-code' }, v.mcp_url), h('div', { class: 'actions start' }, c2, c3)),
    local(v.mcp_url) && h('p', { class: 'fine' }, 'This address works for AI apps that run on this device.'),
    elsewhere && h('p', { class: 'fine' }, `Keep ${here().name} on. The AI reaches your other devices through it.`),
    h('div', { class: 'actions' }, btn('Done', () => close())));
}
