// The app against the real program: a server as it runs in the container and a computer
// that joins it, each with folders of its own, and a browser at both. Nothing is stood in
// for except Google itself.
//
//   node web/app/test/_real.mjs [name part]
//
// Needs Go, openssl and Playwright with Chromium. BURROW_BIN=<program> skips building,
// SHOTS=<folder> keeps a picture of every place.
import assert from 'node:assert/strict';
import crypto from 'node:crypto';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { createRequire } from 'node:module';
import { execFileSync, execSync, spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { png } from './_mock.mjs';

const need = createRequire(import.meta.url);
let pw;
try { pw = need('playwright'); } catch { pw = createRequire(process.env.NODE_PATH ? process.env.NODE_PATH + '/' : execSync('npm root -g').toString().trim() + '/')('playwright'); }
const root = fileURLToPath(new URL('../../..', import.meta.url)), tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'real-'));
const at = (...p) => path.join(tmp, ...p), pick = process.argv[2] || '', SHOTS = process.env.SHOTS || '';
const PASS = 'correct horse battery';
const wait = ms => new Promise(ok => setTimeout(ok, ms));
const until = async (fn, what, n = 200) => { let last; for (let i = 0; i < n; i++) { try { if (await fn()) return; last = null; } catch (x) { last = x; } await wait(100); } assert.fail(`never happened: ${what}${last ? ' ' + last.message : ''}`); };
const free = () => new Promise(ok => { const s = net.createServer().listen(0, '127.0.0.1', () => { const { port } = s.address(); s.close(() => ok(port)); }); });
const write = (p, data) => { fs.mkdirSync(path.dirname(p), { recursive: true }); fs.writeFileSync(p, data); };
const sum = b => crypto.createHash('sha256').update(b).digest('hex');
const noise = (n, seed) => { const b = Buffer.alloc(n); let x = seed * 2654435761 >>> 0; for (let i = 0; i < n; i++) { x ^= x << 13; x >>>= 0; x ^= x >>> 17; x ^= x << 5; x >>>= 0; b[i] = x; } return b; };

