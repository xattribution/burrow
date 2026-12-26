// Burrow's web UI in Chromium, against the stand-in server in _mock.mjs.
//
//   node web/test/_test.mjs [name part]
//
// Needs Playwright with Chromium; NODE_PATH or a global install both work.
// Every view is opened with hosting off and on. MOCK_WEB=<another web/> runs the "off" tests
// against another version.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { createRequire } from 'node:module';
import { execSync } from 'node:child_process';
import { serve, world } from './_mock.mjs';

const need = createRequire(import.meta.url);
let pw;
try { pw = need('playwright'); } catch { pw = createRequire(process.env.NODE_PATH ? process.env.NODE_PATH + '/' : execSync('npm root -g').toString().trim() + '/')('playwright'); }
const browser = await pw.chromium.launch();
const pick = process.argv[2] || '';
let failed = 0, ran = 0;
const until = async (fn, what) => { for (let i = 0; i < 80; i++) { if (await fn()) return; await new Promise(r => setTimeout(r, 50)); } assert.fail('never happened: ' + what); };
const now = () => Math.floor(Date.now() / 1000);
const asks = (w, more) => { w.joins.push({ id: 'j1', kind: 'windows', created: now() - 40, ip: '192.168.5.77', digits: '482913', name: 'Kitchen PC', ...more }); };
const enc = encodeURIComponent;

async function test(name, { scene = 'off', size = [1280, 850], url = '/', scheme = 'light', before } = {}, fn) {
  if (!name.includes(pick)) return;
  ran++;
  const w = world(scene);
  before?.(w);
  const m = await serve(w);
  const cx = await browser.newContext({ viewport: { width: size[0], height: size[1] }, colorScheme: scheme, permissions: ['clipboard-read', 'clipboard-write'], acceptDownloads: true });
  const p = await cx.newPage(), errors = [];
  p.setDefaultTimeout(4000);
  p.on('pageerror', e => { if (e.message !== 'Signed out') errors.push(String(e.stack)); }); // that one ends whatever was being read
  p.on('console', c => { if (c.type() === 'error' && /Content Security|Refused/.test(c.text())) errors.push(c.text()); });
  p.on('request', r => { if (!r.url().startsWith(m.url) && !/^(blob|data):/.test(r.url())) errors.push('outside request: ' + r.url()); });
  const t = { p, w, m, poke: m.poke, btn: n => p.getByRole('button', { name: n, exact: true }), go: u => p.goto(m.url + u), text: s => p.getByText(s, { exact: true }).first(),
    side: n => p.locator('#nav a', { has: p.getByText(n, { exact: true }) }), row: n => p.locator('.files tr[data-path]', { has: p.locator('.label', { hasText: n }) }).first(), sent: re => w.log.filter(l => re.test(l)) };
  try {
    await p.goto(m.url + url);
    await fn(t);
    assert.deepEqual(errors, []);
    console.log('ok   ' + name);
  } catch (e) { failed++; console.log('FAIL ' + name + '\n     ' + String(e.stack || e).split('\n').slice(0, 9).join('\n     ')); }
  await cx.close(); m.close();
}

