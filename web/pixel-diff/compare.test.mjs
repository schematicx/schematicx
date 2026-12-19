import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import {
  choosePort,
  combinedDecision,
  exitDecision,
  findStateSet,
  joinMaxMismatchValue,
  liveAddress,
  loadStateSet,
  localLimits,
  parseMaxMismatch,
  playSteps,
  resolveReference,
  restPointer,
} from "./lib.mjs";

const run = promisify(execFile);
const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, "..", "..");

async function browserUnavailable() {
  if (!existsSync(path.join(here, "node_modules"))) return "web/pixel-diff/node_modules is missing";
  if (!existsSync(path.join(repoRoot, "web", "node_modules", ".bin", "vite"))) return "web/node_modules is missing";
  const { chromium } = await import("playwright-core");
  return existsSync(chromium.executablePath()) ? undefined : "no Chromium is installed for playwright-core";
}

const reason = await browserUnavailable();
if (reason) console.error(`\n!!! The pixel-diff browser tests did NOT run: ${reason}. Only the pure-logic tests ran. !!!\n`);

describe("state set lookup", () => {
  let dir;
  let statesDir;

  before(() => {
    dir = mkdtempSync(path.join(tmpdir(), "pixel-diff-lib-"));
    statesDir = path.join(dir, "states");
    mkdirSync(path.join(dir, "design"), { recursive: true });
    mkdirSync(statesDir);
    writeFileSync(path.join(dir, "design", "app.html"), "");
    writeFileSync(path.join(dir, "design", "other.html"), "");
    writeFileSync(path.join(dir, "prototype.html"), "");
    writeFileSync(path.join(statesDir, "app.mjs"), "export default [];");
  });

  after(() => rmSync(dir, { recursive: true, force: true }));

  test("Given a reference outside design When looking up its state set Then there is none", () => {
    // Given
    const reference = path.join(dir, "prototype.html");

    // When
    const found = findStateSet(reference, { repoRoot: dir, statesDir });

    // Then
    assert.equal(found, undefined);
  });

  test("Given a design file with no state set When looking up its state set Then there is none", () => {
    // Given
    const reference = path.join(dir, "design", "other.html");

    // When
    const found = findStateSet(reference, { repoRoot: dir, statesDir });

    // Then
    assert.equal(found, undefined);
  });

  test("Given a design file with a state set When looking up its state set Then its path comes back", () => {
    // Given
    const reference = path.join(dir, "design", "app.html");

    // When
    const found = findStateSet(reference, { repoRoot: dir, statesDir });

    // Then
    assert.equal(found, path.join(statesDir, "app.mjs"));
  });

  test("Given a relative reference that exists only under the repo root When resolving it Then the repo root path is returned", () => {
    // Given
    const elsewhere = path.join(dir, "design");

    // When
    const resolved = resolveReference("prototype.html", elsewhere, dir);

    // Then
    assert.equal(resolved, path.join(dir, "prototype.html"));
  });

  test("Given a relative reference that exists in the current directory When resolving it Then the current directory wins", () => {
    // Given
    writeFileSync(path.join(dir, "design", "prototype.html"), "");

    // When
    const resolved = resolveReference("prototype.html", path.join(dir, "design"), dir);

    // Then
    assert.equal(resolved, path.join(dir, "design", "prototype.html"));
  });
});

