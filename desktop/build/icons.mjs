// Draws every icon file from icon.svg. Run with node where Playwright is installed:
//   node desktop/build/icons.mjs
import { createRequire } from 'module';
import fs from 'fs';
import path from 'path';
import { fileURLToPath } from 'url';
const { chromium } = createRequire(import.meta.url)('playwright');
const dir = path.dirname(fileURLToPath(import.meta.url));
const svg = fs.readFileSync(path.join(dir, 'icon.svg'), 'utf8');
const mark = svg.replace(/<rect[^>]*\/>/, '').replace('viewBox="0 0 32 32"', 'viewBox="4 9.5 24 18.5"');
const b = await chromium.launch();
async function png(s, w, h = w, pad = 0) {
  const p = await b.newPage({ viewport: { width: w, height: h } });
  await p.setContent(`<style>*{margin:0}svg{position:absolute;inset:${pad}px;width:${w - 2 * pad}px;height:${h - 2 * pad}px}</style>${s}`);
  const out = await p.screenshot({ omitBackground: true });
  await p.close();
  return out;
}
const save = (f, d) => fs.writeFileSync(path.join(dir, f), d);
save('appicon.png', await png(svg, 1024, 1024, 100)); // macOS leaves a margin around the shape
save('tray.png', await png(svg, 64));
save('tray-mac.png', await png(mark.replaceAll('#fff', '#000'), 44, 44, 4));
// .ico: PNG images behind a small directory
const sizes = [16, 24, 32, 48, 64, 256];
const imgs = await Promise.all(sizes.map(s => png(svg, s)));
const head = Buffer.alloc(6 + 16 * sizes.length);
head.writeUInt16LE(1, 2); head.writeUInt16LE(sizes.length, 4);
let at = head.length;
imgs.forEach((d, i) => {
  const o = 6 + 16 * i;
  head[o] = head[o + 1] = sizes[i] % 256; head.writeUInt16LE(1, o + 4); head.writeUInt16LE(32, o + 6);
  head.writeUInt32LE(d.length, o + 8); head.writeUInt32LE(at, o + 12); at += d.length;
});
save('burrow.ico', Buffer.concat([head, ...imgs]));
// .icns: the same idea, sizes named by type
const icns = [['ic07', 128], ['ic08', 256], ['ic09', 512], ['ic10', 1024], ['ic11', 32], ['ic12', 64], ['ic13', 256], ['ic14', 512]];
const parts = [];
for (const [t, s] of icns) {
  const d = await png(svg, s, s, Math.round(s * 100 / 1024));
  const h = Buffer.alloc(8); h.write(t, 0, 'ascii'); h.writeUInt32BE(d.length + 8, 4); parts.push(h, d);
}
const body = Buffer.concat(parts), h = Buffer.alloc(8); h.write('icns', 0, 'ascii'); h.writeUInt32BE(body.length + 8, 4);
save('burrow.icns', Buffer.concat([h, body]));
await b.close();
