import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import type { MergedPullRequest } from "../lib/usage";
import { parseRoute } from "../router";
import { fakeApi } from "./fakeApi";

// Activity's clock, which the design's sample merged PRs end on: Mon 23 Nov 2026, 14:40.
const CLOCK = new Date(2026, 10, 23, 14, 40).getTime();
const DAY_MS = 86_400_000;

const settle = async () => {
  for (let turn = 0; turn < 6; turn++) await act(() => vi.advanceTimersByTimeAsync(0));
};

// The fixtures' server as the page at `window.location.hash` is served.
const renderApp = () => render(<App api={fakeApi(parseRoute(window.location.hash))} />);

async function mergedPrs(api: ReturnType<typeof fakeApi>): Promise<MergedPullRequest[]> {
  const result = await api.getUsage();
  if (result.kind !== "ok") throw new Error(`usage answer: ${result.kind}`);
  return result.usage.pullRequests;
}

// The chart is 14 days over 648 px; a point is drawn from the PRs of the 3 days before it.
const WINDOW_PX = (3 * 648) / 14;

const point = (text: string): [number, number] => {
  const [x, y, ...rest] = text.split(",").map(Number);
  if (x === undefined || y === undefined || rest.length > 0) throw new Error(`not an x,y pair: ${text}`);
  return [x, y];
};

