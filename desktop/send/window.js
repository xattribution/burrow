// The window of the sending program. It draws what the program says (ui.go) and says
// which button was pressed. The program knows the files; this page never does.
(() => {
  const main = document.getElementById('main'), live = document.getElementById('live');
  const ICONS = { check: 'M4.5 10.5l3.6 3.6 7.4-8.2', warn: 'M10 3.2L18 16.8H2zM10 8.4v3.6m0 2.2v.1', x: 'M5.5 5.5l9 9m0-9l-9 9', file: 'M5 17V3h6.5L15 6.5V17zM11.5 3v3.5H15', folder: 'M2.8 15.2V5.6c0-.6.4-1 1-1h4l1.8 2h6.6c.6 0 1 .4 1 1v7.6c0 .6-.4 1-1 1H3.8c-.6 0-1-.4-1-1z', up: 'M10 12.5v-9M6.2 7.1L10 3.3l3.8 3.8M4 16.5h12' };
  function icon(n, cls = '') {
    const s = document.createElementNS('http://www.w3.org/2000/svg', 'svg'), p = document.createElementNS('http://www.w3.org/2000/svg', 'path');
    s.setAttribute('class', 'i ' + cls); s.setAttribute('viewBox', '0 0 20 20'); s.setAttribute('aria-hidden', 'true'); p.setAttribute('d', ICONS[n]); s.append(p);
    return s;
  }
  function h(tag, attrs, ...kids) {
    const el = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) if (v != null && v !== false) { if (k.startsWith('on')) el.addEventListener(k.slice(2), v); else el.setAttribute(k, v === true ? '' : v); }
    for (const c of kids.flat(9)) if (c != null && c !== false) el.append(c);
    return el;
  }
  const put = (el, ...kids) => el.replaceChildren(...kids.flat(9).filter(c => c != null && c !== false));
  const btn = (text, onclick, cls = '') => h('button', { type: 'button', class: 'btn ' + cls, onclick }, text);

  let v = null, drawn = '', typing = '', name = null, changing = false, problem = '', about = '';
  async function ask(method, path) {
    const r = await (await fetch(path, { method })).json();
    v = r.view;
    return r.problem;
  }
  const act = (what, arg = '') => async () => {
    problem = await ask('POST', `/do/${what}?v=${encodeURIComponent(arg)}`).catch(() => ''); about = what; draw();
    if (problem && !v.code) document.getElementById('code')?.focus();
  };

  async function typed(e) {
    typing = e.target.value;
    // only a whole code is taken while someone is still typing; the rest is said on leaving the field
    const bad = await ask('POST', '/do/code?v=' + encodeURIComponent(typing));
    about = 'code'; problem = bad && e.type !== 'input' ? bad : '';
    if (!bad && v.code) { typing = ''; changing = false; live.textContent = 'The code is right.'; }
    draw();
  }
  const err = on => problem && (on ? about === 'code' : about !== 'code') && h('p', { class: 'err', role: 'alert' }, icon('warn'), h('span', {}, problem));

  function form() {
    const need = !v.code || changing;
    const field = h('input', { type: 'text', id: 'code', autocomplete: 'off', autocapitalize: 'characters', spellcheck: 'false', placeholder: 'BS-', oninput: typed, onchange: typed, 'aria-invalid': problem && about === 'code' ? 'true' : null });
    field.value = typing;
    const who = h('input', { type: 'text', id: 'who', maxlength: 60, autocomplete: 'off', oninput: () => { name = who.value; } });
    who.value = name ?? v.who; // what is being typed outlives a new drawing
    const n = v.picks.length;
    return [
      h('h1', { tabindex: -1 }, 'Send files'),
      v.last && h('section', { class: 'box' }, h('p', {}, h('strong', {}, `${v.last} isn\u2019t all sent yet.`), ' It goes on where it stopped.'), h('div', { class: 'acts' }, btn('Go on', async () => { await act('last')(); await act('start')(); }, 'main'), btn('Forget it', act('forget')))),
      h('section', { class: 'box' },
        need ? h('label', { class: 'field' }, h('span', {}, 'The code or link you were given'), field)
          : h('div', { class: 'field' }, h('span', {}, 'Goes to'), h('div', { class: 'code' }, icon('check', 'ok'), h('code', {}, v.code.replace(/@.*/, '')), btn('Change', () => { changing = true; draw(); document.getElementById('code').focus(); }))),
        err(true),
        h('div', { class: 'zone' + (n ? ' small' : '') }, !n && icon('up'), h('p', {}, n ? 'Drop more here' : 'Drop files or folders here'), h('div', { class: 'acts' }, btn('Choose files', act('files')), btn('Choose a folder', act('folder')))),
        n > 0 && h('ul', { class: 'picks' }, v.picks.map((p, i) => h('li', {}, icon(p.dir ? 'folder' : 'file'), h('span', { title: p.path }, p.name), h('button', { type: 'button', class: 'x', 'aria-label': `Leave out ${p.name}`, onclick: act('drop', i) }, icon('x'))))),
        h('label', { class: 'field' }, h('span', {}, 'Your name, so they know who it\u2019s from'), who),
        err(false),
        h('button', { type: 'button', class: 'btn main big', id: 'go', disabled: !n || !v.code, onclick: async () => { await act('who', who.value)(); await act('start')(); } }, 'Send')),
      h('p', { class: 'fine foot' }, 'Only the person who gave you the code can read what you send.')];
  }
  function run() {
    const r = v.run, ok = r.phase === 'done';
    return [
      h('h1', { tabindex: -1 }, r.title),
      v.ask && h('section', { class: 'box', role: 'alertdialog', 'aria-label': 'Close?' }, h('p', {}, h('strong', {}, 'It isn\u2019t all sent yet.'), ' If you close this, start it again later: it goes on where it stopped.'), h('div', { class: 'acts' }, btn('Keep sending', act('stay'), 'main'), btn('Stop and close', act('leave')))),
      h('section', { class: 'box' },
        !r.ended && r.note && h('p', {}, r.note),
        !r.ended && h('progress', { 'aria-label': 'How much is sent' }),
        r.ended ? h('p', { class: ok && !r.failed_count ? 'head ok' : '' }, ok && !r.failed_count && icon('check'), h('strong', {}, r.detail)) : h('p', { class: 'num', id: 'detail' }),
        !r.ended && h('p', { class: 'fine num', id: 'count' }), !r.ended && h('p', { class: 'fine', id: 'way' }),
        ok && h('p', {}, 'You can close this window, and delete the program if you don\u2019t need it again.'),
        r.ended && r.failed_count > 0 && h('ul', { class: 'bad-list' }, r.failed.map(f => h('li', {}, h('b', {}, f.path), h('span', {}, f.why))), r.failed_count > r.failed.length && h('li', {}, `and ${r.failed_count - r.failed.length} more`)),
        !r.ended && h('p', { class: 'fine' }, 'Your computer stays awake until everything is there.'),
        h('div', { class: 'acts' }, !r.ended && r.paused !== 'there' && btn(r.paused ? 'Go on' : 'Pause', act(r.paused ? 'resume' : 'pause')), !r.ended && btn('Stop', act('stop')),
          r.ended && !ok && btn('Try again', act('start'), 'main'), ok && r.failed_count > 0 && btn('Try those again', act('start'), 'main'), r.ended && btn(ok ? 'Send more' : 'Back', act('more')), ok && btn('Close', act('leave'))))];
  }
  function draw() {
    const r = v.run, key = JSON.stringify(r ? ['run', r.title, r.ended, r.paused, r.note, r.failed_count, v.ask, r.ended && r.detail] : ['form', v.code, changing, v.picks, v.last, problem]);
    if (key !== drawn) {
      const old = document.activeElement, was = old?.id, at = [old?.selectionStart, old?.selectionEnd], from = drawn && JSON.parse(drawn);
      drawn = key;
      put(main, r ? run() : form());
      const again = was && document.getElementById(was);
      if (again) { again.focus(); if (at[0] != null) again.setSelectionRange(...at); } else if (from && (from[0] !== (r ? 'run' : 'form') || from[1] !== r?.title)) main.querySelector('h1').focus({ preventScroll: true });
      if (r && from?.[1] !== r.title) live.textContent = r.title;
    }
    if (!r || r.ended) return;
    const bar = main.querySelector('progress');
    if (r.phase === 'sending') { bar.max = r.bytes || 1; bar.value = r.bytes_done; } else bar.removeAttribute('value');
    for (const [id, t] of [['detail', r.detail || 'Looking for the other computer'], ['count', r.count], ['way', r.way && `Goes ${r.way}`]]) { const el = document.getElementById(id); if (el.textContent !== t) el.textContent = t; }
  }
  // what the program does by itself, and files dropped on the window
  (async function watch() {
    for (;;) {
      try { await ask('GET', '/view'); draw(); } catch { /* it is closing */ }
      await new Promise(ok => setTimeout(ok, 400));
    }
  })();
  addEventListener('contextmenu', e => { if (!e.target.closest('input, code')) e.preventDefault(); });
})();
