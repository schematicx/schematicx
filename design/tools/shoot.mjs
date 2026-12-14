// Screenshot every route in routes.json into shots/<name>.png, each in a fresh browser context
// (nothing remembered). Fails on page errors, console errors or any request that is not file: or data:.
// Usage: node tools/shoot.mjs [name ...], after vite build
import { chromium } from 'playwright';
import { readFileSync, mkdirSync } from 'node:fs';
import { resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const m = JSON.parse(readFileSync(resolve(ROOT, 'routes.json'), 'utf8'));
const only = process.argv.slice(2);
const routes = m.routes.filter(r => !only.length || only.includes(r.name));
mkdirSync(resolve(ROOT, 'shots'), { recursive: true });

const browser = await chromium.launch();
let failed = 0;
for (const r of routes) {
  const ctx = await browser.newContext({ viewport: { width: m.viewport.width, height: m.viewport.height }, deviceScaleFactor: m.viewport.deviceScaleFactor });
  const page = await ctx.newPage();
  const errs = [];
  page.on('pageerror', e => errs.push('page error: ' + e.message));
  page.on('console', msg => { if (msg.type() === 'error') errs.push('console: ' + msg.text()); });
  page.on('request', q => { if (!/^(file|data):/.test(q.url())) errs.push('network: ' + q.url()); });
  const url = 'file://' + resolve(ROOT, m.page) + m.query + r.hash;
  await page.goto(url);
  await page.reload();
  await page.evaluate(() => document.fonts.ready);
  await page.screenshot({ path: resolve(ROOT, 'shots', r.name + '.png') });
  console.log((errs.length ? 'FAIL ' : 'ok   ') + r.name.padEnd(26) + r.hash + (errs.length ? '\n     ' + errs.join('\n     ') : ''));
  if (errs.length) failed++;
  await ctx.close();
}
await browser.close();
console.log(`${routes.length} routes, ${failed} failed`);
process.exit(failed ? 1 : 0);
