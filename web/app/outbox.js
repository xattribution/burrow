// Edits made in the Burrow drive that the other device doesn't have yet, and what can
// be done with the ones it won't take.
import { h, put, btn, busy, api, post, dialog, confirm, errorLine, fail, icon, size, when, base, toast, plural, loading, $ } from './util.js';
import { onState } from './state.js';

const place = p => { const [dev, ...rest] = p.split('/'); return { dev, dir: rest.slice(0, -1).join(' / ') }; };

export async function outbox() {
  let stop, timer, live = true;
  await dialog('Changes from the drive', close => {
    const list = h('div', { class: 'outbox' }, loading()), err = errorLine();
    let key = '';
    async function read() {
      let all;
      try { all = await api('/api/app/drive/outbox'); } catch (x) { if (live) { fail(err, x); if (!key) put(list); } return; }
      if (!live) return;
      put(err);
      const k = JSON.stringify(all.map(o => [o.id, o.state, o.error]));
      if (k === key) { for (const o of all) { const p = $(`[data-id="${CSS.escape(o.id)}"] progress`, list); if (p) p.value = o.sent; } return; }
      key = k;
      const bad = all.filter(o => o.state === 'failed'), going = all.filter(o => o.state !== 'failed');
      put(list, !all.length && h('p', {}, 'Everything is saved on the other devices.'),
        bad.length > 0 && [h('h3', {}, 'Couldn\u2019t be saved'), h('ul', {}, bad.map(item))], going.length > 0 && [h('h3', {}, 'Still to send'), h('ul', {}, going.map(item))]);
    }
    function item(o) {
      const { dev, dir } = place(o.path), name = base(o.path), e2 = errorLine();
      const act = (label, action, opts, ask, done) => {
        const b = btn(label, async () => {
          if (ask && !await confirm(ask)) return;
          await busy(b, async () => { try { await post(`/api/app/drive/outbox/${encodeURIComponent(o.id)}`, { action }); if (done) toast(done); key = '-'; await read(); } catch (x) { fail(e2, x); } });
        }, { 'aria-label': `${label}: ${name}`, ...opts });
        return b;
      };
      const failed = o.state === 'failed';
      return h('li', { 'data-id': o.id },
        h('b', {}, name), h('span', { class: 'note num' }, `${dev}${dir ? ` / ${dir}` : ''}. ${size(o.size)}, changed ${when(o.mtime / 1000)}`),
        failed ? h('p', { class: 'err' }, icon('warn'), h('span', {}, `${o.error || 'It couldn\u2019t be saved'}.`.replace('..', '.')))
          : h('span', { class: 'note' }, { writing: 'Still being written by another program', sending: 'Sending', waiting: `Waiting for ${dev}` }[o.state] || o.state),
        o.state === 'sending' && h('progress', { max: o.size || 1, value: o.sent, 'aria-label': `${name} progress` }), e2,
        o.state !== 'writing' && h('div', { class: 'actions start' }, failed && act('Try again', 'retry', { ic: 'retry' }),
          act('Save to Downloads', 'save', { ic: 'download' }, null, `${name} is in Downloads`),
          act('Discard', 'discard', { ic: 'trash', cls: 'danger' }, { title: `Discard ${name}?`, text: `The change you made to it is lost for good. What ${dev} has stays as it is.`, action: 'Discard change' })));
    }
    read();
    stop = onState(read);
    timer = setInterval(read, 2000);
    return h('div', {}, list, err, h('div', { class: 'actions' }, btn('Close', () => close(), { cls: 'primary' })));
  }, { onclose: () => { live = false; stop?.(); clearInterval(timer); } });
}
export const outboxWords = d => ({ pending: `${plural(d.pending, 'change')} still to send`, failed: `${plural(d.failed, 'change')} couldn\u2019t be saved on the other device` });