const bin = process.env.BURROW_BIN || at('burrow');
if (!process.env.BURROW_BIN) execFileSync('go', ['build', '-o', bin, '.'], { cwd: root, stdio: 'inherit' });
execFileSync('openssl', ['req', '-x509', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:prime256v1', '-nodes', '-days', '2', '-subj', '/CN=localhost', '-addext', 'subjectAltName=DNS:localhost,IP:127.0.0.1', '-keyout', at('key.pem'), '-out', at('cert.pem')], { stdio: 'ignore' });

// ---- the server's folders ----
write(at('data/Photos/Lake/Red boat.png'), png(320, 240, 3)); write(at('data/Photos/Lake/Crossing.png'), png(320, 240, 8)); write(at('data/Photos/Lake/Route.txt'), 'Day 1  To the lake\nDay 2  Back\n');
write(at('data/Documents/Budget 2027.txt'), 'income 12, rent 9\n'); write(at('data/Family/Christmas/List.txt'), 'candles\n'); write(at('data/Backups/old.bin'), noise(4096, 9));
fs.mkdirSync(at('drop')); fs.mkdirSync(at('state')); fs.mkdirSync(at('stun'));

const [home, pub] = [await free(), await free()], CONNECT = `https://localhost:${pub}`, HOME = `https://127.0.0.1:${home}`;
const logs = {}, running = {};
function run(name, args, env) {
  const p = running[name] = spawn(bin, args, { env: { PATH: process.env.PATH, HOME: at('home'), SSL_CERT_FILE: at('cert.pem'), ...env } });
  logs[name] = '';
  p.stdout.on('data', d => { logs[name] += d; }); p.stderr.on('data', d => { logs[name] += d; });
  return p;
}
const server = () => run('server', [], { BURROW_ADDR: `127.0.0.1:${home}`, BURROW_PUBLIC_ADDR: `127.0.0.1:${pub}`, BURROW_DATA: at('data'), BURROW_DROP: at('drop'), BURROW_STATE: at('state'), BURROW_TLS_CERT: at('cert.pem'), BURROW_TLS_KEY: at('key.pem'), BURROW_SERVE_CONNECT: CONNECT, BURROW_NAME: 'Atlas', BURROW_CONNECT_STUN_ADDR: '127.0.0.1:0', BURROW_CONNECT_GOOGLE_CLIENT_ID: '1234.apps.example', BURROW_CONNECT_GOOGLE_CLIENT_SECRET: 'not-a-secret' });
const stopped = p => new Promise(ok => { p.once('exit', ok); p.kill('SIGTERM'); });
server();
await until(() => /listening|public port on/.test(logs.server) || /public port/.test(logs.server), 'the server starts');

const browser = await pw.chromium.launch();
const errors = [];
async function person(size = [1440, 900], more = {}) {
  const cx = await browser.newContext({ viewport: { width: size[0], height: size[1] }, ignoreHTTPSErrors: true, acceptDownloads: true, permissions: ['clipboard-read', 'clipboard-write'], ...more });
  const p = await cx.newPage();
  p.setDefaultTimeout(8000);
  p.on('pageerror', e => errors.push(String(e.stack || e)));
  p.on('console', c => { if (c.type() === 'error' && /Content Security|Refused/.test(c.text())) errors.push(c.text()); });
  p.on('response', r => { if (r.status() >= 500 && !/\/api\/peer\//.test(r.url())) errors.push(`${r.status()} ${r.url()}`); });
  p.btn = n => p.getByRole('button', { name: n, exact: true });
  p.act = async (row, what) => { const f = p.locator('.file', { hasText: row }).first(); await f.hover(); await f.getByRole('button', { name: /^Actions for/ }).click(); await p.getByRole('menuitem', { name: what, exact: true }).click(); };
  p.add = async what => { await p.btn('New').first().click(); await p.getByRole('menuitem', { name: what, exact: true }).click(); };
  p.api = (u, o) => p.evaluate(async ([u, o]) => { const r = await fetch(u, { headers: { 'X-Burrow': '1', 'Content-Type': 'application/json' }, ...o }); return r.json(); }, [u, o]);
  p.at = async h => { await p.goto(p.url().split('#')[0].split('?')[0] + h); };
  return p;
}
let failed = 0, ran = 0;
async function test(name, fn) {
  // each builds on the ones before, so a name part only says where to stop
  if (failed) { console.log('skip ' + name); return; }
  ran++;
  try { errors.length = 0; await fn(); assert.deepEqual(errors, []); console.log('ok   ' + name); } catch (e) { failed++; console.log(`FAIL ${name}\n     ${String(e.stack || e).split('\n').slice(0, 10).join('\n     ')}`); if (SHOTS) for (const [i, c] of browser.contexts().entries()) await c.pages()[0]?.screenshot({ path: path.join(SHOTS, `failed-${i}.png`) }).catch(() => {}); console.log(Object.entries(logs).map(([k, v]) => `--- ${k}\n${v.split('\n').slice(-12).join('\n')}`).join('\n')); }
  if (pick && name.includes(pick)) { await end(); process.exit(failed ? 1 : 0); }
}
async function end() { await browser.close(); for (const p of Object.values(running)) p.kill('SIGKILL'); fs.rmSync(tmp, { recursive: true, force: true }); }

const p = await person();
let link = '', pc, atlas = '', tower = '';

await test('set up with the key from the log', async () => {
  await p.setExtraHTTPHeaders({ 'X-Forwarded-For': '203.0.113.9' }); // through a proxy: only on the server itself no key is asked for
  await p.goto(CONNECT + '/');
  await p.getByLabel('Setup key').fill('wrong key'); await p.btn('Continue').click(); await p.getByText('That key is wrong').waitFor();
  await p.getByLabel('Setup key').fill(/Setup key: (\S+)/.exec(logs.server)[1]); await p.btn('Continue').click();
  await p.getByLabel('Username').fill('mara'); await p.getByLabel('Password').fill(PASS); await p.getByLabel('Backups').uncheck();
  await p.btn('Finish').click();
  await p.getByRole('heading', { name: 'Files', level: 1 }).waitFor();
  await p.locator('main').getByRole('link', { name: 'Photos' }).waitFor();
  assert.equal(await p.locator('main').getByText('Backups').count(), 0, 'left out');
  await until(async () => (await p.api('/api/app/state')).host.folders.find(f => f.name === 'Photos')?.files === 3, 'the folders are counted', 700);
  atlas = (await p.api('/api/app/state')).devices.find(d => d.this).id;
});
await test('sign out and in: a wrong password, a right one, and the way to Google', async () => {
  await p.at('/#/settings/sign-in'); await p.btn('Sign out').click();
  await p.getByLabel('Username').fill('mara'); await p.getByLabel('Password').fill('wrong'); await p.btn('Sign in').click();
  await p.getByText('Wrong username or password').waitFor();
  const [to] = await Promise.all([p.waitForRequest(r => r.url().startsWith('https://accounts.google.com/')), p.route('https://accounts.google.com/**', r => r.fulfill({ status: 200, contentType: 'text/html', body: 'Google' })).then(() => p.btn('Continue with Google').click())]);
  const q = new URL(to.url()).searchParams;
  assert.deepEqual([q.get('client_id'), q.get('redirect_uri')], ['1234.apps.example', CONNECT + '/signin/google/callback']);
  await p.goto(CONNECT + '/'); await p.getByLabel('Username').fill('mara'); await p.getByLabel('Password').fill(PASS); await p.btn('Sign in').click();
  await p.getByRole('heading', { name: 'Files', level: 1 }).waitFor();
});
await test('the home address shows the same app, and old bookmarks lead to the same places', async () => {
  const q = await person();
  await q.goto(HOME + '/?path=Photos%2FLake'); await q.getByLabel('Username').fill('mara'); await q.getByLabel('Password').fill(PASS);
  assert.equal(await q.btn('Continue with Google').count(), 0, 'Google only knows the other address');
  await q.btn('Sign in').click(); await q.getByRole('heading', { name: 'Lake', level: 1 }).waitFor();
  await q.context().close();
});
await test('a folder: preview, picture, text, new folder, rename, move, delete and undo', async () => {
  await p.at(`/#/files/${atlas}/Photos/Lake`);
  await p.getByRole('link', { name: 'Red boat.png' }).click(); await p.locator('.preview .look.has img').waitFor();
  assert.ok(await p.locator('.preview img').evaluate(i => i.naturalWidth) === 320, 'the picture itself');
  await p.getByRole('link', { name: 'Route.txt' }).click(); await p.locator('.preview pre', { hasText: 'To the lake' }).waitFor();
  await p.add('New folder'); await p.getByLabel('Name', { exact: true }).fill('Best of'); await p.btn('Create').click(); await p.getByRole('link', { name: 'Best of' }).waitFor();
  await p.act('Route.txt', 'Rename'); await p.getByLabel('Name', { exact: true }).fill('Plan.txt'); await p.btn('Rename').click(); await until(() => fs.existsSync(at('data/Photos/Lake/Plan.txt')), 'renamed');
  await p.act('Crossing.png', 'Move'); await p.locator('.pick-list').getByText('Best of').click(); await p.btn('Move here').click(); await until(() => fs.existsSync(at('data/Photos/Lake/Best of/Crossing.png')), 'moved');
  await p.act('Plan.txt', 'Delete'); await until(() => !fs.existsSync(at('data/Photos/Lake/Plan.txt')), 'deleted');
  await p.btn('Undo').click(); await until(() => fs.existsSync(at('data/Photos/Lake/Plan.txt')), 'and back');
});
await test('dragging a file onto a folder moves it', async () => {
  await p.at(`/#/files/${atlas}/Photos/Lake`);
  await p.locator('.file', { hasText: 'Plan.txt' }).dragTo(p.locator('.file', { hasText: 'Best of' }));
  await until(() => fs.existsSync(at('data/Photos/Lake/Best of/Plan.txt')), 'moved');
  await p.btn('Undo').click(); await until(() => fs.existsSync(at('data/Photos/Lake/Plan.txt')), 'and back');
});
const big = noise(19 << 20, 4);
await test('uploading a file and a whole folder', async () => {
  write(at('from/Trip/day 1/a.bin'), noise(200000, 1)); write(at('from/Trip/day 2/b.bin'), noise(300, 2)); write(at('from/Trip/empty.txt'), '');
  await p.at(`/#/files/${atlas}/Family`);
  const [fc] = await Promise.all([p.waitForEvent('filechooser'), p.btn('Upload').click()]);
  write(at('from/Film.mov'), big); await fc.setFiles(at('from/Film.mov'));
  await until(() => fs.existsSync(at('data/Family/Film.mov')), 'the file arrives'); assert.equal(sum(fs.readFileSync(at('data/Family/Film.mov'))), sum(big));
  await p.evaluate(() => { delete window.showDirectoryPicker; });
  await p.btn('New').first().click(); const [fd] = await Promise.all([p.waitForEvent('filechooser'), p.getByRole('menuitem', { name: 'Upload folder' }).click()]);
  await fd.setFiles(at('from/Trip'));
  await until(() => fs.existsSync(at('data/Family/Trip/empty.txt')) && fs.existsSync(at('data/Family/Trip/day 2/b.bin')), 'the folder arrives');
  assert.equal(sum(fs.readFileSync(at('data/Family/Trip/day 1/a.bin'))), sum(noise(200000, 1)));
  await p.getByRole('link', { name: 'Trip', exact: true }).first().waitFor();
});
await test('a computer signs in, is approved by its six digits or right on the page, and its files are here', async () => {
  write(at('pc/Work/Plan for spring.txt'), 'sow, water, wait\n'); write(at('pc/Work/Clip.mov'), noise(9 << 20, 7));
  run('pc', ['app', '--shell'], { XDG_CONFIG_HOME: at('pcstate'), BURROW_ADDR: '127.0.0.1:0' });
  await until(() => /"url"/.test(logs.pc), 'the app starts');
  pc = await person([1100, 800]);
  await pc.goto(JSON.parse(logs.pc.split('\n').find(l => l.includes('"url"'))).url);
  await pc.btn('Use my own server').first().click(); await pc.getByPlaceholder('connect.example.com').fill(`localhost:${pub}`); await pc.btn('Use this server').click();
  const begin = async () => { const [r] = await Promise.all([pc.waitForResponse(x => x.url().endsWith('/api/app/signin') && x.request().method() === 'POST'), pc.btn('Sign in with a password').click()]); return new URL((await r.json()).url); };
  const old = await begin(); old.searchParams.delete('add'); // an app from before
  const consent = await p.context().newPage(); await consent.goto(old.href);
  await consent.getByRole('button', { name: /^(Allow|Yes|Continue|Sign in)/ }).first().click();
  await p.at('/#/files');
  await p.getByRole('button', { name: 'Review' }).click();
  await until(async () => /\d/.test(await pc.locator('.digits-out').innerText().catch(() => '')), 'the digits show');
  const digits = (await pc.locator('.digits-out').innerText()).replace(/\D/g, '');
  const f = p.getByLabel('The six digits shown on the new device');
  await f.fill('000000' === digits ? '111111' : '000000'); await p.btn('Approve').click(); await p.locator('.panel .err').waitFor();
  await until(async () => { await f.fill((await pc.locator('.digits-out').innerText()).replace(/\D/g, '')); await p.btn('Approve').click(); return p.getByRole('heading', { name: 'Approved' }).waitFor({ timeout: 2000 }).then(() => true); }, 'approved', 5);
  // the question takes no answer in its first moment, when a tap may have been meant for something else
  await until(async () => { await pc.getByRole('button', { name: /^Yes/ }).click({ timeout: 500 }).catch(() => {}); return (await pc.api('/api/app/state')).phase === 'ready'; }, 'it is on');
  await p.btn('Done').click();
  // signed out, it comes back with one button on the page and nothing to approve
  await pc.api('/api/app/signout', { method: 'POST' });
  await pc.reload(); await pc.btn('Sign in with a password').waitFor();
  await consent.goto((await begin()).href); await consent.getByRole('button', { name: 'Add this device' }).click();
  await until(async () => (await pc.api('/api/app/state')).phase === 'ready', 'it is on again');
  assert.equal((await p.api('/api/app/state')).joins?.length || 0, 0); await consent.close();
  await pc.api('/api/app/folders', { method: 'POST', body: JSON.stringify({ path: at('pc/Work') }) }); await pc.api('/api/app/device', { method: 'PATCH', body: JSON.stringify({ name: 'Tower' }) });
  await p.at('/#/devices'); await p.locator('main').getByRole('link', { name: /^Tower/ }).click();
  await p.locator('.side').getByText('Work').click(); await p.getByRole('link', { name: 'Plan for spring.txt' }).click(); await p.locator('.preview pre', { hasText: 'sow, water' }).waitFor();
  tower = (await p.api('/api/app/state')).devices.find(d => !d.this).id;
});
await test('search finds files on both', async () => {
  await p.keyboard.press('Escape'); await p.keyboard.press('/'); await p.keyboard.type('plan');
  await p.getByRole('link', { name: 'Plan for spring.txt' }).waitFor(); await p.getByRole('link', { name: 'Plan.txt' }).waitFor();
  await p.getByRole('heading', { name: 'Tower' }).waitFor(); await p.getByRole('heading', { name: 'Atlas' }).waitFor();
});
await test('a link: a password, what a visitor sees, who came, turned off and on', async () => {
  await p.at(`/#/files/${atlas}/Photos`); await p.act('Lake', 'Share link');
  await p.locator('.panel').getByRole('switch', { name: 'Password' }).check(); await p.getByLabel('Password for this link').fill('red boat');
  await p.btn('Make link').click(); await p.btn('Copy link').click();
  link = await p.evaluate(() => navigator.clipboard.readText()); assert.ok(link.startsWith(CONNECT + '/s/'), link);
  const v = await person([412, 900]); await v.goto(link); await v.locator('input[type=password], input[name=password]').first().fill('red boat'); await v.keyboard.press('Enter'); await v.getByText('Red boat.png').first().waitFor(); await v.context().close();
  await p.at('/#/links'); await p.locator('main').getByRole('link', { name: /^Lake/ }).click(); await p.locator('.side').getByText('Opened').first().waitFor();
  await p.locator('.side').getByRole('button', { name: 'Turn off' }).click(); await until(async () => [404, 410].includes((await p.context().request.get(link)).status()), 'it is off');
  await p.btn('Undo').click(); await until(async () => (await p.context().request.get(link)).status() === 401, 'and asks for its password again');
});
await test('receive files: the folder chosen, sorted by sender, changed while the link stays', async () => {
  await p.at(`/#/files/${atlas}/Family`); await p.btn('Receive files').click();
  await p.getByLabel('Name', { exact: true }).fill('Photos from Greta'); await p.locator('.folder-field').click();
  await p.locator('.panel').getByRole('button', { name: 'New folder' }).last().click(); await p.getByLabel('Name of the new folder').fill('Greta'); await p.btn('Create').click(); await p.btn('Save in Greta').click();
  await p.getByRole('radio', { name: 'By sender' }).check({ force: true }); await p.btn('Make link').click(); await p.btn('Copy link').click();
  const url = await p.evaluate(() => navigator.clipboard.readText()); assert.match(url, /\/send#/);
  const send = async (who, name, data) => {
    const g = await person([412, 900]); await g.goto(url);
    write(at('greta', name), data); await g.locator('input[type=file]').first().setInputFiles(at('greta', name)); await g.getByLabel(/Your name/).fill(who);
    await g.getByRole('button', { name: /^Send 1 file/ }).click(); await g.getByRole('heading', { name: 'Everything is sent' }).waitFor({ timeout: 20000 }); await g.context().close();
  };
  await send('Greta', 'one.bin', noise(3 << 20, 5));
  assert.equal(sum(fs.readFileSync(at('data/Family/Greta/Greta/one.bin'))), sum(noise(3 << 20, 5)));
  await p.locator('.panel .folder-field').click(); await p.getByLabel('Search folders').fill('christmas'); await p.locator('.pick-list').getByText('Christmas').click(); await p.btn('Save in Christmas').click();
  await p.btn('Move the others too').click(); await until(() => fs.existsSync(at('data/Family/Christmas/Greta/one.bin')), 'what had arrived came along');
  await send('Ola', 'two.bin', noise(2000, 6)); assert.ok(fs.existsSync(at('data/Family/Christmas/Ola/two.bin')), 'the next goes there, through the same link');
  await p.at('/#/transfers'); await p.locator('.over', { hasText: 'From Greta to Christmas on Atlas' }).waitFor(); await p.locator('.over', { hasText: 'From Ola' }).waitFor();
});
await test('receive files with a password, into a folder of the computer', async () => {
  await p.at(`/#/files/${tower}/Work`); await p.btn('Receive files').click(); await p.getByLabel('Name', { exact: true }).fill('Plans');
  await p.locator('.panel').getByRole('switch', { name: 'Password' }).check(); await p.getByLabel('Password for this link').fill('red boat'); await p.btn('Make link').click(); await p.btn('Copy link').waitFor();
  assert.ok((await p.api(`/api/peer/${tower}/api/shares`)).some(s => s.mode === 'drop' && s.path === 'Work'));
  await p.at(`/#/files/${atlas}/Documents`); await p.btn('Receive files').click(); await p.getByLabel('Name', { exact: true }).fill('Papers');
  await p.locator('.panel').getByRole('switch', { name: 'Password' }).check(); await p.getByLabel('Password for this link').fill('red boat'); await p.btn('Make link').click(); await p.btn('Copy link').click();
  const url = await p.evaluate(() => navigator.clipboard.readText()), g = await person([412, 900]); assert.match(url, /\/s\//);
  await g.goto(url); await g.locator('input[type=password], input[name=password]').first().fill('red boat'); await g.keyboard.press('Enter');
  write(at('greta/lease.txt'), 'two years'); await g.locator('input[type=file]').first().setInputFiles(at('greta/lease.txt'));
  await until(async () => { if (fs.existsSync(at('data/Documents/lease.txt'))) return true; await g.getByRole('button', { name: /^Send/ }).click({ timeout: 300 }).catch(() => {}); return false; }, 'it is in the folder itself'); await g.context().close();
});
await test('copying from the computer to the server: paused, the server restarted, and on', async () => {
  await p.at(`/#/files/${tower}/Work`); await p.act('Clip.mov', 'Copy to');
  await p.locator('.pick-list').getByRole('button', { name: /^Atlas/ }).click(); await p.locator('.pick-list').getByText('Documents').click(); await p.btn('Copy to Documents').click();
  await until(() => fs.existsSync(at('data/Documents/Clip.mov')), 'it is there'); assert.equal(sum(fs.readFileSync(at('data/Documents/Clip.mov'))), sum(noise(9 << 20, 7)));
  write(at('pc/Work/Long.mov'), noise(60 << 20, 8));
  const id = (await p.api('/api/app/copy', { method: 'POST', body: JSON.stringify({ from: { device: tower, path: 'Work/Long.mov' }, to: { device: '', path: 'Documents/Long.mov' } }) })).id;
  await p.api('/api/app/copy/' + id, { method: 'POST', body: '{"action":"pause"}' });
  await until(async () => ['paused', 'done'].includes((await p.api('/api/app/copy')).find(c => c.id === id)?.state), 'it is paused');
  if (!fs.existsSync(at('data/Documents/Long.mov'))) {
    await stopped(running.server); server(); await until(async () => (await p.api('/api/app/copy')).find(c => c.id === id)?.state === 'paused', 'and still is after a restart');
    await p.at('/#/transfers'); await p.reload(); await p.getByRole('button', { name: 'Go on with Long.mov' }).click();
  }
  await until(() => fs.existsSync(at('data/Documents/Long.mov')), 'it arrives', 400); assert.equal(sum(fs.readFileSync(at('data/Documents/Long.mov'))), sum(noise(60 << 20, 8)));
});
await test('activity shows what was added and who opened the link', async () => {
  await p.at('/#/activity');
  await p.getByText('Budget 2027.txt').or(p.getByText(/files added/)).first().waitFor(); await p.getByText(/Lake opened/).first().waitFor();
});
await test('people: one with two folders sees only those, and can be turned off', async () => {
  await p.at('/#/settings/people'); await p.btn('Add person').click();
  await p.getByLabel('Username').fill('lena'); await p.getByRole('radio', { name: 'A password' }).check({ force: true }); await p.locator('.panel').getByLabel('Password', { exact: true }).fill(PASS);
  await p.locator('.panel').getByRole('button', { name: 'Add folder' }).click(); await p.locator('.pick-list').getByText('Photos').click(); await p.btn('Add').click();
  await p.locator('.panel').getByRole('button', { name: 'Add person' }).last().click(); await p.getByRole('heading', { name: 'lena' }).waitFor(); await p.getByLabel('What Photos is open for').selectOption('write');
  const l = await person([412, 900], { hasTouch: true, isMobile: true });
  await l.goto(CONNECT); await l.getByLabel('Username').fill('lena'); await l.getByLabel('Password').fill(PASS); await l.btn('Sign in').click();
  await l.locator('main').getByRole('link', { name: 'Photos' }).waitFor(); assert.equal(await l.locator('main').getByText('Family').count(), 0);
  assert.equal((await l.api('/api/app/state')).host.folders.length, 1);
  await p.getByLabel('Can sign in').uncheck(); await until(async () => { await l.reload(); return l.getByRole('heading', { name: 'Sign in' }).isVisible(); }, 'she is out'); await l.context().close();
});
await test('settings: every page opens, what is set stays, and the index is read again', async () => {
  for (const id of ['sign-in', 'look', 'notices', 'people', 'networks', 'folders', 'nas', 'storage', 'links', 'address', 'direct', 'about']) { await p.at('/#/settings/' + id); await p.locator('.set-page .content > *').first().waitFor(); if (SHOTS) await p.screenshot({ path: path.join(SHOTS, `settings-${id}.png`) }); }
  await p.at('/#/settings/links'); await p.getByRole('radio', { name: '30 days' }).check({ force: true }); await until(async () => (await p.api('/api/settings')).default_expiry_hours === 720, 'kept');
  await p.at('/#/settings/folders'); await p.getByLabel('Backups').check(); await until(async () => (await p.api('/api/settings')).roots.find(r => r.name === 'Backups').enabled, 'shown now');
  await p.at('/#/settings/direct'); await Promise.all([p.waitForResponse(/\/api\/app\/stun/), p.btn('Check').click()]); await wait(300); await p.getByRole('radio', { name: 'Off', exact: true }).check({ force: true }); await until(async () => (await p.api('/api/settings')).stun === 'off', 'off');
  await p.at('/#/settings/storage'); await p.btn('Scan now').click(); await p.getByText('Scanning every folder').waitFor();
  assert.ok(!JSON.stringify(await p.api('/api/settings')).includes('not-a-secret'));
});
await test('a shared folder with something from two places', async () => {
  await p.at(`/#/files/${atlas}/Photos`); await p.act('Lake', 'Add to shared folder'); await p.locator('.panel').getByText('New shared folder').click();
  await p.getByLabel('Name', { exact: true }).fill('For Dad'); await p.btn('Make link').click(); await p.btn('Copy link').click();
  const url = await p.evaluate(() => navigator.clipboard.readText());
  await p.at(`/#/files/${atlas}/Documents`); await p.act('Budget 2027.txt', 'Add to shared folder'); await p.locator('.panel').getByText('For Dad').click(); await p.getByText('is in For Dad').waitFor();
  const v = await person(); await v.goto(url); await v.getByText('Lake').first().waitFor(); await v.getByText('Budget 2027.txt').first().waitFor(); await v.context().close();
});
await test('a key for an AI, and favorites', async () => {
  await p.at('/#/ai'); await p.btn('Add an AI').click(); await p.getByRole('button', { name: /^Another program/ }).click(); await p.locator('.panel').last().getByLabel('Name', { exact: true }).fill('Claude'); await p.locator('.panel').getByLabel('Read Photos', { exact: true }).check(); await p.btn('Make key').click(); await p.btn('Copy key').waitFor(); await p.btn('Done').click();
  await p.at(`/#/files/${atlas}/Photos`); await p.act('Lake', 'Add to favorites'); await p.locator('#places').getByRole('link', { name: 'Lake' }).waitFor();
});
await test('AIs: an AI signs in at either address, on the page or as before, asks for more time and gets it', async () => {
  await p.at('/#/ai');
  await p.btn('Add an AI').click(); await p.getByRole('button', { name: /^Claude, ChatGPT/ }).click(); await p.btn('Turn on').click(); await p.btn('Copy').click(); assert.equal(await p.evaluate(() => navigator.clipboard.readText()), CONNECT + '/mcp');
  await p.btn('Done').click(); await p.locator('.panel').getByRole('button', { name: 'Close' }).click(); await until(async () => { const { files, share } = (await p.api('/api/ai')).servers; return files.on && share.on; }, 'both are on');
  const out = await pw.request.newContext({ ignoreHTTPSErrors: true }), back = 'http://localhost:9911/callback', secret = crypto.randomBytes(40).toString('base64url');
  // an AI as Claude Code does it: it registers, the person allows it, and it gets its token
  const enter = async (server, at, name, more) => {
    const client = (await (await out.post(CONNECT + '/oauth/register', { data: { client_name: 'Claude Code', redirect_uris: [back], token_endpoint_auth_method: 'none' } })).json()).client_id;
    const q = new URLSearchParams({ client_id: client, redirect_uri: back, response_type: 'code', code_challenge: crypto.createHash('sha256').update(secret).digest('base64url'), code_challenge_method: 'S256', resource: CONNECT + at, state: 'x', scope: server });
    const id = (await p.context().request.get(CONNECT + '/oauth/authorize?' + q, { maxRedirects: 0 })).headers().location.split('connect=')[1];
    const to = (await p.api('/api/ai/asks/' + id, { method: 'POST', body: JSON.stringify({ allow: true, name, ...more }) })).redirect;
    const token = (await (await out.post(CONNECT + '/oauth/token', { form: { grant_type: 'authorization_code', code: new URL(to).searchParams.get('code'), client_id: client, redirect_uri: back, code_verifier: secret, resource: CONNECT + at } })).json()).access_token;
    return async (tool, args = {}) => { const r = await (await out.post(CONNECT + at, { headers: { Authorization: 'Bearer ' + token }, data: { jsonrpc: '2.0', id: 1, method: 'tools/call', params: { name: tool, arguments: args } } })).json(); assert.ok(!r.error && !r.result.isError, JSON.stringify(r)); return JSON.parse(r.result.content[0].text); };
  };
  const a = await enter('share', '/share/mcp', 'Builder'), b = await enter('share', '/share/mcp', 'Reviewer');
  await p.locator('main').getByRole('link', { name: /^Builder/ }).waitFor(); await p.locator('main').getByRole('link', { name: /^Reviewer/ }).waitFor();
  const { id } = await a('share', { title: 'Plans', to: [(await b('agents')).you.id], hours: 1, files: [{ name: 'plan.txt', text: 'one, two' }] });
  await p.locator('main').getByRole('link', { name: /^Plans/ }).click(); await p.locator('.side').getByText('plan.txt').waitFor();
  await b('ask_to_extend', { id, reason: 'Still reading', hours: 3 });
  await p.at('/#/files'); await p.locator('#notices').getByText('Reviewer wants 3 more hours for Plans.').waitFor();
  if (SHOTS) await p.screenshot({ path: path.join(SHOTS, 'ai-asks.png') });
  const ends = async () => (await p.api('/api/ai/shares')).find(s => s.id === id).ends, was = await ends();
  await p.btn('Allow 3 more hours').click(); await until(async () => await ends() === was + 3 * 3600, 'three hours more');
  // both at the one address, allowed on the page itself: a folder in a folder to change, and the drop-off
  const page = await p.context().newPage(), errors = []; page.on('console', m => m.type() === 'error' && errors.push(m.text())); page.on('pageerror', e => errors.push(String(e))); let went = '';
  await page.route('http://localhost:9911/**', r => { went = r.request().url(); r.fulfill({ body: 'back' }); });
  const reg = (await (await out.post(CONNECT + '/oauth/register', { data: { client_name: 'Claude Code', redirect_uris: [back], token_endpoint_auth_method: 'none' } })).json()).client_id;
  await page.goto(CONNECT + '/oauth/authorize?' + new URLSearchParams({ client_id: reg, redirect_uri: back, response_type: 'code', code_challenge: crypto.createHash('sha256').update(secret).digest('base64url'), code_challenge_method: 'S256', resource: CONNECT + '/mcp', state: 'x' }));
  await page.getByLabel('A new AI').check(); await page.getByLabel('Name', { exact: true }).fill('Librarian'); await page.getByRole('button', { name: 'Photos', exact: true }).click(); await page.getByLabel('Change Lake', { exact: true }).check(); await page.getByText('Librarian can read and change the folder Lake on').waitFor();
  if (SHOTS) await page.screenshot({ path: path.join(SHOTS, 'ai-consent.png') });
  await page.getByRole('button', { name: 'Connect', exact: true }).click(); await page.getByText('back', { exact: true }).waitFor(); assert.deepEqual(errors, []); await page.close();
  const { access_token } = await (await out.post(CONNECT + '/oauth/token', { form: { grant_type: 'authorization_code', code: new URL(went).searchParams.get('code'), client_id: reg, redirect_uri: back, code_verifier: secret, resource: CONNECT + '/mcp' } })).json();
  const call = async (name, args) => (await (await out.post(CONNECT + '/mcp', { headers: { Authorization: 'Bearer ' + access_token }, data: { jsonrpc: '2.0', id: 1, method: 'tools/call', params: { name, arguments: args } } })).json()).result;
  assert.ok(!(await call('write_text_file', { path: 'Photos/Lake/ai.txt', text: 'x' })).isError); assert.ok((await call('write_text_file', { path: 'Photos/ai.txt', text: 'x' })).isError); assert.ok(!(await call('dropoff_agents', {})).isError);
  await p.at('/#/ai'); await p.locator('main').getByRole('link', { name: /^Librarian/ }).click(); const f = p.locator('.side'); await f.getByRole('button', { name: /^Atlas/ }).click(); await f.getByRole('button', { name: /^Photos/ }).click(); await f.getByLabel('Read Lake', { exact: true }).uncheck(); await f.getByLabel('Read Documents', { exact: true }).check(); await p.btn('Save').click();
  await until(async () => { const { scope } = (await p.api('/api/ai')).connections.find(c => c.server === 'files'); return scope.folders.join() === 'Documents' && !scope.tools.create_folder && scope.tools.read_text_file === 'on' && scope.dropoff; }, 'changed');
  await p.at('/#/ai/limits'); await p.getByLabel('Longest time, in hours').fill('12'); await p.getByLabel('Longest time, in hours').press('Tab'); await until(async () => (await p.api('/api/ai')).max_hours === 12, 'shorter');
  await p.at('/#/ai/history'); await p.locator('.side').getByText('You gave Plans more time').waitFor(); if (SHOTS) await p.screenshot({ path: path.join(SHOTS, 'ais.png') });
  await p.at('/#/ai'); await p.locator('main').getByRole('link', { name: /^Builder/ }).click(); await p.locator('.side').getByRole('switch', { name: 'Drop-off' }).click(); await p.btn('Turn off and end it').click();
  await until(async () => (await p.api('/api/ai/shares')).find(s => s.id === id).state === 'ended', 'off, and Plans is over'); await out.dispose();
});
await test('what arrived is moved from Transfers', async () => {
  await p.at('/#/transfers'); await p.locator('.over', { hasText: 'From Ola' }).hover(); await p.locator('.over', { hasText: 'From Ola' }).getByRole('button', { name: /^Actions for/ }).click(); await p.getByRole('menuitem', { name: 'Move Ola' }).click();
  await p.btn('Up one folder').click(); await p.locator('.pick-list').getByText('Trip').click(); await p.btn('Move here').click(); await until(() => fs.existsSync(at('data/Family/Trip/Ola/two.bin')), 'moved');
});
// an authenticator app, and a mail server as one runs at home
const codeFor = secret => { let bits = ''; for (const c of secret) bits += 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'.indexOf(c).toString(2).padStart(5, '0'); const key = Buffer.from(bits.match(/.{8}/g).map(b => parseInt(b, 2))), at = Buffer.alloc(8); at.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000))); const m = crypto.createHmac('sha1', key).update(at).digest(), o = m[19] & 15; return String((m.readUInt32BE(o) & 0x7fffffff) % 1e6).padStart(6, '0'); };
const mails = [], smtp = net.createServer(c => {
  let buf = '', body = null; c.write('220 here\r\n'); c.on('error', () => {});
  c.on('data', d => { buf += d; for (let i; (i = buf.indexOf('\r\n')) >= 0;) { const l = buf.slice(0, i); buf = buf.slice(i + 2); if (body !== null) { if (l === '.') { mails.push(body.replace(/=\r\n/g, '').replace(/=([0-9A-F]{2})/g, (_, x) => String.fromCharCode(parseInt(x, 16)))); body = null; c.write('250 ok\r\n'); } else body += l + '\r\n'; } else if (/^EHLO/.test(l)) c.write('250-here\r\n250 AUTH PLAIN\r\n'); else if (l === 'DATA') { body = ''; c.write('354 go on\r\n'); } else if (l === 'QUIT') c.end('221 bye\r\n'); else c.write((/^AUTH/.test(l) ? '235' : '250') + ' ok\r\n'); } });
}).listen(0, '127.0.0.1');
await test('email is set up, a recovery address confirmed, and a forgotten password set again', async () => {
  await p.at('/#/settings/email'); await p.getByLabel('Mail server').fill('127.0.0.1'); await p.getByRole('radio', { name: 'None, at home only' }).check({ force: true }); await p.getByLabel('Port').fill('1'); await p.getByLabel('Mails come from').fill('nas@example.com');
  await p.btn('Save').click(); await p.getByText("The mail server didn't answer.").waitFor(); await p.getByLabel('Port').fill(String(smtp.address().port)); await p.btn('Save').click();
  await p.getByLabel('Test goes to').fill('mara@example.com'); await p.btn('Send a test').click(); await until(() => mails.length === 1, 'the test arrives');
  await p.at('/#/settings/sign-in'); await p.btn('Add a recovery email').click(); await p.locator('.panel').getByLabel('Email').fill('mara@example.com'); await p.btn('Send code').click(); await p.getByLabel('Code sent to mara@example.com').fill(/^(\d{6})\r$/m.exec(mails[1] || (await until(() => mails[1], 'the code'), mails[1]))[1]); await p.btn('Save').click(); await p.locator('.set-page').getByText('mara@example.com').waitFor();
  const q = await person([412, 900]); await q.goto(CONNECT); await q.btn('Forgot password?').click(); await q.getByLabel('Username').fill('mara'); await q.btn('Send link').click(); await q.getByRole('heading', { name: 'Check your email' }).waitFor(); await until(() => mails.length === 3, 'the link arrives');
  await q.goto(/https:\S+#reset=\S+/.exec(mails[2])[0]); await q.getByLabel('New password').fill(PASS); await q.btn('Set password').click(); await q.getByRole('heading', { name: 'Files', level: 1 }).waitFor(); await q.context().close();
  await p.reload(); await p.getByRole('heading', { name: 'Sign in' }).waitFor(); await p.getByLabel('Username').fill('mara'); await p.getByLabel('Password').fill(PASS); await p.btn('Sign in').click(); await p.getByRole('heading', { name: 'Signing in' }).waitFor();
});
await test('a link for certain people: Google asks who it is, a code by mail opens it, and taking someone off ends it', async () => {
  const code = async (n, to) => { await until(() => mails.length > n, 'the code arrives'); assert.ok(mails[n].includes(`To: <${to}>`)); return /^(\d{6})\r$/m.exec(mails[n])[1]; };
  await p.at(`/#/files/${atlas}/Photos/Lake`); await p.act('Best of', 'Share link');
  await p.getByRole('radio', { name: 'Only these people' }).check({ force: true }); const email = p.getByLabel('Email address');
  await email.fill('Ann@example.com'); await email.press('Enter'); await email.fill('cid@example.com');
  await p.getByRole('switch', { name: 'Email them the link' }).check({ force: true });
  let n = mails.length; await p.btn('Make link').click(); await p.btn('Copy link').waitFor(); await p.btn('Remove cid@example.com').waitFor();
  const listed = n => until(async () => (await p.api('/api/shares')).find(s => s.limited && s.state === 'active').people.length === n, `${n} on the list`);
  await until(() => mails.length === n + 2, 'both get it'); const url = /https:\S+\/s\/\S+/.exec(mails[n])[0];
  for (const [size, colorScheme] of [[[412, 900], 'light'], [[1280, 900], 'dark']]) {
    const v = await person(size, { colorScheme }), shot = k => SHOTS && v.screenshot({ path: path.join(SHOTS, `visitor-${k}-${size[0]}.png`) });
    await v.goto(url); await v.getByRole('heading', { name: 'This link is for certain people' }).waitFor(); await shot('door');
    assert.ok(!/Best of|Lake|mara|Ann@|cid@/i.test(await v.content()), 'nothing about it');
    await v.route('https://accounts.google.com/**', r => r.fulfill({ status: 200, contentType: 'text/html', body: 'Google' }));
    const [to] = await Promise.all([v.waitForRequest(r => r.url().startsWith('https://accounts.google.com/')), v.getByRole('link', { name: 'Continue with Google' }).click()]);
    const q = new URL(to.url()).searchParams; assert.deepEqual([q.get('prompt'), q.get('redirect_uri')], ['select_account', CONNECT + '/signin/google/callback']);
    await v.goto(CONNECT + '/signin/google/callback?error=access_denied&state=' + q.get('state')); await v.waitForURL(url); // changed their mind
    n = mails.length;
    await v.getByLabel('Email').fill('eve@example.com'); await v.btn('Email me a code').click(); await v.getByLabel('Code from the email').fill('123456'); await v.btn('Open').click(); await v.getByText('That code is wrong or too old.').waitFor(); await shot('code');
    await v.getByRole('link', { name: 'Back' }).click(); await v.getByLabel('Email').fill('cid@example.com'); await v.btn('Email me a code').click(); await v.getByLabel('Code from the email').fill(await code(n, 'cid@example.com')); await v.btn('Open').click();
    await v.getByRole('heading', { name: 'Best of' }).waitFor(); assert.equal(mails.length, n + 1, 'none for someone else');
    await v.getByRole('link', { name: 'Plan.txt' }).or(v.getByRole('link', { name: 'Crossing.png' })).first().click(); await v.getByRole('link', { name: 'Download' }).waitFor();
    await p.btn('Remove cid@example.com').click(); await listed(1);
    await v.getByRole('link', { name: 'Download' }).click(); await v.getByText("cid@example.com isn't one of them.").waitFor(); await shot('wrong');
    await email.fill('cid@example.com'); await email.press('Enter'); await listed(2);
    await v.goto(url); await v.getByRole('heading', { name: 'Best of' }).waitFor(); await v.context().close();
  }
  await p.at('/#/activity'); await p.getByText(/cid@example\.com, from/).first().waitFor(); await p.getByText(/^To .*ann@example\.com/).waitFor();
});
await test('an upload link for certain people goes on after they sign in again', async () => {
  await p.at(`/#/files/${atlas}/Family`); await p.locator('main').getByRole('button', { name: 'Receive files' }).first().click(); await p.getByLabel('Name', { exact: true }).fill('Lake films');
  await p.getByRole('radio', { name: 'Only these people' }).check({ force: true }); await p.getByLabel('Email address').fill('ann@example.com'); await p.btn('Make link').click(); await p.locator('.panel .copy').waitFor();
  const url = (await p.api('/api/shares')).find(s => s.label === 'Lake films').url, v = await person([412, 900]);
  const enter = async w => { const n = mails.length; await w.goto(url); await w.getByLabel('Email').fill('ann@example.com'); await w.btn('Email me a code').click(); await until(() => mails.length > n, 'a code'); await w.getByLabel('Code from the email').fill(/^(\d{6})\r$/m.exec(mails[n])[1]); await w.btn('Open').click(); await w.getByRole('heading', { name: 'Lake films' }).waitFor(); };
  await enter(v); await v.context().clearCookies(); // twelve hours later
  await v.locator('#files').setInputFiles({ name: 'film.bin', mimeType: 'application/octet-stream', buffer: big }); await v.btn('Send').click();
  await v.getByText('Sign in again, and sending goes on.').waitFor(); assert.ok(!await v.locator('#up-pw').isVisible()); if (SHOTS) await v.screenshot({ path: path.join(SHOTS, 'visitor-again-412.png') });
  const [w] = await Promise.all([v.context().waitForEvent('page'), v.getByRole('link', { name: 'Sign in again' }).click()]); w.btn = n => w.getByRole('button', { name: n, exact: true }); w.setDefaultTimeout(8000);
  await w.waitForLoadState(); await enter(w); await w.close();
  await v.getByText(/^Sent 1 file/).waitFor({ timeout: 30000 }); assert.equal(sum(fs.readFileSync(at('data/Family/film.bin'))), sum(big)); await v.context().close();
});
await test('an authenticator app for everyone: the next one to sign in sets it up at the door', async () => {
  await p.at('/#/settings/sign-in'); const all = p.getByRole('radiogroup', { name: 'Authenticator app for everyone' });
  await all.getByLabel('Required').check({ force: true }); await p.getByText('Set up your own authenticator app first.').waitFor();
  await p.btn('Set up an authenticator app').click(); await p.getByLabel('Code from the app').fill(codeFor(await p.locator('.panel .join-code').innerText())); await p.btn('Turn on').click(); await p.btn('I saved them').click();
  await all.getByLabel('Required').check({ force: true }); await until(async () => (await p.api('/api/signin')).rules.required, 'it is on');
  const { id } = (await p.api('/api/users')).find(u => u.username === 'lena'); await p.api('/api/users/' + id, { method: 'PATCH', body: '{"disabled":false}' });
  const l = await person([412, 900], { hasTouch: true, isMobile: true });
  await l.goto(CONNECT); await l.getByLabel('Username').fill('lena'); await l.getByLabel('Password').fill(PASS); await l.btn('Sign in').click(); await l.getByRole('heading', { name: 'Set up an authenticator app' }).waitFor();
  assert.equal(await l.evaluate(() => fetch('/api/ls?path=Photos').then(r => r.status)), 401, 'nothing opens before that'); if (SHOTS) await l.screenshot({ path: path.join(SHOTS, 'enroll.png') });
  await l.getByLabel('Code from the app').fill(codeFor(await l.locator('.join-code').innerText())); await l.btn('Turn on').click(); await l.btn('I saved them').click(); await l.locator('main').getByRole('link', { name: 'Photos' }).waitFor(); await l.context().close();
  await all.getByLabel('Optional').check({ force: true }); await until(async () => !(await p.api('/api/signin')).rules.required, 'and off'); await p.btn('Turn off the authenticator app').waitFor();
  await p.btn('Turn off the authenticator app').click();
  const f = p.getByLabel('Code from the app, or a recovery code'); await f.fill('000000'); await p.locator('.panel').getByRole('button', { name: 'Turn off' }).click(); await p.getByText('That code is wrong').waitFor(); await p.locator('.panel').getByRole('button', { name: 'Close' }).click();
  smtp.close();
});
await test('a session from a while ago is asked: an OK for everyday things, a PIN for the rest', async () => {
  const { DatabaseSync } = await import('node:sqlite'), old = () => { const db = new DatabaseSync(at('state/burrow.db')); db.exec('PRAGMA busy_timeout=5000; UPDATE sessions SET created=1'); db.close(); };
  const d = p.locator('dialog'), on = async k => (await p.api('/api/settings'))[k], sw = n => p.getByRole('switch', { name: n, exact: true });
  old(); await p.at('/#/settings/address'); await sw('AI keys').click(); await d.getByRole('heading', { name: 'Let AI keys in from outside?' }).waitFor(); if (SHOTS) await p.screenshot({ path: path.join(SHOTS, 'ask-ok.png') });
  await d.getByRole('button', { name: 'Cancel' }).click(); await until(async () => !await sw('AI keys').isChecked(), 'it goes back'); assert.equal(await on('public_mcp'), false);
  await sw('AI keys').click(); await d.getByRole('button', { name: 'OK' }).click(); await until(() => on('public_mcp'), 'on with an OK'); await sw('AI keys').click(); await until(async () => !await on('public_mcp'), 'off without a question');
  await p.at('/#/settings/sign-in'); await p.getByLabel('Confirm with', { exact: true }).selectOption('pin'); await p.getByLabel('4 to 8 digits').fill('2580'); await p.btn('Save').click();
  await d.getByLabel('Password').fill(PASS); await d.getByRole('button', { name: 'Continue' }).click(); await p.btn('Change PIN').waitFor();
  old(); await p.at('/#/settings/address'); await sw('This app under every address').click(); await d.getByLabel('PIN').fill('1111'); await d.getByRole('button', { name: 'Continue' }).click(); await d.getByText('That PIN is wrong').waitFor(); if (SHOTS) await p.screenshot({ path: path.join(SHOTS, 'ask-pin.png') });
  await d.getByLabel('PIN').fill('2580'); await d.getByRole('button', { name: 'Continue' }).click(); await until(() => on('public_ui'), 'on with the PIN'); await sw('This app under every address').click(); await until(async () => !await on('public_ui'), 'off again');
});
await test('a computer that is off says so, and can be removed', async () => {
  await stopped(running.pc); await p.at(`/#/files/${tower}`);
  await until(async () => (await p.api('/api/app/state')).devices.find(d => d.id === tower).online === false, 'it is off', 600);
  await p.reload(); await p.getByText(/Tower is off|Tower is offline|Off/).first().waitFor();
  await p.at('/#/devices/' + tower); await p.getByRole('button', { name: 'Remove from account' }).click(); await p.getByLabel('Type Tower to confirm').fill('tower'); await p.btn('Remove device').click();
  await until(async () => (await p.api('/api/app/state')).devices.length === 1, 'it is gone');
});
if (SHOTS && !failed) for (const [n, size, m] of [['desktop', [1440, 900], {}], ['fold', [880, 980], { hasTouch: true, isMobile: true }], ['phone', [412, 915], { hasTouch: true, isMobile: true }]]) for (const colorScheme of ['light', 'dark']) {
  const q = await person(size, { ...m, colorScheme }); await q.goto(CONNECT); await q.screenshot({ path: path.join(SHOTS, `door-${n}-${colorScheme}.png`) });
  await q.context().addCookies(await p.context().cookies()); /* her authenticator app is on by now */ await q.reload(); await q.getByRole('heading', { name: 'Files', level: 1 }).waitFor();
  for (const [k, h] of [['home', '#/files'], ['folder', `#/files/${atlas}/Photos/Lake?see=Red+boat.png`], ['links', '#/links'], ['transfers', '#/transfers'], ['devices', '#/devices'], ['activity', '#/activity'], ['settings', '#/settings'], ['sign-in', '#/settings/sign-in']]) { await q.at('/' + h); await q.waitForLoadState('networkidle').catch(() => {}); await wait(400); await q.screenshot({ path: path.join(SHOTS, `${k}-${n}-${colorScheme}.png`) }); }
  await q.context().close();
}
await end();
console.log(failed ? `${failed} failed after ${ran}` : `all ${ran} passed`);
process.exit(failed ? 1 : 0);
