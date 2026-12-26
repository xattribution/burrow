// The frame: navigation, notices, and which screen is showing.
import { APP, CONNECT, $, h, api, put, icon, iconBtn, btn, loading, date, store, toast, post, plural, kindOf, dialog, confirm, askAgainWith } from './util.js';
import { S, refresh, listen, onState, route, go, href, accountURL, devices } from './state.js';
import { filesScreen, searchScreen, trashScreen, searchBox } from './files.js';
import { linksScreen } from './links.js';
import { transfersScreen, show } from './transfers.js';
import { news, newsLine, announce, sawIt, onMoves } from './moves.js';
import { devicesScreen, reviewJoin } from './devices.js';
import { aiScreen } from './ai.js';
import { A, askButtons, onAsks } from './asks.js';
import { settingsScreen, recovery, NEW_CODE } from './settings.js';
import { activityScreen } from './activity.js';
import { signIn, nextStep, goNext, againForm, mailedLink } from './signin.js';
import { day } from './tailscale.js';
import { navEl, navState, drawTree, readFavorites, keepMarked, host } from './nav.js';
import { sideEl, closeForms, formOpen } from './side.js';
import { welcome, codeForm } from './welcome.js';
import { guardDrops, busyUploads } from './uploads.js';

const SCREENS = { files: filesScreen, search: searchScreen, trash: trashScreen, links: linksScreen, transfers: transfersScreen, activity: activityScreen, devices: devicesScreen, ai: main => aiScreen(main), settings: settingsScreen };
const TITLES = { files: 'Files', search: 'Search', trash: 'Recently deleted', links: 'Links', transfers: 'Transfers', activity: 'Activity', devices: 'Devices', ai: 'AI access', settings: 'Settings' };

// Addresses of the page that was here before, kept as bookmarks and in links of the apps.
function oldAddress() {
  const q = new URLSearchParams(location.search), g = k => q.get(k) || '';
  if (location.hash.startsWith('#/') || !['view', 'path', 'dev', 'q', 'sel', 'share'].some(k => q.has(k))) return;
  const split = p => p.split('/').filter(Boolean), me = 'this';
  let linking = false;
  try { linking = !!sessionStorage.getItem('burrow.linking'); sessionStorage.removeItem('burrow.linking'); } catch { /* storage can be off */ }
  const to = {
    search: () => href('search', [], { q: g('q') }), shares: () => href('links', g('share') ? [me, g('share')] : []), activity: () => href('activity'), overview: () => href('settings', ['storage']),
    settings: () => href('settings', linking ? ['sign-in'] : []), users: () => href('settings', ['people', ...(g('user') ? [g('user')] : [])]), devices: () => href('devices', g('dev') ? [g('dev')] : []), trash: () => href('trash', g('dev') ? [g('dev')] : []),
  }[g('view')]?.() || (g('path') || g('dev') || g('sel') ? href('files', [g('dev') || me, ...split(g('path'))], g('sel') && split(g('sel')).slice(0, -1).join('/') === g('path') ? { see: split(g('sel')).at(-1) } : null) : href('files'));
  const keep = new URLSearchParams([...q].filter(([k]) => ['next', 'again'].includes(k))).toString();
  history.replaceState(history.state, '', '/' + (keep ? '?' + keep : '') + to);
}
oldAddress();
// who sits here is asked once for all calls that wait for it, an OK for each one
let asking = null, oks = Promise.resolve();
askAgainWith(x => (x.code === 'ok' ? oks = oks.then(() => confirm({ title: x.title, text: x.text, action: 'OK', danger: false }))
  : asking ||= dialog(x.title || 'Confirm', close => againForm(close, x), { cls: 'narrow' }).finally(() => { asking = null; })));

let leaving = false;
let mode = '', screen = null, screenKey = '', lastSpot = '';
const scrolls = new Map(); // where each place was scrolled to, for going back
let lastHash = location.hash, returning = false;
history.scrollRestoration = 'manual';

