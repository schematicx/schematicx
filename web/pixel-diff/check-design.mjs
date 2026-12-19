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
  // The old floor page draws #overview/factory=minimal, with its breadcrumb and cards, unlike Go's design (0.234% in CI).
  "overview-empty": 0.35,
  // A running agent's reply box says replies open once it asks, as Go queues none; the old client's "Write anytime"
  // promised a queue (0.083% in CI).
  "ticket-118-agent-review-2": 0.125,
  // The old floor page draws Full's map with its own card sizes and places under the Saved banner, unlike Go's design
  // (1.305% on the build agents' machine).
  "edit-saved": 1.96,
  // Go's definition format has no role key and no spec_pr_merged wait, so the edit map's card lines lack "spec",
  // "review" and "merge" and Spec review waits for pr_merged (0.069% on the build agents' machine).
  edit: 0.11,
  "edit-layout-moved": 0.11,
  "edit-line-selected": 0.11,
  "edit-line-shaped": 0.11,
  // Go's format has no label, role or workspace key: the panel shows model and provider rows instead, one row fewer
  // (0.603% on the build agents' machine).
  "edit-connect": 0.91,
  // As edit-connect, and Go's loader finds only the added station's missing next ("required key is missing"), with no
  // unreachable or time_limit_minutes rule, so 1 error shows instead of 3 (0.754% on the build agents' machine).
  "edit-added": 1.14,
  // Go's format has no label, role or workspace key and its wait is pr_merged, not spec_pr_merged: the spec_review
  // panel lacks the label row and the cards their role (0.135% on the build agents' machine).
  "edit-wait": 0.21,
  // Go's end is no station file: its panel has no path, label or terminal row and no Delete station (0.168% on the
  // build agents' machine).
  "edit-terminal": 0.26,
  // As edit-wait, and an agent's panel shows model and provider for role and workspace, and time_limit for
  // time_limit_minutes (review 0.549%, triage 0.401%, prompt 0.609%, all tools 0.525% on the build agents' machine).
  "edit-station": 0.83,
  // Its starts_on also has one issue label, with no add-label field or "+ issue label" link.
  "edit-triage": 0.61,
  "edit-prompt": 0.92,
  "edit-all-tools": 0.79,
  // The raw text has no role, workspace or time_limit_minutes and lists tools first (0.288% on the build agents'
  // machine).
  "edit-raw": 0.44,
  // Go's engine check runs, unlike the old fixture's, and its loader finds only the added station's missing next, so the
  // menu lacks "The engine check did not run" and 2 of 3 errors; the light theme's shadow follows the shorter menu
  // (dark 0.452%, light 1.738% on the build agents' machine).
  "edit-problems": 2.61,
  // As edit-station, and Go's engine check runs, so no "engine check did not run" note shows (0.603% on the build agents'
  // machine).
  "edit-change": 0.91,
  // Go's minimal is the valid triage, build, review, merge chain with no draft problems; the old fixture's held review
  // and build only, with 6 errors. Its panel is edit-station's (1.089% on the build agents' machine).
  "edit-minimal": 1.64,
};

const limits = process.env.CI ? { maxMismatch: MAX_MISMATCH, perState: KNOWN_DRIFT } : localLimits(MAX_MISMATCH, KNOWN_DRIFT);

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
  "overview-core-station",
  "overview-core-zoom",
  "overview-layout",
  "held-overview",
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
  "edit",
  "edit-layout-moved",
  "edit-line-selected",
  "edit-line-shaped",
  "edit-connect",
  "edit-added",
  "edit-wait",
  "edit-terminal",
  "edit-station",
  "edit-triage",
  "edit-prompt",
  "edit-raw",
  "edit-all-tools",
  "edit-problems",
  "edit-change",
  "edit-pending",
  "edit-minimal",
  "metrics",
  "metrics-7d",
  "metrics-30d",
  "metrics-period-menu",
  "metrics-range-menu",
  "metrics-calendar-month",
  "metrics-calendar-start",
  "metrics-floor-menu",
  "metrics-station-menu",
  "metrics-station",
  "metrics-log",
  "metrics-small-hidden",
  "metrics-hover",
  "metrics-hover-small",
  "metrics-line-weighted-median",
  "metrics-line-off",
  "metrics-window-7",
  "metrics-line-menu",
  "metrics-filtered",
  "metrics-empty",
];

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
    const skip = ported.length > 0 ? ["--skip", ported.join(",")] : [];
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
    const decision = combinedDecision(design.results, portedResults, limits.maxMismatch, limits.perState);
    for (const line of decision.failures) console.error(line);
    return decision.code;
  } finally {
    if (values.out === undefined) rmSync(out, { recursive: true, force: true });
  }
}

process.exitCode = await check();
