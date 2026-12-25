// Sending whole folders from a browser, for the page behind a link, the web UI and the
// app. sends.go has the other end.
//
// The receiver's list decides what is left to do, never this browser's memory. A file
// goes up in blocks of 8 MB, several at a time, each with its SHA-256; small ones go
// many to a request. Nothing is called sent until the receiver has said so.

const MB = 1 << 20;
const SMALL = MB; // files up to this size share requests
const LANES = 5; // a browser opens six connections; the sixth is for asking how things stand
const STALL = 45000; // no byte moved for this long: start the request again
const ANSWER = 150000; // how long an answer may take once everything is out
const hex = b => [...new Uint8Array(b)].map(x => x.toString(16).padStart(2, '0')).join('');
const sha = async b => (crypto.subtle ? hex(await crypto.subtle.digest('SHA-256', b)) : new Sha256().add(new Uint8Array(b)).hex());
const recent = f => Date.now() - f.lastModified < 60000;
const same = (a, b) => a.size === b.size && a.lastModified === b.lastModified;

// ---- reading what was dropped or chosen ----
// Each gives { items: [{ path, file, again }], dirs: [empty folders], bad: [{ path, error }] }.
// again() opens the file afresh, to tell one that changed from one that can't be read.

const CANT = 'can\u2019t be read';
const batch = async (list, fn, n = 32) => { let i = 0; await Promise.all(Array.from({ length: n }, async () => { while (i < list.length) await fn(list[i++]); })); };

// Has to be called from the drop event itself: the browser takes the list back afterwards.
export function readDrop(dt, seen) {
  const tops = [...dt.items].filter(i => i.kind === 'file').map(i => i.webkitGetAsEntry?.() || i.getAsFile()).filter(Boolean);
  const out = { items: [], dirs: [], bad: [] };
  const file = en => new Promise((ok, no) => en.file(ok, no));
  const walk = async (en, at) => {
    if (en instanceof File) { out.items.push({ path: at + en.name, file: en }); return; }
    const path = at + en.name;
    if (en.isFile) {
      try { out.items.push({ path, file: await file(en), again: () => file(en) }); } catch { out.bad.push({ path, error: CANT }); }
      seen?.(out);
      return;
    }
    const kids = [], rd = en.createReader();
    try { for (let b; (b = await new Promise((ok, no) => rd.readEntries(ok, no))).length;) kids.push(...b); } catch { out.bad.push({ path, error: 'can\u2019t be opened' }); return; }
    if (!kids.length) out.dirs.push(path);
    await batch(kids, k => walk(k, path + '/'));
  };
  return (async () => { for (const t of tops) await walk(t, ''); return sorted(out); })();
}

// From showDirectoryPicker, which unlike the file input knows about empty folders.
export async function readFolder(dir, seen) {
  const out = { items: [], dirs: [], bad: [] };
  const walk = async (d, path) => {
    const kids = [];
    try { for await (const k of d.values()) kids.push(k); } catch { out.bad.push({ path, error: 'can\u2019t be opened' }); return; }
    if (!kids.length) out.dirs.push(path);
    await batch(kids, async k => {
      const p = path + '/' + k.name;
      if (k.kind === 'directory') { await walk(k, p); return; }
      try { out.items.push({ path: p, file: await k.getFile(), again: () => k.getFile() }); } catch { out.bad.push({ path: p, error: CANT }); }
      seen?.(out);
    });
  };
  await walk(dir, dir.name);
  return sorted(out);
}
export const readFiles = list => sorted({ items: [...list].map(f => ({ path: f.webkitRelativePath || f.name, file: f })), dirs: [], bad: [] });
const sorted = o => { o.items.sort((a, b) => (a.path < b.path ? -1 : 1)); return o; };

