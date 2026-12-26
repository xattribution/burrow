// The app's main flows, in Chromium, against the stand-in node in _mock.mjs.
//
//   node web/app/test/_test.mjs [name part]
//
// Needs Playwright with Chromium; NODE_PATH or a global install both work.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { execSync } from 'node:child_process';
import fs from 'node:fs';
import { serve, world, sendPage, sendWindow, CODE, HANDLE } from './_mock.mjs';

const need = createRequire(import.meta.url);
let pw;
try { pw = need('playwright'); } catch { pw = createRequire(process.env.NODE_PATH ? process.env.NODE_PATH + '/' : execSync('npm root -g').toString().trim() + '/')('playwright'); }
const browser = await pw.chromium.launch();
const pick = process.argv[2] || '';
let failed = 0, ran = 0;

async function test(name, { scene = 'ready', size = [1280, 850], touch = false, hash = '', init, before } = {}, fn) {
  if (!name.includes(pick)) return;
  ran++;
  const w = world(scene);
  await before?.(w);
  const m = await serve(w);
  const cx = await browser.newContext({ viewport: { width: size[0], height: size[1] }, hasTouch: touch, isMobile: touch, permissions: ['clipboard-read', 'clipboard-write'], acceptDownloads: true });
  const p = await cx.newPage(), errors = [];
  p.setDefaultTimeout(4000);
  p.on('pageerror', e => errors.push(String(e)));
  p.on('console', c => { if (c.type() === 'error' && /Content Security|Refused/.test(c.text())) errors.push(c.text()); });
  p.on('request', r => { if (!r.url().startsWith(m.url) && !/^(blob|data):/.test(r.url())) errors.push('outside request: ' + r.url()); });
  if (init) await p.addInitScript(init);
  const t = { p, w, m, btn: n => p.getByRole('button', { name: n, exact: true }), text: s => p.getByText(s, { exact: true }).first(), poke: m.poke, go: h => p.goto(m.url + h),
    row: n => p.locator('.file', { has: p.getByText(n, { exact: true }) }), names: () => p.locator('.files .fname').allTextContents(),
    act: async (file, item) => { await p.getByRole('button', { name: `Actions for ${file}` }).click(); await p.getByRole('menuitem', { name: item }).click(); } };
  try {
    await p.goto(m.url + hash);
    await fn(t);
    assert.deepEqual(errors, []);
    console.log('ok   ' + name);
  } catch (e) { failed++; console.log('FAIL ' + name + '\n     ' + String(e.stack || e).split('\n').slice(0, 8).join('\n     ')); }
  await cx.close(); m.close();
}
const desk = 'd-desk', norway = '#/files/d-desk/Photos/Norway%202026';
const until = async (fn, what) => { for (let i = 0; i < 80; i++) { if (await fn()) return; await new Promise(r => setTimeout(r, 50)); } assert.fail('never happened: ' + what); };

await test('first run: sign in, choose folders, add a device, recovery code', { scene: 'welcome' }, async ({ p, w, btn, text, poke }) => {
  await btn('Continue with Google').click();
  await text('Waiting for the browser').waitFor();
  w.phase = 'approve'; w.approve = { code: '', opened: false, error: '' }; poke();
  await p.getByText('Six digits appear here').waitFor();
  w.approve = { code: '482913', opened: true, error: '' }; poke();
  assert.equal((await p.locator('.digits-out').innerText()).replace(/\s/g, ''), '482913');
  w.phase = 'ready'; poke();
  await text('Suggested').waitFor();
  assert.equal(Object.keys(w.folderPaths).length, 0, 'nothing is chosen for the person');
  await btn('Add Documents').click();
  await text('/home/mara/Documents').waitFor();
  await p.locator('.gate').getByRole('button', { name: 'Choose another folder' }).click();
  await p.locator('.pick-list').getByText('Pictures').click();
  await p.locator('.pick-list').getByText('Norway 2026').click();
  await p.locator('.pick-where', { hasText: 'Norway 2026' }).waitFor();
  await btn('Add this folder').click();
  await until(() => w.folderPaths['Norway 2026'], 'the picked folder is shared');
  await btn('Continue').click();
  assert.ok(!w.log.includes('POST /api/app/invites'), 'no join code is made before it is asked for');
  await btn('Show QR code').click();
  await p.locator('.join-code').waitFor();
  // a device that joins moves the setup along
  w.ds.push({ ...world().ds[1] }); poke();
  await btn('I saved it').waitFor();
  assert.match(await p.locator('.code-big').first().innerText(), /^BR-/);
  assert.equal(w.recovery, false);
  poke(); await p.waitForTimeout(150); poke(); await p.waitForTimeout(150);
  assert.equal(w.log.filter(l => l === 'POST /api/app/recovery').length, 1, 'news from the node never replaces the code on show');
  await btn('I saved it').click();
  await p.getByRole('heading', { name: 'Files', level: 1 }).waitFor();
  assert.equal(w.recovery, true);
});
await test('a device that asks to join during setup is shown on every step', { scene: 'alone', before: w => { w.folderPaths = {}; w.ds[0].tree = new Map(); } }, async ({ p, w, btn, poke }) => {
  const ask = id => { w.joins = [{ id, kind: 'mac', created: w.t, ip: '84.210.14.9' }]; poke(); }, note = p.getByText('A new device wants to join.');
  await p.getByText('Suggested').waitFor();
  assert.equal(await note.count(), 0);
  ask('j1'); await note.waitFor();
  w.joins = []; poke(); await until(async () => !await note.count(), 'it goes when the device stops asking');
  await btn('Not now').click();
  await btn('Show QR code').click(); await p.locator('.join-code').waitFor();
  ask('j2'); await note.waitFor();
  assert.ok(await p.evaluate(() => document.querySelector('.asks').getBoundingClientRect().bottom < document.querySelector('.join').getBoundingClientRect().top), 'above the code');
  assert.ok(await p.locator('.join-code').isVisible(), 'the code on show stays');
  await btn('Review').click();
  await p.locator('.digits').fill('482913'); await btn('Approve').click();
  await p.getByRole('heading', { name: 'Save your recovery code' }).waitFor(); // moved on by itself
  await btn('Done').click(); await until(async () => !await p.locator('dialog').count(), 'the question closes');
  await btn('I saved it').waitFor();
  ask('j3'); await note.waitFor(); await btn('Review').waitFor();
  assert.equal(w.log.filter(l => l === 'POST /api/app/recovery').length, 1);
});
await test('a second device never replaces the recovery code during setup', { scene: 'alone', before: w => { w.elsewhere = true; w.folderPaths = {}; w.ds[0].tree = new Map(); w.ds.push(world().ds[1]); } }, async ({ p, w, btn, go }) => {
  await btn('Not now').click();
  await p.getByRole('heading', { name: 'Files', level: 1 }).waitFor();
  await go('#/settings');
  await p.getByText('A code saved on another device still works.', { exact: false }).waitFor();
  await btn('Make recovery code').click(); await p.getByText('stops working').waitFor(); await btn('Cancel').click();
  assert.ok(!w.log.includes('POST /api/app/recovery'));
});
await test('own server: typed, checked, named, and back', { scene: 'welcome' }, async ({ p, w, btn, text, poke }) => {
  assert.equal(await p.locator('.gate .server').count(), 0, 'the app\u2019s own server isn\u2019t named');
  await btn('Continue with Apple').waitFor();
  await btn('Use my own server').click();
  const field = p.getByRole('textbox', { name: 'Server address' });
  assert.equal(await field.getAttribute('placeholder'), 'connect.example.com');
  await field.fill('off.example.org'); await btn('Use this server').click();
  await p.locator('dialog').getByText('No server found at off.example.org. Check the address, and that the server is running.').waitFor();
  assert.equal(await field.inputValue(), 'off.example.org', 'what was typed stays');
  await field.fill('connect.home.example:8443'); await p.keyboard.press('Enter');
  await text('connect.home.example:8443').waitFor();
  await until(async () => !await p.locator('dialog').count(), 'the question closes');
  await btn('Continue with Google').waitFor();
  assert.equal(await btn('Continue with Apple').count(), 0, 'only what the server offers');
  await btn('Continue with Google').click(); await text('Waiting for the browser').waitFor(); await btn('Cancel').click();
  await text('connect.home.example:8443').waitFor();
  w.server = { ...w.server, providers: ['apple', 'dev'] }; poke();
  await btn('Continue without a password').waitFor(); await btn('Continue with Apple').waitFor(); assert.equal(await btn('Continue with Google').count(), 0);
  w.server = { ...w.server, providers: ['password'] }; poke();
  await btn('Sign in with a password').waitFor(); assert.equal(await p.locator('.brands button').count(), 1, 'nothing else to choose');
  await btn('Sign in with a password').click(); await text('Waiting for the browser').waitFor(); await btn('Cancel').click();
  w.server = { ...w.server, providers: [] }; poke(); await btn('Continue in the browser').waitFor();
  await btn('Change server').click(); assert.equal(await field.inputValue(), 'connect.home.example:8443'); await btn('Cancel').click();
  await btn('Use Netspline').click();
  await btn('Continue with Apple').waitFor(); await btn('Use my own server').waitFor();
  assert.equal(await p.locator('.gate .server').count(), 0);
});
await test('settings: a username stands where the email does', { before: w => { w.email = 'mara'; w.provider = 'password'; } }, async ({ p, go }) => {
  await go('#/settings');
  await p.getByText('mara', { exact: true }).waitFor(); await p.getByText('Signed in with a password').waitFor();
});
await test('own server: closing the question gives up on it', { scene: 'welcome', before: w => { w.askDelay = 700; } }, async ({ p, w, btn }) => {
  await btn('Use my own server').click();
  await p.getByRole('textbox', { name: 'Server address' }).fill('slow.example'); await btn('Use this server').click();
  await p.waitForTimeout(100); await btn('Cancel').click();
  await until(() => w.gaveUp, 'the request is dropped');
  assert.equal(w.server.own, false);
});
await test('own server: a build without one leads with it, and shows no button that can only fail', { scene: 'welcome', before: w => { w.server = { address: '', own: false, default: false, providers: null, error: '' }; } }, async ({ p, btn, text }) => {
  await btn('Use my own server').waitFor();
  assert.deepEqual((await p.locator('.gate button').allInnerTexts()), ['Use my own server', 'Use a join code']);
  await btn('Use my own server').click();
  await p.getByRole('textbox', { name: 'Server address' }).fill('connect.home.example'); await btn('Use this server').click();
  await text('connect.home.example').waitFor(); await btn('Continue with Google').waitFor();
  assert.equal(await btn('Use Netspline').count(), 0, 'there is nothing to go back to');
});
await test('own server: one that never answered says so, and its buttons come when it does', { scene: 'welcome', before: w => { w.server = { address: 'connect.home.example', own: true, default: true, providers: null, error: 'No server found at connect.home.example. Check the address, and that the server is running' }; } }, async ({ p, w, btn, text, poke }) => {
  await text('Trying again').waitFor(); await p.getByText('No server found at connect.home.example.').waitFor();
  assert.equal(await btn('Continue with Google').count(), 0);
  w.server = { ...w.server, providers: ['google'], error: '' }; poke();
  await btn('Continue with Google').waitFor();
});
await test('settings name the server only when it is not the app\u2019s own', { hash: '#/settings' }, async ({ p, w, text, poke }) => {
  await text('Recovery code').waitFor();
  assert.equal(await p.getByText('Server', { exact: true }).count(), 0);
  w.server = { address: 'connect.home.example:8443', own: true, default: true, providers: null, error: '' }; poke();
  await text('connect.home.example:8443').waitFor(); await p.getByText('Server', { exact: true }).waitFor();
  assert.equal(await p.getByRole('link', { name: 'Delete account' }).getAttribute('href'), 'https://connect.home.example:8443/account#delete');
  assert.equal(await p.getByRole('button', { name: /server/i }).count(), 0, 'it can\u2019t be changed on an account');
});
await test('own server: adding a device says to choose it there', { hash: '#/devices' }, async ({ p, w, btn, text, poke }) => {
  await btn('Add device').click();
  await p.getByText('Sign in there with the same account, then approve it here.').waitFor();
  await btn('Close').click();
  w.server = { address: 'connect.home.example', own: true, default: true, providers: null, error: '' }; poke();
  await btn('Add device').click();
  await p.locator('.panel').getByText('There, choose Use my own server and type connect.home.example. Sign in with the same account').waitFor();
});
await test('a join code that is not one is explained without asking the server', { scene: 'welcome' }, async ({ p, w, btn }) => {
  await btn('Use a join code').click();
  await p.getByRole('textbox', { name: 'Join code' }).fill('hello');
  await btn('Join').click();
  await p.getByText('A join code starts with BJ-').waitFor();
  assert.ok(!w.log.some(l => l.includes('/join')));
  await p.getByRole('textbox', { name: 'Join code' }).fill('BJ-7Q2M-XK9D-4TWA@abc');
  await btn('Join').click();
  await p.getByText('Suggested').waitFor();
});
await test('being approved: the person confirms on this device, nothing goes on by itself', { scene: 'approve' }, async ({ p, w, btn, poke }) => {
  await p.locator('.digits-out').waitFor();
  w.approve = { code: '482913', opened: true, error: '', ask: 'confirm' }; poke();
  await p.getByRole('heading', { name: 'Does your other device say \u201cApproved\u201d with these digits?' }).waitFor();
  assert.equal((await p.locator('.digits-out').innerText()).replace(/\s/g, ''), '482913', 'the digits stay');
  const [no, yes] = [await btn('No').boundingBox(), await btn('Yes, the same').boundingBox()];
  assert.ok(Math.abs(no.width - yes.width) < 1 && no.height === yes.height, 'both answers are as easy to hit');
  assert.equal(await btn('No').evaluate(e => getComputedStyle(e).backgroundColor), await btn('Yes, the same').evaluate(e => getComputedStyle(e).backgroundColor));
  await btn('Yes, the same').click(); await p.keyboard.press('Enter'); // a tap or key meant for the screen before
  await p.waitForTimeout(700); assert.equal(w.answers, undefined);
  await btn('No').click();
  await until(() => w.answers?.[0] === 'no', 'no is sent');
  w.approve = { code: '', opened: false, error: 'Someone may be interfering with the connection.', ask: 'again' }; poke();
  await p.getByText('Someone may be interfering').waitFor();
  await p.waitForTimeout(400); assert.equal(w.answers.length, 1, 'it never tries again by itself');
  await btn('Try again').click();
  await until(() => w.answers[1] === 'again', 'again is sent');
  w.approve = { code: '771204', opened: true, error: '', ask: 'confirm' }; poke();
  await btn('Yes, the same').waitFor(); await p.waitForTimeout(700); await btn('Yes, the same').click();
  await p.getByRole('heading', { name: 'Joining your account' }).waitFor();
  assert.equal(w.answers[2], 'yes');
  w.phase = 'ready'; poke(); await p.getByText('Suggested').waitFor();
});
await test('a recovery code that stopped working is asked for again', { hash: '#/files', before: w => { w.recovery = true; w.alert = 'The recovery code was replaced on Attic NAS. If that wasn\u2019t you, remove that device now.'; w.codeBy = 'd-lap'; } }, async ({ p, w, btn, go }) => {
  await p.getByRole('link', { name: 'Show devices' }).waitFor();
  w.recovery = false;
  await p.reload();
  await btn('Make a new code').click();
  await btn('I saved it').click();
  await until(async () => !await p.getByText('Check your recovery code.').count(), 'the notice ends');
  assert.equal(w.recovery, true);
  await go('#/devices/d-lap');
  await btn('Remove from account').click(); await p.getByLabel(/^Type /).fill('Kitchen laptop'); await btn('Remove device').click();
  await p.getByRole('heading', { name: 'Save a new recovery code' }).waitFor();
  await btn('I saved it').click();
  await until(() => w.recovery, 'the new code is saved');
});
await test('a notice with two buttons stays readable on a folded phone', { size: [412, 915], touch: true, before: w => { w.alert = 'The recovery code was replaced on Attic NAS. If that wasn\u2019t you, remove that device now.'; } }, async ({ p, btn }) => {
  await btn('Make a new code').waitFor();
  const b = await p.locator('.notice p').boundingBox();
  assert.ok(b.width > 250 && b.height < 120, `the text is ${Math.round(b.width)} by ${Math.round(b.height)}`);
});
await test('drive: changes that could not be saved elsewhere', { hash: '#/settings', before: w => { w.outbox = [{ id: 'a1', path: 'Attic NAS/Music/Trio/notes.txt', size: 2100, mtime: w.t * 1000, sent: 0, state: 'failed', error: 'The folder this file belongs in is gone' }, { id: 'b2', path: 'Attic NAS/Films/cover.jpg', size: 2e6, mtime: w.t * 1000, sent: 0, state: 'failed', error: 'The disk of that device is full. The app tries again every few minutes' }, { id: 'c3', path: 'Kitchen laptop/Recipes/Plum cake.pdf', size: 3e5, mtime: w.t * 1000, sent: 0, state: 'waiting' }]; } }, async ({ p, w, btn }) => {
  await p.getByText('1 change still to send').waitFor();
  await btn('Show changes that couldn\u2019t be saved').click();
  await p.getByText('The folder this file belongs in is gone.').waitFor(); await p.getByText('Waiting for Kitchen laptop').waitFor();
  await btn('Discard: notes.txt').click();
  await p.getByRole('heading', { name: 'Discard notes.txt?' }).waitFor();
  await btn('Cancel').click(); assert.equal(w.settled, undefined);
  await btn('Discard: notes.txt').click(); await btn('Discard change').click();
  await until(() => w.settled?.[0] === 'discard a1', 'it is discarded');
  await btn('Save to Downloads: Plum cake.pdf').click(); await until(() => w.settled[1] === 'save c3', 'a copy is saved');
  await btn('Try again: cover.jpg').click(); await p.getByText('Sending', { exact: true }).waitFor();
  assert.equal(w.settled[2], 'retry b2');
});
await test('an approval that broke off sends the person to the other device first', { scene: 'approve' }, async ({ p, w, btn, poke }) => {
  w.approve = {}; w.phase = 'signin'; w.signin = { url: '', user_code: '', error: 'Look at Devices on your other device first. If this device is already listed there, remove it. Then sign in again here.', declined: true }; poke();
  await p.getByRole('heading', { name: 'This device wasn\u2019t added' }).waitFor();
  await p.getByText('If this device is already listed there, remove it').waitFor();
  await btn('Continue with Google').click();
  await p.getByText('Waiting for the browser').waitFor();
});
await test('approve: on a server that is a NAS, any browser will do', { scene: 'approve', before: w => { w.approve = { waiting: 'device', at: 'https://nas.example.com/?view=devices' }; } }, async ({ p, w, poke }) => {
  await p.getByRole('heading', { name: 'Approve this device', exact: true }).waitFor();
  await p.getByText('nas.example.com').waitFor();
  w.approve.code = '482913'; poke();
  await p.getByRole('heading', { name: 'Type these digits where you approve this device' }).waitFor();
});
await test('devices: the NAS that runs the account can\u2019t be removed', { hash: '#/devices/d-nas', before: w => { w.ds.find(d => d.id === 'd-nas').manager = true; } }, async ({ p }) => {
  await p.locator('.side').getByText('Recently deleted').waitFor();
  assert.equal(await p.getByText('Remove from account').count(), 0);
});
await test('no device left that can approve: the recovery code, then a look at the list', { scene: 'approve', before: w => { w.approve = { code: '', error: '', ask: '', waiting: 'connect' }; } }, async ({ p, w, btn, poke }) => {
  await p.getByText('Looking up your devices').waitFor();
  w.approve.error = 'Can\u2019t reach Netspline Connect'; poke(); await p.getByText('Trying again').waitFor();
  w.approve = { waiting: 'code' }; poke();
  await p.getByRole('heading', { name: 'None of your devices can approve this one' }).waitFor();
  w.ds = world('check').ds; w.newCode = 'used';
  await btn('Use recovery code').click();
  await p.getByRole('textbox', { name: 'Recovery code' }).fill('BR-4N8T-Q2XV-9KDM'); await btn('Recover account').click();
  await p.getByRole('heading', { name: 'Are these devices all still yours?' }).waitFor();
  await p.getByText('Attic NAS').waitFor(); await p.getByText(/^Linux.*last seen/).waitFor();
  await btn('All of these are mine').click(); await p.waitForTimeout(100);
  assert.ok(!w.log.includes('POST /api/app/check'), 'a tap meant for the screen before does nothing');
  await btn('Remove Kitchen laptop').click(); await btn('Remove device').click();
  await p.getByRole('heading', { name: 'Is this device still yours?' }).waitFor();
  await p.waitForTimeout(700); await btn('It\u2019s mine').click();
  await btn('Not now').click();
  await btn('I saved it').click(); // a new code, although this device joined others
  await p.getByRole('heading', { name: 'Files', level: 1 }).waitFor();
  assert.equal(w.newCode, '');
});
await test('the list of devices is redrawn if it changes during the check', { scene: 'check' }, async ({ p, w, btn, poke }) => {
  await btn('All of these are mine').waitFor(); await p.waitForTimeout(700);
  w.ds = [...w.ds, { ...world().ds[2] }]; // the app hasn't heard yet
  await btn('All of these are mine').click();
  await p.getByText(/MacBook/).waitFor();
  assert.equal(w.phase, 'check'); poke();
  await p.waitForTimeout(700); await btn('All of these are mine').click();
  await until(() => w.phase === 'ready', 'the check ends');
});
await test('two notices at once, each with its own end', { hash: '#/files', before: w => { w.recovery = true; w.newCode = 'gone'; w.links = 'A device you removed had made links that still work.'; } }, async ({ p, btn }) => {
  await p.getByText('Check your links.').waitFor(); await p.getByText('Make a new recovery code.').waitFor();
  await btn('Make a new code').click(); await btn('I saved it').click();
  await until(async () => !await p.getByText('Make a new recovery code.').count(), 'the one about the code ends');
  await p.getByText('Check your links.').waitFor();
  await btn('Done').click();
  await until(async () => !await p.getByText('Check your links.').count(), 'and the other');
});
await test('the last device that can approve says so before it signs out', { hash: '#/settings', before: w => { w.ds = w.ds.slice(0, 2); } }, async ({ p, w, btn }) => {
  const d = p.locator('dialog');
  await btn('Sign out').click();
  await d.getByText('You\u2019d have no way back into this account.').waitFor();
  await d.getByRole('button', { name: 'Make recovery code' }).click(); await btn('I saved it').click();
  await d.getByText('Your recovery code is the only way back').waitFor();
  assert.equal(w.out, undefined);
  await d.getByRole('button', { name: 'Sign out' }).click();
  await btn('Continue with Google').waitFor();
  assert.equal(w.out.last_manager, true);
});
await test('removed from the account', { scene: 'removed' }, async ({ p, btn }) => {
  await p.getByRole('heading', { name: 'This device was removed from your account' }).waitFor();
  await btn('Continue with Apple').waitFor();
});

