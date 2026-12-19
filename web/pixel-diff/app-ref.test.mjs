import assert from "node:assert/strict";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath, pathToFileURL } from "node:url";
import { browserUnavailable } from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const design = path.resolve(here, "..", "..", "design", "refs", "app.html");

const reason = await browserUnavailable(here);
if (reason) console.error(`\n!!! The design app reference browser test did NOT run: ${reason}. !!!\n`);

describe("design/refs/app.html", { skip: reason ? `design app reference test did NOT run: ${reason}` : false }, () => {
  let browser;

  before(async () => {
    const { chromium } = await import("playwright-core");
    browser = await chromium.launch();
  });

  after(async () => {
    await browser?.close();
  });

  test("Given the committed design app opened from disk When it shows #issues Then the Issues page renders without a page error and every request stays on file:, data: or blob:", async () => {
    // Given
    const context = await browser.newContext();
    const page = await context.newPage();
    const requests = [];
    const errors = [];
    page.on("request", (request) => requests.push(request.url()));
    page.on("pageerror", (error) => errors.push(error?.message ?? String(error)));

    // When
    await page.goto(`${pathToFileURL(design).href}#issues`);
    await page.locator('[data-testid="page-issues"]').waitFor({ timeout: 15_000 });
    await page.waitForLoadState("networkidle");

    // Then
    const external = requests.filter((url) => !/^(file|data|blob):/.test(url));
    assert.deepEqual(external, [], "the page requested something outside the file");
    assert.deepEqual(errors, [], "the page threw");
    await context.close();
  });
});
