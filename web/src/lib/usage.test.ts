import { describe, expect, it } from "vitest";
import {
  axisDays,
  calendarMonths,
  factoryCounts,
  inHistory,
  monthWeeks,
  prValue,
  rangeKey,
  spendingStations,
  tokensLabel,
  usagePoints,
  usageRange,
  linearScale,
  logScale,
  median,
  scaleValues,
  usageRatio,
  usageSummary,
  weightedMedian,
  type MergedPullRequest,
  type UsagePoint,
} from "./usage";
import { sampleUsage } from "../fixtures/usage";

// Mon 23 Nov 2026, 14:40 in the browser's local time.
const NOW = new Date(2026, 10, 23, 14, 40).getTime();
const at = (day: number, hour = 12, month = 10) => new Date(2026, month, day, hour).getTime();
const day = (date: number, month = 10) => new Date(2026, month, date).getTime();

let next = 100;
const pr = (mergedAt: number, perHundred: number, patch: Partial<MergedPullRequest> = {}): MergedPullRequest => {
  const changedLines = patch.changedLines ?? 100;
  return { repo: "o/r", number: ++next, ref: `C-${next}`, title: "A change", factory: "core", mergedAt, changedLines, tokens: { build: (perHundred * changedLines) / 100 }, ...patch };
};

const point = (value: number, changedLines: number): UsagePoint => ({ pr: pr(at(22), value, { changedLines }), value, x: 0.5 });

describe("the measure", () => {
  it("Given a PR's tokens over its stations When valued Then it is every station's tokens per 100 changed lines", () => {
    // Given
    const merged = pr(at(23), 0, { changedLines: 200, tokens: { build: 150_000, review: 50_000 } });

    // When
    const value = prValue(merged, null);

    // Then
    expect(value).toBe(100_000);
  });

  it("Given a station picked When a PR is valued Then only that station's tokens count, and a station it skipped gives no value", () => {
    // Given
    const merged = pr(at(23), 0, { changedLines: 200, tokens: { build: 150_000, review: 50_000 } });

    // When
    const values = [prValue(merged, "review"), prValue(merged, "spec")];

    // Then
    expect(values).toEqual([25_000, null]);
  });

  it("Given values with weights When taking the weighted median Then it is the value holding the middle of the weight", () => {
    // Given
    const values = [
      { value: 10, weight: 1 },
      { value: 50, weight: 1 },
      { value: 30, weight: 5 },
    ];

    // When
    const median = weightedMedian(values);

    // Then
    expect(median).toBe(30);
  });

  it("Given equal weights split evenly When taking the weighted median Then it is the value at which the sum reaches half", () => {
    // Given
    const values = [80, 10, 40, 20].map((value) => ({ value, weight: 3 }));

    // When
    const median = weightedMedian(values);

    // Then
    expect(median).toBe(20);
  });

  it("Given the design's sample When listing its merged PRs Then some changed fewer than 20 lines", () => {
    // Given
    const repo = "o/r";

    // When
    const prs = sampleUsage(NOW, repo);

    // Then
    expect(prs.some((p) => p.changedLines < 20)).toBe(true);
  });

  it("Given a big PR and two small ones in the period When summarised Then the median follows the PR with most lines", () => {
    // Given
    const prs = [pr(at(22), 50_000, { changedLines: 40 }), pr(at(22), 60_000, { changedLines: 40 }), pr(at(23), 200_000, { changedLines: 500 })];

    // When
    const { median } = usageSummary(prs, { factory: null, station: null }, "7d", NOW, "ratio");

    // Then
    expect(median).toBe(200_000);
  });

  it("Given a PR under 20 changed lines When summarised Then it is a dot but out of the median, the change and the line", () => {
    // Given
    const prs = [pr(at(10), 80_000), pr(at(22), 100_000), pr(at(23), 900_000, { changedLines: 19 })];

    // When
    const summary = usageSummary(prs, { factory: null, station: null }, "7d", NOW, "ratio");

    // Then
    expect(summary.points.map((p) => p.pr.changedLines)).toEqual([100, 19]);
    expect(summary.median).toBe(100_000);
    expect(summary.trend.every(([, m]) => m === 100_000)).toBe(true);
  });

  it("Given PRs in the 7 days before the period When summarised Then the change compares the two medians in whole percent", () => {
    // Given
    const prs = [pr(at(14), 100_000), pr(at(20), 91_000)];

    // When
    const summary = usageSummary(prs, { factory: null, station: null }, "7d", NOW, "ratio");

    // Then
    expect([summary.before, summary.change]).toEqual([100_000, -9]);
  });

  it("Given no PR before the period When summarised Then there is no change figure", () => {
    // Given
    const prs = [pr(at(20), 91_000)];

    // When
    const summary = usageSummary(prs, { factory: null, station: null }, "7d", NOW, "ratio");

    // Then
    expect([summary.before, summary.change]).toEqual([null, null]);
  });

  it("Given a PR two days before the period When summarised Then the 3-day line starts at the left edge from it", () => {
    // Given
    const prs = [pr(at(15), 70_000), pr(at(19), 90_000)];

    // When
    const { trend } = usageSummary(prs, { factory: null, station: null }, "7d", NOW, "ratio");

    // Then
    expect(trend[0]).toEqual([0, 70_000]);
  });
});