// SHA-256 bit by bit, which the browser's own can't do, and for pages without https.
const K = [], H0 = [];
for (let n = 2; K.length < 64; n++) {
  let p = true;
  for (let d = 2; d * d <= n; d++) if (n % d === 0) { p = false; break; }
  if (!p) continue;
  const frac = x => ((x - Math.floor(x)) * 4294967296) | 0;
  if (H0.length < 8) H0.push(frac(Math.sqrt(n)));
  K.push(frac(Math.cbrt(n)));
}
export class Sha256 {
  h = Int32Array.from(H0); k = Int32Array.from(K); w = new Int32Array(64); rest = new Uint8Array(64); n = 0;
  add(b) {
    let i = 0;
    const have = this.n % 64;
    this.n += b.length;
    if (have) {
      i = Math.min(64 - have, b.length);
      this.rest.set(b.subarray(0, i), have);
      if (have + i < 64) return this;
      this.block(this.rest, 0);
    }
    for (; i + 64 <= b.length; i += 64) this.block(b, i);
    this.rest.set(b.subarray(i));
    return this;
  }
  block(b, o) {
    const { h, k, w } = this;
    for (let i = 0; i < 16; i++, o += 4) w[i] = b[o] << 24 | b[o + 1] << 16 | b[o + 2] << 8 | b[o + 3];
    for (let i = 16; i < 64; i++) {
      const x = w[i - 15], y = w[i - 2];
      w[i] = (w[i - 16] + w[i - 7] + ((x >>> 7 | x << 25) ^ (x >>> 18 | x << 14) ^ x >>> 3) + ((y >>> 17 | y << 15) ^ (y >>> 19 | y << 13) ^ y >>> 10)) | 0;
    }
    let a = h[0], c = h[1], d = h[2], e = h[3], f = h[4], g = h[5], p = h[6], q = h[7];
    for (let i = 0; i < 64; i++) {
      const t = (q + ((f >>> 6 | f << 26) ^ (f >>> 11 | f << 21) ^ (f >>> 25 | f << 7)) + (f & g ^ ~f & p) + k[i] + w[i]) | 0;
      const u = (((a >>> 2 | a << 30) ^ (a >>> 13 | a << 19) ^ (a >>> 22 | a << 10)) + (a & c ^ a & d ^ c & d)) | 0;
      q = p; p = g; g = f; f = (e + t) | 0; e = d; d = c; c = a; a = (t + u) | 0;
    }
    h[0] += a; h[1] += c; h[2] += d; h[3] += e; h[4] += f; h[5] += g; h[6] += p; h[7] += q;
  }
  hex() {
    const n = this.n, end = new Uint8Array((n % 64 < 56 ? 64 : 128) - n % 64), v = new DataView(end.buffer);
    end[0] = 128;
    v.setUint32(end.length - 8, Math.floor(n / 536870912)); v.setUint32(end.length - 4, n * 8 % 4294967296);
    this.add(end);
    return [...this.h].map(x => (x >>> 0).toString(16).padStart(8, '0')).join('');
  }
}

// ---- lines ----

// Something on the way that speaks HTTP/2 puts all requests on one connection, where one
// lost packet holds up everything. A WebSocket always gets a connection of its own, so
// files go through several of them, one request after another on each (lines.go).
export const oneConnection = at => /^h[23]/.test(performance.getEntriesByType('resource').filter(e => e.name.includes(at)).at(-1)?.nextHopProtocol || '');
export class Lines {
  constructor(path) { this.url = new URL(path, location.href).href.replace(/^http/, 'ws'); this.free = []; this.worked = this.bad = false; }
  open() {
    for (let w; (w = this.free.pop());) if (w.readyState === 1) return w;
    return new Promise(ok => {
      const w = new WebSocket(this.url), t = setTimeout(() => w.close(), 15000);
      w.binaryType = 'arraybuffer';
      w.onopen = () => { clearTimeout(t); this.worked = true; ok(w); };
      w.onclose = () => { clearTimeout(t); ok(null); };
    });
  }
  // As a request: { status, d }, with status 0 for a line that broke. null: there are no
  // lines to be had here.
  async request(head, body, { moved, live }) {
    let w;
    try { w = await this.open(); } catch { /* not allowed */ }
    if (!w) { this.bad = !this.worked; return this.bad ? null : { status: 0, d: null }; }
    return new Promise(ok => {
      let at = 0, last = -1, quiet = 0, over = false, got = new Uint8Array(0);
      const end = (status, d = null) => {
        if (over) return;
        over = true; clearInterval(watch); live.delete(x); w.onmessage = w.onclose = null;
        if (status && status !== 401) this.free.push(w); else w.close();
        ok({ status, d });
      };
      const x = { abort: () => end(0) }, watch = setInterval(() => {
        const out = at - w.bufferedAmount;
        if (out !== last) { last = out; quiet = 0; moved?.(Math.max(0, out)); } else if ((quiet += 500) > (out < body.size ? STALL : ANSWER)) end(0);
      }, 500);
      live.add(x);
      w.onclose = x.abort;
      w.onmessage = e => {
        const b = new Uint8Array(got.length + e.data.byteLength);
        b.set(got); b.set(new Uint8Array(e.data), got.length); got = b;
        if (b.length < 4) return;
        const n = new DataView(b.buffer).getUint32(0);
        if (b.length < 4 + n) return;
        try { const v = JSON.parse(new TextDecoder().decode(b.subarray(4))); end(v.s, v.d); } catch { end(0); }
      };
      (async () => {
        const h = new TextEncoder().encode(JSON.stringify({ ...head, n: body.size })), n = new Uint8Array(4);
        new DataView(n.buffer).setUint32(0, h.length);
        w.send(n); w.send(h);
        while (at < body.size && !over) {
          if (w.bufferedAmount > 4 * MB) { await new Promise(go => setTimeout(go, 30)); continue; }
          const b = await body.slice(at, at + MB / 4).arrayBuffer();
          if (over) return;
          w.send(b); at += b.byteLength;
        }
      })().catch(x.abort);
    });
  }
}

