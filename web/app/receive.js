// A link with which other people send files here, into the folder that is chosen for it.
import { h, put, busy, post, peerURL, errorLine, fail, say, field, segmented, icon } from './util.js';
import { nameOf } from './state.js';
import { panel } from './side.js';
import { folderField, usedLast, remember } from './choose.js';
import { options, linkView } from './share.js';

const SORT = [['', 'No'], ['sender', 'By sender'], ['day', 'By day']];

export function receive({ dev, path, like } = {}) {
  let to = path ? { dev, path } : usedLast();
  return panel('Receive files', close => {
    const box = h('div', { class: 'share' }), err = errorLine();
    let sort = like?.sort || '';
    const name = h('input', { type: 'text', placeholder: 'Photos from Mom', autocomplete: 'off', maxlength: 100, value: like?.label || '', autofocus: true });
    const o = options({ ends: 168, receive: true });
    const go = h('button', { class: 'btn primary big', type: 'submit' }, icon('link'), h('span', {}, 'Make link'));
    put(box, h('form', { onsubmit: e => {
      e.preventDefault();
      if (!to) { fail(err, 'Choose the folder first.'); return; }
      busy(go, async () => {
        put(err);
        try {
          const s = await post(peerURL(to.dev, 'shares'), { mode: 'receive', path: to.path, label: name.value.trim(), sort, ...o.read() });
          remember(to); say('Link made');
          dispatchEvent(new Event('links-changed'));
          put(box, linkView(to.dev, s, { onoff: () => close() }));
          box.querySelector('.copy')?.focus();
        } catch (x) { fail(err, x.away ? new Error(`${nameOf(to.dev)} didn\u2019t answer.`) : x); }
      });
    } },
    field('Name', name),
    h('div', { class: 'field' }, h('span', {}, 'Save in'), folderField(to, x => { to = x; })),
    h('div', { class: 'field' }, h('span', {}, 'Sort into folders'), segmented('Sort into folders', SORT, sort, v => { sort = v; })),
    o.el, err, h('div', { class: 'actions foot' }, go)));
    return box;
  });
}