describe("the trend line's window", () => {
  const all = { factory: null, station: null };
  // Quarter-day samples from `from` up to but not including `to`.
  const samples = (from: number, to: number) => Array.from({ length: (to - from) * 4 }, (_, i) => from + i / 4);

  it.each([1, 3, 7] as const)(
    "Given one counted PR merged at noon on the period's third day When summarised over a %i-day window Then the line holds it from its merge until exactly that many days later",
    (window) => {
      // Given: 14d ends 23 Nov, so it starts 10 Nov and a lone PR at noon on 12 Nov sits at x = 2.5.
      const prs = [pr(at(12), 80_000)];

      // When
      const { trend } = usageSummary(prs, all, "14d", NOW, "ratio", window);

      // Then
      expect(trend).toEqual(samples(2.5, 2.5 + window).map((x) => [x, 80_000]));
    },
  );

  it.each([1, 3, 7] as const)(
    "Given one counted PR merged at noon %i days before the period When summarised over that window Then the line starts at the left edge from it",
    (window) => {
      // Given: 14d starts 10 Nov, so the PR sits at x = 0.5 - window.
      const prs = [pr(at(10 - window), 80_000)];

      // When
      const { trend } = usageSummary(prs, all, "14d", NOW, "ratio", window);

      // Then
      expect(trend).toEqual([
        [0, 80_000],
        [0.25, 80_000],
      ]);
    },
  );
});

describe("the trend line", () => {
  const all = { factory: null, station: null };
  // In the last 3 days: 40k and 60k on 100 lines each, then 200k on 300 lines and 100k on 100 lines.
  const lastDays = () => [pr(at(22, 10), 40_000), pr(at(22, 12), 60_000), pr(at(23, 9), 200_000, { changedLines: 300 }), pr(at(23, 11), 100_000)];

  it("Given three values When taking the plain median Then it is the middle one", () => {
    // Given
    const values = [30, 10, 20];

    // When
    const middle = median(values);

    // Then
    expect(middle).toBe(20);
  });

  it("Given four values When taking the plain median Then it is the mean of the middle two", () => {
    // Given
    const values = [40, 10, 30, 20];

    // When
    const middle = median(values);

    // Then
    expect(middle).toBe(25);
  });

  it("Given no values When taking the plain median Then there is none", () => {
    // Given
    const values: number[] = [];

    // When
    const middle = median(values);

    // Then
    expect(middle).toBeNull();
  });

  it("Given PRs of 100 and 300 lines When taking their ratio Then it is their tokens × 100 ÷ their lines", () => {
    // Given
    const points = [point(50_000, 100), point(200_000, 300)];

    // When
    const ratio = usageRatio(points);

    // Then
    expect(ratio).toBe(162_500);
  });

  it("Given a counted PR and one under 20 lines When taking their ratio Then the small PR is left out", () => {
    // Given
    const points = [point(50_000, 100), point(900_000, 10)];

    // When
    const ratio = usageRatio(points);

    // Then
    expect(ratio).toBe(50_000);
  });

  it("Given only PRs under 20 lines When taking their ratio Then there is none", () => {
    // Given
    const points = [point(900_000, 10)];

    // When
    const ratio = usageRatio(points);

    // Then
    expect(ratio).toBeNull();
  });

  it("Given two PRs spending at review When taking the ratio for review Then only their review tokens count", () => {
    // Given
    const prs = [pr(at(22), 0, { changedLines: 100, tokens: { build: 30_000, review: 10_000 } }), pr(at(23), 0, { changedLines: 400, tokens: { build: 90_000, review: 50_000 } })];
    const points = usagePoints(prs, { factory: null, station: "review" }, day(17), day(23));

    // When
    const ratio = usageRatio(points);

    // Then
    expect(ratio).toBe(12_000);
  });

  it("Given four PRs in the last 3 days When summarised with the ratio line Then its last point is their tokens per 100 lines", () => {
    // Given
    const prs = lastDays();

    // When
    const { trend } = usageSummary(prs, all, "7d", NOW, "ratio");

    // Then
    expect(trend.at(-1)![1]).toBeCloseTo(133_333.33, 1);
  });

  it("Given four PRs in the last 3 days When summarised with the weighted median line Then its last point holds the middle line", () => {
    // Given
    const prs = lastDays();

    // When
    const { trend } = usageSummary(prs, all, "7d", NOW, "weighted-median");

    // Then
    expect(trend.at(-1)![1]).toBe(100_000);
  });

  it("Given four PRs in the last 3 days When summarised with the median line Then its last point is the mean of the middle two values", () => {
    // Given
    const prs = lastDays();

    // When
    const { trend } = usageSummary(prs, all, "7d", NOW, "median");

    // Then
    expect(trend.at(-1)![1]).toBe(80_000);
  });

  it("Given four PRs in the last 3 days When summarised with the line off Then there is no trend", () => {
    // Given
    const prs = lastDays();

    // When
    const { trend } = usageSummary(prs, all, "7d", NOW, "off");

    // Then
    expect(trend).toEqual([]);
  });

  it("Given four PRs in the last 3 days When summarised with each line Then the headline median is the weighted one every time", () => {
    // Given
    const prs = lastDays();
    const lines = ["ratio", "weighted-median", "median", "off"] as const;

    // When
    const medians = lines.map((line) => usageSummary(prs, all, "7d", NOW, line).median);

    // Then
    expect(medians).toEqual([100_000, 100_000, 100_000, 100_000]);
  });
});

