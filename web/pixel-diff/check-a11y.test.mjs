import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { a11yDecision, axeViolations, check, checkStates, exclusionProblem } from "./check-a11y.mjs";
import { browserUnavailable } from "./lib.mjs";

const run = promisify(execFile);
const here = path.dirname(fileURLToPath(import.meta.url));

const reason = await browserUnavailable(here);
if (reason) console.error(`\n!!! The check-a11y browser test did NOT run: ${reason}. !!!\n`);

// An env value of undefined removes that variable from the child's environment.
const runCheckA11y = async (args = [], env = {}) => {
  const childEnv = Object.fromEntries(Object.entries({ ...process.env, ...env }).filter(([, value]) => value !== undefined));
  try {
    const { stdout, stderr } = await run(process.execPath, [path.join(here, "check-a11y.mjs"), ...args], { env: childEnv, maxBuffer: 64 * 1024 * 1024 });
    return { code: 0, stdout, stderr };
  } catch (error) {
    return { code: error.code, stdout: error.stdout, stderr: error.stderr };
  }
};

const violation = (id, impact, target) => ({ id, impact, helpUrl: `https://dequeuniversity.com/rules/axe/4.14/${id}`, nodes: [{ impact, target: [target] }] });

describe("the accessibility decision", () => {
  const cases = [
    { name: "a serious violation", violations: [violation("color-contrast", "serious", ".muted")], exclusions: [], failures: ["FAIL dark inbox color-contrast .muted https://dequeuniversity.com/rules/axe/4.14/color-contrast"] },
    { name: "a critical violation", violations: [violation("button-name", "critical", "#go")], exclusions: [], failures: ["FAIL dark inbox button-name #go https://dequeuniversity.com/rules/axe/4.14/button-name"] },
    { name: "a moderate violation", violations: [violation("region", "moderate", "#side")], exclusions: [], failures: [] },
    { name: "a minor violation", violations: [violation("empty-table-header", "minor", "th")], exclusions: [], failures: [] },
    {
      name: "a serious violation on an excluded node",
      violations: [violation("color-contrast", "serious", ".muted")],
      exclusions: [{ rule: "color-contrast", target: ".muted", reason: "Probe." }],
      failures: [],
    },
    {
      name: "the excluded rule on a different node",
      violations: [violation("color-contrast", "serious", ".faint")],
      exclusions: [{ rule: "color-contrast", target: ".muted", reason: "Probe." }],
      failures: ["FAIL dark inbox color-contrast .faint https://dequeuniversity.com/rules/axe/4.14/color-contrast"],
    },
    {
      name: "an excluded node in a state the exclusion does not name",
      violations: [violation("color-contrast", "serious", ".muted")],
      exclusions: [{ rule: "color-contrast", target: ".muted", states: ["edit"], reason: "Probe." }],
      failures: ["FAIL dark inbox color-contrast .muted https://dequeuniversity.com/rules/axe/4.14/color-contrast"],
    },
  ];

  for (const c of cases) {
    test(`Given ${c.name} in inbox's dark theme When deciding Then the run ${c.failures.length > 0 ? "fails on it" : "passes"}`, () => {
      // Given
      const results = [{ state: "inbox", theme: "dark", violations: c.violations }];

      // When
      const decision = a11yDecision(results, c.exclusions);

      // Then
      assert.deepEqual(decision, { code: c.failures.length > 0 ? 1 : 0, failures: c.failures });
    });
  }
});

