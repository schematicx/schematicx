// Compares the client against the design and fails when a state is above its limit. Without Chromium it fails, unless
// PIXEL_DIFF_ALLOW_SKIP=1 (a person's own machine only, never CI or the factory) lets it skip loudly.
// Usage: node check-design.mjs [--reference <design html>]
import { spawn } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { parseArgs } from "node:util";
import { fileURLToPath } from "node:url";
import { browserUnavailable, exitDecision, localLimits } from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));

// The limit CI holds the states to. They match at most 0.0013% (the rest is anti-aliasing), while a design missing
// one sidebar row measures 0.038% and a 1px outline 0.18%, so 0.02% catches both with room either side.
// Off CI (no CI variable) every limit is divided by CI_MISMATCH_FACTOR (1.5, in lib.mjs), a margin proportional to the
// limit: rendering here and on CI may still differ, and the largest gaps measured were ×1.34 (dark work-items, 0.038%
// here, 0.051% on CI) and ×1.39 (work-items-empty, 0.18% vs 0.25%), both with CI on x86_64. So 0.02% is 0.013% here and
// 0.5% is 0.33%: a state CI rejects fails here first.
const MAX_MISMATCH = 0.02;

// States whose design is known to lag the client, each until its issue updates the design. work-items-empty shows the
// two labels the poller needs (#93) where the design still shows one: 0.18% here (0.25% when CI ran on x86_64).
// Remove with #151.
const KNOWN_DRIFT = { "work-items-empty": 0.5 };

const limits = process.env.CI ? { maxMismatch: MAX_MISMATCH, perState: KNOWN_DRIFT } : localLimits(MAX_MISMATCH, KNOWN_DRIFT);

const { values } = parseArgs({ options: { reference: { type: "string" } } });
const comparePath = path.join(here, "compare.mjs");
const reference = values.reference ?? path.join(here, "..", "..", "design", "refs", "app.html");

async function check() {
  const reason = await browserUnavailable(here);
  if (reason) {
    console.error(`\n!!! The pixel-diff design compare did NOT run: ${reason}. !!!\n`);
    if (process.env.PIXEL_DIFF_ALLOW_SKIP !== "1") return 1;
    console.error("The skip was allowed by PIXEL_DIFF_ALLOW_SKIP=1.");
    return 0;
  }
  const out = mkdtempSync(path.join(tmpdir(), "pixel-diff-check-design-"));
  try {
    const compare = spawn(process.execPath, [comparePath, "--reference", reference, "--out", out], { stdio: "inherit" });
    const [code, signal] = await new Promise((resolve, reject) => {
      compare.on("error", reject);
      compare.on("close", (exitCode, exitSignal) => resolve([exitCode, exitSignal]));
    });
    if (signal !== null) {
      console.error(`Pixel-diff design compare was killed by ${signal}.`);
      return 1;
    }
    if (code !== 0) return code;
    const results = JSON.parse(readFileSync(path.join(out, "results.json"), "utf8"));
    const decision = exitDecision(results, limits.maxMismatch, limits.perState);
    for (const line of decision.failures) console.error(line);
    return decision.code;
  } finally {
    rmSync(out, { recursive: true, force: true });
  }
}

process.exitCode = await check();