describe("placing PRs", () => {
  it("Given three PRs merged on one day When placed Then they spread across the day in merge order", () => {
    // Given
    const prs = [pr(at(23, 15), 1), pr(at(23, 9), 1), pr(at(23, 11), 1)];

    // When
    const points = usagePoints(prs, { factory: null, station: null }, day(17), day(23));

    // Then
    expect(points.map((p) => [p.pr.mergedAt, p.x])).toEqual([
      [at(23, 9), 6 + 1 / 6],
      [at(23, 11), 6.5],
      [at(23, 15), 6 + 5 / 6],
    ]);
  });

  it("Given a factory picked When placed Then the other factory's PRs leave and the rest keep their place in the day", () => {
    // Given
    const prs = [pr(at(23, 9), 1, { factory: "bugs" }), pr(at(23, 11), 1)];

    // When
    const points = usagePoints(prs, { factory: "core", station: null }, day(23), day(23));

    // Then
    expect(points.map((p) => p.x)).toEqual([0.75]);
  });

  it("Given a day of three PRs, one with no tokens at the picked station When placed Then the other two keep their place in the day", () => {
    // Given
    const prs = [pr(at(23, 9), 1), pr(at(23, 11), 0, { tokens: { review: 5_000 } }), pr(at(23, 15), 1)];

    // When
    const points = usagePoints(prs, { factory: null, station: "build" }, day(17), day(23));

    // Then
    expect(points.map((p) => [p.pr.mergedAt, p.x])).toEqual([
      [at(23, 9), 6 + 1 / 6],
      [at(23, 15), 6 + 5 / 6],
    ]);
  });

  it("Given a day of three PRs, one that changed no line When placed Then the other two keep their place in the day", () => {
    // Given
    const prs = [pr(at(23, 9), 1), pr(at(23, 11), 0, { changedLines: 0, tokens: { build: 5_000 } }), pr(at(23, 15), 1)];

    // When
    const points = usagePoints(prs, { factory: null, station: null }, day(17), day(23));

    // Then
    expect(points.map((p) => [p.pr.mergedAt, p.x])).toEqual([
      [at(23, 9), 6 + 1 / 6],
      [at(23, 15), 6 + 5 / 6],
    ]);
  });

  it("Given PRs on two factories When counting the Factory menu Then each factory and All count the period's PRs", () => {
    // Given
    const prs = [pr(at(23), 1, { factory: "bugs" }), pr(at(22), 1), pr(at(1), 1)];
    const range = usageRange("7d", NOW, prs);

    // When
    const counts = factoryCounts(prs, null, range, ["bugs", "core", "minimal"]);

    // Then
    expect(counts).toEqual({ "": 2, bugs: 1, core: 1, minimal: 0 });
  });
});

