// Pictures of the app with the scene "nas", at double density, for looking at the design.
//
//   node _shots.mjs <folder> [name part]      MOCK_MEDIA=<folder with the photos>
//
// The photos aren't in the repository: the scene names them by number, and
// https://picsum.photos/id/<number>/1200/800 has them, to be saved as <number>.jpg.
import { createRequire } from 'node:module';
import { execSync } from 'node:child_process';
import fs from 'node:fs';
import { serve, world } from './_mock.mjs';

const pw = createRequire((process.env.NODE_PATH || execSync('npm root -g').toString().trim()) + '/')('playwright');
const [, , out = '.', part = ''] = process.argv;
fs.mkdirSync(out, { recursive: true });
const name = (p, n) => p.getByRole('button', { name: n, exact: true });
const canada = '#/files/d-nas/Photos/Canada%202026';
const item = async (p, file, what) => { await name(p, 'Actions for ' + file).click(); await p.getByRole('menuitem', { name: what }).click(); };
const SHOTS = {
  '01-sign-in': ['#/files', null, w => { w.out = true; }],
  '02-home': ['#/files'],
  '03-folder-list-preview': [canada + '?see=Evening%20by%20the%20bay.jpg'],
  '04-folder-grid-preview': [canada, async (p, wide) => { await p.getByRole('radio', { name: 'Grid' }).check({ force: true }); if (wide) await p.getByRole('link', { name: 'Red boat.jpg' }).click(); }],
  '05-selection': [canada, async p => { const wide = !await name(p, 'Select').count(); if (!wide) await name(p, 'Select').click(); for (const n of [3, 5, 6]) await p.locator('.file').nth(n).locator(wide ? '.tick' : '.fname').click(); }],
  '06-search': ['#/search?q=canada', async (p, wide) => { if (wide) await p.getByRole('link', { name: 'Canada poster.png' }).click(); }],
  '07-make-link': [canada, async p => { await item(p, 'Best of', 'Share link'); await p.getByRole('switch', { name: 'Password' }).check(); await p.getByLabel('Password for this link').fill('red boat'); }],
  '08-link-made': [canada, async p => { await item(p, 'Best of', 'Share link'); await name(p, 'Make link').click(); await name(p, 'Copy link').waitFor(); }],
  '09-receive-files': ['#/files/d-nas/Family', async p => { await item(p, 'Christmas', 'Receive files here'); await p.getByLabel('Name', { exact: true }).fill('Photos from Greta'); await p.getByRole('radio', { name: 'By day' }).check({ force: true }); }],
  '10-choose-folder': ['#/files/d-nas/Family', async p => { await item(p, 'Christmas', 'Receive files here'); await p.locator('.folder-field').click(); await name(p, 'Up one folder').click(); }],
  '11-links': ['#/links'],
  '12-link-details': ['#/links/d-nas/Mom9xK2vT4Lq'],
  '13-transfers': ['#/transfers'],
  '14-devices': ['#/devices'],
  '15-device-asks-to-join': ['#/devices', async p => { await name(p, 'Review').first().click(); await p.locator('.digits:enabled').waitFor(); }],
  '16-device-details': ['#/devices/d-phone'],
  '36-device-way': ['#/devices/d-desk'],
  '37-settings-addresses': ['#/settings/address'],
  '38-tailscale-off': ['#/settings/tailscale'],
  '38-tailscale-signin': ['#/settings/tailscale', null, w => { w.settings.tailscale = { state: 'signin', joined: false, page: 'https://login.tailscale.com/a/1' }; }],
  '38-tailscale-approve': ['#/settings/tailscale', null, w => { w.settings.tailscale = { state: 'approve', joined: false, page: 'https://login.tailscale.com/admin/machines' }; }],
  '38-tailscale-refused': ['#/settings/tailscale', null, w => { w.settings.tailscale = { state: 'refused', joined: false, note: 'Tailscale refused this server: invalid key: API key kZbN8mQ2vR11CNTRL not valid' }; }],
  '38-tailscale-slow': ['#/settings/tailscale', null, w => { w.settings.tailscale = { state: 'starting', joined: true, note: "Tailscale doesn't answer. This server keeps trying." }; }],
  '38-tailscale-cert': ['#/settings/tailscale', null, w => { w.settings.tailscale = { state: 'cert', joined: true }; }],
  '38-tailscale-turned-off': ['#/settings/tailscale', null, w => { w.settings.tailscale = { state: 'off', joined: true }; }],
  '38-tailscale-left': ['#/settings/tailscale', null, w => { w.settings.tailscale = { state: 'off', joined: false, page: 'https://login.tailscale.com/admin/machines', note: "Tailscale didn't answer, so netspline.tail1234.ts.net is still on its list. Delete it there." }; }],
  '38-tailscale-here-off': ['#/settings/tailscale', p => name(p, 'Turn off').click(), w => { w.settings.tailscale = { state: 'on', joined: true, here: true, address: 'https://a-rather-long-name-for-a-server.tail1234.ts.net', until: 1813795200 }; }],
  '38-tailscale-https': ['#/settings/tailscale', null, w => { w.settings.tailscale = { state: 'https', joined: true, page: 'https://login.tailscale.com/admin/dns' }; }],
  '38-tailscale-on': ['#/settings/tailscale', null, w => { w.settings.tailscale = { state: 'on', joined: true, address: 'https://netspline.tail1234.ts.net', until: 1813795200, machine: 'https://login.tailscale.com/admin/machines/100.101.102.103', opens: 'After that it opens at netspline.example.com and 192.168.1.10:47823.' }; }],
  '38-tailscale-ended': ['#/settings/tailscale', null, w => { w.settings.tailscale = { state: 'lost', joined: true, ended: 1813795200, opens: 'It still opens at netspline.example.com.' }; }],
  '38-tailscale-ends-soon': ['#/files', null, w => { w.host.tailscale_ends = { until: 1813795200, level: 7, machine: 'https://login.tailscale.com/admin/machines/100.101.102.103', ways: ['netspline.example.com', '192.168.1.10:47823'] }; }],
  '38-tailscale-lost': ['#/settings/tailscale', null, w => { w.settings.tailscale = { state: 'lost', joined: true }; }],
  '38-tailscale-link': ['#/links/d-nas/k3vQm8ZtR2pA', null, w => { for (const s of w.ds[0].shares) s.tailnet = true; }],
  '17-activity': ['#/activity'],
  '18-settings': ['#/settings'],
  '19-settings-folders': ['#/settings/folders'],
  '20-settings-storage': ['#/settings/storage'],
  '21-settings-signing-in': ['#/settings/sign-in'],
  '40-signing-in-all': ['#/settings/sign-in', null, w => { w.linked.push({ ...w.linked[0], key: 'a', id: 'apple', name: 'Apple', email: 'mara@icloud.example' }); w.rules.required = w.rules.counts = true; }],
  '50-ask-ok': ['#/settings/tailscale', p => name(p, 'Connect').click(), w => { w.old = true; }],
  '51-ask-google': ['#/settings/people/2', p => p.getByLabel('What Films is open for').selectOption('write'), w => { w.old = true; w.asking.way = 'provider'; }],
  '52-ask-pin': ['#/settings/people/2', async p => { await p.getByLabel('What Films is open for').selectOption('write'); await p.getByLabel('PIN').fill('1111'); await name(p, 'Continue').click(); }, w => { w.old = true; w.asking.way = 'pin'; w.pin = '2580'; }],
  '53-ask-password': ['#/settings/people/2', p => p.getByLabel('What Films is open for').selectOption('write'), w => { w.old = true; }],
  '54-set-pin': ['#/settings/sign-in', p => p.getByLabel('Confirm with', { exact: true }).selectOption('pin')],
  '55-confirm-with-pin': ['#/settings/sign-in', p => p.getByLabel('Confirm with', { exact: true }).scrollIntoViewIfNeeded(), w => { w.asking.way = 'pin'; }],
  '56-confirm-ok-only': ['#/settings/sign-in', p => p.getByLabel('Confirm with', { exact: true }).scrollIntoViewIfNeeded(), w => { w.asking.way = 'ok'; }],
  '41-email': ['#/settings/email'],
  '42-recovery-email': ['#/settings/sign-in', p => name(p, 'Change the recovery email').click()],
  '43-forgot': ['#/files', p => name(p, 'Forgot password?').click(), w => { w.out = true; }],
  '44-new-password': ['#reset=abc', null, w => { w.out = true; }],
  '45-enroll': ['#/files', null, w => { w.out = true; w.halted = { setup_for: 'mara' }; }],
  '48-enroll-password': ['#/files', null, w => { w.out = true; w.halted = { setup_for: 'mara', setup_password: true }; }],
  '49-only-google': ['#/settings/sign-in', null, w => { w.nopass = true; }],
  '46-link-for-people': [canada, async p => { await item(p, 'Best of', 'Share link'); await p.getByRole('radio', { name: 'Only these people' }).check({ force: true }); await p.getByLabel('Email address').fill('mom@example.com, a.very.long.name.of.someone@a-company-with-a-long-name.example.com'); await p.getByLabel('Email address').press('Enter'); }],
  '47-link-for-people-made': [canada, async p => { await item(p, 'Best of', 'Share link'); await p.getByRole('radio', { name: 'Only these people' }).check({ force: true }); await p.getByLabel('Email address').fill('mom@example.com, a.very.long.name.of.someone@a-company-with-a-long-name.example.com'); await p.getByLabel('Email address').press('Enter'); await name(p, 'Make link').click(); await name(p, 'Copy link').waitFor(); }],
  '22-people': ['#/settings/people'],
  '23-person-folders': ['#/settings/people/3'],
  '24-deleted-undo': ['#/files/d-nas/House', p => item(p, 'Boiler manual.pdf', 'Delete')],
  '35-arrived': ['#/transfers', async p => { await p.locator('.over', { hasText: 'From Mom' }).hover(); await p.getByRole('button', { name: /^Actions for Old cars/ }).click(); await p.getByRole('menuitem', { name: 'Move 2 items' }).waitFor(); }],
  '26-ais': ['#/ai'],
  '27-ai-agent': ['#/ai/agent/desk-2p8x4v'],
  '28-ai-share': ['#/ai/share/sh-4mz8tq2w'],
  '29-ai-files': ['#/ai/files/31', async p => { await name(p, 'Change').click(); await p.getByText('Choose each tool').click(); }],
  '29-ai-hub': ['#/ai/key/7', p => p.getByRole('heading', { name: 'AIs that use this key' }).scrollIntoViewIfNeeded()],
  '30-ai-limits': ['#/ai/limits'],
  '31-ai-history': ['#/ai/history'],
  '32-ai-make-key': ['#/ai', p => name(p, 'Make a key').click()],
  '33-ai-group': ['#/ai', p => p.getByRole('button', { name: /^reviewers/ }).click()],
  '34-ai-off': ['#/ai', null, w => { Object.assign(w.ai, { agents: [], connections: [], groups: [], others: [] }); w.ai.servers.files.on = w.ai.servers.share.on = w.ai.settings.files_on = w.ai.settings.share_on = false; w.lent = []; }],
  '25-new-menu': ['#/files', p => p.locator('.btn', { hasText: /^New$/ }).filter({ visible: true }).first().click()],
};
const SIZES = [['desktop', 1440, 900], ['fold', 880, 980], ['phone', 412, 915]];
const b = await pw.chromium.launch();
const todo = Object.entries(SHOTS).flatMap(([n, s]) => SIZES.flatMap(z => ['light', 'dark'].map(t => [n, s, z, t]))).filter(([n, , [z], t]) => `${n}-${z}-${t}`.includes(part));
let failed = 0;
await Promise.all([0, 1, 2].map(async () => {
  for (let x; (x = todo.shift());) {
    const [n, [hash, act, before], [z, width, height], colorScheme] = x, w = world('nas');
    before?.(w);
    const s = await serve(w), touch = z !== 'desktop';
    const cx = await b.newContext({ viewport: { width, height }, deviceScaleFactor: 2, colorScheme, hasTouch: touch, isMobile: touch });
    const p = await cx.newPage();
    p.setDefaultTimeout(6000);
    try {
      await p.goto(s.url + hash); await p.waitForTimeout(700);
      await act?.(p, z !== 'phone');
      await p.mouse.move(width / 2, 4); await p.waitForTimeout(600);
      await p.evaluate(() => document.fonts.ready);
      await p.screenshot({ path: `${out}/${n}-${z}-${colorScheme}.png` });
    } catch (e) { failed++; console.log(`${n}-${z}-${colorScheme}: ${String(e).split('\n')[0]}`); }
    await cx.close(); s.close();
  }
}));
await b.close();
console.log(failed ? `${failed} failed` : 'all taken');
process.exit(failed ? 1 : 0);
