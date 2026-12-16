// Proves the dev servers of `node --test` did not re-bundle Vite's dependency cache after the warm-up recorded it.
import { existsSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { browserUnavailable, cacheCheckReport, compareFingerprints, readFingerprint } from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const metadataPath = path.join(here, "..", "node_modules", ".vite", "deps", "_metadata.json");
const fingerprintPath = path.join(here, ".vite-deps-fingerprint.json");

async function check() {
  const reason = await browserUnavailable(here);
  if (reason) {
    console.error(`\n!!! The pixel-diff cache check did NOT run: ${reason}. !!!\n`);
    return 0;
  }
  if (!existsSync(fingerprintPath)) {
    console.error(`Pixel-diff cache check: ${fingerprintPath} is missing, so the warm-up did not record the cache.`);
    return 1;
  }
  if (!existsSync(metadataPath)) {
    console.error(`Pixel-diff cache check: ${metadataPath} is missing after the tests.`);
    return 1;
  }
  const before = JSON.parse(readFileSync(fingerprintPath, "utf8"));
  const after = readFingerprint(readFileSync(metadataPath, "utf8"));
  const report = cacheCheckReport(compareFingerprints(before, after));
  (report.code === 0 ? console.log : console.error)(report.lines.join("\n"));
  return report.code;
}

process.exitCode = await check();
