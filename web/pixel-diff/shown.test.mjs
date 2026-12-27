import assert from "node:assert/strict";
import { existsSync } from "node:fs";
import { createServer } from "node:http";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { a11yDecision, checkStates } from "./check-a11y.mjs";
import { openStatePage, playSteps, STEP_WAIT_MS } from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));

async function browserUnavailable() {
  if (!existsSync(path.join(here, "node_modules"))) return "web/pixel-diff/node_modules is missing";
  const { chromium } = await import("playwright-core");
  return existsSync(chromium.executablePath()) ? undefined : "no Chromium is installed for playwright-core";
}

// A stand-in for the fixture page: Go sets the hash, and 300 ms after the hashchange the search field is replaced by a
// new one, as `show()` builds a new page. A worker times the delay, since the state page's own clock is paused.
const fixturePage = ({ recordsShown, records = true }) => `<!doctype html>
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
  addEventListener("hashchange", () => worker.postMessage(0));
</script></body></html>`;

const PAGES = {
  "/shows": fixturePage({ recordsShown: true }),
  "/never-shows": fixturePage({ recordsShown: false }),
  "/design": fixturePage({ recordsShown: false, records: false }),
};

const STEPS = [{ click: "go" }, { type: "zzz", into: "search" }];
const resolve = (page) => (name) => page.getByTestId(name);
const noGoto = async () => assert.fail("no goto step was played");

const reason = await browserUnavailable();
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
    const { context, page, gotoHash, waitForShown } = await openStatePage(browser, `${base}/shows`, { theme: "dark", watchErrors: true });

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
      const { context, page, gotoHash, waitForShown } = await openStatePage(browser, `${base}/never-shows`, { theme: "dark", watchErrors: true });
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

  test("Given a page with no data-shown, as the design app is When a click changes the address Then the next step plays without waiting for it", async () => {
    // Given
    const { context, page, waitForShown } = await openStatePage(browser, `${base}/design`, { theme: "dark" });
    const started = Date.now();

    // When
    await playSteps([{ click: "go" }], resolve(page), noGoto, waitForShown);

    // Then
    const elapsed = Date.now() - started;
    assert.ok(elapsed < STEP_WAIT_MS / 2, `the click step took ${elapsed} ms`);
    await context.close();
  });
});
