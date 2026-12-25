// The frame: navigation, notices, and which screen is showing.
import { APP, CONNECT, $, h, api, put, icon, btn, loading, date, store, toast, post, plural } from './util.js';
import { S, refresh, listen, onState, route, go, href, accountURL, helpURL, devices } from './state.js';
import { filesScreen, searchScreen, trashScreen } from './files.js';
import { linksScreen } from './links.js';
import { transfersScreen, show } from './transfers.js';
import { news, sawIt, onMoves, placeOf } from './moves.js';
import { devicesScreen, reviewJoin } from './devices.js';
import { aiScreen } from './ai.js';
import { settingsScreen, recovery, NEW_CODE } from './settings.js';
import { welcome, codeForm } from './welcome.js';
import { guardDrops } from './uploads.js';

const NAV = [['files', 'Files', 'folder'], ['links', 'Links', 'link'], ['transfers', 'Transfers', 'transfer'], ['devices', 'Devices', 'devices'], ['ai', 'AI access', 'key'], ['settings', 'Settings', 'gear']];
const SCREENS = { files: filesScreen, search: searchScreen, trash: trashScreen, links: linksScreen, transfers: transfersScreen, devices: devicesScreen, ai: aiScreen, settings: settingsScreen };
const TITLES = { files: 'Files', search: 'Search', trash: 'Recently deleted', links: 'Links', transfers: 'Transfers', devices: 'Devices', ai: 'AI access', settings: 'Settings' };

let mode = '', screen = null, screenKey = '';
const scrolls = new Map(); // where each place was scrolled to, for going back
let lastHash = location.hash, returning = false;
history.scrollRestoration = 'manual';

function shell() {
  put($('#app'),
    h('a', { class: 'skip', href: '#main', onclick: e => { e.preventDefault(); $('#main').focus(); } }, 'Skip to content'),
    h('nav', { class: 'nav', 'aria-label': 'Main' }, NAV.map(([v, t, ic]) =>
      h('a', { href: href(v), 'data-view': v }, h('span', { class: 'nav-ic' }, icon(ic), h('span', { class: 'badge', hidden: true })), h('span', { class: 'nav-t' }, t))),
      helpURL() && h('a', { class: 'nav-help', href: helpURL(), target: '_blank', rel: 'noopener' }, h('span', { class: 'nav-ic' }, icon('help')), h('span', { class: 'nav-t' }, 'Help'))),
    h('div', { class: 'body' }, h('div', { id: 'notices' }), h('main', { id: 'main', tabindex: -1 })));
}

function notice(ic, title, text, ...actions) {
  return h('div', { class: 'notice' }, icon(ic), h('p', {}, h('b', {}, title), ' ', text), actions);
}
function notices() {
  const out = [], s = S.state, a = s?.account;
  if (S.down) out.push(notice('warn', `${APP} stopped.`, 'It isn\u2019t running on this device. This page carries on when it is.', btn('Try again', refresh)));
  else if (s) {
    const others = devices().some(d => !d.this);
    const url = accountURL();
    if (a?.plan?.state === 'ended') {
      out.push(notice('warn', a.plan.until ? `Your plan ended ${date(a.plan.until)}.` : 'Your plan ended.', 'Devices on the same network still work. Away from home they can\u2019t be reached.',
        url && h('a', { class: 'btn', href: url, target: '_blank', rel: 'noopener' }, 'Renew')));
    } else if (a?.plan?.state === 'past_due') {
      out.push(notice('warn', 'The last payment didn\u2019t go through.', a.plan.until ? `Everything works until ${date(a.plan.until)}.` : 'Everything still works for now.',
        url && h('a', { class: 'btn', href: url, target: '_blank', rel: 'noopener' }, 'Update payment')));
    }
    for (const { about, text } of s.alerts || []) {
      // about the recovery code there is something to do; the notice ends once a new one is saved
      const code = about === 'recovery', links = about === 'links';
      out.push(notice('warn', code ? 'Check your recovery code.' : links ? 'Check your links.' : 'Something is wrong with your device list.', text,
        /remove (that|devices)/i.test(text) && route().view !== 'devices' && h('a', { class: 'btn', href: href('devices') }, 'Show devices'), code && a?.manager !== false && btn('Make a new code', recovery, { cls: 'primary' }),
        links && h('a', { class: 'btn', href: href('links') }, 'Show links'), links && btn('Done', () => api('/api/app/notice', { method: 'DELETE' }).then(refresh, x => toast(x.message)))));
    }
    if (a?.new_code && !(s.alerts || []).some(x => x.about === 'recovery')) out.push(notice('key', 'Make a new recovery code.', NEW_CODE[a.new_code], btn('Make a new code', recovery, { cls: 'primary' })));
    if (!s.online && others) out.push(notice('warn', `${CONNECT} can\u2019t be reached.`, 'Devices on the same network still work.'));
    if (route().view !== 'transfers') for (const { id, r, t, s: x } of news().slice(0, 3)) {
      const done = btn('Done', () => { sawIt(id); notices(); });
      if (r) out.push(notice('download', `${t.who || 'Someone'} sent ${plural(t.files_done, 'file')}.`, `${t.files_done === 1 ? 'It\u2019s' : 'They\u2019re'} in ${placeOf(r)}.`, show(r, t.saved?.[0]), done));
      else out.push(notice(x.error ? 'warn' : 'check', x.phase === 'done' ? (x.failed_count ? `Sent, except ${plural(x.failed_count, 'file')}.` : `${x.names[0]}${x.count > 1 ? ` and ${x.count - 1} more` : ''} ${x.count > 1 ? 'are' : 'is'} sent.`) : 'Sending stopped.', x.error || (x.to ? `To ${x.to}.` : ''), h('a', { class: 'btn', href: href('transfers', ['send', x.id]) }, 'Show'), done));
    }
    if (route().view !== 'devices') for (const j of s.joins || []) out.push(notice('devices', 'A new device wants to join.', '', btn('Review', () => reviewJoin(j), { cls: 'primary' })));
  }
  const key = out.map(n => n.textContent).join('|');
  const box = $('#notices');
  if (box && box.dataset.key !== key) { box.dataset.key = key; put(box, out); }
}

