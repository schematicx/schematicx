import { expect, test } from "vitest";
import type { ActivityEvent } from "../types";
import { activityBuckets, dayLabel, filterEvents, groupByDay, KIND_NAMES, LIST_LIMIT, menuCounts, periodStart, pickedLabel, timeOfDay, type ActivityFilter } from "./activity";

// Local times, so the day boundaries hold in any time zone.
const local = (day: number, hour: number, minute = 0) => new Date(2026, 10, day, hour, minute).toISOString();
const NOW = new Date(2026, 10, 23, 12, 0).getTime();

function event(workItem: string, at: string, patch: Partial<ActivityEvent> = {}): ActivityEvent {
  return { at, kind: "fail", workItem, factory: "full", repo: "acme/billing", issueNumber: 1, title: "T", text: "failed at build", ...patch };
}

const ALL: ActivityFilter = { period: "14d", factories: [], kinds: [], q: "" };
const listed = (events: ActivityEvent[], filter: Partial<ActivityFilter>) => filterEvents(events, { ...ALL, ...filter }, NOW).map((e) => e.workItem);

test("Given events over three days in any order When grouping by day Then the days and their events come newest first", () => {
  // Given
  const events = [event("w-1", local(21, 9)), event("w-2", local(23, 8)), event("w-3", local(22, 18)), event("w-4", local(23, 11))];

  // When
  const days = groupByDay(events, NOW);

  // Then
  expect(days.map((d) => [d.label, d.events.map((e) => e.workItem)])).toEqual([
    ["Today", ["w-4", "w-2"]],
    ["Yesterday", ["w-3"]],
    ["Sat 21 Nov", ["w-1"]],
  ]);
});

test("Given no events When grouping by day Then there are no days", () => {
  // Given
  const events: ActivityEvent[] = [];

  // When
  const days = groupByDay(events, NOW);

  // Then
  expect(days).toEqual([]);
});

test("Given a day a week back When labelling it Then it reads as weekday, date and month", () => {
  // Given
  const start = new Date(2026, 10, 16, 23, 59).getTime();

  // When
  const label = dayLabel(start, NOW);

  // Then
  expect(label).toBe("Mon 16 Nov");
});

test("Given a moment in the morning When telling its time of day Then it is HH:MM on a 24-hour clock", () => {
  // Given
  const at = local(23, 7, 5);

  // When
  const text = timeOfDay(at);

  // Then
  expect(text).toBe("07:05");
});

test("Given the kinds When naming them Then they read Merged, Moved on, Needs you and Failed", () => {
  // Given
  const kinds = ["merged", "moved", "need", "fail"] as const;

  // When
  const names = kinds.map((k) => KIND_NAMES[k]);

  // Then
  expect(names).toEqual(["Merged", "Moved on", "Needs you", "Failed"]);
});

test("Given events of two kinds and two factories When filtering by a kind and a factory Then only events of both are kept, newest first", () => {
  // Given
  const events = [
    event("w-1", local(23, 8), { kind: "merged", factory: "full" }),
    event("w-2", local(23, 9), { kind: "merged", factory: "minimal" }),
    event("w-3", local(23, 10), { kind: "fail", factory: "full" }),
    event("w-4", local(23, 11), { kind: "merged", factory: "full" }),
  ];

  // When
  const kept = listed(events, { kinds: ["merged"], factories: ["full"] });

  // Then
  expect(kept).toEqual(["w-4", "w-1"]);
});

test.each([
  ["the title", "snap"],
  ["the text", "review"],
  ["the ref", "W-13"],
  ["the issue number", "#142"],
])("Given an event When searching for %s Then it is kept and the other is not", (_, q) => {
  // Given
  const events = [
    event("w-13", local(23, 9), { title: "Snap guides", text: "moved from build to review", issueNumber: 142 }),
    event("w-2", local(23, 8), { title: "Other", text: "failed at build", issueNumber: 7 }),
  ];

  // When
  const kept = listed(events, { q });

  // Then
  expect(kept).toEqual(["w-13"]);
});

test("Given events 3 and 10 days back When filtering to the last 7 days Then only the newer one is kept", () => {
  // Given
  const events = [event("w-1", local(20, 9)), event("w-2", local(13, 9))];

  // When
  const kept = listed(events, { period: "7d" });

  // Then
  expect(kept).toEqual(["w-1"]);
});

test("Given a search, a picked kind and a picked factory When counting the menus Then each menu ignores the search and its own pick", () => {
  // Given
  const events = [
    event("w-1", local(23, 8), { kind: "merged", factory: "full" }),
    event("w-2", local(23, 9), { kind: "merged", factory: "minimal" }),
    event("w-3", local(23, 10), { kind: "fail", factory: "full" }),
  ];
  const filter: ActivityFilter = { ...ALL, kinds: ["merged"], factories: ["full"], q: "nothing matches this" };

  // When
  const counts = menuCounts(events, filter, NOW);

  // Then
  expect(counts).toEqual({ factories: { full: 1, minimal: 1 }, kinds: { merged: 1, moved: 0, need: 0, fail: 1 } });
});

test("Given the 7d period When taking its start Then it is local midnight six days before today", () => {
  // Given
  const period = "7d" as const;

  // When
  const start = periodStart(period, NOW);

  // Then
  expect(start).toBe(new Date(2026, 10, 17).getTime());
});

test("Given the max period When taking its start Then there is none", () => {
  // Given
  const period = "max" as const;

  // When
  const start = periodStart(period, NOW);

  // Then
  expect(start).toBeNull();
});

test("Given events today and two days back When bucketing the 7d period Then there are 7 day bars counting them, the last one now", () => {
  // Given
  const events = [event("w-1", local(23, 9)), event("w-2", local(23, 8)), event("w-3", local(21, 9))];

  // When
  const { bars } = activityBuckets(events, "7d", NOW);

  // Then
  expect(bars.map((b) => [b.label, b.count, b.now])).toEqual([
    ["Tue", 0, false], ["Wed", 0, false], ["Thu", 0, false], ["Fri", 0, false], ["Sat", 1, false], ["Sun", 0, false], ["Mon", 2, true],
  ]);
});

test.each([
  ["24h", 24],
  ["14d", 14],
  ["30d", 30],
  ["90d", 13],
] as const)("Given the %s period When bucketing it Then it has %i bars", (period, n) => {
  // Given
  const events: ActivityEvent[] = [];

  // When
  const { bars } = activityBuckets(events, period, NOW);

  // Then
  expect(bars).toHaveLength(n);
});

test("Given more events than the list holds When bucketing them Then the days hold the limit and the rest count as older", () => {
  // Given
  const events = Array.from({ length: LIST_LIMIT + 3 }, (_, i) => event(`w-${i}`, new Date(NOW - i * 60_000).toISOString()));

  // When
  const { days, older } = activityBuckets(events, "14d", NOW);

  // Then
  expect(days.flatMap((d) => d.events)).toHaveLength(LIST_LIMIT);
  expect(older).toBe(3);
});

test.each([
  [[], "All"],
  [["Full"], "Full"],
  [["Full", "Minimal"], "2 factories"],
])("Given the picked names %j When labelling the picker Then it reads %s", (names, want) => {
  // Given the names

  // When
  const label = pickedLabel(names, "factories");

  // Then
  expect(label).toBe(want);
});
