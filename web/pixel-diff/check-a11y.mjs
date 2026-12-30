// Runs axe on the live client in every state of states/app.mjs, in dark and in light, and fails on a violation of
// impact serious or critical. Without Chromium it fails, unless PIXEL_DIFF_ALLOW_SKIP=1 (a person's own machine only,
// never CI or the factory) lets it skip loudly. Only the live client is checked, never the design reference.
// Usage: node check-a11y.mjs [--only <state,...>] [--port <n>] [--workers <n>]
import path from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";
import { freePort, startFixturesServer } from "../explore/lib.mjs";
import {
  browserUnavailable,
  choosePort,
  defaultWorkers,
  loadStateSet,
  openStatePage,
  parseWorkers,
  playSteps,
  runPool,
  SETTLE,
  START,
  stateStart,
} from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));

// Nodes axe may flag without failing the check: { rule, target, states?, reason }. `target` is the node's axe target
// selector, matched exactly, and `states` limits the entry to those states. There is no way to exclude a whole rule.
export const A11Y_EXCLUSIONS = [];

const FAILING_IMPACTS = new Set(["serious", "critical"]);
const THEMES = ["dark", "light"];

// axe gives a node's target as a list of selectors, one per frame or shadow root on the way to it.
export const targetText = (target) => target.flat().join(" ");

const isText = (value) => typeof value === "string" && value !== "";

// The first problem with the exclusions as one sentence, or undefined when every entry is sound.
export function exclusionProblem(exclusions, stateNames) {
  for (const [index, entry] of exclusions.entries()) {
    const at = `A11Y_EXCLUSIONS entry ${index}${isText(entry?.rule) ? ` (${entry.rule})` : ""}`;
    if (!isText(entry?.rule)) return `${at} needs the rule id it excludes.`;
    if (!isText(entry.target)) return `${at} needs the node's target selector, as a whole rule cannot be excluded.`;
    if (!isText(entry.reason)) return `${at} needs a one-line reason.`;
    if (entry.states === undefined) continue;
    if (!Array.isArray(entry.states)) return `${at} has states that are not an array of state names.`;
    const unknown = entry.states.filter((name) => !stateNames.includes(name));
    if (unknown.length > 0) return `${at} names states the state set lacks: ${unknown.join(", ")}.`;
  }
  return undefined;
}

const excluded = (exclusions, { state, rule, target }) =>
  exclusions.some((entry) => entry.rule === rule && entry.target === target && (entry.states === undefined || entry.states.includes(state)));

// `results` holds each checked page's axe violations as { state, theme, violations }, or { state, theme, error } for a
// page that could not be checked. A node counts by its own impact, or its rule's when axe gives it none.
export function a11yDecision(results, exclusions) {
  const failures = [];
  for (const { state, theme, violations, error } of results) {
    if (error !== undefined) {
      failures.push(`FAIL ${theme} ${state} ${error}`);
      continue;
    }
    for (const violation of violations)
      for (const node of violation.nodes) {
        if (!FAILING_IMPACTS.has(node.impact ?? violation.impact)) continue;
        const target = targetText(node.target);
        if (excluded(exclusions, { state, rule: violation.id, target })) continue;
        failures.push(`FAIL ${theme} ${state} ${violation.id} ${target} ${violation.helpUrl}`);
      }
  }
  return { code: failures.length > 0 ? 1 : 0, failures };
}

// The page's axe violations, of every impact.
export async function axeViolations(page) {
  const { default: AxeBuilder } = await import("@axe-core/playwright");
  const { violations } = await new AxeBuilder({ page }).analyze();
  return violations;
}

async function pageViolations(browser, url, state, theme, targets) {
  const { context, page, gotoHash, waitForShown, waitForScreen } = await openStatePage(browser, url, {
    theme,
    scene: state.scene,
    world: "old",
    start: stateStart(state, START),
    watchErrors: true,
    showsAddress: true,
  });
  try {
    await playSteps(state.steps, (name, arg) => targets[name](page, "live", arg), gotoHash, waitForShown);
    await page.clock.runFor(state.settle ?? SETTLE);
    await waitForScreen(state.expect);
    // axe waits on the page's timers, which never fire on a paused clock.
    await page.clock.resume();
    return await axeViolations(page);
  } finally {
    await context.close();
  }
}

// Each { theme, state } job's violations from `violationsOf(state, theme)`, in the jobs' order. A job that throws gives
// its error's first line, so the other states are still checked and reported.
export const checkStates = (jobs, workers, violationsOf) =>
  runPool(jobs, workers, async ({ theme, state }) => {
    try {
      return { state: state.name, theme, violations: await violationsOf(state, theme) };
    } catch (error) {
      return { state: state.name, theme, error: String(error?.message ?? error).split("\n")[0] };
    }
  });

// Returns the exit code: 2 for a setup mistake, with one sentence on stderr.
export async function check(argv, { exclusions = A11Y_EXCLUSIONS } = {}) {
  let values;
  let workers;
  try {
    ({ values } = parseArgs({ args: argv, options: { only: { type: "string" }, port: { type: "string" }, workers: { type: "string" } } }));
    workers = parseWorkers(values.workers);
  } catch (error) {
    console.error(error.message.split("\n")[0]);
    return 2;
  }
  const { states, targets } = await loadStateSet(path.join(here, "states", "app.mjs"));
  const names = states.map((state) => state.name);
  const problem = exclusionProblem(exclusions, names);
  if (problem) {
    console.error(problem);
    return 2;
  }
  const only = values.only?.split(",");
  const unknownOnly = only?.filter((name) => !names.includes(name)) ?? [];
  if (unknownOnly.length > 0) {
    console.error(`--only names states the state set lacks: ${unknownOnly.join(", ")}.`);
    return 2;
  }
  const reason = await browserUnavailable(here);
  if (reason) {
    console.error(`\n!!! The pixel-diff accessibility check did NOT run: ${reason}. !!!\n`);
    if (process.env.PIXEL_DIFF_ALLOW_SKIP !== "1") return 1;
    console.error("The skip was allowed by PIXEL_DIFF_ALLOW_SKIP=1.");
    return 0;
  }
  const checked = states.filter((state) => !only || only.includes(state.name));
  const { chromium } = await import("playwright-core");
  const port = await choosePort(values.port, freePort);
  let browser;
  let server;
  const jobs = THEMES.flatMap((theme) => checked.map((state) => ({ theme, state })));
  let results;
  try {
    browser = await chromium.launch();
    server = await startFixturesServer(port);
    const warm = await openStatePage(browser, server.url, { theme: "dark", watchErrors: true });
    await warm.context.close();
    results = await checkStates(jobs, workers ?? defaultWorkers(jobs.length), (state, theme) => pageViolations(browser, server.url, state, theme, targets));
  } finally {
    await browser?.close();
    await server?.stop();
  }
  const decision = a11yDecision(results, exclusions);
  for (const line of decision.failures) console.error(line);
  console.error(`Checked ${checked.length} ${checked.length === 1 ? "state" : "states"} in ${THEMES.join(" and ")}: ${decision.failures.length} failures (serious or critical violations, or states that could not be checked).`);
  return decision.code;
}

if (import.meta.main) process.exitCode = await check(process.argv.slice(2));
