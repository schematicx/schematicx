import assert from "node:assert/strict";
import { existsSync } from "node:fs";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { watchPageErrors } from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));

async function browserUnavailable() {
  if (!existsSync(path.join(here, "node_modules"))) return "web/pixel-diff/node_modules is missing";
  const { chromium } = await import("playwright-core");
  return existsSync(chromium.executablePath()) ? undefined : "no Chromium is installed for playwright-core";
}

const reason = await browserUnavailable();
if (reason) console.error(`\n!!! The page error watcher browser tests did NOT run: ${reason}. !!!\n`);

describe("the page error watcher", { skip: reason ? `page error watcher tests did NOT run: ${reason}` : false }, () => {
  let browser;

  before(async () => {
    const { chromium } = await import("playwright-core");
    browser = await chromium.launch();
  });

  after(async () => {
    await browser?.close();
  });

  test("Given a page that throws 50 ms after loading When the watcher waits for an element that never appears Then it rejects within 5 s with the page's message", async () => {
    // Given
    const context = await browser.newContext();
    const page = await context.newPage();
    const watcher = watchPageErrors(page);
    await page.setContent('<div id=root></div><script>setTimeout(() => { throw new Error("fail fast probe") }, 50)</script>');
    const started = Date.now();

    // When
    const outcome = await watcher.waitFor(page.locator("[data-testid=never]")).then(
      () => ({ resolved: true }),
      (error) => ({ resolved: false, message: error.message }),
    );

    // Then
    const elapsed = Date.now() - started;
    assert.equal(outcome.resolved, false, "the wait resolved although the element never appeared");
    assert.match(outcome.message, /fail fast probe/);
    assert.ok(elapsed < 5000, `the wait took ${elapsed} ms`);
    await context.close();
  });

  test("Given a page that adds the element 50 ms after loading and throws nothing When the watcher waits for it Then the wait resolves", async () => {
    // Given
    const context = await browser.newContext();
    const page = await context.newPage();
    const watcher = watchPageErrors(page);
    await page.setContent(
      '<div id=root></div><script>setTimeout(() => { document.getElementById("root").innerHTML = "<p data-testid=ready>ready</p>" }, 50)</script>',
    );

    // When
    const waited = watcher.waitFor(page.locator("[data-testid=ready]"), { timeout: 5000 });

    // Then
    await assert.doesNotReject(waited);
    await context.close();
  });
});
