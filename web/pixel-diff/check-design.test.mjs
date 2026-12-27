import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { designDecision, KNOWN_DRIFT, MAX_MISMATCH, measuredDecision } from "./check-design.mjs";
import { browserUnavailable, loadStateSet } from "./lib.mjs";

const run = promisify(execFile);
const here = path.dirname(fileURLToPath(import.meta.url));

const reason = await browserUnavailable(here);
if (reason) console.error(`\n!!! The check-design browser test did NOT run: ${reason}. !!!\n`);

// An env value of undefined removes that variable from the child's environment.
const runCheckDesign = async (args = [], env = {}) => {
  const childEnv = Object.fromEntries(Object.entries({ ...process.env, ...env }).filter(([, value]) => value !== undefined));
  try {
    const { stdout, stderr } = await run(process.execPath, [path.join(here, "check-design.mjs"), ...args], {
      env: childEnv,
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

  const optOutCases = [
    { name: "no opt-out", allowSkip: undefined, code: 1, outcome: "it fails" },
    { name: "PIXEL_DIFF_ALLOW_SKIP=1", allowSkip: "1", code: 0, outcome: "it exits 0" },
  ];

  for (const c of optOutCases) {
    test(`Given no Chromium for playwright-core and ${c.name} When running check-design Then ${c.outcome} and says loudly the compare did not run`, async () => {
      // Given
      const env = { PLAYWRIGHT_BROWSERS_PATH: empty, HOME: empty, PIXEL_DIFF_ALLOW_SKIP: c.allowSkip };

      // When
      const result = await runCheckDesign([], env);

      // Then
      assert.equal(result.code, c.code, result.stderr);
      assert.ok(result.stderr.includes("design compare did NOT run"), result.stderr);
    });
  }
});

describe("check-design arguments", () => {
  for (const flag of ["--ported", "--old-states"]) {
    test(`Given ${flag}, which picked a second reference, When running check-design Then it exits with the usage error code 2 naming it`, async () => {
      // Given
      const args = [flag, "overview"];

      // When
      const result = await runCheckDesign(args);

      // Then
      assert.equal(result.code, 2, result.stderr);
      assert.ok(result.stderr.includes(flag), result.stderr);
    });
  }
});

describe("check-design decision", () => {
  // Every state of app.html at exactly its CI limit, in both themes.
  const atLimits = async () => {
    const { states } = await loadStateSet(path.join(here, "states", "app.mjs"));
    return states.flatMap((state) =>
      ["dark", "light"].map((theme) => ({ state: state.name, theme, mismatch: KNOWN_DRIFT[state.name] ?? MAX_MISMATCH, reference: "design/refs/app.html" })),
    );
  };

  test("Given every state of app.html at its CI limit When deciding on CI Then the run passes", async () => {
    // Given
    const results = await atLimits();

    // When
    const decision = designDecision(results, { ci: true });

    // Then
    assert.deepEqual(decision, { code: 0, failures: [] });
  });

  test("Given every state at its CI limit but edit-connect's light result just above its own When deciding on CI Then the run fails on that result alone", async () => {
    // Given
    const results = await atLimits();
    const raised = results.find((r) => r.state === "edit-connect" && r.theme === "light");
    raised.mismatch = 1.25;

    // When
    const decision = designDecision(results, { ci: true });

    // Then
    assert.deepEqual(decision, { code: 1, failures: ["FAIL light edit-connect 1.25% against design/refs/app.html"] });
  });

  test("Given inbox-empty at the CI limit When deciding off CI Then the run fails, as the local limit is lower", () => {
    // Given
    const results = [{ state: "inbox-empty", theme: "dark", mismatch: MAX_MISMATCH, reference: "design/refs/app.html" }];

    // When
    const decision = designDecision(results, { ci: false });

    // Then
    assert.equal(decision.code, 1);
  });
});

describe("check-design after a compare with an errored state", () => {
  test("Given compare exited 1 for one state's error and another state measured above its limit When deciding on CI Then the run fails with the measured state's own line", () => {
    // Given
    const results = [
      { state: "inbox-empty", theme: "dark", error: "canvas 1440x900 vs 1440x901", reference: "design/refs/app.html" },
      { state: "settings", theme: "dark", mismatch: 0.5, reference: "design/refs/app.html" },
      { state: "workitem", theme: "dark", mismatch: 0, reference: "design/refs/app.html" },
    ];

    // When
    const decision = measuredDecision(1, results, { ci: true });

    // Then
    assert.deepEqual(decision, { code: 1, failures: ["FAIL dark settings 0.5% against design/refs/app.html"] });
  });

  test("Given compare exited 1 for one state's error and every measured state within its limit When deciding on CI Then the run still fails", () => {
    // Given
    const results = [
      { state: "inbox-empty", theme: "dark", error: "canvas 1440x900 vs 1440x901", reference: "design/refs/app.html" },
      { state: "settings", theme: "dark", mismatch: 0, reference: "design/refs/app.html" },
    ];

    // When
    const decision = measuredDecision(1, results, { ci: true });

    // Then
    assert.deepEqual(decision, { code: 1, failures: [] });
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
