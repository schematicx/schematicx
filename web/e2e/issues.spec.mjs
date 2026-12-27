import { expect, test } from "./fixtures.mjs";
import { seeded } from "./seed.mjs";

test("Issues: Given M-1 ended with PR #7, When opening Work items from the sidebar, Then its row gives M-1 and Add x", async ({ signedIn: page }) => {
  // Given
  const { ref, title } = seeded.mergedWorkItem;

  // When
  await page.getByTestId("nav-issues").click();

  // Then
  const row = page.getByTestId(`issue-row-${seeded.factory.key}-${ref}`);
  await expect(row.locator(".is-title")).toBeVisible();
  await expect(row.locator(".is-title")).toContainText(ref);
  await expect(row.locator(".is-title")).toContainText(title);
});