await test('files: every device, then into a folder and back', {}, async ({ p, text }) => {
  await text('Home network').waitFor(); await text('Through Netspline Connect').waitFor(); await p.getByText('Offline since').waitFor();
  await p.locator('main').getByText('Photos', { exact: true }).click();
  await p.getByRole('heading', { name: 'Photos' }).waitFor();
  await p.getByRole('link', { name: 'Norway 2026' }).click();
  await p.getByRole('heading', { name: 'Norway 2026' }).waitFor();
  await p.goBack();
  await p.getByRole('heading', { name: 'Photos' }).waitFor();
});
await test('files: a slow folder keeps the old list until the new one is there', { hash: '#/files/d-desk/Photos' }, async ({ p, w, names }) => {
  await p.getByRole('link', { name: 'Garden' }).waitFor();
  await p.waitForTimeout(100);
  w.ds[0].slow = 700;
  await p.getByRole('link', { name: 'Garden' }).click();
  await p.waitForTimeout(350);
  assert.ok((await names()).includes('Garden'), 'the old list is still up');
  assert.ok(await p.locator('.progress').isVisible());
  await p.getByRole('link', { name: 'Tomatoes in July.jpg' }).waitFor();
  assert.equal(await p.locator('.progress').isVisible(), false);
  // going back is instant, from the listing already read
  await p.goBack();
  await p.waitForTimeout(60);
  assert.ok((await names()).includes('Garden'));
});
await test('files: 12,000 pictures draw only what is on screen', { hash: '#/files/d-nas/Camera%20archive' }, async ({ p }) => {
  await p.locator('.files[aria-rowcount="12000"] .file').first().waitFor();
  assert.ok(await p.locator('.files .file').count() < 60);
  await p.locator('.files .file').first().focus();
  await p.keyboard.press('End');
  await p.getByRole('link', { name: 'IMG_11999.jpg' }).waitFor();
  assert.ok(await p.locator('.files .file').count() < 60);
  await p.locator('[aria-rowindex="12000"]').evaluate(e => { if (document.activeElement !== e) throw new Error('focus was lost'); });
  const y = await p.evaluate(() => scrollY);
  await p.getByRole('link', { name: 'IMG_11998.jpg' }).dblclick(); await p.locator('.viewer').waitFor(); await p.keyboard.press('Escape');
  await until(async () => Math.abs(await p.evaluate(() => scrollY) - y) < 100, 'the place in the list is kept');
});
await test('files: a name can\u2019t turn itself around, or run', { hash: '#/files/d-desk/Documents', before: w => { for (const n of ['photo\u202egpj.exe', '<img src=x onerror=boom()>.txt']) w.ds[0].tree.set('Documents/' + n, { ...w.ds[0].tree.get('Documents/Budget.xlsx') }); } }, async ({ p, names }) => {
  await p.getByRole('link', { name: 'Budget.xlsx' }).waitFor();
  const all = await names();
  assert.ok(all.includes('photo_gpj.exe'), all.join()); assert.ok(all.includes('<img src=x onerror=boom()>.txt'), all.join());
  await p.locator('.file', { hasText: 'photo_gpj' }).click();
  await p.getByRole('heading', { name: 'photo_gpj.exe' }).waitFor();
  assert.equal(await p.locator('main img[src="x"]').count(), 0);
});
await test('files: sort, keyboard selection, delete and undo', { hash: '#/files/d-desk/Documents' }, async ({ p, w, btn, names }) => {
  await p.getByRole('link', { name: 'Budget.xlsx' }).waitFor();
  await p.getByRole('button', { name: /^Sort by size/ }).click();
  assert.equal((await names()).filter(n => n.includes('.'))[0], 'Rental agreement 2026.pdf');
  await p.getByRole('button', { name: /^Sort by name/ }).click();
  await p.locator('.file', { hasText: 'Budget.xlsx' }).focus();
  await p.keyboard.press(' '); await p.keyboard.press('ArrowDown'); await p.keyboard.press(' ');
  await p.getByText('2 selected').waitFor();
  await p.keyboard.press('Delete');
  await p.getByText('Deleted 2 items').waitFor();
  assert.ok(!w.ds[0].tree.has('Documents/Budget.xlsx') && !w.ds[0].tree.has('Documents/export.js'));
  assert.ok(!(await names()).includes('Budget.xlsx'));
  await btn('Undo').click();
  await p.getByRole('link', { name: 'Budget.xlsx' }).waitFor();
  assert.ok(w.ds[0].tree.has('Documents/export.js'));
});
await test('files: new folder, rename, move, and a name that is taken', { hash: '#/files/d-desk/Documents' }, async ({ p, w, btn, act }) => {
  const f = p.locator('dialog input');
  await btn('New folder').click(); await f.fill('Taxes'); await btn('Create').click();
  await p.getByText('already there').waitFor();
  await f.fill('a/b'); await btn('Create').click(); await p.getByText('can\u2019t contain').waitFor();
  await f.fill('Receipts'); await btn('Create').click();
  await p.getByRole('link', { name: 'Receipts' }).waitFor();
  await act('export.js', 'Rename'); await f.fill('parts.js'); await btn('Rename').click();
  await p.getByRole('link', { name: 'parts.js' }).waitFor();
  await act('parts.js', 'Move');
  await p.locator('.pick-list').getByText('Receipts').click();
  await btn('Move here').click();
  await p.getByText('Moved parts.js to Receipts', { exact: true }).waitFor();
  assert.ok(w.ds[0].tree.has('Documents/Receipts/parts.js'));
});
await test('upload: progress, a dropped connection, and carrying on', { hash: '#/files/d-desk/Projects/Lamp' }, async ({ p, w, btn }) => {
  w.failPut = 1; w.putDelay = 60;
  const body = Buffer.alloc(9 << 20, 7); body.write('start'); body.write('end', body.length - 3);
  const [fc] = await Promise.all([p.waitForEvent('filechooser'), btn('Upload').click()]);
  await fc.setFiles([{ name: 'shade.stl', mimeType: 'model/stl', buffer: body }, { name: 'README.md', mimeType: 'text/plain', buffer: Buffer.from('new') }]);
  await p.getByText('2 files uploaded').waitFor({ timeout: 9000 });
  const got = w.ds[0].tree.get('Projects/Lamp/shade.stl');
  assert.ok(got.data.equals(body), 'every byte arrived once, in order');
  await btn('Show transfers').click(); await p.getByText('Saved as README (2).md').waitFor();
  await p.getByRole('link', { name: 'shade.stl' }).waitFor();
});
await test('upload: closed half way, the same file goes on from there', { hash: '#/files/d-desk/Projects/Lamp' }, async ({ p, w, btn }) => {
  const file = async () => p.evaluate(() => { const b = new Uint8Array(10 << 20).fill(3); b[b.length - 1] = 9; const t = new DataTransfer(); t.items.add(new File([b], 'big.bin', { lastModified: 1e12 })); document.querySelector('.content[data-dev]').dispatchEvent(new DragEvent('drop', { dataTransfer: t, bubbles: true, cancelable: true })); });
  await btn('Upload').waitFor();
  w.putDelay = 250;
  await file();
  await until(() => [...w.ds[0].up.values()][0]?.off >= 4 << 20, 'the first piece');
  p.on('dialog', d => d.accept());
  await p.reload();
  await btn('Upload').waitFor();
  await until(() => p.evaluate(() => !document.querySelector('.tray')), 'a fresh page'); await p.locator('.content[data-dev]').waitFor();
  const before = [...w.ds[0].up.values()][0].off;
  assert.ok(before < 10 << 20);
  await file();
  await p.getByText('1 file uploaded').waitFor({ timeout: 6000 });
  assert.equal(w.log.filter(l => l.endsWith('/api/uploads')).length, 1, 'no second upload was started');
  const d = w.ds[0].tree.get('Projects/Lamp/big.bin').data;
  assert.equal(d.length, 10 << 20); assert.equal(d[d.length - 1], 9);
});
await test('viewer: pictures, text, sound, PDF, a broken file, next and previous', { hash: '#/files/d-desk/Documents' }, async ({ p, go, btn }) => {
  await p.getByRole('link', { name: 'export.js' }).click(); // once shows it beside the list, twice opens it
  await p.locator('.preview pre', { hasText: 'parts list' }).waitFor(); assert.equal(await p.locator('.viewer').count(), 0);
  await p.getByRole('link', { name: 'export.js' }).click();
  await p.locator('.viewer pre', { hasText: 'parts list' }).waitFor();
  await p.keyboard.press('Escape');
  await until(async () => !await p.locator('.viewer').count(), 'Escape closes it');
  assert.equal(await p.evaluate(() => document.activeElement.textContent.includes('export.js')), true, 'focus goes back to the file');
  await p.getByRole('link', { name: 'Broken picture.jpg' }).dblclick();
  await p.getByText('didn\u2019t send this file').waitFor();
  await p.keyboard.press('ArrowRight');
  await p.locator('.viewer').getByText('There\u2019s no preview for this kind of file').waitFor();
  await p.locator('.viewer').getByRole('button', { name: 'Close' }).click();
  await go('#/files/d-desk/Documents?open=Interview.wav'); await p.locator('.viewer audio').waitFor();
  await go('#/files/d-desk/Documents?open=Rental%20agreement%202026.pdf'); await p.locator('.viewer').locator('iframe, .none').first().waitFor();
  await go('#/files/d-desk/Documents?open=export.js');
  await btn('Delete').click(); await p.getByText('Deleted export.js', { exact: true }).waitFor();
  await btn('Undo').click({ timeout: 2000 }); // reachable although the viewer is modal
  await p.getByText('Put back', { exact: true }).waitFor();
  await go(norway + '?open=DSC_4103.jpg');
  await p.locator('.viewer img').waitFor();
  await btn('Next').click();
  await p.locator('#v-name', { hasText: 'DSC_4106.jpg' }).waitFor();
  assert.match(p.url(), /open=DSC_4106/);
  await p.goBack();
  await until(async () => !(await p.locator('#v-name').count()) || !(await p.locator('#v-name').textContent()).includes('4106'), 'back leaves the picture');
});
await test('viewer: a form takes its place, never a second dialog on top', { hash: '#/files/d-desk/Documents?open=export.js' }, async ({ p, w, btn }) => {
  const v = p.locator('.viewer'), n = () => p.locator('dialog[open]').count();
  await v.getByRole('button', { name: 'Share' }).click(); await v.getByRole('button', { name: 'Make link' }).waitFor(); assert.equal(await n(), 1);
  await p.keyboard.press('ArrowRight'); await p.keyboard.press('Delete'); assert.equal(await p.locator('#v-name').textContent(), 'export.js');
  await v.getByRole('button', { name: 'Make link' }).click(); await v.getByRole('button', { name: 'Copy link' }).waitFor();
  await p.keyboard.press('Escape'); await v.getByRole('button', { name: 'Copy link' }).waitFor({ state: 'detached' }); assert.equal(await n(), 1, 'the file is still open');
  await btn('More actions').click(); await p.getByRole('menuitem', { name: 'Rename' }).click(); await v.getByLabel('Name', { exact: true }).fill('import.js'); assert.equal(await n(), 1);
  await v.getByRole('button', { name: 'Rename' }).click(); await until(() => w.ds[0].tree.has('Documents/import.js'), 'renamed');
});
await test('downloads: a file as itself, a folder as a zip', { hash: '#/files/d-desk/Photos' }, async ({ p, act }) => {
  const get = async (n, i) => (await Promise.all([p.waitForEvent('download'), act(n, i)]))[0].suggestedFilename();
  assert.equal(await get('Cover.jpg', 'Download'), 'Cover.jpg');
  assert.match(await get('Garden', 'Download as zip'), /\.zip$/);
});
await test('downloads in the desktop window go through Netspline', { hash: '#/files/d-desk/Photos', before: w => { w.shell = true; } }, async ({ p, w, act, btn, poke }) => {
  await act('Garden', 'Download as zip');
  await btn('Show transfers').click(); await p.getByText('977 KB of 3.8 MB').waitFor();
  Object.assign(w.saves[0], { state: 'done', done: 4e6 }); poke();
  await btn('Show').click();
  await until(() => w.shown?.save === 1, 'its folder opens');
  await btn('Clear transfers').click();
  await until(async () => !await p.locator('.tray').count(), 'the panel goes away');
});
await test('a join link fills in the code but never joins by itself', { scene: 'welcome', hash: '#join%3Fcode=BJ-7Q2M-XK9D%2540abc%2523my.example' }, async ({ p, w }) => {
  await p.getByRole('textbox', { name: 'Join code' }).waitFor();
  assert.equal(await p.getByRole('textbox', { name: 'Join code' }).inputValue(), 'BJ-7Q2M-XK9D@abc#my.example');
  assert.ok(!w.log.some(l => l.startsWith('POST')));
});
await test('search: grouped by device, honest about the one that is off', {}, async ({ p }) => {
  await p.getByLabel('Search all devices').waitFor();
  await p.keyboard.press('/');
  await p.keyboard.type('budget');
  for (const n of ['Budget.xlsx', '02 Budget blues.mp3', 'Autumn budget.pdf']) await p.getByRole('link', { name: n }).waitFor();
  await p.getByText('is offline, so its files aren\u2019t searched').waitFor();
  assert.equal(await p.evaluate(() => document.activeElement.id), 'q', 'typing is never interrupted');
  await p.getByLabel('Search all devices').fill('nothing like this');
  await p.getByText('Nothing found for').waitFor();
});
await test('a sleeping device says so, and its files open when it is back', { hash: '#/files/d-lap' }, async ({ p, w, poke }) => {
  await p.getByRole('heading', { name: 'Kitchen laptop is offline' }).waitFor();
  Object.assign(w.ds[4], { online: true, link: 'home' }); poke();
  await p.locator('main').getByRole('link', { name: 'Recipes' }).waitFor();
});
await test('links: only for certain people, and what a device that can\u2019t do that shows', { scene: 'nas', size: [1440, 900], hash: '#/files/d-nas/Photos', before: w => { w.people.mail = true; } }, async ({ p, w, btn, act }) => {
  await act('Garden', 'Share link'); await btn('Make link').waitFor();
  assert.equal(await p.getByLabel('Email address').count() && await p.getByLabel('Email address').isVisible(), false);
  await p.getByRole('radio', { name: 'Only these people' }).check({ force: true });
  const n = w.ds[0].shares.length, email = p.getByLabel('Email address');
  await btn('Make link').click(); await p.getByText('Add an email address first').waitFor();
  await email.fill('mom'); await email.press('Enter'); await p.getByText('mom isn\u2019t an email address').waitFor();
  await email.fill('mom@example.com, dad@example.com'); await email.press('Enter'); await btn('Remove dad@example.com').waitFor();
  await email.fill('lena@example.com'); // typed and not added
  await p.getByRole('switch', { name: 'Email them the link' }).check({ force: true });
  await btn('Make link').click(); await btn('Copy link').waitFor();
  const s = w.ds[0].shares[0];
  assert.deepEqual([s.people, s.mailed], [['mom@example.com', 'dad@example.com', 'lena@example.com'], true]);
  await p.getByText('for 3 people').waitFor();
  assert.equal(await p.getByRole('switch', { name: 'Email them the link' }).isVisible(), false);
  await btn('Remove dad@example.com').click(); await until(() => s.people.length === 2, 'taken off');
  await email.fill('dad@example.com'); await email.press('Enter'); await until(() => s.people.length === 3, 'added');
  for (const a of ['mom', 'lena', 'dad']) await btn(`Remove ${a}@example.com`).click();
  await p.getByText('nobody can open it yet').waitFor(); assert.ok(s.limited, 'an empty list isn\u2019t everyone');
  await p.getByRole('radio', { name: 'Anyone with the link' }).check({ force: true }); await until(() => !s.limited, 'open again');
  await btn('Close').first().click();
  w.people = null; await p.goto(p.url().split('#')[0] + '#/links'); await p.reload(); await btn('Receive files').first().click();
  await btn('Make link').waitFor(); assert.equal(await p.getByText('Who can open it').first().isVisible(), false);
});
await test('a device that drops out leaves its list up, and says from when', { hash: '#/files/d-mac/Work' }, async ({ p, w, poke, btn }) => {
  await p.getByRole('link', { name: 'Notes.md' }).waitFor();
  Object.assign(w.ds[2], { online: false, link: 'offline' }); poke();
  await p.getByText('This is the list from').waitFor();
  await p.getByRole('link', { name: 'Notes.md' }).waitFor();
  assert.equal(await btn('Upload').count(), 0);
});
await test('links: to what is on a computer or a phone, at the server\u2019s address', { scene: 'nas', hash: '#/files/d-desk/Documents' }, async ({ p, w, btn, act }) => {
  await act('Project budget.xlsx', 'Share link'); await btn('Make link').waitFor();
  const keep = p.getByRole('switch', { name: 'Keep a copy on Atlas' });
  assert.equal(await keep.isChecked(), false, 'a computer is on often enough');
  await p.getByText('Who can open it').waitFor();
  await btn('Make link').click(); await btn('Copy link').waitFor();
  const s = w.ds[0].shares[0];
  assert.deepEqual([s.on_device, s.path, s.keep, w.ds[1].shares.length], ['d-desk', 'Documents/Project budget.xlsx', false, 0]);
  await p.getByText('opens while Studio PC is on').waitFor();
  await keep.check({ force: true }); await until(() => s.keep, 'a copy is wanted');
  await p.getByRole('button', { name: 'Close' }).first().click(); await act('Project budget.xlsx', 'Share link');
  await btn('Copy link').waitFor(); // the one it has is found on the server
  await p.goto(p.url().split('#')[0] + '#/files/d-phone/Camera'); await act('PXL_20261224_101522.jpg', 'Share link');
  await until(() => keep.isChecked(), 'a phone sleeps');
  await p.goto(p.url().split('#')[0] + '#/links');
  await p.getByText('Waits for Mara\u2019s laptop').waitFor();
  assert.equal(await p.getByText('is offline, so its links').count(), 0);
});
await test('links: a server too old for other devices leaves them where they were', { scene: 'nas', hash: '#/files/d-desk/Documents', before: w => { delete w.people.devices; } }, async ({ p, w, btn, act }) => {
  await act('Project budget.xlsx', 'Share link'); await btn('Make link').click(); await btn('Copy link').waitFor();
  assert.equal(w.ds[1].shares[0].path, 'Documents/Project budget.xlsx'); assert.equal(w.ds[1].shares[0].on_device, undefined);
  assert.equal(await p.getByRole('switch', { name: /Keep a copy/ }).count(), 0);
});
await test('links: make one with a tap, change it, turn it off, undo', { hash: '#/files/d-desk/Documents' }, async ({ p, w, btn, act }) => {
  await act('Budget.xlsx', 'Share link');
  await btn('Make link').waitFor();
  assert.equal(w.ds[0].shares.length, 2, 'opening the sheet shares nothing');
  await btn('Make link').click();
  await p.getByAltText('QR code for this link').waitFor();
  const s = w.ds[0].shares[0];
  assert.equal(s.path, 'Documents/Budget.xlsx');
  assert.equal(Math.round((s.expires - s.created) / 86400), 7, 'it ends by default');
  await btn('Copy link').click();
  assert.match(await p.evaluate(() => navigator.clipboard.readText()), new RegExp(s.id));
  await p.getByRole('radio', { name: 'Never' }).check();
  await until(() => s.expires === 0, 'the new end is saved');
  await p.getByRole('switch', { name: 'Password' }).click();
  await p.getByLabel('Password for this link').fill('rain'); await p.keyboard.press('Tab');
  await until(() => s.has_password, 'the password is saved');
  await btn('Turn off').click();
  await until(() => s.revoked, 'it is off');
});
await test('links: all devices, visits, detail', { hash: '#/links' }, async ({ p, text }) => {
  await text('3 visits, 3 downloads').waitFor(); await text('1 visit, 1 download').waitFor();
  await p.getByText('Kitchen laptop is offline, so its links don\u2019t open').waitFor();
  await p.getByRole('link', { name: /The Long Winter/ }).first().click();
  await p.getByRole('heading', { name: 'The Long Winter (2019).mp4' }).waitFor();
});
await test('devices: approve by six digits, wrong ones first', { hash: '#/files', before: w => { w.joins = [{ id: 'j1', kind: 'mac', created: w.t, ip: '84.210.14.9' }]; } }, async ({ p, w, btn }) => {
  await btn('Review').click();
  await p.getByText('open, change and delete files in every shared folder').waitFor();
  await until(() => w.log.includes('POST /api/app/joins/j1/open'), 'the digits are asked for');
  const f = p.locator('.digits');
  await f.fill('000 000'); await btn('Approve').click();
  await p.getByText('don\u2019t match').waitFor();
  await f.fill('482 913'); await btn('Approve').click();
  const said = p.getByRole('heading', { name: 'Approved' });
  await said.waitFor();
  assert.equal((await p.locator('.panel .digits-out').innerText()).replace(/\s/g, ''), '482913', 'with the digits that were typed');
  assert.ok(await p.locator('.panel .digits-out').evaluate(e => e.scrollWidth <= e.clientWidth), 'and they fit');
  await p.getByText('Now tap Yes on the new device if it shows the same digits.', { exact: false }).last().waitFor();
  assert.equal(w.joins.length, 0);
  await p.waitForTimeout(400); await p.evaluate(() => { location.hash = '#/links'; }); await p.getByRole('heading', { name: 'Links', level: 1 }).waitFor(); assert.ok(await said.isVisible(), 'it stays until it is dismissed');
  await btn('Done').click(); await until(async () => !await said.count(), 'it closes');
});
await test('devices: removing one takes its name typed', { hash: '#/devices/d-lap' }, async ({ p, w, btn }) => {
  await btn('Remove from account').click();
  assert.ok(await btn('Remove device').isDisabled());
  await p.getByLabel(/^Type Kitchen laptop/).fill('kitchen laptop');
  await btn('Remove device').click();
  await until(() => !w.ds.some(d => d.id === 'd-lap'), 'it is gone');
});
await test('devices: each says in words how it is connected', { hash: '#/devices' }, async ({ p }) => {
  await p.locator('.twig').first().waitFor();
  assert.deepEqual((await p.locator('.twig .row-text > .note').allInnerTexts()).map(x => x.split(' since')[0]), ['This device', 'Home network', 'Direct', 'Through Netspline Connect', 'Offline']);
});
const signs = p => p.locator('.stem .way').evaluateAll(all => all.map(x => [x.firstChild.textContent, x.lastChild.textContent]));
await test('the sidebar says how each device is connected', { size: [1440, 900], hash: '#/files' }, async ({ p, w, poke }) => {
  await p.locator('.stem .way').first().waitFor();
  assert.deepEqual((await signs(p)).sort(), [['Direct', 'Direct'], ['Home', 'Home network'], ['Via server', 'Through Netspline Connect']]);
  const at = l => w.ds.find(d => d.link === l);
  Object.assign(at('direct'), { link: 'tailscale' }); Object.assign(at('relay'), { cloudflare: true }); at('home').link = 'vpn';
  poke();
  await p.locator('.stem .way', { hasText: 'Tailscale' }).waitFor();
  assert.deepEqual((await signs(p)).sort(), [['Cloudflare', 'Cloudflare'], ['Tailscale', 'Tailscale'], ['VPN', 'VPN']]);
});
await test('a browser is no nearer to a device than the server it comes through', { scene: 'nas', size: [1440, 900], hash: '#/devices/d-desk' }, async ({ p, w, poke }) => {
  const fact = n => p.locator('.device .row', { hasText: n }).locator('.value');
  await fact('Connection').filter({ hasText: 'Cloudflare' }).waitFor();
  await fact('From Atlas').filter({ hasText: 'Home network' }).waitFor();
  assert.deepEqual(new Set((await signs(p)).map(x => x[1])), new Set(['Cloudflare']));
  Object.assign(w.host, { way: 'home', cloudflare: false }); // opened at its home address
  poke();
  await fact('Connection').filter({ hasText: 'Home network' }).waitFor();
  assert.equal(await fact('From Atlas').count(), 0, 'the same way isn\u2019t said twice');
  Object.assign(w.host, { way: 'relay' });
  poke();
  await fact('Connection').filter({ hasText: 'Through connect.example' }).waitFor();
});
await test('AI: a key is read-only, for chosen folders, and ends', { hash: '#/ai' }, async ({ p, w, btn }) => {
  await p.getByText('Read a file').first().waitFor();
  await btn('Make a key').click();
  await p.locator('.panel').getByLabel('Name', { exact: true }).fill('Desk helper');
  await btn('Make key').click();
  await p.getByText('Tick a folder.').waitFor();
  assert.equal(await p.getByRole('switch', { name: 'Drop-off' }).count(), 0, 'a computer has none');
  await p.locator('.panel').getByLabel('Read Documents', { exact: true }).check();
  await p.getByText('Desk helper can read the folder Documents on Studio PC.').waitFor();
  await btn('Make key').click();
  await p.getByText('isn\u2019t shown again').waitFor();
  const k = w.tokens[0];
  assert.deepEqual([k.scope.folders, k.scope.change], [['Documents'], []]);
  assert.ok(k.expires > w.t);
  for (const t of ['write_text_file', 'delete_item', 'move_item', 'create_share_link']) assert.equal(k.scope.tools[t], 'off');
  assert.ok(!('create_file_drop' in k.scope.tools));
  assert.equal(k.scope.tools.read_text_file, 'on');
  await btn('Done').click();
  await p.getByRole('link', { name: /Desk helper/ }).click();
  await btn('Remove').click(); await p.locator('dialog').getByRole('button', { name: 'Remove' }).click();
  await until(() => !w.tokens.includes(k), 'it is gone');
});
await test('a phone has no files for others: it is on, and nothing says it can\u2019t be reached', { hash: '#/devices/d-phone', before: w => { Object.assign(w.ds.find(d => d.id === 'd-phone'), { link: 'on', folders: 0, away: true }); } }, async ({ p, w, go, text, poke }) => {
  await p.getByRole('heading', { name: 'Pixel 10 Pro Fold', level: 2 }).waitFor();
  assert.equal(await p.locator('.row', { hasText: 'Connection' }).locator('.value').innerText(), 'On');
  assert.equal(await p.getByText('Show its files').count(), 0);
  await p.getByRole('button', { name: 'Remove from account' }).waitFor();
  // an address from before, or typed
  await go('#/files/d-phone');
  await text('Pixel 10 Pro Fold shares no folders').waitFor();
  assert.equal(await p.getByRole('button', { name: 'Try again' }).count(), 0);
  Object.assign(w.ds.find(d => d.id === 'd-phone'), { online: false, link: 'offline' }); poke();
  await p.waitForTimeout(200);
  await text('Pixel 10 Pro Fold shares no folders').waitFor();
  await p.getByRole('button', { name: 'Show device' }).click();
  await p.getByText(/^Offline since/).first().waitFor();
  await go('#/links');
  await p.locator('.row', { hasText: 'Norway 2026' }).first().waitFor();
  await p.waitForTimeout(300);
  assert.equal(await p.locator('main').getByText(/Pixel 10 Pro Fold/).count(), 0, 'it has no links to miss');
  assert.ok(!w.log.some(l => /peer\/d-phone\//.test(l)), 'nobody asked it for anything');
});
await test('AI: one key for folders on other devices only', { hash: '#/ai' }, async ({ p, w, btn }) => {
  await btn('Make a key').click();
  const f = p.locator('.panel'), dev = n => f.locator('.fold-line', { hasText: n }).first();
  await f.getByLabel('Name', { exact: true }).fill('Reader');
  await dev('Kitchen laptop').click(); await f.getByText(/^Offline since .* can be ticked when it can be reached/).waitFor();
  assert.equal(await dev('Pixel 10 Pro Fold').count(), 0, 'phones have no files to read');
  const links = f.getByRole('switch', { name: 'Make links' }); assert.equal(await links.isDisabled(), true, 'nothing here to link to yet');
  await dev('Attic NAS').click(); await f.getByLabel('Read Films').check(); await dev('Attic NAS').click(); await dev('Attic NAS').getByText('Films', { exact: true }).waitFor(); await dev('Attic NAS').click(); await dev('Attic NAS').getByText('Only reading, until changes are allowed').waitFor();
  assert.equal(await f.getByLabel('Change Films').count(), 0, 'that device lets no AI change files'); assert.equal(await links.isDisabled(), true);
  await btn('Make key').click();
  await p.getByText('Keep Studio PC on.').waitFor();
  const s = w.tokens[0].scope;
  assert.deepEqual([s.folders, s.none_here, s.devices, s.device_change], [[], true, { 'd-nas': ['Films'] }, undefined]);
  assert.equal(s.tools.delete_item, 'off');
  await btn('Done').click();
  await p.getByRole('link', { name: /Reader/ }).click();
  await p.locator('.split-detail').getByText('Reader can read the folder Films on Attic NAS.').waitFor();
});
await test('AI: folders in folders: a parent covers what is in it, and one level more can be given below', { hash: '#/ai', before: w => { w.ds.find(d => d.id === 'd-nas').aiChange = true; } }, async ({ p, w, btn }) => {
  await btn('Make a key').click();
  const f = p.locator('.panel'), read = n => f.getByLabel('Read ' + n, { exact: true }), change = n => f.getByLabel('Change ' + n, { exact: true });
  await f.getByLabel('Name', { exact: true }).fill('Both');
  await f.locator('.fold-line', { hasText: 'Projects' }).click(); await read('Lamp').check();
  assert.ok(await read('Projects').evaluate(e => e.indeterminate && !e.checked), 'the parent shows that something in it is ticked'); await f.locator('.leafrow', { hasText: 'Projects' }).first().getByText('Lamp').waitFor();
  await change('Lamp').check(); await read('Projects').check();
  assert.ok(await read('Lamp').isDisabled() && await change('Lamp').isChecked() && !await change('Projects').isChecked());
  await f.locator('.fold-line', { hasText: 'Attic NAS' }).click(); await change('Music').check();
  await btn('Make key').click(); await p.locator('.made').waitFor();
  let s = w.tokens[0].scope;
  assert.deepEqual([s.folders.sort(), s.change, s.devices, s.device_change, s.tools.delete_item], [['Projects', 'Projects/Lamp'], ['Projects/Lamp'], { 'd-nas': ['Music'] }, { 'd-nas': ['Music'] }, 'ask']);
  await btn('Done').click(); await p.getByRole('link', { name: /^Both/ }).click();
  await p.locator('.split-detail .fold-line', { hasText: 'Studio PC' }).click(); await p.locator('.split-detail').getByLabel('Change Projects', { exact: true }).check(); await btn('Save').click();
  await until(() => w.tokens[0].scope.change === null, 'all it reads here'); s = w.tokens[0].scope; assert.deepEqual(s.folders, ['Projects'], 'what is covered isn\u2019t kept twice');
});
await test('AI: the tree by keyboard, and thousands of folders', { hash: '#/ai', before: w => { for (let i = 0; i < 3000; i++) w.ds[0].tree.set(`Projects/n${String(i).padStart(4, '0')}`, { dir: true, size: 0, mtime: w.t }); } }, async ({ p, btn }) => {
  await btn('Make a key').click(); const f = p.locator('.panel'), key = k => p.keyboard.press(k), at = () => p.evaluate(() => document.activeElement.getAttribute('aria-label') || document.activeElement.textContent);
  await f.getByLabel('Read Documents', { exact: true }).waitFor(); await f.getByLabel('Find a folder').focus(); await key('Tab'); assert.match(await at(), /^Studio PC/);
  await key('ArrowDown'); assert.equal(await at(), 'Documents'); await key('Tab'); await key('Space'); assert.ok(await f.getByLabel('Read Documents', { exact: true }).isChecked());
  await key('ArrowDown'); assert.equal(await at(), 'Read Photos'); await key('ArrowDown'); const t = Date.now(); await key('ArrowRight'); await btn('Show 200 more').waitFor(); assert.ok(Date.now() - t < 2500, `took ${Date.now() - t} ms`);
  await key('ArrowDown'); assert.equal(await at(), 'Read Lamp'); await key('ArrowLeft'); assert.equal(await at(), 'Read Projects'); await key('ArrowLeft'); await btn('Show 200 more').waitFor({ state: 'hidden' });
  await f.getByLabel('Find a folder').fill('n2999'); await f.getByLabel('Read n2999').check(); await f.getByLabel('Find a folder').fill(''); await f.locator('.leafrow', { hasText: 'Projects' }).first().getByText('n2999').waitFor();
});
await test('AI: what a key did where, and whether AIs on other devices may change files here', { hash: '#/ai' }, async ({ p, w }) => {
  for (const x of ['On Attic NAS: Films', 'On every device: budget', 'Looked at which devices it can read']) await p.getByText(x, { exact: true }).waitFor();
  await p.locator('main').getByText('Can read 2 folders on Studio PC, read 2 folders on Attic NAS and read the folder Recipes on Kitchen laptop').waitFor();
  await p.getByRole('switch', { name: 'AIs added on your other devices may change files here' }).check(); await until(() => w.ds[0].aiChange, 'allowed');
});
await test('signed out before the server could be told: said until it was', { scene: 'welcome', before: w => { w.leaving = true; } }, async ({ p, w, poke }) => {
  const said = p.getByText('Keep Netspline open here until it\u2019s online again', { exact: false });
  await said.waitFor();
  await p.getByRole('button', { name: 'Continue with Google' }).waitFor();
  w.leaving = false; poke();
  await said.waitFor({ state: 'detached' });
  await p.getByRole('button', { name: 'Continue with Google' }).waitFor();
});
await test('AI: a key is changed, tool by tool', { hash: '#/ai', size: [1440, 900] }, async ({ p, w, btn }) => {
  const f = p.locator('.split-detail');
  await f.getByLabel('Name', { exact: true }).fill('Claude at home'); await f.locator('.fold-line', { hasText: 'Studio PC' }).click(); await f.getByLabel('Read Projects', { exact: true }).uncheck(); await f.getByLabel('Change Documents', { exact: true }).check(); await f.getByText('Choose each tool').click();
  await f.getByRole('radiogroup', { name: 'Create folder' }).getByRole('radio', { name: 'On' }).check({ force: true }); await f.getByLabel('Scripts can use it too').check(); await btn('Save').click();
  await until(() => w.tokens[0].name === 'Claude at home', 'saved'); const s = w.tokens[0].scope;
  assert.deepEqual([s.folders, s.tools.create_folder, s.tools.delete_item, s.api, s.devices['d-nas'], s.devices['d-lap']], [['Documents'], 'on', 'ask', true, ['Films', 'Music'], ['Recipes']]);
});
await test('settings: drive, folders, appearance, recovery code, sign out', { hash: '#/settings', before: w => { w.shell = true; } }, async ({ p, w, btn }) => {
  await p.getByRole('switch', { name: 'Netspline drive' }).click();
  await until(() => !w.drive.on, 'the drive is off');
  await p.getByRole('switch', { name: 'Start with the computer' }).click();
  await until(() => w.auto === true, 'starting with the computer is on');
  await p.getByRole('link', { name: 'Manage' }).click();
  await until(() => w.opened === 'https://connect.example/account', 'web pages open in the browser');
  await p.getByRole('radio', { name: 'Dark' }).check();
  assert.equal(await p.evaluate(() => getComputedStyle(document.body).backgroundColor), 'rgb(22, 24, 28)');
  await p.reload();
  assert.equal(await p.evaluate(() => document.documentElement.dataset.theme), 'dark');
  await btn('Stop sharing').first().click(); await p.locator('dialog').getByRole('button', { name: 'Stop sharing' }).click();
  await until(() => !w.folderPaths.Photos, 'the folder is off');
  await btn('Make recovery code').click(); await btn('I saved it').click();
  await until(() => w.recovery, 'the code is saved');
  await btn('Sign out').click(); await p.locator('dialog').getByRole('button', { name: 'Sign out' }).click();
  await btn('Continue with Google').waitFor();
});
await test('plan ended, and Netspline stopping and coming back', { scene: 'ended' }, async ({ p, m }) => {
  await p.getByText('Your plan ended').waitFor();
  await p.route('**/api/app/state', r => r.abort());
  await p.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await p.getByText('Netspline stopped.').waitFor();
  await p.unroute('**/api/app/state');
  await until(async () => !await p.getByText('Netspline stopped.').count(), 'it notices the return');
  assert.ok(m);
});
await test('names from other devices are text, never markup', { hash: '#/files/d-mac/Shared', before: w => { w.ds[2].tree.set('Shared/<img src=x onerror=alert(1)>.txt', { dir: false, size: 3, mtime: w.t }); w.ds[2].name = '<b>Mac</b>'; } }, async ({ p }) => {
  await p.getByText('<img src=x onerror=alert(1)>.txt').waitFor();
  assert.equal(await p.locator('img[src=x], h1 b, .crumbs b').count(), 0);
});

// ---- receiving and sending with codes ----

const pickIn = p => p.locator('.pick-list');
await test('receive files: a folder on another device, a link, and turning it off', { hash: '#/transfers', size: [1440, 900] }, async ({ p, w, btn }) => {
  await btn('Receive files').first().click();
  await btn('Make link').click(); await p.getByText('Choose the folder first').waitFor();
  await p.locator('.folder-field').click();
  await pickIn(p).getByRole('button', { name: /^Studio PC/ }).waitFor({ state: 'detached' }).catch(() => {});
  await p.getByRole('button', { name: 'Up one folder' }).last().click();
  assert.equal(await pickIn(p).getByText('Pixel 10 Pro Fold').count(), 0, 'a phone has no folders to receive in');
  await pickIn(p).getByRole('button', { name: /^Attic NAS/ }).click();
  assert.ok(await btn('Choose a folder').last().isDisabled(), 'the list of folders itself isn\u2019t one');
  await pickIn(p).getByText('Films').click(); await btn('Save in Films').click();
  await p.getByLabel('Name', { exact: true }).fill('Wedding videos');
  await p.locator('.panel').getByRole('switch', { name: 'Size limit' }).check();
  await p.getByLabel('Size limit in GB').fill('250');
  await p.locator('.panel').getByRole('radio', { name: '30 days' }).check({ force: true });
  await btn('Make link').click(); await p.locator('.panel .copy').waitFor();
  const r = w.ds.find(d => d.id === 'd-nas').receives[0];
  assert.deepEqual([r.path, r.label, r.max_bytes], ['Films', 'Wedding videos', 250 * 2 ** 30]);
  assert.ok(Math.abs(r.expires - r.created - 30 * 86400) < 5);
  await p.locator('.panel .copy').click();
  assert.match(await p.evaluate(() => navigator.clipboard.readText()), /^https:\/\/connect\.example\/send#BS-/);
  assert.equal(await p.locator('.panel').getByRole('switch', { name: 'Password' }).count(), 0, 'a code is its own password');
  await btn('Close').click();
  await p.locator('main').getByRole('link', { name: /Wedding videos/ }).click();
  await p.getByRole('heading', { name: 'Wedding videos' }).waitFor();
  await p.locator('.side').getByRole('button', { name: 'Turn off' }).click();
  await until(() => r.revoked, 'it is off');
  await btn('Undo').click(); await until(() => !r.revoked, 'and on again');
});
await test('receive files: with a password it is a link of the other kind', { hash: '#/files/d-desk/Projects/Lamp', size: [1440, 900] }, async ({ p, w, btn }) => {
  await btn('Receive files').click();
  await p.locator('.panel').getByRole('switch', { name: 'Password' }).check(); await p.getByLabel('Password for this link').fill('rye bread');
  await btn('Make link').click(); await p.locator('.panel .copy').waitFor();
  const s = w.ds[0].shares[0]; assert.deepEqual([s.mode, s.path, s.has_password], ['drop', 'Projects/Lamp', true]);
});
await test('receive files: a folder of this computer that isn\u2019t shared yet', { scene: 'alone', hash: '#/transfers', before: w => { w.ds[0].kind = 'linux'; } }, async ({ p, w, btn }) => {
  await btn('Receive files').first().click();
  await p.locator('.folder-field').click(); await p.getByRole('button', { name: 'Up one folder' }).last().click();
  await pickIn(p).getByText('Another folder on this device').click();
  await p.locator('dialog .pick-list').getByText('Pictures').click();
  await p.locator('dialog .pick-where', { hasText: 'Pictures' }).waitFor();
  await btn('Choose').click();
  await p.getByText('Share Pictures with your devices?').waitFor(); await btn('Share it').click();
  await until(() => w.folderPaths.Pictures, 'it is shared first');
  await btn('Save in Pictures').click();
  await btn('Make link').click(); await p.locator('.panel .copy').waitFor();
  assert.equal(w.ds[0].receives[0].path, 'Pictures');
});
await test('receive files from the menu of a folder', { hash: '#/files/d-desk/Projects' }, async ({ p, act, btn, w }) => {
  await act('Lamp', 'Receive files here');
  await btn('Make link').click(); await p.locator('.panel .copy').waitFor();
  assert.equal(w.ds[0].receives[0].path, 'Projects/Lamp');
});
await test('what is coming in: numbers, pause, stop, and nothing moves under the finger', { scene: 'transfers', hash: '#/transfers' }, async ({ p, w }) => {
  const t = w.ds[0].receives.find(r => r.id === 'rcvMovies001').transfers[0], c = p.locator('.job', { hasText: `From ${t.who} to Projects` });
  assert.match(await c.innerText(), /GB of 197 GB, 39\.8 MB\/s, \d+ (minutes|hours?) left/);
  const pause = await c.getByRole('button', { name: /^Pause/ }).elementHandle(), was = await c.locator('.num').first().innerText();
  await until(async () => await c.locator('.num').first().innerText() !== was || t.bytes_done > 58.4e9, 'the numbers move');
  assert.ok(await pause.evaluate(e => e.isConnected), 'the button stayed');
  await pause.click(); await c.getByText('Paused at').waitFor(); assert.equal(t.state, 'paused');
  await c.getByRole('button', { name: /^Go on/ }).click(); await until(() => t.state === 'sending', 'it goes on');
  await c.getByRole('button', { name: /^Stop/ }).click();
  const o = p.locator('.over', { hasText: `From ${t.who} to Projects` });
  await o.getByText('Stopped by you').waitFor(); assert.equal(t.state, 'stopped');
  await o.getByRole('button', { name: 'Let it go on' }).click(); await until(() => t.state === 'sending', 'after a stop too');
});
await test('a notice when everything arrived, until it is seen', { scene: 'transfers', before: w => { w.sends = w.sends.filter(s => !s.ended); } }, async ({ p, w, poke, btn }) => {
  const t = w.ds[0].receives.find(r => r.id === 'rcvMovies001').transfers[0], n = p.locator('#status .news');
  await p.getByRole('heading', { name: 'Files', level: 1 }).waitFor();
  assert.equal(await n.count(), 0);
  Object.assign(t, { bytes_done: t.bytes, files_done: t.files, state: 'done' }); poke();
  await n.getByText('Jonas sent 1,204 files to Projects on Studio PC').waitFor();
  await n.getByRole('button', { name: 'Show in folder' }).click(); await until(() => w.shown, 'the folder opens');
  assert.deepEqual(w.shown, { receive: 'rcvMovies001', name: 'Wedding raw' });
  Object.assign(w.sends[0], { phase: 'done', ended: Math.floor(Date.now() / 1000) }); poke();
  await n.getByText('2 transfers ended').waitFor(); assert.equal(await n.count(), 1, 'one line, however many');
  await n.getByRole('button', { name: 'Close' }).click(); await until(async () => !await n.count(), 'it goes');
  await p.reload(); await p.getByRole('heading', { name: 'Files', level: 1 }).waitFor(); await p.waitForTimeout(300);
  assert.equal(await n.count(), 0, 'and stays away');
});
await test('a notice when a sender stops, or nothing has come for a quarter of an hour', { scene: 'transfers', before: w => { w.sends = w.sends.filter(s => !s.ended); } }, async ({ p, w, poke, btn }) => {
  const t = w.ds[0].receives.find(r => r.id === 'rcvMovies001').transfers[0], n = p.locator('#status .news');
  await p.getByRole('heading', { name: 'Files', level: 1 }).waitFor();
  Object.assign(t, { state: 'waiting', speed: 0, files_done: 312, updated: w.t - 5 * 60 }); poke();
  await p.waitForTimeout(600); assert.equal(await n.count(), 0, 'five minutes are no news');
  t.updated = w.t - 20 * 60; t.files_done = 313; poke();
  await n.getByText('Jonas hasn\u2019t sent anything for a while. 313 of 1,204 files arrived in Projects on Studio PC').waitFor();
  await n.getByRole('button', { name: 'Close' }).click(); poke(); await p.waitForTimeout(400); assert.equal(await n.count(), 0, 'said once');
  Object.assign(t, { state: 'left', updated: w.t }); poke();
  await n.getByText('Jonas stopped sending.').waitFor();
});
await test('server: a notification of the system, once it is allowed and nobody is looking', { scene: 'nas', size: [1440, 900], hash: '#/settings/notices', init: `window.shown = []; window.Notification = class { static permission = 'default'; static requestPermission() { return Promise.resolve(Notification.permission = window.answer || 'denied'); } constructor(t) { shown.push(t); } close() {} }; document.hasFocus = () => false;` }, async ({ p, w, poke }) => {
  const on = p.getByLabel('Transfers and questions from AIs');
  await on.click(); await p.getByText('Notifications are blocked').waitFor(); assert.equal(await on.isChecked(), false);
  await p.evaluate(() => { window.answer = 'granted'; }); await on.click(); await p.getByText('On in this browser').first().waitFor({ state: 'attached' });
  const t = w.ds[0].receives.find(r => r.id === 'Jon8rF3cB6Nd').transfers[0], before = await p.evaluate(() => shown.length);
  Object.assign(t, { state: 'done', files_done: 6, bytes_done: t.bytes, updated: w.t + 1 }); poke();
  await until(async () => (await p.evaluate(() => shown)).slice(before).some(x => /^Jonas sent 6 files to Weddings on Atlas/.test(x)), 'it is said');
  const n = await p.evaluate(() => shown.length); poke(); await p.waitForTimeout(500); assert.equal(await p.evaluate(() => shown.length), n, 'once');
});
await test('looking at files doesn\u2019t wake the other devices for transfers', { hash: '#/files' }, async ({ p, w, poke }) => {
  await until(() => w.log.includes('GET /api/peer/d-desk/api/receives'), 'this device is asked');
  poke(); await p.waitForTimeout(200);
  assert.ok(!w.log.includes('GET /api/app/receives'));
});
await test('send files: picked in several folders, with a link', { hash: '#/transfers', before: w => { w.ds[0].kind = 'linux'; } }, async ({ p, w, btn }) => {
  await btn('Send files').click();
  const d = p.locator('.panel').first();
  await d.getByLabel('Code or link').fill('nonsense');
  assert.ok(await d.getByRole('button', { name: 'Send', exact: true }).isDisabled(), 'nothing to send yet');
  await btn('Choose files and folders').click();
  await p.getByLabel('Contracts.zip').check();
  await p.locator('dialog .pick-list').getByRole('button', { name: 'Pictures' }).click();
  await p.getByLabel('Choose the folder Norway 2026').check();
  await btn('Add 2 items').click();
  await d.getByRole('button', { name: 'Send', exact: true }).click();
  await d.getByText('That isn\u2019t a code for sending files.').waitFor();
  await d.getByLabel('Code or link').fill('https://connect.example/send#BS-7K2M-XQ9D-4TWA-HN5R-C8VE-30PZ');
  await d.getByLabel('Your name').fill('Mara');
  await d.getByRole('button', { name: 'Send', exact: true }).click();
  const c = p.locator('.job', { hasText: 'To Mia\u2019s PC' });
  await c.waitFor();
  assert.deepEqual([w.sends[0].names, w.sends[0].who], [['Contracts.zip', 'Norway 2026'], 'Mara']);
  await c.getByRole('button', { name: /^Pause/ }).click(); await c.getByRole('button', { name: /^Go on/ }).click();
  await c.getByRole('button', { name: /^Stop/ }).click(); await btn('Try again').click(); await c.waitFor();
});
await test('what a transfer couldn\u2019t bring is listed, and it can be tried again', { scene: 'transfers', hash: '#/transfers', size: [1440, 900] }, async ({ p, w }) => {
  const o = p.locator('.over', { hasText: 'Contracts.zip' });
  await o.getByText('except 1 file').waitFor(); await o.getByRole('button', { name: /^Contracts.zip/ }).click();
  await p.locator('.panel').getByText('Plans/~lock.dwg').waitFor();
  await p.locator('.panel').getByRole('button', { name: 'Try again' }).click(); await until(() => w.sends[0].retried, 'it goes on'); // it may be done again by now
});

// ---- the page behind the link, and the window ----

const PROGRAMS = [['windows', 'netspline-send.exe', 13.3e6], ['terminal', 'netspline-send-Linux-x86_64', 8e6]];
const UA = { windows: 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/143.0 Safari/537.36', mac: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/143.0 Safari/537.36', linux: 'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/143.0 Safari/537.36', phone: 'Mozilla/5.0 (Linux; Android 16; Pixel 10) AppleWebKit/537.36 Chrome/143.0 Mobile Safari/537.36' };
async function page(name, serve1, s, { ua = 'windows', size = [1100, 900], hash = '', init } = {}, fn) {
  if (!name.includes(pick)) return;
  ran++;
  const m = await serve1(s), cx = await browser.newContext({ viewport: { width: size[0], height: size[1] }, userAgent: UA[ua], permissions: ['clipboard-read', 'clipboard-write'] }), p = await cx.newPage(), errors = [];
  p.setDefaultTimeout(5000);
  p.on('pageerror', e => errors.push(String(e)));
  p.on('request', r => { if (!r.url().startsWith(m.url) && !/^(blob|data):/.test(r.url())) errors.push('outside request: ' + r.url()); });
  if (init) await p.addInitScript(init);
  try { await p.goto(m.url + (serve1 === sendPage ? '/send' : '/') + hash); await fn({ p, s, m, btn: n => p.getByRole('button', { name: n, exact: true }) }); assert.deepEqual(errors, []); console.log('ok   ' + name); } catch (e) { failed++; console.log('FAIL ' + name + '\n     ' + String(e.stack || e).split('\n').slice(0, 8).join('\n     ')); }
  await cx.close(); m.close();
}
await page('link: Windows gets the program, and the code never leaves the browser', sendPage, { programs: PROGRAMS, page: 'https://quiet-otter.links.example/send' }, { hash: '#' + CODE }, async ({ p, s }) => {
  await p.getByText('The other computer is on.').waitFor();
  assert.equal(await p.getByRole('link', { name: 'Download for Windows' }).getAttribute('href'), '/send/get/netspline-send.exe');
  assert.equal(await p.getByRole('link', { name: 'Send in the browser' }).getAttribute('href'), 'https://quiet-otter.links.example/send#' + CODE);
  assert.ok(s.log.includes('GET /send/' + HANDLE));
  assert.ok(!s.log.some(l => l.includes('BS-')));
  await p.getByText('Linux', { exact: true }).click(); await p.getByText('curl -fLo').last().waitFor();
});
await page('link: on Linux a line to paste, with the code in it', sendPage, { programs: PROGRAMS }, { hash: '#' + CODE.toLowerCase(), ua: 'linux' }, async ({ p, btn }) => {
  await btn('Copy').click();
  const l = await p.evaluate(() => navigator.clipboard.readText());
  assert.ok(l.includes(`'${CODE}@http`) && l.includes('/send/get/netspline-send-$(uname -s)-$(uname -m)'), l);
});
await page('link: the other computer is off, a phone, no program, and codes that are over', sendPage, { online: false, programs: PROGRAMS }, { hash: '#' + CODE }, async ({ p, s, btn }) => {
  await p.getByText('it begins when that computer is back').waitFor();
  s.online = true; await p.reload(); await p.getByText('The other computer is on.').waitFor();
  s.programs = []; await p.reload(); await p.getByText('for the Netspline Send program, and give it this code').waitFor();
  s.state = 'revoked'; await p.reload(); await p.getByRole('heading', { name: 'This link was turned off' }).waitFor();
  s.state = ''; await p.goto(p.url().split('#')[0] + '#BS-000G-40R4-0M30-E209-185G-R3EY'); // one character wrong
  await p.getByLabel('Code').fill('BS-000G'); await btn('Go on').click(); await p.getByText('That isn\u2019t the whole code.').waitFor();
  await p.getByLabel('Code').fill('Hi, use ' + CODE); await btn('Go on').click(); await p.getByText('The other computer is on.').waitFor();
});
await page('link: a phone sends in the browser', sendPage, { programs: PROGRAMS, page: 'https://quiet-otter.links.example/send' }, { hash: '#' + CODE, ua: 'phone', size: [412, 915] }, async ({ p }) => {
  assert.equal(await p.getByRole('link', { name: 'Choose files' }).getAttribute('href'), 'https://quiet-otter.links.example/send#' + CODE);
  assert.equal(await p.getByRole('link', { name: /Download/ }).count(), 0);
});
const bytesOf = (n, seed) => { const b = Buffer.alloc(n); for (let i = 0; i < n; i++) b[i] = (i * 31 + seed + (i >> 9)) & 255; return b; };
for (const slow of [false, true]) await page(`link: the browser sends, a broken line is no trouble${slow ? ', without the browser\u2019s own SHA-256' : ''}`, sendPage, { here: true, drop: 3 }, { hash: '#' + CODE, init: slow ? 'Object.defineProperty(crypto, "subtle", { value: undefined })' : undefined }, async ({ p, s, btn }) => {
  await p.getByRole('heading', { name: 'Movies' }).waitFor();
  const files = [['notes.txt', 0], ['a.jpg', 70001], ['b.jpg', 2 << 20], ['clip.mov', (9 << 20) + 5]].map(([name, n], i) => ({ name, mimeType: 'x/y', buffer: bytesOf(n, i) }));
  await p.locator('input[type=file]').first().setInputFiles(files);
  await p.locator('input[type=file]').first().setInputFiles([{ name: 'bad~name', mimeType: 'x/y', buffer: Buffer.from('x') }]);
  await p.getByRole('button', { name: /^Send 5 files, 11\.1 MB/ }).click();
  await p.getByText('Type your name first.').waitFor();
  await p.getByLabel(/Your name/).fill('Bob');
  await p.getByRole('button', { name: /^Send 5 files/ }).click();
  await p.getByRole('heading', { name: 'Sent, except 1 file' }).waitFor({ timeout: 15000 });
  for (const f of files) assert.ok(s.got.get(f.name)?.equals(f.buffer), f.name);
  await until(() => s.beats.at(-1).state === 'done', 'the other side is told');
  assert.deepEqual((({ who, files, files_done, bytes, bytes_done, failed }) => ({ who, files, files_done, bytes, bytes_done, failed }))(s.beats.at(-1)), { who: 'Bob', files: 4, files_done: 4, bytes: 70001 + (2 << 20) + (9 << 20) + 5, bytes_done: 70001 + (2 << 20) + (9 << 20) + 5, failed: 1 });
  await btn('Send more').click(); await p.getByText('Drop files or folders here').waitFor();
});
await page('link: files of the same name from the browser all arrive', sendPage, { here: true }, { hash: '#' + CODE }, async ({ p, s }) => {
  const pick = async (n, seed) => p.locator('input[type=file]').first().setInputFiles([{ name: 'clip.mov', mimeType: 'x/y', buffer: bytesOf(n, seed) }]);
  const send = async () => { await p.getByLabel(/Your name/).fill('Bob'); await p.getByRole('button', { name: /^Send 4 files/ }).click(); await p.getByRole('heading', { name: 'Everything is sent' }).waitFor({ timeout: 15000 }); };
  await pick((5 << 20) + 1, 1); await pick(5 << 20, 2); await pick(10, 3); await pick(11, 4); await send();
  assert.deepEqual([...s.got.values()].map(b => b.length).sort((a, b) => a - b), [10, 11, 5 << 20, (5 << 20) + 1]);
  assert.equal(s.beats.at(-1).files_done, 4);
});
await page('link: the owner pauses and stops the browser', sendPage, { here: true, paused: true }, { hash: '#' + CODE }, async ({ p, s }) => {
  await p.locator('input[type=file]').first().setInputFiles([{ name: 'a.bin', mimeType: 'x/y', buffer: bytesOf(5 << 20, 1) }]);
  await p.getByLabel(/Your name/).fill('Bob'); await p.getByRole('button', { name: /^Send 1 file/ }).click();
  await p.getByText('The other side paused this.').waitFor();
  s.stop = true; await p.getByRole('heading', { name: 'Stopped' }).waitFor(); await p.getByText('The other side stopped this.').waitFor();
  assert.equal(s.got.size, 0);
});
await page('window: paste a link, choose, send, pause, close', sendWindow, {}, { size: [480, 680] }, async ({ p, s, btn }) => {
  assert.ok(await btn('Send').isDisabled());
  await p.locator('#code').fill('BS-7K2M'); await p.locator('#who').focus();
  await p.getByText('That isn\u2019t the whole code.').waitFor();
  await p.locator('#code').fill('https://connect.example.com/send#' + CODE);
  await p.getByText(CODE).waitFor();
  await btn('Choose folder').click(); await btn('Choose files').click();
  await btn('Leave out Final cut.mov').click();
  await p.locator('#who').fill('Jonas'); await btn('Send').click();
  await p.getByRole('heading', { name: 'Sending to \u201cMovies\u201d' }).waitFor();
  assert.deepEqual([s.view.who, s.view.picks.map(x => x.name)], ['Jonas', ['Wedding raw']]);
  const b = await btn('Pause').elementHandle(); s.view.run.detail = 'moved on'; await p.getByText('moved on').waitFor();
  assert.ok(await b.evaluate(e => e.isConnected), 'the button stayed');
  s.view.ask = true; await btn('Keep sending').click(); await until(async () => !await btn('Keep sending').count(), 'it goes on');
  await btn('Pause').click(); await btn('Go on').click(); await btn('Stop').click(); await btn('Try again').click();
  Object.assign(s.view.run, { phase: 'done', ended: true, title: 'Everything is sent', detail: '1204 files, 197.44 GB, all of it checked on arrival' });
  await p.getByRole('heading', { name: 'Everything is sent' }).waitFor(); await btn('Close').click(); await until(() => s.did.includes('leave'), 'it closes');
});
await page('window: what didn\u2019t finish is offered', sendWindow, { view: { last: 'Wedding raw' } }, { size: [480, 680] }, async ({ p, s, btn }) => {
  await p.getByText('Wedding raw isn\u2019t all sent yet.').waitFor(); await btn('Go on').click();
  await until(() => s.did.join() === 'last,start', 'it goes on');
});

// ---- nothing explains itself over the page ----

await test('no info icons, no explaining bubbles, nothing on hover', {}, async () => {
  const dir = new URL('..', import.meta.url), bad = [];
  for (const f of fs.readdirSync(dir).filter(f => /\.(js|css|html)$/.test(f))) fs.readFileSync(new URL(f, dir), 'utf8').split('\n').forEach((l, i) => {
    if (/\binfo\(|icon\('info'|data-tip|role: 'tooltip'|class: '(info|tip|hint-text|callout)\b|\.tip\b|\.info\b|[{,] title: (?!a\b|s\.|e\.name \}|`|'|es\b|\(\))|How this works|[Ll]earn more|cursor: help/.test(l)) bad.push(`${f}:${i + 1} ${l.trim().slice(0, 90)}`);
  });
  assert.deepEqual(bad, []);
});

// ---- a server that shows the app in the browser ----

await test('server: a folder of another NAS is added under Folders, and nothing there speaks of Burrow', { scene: 'nas', size: [1440, 900], hash: '#/settings/nas' }, async ({ p, w, btn }) => {
  await p.getByRole('heading', { name: 'From another NAS' }).waitFor(); await p.getByText('192.168.1.20, Media').waitFor(); await p.getByRole('heading', { name: 'On this server' }).waitFor();
  await btn('Add a folder').click(); const q = p.locator('.panel'); await q.getByLabel('Name', { exact: true }).fill('Attic'); await q.getByLabel('Address').fill('192.168.1.30'); await q.getByLabel('Shared folder').fill('Films');
  assert.ok(!/burrow/i.test(await p.locator('body').innerText())); await q.getByRole('button', { name: 'Add', exact: true }).click(); await until(() => w.remotes.some(r => r.name === 'Attic' && r.config.kind === 'smb' && r.config.host === '192.168.1.30'), 'it is added');
});
await test('server: signing in with a password, wrong first, and Google beside it', { scene: 'nas', size: [1440, 900], before: w => { w.out = true; } }, async ({ p, btn }) => {
  await btn('Continue with Google').waitFor();
  await p.getByLabel('Username').fill('mara'); await p.getByLabel('Password').fill('wrong'); await btn('Sign in').click();
  await p.getByText('don\u2019t match').waitFor();
  await p.getByLabel('Password').fill('correct horse'); await btn('Sign in').click();
  await p.getByRole('heading', { name: 'Files', level: 1 }).waitFor();
  assert.ok(await p.locator('.strip .tile').count() > 3, 'what is new is there');
});
await test('server: a link that receives files goes to the folder chosen for it, and later to another', { scene: 'nas', size: [1440, 900], hash: '#/files/d-nas/Family' }, async ({ p, w, btn }) => {
  await btn('Receive files').first().click();
  await p.getByLabel('Name', { exact: true }).fill('Photos from Greta');
  await p.locator('.folder-field', { hasText: 'Family' }).click();
  await btn('New folder').last().click();
  await p.getByLabel('Name of the new folder').fill('Greta'); await btn('Create').click();
  await btn('Save in Greta').click();
  await p.locator('.folder-field', { hasText: 'Greta' }).waitFor();
  assert.equal(await p.getByLabel('Name', { exact: true }).inputValue(), 'Photos from Greta', 'what was typed stays');
  assert.ok(await p.locator('main .files').isVisible(), 'the files stay in view');
  await btn('Make link').click(); await btn('Copy link').waitFor();
  const s = w.ds[0].receives.find(x => x.label === 'Photos from Greta');
  assert.deepEqual([s.mode, s.path], ['receive', 'Family/Greta']);
  await p.locator('.folder-field').click(); await p.locator('.pick-list').getByText('House').waitFor({ state: 'detached' });
  await p.getByLabel('Search folders').fill('offers'); await p.locator('.pick-list').getByText('Offers').click(); await btn('Save in Offers').click();
  await until(() => s.path === 'House/Offers', 'the same link, another folder');
});
await test('server: the code after Google, an invitation, and the first set-up', { scene: 'nas', before: w => { w.out = true; w.halted = { code_for: 'mara' }; } }, async ({ p, w, btn }) => {
  await p.getByLabel('Code from your authenticator app').fill('000000'); await btn('Continue').click(); await p.getByText('That code is wrong').waitFor();
  w.halted = null; w.out = true; await p.goto(p.url().split('#')[0] + '#invite=abc'); await p.reload();
  await p.getByRole('heading', { name: 'Welcome, greta' }).waitFor(); await btn('Continue with Google').click(); await until(() => w.started?.for === 'invite' && w.started.invite === 'abc', 'Google is asked');
  w.fresh = true; await p.goto(p.url().split('#')[0]); await p.reload();
  await p.getByLabel('Setup key').fill('nonsense'); await btn('Continue').click(); await p.getByText('That key is wrong').waitFor();
  await p.getByLabel('Setup key').fill('log-key'); await btn('Continue').click();
  await p.getByLabel('Username').fill('mara'); await p.getByLabel('Password').fill('correct horse'); await p.getByLabel('Films').uncheck(); await btn('Finish').click();
  await p.getByRole('heading', { name: 'Files', level: 1 }).waitFor();
  assert.ok(w.setup.key === 'log-key' && w.setup.roots.includes('Photos') && !w.setup.roots.includes('Films'));
});
await test('server: addresses of the page before lead to the same places', { scene: 'nas', size: [1440, 900] }, async ({ p }) => {
  const root = p.url().split('#')[0];
  for (const [old, now, title] of [['?path=Photos%2FCanada+2026&sel=Photos%2FCanada+2026%2FRed+boat.jpg', '#/files/d-nas/Photos/Canada%202026?see=Red+boat.jpg', 'Canada 2026'], ['?view=devices', '#/devices', 'Devices'], ['?view=shares&share=Mom9xK2vT4Lq', '#/links/d-nas/Mom9xK2vT4Lq', 'Links'], ['?view=settings', '#/settings', 'Settings'], ['?view=users&user=2', '#/settings/people/2', 'People'], ['?view=search&q=canada', '#/search?q=canada', 'Search'], ['?dev=d-desk&path=Pictures', '#/files/d-desk/Pictures', 'Pictures']]) {
    await p.goto(root + old); await p.getByRole('heading', { name: title }).first().waitFor();
    await until(async () => p.url() === root + now, `${old} is ${now}, not ${p.url()}`);
  }
});
await test('server: a sign-in that is old asks once more, then goes on', { scene: 'nas', size: [1440, 900], hash: '#/settings/people/2', before: w => { w.old = true; } }, async ({ p, w, btn }) => {
  await p.getByLabel('What Films is open for').selectOption('write');
  const d = p.locator('dialog'); await d.getByLabel('Password').fill('wrong'); await d.getByRole('button', { name: 'Continue' }).click(); await d.getByText('That password is wrong').waitFor();
  await d.getByLabel('Password').fill('correct horse'); await d.getByRole('button', { name: 'Continue' }).click();
  await until(() => w.users[1].grants.find(g => g.path === 'Films').write, 'what was asked for is done');
});
await test('server: Tailscale is connected, copied, turned off and on, signed in again and removed', { scene: 'nas', size: [1440, 900], hash: '#/settings', before: w => { w.old = true; } }, async ({ p, w, btn }) => {
  const index = p.locator('.set-index'), page = p.locator('.set-page');
  await p.getByLabel('Search settings').fill('vpn'); await index.getByText('Tailscale', { exact: true }).click(); await page.getByText('Not connected').waitFor();
  assert.equal(await btn('Remove from Tailscale').count(), 0);
  await btn('Connect').click(); await p.getByRole('heading', { name: 'Connect to Tailscale?' }).waitFor(); await p.locator('dialog').getByRole('button', { name: 'Cancel' }).click();
  await page.getByText('Nothing was changed').waitFor(); assert.ok(w.settings.tailscale.state === 'off' && w.oks === 0);
  await btn('Connect').click();
  const opened = p.context().waitForEvent('page');
  await p.locator('dialog').getByRole('button', { name: 'OK' }).click(); assert.match((await opened).url(), /tailscale$|about:blank/);
  await page.getByText('Waiting for you to sign in to Tailscale').waitFor(); assert.match(await p.getByRole('link', { name: 'Open Tailscale' }).getAttribute('href'), /tailscale$/);
  w.tailscaleNext = { state: 'cert', joined: true }; await page.getByText('Getting a certificate').waitFor();
  w.tailscaleNext = 'on'; await page.getByText('netspline.tail1234.ts.net').waitFor(); await page.getByText('Tailscale signs this server out on June 24, 2027').waitFor(); await page.getByText('After that it opens at netspline.example.com').waitFor(); assert.match(await p.getByRole('link', { name: 'Open in Tailscale' }).getAttribute('href'), /machines\/100\.101\.102\.103$/);
  await btn('Copy the address').click(); assert.equal(await p.evaluate(() => navigator.clipboard.readText()), 'https://netspline.tail1234.ts.net');
  await btn('Turn off').click(); await btn('Turn on').click(); await p.locator('dialog').getByRole('button', { name: 'OK' }).click(); await page.getByText('netspline.tail1234.ts.net').waitFor();
  await btn('Remove from Tailscale').click(); await page.getByText('Not connected').waitFor();
});
await test('server: a PIN instead of the password, wrong too often, then another way', { scene: 'nas', size: [1440, 900], hash: '#/settings/sign-in' }, async ({ p, w, btn, go }) => {
  const d = p.locator('dialog'), pick = p.getByLabel('Confirm with', { exact: true });
  await pick.selectOption('pin'); await p.getByLabel('4 to 8 digits').fill('2580'); await btn('Save').click(); await btn('Change PIN').waitFor(); assert.equal(w.pin, '2580');
  w.old = true; await go('#/settings/people/2'); await p.getByLabel('What Films is open for').selectOption('write');
  await d.getByRole('heading', { name: 'Change what lena can open?' }).waitFor();
  for (let i = 0; i < 4; i++) { await d.getByLabel('PIN').fill(`111${i}`); await d.getByRole('button', { name: 'Continue' }).click(); await until(() => w.pinTries === i + 1, 'a try'); await d.getByText('That PIN is wrong').waitFor(); }
  await d.getByLabel('PIN').fill('9999'); await d.getByRole('button', { name: 'Continue' }).click(); await d.getByText('wrong too often').waitFor(); assert.equal(await d.getByRole('button', { name: 'Use your PIN' }).count(), 0);
  await d.getByLabel('Password').fill('correct horse'); await d.getByRole('button', { name: 'Continue' }).click();
  await until(() => w.users[1].grants.find(g => g.path === 'Films').write, 'what was asked for is done');
});
await test('server: Google confirms in a window of its own, and what was typed stays', { scene: 'nas', size: [1440, 900], hash: '#/settings/people', before: w => { w.asking.way = 'provider'; } }, async ({ p, w, btn }) => {
  await btn('Add person').click(); await p.getByLabel('Username').fill('nils'); w.old = true;
  await p.locator('.panel').getByRole('button', { name: 'Add person' }).click();
  const win = p.context().waitForEvent('page');
  await p.locator('dialog').getByRole('button', { name: 'Confirm with Google' }).click(); await win;
  await until(() => w.users.some(u => u.username === 'nils'), 'nils is added'); assert.ok(w.started.popup && w.started.for === 'confirm');
});
await test('server: only OK, and one question for what the page asks itself', { scene: 'nas', size: [1440, 900], hash: '#/settings/people/2', before: w => { w.asking.way = 'ok'; w.old = true; } }, async ({ p, w, btn, go }) => {
  await p.getByLabel('What Films is open for').selectOption('write'); await p.locator('dialog').getByRole('button', { name: 'OK' }).click();
  await until(() => w.oks === 1 && w.users[1].grants.find(g => g.path === 'Films').write, 'done with OK');
  await btn('Remove lena').click(); await p.locator('dialog').getByRole('button', { name: 'Remove' }).click();
  await until(() => w.oks === 2 && !w.users.some(u => u.username === 'lena'), 'removed'); assert.equal(await p.locator('dialog').count(), 0);
  await go('#/settings/sign-in'); await p.getByText('can lock you out').waitFor();
});
await test('server: the end of Tailscale is said until it is put away, and again when it is nearer', { scene: 'nas', size: [1440, 900], before: w => { w.host.tailscale_ends = { until: 1813795200, level: 30, machine: 'https://login.tailscale.com/admin/machines/100.101.102.103', ways: ['netspline.example.com'] }; } }, async ({ p, w, poke, btn }) => {
  const box = p.locator('#notices'); await box.getByText('Tailscale signs this server out on June 24, 2027.').waitFor(); await box.getByText('After that it opens at netspline.example.com.').waitFor();
  await box.getByRole('button', { name: 'Close' }).click(); await until(async () => await box.getByText('Tailscale').count() === 0, 'put away');
  w.host.tailscale_ends.level = 7; poke(); await box.getByText('Tailscale signs').waitFor();
  w.host.tailscale_ends = { until: 1813795200, level: 0, ways: [] }; poke(); await box.getByText('Tailscale signed this server out').waitFor(); await box.getByText('No other address leads to it.').waitFor(); await box.getByRole('link', { name: 'Show' }).click(); await p.getByText('Not connected').waitFor();
});
await test('server: Tailscale says what it needs, and that it is gone', { scene: 'nas', size: [1440, 900], hash: '#/settings/tailscale', before: w => { w.settings.tailscale = { state: 'https', joined: true, page: 'https://login.tailscale.com/admin/dns' }; } }, async ({ p, w, btn }) => {
  await p.getByText('turn on MagicDNS and HTTPS Certificates').waitFor(); assert.equal(await p.getByRole('link', { name: 'Open Tailscale' }).getAttribute('href'), 'https://login.tailscale.com/admin/dns');
  w.tailscaleNext = { state: 'lost', joined: true }; await p.getByText('No longer in your Tailscale network').waitFor(); await btn('Connect').waitFor();
});
await test('server: a Tailscale key that was refused leaves signing in there', { scene: 'nas', size: [1440, 900], hash: '#/settings/tailscale', before: w => { w.settings.tailscale = { state: 'refused', joined: false, note: 'Tailscale refused this server: invalid key' }; } }, async ({ p, btn }) => {
  await p.locator('.set-page').getByText('refused this server').waitFor(); await btn('Connect').click(); await p.getByText('Waiting for you to sign in to Tailscale').waitFor();
});
await test('server: at its Tailscale address, turning that off asks first', { scene: 'nas', size: [1440, 900], hash: '#/settings/tailscale', before: w => { w.settings.tailscale = { state: 'on', joined: true, here: true, address: 'https://netspline.tail1234.ts.net' }; } }, async ({ p, w, btn }) => {
  await btn('Turn off').click(); await p.locator('dialog').getByRole('button', { name: 'Cancel' }).click(); assert.equal(w.settings.tailscale.state, 'on');
  await btn('Turn off').click(); await p.locator('dialog').getByRole('button', { name: 'Turn off' }).click(); await btn('Turn on').waitFor();
});
await test('server: without Tailscale in it, there is no page for it', { scene: 'nas', size: [1440, 900], hash: '#/settings', before: w => { delete w.settings.tailscale; w.host.tailscale = false; } }, async ({ p }) => {
  await p.locator('.set-index').getByText('Direct connections').waitFor(); assert.equal(await p.locator('.set-index').getByText('Tailscale', { exact: true }).count(), 0);
});
await test('server: a link that opens only in the Tailscale network says so', { scene: 'nas', size: [1440, 900], hash: '#/links/d-nas/k3vQm8ZtR2pA', before: w => { for (const s of w.ds[0].shares) s.tailnet = true; } }, async ({ p }) => {
  await p.getByText('Opens only in your Tailscale network').waitFor();
});
await test('server: a new version loads by itself, once', { scene: 'nas' }, async ({ p, w, poke }) => {
  await p.getByRole('heading', { name: 'Files', level: 1 }).waitFor();
  await p.evaluate(() => { window.old = true; }); w.version = '2.1.0'; poke();
  await until(async () => await p.evaluate(() => !window.old).catch(() => false), 'the page is a new one');
  await p.getByRole('heading', { name: 'Files', level: 1 }).waitFor(); await p.evaluate(() => { window.old = true; }); poke(); await p.waitForTimeout(300);
  assert.ok(await p.evaluate(() => window.old), 'and stays');
});
await test('server: a shared folder is made, filled and emptied', { scene: 'nas', size: [1440, 900], hash: '#/files/d-nas/Photos' }, async ({ p, w, act, btn }) => {
  await act('Garden', 'Add to shared folder'); await p.locator('.panel').getByText('New shared folder').click();
  await p.getByLabel('Name', { exact: true }).fill('Garden for Dad'); await btn('Make link').click(); await btn('Copy link').waitFor();
  assert.deepEqual(w.ds[0].shares[0].in, ['Photos/Garden']); await p.locator('.panel').getByRole('button', { name: 'Close' }).click();
  await act('Winter 2025', 'Add to shared folder'); await p.locator('.panel').getByText('Garden for Dad').click(); await p.getByText('Winter 2025 is in Garden for Dad').waitFor();
  await p.goto(p.url().split('#')[0] + '#/links/d-nas/' + w.ds[0].shares[0].id); await btn('Take Garden out').click();
  await until(() => w.ds[0].shares[0].in.join() === 'Photos/Winter 2025', 'it is out');
});
await test('server: a person comes in with Google, by a link', { scene: 'nas', size: [1440, 900], hash: '#/settings/people' }, async ({ p, w, btn }) => {
  await btn('Add person').click(); await p.getByLabel('Username').fill('ola'); await p.locator('.panel').getByRole('button', { name: 'Add person' }).click();
  await p.locator('.panel .url').waitFor(); assert.ok(w.users.at(-1).invited); await p.locator('.side').getByRole('button', { name: 'Close' }).click(); await p.getByText('Invited').waitFor();
});
await test('server: signing in is linked, the second step set up, and Google\u2019s keys kept', { scene: 'nas', size: [1440, 900], hash: '#/settings/sign-in', before: w => { w.settings.two_factor = false; } }, async ({ p, w, btn }) => {
  await btn('Remove mara.lindqvist@example.com').click(); await btn('Remove mara.lindqvist@example.com').waitFor({ state: 'detached' }); await btn('Add a Google account').click(); await until(() => w.started?.for === 'link', 'Google is asked'); await p.waitForURL(/#\/files/);
  await p.goto(p.url().split('#')[0] + '#/settings/sign-in');
  await btn('Set up an authenticator app').click(); await p.getByLabel('Code from the app').fill('123456'); await btn('Turn on').click();
  await p.getByText('aaaaa-bbbbb').waitFor(); await btn('I saved them').click(); await btn('Turn off the authenticator app').waitFor();
  await p.locator('.set-page').getByRole('button', { name: /^Apple sign-in/ }).click(); await p.getByLabel('Services ID').fill('com.example.x'); await btn('Save').click(); await until(() => w.google[1].client_id === 'com.example.x', 'kept');
});
await test('server: two Google accounts, only one of them enough without the code', { scene: 'nas', size: [1440, 900], hash: '#/settings/sign-in', before: w => { w.linked.push({ ...w.linked[0], key: 'g2', email: 'mara@work.example', used: 1 }); } }, async ({ p, w, btn }) => {
  await p.getByLabel('mara@work.example is enough without the code').check(); await p.locator('.panel').getByLabel('Code from your authenticator app').fill('123456'); await btn('Allow').click(); await until(() => w.linked[1].trusted && !w.linked[0].trusted, 'the one that was meant');
  await btn('Remove mara@work.example').click(); await btn('Remove mara@work.example').waitFor({ state: 'detached' }); assert.deepEqual(w.linked.map(l => l.key), ['g1']);
});
await test('server: a long address stays clear of its button on a phone', { scene: 'nas', size: [412, 900], hash: '#/settings/sign-in', before: w => { w.linked[0].email = 'mara.with.quite.a.long.address@privaterelay.appleid.example'; } }, async ({ p, btn }) => {
  const b = await btn('Remove mara.with.quite.a.long.address@privaterelay.appleid.example').boundingBox();
  for (const t of await p.locator('.address .row-label').all()) { const right = await t.evaluate(e => { const r = document.createRange(); r.selectNodeContents(e); return r.getBoundingClientRect().right; }); assert.ok(right <= b.x + b.width - 60 && right <= 412, `it ends at ${right}`); }
  const name = await p.locator('.account .row-label').evaluate(e => { const r = document.createRange(); r.selectNodeContents(e); return r.getBoundingClientRect().right; }); assert.ok(name <= b.x, `${name} under ${b.x}`);
});
await test('server: who came by Google types the password before an authenticator app counts', { scene: 'nas', before: w => { w.out = true; w.settings.two_factor = false; w.halted = { setup_for: 'mara', setup_password: true }; } }, async ({ p, w, btn }) => {
  await p.getByLabel('Code from the app').fill('123456'); await p.getByLabel('Password').fill('a guess'); await btn('Turn on').click(); await p.getByText('Password is wrong.').waitFor(); assert.ok(!w.settings.two_factor);
  await p.getByLabel('Password').fill('correct horse'); await btn('Turn on').click(); await p.getByText('aaaaa-bbbbb').waitFor();
});
await test('server: the password is turned off by way of Google, and set again', { scene: 'nas', size: [1440, 900], hash: '#/settings/sign-in' }, async ({ p, w, btn }) => {
  await p.getByRole('radiogroup', { name: 'Sign in with', exact: true }).getByLabel('Only Google').click({ force: true, noWaitAfter: true }); await until(() => w.started?.for === 'no-password' && w.started.provider === 'google', 'Google is asked'); await p.waitForURL(/#\/files/);
  w.nopass = true; await p.goto(p.url().split('#')[0] + '#/settings/sign-in');
  const g = p.getByRole('radiogroup', { name: 'Sign in with', exact: true }); assert.ok(await g.getByLabel('Only Google').isChecked()); assert.equal(await btn('Change password').count(), 0);
  await g.getByLabel('Password too').check({ force: true }); await p.locator('.panel').getByRole('button', { name: 'Close' }).click(); await until(() => g.getByLabel('Only Google').isChecked(), 'nothing was set, nothing changed');
});
await test('server: a recovery email counts once its code is typed', { scene: 'nas', size: [1440, 900], hash: '#/settings/sign-in' }, async ({ p, w, btn }) => {
  await btn('Change the recovery email').click(); await p.locator('.panel').getByLabel('Email').fill('mara@new.example'); await btn('Send code').click();
  await p.getByLabel('Code sent to mara@new.example').fill('000000'); await btn('Save').click(); await p.getByText('That code is wrong or too old.').waitFor(); assert.equal(w.recoveryEmail, 'mara@lindqvist.example');
  await p.getByLabel('Code sent to mara@new.example').fill('123456'); await btn('Save').click(); await p.locator('.set-page').getByText('mara@new.example').waitFor();
});
await test('server: what everyone needs to sign in', { scene: 'nas', size: [1440, 900], hash: '#/settings/sign-in', before: w => { w.settings.two_factor = false; } }, async ({ p, w, btn }) => {
  const g = p.getByRole('radiogroup', { name: 'Authenticator app for everyone' });
  await g.getByLabel('Required').check({ force: true }); await p.getByText('Set up your own authenticator app first.').waitFor(); assert.ok(await g.getByLabel('Optional').isChecked());
  w.settings.two_factor = true; await p.reload(); await g.getByLabel('Required').check({ force: true }); await p.getByLabel('Google and Apple sign-ins count').check(); await until(() => w.rules.required && w.rules.counts, 'kept');
  assert.equal(await btn('Turn off the authenticator app').count(), 0);
  await p.getByRole('radiogroup', { name: 'Everyone signs in with' }).getByLabel('Only Google').click({ force: true, noWaitAfter: true }); await until(() => w.started?.for === 'no-passwords', 'Google is asked');
});
await test('server: the mail server is tried before it is kept, and a test is sent', { scene: 'nas', size: [1440, 900], hash: '#/settings/email', before: w => { w.mail = { on: false }; } }, async ({ p, w, btn }) => {
  await p.getByLabel('Mail server').fill('smtp.example.com'); await p.getByRole('radio', { name: 'STARTTLS' }).check({ force: true }); assert.equal(await p.getByLabel('Port').inputValue(), '587');
  await p.getByLabel('Username').fill('nas'); await p.getByLabel('Password').fill('wrong'); await p.getByLabel('Mails come from').fill('nas@example.com'); await btn('Save').click(); await p.getByText('535').waitFor(); assert.ok(!w.mail.on);
  await p.getByLabel('Password').fill('right'); await btn('Save').click(); await p.getByLabel('Test goes to').fill('mara@example.com'); await btn('Send a test').click(); await until(() => w.tested === 'mara@example.com', 'it is sent');
  await btn('Turn off').click(); await p.getByLabel('Test goes to').waitFor({ state: 'detached' });
});
await test('server: forgot the password, the link in the mail, and an authenticator app at the door', { scene: 'nas', before: w => { w.out = true; } }, async ({ p, w, btn }) => {
  const root = p.url().split('#')[0];
  await p.getByLabel('Username').fill('mara'); await btn('Forgot password?').click(); assert.equal(await p.getByLabel('Username').inputValue(), 'mara'); await btn('Send link').click(); await p.getByRole('heading', { name: 'Check your email' }).waitFor(); assert.equal(w.forgot, 'mara');
  await btn('Back to sign in').click(); await p.getByRole('heading', { name: 'Sign in' }).waitFor();
  await p.goto(root + '#reset=old'); await p.getByText('was used already or has expired').waitFor(); await btn('Sign in').click(); await p.getByLabel('Password').waitFor();
  await p.goto(root + '#reset=abc'); await p.getByLabel('New password').fill('a new password'); await p.getByLabel('Code from your authenticator app').fill('111111'); await btn('Set password').click(); await p.getByText('That code is wrong').waitFor();
  await p.getByLabel('Code from your authenticator app').fill('123456'); await btn('Set password').click(); await p.getByRole('heading', { name: 'Files', level: 1 }).waitFor(); assert.equal(w.reset.password, 'a new password'); assert.ok(!p.url().includes('reset'));
  await p.goto(root + '#reset=abc'); await p.getByLabel('New password').waitFor(); // also for someone who is signed in
  w.out = true; w.halted = { setup_for: 'mara' }; await p.goto(root); await p.reload();
  await p.getByRole('heading', { name: 'Set up an authenticator app' }).waitFor(); await p.getByLabel('Code from the app').fill('123456'); await btn('Turn on').click(); await p.getByText('aaaaa-bbbbb').waitFor(); await btn('I saved them').click(); await p.getByRole('heading', { name: 'Files', level: 1 }).waitFor();
});
await test('server: without passwords people get another invitation', { scene: 'nas', size: [1440, 900], hash: '#/settings/people/3', before: w => { w.rules.passwords = false; } }, async ({ p, w, btn }) => {
  assert.equal(await btn('Set a new password for jonas').count(), 0); await btn('New invitation').click(); await btn('Make link').click(); await p.locator('.panel .url').waitFor();
  await p.locator('.side').getByRole('button', { name: 'Close' }).click(); await btn('Add person').click(); await p.getByLabel('Username').waitFor(); assert.ok(!await p.locator('.panel').getByLabel('Password').isVisible());
});
await test('server: favorites and copying to another device', { scene: 'nas', size: [1440, 900], hash: '#/files/d-nas/Photos' }, async ({ p, w, act, btn }) => {
  await act('Garden', 'Add to favorites');
  await p.locator('#places').getByText('Garden').waitFor();
  await act('Garden', 'Copy to');
  await p.locator('.pick-list').getByText('Studio PC').click(); await p.locator('.pick-list').getByText('Pictures').click(); await btn('Copy to Pictures').click();
  await until(() => w.copies[0].to === 'Pictures/Garden' && w.copies[0].to_device === 'd-desk', 'the copy starts');
});
await test('server: a person\u2019s folders', { scene: 'nas', size: [1440, 900], hash: '#/settings' }, async ({ p, w, btn }) => {
  await p.getByLabel('Search settings').fill('rights'); await p.locator('.set-index').getByText('People', { exact: true }).click();
  await p.getByText('lena', { exact: true }).click();
  await p.getByLabel('What Films is open for').selectOption('write');
  await until(() => w.users[1].grants.find(g => g.path === 'Films').write, 'saved at once');
  await btn('Add folder').click(); await p.locator('.pick-list').getByText('Music').click(); await btn('Add').click();
  await until(() => w.users[1].grants.some(g => g.path === 'Music' && !g.write), 'only to look at first');
});

await test('server: a folder that can only be read says so where someone gets to edit it', { scene: 'nas', size: [1440, 900], hash: '#/settings/people/2', before: w => { w.readOnly = 'Films'; } }, async ({ p }) => {
  await p.getByLabel('What Films is open for').waitFor(); assert.equal(await p.getByText('Mounted read-only').count(), 0);
  await p.getByLabel('What Films is open for').selectOption('write'); await p.getByText('Mounted read-only').waitFor();
});
for (const [n, size] of [['a desktop', [1440, 900]], ['a folded phone', [412, 915]]]) for (const at of ['#/files', '#/files/d-nas/House', '#/links/d-nas/Mom9xK2vT4Lq', '#/links/d-nas/Col4aS9dG2Hj', '#/activity', '#/devices/d-desk', '#/ai', '#/ai/agent/desk-2p8x4v'])
  await test(`server: nothing moves while ${at} loads slowly on ${n}`, { scene: 'nas', size, hash: at, init: `window.moves = []; new PerformanceObserver(l => { for (const e of l.getEntries()) if (!e.hadRecentInput) for (const x of e.sources) { const a = x.previousRect, b = x.currentRect; if (a.width && b.width && (Math.abs(a.x - b.x) >= 8 || Math.abs(a.y - b.y) >= 8)) moves.push((x.node?.outerHTML || x.node?.data || '').slice(0, 120)); } }).observe({ type: 'layout-shift', buffered: true });
    const ask = window.fetch; window.fetch = async (...a) => { await new Promise(ok => setTimeout(ok, 500)); return ask(...a); };` }, async ({ p }) => {
    await p.waitForLoadState('networkidle').catch(() => {}); await p.waitForTimeout(1800);
    assert.deepEqual(await p.evaluate(() => moves), []);
  });
await test('server: opening the preview and choosing files move nothing under the pointer', { scene: 'nas', size: [1440, 900], hash: '#/files/d-nas/Photos/Canada%202026' }, async ({ p }) => {
  const top = async n => (await p.getByRole('link', { name: n }).boundingBox()).y;
  await p.locator('.files .file').first().waitFor();
  const row = await top('Cliffs.jpg');
  await p.locator('.file', { hasText: 'Cliffs.jpg' }).locator('.tick').click(); await p.getByText('1 selected').waitFor();
  assert.equal(await top('Cliffs.jpg'), row);
  await p.keyboard.press('Escape'); await p.getByRole('radio', { name: 'Grid' }).check({ force: true });
  const pic = p.getByRole('link', { name: 'Grass.jpg' }); await pic.scrollIntoViewIfNeeded(); const was = await top('Grass.jpg');
  await pic.click(); await p.locator('.preview').waitFor();
  assert.ok(Math.abs(await top('Grass.jpg') - was) < 2);
  await p.keyboard.press('Escape'); await p.locator('.preview').waitFor({ state: 'detached' });
});

// ---- the AIs of a server ----

await test('server: an AI that asks for more time is a line on Files and a number, and is answered there', { scene: 'nas', size: [1440, 900], hash: '#/files' }, async ({ p, w, btn }) => {
  await p.locator('#notices').getByText('Claude wants 24 more hours for Kitchen render, all angles.').waitFor(); await p.getByText('Still comparing the second file', { exact: false }).waitFor();
  assert.match(await p.locator('.nav .last .badge').innerText(), /^1/);
  const was = w.lent[0].ends; await btn('Allow 24 more hours').click();
  await until(() => w.lent[0].ends === was + 86400 && !w.lent[0].request, 'it has more time'); await p.locator('.nav .last .badge').waitFor({ state: 'hidden' });
});
await test('server: no to more time, and a new agent is allowed', { scene: 'nas', size: [412, 915], touch: true, hash: '#/ai', before: w => { w.ai.agents[1].state = 'waiting'; w.ai.others[0].state = 'waiting'; } }, async ({ p, w, btn }) => {
  const q = n => p.locator('.question', { hasText: n });
  await q('Kitchen render').getByRole('button', { name: 'No' }).click(); await until(() => w.lent[0].answered?.refuse, 'refused');
  await q('Claude Code on Studio PC wants to connect').getByRole('button', { name: 'Allow', exact: true }).click(); await until(() => w.ai.agents[1].state === 'on', 'allowed');
  await q('For jonas').getByRole('button', { name: 'Don\u2019t allow' }).click(); await until(() => w.ai.others[0].state === 'off', 'not allowed'); await q('jonas').waitFor({ state: 'detached' });
});
await test('server: an AI is added: what kind, the address, the command', { scene: 'nas', size: [1440, 900], hash: '#/settings', before: w => { w.ai.servers.share.on = w.ai.settings.share_on = w.ai.servers.files.on = w.ai.settings.files_on = false; } }, async ({ p, w, btn }) => {
  await p.locator('.set-index').getByText('AIs', { exact: true }).click(); await btn('Add an AI').click(); await p.getByRole('button', { name: /^Claude, ChatGPT/ }).click();
  await btn('Turn on').click(); await until(() => w.ai.settings.share_on && w.ai.settings.files_on, 'both are on');
  await btn('Copy').click(); assert.equal(await p.evaluate(() => navigator.clipboard.readText()), 'https://netspline.example.com/mcp'); await p.getByRole('button', { name: 'Back', exact: true }).click();
  await p.getByRole('button', { name: /^Claude Code/ }).click(); await p.locator('.panel').getByText('claude mcp add --transport http netspline https://netspline.example.com/mcp').waitFor();
  await btn('Done').click(); await p.locator('.panel').getByRole('button', { name: 'Close' }).click(); await p.getByRole('switch', { name: 'Drop-off' }).uncheck(); await until(() => !w.ai.settings.share_on, 'one of them off again');
});
await test('server: one key for both, and one for several AIs', { scene: 'nas', size: [1440, 900], hash: '#/ai' }, async ({ p, w, btn }) => {
  await btn('Add an AI').click(); await p.getByRole('button', { name: /^Several AIs/ }).click(); const f = p.locator('.panel').last();
  await f.getByLabel('Name', { exact: true }).fill('Relay'); await f.getByRole('switch', { name: 'Files' }).uncheck(); await f.getByText('Relay can use the drop-off.').waitFor();
  await f.getByRole('switch', { name: 'Drop-off' }).uncheck(); await btn('Make key').click(); await f.getByText('Turn on Files or Drop-off.').waitFor(); await f.getByRole('switch', { name: 'Drop-off' }).check();
  await btn('Make key').click(); await p.getByText('Netspline-Agent').waitFor(); await btn('Turn on').click(); await until(() => w.settings.public_mcp, 'keys work at the address that is shown'); await p.getByText('Keys don\u2019t work at this address yet').waitFor({ state: 'detached' }); const s = w.tokens[0].scope;
  assert.deepEqual([s.hub, s.dropoff, s.none_here, s.folders, s.tools.search_files, w.tokens[0].expires], [true, true, true, [], 'off', 0]);
  await btn('Done').click(); await p.locator('main').getByRole('link', { name: /^Relay.*Can use the drop-off/ }).waitFor();
  await p.locator('main').getByRole('link', { name: /^Crew/ }).click(); await p.locator('.side').getByText('Reviewer: Read a file').waitFor(); 
  const its = p.locator('.side .section', { has: p.getByRole('link', { name: /^Tester/ }) }); assert.deepEqual((await its.getByRole('link').allInnerTexts()).map(x => x.split('\n')[0]), ['Reviewer', 'Builder', 'Archivist', 'Tester'], 'those that were here first, without the name of the program'); await its.getByRole('link', { name: /^Tester.*Not here yet/ }).waitFor(); await p.locator('main').getByRole('link', { name: /^Crew.*for 4 AIs/ }).waitFor();
  await its.getByRole('link', { name: /^Reviewer/ }).click(); await p.locator('.side').getByRole('heading', { name: 'Reviewer (Crew)' }).waitFor();
  await p.locator('.side').getByRole('switch', { name: 'Drop-off' }).uncheck(); await until(() => w.ai.agents.find(a => a.id === 'reviewer-6v2x9b').state === 'off', 'one of them is off');
});
await test('server: an agent of the drop-off alone: renamed, turned off with what it left, removed', { scene: 'nas', size: [1440, 900], hash: '#/ai' }, async ({ p, w, btn }) => {
  await p.locator('main').getByRole('link', { name: /^Claude Code on Studio PC/ }).click(); const s = p.locator('.side'), n = w.ai.agents.length;
  await s.getByLabel('Name').fill('Workbench'); await s.getByLabel('Name').press('Tab'); await until(() => w.ai.agents[1].name === 'Workbench', 'renamed');
  await s.getByRole('switch', { name: 'Drop-off' }).click(); await btn('Cancel').click(); await until(() => s.getByRole('switch', { name: 'Drop-off' }).isChecked(), 'still on'); assert.equal(w.ai.agents[1].state, 'on');
  await s.getByRole('switch', { name: 'Drop-off' }).click(); await btn('Turn off and end them').click(); await until(() => w.ai.agents[1].state === 'off' && w.ended && w.lent[0].state === 'ended', 'off, and what it left ended');
  await s.getByRole('button', { name: 'Remove' }).click(); await p.locator('dialog').getByRole('button', { name: 'Remove' }).click(); await until(() => w.ai.agents.length === n - 1, 'removed'); await s.waitFor({ state: 'hidden' });
});
await test('server: a group keeps an AI its program doesn\u2019t have now, and the history says who came and went', { scene: 'nas', size: [1440, 900], hash: '#/ai', before: w => { w.ai.groups[0].agents.push('planner-5d8h2x'); } }, async ({ p, w, btn }) => {
  await p.getByRole('button', { name: /^reviewers/ }).click(); await p.locator('.panel').getByLabel('ChatGPT', { exact: true }).uncheck(); await btn('Save').click();
  await until(() => w.ai.groups[0].agents.join() === 'claude-7k3m9q,planner-5d8h2x', 'the one that isn\u2019t shown is kept');
  await p.locator('main').getByRole('link', { name: /^History/ }).click(); await p.getByText('Tester (Crew) was added').waitFor(); await p.getByText('Planner (Crew) is no longer in its program').waitFor();
});
await test('server: what is on its way between agents, its files, more time, ended', { scene: 'nas', size: [1440, 900], hash: '#/ai' }, async ({ p, w, btn }) => {
  await p.locator('main').getByRole('link', { name: /^Site photos/ }).click(); await p.getByText('91.6 MB of 202 MB so far').waitFor();
  const was = w.lent[2].ends; await p.locator('.side').getByRole('button', { name: 'Allow 24 more hours' }).click(); await until(() => w.lent[2].ends === was + 86400, 'longer');
  await btn('End now').click(); await p.locator('dialog').getByRole('button', { name: 'End now' }).click(); await until(() => w.lent[2].state === 'ended', 'ended'); await p.locator('main').getByText('Site photos').waitFor({ state: 'detached' });
});
await test('server: what an AI may do is changed in place; limits and groups', { scene: 'nas', size: [1440, 900], hash: '#/ai/files/31' }, async ({ p, w, btn }) => {
  const f = p.locator('.side'); await f.getByText('Claude can read the folder Documents and change the folder Claude projects on Atlas, read the folder Documents on Studio PC and use the drop-off.').waitFor(); assert.equal(await btn('Save').count(), 0, 'nothing to save yet');
  await f.locator('.fold-line', { hasText: 'Atlas' }).click(); await f.getByRole('button', { name: /^Projects/ }).click(); await f.getByLabel('Change Claude projects', { exact: true }).uncheck(); await f.locator('.fold-line', { hasText: 'Studio PC' }).click(); await f.getByText('Only reading, until changes are allowed').waitFor(); await f.getByLabel('Read Pictures', { exact: true }).check();
  await btn('Save').click(); await until(() => w.ai.connections[0].scope.devices['d-desk'].join() === 'Documents,Pictures', 'saved'); const sc = w.ai.connections[0].scope;
  assert.deepEqual([sc.folders.sort(), sc.change, sc.tools.create_folder, sc.tools.read_text_file, sc.dropoff], [['Documents', 'Projects/Claude projects'], [], 'off', 'on', true]);
  await f.getByRole('switch', { name: 'Drop-off' }).uncheck(); await btn('Save').click(); await btn('Turn off, leave it').click(); await until(() => !w.ai.connections[0].scope.dropoff, 'files alone'); assert.ok(!w.ended);
  await btn('Remove').click(); await p.locator('dialog').getByRole('button', { name: 'Remove' }).click(); await until(() => !w.ai.connections.some(c => c.id === 31), 'gone');
  await p.locator('main').getByRole('link', { name: /^Limits/ }).click(); const l = p.getByLabel('Longest time, in hours');
  await l.fill('30'); await l.press('Tab'); await p.getByText('The longest time is 1 to 24 hours', { exact: false }).waitFor(); await l.fill('12'); await l.press('Tab'); await until(() => w.ai.settings.max_hours === 12, 'shorter');
  await btn('New group').click(); await p.getByLabel('Name', { exact: true }).fill('Night shift'); await p.locator('.panel').getByLabel('ChatGPT', { exact: true }).check(); await btn('Make group').click(); await until(() => w.ai.groups.some(g => g.name === 'night-shift' && g.agents.length === 1), 'made');
});
await test('server: what arrived is moved, and gets a link', { scene: 'nas', size: [1440, 900], hash: '#/transfers' }, async ({ p, w, btn }) => {
  const more = async what => { await p.locator('.over', { hasText: 'From Mom' }).hover(); await btn('Actions for Old cars, Sunday.jpg and 1 more').click(); await p.getByRole('menuitem', { name: what }).click(); };
  await more('Make a link to them'); assert.equal(await p.getByLabel('Name', { exact: true }).inputValue(), 'From Mom'); await btn('Make link').click(); await btn('Copy link').waitFor(); assert.equal(w.ds[0].shares[0].in.length, 2); await p.locator('.panel').getByRole('button', { name: 'Close' }).click();
  await more('Move 2 items'); await btn('Up one folder').click(); await p.locator('.pick-list').getByText('Summer at the farm').click(); await btn('Move here').click();
  await until(() => w.ds[0].tree.has('Family/Summer at the farm/Old cars, Sunday.jpg'), 'moved');
});
// the server tells someone who isn't an admin less, and leaves out how much the whole index holds
await test('server: settings of someone who isn\u2019t an admin', { scene: 'nas', size: [1440, 900], hash: '#/settings', before: w => { w.host.admin = w.settings.admin = false; w.stats.status = { scanning: false, scanned_dirs: 0, last_end: w.stats.status.last_end }; } }, async ({ p }) => {
  await p.locator('.set-index').getByText('Storage and index').waitFor(); assert.equal(await p.locator('.set-index').getByText('People', { exact: true }).count(), 0);
  await p.locator('.set-index').getByText('AIs', { exact: true }).click(); await p.locator('.set-page').getByRole('heading', { name: 'AIs', exact: true }).waitFor(); await p.getByRole('link', { name: /^Crew/ }).waitFor(); assert.equal(await p.getByRole('switch', { name: 'Drop-off' }).count(), 0);
});
await test('server: on a phone, news goes by itself and Transfers keeps its number', { scene: 'nas', size: [412, 915], hash: '#/files' }, async ({ p }) => {
  await p.locator('.toast.news').waitFor(); await p.locator('.nav [data-view=transfers] .badge').waitFor(); await p.locator('.toast.news').waitFor({ state: 'detached', timeout: 12000 }); assert.ok(await p.locator('.nav [data-view=transfers] .badge').isVisible());
  await p.locator('.nav [data-view=transfers]').click(); await p.locator('.nav [data-view=transfers] .badge').waitFor({ state: 'hidden' });
});
await test('server: a shared folder is deleted with what was sent to it, when that is chosen', { scene: 'nas', size: [1440, 900], hash: '#/links/d-nas/Col4aS9dG2Hj' }, async ({ p, w, btn }) => {
  await p.locator('.side').getByRole('button', { name: 'Turn off' }).click(); await btn('Delete').click(); await btn('Delete link and uploads').click(); await until(() => w.purged === 'Col4aS9dG2Hj', 'both are gone');
});

// every place at every size: nothing wider than the screen, targets big enough, names on controls, contrast
for (const [w, h, touch] of [[412, 915, true], [880, 980, true], [1360, 860, false]]) for (const theme of ['light', 'dark']) {
  for (const scene of ['ready', 'transfers', 'nas']) await test(`layout ${w} ${theme} ${scene}`, { scene, size: [w, h], touch, init: `localStorage.setItem('burrow.theme', '${theme}')` }, async ({ p, go }) => {
    const bad = [];
    for (const at of scene === 'nas' ? ['#/files', '#/files/d-nas/Photos/Canada%202026?see=Red%20boat.jpg', '#/files/d-nas/House', '#/search?q=canada', '#/links', '#/links/d-nas/Mom9xK2vT4Lq', '#/transfers', '#/devices', '#/devices/d-desk', '#/activity', '#/trash', '#/ai', '#/ai/agent/desk-2p8x4v', '#/ai/share/sh-4mz8tq2w', '#/ai/files/31', '#/ai/key/7', '#/ai/limits', '#/ai/history', '#/settings', '#/settings/people', '#/settings/people/3', ...['sign-in', 'email', 'look', 'notices', 'networks', 'folders', 'nas', 'storage', 'links', 'address', 'tailscale', 'direct', 'about'].map(x => '#/settings/' + x)] : ['#/files', norway, '#/files/d-desk/Documents', '#/files/d-lap', '#/search?q=budget', '#/links', '#/devices', '#/ai', '#/settings', '#/links/d-desk/k3vQm8ZtR2pA', '#/devices/d-phone', '#/transfers', ...(scene === 'transfers' ? ['#/links/d-desk/rcvMovies001', '#/links/d-nas/rcvScans0002', '#/links/d-desk/rcvEnded0004'] : [])]) {
      await go(at); await p.waitForLoadState('networkidle').catch(() => {}); await p.waitForTimeout(150);
      await p.evaluate(() => Promise.race([Promise.allSettled(document.getAnimations().filter(a => a.effect.getTiming().iterations !== Infinity).map(a => a.finished)), new Promise(ok => setTimeout(ok, 2000))])); // colors on their way aren't the page's
      bad.push(...(await p.evaluate(({ w, touch }) => {
        const out = [], see = e => { const r = e.getBoundingClientRect(); return r.width && r.height && getComputedStyle(e).visibility !== 'hidden' ? r : null; };
        if (document.documentElement.scrollWidth > w || innerWidth > w) out.push(`page is ${Math.max(document.documentElement.scrollWidth, innerWidth)} wide`);
        for (const e of document.querySelectorAll('main button, main a, main input, .side button, .side a, .side input, .side select, .nav a')) {
          const r = see(e); if (!r || e.closest('.crumbs li, .fine, h2') || e.matches('.fname, .info, .check, .skip')) continue;
          if (!(e.getAttribute('aria-label') || e.innerText || e.labels?.[0]?.innerText || e.closest('label')?.innerText || '').trim()) out.push('no name: ' + e.outerHTML.slice(0, 90));
          const hit = e.closest('label, .file.plain, .over')?.getBoundingClientRect() || r;
          if (touch && Math.max(r.height, hit.height) < (e.type === 'checkbox' && e.role === 'switch' ? 30 : 40)) out.push(`only ${r.height} high: ${e.outerHTML.slice(0, 90)}`);
          if (r.right > w + 1) out.push('cut off: ' + e.outerHTML.slice(0, 90));
        }
        const rgb = c => c.match(/[\d.]+/g).map(Number), lum = c => c.slice(0, 3).map(v => { v /= 255; return v <= .03928 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4; }).reduce((a, v, i) => a + v * [.2126, .7152, .0722][i], 0);
        const bg = e => { for (; e; e = e.parentElement) { const c = rgb(getComputedStyle(e).backgroundColor); if (c.length < 4 || c[3] > .99) return c; } return [255, 255, 255]; };
        for (const e of document.querySelectorAll('body *')) {
          if (![...e.childNodes].some(n => n.nodeType === 3 && n.textContent.trim()) || !see(e) || e.closest('.sr, svg, :disabled, noscript')) continue;
          const [a, b] = [lum(rgb(getComputedStyle(e).color)), lum(bg(e))].sort((x, y) => y - x), q = (a + .05) / (b + .05);
          if (q < 4.5) out.push(`contrast ${q.toFixed(2)}: "${e.textContent.trim().slice(0, 40)}" ${e.className}`);
        }
        return out;
      }, { w, touch })).map(x => at + ' ' + x));
    }
    assert.deepEqual([...new Set(bad)], []);
  });
}
for (const size of [[1400, 900], [412, 850]]) await test(`Escape in a form keeps what was typed, ${size[0]}`, { hash: '#/files/d-desk/Documents', size }, async ({ p, act }) => {
  await act('Budget.xlsx', 'Share link');
  const form = p.locator('.share'), pw = p.getByLabel('Password for this link');
  await form.getByRole('checkbox', { name: 'Password', exact: true }).or(form.getByRole('switch', { name: 'Password', exact: true })).first().click();
  await pw.fill('fjord 7');
  await p.keyboard.press('Escape');
  assert.equal(await pw.inputValue(), 'fjord 7');
  await p.keyboard.press('Escape');
  await form.waitFor({ state: 'detached' });
});

await browser.close();
console.log(failed ? `${failed} of ${ran} failed` : `all ${ran} passed`);
process.exit(failed ? 1 : 0);
