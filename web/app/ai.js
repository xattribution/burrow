// AI access: one key per AI, for chosen folders on this device, reading only unless the
// person says otherwise.
import { h, put, icon, btn, busy, api, post, dialog, segmented, toggle, errorLine, fail, copy, when, empty, loading, toast, info, cap, row, section } from './util.js';
import { S, here, go, href } from './state.js';
import { split } from './split.js';
import { addFolder } from './folders.js';

const ENDS = [[24, '1 day'], [168, '7 days'], [720, '30 days'], [0, 'Never']];
const DID = { search_files: 'Searched', list_directory: 'Listed a folder', file_info: 'Looked at a file\u2019s details', read_text_file: 'Read a file', recent_changes: 'Looked at recent changes', create_share_link: 'Made a link', create_shared_folder: 'Made a shared folder', add_to_shared_folder: 'Added to a shared folder', remove_from_shared_folder: 'Took something out of a shared folder', list_share_links: 'Listed links', revoke_share_link: 'Turned off a link', create_folder: 'Made a folder', write_text_file: 'Wrote a file', move_item: 'Moved an item', delete_item: 'Deleted an item', index_status: 'Checked the index', create_file_drop: 'Made an upload link' };
let tools = null;
const group = name => tools?.find(t => t.name === name)?.group;
const does = sc => { const on = Object.entries(sc.tools || {}).filter(([, m]) => m === 'on' || m === 'ask').map(([n]) => group(n)); return { edit: on.includes('edit'), share: on.includes('share'), read: on.length > 0 }; };
const over = k => k.expires > 0 && k.expires * 1000 < Date.now();
const canText = k => { const d = does(k.scope); return d.edit ? 'Can read and change files' : d.read ? 'Can only read' : 'Can\u2019t do anything'; };
const truth = 'What an AI reads is sent to the company that runs it. Turning a key off stops it from reading more. It can\u2019t take back what was read.';