describe("state set loading", () => {
  let dir;
  const write = (name, source) => {
    const file = path.join(dir, name);
    writeFileSync(file, source);
    return file;
  };

  before(() => {
    dir = mkdtempSync(path.join(tmpdir(), "pixel-diff-states-"));
  });

  after(() => rmSync(dir, { recursive: true, force: true }));

  test("Given a state set with a route, an expect and steps When loading it Then the states and targets come back", async () => {
    // Given
    const file = write("valid.mjs", `export default [{ name: "inbox", route: "#inbox", expect: "inbox", steps: [] }];
export const targets = { extra: () => null };`);

    // When
    const loaded = await loadStateSet(file);

    // Then
    assert.equal(loaded.states[0].route, "#inbox");
    assert.deepEqual(Object.keys(loaded.targets), ["extra"]);
  });

  test("Given a state whose exempt is not an array of strings When loading the state set Then the error names the state", async () => {
    // Given
    const file = write("bad-exempt.mjs", `export default [{ name: "inbox", route: "#inbox", expect: "inbox", steps: [], exempt: "account" }];`);

    // When
    const loading = loadStateSet(file);

    // Then
    await assert.rejects(loading, /inbox.*exempt/);
  });

  test("Given a state without a route When loading the state set Then it is rejected", async () => {
    // Given
    const file = write("no-route.mjs", `export default [{ name: "inbox", expect: "inbox", steps: [] }];`);

    // When
    const loading = loadStateSet(file);

    // Then
    await assert.rejects(loading, /route/);
  });

  test("Given a state without an expect When loading the state set Then it is rejected", async () => {
    // Given
    const file = write("no-expect.mjs", `export default [{ name: "inbox", route: "#inbox", steps: [] }];`);

    // When
    const loading = loadStateSet(file);

    // Then
    await assert.rejects(loading, /expect/);
  });

  const withStep = (name, step) =>
    write(`${name}.mjs`, `export default [{ name: "lift", route: "#overview", expect: "building", steps: [${JSON.stringify(step)}] }];
export const targets = { floor: () => null };`);

  test("Given a click step on a target the set does not define When loading the state set Then it is rejected naming the target", async () => {
    // Given
    const file = withStep("unknown-click", { click: "nowhere" });

    // When
    const loading = loadStateSet(file);

    // Then
    await assert.rejects(loading, /lift.*step 0 names the unknown target nowhere/);
  });

  test("Given a hover step on a target the set does not define When loading the state set Then it is rejected like an unknown click target", async () => {
    // Given
    const file = withStep("unknown-hover", { hover: "nowhere" });

    // When
    const loading = loadStateSet(file);

    // Then
    await assert.rejects(loading, /lift.*step 0 names the unknown target nowhere/);
  });

  test("Given a hover step on a target the set defines When loading the state set Then the step comes back", async () => {
    // Given
    const file = withStep("known-hover", { hover: "floor", arg: "core" });

    // When
    const loaded = await loadStateSet(file);

    // Then
    assert.deepEqual(loaded.states[0].steps, [{ hover: "floor", arg: "core" }]);
  });

  test("Given a click step on a harness target When loading the state set with that base target Then it loads", async () => {
    // Given
    const file = withStep("base-click", { click: "collapse" });

    // When
    const loaded = await loadStateSet(file, { baseTargets: ["collapse"] });

    // Then
    assert.deepEqual(loaded.states[0].steps, [{ click: "collapse" }]);
  });

  test("Given a step that both clicks and hovers When loading the state set Then it is rejected", async () => {
    // Given
    const file = withStep("two-kinds", { click: "floor", hover: "floor" });

    // When
    const loading = loadStateSet(file);

    // Then
    await assert.rejects(loading, /step 0 is not one of a click, hover, type, wait, gone or goto step/);
  });

  test("Given a wait step on a target the set does not define When loading the state set Then it is rejected naming the target", async () => {
    // Given
    const file = withStep("unknown-wait", { wait: "nowhere" });

    // When
    const loading = loadStateSet(file);

    // Then
    await assert.rejects(loading, /lift.*step 0 names the unknown target nowhere/);
  });

  test("Given a goto step whose value is not a hash When loading the state set Then it is rejected", async () => {
    // Given
    const file = withStep("bad-goto", { goto: "new" });

    // When
    const loading = loadStateSet(file);

    // Then
    await assert.rejects(loading, /step 0 has a goto/);
  });
});

