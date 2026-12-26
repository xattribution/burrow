// Settings, Tailscale: this server as a machine in its owner's Tailscale network.
import { h, put, btn, busy, api, post, row, section, errorLine, fail, copy, confirm } from './util.js';

const AT = '/api/app/tailscale';
const SETTLED = ['off', 'on', 'lost', 'refused'];
export const day = t => new Date(t * 1000).toLocaleDateString(undefined, { year: 'numeric', month: 'long', day: 'numeric' });
const page = (v, label, main) => h('a', { class: 'btn' + (main ? ' primary' : ''), href: v.page, target: '_blank', rel: 'noopener' }, label);

const OPEN = 'You have this server open at its Tailscale address. That stops working.';
const leaving = what => (what === 'off' ? confirm({ title: 'Turn off Tailscale?', text: OPEN, action: 'Turn off' }) : confirm({ title: 'Remove from Tailscale?', text: OPEN, action: 'Remove' }));

// tailValue is the line under its name in the list of settings
export const tailValue = v => ({ off: 'Off', on: v.address?.slice(8), signin: 'Waiting for you to sign in', refused: 'Not connected', approve: 'Waiting for approval', https: 'On for your devices', lost: 'No longer connected' }[v.state] || 'Connecting');

export function tailPage(v, tell) {
  const box = h('div', {}), err = errorLine();
  let timer = 0;
  const show = to => {
    const was = v;
    v = to;
    if (JSON.stringify(was) !== JSON.stringify(v)) { tell(v); draw(); }
    clearTimeout(timer);
    if (!SETTLED.includes(v.state)) timer = setTimeout(read, 1500);
    else if (v.until) timer = setTimeout(read, 10000); // whether key expiry was turned off since
  };
  const read = () => box.isConnected && api(AT).then(show, () => { timer = setTimeout(read, 5000); });
  const act = (what, label, attrs) => btn(label, e => busy(e.currentTarget, async () => {
    put(err);
    if (v.here && what !== 'connect' && !await leaving(what)) return;
    try {
      show(await post(AT, { do: what }));
      if (what === 'connect' && v.state === 'signin') window.open(v.page, '_blank', 'noopener');
    } catch (x) { fail(err, x); }
  }), attrs);
  const main = { cls: 'primary' }, off = () => act('off', 'Turn off'), stop = () => (v.joined ? off() : act('cancel', 'Cancel')), tailscale = () => page(v, 'Open Tailscale', v.state !== 'off');

  // Tailscale signs a machine out after a while unless that is turned off for it there
  const ends = () => v.until && h('div', { class: 'row wrap' }, h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, `Tailscale signs this server out on ${day(v.until)}`), h('span', { class: 'note' }, `To prevent that, turn off key expiry for it there. ${v.opens || ''}`)),
    h('a', { class: 'btn', href: v.machine, target: '_blank', rel: 'noopener' }, 'Open in Tailscale'));

  // what each state says, and what can be done about it
  const LOOK = {
    off: () => [row(v.joined ? 'Off' : 'Not connected', act('connect', v.joined ? 'Turn on' : 'Connect', main), { note: v.note }), v.page && tailscale()],
    signin: () => [row('Waiting for you to sign in to Tailscale'), tailscale(), stop()],
    refused: () => [row('Not connected', act('connect', 'Connect', main), { note: v.note })],
    approve: () => [row('Waiting for approval in Tailscale'), tailscale(), stop()],
    https: () => [[row('On for your devices', null, { note: v.note || 'For browsers too, turn on MagicDNS and HTTPS Certificates in Tailscale' }), ends()], tailscale(), off()],
    on: () => { const c = btn('Copy', () => copy(v.address, c), { ic: 'copy', cls: 'copy', 'aria-label': 'Copy the address' }); return [[row(h('span', { class: 'mono' }, v.address.slice(8)), c, { note: v.note }), row('On', off()), ends()]]; },
    lost: () => [row(v.ended ? `Tailscale signed this server out on ${day(v.ended)}` : 'No longer in your Tailscale network', act('connect', 'Connect', main), { note: v.ended ? v.opens : 'It was removed there, or its sign-in ran out' }), off()],
  };
  function draw() {
    const [rows, ...acts] = LOOK[v.state]?.() || [row(v.state === 'cert' ? 'Getting a certificate' : 'Connecting', stop(), { note: v.note })];
    if (v.joined && v.state !== 'lost') acts.push(act('remove', 'Remove from Tailscale', { cls: 'danger' }));
    put(box, section('', rows), err, acts.some(Boolean) && h('div', { class: 'actions start' }, acts));
  }
  draw();
  setTimeout(read);
  return box;
}