// ---- sending ----

class Gone extends Error {}
class Paused extends Error {}
class Old extends Error {}
const PIECE = 4 * MB; // for devices that take one file at a time

// Unfinished uploads to such a device are remembered here, by what the file is; the
// device forgets them after a week, and so does this.
const LIST = 'burrow.uploads';
const kept = () => { try { return (JSON.parse(localStorage.getItem(LIST)) || []).filter(m => Date.now() - m.at < 6.5 * 864e5); } catch { return []; } };

export class Send {
  // url(action, query) makes an address; changed() is called whenever there is something
  // to draw; who marks this browser, so a file that changed replaces what it had begun.
  // single({ dev, dir, url }) is where a device takes files one at a time (uploads in
  // writes.go), for those that don't know more yet, and for folders on a connected NAS.
  constructor({ url, headers = {}, who = '', changed = () => {}, old = () => '', single = null, line = '' }) {
    Object.assign(this, { url, headers, who, changed, old, single });
    this.items = []; this.dirs = []; this.lost = [];
    this.state = 'idle'; // idle | listing | sending | paused | done | failed
    this.id = '';
    this.trouble = null; // { text, auth, door } while waiting for something
    this.retries = 0; this.waited = 0; this.fails = 0; // in a row, of requests that bring files
    this.problem = '';
    this.most = 100 * MB; // smaller once something on the way refuses a request
    this.piece = 4 * MB;
    this.live = new Set();
    this.line = line; this.lines = null; // where lines are opened, and Lines while they are used
    this.hurries = new Set();
    this.marks = [];
  }

  add({ items, dirs = [], bad = [] }) {
    const have = new Map(this.items.map(i => [i.path, i]));
    for (const x of items) {
      const h = have.get(x.path);
      if (h && same(h.file, x.file)) { if (h.state === 'failed') Object.assign(h, x, { state: 'new', error: '' }); continue; }
      this.items.push({ state: 'new', got: 0, fly: 0, error: '', ...x });
    }
    this.dirs.push(...dirs.filter(d => !this.dirs.includes(d)));
    this.lost.push(...bad.filter(b => !this.lost.some(l => l.path === b.path)));
    if (this.state === 'done') this.state = 'idle';
  }

  get bytes() { return this.items.reduce((n, i) => n + i.file.size, 0); }
  get sent() { return this.items.reduce((n, i) => n + (i.state === 'done' ? i.file.size : Math.min(i.got + i.fly, i.file.size)), 0); }
  get arrived() { return this.items.filter(i => i.state === 'done').length; }
  get failed() { return [...this.lost, ...this.items.filter(i => i.state === 'failed')]; }
  get running() { return this.state === 'listing' || this.state === 'sending'; }

  // bytes a second over the last half minute
  get rate() {
    const m = this.marks;
    if (m.length < 2) return 0;
    const a = m[0], b = m[m.length - 1];
    return b.t - a.t > 1500 ? Math.max(0, (b.n - a.n) / (b.t - a.t) * 1000) : 0;
  }
  get left() { const r = this.rate; return r ? (this.bytes - this.sent) / r : 0; }

  pause() {
    if (!this.running) return;
    this.state = 'paused';
    this.live.forEach(x => x.abort());
    this.hurry();
    this.changed();
  }
  hurry() { this.hurries.forEach(f => f()); }
  async wait(ms) {
    if (!this.hurries.size) this.since = Date.now(); // several wait at the same time, which counts once
    await new Promise(ok => { const go = () => { clearTimeout(t); this.hurries.delete(go); ok(); }, t = setTimeout(go, ms); this.hurries.add(go); });
    if (!this.hurries.size) this.waited += (Date.now() - this.since) / 1000;
  }

