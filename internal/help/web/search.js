// The search: words, beginnings of words, other words for the same thing, and small
// typing mistakes. It knows nothing about the page, so the tests run it by itself.

const COMMON = new Set('a an and are as at be but by can cant do does doesnt dont for from get has have how i if in into is isnt it its me my not of on or so that the then there this to use was we what when where which who why will with you your'.split(' '));

// "Can\u2019t", "can't" and "cant" are one word; so are "cafe" and "caf\u00e9".
const RE = /[\p{L}\p{N}]+(?:['\u2019][\p{L}\p{N}]+)*/gu;
const plain = s => s.toLowerCase().normalize('NFD').replace(/[\u0300-\u036f'\u2019]/g, '');
export function stem(w) {
  if (w.length < 4 || /\d/.test(w)) return w;
  let r = w.replace(/ies$/, 'y').replace(/(?:ing|ed)$/, '');
  if (r.length < 3) r = w;
  r = r.replace(/([^aeiouls])\1$/, '$1').replace(/(?<=[a-z]{2}[^s])s$/, '');
  return r.length > 3 ? r.replace(/e$/, '') : r;
}
function words(s) {
  const out = [];
  for (const m of s.matchAll(RE)) { const w = plain(m[0]); out.push({ w, s: stem(w), at: m.index, end: m.index + m[0].length }); }
  return out;
}

// near counts how many letters are wrong, missing, extra or swapped, up to max.
export function near(a, b, max) {
  if (Math.abs(a.length - b.length) > max) return max + 1;
  let p2 = [], p = Array.from({ length: b.length + 1 }, (_, i) => i);
  for (let i = 1; i <= a.length; i++) {
    const c = [i];
    for (let j = 1; j <= b.length; j++) {
      c[j] = Math.min(p[j] + 1, c[j - 1] + 1, p[j - 1] + (a[i - 1] !== b[j - 1]));
      if (i > 1 && j > 1 && a[i - 1] === b[j - 2] && a[i - 2] === b[j - 1]) c[j] = Math.min(c[j], p2[j - 2] + 1);
    }
    if (Math.min(...c) > max) return max + 1;
    p2 = p; p = c;
  }
  return p[b.length];
}

const FIELDS = { title: 10, words: 8, head: 7, text: 2 };

export function prepare(data) {
  const vocab = new Map(); // word to its stem
  const read = s => { const ws = words(s); for (const x of ws) vocab.set(x.w, x.s); return { raw: ' ' + ws.map(x => x.w).join(' ') + ' ', set: count(ws) }; };
  const count = ws => { const m = new Map(); for (const x of ws) m.set(x.w, (m.get(x.w) || 0) + 1); return m; };
  const pages = data.pages.map(p => ({ ...p, title: read(p.t), words: read(p.w), phrases: p.w.split('\n').map(x => words(x).map(y => y.w)).filter(x => x.length > 1).map(x => ' ' + x.join(' ') + ' '), parts: p.p.map(([id, head, text]) => ({ id, name: head, src: text, head: read(head), text: read(text) })) }));
  const same = new Map();
  for (const g of data.same) for (const a of g) for (const b of g) if (a !== b) same.set(stem(a), [...(same.get(stem(a)) || []), stem(b)]);
  return { pages, vocab, same, app: new Set(words(data.app || '').map(x => x.w)) };
}

// hits says which of the wiki's words answer one word of the question, and how well.
function hits(ix, q, last) {
  const m = new Map(), other = new Set(ix.same.get(q.s) || []);
  for (const [w, s] of ix.vocab) {
    if (w === q.w) m.set(w, 1);
    else if (s === q.s) m.set(w, .9);
    else if (q.w.length >= (last ? 2 : 3) && w.startsWith(q.w)) m.set(w, .7);
    else if (other.has(s)) m.set(w, .6);
  }
  if (!m.size && q.w.length > 3) {
    const max = q.w.length > 7 ? 2 : 1;
    for (const [w, s] of ix.vocab) { const n = w.length > 3 ? Math.min(near(q.w, w, max), near(q.s, s, max)) : 9; if (n <= max) m.set(w, .5 / n); }
    // the beginning of a longer word, with a mistake in it
    if (!m.size && last) for (const w of ix.vocab.keys()) if (w.length > q.w.length && near(q.w, w.slice(0, q.w.length), 1) === 1) m.set(w, .3);
  }
  return m;
}

export function search(ix, query, limit = 10) {
  let qs = words(query);
  if (!qs.length) return [];
  const told = qs.filter(x => !COMMON.has(x.w) && !ix.app.has(x.w));
  if (told.length) qs = told;
  const found = qs.map((q, i) => hits(ix, q, i === qs.length - 1));
  const all = words(query).map(x => x.w), phrase = ' ' + all.join(' ');
  // a message typed or pasted from the screen: how many of its words stand there in a row,
  // since names and numbers in it are the reader's own
  const row = raw => { for (let n = all.length; n > 3; n--) for (let i = 0; i + n <= all.length; i++) if (raw.includes(' ' + all.slice(i, i + n).join(' ') + ' ')) return n; return 0; };
  const best = (hit, f) => { let v = 0; for (const [w, n] of f.set) if (hit.has(w)) v = Math.max(v, hit.get(w) * (1 + Math.log(n) / 4)); return v; };
  const out = [];
  for (const p of ix.pages) {
    const onPage = found.map(h => FIELDS.title * best(h, p.title) + FIELDS.words * best(h, p.words));
    const exact = (p.title.raw.includes(phrase) ? 12 : 0) + (p.words.raw.includes(phrase) ? 10 : p.phrases.reduce((v, x) => ((phrase + ' ').includes(x) ? Math.max(v, 4 + 2 * Math.min(4, x.split(' ').length - 2)) : v), 0)); // the longer, the surer
    for (const [i, x] of p.parts.entries()) {
      let score = 0, have = 0, here = 0;
      found.forEach((h, k) => {
        const own = FIELDS.head * best(h, x.head) + FIELDS.text * best(h, x.text);
        if (own || onPage[k]) have++;
        here += own;
        // what the whole page is about counts most for its beginning
        score += own + onPage[k] * (i ? .5 : 1);
      });
      if (!score || (i && !here)) continue;
      if (all.length > 1) score += i ? exact / 2 : exact;
      if (all.length > 1 && x.head.raw.includes(phrase)) score += 8;
      if (all.length > 1 && x.text.raw.includes(phrase)) score += 6;
      score += 8 * row(x.text.raw);
      out.push({ page: p, part: x, part0: !i, cover: have / qs.length, score: score * (have / qs.length) ** 2 });
    }
  }
  const full = out.some(r => r.cover === 1);
  out.sort((a, b) => b.score - a.score);
  const seen = new Map();
  return out.filter(r => {
    if (full && r.cover < 1) return false;
    const n = seen.get(r.page) || 0;
    seen.set(r.page, n + 1);
    return n < 3 && r.score > out[0].score / 12;
  }).slice(0, limit).map(r => ({ url: r.page.u + (r.part.id ? '#' + r.part.id : ''), title: r.page.t, head: r.part.name, section: r.page.s, ...excerpt(r.part.src, found) }));
}

// excerpt is the sentence that says most of what was asked, with the places that match.
function excerpt(text, found) {
  let best = { score: -1, text: '', marks: [] };
  for (const line of text.split('\n')) for (const m of line.matchAll(/\S(?:[^.?]|[.?](?!\s))*[.?]?/g)) {
    const t = m[0], got = new Set();
    let marks = [], sum = 0;
    for (const w of words(t)) found.forEach((h, k) => { const v = h.get(w.w); if (!v) return; if (!marks.some(x => x[0] === w.at)) marks.push([w.at, w.end]); if (!got.has(k)) { got.add(k); sum += v; } });
    if (sum > best.score) best = { score: sum, text: t, marks };
  }
  let { text: t, marks } = best;
  if (t.length > 170) { // cut around the first match
    const from = marks.length && marks[0][0] > 90 ? t.lastIndexOf(' ', marks[0][0] - 50) + 1 : 0;
    const to = t.length > from + 160 ? t.lastIndexOf(' ', from + 160) : t.length;
    marks = marks.filter(([a, b]) => a >= from && b <= to).map(([a, b]) => [a - from + (from ? 2 : 0), b - from + (from ? 2 : 0)]);
    t = (from ? '\u2026 ' : '') + t.slice(from, to) + (to < best.text.length ? ' \u2026' : '');
  }
  return { text: t, marks };
}
