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
for (const q of ['QR', 'qr code']) assert.deepEqual(search(ix, q).slice(0, 2).map(r => r.url).sort(), ['join-code', 'make-link'], q); // a device or a file: both are in sight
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
first('recovery code', 'recovery-code');
first('forgot password', 'start-computer#if-you-forgot-your-password');
first('sign in with google', 'start-computer');
for (const [q, want] of Object.entries({
  username: 'password', 'make a login': 'password', 'i got an invite link': 'password', 'wrong password': 'password', 'change my password': 'password#change-your-password',
  'setup key': 'own-logins#the-first-login', 'first login': 'own-logins#the-first-login', 'invite someone': 'own-logins#invite-someone', 'reset password for someone': 'own-logins#set-a-new-password-for-someone', 'burrow-connect invite': 'own-logins', BURROW_CONNECT_PASSWORDS: 'own-logins', 'stop using google': 'password',
  'That username or password isn\u2019t right.': 'password', 'That key isn\u2019t right, was already used or has expired.': 'password', 'windows protected your pc': 'start-computer', notarized: 'start-computer',
})) first(q, want);
for (const [q, want] of Object.entries({
  'install via yaml': 'burrow', 'setup key is in the container log': 'burrow', BURROW_SERVE_CONNECT: 'burrow-connect', 'websockets support': 'burrow-connect', 'web ui': 'burrow-web', 'approve in browser': 'burrow-devices', 'file drop': 'burrow-links',
  'folder access': 'burrow-users#folder-access', 'authenticator app': 'burrow-users', 'locked out of my account': 'burrow-users', 'find shares': 'burrow-nas', BURROW_TRUSTED_PROXIES: 'burrow-settings', 'home address': 'burrow-settings', 'hidden names': 'burrow-settings',
  'This username is turned off on the NAS.': 'burrow-users', 'it needs the public port, which BURROW_PUBLIC_ADDR turns off': 'burrow-connect',
})) first(q, want);
first('netwrok drive', 'drive');
first('recvery code', 'recovery-code');
first('expirey', 'make-link');
first('aprove', 'approve-device');
first('explo', 'drive');
for (const [q, want] of Object.entries({
  NAS: 'add-nas', synology: 'add-nas', 'docker compose': 'add-nas', 'home screen': 'app-map', 'restore a file': 'recently-deleted', undelete: 'recently-deleted', trash: 'recently-deleted',
  'lost my phone': 'lost-devices', stolen: 'lost-devices', 'log out': 'sign-out', 'delete account': 'account-page', price: 'plan', 'data limit': 'plan', 'dark mode': 'settings', autostart: 'settings',
  'photo backup': 'phone-sync', 'camera upload': 'phone-sync', 'sd card': 'phone-files', 'share sheet': 'phone-share', 'update app': 'phone-settings', 'pair phone': 'phone-pair', 'android': 'start-android',
  'own server': 'own-connect', nginx: 'own-connect', stripe: 'own-connect-settings', BURROW_CONNECT_RELAY_GB: 'own-connect-settings', 'is it safe': 'how-it-works', 'end to end': 'security', 'post quantum': 'security',
  offline: 'trouble-reach', slow: 'trouble-reach', 'link not working': 'trouble-links', 'rename': 'remove-device', 'move file': 'change-files', 'create folder': 'change-files', upload: 'upload', 'drag and drop': 'upload',
  'find file': 'search', 'preview': 'open-files', 'play video': 'open-files', 'who downloaded': 'manage-links', hotkeys: 'shortcuts', 'read_text_file': 'ai-tools', 'llms.txt': 'ai-agents', glossary: 'glossary', 'rest api': 'api',
  'pending changes': 'drive-changes', 'join code': 'join-code', 'remove device': 'remove-device', 'received a link': 'open-link', 'same network': 'devices', 'cancel subscription': 'plan',
})) first(q, want);
// questions the way people ask them, typing mistakes included
for (const [q, want] of Object.entries({
  'is there an iphone app': 'questions', ios: 'questions', 'what is netspline': 'questions#what-is-netspline', 'is it free': 'questions', '2fa': 'questions', 'dropbox alternative': 'questions', 'can i use it without internet': 'questions', 'share with family': 'questions', 'add my wife': 'questions',
  'receive files from someone': 'transfers', 'file request': 'transfers', 'port forwarding': 'questions', tailscale: 'tailscale', 'does it work with a vpn': 'questions', chromecast: 'questions', 'login with username and password': 'password', 'change my email': 'questions', 'contact support': 'questions', 'what happens if you go out of business': 'questions', 'remote desktop': 'questions', 'which ports to open': 'questions',
  'my laptop doesnt show up': 'trouble-reach', 'computer asleep cant open files': 'trouble-reach', 'app wont start': 'trouble-reach', 'can netspline see my files': 'how-it-works', hackers: 'how-it-works', 'smartscreen': 'start-computer', 'which windows version': 'start-computer', 'sign up': 'start-computer',
  'version history': 'recently-deleted', 'i deleted a file by accident': 'recently-deleted', 'remove password from link': 'manage-links', 'see who downloaded my file': 'manage-links', 'how many people opened my link': 'manage-links', 'share a movie with my brother': 'make-link', 'open excel file': 'drive', 'file wont open': 'trouble-files',
  'start automaticaly': 'settings', 'quit app': 'app-map', 'move to new computer': 'approve-device', 'wrong account': 'trouble-signin', 'connect cursor': 'ai-access', 'read pdf': 'open-files', 'where did my downloaded file go': 'open-files', 'what is a nas': 'glossary', 'lost evrything': 'lost-devices', 'cancle subscription': 'plan', 'delete my acount': 'account-page',
})) first(q, want);
// a message, as it is on the screen
for (const [q, want] of Object.entries({
  'The connection to Attic NAS was lost.': 'upload', 'the drive needs a disk formatted as NTFS': 'trouble-drive', 'that code isn\u2019t complete or has a typo': 'join-code', 'This isn\u2019t the kind of device that was approved': 'trouble-signin',
  'the server is almost out of space': 'trouble-files', 'something else answers at': 'trouble-server', 'what answered isn\u2019t that device': 'trouble-reach', 'None of your devices is on': 'phone-share', 'You\u2019d have no way back into this account': 'sign-out',
})) first(q, want);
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