describe("the period", () => {
  const history = [pr(at(1), 1)];

  it("Given a preset When read Then it ends today and spans its days", () => {
    // Given
    const period = "30d";

    // When
    const range = usageRange(period, NOW, history);

    // Then
    expect([range.first, range.last, range.days]).toEqual([day(25, 9), day(23), 30]);
  });

  it("Given a range inside the history When read Then it is taken as it is", () => {
    // Given
    const period = "2026-11-12..2026-11-16";

    // When
    const range = usageRange(period, NOW, history);

    // Then
    expect([range.first, range.last, range.days]).toEqual([day(12), day(16), 5]);
  });

  it("Given ranges backwards, before the history, past today or unreadable When read Then each is the last 2 weeks", () => {
    // Given
    const periods = ["2026-11-16..2026-11-12", "2026-10-01..2026-11-05", "2026-11-20..2026-11-30", "2026-11-31..2026-12-01", "90d"];

    // When
    const ranges = periods.map((p) => usageRange(p, NOW, history));

    // Then
    expect(ranges.every((r) => r.first === day(10) && r.last === day(23))).toBe(true);
  });

  it("Given a range When written as a route value Then it is two ISO days", () => {
    // Given
    const [first, last] = [day(12), day(16)];

    // When
    const key = rangeKey(first, last);

    // Then
    expect(key).toBe("2026-11-12..2026-11-16");
  });

  it("Given 7, 14 and 30 days When labelling the x axis Then every day, every second and every fifth are named, counted back from the last", () => {
    // Given
    const spans = [7, 14, 30];

    // When
    const labelled = spans.map(axisDays);

    // Then
    expect(labelled).toEqual([
      [6, 5, 4, 3, 2, 1, 0],
      [13, 11, 9, 7, 5, 3, 1],
      [29, 24, 19, 14, 9, 4],
    ]);
  });

  it("Given 60 days When labelling the x axis Then every tenth day is named, counted back from the last", () => {
    // Given
    const days = 60;

    // When
    const labelled = axisDays(days);

    // Then
    expect(labelled).toEqual([59, 49, 39, 29, 19, 9]);
  });

  it("Given 31 days When labelling the x axis Then it still names every fifth day", () => {
    // Given
    const days = 31;

    // When
    const labelled = axisDays(days);

    // Then
    expect(labelled).toEqual([30, 25, 20, 15, 10, 5, 0]);
  });
});

describe("the calendar", () => {
  const history = [pr(at(25, 12, 8), 1), pr(at(20), 1)];
  const lastTwoWeeks = { period: "14d", first: day(10), last: day(23), days: 14 };

  it("Given November 2026 When laid out in weeks Then 6 blanks precede the Sunday the 1st and its 30 days follow", () => {
    // Given
    const month = "2026-11";

    // When
    const weeks = monthWeeks(month);

    // Then
    const cells = weeks.flat();
    expect(weeks[0]!.slice(0, 7)).toEqual([null, null, null, null, null, null, day(1)]);
    expect(cells.filter((cell) => cell !== null)).toEqual(Array.from({ length: 30 }, (_, i) => day(i + 1)));
  });

  it("Given a history from 25 Sep When asked about days around it Then the day before the oldest merge and tomorrow are outside", () => {
    // Given
    const days = [day(24, 8), day(25, 8), day(23), day(24)];

    // When
    const inside = days.map((d) => inHistory(d, NOW, history));

    // Then
    expect(inside).toEqual([false, true, true, false]);
  });

  it("Given no month in the route When the calendar opens on the last 2 weeks Then it shows October and November, › off", () => {
    // Given
    const month = null;

    // When
    const months = calendarMonths(lastTwoWeeks, month, NOW, history);

    // Then
    expect(months).toEqual({ left: "2026-10", right: "2026-11", canPrev: true, canNext: false });
  });

  it("Given October as the route's month When the calendar opens Then it shows September and October with ‹ off at the oldest merge", () => {
    // Given
    const month = "2026-10";

    // When
    const months = calendarMonths(lastTwoWeeks, month, NOW, history);

    // Then
    expect(months).toEqual({ left: "2026-09", right: "2026-10", canPrev: false, canNext: true });
  });

  it("Given a month outside the history When the calendar opens Then it is held between the oldest merge's month and today's", () => {
    // Given
    const outside = ["2026-03", "2027-02"];

    // When
    const months = outside.map((month) => calendarMonths(lastTwoWeeks, month, NOW, history).right);

    // Then
    expect(months).toEqual(["2026-10", "2026-11"]);
  });
});

