import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath, pathToFileURL } from "node:url";
import { promisify } from "node:util";
import { check, checkStates } from "./check-demo-file.mjs";
import { browserUnavailable } from "./lib.mjs";

const run = promisify(execFile);
const here = path.dirname(fileURLToPath(import.meta.url));

const reason = await browserUnavailable(here);
if (reason) console.error(`\n!!! The check-demo-file browser tests did NOT run: ${reason}. !!!\n`);

// An env value of undefined removes that variable from the child's environment.
const runCheckDemoFile = async (args = [], env = {}) => {
  const childEnv = Object.fromEntries(Object.entries({ ...process.env, ...env }).filter(([, value]) => value !== undefined));
  try {
    const { stdout, stderr } = await run(process.execPath, [path.join(here, "check-demo-file.mjs"), ...args], { env: childEnv, maxBuffer: 64 * 1024 * 1024 });
    return { code: 0, stdout, stderr };
  } catch (error) {
    return { code: error.code, stdout: error.stdout, stderr: error.stderr };
  }
};

describe("the demo file check over a pool", () => {
  test("Given a first state that throws after the later ones finish When checking them on two workers Then the FAIL lines keep the jobs' order", async () => {
    // Given
    const states = ["inbox", "settings"].map((name) => ({ name }));
    const jobs = ["dark", "light"].flatMap((theme) => states.map((state) => ({ theme, state })));
    let othersDone;
    const allOthersDone = new Promise((resolve) => (othersDone = resolve));
    let finished = 0;
    const problemOf = async (state, theme) => {
      if (theme === "dark" && state.name === "inbox") {
        await allOthersDone;
        throw new Error("locator.waitFor: Timeout 10000ms exceeded.\nCall log: ...");
      }
      if (++finished === jobs.length - 1) othersDone();
      return state.name === "settings" ? `requested https://example.com/ in ${theme}` : undefined;
    };

    // When
    const failures = await checkStates(jobs, 2, problemOf);

    // Then
    assert.deepEqual(failures, [
      "FAIL dark inbox locator.waitFor: Timeout 10000ms exceeded.",
      "FAIL dark settings requested https://example.com/ in dark",
      "FAIL light settings requested https://example.com/ in light",
    ]);
  });
});

describe("check-demo-file without Chromium", () => {
  let empty;

  before(() => {
    empty = mkdtempSync(path.join(tmpdir(), "pixel-diff-check-demo-file-"));
  });

  after(() => rmSync(empty, { recursive: true, force: true }));

  const optOutCases = [
    { name: "no opt-out", allowSkip: undefined, code: 1, outcome: "it fails" },
    { name: "PIXEL_DIFF_ALLOW_SKIP=1", allowSkip: "1", code: 0, outcome: "it exits 0" },
  ];

  for (const c of optOutCases) {
    test(`Given no Chromium for playwright-core and ${c.name} When running check-demo-file Then ${c.outcome} and says loudly the check did not run`, async () => {
      // Given
      const env = { PLAYWRIGHT_BROWSERS_PATH: empty, HOME: empty, PIXEL_DIFF_ALLOW_SKIP: c.allowSkip };

      // When
      const result = await runCheckDemoFile([], env);

      // Then
      assert.equal(result.code, c.code, result.stderr);
      assert.ok(result.stderr.includes("demo file check did NOT run"), result.stderr);
    });
  }
});

