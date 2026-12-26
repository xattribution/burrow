// Folder listings already seen, so going back is instant and a sleeping device's
// folders can still be looked at.
import { api, peerURL } from './util.js';

const MAX = 80;
const lists = new Map(), waiting = new Map(), watchers = new Set();
const key = (dev, path) => dev + '\n' + path;

export const cache = {
  get: (dev, path) => lists.get(key(dev, path)),
  // edit changes a listing by hand, ahead of the device's answer
  edit(dev, path, fn) {
    const c = lists.get(key(dev, path));
    if (!c) return;
    lists.set(key(dev, path), { ...c, entries: fn(c.entries) });
    watchers.forEach(w => w(dev, path, false));
  },
  forget(dev) { for (const k of lists.keys()) if (k.startsWith(dev + '\n')) lists.delete(k); },
};
export function load(dev, path) {
  const k = key(dev, path);
  if (waiting.has(k)) return waiting.get(k);
  const p = api(peerURL(dev, 'ls', { path })).then(d => {
    const v = { entries: d.entries || [], canWrite: !!d.can_write, canShare: !!d.can_share, writable: d.writable, at: Date.now() / 1000 };
    lists.delete(k);
    lists.set(k, v);
    if (lists.size > MAX) lists.delete(lists.keys().next().value);
    return v;
  }).finally(() => waiting.delete(k));
  waiting.set(k, p);
  return p;
}
export function warm(dev, path) {
  const c = cache.get(dev, path);
  if (!c || Date.now() / 1000 - c.at > 30) load(dev, path).catch(() => {});
}
// changed: something in this folder was changed here, so whoever shows it reads it again
export function changed(dev, path) { waiting.delete(key(dev, path)); watchers.forEach(w => w(dev, path, true)); }
export const onChange = fn => { watchers.add(fn); return () => watchers.delete(fn); };
