import { expect, test } from "vitest";
import type { AgentSummary, WorkItemDetail } from "../data/types";
import { TIMELINE_FOLD_LIMIT, timelineOf } from "./timeline";

function agent(station: string, number: number, status: AgentSummary["status"] = "done"): AgentSummary {
  return { station, number, status, startTime: `1${number}:00`, endTime: `1${number}:30`, duration: "30m 00s" };
}

function workItem(agents: AgentSummary[], status: WorkItemDetail["status"] = "running"): WorkItemDetail {
  return {
    id: "w-7",
    issue: 63,
    title: "Export invoices",
    repo: "acme/billing",
    station: agents.at(-1)?.station ?? "Build",
    status,
    started: "3 Dec 14:20",
    startTime: "14:20",
    banner: { title: "", body: "" },
    issueLabel: "ready",
    duration: "",
    chat: [],
    agents,
  };
}

const VISITS = [agent("Build", 1), agent("Review", 1), agent("Build", 2, "running")];

test("Given agents build 1, review 1 and build 2 When building the Timeline Then it has three rows named by agent, oldest first", () => {
  // Given
  const item = workItem(VISITS);

  // When
  const { rows } = timelineOf(item);

  // Then
  expect(rows.map((row) => (row.kind === "visit" ? row.name : "Done"))).toEqual(["Build (1)", "Review", "Build (2)"]);
});

test("Given agents build 1, review 1 and build 2 When building the Timeline Then each row links to its agent's chat", () => {
  // Given
  const item = workItem(VISITS);

  // When
  const { rows } = timelineOf(item);

  // Then
  expect(rows.map((row) => row.kind === "visit" && row.href)).toEqual([
    "#work-item/w-7/agent=build-1",
    "#work-item/w-7/agent=review",
    "#work-item/w-7/agent=build-2",
  ]);
});

test("Given a done work item with several visits When building the Timeline Then it ends with a Done row at the end time", () => {
  // Given
  const item = workItem([agent("Build", 1), agent("Review", 1)], "done");

  // When
  const { rows } = timelineOf(item);

  // Then
  expect(rows.at(-1)).toEqual({ kind: "done", key: "done", when: "11:30" });
  expect(rows).toHaveLength(3);
});

test("Given a running work item When building the Timeline Then it has no Done row", () => {
  // Given
  const item = workItem(VISITS);

  // When
  const { rows } = timelineOf(item);

  // Then
  expect(rows.some((row) => row.kind === "done")).toBe(false);
});

test("Given a done work item with one visit When building the Timeline Then its one row is the visit itself", () => {
  // Given
  const item = workItem([agent("Docs", 1)], "done");

  // When
  const { rows } = timelineOf(item);

  // Then
  expect(rows).toEqual([
    { kind: "visit", key: "Docs-1", href: "#work-item/w-7/agent=docs", when: "11:00", name: "Docs", status: "done", duration: "30m 00s" },
  ]);
});

test("Given more visits than the fold limit When building the Timeline Then it folds the oldest and keeps the newest", () => {
  // Given
  const agents = Array.from({ length: TIMELINE_FOLD_LIMIT + 2 }, (_, i) => agent("Build", i + 1));
  const item = workItem(agents);

  // When
  const timeline = timelineOf(item);

  // Then
  expect(timeline.folded).toBe(2);
  expect(timeline.visits).toBe(TIMELINE_FOLD_LIMIT + 2);
  expect(timeline.rows[0]).toMatchObject({ name: "Build (3)" });
});

test("Given more visits than the fold limit When building the unfolded Timeline Then it shows every visit", () => {
  // Given
  const agents = Array.from({ length: TIMELINE_FOLD_LIMIT + 2 }, (_, i) => agent("Build", i + 1));
  const item = workItem(agents);

  // When
  const timeline = timelineOf(item, { unfolded: true });

  // Then
  expect(timeline.folded).toBe(0);
  expect(timeline.rows).toHaveLength(TIMELINE_FOLD_LIMIT + 2);
});
