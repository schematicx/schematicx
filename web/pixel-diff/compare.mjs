// Pixel-diffs the client's fixtures page (web/fixtures.html) against a design ref, state by state.
// Usage: npm install && node compare.mjs --reference <design html> [--theme dark|light|both] [--out <dir>]
//   [--only <state,...>] [--skip <state,...>] [--states <state set .mjs>] [--port <n>]
//   [--max-mismatch <percent>]   (exit 1 when a state is above the percent)
// Against design/refs/old-client.html (the old client's fixture page) the compare is ported: both pages open with the
// state's scene and no route and are driven by its steps, as the old client's harness did.
// Without --port, vite gets a free port on 127.0.0.1.
// Needs a Chromium that playwright-core can launch (PLAYWRIGHT_BROWSERS_PATH or ~/.cache/ms-playwright).
import { existsSync, mkdirSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { parseArgs } from "node:util";
import pixelmatch from "pixelmatch";
import { chromium } from "playwright-core";
import { PNG } from "pngjs";
import { freePort, startFixturesServer } from "../explore/lib.mjs";
import {
  choosePort,
  designUrl,
  exitDecision,
  expectSelector,
  findStateSet,
  joinMaxMismatchValue,
  liveAddress,
  loadStateSet,
  parseMaxMismatch,
  playSteps,
  resolveReference,
  restPointer,
  stateStart,
  intersectBox,
  unionBox,
  watchPageErrors,
} from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, "..", "..");
// A setup mistake the person can fix: one sentence on stderr, exit code 2, no stack.
class UsageError extends Error {}
function fail(message) {
  console.error(message);
  process.exit(2);
}

let values;
try {
  ({ values } = parseArgs({ args: joinMaxMismatchValue(process.argv.slice(2)), options: { reference: { type: "string" }, out: { type: "string" }, only: { type: "string" }, skip: { type: "string" }, states: { type: "string" }, port: { type: "string" }, theme: { type: "string" }, "max-mismatch": { type: "string" } } }));
} catch (error) {
  fail(error.message.split("\n")[0]);
}
let MAX_MISMATCH;
try {
  MAX_MISMATCH = parseMaxMismatch(values["max-mismatch"]);
} catch (error) {
  fail(error.message);
}
const REFERENCE_ARG = values.reference ?? process.env.DESIGN_HTML;
if (!REFERENCE_ARG) fail("Pass --reference <design html> or set DESIGN_HTML.");
const REFERENCE_PATH = resolveReference(REFERENCE_ARG, process.cwd(), repoRoot);
if (!existsSync(REFERENCE_PATH)) fail(`The reference file ${REFERENCE_PATH} does not exist.`);
const REFERENCE = REFERENCE_PATH;
const REFERENCE_NAME = path.relative(repoRoot, REFERENCE).split(path.sep).join("/");
const PORTED = REFERENCE === path.join(repoRoot, "design", "refs", "old-client.html");
const stateSetPath = values.states === undefined ? findStateSet(REFERENCE, { repoRoot, statesDir: path.join(here, "states") }) : path.resolve(values.states);
if (values.states !== undefined && !existsSync(stateSetPath)) fail(`The state set ${stateSetPath} does not exist.`);
if (!stateSetPath) fail(`${REFERENCE} has no state set: it must be an .html file under design/ with web/pixel-diff/states/<its name>.mjs.`);
let stateSet;
try {
  stateSet = await loadStateSet(stateSetPath);
} catch (error) {
  fail(error.message);
}
const STATES = stateSet.states;
const OUT = values.out ?? path.join(tmpdir(), "schematicx-pixel-diff");
const ONLY = values.only?.split(",");
const unknownOnly = ONLY?.filter((name) => !STATES.some((s) => s.name === name)) ?? [];
if (unknownOnly.length > 0) fail(`--only names states the state set lacks: ${unknownOnly.join(", ")}.`);
const SKIP = values.skip?.split(",") ?? [];
const PORT = await choosePort(values.port, freePort);
// The design is dark only for now, so dark is the default.
const THEMES = values.theme === undefined ? ["dark"] : values.theme === "both" ? ["dark", "light"] : [values.theme];
if (THEMES.some((theme) => theme !== "dark" && theme !== "light")) fail("--theme is dark, light or both.");
const VIEWPORT = { width: 1440, height: 900 };
const START = Date.parse("2026-11-02T14:00:00Z");
const THRESHOLD = 0.1;
const CELL = 16;
const FILL_DISTANCE = 30;
const SETTLE = 800;

