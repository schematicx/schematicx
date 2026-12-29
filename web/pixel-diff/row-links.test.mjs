import assert from "node:assert/strict";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright-core";
import { startFixturesServer } from "../explore/lib.mjs";
import { browserUnavailable } from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const reason = await browserUnavailable(here);
if (reason) console.error(`\n!!! The row links tests did NOT run: ${reason}. !!!\n`);

describe("a list row with its GitHub issue", { skip: reason ? `row links tests did NOT run: ${reason}` : false }, () => {
  let server;
  let browser;

  before(async () => {
    server = await startFixturesServer();
    browser = await chromium.launch();
  });

  after(async () => {
    await browser?.close();
    await server?.stop();
  });

  test("Given the Issues list with a row's button focused When Tab is pressed Then focus is on that row's issue link", async () => {
    // Given
    const context = await browser.newContext();
    const page = await context.newPage();
    await page.goto(`${server.url}#issues`);
    const row = page.locator(".row-item").first();
    const link = row.locator(".row-links a").first();
    await link.waitFor({ timeout: 10000 });
    await row.locator("button").first().focus();

    // When
    await page.keyboard.press("Tab");

    // Then
    const focused = await link.evaluate((el) => ({ isFocused: el === document.activeElement, href: el.getAttribute("href") }));
    await context.close();
    assert.match(focused.href, /^https:\/\/github\.com\/[^/]+\/[^/]+\/issues\/\d+$/);
    assert.ok(focused.isFocused, "focus is not on the row's issue link after Tab");
  });
});
