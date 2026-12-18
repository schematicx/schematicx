import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { sampleUsage as designSampleUsage } from "../../../design/src/data/usage";
import { App } from "../App";
import type { MergedPullRequest } from "../lib/usage";
import { parseRoute } from "../router";
import { fakeApi } from "./fakeApi";
import { sampleUsage } from "./usage";

// The design's Metrics clock, which the sample merged PRs end on: Mon 23 Nov 2026, 14:40 in the browser's local time.
const NOW = new Date(2026, 10, 23, 14, 40).getTime();
const DAY_MS = 86_400_000;

// The chart is 14 days over 648 px; a point is drawn from the PRs of the 3 days before it.
const WINDOW_PX = (3 * 648) / 14;

const identity = (prs: { ref: string | null; title: string; mergedAt: number }[]) => prs.map(({ ref, title, mergedAt }) => ({ ref, title, mergedAt }));

const tokens = (pr: MergedPullRequest) => Object.values(pr.tokens).reduce((sum, n) => sum + n, 0);

async function fixturePrs(): Promise<MergedPullRequest[]> {
  const result = await fakeApi(parseRoute("#metrics")).getUsage();
  if (result.kind !== "ok") throw new Error(`usage answer: ${result.kind}`);
  return result.usage.pullRequests;
}

// Opens `hash` against the fixtures' server and waits for the Metrics page or Work items.
async function open(hash: string) {
  window.location.hash = hash;
  render(<App api={fakeApi(parseRoute(hash))} />);
  await screen.findByTestId(hash.startsWith("#metrics") ? "page-metrics" : "work-items-list");
}

async function clickMetricsRow() {
  fireEvent.click(screen.getByTestId("nav-metrics"));
  await vi.waitFor(() => expect(window.location.hash).toBe("#metrics"));
  await screen.findByTestId("page-metrics");
}

// C-31's dot and the trend's points in the 3 days after it (where C-31 is in the window), plus the trend's last point.
function trendAfterC31() {
  const c31 = screen.getByTestId("metrics-pr-2002").querySelector(".us-dot")!;
  const dot = { x: Number(c31.getAttribute("cx")), y: Number(c31.getAttribute("cy")) };
  const points = screen.getByTestId("metrics-trend").getAttribute("points")!.split(" ").map((pair) => pair.split(",").map(Number) as [number, number]);
  return { dot, after: points.filter(([x]) => x > dot.x && x < dot.x + WINDOW_PX), last: points[points.length - 1]! };
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(NOW);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  window.location.hash = "";
});