// A state set's targets are steps on the live page only; as exempt regions they are measured on both pages.
const TARGETS = stateSet.targets;

const FREEZE = `*,*::before,*::after{animation:none!important;transition:none!important;caret-color:transparent!important}`;

// The live client and the old one share the old theme module's key; the design page has no theme switch.
function initScript({ theme }) {
  return `try {
    localStorage.setItem("factoryAppearance", ${JSON.stringify(theme)});
  } catch {}`;
}

// Each live page's error watcher, so a wait on it fails with the page's own error; reference pages are not watched.
const liveWatchers = new WeakMap();
const waitOn = (page, locator, options) => liveWatchers.get(page)?.waitFor(locator, options) ?? locator.waitFor(options);

// The live page is there once #root has rendered something.
const liveReady = (page) => page.locator("#root > *").first();

async function prepare(browser, url, { side, theme, scene, expect, route, start = START }) {
  const context = await browser.newContext({ viewport: VIEWPORT, deviceScaleFactor: 1, timezoneId: "UTC", locale: "en-US", reducedMotion: "no-preference" });
  await context.addInitScript(initScript({ theme }));
  await context.clock.install({ time: start });
  await context.clock.pauseAt(start + 1000);
  const page = await context.newPage();
  if (side === "live") liveWatchers.set(page, watchPageErrors(page));
  // The ported live page asks for the old world on the building and floors too, as the old fixture page has it.
  const world = PORTED && side === "live" ? "old" : undefined;
  await page.goto(side === "live" || PORTED ? liveAddress(url, { scene, route, world }) : url);
  if (side === "ref" && !PORTED) {
    try {
      await page.locator(expectSelector(expect)).first().waitFor({ state: "attached", timeout: 10_000 });
    } catch {
      throw new UsageError(`Route ${route} is not in ${REFERENCE}`);
    }
    return { context, page };
  }
  await waitOn(page, liveReady(page), { state: "attached" });
  await page.addStyleTag({ content: FREEZE });
  return { context, page };
}

// A target is a locator, or for a region no one element covers, a promise of the region's box (null when absent).
const exemptBox = async (page, side, name) => {
  const make = TARGETS[name];
  if (!make) return null;
  const target = make(page, side);
  if (typeof target.first !== "function") return await target;
  return await target.first().boundingBox({ timeout: 1000 }).catch(() => null);
};

// Paints the same flat colour over the union of each exempted target's boxes on both pages, so text of a different
// width still leaves equal pixels. A target absent from both pages (a collapsed sidebar, say) is skipped. A target
// marked `shared` is covered only where both pages have it, so it cannot hide what one page draws and the other lacks.
async function blankExempt(sides, names) {
  for (const name of names ?? []) {
    const join = TARGETS[name]?.shared ? intersectBox : unionBox;
    const box = join(await Promise.all(sides.map(({ page, side }) => exemptBox(page, side, name))));
    if (!box) continue;
    for (const { page } of sides) {
      await page.evaluate((b) => {
        const cover = document.createElement("div");
        cover.style.cssText = `position:fixed;left:${b.x}px;top:${b.y}px;width:${b.width}px;height:${b.height}px;background:#808080;z-index:2147483647;pointer-events:none`;
        document.body.appendChild(cover);
      }, box);
    }
  }
}

// The page reads its route only when it loads, so a goto step loads the live page again at that hash.
async function gotoHash(page, hash) {
  const url = new URL(page.url());
  url.hash = hash;
  await page.goto("about:blank");
  await page.goto(url.href);
  await waitOn(page, liveReady(page), { state: "attached" });
  await page.addStyleTag({ content: FREEZE });
}

async function drive(page, side, state) {
  await page.evaluate(() => document.fonts.ready);
  // A design page is reached by its route alone, so its steps run on the live page only; a ported page needs them too.
  const steps = side === "ref" && !PORTED ? [] : state.steps;
  // Both ported pages are old-style fixture pages, so both take the live side's selectors.
  const targetSide = PORTED ? "live" : side;
  await playSteps(steps, (name, arg) => TARGETS[name](page, targetSide, arg), (hash) => gotoHash(page, hash));
  await page.clock.runFor(state.settle ?? SETTLE);
  await page.evaluate(() => document.fonts.ready);
  await restPointer(page, steps, VIEWPORT);
}

