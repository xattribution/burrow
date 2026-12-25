// The first run: sign in, get approved, choose folders, add another device, keep the
// recovery code. Also what a device shows after it was taken off the account.
import { APP, CONNECT, h, put, svg, icon, kindOf, btn, busy, post, api, errorLine, fail, store, copy, say, dialog, confirm, loading, toast, when, digitsOut } from './util.js';
import { S, refresh, devices, here } from './state.js';
import { addFolder, addPath, folderRow, mine } from './folders.js';
import { joinCode, reviewJoin } from './devices.js';
import { recoveryCode, signOut } from './settings.js';

// The providers' own marks and button colors, as their sign-in rules ask.
const googleMark = () => svg('svg', { viewBox: '0 0 48 48', class: 'mark', 'aria-hidden': 'true' }, ...[
  ['g-r', 'M24 9.5c3.54 0 6.71 1.22 9.21 3.6l6.85-6.85C35.9 2.38 30.47 0 24 0 14.62 0 6.51 5.38 2.56 13.22l7.98 6.19C12.43 13.72 17.74 9.5 24 9.5z'],
  ['g-b', 'M46.98 24.55c0-1.57-.15-3.09-.38-4.55H24v9.02h12.94c-.58 2.96-2.26 5.48-4.78 7.18l7.73 6c4.51-4.18 7.09-10.36 7.09-17.65z'],
  ['g-y', 'M10.53 28.59c-.48-1.45-.76-2.99-.76-4.59s.27-3.14.76-4.59l-7.98-6.19C.92 16.46 0 20.12 0 24c0 3.88.92 7.54 2.56 10.78l7.97-6.19z'],
  ['g-g', 'M24 48c6.48 0 11.93-2.13 15.89-5.81l-7.73-6c-2.15 1.45-4.92 2.3-8.16 2.3-6.26 0-11.57-4.22-13.47-9.91l-7.98 6.19C6.51 42.62 14.62 48 24 48z'],
].map(([c, d]) => svg('path', { class: c, d })));
const appleMark = () => svg('svg', { viewBox: '0 0 24 24', class: 'mark', 'aria-hidden': 'true' }, svg('path', { fill: 'currentColor', d: 'M12.152 6.896c-.948 0-2.415-1.078-3.96-1.04-2.04.027-3.91 1.183-4.961 3.014-2.117 3.675-.546 9.103 1.519 12.09 1.013 1.454 2.208 3.09 3.792 3.039 1.52-.065 2.09-.987 3.935-.987 1.831 0 2.35.987 3.96.948 1.637-.026 2.676-1.48 3.676-2.948 1.156-1.688 1.636-3.325 1.662-3.415-.039-.013-3.182-1.221-3.22-4.857-.026-3.04 2.48-4.494 2.597-4.559-1.429-2.09-3.623-2.324-4.39-2.376-2-.156-3.675 1.09-4.61 1.09zM15.53 3.83c.843-1.012 1.4-2.427 1.245-3.83-1.207.052-2.662.805-3.532 1.818-.78.896-1.454 2.338-1.273 3.714 1.338.104 2.715-.688 3.559-1.701' }));

let box, done, at = '', step = '';

// The steps after sign-in are remembered on this device: folders, device, code, or done.
const setup = () => store('setup') || {};
const isFresh = s => s.phase === 'ready' && !setup().done && (setup().step || !(s.folders || []).length);

export const welcome = {
  wants: s => !s.host && (s.phase !== 'ready' || isFresh(s)),
  open(el, ondone) { box = el; done = ondone; at = ''; step = ''; },
  update(s) {
    if (s.phase !== 'ready') { step = ''; if (setup().done) store('setup', null); }
    const f = { welcome: start, removed, signin: waiting, approve, check, ready: steps }[s.phase] || start;
    f(s);
  },
};
// screen draws once per name, so a state update never takes away what someone is typing
function screen(name, title, ...kids) {
  if (at === name) return false;
  at = name;
  const h1 = h('h1', { tabindex: -1 }, title);
  put(box, h('div', { class: 'gate-in s-' + name.split(':')[0] }, name.startsWith('start') && h('img', { class: 'mark-app', src: '/app/icon.svg', alt: '', width: 56, height: 56 }), h1, kids));
  scrollTo(0, 0);
  if (!box.contains(document.activeElement)) (box.querySelector('[autofocus]') || h1).focus({ preventScroll: true });
  return true;
}

