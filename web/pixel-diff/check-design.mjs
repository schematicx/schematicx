// Compares the client against the design and fails when a state is above its limit. Without Chromium it fails, unless
// PIXEL_DIFF_ALLOW_SKIP=1 (a person's own machine only, never CI or the factory) lets it skip loudly.
// States on PORTED are compared against the old client's fixture page instead, by their scene and steps.
// Usage: node check-design.mjs [--reference <design html>] [--ported <old state,...>] [--old-states <state set .mjs>]
//   [--out <dir>]   (keeps the screenshots and the merged results.json there)
import { spawn } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { parseArgs } from "node:util";
import { fileURLToPath } from "node:url";
import { browserUnavailable, combinedDecision, loadStateSet, localLimits } from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));

// Matching states measure ≤0.0013%, a missing sidebar row 0.038%; off CI, localLimits adds the margin to CI's limit.
const MAX_MISMATCH = 0.02;

// Each limit is 1.5 (CI_MISMATCH_FACTOR) times the state's measure in CI, which reads higher than the build agents' machine.
const KNOWN_DRIFT = {
  // Its design also lacks the poller's second label (#93) until #151: 0.18% on arm64, 0.25% on x86_64.
  "work-items-empty": 0.5,
  // Until the old client becomes the design: the old Issues page's rows and filter row differ from Go's design (2.873%
  // in CI).
  "work-items-github-error": 4.31,
  // The old client's Work item page has its own not-found title, unlike Go's design (0.061% in CI).
  "work-item-not-found": 0.09,
  // The old client's Work item page opened from a floor's chip: its header, banner and Issue section differ from Go's
  // design (1.474% in CI).
  "work-item-from-overview": 2.21,
  // Until the factory editor's port: the same running-station chips on its map (0.023% in CI).
  "edit-saved": 0.035,
  // The old floor page draws #overview/factory=minimal, with its breadcrumb and cards, unlike Go's design (0.213% locally).
  "overview-empty": 0.32,
  // The old floor page draws #overview/factory=minimal/pending without Go's pending-edit note (0.382% locally).
  "edit-pending": 0.58,
  // A running agent's reply box says replies open once it asks, as Go queues none; the old client's "Write anytime"
  // promised a queue (0.083% in CI).
  "ticket-118-agent-review-2": 0.125,
};

// Limits for app.html's states only, for a name that is also on PORTED, whose old-client state keeps the normal limit.
const APP_ONLY_DRIFT = {
  // The old floor page draws Go's design's factory map with its own layout, cards and station panel (1.194% locally).
  "overview-station": 1.8,
  // The old floor page draws Go's design's factory map at 80% with its own layout and cards (0.601% locally).
  "overview-zoom": 0.91,
};

const limits = process.env.CI ? { maxMismatch: MAX_MISMATCH, perState: KNOWN_DRIFT } : localLimits(MAX_MISMATCH, KNOWN_DRIFT);
const appOnly = process.env.CI ? APP_ONLY_DRIFT : localLimits(MAX_MISMATCH, APP_ONLY_DRIFT).perState;

