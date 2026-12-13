'use strict';

// Render the editable SVG at each Windows icon size. Generated resources are
// checked in so ordinary Go builds do not need Node, Edge, or windres.
const fs = require('node:fs');
const path = require('node:path');
const { execFileSync } = require('node:child_process');
const { chromium } = require('playwright');

const root = path.resolve(__dirname, '..');
const assets = path.join(root, 'internal/web/assets');
const windows = path.join(root, 'build/windows');
const output = path.join(root, 'dist/branding');
const sizes = [16, 20, 24, 32, 40, 48, 64, 128, 256];

function encodeICO(frames) {
  const directory = Buffer.alloc(6 + frames.length * 16);
  directory.writeUInt16LE(1, 2);
  directory.writeUInt16LE(frames.length, 4);
  let offset = directory.length;
  frames.forEach(({ size, png }, index) => {
    const at = 6 + index * 16;
    directory[at] = directory[at + 1] = size === 256 ? 0 : size;
    directory.writeUInt16LE(1, at + 4);
    directory.writeUInt16LE(32, at + 6);
    directory.writeUInt32LE(png.length, at + 8);
    directory.writeUInt32LE(offset, at + 12);
    offset += png.length;
  });
  return Buffer.concat([directory, ...frames.map(frame => frame.png)]);
}

async function main() {
  fs.mkdirSync(output, { recursive: true });
  const svg = fs.readFileSync(path.join(assets, 'logo.svg'), 'utf8');
  const imageURL = 'data:image/svg+xml;base64,' + Buffer.from(svg).toString('base64');
  const browser = await chromium.launch({ channel: 'msedge', headless: true });
  try {
    const page = await browser.newPage({ viewport: { width: 960, height: 560 }, deviceScaleFactor: 1 });
    async function render(size) {
      const data = await page.evaluate(async ({ source, size }) => {
        const image = new Image();
        image.src = source;
        await image.decode();
        const canvas = document.createElement('canvas');
        canvas.width = canvas.height = size;
        const context = canvas.getContext('2d');
        context.drawImage(image, 0, 0, size, size);
        return canvas.toDataURL('image/png').split(',')[1];
      }, { source: imageURL, size });
      return Buffer.from(data, 'base64');
    }
    const frames = [];
    for (const size of sizes) frames.push({ size, png: await render(size) });
    const ico = encodeICO(frames);
    fs.writeFileSync(path.join(windows, 'app.ico'), ico);
    fs.writeFileSync(path.join(assets, 'app-icon.png'), await render(512));
    fs.writeFileSync(path.join(output, 'codex-sessions.svg'), svg);
    fs.writeFileSync(path.join(output, 'codex-sessions.png'), await render(1024));
    fs.writeFileSync(path.join(output, 'codex-sessions.ico'), ico);

    const examples = [16, 24, 32, 48, 64].map(size =>
      '<div><img src="' + imageURL + '" width="' + size + '" height="' + size + '" alt=""><span>' + size + ' px</span></div>'
    ).join('');
    const content = '<img class="main-mark" src="' + imageURL + '" alt="Codex Sessions logo">'
      + '<h1>Codex Sessions</h1><p>会话 · 项目 · 账号</p><div class="sizes">' + examples + '</div>';
    await page.setContent('<!doctype html><html lang="zh-CN"><meta charset="utf-8"><style>'
      + '*{box-sizing:border-box;margin:0}body{display:grid;grid-template-columns:1fr 1fr;font-family:"Segoe UI","Microsoft YaHei",sans-serif}'
      + 'section{height:560px;display:flex;flex-direction:column;align-items:center;padding:66px 30px 30px;background:#f5f5fa;color:#20202d}'
      + 'section.dark{background:#1e1e26;color:#f5f4ff}.main-mark{width:172px;height:172px}'
      + 'h1{font-size:30px;font-weight:600;letter-spacing:-.8px;margin-top:24px}p{font-size:13px;letter-spacing:3px;margin-top:10px;color:#666579}'
      + '.dark p{color:#a5a3bb}.sizes{display:flex;align-items:end;gap:24px;margin-top:54px}'
      + '.sizes div{display:flex;flex-direction:column;align-items:center;gap:14px}.sizes span{font-size:10px;color:#777589}.dark .sizes span{color:#9b98b0}'
      + '</style><section>' + content + '</section><section class="dark">' + content + '</section></html>');
    await page.evaluate(async () => { await Promise.all([...document.images].map(image => image.decode())); await document.fonts.ready; });
    await page.screenshot({ path: path.join(output, 'logo-preview.png'), animations: 'disabled' });
  } finally {
    await browser.close();
  }
  execFileSync('windres', ['--input=app.rc', '--output=' + path.join(root, 'app_windows_amd64.syso'), '--output-format=coff', '--target=pe-x86-64'], {
    cwd: windows, windowsHide: true, stdio: 'pipe'
  });
  console.log('Generated SVG, transparent PNG, 9-size ICO, and Windows resource group 3.');
  console.log('Logo exports: dist/branding');
}

main().catch(error => { console.error(error.message); process.exitCode = 1; });
