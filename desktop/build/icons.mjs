// Draws every icon of the consumer edition, for all its apps and the site. Run with node where Playwright is installed:
//   node desktop/build/icons.mjs
import { createRequire } from 'module';
import fs from 'fs';
import path from 'path';
import { fileURLToPath } from 'url';
const { chromium } = createRequire(import.meta.url)('playwright');
const dir = path.dirname(fileURLToPath(import.meta.url));
const root = path.join(dir, '../..');

// The mark: an N drawn as a spline between two points, your devices, with a break where
// the two halves meet. On a 1024 grid; each half is one shape, so the break is a real gap
// and the mark works in a single color too.
const TILE = '#111114', ONE = '#ffffff', TWO = '#7fd6d1'; // Burrow's green
const f = v => +v.toFixed(1);
const draw = (w, gap, dot) => { // half the line's width; the break; the point
  const x = 278, top = 284, r = 106, end = 322; // stem, height, bend, where the point sits
  const cx = x + r, cy = top + r, L = Math.hypot(512 - cx, 512 - cy);
  const a = Math.atan2(512 - cy, 512 - cx) - Math.acos(r / L), n = [Math.cos(a), Math.sin(a)], u = [-n[1], n[0]]; // across and along the diagonal
  const at = (d, side) => [512 + u[0] * d + n[0] * side, 512 + u[1] * d + n[1] * side];
  const arc = d => [cx + n[0] * d, cy + n[1] * d];
  const p = ([a, b]) => `${f(a)} ${f(b)}`;
  const cut = Math.sqrt((w + gap) ** 2 - w ** 2), low = 1024 - end;
  const outline = q => `M${q([x - w, low])} L${q([x - w, cy])} A${r + w} ${r + w} 0 0 1 ${q(arc(r + w))} `;
  const point = q => `M${q([x - dot, low])} A${dot} ${dot} 0 1 1 ${q([x + dot, low])} A${dot} ${dot} 0 1 1 ${q([x - dot, low])} Z`;
  const back = q => `L${q(arc(r - w))} A${r - w} ${r - w} 0 0 0 ${q([x + w, cy])} L${q([x + w, low])} Z ${point(q)}`;
  const turned = ([a, b]) => p([1024 - a, 1024 - b]); // the second half is the first one, turned around
  return [
    outline(p) + `L${p(at(-cut, w))} A${w + gap} ${w + gap} 0 0 0 ${p(at(-cut, -w))} ` + back(p),
    outline(turned) + `L${turned(at(0, w))} A${w} ${w} 0 0 1 ${turned(at(0, -w))} ` + back(turned),
  ];
};
const half = draw(44, 34, 98);
const paths = (one, two) => `<path d="${half[0]}" fill="${one}"/><path d="${half[1]}" fill="${two}"/>`;
const icon = (scale = 1) => `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1024 1024"><rect width="1024" height="1024" rx="228" fill="${TILE}"/><g transform="translate(512 512) scale(${scale}) translate(-512 -512)">${paths(ONE, TWO)}</g></svg>`;
const mark = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="172 172 680 680">${paths('#000', '#000')}</svg>`; // the system colors it
// Beside every file in Explorer, as small as 12 pixels and on any background: one line without
// a break, in a color that reads on white and on black.
const tiny = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="166 166 692 692"><path d="${draw(56, 0, 112).join(' ')}" fill="#1f9d97"/></svg>`;
const big = icon(), small = icon(1.2); // small ones need more of the tile
const svg = s => s <= 48 ? small : big;

const text = (file, s) => fs.writeFileSync(path.join(root, file), s + '\n');
text('desktop/build/icon.svg', big);
for (const file of ['web/app/icon.svg', 'internal/broker/site/favicon.svg', 'internal/sendpage/icon.svg']) text(file, small); // browser tabs

