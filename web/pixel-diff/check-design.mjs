// Compares the client against the design and fails when a state is above its limit. Without Chromium it fails, unless
// PIXEL_DIFF_ALLOW_SKIP=1 (a person's own machine only, never CI or the factory) lets it skip loudly.
// Every state of the reference's state set is compared in dark and in light.
// Usage: node check-design.mjs [--reference <design html>] [--out <dir>]   (keeps the screenshots and results.json there)
//   [--workers <n>]   (states compared at once; compare.mjs's default without it)
import { spawn } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { parseArgs } from "node:util";
import { fileURLToPath } from "node:url";
import { browserUnavailable, exitDecision, localLimits } from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));

// Matching states measure ≤0.0013%, a missing sidebar row 0.038%; off CI, localLimits adds the margin to CI's limit.
export const MAX_MISMATCH = 0.02;

// Each limit is 1.5 (CI_MISMATCH_FACTOR) times the state's measure in CI, which reads higher than the build agents' machine.
export const KNOWN_DRIFT = {
  // A running agent's reply box says replies open once it asks, as Go queues none; the old client's "Write anytime"
  // promised a queue (0.083% in CI).
  "ticket-118-agent-review-2": 0.125,
  // The Inbox says what a merge waits for, "Merge · Waiting for you to merge PR #58", where the design's sample line
  // reads "Merge · Review approved PR #58" (dark 0.084%, light 0.091% locally); the picker states show the same rows.
  inbox: 0.2,
  "inbox-ask-menu": 0.2,
  "inbox-ask-merge": 0.2,
  "inbox-floor-menu": 0.2,
  // Go's definition format has no role key and no spec_pr_merged wait, so the edit map's card lines lack "spec",
  // "review" and "merge" and Spec review waits for pr_merged (0.069% locally).
  edit: 0.11,
  "edit-layout-moved": 0.15,
  "edit-line-selected": 0.15,
  "edit-line-shaped": 0.15,
  // Go's format has no label, role or workspace key: the panel shows model and provider rows instead, one row fewer
  // (0.603% locally).
  "edit-connect": 1.24,
  // As edit-connect, and Go's loader finds only the added station's missing next ("required key is missing"), with no
  // unreachable or time_limit_minutes rule, so 1 error shows instead of 3 (0.754% locally).
  "edit-added": 1.6,
  // Go's format has no label, role or workspace key and its wait is pr_merged, not spec_pr_merged: the spec_review
  // panel lacks the label row and the cards their role (0.135% locally).
  "edit-wait": 0.3,
  // Go's end is no station file: its panel has no path, label or terminal row and no Delete station (0.168% on the
  // build agents' machine).
  "edit-terminal": 0.35,
  // As edit-wait, and an agent's panel shows model and provider for role and workspace, and time_limit for
  // time_limit_minutes (review 0.549%, triage 0.401%, prompt 0.609%, all tools 0.525% locally).
  "edit-station": 1.2,
  // Its starts_on also has one issue label, with no add-label field or "+ issue label" link.
  "edit-triage": 0.88,
  "edit-prompt": 1.28,
  "edit-all-tools": 1.13,
  // The raw text has no role, workspace or time_limit_minutes and lists tools first (0.288% on the build agents'
  // machine).
  "edit-raw": 0.62,
  // Go's engine check runs, unlike the old fixture's, and its loader finds only the added station's missing next, so the
  // menu lacks "The engine check did not run" and 2 of 3 errors; the light theme's shadow follows the shorter menu
  // (dark 0.452%, light 1.738% locally).
  "edit-problems": 2.83,
  // As edit-station, and Go's engine check runs, so no "engine check did not run" note shows (0.603% on the build agents'
  // machine).
  "edit-change": 1.3,
  // Go's minimal is the valid triage, build, review, merge chain with no draft problems; the old fixture's held review
  // and build only, with 6 errors. Its panel is edit-station's (1.089% locally).
  "edit-minimal": 2.13,
};

// The run's exit code and FAIL lines: CI's limits on CI, and off CI the local ones, which are lower by its margin.
export function designDecision(results, { ci = Boolean(process.env.CI) } = {}) {
  const limits = ci ? { maxMismatch: MAX_MISMATCH, perState: KNOWN_DRIFT } : localLimits(MAX_MISMATCH, KNOWN_DRIFT);
  return exitDecision(results, limits.maxMismatch, limits.perState);
}

// compare.mjs prints the FAIL line of each state with an error and exits 1 for it, so only the measured states are judged
// here, each against its own limit. `compareCode` is compare.mjs's exit code, 0 or 1.
export function measuredDecision(compareCode, results, options) {
  const measured = designDecision(
    results.filter((r) => r.error === undefined),
    options,
  );
  return { code: Math.max(compareCode, measured.code), failures: measured.failures };
}

const comparePath = path.join(here, "compare.mjs");

// Returns the exit code, with the parsed results.json when compare.mjs wrote one, which it does when it exits 0 or 1.
async function compare(args, out) {
  const resultsPath = path.join(out, "results.json");
  rmSync(resultsPath, { force: true });
  const child = spawn(process.execPath, [comparePath, ...args, "--out", out], { stdio: "inherit" });
  const [code, signal] = await new Promise((resolve, reject) => {
    child.on("error", reject);
    child.on("close", (exitCode, exitSignal) => resolve([exitCode, exitSignal]));
  });
  if (signal !== null) {
    console.error(`Pixel-diff design compare was killed by ${signal}.`);
    return { code: 1 };
  }
  if ((code !== 0 && code !== 1) || !existsSync(resultsPath)) return { code: code === 0 ? 1 : code };
  return { code, results: JSON.parse(readFileSync(resultsPath, "utf8")) };
}

async function check(argv) {
  let values;
  try {
    ({ values } = parseArgs({ args: argv, options: { reference: { type: "string" }, out: { type: "string" }, workers: { type: "string" } } }));
  } catch (error) {
    console.error(error.message.split("\n")[0]);
    return 2;
  }
  const reference = values.reference ?? path.join(here, "..", "..", "design", "refs", "app.html");
  const reason = await browserUnavailable(here);
  if (reason) {
    console.error(`\n!!! The pixel-diff design compare did NOT run: ${reason}. !!!\n`);
    if (process.env.PIXEL_DIFF_ALLOW_SKIP !== "1") return 1;
    console.error("The skip was allowed by PIXEL_DIFF_ALLOW_SKIP=1.");
    return 0;
  }
  if (values.out !== undefined) mkdirSync(values.out, { recursive: true });
  const out = values.out ?? mkdtempSync(path.join(tmpdir(), "pixel-diff-check-design-"));
  try {
    const workers = values.workers === undefined ? [] : ["--workers", values.workers];
    const run = await compare(["--reference", reference, "--theme", "both", ...workers], out);
    if (run.results === undefined) return run.code;
    const decision = measuredDecision(run.code, run.results);
    for (const line of decision.failures) console.error(line);
    return decision.code;
  } finally {
    if (values.out === undefined) rmSync(out, { recursive: true, force: true });
  }
}

if (import.meta.main) process.exitCode = await check(process.argv.slice(2));