  // resolves to { status, d }; status 0 is a lost connection, d is null for an answer that isn't JSON
  request(method, action, q, body, moved) {
    if (this.lines && !this.lines.bad && body instanceof Blob) return this.lines.request({ m: method, a: action, q: String(new URLSearchParams(q)) }, body, { moved, live: this.live }).then(r => r || this.request(method, action, q, body, moved));
    return new Promise(ok => {
      const x = new XMLHttpRequest();
      let t;
      const alive = ms => { clearTimeout(t); t = setTimeout(() => x.abort(), ms); };
      this.live.add(x);
      x.open(method, action[0] === '/' ? this.single.url(action, q) : this.url(action, q));
      x.setRequestHeader('Accept', 'application/json');
      if (typeof body === 'string') x.setRequestHeader('Content-Type', 'application/json');
      for (const [k, v] of Object.entries(this.headers)) x.setRequestHeader(k, v);
      x.upload.onprogress = e => { alive(STALL); moved?.(e.loaded); };
      x.upload.onload = () => alive(ANSWER);
      x.onloadend = () => {
        clearTimeout(t); this.live.delete(x);
        let d = null;
        try { d = JSON.parse(x.responseText); } catch { /* a web page */ }
        ok({ status: x.status, d });
      };
      alive(body ? STALL : ANSWER / 2);
      x.send(body);
    });
  }

  // Asks until there is an answer the caller has to deal with. A lost connection, a full
  // disk or a link that was turned off is waited out, for as long as the page is open.
  // With resync, the caller asks where things stand after a break instead of repeating.
  async ask(method, action, q, body, { moved, resync } = {}) {
    for (let tries = 0; ;) {
      if (!this.running) throw new Paused();
      const { status, d } = await this.request(method, action, q, body, moved);
      if (!this.running) throw new Paused();
      if ((status === 200 && d) || (d && (status === 409 || status === 422 || status === 400 || status === 403))) {
        if (status !== 400 || d.error !== 'upload interrupted') {
          if (resync) this.fails = 0;
          if (!this.fails) this.trouble = null;
          return { status, d };
        }
      }
      if (action === 'list' && (status === 501 || (status === 404 && this.headers['X-Burrow']))) throw new Old(); // knows only single uploads
      if (status === 404 && d && action === 'list') return { status, d };
      if ((status === 404 && d) || (status === 410 && this.headers['X-Burrow'])) { this.trouble = null; throw new Gone(); }
      if (status === 413 && !d && body && this.most > MB / 2) { this.most = Math.max(MB / 2, Math.min(this.most, body.size ?? body.byteLength) / 2); this.piece = Math.min(this.piece, this.most); return { status: 413 }; }
      const door = status === 401 && !this.headers['X-Burrow'] && !!d; // of a link for certain people; a password is asked for with a page
      const [text, ms] = status === 507 ? ['The receiver\u2019s disk is full. Sending goes on when there is room.', 20000]
        : status === 401 ? [this.headers['X-Burrow'] ? 'You were signed out. Sign in again, and sending goes on.' : door ? 'Sign in again, and sending goes on.' : 'The password is needed again.', this.headers['X-Burrow'] || door ? 10000 : 60000]
          : status === 404 || status === 410 ? ['This link was turned off or has ended. Sending goes on when it works again.', 60000]
            : ['The connection was lost. Trying again.', Math.min(500 * 2 ** (resync ? this.fails / LANES | 0 : tries), 15000)];
      tries++; this.retries++;
      if (resync) this.fails++;
      this.problem = status === 507 ? 'the receiver\u2019s disk is full' : status === 401 ? 'signing in was needed again' : status === 404 || status === 410 ? 'the link was turned off' : status ? `the server answered with error ${status}` : 'the connection was lost';
      this.trouble = { text, auth: status === 401 && !door, door };
      if (!status || status >= 500) this.piece = Math.max(MB / 4, this.piece / 2);
      this.changed();
      // a break is tried again at once, on each line; what only answers where things stand is let be
      if (!resync || this.fails > LANES || ms > 15000) await this.wait(ms);
      if (resync) return { status: 0 };
    }
  }

  // Runs until everything is there, paused, or only failures are left.
  async run() {
    if (this.running) return;
    await this.over; // what a pause has cut short
    if (this.running) return;
    this.over = this.go();
    try { await this.over; } finally { this.over = null; }
  }
  async go() {
    for (const i of this.items) if (i.state === 'failed') { i.state = 'new'; i.error = ''; i.tries = 0; }
    this.state = 'listing'; this.trouble = null; this.marks = [];
    this.changed();
    const tick = setInterval(() => { this.mark(); this.changed(); }, 1000);
    const beat = setInterval(() => this.report(), 15000);
    try {
      for (let round = 0; ; round++) {
        try { if (!this.alone) await this.list(); } catch (e) { if (!(e instanceof Old) || !this.single) throw e; this.alone = true; }
        if (this.alone) { this.state = 'sending'; await this.oneByOne(); break; }
        if (this.state !== 'paused') this.state = 'sending';
        await this.work();
        this.mark();
        const c = await this.check();
        // The receiver has the last word. If it disagrees, it is asked file by file again.
        const mine = this.items.filter(i => i.state === 'done');
        if (c.got_files >= mine.length && c.got_bytes >= mine.reduce((n, i) => n + i.file.size, 0)) break;
        if (round > 3) throw new Error(`The receiver has ${c.got_files} of ${this.items.length} files. Send again to add what is missing.`);
        mine.forEach(i => { i.state = 'new'; });
      }
      this.state = this.failed.length ? 'failed' : 'done';
      this.fail = '';
    } catch (e) {
      this.live.forEach(x => x.abort());
      if (!(e instanceof Paused)) { this.state = 'failed'; this.fail = e instanceof Old ? 'This folder can\u2019t take files any more.' : e.message; }
    } finally {
      clearInterval(tick); clearInterval(beat);
      this.items.forEach(i => { i.fly = 0; });
      this.trouble = null;
      this.changed();
    }
  }

