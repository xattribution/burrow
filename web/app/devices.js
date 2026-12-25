// Devices: who is on the account and how each one is connected right now.
import { APP, h, put, icon, kindOf, btn, busy, post, api, dialog, confirm, segmented, errorLine, fail, copy, when, plural, empty, toast, cap, say, digitsOut, size, iconBtn } from './util.js';
import { S, devices, device, here, reachable, linkWords, wayTo, wayWords, href, fileHref, go, refresh, onState } from './state.js';
import { split } from './split.js';
import { recoveryCode } from './settings.js';
import { panel } from './side.js';
import { cache, load } from './cache.js';
import { plainRow, ghosts } from './list.js';

export function devicesScreen(main) {
  const head = h('header', { class: 'top' }), body = h('div', { class: 'content' });
  main.append(head, body);
  const sp = split(body, { view: 'devices' });
  let sel, seen = '', drawn = '', phones = [];
  // phones with the app from before there were accounts
  const readPhones = () => S.state.host && api('/api/devices').then(v => { phones = v; draw(); }, () => {});
  addEventListener('phones-changed', readPhones);
  readPhones();
  const unpair = async d => { if (!await confirm({ title: `Remove ${d.name}?`, text: 'It has to be paired again to open files here.', action: 'Remove' })) return; try { await api('/api/devices/' + d.id, { method: 'DELETE' }); toast(`${d.name} was removed`); readPhones(); } catch (x) { toast(x.message); } };
  const manager = () => S.state.account?.manager !== false;

  function draw() {
    const me = here(), others = devices().filter(d => !d.this).sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
    const joins = S.state.joins || [];
    const key = JSON.stringify([devices(), S.state.host?.way, S.state.host?.cloudflare, joins, manager(), phones]);
    if (key !== drawn) {
      drawn = key;
      put(head, h('h1', {}, 'Devices'), manager() && btn('Add device', () => addDevice(), { ic: 'plus', cls: joins.length ? '' : 'primary' }));
      const one = d => h('a', { class: 'row twig' + (reachable(d) ? '' : ' off'), href: href('devices', [d.id]), 'data-id': d.id }, h('span', { class: 'dev-ic' }, icon(kindOf(d.kind).icon)),
        h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, d.name), h('span', { class: 'note' }, linkWords(d))),
        d.total > 0 && reachable(d) && h('span', { class: 'visits num' }, `${size(d.free)} free`), icon('chevron', 'go'));
      sp.list(
        joins.length > 0 && h('section', { class: 'group' }, h('h2', {}, 'Waiting to join'), h('div', { class: 'section' }, joins.map(j => h('div', { class: 'row ask' }, h('span', { class: 'dev-ic' }, icon(kindOf(j.kind).icon)),
          h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, `A ${kindOf(j.kind).word}`), h('span', { class: 'note' }, `Asked ${when(j.created)}`)), btn('Review', () => reviewJoin(j), { cls: 'primary' }))))),
        h('section', { class: 'group' }, joins.length > 0 && h('h2', {}, 'On your account'), h('div', { class: 'section' }, one(me), others.map(one))),
        phones.length > 0 && h('section', { class: 'group' }, h('h2', {}, 'Paired phones'), h('div', { class: 'section' }, phones.map(d => h('div', { class: 'row twig' }, h('span', { class: 'dev-ic' }, icon('phone')), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, d.name), h('span', { class: 'note' }, d.last_seen ? `Paired, last seen ${when(d.last_seen)}` : 'Paired')), btn('Remove', () => unpair(d), { 'aria-label': `Remove ${d.name}` }))))),
        !others.length && h('div', { class: 'alone' }, h('p', {}, 'Add your other devices to open their files here.')));
    }
    pick();
  }
  const rank = d => ({ home: 0, tailscale: 1, vpn: 1, direct: 1, ready: 2, relay: 3 }[reachable(d) ? d.link : ''] ?? 4);
  function pick() {
    const d = device(sel);
    sp.mark(d?.id);
    if (!d) { seen = ''; sp.detail(sel ? empty('That device isn\u2019t on your account any more') : null, 'Devices'); return; }
    const key = JSON.stringify([d, wayTo(d), manager()]);
    if (key === seen && sp.has()) return;
    seen = key;
    sp.detail(detail(d), 'Devices');
  }
  function detail(d) {
    const k = kindOf(d.kind), on = reachable(d);
    const fact = (t, v) => h('div', { class: 'row' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, t)), h('span', { class: 'value num' }, v));
    const list = h('div', { class: 'section folders' });
    const rows = v => put(list, v.entries.map(e => plainRow(d.id, e, { href: fileHref(d.id, e.path), open: () => go(fileHref(d.id, e.path)) })));
    if (cache.get(d.id, '')) rows(cache.get(d.id, '')); else if (on && d.folders) { put(list, ghosts(d.folders)); load(d.id, '').then(rows, () => put(list)); }
    return h('div', { class: 'device' },
      h('header', {}, h('span', { class: 'dev-ic' }, icon(k.icon)), h('h2', { class: 'd-title', tabindex: -1 }, d.name), iconBtn('x', 'Close', () => go(href('devices')), { cls: 'plain only-wide' })),
      h('div', { class: 'section' }, fact('Kind', k.word),
        d.this ? S.state.host?.way && fact('Connection', wayWords(wayTo(d))) : fact('Connection', on ? linkWords(d) : d.online ? 'Out of reach' : 'Offline'),
        !d.this && on && S.state.host && wayWords(d) && wayWords(d) !== linkWords(d) && fact(`From ${here().name}`, wayWords(d)),
        !d.this && !on && fact('Last seen', d.last_seen ? cap(when(d.last_seen)) : 'Not yet'),
        d.total > 0 && fact('Space', `${size(d.free)} free of ${size(d.total)}`),
        fact('Can add devices', d.manager ? 'Yes' : 'No')),
      d.folders > 0 && on ? [h('h2', {}, 'Folders'), list] : null,
      h('div', { class: 'section todo' },
        !(d.folders > 0 && on) && h('a', { class: 'row', href: fileHref(d.id) }, icon('files', 'lead'), h('span', { class: 'row-text' }, 'Show its files'), icon('chevron', 'go')),
        on && !['android', 'ios', 'web'].includes(d.kind) && h('a', { class: 'row', href: href('trash', [d.id]) }, icon('trash', 'lead'), h('span', { class: 'row-text' }, 'Recently deleted'), icon('chevron', 'go')),
        d.this && (!S.state.host || S.state.host.admin) && h('button', { type: 'button', class: 'row', onclick: renameThis }, icon('edit', 'lead'), h('span', { class: 'row-text' }, 'Rename')),
        d.this ? h('a', { class: 'row', href: href('settings') }, icon('gear', 'lead'), h('span', { class: 'row-text' }, S.state.host ? 'Settings' : 'Settings for this device'), icon('chevron', 'go'))
          : manager() && !(d.kind === 'nas' && d.manager) && h('button', { type: 'button', class: 'row danger', onclick: () => removeDevice(d) }, icon('trash', 'lead'), h('span', { class: 'row-text' }, 'Remove from account'))));
  }
  return { show(r) { sel = r.parts[0]; draw(); }, update: draw, leave() { removeEventListener('phones-changed', readPhones); sp.leave(); } };
}

