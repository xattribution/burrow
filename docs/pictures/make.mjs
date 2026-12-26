// Takes the pictures of the app in README.md, with the invented household from the app's tests.
//
//   node docs/pictures/make.mjs      MOCK_MEDIA=<folder with the photos, and qr.png for the link's code>
//                                    PHONE=<folder with what OneContainerTest drew with SHOT_PHOTOS, for phone-*.webp>
//
// The app's _shots.mjs says where the photos come from. Needs Playwright.
import { createRequire } from 'node:module';
import { execSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url)), root = path.join(here, '../..');
const mock = execSync("git ls-files '*web/app/test/_mock.mjs'", { cwd: root }).toString().trim();
const { serve, world } = await import(pathToFileURL(path.join(root, mock)));
const pw = createRequire((process.env.NODE_PATH || execSync('npm root -g').toString().trim()) + '/')('playwright');

// The same household on a quiet day: nothing waits for an answer, and everyone is at home.
function quiet() {
  const w = world('nas');
  w.ds = w.ds.filter(d => d.id !== 'd-phone');
  const names = { 'd-nas': 'Attic NAS', 'd-desk': 'Studio PC', 'd-lap': 'Laptop' };
  for (const d of w.ds) { d.name = names[d.id]; if (d.link !== 'this') Object.assign(d, { online: true, link: 'home' }); }
  Object.assign(w, { joins: [], copies: [], moving: 0, lent: [] });
  Object.assign(w.host, { tailscale: false, cloudflare: false, way: 'home' });
  return w;
}
const button = (p, name) => p.getByRole('button', { name, exact: true });
const album = '#/files/d-nas/Photos/Canada%202026';
const PICTURES = {
  files: ['#/files', [1180, 740]],
  link: [album, [1180, 862], async p => {
    await button(p, 'Actions for Best of').click();
    await p.getByRole('menuitem', { name: 'Share link' }).click();
    await button(p, 'Make link').click();
    await button(p, 'Copy link').waitFor();
  }, { x: 256, y: 56, width: 924, height: 806 }], // without the list at the side, so it can be read on a phone
};

const browser = await pw.chromium.launch(), page = await browser.newPage();
// round corners and a thin line around it, so a picture has an edge on GitHub's white and black
const webp = (png, line) => page.evaluate(async ([s, line]) => {
  const i = new Image(); i.src = 'data:image/png;base64,' + s; await i.decode();
  const c = document.createElement('canvas'); c.width = i.width; c.height = i.height; 
  const g = c.getContext('2d'), edge = () => { g.beginPath(); g.roundRect(1, 1, c.width - 2, c.height - 2, 28); };
  if (line) { edge(); g.save(); g.clip(); }
  g.drawImage(i, 0, 0);
  if (line) { g.restore(); edge(); g.strokeStyle = line; g.lineWidth = 2; g.stroke(); }
  return c.toDataURL('image/webp', .84).split(',')[1];
}, [png.toString('base64'), line]);
const LINE = { light: '#d1d9e0', dark: '#3d444d' };
const save = async (name, png, line) => {
  const out = Buffer.from(await webp(png, line), 'base64');
  fs.writeFileSync(path.join(here, name + '.webp'), out);
  console.log(`${name}.webp ${Math.round(out.length / 1024)} KB`);
};
for (const [name, [hash, [width, height], act, clip]] of Object.entries(PICTURES)) for (const colorScheme of ['light', 'dark']) {
  const s = await serve(quiet()), cx = await browser.newContext({ viewport: { width, height }, deviceScaleFactor: 2, colorScheme }), p = await cx.newPage();
  await p.goto(s.url + hash);
  await p.waitForTimeout(800);
  await act?.(p);
  await p.mouse.move(width / 2, 4);
  await p.waitForTimeout(700);
  await save(`${name}-${colorScheme}`, await p.screenshot({ clip }), LINE[colorScheme]);
  await cx.close(); s.close();
}
// three screens of the phone side by side
if (process.env.PHONE) for (const [scheme, end] of [['light', ''], ['dark', '-dark']]) {
  const p = await browser.newPage({ viewport: { width: 1332, height: 964 }, deviceScaleFactor: 1.5 });
  const img = n => `<img src="data:image/png;base64,${fs.readFileSync(path.join(process.env.PHONE, `net-${n}-cover${end}.png`)).toString('base64')}" style="width:412px;box-sizing:border-box;border-radius:32px;border:2px solid ${LINE[scheme]}">`;
  await p.setContent(`<body style="margin:0;display:flex;justify-content:space-between">${['folder-grid', 'file', 'search'].map(img).join('')}`);
  await p.waitForTimeout(300);
  await save(`phone-${scheme}`, await p.screenshot({ omitBackground: true }));
}
await browser.close();
