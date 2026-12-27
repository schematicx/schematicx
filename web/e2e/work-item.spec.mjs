import { expect, test } from "./fixtures.mjs";
import { seeded } from "./seed.mjs";

test("Work item: Given M-1 ended with PR #7 after a run at answer, When clicking its row in Work items, Then its page gives Add x and a Done banner that opens Answer", async ({ signedIn: page, engine }) => {
  // Given
  const { ref, title, pr } = seeded.mergedWorkItem;
  await page.goto(`${engine.url}#issues`);

  // When
  await page.getByTestId(`issue-row-${seeded.factory.key}-${ref}`).click();

  // Then
  await expect(page.locator(".ticket-head-title")).toBeVisible();
  await expect(page.locator(".ticket-head-title")).toContainText(title);
  const banner = page.getByRole("region", { name: "Status" });
  await expect(banner.locator(".banner-title")).toHaveText("Done");
  await expect(banner.locator(".banner-body")).toContainText(`Merged PR #${pr} into main.`);
  await expect(banner.getByRole("button")).toHaveText(`Open ${seeded.factory.stationTitle}`);
});
