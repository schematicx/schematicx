import { expect, test } from "vitest";
import type { WorkItemWire } from "../types";
import { listedPullRequests, pullRequestFactoryCounts, pullRequestRows, pullRequestStatusCounts } from "./pullRequests";
import { PULL_REQUESTS_START } from "./pullRequestsRoute";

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
  const waiting = item("w-2", "2026-12-03T10:00:00Z", { pr: pr(12), waitingFor: "pr_merged", waitingPr: 12 });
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
  const items = [item("w-1", "2026-12-03T09:00:00Z", { pr: { ...pr(11), merged: true }, waitingFor: "pr_merged", waitingPr: 11 })];

  // When
  const rows = pullRequestRows(items);

  // Then
  expect(rows[0]?.state).toBe("merged");
});

test("Given a work item with waitingPr set but not held When listing pull requests Then its PR is open", () => {
  // Given
  const items = [item("w-1", "2026-12-03T09:00:00Z", { pr: pr(11), waitingPr: 11 })];

  // When
  const rows = pullRequestRows(items);

  // Then
  expect(rows[0]?.state).toBe("open");
});

test("Given a work item waiting on another PR than its own When listing pull requests Then its PR is open", () => {
  // Given
  const items = [item("w-1", "2026-12-03T09:00:00Z", { pr: pr(11), waitingFor: "pr_merged", waitingPr: 9 })];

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

// w-4 needs you in full, w-3 is open in bugs, w-2 is merged in full and w-1 is open in full; w-4 is the newest.
const mixed = pullRequestRows([
  item("w-1", "2026-12-01T09:00:00Z", { pr: pr(11), title: "Snap guides between frames" }),
  item("w-2", "2026-12-02T09:00:00Z", { pr: { ...pr(12), merged: true }, title: "Add a CSV export" }),
  item("w-3", "2026-12-03T09:00:00Z", { pr: pr(13), factory: "bugs", issue: 7, title: "Fix the typo" }),
  item("w-4", "2026-12-04T09:00:00Z", { pr: pr(14), waitingFor: "person_approval", waitingPr: 14, title: "Retry flaky uploads" }),
]);

const listedIds = (filters: Partial<typeof PULL_REQUESTS_START>) =>
  listedPullRequests(mixed, { ...PULL_REQUESTS_START, ...filters }).map((row) => row.workItem.id);

test.each([
  ["open", ["w-4", "w-3", "w-1"]],
  ["need", ["w-4"]],
  ["merged", ["w-2"]],
  ["all", ["w-4", "w-3", "w-2", "w-1"]],
] as const)("Given PRs in every state When listing status %s Then it lists %j", (status, ids) => {
  // Given the mixed rows

  // When
  const listed = listedIds({ status });

  // Then
  expect(listed).toEqual(ids);
});

test("Given PRs in two factories When listing one factory under All Then only that factory's PRs are listed", () => {
  // Given the mixed rows

  // When
  const listed = listedIds({ status: "all", factory: "bugs" });

  // Then
  expect(listed).toEqual(["w-3"]);
});

test.each([
  ["a PR number", "#12", ["w-2"]],
  ["a work item id", "W-3", ["w-3"]],
  ["an issue number", "#7", ["w-3"]],
  ["a title in other case", "csv", ["w-2"]],
  ["text no row has", "zzz", []],
] as const)("Given PRs When searching all of them for %s Then the matching rows are listed", (_, q, ids) => {
  // Given the mixed rows

  // When
  const listed = listedIds({ status: "all", q });

  // Then
  expect(listed).toEqual(ids);
});

test("Given PRs When listing them oldest first Then the oldest start comes first", () => {
  // Given the mixed rows

  // When
  const listed = listedIds({ status: "all", sort: "oldest" });

  // Then
  expect(listed).toEqual(["w-1", "w-2", "w-3", "w-4"]);
});

test("Given PRs in two factories When counting per status in full Then each status counts full's PRs it lists", () => {
  // Given the mixed rows

  // When
  const counts = pullRequestStatusCounts(mixed, "full");

  // Then
  expect(counts).toEqual({ open: 2, need: 1, merged: 1, all: 3 });
});

test("Given PRs in two factories When counting the open ones per factory Then each factory and the total are counted", () => {
  // Given the mixed rows

  // When
  const counts = pullRequestFactoryCounts(mixed, "open", ["full", "bugs", "minimal"]);

  // Then
  expect(counts).toEqual({ all: 3, byFactory: { full: 2, bugs: 1, minimal: 0 } });
});
