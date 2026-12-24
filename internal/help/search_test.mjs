// What people type, and the page that has to come first. Run by TestSearch with the index.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { prepare, search, near, stem } from './web/search.js';

const ix = prepare(JSON.parse(fs.readFileSync(process.argv[2])));
const top = q => search(ix, q)[0]?.url;
let bad = 0;
const first = (q, want) => { const got = search(ix, q); if (got[0]?.url.split('#')[0] !== want.split('#')[0] || (want.includes('#') && !got.slice(0, 3).some(r => r.url === want))) { bad++; console.log(`"${q}" finds ${got.slice(0, 4).map(r => r.url).join(', ') || 'nothing'}, not ${want}`); } };

// our words, their words, the beginning of a word, and words with mistakes in them
first('drive', 'drive');
first('network drive', 'drive');
first('explorer', 'drive');
first('fuse', 'drive');
first('QR', 'make-link');
first('qr code', 'make-link');
first('password on a link', 'make-link');
first('send a file to a friend', 'make-link');
first('stop sharing', 'share-folder#stop-sharing-a-folder');
first('unshare a folder', 'share-folder');
first('stop sharing a link', 'make-link');
first('six digits', 'approve-device');
first('digits don\u2019t match', 'approve-device');
first('new phone', 'approve-device');
first('chatgpt', 'ai-access');
first('MCP', 'ai-access');
first('revoke key', 'ai-access');
first('how do I install it', 'start-computer');
first('recovery code', 'start-computer#what-the-recovery-code-is-for');
first('forgot password', 'start-computer#if-you-forgot-your-password');
first('sign in with google', 'start-computer');
first('netwrok drive', 'drive');
first('recvery code', 'start-computer');
first('expirey', 'make-link');
first('aprove', 'approve-device');
first('explo', 'drive');
// a message, as it is on the screen
first('That folder is already shared as part of Holidays', 'share-folder#if-something-goes-wrong');
first('those digits don\'t match either, so the request was turned down', 'approve-device#if-something-goes-wrong');
first('sudo apt install fuse3', 'drive');

assert.deepEqual(search(ix, ''), []);
assert.deepEqual(search(ix, '  ?? '), []);
assert.deepEqual(search(ix, 'xylophone zebra'), []);
assert.ok(search(ix, 'the').length >= 0);
const r = search(ix, 'fuse3')[0];
assert.ok(r.marks.length && r.marks.every(([a, b]) => /^fuse3$/i.test(r.text.slice(a, b))), 'the place that matches is marked');
for (const x of search(ix, 'device')) { assert.ok(x.text.length < 200, 'a result shows one sentence'); for (const [a, b] of x.marks) assert.ok(a >= 0 && b <= x.text.length && b > a); }
assert.equal(near('drive', 'dirve', 1), 1);
assert.equal(near('drive', 'draft', 1), 2);
assert.equal(stem('sharing'), stem('shares'));
assert.equal(stem('stopped'), stem('stop'));
assert.equal(top('DRIVE'), top('drive'));
const t = performance.now();
for (let i = 0; i < 50; i++) search(ix, 'aproving devcies');
assert.ok((performance.now() - t) / 50 < 60, 'typing must not stutter');
process.exit(bad ? 1 : 0);
