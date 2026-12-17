import type { WorkItemStatus, WorkItemSummary } from "../data/types";

/** The status a work item is listed under, as the old client's pills named them. */
export type IssuePill = "need" | "fail" | "run" | "done";

/** A Status picker choice: one pill, or all of them. */
export type IssueStatus = "all" | IssuePill;

/** The Status menu in order, All first. */
export const ISSUE_STATUSES: { key: IssueStatus; label: string }[] = [
  { key: "all", label: "All" },
  { key: "need", label: "Needs you" },
  { key: "fail", label: "Failed" },
  { key: "run", label: "Running" },
  { key: "done", label: "Done" },
];

const PILLS: Record<WorkItemStatus, IssuePill> = { waiting: "need", failed: "fail", running: "run", done: "done" };

export function pillOf(status: WorkItemStatus): IssuePill {
  return PILLS[status];
}

/** How many work items each status lists; All counts every one. */
export function statusCounts(items: WorkItemSummary[]): Record<IssueStatus, number> {
  const counts: Record<IssueStatus, number> = { all: items.length, need: 0, fail: 0, run: 0, done: 0 };
  for (const item of items) counts[pillOf(item.status)] += 1;
  return counts;
}

/** The work items under a status, in the order given. */
export function issueRows(items: WorkItemSummary[], status: IssueStatus): WorkItemSummary[] {
  return status === "all" ? items : items.filter((item) => pillOf(item.status) === status);
}

/** The reason after the repository and station on a row's second line. */
export function issueReason(item: WorkItemSummary): string {
  switch (pillOf(item.status)) {
    case "need":
      return item.waitingPr !== undefined ? `Review approved PR #${item.waitingPr}` : "Waiting for your reply";
    case "fail":
      return "Failed";
    case "run":
      return "Working";
    case "done":
      return "Done";
  }
}

export const ISSUE_EMPTY: Record<IssueStatus, { title: string; sub: string }> = {
  all: { title: "No work items yet", sub: "Work items show up here when a trigger starts one." },
  need: { title: "Nothing needs you", sub: "Work items waiting for your reply or approval show up here." },
  fail: { title: "Nothing failed", sub: "Work items that stop at a station show up here." },
  run: { title: "Nothing running", sub: "Work items being worked on show up here." },
  done: { title: "Nothing done yet", sub: "Merged work items and issues closed on GitHub show up here." },
};

/** The state of `#issues[/state=need|fail|run|done][/status-menu]`. */
export interface IssuesRoute {
  status: IssueStatus;
  statusMenu: boolean;
}

/** The plain `#issues` page: All, the menu closed. */
export const ISSUES_START: IssuesRoute = { status: "all", statusMenu: false };

/** The route of an `#issues` hash; null for a hash of another page. An unknown `state=` reads as All. */
export function issuesRouteFromHash(hash: string): IssuesRoute | null {
  const segments = hash.split(/[/?]/);
  if (segments[0] !== "#issues") return null;
  const state = segments.find((part) => part.startsWith("state="))?.slice("state=".length);
  return {
    status: ISSUE_STATUSES.find((s) => s.key === state)?.key ?? "all",
    statusMenu: segments.includes("status-menu"),
  };
}

/** The hash of a route with its defaults left out: `#issues`, `#issues/state=need`, `#issues/status-menu`. */
export function issuesHash(route: IssuesRoute): string {
  const segments = ["#issues"];
  if (route.status !== "all") segments.push(`state=${route.status}`);
  if (route.statusMenu) segments.push("status-menu");
  return segments.join("/");
}
