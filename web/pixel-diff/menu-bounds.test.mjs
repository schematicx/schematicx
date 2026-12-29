import assert from "node:assert/strict";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright-core";
import { startFixturesServer } from "../explore/lib.mjs";
import { browserUnavailable } from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const reason = await browserUnavailable(here);
if (reason) console.error(`\n!!! The menu bounds tests did NOT run: ${reason}. !!!\n`);

describe("a list page's open picker in a narrow window", { skip: reason ? `menu bounds tests did NOT run: ${reason}` : false }, () => {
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

  const routes = [
    "#inbox/ask-menu",
    "#inbox/floor-menu",
    "#issues/status-menu",
    "#issues/floor-menu",
    "#issues/station-menu",
    "#prs/status-menu",
    "#prs/floor-menu",
    "#activity/floor-menu",
    "#activity/event-menu",
  ];

  for (const width of [360, 420]) {
    for (const route of routes) {
      test(`Given a window ${width} wide When ${route} shows Then the page does not scroll sideways`, async () => {
        // Given
        const context = await browser.newContext({ viewport: { width, height: 800 } });
        const page = await context.newPage();

        // When
        await page.goto(`${server.url}${route}`);
        await page.locator('[role="menu"]').first().waitFor({ timeout: 10000 });
        const sizes = await page.locator(".page").first().evaluate((el) => ({ scroll: el.scrollWidth, client: el.clientWidth }));
        await context.close();

        // Then
        assert.ok(sizes.scroll <= sizes.client, `the page is ${sizes.scroll}px wide in a ${sizes.client}px window`);
      });
    }

    test(`Given a window ${width} wide and a floor with a long name picked When the Inbox shows Then the page does not scroll sideways`, async () => {
      // Given
      const context = await browser.newContext({ viewport: { width, height: 800 } });
      const page = await context.newPage();
      await page.goto(`${server.url}#inbox/floor=bugs`);
      const value = page.getByTestId("inbox-floor").locator(".fr-v");
      await value.waitFor({ timeout: 10000 });

      // When
      await value.evaluate((el) => {
        el.textContent = "International Payments Platform Infrastructure and Release Engineering";
      });
      const sizes = await page.locator(".page").first().evaluate((el) => ({ scroll: el.scrollWidth, client: el.clientWidth }));
      await context.close();

      // Then
      assert.ok(sizes.scroll <= sizes.client, `the page is ${sizes.scroll}px wide in a ${sizes.client}px window`);
    });
  }

  test("Given a window 360 wide and an open floor picker When the menu grows wider Then it stays inside the page", async () => {
    // Given
    const context = await browser.newContext({ viewport: { width: 360, height: 800 } });
    const page = await context.newPage();
    await page.goto(`${server.url}#issues/floor-menu`);
    const menu = page.locator('[role="menu"]').first();
    await menu.waitFor({ timeout: 10000 });

    // When
    await menu.evaluate((el) => {
      el.style.width = "320px";
    });
    const inside = () => {
      const pageEl = document.querySelector(".page");
      const menuEl = document.querySelector('[role="menu"]');
      const bounds = pageEl.getBoundingClientRect();
      const right = bounds.left + pageEl.clientLeft + pageEl.clientWidth;
      return pageEl.scrollWidth <= pageEl.clientWidth && menuEl.getBoundingClientRect().right <= right;
    };
    const settled = await page
      .waitForFunction(inside, undefined, { timeout: 2000 })
      .then(() => true)
      .catch(() => false);
    const sizes = await page.evaluate(() => {
      const pageEl = document.querySelector(".page");
      const menuEl = document.querySelector('[role="menu"]');
      return {
        scroll: pageEl.scrollWidth,
        client: pageEl.clientWidth,
        menuRight: menuEl.getBoundingClientRect().right,
        pageRight: pageEl.getBoundingClientRect().left + pageEl.clientLeft + pageEl.clientWidth,
      };
    });
    await context.close();

    // Then
    assert.ok(
      settled,
      `the page is ${sizes.scroll}px wide in a ${sizes.client}px window, the menu ends at ${sizes.menuRight}px and the page at ${sizes.pageRight}px`,
    );
  });
});
