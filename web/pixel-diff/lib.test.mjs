import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { choosePort, liveAddress, loadStateSet, playSteps } from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));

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
  // A stand-in for a browser page: a click or hover leaves the pointer over its target.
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
  const shownAtOnce = async () => {};

  test("Given a goto step and a type step When playing them Then the page reopens at the hash and the text goes into its target", async () => {
    // Given
    const { page, resolve } = fakePage();
    const opened = [];
    const steps = [{ goto: "#new" }, { type: "payments", into: "nameInput" }];

    // When
    await playSteps(steps, resolve, async (hash) => opened.push(hash), shownAtOnce);

    // Then
    assert.deepEqual({ opened, filled: page.filled }, { opened: ["#new"], filled: { nameInput: "payments" } });
  });

  // Plays the steps up to the first held wait and returns what that wait is on and what the page shows meanwhile.
  const playUntilHeld = async (steps) => {
    const { page, resolve } = fakePage();
    const playing = playSteps(steps, resolve, noGoto, shownAtOnce);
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

describe("the demo page's state set", () => {
  test("Given the demo page's state set When loading it Then every state and every step target is accepted", async () => {
    // Given
    const file = path.join(here, "states", "app.mjs");

    // When
    const { states } = await loadStateSet(file);

    // Then
    assert.ok(states.length > 0);
  });

  test("Given the token page's states in the demo page's state set When looking at their steps Then each opens its hash and waits on what the state shows", async () => {
    // Given
    const { states } = await loadStateSet(path.join(here, "states", "app.mjs"));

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

  test("Given the Allow page's states in the demo page's state set When looking at their steps Then each opens its brief's hash and waits on the card", async () => {
    // Given
    const { states } = await loadStateSet(path.join(here, "states", "app.mjs"));

    // When
    const allows = states.filter((state) => state.name === "allow" || state.name.startsWith("allow-"));

    // Then
    const brief = ["read", "read-some-write", "all-write", "all-write-override", "adding", "custom-expiry", "allowed", "denied", "invalid"];
    assert.deepEqual(
      allows.map((state) => ({ name: state.name, steps: state.steps })),
      [
        { name: "allow", steps: [{ goto: "#allow" }, { wait: "allowCard" }] },
        ...brief.map((name) => ({ name: `allow-${name}`, steps: [{ goto: `#allow/state=${name}` }, { wait: "allowCard" }] })),
      ],
    );
  });

  test("Given the demo page's states that type into a page's search When looking at their steps Then each waits on its result after the typing", async () => {
    // Given
    const { states } = await loadStateSet(path.join(here, "states", "app.mjs"));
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

  test("Given a state with scenes on the old world When building the live address Then the query names the scenes and the world", () => {
    // Given
    const state = { scene: ["spawns-back"], route: "", world: "old" };

    // When
    const address = liveAddress(url, state);

    // Then
    assert.equal(address, `${url}?scene=spawns-back&world=old`);
  });
});

