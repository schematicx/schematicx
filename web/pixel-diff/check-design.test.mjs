import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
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

describe("check-design with Chromium", { skip: reason ? `pixel-diff tests did NOT run: ${reason}` : false }, () => {
  test("Given a reference file that does not exist When running check-design Then it exits with the compare's setup-error code 2", async () => {
    // Given
    const reference = path.join(here, "no-such-design.html");

    // When
    const result = await runCheckDesign(["--reference", reference]);

    // Then
    assert.equal(result.code, 2, result.stderr);
  });
});
