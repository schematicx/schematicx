// Compare the current shots/ with the shots/ of a git ref, and write a before/after report.
// Usage: node tools/compare.mjs <base-ref> [out-dir]
//   node tools/compare.mjs main changes/work-item-list
// Prints changed, new and removed routes; exits 0. With out-dir, writes report.html and images there.
import { readFileSync, writeFileSync, mkdirSync, existsSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import { resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { PNG } from 'pngjs';
import pixelmatch from 'pixelmatch';

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const [base, outDir] = process.argv.slice(2);
if (!base) { console.error('usage: node tools/compare.mjs <base-ref> [out-dir]'); process.exit(2); }
const git = (...a) => execFileSync('git', a, { cwd: ROOT, maxBuffer: 1 << 28, stdio: ['ignore', 'pipe', 'ignore'] });
const now = JSON.parse(readFileSync(resolve(ROOT, 'routes.json'), 'utf8'));
let before;
try { before = JSON.parse(git('show', `${base}:./routes.json`).toString()); } catch { before = { routes: [] }; }
const baseNames = new Set(before.routes.map(r => r.name));
const nowNames = new Set(now.routes.map(r => r.name));

const rows = [];
for (const r of now.routes) {
  const cur = PNG.sync.read(readFileSync(resolve(ROOT, 'shots', r.name + '.png')));
  let old = null;
  try { old = PNG.sync.read(git('show', `${base}:./shots/${r.name}.png`)); } catch { /* new route */ }
  if (!old) { rows.push({ r, kind: 'new', pct: 100, cur }); continue; }
  if (old.width !== cur.width || old.height !== cur.height) { rows.push({ r, kind: 'changed', pct: 100, cur, old }); continue; }
  const diff = new PNG({ width: cur.width, height: cur.height });
  const n = pixelmatch(old.data, cur.data, diff.data, cur.width, cur.height, { threshold: 0.1 });
  rows.push({ r, kind: n ? 'changed' : 'same', pct: 100 * n / (cur.width * cur.height), cur, old, diff });
}
const removed = before.routes.filter(r => !nowNames.has(r.name));

for (const x of rows) if (x.kind !== 'same') console.log(`${x.kind.padEnd(8)} ${x.r.name.padEnd(26)} ${x.pct.toFixed(2).padStart(6)}%  ${x.r.hash}`);
for (const r of removed) console.log(`removed  ${r.name.padEnd(26)}          ${r.hash}`);
const same = rows.filter(x => x.kind === 'same').length;
console.log(`${same} unchanged, ${rows.filter(x => x.kind === 'changed').length} changed, ${rows.filter(x => x.kind === 'new').length} new, ${removed.length} removed (base ${base})`);

if (outDir) {
  const dir = resolve(ROOT, outDir), img = resolve(dir, 'img');
  mkdirSync(img, { recursive: true });
  const cells = [];
  for (const x of rows.filter(x => x.kind !== 'same')) {
    const f = n => `img/${x.r.name}-${n}.png`;
    writeFileSync(resolve(dir, f('after')), PNG.sync.write(x.cur));
    if (x.old) writeFileSync(resolve(dir, f('before')), PNG.sync.write(x.old));
    if (x.diff) writeFileSync(resolve(dir, f('diff')), PNG.sync.write(x.diff));
    cells.push(`<section><h2>${x.r.name} <small>${x.kind} · ${x.pct.toFixed(2)}% of pixels</small></h2><p><code>${x.r.hash}</code> ${x.r.state}</p>
<div class="row">${x.old ? `<figure><img src="${f('before')}"><figcaption>before (${base})</figcaption></figure>` : ''}<figure><img src="${f('after')}"><figcaption>after</figcaption></figure>${x.diff ? `<figure><img src="${f('diff')}"><figcaption>diff</figcaption></figure>` : ''}</div></section>`);
  }
  for (const r of removed) cells.push(`<section><h2>${r.name} <small>removed</small></h2><p><code>${r.hash}</code> ${r.state}</p></section>`);
  writeFileSync(resolve(dir, 'report.html'), `<!doctype html><meta charset="utf-8"><title>Changes since ${base}</title>
<style>body{font:14px system-ui;margin:24px;background:#111;color:#ddd}figure{margin:0}img{width:100%;border:1px solid #333}.row{display:grid;grid-template-columns:repeat(3,1fr);gap:10px}small{color:#888;font-weight:400}code{color:#9cf}</style>
<h1>Changes since ${base}</h1><p>${same} routes unchanged.</p>${cells.join('\n')}`);
  console.log('report: ' + outDir + '/report.html');
}
