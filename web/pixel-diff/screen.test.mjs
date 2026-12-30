import assert from "node:assert/strict";
import { createServer } from "node:http";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { targets } from "./states/app.mjs";
import { browserUnavailable, openStatePage, STEP_WAIT_MS } from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));

// The state page's own clock is paused, so a worker times each delay in real time.
const later = (ms, then) => `new Worker(URL.createObjectURL(new Blob(["setTimeout(() => postMessage(0), ${ms})"]))).onmessage = () => { ${then} };`;

// The Metrics page's top bar and area, drawn LATE_MS after the page opens.
const LATE_MS = 1500;
const latePage = `<!doctype html><html><body style="margin:0"><div id="root"><nav>Sidebar</nav><main style="position:fixed;left:300px;top:0;right:0;bottom:0"></main></div>
<script>${later(LATE_MS, `document.querySelector("main").innerHTML = '<div data-testid="page-metrics"><div class="top-bar" style="height:48px">Metrics</div></div>';`)}</script></body></html>`;

// The Metrics page is there at once, and a stylesheet that paints it green, linked once the page has loaded, comes
// LATE_MS later.
const lateStylesPage = `<!doctype html><html><body><div id="root"><div data-testid="page-metrics">Metrics</div></div>
<script>
  addEventListener("load", () => {
    const link = document.createElement("link");
    link.rel = "stylesheet";
    link.href = "/late.css";
    document.head.append(link);
  });
</script></body></html>`;

// The Metrics page and its top bar.
const barPage = `<!doctype html><html><body style="margin:0"><div id="root"><main style="position:fixed;left:300px;top:0;right:0;bottom:0">
<div data-testid="page-metrics"><div class="top-bar" style="height:48px">Metrics</div></div></main></div></body></html>`;

// The page's clock is paused, so a synchronous request to a slow answer holds its main thread, as a loaded machine can.
const BUSY_MS = 2500;
const holdMainThread = () => {
  const request = new XMLHttpRequest();
  request.open("GET", "/slow", false);
  request.send();
};

const PAGES = {
  "/late": latePage,
  "/late-styles": lateStylesPage,
  "/never": `<!doctype html><html><body><div id="root"><main></main></div></body></html>`,
  "/bar": barPage,
};

const reason = await browserUnavailable(here);
if (reason) console.error(`\n!!! The screen tests did NOT run: ${reason}. !!!\n`);

describe("waiting for a state's screen before its picture", { skip: reason ? `screen tests did NOT run: ${reason}` : false }, () => {
  let browser;
  let server;
  let base;

  before(async () => {
    const { chromium } = await import("playwright-core");
    browser = await chromium.launch();
    server = createServer((request, response) => {
      const pathname = new URL(request.url, "http://localhost").pathname;
      if (pathname === "/slow") {
        setTimeout(() => response.end(""), BUSY_MS);
        return;
      }
      if (pathname === "/late.css") {
        setTimeout(() => {
          response.writeHead(200, { "content-type": "text/css" });
          response.end('[data-testid="page-metrics"] { color: rgb(0, 128, 0); }');
        }, LATE_MS);
        return;
      }
      const body = PAGES[pathname];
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

  test("Given a page that draws the Metrics page 1.5 s after it opens When waiting for the page-metrics screen Then its top bar is there", async () => {
    // Given
    const { context, page, waitForScreen } = await openStatePage(browser, `${base}/late`, { theme: "dark" });

    // When
    await waitForScreen("page-metrics");

    // Then
    assert.equal(await page.locator("main .top-bar").count(), 1);
    await context.close();
  });

  test("Given a page whose stylesheet comes 1.5 s after the Metrics page When waiting for the page-metrics screen Then the page has its styles", async () => {
    // Given
    const { context, page, waitForScreen } = await openStatePage(browser, `${base}/late-styles`, { theme: "dark" });

    // When
    await waitForScreen("page-metrics");

    // Then
    assert.equal(await page.getByTestId("page-metrics").evaluate((element) => getComputedStyle(element).color), "rgb(0, 128, 0)");
    await context.close();
  });

  test("Given a page that never draws the Metrics page When waiting for the page-metrics screen Then it fails within the step wait naming page-metrics", async () => {
    // Given
    const { context, waitForScreen } = await openStatePage(browser, `${base}/never`, { theme: "dark" });
    const started = Date.now();

    // When
    const waited = waitForScreen("page-metrics");

    // Then
    await assert.rejects(waited, /^Error: the page never showed page-metrics/);
    const elapsed = Date.now() - started;
    assert.ok(elapsed < STEP_WAIT_MS + 5000, `the wait took ${elapsed} ms`);
    await context.close();
  });

  test("Given a page with its top bar whose main thread is held for 2.5 s while it is measured When measuring the page area Then the area starts below the top bar", async () => {
    // Given
    const { context, page } = await openStatePage(browser, `${base}/bar`, { theme: "dark" });
    // Not awaited: the page runs it before the calls that measure, which then wait on it.
    const held = page.evaluate(holdMainThread);

    // When
    const area = await targets.pageArea(page, "live");

    // Then
    await held;
    assert.deepEqual(area, { x: 300, y: 48, width: 1140, height: 852 });
    await context.close();
  });
});
