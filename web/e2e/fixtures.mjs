import { test as base, expect } from "@playwright/test";

export { expect };

// A 401 from /api/session is how the client learns it is not signed in (or that a pasted token is wrong), and Chromium
// logs every 4xx response as a console error.
function isSessionRefusal(message) {
  return message.text().includes("status of 401") && URL.parse(message.location().url)?.pathname === "/api/session";
}

/** Collects the console errors and uncaught exceptions of a page from now on, for a test to check after its body. */
export function watchErrors(page) {
  const errors = [];
  page.on("console", (message) => {
    if (message.type() !== "error" || isSessionRefusal(message)) return;
    errors.push(`console error: ${message.text()} (${message.location().url})`);
  });
  page.on("pageerror", (error) => errors.push(`page error: ${error.message}`));
  return errors;
}

// Every page fails its test on a console error or an uncaught exception in the browser, checked after the test body.
// `engine` is the seeded engine of the suite; `signedIn` is `page` after pasting its token.
export const test = base.extend({
  engine: async ({}, provide) => {
    await provide({ url: process.env.E2E_BASE_URL, token: process.env.E2E_TOKEN });
  },
  page: async ({ page }, provide) => {
    const errors = watchErrors(page);
    await provide(page);
    expect(errors, `the browser logged errors on ${page.url()}`).toEqual([]);
  },
  signedIn: async ({ page, engine }, provide) => {
    await page.goto(engine.url);
    await page.getByTestId("token-input").fill(engine.token);
    await page.getByTestId("token-continue").click();
    await expect(page.getByTestId("token-card")).toHaveCount(0);
    await provide(page);
  },
});
