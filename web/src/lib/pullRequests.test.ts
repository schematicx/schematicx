import { expect, test } from "vitest";
import type { WorkItemWire } from "../types";
import { pullRequestRows } from "./pullRequests";

function item(id: string, startedAt: string, extra: Partial<WorkItemWire> = {}): WorkItemWire {
  return {
    id, issue: 1, title: id, repo: "acme/widgets", factory: "full", station: "build", status: "done", startedAt, ...extra,
  };
}

const pr = (number: number) => ({ number, url: `https://github.com/acme/widgets/pull/${number}` });

test("Given one work item with a PR and one without When listing pull requests Then only the one with a PR is listed", () => {
  // Given
  const items = [item("w-2", "2026-12-03T10:00:00Z", { pr: pr(12) }), item("w-1", "2026-12-03T09:00:00Z")];

  // When
  const rows = pullRequestRows(items);

  // Then
  expect(rows.map((row) => row.workItem.id)).toEqual(["w-2"]);
});

test("Given a work item waiting on its PR and one that is not When listing pull requests Then the first needs you and the second is open", () => {
  // Given
  const waiting = item("w-2", "2026-12-03T10:00:00Z", { pr: pr(12), waitingPr: 12 });
  const open = item("w-1", "2026-12-03T09:00:00Z", { pr: pr(11) });

  // When
  const rows = pullRequestRows([waiting, open]);

  // Then
  expect(rows.map((row) => [row.workItem.id, row.state])).toEqual([
    ["w-2", "needs-you"],
    ["w-1", "open"],
  ]);
});

test("Given a merged PR whose number the work item waits on When listing pull requests Then its PR is merged", () => {
  // Given
  const items = [item("w-1", "2026-12-03T09:00:00Z", { pr: { ...pr(11), merged: true }, waitingPr: 11 })];

  // When
  const rows = pullRequestRows(items);

  // Then
  expect(rows[0]?.state).toBe("merged");
});

test("Given a work item waiting on another PR than its own When listing pull requests Then its PR is open", () => {
  // Given
  const items = [item("w-1", "2026-12-03T09:00:00Z", { pr: pr(11), waitingPr: 9 })];

  // When
  const rows = pullRequestRows(items);

  // Then
  expect(rows[0]?.state).toBe("open");
});

test("Given PRs in mixed order When listing pull requests Then the newest start comes first and equal starts go by PR number descending", () => {
  // Given
  const items = [
    item("w-1", "2026-12-02T09:00:00Z", { pr: pr(30) }),
    item("w-2", "2026-12-03T09:00:00Z", { pr: pr(5) }),
    item("w-3", "2026-12-03T09:00:00Z", { pr: pr(7) }),
  ];

  // When
  const rows = pullRequestRows(items);

  // Then
  expect(rows.map((row) => row.pr.number)).toEqual([7, 5, 30]);
});

test("Given a work item with a PR When listing pull requests Then its row starts when the work item started", () => {
  // Given
  const items = [item("w-1", "2026-12-03T09:00:00Z", { pr: pr(11) })];

  // When
  const rows = pullRequestRows(items);

  // Then
  expect(rows[0]?.since).toBe(Date.parse("2026-12-03T09:00:00Z"));
});