describe("playing steps", () => {
  const VIEWPORT = { width: 1440, height: 900 };

  // A stand-in for a browser page: a click or hover leaves the pointer over its target, a mouse move takes it away.
  // A wait on a target settles only when the test releases it, as a browser's does when the page reaches the state.
  const fakePage = () => {
    const page = { hovered: null, filled: {}, pending: [], mouse: { move: async () => (page.hovered = null) } };
    const resolve = (name, arg) => {
      const id = arg === undefined ? name : `${name}-${arg}`;
      return {
        count: async () => 1,
        click: async () => (page.hovered = id),
        hover: async () => (page.hovered = id),
        fill: async (text) => (page.filled[id] = text),
        first: () => ({
          waitFor: ({ state }) => new Promise((release) => page.pending.push({ on: `${id} ${state}`, release })),
        }),
      };
    };
    return { page, resolve };
  };
  const noGoto = async () => assert.fail("no goto step was played");

  test("Given a played hover step on floor core as the last step When resting the pointer before the screenshot Then floor core stays hovered", async () => {
    // Given
    const { page, resolve } = fakePage();
    const steps = [{ click: "overviewButton" }, { hover: "floor", arg: "core" }];
    await playSteps(steps, resolve, noGoto);

    // When
    await restPointer(page, steps, VIEWPORT);

    // Then
    assert.equal(page.hovered, "floor-core");
  });

  test("Given a played click step as the last step When resting the pointer before the screenshot Then nothing stays hovered", async () => {
    // Given
    const { page, resolve } = fakePage();
    const steps = [{ hover: "floor", arg: "core" }, { click: "floor", arg: "bugs" }];
    await playSteps(steps, resolve, noGoto);

    // When
    await restPointer(page, steps, VIEWPORT);

    // Then
    assert.equal(page.hovered, null);
  });

  test("Given a goto step and a type step When playing them Then the page reopens at the hash and the text goes into its target", async () => {
    // Given
    const { page, resolve } = fakePage();
    const opened = [];
    const steps = [{ goto: "#new" }, { type: "payments", into: "nameInput" }];

    // When
    await playSteps(steps, resolve, async (hash) => opened.push(hash));

    // Then
    assert.deepEqual({ opened, filled: page.filled }, { opened: ["#new"], filled: { nameInput: "payments" } });
  });

  // Plays the steps up to the first held wait and returns what that wait is on and what the page shows meanwhile.
  const playUntilHeld = async (steps) => {
    const { page, resolve } = fakePage();
    const playing = playSteps(steps, resolve, noGoto);
    while (page.pending.length === 0) await new Promise(setImmediate);
    const held = { on: page.pending[0].on, hoveredWhileHeld: page.hovered };
    page.pending[0].release();
    await playing;
    return { ...held, hoveredAfter: page.hovered };
  };

  test("Given a wait step on the search's result before a click When playing them Then the click waits until the result shows", async () => {
    // Given
    const steps = [{ type: "zzz", into: "issuesSearch" }, { wait: "issuesEmpty" }, { click: "issuesRow", arg: "12" }];

    // When
    const played = await playUntilHeld(steps);

    // Then
    assert.deepEqual(played, { on: "issuesEmpty visible", hoveredWhileHeld: null, hoveredAfter: "issuesRow-12" });
  });

  test("Given a gone step on the rows the search filters out before a click When playing them Then the click waits until none is left", async () => {
    // Given
    const steps = [{ type: "seat", into: "issuesSearch" }, { gone: "issuesRowWithout", arg: "seat" }, { click: "issuesRow", arg: "12" }];

    // When
    const played = await playUntilHeld(steps);

    // Then
    assert.deepEqual(played, { on: "issuesRowWithout-seat detached", hoveredWhileHeld: null, hoveredAfter: "issuesRow-12" });
  });
});

describe("design/refs/app.html state set", () => {
  const routes = JSON.parse(readFileSync(path.join(repoRoot, "design", "routes.json"), "utf8")).routes;

  test("Given the design's routes When loading the app state set Then it has one state per route not replaced by a port or waiting for the old design, at the route's hash", async () => {
    // Given
    const { REPLACED } = await import(path.join(here, "states", "app.mjs"));
    const expected = routes.filter((r) => !REPLACED.includes(r.name)).map((r) => ({ name: r.name, route: r.hash }));

    // When
    const { states } = await loadStateSet(path.join(here, "states", "app.mjs"));

    // Then
    assert.deepEqual(
      states.map((s) => ({ name: s.name, route: s.route })),
      expected,
    );
  });

  test("Given the app state set When looking at its expects Then none names a route the design does not have", async () => {
    // Given
    const { EXPECT } = await import(path.join(here, "states", "app.mjs"));

    // When
    const unknown = Object.keys(EXPECT).filter((name) => !routes.some((r) => r.name === name));

    // Then
    assert.deepEqual(unknown, []);
  });

  test("Given the design's routes When loading the app state set Then each state runs on its route's clock, if any", async () => {
    // Given
    const { REPLACED } = await import(path.join(here, "states", "app.mjs"));
    const expected = routes.filter((r) => !REPLACED.includes(r.name)).map((r) => ({ name: r.name, clock: r.clock }));

    // When
    const { states } = await loadStateSet(path.join(here, "states", "app.mjs"));

    // Then
    assert.deepEqual(
      states.map((s) => ({ name: s.name, clock: s.clock })),
      expected,
    );
  });

  test("Given the Metrics page's port When loading the app state set Then none of the design's Metrics states is in it", async () => {
    // Given
    const metricsRoutes = routes.filter((r) => r.name.startsWith("metrics"));

    // When
    const { states } = await loadStateSet(path.join(here, "states", "app.mjs"));

    // Then
    assert.equal(metricsRoutes.length, 20);
    assert.deepEqual(states.filter((s) => s.name.startsWith("metrics")).map((s) => s.name), []);
  });
});