// Android's vector files. The launcher shows the middle 72 of 108 units, the notification bar all 24.
const vector = (size, scale, one, two) => `<?xml version="1.0" encoding="utf-8"?>
<!-- Drawn by desktop/build/icons.mjs. -->
<vector xmlns:android="http://schemas.android.com/apk/res/android"
    android:width="${size}dp"
    android:height="${size}dp"
    android:viewportWidth="1024"
    android:viewportHeight="1024">
    <group
        android:pivotX="512"
        android:pivotY="512"
        android:scaleX="${scale}"
        android:scaleY="${scale}">
        <path
            android:fillColor="${one}"
            android:pathData="${half[0]}" />
        <path
            android:fillColor="${two}"
            android:pathData="${half[1]}" />
    </group>
</vector>`;
const res = 'android/app/src/netspline/res';
fs.mkdirSync(path.join(root, res, 'drawable'), { recursive: true });
fs.mkdirSync(path.join(root, res, 'values'), { recursive: true });
const hex = c => '#FF' + c.slice(1).toUpperCase();
text(`${res}/drawable/ic_launcher_foreground.xml`, vector(108, 0.72, hex(ONE), hex(TWO)));
text(`${res}/drawable/ic_launcher_monochrome.xml`, vector(108, 0.72, '#FFFFFFFF', '#FFFFFFFF'));
text(`${res}/drawable/ic_notification.xml`, vector(24, 1.45, '#FFFFFFFF', '#FFFFFFFF'));
text(`${res}/values/colors.xml`, `<?xml version="1.0" encoding="utf-8"?>
<!-- Drawn by desktop/build/icons.mjs. -->
<resources>
    <color name="icon_background">${TILE.toUpperCase()}</color>
</resources>`);

const b = await chromium.launch();
async function png(s, w, h = w, pad = 0) {
  const p = await b.newPage({ viewport: { width: w, height: h } });
  await p.setContent(`<style>*{margin:0}svg{position:absolute;inset:${pad}px;width:${w - 2 * pad}px;height:${h - 2 * pad}px}</style>${s}`);
  const out = await p.screenshot({ omitBackground: true });
  await p.close();
  return out;
}
const save = (f, d) => fs.writeFileSync(path.join(dir, f), d);
save('appicon.png', await png(big, 1024, 1024, 100)); // macOS leaves a margin around the shape
save('tray.png', await png(small, 64));
save('tray-mac.png', await png(mark, 44, 44, 2));
// .ico: PNG images behind a small directory
async function ico(svg, sizes) {
  const imgs = await Promise.all(sizes.map(s => png(svg(s), s)));
  const head = Buffer.alloc(6 + 16 * sizes.length);
  head.writeUInt16LE(1, 2); head.writeUInt16LE(sizes.length, 4);
  let at = head.length;
  imgs.forEach((d, i) => {
    const o = 6 + 16 * i;
    head[o] = head[o + 1] = sizes[i] % 256; head.writeUInt16LE(1, o + 4); head.writeUInt16LE(32, o + 6);
    head.writeUInt32LE(d.length, o + 8); head.writeUInt32LE(at, o + 12); at += d.length;
  });
  return Buffer.concat([head, ...imgs]);
}
const app = await ico(svg, [16, 24, 32, 48, 64, 256]);
save('app.ico', app);
save('../../internal/drive/drive.ico', app); // in Explorer's sidebar
save('../../internal/drive/mark.ico', await ico(() => tiny, [12, 16, 20, 24, 32, 48])); // in its Status column
// .icns: the same idea, sizes named by type
const icns = [['ic07', 128], ['ic08', 256], ['ic09', 512], ['ic10', 1024], ['ic11', 32], ['ic12', 64], ['ic13', 256], ['ic14', 512]];
const parts = [];
for (const [t, s] of icns) {
  const d = await png(svg(s), s, s, Math.round(s * 100 / 1024));
  const h = Buffer.alloc(8); h.write(t, 0, 'ascii'); h.writeUInt32BE(d.length + 8, 4); parts.push(h, d);
}
const body = Buffer.concat(parts), h = Buffer.alloc(8); h.write('icns', 0, 'ascii'); h.writeUInt32BE(body.length + 8, 4);
save('app.icns', Buffer.concat([h, body]));
await b.close();