export async function renameThis() {
  await dialog(S.state.host ? 'Rename this server' : 'Rename this device', close => {
    const err = errorLine(), f = h('input', { type: 'text', value: here().name, required: true, maxlength: 60, autocomplete: 'off', autofocus: true });
    const b = h('button', { class: 'btn primary', type: 'submit' }, h('span', {}, 'Rename'));
    setTimeout(() => f.select());
    return h('form', { onsubmit: e => { e.preventDefault(); busy(b, async () => { try { await api('/api/app/device', { method: 'PATCH', body: { name: f.value.trim() } }); await refresh(); close(); } catch (x) { fail(err, x); } }); } },
      h('label', { class: 'field' }, h('span', {}, 'Name'), f), err, h('div', { class: 'actions' }, btn('Cancel', () => close()), b));
  }, { cls: 'narrow' });
}
async function removeDevice(d) {
  if (!await confirm({ title: `Remove ${d.name}?`, text: ['It can\u2019t open your other devices any more, and they can\u2019t open it. Its files stay on it.', 'Anything it has already copied stays there too.'], action: 'Remove device', typed: d.name })) return;
  const had = S.state.account?.recovery_exists;
  try { await api('/api/app/devices/' + encodeURIComponent(d.id), { method: 'DELETE' }); await refresh(); toast(`${d.name} was removed`); go(href('devices'), true); } catch (x) { toast(x.message); return; }
  // removing a device can end the recovery code, when that device had made it
  if (had && !S.state.account?.recovery_exists) await newCode();
}
async function newCode() {
  await dialog('Save a new recovery code', close => h('div', {}, h('p', {}, 'Removing that device ended the code you had. Without a new one there\u2019s no way back if you lose every device.'), recoveryCode(() => { close(); toast('Recovery code saved'); }, () => close())), { cls: 'printable' });
}

// ---- adding a device ----

const SITE = () => { try { return new URL(S.state.account.url).host; } catch { return ''; } };

