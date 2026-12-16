// Compares the client against the design and fails when a state is above MAX_MISMATCH; skips loudly without Chromium.
// Usage: node check-design.mjs [--reference <design html>]; CHECK_DESIGN_COMPARE replaces the path of compare.mjs.
import { spawn } from "node:child_process";
import path from "node:path";
import { parseArgs } from "node:util";
import { fileURLToPath } from "node:url";
import { browserUnavailable } from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));

// Baseline max is 0.176% (work-items-empty); a 1px red border on .bar raises that state to 0.264%.
const MAX_MISMATCH = 0.2;

const { values } = parseArgs({ options: { reference: { type: "string" } } });
const comparePath = process.env.CHECK_DESIGN_COMPARE ?? path.join(here, "compare.mjs");
const reference = values.reference ?? path.join(here, "..", "..", "design", "refs", "app.html");

async function check() {
  const reason = await browserUnavailable(here);
  if (reason) {
    console.error(`\n!!! The pixel-diff design compare did NOT run: ${reason}. !!!\n`);
    return 0;
  }
  const compare = spawn(process.execPath, [comparePath, "--reference", reference, "--max-mismatch", String(MAX_MISMATCH)], {
    stdio: "inherit",
  });
  const [code, signal] = await new Promise((resolve, reject) => {
    compare.on("error", reject);
    compare.on("close", (exitCode, exitSignal) => resolve([exitCode, exitSignal]));
  });
  if (signal !== null) {
    console.error(`Pixel-diff design compare was killed by ${signal}.`);
    return 1;
  }
  return code;
}

process.exitCode = await check();