describe("design/refs/old-client.html state set", () => {
  test("Given the old client's state set When loading it Then every state and every step target is accepted, the old harness's base targets included", async () => {
    // Given
    const file = path.join(here, "states", "old-client.mjs");
    const baseTargets = ["account", "collapse", "row", "text", "section", "moreVisits"];

    // When
    const { states, targets } = await loadStateSet(file);

    // Then
    assert.equal(states.length, 116);
    assert.deepEqual(
      baseTargets.filter((name) => typeof targets[name] !== "function"),
      [],
    );
  });

  test("Given the token page's states in the old client's state set When looking at their steps Then each opens its hash and waits on what the state shows", async () => {
    // Given
    const { states } = await loadStateSet(path.join(here, "states", "old-client.mjs"));

    // When
    const tokens = states.filter((state) => state.name === "token" || state.name.startsWith("token-"));

    // Then
    assert.deepEqual(
      tokens.map((state) => ({ name: state.name, steps: state.steps })),
      [
        { name: "token", steps: [{ goto: "#token" }, { wait: "tokenCard" }] },
        { name: "token-wrong", steps: [{ goto: "#token/state=wrong" }, { wait: "tokenError" }] },
        { name: "token-locked", steps: [{ goto: "#token/state=locked" }, { wait: "tokenError" }] },
        { name: "token-offline", steps: [{ goto: "#token/state=offline" }, { wait: "tokenError" }] },
      ],
    );
  });

  test("Given the old client's states that type into a page's search When looking at their steps Then each waits on its result after the typing", async () => {
    // Given
    const { states } = await loadStateSet(path.join(here, "states", "old-client.mjs"));
    const searching = states.filter((state) => state.steps.some((step) => step.into?.endsWith("Search")));

    // When
    const unwaited = searching.filter((state) => {
      const lastType = state.steps.findLastIndex((step) => step.type !== undefined);
      return !state.steps.slice(lastType + 1).some((step) => step.wait !== undefined || step.gone !== undefined);
    });

    // Then
    assert.deepEqual(
      unwaited.map((state) => state.name),
      [],
    );
  });
});