// joinCode makes a one-use code when asked, never before: whoever has one can join.
export function joinCode({ nas } = {}) {
  const box = h('div', { class: 'join' });
  const err = errorLine();
  const first = () => {
    const b = btn(nas ? 'Make the setup file' : 'Show QR code', () => busy(b, async () => {
      put(err);
      try { shown(await post('/api/app/invites', { hours: 1 })); } catch (x) { fail(err, x); }
    }), { cls: 'primary big', autofocus: true });
    put(box, b, h('p', { class: 'fine' }, 'It works once, for an hour. Whoever uses it can open all your folders.'), err);
  };
  const shown = v => {
    const c = btn(nas ? 'Copy setup file' : 'Copy join code', () => copy(nas ? compose(v.code) : v.code, c), { ic: 'copy', cls: 'primary copy' });
    put(box, nas
      ? [h('p', {}, 'Save this as ', h('b', {}, 'compose.yaml'), ' on the NAS and put your folders in it. Then run ', h('code', {}, 'docker compose up -d'), ` next to it. The server it starts is Burrow, the open-source program ${APP} is built on.`), h('pre', { class: 'code', tabindex: 0, 'aria-label': 'Setup file' }, compose(v.code))]
      : h('div', { class: 'qr-row' }, h('div', { class: 'qr' }, h('img', { src: v.qr, alt: 'QR code that adds a device', width: 200, height: 200 })),
        h('div', { class: 'qr-side' }, h('p', {}, `Scan this with the phone\u2019s camera, or paste the code into ${APP} on a computer.`), h('code', { class: 'join-code' }, v.code))),
    h('div', { class: 'actions start' }, c), h('p', { class: 'fine' }, `Works once, until ${when(v.expires)}. Anyone who has it can add a device, so don\u2019t post it anywhere.`));
    c.focus({ preventScroll: true });
    say('Code ready');
  };
  first();
  return box;
}
const compose = code => `services:
  burrow:
    image: ghcr.io/xattribution/burrow:latest
    container_name: burrow
    hostname: nas
    restart: unless-stopped
    user: "1000:1000"
    ports:
      - "47823:47823"
    environment:
      BURROW_JOIN: "${code}"
    volumes:
      - ./state:/state
      - ./drop:/drop
      - /path/to/photos:/data/Photos
`;

// apps: where a server's people get the app, and what they type into it
function apps() {
  const box = h('div', {}), host = new URL(S.state.account.url).host, c = btn('Copy address', () => copy(host, c), { cls: 'copy' });
  // all at once: the code below the list would move otherwise
  api('/api/state').catch(() => ({})).then(v => {
    const got = p => (v.connect?.downloads || []).find(d => d.platform === p && /^https:\/\//.test(d.url));
    const list = [['windows', 'Windows'], ['mac', 'Mac'], ['linux', 'Linux'], ['android', 'Android']].map(([p, name]) => [p, name, got(p)]).filter(x => x[2]);
    put(box, list.length > 0 && h('div', { class: 'section' }, list.map(([p, name, d]) => h('a', { class: 'row', href: d.url, rel: 'noopener' }, icon(kindOf(p).icon, 'lead'), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, `${APP} for ${name}`), h('span', { class: 'note num' }, [d.version, d.size].filter(Boolean).join(', '))), icon('download', 'go')))),
      h('ol', { class: 'steps' }, !list.length && h('li', {}, `Install ${APP} on the other device.`), h('li', {}, 'There, choose ', h('b', {}, 'Use my own server'), ' and type ', h('b', {}, host), '.', h('div', { class: 'actions start' }, c)), h('li', {}, 'Sign in as ', h('b', {}, S.state.host.user), ', then approve it here.')), h('h2', {}, 'Or with a code'), joinCode());
  });
  return box;
}

