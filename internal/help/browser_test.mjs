// The help pages in Chromium: the search by keyboard, no scripts at all, the app's
// appearance, and no page wider than a phone. Needs Playwright and Go.
//
//   node internal/help/browser_test.mjs
import assert from 'node:assert/strict';
import path from 'node:path';
import { execFileSync, spawn } from 'node:child_process';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';

const ROOT = path.join(path.dirname(fileURLToPath(import.meta.url)), '../..'), AT = '127.0.0.1:47951', U = `http://${AT}/help`;
const pw = (() => { try { return createRequire(import.meta.url)('playwright'); } catch { return createRequire((process.env.NODE_PATH || execFileSync('npm', ['root', '-g']).toString().trim()) + '/')('playwright'); } })();
const srv = spawn('go', ['run', './internal/help/preview', AT], { cwd: ROOT, detached: true, stdio: 'ignore' });
process.on('exit', () => { try { process.kill(-srv.pid); } catch { /* it's gone */ } });
for (let i = 0; ; i++) { try { if ((await fetch(U)).ok) break; } catch { if (i > 300) throw new Error('the preview didn\u2019t start'); } await new Promise(r => setTimeout(r, 200)); }
const b = await pw.chromium.launch();
let failed = 0;
async function test(name, opt, fn) {
  const cx = await b.newContext({ viewport: { width: 1280, height: 800 }, ...opt }), p = await cx.newPage(), errors = [];
  p.setDefaultTimeout(4000);
  p.on('pageerror', e => errors.push(String(e)));
  p.on('console', c => c.type() === 'error' && errors.push(c.text()));
  p.on('request', r => { if (!r.url().startsWith(`http://${AT}/help`)) errors.push('outside: ' + r.url()); });
  try { await fn(p, cx); assert.deepEqual(errors, []); console.log('ok   ' + name); } catch (e) { failed++; console.log(`FAIL ${name}\n     ${e.stack.split('\n').slice(0, 6).join('\n     ')}`); }
  await cx.close();
}

await test('search by keyboard', {}, async p => {
  await p.goto(U + '/drive');
  await p.keyboard.press('/');
  await p.keyboard.type('stop sharing');
  await p.locator('#results [role=option]').first().waitFor();
  const on = () => p.locator('#results [aria-selected=true] b').innerText();
  assert.equal(await on(), 'Stop sharing a folder');
  assert.equal(await p.locator('#q').getAttribute('aria-activedescendant'), 'r0');
  await p.keyboard.press('ArrowDown');
  assert.equal(await on(), 'Share a folder with your devices');
  await p.keyboard.press('ArrowUp');
  await p.keyboard.press('Escape');
  assert.ok(await p.locator('#results').isHidden());
  assert.equal(await p.locator('#q').inputValue(), 'stop sharing', 'the first Escape keeps the words');
  await p.keyboard.type(' ');
  await p.locator('#results [role=option]').first().waitFor();
  await p.keyboard.press('Enter');
  await p.waitForURL(U + '/share-folder#stop-sharing-a-folder');
  assert.ok(await p.locator('#stop-sharing-a-folder').evaluate(e => { const y = e.getBoundingClientRect().top; return y > 50 && y < 200; }), 'the heading isn\u2019t under the bar');
});
await test('nothing found, and a question in the address', {}, async p => {
  await p.goto(U + '?q=xylophone');
  await p.locator('#results', { hasText: 'Nothing found for' }).waitFor();
  await p.locator('#q').fill('qr');
  await p.locator('#results b', { hasText: 'Make a link with a QR code' }).first().waitFor();
});
await test('without scripts', { javaScriptEnabled: false }, async p => {
  await p.goto(U);
  assert.ok(await p.locator('.find').isHidden());
  await p.getByRole('link', { name: 'Make a link with a QR code' }).click();
  await p.getByRole('heading', { name: 'Make the link' }).waitFor();
  assert.equal(await p.locator('.shot img:visible').count(), 3, 'one of the four versions of each picture shows');
});
await test('the appearance chosen in the app', { colorScheme: 'light' }, async p => {
  await p.addInitScript(() => localStorage.setItem('burrow.theme', 'dark'));
  await p.goto(U + '/make-link');
  assert.equal(await p.locator('.shot img:visible').first().getAttribute('class'), 'dark');
  assert.equal(await p.evaluate(() => getComputedStyle(document.body).color), 'rgb(230, 232, 236)');
});
await test('every page fits a small phone, with its pictures', { viewport: { width: 360, height: 740 }, isMobile: true, hasTouch: true }, async p => {
  await p.goto(U);
  const pages = await p.locator('.shelves a').evaluateAll(l => l.map(a => a.href));
  assert.ok(pages.length >= 6);
  for (const u of pages) {
    await p.goto(u);
    assert.equal(await p.evaluate(() => document.documentElement.scrollWidth), 360, u);
    for (const i of await p.locator('.shot img:visible').all()) { await i.scrollIntoViewIfNeeded(); assert.ok(await i.evaluate(async i => { await i.decode(); return i.naturalWidth > 0 && i.currentSrc.includes('narrow') || !!i.closest('.one'); }), u); }
  }
});
await b.close();
console.log(failed ? `${failed} failed` : 'all passed');
process.exit(failed ? 1 : 0);