  // tells the receiver how it goes; it has no other way to know
  note(ended) { return JSON.stringify({ send: this.id, rate: Math.round(this.rate), retries: this.retries, waited: Math.round(this.waited), problem: this.problem, skipped: this.failed.length, ended }); }
  report() { if (this.state === 'sending' && !this.alone) this.request('POST', 'check', {}, this.note(false)); }
  async check() {
    try { return (await this.ask('POST', 'check', {}, this.note(true))).d; } catch (e) { if (e instanceof Gone) { this.id = ''; return {}; } throw e; }
  }

  async list() {
    const size = 1000, todo = this.items.filter(i => i.state === 'new');
    const post = async more => {
      for (;;) {
        try {
          const files = this.items.length + this.lost.length, bytes = this.bytes;
          const { status, d } = await this.ask('POST', 'list', {}, JSON.stringify({ send: this.id, who: this.who, files, bytes, ...more }));
          if (status === 413) throw new Error('Something between you and the receiver refuses even small requests.');
          if (status !== 200) throw new Error(d.error || `It was refused (error ${status}).`);
          return d;
        } catch (e) { if (!(e instanceof Gone)) throw e; this.id = ''; }
      }
    };
    for (let at = 0; at < Math.max(todo.length, this.dirs.length); at += size) {
      const part = todo.slice(at, at + size);
      const d = await post({ items: part.map(i => ({ p: i.path, s: i.file.size, m: i.file.lastModified, was: i.changed && i.id || undefined, old: this.old(i) || undefined })), dirs: this.dirs.slice(at, at + size) });
      this.id = d.send; this.block = d.block;
      part.forEach((i, n) => {
        const a = d.items[n];
        if (a.hidden) { i.state = 'hidden'; return; }
        if (a.error) { this.drop(i, a.error); return; }
        i.id = a.id; i.got = a.got || 0; i.saved = a.saved || ''; i.blocks = null; i.fly = 0;
        i.changed ||= !!a.changed;
        i.state = a.done ? 'done' : 'listed';
        i.skipped = !!a.done;
      });
      for (const [path, error] of Object.entries(d.dirs)) if (!this.lost.some(l => l.path === path)) this.lost.push({ path, error });
      this.changed();
    }
    this.hidden = (this.hidden || 0) + this.items.filter(i => i.state === 'hidden').length;
    this.items = this.items.filter(i => i.state !== 'hidden');
    // the room for all of it is checked, and held, once the list is complete
    this.id = (await post({ last: true })).send;
  }

  drop(i, error) { i.state = 'failed'; i.error = error; i.fly = 0; }

  async work() {
    const todo = this.items.filter(i => i.state === 'listed');
    const little = i => !i.got && !i.alone && i.file.size <= Math.min(SMALL, this.most / 2);
    this.small = todo.filter(little); this.big = todo.filter(i => !little(i));
    this.now = []; // big files being sent
    if (this.line && !this.lines && window.WebSocket && oneConnection(this.url('', {}))) this.lines = new Lines(this.line);
    let stop = null;
    const lane = async n => {
      while (!stop) {
        const go = n === 0 ? this.bundle() || await this.nextBlock() : await this.nextBlock() || this.bundle();
        if (!go) break;
        await go();
        this.changed();
      }
    };
    await Promise.all(Array.from({ length: this.lines && !this.lines.bad ? 2 * LANES : LANES }, (_, n) => lane(n).catch(e => { stop ||= e; this.live.forEach(x => x.abort()); this.hurry(); })));
    if (stop) throw stop;
    if (this.items.some(i => i.state === 'new')) { await this.list(); await this.work(); }
  }