// ---- signing in ----

async function signIn(b, provider, err) {
  await busy(b, async () => { try { await post('/api/app/signin', { provider }); await refresh(); } catch (x) { fail(err, x); } });
}
// ways is what signs in on the server that is on: its own buttons, and when it isn't the
// one this app comes with, its name. The app's own server isn't asked first.
export const brandButton = (id, onclick, text = LABEL[id]) => h('button', { type: 'button', class: 'brand ' + (id === 'google' || id === 'apple' ? id : 'neutral'), onclick }, id === 'google' ? googleMark() : id === 'apple' && appleMark(), h('span', {}, text));
const LABEL = { google: 'Continue with Google', apple: 'Continue with Apple', password: 'Sign in with a password', dev: 'Continue without a password' };
function ways(s, err) {
  const v = s.server || {};
  if (!v.address) return [h('div', { class: 'brands' }, btn('Use my own server', ownServer, { cls: 'primary big' })), err];
  const one = (id, text) => { const b = brandButton(id, () => signIn(b, id, err), text); return b; };
  const list = v.own ? v.providers : ['google', 'apple'];
  const back = btn(`Use ${APP}`, () => busy(back, async () => { try { await api('/api/app/server', { method: 'DELETE' }); await refresh(); } catch (x) { fail(err, x); } }), { cls: 'plain' });
  return [
    v.own && h('p', { class: 'server' }, h('span', {}, 'Signing in to ', h('b', {}, v.address)), v.default && back),
    !list ? [v.error && h('p', { class: 'err', role: 'alert' }, icon('warn'), h('span', {}, v.error.replace(/[.]?$/, '.'))), loading(v.error ? 'Trying again' : 'Asking the server')]
      : h('div', { class: 'brands' }, list.length ? list.map(id => one(id, LABEL[id])) : one('', 'Continue in the browser')),
    err];
}
const waysKey = s => JSON.stringify(s.server || {});
const serverBtn = s => s.server?.address && btn(s.server.own ? 'Change server' : 'Use my own server', ownServer, { cls: 'plain' });