describe("design reference run", { skip: reason ? `pixel-diff tests did NOT run: ${reason}` : false }, () => {
  const name = `00-stub-${process.pid}`;
  const designFile = path.join(repoRoot, "design", `${name}.html`);
  const stateSetFile = path.join(here, "states", `${name}.mjs`);
  let out;
  let results;

  const stubPage = (matchImage) => `<!doctype html>
<body style="margin:0;background:#336699">
<script>
  const mark = (id) => {
    const marker = document.createElement("i");
    marker.dataset.testid = id;
    marker.style.display = "none";
    document.body.append(marker);
  };
  if (location.search === "?static=1" && location.hash === "#match") {
    if (${JSON.stringify(matchImage)} === null) mark("stub-match");
    else {
      const img = new Image();
      img.style.cssText = "position:fixed;top:0;left:0;width:1440px;height:900px";
      img.onload = () => mark("stub-match");
      img.src = ${JSON.stringify(matchImage)};
      document.body.append(img);
    }
  }
  if (location.search === "?static=1" && location.hash === "#other") mark("stub-other");
</script>`;

  const compare = async (extra = []) => {
    const { stdout } = await run(process.execPath, [path.join(here, "compare.mjs"), "--reference", designFile, "--theme", "dark", "--out", out, ...extra], {
      maxBuffer: 64 * 1024 * 1024,
    });
    return JSON.parse(stdout);
  };

  before(async () => {
    out = mkdtempSync(path.join(tmpdir(), "pixel-diff-run-"));
    mkdirSync(path.dirname(designFile), { recursive: true });
    mkdirSync(path.dirname(stateSetFile), { recursive: true });
    writeFileSync(
      stateSetFile,
      `export default [
  { name: "match", route: "#match", expect: "stub-match", steps: [] },
  { name: "other", route: "#other", expect: "stub-other", steps: [] },
];`,
    );
    writeFileSync(designFile, stubPage(null));
    await compare();
    const livePng = readFileSync(path.join(out, "match.dark.live.png")).toString("base64");
    writeFileSync(designFile, stubPage(`data:image/png;base64,${livePng}`));
    results = await compare();
  });

  after(() => {
    rmSync(designFile, { force: true });
    rmSync(stateSetFile, { force: true });
    rmSync(out, { recursive: true, force: true });
  });

  test("Given a stub page whose match route shows the live render When comparing Then the matching state has no mismatch", () => {
    // Given
    const state = results.find((r) => r.state === "match");

    // When
    const mismatch = state.mismatch;

    // Then
    assert.equal(mismatch, 0);
  });

  test("Given a stub page whose other route differs from the live render When comparing Then that state reports a mismatch above zero", () => {
    // Given
    const state = results.find((r) => r.state === "other");

    // When
    const mismatch = state.mismatch;

    // Then
    assert.ok(mismatch > 0, `mismatch was ${mismatch}`);
  });

  const compareExit = async (extra) => {
    try {
      const { stderr } = await run(process.execPath, [path.join(here, "compare.mjs"), "--reference", designFile, "--theme", "dark", "--out", out, ...extra], {
        maxBuffer: 64 * 1024 * 1024,
      });
      return { code: 0, lines: stderr.trimEnd().split("\n") };
    } catch (error) {
      return { code: error.code, lines: error.stderr.trimEnd().split("\n") };
    }
  };

  test("Given a mismatching state When running with a max-mismatch below it Then the exit code is 1 and the last line is its FAIL line", async () => {
    // Given
    const mismatch = results.find((r) => r.state === "other").mismatch;

    // When
    const limit = mismatch / 2;
    const result = await compareExit(["--max-mismatch", String(limit)]);

    // Then
    assert.equal(result.code, 1);
    // A fresh render under load can differ from the earlier run by a few pixels, so the exact percentage is not stable.
    const failed = /^FAIL dark other (\d+(?:\.\d+)?)% against design\/00-stub-\d+\.html$/.exec(result.lines.at(-1));
    assert.ok(failed, `last line was: ${result.lines.at(-1)}`);
    assert.ok(Number(failed[1]) > limit);
    assert.equal(result.lines.filter((line) => line.startsWith("FAIL ")).length, 1);
  });

  test("Given a mismatching state When running with a max-mismatch above every state Then the exit code is 0", async () => {
    // Given
    const limit = "100";

    // When
    const result = await compareExit(["--max-mismatch", limit]);

    // Then
    assert.equal(result.code, 0);
  });

  test("Given a mismatching state When running without max-mismatch Then the exit code is 0", async () => {
    // Given
    const flags = [];

    // When
    const result = await compareExit(flags);

    // Then
    assert.equal(result.code, 0);
  });

  test("Given a state far above the design check's limit When running check-design on that reference Then it exits 1 with the state's FAIL line last", async () => {
    // Given
    // An empty ported list keeps the old client's states, and their flakes, out of a test about one failing state.
    const args = [path.join(here, "check-design.mjs"), "--reference", designFile, "--ported", ""];

    // When
    // Keep temporary output inside this run's directory to leave the default untouched.
    const env = { ...process.env, TMPDIR: out, TMP: out, TEMP: out };
    const result = await run(process.execPath, args, { env, maxBuffer: 64 * 1024 * 1024 }).then(
      ({ stderr }) => ({ code: 0, stderr }),
      (error) => ({ code: error.code, stderr: error.stderr }),
    );

    // Then
    assert.equal(result.code, 1, result.stderr);
    assert.match(result.stderr.trimEnd().split("\n").at(-1), /^FAIL dark other \d+(?:\.\d+)?% against design\/00-stub-\d+\.html$/, result.stderr);
  });
});

const runCompare = async (args, env = {}) => {
  try {
    const { stdout, stderr } = await run(process.execPath, [path.join(here, "compare.mjs"), ...args], { env: { ...process.env, ...env }, maxBuffer: 64 * 1024 * 1024 });
    return { code: 0, stdout, stderr };
  } catch (error) {
    return { code: error.code, stdout: error.stdout, stderr: error.stderr };
  }
};

const assertOneSentence = (stderr) => {
  const lines = stderr.trimEnd().split("\n");
  assert.equal(lines.length, 1, stderr);
  assert.ok(!/^\s*at /m.test(stderr), stderr);
};

const modulesMissing = existsSync(path.join(here, "node_modules")) ? false : "pixel-diff tests did NOT run: web/pixel-diff/node_modules is missing";

