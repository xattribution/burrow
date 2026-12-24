// The page behind https://<server>/send#<code>. It offers the program that sends, already
// told the code, and can send from the browser where the receiving device can be reached
// by one. The code stays in this browser: the server only learns a handle made from it.
(() => {
  const main = document.getElementById('main'), NAME = main.dataset.name, HERE = 'here' in main.dataset;
  const programs = [...main.querySelectorAll('data')].map(d => ({ file: d.value, system: d.dataset.system, size: +d.dataset.size }));
  const UNIT = 2 << 20, END = 64 << 10, PACK = 4 << 20, PACKED = 200, STREAMS = 5; // a browser opens six connections; one is for news

  // ---- small things ----
  const ICONS = { check: 'M4.5 10.5l3.6 3.6 7.4-8.2', warn: 'M10 3.2L18 16.8H2zM10 8.4v3.6m0 2.2v.1', x: 'M5.5 5.5l9 9m0-9l-9 9', file: 'M5 17V3h6.5L15 6.5V17zM11.5 3v3.5H15', folder: 'M2.8 15.2V5.6c0-.6.4-1 1-1h4l1.8 2h6.6c.6 0 1 .4 1 1v7.6c0 .6-.4 1-1 1H3.8c-.6 0-1-.4-1-1z', down: 'M10 3.5v9m-3.8-3.6L10 12.7l3.8-3.8M4 16.5h12', up: 'M10 12.5v-9M6.2 7.1L10 3.3l3.8 3.8M4 16.5h12' };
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
  const btn = (text, onclick, cls = '') => h('button', { type: 'button', class: 'btn ' + cls, onclick }, text);
  const put = (el, ...kids) => el.replaceChildren(...kids.flat(9).filter(c => c != null && c !== false));
  const say = t => { document.getElementById('live').textContent = t; };
  const plural = (n, one) => `${n.toLocaleString('en-US')} ${one}${n === 1 ? '' : 's'}`;
  function size(n) {
    if (n < 1000) return plural(Math.round(n), 'byte');
    const u = ['KB', 'MB', 'GB', 'TB']; let i = -1;
    do { n /= 1024; i++; } while (n >= 999.5 && i < 3);
    return (n >= 99.5 || !i ? n.toFixed(0) : n.toFixed(1)) + ' ' + u[i];
  }
  const left = s => (s < 60 ? 'less than a minute' : s < 7200 ? `about ${plural(Math.round(s / 60), 'minute')}` : s < 172800 ? `about ${plural(Math.round(s / 3600), 'hour')}` : `about ${plural(Math.round(s / 86400), 'day')}`);
  const sleep = ms => new Promise(ok => setTimeout(ok, ms));

  // SHA-256: the browser's own where it has one, which is only over https
  const K = [], H0 = [];
  for (let n = 2; K.length < 64; n++) {
    let prime = true;
    for (let i = 2; i * i <= n; i++) if (n % i === 0) { prime = false; break; }
    if (!prime) continue;
    const frac = x => ((x - Math.floor(x)) * 2 ** 32) | 0;
    if (H0.length < 8) H0.push(frac(Math.sqrt(n)));
    K.push(frac(Math.cbrt(n)));
  }
  const KK = new Int32Array(K), W = new Int32Array(64);
  function slowSum(b) {
    const s = Int32Array.from(H0), full = b.length - b.length % 64;
    const tail = new Uint8Array(b.length % 64 < 56 ? 64 : 128);
    tail.set(b.subarray(full)); tail[b.length % 64] = 128;
    const tv = new DataView(tail.buffer);
    tv.setUint32(tail.length - 8, Math.floor(b.length / 2 ** 29)); tv.setUint32(tail.length - 4, b.length * 8 >>> 0);
    const run = (v, len) => {
      for (let at = 0; at < len; at += 64) {
        for (let i = 0; i < 16; i++) W[i] = v.getInt32(at + i * 4);
        for (let i = 16; i < 64; i++) {
          const x = W[i - 15], y = W[i - 2];
          W[i] = (W[i - 16] + W[i - 7] + ((x >>> 7 | x << 25) ^ (x >>> 18 | x << 14) ^ x >>> 3) + ((y >>> 17 | y << 15) ^ (y >>> 19 | y << 13) ^ y >>> 10)) | 0;
        }
        let [a, b1, c, d, e, f, g, k] = s;
        for (let i = 0; i < 64; i++) {
          const t = (k + ((e >>> 6 | e << 26) ^ (e >>> 11 | e << 21) ^ (e >>> 25 | e << 7)) + (e & f ^ ~e & g) + KK[i] + W[i]) | 0;
          const u = (((a >>> 2 | a << 30) ^ (a >>> 13 | a << 19) ^ (a >>> 22 | a << 10)) + (a & b1 ^ a & c ^ b1 & c)) | 0;
          k = g; g = f; f = e; e = (d + t) | 0; d = c; c = b1; b1 = a; a = (t + u) | 0;
        }
        s[0] += a; s[1] += b1; s[2] += c; s[3] += d; s[4] += e; s[5] += f; s[6] += g; s[7] += k;
      }
    };
    run(new DataView(b.buffer, b.byteOffset, full), full); run(tv, tail.length);
    const out = new DataView(new ArrayBuffer(32));
    s.forEach((x, i) => out.setInt32(i * 4, x));
    return new Uint8Array(out.buffer);
  }
  const sum = async b => (crypto.subtle ? new Uint8Array(await crypto.subtle.digest('SHA-256', b)) : slowSum(b));
  const hex = b => [...b].map(x => x.toString(16).padStart(2, '0')).join('');
  const bytes = s => new TextEncoder().encode(s);
  const join = (...a) => { const out = new Uint8Array(a.reduce((n, x) => n + x.length, 0)); let at = 0; for (const x of a) { out.set(x, at); at += x.length; } return out; };

  // the code: BS- and 24 characters without I, L, O and U; the last byte checks the others
  async function parse(text) {
    try { text = decodeURIComponent(text); } catch { /* as it is */ }
    const m = /\bBS((?:[ -]*[0-9A-Z]){24})(?![0-9A-Z])/i.exec(text);
    if (!m) return null;
    const s = m[1].toUpperCase().replace(/[ -]/g, '').replace(/[IL]/g, '1').replace(/O/g, '0'), b = new Uint8Array(15);
    for (let i = 0; i < 24; i++) {
      const v = '0123456789ABCDEFGHJKMNPQRSTVWXYZ'.indexOf(s[i]);
      if (v < 0) return null;
      for (let k = 0; k < 5; k++) if (v >> (4 - k) & 1) b[(i * 5 + k) >> 3] |= 128 >> ((i * 5 + k) & 7);
    }
    const secret = b.subarray(0, 14), of = async what => sum(join(bytes(what), secret));
    if ((await of('burrow-v1 receive check'))[0] !== b[14]) return null;
    return { text: 'BS-' + s.match(/.{4}/g).join('-'), handle: hex((await of('burrow-v1 receive handle')).subarray(0, 16)), key: btoa(String.fromCharCode(...await of('burrow-v1 receive page'))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '') };
  }

  // ---- the page ----
  let code = null, seen = 0, timer;
  const agent = navigator.userAgent, phone = /Android|iPhone|iPad|Mobile/i.test(agent) || (/Macintosh/.test(agent) && navigator.maxTouchPoints > 1);
  const system = phone ? '' : /Windows/i.test(agent) ? 'windows' : /Mac/i.test(agent) ? 'mac' : /Linux|X11/i.test(agent) ? 'linux' : '';
  const withServer = () => `${code.text}@${location.protocol === 'https:' ? location.host : location.origin}`;
  const find = s => programs.find(p => p.system === s);

  function copyButton(text, label) {
    const b = btn(label, async () => {
      let ok = true;
      try { await navigator.clipboard.writeText(text); } catch {
        const t = h('textarea', { class: 'sr' }); t.value = text; document.body.append(t); t.select(); ok = document.execCommand('copy'); t.remove(); b.focus();
      }
      b.textContent = ok ? 'Copied' : 'Select it to copy'; say(b.textContent);
      setTimeout(() => { b.textContent = label; }, 1600);
    });
    return b;
  }
  const copyRow = (text, label) => h('div', { class: 'code' }, h('code', {}, text), copyButton(text, label));

  // The program gets the code in its file name, so nobody has to paste it. A file name
  // can't have a colon, and http addresses are only for tests.
  function link(p, cls = 'main big') {
    const name = p.system === 'windows' && location.protocol === 'https:' ? `${NAME} Send ${withServer().replace(':', '+')}.exe` : p.file;
    return h('a', { class: 'btn ' + cls, href: '/send/get/' + p.file, download: name }, icon('down'), `Download for ${{ windows: 'Windows', mac: 'Mac' }[p.system]}`);
  }
  const line = () => `curl -fLo ${main.dataset.base} ${location.origin}/send/get/${main.dataset.base}-$(uname -s)-$(uname -m) && chmod +x ${main.dataset.base} && ./${main.dataset.base} '${withServer()}'`;

  function windowsSteps() {
    const p = find('windows'), named = location.protocol === 'https:';
    return h('ol', { class: 'steps' },
      h('li', {}, h('div', {}, link(p), h('p', { class: 'fine' }, `One file, ${size(p.size)}. Nothing gets installed.`))),
      h('li', {}, h('div', {}, h('p', {}, h('b', {}, 'Open it'), ' from your downloads.'), h('p', { class: 'fine' }, 'If Windows says it protected your PC, choose More info, then Run anyway.'))),
      h('li', {}, h('div', {}, h('p', {}, h('b', {}, 'Drop your files or folders'), ' into its window and choose Send.'), named ? h('p', { class: 'fine' }, 'It already knows where they go.') : copyRow(withServer(), 'Copy code'))));
  }
  function macSteps() {
    const p = find('mac');
    return h('ol', { class: 'steps' },
      h('li', {}, h('div', {}, link(p), h('p', { class: 'fine' }, `${size(p.size)}. Nothing gets installed.`))),
      h('li', {}, h('div', {}, h('p', {}, h('b', {}, 'Open the download'), `, then ${NAME} Send in it, and paste this code:`), copyRow(withServer(), 'Copy code'))),
      h('li', {}, h('div', {}, h('p', {}, h('b', {}, 'Drop your files or folders'), ' into its window and choose Send.'))));
  }
  const lineSteps = mac => h('ol', { class: 'steps' },
    h('li', {}, h('div', {}, h('p', {}, h('b', {}, 'Open Terminal'), mac ? '. Press Command and the space bar, type Terminal, press Return.' : ' on your computer.'))),
    h('li', {}, h('div', {}, h('p', {}, h('b', {}, 'Paste this line'), ' and press Return. It gets the program and starts it. Nothing gets installed.'), copyRow(line(), 'Copy'))),
    h('li', {}, h('div', {}, h('p', {}, h('b', {}, 'Drag your files or folders'), ' into the Terminal window and press Return.'))));

  function programBox() {
    const term = find('terminal'), ways = { windows: find('windows') && windowsSteps, mac: find('mac') ? macSteps : term && (() => lineSteps(true)), linux: term && (() => lineSteps(false)) };
    if (phone) return Object.values(ways).some(Boolean) && h('section', { class: 'box' }, h('h2', {}, 'A lot to send?'), h('p', {}, 'Open this link on the computer that has the files.'), copyRow(location.href, 'Copy link'));
    const mine = ways[system], others = [['windows', 'On a Windows PC'], ['mac', 'On a Mac'], ['linux', 'On Linux']].filter(([s]) => ways[s] && s !== system);
    if (!mine && !others.length) return null;
    return h('section', { class: 'box' }, mine && mine(), others.map(([s, t]) => h('details', {}, h('summary', {}, mine ? t : t), ways[s]())));
  }

  const state = h('p', { class: 'state', role: 'status' }), box = h('div', {});
  function tell(ic, cls, text) { if (state.textContent !== text) put(state, icon(ic, cls), h('span', {}, text)); }

  function ask(wrong) {
    const err = h('p', { class: 'err', role: 'alert' }), f = h('input', { type: 'text', id: 'code', autocomplete: 'off', autocapitalize: 'characters', spellcheck: 'false', placeholder: 'BS-' });
    const go = async e => { e.preventDefault(); if (await parse(f.value)) location.hash = f.value.trim().replace(/^.*#/, ''); else put(err, icon('warn'), h('span', {}, 'That isn\u2019t the whole code. Copy it again, from BS- to the end.')); };
    put(main, h('h1', { tabindex: -1 }, 'Send files'), h('p', { class: 'lead' }, wrong ? 'This link isn\u2019t complete. Open it again from the message it came in, or paste the code here.' : 'Paste the code you got from the person who wants your files.'),
      h('form', { class: 'box', onsubmit: go }, h('label', { class: 'field' }, h('span', {}, 'Code'), f), err, h('button', { type: 'submit', class: 'btn main' }, 'Go on')));
  }

  async function check() {
    clearTimeout(timer);
    const mine = ++seen;
    try {
      const r = await fetch('/send/' + code.handle, { cache: 'no-store', headers: HERE ? { 'X-Burrow-Code': code.key } : {}, signal: AbortSignal.timeout?.(10000) }), v = await r.json().catch(() => ({}));
      if (mine !== seen) return;
      if (r.ok && HERE) return void here(v);
      if (r.ok) {
        tell('check', 'ok', 'The other computer is on and ready.');
        if (!box.childElementCount) {
          const b = h('section', { class: 'box' }, h('h2', {}, phone ? 'Send from this phone' : 'Or without the program'), h('p', {}, phone ? 'Choose photos or files in your browser. Keep the page open until everything is there.' : 'You can also send right here in the browser. That\u2019s fine for a few files. The program is faster, and after a break it goes on by itself.'),
            h('a', { class: 'btn' + (phone || !programs.length ? ' main big' : ''), href: `${v.page}#${code.text}` }, 'Send in the browser'));
          if (v.page) put(box, b);
          else if (!programs.length) put(box, h('section', { class: 'box' }, h('h2', {}, 'There\u2019s no program here yet'), h('p', {}, `Ask the person who sent the link for the ${NAME} Send program, and give it this code:`), copyRow(withServer(), 'Copy code')));
          else if (phone) put(box, h('section', { class: 'box' }, h('h2', {}, 'This needs a computer'), h('p', {}, 'The files can\u2019t be sent from a phone here. Open this link on a computer.')));
        }
      } else if (r.status === 410) return gone(r.headers.get('X-Burrow-Code-State'));
      else if (HERE && r.status === 404) return gone('missing');
      else if (r.status === 404) { put(box); tell('warn', 'warn', programs.length && !phone ? 'The other computer can\u2019t be reached right now. It may be off or asleep. You can start the program anyway: it waits and begins when that computer is back.' : 'The other computer can\u2019t be reached right now. It may be off or asleep. This page keeps looking.'); }
      else throw new Error();
    } catch { if (mine === seen) tell('warn', 'warn', navigator.onLine === false ? 'You\u2019re offline. This page goes on when you\u2019re back.' : 'The server didn\u2019t answer. This page keeps trying.'); }
    timer = setTimeout(function again() { if (document.hidden) timer = setTimeout(again, 3000); else check(); }, 10000);
  }
  function gone(why) {
    clearTimeout(timer); seen++;
    put(main, h('h1', { tabindex: -1 }, why === 'expired' ? 'This link has ended' : why === 'revoked' ? 'This link was turned off' : 'This link doesn\u2019t work any more'), h('p', { class: 'lead' }, 'Ask the person who gave it to you for a new one.'));
  }

  async function start() {
    if (up?.busy) return;
    clearTimeout(timer); seen++;
    code = await parse(location.hash);
    if (!code) return ask(location.hash.length > 1);
    put(box);
    put(main, h('h1', { tabindex: -1 }, 'Send your files'),
      h('p', { class: 'lead' }, 'Someone gave you this link to get files from you. They go straight into a folder on that person\u2019s computer, however large they are. You don\u2019t need an account.'), state);
    tell('up', '', 'Looking for the other computer.');
    if (!HERE) main.append(...[phone && box, programBox(), !phone && box].filter(Boolean));
    check();
  }

  // ---- what was picked: files, folders with nothing in them, and what can't be read ----
  const CANT = 'it can\u2019t be read';
  // has to be called from the drop event itself: the browser takes the list back afterwards
  function readDrop(dt) {
    const tops = [...dt.items].filter(i => i.kind === 'file').map(i => i.webkitGetAsEntry?.() || i.getAsFile()).filter(Boolean), out = { files: [], dirs: [], bad: [] };
    const file = en => new Promise((ok, no) => en.file(ok, no));
    const walk = async (en, at) => {
      const path = at + en.name;
      if (en instanceof File) { // no telling whether it is a folder but by reading it
        try { await en.slice(0, 1).arrayBuffer(); out.files.push({ path, file: en }); } catch { out.bad.push([path, CANT]); }
        return;
      }
      if (en.isFile) { try { out.files.push({ path, file: await file(en), again: () => file(en) }); } catch { out.bad.push([path, CANT]); } return; }
      const kids = [], rd = en.createReader();
      try { for (let b; (b = await new Promise((ok, no) => rd.readEntries(ok, no))).length;) kids.push(...b); } catch { out.bad.push([path, CANT]); return; }
      if (!kids.length) out.dirs.push(path);
      for (const k of kids) await walk(k, path + '/');
    };
    return (async () => { for (const t of tops) await walk(t, ''); return out; })();
  }
  // from showDirectoryPicker, which unlike the file input knows about empty folders
  async function readFolder(dir) {
    const out = { files: [], dirs: [], bad: [] };
    const walk = async (d, path) => {
      const kids = [];
      try { for await (const k of d.values()) kids.push(k); } catch { out.bad.push([path, CANT]); return; }
      if (!kids.length) out.dirs.push(path);
      for (const k of kids) {
        const p = path + '/' + k.name;
        if (k.kind === 'directory') { await walk(k, p); continue; }
        try { out.files.push({ path: p, file: await k.getFile(), again: () => k.getFile() }); } catch { out.bad.push([p, CANT]); }
      }
    };
    await walk(dir, dir.name);
    return out;
  }

  // ---- sending from here ----
  let up = null;
  function here(info) {
    tell('check', 'ok', info.name ? `The files go into \u201c${info.name}\u201d.` : 'The other computer is on and ready.');
    const p = programs.length && !phone && programBox();
    const open = location.protocol === 'http:' && !['localhost', '127.0.0.1', '[::1]'].includes(location.hostname);
    main.append(...[open && h('p', { class: 'box' }, 'This page isn\u2019t encrypted. Someone on the same network could see what you send.'), info.note && h('p', { class: 'box' }, info.note), p, form(info)].filter(Boolean));
  }
  function form(info) {
    const picked = []; // {path, file, again}, or {path, dir}
    let bad = [];
    const list = h('ul', { class: 'picks' }), err = h('p', { class: 'err', role: 'alert' });
    const who = h('input', { type: 'text', maxlength: 60, autocomplete: 'name' });
    try { who.value = localStorage.getItem('burrow.send.name') || ''; } catch { /* storage can be off */ }
    const go = btn('Send', () => begin(), 'main big');
    const input = dir => { const i = h('input', { type: 'file', class: 'sr', tabindex: -1, 'aria-hidden': 'true', multiple: true, webkitdirectory: dir, onchange: () => { add([...i.files].map(f => ({ path: f.webkitRelativePath || f.name, file: f }))); i.value = ''; } }); return i; };
    const one = input(false), dir = input(true);
    const folder = async () => {
      if (!window.showDirectoryPicker) return dir.click();
      try { take(await readFolder(await window.showDirectoryPicker())); } catch (e) { if (e.name !== 'AbortError') dir.click(); }
    };
    const zone = h('div', { class: 'zone' }, icon('up'), !phone && h('p', {}, 'Drop files or folders here'), h('div', { class: 'acts' }, btn('Choose files', () => one.click()), !phone && btn('Choose a folder', folder)), info.left >= 0 && h('p', { class: 'fine' }, `Up to ${size(info.left)}.`));
    const top = p => p.split('/')[0];
    const same = x => `${x.path}\n${x.dir ? 'dir' : `${x.file.size} ${x.file.lastModified}`}`;
    function take(got) {
      bad = [...bad.filter(b => !got.files.some(f => f.path === b[0])), ...got.bad];
      add([...got.files, ...got.dirs.map(path => ({ path, dir: true }))]);
    }
    function add(more) {
      put(err, bad.length > 0 && [icon('warn'), h('span', {}, `Can\u2019t be read and won\u2019t be sent: ${bad.slice(0, 5).map(b => b[0]).join(', ')}${bad.length > 5 ? ` and ${(bad.length - 5).toLocaleString('en-US')} more` : ''}`)]);
      const have = new Set(picked.map(same));
      for (const x of more) if (!have.has(same(x))) { have.add(same(x)); picked.push(x); }
      const groups = new Map();
      for (const x of picked) { const k = x.dir || x.path.includes('/') ? top(x.path) + '/' : x.path, g = groups.get(k) || { n: 0, size: 0 }; if (!x.dir) { g.n++; g.size += x.file.size; } groups.set(k, g); }
      const shown = [...groups].slice(0, 100);
      put(list, shown.map(([k, g]) => h('li', {}, icon(k.endsWith('/') ? 'folder' : 'file'), h('span', { title: k }, k.replace(/\/$/, '')), h('small', { class: 'fine num' }, k.endsWith('/') ? `${plural(g.n, 'file')}, ${size(g.size)}` : size(g.size)),
        h('button', { type: 'button', class: 'x', 'aria-label': `Leave out ${k.replace(/\/$/, '')}`, onclick: () => { for (let i = picked.length; i--;) if (picked[i].path === k || (k.endsWith('/') && (picked[i].path + '/').startsWith(k))) picked.splice(i, 1); bad = bad.filter(b => !(b[0] + '/').startsWith(k.replace(/\/?$/, '/'))); add([]); } }, icon('x')))),
      groups.size > 100 && h('li', {}, h('span', {}, `and ${plural(groups.size - 100, 'more')}`.replace('mores', 'more'))));
      list.hidden = !picked.length; go.disabled = !picked.length; zone.classList.toggle('small', !!picked.length);
      const fs = picked.filter(x => !x.dir);
      if (picked.length) go.textContent = fs.length ? `Send ${plural(fs.length, 'file')}, ${size(fs.reduce((n, x) => n + x.file.size, 0))}` : 'Send'; else go.textContent = 'Send';
    }
    for (const t of ['dragenter', 'dragover']) zone.addEventListener(t, e => { e.preventDefault(); zone.classList.add('over'); });
    zone.addEventListener('dragleave', e => { if (!zone.contains(e.relatedTarget)) zone.classList.remove('over'); });
    zone.addEventListener('drop', async e => {
      e.preventDefault(); zone.classList.remove('over');
      take(await readDrop(e.dataTransfer));
    });
    const sec = h('section', { class: 'box' }, programs.length && !phone ? h('h2', {}, 'Or send in the browser') : null, zone, one, dir, list, err,
      h('label', { class: 'field' }, h('span', {}, 'Your name, so they know who it\u2019s from'), who), go);
    async function begin() {
      if (!who.value.trim()) { put(err, icon('warn'), h('span', {}, 'Type your name first.')); who.focus(); return; }
      try { localStorage.setItem('burrow.send.name', who.value.trim()); } catch { /* storage can be off */ }
      await go2(picked.slice(), who.value.trim(), bad);
    }
    add([]);
    return sec;
  }
  addEventListener('dragover', e => e.preventDefault()); // a missed drop would open the file in place of the page
  addEventListener('drop', e => e.preventDefault());

  async function go2(picked, who, bad) {
    up = new Upload(picked, who, bad);
    put(main, h('h1', { tabindex: -1 }), up.el);
    up.draw(); main.querySelector('h1').focus();
    await up.run();
  }

  const each = async (list, fn) => { let i = 0; await Promise.all(Array.from({ length: 16 }, async () => { while (i < list.length) await fn(list[i++]); })); };
  class Fatal extends Error {}
  const about = f => ({ p: f.p, s: f.s, m: f.m, k: f.k, x: f.x });
  const NEVER = ['.ds_store', 'thumbs.db', 'desktop.ini']; // the system makes these by itself

  class Upload {
    constructor(picked, who, bad) {
      this.picked = picked;
      this.who = who; this.busy = true; this.state = 'looking'; this.done = 0; this.sent = 0; this.moving = new Map(); this.failed = [...bad]; this.marks = [];
      this.dirs = picked.filter(x => x.dir).map(x => x.path.normalize('NFC'));
      this.files = picked.filter(x => !x.dir && !NEVER.includes(x.path.split('/').pop().toLowerCase())).map(x => ({ p: x.path.normalize('NFC'), s: x.file.size, m: x.file.lastModified, file: x.file }));
      // files of the same name from different folders are told apart by their place in this order
      const same = new Map();
      for (const f of [...this.files].sort((a, b) => a.s - b.s || a.m - b.m)) { f.n = same.get(f.p) || 0; same.set(f.p, f.n + 1); }
      this.total = this.files.reduce((n, f) => n + f.s, 0); this.count = this.files.length;
      this.el = h('section', { class: 'box' });
    }
    async send(method, what, body, onprogress) {
      if (this.lines && !this.lines.bad && body instanceof Blob) {
        const [a, q = ''] = what.split('?'), r = await this.lines.request({ m: method, a, q: q + (q && '&') + 't=' + this.id, c: code.key }, body, { moved: onprogress, live: this.open });
        if (r?.status === 200 && r.d) return r.d;
        if (r) throw Object.assign(new Error(r.d?.error || ''), { status: r.status });
      }
      return new Promise((ok, no) => {
        const x = new XMLHttpRequest();
        x.open(method, `/send/${code.handle}/${what}${what.includes('?') ? '&' : '?'}t=${this.id}`);
        x.setRequestHeader('X-Burrow-Code', code.key);
        let t; const alive = () => { clearTimeout(t); t = setTimeout(() => x.abort(), 60000); };
        x.upload.onprogress = e => { alive(); onprogress?.(e.loaded); };
        x.onloadend = () => {
          clearTimeout(t); this.open.delete(x);
          let d = {}; try { d = JSON.parse(x.responseText); } catch { /* a proxy's page */ }
          if (x.status === 200) ok(d); else no(Object.assign(new Error(d.error || ''), { status: x.status }));
        };
        alive(); this.open.add(x); x.send(body);
      });
    }
    // keep tries until it works or can't. Everything that arrived counts, so asking again is cheap.
    async keep(f, more) {
      for (let n = 0; ; n++) {
        while (this.paused || this.held) { if (this.over) throw new Fatal(''); await sleep(300); }
        if (this.over) throw new Fatal('');
        try { const v = await f(); this.lost = ''; return v; } catch (e) {
          if (e instanceof Fatal || e.file) throw e;
          if (e.status === 423) { this.held = true; continue; }
          if (e.status === 410) throw new Fatal('The other side stopped this. Ask them before you send again.');
          if (e.status === 404 || e.status === 401) throw new Fatal('This link doesn\u2019t work any more. Ask for a new one.');
          if (e.status === 413 && !e.message && more) { this.little = true; throw e; } // a proxy: smaller from now on
          if (e.status === 413) throw new Fatal(e.message ? 'This link has taken as much as it may. Ask for a new one, or for a higher limit.' : 'Something on the way doesn\u2019t let this much through at once. Use the program instead.');
          if (e.status === 409) throw e;
          if (this.paused || this.over) continue;
          this.lost = e.status === 507 ? 'The other computer has no space left.' : 'The connection is lost.';
          this.draw();
          await Promise.race([sleep(Math.min(500 * 2 ** n, 13000)), new Promise(ok => { this.hurry = ok; })]);
        }
      }
    }
    async run() {
      this.open = new Set();
      const tops = [...new Set([...this.files.map(f => f.p), ...this.dirs].map(p => p.split('/')[0]))].sort();
      this.id = hex((await sum(bytes(code.handle + '\n' + this.who + '\n' + tops.join('\n')))).subarray(0, 8)); // the same when it is started again
      // what only this browser knows about a file: nobody else's of the same name is taken for it
      let me = '';
      try { me = localStorage.getItem('burrow.send.id') || ''; if (!me) localStorage.setItem('burrow.send.id', me = hex(crypto.getRandomValues(new Uint8Array(16)))); } catch { me ||= this.id; }
      for (const f of this.files) f.k = hex((await sum(bytes([code.handle, me, f.n, f.p].join('\n')))).subarray(0, 16));
      const beat = async () => { try { const v = await this.send('POST', 'beat', JSON.stringify(this.news())); this.held = !!v.paused; } catch (e) { if (e.status === 410 && !this.end) { this.fatal = new Fatal('The other side stopped this. Ask them before you send again.'); this.stop(); } } };
      this.wake();
      try { // where everything would go over one connection (Lines in send.js says why)
        const { Lines, oneConnection } = await import('/assets/send.js');
        if (window.WebSocket && oneConnection('/send/' + code.handle)) this.lines = new Lines('/send/line/' + code.handle);
      } catch { /* then without */ }
      const tick = setInterval(() => this.draw(), 500);
      let why = null;
      try {
        await this.keep(() => this.send('POST', 'beat', JSON.stringify(this.news())));
        this.beats = setInterval(beat, 2000);
        // the other side has the last word on what is there
        for (let n = 0, open = await this.missing(); open.length; open = await this.missing()) {
          if (n++ === 4) { for (const f of open) this.lose(f, 'it didn\u2019t arrive; send it again'); break; }
          await this.all(open);
        }
        for (let i = 0; i < this.dirs.length; i += 1000) {
          const part = this.dirs.slice(i, i + 1000), { errs } = await this.keep(() => this.send('POST', 'dirs', JSON.stringify({ dirs: part })));
          for (const [p, e] of Object.entries(errs || {})) this.failed.push([p, e]);
        }
      } catch (e) { why = this.fatal || e; this.over = true; }
      clearInterval(tick); clearInterval(this.beats);
      this.end = true; this.busy = false; this.state = why ? 'stopped' : 'done'; this.why = why?.message || '';
      for (const x of this.open) x.abort();
      this.draw(); say(main.querySelector('h1').textContent);
      for (let i = 0; i < 5; i++) try { await this.send('POST', 'beat', JSON.stringify(this.news())); break; } catch { await sleep(1000); }
      try { await this.lock?.release(); } catch { /* it's gone */ }
    }
    stop() { this.over = true; this.hurry?.(); for (const x of this.open) x.abort(); }
    news() { return { who: this.who, state: this.state, files: this.count, bytes: this.total, files_done: this.done, bytes_done: Math.min(this.now(), this.total), failed: this.failed.length, speed: Math.round(this.speed || 0) }; }
    now() { let n = this.sent; for (const v of this.moving.values()) n += v; return n; }
    lose(f, why) { f.lost = true; this.failed.push([f.p, why]); this.count--; this.total -= f.s; }
    async read(f, a, b) {
      try { return new Uint8Array(await f.file.slice(a, b).arrayBuffer()); } catch { throw Object.assign(new Error('it changed or can\u2019t be read any more'), { file: true }); }
    }
    // missing asks which files are there, counts those and returns the others.
    async missing() {
      const all = this.files.filter(f => !f.lost); let open = [], busy = [], done = 0, sent = 0;
      for (let i = 0; i < all.length; i += 1000) {
        const part = all.slice(i, i + 1000), got = (await this.keep(() => this.send('POST', 'check', JSON.stringify({ files: part.map(about) })))).files;
        part.forEach((f, k) => { if (got[k].err) this.lose(f, got[k].err); else if (got[k].done) { sent += f.s; done++; } else open.push(f); });
      }
      this.sent = sent; this.done = done;
      if (this.state !== 'looking') return open;
      // Files that aren't known from this browser may have come from another one, or before
      // its storage was cleared. Shown what is in the file, the other side says so.
      await each(open, async f => { try { f.x = hex(await sum(join(bytes(`burrow-v1 receive same\n${code.handle}\n`), await this.read(f, 0, Math.min(f.s, END)), await this.read(f, Math.max(Math.min(f.s, END), f.s - END), f.s)))); } catch { /* sending it says why */ } });
      const left = [];
      for (let n = 0; open.length; n++) {
        const part = open.splice(0, 1000), got = (await this.keep(() => this.send('POST', 'check', JSON.stringify({ files: part.map(about) })))).files;
        part.forEach((f, k) => { if (got[k].k) f.k = got[k].k; if (got[k].done) { this.sent += f.s; this.done++; } else if (got[k].again && n < 20) busy.push(f); else left.push(f); });
        if (!open.length && busy.length) { await sleep(1000); open = busy; busy = []; } // another browser is sending them, or was until just now
      }
      this.state = 'sending';
      await this.keep(() => this.send('POST', 'beat', JSON.stringify(this.news()))); // is there room for all of it?
      return left;
    }
    async all(files) {
      const small = files.filter(f => f.s <= UNIT), large = files.filter(f => f.s > UNIT);
      for (const f of large) { f.over = f.off = false; f.part = 0; }
      const jobs = [];
      for (let i = 0; i < small.length;) { const pack = []; let n = 0; while (i < small.length && pack.length < PACKED && (n += small[i].s) <= PACK) pack.push(small[i++]); if (!pack.length) pack.push(small[i++]); jobs.push(() => this.pack(pack)); }
      for (const f of large) jobs.push(() => this.large(f, jobs));
      await Promise.all(Array.from({ length: this.lines && !this.lines.bad ? 2 * STREAMS : STREAMS }, async () => { while (jobs.length || this.opening) { const j = jobs.shift(); if (j) await j(); else await sleep(100); } }));
    }
    async pack(fs) {
      for (; fs.length;) {
        const parts = [], key = {}, bad = new Set(), at = new Map(); let n = 0;
        await each(fs, async f => {
          let b;
          try { b = await this.read(f, 0, f.s); } catch (e) { this.lose(f, e.message); bad.add(f); return; }
          const head = bytes(JSON.stringify({ ...about(f), h: hex(await sum(b)) })), len = new Uint8Array(4);
          new DataView(len.buffer).setUint32(0, head.length);
          at.set(f, [len, head, b]); n += f.s;
        });
        for (const f of fs) if (at.has(f)) parts.push(...at.get(f));
        fs = fs.filter(f => !bad.has(f));
        if (!fs.length) return;
        const body = new Blob(parts); let got;
        try { got = (await this.keep(() => this.send('POST', 'pack', body, x => this.moving.set(key, Math.min(x, n))).finally(() => this.moving.delete(key)), fs.length > 1)).files; } catch (e) {
          if (e.status !== 413 || fs.length < 2) throw e;
          for (const f of fs) await this.pack([f]);
          return;
        }
        const again = [];
        fs.forEach((f, i) => { const r = got[i] || { again: true }; if (r.err) this.lose(f, r.err); else if (r.again) again.push(f); else { this.sent += f.s; this.done++; } });
        fs = again;
        if (fs.length) await sleep(1000);
      }
    }
    // large asks which pieces are missing and puts them up as jobs of their own.
    async large(f, jobs) {
      this.opening = (this.opening || 0) + 1;
      try {
        const o = (await this.keep(() => this.send('POST', 'open', JSON.stringify({ files: [about(f)] })))).files[0];
        if (o.err) return this.lose(f, o.err);
        if (o.done) { this.sent += f.s; this.done++; return; }
        const units = Math.ceil(f.s / UNIT), have = new Set(), run = [];
        for (const [a, b] of o.have || []) for (let i = a; i < b; i++) have.add(i);
        this.sent += o.got || 0;
        for (let i = 0; i < units; i++) if (!have.has(i)) { const l = run[run.length - 1]; if (l && l[1] === i && l[1] - l[0] < 4) l[1]++; else run.push([i, i + 1]); }
        jobs.unshift(...run.map(([a, b]) => () => this.piece(f, o.id, a, b, jobs)));
      } finally { this.opening--; }
    }
    async piece(f, id, a, b, jobs) {
      if (f.off) return;
      if (this.little && b - a > 1) { for (let i = a; i < b; i++) await this.piece(f, id, i, i + 1, jobs); return; }
      const key = {}; let n = 0;
      try {
        const parts = [];
        for (let i = a; i < b; i++) { const u = await this.read(f, i * UNIT, Math.min((i + 1) * UNIT, f.s)); n += u.length; parts.push(await sum(u), u); }
        const body = new Blob(parts), r = await this.keep(() => this.send('PUT', `put?f=${id}&k=${f.k}&n=${a}`, body, x => this.moving.set(key, Math.min(x, n))).finally(() => this.moving.delete(key)), b - a > 1);
        if (f.off) return;
        this.sent += n; f.part = (f.part || 0) + n;
        if (r.done && !f.over) { f.over = true; this.done++; }
      } catch (e) {
        if (e.status === 413 && b - a > 1) return this.piece(f, id, a, b, jobs);
        if (!e.file && e.status !== 409) throw e;
        if (f.off) return;
        f.off = true; this.sent -= f.part || 0;
        if (e.file) this.lose(f, e.message); // else the look at the end finds it missing
      }
    }
    // everything once more, as it is now: what is there already isn't sent again
    async retry() {
      const bad = this.failed.filter(([p]) => !this.picked.some(x => x.path === p || x.path.normalize('NFC') === p));
      await go2(await Promise.all(this.picked.map(async x => { try { return x.again ? { ...x, file: await x.again() } : x; } catch { return x; } })), this.who, bad);
    }
    async wake() { try { this.lock = await navigator.wakeLock?.request('screen'); } catch { /* not allowed now */ } }
    title() {
      if (this.state === 'done') return this.failed.length ? `Sent, except ${plural(this.failed.length, 'file')}` : 'Everything is sent';
      if (this.state === 'stopped') return 'Stopped';
      return this.paused || this.held ? 'Paused' : 'Sending';
    }
    draw() {
      const at = Math.min(this.now(), this.total), t = Date.now();
      if (this.paused || this.held || this.lost) { this.marks = []; this.speed = 0; } else {
        this.marks.push([t, at]); while (this.marks.length > 2 && t - this.marks[0][0] > 12000) this.marks.shift();
        const [t0, n0] = this.marks[0]; if (t - t0 > 2000) this.speed = Math.max(0, (at - n0) / (t - t0) * 1000);
      }
      const title = this.title(), h1 = main.querySelector('h1');
      if (h1.textContent !== title) { h1.textContent = title; document.title = title; }
      const k = [this.state, this.paused, this.held].join();
      if (k !== this.key) {
        this.key = k;
        const live = !this.end;
        put(this.el,
          this.state === 'done' ? h('p', { class: 'head ok' }, icon('check'), h('strong', {}, `${plural(this.done, 'file')}, ${size(this.total)}, checked on arrival`)) : null,
          this.state === 'done' && h('p', {}, this.failed.length ? 'These weren\u2019t sent:' : 'You can close this page.'),
          this.state === 'stopped' && h('p', {}, this.why || 'What arrived so far stays there. Send the same files again to go on where it stopped.'),
          live && this.held && h('p', {}, 'The other side paused this. It goes on when they let it.'),
          live && h('progress', { 'aria-label': 'How much is sent' }), live && (this.line = h('p', { class: 'num' })), live && (this.more = h('p', { class: 'fine num' })),
          this.failed.length > 0 && this.end && h('ul', { class: 'bad-list' }, this.failed.slice(0, 200).map(([p, why]) => h('li', {}, h('b', {}, p), h('span', {}, why)))),
          live && h('p', { class: 'fine' }, 'Keep this page open and your device awake. If it closes, open the link again and choose the same files: it goes on where it stopped.'),
          h('div', { class: 'acts' }, live && btn(this.paused ? 'Go on' : 'Pause', () => { this.paused = !this.paused; if (this.paused) for (const x of this.open) x.abort(); this.draw(); }), live && btn('Stop', () => this.stop()),
            !live && (this.failed.length > 0 || this.state === 'stopped') && btn('Retry', () => this.retry(), 'main'),
            !live && btn('Send more', () => { up = null; document.title = 'Send files'; start(); }, this.failed.length || this.state === 'stopped' ? '' : 'main')));
      }
      if (this.end) return;
      const bar = this.el.querySelector('progress');
      if (this.state === 'sending') { bar.max = this.total || 1; bar.value = at; }
      const l = this.lost && !this.paused ? `${this.lost} Trying again. Nothing that was sent is lost.` : [`${size(at)} of ${size(this.total)}`, this.speed > 0 && `${size(this.speed)}/s`, this.speed > 0 && this.marks.length > 8 && `${left((this.total - at) / this.speed)} left`].filter(Boolean).join(', ');
      if (this.line.textContent !== l) this.line.textContent = l;
      const m = `${this.done.toLocaleString('en-US')} of ${plural(this.count, 'file')}`;
      if (this.more.textContent !== m) this.more.textContent = m;
    }
  }
  addEventListener('beforeunload', e => { if (up?.busy) e.preventDefault(); });
  addEventListener('online', () => { up?.hurry?.(); if (code && !up) check(); });
  document.addEventListener('visibilitychange', () => { if (!document.hidden && up?.busy) { up.wake(); up.hurry?.(); } });
  addEventListener('hashchange', start);
  start();
})();