// Names of states in states/old-client.mjs whose screen has been ported from the old client.
const PORTED = [
  "frame-issues",
  "frame-overview",
  "frame-metrics",
  "overview-default",
  "overview-lift",
  "overview-station",
  "overview-station-bottom",
  "overview-zoom",
  "search",
  "search-number",
  "search-empty",
  "floor-bugs",
  "overview-core",
  "issues",
  "issues-need",
  "issues-failed",
  "issues-running",
  "issues-done",
  "issues-search",
  "issues-search-empty",
  "issues-status-menu",
  "issues-sort-menu",
  "issues-sort-number",
  "issues-running-agents",
  "issues-floor-menu",
  "issues-floor",
  "issues-station-menu",
  "issues-station",
  "inbox",
  "inbox-empty",
  "prs",
  "prs-merged",
  "prs-status-menu",
  "prs-floor-menu",
  "prs-sort-biggest",
  "prs-search-empty",
  "activity",
  "activity-24h",
  "activity-30d",
  "activity-90d",
  "activity-max",
  "activity-floor-menu",
  "activity-event-menu",
  "activity-period-menu",
  "activity-filtered",
  "activity-search",
  "activity-empty",
  "ticket-118",
  "ticket-140",
  "ticket-42",
  "ticket-39",
  "ticket-9-long-title",
  "ticket-51-long-title-cut",
  "ticket-127-done",
  "ticket-12-spawns-back",
  "ticket-118-back-building",
  "ticket-118-back-floor",
  "ticket-118-back-activity",
  "ticket-140-back-issues",
  "ticket-57-from-inbox",
  "ticket-118-agent-review-2",
  "ticket-118-agent-review-1",
  "ticket-118-agents",
  "ticket-118-agents-banner",
];

// Names on PORTED whose app.html state of the same name is a different screen (the factory map), so it is still compared
// against app.html until the old floor's station panel and zoom are ported.
const STILL_ON_APP = ["overview-station", "overview-zoom"];

const { values } = parseArgs({ options: { reference: { type: "string" }, ported: { type: "string" }, "old-states": { type: "string" }, out: { type: "string" } } });
const comparePath = path.join(here, "compare.mjs");
const refsDir = path.join(here, "..", "..", "design", "refs");
const reference = values.reference ?? path.join(refsDir, "app.html");
const oldClient = path.join(refsDir, "old-client.html");
const oldStates = values["old-states"] ?? path.join(here, "states", "old-client.mjs");
const ported = values.ported === undefined ? PORTED : values.ported.split(",").filter((name) => name !== "");

// Returns the exit code, or the parsed results.json when compare.mjs exited 0.
async function compare(args, out) {
  const child = spawn(process.execPath, [comparePath, ...args, "--out", out], { stdio: "inherit" });
  const [code, signal] = await new Promise((resolve, reject) => {
    child.on("error", reject);
    child.on("close", (exitCode, exitSignal) => resolve([exitCode, exitSignal]));
  });
  if (signal !== null) {
    console.error(`Pixel-diff design compare was killed by ${signal}.`);
    return { code: 1 };
  }
  if (code !== 0) return { code };
  return { results: JSON.parse(readFileSync(path.join(out, "results.json"), "utf8")) };
}

async function missingPorted() {
  if (ported.length === 0) return [];
  const { states } = await loadStateSet(oldStates);
  return ported.filter((name) => !states.some((state) => state.name === name));
}

async function check() {
  const missing = await missingPorted();
  if (missing.length > 0) {
    console.error(`The ported list names states the old client's state set ${path.basename(oldStates)} lacks: ${missing.join(", ")}.`);
    return 1;
  }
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
    const replaced = ported.filter((name) => !STILL_ON_APP.includes(name));
    const skip = replaced.length > 0 ? ["--skip", replaced.join(",")] : [];
    const design = await compare(["--reference", reference, ...skip], path.join(out, "design"));
    if (design.code !== undefined) return design.code;
    const results = [...design.results];
    let portedResults = [];
    if (ported.length > 0) {
      // The old client has a light theme too, so a ported state is compared in both; app.html is dark only.
      const old = await compare(["--reference", oldClient, "--states", oldStates, "--only", ported.join(","), "--theme", "both"], path.join(out, "ported"));
      if (old.code !== undefined) return old.code;
      portedResults = old.results;
      results.push(...portedResults);
    }
    writeFileSync(path.join(out, "results.json"), JSON.stringify(results, null, 1));
    const decision = combinedDecision(design.results, portedResults, limits.maxMismatch, limits.perState, appOnly);
    for (const line of decision.failures) console.error(line);
    return decision.code;
  } finally {
    if (values.out === undefined) rmSync(out, { recursive: true, force: true });
  }
}

process.exitCode = await check();