describe("setup errors", { skip: modulesMissing }, () => {
  let dir;
  let reference;

  const name = `00-stub-setup-${process.pid}`;
  const designFile = path.join(repoRoot, "design", `${name}.html`);
  const stateSetFile = path.join(here, "states", `${name}.mjs`);

  before(() => {
    dir = mkdtempSync(path.join(tmpdir(), "pixel-diff-setup-"));
    reference = path.join(dir, "prototype.html");
    writeFileSync(reference, "");
    writeFileSync(designFile, "<!doctype html><body></body>");
    writeFileSync(stateSetFile, `export default [{ name: "x", route: "#x", expect: "x", steps: [] }];`);
  });

  after(() => {
    rmSync(dir, { recursive: true, force: true });
    rmSync(designFile, { force: true });
    rmSync(stateSetFile, { force: true });
  });

  test("Given a reference with no state set When comparing Then exit code 2 with one sentence naming the file", async () => {
    // Given
    const args = ["--reference", reference];

    // When
    const result = await runCompare(args);

    // Then
    assert.equal(result.code, 2);
    assertOneSentence(result.stderr);
    assert.ok(result.stderr.includes(reference), result.stderr);
    assert.equal(result.stdout, "");
  });

  test("Given a --reference file that does not exist When comparing Then exit code 2 with one sentence on stderr and nothing on stdout", async () => {
    // Given
    const missing = path.join(dir, "missing.html");

    // When
    const result = await runCompare(["--reference", missing]);

    // Then
    assert.equal(result.code, 2);
    assertOneSentence(result.stderr);
    assert.ok(result.stderr.includes(missing), result.stderr);
    assert.equal(result.stdout, "");
  });

  for (const bad of ["abc", "-1"]) {
    test(`Given --max-mismatch ${bad} When comparing Then exit code 2 with one sentence on stderr and nothing on stdout`, async () => {
      // Given
      const args = ["--reference", reference, "--max-mismatch", bad];

      // When
      const result = await runCompare(args);

      // Then
      assert.equal(result.code, 2);
      assertOneSentence(result.stderr);
      assert.ok(result.stderr.includes("--max-mismatch"), result.stderr);
      assert.equal(result.stdout, "");
    });
  }

  test("Given an --only name the state set lacks When comparing Then exit code 2 with one sentence naming it", async () => {
    // Given
    const args = ["--reference", designFile, "--only", "x,nope"];

    // When
    const result = await runCompare(args);

    // Then
    assert.equal(result.code, 2);
    assertOneSentence(result.stderr);
    assert.ok(result.stderr.includes("nope"), result.stderr);
    assert.ok(!result.stderr.includes("x,"), result.stderr);
    assert.equal(result.stdout, "");
  });

  test("Given no launchable Chromium When comparing Then exit code 2 with one sentence naming where Chromium is looked for", async () => {
    // Given
    const empty = mkdtempSync(path.join(dir, "empty-"));
    const env = { PLAYWRIGHT_BROWSERS_PATH: empty, HOME: empty };

    // When
    const result = await runCompare(["--reference", designFile], env);

    // Then
    assert.equal(result.code, 2);
    assertOneSentence(result.stderr);
    assert.ok(result.stderr.includes("PLAYWRIGHT_BROWSERS_PATH"), result.stderr);
    assert.ok(result.stderr.includes("~/.cache/ms-playwright"), result.stderr);
    assert.equal(result.stdout, "");
  });
});

describe("unknown route", { skip: reason ? `pixel-diff tests did NOT run: ${reason}` : false }, () => {
  const name = `00-stub-route-${process.pid}`;
  const designFile = path.join(repoRoot, "design", `${name}.html`);
  const stateSetFile = path.join(here, "states", `${name}.mjs`);
  let out;

  before(() => {
    out = mkdtempSync(path.join(tmpdir(), "pixel-diff-route-"));
    mkdirSync(path.dirname(designFile), { recursive: true });
    mkdirSync(path.dirname(stateSetFile), { recursive: true });
    writeFileSync(stateSetFile, `export default [{ name: "gone", route: "#x", expect: "stub-gone", steps: [] }];`);
    writeFileSync(designFile, "<!doctype html><body></body>");
  });

  after(() => {
    rmSync(designFile, { force: true });
    rmSync(stateSetFile, { force: true });
    rmSync(out, { recursive: true, force: true });
  });

  test("Given a state whose expect is absent from the design page When comparing Then exit code 2 and the message names the route and file", async () => {
    // Given
    const args = ["--reference", designFile, "--theme", "dark", "--out", out];

    // When
    const result = await runCompare(args);

    // Then
    assert.equal(result.code, 2);
    assertOneSentence(result.stderr);
    assert.equal(result.stderr.trim(), `Route #x is not in ${designFile}`);
    assert.equal(result.stdout, "");
  });

  test("Given a --port another server already listens on When comparing Then exit code 2 and the message asks for another port", async () => {
    // Given
    const taken = createServer();
    await new Promise((resolve) => taken.listen(0, "127.0.0.1", resolve));
    const { port } = taken.address();

    // When
    const result = await runCompare(["--reference", designFile, "--theme", "dark", "--out", out, "--port", String(port)]);
    await new Promise((resolve) => taken.close(resolve));

    // Then
    assert.equal(result.code, 2);
    assertOneSentence(result.stderr);
    assert.ok(result.stderr.includes("Pick another --port"), result.stderr);
  });
});