const shoot = async (page) => PNG.sync.read(await page.screenshot());

function clusters(diff, width, height) {
  const cols = Math.ceil(width / CELL);
  const rows = Math.ceil(height / CELL);
  const hot = new Uint32Array(cols * rows);
  for (let y = 0; y < height; y++)
    for (let x = 0; x < width; x++) {
      const i = (y * width + x) * 4;
      if (diff[i] === 255 && diff[i + 1] === 0 && diff[i + 2] === 0) hot[Math.floor(y / CELL) * cols + Math.floor(x / CELL)]++;
    }
  const seen = new Uint8Array(cols * rows);
  const found = [];
  for (let start = 0; start < hot.length; start++) {
    if (!hot[start] || seen[start]) continue;
    const stack = [start];
    seen[start] = 1;
    let [x0, y0, x1, y1, pixels] = [cols, rows, 0, 0, 0];
    while (stack.length) {
      const cell = stack.pop();
      const cx = cell % cols;
      const cy = Math.floor(cell / cols);
      pixels += hot[cell];
      [x0, y0, x1, y1] = [Math.min(x0, cx), Math.min(y0, cy), Math.max(x1, cx), Math.max(y1, cy)];
      for (const [dx, dy] of [[1, 0], [-1, 0], [0, 1], [0, -1], [1, 1], [-1, -1], [1, -1], [-1, 1]]) {
        const nx = cx + dx;
        const ny = cy + dy;
        const next = ny * cols + nx;
        if (nx < 0 || ny < 0 || nx >= cols || ny >= rows || !hot[next] || seen[next]) continue;
        seen[next] = 1;
        stack.push(next);
      }
    }
    const box = { x: x0 * CELL, y: y0 * CELL, w: (x1 - x0 + 1) * CELL, h: (y1 - y0 + 1) * CELL };
    found.push({ ...box, pixels, local: +((pixels / (box.w * box.h)) * 100).toFixed(1) });
  }
  return found.sort((a, b) => b.pixels - a.pixels);
}

function flatFills(a, b, hotCells, width, height) {
  const out = [];
  for (let cy = 0; cy < Math.ceil(height / CELL); cy++)
    for (let cx = 0; cx < Math.ceil(width / CELL); cx++) {
      if (hotCells.has(`${cx},${cy}`)) continue;
      const sums = [a, b].map((img) => {
        const mean = [0, 0, 0];
        let n = 0;
        for (let y = cy * CELL; y < Math.min(height, (cy + 1) * CELL); y++)
          for (let x = cx * CELL; x < Math.min(width, (cx + 1) * CELL); x++) {
            const i = (y * width + x) * 4;
            for (let c = 0; c < 3; c++) mean[c] += img.data[i + c];
            n++;
          }
        const avg = mean.map((v) => v / n);
        let variance = 0;
        for (let y = cy * CELL; y < Math.min(height, (cy + 1) * CELL); y++)
          for (let x = cx * CELL; x < Math.min(width, (cx + 1) * CELL); x++) {
            const i = (y * width + x) * 4;
            for (let c = 0; c < 3; c++) variance += (img.data[i + c] - avg[c]) ** 2;
          }
        return { avg, variance: variance / n };
      });
      if (sums[0].variance > 4 || sums[1].variance > 4) continue;
      const distance = Math.hypot(...sums[0].avg.map((v, c) => v - sums[1].avg[c]));
      if (distance > FILL_DISTANCE) out.push({ x: cx * CELL, y: cy * CELL, distance: Math.round(distance) });
    }
  return out;
}

// The selector of the element at a point, with its text, on the live page.
const describe = (page, x, y) =>
  page.evaluate(
    ([px, py]) => {
      const el = document.elementFromPoint(px, py);
      if (!el) return "(nothing)";
      const part = (node) => node.tagName.toLowerCase() + (typeof node.className === "string" && node.className ? "." + node.className.trim().split(/\s+/).join(".") : "");
      const chain = [];
      for (let node = el; node && node !== document.body && chain.length < 3; node = node.parentElement) chain.unshift(part(node));
      const text = (el.textContent ?? "").trim().replace(/\s+/g, " ").slice(0, 40);
      return `${chain.join(" > ")}${text ? ` "${text}"` : ""}`;
    },
    [x, y],
  );

