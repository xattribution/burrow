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
  h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, f.name), h('span', { class: 'note path' }, f.path),
    f.ok ? f.files > 0 && h('span', { class: 'note num' }, `${plural(f.files, 'file')}, ${size(f.bytes)}`) : h('span', { class: 'note bad' }, icon('warn'), 'Not found. Its disk may be disconnected.')),
  btn('Stop sharing', () => dropFolder(f)));
export const mine = () => S.state.folders || [];

// inShared finds a folder of this computer among the shared ones, as the library names it.
function inShared(p) {
  const low = here().kind === 'windows' ? s => s.toLowerCase() : s => s;
  for (const f of mine()) {
    const root = f.path.replace(/[\\/]+$/, '');
    if (low(p) === low(root)) return f.name;
    if (low(p).startsWith(low(root)) && /[\\/]/.test(p[root.length] || '')) return [f.name, ...p.slice(root.length).split(/[\\/]/).filter(Boolean)].join('/');
  }
  return '';
}
// anywhere: any folder of this computer, shared first if it isn't yet. Resolves to its library path.
export async function anywhere() {
  const p = await pickLocal({ title: 'Choose a folder', action: 'Choose' });
  if (!p) return '';
  const path = inShared(p);
  if (path) return path;
  if (!await confirm({ title: `Share ${p.split(/[\\/]/).filter(Boolean).pop()} with your devices?`, text: 'Your other devices will see it too. Whoever sends sees nothing of it.', action: 'Share it', danger: false })) return '';
  try { return (await addPath(p)) || inShared(p); } catch (x) { toast(x.message); return ''; }
}