describe("the scale and the words", () => {
  it("Given values from 30k to 150k When scaled Then it runs from the lowest ÷ 1.4 to the highest × 1.4 with the gridlines inside", () => {
    // Given
    const values = [30_000, 150_000];

    // When
    const scale = logScale(values);

    // Then
    expect(scale.ticks).toEqual([25_000, 50_000, 100_000, 200_000]);
    expect([scale.min, scale.max]).toEqual([30_000 / 1.4, 150_000 * 1.4]);
  });

  it("Given counted PRs and a 1-line ring When choosing the scale values Then only the counted values are kept", () => {
    // Given
    const points = [point(35_000, 100), point(70_700_000, 1), point(280_000, 20)];

    // When
    const values = scaleValues(points);

    // Then
    expect(values).toEqual([35_000, 280_000]);
  });

  it("Given only PRs under 20 lines When choosing the scale values Then every value is kept", () => {
    // Given
    const points = [point(60_000, 5), point(90_000, 19)];

    // When
    const values = scaleValues(points);

    // Then
    expect(values).toEqual([60_000, 90_000]);
  });

  it("Given the design's counted PRs and a 70.7M ring When log-scaled over the scale values Then it runs from about 25k to 400k", () => {
    // Given
    const points = [point(35_000, 120), point(90_000, 300), point(280_000, 60), point(70_700_000, 1)];

    // When
    const scale = logScale(scaleValues(points));

    // Then
    expect(scale.min).toBeCloseTo(25_000, -3);
    expect(scale.max).toBeLessThanOrEqual(400_000);
    expect(scale.ticks).toEqual([25_000, 50_000, 100_000, 200_000]);
  });

  it("Given values over a wide spread When scaled Then more than six gridlines thin to every other one", () => {
    // Given
    const values = [800, 900_000];

    // When
    const scale = logScale(values);

    // Then
    expect(scale.ticks).toEqual([1_000, 5_000, 25_000, 100_000, 400_000]);
  });

  it("Given a highest value of 92k When scaled linearly Then it steps by 20k from 0 to 100k", () => {
    // Given
    const values = [3_000, 41_000, 92_000];

    // When
    const scale = linearScale(values);

    // Then
    expect(scale).toEqual({ min: 0, max: 100_000, ticks: [0, 20_000, 40_000, 60_000, 80_000, 100_000] });
  });

  it("Given a highest value of exactly 100k When scaled linearly Then the max is 100k", () => {
    // Given
    const values = [10_000, 100_000];

    // When
    const scale = linearScale(values);

    // Then
    expect(scale.max).toBe(100_000);
  });

  it("Given a highest value of 4.2M When scaled linearly Then it steps by 1000k up to 5M", () => {
    // Given
    const values = [4_200_000];

    // When
    const scale = linearScale(values);

    // Then
    expect(scale.ticks).toEqual([0, 1_000_000, 2_000_000, 3_000_000, 4_000_000, 5_000_000]);
  });

  it("Given a highest value just over six steps of 2.5k When scaled linearly Then it takes the 5k step", () => {
    // Given
    const values = [15_001];

    // When
    const scale = linearScale(values);

    // Then
    expect(scale.ticks).toEqual([0, 5_000, 10_000, 15_000, 20_000]);
  });

  it("Given a highest value of exactly six steps of 2.5k When scaled linearly Then it keeps the 2.5k step", () => {
    // Given
    const values = [15_000];

    // When
    const scale = linearScale(values);

    // Then
    expect(scale.ticks).toEqual([0, 2_500, 5_000, 7_500, 10_000, 12_500, 15_000]);
  });

  it("Given token counts When written Then they read in k under a million and in M above", () => {
    // Given
    const counts = [4_500, 86_400, 1_234_000, 2_000_000];

    // When
    const words = counts.map(tokensLabel);

    // Then
    expect(words).toEqual(["4.5k", "86k", "1.2M", "2M"]);
  });

  it("Given stations of two factories that spent tokens When listing the Station menu Then the longest route's order comes first and idle stations are left out", () => {
    // Given
    const factories = [{ stations: ["triage", "build", "merge"] }, { stations: ["triage", "spec", "plan", "build", "merge"] }];
    const prs = [pr(at(23), 1, { tokens: { build: 5, merge: 1, triage: 2 } }), pr(at(22), 1, { tokens: { spec: 3, plan: 0 } })];

    // When
    const menu = spendingStations(prs, factories);

    // Then
    expect(menu.map((s) => s.name)).toEqual(["triage", "spec", "build", "merge"]);
  });

  it("Given a station named in snake case that spent tokens When listing the Station menu Then its title is the engine's reading of its name", () => {
    // Given
    const prs = [pr(at(23), 1, { tokens: { spec_review: 4 } })];

    // When
    const menu = spendingStations(prs, [{ stations: ["spec_review"] }]);

    // Then
    expect(menu).toEqual([{ name: "spec_review", title: "Spec review" }]);
  });
});