// ---------- every view, as it is today ----------
const VIEWS = [
  ['folder', '/?path=DOCUMENTS', 'Notes.txt'], ['empty folder', '/?path=BACKUPS', 'This folder is empty.'],
  ['file panel', '/?path=DOCUMENTS&sel=' + enc('DOCUMENTS/Notes.txt'), 'Call the plumber.'], ['search', '/?view=search&q=norway', 'fjord.jpg'], ['search, nothing', '/?view=search&q=zzz', 'Nothing matches'],
  ['trash', '/?view=trash', 'Old lease.pdf'], ['links', '/?view=shares', 'Norway photos'], ['link panel', '/?view=shares&share=k3Jx9QpLm2', 'Save changes'], ['shared folder panel', '/?view=shares&share=c8Wq1', 'Contents'],
  ['new shared folder', '/?view=shares&tab=newfolder', 'Create shared folder'], ['new file drop', '/?view=shares&tab=newdrop', 'Create file drop'],
  ['file changes', '/?view=activity', 'cabin.jpg'], ['link activity', '/?view=activity&tab=links', 'Downloaded'], ['overview', '/?view=overview', 'Size by library'],
  ['users', '/?view=users', 'anna'], ['user panel', '/?view=users&user=2', 'Folder access'], ['new user', '/?view=users&tab=newuser', 'Create user'],
  ['settings', '/?view=settings', 'New token'],
];
for (const scene of ['off', 'on']) for (const [name, url, shows] of VIEWS) {
  await test(`${scene}: ${name}`, { scene, url }, async ({ p, w }) => {
    await p.getByText(shows).first().waitFor();
    assert.equal(await p.getByText('Couldn’t load this view.').count(), 0);
    assert.equal(await p.title(), scene === 'on' ? 'Netspline' : 'Burrow');
    assert.deepEqual(await p.locator('.brand span').allInnerTexts(), scene === 'on' ? [] : ['Burrow'], 'the name in the corner');
    if (scene === 'off') assert.deepEqual(w.log.filter(l => /\/api\/(app|peer)\//.test(l)), [], 'a Burrow without the line is never asked about devices');
  });
}
for (const scene of ['off', 'on']) {
  await test(`${scene}: a user who isn’t an admin`, { scene, url: '/?view=settings', before: w => { w.admin = false; w.user = 'anna'; } }, async ({ p, text }) => {
    await text('New token').waitFor();
    assert.equal(await p.getByText('Admin access').count(), 0);
    assert.equal(await p.locator('#nav', { hasText: 'Users' }).count(), 0);
  });
  await test(`${scene}: files are renamed, moved to the trash and put back`, { scene, url: '/?path=DOCUMENTS&sel=' + enc('DOCUMENTS/Notes.txt') }, async ({ p, w, btn }) => {
    const T = w.trees[''].files;
    await btn('Rename').click();
    await p.getByLabel('New name').fill('Ideas.txt');
    await p.keyboard.press('Enter');
    await until(() => T.has('DOCUMENTS/Ideas.txt'), 'renamed');
    await p.locator('.panel h2', { hasText: 'Ideas.txt' }).waitFor();
    await btn('Delete').click(); await btn('Move to trash').click();
    await until(() => !T.has('DOCUMENTS/Ideas.txt'), 'deleted');
    await p.goto(p.url().split('?')[0] + '?view=trash');
    await p.locator('tr', { hasText: 'Ideas.txt' }).getByRole('button', { name: 'Restore' }).click();
    await until(() => T.has('DOCUMENTS/Ideas.txt'), 'restored');
  });
  await test(`${scene}: a link is made, and a favorite`, { scene, url: '/?path=DOCUMENTS&sel=' + enc('DOCUMENTS/Notes.txt') }, async ({ p, w, btn }) => {
    await btn('Favorite').click();
    await until(() => w.trees[''].files.get('DOCUMENTS/Notes.txt').fav, 'favorite');
    await btn('New link').click(); await btn('Create link').click();
    await until(() => w.shares.length === 6, 'link');
    await btn('Add to shared folder').waitFor();
  });
  await test(`${scene}: upload, new folder, keys`, { scene, url: '/?path=DOCUMENTS' }, async ({ p, w, btn, row }) => {
    await p.locator('input[type=file]').setInputFiles({ name: 'scan.txt', mimeType: 'text/plain', buffer: Buffer.from('hello') });
    await until(() => w.trees[''].files.get('DOCUMENTS/scan.txt')?.size === 5, 'uploaded');
    await btn('New folder').click(); await p.getByLabel('New folder name').fill('2027'); await p.keyboard.press('Enter');
    await p.getByText('This folder is empty.').waitFor();
    await p.keyboard.press('Escape'); await p.keyboard.press('Backspace');
    await row('House').waitFor();
    await p.keyboard.press('ArrowDown');
    await p.locator('.files tr[aria-selected=true]', { hasText: '2027' }).waitFor();
    await p.keyboard.press('/'); await p.keyboard.type('gridfinity');
    await row('gridfinity bin.stl').waitFor();
    await p.keyboard.press('ArrowDown');
    await p.locator('.panel h2', { hasText: 'gridfinity bin.stl' }).waitFor();
  });
  await test(`${scene}: signing out and in with a code`, { scene, url: '/?view=settings', before: w => { w.twofa = '123456'; } }, async ({ p, w, btn }) => {
    await btn('Sign out').click();
    await p.getByRole('heading', { name: scene === 'on' ? 'Netspline' : 'Burrow' }).waitFor();
    const f = p.locator('.gate form');
    if (scene === 'on') { await f.getByText('netspline.example.com').waitFor(); assert.equal(await f.locator('[name=code]').isVisible(), false); }
    await f.locator('[name=user]').fill('jared'); await f.locator('[name=password]').fill('wrong'); await btn('Sign in').click();
    await f.getByText('wrong username or password').waitFor();
    await f.locator('[name=password]').fill(w.password); await btn('Sign in').click();
    await until(() => f.locator('[name=code]').evaluate(e => e.required), 'the code is asked for');
    await f.locator('[name=code]').fill('123456'); await btn('Sign in').click();
    await p.locator('.shell').waitFor();
  });
  await test(`${scene}: a wrong password in Settings is said there`, { scene, url: '/?view=settings' }, async ({ p, w, btn }) => {
    const f = p.locator('form', { has: p.locator('[name=cur]') });
    await f.locator('[name=cur]').fill('nope'); await f.locator('[name=nw]').fill('another long one'); await f.getByRole('button', { name: 'Save' }).click();
    await f.getByText('current password is wrong').waitFor();
    assert.equal(await f.locator('[name=nw]').inputValue(), 'another long one');
    w.signed = false; // and a session that ended still leads to the form
    await f.getByRole('button', { name: 'Save' }).click(); await btn('Sign in').waitFor();
    assert.ok(!await p.locator('[name=code]').isVisible(), 'no code is asked for before the password');
  });
  await test(`${scene}: Enter on a button presses it`, { scene, url: '/?path=DOCUMENTS&sel=' + enc('DOCUMENTS/Notes.txt') }, async ({ p, btn }) => {
    await btn('Favorite').focus(); await p.keyboard.press('Enter');
    await btn('Remove favorite').or(p.locator('[aria-pressed=true]')).first().waitFor();
    assert.equal(p.context().pages().length, 1);
    assert.match(p.url(), /path=DOCUMENTS&sel=/);
  });
  await test(`${scene}: checkboxes keep their size beside long text on a phone`, { scene, size: [412, 900], url: '/?view=settings' }, async ({ p }) => {
    await p.locator('.checks input').first().waitFor();
    for (const e of await p.locator('.checks input').all()) { const r = await e.boundingBox(); assert.deepEqual([r.width, r.height], [17, 17]); }
  });
  for (const url of ['/?view=settings', '/?view=users&user=2', '/?view=shares', '/?path=DOCUMENTS', '/?view=drops']) await test(`${scene}: nothing explains itself over the page, ${url}`, { scene, size: [412, 900], url }, async ({ p }) => {
    await p.waitForTimeout(400);
    assert.deepEqual(await p.evaluate(() => [...document.querySelectorAll('[title]:not(iframe), [role=tooltip], .info, .tip')].map(e => e.outerHTML.slice(0, 120))), []);
  });
  await test(`${scene}: first setup`, { scene, before: w => { w.setup = w.signed = false; } }, async ({ p, w, btn }) => {
    await p.getByText(scene === 'on' ? 'Set up Netspline' : 'Set up Burrow').waitFor();
    await p.locator('[name=password]').fill('a long password'); await btn('Finish setup').click();
    await p.locator('.shell').waitFor();
    assert.ok(w.setup);
  });
}
await test('off: the first page, and an address with a device in it', {}, async ({ p, go, text, row }) => {
  await row('DOCUMENTS').waitFor();
  assert.equal(await p.locator('.files thead').isVisible(), true);
  await text('All libraries').waitFor();
  await go('/?dev=pc&path=DOCUMENTS'); await row('Notes.txt').waitFor();
  await go('/?view=devices'); await row('DOCUMENTS').waitFor();
});
await test('failed: Settings says why, everything else is as it was', { scene: 'failed' }, async ({ p, go, text }) => {
  await text('All libraries').waitFor();
  assert.equal(await p.title(), 'Burrow');
  await go('/?view=settings');
  await p.getByText('Connect didn’t start.').waitFor();
  await p.getByText('there is no port to serve it on').waitFor();
});

// ---------- the other devices ----------
await test('devices: the first page shows every device and its folders', { scene: 'on' }, async ({ p, row, text, side }) => {
  await row('Desktop').waitFor(); await row('Movies').waitFor(); await row('PHOTOS').waitFor();
  await p.locator('.everything section', { hasText: 'Den PC' }).getByText('Off, last seen 3 days ago').waitFor();
  assert.equal(await p.locator('.everything', { hasText: 'Pixel 9' }).count(), 0, 'phones share no files');
  await p.locator('.everything section', { hasText: 'Office PC' }).locator('a.label', { hasText: 'Documents' }).click();
  await row('Invoices').waitFor();
  assert.match(p.url(), /dev=pc/);
  await p.locator('.crumbs').getByText('Office PC').click();
  await row('Desktop').waitFor();
  await p.locator('.crumbs').getByLabel('All files').click();
  await row('PHOTOS').waitFor();
  await side('Office PC').click(); await row('Desktop').waitFor();
  await text('Projects').waitFor();
});
await test('devices: everything done to files on another device goes there', { scene: 'on', url: '/?dev=pc&path=Documents' }, async ({ p, w, btn, row, sent }) => {
  const T = w.trees.pc.files;
  await p.locator('input[type=file]').setInputFiles({ name: 'scan.txt', mimeType: 'text/plain', buffer: Buffer.from('hello') });
  await until(() => T.get('Documents/scan.txt')?.size === 5, 'uploaded');
  await btn('New folder').click(); await p.getByLabel('New folder name').fill('2027'); await p.keyboard.press('Enter');
  await until(() => T.has('Documents/2027'), 'folder');
  await p.getByText('This folder is empty.').waitFor();
  assert.match(p.url(), /dev=pc/);
  await p.goBack();
  await row('Budget.xlsx').locator('td').last().click();
  await p.locator('.panel').getByText('Office PC').waitFor();
  await p.getByText('Links are made for files on the NAS.').waitFor();
  for (const b of ['New link', 'Favorite', 'Add to shared folder']) assert.equal(await btn(b).count(), 0, b);
  assert.equal(await p.locator('.panel a', { hasText: 'Download' }).getAttribute('href'), '/api/peer/pc/api/raw?path=Documents%2FBudget.xlsx&dl=1');
  await btn('Rename').click(); await p.getByLabel('New name').fill('Budget 2027.xlsx'); await p.keyboard.press('Enter');
  await until(() => T.has('Documents/Budget 2027.xlsx'), 'renamed');
  await p.locator('.panel h2', { hasText: 'Budget 2027.xlsx' }).waitFor();
  await btn('Delete').click(); await btn('Move to trash').click();
  await until(() => !T.has('Documents/Budget 2027.xlsx'), 'deleted');
  await p.goto(p.url().split('?')[0] + '?view=trash');
  await p.getByLabel('Device').selectOption('pc');
  await p.locator('tr', { hasText: 'Budget 2027.xlsx' }).getByRole('button', { name: 'Restore' }).click();
  await until(() => T.has('Documents/Budget 2027.xlsx'), 'restored');
  assert.match(p.url(), /dev=pc/);
  assert.deepEqual(sent(/^(POST|PUT|DELETE|PATCH) (?!\/api\/peer\/pc\/)/), [], 'nothing was changed on the NAS');
});
await test('devices: a row moves within its device, and is copied to another', { scene: 'on' }, async ({ p, w, go, row }) => {
  // Playwright's own drag doesn't carry custom types across elements reliably, so the events are made here.
  const drag = (from, to) => p.evaluate(([from, to]) => {
    const find = ([dev, path]) => [...document.querySelectorAll('[data-drop], tr[data-path]')].find(e => (e.dataset.path || e.dataset.drop) === path && (e.dataset.dev || '') === dev);
    const a = find(from), b = find(to), dt = new DataTransfer(), ev = n => new DragEvent(n, { bubbles: true, cancelable: true, dataTransfer: dt });
    a.dispatchEvent(ev('dragstart')); b.dispatchEvent(ev('dragover'));
    const marked = b.classList.contains('drop-on');
    b.dispatchEvent(ev('drop')); a.dispatchEvent(ev('dragend'));
    return marked;
  }, [from, to]);
  await go('/?view=search&q=norway'); await row('Norway raw').waitFor(); await row('norway cut.mp4').waitFor();
  assert.equal(await drag(['mac', 'Movies/norway cut.mp4'], ['pc', 'Pictures/Norway raw']), true);
  assert.equal(await drag(['pc', 'Desktop/Norway itinerary.docx'], ['', 'PHOTOS/2026 Norway']), true);
  await until(() => w.trees.pc.files.has('Pictures/Norway raw/norway cut.mp4') && w.trees[''].files.has('PHOTOS/2026 Norway/Norway itinerary.docx'), 'copied');
  assert.equal(w.log.filter(l => /fs\/move/.test(l)).length, 0);
  assert.ok(w.trees.mac.files.has('Movies/norway cut.mp4'));
  assert.ok(w.trees.pc.files.has('Desktop/Norway itinerary.docx'));
  assert.equal(await drag(['pc', 'Desktop/Norway itinerary.docx'], ['pc', 'Pictures/Norway raw']), true);
  await until(() => w.trees.pc.files.has('Pictures/Norway raw/Norway itinerary.docx'), 'moved on the PC');
  assert.equal(await drag(['', 'PHOTOS/2026 Norway/fjord.jpg'], ['', 'PHOTOS/2026 Norway']), false, 'it is there already');
});
await test('devices: search asks each one that is on, and says who wasn’t asked', { scene: 'on', url: '/?view=search&q=norway', before: w => { w.slow.mac = 700; } }, async ({ p, w, row, sent, btn }) => {
  await row('fjord.jpg').waitFor(); await row('Norway itinerary.docx').waitFor();
  await p.getByText('Searching…').waitFor();
  await row('norway cut.mp4').waitFor();
  await p.getByText('Den PC is off, so it wasn’t searched.').waitFor();
  const heads = await p.locator('.dev-head').allInnerTexts();
  assert.match(heads[0], /^NAS/);
  const asked = sent(/peer\/pc\/api\/search/).length;
  await row('Norway itinerary.docx').locator('td').last().click();
  await p.locator('.panel').getByText('Office PC').waitFor();
  assert.equal(sent(/peer\/pc\/api\/search/).length, asked, 'choosing a row doesn’t search again');
  assert.equal(await p.locator('.files tr[aria-selected=true]').count(), 1);
  await p.keyboard.press('Escape');
  await p.getByLabel('Library').selectOption('PHOTOS');
  await until(async () => await p.locator('.dev-head').count() === 1, 'one library means only the NAS');
});
await test('devices: the same path on two devices is two files', { scene: 'on', url: '/?view=search&q=notes', before: w => { w.trees.pc.files.set('DOCUMENTS/Notes.txt', { dir: false, size: 7, mtime: 1 }); } }, async ({ p }) => {
  const rows = p.locator('.files tr', { hasText: 'Notes.txt' });
  await until(async () => await rows.count() === 2, 'both');
  await p.keyboard.press('ArrowDown'); await until(async () => await rows.nth(0).getAttribute('aria-selected') === 'true', 'first');
  await p.locator('.panel').getByText('1.2 KB').waitFor();
  await p.keyboard.press('ArrowDown'); await until(async () => await rows.nth(1).getAttribute('aria-selected') === 'true', 'second');
  assert.equal(await rows.nth(0).getAttribute('aria-selected'), 'false');
  await p.locator('.panel').getByText('7 B (7 bytes)').waitFor();
});
await test('devices: one that is off says so, and opens by itself when it comes on', { scene: 'on', url: '/?dev=den' }, async ({ p, w, poke, row, side }) => {
  await p.getByText('Den PC is off.').waitFor();
  w.trees.den = w.trees.mac;
  Object.assign(w.devices.find(d => d.id === 'den'), { online: true, link: 'home' }); poke();
  await row('Movies').waitFor();
  await side('Den PC').waitFor();
  w.devices = w.devices.filter(d => d.id !== 'den'); poke();
  await p.getByText('That device isn’t on your account.').waitFor();
});
await test('devices: links on the NAS lead to the NAS', { scene: 'on', url: '/?view=search&dev=pc&path=Documents&q=fjord' }, async ({ p, row }) => {
  await row('fjord.jpg').locator('td').last().click();
  await p.locator('.panel a', { hasText: 'PHOTOS/2026 Norway' }).click();
  await until(() => !p.url().includes('dev='), 'left the PC');
  await row('cabin.jpg').waitFor();
});

// ---------- letting devices in ----------
await test('join: noticed anywhere, approved with its digits', { scene: 'on', url: '/?view=shares' }, async ({ p, w, btn, poke, side, row, go }) => {
  await p.getByText('Norway photos').waitFor();
  asks(w); poke();
  await p.getByText('A Windows PC wants to join your account.').waitFor();
  assert.equal((await side('All devices').locator('.count').innerText()), '1');
  await btn('Review').click();
  await until(() => w.opened.includes('j1'), 'opened');
  const f = p.getByLabel('The six digits on the new device');
  await f.fill('111-111'); assert.equal(await f.inputValue(), '111111');
  await btn('Approve').click(); await p.getByText('Those aren’t the digits').waitFor();
  await f.fill('482913'); await p.keyboard.press('Enter');
  await p.getByText('Tap Yes on the new device if it shows the same digits.').waitFor();
  await btn('Done').click();
  assert.equal(await p.locator('.notice').count(), 0);
  await go('/'); await p.locator('.dev-head', { hasText: 'Kitchen PC' }).waitFor(); await row('Work').waitFor();
});
await test('join: asks for the password again after a while', { scene: 'on', before: w => { asks(w); w.stale = true; } }, async ({ p, w, btn }) => {
  await btn('Review').click();
  assert.equal(await p.locator('[name=again]').isVisible(), false);
  await p.getByLabel('The six digits on the new device').fill('482913'); await btn('Approve').click();
  const pw = p.locator('[name=again]');
  await pw.waitFor();
  assert.equal(await p.locator('.dlg .err').innerText(), '');
  await pw.fill('nope'); await btn('Approve').click(); await p.getByText('That password is wrong').waitFor();
  await pw.fill(w.password); await p.keyboard.press('Enter');
  await p.getByText('Approved.').waitFor();
  assert.ok(w.devices.some(d => d.name === 'Kitchen PC'));
});
await test('password again: for what outlasts the sign-in', { scene: 'on', url: '/?view=users&user=2', before: w => { w.stale = true; } }, async ({ p, w, btn, go }) => {
  const pw = p.locator('.dlg [name=again]');
  await p.locator('.panel [name=pw]').fill('a new password');
  await btn('Save changes').click(); await pw.waitFor();
  await btn('Cancel').click();
  await p.locator('.panel .err', { hasText: 'Enter your password to go on.' }).waitFor();
  await btn('Save changes').click(); await pw.fill('nope'); await p.keyboard.press('Enter');
  await p.locator('.dlg .err', { hasText: 'That password is wrong' }).waitFor();
  await pw.fill(w.password); await p.keyboard.press('Enter');
  await p.locator('.panel .saved', { hasText: 'Saved' }).waitFor();
  assert.equal(await p.locator('dialog').count(), 0);
  assert.ok(w.log.filter(l => /PATCH \/api\/users\/2/.test(l)).length === 3, w.log.join());
  w.stale = true;
  await go('/?view=settings'); await btn('Pair a phone').click();
  await pw.fill(w.password); await btn('Go on').click();
  await p.getByAltText(/QR/).first().waitFor();
});
await test('users: your own password and two-factor sign-in are in Settings', { scene: 'on', url: '/?view=users&user=1' }, async ({ p, btn }) => {
  await btn('Save changes').waitFor();
  assert.equal(await p.locator('.panel [name=pw]').count(), 0);
  await btn('Remove').waitFor();
  assert.ok(await p.locator('.panel').evaluate(e => e.scrollWidth <= e.clientWidth), 'the list of phones fits');
  await btn('Save changes').click(); await p.locator('.panel .saved', { hasText: 'Saved' }).waitFor();
  await p.locator('.panel').getByRole('link', { name: 'Settings' }).click();
  await p.getByText('Current password').waitFor();
});
await test('join: refused, or gone by itself', { scene: 'on', before: w => asks(w) }, async ({ p, w, btn, poke }) => {
  await btn('Review').click(); await btn('Don’t allow').click();
  await until(async () => await p.locator('dialog').count() === 0, 'closed');
  assert.equal(w.joins.length, 0);
  asks(w, { id: 'j2' }); poke(); await btn('Review').click(); await p.locator('dialog').waitFor();
  w.joins = []; poke();
  await until(async () => await p.locator('dialog').count() === 0, 'closed when it stopped asking');
});
await test('add: apps to get, both ways in, and what happens then', { scene: 'on', before: w => { w.stale = true; } }, async ({ p, w, btn, poke, row }) => {
  await btn('Add device').click();
  assert.equal(await p.locator('.apps a', { hasText: 'Windows' }).getAttribute('href'), 'https://downloads.example.com/Netspline-setup.exe');
  assert.match(await p.locator('.apps span.btn').innerText(), /Linux\s+Not available yet/);
  await p.locator('.panel').getByText('netspline.example.com').waitFor();
  await btn('Use a code').click(); await btn('Show code').click();
  await p.locator('[name=again]').fill(w.password); await p.keyboard.press('Enter');
  await p.getByAltText('QR code that adds a device').waitFor();
  poke(); w.devices.find(d => d.id === 'pc').link = 'relay'; poke();
  await p.waitForTimeout(300);
  assert.equal(await p.getByAltText('QR code that adds a device').count(), 1, 'news doesn’t take the code away');
  w.trees.new = w.trees.mac; w.devices.push({ id: 'new', name: 'Loft PC', kind: 'windows', manager: true, this: false, online: true, link: 'ready', last_seen: now(), folders: 3 }); poke();
  await p.getByText('Loft PC was added.').waitFor();
  await btn('Show its files').click(); await row('Movies').waitFor();
});
await test('devices view: remove, rename, advice', { scene: 'on', url: '/?view=devices', before: w => { w.two_factor = false; w.connect.home = ''; } }, async ({ p, w, btn, go, poke }) => {
  await p.getByText('Turn on two-factor sign-in.').waitFor();
  await p.locator('.devs tr', { hasText: 'Office PC' }).locator('td').first().click();
  await btn('Remove device').click(); await btn('Remove Office PC').click();
  await until(async () => !w.devices.some(d => d.id === 'pc') && await p.locator('.devs tr', { hasText: 'Office PC' }).count() === 0, 'removed');
  await p.locator('.devs tr', { hasText: 'This server' }).locator('td').first().click();
  assert.equal(await btn('Remove device').count(), 0, 'the NAS stays');
  const n = p.locator('.panel [name=name]');
  await n.fill('Half a na'); w.devices[1].link = 'home'; poke(); await p.waitForTimeout(300);
  assert.equal(await n.inputValue(), 'Half a na', 'news doesn’t wipe what is being typed');
  await n.fill('Vault'); await btn('Rename').click();
  await p.locator('.devs tr', { hasText: 'Vault' }).waitFor();
  await btn('Set home address').click();
  const lan = p.locator('[name=lan]');
  await lan.waitFor(); await lan.fill('https://192.168.5.9:47823');
  await go('/?view=devices'); await btn('Set it up').click(); await btn('Set up two-factor sign-in').waitFor();
});
await test('devices view: only the NAS yet', { scene: 'alone' }, async ({ p, btn, go }) => {
  await p.getByText('Files on your computers show up here once they’re added.').waitFor();
  await go('/?view=devices'); await p.getByText('Only this NAS so far.').waitFor();
  await btn('Add device').waitFor();
});
await test('devices view: a user who isn’t an admin can’t rename the NAS', { scene: 'on', url: '/?view=devices&dev=nas', before: w => { w.admin = false; w.connect.home = ''; } }, async ({ p }) => {
  await p.locator('.panel h2', { hasText: 'NAS' }).waitFor();
  assert.equal(await p.locator('.panel [name=name]').count(), 0);
  assert.equal(await p.getByText('Set home address').count(), 0);
});
await test('devices: when their state can’t be read, the NAS still works', { scene: 'on', before: w => { w.broken = 'Connect is starting'; } }, async ({ p, go, row }) => {
  await row('PHOTOS').waitFor();
  await go('/?view=devices'); await p.getByText('Your devices can’t be shown right now.').waitFor();
});

// ---------- when things go wrong, or slowly ----------
await test('join: news of the approval before its answer doesn’t close the last step', { scene: 'on', before: w => { asks(w); w.lateAnswer = 500; } }, async ({ p, btn }) => {
  await btn('Review').click();
  await p.getByLabel('The six digits on the new device').fill('482913'); await btn('Approve').click();
  await p.locator('dialog').getByText('Tap Yes on the new device').waitFor();
});
await test('join: a kind the page doesn’t know', { scene: 'on', before: w => asks(w, { kind: 'constructor' }) }, async ({ p }) => { await p.getByText('A device wants to join').waitFor(); });
await test('slow: the NAS’s files don’t wait for the devices, and nothing counts as added', { scene: 'on', url: '/?view=devices&tab=add', before: w => { w.slowState = 2500; } }, async ({ p, go, text, row }) => {
  await text('1. Get Netspline on it').waitFor({ timeout: 2300 });
  await p.locator('.devs').getByText('Office PC').waitFor();
  assert.equal(await p.getByText('was added.').count(), 0);
  await go('/'); await row('PHOTOS').waitFor({ timeout: 2300 }); await row('Desktop').waitFor();
});
await test('slow: the next person never gets the last one’s devices', { scene: 'on', url: '/?view=settings' }, async ({ p, w, btn, row, side }) => {
  await btn('Sign out').waitFor(); await side('Office PC').waitFor();
  w.slowState = 1200; await p.evaluate(() => { readConnect(); });
  await p.waitForTimeout(100);
  await btn('Sign out').click(); w.slowState = 0;
  w.devices = [w.devices[0], { ...w.devices[1], name: 'Anna’s laptop' }];
  await p.locator('.gate [name=user]').fill('anna');
  await p.evaluate(() => api('/api/ls?path=').catch(() => {})); await p.waitForTimeout(200);
  assert.equal(await p.locator('.gate [name=user]').inputValue(), 'anna', 'a late answer doesn’t empty the form');
  await p.locator('.gate [name=password]').fill(w.password); await btn('Sign in').click();
  await side('Anna’s laptop').waitFor();
  await p.waitForTimeout(1500);
  assert.equal(await p.getByText('Office PC').count(), 0);
});
await test('slow: what is being opened is said, and the old file’s buttons go', { scene: 'on', url: '/?dev=pc&path=Documents&sel=' + enc('Documents/Budget.xlsx') }, async ({ p, w, btn, row, side }) => {
  await btn('Delete').waitFor();
  w.slow.pc = 1200;
  w.trees.pc.files.set('Documents/Plan.txt', { dir: false, size: 7, mtime: 1 });
  await p.locator('.files a', { hasText: 'Invoices' }).click();
  await p.getByText('Waiting for Office PC').waitFor(); assert.equal(await btn('Delete').count(), 0);
  await row('Invoice 119.pdf').locator('td').last().click();
  await p.locator('.panel').getByText('Opening…').waitFor();
  assert.equal(await row('Invoice 119.pdf').count(), 1, 'the list stays while a row is chosen');
  await p.keyboard.press('Escape'); await p.waitForTimeout(2600);
  assert.equal(await p.locator('.panel').isVisible(), false, 'a closed panel stays closed');
});
await test('a device goes off while its file is open, and comes back', { scene: 'on', url: '/?view=search&q=itinerary' }, async ({ p, w, poke, row, btn, m }) => {
  const pc = w.devices.find(d => d.id === 'pc');
  await row('Norway itinerary.docx').locator('td').last().click();
  await btn('Delete').waitFor();
  pc.online = false; // not known here yet
  await p.locator('.panel a', { hasText: 'Download' }).click();
  await p.locator('.panel .err', { hasText: 'off or out of reach' }).waitFor();
  assert.ok(p.url().startsWith(m.url + '/?'), 'the page is still there');
  pc.link = 'offline'; poke();
  await p.locator('.panel').getByText('off or out of reach').waitFor(); await until(async () => await btn('Delete').count() === 0, 'no buttons');
  await p.getByText('Office PC is off, so it wasn’t searched.').waitFor();
  Object.assign(pc, { online: true, link: 'home' }); poke();
  await btn('Delete').waitFor(); await row('Norway itinerary.docx').waitFor();
  const dl = p.waitForRequest(/peer\/pc\/api\/raw.*dl=1/); await p.locator('.panel a', { hasText: 'Download' }).click(); await dl;
});
await test('search: a file deleted on a device leaves the results', { scene: 'on', url: '/?view=search&q=itinerary' }, async ({ p, btn, row }) => {
  await row('Norway itinerary.docx').locator('td').last().click();
  await btn('Delete').click(); await btn('Move to trash').click();
  await until(async () => await row('Norway itinerary.docx').count() === 0, 'gone');
});
await test('upload: goes on when the device was away for a moment', { scene: 'on', url: '/?dev=pc&path=Documents' }, async ({ p, w, row }) => {
  await row('Budget.xlsx').waitFor();
  const pc = w.devices.find(d => d.id === 'pc');
  await p.route('**/api/uploads/*?offset=4194304', async r => { pc.online = false; setTimeout(() => { pc.online = true; }, 2500); await r.continue(); }, { times: 1 });
  await p.locator('input[type=file]').setInputFiles({ name: 'big.bin', mimeType: 'text/plain', buffer: Buffer.alloc(9 << 20) });
  await p.locator('.tray').getByText('Reconnecting').waitFor();
  await p.locator('.tray').getByText('Done').waitFor({ timeout: 9000 });
  assert.equal(w.trees.pc.files.get('Documents/big.bin').size, 9 << 20);
});
await test('signed out in another tab: the form shows, with nothing over it', { scene: 'on', before: w => asks(w) }, async ({ p, w, btn, poke }) => {
  await btn('Review').click(); await p.locator('dialog').waitFor();
  w.signed = false; poke();
  await btn('Sign in').click({ timeout: 3000 });
});
await test('devices: when their state can’t be read, nothing is said to be gone', { scene: 'on', url: '/?dev=pc', before: w => { w.broken = 'Connect is starting'; w.devices[1].online = false; } }, async ({ p, w, btn, row }) => {
  await p.getByText('Your devices can’t be shown right now.').waitFor();
  assert.equal(await p.getByText('on your account').count(), 0);
  w.broken = ''; w.devices[1].online = true; await btn('Try again').click(); await row('Desktop').waitFor();
});
await test('keys: Enter presses the button in focus, and folding keeps the focus', { scene: 'on', before: w => asks(w) }, async ({ p, btn }) => {
  await btn('Folders on Office PC').focus(); await p.keyboard.press('Enter');
  await p.locator('.fold[aria-expanded=true]').waitFor();
  assert.equal(await p.evaluate(() => document.activeElement.getAttribute('aria-label')), 'Folders on Office PC');
  await btn('Review').focus(); await p.keyboard.press('Enter');
  await p.locator('dialog').waitFor();
});
await test('settings: home address once set, and a wrong password', { scene: 'on', url: '/?view=devices', before: w => { w.connect.home = ''; } }, async ({ p, btn, side }) => {
  await btn('Set home address').click();
  const f = p.locator('form', { has: p.locator('[name=lan]') });
  await f.locator('[name=lan]').fill('https://192.168.5.9:47823'); await f.getByRole('button', { name: 'Save' }).click(); await f.getByText('Saved').waitFor();
  const g = p.locator('form', { has: p.locator('[name=cur]') });
  await g.locator('[name=cur]').fill('nope'); await g.locator('[name=nw]').fill('another long one'); await g.getByRole('button', { name: 'Save' }).click();
  await g.getByText('current password is wrong').waitFor();
  await side('All devices').click(); await p.locator('.devs').waitFor();
  assert.equal(await btn('Set home address').count(), 0);
});
for (const scene of ['off', 'failed', 'on']) await test(`tokens: one without folders on the NAS never widens by being saved (${scene})`, { scene, url: '/?view=settings', before: w => { w.broken = 'Connect is starting'; Object.assign(w.tokens[0].scope, { folders: [], none_here: true, devices: { pc: ['Documents'] } }); } }, async ({ p, w, btn }) => {
  await btn('Edit').click(); await p.locator('.panel [name=name]').fill('Renamed'); await p.locator('.panel').getByRole('button', { name: 'Save changes' }).click();
  await p.locator('.panel .saved', { hasText: 'Saved' }).waitFor();
  const { folders, none_here, devices } = w.tokens[0].scope;
  assert.deepEqual({ folders, none_here, devices }, { folders: [], none_here: true, devices: { pc: ['Documents'] } });
});
for (const size of [[412, 900], [1280, 850]]) await test(`names: long ones and markup, ${size[0]}`, { scene: 'on', size, before: w => {
  const long = 'A very long computer name that somebody typed without thinking about it', x = '<img src=x onerror=alert(1)>';
  w.devices[0].name = long + ' NAS'; w.devices.find(d => d.id === 'pc').name = long; w.devices.find(d => d.id === 'mac').name = x; w.devices.find(d => d.id === 'den').name = 'unbroken'.repeat(8);
  for (let i = 0; i < 400; i++) w.trees.pc.files.set(`Documents/${'long '.repeat(i % 30)}photo ${i} ${x}.jpg`, { dir: false, size: 9e6, mtime: 1 });
  w.trees.pc.files.set('Desktop/' + x, { dir: true, size: 0, mtime: 1 });
} }, async ({ p, go }) => {
  p.on('dialog', d => { d.dismiss(); assert.fail('ran a name as code'); });
  for (const u of ['/', '/?dev=pc&path=Documents', '/?dev=pc&path=Desktop&sel=' + enc('Desktop/<img src=x onerror=alert(1)>'), '/?view=devices&dev=mac', '/?view=search&q=photo', '/?view=trash&dev=mac', '/?view=settings']) {
    await go(u); await p.waitForTimeout(400);
    const r = await p.evaluate(() => { const c = document.querySelector('#content'); return { wide: c.scrollWidth > c.clientWidth, made: document.querySelectorAll('img[src=x]').length, tall: Math.max(0, ...[...document.querySelectorAll('.devrow, .dev-head')].map(e => e.offsetHeight)) }; });
    assert.ok(!r.wide && !r.made && r.tall < 50, u + ' ' + JSON.stringify(r));
  }
  if (size[0] > 500) assert.deepEqual(await p.evaluate(() => [...document.querySelectorAll('.devrow > :last-child, .devrow .onoff')].filter(e => e.getBoundingClientRect().right > document.querySelector('.side').getBoundingClientRect().right).length), 0, 'the dots stay in the side bar');
  if (size[0] < 500) { await go('/?dev=pc&path=Documents'); const b = await p.locator('.crumbs b').boundingBox(); assert.ok(b.x + b.width < size[0], 'the folder’s own name shows beside a long device name'); }
});

// ---------- signing in for a device ----------
const signed = async (p, w, btn) => { await p.locator('[name=user]').fill('jared'); await p.locator('[name=password]').fill(w.password); await btn('Sign in').click(); };
await test('next: goes on to the device’s sign-in', { scene: 'on', url: '/?next=' + enc('/signin?device=abc&state=x%2By'), before: w => { w.signed = false; } }, async ({ p, w, btn }) => {
  await p.getByText('Sign in to add your device').waitFor();
  await signed(p, w, btn);
  await p.locator('#consent').waitFor();
  assert.match(p.url(), /\/signin\?device=abc&state=x%2By$/);
});
await test('next: nobody is sent anywhere else', { scene: 'on' }, async ({ p, m, go }) => {
  for (const bad of ['//evil.example/signin', 'https://evil.example/signin', '/signinx', '/\\evil.example', '/s/abc', 'javascript:alert(1)', '/signin/../s/x', '/signin/password']) {
    await go('/?next=' + enc(bad)); await p.locator('.shell').waitFor();
    assert.ok(p.url().startsWith(m.url + '/?next='), bad);
  }
});
await test('next: another person, though someone is signed in', { scene: 'on', url: '/?next=' + enc('/signin?device=abc&again=1') }, async ({ p, w, btn }) => {
  await signed(p, w, btn);
  await p.locator('#consent').waitFor();
  assert.match(p.url(), /\/signin\?device=abc$/);
});
await test('next: signed in already goes on at once, but not in circles', { scene: 'on', url: '/?next=' + enc('/device') }, async ({ p, go }) => {
  await p.waitForURL('**/device');
  await go('/?next=' + enc('/device')); await p.locator('.shell').waitFor();
});
await test('off: next means nothing', { url: '/?next=' + enc('/signin?device=abc') }, async ({ p }) => { await p.locator('.shell').waitFor(); assert.match(p.url(), /next=/); });

// ---------- the bar on a phone ----------
for (const [who, admin] of [['an admin', true], ['a user', false]]) await test(`phone bar: everything fits, for ${who}`, { scene: 'on', size: [412, 900], url: '/', before: w => { asks(w); asks(w, { id: 'j2' }); w.admin = admin; } }, async ({ p, go, btn, row }) => {
  const bar = p.locator('#nav > :visible');
  await p.locator('.count').waitFor();
  const names = async () => (await bar.allInnerTexts()).map(x => x.replace(/\s+/g, ' ').trim());
  assert.deepEqual(await names(), ['All files', 'Devices 2', 'Links', 'More']);
  const inside = async l => { for (const e of await l.all()) { const r = await e.boundingBox(); assert.ok(r.x >= 0 && r.x + r.width <= 412 && r.height >= 44, JSON.stringify(r)); } };
  await inside(bar);
  assert.ok(await p.evaluate(() => { const s = document.querySelector('.side'); return s.scrollWidth <= s.clientWidth; }));
  await btn('More').click();
  const menu = p.locator('#more-menu a');
  assert.deepEqual(await menu.allInnerTexts(), ['Recently deleted', 'Activity', 'Overview', ...(admin ? ['Users'] : []), 'Settings', 'Help']);
  await inside(menu);
  await p.keyboard.press('Escape');
  assert.equal(await menu.count(), 0);
  await btn('More').click(); await menu.getByText('Overview').click();
  await p.getByText('Size by library').waitFor();
  assert.equal(await menu.count(), 0);
  assert.ok(await p.locator('.more[data-current]').isVisible(), 'More stands for the page that is open');
  await p.locator('.more').click(); await p.locator('#content').click({ position: { x: 5, y: 300 } });
  assert.equal(await menu.count(), 0);
  await p.locator('#nav a:visible', { hasText: 'Devices' }).click(); await p.locator('.devs').waitFor();
});

// ---------- tokens ----------
await test('tokens: folders on other devices, kept while one is off', { scene: 'on', url: '/?view=settings', before: w => { w.tokens[0].scope.devices = { den: ['Videos'], pc: ['Documents/Invoices'] }; } }, async ({ p, w, btn }) => {
  await p.getByText('Documents/Invoices on Office PC').waitFor();
  await btn('Edit').click();
  await p.getByLabel('Pictures').check();
  await p.locator('.panel').getByRole('button', { name: 'Save changes' }).click();
  await p.locator('.panel .saved', { hasText: 'Saved' }).waitFor();
  assert.deepEqual(w.tokens[0].scope.devices, { den: ['Videos'], pc: ['Documents/Invoices', 'Pictures'] });
  await btn('New token').click();
  await p.locator('.panel [name=name]').fill('Phone'); await p.getByLabel('None on the NAS').check();
  await btn('Create token').click(); await p.getByText('choose at least one folder').waitFor();
  await p.getByLabel('Pictures').check(); await btn('Create token').click();
  await p.getByText('Copy this token now.').waitFor();
  assert.deepEqual([w.tokens[0].scope.none_here, w.tokens[0].scope.folders, w.tokens[0].scope.devices], [true, [], { pc: ['Pictures'] }]);
});
await test('off: a token is saved as it always was', { url: '/?view=settings' }, async ({ p, w, btn }) => {
  await btn('Edit').click(); await p.locator('.panel').getByRole('button', { name: 'Save changes' }).click();
  await p.locator('.panel .saved', { hasText: 'Saved' }).waitFor();
  assert.deepEqual(Object.keys(w.tokens[0].scope).sort(), ['api', 'folders', 'tools']);
});

// ---------- copying to another device ----------
const drag = (p, from, to) => p.evaluate(([from, to]) => { // the page's own drag events; a real mouse can't be steered to a row that scrolls
  const a = document.querySelector(from), b = document.querySelector(to), dataTransfer = new DataTransfer();
  a.dispatchEvent(new DragEvent('dragstart', { bubbles: true, dataTransfer }));
  b.dispatchEvent(new DragEvent('dragover', { bubbles: true, cancelable: true, dataTransfer }));
  const hint = document.querySelector('#drophint')?.textContent || '', on = b.classList.contains('drop-on');
  b.dispatchEvent(new DragEvent('drop', { bubbles: true, cancelable: true, dataTransfer }));
  a.dispatchEvent(new DragEvent('dragend', { bubbles: true, dataTransfer }));
  return { hint, on };
}, [from, to]);
// hover holds something over a device in the side bar until its folders show
const hover = (p, from, dev, folder) => p.evaluate(([from, dev]) => {
  const dataTransfer = new DataTransfer();
  document.querySelector(from).dispatchEvent(new DragEvent('dragstart', { bubbles: true, dataTransfer }));
  document.querySelector(`[data-unfold=${dev}] a`).dispatchEvent(new DragEvent('dragover', { bubbles: true, cancelable: true, dataTransfer }));
}, [from, dev]).then(() => p.locator(`#nav [data-dev=${dev}][data-drop=${folder}]`).waitFor());
await test('copy: a file to a folder on a PC, through the dialog', { scene: 'on', url: '/?path=DOCUMENTS&sel=' + enc('DOCUMENTS/Notes.txt') }, async ({ p, w, btn }) => {
  await btn('Copy to…').click();
  const d = p.locator('dialog');
  assert.equal(await d.locator('.pick button', { hasText: 'Den PC' }).isDisabled(), true, 'a device that is off');
  assert.equal(await d.locator('.pick button', { hasText: 'Pixel' }).count(), 0, 'a phone takes no files');
  await d.locator('.pick button', { hasText: 'Office PC' }).click();
  await d.locator('b', { hasText: 'Office PC' }).waitFor();
  assert.equal(await btn('Copy here').isDisabled(), true, 'beside the shared folders is no place');
  await d.locator('.pick button', { hasText: 'Documents' }).click();
  await d.getByText('Office PC / Documents').waitFor();
  await d.getByRole('button', { name: 'New folder' }).click(); await p.getByLabel('New folder name').fill('From NAS'); await p.keyboard.press('Enter');
  await d.getByText('Office PC / Documents / From NAS').waitFor();
  await btn('Copy here').click();
  await until(() => w.trees.pc.files.get('Documents/From NAS/Notes.txt')?.size === 1204, 'copied');
  assert.ok(w.trees[''].files.has('DOCUMENTS/Notes.txt'), 'the original stays');
  await p.locator('#tray .copy', { hasText: 'Copied 1 file, 1.2 KB' }).waitFor();
  await p.locator('#tray', { hasText: 'From NAS / DOCUMENTS to Office PC / Documents / From NAS' }).waitFor();
  await p.locator('#tray').getByRole('button', { name: 'Close' }).click();
  await until(() => !w.copies.length, 'taken off the list');
});
await test('copy: a taken name gets another one', { scene: 'on', url: '/?path=DOCUMENTS&sel=' + enc('DOCUMENTS/Notes.txt') }, async ({ p, w, btn }) => {
  await btn('Copy to…').click();
  await p.locator('.pick button', { hasText: 'NAS' }).click(); await p.locator('.pick button', { hasText: 'DOCUMENTS' }).click();
  await p.getByText('Copy it as').waitFor();
  assert.equal(await p.locator('[name=as]').inputValue(), 'Notes (2).txt');
  await btn('Copy here').click();
  await p.locator('.files .label', { hasText: 'Notes (2).txt' }).waitFor(); // and the folder on screen shows it
});
await test('copy: a folder that is there is filled up', { scene: 'on', url: '/?path=DOCUMENTS&sel=' + enc('DOCUMENTS/Taxes') }, async ({ p, w, btn }) => {
  w.trees.pc.files.set('Documents/Taxes', { dir: true, size: 0, mtime: 1 });
  await btn('Copy to…').click();
  await p.locator('.pick button', { hasText: 'Office PC' }).click(); await p.locator('.pick button', { hasText: 'Documents' }).click();
  await btn('Copy what\u2019s missing').click();
  await until(() => [...w.trees.pc.files.keys()].some(k => k.startsWith('Documents/Taxes/')), 'copied');
});
await test('copy: not into itself, not into a folder that takes nothing', { scene: 'on', url: '/?path=DOCUMENTS&sel=' + enc('DOCUMENTS/Taxes') }, async ({ p, btn }) => {
  await btn('Copy to…').click();
  for (const n of ['NAS', 'DOCUMENTS', 'Taxes']) await p.locator('.pick button', { hasText: n }).first().click();
  await p.getByText('This is inside the folder you’re copying.').waitFor();
  assert.equal(await btn('Copy here').isDisabled(), true);
});
await test('copy: dropped on another device’s folder', { scene: 'on', url: '/?path=PHOTOS' }, async ({ p, w, btn }) => {
  await p.locator('#nav [data-unfold=pc] .fold').waitFor();
  await hover(p, 'tr[data-path="PHOTOS/2026 Norway"]', 'pc', 'Pictures');
  assert.deepEqual(await drag(p, 'tr[data-path="PHOTOS/2026 Norway"]', '#nav [data-dev=pc][data-drop=Pictures]'), { hint: 'Copy to Pictures on Office PC', on: true });
  await until(() => w.trees.pc.files.has('Pictures/2026 Norway/fjord.jpg'), 'copied');
  assert.ok(w.trees[''].files.has('PHOTOS/2026 Norway/fjord.jpg'));
  await until(async () => !await p.locator('#nav [data-dev=pc][data-drop]').count(), 'the folders fold up again');
  await hover(p, 'tr[data-path="PHOTOS/2026 Norway"]', 'pc', 'Pictures');
  assert.deepEqual(await drag(p, 'tr[data-path="PHOTOS/2026 Norway"]', '#nav [data-dev=pc][data-drop=Pictures]'), { hint: 'Copy to Pictures on Office PC', on: true });
  await p.locator('#tray .err', { hasText: 'already there' }).waitFor();
  w.trees.pc.files.delete('Pictures/2026 Norway/fjord.jpg');
  await btn('Copy what\u2019s missing').click(); // the same folder once more goes on with it
  await until(() => w.trees.pc.files.has('Pictures/2026 Norway/fjord.jpg'), 'filled up');
  assert.equal([...w.trees.pc.files.keys()].filter(k => /Norway \(2\)/.test(k)).length, 0);
});
await test('copy: from a PC to the NAS and to a Mac, and a move stays a move', { scene: 'on', url: '/?dev=pc&path=Documents' }, async ({ p, w }) => {
  await p.locator('#nav [data-unfold=mac] .fold').waitFor();
  assert.equal((await drag(p, 'tr[data-path="Documents/Budget.xlsx"]', '#nav [data-drop=BACKUPS]')).hint, 'Copy to BACKUPS on NAS');
  await hover(p, 'tr[data-path="Documents/Budget.xlsx"]', 'mac', 'Work');
  assert.equal((await drag(p, 'tr[data-path="Documents/Budget.xlsx"]', '#nav [data-dev=mac][data-drop=Work]')).hint, 'Copy to Work on MacBook Air');
  await until(() => w.trees[''].files.has('BACKUPS/Budget.xlsx') && w.trees.mac.files.has('Work/Budget.xlsx'), 'both');
  assert.equal((await drag(p, 'tr[data-path="Documents/Budget.xlsx"]', 'tr[data-path="Documents/Invoices"]')).hint, 'Move to Invoices');
  await until(() => w.trees.pc.files.has('Documents/Invoices/Budget.xlsx') && !w.trees.pc.files.has('Documents/Budget.xlsx'), 'moved');
});
await test('copy: a whole shared folder can be dragged, but not moved', { scene: 'on', url: '/' }, async ({ p, w }) => {
  await p.locator('.tiles tr[data-dev=pc][data-path=Desktop]').waitFor();
  assert.deepEqual(await drag(p, '.tiles tr[data-dev=pc][data-path=Desktop]', '.tiles tr[data-dev=pc][data-path=Pictures]'), { hint: '', on: false });
  assert.equal((await drag(p, '.tiles tr[data-dev=pc][data-path=Desktop]', '.tiles tr[data-path=BACKUPS]')).hint, 'Copy to BACKUPS on NAS');
  await until(() => w.trees[''].files.has('BACKUPS/Desktop/screenshot.png'), 'copied');
  assert.equal(w.log.filter(l => /fs\/move/.test(l)).length, 0);
});
await test('copy: progress, a device that goes away and comes back, cancel, a page opened later', { scene: 'on', url: '/?path=MEDIA/Movies', before: w => { w.copyStep = 0.02; } }, async ({ p, w, poke, go }) => {
  const pc = w.devices.find(d => d.id === 'pc'), row = p.locator('#tray .copy');
  await p.locator('#nav [data-unfold=pc] .fold').waitFor();
  await hover(p, 'tr[data-path="MEDIA/Movies/Family 2019.mp4"]', 'pc', 'Desktop');
  await drag(p, 'tr[data-path="MEDIA/Movies/Family 2019.mp4"]', '#nav [data-dev=pc][data-drop=Desktop]');
  await row.getByText(/MB of 2\.6 GB/).waitFor();
  pc.online = false; pc.link = 'offline'; poke();
  await row.getByText('Office PC is away. This goes on when it’s back.').waitFor();
  pc.online = true; pc.link = 'home'; poke();
  await row.getByText(/MB of 2\.6 GB/).waitFor();
  await go('/'); await row.getByText(/MB of 2\.6 GB/).waitFor();
  await p.locator('#tray').getByRole('button', { name: 'Close' }).click();
  await p.waitForTimeout(1200); assert.equal(await row.count(), 0, 'closed, it stays out of the way');
  await go('/'); await row.getByRole('button', { name: 'Cancel' }).click();
  await row.getByText('Canceled.').waitFor();
  assert.ok(!w.trees.pc.files.has('Desktop/Family 2019.mp4'));
});
await test('copy: what was left out is named, and a restart is told', { scene: 'on', url: '/?path=PHOTOS&sel=' + enc('PHOTOS/2026 Norway'), before: w => { w.leftOut = [{ path: 'a:b.jpg', error: 'That isn’t a valid name.' }]; } }, async ({ p, w, btn, poke }) => {
  const start = async () => { await btn('Copy to…').click(); await p.locator('.pick button', { hasText: 'MacBook' }).click(); await p.locator('.pick button', { hasText: 'Work' }).click(); await btn('Copy here').click(); };
  await start();
  await p.getByText('Copied 2 files, 13.2 MB. 1 file left out').waitFor();
  await p.getByText('What was left out').click(); await p.getByText('a:b.jpg').waitFor();
  w.trees.mac.files.delete('Work/2026 Norway'); w.copyStep = 0.01;
  await start();
  await p.getByText(/KB of 13\.2 MB/).waitFor();
  w.copies = []; poke();
  await p.locator('#tray .err', { hasText: 'The NAS was restarted' }).waitFor();
});

for (const [size, scheme] of [[[412, 860], 'dark'], [[412, 860], 'light'], [[1280, 850], 'light'], [[1280, 850], 'dark']]) {
  const at = `${size[0]} ${scheme}`;
  await test(`a proxy that isn't named: ${at}`, { scene: 'on', size, scheme, url: '/?view=settings', before: w => { w.settings.unnamed_proxies = { addresses: ['172.16.3.1'], line: 'BURROW_TRUSTED_PROXIES: 192.168.1.5,172.16.3.1' }; } }, async ({ p, text }) => {
    await text('Name your proxy').waitFor();
    assert.equal(await p.locator('pre.code').first().textContent(), 'BURROW_TRUSTED_PROXIES: 192.168.1.5,172.16.3.1');
    assert.ok(await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'wider than the screen');
    if (process.env.SHOTS) await p.screenshot({ path: `${process.env.SHOTS}/proxy ${at}.png` });
  });
}

// ---------- looks: nothing cut off, everything readable ----------
const LOOK = [['first page', '/'], ['folder on a PC', '/?dev=pc&path=Documents'], ['file on a PC', '/?dev=pc&path=Documents&sel=' + enc('Documents/Budget.xlsx')], ['PC that is off', '/?dev=den'], ['search', '/?view=search&q=norway'], ['devices', '/?view=devices'], ['device', '/?view=devices&dev=pc'], ['add', '/?view=devices&tab=add'], ['sign-in', '/?next=%2Fdevice']];
for (const size of [[412, 900], [1280, 850]]) for (const scheme of ['light', 'dark']) {
  await test(`looks: ${size[0]} ${scheme}`, { scene: 'on', size, scheme, before: w => { asks(w); w.two_factor = false; w.connect.home = ''; } }, async ({ p, w, go, btn }) => {
    const bad = [];
    const check = async at => bad.push(...(await p.evaluate(() => {
      const out = [], cv = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
      const rgb = c => { cv.clearRect(0, 0, 1, 1); cv.fillStyle = c; cv.fillRect(0, 0, 1, 1); return [...cv.getImageData(0, 0, 1, 1).data]; };
      const lum = c => c.slice(0, 3).map(v => (v /= 255) <= .03928 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4).reduce((a, v, i) => a + v * [.2126, .7152, .0722][i], 0);
      const bg = e => { for (; e; e = e.parentElement) { const c = rgb(getComputedStyle(e).backgroundColor); if (c[3] > 250) return c; } return [255, 255, 255]; };
      if (document.documentElement.scrollWidth > innerWidth) out.push('scrolls sideways');
      for (const e of document.querySelectorAll('#app *, dialog *, #tray *')) {
        if (![...e.childNodes].some(n => n.nodeType === 3 && n.textContent.trim()) || !e.checkVisibility({ visibilityProperty: true }) || e.closest('.sr, option')) continue;
        const r = e.getBoundingClientRect();
        if (!e.closest('.side, .files, .crumbs') && (r.right > innerWidth + 1 || r.left < -1)) out.push('cut off: ' + e.textContent.slice(0, 40));
        const [a, b] = [lum(rgb(getComputedStyle(e).color)), lum(bg(e))].sort((x, y) => y - x), q = (a + .05) / (b + .05);
        if (q < 4.5) out.push(`contrast ${q.toFixed(2)}: "${e.textContent.trim().slice(0, 40)}" ${e.className}`);
      }
      return out;
    })).map(x => at + ': ' + x));
    for (const [name, url] of LOOK) {
      w.signed = name !== 'sign-in';
      await go(url); await p.waitForTimeout(350); await check(name);
    }
    w.signed = true; w.stale = true;
    await go('/'); await btn('Review').click(); await p.locator('.digits:enabled').fill('482913'); await btn('Approve').click(); await p.locator('[name=again]').waitFor(); await check('approve');
    w.stale = false; w.copyStep = 0.02;
    await go('/?path=DOCUMENTS&sel=' + enc('DOCUMENTS/Notes.txt')); await btn('Copy to…').click(); await p.waitForTimeout(200); await check('copy, devices');
    await p.locator('.pick button', { hasText: 'Office PC' }).click(); await p.locator('.pick button', { hasText: 'Documents' }).click(); await btn('Copy here').click(); await p.locator('#tray .copy').waitFor(); await check('copying');
    assert.deepEqual([...new Set(bad)], []);
  });
}

// ---------- Google and Apple ----------
await test('google: signing in, with where to go on', { scene: 'on', url: '/?next=' + enc('/signin?device=ab'), before: w => { w.signed = false; w.with.note = 'This Google account isn\u2019t linked to a username here.'; } }, async ({ p, w, btn }) => {
  await p.getByRole('alert').filter({ hasText: 'isn\u2019t linked' }).waitFor();
  await btn('Continue with Google').click();
  await p.waitForURL(/\/device\?for=login/);
  assert.deepEqual(w.with.started, [{ for: 'login', next: '/signin?device=ab', provider: 'google' }]);
});
await test('google: the code after it', { scene: 'on', before: w => { w.signed = false; w.with.code_for = 'jared'; } }, async ({ p, btn, text }) => {
  await text('Signing in as jared').waitFor();
  await p.locator('[name=code]').fill('111111'); await btn('Sign in').click();
  await p.getByRole('alert').filter({ hasText: 'wrong' }).waitFor();
  await p.locator('[name=code]').fill('123456'); await btn('Sign in').click();
  await text('DOCUMENTS').waitFor();
});
await test('google: an invitation, good and over', { scene: 'on', url: '/#invite=good', before: w => { w.signed = false; } }, async ({ p, w, btn, text, go }) => {
  await text('You\u2019re invited as anna').waitFor();
  await btn('Continue with Google').click(); await p.waitForURL(/for=invite/);
  assert.equal(w.with.started[0].invite, 'good');
  await go('/#invite=old'); await p.getByText('used already').waitFor();
  await btn('Go to sign-in').click(); await p.locator('[name=password]').waitFor();
});
await test('google: linking, unlinking and the code, in Settings', { scene: 'on', url: '/?view=settings' }, async ({ p, w, btn, text }) => {
  await text('jared@example.com').waitFor();
  await p.locator('[name=trust]').fill('123456'); await btn('Skip the code with Google').click();
  await btn('Ask for the code again').click(); await btn('Skip the code with Google').waitFor();
  await btn('Unlink').click(); await btn('Link Google').click(); await p.waitForURL(/for=link/);
  assert.equal(w.with.linked.length, 0);
});
await test('google: again in place of a password', { scene: 'on', url: '/?view=settings', before: w => { w.stale = true; w.with.need = 'google'; w.connect.no_password = true; } }, async ({ p, w, btn }) => {
  await btn('Unlink').waitFor();
  assert.equal(await p.locator('[name=cur]').count(), 0);
  await btn('Unlink').click(); await p.locator('dialog').getByRole('button', { name: 'Continue with Google' }).click(); await p.waitForURL(/for=confirm/);
  assert.deepEqual(w.with.started, [{ for: 'confirm', next: '/?view=settings', provider: 'google' }]);
});
await test('google: the server\u2019s own settings, and a new user by invitation', { scene: 'on', url: '/?view=settings' }, async ({ p, btn, go }) => {
  const f = p.locator('form', { has: p.getByText('Sign-in with Google: on') });
  await f.getByText('/signin/google/callback').waitFor();
  assert.equal(await f.locator('[name=secret]').inputValue(), '');
  await f.locator('[name=client_id]').fill('5678'); await f.locator('[name=secret]').fill('s'); await f.getByRole('button', { name: 'Save' }).click();
  await p.waitForFunction(() => [...document.querySelectorAll('[name=client_id]')].some(i => i.defaultValue === '5678'));
  await go('/?view=users&tab=newuser'); await p.locator('[name=username]').fill('dora'); await p.locator('[name=how]').selectOption('invite');
  assert.equal(await p.locator('[name=pw]').isVisible(), false);
  await btn('Create user').click(); await p.getByText('#invite=good').waitFor();
});

// ---------- connecting an AI (a page of its own, aiconsent.html) ----------
const ASK = '/?connect=' + 'a'.repeat(24);
const claude = { name: 'Claude', host: 'claude.ai', checked: true, local: false, back_to: 'claude.ai' };
const shareAsk = { server: 'share', client: claude, before: [{ agent: 'claude-7k3m9q', name: 'Claude on kdesktop', state: 'off', last_used: 1 }, { agent: 'claude-p2p2p2', name: 'Older', state: 'on', last_used: 0 }] };
const filesAsk = { server: 'files', client: { name: 'Codex', host: 'localhost', checked: false, local: true, back_to: 'localhost:1455' } };
for (const size of [[412, 860], [1280, 850]]) for (const scheme of ['light', 'dark']) {
  const at = `connect an AI, ${size[0]}, ${scheme}: `;
  const fits = async p => assert.ok(await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'too wide');
  await test(at + 'share', { scene: 'on', url: ASK, size, scheme, before: w => { w.ask = shareAsk; w.stale = true; } }, async ({ p, w, btn }) => {
    await p.getByRole('heading', { name: 'Connect Claude to Netspline drop-off?' }).waitFor();
    assert.equal(await p.getByLabel('Name', { exact: true }).inputValue(), 'Claude on kdesktop');
    await p.getByText('You turned this AI off. Connect turns it on again.').waitFor();
    await fits(p);
    await btn('Connect').click();
    await p.getByLabel('Password for jared').fill('wrong'); await btn('Connect').click(); await p.getByText('That password is wrong').waitFor();
    await p.getByLabel('Password for jared').fill('correct horse battery'); await btn('Connect').click(); await p.getByText('back at the program').waitFor();
    assert.deepEqual(w.answered, { allow: true, name: 'Claude on kdesktop', continue: 'claude-7k3m9q' });
  });
  await test(at + 'files', { scene: 'on', url: ASK, size, scheme, before: w => { w.ask = filesAsk; } }, async ({ p, w, btn }) => {
    await p.getByText('Go on only if you just started it.').waitFor();
    await btn('Connect').click(); await p.getByText('Tick a folder, or turn Files off.').waitFor(); assert.equal(w.answered, undefined);
    await p.getByRole('button', { name: 'DOCUMENTS' }).click(); await p.getByLabel('Read Taxes').waitFor(); await fits(p);
    await p.getByLabel('Change DOCUMENTS').check(); assert.ok(await p.getByLabel('Read Taxes').isDisabled()); await p.getByText('Codex can read and change 1 folder on').waitFor(); await btn('Connect').click(); await p.getByText('back at the program').waitFor();
    const { tools, folders, change, dropoff } = w.answered.scope;
    assert.deepEqual([folders, change, dropoff], [['DOCUMENTS'], null, true]); assert.equal(tools.read_text_file, 'on'); assert.equal(tools.move_item, 'ask'); assert.equal(tools.create_share_link, 'off');
  });
}
// a name nobody checked: who gets the answer stands there, and nothing of an earlier one is given by itself
const stranger = { name: 'Cursor', host: 'cursor.example', checked: false, local: false, back_to: 'cursor.example' };
for (const [size, scheme] of [[[412, 860], 'dark'], [[1280, 850], 'light']]) {
  await test(`connect an AI, ${size[0]}, ${scheme}: a name nobody checked`, { scene: 'on', url: ASK, size, scheme, before: w => { w.ask = { server: 'files', client: stranger, before: [{ id: 7, name: 'My Cursor', last_used: 1, scope: { folders: ['DOCUMENTS'], tools: { read_text_file: 'on', move_item: 'on' } } }] }; } }, async ({ p, w, btn }) => {
    await p.getByText('Nobody checked that name. The answer goes to cursor.example.').waitFor();
    assert.ok(await p.getByLabel('A new AI').isChecked());
    await p.getByLabel('Read DOCUMENTS').waitFor(); assert.equal(await p.getByLabel('Read DOCUMENTS').isChecked(), false);
    await btn('Connect').click(); await p.getByText('Tick a folder, or turn Files off.').waitFor(); assert.equal(w.answered, undefined);
    if (process.env.SHOTS) await p.screenshot({ path: `${process.env.SHOTS}/new-${size[0]}.png`, fullPage: true });
    await p.getByLabel('Go on as My Cursor').check(); await p.getByText('This signs out what is connected under this name now.').waitFor();
    await p.getByRole('button', { name: /DOCUMENTS$/ }).first().click(); assert.ok(await p.getByLabel('Read DOCUMENTS').isChecked() && await p.getByLabel('Change DOCUMENTS').isChecked()); assert.equal(await p.getByRole('switch', { name: 'Drop-off' }).isChecked(), false, 'it had no drop-off');
    assert.ok(await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'too wide');
    if (process.env.SHOTS) await p.screenshot({ path: `${process.env.SHOTS}/continue-${size[0]}.png`, fullPage: true });
    await btn('Connect').click(); await p.getByText('back at the program').waitFor(); assert.equal(w.answered.connection, 7); assert.equal(w.answered.scope.tools.move_item, 'on');
  });
}
await test('connect an AI: no, over, and signed out', { scene: 'on', url: ASK, before: w => { w.ask = shareAsk; } }, async ({ p, w, btn, go }) => {
  await btn('Cancel').click(); await p.getByText('back at the program').waitFor(); assert.equal(w.answered.allow, false);
  w.ask = null; await go(ASK); await p.getByText('This request is over.').waitFor();
  w.ask = shareAsk; w.signed = false; await go(ASK);
  await p.getByLabel('Username').fill('jared'); await p.getByLabel('Password').fill('correct horse battery'); await btn('Sign in').click();
  await p.getByRole('heading', { name: 'Connect Claude to Netspline drop-off?' }).waitFor();
  await go('/?next=' + enc('/?connect=x&evil')); await p.getByText('DOCUMENTS').first().waitFor(); // only exactly that
});

// ---------- what goes wrong, and what can't be undone ----------
const NOTE = '/?path=DOCUMENTS&sel=' + enc('DOCUMENTS/Notes.txt');
await test('faults: a link with a date has that date, or none is made', { url: NOTE }, async ({ p, w, btn }) => {
  let sent;
  await p.route('**/api/shares', r => { if (r.request().method() === 'POST') sent = r.request().postDataJSON(); return r.continue(); });
  await btn('New link').click();
  await p.locator('[name=exp]').selectOption('date');
  await btn('Create link').click();
  await p.waitForTimeout(300);
  assert.equal(w.shares.length, 5, 'no date was picked, so this would be a link that never ends');
  await p.locator('[name=expdate]').fill('2031-05-01T10:00');
  await btn('Create link').click();
  await until(() => sent, 'made');
  assert.equal(sent.expires_at, Date.parse('2031-05-01T10:00') / 1000);
});
await test('faults: a change of a link with no date says so', { url: '/?view=shares&share=k3Jx9QpLm2' }, async ({ p, btn, sent }) => {
  await p.locator('.panel [name=exp]').selectOption('date');
  await btn('Save changes').click();
  await p.waitForTimeout(300);
  assert.equal(sent(/^PATCH/).length, 0);
});
await test('faults: never is what Settings says', { url: NOTE, before: w => { w.settings.default_expiry_hours = 0; } }, async ({ p, btn }) => {
  await btn('New link').click();
  assert.equal(await p.locator('[name=exp]').inputValue(), '-1');
});
await test('faults: a double click makes one link', { url: NOTE }, async ({ p, btn, sent }) => {
  await p.route('**/api/shares', async r => { await new Promise(ok => setTimeout(ok, 300)); return r.continue(); });
  await btn('New link').click();
  await p.locator('.panel form').evaluate(f => { f.requestSubmit(); f.requestSubmit(); });
  await btn('Add to shared folder').waitFor();
  await p.waitForTimeout(700);
  assert.equal(sent(/^POST \/api\/shares$/).length, 1);
});
await test('faults: a key and the second step go after a second click', { url: '/?view=settings', before: w => { w.users[1].two_factor = true; } }, async ({ p, w, go, btn }) => {
  const n = w.tokens.length, row = p.locator('tr', { hasText: w.tokens[0].name });
  await row.getByRole('button', { name: 'Delete' }).click();
  await p.waitForTimeout(300);
  assert.equal(w.tokens.length, n);
  await row.getByRole('button', { name: /^Delete/ }).click();
  await until(() => w.tokens.length === n - 1, 'deleted');
  await go('/?view=users&user=2');
  let sent = 0;
  await p.route('**/api/users/2', r => { sent++; return r.continue(); });
  await btn('Turn off two-factor').click();
  await p.waitForTimeout(300);
  assert.equal(sent, 0);
  await p.getByRole('button', { name: /two-factor/ }).click();
  await until(() => sent === 1, 'turned off');
});
await test('faults: a delete button forgets that it was pressed', { url: NOTE }, async ({ p, w, btn }) => {
  await p.clock.install();
  await btn('Delete').click(); await btn('Move to trash').waitFor();
  await p.clock.fastForward(60000);
  await btn('Delete').click();
  await p.waitForTimeout(200);
  assert.ok(w.trees[''].files.has('DOCUMENTS/Notes.txt'), 'the first click in a minute deleted it');
  await btn('Move to trash').click();
  await until(() => !w.trees[''].files.has('DOCUMENTS/Notes.txt'), 'deleted');
});
await test('faults: a server that doesn’t answer', { url: '/' }, async ({ p, go, btn }) => {
  await p.route('**/api/state', r => r.fulfill({ status: 502, contentType: 'text/html', body: '<h1>Bad gateway</h1>' }));
  await p.reload();
  await p.getByText('Burrow doesn’t answer').waitFor();
  await p.unroute('**/api/state');
  await btn('Try again').click();
  await p.locator('.shell').waitFor();
});
await test('faults: signing in without a connection', { url: '/', before: w => { w.signed = false; } }, async ({ p, w, btn }) => {
  await p.route('**/api/login', r => r.abort());
  await p.locator('[name=user]').fill('jared'); await p.locator('[name=password]').fill(w.password);
  await btn('Sign in').click();
  await p.getByRole('alert').filter({ hasText: 'doesn’t answer' }).waitFor();
});
await test('faults: Scan now says that it scans', { url: '/?view=overview' }, async ({ btn }) => {
  await btn('Rescan now').click();
  await btn('Rescan started').waitFor();
});
await test('faults: Escape in a form keeps what was typed', { url: '/?view=users&tab=newuser' }, async ({ p }) => {
  await p.locator('.panel [name=username]').fill('grandma');
  await p.keyboard.press('Escape');
  assert.equal(await p.locator('.panel [name=username]').inputValue(), 'grandma');
  await p.keyboard.press('Escape');
  await until(() => p.locator('#panel').isHidden(), 'closed');
});
await test('faults: Enter in the search waits for the answer', { url: '/?path=DOCUMENTS' }, async ({ p, row }) => {
  await row('House').waitFor();
  await p.locator('#q').focus();
  await p.keyboard.type('gridfinity'); await p.keyboard.press('Enter');
  await row('gridfinity bin.stl').waitFor();
  assert.doesNotMatch(p.url(), /path=DOCUMENTS%2F/);
  await p.keyboard.press('Enter');
  await p.locator('.panel h2', { hasText: 'gridfinity bin.stl' }).waitFor();
});
await test('faults: choosing a row reads only that file', { url: '/?path=DOCUMENTS' }, async ({ p, w, row }) => {
  await row('Notes.txt').waitFor(); await p.waitForTimeout(200);
  w.log.length = 0;
  await row('Notes.txt').click();
  await p.locator('.panel h2', { hasText: 'Notes.txt' }).waitFor();
  assert.deepEqual(w.log.filter(l => /\/api\/(ls|favorites)/.test(l)), []);
  assert.match(p.url(), /sel=DOCUMENTS%2FNotes.txt/);
  await p.keyboard.press('ArrowUp');
  await p.locator('.panel h2', { hasText: 'Notes.txt' }).waitFor({ state: 'detached' });
});
await test('faults: text that can’t be read isn’t shown as the file’s', { url: '/' }, async ({ p, go }) => {
  await p.route('**/api/raw?*', r => r.fulfill({ status: 404, contentType: 'application/json', body: '{"error":"not found"}' }));
  await go(NOTE);
  await p.locator('.pv pre', { hasText: 'can’t be shown' }).waitFor();
  await p.unroute('**/api/raw?*'); await p.route('**/api/raw?*', r => r.abort());
  await p.reload();
  await p.locator('.pv pre', { hasText: 'can’t be shown' }).waitFor();
});
await test('faults: signing in again doesn’t ask twice as often', { url: '/?view=settings' }, async ({ p, w, btn, sent }) => {
  await p.clock.install();
  for (let i = 0; i < 2; i++) {
    await btn('Sign out').click(); await btn('Sign in').waitFor();
    await p.locator('[name=user]').fill('jared'); await p.locator('[name=password]').fill(w.password); await btn('Sign in').click();
    await btn('New token').waitFor();
  }
  await p.waitForTimeout(200);
  w.log.length = 0;
  await p.clock.runFor(16000);
  await until(() => sent(/\/api\/status/).length, 'asked');
  assert.equal(sent(/\/api\/status/).length, 1);
});
await test('faults: links, users and changes open from the keyboard', { url: '/?view=shares' }, async ({ p, go }) => {
  await p.locator('.files .name').getByRole('link', { name: 'Norway photos' }).focus(); await p.keyboard.press('Enter');
  await p.locator('.panel h2', { hasText: 'Norway photos' }).waitFor();
  await go('/?view=users'); await p.getByRole('link', { name: 'anna' }).focus(); await p.keyboard.press('Enter');
  await p.locator('.panel h2', { hasText: 'anna' }).waitFor();
  await go('/?view=activity'); await p.getByRole('link', { name: 'cabin.jpg' }).focus(); await p.keyboard.press('Enter');
  await p.locator('.panel h2', { hasText: 'cabin.jpg' }).waitFor();
  await go('/?view=activity&tab=links'); await p.locator('.files').getByRole('link').first().focus(); await p.keyboard.press('Enter');
  await until(() => /view=shares&share=/.test(p.url()), 'the link');
});
await test('faults: a file is moved without dragging', { url: NOTE, size: [412, 900] }, async ({ p, w, btn }) => {
  await btn('Move').click();
  await p.getByLabel('Move to').fill('PROJECTS'); await p.keyboard.press('Enter');
  await until(() => w.trees[''].files.has('PROJECTS/Notes.txt'), 'moved');
  assert.ok(!w.trees[''].files.has('DOCUMENTS/Notes.txt'));
});
await test('faults: what a form says is read out', { url: '/?view=users&tab=newuser' }, async ({ p }) => {
  await p.locator('.panel .err[role=alert]').first().waitFor({ state: 'attached' });
  assert.equal(await p.locator('.err:not([role=alert]):empty, .saved:not([role=status])').count(), 0);
});
for (const scheme of ['light', 'dark']) await test(`faults: links can be read, ${scheme}`, { url: '/?view=shares&share=k3Jx9QpLm2', scheme }, async ({ p, go }) => {
  const contrast = sel => p.locator(sel).first().evaluate(el => {
    const cv = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
    const lum = c => { cv.fillStyle = c; cv.fillRect(0, 0, 1, 1); return [...cv.getImageData(0, 0, 1, 1).data].slice(0, 3).map(v => (v /= 255) <= .03928 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4).reduce((n, v, i) => n + v * [.2126, .7152, .0722][i], 0); };
    let b = el; while (getComputedStyle(b).backgroundColor === 'rgba(0, 0, 0, 0)' && b.parentElement) b = b.parentElement;
    const [x, y] = [lum(getComputedStyle(el).color), lum(getComputedStyle(b).backgroundColor)].sort((m, n) => n - m);
    return (x + .05) / (y + .05);
  });
  await p.locator('.panel .link a').first().waitFor();
  const a = await contrast('.panel .link a');
  await go('/?path=DOCUMENTS'); await p.locator('.crumbs b').waitFor();
  const b = await contrast('.crumbs b');
  assert.ok(a >= 4.5 && b >= 4.5, `${a.toFixed(2)}, ${b.toFixed(2)}`);
});

if ('icon'.includes(pick) || !pick) {
  ran++;
  const web = new URL('..', import.meta.url);
  if (fs.readFileSync(new URL('netspline.svg', web), 'utf8') !== fs.readFileSync(new URL('app/icon.svg', web), 'utf8')) { failed++; console.log('FAIL netspline.svg isn’t app/icon.svg any more'); } else console.log('ok   icon');
}
await browser.close();
console.log(failed ? `${failed} of ${ran} failed` : `all ${ran} passed`);
process.exit(failed ? 1 : 0);
