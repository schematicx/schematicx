import type { WorkItemWire } from "../types";
import type { PullRequestSort, PullRequestStatus } from "./pullRequestsRoute";

/** `merged`: the PR is merged; `needs-you`: the work item is held for the person on this PR (its `waitingFor` says what
 * for); `open`: in review. */
export type PullRequestState = "merged" | "needs-you" | "open";

/** Who a held work item waits for and to do what, after "waiting for", by its `waitingFor`. */
export const WAITED_FOR: Record<NonNullable<WorkItemWire["waitingFor"]>, string> = {
  pr_merged: "you to merge",
  person_approval: "your approval",
  person_reply: "your reply",
};

export interface PullRequestRow {
  pr: { number: number; url: string; merged?: boolean };
  workItem: WorkItemWire;
  state: PullRequestState;
  /** When the work item's current station started, in epoch ms; the row's age counts from it. */
  since: number;
}

/** One row per work item that has a PR, newest `startedAt` first, then PR number descending. */
export function pullRequestRows(items: WorkItemWire[]): PullRequestRow[] {
  return items
    .flatMap((workItem): PullRequestRow[] => {
      const { pr } = workItem;
      if (!pr) return [];
      const held = workItem.waitingFor !== undefined && workItem.waitingPr === pr.number;
      const state = pr.merged ? "merged" : held ? "needs-you" : "open";
      return [{ pr, workItem, state, since: Date.parse(workItem.startedAt) }];
    })
    .sort(byNewest);
}

const STATUS_STATES: Record<PullRequestStatus, readonly PullRequestState[]> = {
  open: ["needs-you", "open"],
  need: ["needs-you"],
  merged: ["merged"],
  all: ["needs-you", "open", "merged"],
};

const matchesStatus = (row: PullRequestRow, status: PullRequestStatus) => STATUS_STATES[status].includes(row.state);

/** The rows of the factory with that key; every row when the key is null. */
function inFactory(rows: PullRequestRow[], factory: string | null): PullRequestRow[] {
  return factory === null ? rows : rows.filter((row) => row.workItem.factory === factory);
}

/** The rows each status lists in the factory (null for every factory); the search plays no part. */
export function pullRequestStatusCounts(rows: PullRequestRow[], factory: string | null): Record<PullRequestStatus, number> {
  const shown = inFactory(rows, factory);
  const count = (status: PullRequestStatus) => shown.filter((row) => matchesStatus(row, status)).length;
  return { open: count("open"), need: count("need"), merged: count("merged"), all: count("all") };
}

/** The rows the status lists in every factory and in each of the keys; the search plays no part. */
export function pullRequestFactoryCounts(rows: PullRequestRow[], status: PullRequestStatus, factories: readonly string[]): { all: number; byFactory: Record<string, number> } {
  const matching = rows.filter((row) => matchesStatus(row, status));
  const byFactory: Record<string, number> = {};
  for (const key of factories) byFactory[key] = inFactory(matching, key).length;
  return { all: matching.length, byFactory };
}

const byNewest = (a: PullRequestRow, b: PullRequestRow) => b.since - a.since || b.pr.number - a.pr.number;

/** The rows whose `#<PR number>`, work item id, `#<issue number>` or work item title contains the query, ignoring case. */
function searched(rows: PullRequestRow[], q: string): PullRequestRow[] {
  const needle = q.trim().toLowerCase();
  if (needle === "") return rows;
  return rows.filter(({ pr, workItem }) => [`#${pr.number}`, workItem.id, ...(workItem.issue === 0 ? [] : [`#${workItem.issue}`]), workItem.title].some((field) => field.toLowerCase().includes(needle)));
}

/** What the list shows: the rows under the status in the factory (null for all) that match the search, in the sort. */
export function listedPullRequests(
  rows: PullRequestRow[],
  filters: { status: PullRequestStatus; factory: string | null; q: string; sort: PullRequestSort },
): PullRequestRow[] {
  const listed = searched(inFactory(rows, filters.factory), filters.q).filter((row) => matchesStatus(row, filters.status));
  return listed.sort(filters.sort === "newest" ? byNewest : (a, b) => byNewest(b, a));
}
