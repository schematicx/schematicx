import { expect, test } from "vitest";
import type { WorkItemWire } from "../types";
import { toWorkItemSummary } from "./workItems";

const WIRE: WorkItemWire = {
  id: "w-13",
  issue: 142,
  title: "Snap guides between frames",
  repo: "acme/layout-studio",
  station: "Build",
  status: "running",
  startedAt: "2026-12-03T13:20:00Z",
  elapsedSeconds: 252,
};

test("Given a UTC start When shown in Stockholm Then it reads as day, month and local 24-hour time", () => {
  // Given
  const wire = WIRE;

  // When
  const summary = toWorkItemSummary(wire, "Europe/Stockholm");

  // Then
  expect(summary.started).toBe("3 Dec 14:20");
});

test("Given a start before ten in the morning When shown Then the hour has two digits", () => {
  // Given
  const wire = { ...WIRE, startedAt: "2026-09-02T09:05:00Z" };

  // When
  const summary = toWorkItemSummary(wire, "UTC");

  // Then
  expect(summary.started).toBe("2 Sep 09:05");
});

test("Given a running item When shown Then elapsed reads as minutes and two-digit seconds", () => {
  // Given
  const wire = { ...WIRE, elapsedSeconds: 65 };

  // When
  const summary = toWorkItemSummary(wire, "UTC");

  // Then
  expect(summary.elapsed).toBe("1m 05s");
});

test("Given a run of over an hour When shown Then elapsed reads as hours and two-digit minutes", () => {
  // Given
  const wire = { ...WIRE, elapsedSeconds: 3 * 3600 + 7 * 60 + 30 };

  // When
  const summary = toWorkItemSummary(wire, "UTC");

  // Then
  expect(summary.elapsed).toBe("3h 07m");
});

test("Given a finished item with elapsed seconds When shown Then it has no elapsed text", () => {
  // Given
  const wire: WorkItemWire = { ...WIRE, status: "done", elapsedSeconds: 400 };

  // When
  const summary = toWorkItemSummary(wire, "UTC");

  // Then
  expect(summary.elapsed).toBeUndefined();
});
