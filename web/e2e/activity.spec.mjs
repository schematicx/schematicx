import { expect, test } from "./fixtures.mjs";
import { seeded } from "./seed.mjs";

test("Activity: Given M-2's run at answer failed with claude exited 1, When opening Activity from the sidebar, Then a row names M-2 and Fix y and tells the failure", async ({ signedIn: page }) => {
  // Given
  const { ref, title, failure } = seeded.failedWorkItem;

  // When
  await page.getByTestId("nav-activity").click();

  // Then
  const row = page.getByTestId("activity-row").filter({ hasText: ref });
  await expect(row.locator(".ac-title")).toBeVisible();
  await expect(row.locator(".ac-title")).toHaveText(title);
  await expect(row.locator(".ac-what")).toHaveText(`failed at ${seeded.factory.station}: ${failure}`);
});
