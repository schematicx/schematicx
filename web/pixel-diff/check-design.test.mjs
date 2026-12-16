import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { browserUnavailable } from "./lib.mjs";

const run = promisify(execFile);
const here = path.dirname(fileURLToPath(import.meta.url));

const reason = await browserUnavailable(here);
if (reason) console.error(`\n!!! The check-design browser test did NOT run: ${reason}. !!!\n`);

const runCheckDesign = async (args = [], env = {}) => {
  try {
    const { stdout, stderr } = await run(process.execPath, [path.join(here, "check-design.mjs"), ...args], {
      env: { ...process.env, ...env },
      maxBuffer: 64 * 1024 * 1024,
    });
    return { code: 0, stdout, stderr };
  } catch (error) {
    return { code: error.code, stdout: error.stdout, stderr: error.stderr };
  }
};

describe("check-design without Chromium", () => {
  let empty;

  before(() => {
    empty = mkdtempSync(path.join(tmpdir(), "pixel-diff-check-design-"));
  });

  after(() => rmSync(empty, { recursive: true, force: true }));

  test("Given no Chromium for playwright-core When running check-design Then it exits 0 and says loudly the compare did not run", async () => {
    // Given
    const env = { PLAYWRIGHT_BROWSERS_PATH: empty, HOME: empty };

    // When
    const result = await runCheckDesign([], env);

    // Then
    assert.equal(result.code, 0, result.stderr);
    assert.ok(result.stderr.includes("design compare did NOT run"), result.stderr);
  });
});

// node --test runs files in parallel and Vite allows one dev server per project, so a stub stands in for compare.mjs.
describe("check-design running a stub compare", { skip: reason ? `pixel-diff tests did NOT run: ${reason}` : false }, () => {
  let dir;

  const stubCompare = (body) => {
    const file = path.join(dir, `compare-${Math.random().toString(36).slice(2)}.mjs`);
    writeFileSync(file, body);
    return file;
  };

  before(() => {
    dir = mkdtempSync(path.join(tmpdir(), "pixel-diff-check-design-stub-"));
  });

  after(() => rmSync(dir, { recursive: true, force: true }));

  test("Given a compare that reports a state above the limit When running check-design Then it exits with the compare's code", async () => {
    // Given
    const compare = stubCompare(`console.error("FAIL dark other 12%"); process.exit(1);`);

    // When
    const result = await runCheckDesign([], { CHECK_DESIGN_COMPARE: compare });

    // Then
    assert.equal(result.code, 1, result.stderr);
    assert.match(result.stderr, /^FAIL dark other 12%$/m);
  });

  test("Given a compare that rejects its arguments When running check-design Then it exits non-zero", async () => {
    // Given
    const compare = stubCompare(`process.exit(2);`);

    // When
    const result = await runCheckDesign([], { CHECK_DESIGN_COMPARE: compare });

    // Then
    assert.equal(result.code, 2, result.stderr);
  });

  test("Given a compare that is killed by a signal When running check-design Then it exits non-zero", async () => {
    // Given
    const compare = stubCompare(`process.kill(process.pid, "SIGKILL");`);

    // When
    const result = await runCheckDesign([], { CHECK_DESIGN_COMPARE: compare });

    // Then
    assert.notEqual(result.code, 0, result.stderr);
    assert.match(result.stderr, /killed by SIGKILL/);
  });

  test("Given a reference argument When running check-design Then the compare gets it with the mismatch limit", async () => {
    // Given
    const compare = stubCompare(`console.log(JSON.stringify(process.argv.slice(2)));`);
    const reference = path.join(dir, "design.html");

    // When
    const result = await runCheckDesign(["--reference", reference], { CHECK_DESIGN_COMPARE: compare });

    // Then
    assert.equal(result.code, 0, result.stderr);
    const args = JSON.parse(result.stdout);
    assert.equal(args[args.indexOf("--reference") + 1], reference);
    assert.ok(Number(args[args.indexOf("--max-mismatch") + 1]) > 0, result.stdout);
  });
});
