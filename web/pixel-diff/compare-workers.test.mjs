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
  const marksName = `00-stub-marks-${process.pid}`;
  const marksFile = path.join(repoRoot, "design", `${marksName}.html`);
  const marksStateSetFile = path.join(here, "states", `${marksName}.mjs`);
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
    // Each state and theme gets a red square of its own size, so a mixed-up result shows in its pixel count.
    const sides = { "#one": { dark: 10, light: 20 }, "#two": { dark: 30, light: 40 }, "#three": { dark: 50, light: 60 }, "#four": { dark: 70, light: 80 } };
    writeFileSync(
      marksFile,
      `<!doctype html><body style="margin:0;background:#336699"><div id="root"><div data-testid="page-issues" style="height:1px"></div></div>
<script>
  window.drawStubMark = () => {
    const side = ${JSON.stringify(sides)}[location.hash][localStorage.getItem("factoryAppearance")];
    const mark = document.createElement("div");
    mark.style.cssText = "position:fixed;left:0;top:0;width:" + side + "px;height:" + side + "px;background:#ff0000;z-index:2147483647";
    document.body.append(mark);
  };
</script>`,
    );
    // "page" covers the whole of both pages, the live client too; "mark" then draws the stub's square over that cover.
    writeFileSync(
      marksStateSetFile,
      `export const targets = {
  page: async () => ({ x: 0, y: 0, width: 1440, height: 900 }),
  mark: async (page) => {
    await page.evaluate(() => window.drawStubMark?.());
    return null;
  },
};
export default ["one", "two", "three", "four"].map((name) => ({ name, route: "#" + name, expect: "page-issues", steps: [{ goto: "#" + name }], exempt: ["page", "mark"] }));`,
    );
    writeFileSync(designFile, `<!doctype html><body style="margin:0;background:#336699"><div id="root"><div data-testid="page-issues" style="height:1px"></div></div></body>`);
    writeFileSync(
      stateSetFile,
      `export const targets = { broken: () => { throw new Error("the broken target has no element"); } };
export default [
  { name: "first", route: "#first", expect: "page-issues", steps: [{ goto: "#first" }] },
  { name: "broken", route: "#broken", expect: "page-issues", steps: [{ click: "broken" }] },
  { name: "third", route: "#third", expect: "page-issues", steps: [{ goto: "#third" }] },
];`,
    );
  });

  after(() => {
    rmSync(marksFile, { force: true });
    rmSync(marksStateSetFile, { force: true });
    rmSync(designFile, { force: true });
    rmSync(stateSetFile, { force: true });
    rmSync(out, { recursive: true, force: true });
  });

  test("Given four stub states with marks of different sizes in both themes When comparing on one worker and on three Then each state and theme has its own mark's pixels, in the same order", async () => {
    // Given
    const args = ["--reference", marksFile, "--theme", "both"];

    // When
    const one = await compareRun([...args, "--workers", "1"]);
    const three = await compareRun([...args, "--workers", "3"]);

    // Then
    const measures = (r) => r.results?.map(({ state, theme, pixels, error }) => ({ state, theme, pixels, error }));
    const expected = [
      ["one", "dark", 100],
      ["two", "dark", 900],
      ["three", "dark", 2500],
      ["four", "dark", 4900],
      ["one", "light", 400],
      ["two", "light", 1600],
      ["three", "light", 3600],
      ["four", "light", 6400],
    ].map(([state, theme, pixels]) => ({ state, theme, pixels, error: undefined }));
    assert.deepEqual(measures(one), expected, one.stderr);
    assert.deepEqual(measures(three), expected, three.stderr);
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