  // ---- many small files in one request ----
  bundle() {
    if (!this.small.length) return null;
    const part = [];
    let n = 0;
    while (this.small.length && part.length < 500 && (!part.length || n + this.small[0].file.size < Math.min(this.piece, 8 * MB))) { const i = this.small.shift(); part.push(i); n += i.file.size; }
    return async () => {
      const head = [], bufs = [], ok = [];
      await batch(part, async i => {
        const b = await this.read(i, 0, i.file.size), x = b && recent(i.file) && await i.again?.().catch(() => null);
        if (x && !same(x, i.file)) { this.fresh(i, x); return; } // still being written
        if (b) { i.buf = b; i.sum = await sha(b); }
      }, 8);
      for (const i of part) if (i.buf) { head.push([i.id, i.sum]); bufs.push(i.buf); ok.push(i); i.buf = null; }
      if (!ok.length) return;
      const body = new Blob([JSON.stringify(head) + '\n', ...bufs]), extra = body.size - bufs.reduce((s, b) => s + b.byteLength, 0);
      const moved = at => { at -= extra; for (const i of ok) { i.fly = Math.max(0, Math.min(at, i.file.size)); at -= i.file.size; } this.changed(); };
      const t0 = performance.now();
      let r;
      try { r = await this.ask('POST', 'bundle', {}, body, { moved, resync: true }); } catch (e) { if (!(e instanceof Gone)) throw e; r = { status: 0 }; }
      for (const i of ok) i.fly = 0;
      if (r.status === 200) {
        this.pace(body.size, performance.now() - t0);
        for (const i of ok) {
          const a = r.d.files[i.id];
          if (a?.done) this.landed(i, a.saved); else if ((i.tries = (i.tries || 0) + 1) < 4) i.state = 'new'; else this.drop(i, a?.error || 'could not be saved');
        }
      } else for (const i of ok) { i.state = 'new'; i.alone = ok.length === 1; } // the list says which of them made it
    };
  }

  landed(i, saved) { i.state = 'done'; i.got = i.file.size; i.fly = 0; i.saved = saved || ''; i.blocks = null; }

  // ---- big files, block by block ----
  async nextBlock() {
    for (;;) {
      let f = this.now.find(x => x.state === 'listed' && x.blocks?.length);
      if (!f) {
        f = this.big.shift();
        if (!f) return null;
        const n = Math.ceil(f.file.size / this.block), have = new Map();
        if (f.got) {
          try {
            const { d } = await this.ask('GET', 'state', { f: f.id });
            if (d.done) { this.landed(f, d.saved); continue; }
            if (d.error) throw new Gone();
            for (const [b, off, ok] of d.blocks) have.set(b, { off, ok });
            f.got = d.got;
          } catch (e) { if (!(e instanceof Gone)) throw e; f.state = 'new'; continue; }
        }
        f.blocks = []; f.open = 0; f.flies = new Map();
        for (let b = 0; b < n; b++) if (!have.get(b)?.ok) f.blocks.push({ n: b, off: have.get(b)?.off || 0 });
        if (!f.blocks.length) { f.state = 'new'; continue; }
        this.now.push(f);
      }
      const b = f.blocks.shift();
      f.open++;
      return async () => {
        try { await this.sendBlock(f, b); } catch (e) {
          if (!(e instanceof Gone)) throw e;
          if (f.state === 'listed') f.state = 'new'; // the receiver let go of it: list it again
        } finally { f.open--; this.fly(f, b.n, 0); if (f.state !== 'listed') this.now = this.now.filter(x => x !== f); }
      };
    }
  }

  fly(f, n, bytes) { f.flies.set(n, bytes); f.fly = [...f.flies.values()].reduce((s, v) => s + v, 0); }

  async sendBlock(f, b) {
    const start = b.n * this.block, len = Math.min(this.block, f.file.size - start);
    // some browsers read on in a file that was replaced: look again before it is complete
    if (f.blocks && !f.blocks.length && f.again) { const x = await f.again().catch(() => null); if (x && !same(x, f.file)) { this.fresh(f, x); return; } }
    const buf = await this.read(f, start, len);
    if (!buf) return;
    const sum = await sha(buf);
    let at = b.off, first = true, bad = 0;
    while (first || at < len) {
      if (f.state !== 'listed') return;
      first = false;
      const n = Math.min(this.piece, this.most, len - at), t0 = performance.now(), from = at;
      const moved = x => { this.fly(f, b.n, Math.min(x, n)); this.changed(); };
      // as a Blob: Chrome sends bare arrays ten times slower
      let r = await this.ask('PUT', 'piece', { f: f.id, b: b.n, at, sum }, new Blob([new Uint8Array(buf, at, n)]), { moved, resync: true });
      this.fly(f, b.n, 0);
      if (r.status === 413) { first = true; continue; }
      if (r.status === 0) { r = await this.ask('GET', 'state', { f: f.id, b: b.n }); first = !r.d.ok; } else if (r.status === 200) this.pace(n, performance.now() - t0);
      if (r.status === 422) { if (++bad > 3) { this.drop(f, 'keeps arriving damaged'); return; } this.retries++; this.problem = 'a part arrived damaged and was sent again'; } else if (r.status !== 200 && r.status !== 409) { this.drop(f, r.d.error || 'was refused'); return; }
      at = r.d.at; f.got += at - from;
      if (r.status === 409 || r.status === 422) first = true;
      if (r.d.done) { this.landed(f, r.d.saved); return; }
      if (r.d.ok) return;
    }
  }

