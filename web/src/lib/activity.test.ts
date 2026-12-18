import { expect, test } from "vitest";
import type { ActivityEvent } from "../types";
import { dayLabel, groupByDay, KIND_NAMES, timeOfDay } from "./activity";

// Local times, so the day boundaries hold in any time zone.
const local = (day: number, hour: number, minute = 0) => new Date(2026, 10, day, hour, minute).toISOString();
const NOW = new Date(2026, 10, 23, 12, 0).getTime();

function event(workItem: string, at: string): ActivityEvent {
  return { at, kind: "fail", workItem, factory: "full", repo: "acme/billing", issueNumber: 1, title: "T", text: "failed at build" };
}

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
