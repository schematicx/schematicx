// Builds the demo page into one file (npm run build:demo in web/) and opens it over file:// in every state of
// states/app.mjs, in dark and in light, each from its link on the page's list of states (#states). A state fails on a
// request for anything but the file itself or a data: URL (each is blocked), on a page error, on a step that cannot be played or when
// the state's `expect` test id is not shown after its steps.
// Without Chromium it fails, unless PIXEL_DIFF_ALLOW_SKIP=1 (a person's own machine only, never CI or the factory)
// lets it skip loudly.
// Usage: node check-demo-file.mjs [--file <path>] [--only <state,...>] [--workers <n>]
import { spawnSync } from "node:child_process";
import { existsSync, readdirSync } from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { parseArgs } from "node:util";
import { browserUnavailable, defaultWorkers, liveAddress, loadStateSet, openStatePage, parseWorkers, playSteps, runPool, SETTLE, START, STEP_WAIT_MS, stateStart } from "./lib.mjs";
import { startOf } from "./states/start.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const web = path.join(here, "..");
const DEMO_DIR = path.join(web, "dist-demo");
const DEMO_FILE = path.join(DEMO_DIR, "fixtures.html");
const THEMES = ["dark", "light"];

const withoutQuery = (url) => url.split(/[?#]/)[0];
const firstLine = (error) => String(error?.message ?? error).split("\n")[0];

// Wraps `browser` so that each new context blocks and records every request for anything but the file at `url` or a
// data: URL, and records every uncaught page error, from before its first page opens.
function guardedBrowser(browser, url, seen) {
  const isOwn = (request) => request.startsWith("data:") || withoutQuery(request) === withoutQuery(url);
  return {
    newContext: async (options) => {
      const context = await browser.newContext(options);
      context.on("weberror", (webError) => seen.errors.push(firstLine(webError.error())));
      await context.route("**/*", (route) => {
        const request = route.request().url();
        if (isOwn(request)) return route.continue();
        seen.requests.push(request);
        return route.abort("blockedbyclient");
      });
      return context;
    },
  };
}

// The first reason the state fails on the file, or undefined when it is reached cleanly.
async function stateProblem(browser, url, state, theme, targets) {
  const seen = { requests: [], errors: [] };
  let opened;
  try {
    opened = await openStatePage(guardedBrowser(browser, url, seen), url, {
      theme,
      scene: state.scene,
      world: "old",
      start: stateStart(state, START),
      watchErrors: true,
      showsAddress: true,
    });
    const { page, gotoAddress, gotoHash, waitForShown } = opened;
    // From its link on the page's own list, which must open where the state's steps go last, in the old world.
    const start = startOf(state.steps);
    await gotoHash("#states");
    const link = page.getByRole("list", { name: "States" }).getByRole("link", { name: state.name, exact: true });
    const linked = new URL(await link.getAttribute("href", { timeout: STEP_WAIT_MS }), page.url()).href;
    const expected = liveAddress(url, { scene: state.scene, world: "old", route: start.hash });
    if (linked !== expected) throw new Error(`its link on #states opens ${linked}, not ${expected}`);
    await gotoAddress(linked);
    await waitForShown();
    await playSteps(start.steps, (name, arg) => targets[name](page, "live", arg), gotoHash, waitForShown);
    await page.clock.runFor(state.settle ?? SETTLE);
    await page.getByTestId(state.expect).first().waitFor({ state: "visible", timeout: STEP_WAIT_MS }).catch((error) => {
      throw new Error(`its steps never showed ${state.expect}: ${firstLine(error)}`, { cause: error });
    });
  } catch (error) {
    seen.steps = firstLine(error);
  } finally {
    await opened?.context.close();
  }
  const [request] = seen.requests;
  if (request !== undefined) return `requested ${request}, which is neither the file nor a data: URL`;
  const [error] = seen.errors;
  if (error !== undefined) return `the page threw: ${error}`;
  return seen.steps;
}

// Each { theme, state } job's problem from `problemOf(state, theme)`, in the jobs' order, as FAIL lines. A job that
// throws counts as its error's first line, so the other states are still checked and reported.
export async function checkStates(jobs, workers, problemOf) {
  const problems = await runPool(jobs, workers, async ({ theme, state }) => {
    try {
      return await problemOf(state, theme);
    } catch (error) {
      return firstLine(error);
    }
  });
  return problems.flatMap((problem, index) => (problem === undefined ? [] : [`FAIL ${jobs[index].theme} ${jobs[index].state.name} ${problem}`]));
}

// Builds the demo file; returns why it failed, or undefined.
function buildDemo() {
  const built = spawnSync("npm", ["run", "build:demo"], { cwd: web, stdio: ["ignore", "inherit", "inherit"] });
  if (built.error) return `npm run build:demo could not start: ${built.error.message}`;
  if (built.status !== 0) return `npm run build:demo exited with ${built.status ?? built.signal}`;
  const files = readdirSync(DEMO_DIR);
  if (files.length !== 1 || files[0] !== path.basename(DEMO_FILE)) return `web/dist-demo holds ${files.join(", ")}, not only fixtures.html`;
  return undefined;
}

// Returns the exit code: 2 for a setup mistake, with one sentence through `log`.
export async function check(argv, { stateSet = path.join(here, "states", "app.mjs"), log = console.error } = {}) {
  let values;
  let workers;
  try {
    ({ values } = parseArgs({ args: argv, options: { file: { type: "string" }, only: { type: "string" }, workers: { type: "string" } } }));
    workers = parseWorkers(values.workers);
  } catch (error) {
    log(firstLine(error));
    return 2;
  }
  if (values.file !== undefined && !existsSync(values.file)) {
    log(`--file names ${values.file}, which does not exist.`);
    return 2;
  }
  const { states, targets } = await loadStateSet(stateSet);
  const names = states.map((state) => state.name);
  const only = values.only?.split(",");
  const unknownOnly = only?.filter((name) => !names.includes(name)) ?? [];
  if (unknownOnly.length > 0) {
    log(`--only names states the state set lacks: ${unknownOnly.join(", ")}.`);
    return 2;
  }
  const reason = await browserUnavailable(here);
  if (reason) {
    log(`\n!!! The demo file check did NOT run: ${reason}. !!!\n`);
    if (process.env.PIXEL_DIFF_ALLOW_SKIP !== "1") return 1;
    log("The skip was allowed by PIXEL_DIFF_ALLOW_SKIP=1.");
    return 0;
  }
  if (values.file === undefined) {
    const buildProblem = buildDemo();
    if (buildProblem) {
      log(`FAIL ${buildProblem}`);
      return 1;
    }
  }
  const url = pathToFileURL(path.resolve(values.file ?? DEMO_FILE)).href;
  const checked = states.filter((state) => !only || only.includes(state.name));
  const jobs = THEMES.flatMap((theme) => checked.map((state) => ({ theme, state })));
  const { chromium } = await import("playwright-core");
  let browser;
  let failures;
  try {
    browser = await chromium.launch();
    failures = await checkStates(jobs, workers ?? defaultWorkers(jobs.length), (state, theme) => stateProblem(browser, url, state, theme, targets));
  } finally {
    await browser?.close();
  }
  for (const line of failures) log(line);
  log(`Checked ${checked.length} ${checked.length === 1 ? "state" : "states"} in ${THEMES.join(" and ")} from ${url}: ${failures.length} failures.`);
  return failures.length > 0 ? 1 : 0;
}

if (import.meta.main) process.exitCode = await check(process.argv.slice(2));
