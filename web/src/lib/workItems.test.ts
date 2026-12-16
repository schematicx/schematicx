import { expect, test } from "vitest";
import type { WorkItemDetailResponse, WorkItemWire } from "../types";
import { applyWorkItemEvent, toWorkItemDetail, toWorkItemSummary } from "./workItems";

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

const DETAIL: WorkItemDetailResponse = {
  ...WIRE,
  seq: 1,
  run: {
    startedAt: "2026-12-03T13:20:00Z",
    elapsedSeconds: 252,
    entries: [{ kind: "issue", title: WIRE.title, body: "Snap.", label: "ready", at: "2026-12-03T13:20:00Z" }],
  },
  agents: [{ station: "Build", number: 1, status: "running", startedAt: "2026-12-03T13:20:00Z" }],
};

test("Given a work item with agents When shown Then it lists each agent oldest first with its status, times, outcome and short", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...DETAIL,
    agents: [
      {
        station: "Build", number: 1, status: "done", startedAt: "2026-12-03T12:00:00Z", endedAt: "2026-12-03T12:10:00Z",
        outcome: "built", short: "built it",
      },
      { station: "Build", number: 2, status: "running", startedAt: "2026-12-03T13:20:00Z" },
    ],
  };

  // When
  const detail = toWorkItemDetail(wire, "UTC");

  // Then
  expect(detail.agents).toEqual([
    {
      station: "Build", number: 1, status: "done", startTime: "12:00", endTime: "12:10", duration: "10m 00s",
      outcome: "built", short: "built it",
    },
    { station: "Build", number: 2, status: "running", startTime: "13:20", duration: "4m 12s · now" },
  ]);
});

test("Given a station visited twice When shown Then the banner names the current agent with its number", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...DETAIL,
    agents: [
      { station: "Build", number: 1, status: "done", startedAt: "2026-12-03T12:00:00Z", endedAt: "2026-12-03T12:10:00Z" },
      { station: "Review", number: 1, status: "done", startedAt: "2026-12-03T12:10:00Z", endedAt: "2026-12-03T12:20:00Z" },
      { station: "Build", number: 2, status: "running", startedAt: "2026-12-03T13:20:00Z" },
    ],
  };

  // When
  const detail = toWorkItemDetail(wire, "UTC");

  // Then
  expect(detail.banner.title).toBe("Build (2) is running");
});

test("Given a running run When shown Then the banner says the station is running since its start, for how long", () => {
  // Given
  const wire = DETAIL;

  // When
  const detail = toWorkItemDetail(wire, "Europe/Stockholm");

  // Then
  expect(detail.banner).toEqual({
    title: "Build is running",
    body: "Started at 14:20, running for 4m 12s. Open its chat to follow along.",
  });
  expect(detail.duration).toBe("4m 12s · now");
});

test("Given a finished run When shown Then the banner says when it was done and how long it ran", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...DETAIL,
    station: "Docs",
    status: "done",
    run: { ...DETAIL.run, endedAt: "2026-12-03T12:09:00Z", elapsedSeconds: 400 },
  };

  // When
  const detail = toWorkItemDetail(wire, "Europe/Stockholm");

  // Then
  expect(detail.banner).toEqual({
    title: "Docs finished",
    body: "Done at 13:09 after 6m 40s. Its summary is the last message in its chat.",
  });
  expect(detail.duration).toBe("6m 40s");
});

test("Given a failed run When shown Then the banner gives the server's reason", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...DETAIL,
    status: "failed",
    run: { ...DETAIL.run, endedAt: "2026-12-03T13:50:00Z", failureReason: "Stopped at the time limit." },
  };

  // When
  const detail = toWorkItemDetail(wire, "UTC");

  // Then
  expect(detail.banner).toEqual({ title: "Build failed", body: "Stopped at the time limit." });
});

test("Given a run's issue entry When shown Then its label names the issue, the label and the local time", () => {
  // Given
  const wire = DETAIL;

  // When
  const detail = toWorkItemDetail(wire, "Europe/Stockholm");

  // Then
  expect(detail.chat[0]).toEqual({
    kind: "issue",
    label: "Issue #142 · labelled ready · 14:20",
    title: WIRE.title,
    body: "Snap.",
  });
});

test("Given a running item When a new message arrives Then it goes after the last entry and before Thinking", () => {
  // Given
  const item = toWorkItemDetail(DETAIL, "UTC");

  // When
  const next = applyWorkItemEvent(item, { type: "entry", seq: 2, entry: { kind: "message", text: "Reading drag.ts." } }, "UTC");

  // Then
  expect(next.chat.slice(1)).toEqual([{ kind: "message", text: "Reading drag.ts." }, { kind: "thinking" }]);
});

test("Given a running item When its status changes to done Then it reads done and Thinking is gone", () => {
  // Given
  const item = toWorkItemDetail(DETAIL, "UTC");

  // When
  const next = applyWorkItemEvent(item, { type: "status", seq: 2, status: "done" }, "UTC");

  // Then
  expect(next.status).toBe("done");
  expect(next.chat.map((entry) => entry.kind)).toEqual(["issue"]);
});