describe("the usage fixture", () => {
  it("Given the design's and the client's sample When both are drawn on the same day Then they hold the same PRs by ref, title and date", () => {
    // Given
    const repo = "acme/layout-studio";

    // When
    const client = sampleUsage(NOW, repo);
    const design = designSampleUsage(NOW, repo);

    // Then
    expect(identity(client)).toEqual(identity(design));
  });

  it("Given the fake API When asking for /api/usage Then it answers the three factories and the sample's PRs with mergedAt as RFC 3339 times", async () => {
    // Given
    const api = fakeApi(parseRoute("#metrics"));

    // When
    const result = await api.getUsage();

    // Then
    if (result.kind !== "ok") throw new Error(`usage answer: ${result.kind}`);
    expect(result.usage.factories.map((f) => [f.key, f.letter, f.stations.length])).toEqual([["bugs", "B", 4], ["core", "C", 8], ["minimal", "M", 4]]);
    expect(identity(result.usage.pullRequests)).toEqual(identity(sampleUsage(NOW, "acme/layout-studio")));
  });

  it("Given the fake API When asking for /api/usage Then the last 2 weeks hold the design's 154 merged PRs", async () => {
    // Given
    const today = new Date(new Date(NOW).toDateString()).getTime();

    // When
    const prs = await fixturePrs();

    // Then
    expect(prs.filter((pr) => pr.mergedAt >= today - 13 * DAY_MS).length).toBe(154);
  });

  it("Given the fake API When asking for /api/usage Then B-14 is a 1-line bugs PR of 707k tokens merged 18 Nov", async () => {
    // Given
    const ref = "B-14";

    // When
    const prs = await fixturePrs();

    // Then
    const pr = prs.find((p) => p.ref === ref)!;
    const merged = new Date(pr.mergedAt);
    expect([pr.title, pr.factory, pr.changedLines, merged.getMonth(), merged.getDate()]).toEqual(["Fix a typo in the retry log", "bugs", 1, 10, 18]);
    expect(tokens(pr)).toBeCloseTo(707_000);
  });

  it("Given the fake API When asking for /api/usage Then C-31 is a 7000-line core PR of 10.5M tokens merged 20 Nov", async () => {
    // Given
    const ref = "C-31";

    // When
    const prs = await fixturePrs();

    // Then
    const pr = prs.find((p) => p.ref === ref)!;
    const merged = new Date(pr.mergedAt);
    expect([pr.title, pr.factory, pr.changedLines, merged.getMonth(), merged.getDate()]).toEqual(["Rewrite the invoice engine", "core", 7000, 10, 20]);
    expect(tokens(pr)).toBeCloseTo(10_500_000);
  });

  it("Given the fake API When asking for /api/usage Then nine core PRs of 38k to 52k per 100 lines merged on 21 to 23 Nov, three a day", async () => {
    // Given
    const perHundred = (p: MergedPullRequest) => Math.round((tokens(p) * 100) / p.changedLines);

    // When
    const prs = await fixturePrs();

    // Then
    const added = prs.filter((p) => p.number >= 2003);
    expect(added.map((p) => [p.factory, new Date(p.mergedAt).getDate(), p.changedLines, perHundred(p)])).toEqual([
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

  it("Given the fake API When asking for /api/usage Then every PR has a ref and a title and they come oldest first", async () => {
    // Given
    const api = fakeApi(parseRoute("#metrics"));

    // When
    const result = await api.getUsage();

    // Then
    if (result.kind !== "ok") throw new Error(`usage answer: ${result.kind}`);
    const prs = result.usage.pullRequests;
    expect(prs.filter((p) => !p.ref || !p.title)).toEqual([]);
    expect(prs.map((p) => p.mergedAt)).toEqual(prs.map((p) => p.mergedAt).sort((a, b) => a - b));
  });

  it("Given the fake API When asking for /api/usage Then the generated PRs carry the design's refs and titles", async () => {
    // Given
    const first = 2;

    // When
    const prs = await fixturePrs();

    // Then
    expect(prs.slice(0, first).map((p) => [p.number, p.ref, p.title])).toEqual([
      [401, "C-41", "Dark mode for code blocks"],
      [402, "C-42", "Bump eslint to 9"],
    ]);
  });
});

describe("the Metrics page on the fixtures", () => {
  it("Given Work items open When the sidebar's Metrics row is clicked Then the Metrics page shows under its top bar title and its row is current", async () => {
    // Given
    await open("#work-items");

    // When
    await clickMetricsRow();

    // Then
    expect(screen.getByTestId("page-metrics")).toBeTruthy();
    expect(screen.getByTestId("top-bar").textContent).toBe("Metrics");
    expect(screen.getByTestId("nav-metrics").getAttribute("aria-current")).toBe("true");
    expect(screen.getByTestId("nav-issues").getAttribute("aria-current")).toBe("false");
  });

  it("Given the address #usage When the app opens Then Work items show, not the Metrics page", async () => {
    // Given
    const hash = "#usage";

    // When
    await open(hash);

    // Then
    expect(screen.queryByTestId("page-metrics")).toBeNull();
    expect(screen.getByTestId("nav-metrics").getAttribute("aria-current")).toBe("false");
  });

  it("Given Work items open When the sidebar's Metrics row is clicked Then B-14 and C-31 are named by their refs, titles and values", async () => {
    // Given
    await open("#work-items");

    // When
    await clickMetricsRow();

    // Then
    expect([screen.getByTestId("metrics-pr-2001").getAttribute("aria-label"), screen.getByTestId("metrics-pr-2002").getAttribute("aria-label")]).toEqual([
      "B-14 · Fix a typo in the retry log · 70.7M per 100 lines · 1 line",
      "C-31 · Rewrite the invoice engine · 150k per 100 lines · 7000 lines",
    ]);
  });

  it("Given the Metrics page opened on a factory When the sidebar's Metrics row is clicked Then the filters reset to the last 2 weeks of every factory", async () => {
    // Given
    await open("#metrics/factory=bugs/period=7d");

    // When
    await clickMetricsRow();

    // Then
    await vi.waitFor(() => expect(screen.getByTestId("metrics-factory").getAttribute("aria-label")).toBe("Factory: All"));
    expect(screen.getByTestId("metrics-count").textContent).toBe("154");
  });

  it("Given the Metrics page opened on the log scale When the sidebar's Metrics row is clicked Then Linear is pressed", async () => {
    // Given
    await open("#metrics/scale=log");

    // When
    await clickMetricsRow();

    // Then
    await vi.waitFor(() => expect(screen.getByTestId("metrics-scale-linear").getAttribute("aria-pressed")).toBe("true"));
  });

  it("Given the address hides small PRs When the page loads Then the 1-line B-14 has no ring and Hide is pressed", async () => {
    // Given
    const hash = "#metrics/small=hide";

    // When
    await open(hash);

    // Then
    expect(screen.queryByTestId("metrics-pr-2001")).toBeNull();
    expect(screen.getByTestId("metrics-small-hide").getAttribute("aria-pressed")).toBe("true");
  });

  it("Given the Metrics page hiding small PRs When the sidebar's Metrics row is clicked Then B-14's ring is back", async () => {
    // Given
    await open("#metrics/small=hide");

    // When
    await clickMetricsRow();

    // Then
    const ring = await screen.findByTestId("metrics-pr-2001");
    expect(ring.querySelector("circle")!.getAttribute("class")).toBe("us-ring");
  });

  it("Given the Metrics page on the median line When the sidebar's Metrics row is clicked Then the ratio line is drawn", async () => {
    // Given
    await open("#metrics/line=median");

    // When
    await clickMetricsRow();

    // Then
    await vi.waitFor(() => expect(screen.getByTestId("metrics-line").getAttribute("aria-label")).toBe("Line: Ratio"));
    expect(screen.getByTestId("metrics-legend").textContent).toContain("3-day ratio: tokens per 100 lines");
  });

  it("Given the Metrics page on a 7-day window with the line off When the sidebar's Metrics row is clicked Then Ratio and 3 days are picked", async () => {
    // Given
    await open("#metrics/line=off/window=7");

    // When
    await clickMetricsRow();

    // Then
    await vi.waitFor(() => expect(screen.getByTestId("metrics-line").getAttribute("aria-label")).toBe("Line: Ratio"));
    expect(screen.getByTestId("metrics-window").getAttribute("aria-label")).toBe("Window: 3 days");
  });

  it("Given the address names a 7-day window When the fixture's PRs load Then the legend reads 7-day ratio", async () => {
    // Given
    const hash = "#metrics/window=7";

    // When
    await open(hash);

    // Then
    expect(screen.getByTestId("metrics-legend").textContent).toContain("7-day ratio: tokens per 100 lines");
  });

  it("Given the default address When the fixture's PRs load Then the ratio line stays under C-31's 150k after it and ends 23 Nov lower still", async () => {
    // Given
    const hash = "#metrics";

    // When
    await open(hash);

    // Then
    const { dot, after, last } = trendAfterC31();
    expect(after.length).toBeGreaterThan(4);
    expect(after.every(([, y]) => y > dot.y)).toBe(true);
    expect(last[1]).toBeGreaterThan(after[0]![1]);
  });

  it("Given the weighted median line When the fixture's PRs load Then the line holds C-31's 150k for the three days after it", async () => {
    // Given
    const hash = "#metrics/line=weighted-median";

    // When
    await open(hash);

    // Then
    const { dot, after } = trendAfterC31();
    expect(after.length).toBeGreaterThan(4);
    expect(after.every(([, y]) => y === dot.y)).toBe(true);
  });

  it("Given the Metrics page on the log scale When the fixture's PRs load Then the axis runs 25k to 400k and B-14 sits under the over-the-top mark", async () => {
    // Given
    const hash = "#metrics/scale=log";

    // When
    await open(hash);

    // Then
    const ticks = [...screen.getByTestId("metrics-chart").querySelectorAll("g text.us-ax")].map((t) => t.textContent);
    expect([ticks[0], ticks[ticks.length - 1]]).toEqual(["25k", "400k"]);
    expect(screen.getByTestId("metrics-over-2001")).toBeTruthy();
  });
});