function ownServer() {
  const stop = new AbortController(), v = S.state.server || {};
  return dialog('Use my own server', close => {
    const err = errorLine();
    const f = h('input', { type: 'text', inputmode: 'url', autocomplete: 'off', autocapitalize: 'none', autocorrect: 'off', spellcheck: 'false', value: v.own ? v.address : '', placeholder: 'connect.example.com', required: true, autofocus: true });
    const b = h('button', { class: 'btn primary', type: 'submit' }, h('span', {}, 'Use this server'));
    return h('form', { onsubmit: e => {
      e.preventDefault();
      busy(b, async () => {
        put(err);
        try {
          await api('/api/app/server', { method: 'PUT', body: { address: f.value.trim() }, signal: stop.signal });
          close(); await refresh();
          say(`Signing in to ${S.state.server?.address || APP}`);
        } catch (x) { if (x.name !== 'AbortError') { fail(err, x); f.focus(); } }
      });
    } },
    h('label', { class: 'field' }, h('span', {}, 'Server address'), f), err, h('div', { class: 'actions' }, btn('Cancel', () => close()), b));
  }, { cls: 'narrow', onclose: () => stop.abort() });
}
function start(s) {
  const err = errorLine();
  screen('start:' + !!s.leaving + waysKey(s), 'Sign in', s.leaving && h('p', { role: 'status' }, `${CONNECT} hasn\u2019t heard yet that this device left your account. Keep ${APP} open here until it\u2019s online again. Then you can sign in on any device.`), ways(s, err),
    h('div', { class: 'other' }, btn('Use a join code', () => codeForm('join'), { cls: 'plain' }), s.server?.address && btn('Use a recovery code', () => codeForm('recover'), { cls: 'plain' }), serverBtn(s)),
    h('p', { class: 'fine' }, `Files stay on your devices. ${APP} doesn\u2019t store them, and it isn\u2019t a backup.`));
}
function removed(s) {
  const err = errorLine();
  screen('removed' + waysKey(s), 'This device was removed from your account',
    h('p', {}, 'It can\u2019t open your other devices, and they can\u2019t open it. Nothing on this device was deleted. If you didn\u2019t do this, check the devices on your account.'),
    ways(s, err), h('div', { class: 'other' }, btn('Use a join code', () => codeForm('join'), { cls: 'plain' }), serverBtn(s)));
}
export function codeForm(kind, code = '') {
  const join = kind === 'join';
  return dialog(join ? 'Use a join code' : 'Use your recovery code', close => {
    const err = errorLine();
    const f = h('input', { type: 'text', autocomplete: 'off', value: code, autocapitalize: 'characters', spellcheck: 'false', placeholder: join ? 'BJ-' : 'BR-', required: true, autofocus: true, class: 'mono' });
    const b = h('button', { class: 'btn primary', type: 'submit' }, h('span', {}, join ? 'Join' : 'Recover account'));
    return h('form', { onsubmit: e => {
      e.preventDefault();
      const code = f.value.trim();
      if (!code.toUpperCase().startsWith(join ? 'BJ-' : 'BR-')) { fail(err, join ? 'A join code starts with BJ-. Copy all of it, including the part after @.' : 'A recovery code starts with BR-.'); f.focus(); return; }
      busy(b, async () => { try { await post(`/api/app/${join ? 'join' : 'recover'}`, { code }); close(); await refresh(); } catch (x) { fail(err, x); f.focus(); } });
    } },
    h('p', {}, join ? 'On a device you already use, open Devices, choose Add device and copy the code.' : `It\u2019s the code you saved when you set up ${APP}. Sign in first if you haven\u2019t.`),
    h('label', { class: 'field' }, h('span', {}, join ? 'Join code' : 'Recovery code'), f), err, h('div', { class: 'actions' }, btn('Cancel', () => close()), b));
  }, { cls: 'narrow' });
}
async function cancel() { try { await api('/api/app/signin', { method: 'DELETE' }); } catch (x) { toast(x.message); } refresh(); }