  // requests of about five seconds: a break costs little, and many round trips are saved
  pace(n, ms) { if (n >= this.piece / 2 || ms > 5000) this.piece = Math.round(Math.max(MB / 4, Math.min(this.most, this.block, this.piece * 2, n * 5000 / Math.max(ms, 1)))); }

  // bytes of a file, or null when that ended this attempt at it
  async read(i, at, n) {
    for (let tries = 0; i.state === 'listed'; tries++) {
      try {
        const b = await i.file.slice(at, at + n).arrayBuffer();
        if (b.byteLength === n) return b;
      } catch { /* told apart below */ }
      const x = await i.again?.().catch(() => null);
      if (i.state !== 'listed') break; // another block of it came to the same end
      if (x && !same(x, i.file)) this.fresh(i, x);
      else if (x && tries < 3 && recent(x)) { i.file = x; await this.wait(1000); } // it may be in the middle of being saved
      else this.drop(i, i.again ? CANT : 'can\u2019t be read, or changed since it was chosen. Choose it again');
    }
    return null;
  }
  // the file changed while it was being sent: from the start, as it is now
  fresh(i, file) {
    i.file = file; i.got = 0; i.fly = 0; i.blocks = null; i.changed = true;
    if ((i.fresher = (i.fresher || 0) + 1) > 5) this.drop(i, 'keeps changing while it is being sent'); else i.state = 'new';
  }

  // ---- one file at a time, for devices that know only that ----

  async oneByOne() {
    this.block = PIECE;
    const all = new Set(this.dirs);
    for (const i of this.items) for (let d = i.path; (d = d.slice(0, Math.max(0, d.lastIndexOf('/'))));) all.add(d);
    for (const d of [...all].sort()) {
      const { status, d: a } = await this.ask('POST', '/fs/mkdir', undefined, JSON.stringify({ path: this.single.dir + '/' + d, parents: true }));
      if (status !== 200 && !this.lost.some(l => l.path === d)) this.lost.push({ path: d, error: a.error });
    }
    const todo = this.items.filter(i => i.state === 'new' || i.state === 'listed');
    let stop = null;
    await Promise.all(Array.from({ length: 3 }, async () => {
      while (todo.length && !stop) await this.one(todo.shift()).catch(e => { stop ||= e; this.live.forEach(x => x.abort()); this.hurry(); });
    }));
    if (stop) throw stop;
    if (this.items.some(i => i.state === 'new')) await this.oneByOne();
  }
  own(i) { return m => m.dev === this.single.dev && m.dir + '/' + m.name === this.single.dir + '/' + i.path && m.size === i.file.size && m.mtime === i.file.lastModified; }
  keep(i, id) {
    const p = this.single.dir + '/' + i.path, cut = p.lastIndexOf('/'), rest = kept().filter(m => !this.own(i)(m));
    if (id) rest.push({ id, dev: this.single.dev, dir: p.slice(0, cut), name: p.slice(cut + 1), size: i.file.size, mtime: i.file.lastModified, at: Date.now() });
    try { localStorage.setItem(LIST, JSON.stringify(rest.slice(-200))); } catch { /* storage can be off */ }
  }
  async one(i) {
    const cut = i.path.lastIndexOf('/'), dir = this.single.dir + (cut < 0 ? '' : '/' + i.path.slice(0, cut)), name = i.path.slice(cut + 1), size = i.file.size;
    i.state = 'listed';
    let id = kept().find(this.own(i))?.id, at = 0, sum = null, bad = 0;
    const restart = () => { this.keep(i, null); id = null; at = 0; };
    while (i.state === 'listed') {
      try {
        if (id && !sum) { const { d } = await this.ask('GET', '/uploads/' + id); at = d.offset; }
        if (!id) {
          const start = conflict => this.ask('POST', '/uploads', undefined, JSON.stringify({ dir, name, size, mtime: i.file.lastModified, conflict }));
          let { status, d } = await start('skip');
          if (d.skipped && d.size === size && Math.abs(d.mtime - i.file.lastModified) < 2000) { i.skipped = true; this.landed(i); return; }
          if (d.skipped) ({ status, d } = await start('rename'));
          if (status !== 200) { this.drop(i, d.error || 'was refused'); return; }
          id = d.id; at = 0; this.keep(i, id);
        }
        // the checksum runs over the whole file, so what was sent before is read again
        if (!sum || sum.n > at) sum = new Sha256();
        while (sum.n < at) { const b = await this.read(i, sum.n, Math.min(PIECE, at - sum.n)); if (!b) return; sum.add(new Uint8Array(b)); }
        i.got = at;
        if (at < size) {
          const n = Math.min(PIECE, this.most, size - at), buf = await this.read(i, at, n);
          if (!buf) return;
          const moved = x => { i.fly = Math.min(x, n); this.changed(); };
          let { status, d } = await this.ask('PUT', '/uploads/' + id, { offset: at }, new Blob([buf]), { moved, resync: true });
          i.fly = 0;
          if (status === 0) { ({ status, d } = await this.ask('GET', '/uploads/' + id)); }
          if (status === 413) continue;
          if (d.offset == null) { this.drop(i, d.error || 'was refused'); return; }
          at = i.got = d.offset;
          if (at === sum.n + n) sum.add(new Uint8Array(buf));
          continue;
        }
        if (i.again) { const x = await i.again().catch(() => null); if (x && !same(x, i.file)) { restart(); this.fresh(i, x); return; } }
        const hash = sum.hex();
        const { status, d } = await this.ask('POST', `/uploads/${id}/finish`, undefined, JSON.stringify({ sha256: hash, conflict: 'rename' }));
        if (status === 200) { this.keep(i, null); this.landed(i, d.name && d.name !== name ? d.name : ''); return; }
        if (status === 409 && d.offset != null) { sum = null; continue; }
        if (status !== 422 || ++bad > 2) { this.keep(i, null); this.drop(i, status === 422 ? 'keeps arriving damaged' : d.error || 'was refused'); return; }
        restart(); sum = null;
      } catch (e) {
        if (!(e instanceof Gone)) throw e;
        if (++bad > 3) { this.drop(i, 'could not be sent'); return; }
        restart(); sum = null; // the device let go of it
      }
    }
  }