describe("the exclusion rules", () => {
  const cases = [
    { name: "no target", entry: { rule: "color-contrast", reason: "Probe." }, problem: /needs the node's target selector/ },
    { name: "no reason", entry: { rule: "color-contrast", target: ".muted" }, problem: /needs a one-line reason/ },
    { name: "a state the set lacks", entry: { rule: "color-contrast", target: ".muted", states: ["no-such-state"], reason: "Probe." }, problem: /lacks: no-such-state/ },
  ];

  for (const c of cases) {
    test(`Given an exclusion with ${c.name} When checking the exclusions Then it is refused in one sentence`, () => {
      // Given
      const exclusions = [c.entry];

      // When
      const problem = exclusionProblem(exclusions, ["inbox", "edit"]);

      // Then
      assert.match(problem, c.problem);
      assert.equal(problem.split(". ").length, 1, problem);
    });
  }

  test("Given an exclusion with a target, a reason and known states When checking the exclusions Then there is no problem", () => {
    // Given
    const exclusions = [{ rule: "color-contrast", target: ".muted", states: ["inbox"], reason: "Probe." }];

    // When
    const problem = exclusionProblem(exclusions, ["inbox", "edit"]);

    // Then
    assert.equal(problem, undefined);
  });

  test("Given an exclusion with no target When running the check Then it exits with the setup-error code 2 before opening a page", async () => {
    // Given
    const exclusions = [{ rule: "color-contrast", reason: "Probe." }];

    // When
    const code = await check([], { exclusions });

    // Then
    assert.equal(code, 2);
  });
});

describe("the accessibility check over a pool", () => {
  test("Given several states where only light settings has a serious violation When checking them on three workers Then the run fails with only that state's line", async () => {
    // Given
    const states = ["inbox", "settings", "workitem"].map((name) => ({ name }));
    const jobs = ["dark", "light"].flatMap((theme) => states.map((state) => ({ theme, state })));
    const violationsOf = async (state, theme) => (theme === "light" && state.name === "settings" ? [violation("color-contrast", "serious", ".muted")] : []);

    // When
    const decision = a11yDecision(await checkStates(jobs, 3, violationsOf), []);

    // Then
    assert.deepEqual(decision, { code: 1, failures: ["FAIL light settings color-contrast .muted https://dequeuniversity.com/rules/axe/4.14/color-contrast"] });
  });

  test("Given a first state whose page throws after every later state has finished When checking them on two workers Then the results keep the jobs' order and the error is its own FAIL line", async () => {
    // Given
    const states = ["inbox", "settings", "workitem"].map((name) => ({ name }));
    const jobs = ["dark", "light"].flatMap((theme) => states.map((state) => ({ theme, state })));
    let othersDone;
    const allOthersDone = new Promise((resolve) => (othersDone = resolve));
    let finished = 0;
    const violationsOf = async (state, theme) => {
      if (theme === "dark" && state.name === "inbox") {
        await allOthersDone;
        throw new Error("locator.waitFor: Timeout 10000ms exceeded.\nCall log: ...");
      }
      if (++finished === jobs.length - 1) othersDone();
      return state.name === "settings" ? [violation("color-contrast", "serious", `.muted-${theme}`)] : [];
    };

    // When
    const results = await checkStates(jobs, 2, violationsOf);
    const decision = a11yDecision(results, []);

    // Then
    assert.deepEqual(results.map(({ theme, state }) => `${theme} ${state}`), jobs.map(({ theme, state }) => `${theme} ${state.name}`));
    assert.deepEqual(results[0], { state: "inbox", theme: "dark", error: "locator.waitFor: Timeout 10000ms exceeded." });
    assert.deepEqual(decision, {
      code: 1,
      failures: [
        "FAIL dark inbox locator.waitFor: Timeout 10000ms exceeded.",
        "FAIL dark settings color-contrast .muted-dark https://dequeuniversity.com/rules/axe/4.14/color-contrast",
        "FAIL light settings color-contrast .muted-light https://dequeuniversity.com/rules/axe/4.14/color-contrast",
      ],
    });
  });

  for (const raw of ["0", "two"])
    test(`Given --workers ${raw} When running the check Then it exits with the setup-error code 2 before opening a page`, async () => {
      // Given
      const args = ["--workers", raw];

      // When
      const result = await runCheckA11y(args);

      // Then
      assert.deepEqual({ code: result.code, stderr: result.stderr.trim() }, { code: 2, stderr: "--workers must be a whole number of 1 or more, such as 4." });
    });
});

describe("check-a11y without Chromium", () => {
  let empty;

  before(() => {
    empty = mkdtempSync(path.join(tmpdir(), "pixel-diff-check-a11y-"));
  });

  after(() => rmSync(empty, { recursive: true, force: true }));

  const optOutCases = [
    { name: "no opt-out", allowSkip: undefined, code: 1, outcome: "it fails" },
    { name: "PIXEL_DIFF_ALLOW_SKIP=1", allowSkip: "1", code: 0, outcome: "it exits 0" },
  ];

  for (const c of optOutCases) {
    test(`Given no Chromium for playwright-core and ${c.name} When running check-a11y Then ${c.outcome} and says loudly the check did not run`, async () => {
      // Given
      const env = { PLAYWRIGHT_BROWSERS_PATH: empty, HOME: empty, PIXEL_DIFF_ALLOW_SKIP: c.allowSkip };

      // When
      const result = await runCheckA11y([], env);

      // Then
      assert.equal(result.code, c.code, result.stderr);
      assert.ok(result.stderr.includes("accessibility check did NOT run"), result.stderr);
    });
  }
});

describe("the axe step", { skip: reason ? `check-a11y browser tests did NOT run: ${reason}` : false }, () => {
  let browser;

  before(async () => {
    const { chromium } = await import("playwright-core");
    browser = await chromium.launch();
  });

  after(async () => {
    await browser?.close();
  });

  const probe = (body) => `<!doctype html><html lang="en"><head><title>Probe</title></head><body><main>${body}</main></body></html>`;
  const failedRules = async (body) => {
    const context = await browser.newContext();
    const page = await context.newPage();
    await page.setContent(probe(body));
    const decision = a11yDecision([{ state: "probe", theme: "dark", violations: await axeViolations(page) }], []);
    await context.close();
    return decision.failures.map((line) => line.split(" ")[3]).sort();
  };

  test("Given a page with an img without alt and an empty button When running the axe step Then image-alt and button-name fail", async () => {
    // Given
    const body = '<img src="x.png"><button></button>';

    // When
    const rules = await failedRules(body);

    // Then
    assert.deepEqual(rules, ["button-name", "image-alt"]);
  });

  test("Given the same page with alt text and a button label When running the axe step Then nothing fails", async () => {
    // Given
    const body = '<img src="x.png" alt="A probe"><button>Save</button>';

    // When
    const rules = await failedRules(body);

    // Then
    assert.deepEqual(rules, []);
  });
});
