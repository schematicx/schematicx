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
import { browserUnavailable, exitDecision, loadStateSet, localLimits } from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));

// Matching states measure ≤0.0013%, a missing sidebar row 0.038%; off CI, localLimits adds the margin to CI's limit.
const MAX_MISMATCH = 0.02;

// Each limit is 1.5 (CI_MISMATCH_FACTOR) times the state's measure on the build agents' machine, so CI passes it too.
const KNOWN_DRIFT = {
  // Until the sign-in page's port: the old styles and fontsource's Geist set its text.
  "token": 0.1,
  "token-wrong": 0.13,
  "token-locked": 0.18,
  "token-offline": 0.18,
  // Until the Work items page's port: the old styles and fontsource's Geist set its text.
  "work-items": 1.14,
  // Its design also lacks the poller's second label (#93) until #151: 0.18% on arm64, 0.25% on x86_64.
  "work-items-empty": 0.5,
  "work-items-github-error": 1.37,
  "work-items-search": 0.13,
  "work-items-search-empty": 0.08,
  // Until the Work item page's port: the old styles and fontsource's Geist set its text.
  "work-item-running": 0.55,
  "work-item-done": 0.58,
  "work-item-failed": 0.61,
  "work-item-not-found": 0.2,
  "work-item-running-chat": 1.22,
  "work-item-done-chat": 1.0,
  "work-item-failed-chat": 1.64,
  "work-item-long-output": 1.2,
  "offline-banner": 1.38,
  // Until the Overview page's port: the old styles and fontsource's Geist set its text.
  "overview": 0.18,
  "overview-station": 0.28,
  "overview-zoom": 0.17,
  "overview-empty": 0.08,
  // Until the Work item page's port: the old styles and fontsource's Geist set its text.
  "work-item-from-overview": 0.55,
  // Until the factory editor's port: the old styles and fontsource's Geist set its text.
  "edit": 0.24,
  "edit-layout-moved": 0.25,
  "edit-line-selected": 0.26,
  "edit-line-shaped": 0.27,
  "edit-prompt": 0.44,
  "edit-raw": 0.65,
  "edit-problems": 0.99,
  "edit-station": 0.44,
  "edit-triage": 0.43,
  "edit-wait": 0.35,
  "edit-all-tools": 0.43,
  "edit-connect": 0.9,
  "edit-change": 0.41,
  "edit-pending": 0.28,
  "edit-minimal": 0.35,
  "edit-saved": 0.41,
  "edit-added": 0.59,
  // Until the Metrics page's port: fontsource's Geist replaces the design's static Geist build in its text and plot.
  "metrics": 1.24,
  "metrics-7d": 1.16,
  "metrics-30d": 1.47,
  "metrics-period-menu": 1.21,
  "metrics-range-menu": 1.04,
  "metrics-calendar-month": 1.21,
  "metrics-calendar-start": 1.2,
  "metrics-factory-menu": 1.05,
  "metrics-station-menu": 1.26,
  "metrics-station": 1.17,
  "metrics-log": 1.24,
  "metrics-small-hidden": 1.11,
  "metrics-hover": 1.34,
  "metrics-hover-small": 1.56,
  "metrics-line-weighted-median": 1.25,
  "metrics-line-off": 0.93,
  "metrics-window-7": 1.23,
  "metrics-line-menu": 1.37,
  "metrics-filtered": 1.09,
  "metrics-empty": 0.49,
};

const limits = process.env.CI ? { maxMismatch: MAX_MISMATCH, perState: KNOWN_DRIFT } : localLimits(MAX_MISMATCH, KNOWN_DRIFT);

// Names of states in states/old-client.mjs whose screen has been ported from the old client.
const PORTED = [];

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
    if (ported.length > 0) {
      const old = await compare(["--reference", oldClient, "--states", oldStates, "--only", ported.join(",")], path.join(out, "ported"));
      if (old.code !== undefined) return old.code;
      results.push(...old.results);
    }
    writeFileSync(path.join(out, "results.json"), JSON.stringify(results, null, 1));
    const decision = exitDecision(results, limits.maxMismatch, limits.perState);
    for (const line of decision.failures) console.error(line);
    return decision.code;
  } finally {
    if (values.out === undefined) rmSync(out, { recursive: true, force: true });
  }
}

process.exitCode = await check();
