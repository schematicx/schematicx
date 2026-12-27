import { expect, test } from "./fixtures.mjs";
import { seeded } from "./seed.mjs";

test("Inbox: Given M-2 failed at answer and waiting for Retry, When opening Inbox from the sidebar, Then its row gives Fix y and Answer's failure reason", async ({ signedIn: page }) => {
  // Given
  const { ref, title, failure } = seeded.failedWorkItem;

  // When
  await page.getByTestId("inbox-tile").click();

  // Then
  const row = page.getByTestId(`inbox-row-${ref}`);
  await expect(row.locator(".is-title")).toBeVisible();
  await expect(row.locator(".is-title")).toHaveText(`${ref} ${title}`);
  await expect(row.locator(".is-sub")).toHaveText(`${seeded.factory.stationTitle} · ${failure}`);
});