function shell() {
  put($('#app'),
    h('a', { class: 'skip', href: '#main', onclick: e => { e.preventDefault(); $('#main').focus(); } }, 'Skip to content'),
    navEl(),
    h('div', { class: 'body' }, h('div', { class: 'bar' }, searchBox()),
      h('div', { class: 'sheets' }, h('main', { id: 'main', tabindex: -1 }), sideEl())));
  drawTree(); readFavorites(); keepMarked();
}

function notice(ic, title, text, ...actions) {
  return h('div', { class: 'notice' }, icon(ic), h('p', {}, h('b', {}, title), ' ', text), actions);
}
function notices() {
  const out = [], s = S.state, a = s?.account;
  if (S.down) out.push(notice('warn', S.state?.host ? 'The server doesn\u2019t answer.' : `${APP} stopped.`, S.state?.host ? 'This page carries on when it does.' : 'It isn\u2019t running on this device. This page carries on when it is.', btn('Try again', refresh)));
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
    // Tailscale's end is said 30, 7 and 1 days before, each until it is put away
    const end = tailEnd();
    if (end && store('tail-read') !== end.id && !(route().view === 'settings' && route().parts[0] === 'tailscale')) out.push(notice('warn', `${end.text}.`, end.more, end.machine && h('a', { class: 'btn', href: end.machine, target: '_blank', rel: 'noopener' }, 'Open in Tailscale'), !end.machine && h('a', { class: 'btn', href: href('settings', ['tailscale']) }, 'Show'), iconBtn('x', 'Close', () => { store('tail-read', end.id); notices(); }, { cls: 'plain' })));
    if (!s.online && others) out.push(notice('warn', `${CONNECT} can\u2019t be reached.`, 'Devices on the same network still work.'));
    // everywhere else the number beside Devices says it
    if (route().view === 'files' && !route().parts.length) for (const j of s.joins || []) out.push(notice('devices', `A new ${kindOf(j.kind).word} wants to join.`, '', btn('Review', () => reviewJoin(j))));
    if (route().view === 'files' && !route().parts.length) for (const x of A.list) out.push(notice('clock', `${x.title}.`, x.text, askButtons(x)));
  }
  arrivals();
  const key = out.map(n => n.textContent).join('|');
  const main = $('#main');
  let box = $('#notices');
  if (!box || !main.contains(box)) main.prepend(box = h('div', { id: 'notices' }));
  if (box.dataset.key !== key) { box.dataset.key = key; put(box, out); }
}

function tailEnd() {
  const e = S.state?.host?.tailscale_ends;
  if (!e) return null;
  const list = new Intl.ListFormat('en').format(e.ways);
  return { id: `tail ${e.until} ${e.level}`, machine: e.machine, text: `Tailscale ${e.level ? 'signs' : 'signed'} this server out on ${day(e.until)}`,
    more: [e.level > 0 && 'To prevent that, turn off key expiry for it there.', list ? `${e.level ? 'After that it opens at' : 'It still opens at'} ${list}.` : 'No other address leads to it.'].filter(Boolean).join(' ') };
}

// On a screen where news lies over the page it goes by itself; the number at Transfers stays.
let told = '', toldAt = 0;
function passed(got) {
  const key = got.map(n => n.id).join();
  if (key !== told) { told = key; toldAt = Date.now(); if (key) setTimeout(arrivals, 10100); }
  return Date.now() - toldAt > 10000 && matchMedia('(max-width: 1099.9px)').matches;
}

// what arrived or was sent while one looked elsewhere: in the frame's own place, until it is seen
function arrivals() {
  const st = $('#status'), out = [];
  if (!st) return;
  const got = S.state && !S.down ? news() : [];
  const end = !S.down && tailEnd();
  announce([...got, ...(S.down ? [] : A.list.map(x => ({ id: x.id, ask: x }))), ...(end ? [end] : [])], n => go(n.text ? href('settings', ['tailscale']) : href(n.ask ? 'ai' : 'transfers')));
  const all = route().view !== 'transfers' && !passed(got) ? got : [], { r, t } = all[0] || {};
  if (all.length) { // one line, however much it was
    const say = all.length > 1 ? (all.some(n => n.still) ? `${all.length} transfers ended or stand still` : `${all.length} transfers ended`) : newsLine(all[0]);
    out.push(h('div', { class: 'toast news' }, h('span', {}, say), r && all.length < 2 ? show(r, t.saved?.[0]) : h('a', { class: 'btn', href: href('transfers') }, 'Show'), iconBtn('x', 'Close', () => { sawIt(...all.map(n => n.id)); arrivals(); }, { cls: 'plain' })));
  }
  const key = out.map(n => n.textContent).join('|');
  let box = $('.newsbox', st);
  if (!out.length) { box?.remove(); return; }
  if (!box) st.prepend(box = h('div', { class: 'newsbox' }));
  if (box.dataset.key !== key) { box.dataset.key = key; put(box, out); }
}

