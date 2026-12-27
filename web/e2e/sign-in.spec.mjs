import { expect, test } from "./fixtures.mjs";
import { seeded } from "./seed.mjs";

test("Sign-in: Given the seeded engine, When a person pastes its token, Then the app lists the seeded work item", async ({ page, engine }) => {
  // Given
  await page.goto(engine.url);

  // When
  await page.getByTestId("token-input").fill(engine.token);
  await page.getByTestId("token-continue").click();

  // Then
  await expect(page.getByTestId("token-card")).toHaveCount(0);
  const row = page.getByTestId("issue-row-minimal-M-1");
  await expect(row).toBeVisible();
  await expect(row).toContainText(`${seeded.mergedWorkItem.ref} ${seeded.mergedWorkItem.title}`);
});