describe("port choice", () => {
  test("Given --port 5123 When choosing the port Then it is 5123 and no free port is picked", async () => {
    // Given
    let picked = 0;
    const pickFree = async () => {
      picked++;
      return 6001;
    };

    // When
    const port = await choosePort("5123", pickFree);

    // Then
    assert.equal(port, 5123);
    assert.equal(picked, 0);
  });

  test("Given no --port When choosing the port Then it is the free port that was picked", async () => {
    // Given
    const pickFree = async () => 6001;

    // When
    const port = await choosePort(undefined, pickFree);

    // Then
    assert.equal(port, 6001);
  });
});

describe("live address", () => {
  const url = "http://127.0.0.1:4701/fixtures.html";

  test("Given a state with scenes and a route When building the live address Then the query names the scenes and the route follows", () => {
    // Given
    const state = { scene: ["empty", "offline"], route: "#work-items" };

    // When
    const address = liveAddress(url, state);

    // Then
    assert.equal(address, `${url}?scene=empty,offline#work-items`);
  });

  test("Given a state with no scene and no route When building the live address Then the address is the page itself", () => {
    // Given
    const state = {};

    // When
    const address = liveAddress(url, state);

    // Then
    assert.equal(address, url);
  });

  test("Given a ported state with scenes on the old world When building the live address Then the query names the scenes and the world", () => {
    // Given
    const state = { scene: ["spawns-back"], route: "", world: "old" };

    // When
    const address = liveAddress(url, state);

    // Then
    assert.equal(address, `${url}?scene=spawns-back&world=old`);
  });
});

describe("local limits", () => {
  test("Given a state CI measured at 0.051% against its 0.05% limit and this machine at 0.038% When deciding the exit under the local limits Then the run fails", () => {
    // Given
    const results = [{ state: "work-items", theme: "dark", mismatch: 0.038 }];

    // When
    const limits = localLimits(0.05, {});
    const decision = exitDecision(results, limits.maxMismatch, limits.perState);

    // Then
    assert.deepEqual(decision.failures, ["FAIL dark work-items 0.038%"]);
  });

  test("Given work-items-empty CI measured at 0.25% and this machine at 0.18% When deciding the exit against a 0.2% own limit under the local limits Then the run fails", () => {
    // Given
    const results = [{ state: "work-items-empty", theme: "dark", mismatch: 0.18 }];

    // When
    const limits = localLimits(0.05, { "work-items-empty": 0.2 });
    const decision = exitDecision(results, limits.maxMismatch, limits.perState);

    // Then
    assert.deepEqual(decision.failures, ["FAIL dark work-items-empty 0.18%"]);
  });

  test("Given a state at 0.0013% and work-items-empty at 0.1765% When deciding the exit under the local limits of the current ones Then the run passes", () => {
    // Given
    const results = [
      { state: "inbox", theme: "dark", mismatch: 0.0013 },
      { state: "work-items-empty", theme: "dark", mismatch: 0.1765 },
    ];

    // When
    const limits = localLimits(0.02, { "work-items-empty": 0.5 });
    const decision = exitDecision(results, limits.maxMismatch, limits.perState);

    // Then
    assert.equal(decision.code, 0, decision.failures.join("\n"));
  });
});

describe("decision over both references", () => {
  const station = (reference) => ({ state: "overview-station", theme: "dark", mismatch: 0.03, reference });

  test("Given overview-station at 0.03% against app.html and a 0.035% limit for app.html only When deciding the exit Then the run passes", () => {
    // Given
    const design = [station("design/refs/app.html")];

    // When
    const decision = combinedDecision(design, [], 0.02, {}, { "overview-station": 0.035 });

    // Then
    assert.equal(decision.code, 0, decision.failures.join("\n"));
  });

  test("Given overview-station at 0.03% against old-client.html and a 0.035% limit for app.html only When deciding the exit Then it fails at the normal limit", () => {
    // Given
    const ported = [station("design/refs/old-client.html")];

    // When
    const decision = combinedDecision([], ported, 0.02, {}, { "overview-station": 0.035 });

    // Then
    assert.deepEqual(decision.failures, ["FAIL dark overview-station 0.03% against design/refs/old-client.html"]);
  });
});