function draw(fromState) {
  const s = S.state;
  if (S.locked && S.site) { if (mode !== 'signin') { mode = 'signin'; screen = null; signIn($('#app'), S.site, () => { mode = ''; refresh().then(listen); }); } return; }
  if (s?.host && mailedLink()) { // someone is signed in here, but the link in their email goes first
    if (mode !== 'signin') { mode = 'signin'; screen = null; api('/api/state').then(v => signIn($('#app'), v, () => { mode = ''; refresh(); })); }
    return;
  }
  const next = s?.host && nextStep();
  if (next && !leaving) {
    if (next.again) { mode = 'signin'; api('/api/state').then(v => signIn($('#app'), v, () => { mode = ''; draw(); })); leaving = true; return; }
    leaving = goNext(next);
    if (leaving) return;
    history.replaceState(history.state, '', '/' + location.hash);
  }
  if (mode === 'signin' && leaving && nextStep()) return;
  // the server was updated: this page is of the version before
  if (S.newer && !busyUploads() && !formOpen() && !$('dialog[open]') && store('reloaded') !== S.newer) { store('reloaded', S.newer); location.reload(); return; }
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
  const r = route(), of = r.view === 'ai' && host() ? 'settings' : r.view; // on a server the AIs are a page of Settings
  if (r.parts[0] === 'this' && ['files', 'links', 'trash'].includes(r.view)) { const me = devices().find(d => d.this)?.id; if (me) { go(href(r.view, [me, ...r.parts.slice(1)], Object.fromEntries(r.q)), true); return; } }
  if (r.view === 'join') { toast('This device is already on an account. The code is for another device.'); go(href('files'), true); return; }
  if (!SCREENS[r.view]) { go(href('files'), true); return; }
  if (!fromState) closeForms();
  drawTree();
  navState(r.view);
  // a screen stays up while its view is the same, so moving between folders never blanks it
  // another place starts at its top; a row that is only chosen in a list moves nothing
  const spot = of === 'settings' ? `${r.view}/${r.view === 'settings' ? r.parts[0] || '' : ''}` : r.view, moved = spot !== lastSpot;
  lastSpot = spot;
  if (screenKey !== of) {
    screen?.leave?.();
    screenKey = of;
    const main = $('#main');
    main.className = 'v-' + of;
    put(main);
    screen = SCREENS[of](main);
    document.body.dataset.view = of;
    screen.show(r, { restore: restoreTo() });
  } else if (fromState) screen.update?.();
  else screen.show(r, { restore: restoreTo() });
  if (moved && r.view !== 'files') scrollTo(0, restoreTo());
  notices();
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
  if (mailedLink()) mode = ''; // opened in this tab, at the door or not
  if (mode === 'app' || route().view === 'join' || mailedLink()) draw();
});
onState(() => draw(true));
onMoves(() => { if (mode === 'app') { navState(route().view); notices(); } });
onAsks(() => { if (mode === 'app') { navState(route().view); notices(); } });

document.addEventListener('keydown', e => {
  if (mode !== 'app' || e.defaultPrevented || $('dialog[open]')) return;
  const typing = e.target.closest?.('input:not([type=checkbox], [type=radio]), textarea, select');
  if ((e.key === '/' && !typing && !e.ctrlKey && !e.metaKey) || (e.key.toLowerCase() === 'k' && (e.ctrlKey || e.metaKey))) {
    e.preventDefault();
    const f = $('.bar input');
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
