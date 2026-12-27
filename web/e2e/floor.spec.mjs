import { expect, test } from "./fixtures.mjs";
import { seeded } from "./seed.mjs";

test("Floor: Given the minimal factory with M-2 failed at answer, When clicking its floor in the building, Then the map shows the Answer station holding M-2's chip", async ({ signedIn: page, engine }) => {
  // Given
  const { key, station, stationTitle } = seeded.factory;
  await page.goto(`${engine.url}#overview`);

  // When
  await page.getByTestId(`floor-label-${key}`).click();

  // Then
  const card = page.getByTestId(`station-${station}`);
  await expect(card.locator(".station-label")).toBeVisible();
  await expect(card.locator(".station-label")).toHaveText(stationTitle);
  await expect(card.locator(".chip")).toHaveText(seeded.failedWorkItem.ref);
});