mkdirSync(OUT, { recursive: true });
let server;
let browser;
let usageError;
const results = [];
try {
  try {
    browser = await chromium.launch();
  } catch {
    throw new UsageError("Chromium could not be launched, so install it or point PLAYWRIGHT_BROWSERS_PATH at it (the default is ~/.cache/ms-playwright).");
  }
  try {
    server = await startFixturesServer(PORT);
  } catch (error) {
    if (/already in use/.test(error.message)) throw new UsageError(`Pick another --port: ${error.message}.`);
    throw error;
  }
  const live = server.url;
  const warm = await prepare(browser, live, { side: "live", theme: "dark" });
  await warm.context.close();
  for (const theme of THEMES)
    for (const state of STATES.filter((s) => (!ONLY || ONLY.includes(s.name)) && !SKIP.includes(s.name))) {
      const label = `${state.name}.${theme}`;
      const start = stateStart(state, START);
      // A ported state opens on its scene and reaches its screen by its steps, so neither page gets its route.
      const ref = PORTED
        ? await prepare(browser, pathToFileURL(REFERENCE).href, { side: "ref", theme, scene: state.scene, start })
        : await prepare(browser, designUrl(REFERENCE, state.route), { side: "ref", theme, expect: state.expect, route: state.route, start });
      const cur = await prepare(browser, live, { side: "live", theme, scene: state.scene, route: PORTED ? "" : state.route, start });
      await drive(ref.page, "ref", state);
      await drive(cur.page, "live", state);
      const pages = { reference: ref.page.url(), live: cur.page.url() };
      const sides = [{ page: ref.page, side: PORTED ? "live" : "ref" }, { page: cur.page, side: "live" }];
      await blankExempt(sides, state.exempt);
      const a = await shoot(ref.page);
      const b = await shoot(cur.page);
      writeFileSync(path.join(OUT, `${label}.reference.png`), PNG.sync.write(a));
      writeFileSync(path.join(OUT, `${label}.live.png`), PNG.sync.write(b));
      if (a.width !== b.width || a.height !== b.height) {
        results.push({ state: state.name, theme, reference: REFERENCE_NAME, pages, error: `canvas ${a.width}x${a.height} vs ${b.width}x${b.height}` });
      } else {
        const diff = new PNG({ width: a.width, height: a.height });
        const count = pixelmatch(a.data, b.data, diff.data, a.width, a.height, { threshold: THRESHOLD });
        writeFileSync(path.join(OUT, `${label}.diff.png`), PNG.sync.write(diff));
        const regions = clusters(diff.data, a.width, a.height).slice(0, 12);
        for (const region of regions) region.element = await describe(cur.page, region.x + region.w / 2, region.y + region.h / 2);
        const hot = new Set();
        for (const r of regions) for (let x = r.x; x < r.x + r.w; x += CELL) for (let y = r.y; y < r.y + r.h; y += CELL) hot.add(`${x / CELL},${y / CELL}`);
        results.push({ state: state.name, theme, reference: REFERENCE_NAME, pages, mismatch: (count / (a.width * a.height)) * 100, pixels: count, regions, solidFill: flatFills(a, b, hot, a.width, a.height).slice(0, 8) });
      }
      await ref.context.close();
      await cur.context.close();
    }
} catch (error) {
  if (!(error instanceof UsageError)) throw error;
  usageError = error;
} finally {
  await browser?.close();
  await server?.stop();
}
if (usageError) fail(usageError.message);
writeFileSync(path.join(OUT, "results.json"), JSON.stringify(results, null, 1));
console.log(JSON.stringify(results, null, 1));
for (const r of results) console.error(`${r.theme.padEnd(5)} ${r.state.padEnd(24)} ${(r.error ?? `${+r.mismatch.toFixed(3)}%`).padEnd(10)} ${r.reference}`);
const decision = exitDecision(results, MAX_MISMATCH);
for (const line of decision.failures) console.error(line);
process.exitCode = decision.code;
