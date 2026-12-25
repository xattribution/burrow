// Makes send/rsrc_windows_amd64.syso, which gives the sending program for Windows its icon
// and its name in Explorer and the Task Manager. `go build` links it in by itself. Run it
// again when the icon or the name changes:
//   node desktop/build/windows-res.mjs
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const dir = path.dirname(fileURLToPath(import.meta.url));
const name = /Name\s+= "([^"]*)"/.exec(fs.readFileSync(path.join(dir, '../../internal/product/product.go'), 'utf8'))[1];
const pad = (b, n = 4) => Buffer.concat([b, Buffer.alloc((n - b.length % n) % n)]);

// icons: the pictures of app.ico, each a resource, and a list of them
const ico = fs.readFileSync(path.join(dir, 'app.ico')), n = ico.readUInt16LE(4);
const list = Buffer.alloc(6 + 14 * n), icons = [];
ico.copy(list, 0, 0, 6);
for (let i = 0; i < n; i++) {
  const o = 6 + 16 * i;
  ico.copy(list, 6 + 14 * i, o, o + 12);
  list.writeUInt16LE(i + 1, 6 + 14 * i + 12);
  icons.push([i + 1, ico.subarray(ico.readUInt32LE(o + 12), ico.readUInt32LE(o + 12) + ico.readUInt32LE(o + 8))]);
}

// the version block: names only, the version itself is in the program
const wide = s => Buffer.from(s + '\0', 'utf16le');
function node(key, value, kids = [], text = false) {
  const head = pad(Buffer.concat([Buffer.alloc(6), wide(key)])), v = kids.length ? pad(value) : value;
  const b = Buffer.concat([head, v, ...kids.map((k, i) => (i < kids.length - 1 ? pad(k) : k))]);
  b.writeUInt16LE(b.length, 0); b.writeUInt16LE(text ? value.length / 2 : value.length, 2); b.writeUInt16LE(text ? 1 : 0, 4);
  return b;
}
const fixed = Buffer.alloc(52);
fixed.writeUInt32LE(0xfeef04bd, 0); fixed.writeUInt32LE(0x10000, 4); fixed.writeUInt32LE(0x3f, 24); fixed.writeUInt32LE(0x40004, 32); fixed.writeUInt32LE(1, 36);
const none = Buffer.alloc(0), string = (k, v) => node(k, wide(v), [], true);
const version = node('VS_VERSION_INFO', fixed, [
  node('StringFileInfo', none, [node('040904b0', none, [string('FileDescription', `${name} Send`), string('ProductName', `${name} Send`)], true)], true),
  node('VarFileInfo', none, [node('Translation', Buffer.from([9, 4, 0xb0, 4]))], true)]);

const manifest = Buffer.from(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <dependency><dependentAssembly><assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/></dependentAssembly></dependency>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3"><security><requestedPrivileges><requestedExecutionLevel level="asInvoker" uiAccess="false"/></requestedPrivileges></security></trustInfo>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1"><application><supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/></application></compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3"><windowsSettings><longPathAware xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">true</longPathAware></windowsSettings></application>
</assembly>
`);

// type, then id, then language: a directory each, and at the end where the data is
const types = [[3, icons], [14, [[32512, list]]], [16, [[1, version]]], [24, [[1, manifest]]]]; // 32512: the id the window looks for
const all = types.flatMap(([, rs]) => rs), dirSize = k => 16 + 8 * k;
let at = dirSize(types.length);
const second = types.map(([, rs]) => { const o = at; at += dirSize(rs.length); return o; });
const third = all.map(() => { const o = at; at += dirSize(1); return o; });
const entry = all.map(() => { const o = at; at += 16; return o; });
const place = all.map(([, d]) => { at = Math.ceil(at / 8) * 8; const o = at; at += d.length; return o; });
const sec = Buffer.alloc(Math.ceil(at / 8) * 8);
const table = (o, rows) => { sec.writeUInt16LE(rows.length, o + 14); rows.forEach(([id, to], i) => { sec.writeUInt32LE(id, o + 16 + 8 * i); sec.writeUInt32LE(to, o + 20 + 8 * i); }); };
const sub = 0x80000000;
table(0, types.map(([t], i) => [t, sub + second[i]]));
let k = 0;
types.forEach(([, rs], i) => table(second[i], rs.map(([id]) => [id, sub + third[k++]])));
all.forEach(([, d], i) => { table(third[i], [[1033, entry[i]]]); sec.writeUInt32LE(place[i], entry[i]); sec.writeUInt32LE(d.length, entry[i] + 4); d.copy(sec, place[i]); });

// an object file with that one section; the linker moves the places of the data
const head = Buffer.alloc(60), rel = Buffer.alloc(10 * all.length), sym = Buffer.alloc(18), relAt = 60 + sec.length;
head.writeUInt16LE(0x8664, 0); head.writeUInt16LE(1, 2); head.writeUInt32LE(relAt + rel.length, 8); head.writeUInt32LE(1, 12);
head.write('.rsrc', 20, 'latin1'); head.writeUInt32LE(sec.length, 36); head.writeUInt32LE(60, 40); head.writeUInt32LE(relAt, 44); head.writeUInt16LE(all.length, 52); head.writeUInt32LE(0x40000040, 56);
all.forEach((_, i) => { rel.writeUInt32LE(entry[i], 10 * i); rel.writeUInt16LE(3, 10 * i + 8); });
sym.write('.rsrc', 0, 'latin1'); sym.writeUInt16LE(1, 12); sym[16] = 3;
const strings = Buffer.alloc(4); strings.writeUInt32LE(4);
fs.writeFileSync(path.join(dir, '../send/rsrc_windows_amd64.syso'), Buffer.concat([head, sec, rel, sym, strings]));
