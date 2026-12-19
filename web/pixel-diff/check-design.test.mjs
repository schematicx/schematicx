import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { browserUnavailable } from "./lib.mjs";

const run = promisify(execFile);
const here = path.dirname(fileURLToPath(import.meta.url));
const designDir = path.resolve(here, "..", "..", "design");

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

describe("check-design ported list", () => {
  test("Given a ported name the old client's state set lacks When running check-design Then it fails with a message naming it", async () => {
    // Given
    const args = ["--ported", "no-such-old-state"];

    // When
    const result = await runCheckDesign(args);

    // Then
    assert.equal(result.code, 1, result.stderr);
    assert.match(result.stderr, /ported list names states .*old-client\.mjs lacks: no-such-old-state\./);
  });

  test("Given the old client's state set without frame-metrics When running check-design on its own ported list Then it fails naming frame-metrics", async () => {
    // Given
    const dir = mkdtempSync(path.join(tmpdir(), "pixel-diff-old-states-"));
    const oldStates = path.join(dir, "old-client.mjs");
    const real = JSON.stringify(path.join(here, "states", "old-client.mjs"));
    writeFileSync(oldStates, `import states, { targets } from ${real};\nexport { targets };\nexport default states.filter((s) => s.name !== "frame-metrics");\n`);

    // When
    const result = await runCheckDesign(["--old-states", oldStates]);
    rmSync(dir, { recursive: true, force: true });

    // Then
    assert.equal(result.code, 1, result.stderr);
    assert.match(result.stderr, /ported list names states .*old-client\.mjs lacks: frame-metrics\./);
  });
});

describe("check-design with a ported state", { skip: reason ? `pixel-diff tests did NOT run: ${reason}` : false }, () => {
  let dir;
  let result;
  let results;

  // `overview` is also an app.html state, so the run shows it moved off that reference. Its route differs from its
  // goto, so a page that opens at the route without playing the steps ends at the wrong hash. `overview-station` is on
  // the list of names whose app.html state stays until the map's port.
  before(async () => {
    dir = mkdtempSync(path.join(tmpdir(), "pixel-diff-ported-"));
    const oldStates = path.join(dir, "old-states.mjs");
    const state = (name) => `{ name: "${name}", scene: ["agents"], route: "#issues", expect: "building", steps: [{ goto: "#overview" }] }`;
    writeFileSync(oldStates, `export default [${state("overview")}, ${state("overview-station")}];`);
    const out = path.join(dir, "out");
    result = await runCheckDesign(["--ported", "overview,overview-station", "--old-states", oldStates, "--out", out]);
    results = JSON.parse(readFileSync(path.join(out, "results.json"), "utf8"));
  });

  after(() => rmSync(dir, { recursive: true, force: true }));

  test("Given overview on the ported list When running check-design Then overview is compared against old-client.html only", () => {
    // Given
    const overview = results.filter((r) => r.state === "overview");

    // When
    const references = [...new Set(overview.map((r) => r.reference))];

    // Then
    assert.deepEqual(references, ["design/refs/old-client.html"]);
  });

  test("Given overview on the ported list When running check-design Then overview is compared in dark and in light", () => {
    // Given
    const overview = results.filter((r) => r.state === "overview");

    // When
    const themes = overview.map((r) => r.theme).sort();

    // Then
    assert.deepEqual(themes, ["dark", "light"]);
  });

  test("Given overview on the ported list When running check-design Then every other state is compared against app.html", () => {
    // Given
    const others = results.filter((r) => r.state !== "overview" && r.state !== "overview-station");

    // When
    const references = [...new Set(others.map((r) => r.reference))];

    // Then
    assert.ok(others.length > 0);
    assert.deepEqual(references, ["design/refs/app.html"]);
  });

  test("Given overview-station on the ported list and still on app.html When running check-design Then it is compared against both references", () => {
    // Given
    const station = results.filter((r) => r.state === "overview-station");

    // When
    const references = [...new Set(station.map((r) => r.reference))].sort();

    // Then
    assert.deepEqual(references, ["design/refs/app.html", "design/refs/old-client.html"]);
  });

  test("Given a ported state with a scene and a goto step When running check-design Then both pages open on its scene, the live one on the old world, and end at the step's hash", () => {
    // Given
    const { pages } = results.find((r) => r.state === "overview");

    // When
    const ends = [pages.reference, pages.live];

    // Then
    assert.match(ends[0], /\/design\/refs\/old-client\.html\?scene=agents#overview$/);
    assert.match(ends[1], /\?scene=agents&world=old#overview$/);
  });

  test("Given a ported state When check-design prints its result lines Then the state's line names old-client.html", () => {
    // Given
    const lines = result.stderr.split("\n");

    // When
    const line = lines.find((l) => /^dark\s+overview\s/.test(l));

    // Then
    assert.match(line ?? "", /design\/refs\/old-client\.html$/);
  });
});

describe("check-design with Chromium", { skip: reason ? `pixel-diff tests did NOT run: ${reason}` : false }, () => {
  const copies = [];

  // A copy of the design with `css` added to its head, as design/<temp>/app.html so it keeps the app state set.
  const designWith = (css) => {
    const dir = mkdtempSync(path.join(designDir, ".check-design-"));
    copies.push(dir);
    const html = readFileSync(path.join(designDir, "refs", "app.html"), "utf8");
    const file = path.join(dir, "app.html");
    writeFileSync(file, html.replace("</head>", `<style>${css}</style></head>`));
    return file;
  };

  after(() => {
    for (const dir of copies) rmSync(dir, { recursive: true, force: true });
  });

  test("Given a design without the Activity row in the sidebar When running check-design on it Then it passes, as the frame is exempt", async () => {
    // Given
    const reference = designWith('[data-testid="nav-activity"] { display: none !important; }');

    // When
    const result = await runCheckDesign(["--reference", reference]);

    // Then
    assert.equal(result.code, 0, result.stderr);
  });

  test("Given a reference file that does not exist When running check-design Then it exits with the compare's setup-error code 2", async () => {
    // Given
    const reference = path.join(here, "no-such-design.html");

    // When
    const result = await runCheckDesign(["--reference", reference]);

    // Then
    assert.equal(result.code, 2, result.stderr);
  });
});
