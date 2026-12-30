import { existsSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { pathToFileURL } from "node:url";

// Records the page's first unhandled error; `waitFor(locator, options)` and `until(promise)` then fail at once with its
// message instead of sitting out their timeout. Errors thrown before such a call count too.
export function watchPageErrors(page) {
  let reject;
  const thrown = new Promise((_, fail) => {
    reject = fail;
  });
  // Nobody may ever wait on the page, so the rejection must not count as unhandled.
  thrown.catch(() => {});
  page.on("pageerror", (error) => reject(new Error(`The page threw: ${error?.message ?? String(error)}`)));
  return {
    waitFor: (locator, options) => Promise.race([locator.waitFor(options), thrown]),
    until: (promise) => Promise.race([promise, thrown]),
  };
}

// Against the current directory first, then the repo root; a missing file resolves against the current directory.
export function resolveReference(reference, cwd, repoRoot) {
  const here = path.resolve(cwd, reference);
  if (existsSync(here)) return here;
  const there = path.resolve(repoRoot, reference);
  return existsSync(there) ? there : here;
}

const isUnder = (dir, file) => {
  const relative = path.relative(dir, file);
  return relative !== "" && !relative.startsWith("..") && !path.isAbsolute(relative);
};

// A design file is an .html file under <repoRoot>/design/ with a state set of the same base name in statesDir.
// Returns the state set's path, or undefined when the file has none.
export function findStateSet(reference, { repoRoot, statesDir }) {
  const file = path.resolve(reference);
  if (!isUnder(path.join(repoRoot, "design"), file) || !file.endsWith(".html")) return undefined;
  const stateSetPath = path.join(statesDir, `${path.basename(file, ".html")}.mjs`);
  return existsSync(stateSetPath) ? stateSetPath : undefined;
}

// The live page's address for a state: the fixture scenes it needs and its world, then the state's route.
// The client routes by hash like the design, so both pages open at the same route.
export function liveAddress(url, { scene, route = "", world }) {
  const query = [...(scene?.length ? [`scene=${scene.map(encodeURIComponent).join(",")}`] : []), ...(world ? [`world=${world}`] : [])];
  return (query.length ? `${url}?${query.join("&")}` : url) + route;
}

export const VIEWPORT = { width: 1440, height: 900 };
// The moment a state's pages start at, unless the state sets its own `clock`.
export const START = Date.parse("2026-11-02T14:00:00Z");
// How long the page's clock runs after a state's steps, unless the state sets its own `settle`.
export const SETTLE = 800;

const FREEZE = `*,*::before,*::after{animation:none!important;transition:none!important;caret-color:transparent!important}`;

// The live client and the design app share the old theme module's key.
const themeInitScript = (theme) => `try {
    localStorage.setItem("factoryAppearance", ${JSON.stringify(theme)});
  } catch {}`;

// A page is there once #root has rendered something.
const rootRendered = (page) => page.locator("#root > *").first();

// Opens a fixture page at a state's scene in the theme, on a paused clock at `start`, with animations frozen.
// With `watchErrors`, a wait on the page fails at once with the page's own error. `gotoHash(hash)` reloads the page at
// that hash, as the page reads its route only when it loads. With `showsAddress`, the page marks the address it has
// built in `data-shown`, and `waitForShown()` waits until that is the current address; the design app follows the hash
// without a rebuild and has no mark, so without it `waitForShown()` returns at once.
// `waitForScreen(testId, pageName)` waits until the screen with that test id is drawn with its styles, or fails within
// STEP_WAIT_MS naming both.
export async function openStatePage(browser, url, { theme, scene, world, start = START, watchErrors = false, showsAddress = false }) {
  const context = await browser.newContext({ viewport: VIEWPORT, deviceScaleFactor: 1, timezoneId: "UTC", locale: "en-US", reducedMotion: "no-preference" });
  let page;
  let watcher;
  let waitForRoot;
  try {
    await context.addInitScript(themeInitScript(theme));
    await context.clock.install({ time: start });
    await context.clock.pauseAt(start + 1000);
    page = await context.newPage();
    watcher = watchErrors ? watchPageErrors(page) : undefined;
    waitForRoot = async () => {
      const ready = rootRendered(page);
      await (watcher ? watcher.waitFor(ready, { state: "attached" }) : ready.waitFor({ state: "attached" }));
      await page.addStyleTag({ content: FREEZE });
    };
    await page.goto(liveAddress(url, { scene, world }));
    await waitForRoot();
  } catch (error) {
    // The caller gets no context to close, so a page that never opened would hold its context until the browser closes.
    await context.close();
    throw error;
  }
  const gotoHash = async (hash) => {
    const address = new URL(page.url());
    address.hash = hash;
    await page.goto("about:blank");
    await page.goto(address.href);
    await waitForRoot();
  };
  // The address is read on each poll, as the App can move it again while its new page mounts.
  const waitForShown = async () => {
    if (!showsAddress) return;
    const shown = page.waitForFunction(() => document.documentElement.dataset["shown"] === window.location.hash, undefined, { timeout: STEP_WAIT_MS });
    try {
      await (watcher ? watcher.until(shown) : shown);
    } catch (error) {
      const hash = await page.evaluate(() => window.location.hash);
      throw new Error(`the fixture page never showed ${hash === "" ? "its address" : hash}: ${String(error?.message ?? error).split("\n")[0]}`, { cause: error });
    }
  };
  // Drawn with its own styles: its element shows, every linked stylesheet has loaded and the fonts are in.
  const waitForScreen = async (testId, pageName = "page") => {
    const drawn = (async () => {
      await page.getByTestId(testId).first().waitFor({ state: "visible", timeout: STEP_WAIT_MS });
      await page.waitForFunction(() => [...document.querySelectorAll('link[rel="stylesheet"]')].every((link) => link.sheet !== null), undefined, { timeout: STEP_WAIT_MS });
      await page.evaluate(() => document.fonts.ready);
    })();
    try {
      await (watcher ? watcher.until(drawn) : drawn);
    } catch (error) {
      throw new Error(`the ${pageName} never showed ${testId} with its styles: ${String(error?.message ?? error).split("\n")[0]}`, { cause: error });
    }
  };
  return { context, page, gotoHash, waitForShown, waitForScreen };
}

// The target a click, hover, type, wait or gone step acts on; a goto step has none.
const stepTarget = (step) => (step.type !== undefined ? step.into : (step.click ?? step.hover ?? step.wait ?? step.gone));

// A wait or gone step holds the shot until a type step's result is on screen, which can lag the typing under load.
export const STEP_WAIT_MS = 10_000;

// Runs a state's steps on one page. `resolve(name, arg)` gives a step's locator and `goto(hash)` reopens the page there.
// After a click or goto, `waitForShown()` holds the next step until the page for the new address is built.
export async function playSteps(steps, resolve, goto, waitForShown) {
  for (const step of steps) {
    if (step.goto !== undefined) {
      await goto(step.goto);
      await waitForShown();
      continue;
    }
    const target = resolve(stepTarget(step), step.arg);
    if (step.type !== undefined) await target.fill(step.type);
    else if (step.wait !== undefined) await target.first().waitFor({ state: "visible", timeout: STEP_WAIT_MS });
    else if (step.gone !== undefined) await target.first().waitFor({ state: "detached", timeout: STEP_WAIT_MS });
    else if (step.hover !== undefined) await target.hover();
    else {
      await target.click();
      await waitForShown();
    }
  }
}

// Before the screenshot the pointer rests in a corner so no hover tint shows, unless the last step hovers on purpose.
export async function restPointer(page, steps, viewport) {
  if (steps.at(-1)?.hover !== undefined) return;
  await page.mouse.move(viewport.width - 1, viewport.height - 1);
}

// The smallest box holding every given box; null entries are skipped and null comes back when none is left.
export function unionBox(boxes) {
  const present = boxes.filter(Boolean);
  if (present.length === 0) return null;
  const x = Math.min(...present.map((b) => b.x));
  const y = Math.min(...present.map((b) => b.y));
  const right = Math.max(...present.map((b) => b.x + b.width));
  const bottom = Math.max(...present.map((b) => b.y + b.height));
  return { x, y, width: right - x, height: bottom - y };
}

// The part of the region both pages share; null unless the target is on both.
export function intersectBox(boxes) {
  if (boxes.length === 0 || boxes.some((b) => !b)) return null;
  const x = Math.max(...boxes.map((b) => b.x));
  const y = Math.max(...boxes.map((b) => b.y));
  const right = Math.min(...boxes.map((b) => b.x + b.width));
  const bottom = Math.min(...boxes.map((b) => b.y + b.height));
  return right > x && bottom > y ? { x, y, width: right - x, height: bottom - y } : null;
}

function invalid(file, message) {
  return new Error(`State set ${path.basename(file)}: ${message}`);
}

const isText = (value) => typeof value === "string" && value !== "";

// A step's problem as a phrase, or null when it is a known click, hover, type, wait, gone or goto step.
function stepProblem(step, known) {
  if (typeof step !== "object" || step === null) return "is not an object";
  if (step.goto !== undefined) return typeof step.goto === "string" && step.goto.startsWith("#") ? null : 'has a goto that is not a hash such as "#new"';
  const kinds = ["click", "hover", "type", "wait", "gone"].filter((kind) => step[kind] !== undefined);
  if (kinds.length !== 1) return "is not one of a click, hover, type, wait, gone or goto step";
  if (step.type !== undefined && typeof step.type !== "string") return "has a type that is not text";
  const name = stepTarget(step);
  if (!isText(name)) return `has no target for its ${kinds[0]}`;
  return known.has(name) ? null : `names the unknown target ${name}`;
}

// `baseTargets` are the target names the harness itself defines, next to the set's own `targets`.
export async function loadStateSet(stateSetPath, { baseTargets = [] } = {}) {
  const module = await import(pathToFileURL(stateSetPath).href);
  const states = module.default;
  if (!Array.isArray(states) || states.length === 0) throw invalid(stateSetPath, "the default export must be a non-empty array");
  const targets = module.targets ?? {};
  if (typeof targets !== "object" || Object.values(targets).some((target) => typeof target !== "function")) {
    throw invalid(stateSetPath, "targets must be an object of functions");
  }
  const known = new Set([...baseTargets, ...Object.keys(targets)]);
  states.forEach((state, index) => {
    const at = `state ${index}${typeof state?.name === "string" ? ` (${state.name})` : ""}`;
    if (typeof state !== "object" || state === null) throw invalid(stateSetPath, `${at} must be an object`);
    if (typeof state.name !== "string" || state.name === "") throw invalid(stateSetPath, `${at} needs a name`);
    if (typeof state.route !== "string" || !state.route.startsWith("#")) throw invalid(stateSetPath, `${at} needs a route such as "#inbox"`);
    if (typeof state.expect !== "string" || state.expect === "") throw invalid(stateSetPath, `${at} needs an expect data-testid selector`);
    if (!Array.isArray(state.steps)) throw invalid(stateSetPath, `${at} needs a steps array`);
    state.steps.forEach((step, stepIndex) => {
      const problem = stepProblem(step, known);
      if (problem) throw invalid(stateSetPath, `${at} step ${stepIndex} ${problem}`);
    });
    if (state.scene !== undefined && !Array.isArray(state.scene)) throw invalid(stateSetPath, `${at} has a scene that is not an array`);
    if (state.exempt !== undefined && !(Array.isArray(state.exempt) && state.exempt.every((name) => typeof name === "string"))) {
      throw invalid(stateSetPath, `${at} has an exempt that is not an array of strings`);
    }
    if (state.settle !== undefined && typeof state.settle !== "number") throw invalid(stateSetPath, `${at} has a settle that is not a number`);
    if (state.clock !== undefined && !isUtcTime(state.clock)) {
      throw invalid(stateSetPath, `${at} has a clock that is not a UTC time such as "2026-11-23T14:40:00Z"`);
    }
  });
  return { states, targets };
}

const UTC_TIME = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/;
const isUtcTime = (value) => typeof value === "string" && UTC_TIME.test(value) && Number.isFinite(Date.parse(value));

// The moment both pages' clocks start at for a state: its own `clock`, else `start`.
export const stateStart = (state, start) => (state.clock === undefined ? start : Date.parse(state.clock));

// CI has measured up to ×1.39 what the build agents' machine did (on x86_64); 1.5 covers that with room.
const CI_MISMATCH_FACTOR = 1.5;

// The limits off CI: each CI limit divided by CI_MISMATCH_FACTOR, so a state CI would reject is rejected here too.
export function localLimits(maxMismatch, perState = {}) {
  const lower = (limit) => limit / CI_MISMATCH_FACTOR;
  return {
    maxMismatch: lower(maxMismatch),
    perState: Object.fromEntries(Object.entries(perState).map(([state, limit]) => [state, lower(limit)])),
  };
}

// Without a limit nothing fails; with one, a state fails above it (strictly), or above its own limit in perState, or on
// a canvas-size error.
export function exitDecision(results, maxMismatch, perState = {}) {
  if (maxMismatch === undefined) return { code: 0, failures: [] };
  const failures = results
    .filter((r) => r.error !== undefined || r.mismatch > (perState[r.state] ?? maxMismatch))
    .map((r) => `FAIL ${r.theme} ${r.state} ${r.error ?? `${+r.mismatch.toFixed(3)}%`}${r.reference === undefined ? "" : ` against ${r.reference}`}`);
  return { code: failures.length > 0 ? 1 : 0, failures };
}

export async function choosePort(value, pickFree) {
  return value === undefined ? await pickFree() : Number(value);
}

// parseArgs rejects a value that starts with a dash, so "--max-mismatch -1" becomes "--max-mismatch=-1".
// A missing value becomes an empty one, which parseMaxMismatch then rejects.
export function joinMaxMismatchValue(argv) {
  const joined = [];
  for (let i = 0; i < argv.length; i++) {
    if (argv[i] !== "--max-mismatch") {
      joined.push(argv[i]);
      continue;
    }
    const next = argv[i + 1];
    const hasValue = next !== undefined && !next.startsWith("--");
    joined.push(`--max-mismatch=${hasValue ? next : ""}`);
    if (hasValue) i++;
  }
  return joined;
}

// Returns the limit as a number (undefined when the flag is absent) or throws a one-sentence Error.
export function parseMaxMismatch(raw) {
  if (raw === undefined) return undefined;
  const value = raw.trim() === "" ? Number.NaN : Number(raw);
  if (!(Number.isFinite(value) && value >= 0)) throw new Error("--max-mismatch must be a percent of zero or more, such as 1.");
  return value;
}

// Only the hash and dependency names of deps/_metadata.json, so a harmless rewrite keeps the same fingerprint.
export function readFingerprint(metadataJson) {
  const metadata = JSON.parse(metadataJson);
  return { hash: metadata.hash, optimized: Object.keys(metadata.optimized ?? {}).sort() };
}

// The warm-up's report when the fixtures page did not render: the page's own errors, or the render limit when it gave none.
export function warmFailureMessage(errors, limitSeconds) {
  const lines = errors.length > 0 ? errors : [`#root did not render within ${limitSeconds} s and the page reported no error.`];
  return ["Pixel-diff warm-up: the fixtures page did not render:", ...lines.map((line) => `  ${line}`)].join("\n");
}

// Why the browser tests cannot run from `pixelDiffDir`, or undefined when they can. Playwright loads only when needed.
export async function browserUnavailable(pixelDiffDir) {
  if (!existsSync(path.join(pixelDiffDir, "node_modules"))) return "web/pixel-diff/node_modules is missing";
  if (!existsSync(path.join(pixelDiffDir, "..", "node_modules", ".bin", "vite"))) return "web/node_modules is missing";
  const { chromium } = await import("playwright-core");
  return existsSync(chromium.executablePath()) ? undefined : "no Chromium is installed for playwright-core";
}

export function compareFingerprints(before, after) {
  return {
    added: after.optimized.filter((name) => !before.optimized.includes(name)),
    removed: before.optimized.filter((name) => !after.optimized.includes(name)),
    hashChanged: before.hash !== after.hash,
  };
}

// The cache check's exit code and printed lines for a fingerprint difference.
export function cacheCheckReport({ added, removed, hashChanged }) {
  if (!hashChanged && added.length === 0 && removed.length === 0) {
    return { code: 0, lines: ["Pixel-diff cache check: Vite's dependency cache was unchanged during the tests."] };
  }
  const lines = ["Pixel-diff cache check: Vite re-bundled its dependencies during the tests."];
  if (added.length > 0) {
    lines.push(`  Added: ${added.join(", ")}`, "  Add them to optimizeDeps.include in web/vite.config.ts.");
  }
  if (removed.length > 0) lines.push(`  Removed: ${removed.join(", ")}`);
  if (added.length === 0 && removed.length === 0) lines.push("  The dependency list is the same, but the cache hash changed.");
  return { code: 1, lines };
}

// Runs `run(job, index)` over the jobs with at most `workers` at once and returns the results in the jobs' order. After
// a job throws no new job starts; once the running ones settle it rejects with the first failed job's error, in input
// order, so no page is left open behind the rejection.
export async function runPool(jobs, workers, run) {
  const results = Array.from({ length: jobs.length });
  const failures = [];
  let next = 0;
  const worker = async () => {
    while (next < jobs.length && failures.length === 0) {
      const index = next++;
      try {
        results[index] = await run(jobs[index], index);
      } catch (error) {
        failures.push({ index, error });
      }
    }
  };
  await Promise.all(Array.from({ length: Math.max(1, Math.min(workers, jobs.length)) }, worker));
  if (failures.length > 0) throw failures.reduce((first, failure) => (failure.index < first.index ? failure : first)).error;
  return results;
}

export const defaultWorkers = (jobCount) => Math.max(1, Math.min(os.availableParallelism(), jobCount));

// Returns the worker count (undefined when the flag is absent) or throws a one-sentence Error.
export function parseWorkers(raw) {
  if (raw === undefined) return undefined;
  const value = /^\d+$/.test(raw.trim()) ? Number(raw) : Number.NaN;
  if (!(Number.isSafeInteger(value) && value >= 1)) throw new Error("--workers must be a whole number of 1 or more, such as 4.");
  return value;
}
