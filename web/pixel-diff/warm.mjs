// Builds Vite's dependency cache once, so the parallel dev servers of `node --test` never race to build it.
import { readFileSync, rmSync, writeFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { startFixturesServer } from "../explore/lib.mjs";
import { browserUnavailable, compareFingerprints, readFingerprint, warmFailureMessage } from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const webDir = path.resolve(here, "..");
const metadataPath = path.join(webDir, "node_modules", ".vite", "deps", "_metadata.json");
const fingerprintPath = path.join(here, ".vite-deps-fingerprint.json");

const RENDER_LIMIT_MS = 30_000;
const SETTLE_MS = 2_000;
const SETTLE_LIMIT_MS = 60_000;
const POLL_MS = 250;

const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

// Undefined while the file is missing or half written.
function currentFingerprint() {
  try {
    return readFingerprint(readFileSync(metadataPath, "utf8"));
  } catch {
    return undefined;
  }
}

const unchanged = ({ added, removed, hashChanged }) => added.length === 0 && removed.length === 0 && !hashChanged;

// Vite keeps crawling after the page loads, so the metadata must stay the same for SETTLE_MS before it counts as done.
async function settledFingerprint() {
  const deadline = Date.now() + SETTLE_LIMIT_MS;
  let last;
  let since = Date.now();
  while (Date.now() < deadline) {
    const current = currentFingerprint();
    if (current && last && unchanged(compareFingerprints(last, current))) {
      if (Date.now() - since >= SETTLE_MS) return current;
    } else {
      last = current;
      since = Date.now();
    }
    await pause(POLL_MS);
  }
  throw new Error(`Pixel-diff warm-up: ${metadataPath} did not settle within ${SETTLE_LIMIT_MS / 1000} s.`);
}

async function warm() {
  const { chromium } = await import("playwright-core");
  let server;
  let browser;
  try {
    server = await startFixturesServer();
    browser = await chromium.launch();
    const page = await browser.newPage();
    const errors = [];
    const firstPageError = new Promise((resolve) => page.once("pageerror", resolve));
    page.on("pageerror", (error) => errors.push(error.message));
    page.on("console", (message) => {
      if (message.type() === "error") errors.push(message.text());
    });

    await page.goto(server.url);
    const rendered = await Promise.race([
      page
        .waitForFunction(() => (document.querySelector("#root")?.childElementCount ?? 0) > 0, null, { timeout: RENDER_LIMIT_MS })
        .then(
          () => true,
          () => false,
        ),
      firstPageError.then(() => false),
    ]);
    if (!rendered) {
      console.error(warmFailureMessage(errors, RENDER_LIMIT_MS / 1000));
      return 1;
    }

    const fingerprint = await settledFingerprint();
    writeFileSync(fingerprintPath, `${JSON.stringify(fingerprint, null, 2)}\n`);
    return 0;
  } finally {
    await browser?.close();
    await server?.stop();
  }
}

// A fingerprint left by an earlier run must never be compared against this run's cache.
rmSync(fingerprintPath, { force: true });
const reason = await browserUnavailable(here);
if (reason) {
  console.error(`\n!!! The pixel-diff warm-up did NOT run: ${reason}. !!!\n`);
  // In CI a skip would pass the check without testing anything, so it fails instead.
  if (process.env.CI) process.exitCode = 1;
} else process.exitCode = await warm();
