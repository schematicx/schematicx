import { expect, test, watchErrors } from "./fixtures.mjs";
import { seeded } from "./seed.mjs";

// Headless Chromium may report a background tab as visible; such a tab is made hidden the way a browser shows it.
function hideTab() {
  if (document.visibilityState !== "visible") return;
  Object.defineProperty(document, "visibilityState", { configurable: true, get: () => "hidden" });
  Object.defineProperty(document, "hidden", { configurable: true, get: () => true });
  document.dispatchEvent(new Event("visibilitychange"));
}

test("Many tabs: Given seven hidden tabs of the same engine, two of them on M-1's page, When the front tab opens the minimal floor and then #metrics, Then it shows the Answer station card and #7's dot", async ({ signedIn: page, engine }) => {
  // Given
  const { key, station, stationTitle } = seeded.factory;
  const { pr, title } = seeded.mergedWorkItem;
  await expect
    .poll(async () => (await (await page.request.get(`${engine.url}api/usage`)).json()).pullRequests?.length ?? 0, {
      message: "the start sweep measured the seeded PR",
      timeout: 15_000,
    })
    .toBeGreaterThan(0);
  const { items } = await (await page.request.get(`${engine.url}api/work-items`)).json();
  const merged = items.find((item) => item.title === title);
  const hashes = ["#issues", "#overview", "#issues", "#overview", "#issues", `#work-item/${merged.id}`, `#work-item/${merged.id}`];
  const tabs = [];
  // On a client that keeps its streams while hidden, the later tabs never get a connection to load, and this fails.
  await Promise.all(
    hashes.map(async (hash) => {
      const tab = await page.context().newPage();
      tabs.push({ tab, errors: watchErrors(tab) });
      await tab.addInitScript(hideTab);
      await tab.goto(`${engine.url}${hash}`);
      await expect(tab.getByTestId("inbox-tile")).toBeVisible();
      if (hash.startsWith("#work-item/")) await expect(tab.getByTestId("page-ticket")).toBeVisible();
    }),
  );
  await page.bringToFront();

  // When
  await page.goto(`${engine.url}#overview`);
  await page.getByTestId(`floor-label-${key}`).click();

  // Then
  const card = page.getByTestId(`station-${station}`);
  await expect(card.locator(".station-label")).toBeVisible();
  await expect(card.locator(".station-label")).toHaveText(stationTitle);

  // When
  await page.goto(`${engine.url}#metrics`);

  // Then
  await expect(page.getByTestId(`metrics-pr-${pr}`)).toBeVisible();
  for (const { tab, errors } of tabs) expect(errors, `the browser logged errors on ${tab.url()}`).toEqual([]);
});
