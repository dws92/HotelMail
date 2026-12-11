// Erzeugt die App-Symbole aus icon.svg / icon-full.svg (benötigt Playwright mit Chromium).
//   node scripts/icons/generate.js
const { chromium } = require("playwright");
const fs = require("fs");
const path = require("path");
const dir = __dirname;
const out = path.join(dir, "../../internal/web/static/icons");

const jobs = [
  ["icon.svg", 16, "favicon-16.png"],
  ["icon.svg", 32, "favicon-32.png"],
  ["icon.svg", 48, "favicon-48.png"],
  ["icon.svg", 192, "icon-192.png"],
  ["icon.svg", 512, "icon-512.png"],
  ["icon-full.svg", 192, "icon-maskable-192.png"],
  ["icon-full.svg", 512, "icon-maskable-512.png"],
  ["icon-full.svg", 180, "apple-touch-icon.png", 0.9], // iOS rundet nur die Ecken ab: Brief größer
];

// ICO-Datei mit eingebetteten PNGs (von allen Browsern unterstützt)
function ico(pngs) {
  const head = Buffer.alloc(6 + 16 * pngs.length);
  head.writeUInt16LE(0, 0); head.writeUInt16LE(1, 2); head.writeUInt16LE(pngs.length, 4);
  let offset = head.length;
  pngs.forEach(([size, buf], i) => {
    const e = 6 + 16 * i;
    head.writeUInt8(size >= 256 ? 0 : size, e); head.writeUInt8(size >= 256 ? 0 : size, e + 1);
    head.writeUInt16LE(1, e + 4); head.writeUInt16LE(32, e + 6);
    head.writeUInt32LE(buf.length, e + 8); head.writeUInt32LE(offset, e + 12);
    offset += buf.length;
  });
  return Buffer.concat([head, ...pngs.map((p) => p[1])]);
}

(async () => {
  const browser = await chromium.launch();
  const page = await browser.newPage({ deviceScaleFactor: 1 });
  const made = {};
  for (const [src, size, name, scale] of jobs) {
    let svg = fs.readFileSync(path.join(dir, src), "utf8");
    if (scale) svg = svg.replace("scale(0.78)", `scale(${scale})`);
    await page.setViewportSize({ width: size, height: size });
    await page.setContent(`<html><body style="margin:0;background:transparent">${svg.replace("<svg ", `<svg width="${size}" height="${size}" `)}</body></html>`);
    const buf = await page.screenshot({ omitBackground: true, clip: { x: 0, y: 0, width: size, height: size } });
    fs.writeFileSync(path.join(out, name), buf);
    made[name] = buf;
  }
  fs.writeFileSync(path.join(out, "favicon.ico"), ico([[16, made["favicon-16.png"]], [32, made["favicon-32.png"]], [48, made["favicon-48.png"]]]));
  fs.copyFileSync(path.join(dir, "icon.svg"), path.join(out, "icon.svg"));
  for (const f of ["favicon-16.png", "favicon-48.png"]) fs.unlinkSync(path.join(out, f)); // stecken in favicon.ico
  await browser.close();
  console.log("Symbole erzeugt in", out);
})();
