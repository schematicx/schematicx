import assert from "node:assert/strict";
import { createServer } from "node:http";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { a11yDecision, checkStates } from "./check-a11y.mjs";
import { startFixturesServer } from "../explore/lib.mjs";
import { browserUnavailable, openStatePage, playSteps, STEP_WAIT_MS } from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));

// A stand-in for the fixture page: Go sets the hash, and 300 ms after the hashchange the search field is replaced by a
// new one, as `show()` builds a new page. A worker times the delay, since the state page's own clock is paused.
const fixturePage = ({ recordsShown, records = true, rebuilds = true }) => `<!doctype html>
<html><body><div id="root"><button data-testid="go">Go</button><input data-testid="search"></div>
<script>
  const record = () => { ${records ? "document.documentElement.dataset.shown = location.hash;" : ""} };
  record();
  const worker = new Worker(URL.createObjectURL(new Blob(["onmessage = () => setTimeout(() => postMessage(0), 300)"])));
  worker.onmessage = () => {
    const field = document.createElement("input");
    field.dataset.testid = "search";
    field.dataset.built = "after-hashchange";
    document.querySelector("[data-testid=search]").replaceWith(field);
    ${recordsShown ? "record();" : ""}
  };
  document.querySelector("[data-testid=go]").addEventListener("click", () => { location.hash = "#issues/q=zzz"; });
  ${rebuilds ? 'addEventListener("hashchange", () => worker.postMessage(0));' : ""}
</script></body></html>`;

const PAGES = {
  "/shows": fixturePage({ recordsShown: true }),
  "/never-shows": fixturePage({ recordsShown: false }),
  "/design": fixturePage({ recordsShown: false, records: false, rebuilds: false }),
};

const STEPS = [{ click: "go" }, { type: "zzz", into: "search" }];
const resolve = (page) => (name) => page.getByTestId(name);
const noGoto = async () => assert.fail("no goto step was played");

const reason = await browserUnavailable(here);
if (reason) console.error(`\n!!! The shown-address browser tests did NOT run: ${reason}. !!!\n`);

describe("waiting for the fixture page to show a step's address", { skip: reason ? `shown-address tests did NOT run: ${reason}` : false }, () => {
  let browser;
  let server;
  let base;

  before(async () => {
    const { chromium } = await import("playwright-core");
    browser = await chromium.launch();
    server = createServer((request, response) => {
      const body = PAGES[new URL(request.url, "http://localhost").pathname];
      response.writeHead(body === undefined ? 404 : 200, { "content-type": "text/html" });
      response.end(body ?? "");
    });
    await new Promise((listening) => server.listen(0, "127.0.0.1", listening));
    base = `http://127.0.0.1:${server.address().port}`;
  });

  after(async () => {
    await browser?.close();
    await new Promise((closed) => (server ? server.close(closed) : closed()));
  });

  test("Given a page that builds a new search field 300 ms after a click changes the address When typing right after the click Then the text is in the new field", async () => {
    // Given
    const { context, page, gotoHash, waitForShown } = await openStatePage(browser, `${base}/shows`, { theme: "dark", watchErrors: true, showsAddress: true });

    // When
    await playSteps(STEPS, resolve(page), gotoHash, waitForShown);

    // Then
    const field = page.getByTestId("search");
    assert.deepEqual(
      { built: await field.getAttribute("data-built"), value: await field.inputValue() },
      { built: "after-hashchange", value: "zzz" },
    );
    await context.close();
  });

  test("Given a page that never shows the address a click goes to When its state is played Then it fails within the step wait with the state and the address", async () => {
    // Given
    const state = { name: "issues-search-empty", steps: STEPS };
    const violationsOf = async (played) => {
      const { context, page, gotoHash, waitForShown } = await openStatePage(browser, `${base}/never-shows`, { theme: "dark", watchErrors: true, showsAddress: true });
      try {
        await playSteps(played.steps, resolve(page), gotoHash, waitForShown);
        return [];
      } finally {
        await context.close();
      }
    };
    const started = Date.now();

    // When
    const results = await checkStates([{ theme: "dark", state }], 1, violationsOf);

    // Then
    const elapsed = Date.now() - started;
    const [failure] = a11yDecision(results, []).failures;
    assert.match(failure ?? "", /^FAIL dark issues-search-empty the fixture page never showed #issues\/q=zzz/);
    assert.ok(elapsed < STEP_WAIT_MS + 5000, `the state took ${elapsed} ms`);
  });

  test("Given a page with no data-shown that follows the hash without a rebuild, as the design app does When a click changes the address and text is typed Then the field holds the text", async () => {
    // Given
    const { context, page, waitForShown } = await openStatePage(browser, `${base}/design`, { theme: "dark" });

    // When
    await playSteps(STEPS, resolve(page), noGoto, waitForShown);

    // Then
    assert.equal(await page.getByTestId("search").inputValue(), "zzz");
    await context.close();
  });
});

describe("the fixture page's mark of the address it has built", { skip: reason ? `fixture shown-address tests did NOT run: ${reason}` : false }, () => {
  let browser;
  let server;

  before(async () => {
    const { chromium } = await import("playwright-core");
    server = await startFixturesServer();
    browser = await chromium.launch();
  });

  after(async () => {
    await browser?.close();
    await server?.stop();
  });

  const open = async (route) => {
    const opened = await openStatePage(browser, server.url, { theme: "dark", world: "old", watchErrors: true, showsAddress: true });
    await opened.gotoHash(route);
    await opened.waitForShown();
    return opened;
  };

  const replaced = [
    {
      name: "Given #issues When the App replaces the address with #issues/q=abc Then the page marks #issues/q=abc at once",
      move: () => window.history.replaceState(window.history.state, "", "#issues/q=abc"),
      marked: "#issues/q=abc",
    },
    {
      name: "Given #issues When the address moves to #work-item/w-6 and is replaced before its hashchange Then the page still marks #issues",
      move: () => {
        window.location.hash = "#work-item/w-6";
        window.history.replaceState(window.history.state, "", "#work-item/w-6/back=issues");
      },
      marked: "#issues",
    },
  ];
  for (const { name, move, marked } of replaced) {
    test(name, async () => {
      // Given
      const { context, page } = await open("#issues");

      // When
      const mark = await page.evaluate(`(${move})(), document.documentElement.dataset.shown`);

      // Then
      assert.equal(mark, marked);
      await context.close();
    });
  }
});
