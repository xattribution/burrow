// Which of this computer's folders are on the drive.
import { h, icon, btn, post, api, toast, confirm, plural, size } from './util.js';
import { S, refresh, here } from './state.js';
import { changed, cache } from './cache.js';
import { pickLocal } from './picker.js';

const after = async () => { const id = here().id; cache.forget(id); await refresh(); changed(id, ''); };
export async function addPath(path) { const { name } = await post('/api/app/folders', { path }); await after(); return name; }
export async function addFolder() {
  const p = await pickLocal();
  if (!p) return false;
  try { await addPath(p); toast('Folder added'); return true; } catch (x) { toast(x.message); return false; }
}
export async function dropFolder(f) {
  if (!await confirm({ title: `Stop sharing ${f.name}?`, text: 'Your other devices stop seeing it, and links to its files stop working. The folder and its files stay on this device.', action: 'Stop sharing', danger: false })) return;
  try { await api('/api/app/folders/' + encodeURIComponent(f.name), { method: 'DELETE' }); await after(); toast(`${f.name} is no longer shared`); } catch (x) { toast(x.message); }
}
export const folderRow = f => h('div', { class: 'row' }, icon('folder', 'lead'),
  h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, f.name), h('span', { class: 'note path', title: f.path }, f.path),
    f.ok ? f.files > 0 && h('span', { class: 'note num' }, `${plural(f.files, 'file')}, ${size(f.bytes)}`) : h('span', { class: 'note bad' }, icon('warn'), 'Not found. Its disk may be disconnected.')),
  btn('Stop sharing', () => dropFolder(f)));
export const mine = () => S.state.folders || [];