// C-31's dot and the trend's points in the 3 days after it (where C-31 is in the window), plus the trend's last point.
function trendAfterC31() {
  const c31 = screen.getByTestId("metrics-pr-2002").querySelector(".us-dot")!;
  const dot = { x: Number(c31.getAttribute("cx")), y: Number(c31.getAttribute("cy")) };
  const points = screen.getByTestId("metrics-trend").getAttribute("points")!.split(" ").map(point);
  return { dot, after: points.filter(([x]) => x > dot.x && x < dot.x + WINDOW_PX), last: points[points.length - 1]! };
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "setInterval", "Date"] });
  vi.setSystemTime(CLOCK);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe("the fixture's merged PRs", () => {
  it("Given the fixture fetcher When asking for /api/usage Then the last 2 weeks hold the design's 154 merged PRs", async () => {
    // Given
    const api = fakeApi(parseRoute("#metrics"));

    // When
    const prs = await mergedPrs(api);

    // Then
    const today = new Date(new Date(CLOCK).toDateString()).getTime();
    expect(prs.filter((pr) => pr.mergedAt >= today - 13 * DAY_MS).length).toBe(154);
  });

  it("Given the Activity page open When the sidebar's Metrics row is clicked Then the hash is #metrics and the Metrics page shows under its title", async () => {
    // Given
    window.location.hash = "#activity";
    renderApp();
    await settle();

    // When
    fireEvent.click(screen.getByTestId("nav-metrics"));
    await settle();

    // Then
    expect(window.location.hash).toBe("#metrics");
    expect(screen.getByTestId("page-metrics").querySelector(".top-bar-title")!.textContent).toBe("Metrics");
  });

  it("Given the Metrics page opened on a floor When the sidebar's Metrics row is clicked Then the filters reset to the last 2 weeks of every floor", async () => {
    // Given
    window.location.hash = "#metrics/floor=bugs/period=7d";
    renderApp();
    await settle();

    // When
    fireEvent.click(screen.getByTestId("nav-metrics"));
    await settle();

    // Then
    expect(window.location.hash).toBe("#metrics");
    expect(screen.getByTestId("metrics-floor").getAttribute("aria-label")).toBe("Floor: All");
    expect(screen.getByTestId("metrics-count").textContent).toBe("154");
  });

  it("Given the Metrics page opened on the log scale When the sidebar's Metrics row is clicked Then the hash is #metrics with Linear pressed", async () => {
    // Given
    window.location.hash = "#metrics/scale=log";
    renderApp();
    await settle();

    // When
    fireEvent.click(screen.getByTestId("nav-metrics"));
    await settle();

    // Then
    expect(window.location.hash).toBe("#metrics");
    expect(screen.getByTestId("metrics-scale-linear").getAttribute("aria-pressed")).toBe("true");
  });

  it("Given the address hides small PRs When the page loads Then the 1-line B-14 has no ring and Hide is pressed", async () => {
    // Given
    window.location.hash = "#metrics/small=hide";

    // When
    renderApp();
    await settle();

    // Then
    expect(screen.queryByTestId("metrics-pr-2001")).toBeNull();
    expect(screen.getByTestId("metrics-small-hide").getAttribute("aria-pressed")).toBe("true");
  });

  it("Given the Metrics page hiding small PRs When the sidebar's Metrics row is clicked Then the hash is #metrics and B-14's ring is back", async () => {
    // Given
    window.location.hash = "#metrics/small=hide";
    renderApp();
    await settle();

    // When
    fireEvent.click(screen.getByTestId("nav-metrics"));
    await settle();

    // Then
    expect(window.location.hash).toBe("#metrics");
    expect(screen.getByTestId("metrics-pr-2001").querySelector("circle")!.getAttribute("class")).toBe("us-ring");
  });

  it("Given the Metrics page on the median line When the sidebar's Metrics row is clicked Then the hash is #metrics and the ratio line is drawn", async () => {
    // Given
    window.location.hash = "#metrics/line=median";
    renderApp();
    await settle();

    // When
    fireEvent.click(screen.getByTestId("nav-metrics"));
    await settle();

    // Then
    expect(window.location.hash).toBe("#metrics");
    expect(screen.getByTestId("metrics-line").getAttribute("aria-label")).toBe("Line: Ratio");
    expect(screen.getByTestId("metrics-legend").textContent).toContain("3-day ratio: tokens per 100 lines");
  });

  it("Given the Metrics page on a 7-day window with the line off When the sidebar's Metrics row is clicked Then the hash is #metrics with Ratio and 3 days", async () => {
    // Given
    window.location.hash = "#metrics/line=off/window=7";
    renderApp();
    await settle();

    // When
    fireEvent.click(screen.getByTestId("nav-metrics"));
    await settle();

    // Then
    expect(window.location.hash).toBe("#metrics");
    expect(screen.getByTestId("metrics-line").getAttribute("aria-label")).toBe("Line: Ratio");
    expect(screen.getByTestId("metrics-window").getAttribute("aria-label")).toBe("Window: 3 days");
  });

  it("Given the address names a 7-day window When the fixture's PRs load Then the legend reads 7-day ratio", async () => {
    // Given
    window.location.hash = "#metrics/window=7";

    // When
    renderApp();
    await settle();

    // Then
    expect(screen.getByTestId("metrics-legend").textContent).toContain("7-day ratio: tokens per 100 lines");
  });

  it("Given the default address When the fixture's PRs load Then the ratio line stays under C-31's 150k after it and ends 23 Nov lower still", async () => {
    // Given
    window.location.hash = "#metrics";

    // When
    renderApp();
    await settle();

    // Then
    const { dot, after, last } = trendAfterC31();
    expect(after.length).toBeGreaterThan(4);
    expect(after.every(([, y]) => y > dot.y)).toBe(true);
    expect(last[1]).toBeGreaterThan(after[0]![1]);
  });

  it("Given the weighted median line When the fixture's PRs load Then the line holds C-31's 150k for the three days after it", async () => {
    // Given
    window.location.hash = "#metrics/line=weighted-median";

    // When
    renderApp();
    await settle();

    // Then
    const { dot, after } = trendAfterC31();
    expect(after.length).toBeGreaterThan(4);
    expect(after.every(([, y]) => y === dot.y)).toBe(true);
  });

  it("Given the fixture fetcher When asking for /api/usage Then B-14 is a 1-line bugs PR of 707k tokens merged 18 Nov", async () => {
    // Given
    const api = fakeApi(parseRoute("#metrics"));

    // When
    const prs = await mergedPrs(api);

    // Then
    const pr = prs.find((p) => p.ref === "B-14")!;
    const merged = new Date(pr.mergedAt);
    expect([pr.title, pr.floor, pr.changedLines, merged.getMonth(), merged.getDate()]).toEqual(["Fix a typo in the retry log", "bugs", 1, 10, 18]);
    expect(Object.values(pr.tokens).reduce((sum, n) => sum + n, 0)).toBeCloseTo(707_000);
  });

  it("Given the fixture fetcher When asking for /api/usage Then C-31 is a 7000-line core PR of 10.5M tokens merged 20 Nov", async () => {
    // Given
    const api = fakeApi(parseRoute("#metrics"));

    // When
    const prs = await mergedPrs(api);

    // Then
    const pr = prs.find((p) => p.ref === "C-31")!;
    const merged = new Date(pr.mergedAt);
    expect([pr.title, pr.floor, pr.changedLines, merged.getMonth(), merged.getDate()]).toEqual(["Rewrite the invoice engine", "core", 7000, 10, 20]);
    expect(Object.values(pr.tokens).reduce((sum, n) => sum + n, 0)).toBeCloseTo(10_500_000);
  });

  it("Given the fixture fetcher When asking for /api/usage Then nine core PRs of 38k to 52k per 100 lines merged on 21 to 23 Nov, three a day", async () => {
    // Given
    const api = fakeApi(parseRoute("#metrics"));

    // When
    const prs = await mergedPrs(api);

    // Then
    const added = prs.filter((p) => p.number >= 2003);
    const perHundred = (p: MergedPullRequest) => Math.round((Object.values(p.tokens).reduce((sum, n) => sum + n, 0) * 100) / p.changedLines);
    expect(added.map((p) => [p.floor, new Date(p.mergedAt).getDate(), p.changedLines, perHundred(p)])).toEqual([
      ["core", 21, 90, 38_000],
      ["core", 21, 107, 45_000],
      ["core", 21, 124, 52_000],
      ["core", 22, 141, 44_000],
      ["core", 22, 158, 51_000],
      ["core", 22, 175, 43_000],
      ["core", 23, 192, 50_000],
      ["core", 23, 209, 42_000],
      ["core", 23, 226, 49_000],
    ]);
  });

  it("Given the fixture fetcher When asking for /api/usage Then every PR has a ref and a title and they come oldest first", async () => {
    // Given
    const api = fakeApi(parseRoute("#metrics"));

    // When
    const prs = await mergedPrs(api);

    // Then
    expect(prs.filter((p) => !p.ref || !p.title)).toEqual([]);
    expect(prs.map((p) => p.mergedAt)).toEqual(prs.map((p) => p.mergedAt).sort((a, b) => a - b));
  });

  it("Given the fixture fetcher When asking for /api/usage Then the generated PRs carry the design's refs and titles", async () => {
    // Given
    const api = fakeApi(parseRoute("#metrics"));

    // When
    const prs = await mergedPrs(api);

    // Then
    expect(prs.slice(0, 2).map((p) => [p.number, p.ref, p.title])).toEqual([
      [401, "C-41", "Dark mode for code blocks"],
      [402, "C-42", "Bump eslint to 9"],
    ]);
  });

  it("Given the Activity page open When the sidebar's Metrics row is clicked Then B-14 and C-31 are named by their refs, titles and values", async () => {
    // Given
    window.location.hash = "#activity";
    renderApp();
    await settle();

    // When
    fireEvent.click(screen.getByTestId("nav-metrics"));
    await settle();

    // Then
    expect([screen.getByTestId("metrics-pr-2001").getAttribute("aria-label"), screen.getByTestId("metrics-pr-2002").getAttribute("aria-label")]).toEqual([
      "B-14 · Fix a typo in the retry log · 70.7M per 100 lines · 1 line",
      "C-31 · Rewrite the invoice engine · 150k per 100 lines · 7000 lines",
    ]);
  });

  it("Given the Metrics page on the log scale When the fixture's PRs load Then the axis runs 25k to 400k and B-14 sits under the over-the-top mark", async () => {
    // Given
    window.location.hash = "#metrics/scale=log";

    // When
    renderApp();
    await settle();

    // Then
    const ticks = [...screen.getByTestId("metrics-chart").querySelectorAll("g text.us-ax")].map((t) => t.textContent);
    expect([ticks[0], ticks[ticks.length - 1]]).toEqual(["25k", "400k"]);
    expect(screen.getByTestId("metrics-over-2001")).toBeTruthy();
  });
});