function navState(view) {
  const cur = { search: 'files', trash: 'files' }[view] || view;
  for (const a of document.querySelectorAll('.nav a')) {
    if (a.dataset.view === cur) a.setAttribute('aria-current', 'page'); else a.removeAttribute('aria-current');
    if (a.dataset.view !== 'devices') continue;
    const n = S.state?.joins?.length || 0, b = $('.badge', a);
    b.hidden = !n;
    put(b, n, h('span', { class: 'sr' }, ` waiting to join`));
  }
}

function draw(fromState) {
  const s = S.state;
  if (S.locked) { mode = 'locked'; screen = null; put($('#app'), gate(`Open ${APP} from its icon`, `This window isn\u2019t signed in to ${APP} on this device. Opening it from its icon signs it in.`, btn('Try again', refresh, { cls: 'primary' }))); return; }
  if (!s) {
    if (S.down || S.error) { mode = 'down'; put($('#app'), gate(`${APP} isn\u2019t running`, S.error || 'Start it on this device. This page opens as soon as it answers.', btn('Try again', refresh, { cls: 'primary' }))); }
    return;
  }
  if (welcome.wants(s)) {
    if (mode !== 'welcome') { mode = 'welcome'; screen = null; put($('#app'), h('main', { id: 'main', class: 'gate', tabindex: -1 })); welcome.open($('#main'), () => { mode = ''; draw(); }); }
    welcome.update(s);
    const r = route();
    // a join link only fills in the code: joining still takes the person's own click
    if (r.view === 'join') { history.replaceState(history.state, '', '#/files'); if (['welcome', 'removed'].includes(s.phase)) codeForm('join', r.q.get('code') || ''); }
    document.title = APP;
    return;
  }
  if (mode !== 'app') { mode = 'app'; shell(); screen = null; screenKey = ''; }
  const r = route();
  if (r.view === 'join') { toast('This device is already on an account. The code is for another device.'); go(href('files'), true); return; }
  if (!SCREENS[r.view]) { go(href('files'), true); return; }
  notices();
  navState(r.view);
  // a screen stays up while its view is the same, so moving between folders never blanks it
  if (screenKey !== r.view) {
    screen?.leave?.();
    screenKey = r.view;
    const main = $('#main');
    main.className = 'v-' + r.view;
    put(main);
    screen = SCREENS[r.view](main);
    screen.show(r, { restore: restoreTo() });
  } else if (fromState) screen.update?.();
  else screen.show(r, { restore: restoreTo() });
  if (!fromState) document.title = `${screen.title?.() || TITLES[r.view]} \u2013 ${APP}`;
}
const restoreTo = () => (returning ? scrolls.get(entry) || 0 : 0);
const gate = (title, text, ...actions) => h('main', { class: 'gate', id: 'main' }, h('div', { class: 'gate-in' }, h('h1', {}, title), h('p', {}, text), h('div', { class: 'actions mid' }, actions)));

// Back and forward return to where the page was; a followed link starts at the top.
// Every visited entry gets a number, so an entry that has one is being returned to.
let entry = history.state?.n || 1;
let entries = Math.max(entry, store('entries') || 0);
history.replaceState({ n: entry }, '');
addEventListener('scroll', () => { if (mode === 'app' && lastHash === location.hash) scrolls.set(entry, scrollY); }, { passive: true });
addEventListener('hashchange', () => {
  lastHash = location.hash;
  returning = !!history.state?.n;
  if (returning) entry = history.state.n;
  else { entry = ++entries; store('entries', entries); history.replaceState({ n: entry }, ''); }
  if (mode === 'app' || route().view === 'join') draw();
});
onState(() => draw(true));
onMoves(() => { if (mode === 'app') notices(); });

document.addEventListener('keydown', e => {
  if (mode !== 'app' || e.defaultPrevented || $('dialog[open]')) return;
  const typing = e.target.closest?.('input:not([type=checkbox], [type=radio]), textarea, select');
  if ((e.key === '/' && !typing && !e.ctrlKey && !e.metaKey) || (e.key.toLowerCase() === 'k' && (e.ctrlKey || e.metaKey))) {
    e.preventDefault();
    const f = $('#q');
    if (f) { f.focus(); f.select(); } else go(href('files')), setTimeout(() => $('#q')?.focus(), 60);
  }
});

// a desktop window can't open web pages; the program hands them to the person's browser
document.addEventListener('click', e => {
  const a = e.target.closest?.('a[target=_blank]');
  if (a && S.state?.shell) { e.preventDefault(); post('/api/app/open', { url: a.href }).catch(x => toast(x.message)); }
});
guardDrops();
setTimeout(() => { if (!S.state && !S.down && !S.locked) put($('#app'), h('div', { class: 'gate' }, loading('Opening'))); }, 400);
refresh().then(listen);
// while the program is stopped, look for it more often
setInterval(() => { if (S.down || S.locked) refresh(); }, 3000);
