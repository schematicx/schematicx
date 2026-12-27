import { expect, test } from "./fixtures.mjs";
import { seeded } from "./seed.mjs";

test("Metrics: Given M-1 ended with PR #7, whose squash commit an hour ago origin has, When opening #metrics and hovering #7's dot, Then it is the only dot and its card gives M-1, Add x, 36k per 100 lines and 25 lines", async ({ signedIn: page, engine }) => {
  // Given
  const { pr, ref, title, lines } = seeded.mergedWorkItem;
  await expect
    .poll(async () => (await (await page.request.get(`${engine.url}api/usage`)).json()).pullRequests?.length ?? 0, {
      message: "the start sweep measured the seeded PR",
      timeout: 15_000,
    })
    .toBeGreaterThan(0);

  // When
  await page.goto(`${engine.url}#metrics`);
  await page.getByTestId(`metrics-pr-${pr}`).hover();

  // Then
  await expect(page.locator("[data-testid^=metrics-pr-]")).toHaveCount(1);
  const card = page.getByTestId("metrics-card");
  await expect(card.locator(".us-card-ref")).toBeVisible();
  await expect(card.locator(".us-card-ref")).toHaveText(ref);
  await expect(card.locator(".us-card-title")).toHaveText(title);
  await expect(card.locator(".us-card-v")).toHaveText("36k per 100 lines");
  await expect(card.locator(".us-card-meta")).toHaveText(new RegExp(`^${lines} lines · merged `));
});
