import { expect, test } from "./fixtures.mjs";
import { seeded } from "./seed.mjs";

test("Building: Given the minimal factory with M-2 failed at answer, When opening the building from the sidebar, Then its floor is named Minimal and answer's block shows a red dot", async ({ signedIn: page }) => {
  // Given
  const { key, name, station } = seeded.factory;

  // When
  await page.getByTestId("nav-overview").click();

  // Then
  await expect(page.getByTestId(`floor-label-${key}`)).toBeVisible();
  await expect(page.getByTestId(`floor-label-${key}`)).toContainText(name);
  await expect(page.getByTestId(`bld-dot-${key}-${station}`)).toHaveClass(/\bfail\b/);
});