describe("the demo file check on a page", { skip: reason ? `check-demo-file browser tests did NOT run: ${reason}` : false }, () => {
  let dir;

  before(() => {
    dir = mkdtempSync(path.join(tmpdir(), "pixel-diff-check-demo-file-"));
  });

  after(() => rmSync(dir, { recursive: true, force: true }));

  // A probe page whose list of states links `state` to `href`, on every hash, as #states does on the demo page, and
  // which shows the address it opened at, as the demo page marks it.
  const page = (name, body, state, href = "?world=old") => {
    const file = path.join(dir, `${name}.html`);
    const list = `<ul aria-label="States"><li><a href="${href}">${state}</a></li></ul>`;
    const shown = "<script>document.documentElement.dataset.shown = location.hash;</script>";
    writeFileSync(file, `<!doctype html><html lang="en"><head><title>Probe</title>${shown}</head><body><div id="root"><p data-testid="probe">Probe</p>${list}</div>${body}</body></html>`);
    return file;
  };
  const stateSet = (name, steps, expect = "probe") => {
    const file = path.join(dir, `${name}.mjs`);
    writeFileSync(
      file,
      `export const targets = { missing: (page) => page.getByTestId("never-shown") };
export default [{ name: ${JSON.stringify(name)}, route: "#probe", expect: ${JSON.stringify(expect)}, steps: ${JSON.stringify(steps)} }];`,
    );
    return file;
  };
  const checkPage = async (file, stateSetFile) => {
    const lines = [];
    const code = await check(["--file", file], { stateSet: stateSetFile, log: (line) => lines.push(line) });
    return { code, failures: lines.filter((line) => line.startsWith("FAIL")) };
  };

  test("Given a page on disk that makes no request and a state with no steps When checking it Then it passes", async () => {
    // Given
    const file = page("quiet", "", "quiet-state");

    // When
    const result = await checkPage(file, stateSet("quiet-state", []));

    // Then
    assert.deepEqual(result, { code: 0, failures: [] });
  });

  test("Given a page on disk that fetches https://example.com When checking it Then it fails with the state's name and that URL", async () => {
    // Given
    const file = page("online", '<img src="https://example.com/probe.png" alt="">', "online-state");

    // When
    const result = await checkPage(file, stateSet("online-state", []));

    // Then
    assert.equal(result.code, 1);
    assert.deepEqual(
      result.failures,
      ["dark", "light"].map((theme) => `FAIL ${theme} online-state requested https://example.com/probe.png, which is neither the file nor a data: URL`),
    );
  });

  test("Given a page on disk that throws When checking it Then it fails with the state's name and the error", async () => {
    // Given
    const file = page("throwing", '<script>throw new Error("probe broke");</script>', "throwing-state");

    // When
    const result = await checkPage(file, stateSet("throwing-state", []));

    // Then
    assert.equal(result.code, 1);
    assert.deepEqual(
      result.failures,
      ["dark", "light"].map((theme) => `FAIL ${theme} throwing-state the page threw: probe broke`),
    );
  });

  test("Given a list whose link leaves out the old world When checking it Then it fails with the link and the address it should open", async () => {
    // Given a page whose list links worldless-state to the page with no query
    const file = page("worldless", "", "worldless-state", "worldless.html#probe");

    // When
    const result = await checkPage(file, stateSet("worldless-state", []));

    // Then
    const url = pathToFileURL(file).href;
    assert.equal(result.code, 1);
    assert.deepEqual(
      result.failures,
      ["dark", "light"].map((theme) => `FAIL ${theme} worldless-state its link on #states opens ${url}#probe, not ${url}?world=old`),
    );
  });

  test("Given a state whose step waits on a target that never shows When checking it Then it fails with the state's name", async () => {
    // Given
    const file = page("still", "", "unreachable-state");

    // When
    const result = await checkPage(file, stateSet("unreachable-state", [{ wait: "missing" }]));

    // Then
    assert.equal(result.code, 1);
    assert.deepEqual(
      result.failures.map((line) => line.split(" ").slice(0, 4).join(" ")),
      ["FAIL dark unreachable-state locator.waitFor:", "FAIL light unreachable-state locator.waitFor:"],
    );
  });

  test("Given a page on disk that loads a file beside it When checking it Then it fails with that file's URL", async () => {
    // Given a page whose picture is a file next to it, which is lost when the page is sent alone
    const file = page("sibling", '<img src="sibling.png" alt="">', "sibling-state");
    writeFileSync(path.join(dir, "sibling.png"), "");

    // When
    const result = await checkPage(file, stateSet("sibling-state", []));

    // Then
    const sibling = pathToFileURL(path.join(dir, "sibling.png")).href;
    assert.equal(result.code, 1);
    assert.deepEqual(
      result.failures,
      ["dark", "light"].map((theme) => `FAIL ${theme} sibling-state requested ${sibling}, which is neither the file nor a data: URL`),
    );
  });

  test("Given a state whose steps all play but whose screen never shows When checking it Then it fails naming the screen", async () => {
    // Given a state with no steps that expects a test id the page never shows
    const file = page("elsewhere", "", "elsewhere-state");

    // When
    const result = await checkPage(file, stateSet("elsewhere-state", [], "never-shown"));

    // Then
    assert.equal(result.code, 1);
    assert.deepEqual(
      result.failures.map((line) => line.split(":")[0]),
      ["FAIL dark elsewhere-state its steps never showed never-shown", "FAIL light elsewhere-state its steps never showed never-shown"],
    );
  });
});