  // lets go of what is unfinished, here and there
  async cancel() {
    this.pause();
    await this.over;
    if (this.id) await this.request('POST', 'cancel', undefined, JSON.stringify({ send: this.id }));
    if (this.alone) for (const i of this.items) { const m = kept().find(this.own(i)); if (m) { this.keep(i, null); await this.request('DELETE', '/uploads/' + m.id); } }
  }

  mark() { const t = performance.now(); this.marks.push({ t, n: this.sent }); while (this.marks.length > 2 && t - this.marks[0].t > 30000) this.marks.shift(); }

  // How fast is the line? Sends a few seconds of noise that the receiver throws away.
  async measure(ms = 3000) {
    // One alone first: the server may end the connection after it, to spread the others over
    // several, and Chrome forgets a request it was just about to put on one that ends.
    await this.request('POST', 'probe', {}, new Blob(['x']));
    const t0 = performance.now(), end = t0 + ms, noise = new Uint8Array(4 * MB), done = [];
    for (let o = 0; o < noise.length; o += 65536) crypto.getRandomValues(noise.subarray(o, o + 65536));
    await Promise.all([0, 1, 2, 3].map(async () => {
      for (let n = 128 << 10, all = 0; performance.now() < end && all < 32 * MB; n = Math.min(n * 2, noise.length)) {
        const s = performance.now(), r = await this.request('POST', 'probe', {}, new Blob([noise.subarray(0, n)]));
        if (r.status !== 200) return;
        all += n; done.push({ s, e: performance.now(), n });
      }
    }));
    // the first round only opens the connections
    const late = done.filter(d => d.s > t0 + ms / 4), use = late.length > 3 ? late : done;
    if (!use.length) return 0;
    return use.reduce((n, d) => n + d.n, 0) / (Math.max(...use.map(d => d.e)) - Math.min(...use.map(d => d.s))) * 1000;
  }
}

export const size = n => (n < 1024 ? n + ' B' : n < MB ? (n / 1024).toFixed(1) + ' KB' : n < 1 << 30 ? (n / MB).toFixed(1) + ' MB' : (n / (1 << 30)).toFixed(n < 100 * (1 << 30) ? 1 : 0) + ' GB');
export const count = (n, one) => `${n.toLocaleString('en-US')} ${one}${n === 1 ? '' : 's'}`;
export function time(s) {
  if (s < 60) return 'less than a minute';
  if (s < 3600) return `about ${count(Math.round(s / 60), 'minute')}`;
  if (s < 36 * 3600) return `about ${count(Math.round(s / 3600 * (s < 9000 ? 2 : 1)) / (s < 9000 ? 2 : 1), 'hour')}`;
  return `about ${count(Math.round(s / 8640) / 10, 'day')}`;
}
export { Old };
