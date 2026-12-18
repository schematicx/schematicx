import assert from "node:assert/strict";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright-core";
import { startFixturesServer } from "../explore/lib.mjs";
import { browserUnavailable } from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const reason = await browserUnavailable(here);
if (reason) console.error(`\n!!! The frame layout tests did NOT run: ${reason}. !!!\n`);

describe("the Overview's top bar beside the Expand button", { skip: reason ? `frame layout tests did NOT run: ${reason}` : false }, () => {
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

  const modes = [
    { name: "collapsed at 1440 wide", viewport: { width: 1440, height: 900 }, storage: { factorySideC: "1" } },
    { name: "narrow at 767 wide", viewport: { width: 767, height: 900 }, storage: {} },
  ];

  for (const mode of modes) {
    test(`Given the sidebar ${mode.name} When #overview shows Then the first crumb starts right of the Expand button`, async () => {
      // Given
      const context = await browser.newContext({ viewport: mode.viewport });
      await context.addInitScript((storage) => {
        for (const [key, value] of Object.entries(storage)) localStorage.setItem(key, value);
      }, mode.storage);
      const page = await context.newPage();

      // When
      await page.goto(`${server.url}#overview`);
      const crumb = await page.locator('[data-testid="breadcrumb"] .crumb-factory').boundingBox({ timeout: 10000 });
      const expand = await page.getByRole("button", { name: "Expand sidebar" }).boundingBox({ timeout: 10000 });
      await context.close();

      // Then
      assert.ok(crumb.x >= expand.x + expand.width, `crumb at x=${crumb.x}, Expand button ends at x=${expand.x + expand.width}`);
    });
  }
});