// pairPhone: for the phone app from before there were accounts
function pairPhone(done) {
  const box = h('div', { class: 'join' }), err = errorLine();
  const b = btn('Show QR code', () => busy(b, async () => {
    put(err);
    try {
      const d = await post('/api/devices/pair'), left = h('span', { class: 'num' }), c = btn('Copy link', () => copy(d.link, c), { ic: 'copy', cls: 'copy' });
      put(box, h('div', { class: 'qr-row' }, h('div', { class: 'qr' }, h('img', { src: d.qr, alt: 'QR code that pairs a phone', width: 200, height: 200 })), h('div', { class: 'qr-side' }, h('p', {}, 'In the Burrow app, tap Pair with Burrow and scan this.'), h('p', { class: 'fine' }, 'Works once, for another ', left))), h('div', { class: 'actions start' }, c), err);
      const tick = async () => {
        if (!box.isConnected) { api('/api/devices/pair/' + d.id, { method: 'DELETE' }).catch(() => {}); return; }
        const s = Math.max(0, Math.round(d.expires - Date.now() / 1000));
        left.textContent = `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
        const st = await api('/api/devices/pair/' + d.id).catch(() => ({ status: 'waiting' }));
        if (st.status === 'paired') { done(); toast(`${st.device.name} is paired`); dispatchEvent(new Event('phones-changed')); return; }
        if (st.status === 'expired') { put(box, b, err); fail(err, new Error('That code ran out.')); return; }
        setTimeout(tick, 2000);
      };
      tick();
    } catch (x) { fail(err, x); }
  }), { cls: 'primary big', autofocus: true });
  put(box, b, err);
  return box;
}

export async function addDevice() {
  const known = new Set(devices().map(d => d.id));
  let stop;
  await panel('Add a device', close => {
    const pane = h('div', {});
    const show = v => put(pane, v === 'old' ? pairPhone(close) : v === 'nas' ? joinCode({ nas: true }) : S.state.host ? apps() : [h('ol', { class: 'steps' }, h('li', {}, `Install ${APP} on the other device`, SITE() && [' from ', h('a', { href: new URL(S.state.account.url).origin, target: '_blank', rel: 'noopener' }, SITE())], '.'), h('li', {}, S.state.server?.own ? ['There, choose ', h('b', {}, 'Use my own server'), ' and type ', h('b', {}, S.state.server.address), '. Sign in with the same account, then approve it here.'] : 'Sign in there with the same account, then approve it here.')),
      h('h2', {}, 'Or with a code'), joinCode()]);
    show('any');
    // when the new device appears, say so and get out of the way
    stop = onState(() => { const n = devices().find(d => !known.has(d.id)); if (n) { close(); toast(`${n.name} was added`, 'Show', () => go(href('devices', [n.id]))); } });
    return h('div', { class: 'add' }, segmented('What kind of device', [['any', 'Computer or phone'], ['nas', 'NAS or server'], ...(S.state.host ? [['old', 'Burrow app']] : [])], 'any', show), pane);
  });
  stop?.();
}

// reviewJoin: the person types the digits the new device shows. Opening it is what makes
// the digits appear there.
export async function reviewJoin(j) {
  const k = kindOf(j.kind);
  let stop, approved = false;
  // This stays until it is dismissed: the new device asks whether it was said here, with
  // these digits, and that question is what stops a false device list.
  const done = (close, code) => { const b = btn('Done', () => close(), { cls: 'primary' }); setTimeout(() => b.focus()); return h('div', { class: 'approved' }, icon('check', 'ok'), h('h2', { tabindex: -1 }, 'Approved'), digitsOut(code), h('p', {}, 'Now tap Yes on the new device if it shows the same digits. If it shows others, tap No there.'), h('div', { class: 'actions mid' }, b)); };
  await panel(`Let this ${k.word} join?`, close => {
    const err = errorLine();
    const f = h('input', { class: 'digits', type: 'text', inputmode: 'numeric', autocomplete: 'off', maxlength: 9, placeholder: '000000', 'aria-label': 'The six digits shown on the new device', disabled: true });
    const yes = h('button', { class: 'btn primary', type: 'submit', disabled: true }, h('span', {}, 'Approve'));
    f.addEventListener('input', () => { const d = f.value.replace(/\D/g, '').slice(0, 6); if (d !== f.value) f.value = d; yes.disabled = d.length !== 6; put(err); });
    const form = h('form', { onsubmit: e => {
      e.preventDefault();
      busy(yes, async () => {
        try { await post(`/api/app/joins/${j.id}/approve`, { code: f.value }); approved = true; put(yes.closest('.panel-in, .dialog-in'), done(close, f.value)); say('Approved. Now tap Yes on the new device if it shows the same digits.'); await refresh(); } catch (x) { fail(err, x); f.select(); f.focus(); }
      });
    } },
    h('p', {}, `It will be able to open, change and delete files in every shared folder on all your devices${j.kind === 'nas' ? '.' : ', and add or remove devices.'}`),
    h('p', {}, h('b', {}, 'Only go on if this device is yours and in front of you.')),
    h('label', { class: 'field' }, h('span', {}, 'Type the six digits it shows'), f), err,
    h('p', { class: 'fine num' }, `Asked ${when(j.created)}${j.ip ? ` from ${j.ip}` : ''}`),
    h('div', { class: 'actions' }, btn('Don\u2019t allow', async () => { try { await api('/api/app/joins/' + j.id, { method: 'DELETE' }); await refresh(); close(); toast('The device wasn\u2019t added'); } catch (x) { fail(err, x); } }, { cls: 'danger' }), yes));
    post(`/api/app/joins/${j.id}/open`).then(() => { f.disabled = false; f.focus(); }, x => fail(err, x));
    stop = onState(() => { if (!(S.state.joins || []).some(x => x.id === j.id) && !approved && !f.value) { close(); toast('That device stopped asking'); } });
    return form;
  }, { cls: 'narrow', keep: true });
  stop?.();
}
