import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { browserUnavailable } from "./lib.mjs";

const run = promisify(execFile);
const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, "..", "..");

const reason = await browserUnavailable(here);
if (reason) console.error(`\n!!! The pixel-diff worker tests did NOT run: ${reason}. !!!\n`);

describe("compare on several workers", { skip: reason ? `pixel-diff tests did NOT run: ${reason}` : false }, () => {
  const appReference = path.join(repoRoot, "design", "refs", "app.html");
  const name = `00-stub-broken-${process.pid}`;
  const designFile = path.join(repoRoot, "design", `${name}.html`);
  const stateSetFile = path.join(here, "states", `${name}.mjs`);
  let out;

  const compareRun = async (args) => {
    const dir = mkdtempSync(path.join(out, "run-"));
    const result = await run(process.execPath, [path.join(here, "compare.mjs"), "--out", dir, ...args], { maxBuffer: 64 * 1024 * 1024 }).then(
      ({ stderr }) => ({ code: 0, stderr }),
      (error) => ({ code: error.code, stderr: error.stderr }),
    );
    return { ...result, results: existsSync(path.join(dir, "results.json")) ? JSON.parse(readFileSync(path.join(dir, "results.json"), "utf8")) : undefined };
  };

  before(() => {
    out = mkdtempSync(path.join(tmpdir(), "pixel-diff-workers-"));
    writeFileSync(designFile, `<!doctype html><body style="margin:0;background:#336699"><div id="root"><i></i></div></body>`);
    writeFileSync(
      stateSetFile,
      `export const targets = { broken: () => { throw new Error("the broken target has no element"); } };
export default [
  { name: "first", route: "#first", expect: "stub", steps: [{ goto: "#first" }] },
  { name: "broken", route: "#broken", expect: "stub", steps: [{ click: "broken" }] },
  { name: "third", route: "#third", expect: "stub", steps: [{ goto: "#third" }] },
];`,
    );
  });

  after(() => {
    rmSync(designFile, { force: true });
    rmSync(stateSetFile, { force: true });
    rmSync(out, { recursive: true, force: true });
  });

  test("Given four design app states in both themes When comparing on one worker and on three Then every state has the same mismatch and pixels, in the same order", async () => {
    // Given
    const args = ["--reference", appReference, "--theme", "both", "--only", "overview-default,building-one-floor,overview-lift,overview-station"];

    // When
    const one = await compareRun([...args, "--workers", "1"]);
    const three = await compareRun([...args, "--workers", "3"]);

    // Then
    const measures = (r) => r.results.map(({ state, theme, mismatch, pixels, error }) => ({ state, theme, mismatch, pixels, error }));
    assert.equal(one.results.length, 8, one.stderr);
    assert.deepEqual(one.results.filter((r) => r.error !== undefined), []);
    assert.deepEqual(measures(three), measures(one));
  });

  test("Given a state set with one state whose step throws When comparing on three workers Then the run exits 1 with that state's FAIL line and the other states' results", async () => {
    // Given
    const args = ["--reference", designFile, "--theme", "dark", "--workers", "3"];

    // When
    const result = await compareRun(args);

    // Then
    assert.equal(result.code, 1, result.stderr);
    const failed = result.stderr.split("\n").filter((line) => line.startsWith("FAIL "));
    assert.deepEqual(failed, [`FAIL dark broken the broken target has no element against design/${name}.html`]);
    assert.deepEqual(result.results.map((r) => [r.state, r.mismatch !== undefined]), [["first", true], ["broken", false], ["third", true]]);
  });

  test("Given a state set with one state whose step throws and two far above the limit When running check-design on three workers Then it exits 1 with each failing state's own FAIL line once", async () => {
    // Given
    const args = [path.join(here, "check-design.mjs"), "--reference", designFile, "--workers", "3", "--out", mkdtempSync(path.join(out, "check-"))];

    // When
    const result = await run(process.execPath, args, { maxBuffer: 64 * 1024 * 1024 }).then(
      ({ stderr }) => ({ code: 0, stderr }),
      (error) => ({ code: error.code, stderr: error.stderr }),
    );

    // Then
    assert.equal(result.code, 1, result.stderr);
    const failed = result.stderr
      .split("\n")
      .filter((line) => line.startsWith("FAIL "))
      .map((line) => line.split(" ").slice(1, 3).join(" "));
    assert.deepEqual(failed.toSorted(), ["dark broken", "dark first", "dark third", "light broken", "light first", "light third"], result.stderr);
  });
});