export function aiScreen(main) {
  const head = h('header', { class: 'top' }, h('h1', {}, 'AI access'), btn('Make a key', () => make(), { ic: 'plus', cls: 'primary' })), body = h('div', { class: 'content' });
  main.append(head, body);
  const sp = split(body, { view: 'ai' });
  let keys = null, sel, dead = false;

  async function read() {
    const t = setTimeout(() => !keys && sp.list(loading()), 250);
    try {
      [keys, tools] = await Promise.all([api('/api/tokens'), tools || api('/api/tokens/tools')]);
      if (!dead) draw();
    } catch (x) { if (!dead && !keys) sp.list(empty('The keys couldn\u2019t be read', x.message, btn('Try again', read, { cls: 'primary' }))); } finally { clearTimeout(t); }
  }
  function draw() {
    const item = k => h('a', { class: 'row', href: href('ai', [k.id]), 'data-id': String(k.id) }, icon('key', 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, k.name), h('span', { class: 'note' }, over(k) ? `Ended ${when(k.expires)}` : `${canText(k)}. ${k.last_used ? `Last used ${when(k.last_used)}` : 'Not used yet'}`)), icon('chevron', 'go'));
    const live = keys.filter(k => !over(k)), old = keys.filter(over);
    sp.list(live.length ? section(null, live.map(item)) : empty('No AI can read your files', 'A key lets one AI read the folders you pick on this device.', btn('Make a key', () => make(), { cls: 'primary' })),
      old.length > 0 && section('Ended', old.map(item)), h('p', { class: 'fine' }, truth));
    pick();
  }
  function pick() {
    if (!keys) return;
    const k = keys.find(x => String(x.id) === sel) || (!sel && sp.wide() ? keys[0] : null);
    sp.mark(k && String(k.id));
    sp.detail(k ? detail(k) : sel ? empty('This key isn\u2019t here any more') : null, 'AI access');
  }
  function detail(k) {
    const d = does(k.scope), folders = k.scope.folders || [];
    const act = h('div', { class: 'section' }, h('div', { class: 'row' }, h('span', { class: 'note' }, 'Loading')));
    api(`/api/tokens/${k.id}/activity?limit=100`).then(list => {
      put(act, list.length ? list.map(e => h('div', { class: 'row' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, DID[e.tool] || cap(String(e.tool).replaceAll('_', ' ')), e.ok === false && h('span', { class: 'bad' }, '\u00a0(refused)')), e.path && h('span', { class: 'note path', title: e.path }, e.path)), h('span', { class: 'note num' }, when(e.ts))))
        : h('div', { class: 'row' }, h('span', { class: 'note' }, 'It hasn\u2019t done anything yet.')));
    }, x => put(act, h('div', { class: 'row' }, h('span', { class: 'note' }, x.status === 404 ? (k.last_used ? `Last used ${when(k.last_used)}${k.last_ip ? ` from ${k.last_ip}` : ''}. This version doesn\u2019t keep a list of what was read.` : 'Not used yet.') : x.message))));
    return h('div', {}, h('h2', { class: 'd-title', tabindex: -1 }, k.name),
      h('div', { class: 'section' }, row('Folders', h('span', { class: 'value' }, folders.length ? folders.join(', ') : 'Every folder on this device')),
        row('Files', h('span', { class: 'value' }, d.edit ? 'Read, change and delete' : d.read ? 'Read only' : 'No access')), d.share && row('Links', h('span', { class: 'value' }, 'Can make links')),
        row('Ends', h('span', { class: 'value num' }, k.expires ? cap(when(k.expires)) : 'Never'))),
      h('h2', {}, 'Activity'), act,
      h('div', { class: 'actions start' }, btn(over(k) ? 'Remove' : 'Turn off', () => off(k), { ic: 'stop', cls: 'danger' })));
  }
  // a turned-off key can't be brought back, since only the AI still has it
  async function off(k) {
    if (!over(k) && !await dialog(`Turn off ${k.name}?`, close => h('div', {}, h('p', {}, 'It stops working at once and can\u2019t be turned back on. You can make a new key later.'), h('div', { class: 'actions' }, btn('Cancel', () => close()), btn('Turn off', () => close(true), { cls: 'bad' }))), { cls: 'narrow' })) return;
    try { await api('/api/tokens/' + k.id, { method: 'DELETE' }); toast(`${k.name} is off`); keys = keys.filter(x => x !== k); if (sel) go(href('ai'), true); else draw(); } catch (x) { toast(x.message); }
  }

  async function make() {
    let v = null;
    await dialog('Make a key', close => {
      const mine = S.state.folders || [];
      if (!mine.length) return h('div', {}, h('p', {}, 'Choose a folder on this device first. A key only reaches folders on the device it was made on.'), h('div', { class: 'actions' }, btn('Choose a folder', async () => { close(); await addFolder(); }, { cls: 'primary' })));
      const err = errorLine(), box = h('div', {});
      const name = h('input', { type: 'text', autocomplete: 'off', placeholder: 'Claude on my laptop', required: true, maxlength: 80, autofocus: true });
      let edit = false, share = false, end = 720;
      const checks = mine.map(f => h('input', { type: 'checkbox', class: 'check', value: f.name, id: 'f-' + f.name }));
      const go1 = h('button', { type: 'submit', class: 'btn primary' }, h('span', {}, 'Make key'));
      put(box, h('form', { onsubmit: e => {
        e.preventDefault();
        const folders = checks.filter(c => c.checked).map(c => c.value);
        if (!folders.length) { fail(err, 'Pick at least one folder.'); checks[0].focus(); return; }
        busy(go1, async () => {
          try {
            tools ||= await api('/api/tokens/tools');
            const on = {};
            for (const t of tools) if (t.group === 'read' || (edit && t.group === 'edit') || (share && t.group === 'share')) on[t.name] = t.group === 'read' ? 'on' : 'ask';
            v = await post('/api/tokens', { name: name.value.trim(), scope: { tools: on, folders, api: false }, expires_hours: end });
            put(box, result(v, end, close));
            box.querySelector('.copy').focus();
          } catch (x) { fail(err, x); }
        });
      } },
      h('label', { class: 'field' }, h('span', {}, 'Which AI is it for'), name),
      h('fieldset', {}, h('legend', {}, `Folders on ${here().name} it may see`), h('div', { class: 'opts' }, mine.map((f, i) => row(f.name, checks[i], { ic: 'folder', forId: 'f-' + f.name })))),
      h('div', { class: 'opts' }, row([`Change files`, info('change files', 'It can make, move and delete files too. AI apps that support it ask you before each change. Deleted files wait 30 days in Recently deleted.')], toggle(false, x => { edit = x; }, { 'aria-label': 'It may change files' })),
        row(['Make links', info('make links', 'It can share files from these folders with anyone.')], toggle(false, x => { share = x; }, { 'aria-label': 'It may make links' })),
        h('div', { class: 'row wrap' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, 'Ends after')), segmented('Ends after', ENDS, end, x => { end = x; }))),
      h('p', { class: 'fine' }, truth), err, h('div', { class: 'actions' }, btn('Cancel', () => close()), go1)));
      return box;
    });
    if (v) read();
  }
  const local = u => { try { return ['127.0.0.1', 'localhost', '[::1]'].includes(new URL(u).hostname); } catch { return false; } };
  function result(v, end, close) {
    const c = btn('Copy key', () => copy(v.token, c), { ic: 'copy', cls: 'primary copy' }), c2 = btn('Copy address', () => copy(v.mcp_url, c2), { ic: 'copy' });
    return h('div', { class: 'made' }, h('p', {}, h('b', {}, 'Copy the key now. It isn\u2019t shown again.')),
      h('div', { class: 'field' }, h('span', {}, 'Key'), h('code', { class: 'join-code' }, v.token), h('div', { class: 'actions start' }, c)),
      h('div', { class: 'field' }, h('span', {}, 'Server address (MCP)'), h('code', { class: 'join-code' }, v.mcp_url), h('div', { class: 'actions start' }, c2)),
      local(v.mcp_url) && h('p', { class: 'fine' }, 'This address works for AI apps that run on this device.'),
      end > 0 && !v.expires && h('p', { class: 'err' }, icon('warn'), h('span', {}, 'This version of Burrow can\u2019t end keys by itself. Turn this one off when you\u2019re done with it.')),
      h('div', { class: 'actions' }, btn('Done', () => close())));
  }
  return { show(r) { sel = r.parts[0]; if (keys) pick(); else read(); }, leave() { dead = true; sp.leave(); } };
}