function waiting(s) {
  const v = s.signin || {};
  const err = errorLine();
  if (v.error && v.declined) { // signing in again gives this device a new key: the old one may have been listed and removed
    screen('declined:' + v.error + waysKey(s), 'This device wasn\u2019t added', h('p', { role: 'alert' }, v.error), ways(s, err),
      h('div', { class: 'other' }, btn('Use a join code', () => codeForm('join'), { cls: 'plain' }), btn('Back', cancel, { cls: 'plain' })));
    return;
  }
  if (v.error) { screen('failed:' + v.error + waysKey(s), 'Signing in didn\u2019t work', h('p', {}, v.error), ways(s, err), h('div', { class: 'other' }, btn('Back', cancel, { cls: 'plain' }))); return; }
  if (v.user_code) {
    const c = btn('Copy code', () => copy(v.user_code, c), { ic: 'copy' });
    screen('code:' + v.user_code, 'Sign in on another screen', h('p', {}, 'On a phone or computer, open ', h('a', { href: v.url, target: '_blank', rel: 'noopener' }, v.url.replace(/^https:\/\//, '')), ' and type this code.'),
      h('div', { class: 'digits-out', role: 'text' }, v.user_code), h('div', { class: 'actions mid' }, c, btn('Cancel', cancel)));
    return;
  }
  screen('waiting', 'Finish signing in in your browser', loading('Waiting for the browser'),
    h('div', { class: 'actions mid' }, v.url && h('a', { class: 'btn', href: v.url, target: '_blank', rel: 'noopener' }, 'Open the page again'), btn('Cancel', cancel)));
}

// The one question that protects this device: a server could show it a false device list,
// but it can't make the other device say "Approved" with these digits. (Without them, an
// "Approved" left over from an earlier try would do.) So it is never answered for the
// person, neither answer is favored, and a tap meant for what was here before is ignored.
let sent = '';
const answer = (a, code, err, b) => busy(b, async () => { try { await post('/api/app/approval', { answer: a }); if (a === 'yes') sent = code; await refresh(); } catch (x) { sent = ''; fail(err, x); } });
function confirmed(a) {
  const err = errorLine(), since = performance.now();
  const b = (label, v) => { const x = btn(label, () => performance.now() - since > 600 && answer(v, a.code, err, x), { cls: 'big' }); return x; };
  const q = 'Does your other device say \u201cApproved\u201d with these digits?';
  if (screen(`confirm:${a.code}`, q, digitsOut(a.code), h('p', {}, 'Look at it now. If it shows other digits, says anything else, or nothing, tap No.'),
    h('div', { class: 'yesno' }, b('No', 'no'), b('Yes, the same', 'yes')), err)) say(q);
}
function again(a, others) {
  const err = errorLine(), b = btn('Try again', () => answer('again', '', err, b), { cls: 'primary big' });
  screen(`again:${a.error}`, 'This device wasn\u2019t added', h('p', { role: 'alert' }, a.error), h('div', { class: 'actions mid' }, b), err, others);
}

function approve(s) {
  const a = s.approve || {};
  const others = h('div', { class: 'other' }, btn('Use a join code', () => codeForm('join'), { cls: 'plain' }), btn('Use a recovery code', () => codeForm('recover'), { cls: 'plain' }), !a.at && btn('I have no other device', lost, { cls: 'plain' }), btn('Cancel', cancel, { cls: 'plain' })); // starting over is refused there
  if (a.ask) sent = '';
  if (a.ask === 'confirm') { confirmed(a); return; }
  if (a.ask === 'again') { again(a, others); return; }
  if (a.waiting === 'connect') {
    screen(`connect:${a.error}`, 'Signing in', a.error && h('p', { role: 'alert' }, a.error.replace(/[.]?$/, '.')), loading(a.error ? 'Trying again' : 'Looking up your devices'), h('div', { class: 'actions mid' }, btn('Cancel', cancel)));
    return;
  }
  if (a.waiting === 'code') { nobody(); return; }
  if (sent && sent === a.code) { screen('joining', 'Joining your account', loading('One moment')); return; }
  const bad = a.error && h('p', { class: 'err' }, icon('warn'), h('span', {}, a.error));
  if (a.code) {
    screen(`digits:${a.code}:${a.error}`, a.at ? 'Type these digits where you approve this device' : 'Type these digits on your other device', digitsOut(a.code), bad, loading(a.at ? 'Waiting for your approval' : 'Waiting for your other device'), others);
    return;
  }
  if (a.at) { // the server is the owner's own NAS and can let devices in: any browser will do, also the one here
    screen(`ask:${a.error}`, 'Approve this device', h('ol', { class: 'steps' }, h('li', {}, 'Open ', h('b', {}, new URL(a.at).host), ` in a browser, or ${APP} on a device you already use.`), h('li', {}, 'Choose Review where it says a new device wants to join.'), h('li', {}, 'Six digits appear here. Type them there.')), bad, loading('Waiting for your approval'), others);
    return;
  }
  screen(`ask:${a.error}`, 'Approve this device on one you already use', h('ol', { class: 'steps' }, h('li', {}, `Open ${APP} on that device.`), h('li', {}, 'Choose Review where it says a new device wants to join.'), h('li', {}, 'Six digits appear here. Type them there.')), bad, loading('Waiting for your other device'), others);
}
// Only devices like a NAS are left, and those can't let anyone in.
function nobody() {
  screen('nobody', 'None of your devices can approve this one', h('p', {}, 'The ones still on your account, such as a NAS, can\u2019t approve others. Your recovery code gets you back in.'),
    h('div', { class: 'actions mid' }, btn('Use recovery code', () => codeForm('recover'), { cls: 'primary big' })),
    h('div', { class: 'other' }, btn('I have no code', lost, { cls: 'plain' }), btn('Cancel', cancel, { cls: 'plain' })));
}
function lost() {
  return dialog('No other device?', close => {
    const err = errorLine(), b = btn('Start over', () => busy(b, async () => { try { await post('/api/app/startover'); close(); await refresh(); } catch (x) { fail(err, x); } }), { cls: 'bad' });
    return h('div', {}, h('p', {}, 'If you saved a recovery code, use that: it brings this account back as it was.'), h('p', {}, `Without it you can start over with a new device list. Your other devices are taken off the account and their links stop working. No files are deleted, because ${APP} never had them.`), err,
      h('div', { class: 'actions' }, btn('Use recovery code', () => { close(); codeForm('recover'); }), b));
  }, { cls: 'narrow' });
}

// After a recovery the list may leave out a removal: the code can't tell, only the person
// can. Nothing is shared with the devices on it before they say so.
function check(s) {
  const others = devices().filter(d => !d.this), wrong = (s.alerts || []).find(x => x.about === 'list')?.text || '', err = errorLine(), since = performance.now();
  const remove = async d => {
    if (!await confirm({ title: `Remove ${d.name}?`, text: 'It can\u2019t open your other devices any more, and they can\u2019t open it. Its files stay on it.', action: 'Remove device' })) return;
    try { await api('/api/app/devices/' + encodeURIComponent(d.id), { method: 'DELETE' }); toast(`${d.name} was removed`); } catch (x) { toast(x.message); }
    refresh();
  };
  const mine = btn(others.length === 1 ? 'It\u2019s mine' : 'All of these are mine', () => performance.now() - since > 600 && busy(mine, async () => {
    try { await post('/api/app/check', { devices: others.map(d => d.id) }); } catch (x) { fail(err, x); }
    await refresh();
  }), { cls: 'primary big' });
  screen('check:' + wrong + others.map(d => d.id + d.name).join(), others.length === 1 ? 'Is this device still yours?' : 'Are these devices all still yours?',
    h('p', {}, 'Your recovery code worked. The list of devices can be out of date, so look through it. Remove any that was lost, stolen or sold, or that you don\u2019t recognize. Nothing is shared with them until you answer.'),
    wrong && h('p', { class: 'err' }, icon('warn'), h('span', {}, wrong)),
    h('div', { class: 'left section' }, others.map(d => { const k = kindOf(d.kind); return h('div', { class: 'row' }, icon(k.icon, 'lead'),
      h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, d.name), h('span', { class: 'note' }, d.online ? `${k.word}, on now` : d.last_seen ? `${k.word}, last seen ${when(d.last_seen)}` : k.word)),
      btn('Remove', () => remove(d), { cls: 'danger', 'aria-label': `Remove ${d.name}` })); })),
    err, h('div', { class: 'actions mid' }, btn('Sign out', signOut, { cls: 'plain' }), mine));
}

// ---- the steps after it ----

function steps(s) {
  if (!step) {
    step = setup().step || 'folders';
    // A device that joins an account must not make a recovery code by itself: that would
    // end the one saved on another device. (After a recovery it is time for a new one.)
    store('setup', { joined: devices().length > 1, ...setup(), step });
  }
  if (step === 'device' && devices().length > 1) next('device');
  ({ folders, device: another, code: codeStep })[step]?.(s);
  asking(s);
}
// Setting up is exactly when the next device asks to join, so every step says so, above
// its own content. It is redrawn only when who is asking changes.
function asking(s) {
  const joins = s.account?.manager === false ? [] : s.joins || [], intro = box.querySelector('.gate-in > h1 + p, .s-folders > h1');
  if (!intro) return;
  let el = box.querySelector('.asks');
  if (!el) { el = h('div', { class: 'asks', role: 'status', 'data-key': '' }); intro.after(el); }
  const key = joins.map(j => j.id).join();
  if (el.dataset.key === key) return;
  el.dataset.key = key;
  put(el, joins.map(j => h('div', { class: 'notice' }, icon('devices'), h('p', {}, h('b', {}, 'A new device wants to join.'), h('span', { class: 'note' }, `${kindOf(j.kind).word}, asked ${when(j.created)}`)), btn('Review', () => reviewJoin(j), { cls: 'primary' }))));
}
function next(from) {
  const s = S.state;
  let to = { folders: 'device', device: 'code' }[from] || '';
  if (to === 'device' && (devices().length > 1 || s.account?.manager === false)) to = 'code';
  if (to === 'code' && (s.account?.recovery_saved || s.account?.manager === false || (setup().joined && !s.account?.new_code))) to = '';
  step = to;
  store('setup', { joined: setup().joined, ...(to ? { step: to } : { done: true }) });
  if (to) steps(s); else { at = ''; done(); }
}
function folders() {
  const list = h('div', { class: 'section' }), sug = h('div', { class: 'section' }), title = h('h2', {}, 'Suggested'), err = errorLine();
  const go = btn('Continue', () => next('folders'), { cls: 'primary big' });
  const later = btn('Not now', () => next('folders'), { cls: 'plain' });
  let places = null;
  if (!screen('folders', 'Choose folders for your other devices', h('div', { class: 'left' }, h('section', { class: 'group' }, list), h('section', { class: 'group' }, title, sug), err), h('div', { class: 'actions mid' }, later, go))) { box.draw?.(); return; }
  box.draw = () => {
    if (at !== 'folders') return;
    const m = mine(), key = JSON.stringify([m, places]);
    if (box.key === key) return;
    box.key = key;
    put(list, m.map(folderRow), h('button', { type: 'button', class: 'row', onclick: addFolder }, icon('plus', 'lead'), h('span', { class: 'row-text' }, m.length ? 'Choose another folder' : 'Choose a folder')));
    const left = (places || []).filter(p => !m.some(f => f.path === p.path));
    title.hidden = sug.hidden = !left.length;
    put(sug, left.map(p => { const b = btn('Add', () => busy(b, async () => { put(err); try { await addPath(p.path); } catch (x) { fail(err, x); } }), { 'aria-label': `Add ${p.name}` }); return h('div', { class: 'row' }, icon('folder', 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, p.name), h('span', { class: 'note path' }, p.path)), b); }));
    go.hidden = !m.length; later.hidden = !!m.length;
  };
  box.key = null;
  box.draw();
  api('/api/app/browse?path=').then(v => { places = (v.places || []).slice(0, 6); box.draw(); }, () => {});
}
function another() {
  if (at !== 'device') screen('device', 'Add your other devices', h('p', {}, `Then you can open ${here().name}\u2019s files there, and theirs here.`), h('div', { class: 'left section pad' }, joinCode()), h('div', { class: 'actions mid' }, btn('Later', () => next('device'), { cls: 'plain' })));
}
function codeStep() {
  if (at === 'code') return; // making the screen makes a code, and a new code ends the one on show
  screen('code', 'Save your recovery code', h('p', {}, 'It\u2019s the way back in if you lose every device. Nobody else can help with that, including us.'), h('div', { class: 'left section pad printable' }, recoveryCode(() => next('code'), () => next('code'))));
}