describe("exit decision", () => {
  const state = (mismatch) => ({ state: "inbox", theme: "dark", mismatch });

  test("Given a mismatch equal to the limit When deciding the exit Then the run passes", () => {
    // Given
    const results = [state(1)];

    // When
    const decision = exitDecision(results, 1);

    // Then
    assert.equal(decision.code, 0);
  });

  test("Given one differing pixel of 1440 by 900 When deciding the exit with a limit of 0 Then the run fails", () => {
    // Given
    const results = [{ state: "token", theme: "dark", mismatch: (1 / (1440 * 900)) * 100 }];

    // When
    const decision = exitDecision(results, 0);

    // Then
    assert.equal(decision.code, 1);
  });

  test("Given a mismatch just above the limit When deciding the exit Then the run fails with a FAIL line", () => {
    // Given
    const results = [state(1.001)];

    // When
    const decision = exitDecision(results, 1);

    // Then
    assert.equal(decision.code, 1);
    assert.deepEqual(decision.failures, ["FAIL dark inbox 1.001%"]);
  });

  test("Given a failing result compared against the old client's page When deciding the exit Then its FAIL line names that reference", () => {
    // Given
    const results = [{ ...state(2), reference: "design/refs/old-client.html" }];

    // When
    const decision = exitDecision(results, 1);

    // Then
    assert.deepEqual(decision.failures, ["FAIL dark inbox 2% against design/refs/old-client.html"]);
  });

  test("Given a state with its own limit When deciding the exit Then that state is held to its limit and the others to the run's", () => {
    // Given
    const results = [
      { state: "work-items-empty", theme: "dark", mismatch: 0.4 },
      { state: "inbox", theme: "dark", mismatch: 0.3 },
    ];

    // When
    const decision = exitDecision(results, 0.2, { "work-items-empty": 0.5 });

    // Then
    assert.equal(decision.code, 1);
    assert.deepEqual(decision.failures, ["FAIL dark inbox 0.3%"]);
  });

  test("Given a state above its own limit When deciding the exit Then the run fails on it", () => {
    // Given
    const results = [{ state: "work-items-empty", theme: "dark", mismatch: 0.6 }];

    // When
    const decision = exitDecision(results, 0.2, { "work-items-empty": 0.5 });

    // Then
    assert.deepEqual(decision.failures, ["FAIL dark work-items-empty 0.6%"]);
  });

  test("Given a canvas error When deciding the exit with a limit Then the run fails with the error", () => {
    // Given
    const results = [{ state: "inbox", theme: "light", error: "canvas 1440x900 vs 1440x901" }];

    // When
    const decision = exitDecision(results, 50);

    // Then
    assert.equal(decision.code, 1);
    assert.deepEqual(decision.failures, ["FAIL light inbox canvas 1440x900 vs 1440x901"]);
  });

  test("Given a canvas error and a large mismatch When deciding the exit without a limit Then the run passes", () => {
    // Given
    const results = [state(90), { state: "other", theme: "dark", error: "canvas 1x1 vs 2x2" }];

    // When
    const decision = exitDecision(results, undefined);

    // Then
    assert.equal(decision.code, 0);
  });
});

describe("max-mismatch parsing", () => {
  for (const bad of ["abc", "-1", "", "  "]) {
    test(`Given the value "${bad}" When parsing max-mismatch Then it throws one sentence naming the flag`, () => {
      // When / Then
      assert.throws(() => parseMaxMismatch(bad), /^Error: --max-mismatch must be/);
    });
  }

  test("Given the value 0 When parsing max-mismatch Then the limit is zero", () => {
    // When
    const limit = parseMaxMismatch("0");

    // Then
    assert.equal(limit, 0);
  });

  test("Given no flag When parsing max-mismatch Then there is no limit", () => {
    // When
    const limit = parseMaxMismatch(undefined);

    // Then
    assert.equal(limit, undefined);
  });

  test("Given a negative value after the flag When joining Then it becomes one argument", () => {
    // When
    const argv = joinMaxMismatchValue(["--max-mismatch", "-1", "--theme", "dark"]);

    // Then
    assert.deepEqual(argv, ["--max-mismatch=-1", "--theme", "dark"]);
  });

  test("Given the flag as the last argument When joining Then the value is empty", () => {
    // When
    const argv = joinMaxMismatchValue(["--theme", "dark", "--max-mismatch"]);

    // Then
    assert.deepEqual(argv, ["--theme", "dark", "--max-mismatch="]);
  });

  test("Given the flag followed by another option When joining Then the value is empty", () => {
    // When
    const argv = joinMaxMismatchValue(["--max-mismatch", "--reference", "x"]);

    // Then
    assert.deepEqual(argv, ["--max-mismatch=", "--reference", "x"]);
  });
});
