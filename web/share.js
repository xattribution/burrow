// File-drop page: drag and drop, and uploads that survive a dropped connection.
// Each file goes up in chunks. Burrow keeps what arrived, so after a break (or a
// reload, once the same file is chosen again) it carries on from there. The form
// still works without JS.
(() => {
  const form = document.getElementById('drop');
  if (!form) return;
  const input = document.getElementById('files');
  const zone = form.querySelector('.zone');
  const queue = document.getElementById('queue');
  const send = document.getElementById('send');
  const note = document.getElementById('up-note');
  const max = Number(form.dataset.max || 0);
  let chunk = 32 << 20;
  const STALL = 45000; // no progress for this long: start the chunk again
  let files = [];
  let sending = false, paused = false, xhr = null, wake = null;

  const fmt = n => n < 1024 ? n + ' B' : n < 1 << 20 ? (n / 1024).toFixed(1) + ' KB' : n < 1 << 30 ? (n / 1048576).toFixed(1) + ' MB' : (n / 1073741824).toFixed(2) + ' GB';
  const pct = (n, f) => (f.size ? Math.floor(n / f.size * 100) : 100) + '%';
  const url = (action, q) => form.action + '-' + action + (q ? '?' + new URLSearchParams(q) : '');

  // unfinished uploads, by file; storage can be blocked, then only this page resumes
  const key = f => ['burrow-up', form.action, f.name, f.size, f.lastModified].join('|');
  const mem = new Map();
  const recall = f => { try { return localStorage.getItem(key(f)) || mem.get(key(f)); } catch { return mem.get(key(f)); } };
  const remember = (f, id) => {
    if (id) mem.set(key(f), id); else mem.delete(key(f));
    try { if (id) localStorage.setItem(key(f), id); else localStorage.removeItem(key(f)); } catch { /* blocked */ }
  };

  const say = (f, text, cls) => { f._size.textContent = text; f._size.className = cls || 'muted num'; };

  function choose(list) {
    if (sending) return;
    files = [...list];
    queue.textContent = '';
    note.hidden = true;
    files.forEach(f => {
      const li = document.createElement('li');
      const name = document.createElement('span');
      name.textContent = f.name;
      const bar = document.createElement('progress');
      bar.max = 1; bar.value = 0;
      f._size = document.createElement('span');
      f._bar = bar;
      if (f._folder) say(f, 'a folder, not sent: open it and choose the files in it', 'err');
      else if (max && f.size > max) say(f, 'too large', 'err');
      else say(f, fmt(f.size) + (recall(f) ? ', will resume' : ''));
      li.append(name, f._size, bar);
      queue.append(li);
    });
    send.textContent = 'Send files';
  }

  input.addEventListener('change', () => choose(input.files));
  ['dragenter', 'dragover'].forEach(t => zone.addEventListener(t, e => { e.preventDefault(); zone.classList.add('over'); }));
  ['dragleave', 'drop'].forEach(t => zone.addEventListener(t, e => { e.preventDefault(); zone.classList.remove('over'); }));
  // a dropped folder is in the list too, looking like a small or empty file
  zone.addEventListener('drop', e => choose([...e.dataTransfer.items].filter(i => i.kind === 'file').map(i => {
    const f = i.getAsFile(), en = i.webkitGetAsEntry && i.webkitGetAsEntry();
    if (f && en && en.isDirectory) f._folder = true;
    return f;
  }).filter(Boolean)));

  // resolves to { status, d }; status 0 is a lost connection, d is null for a page that isn't JSON
  function request(method, u, body, onprogress) {
    return new Promise(res => {
      const x = xhr = new XMLHttpRequest();
      let timer;
      const alive = () => { clearTimeout(timer); timer = setTimeout(() => x.abort(), STALL); };
      const end = () => {
        clearTimeout(timer);
        if (xhr === x) xhr = null;
        let d = null;
        try { d = JSON.parse(x.responseText); } catch { /* an HTML page */ }
        res({ status: x.status, d });
      };
      x.open(method, u);
      x.setRequestHeader('Accept', 'application/json');
      if (typeof body === 'string') x.setRequestHeader('Content-Type', 'application/json');
      x.upload.onprogress = e => { alive(); if (onprogress) onprogress(e.loaded); };
      x.onloadend = end;
      alive();
      x.send(body);
    });
  }

  // waits, but no longer than it takes for the connection to come back or a tap on Pause
  let hurry = null;
  const wait = ms => new Promise(res => { const t = setTimeout(res, ms); hurry = () => { clearTimeout(t); res(); }; });
  window.addEventListener('online', () => hurry && hurry());

  const lost = s => s === 0 || s === 408 || s === 429 || (s >= 500 && s !== 507);

  // sends one file; true when it is in place, false when paused, throws a message to show
  async function sendFile(f) {
    await (f.size ? f.slice(0, 1) : f).arrayBuffer().catch(() => { throw new Error('can\u2019t read this file, not sent'); });
    let id = recall(f), off = 0, ask = !!id, tries = 0, restarts = 0;
    for (;;) {
      if (paused) { say(f, 'paused'); return false; }
      let r;
      if (!id) r = await request('POST', url('start'), JSON.stringify({ name: f.name, size: f.size }));
      else if (ask) r = await request('GET', url('state', { u: id }));
      else {
        const from = off;
        r = await request('PUT', url('part', { u: id, offset: from }), f.slice(from, from + chunk), n => {
          const at = Math.min(from + n, f.size);
          f._bar.value = f.size ? at / f.size : 1;
          say(f, pct(at, f) + ' of ' + fmt(f.size));
        });
      }
      const { status, d } = r;
      if (status === 200 && d && d.id) {
        if (!id) remember(f, d.id);
        if (d.offset > off) tries = 0;
        id = d.id; off = d.offset; ask = false;
        f._bar.value = f.size ? off / f.size : 1;
        if (d.done) { remember(f, null); return true; }
        continue;
      }
      if (paused) { ask = !!id; continue; }
      if (status === 409 && d) { off = d.offset; continue; }
      if (status === 404 && d && id && restarts++ < 2) { remember(f, null); id = null; off = 0; ask = false; continue; } // Burrow let it go: from the start
      if (status === 401) throw new Error('reload and enter the password to go on');
      if (status === 404 || status === 410) throw new Error('this link stopped working');
      if (status === 413 && !d && chunk > 1 << 19) { chunk >>= 2; continue; } // a proxy in between takes only small requests
      if (!status && tries > 1) await f.slice(off, off + 1).arrayBuffer().catch(() => { throw new Error('can\u2019t read this file any more, choose it again'); });
      // a broken chunk answers 400 when the answer still gets through
      if (!lost(status) && !(status === 400 && id && tries < 5)) throw new Error((d && d.error) || 'failed (' + status + ')');
      ask = !!id;
      tries++;
      say(f, 'reconnecting');
      await wait(Math.min(1000 * 2 ** (tries - 1), 15000));
    }
  }

  const holdScreen = async on => {
    try {
      if (on && !wake && navigator.wakeLock) wake = await navigator.wakeLock.request('screen');
      if (!on && wake) { await wake.release(); wake = null; }
    } catch { wake = null; }
  };
  document.addEventListener('visibilitychange', () => {
    if (!sending || document.hidden) return;
    wake = null; holdScreen(true); // the browser drops it when the page is hidden
    if (hurry) hurry();
  });
  window.addEventListener('beforeunload', e => { if (sending) e.preventDefault(); });

  form.addEventListener('submit', async e => {
    e.preventDefault();
    if (sending) { // the button is Pause
      paused = true;
      send.disabled = true;
      if (xhr) xhr.abort();
      if (hurry) hurry();
      return;
    }
    const refused = f => f._folder || (max && f.size > max);
    const todo = files.filter(f => f._size.className !== 'done' && !refused(f));
    if (!todo.length) { input.click(); return; }
    sending = true; paused = false;
    input.disabled = true;
    send.textContent = 'Pause';
    note.textContent = 'Keep this page open. If it closes, choose the same files again and they carry on from where they stopped.';
    note.hidden = false;
    holdScreen(true);
    let sent = 0;
    for (const f of todo) {
      if (paused) break;
      try {
        if (!await sendFile(f)) break;
        f._bar.value = 1;
        say(f, 'sent', 'done');
        sent++;
      } catch (x) { say(f, x.message, 'err'); }
    }
    sending = false;
    holdScreen(false);
    input.disabled = false;
    send.disabled = false;
    const all = sent === todo.length;
    send.textContent = all ? 'Send more files' : paused ? 'Resume' : 'Retry';
    note.hidden = all;
    if (all) input.value = '';
    if (form.dataset.reload && all && !files.some(refused)) setTimeout(() => location.reload(), 600);
  });
})();
