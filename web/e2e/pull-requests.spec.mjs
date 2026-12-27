import { expect, test } from "./fixtures.mjs";
import { seeded } from "./seed.mjs";

// The page opens on Open PRs, and the seed's only PR is merged: an open one would make the engine poll GitHub.
test("Pull requests: Given M-1 ended with PR #7 merged, When opening the merged Pull requests, Then #7's row gives Add x and work item M-1", async ({ signedIn: page, engine }) => {
  // Given
  const { pr, ref, title } = seeded.mergedWorkItem;

  // When
  await page.goto(`${engine.url}#prs/state=merged`);

  // Then
  const row = page.getByTestId(`pr-row-${pr}`);
  await expect(row.locator(".is-title")).toBeVisible();
  await expect(row.locator(".is-title")).toHaveText(`#${pr} ${title}`);
  await expect(row.locator(".is-sub")).toContainText(`Work item ${ref} · Merged`);
});
