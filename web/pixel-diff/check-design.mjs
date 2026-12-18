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

// Matching states measure ≤0.0013%, a missing sidebar row 0.038%; off CI, localLimits adds the margin to CI's limit.
const MAX_MISMATCH = 0.02;

// work-items-empty's design lacks the poller's second label (#93) until #151: 0.18% on arm64, 0.25% on x86_64.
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
