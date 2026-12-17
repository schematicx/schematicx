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

export type IssueSort = "waiting" | "recent" | "number";

/** The Sort menu in order. */
export const ISSUE_SORTS: { key: IssueSort; label: string }[] = [
  { key: "waiting", label: "Longest waiting" },
  { key: "recent", label: "Newest" },
  { key: "number", label: "Number" },
];

/** The sort a status uses until one is chosen: newest for done, longest waiting otherwise. */
export function defaultSort(status: IssueStatus): IssueSort {
  return status === "done" ? "recent" : "waiting";
}

// Issue 0 marks a scheduled work item, so highest first puts those last.
function sortWorkItems(rows: WorkItemSummary[], sort: IssueSort): WorkItemSummary[] {
  const started = (item: WorkItemSummary) => Date.parse(item.startedAt);
  const copy = [...rows];
  switch (sort) {
    case "waiting":
      return copy.sort((a, b) => started(a) - started(b) || a.issue - b.issue);
    case "recent":
      return copy.sort((a, b) => started(b) - started(a) || b.issue - a.issue);
    case "number":
      return copy.sort((a, b) => b.issue - a.issue);
  }
}

/** The rows whose id, issue number or title contains the search text, ignoring case and a leading `#`. */
function searchWorkItems(rows: WorkItemSummary[], q: string): WorkItemSummary[] {
  const needle = q.trim().replace(/^#/, "").toLowerCase();
  if (needle === "") return rows;
  return rows.filter(
    (item) =>
      item.id.toLowerCase().includes(needle) ||
      (!item.scheduledBy && String(item.issue).includes(needle)) ||
      item.title.toLowerCase().includes(needle),
  );
}

export interface IssueRowOptions {
  /** The status's own sort when left out. */
  sort?: IssueSort;
  q?: string;
}

/** The work items under a status matching the search, in the chosen order; under All a time sort lists open ones first. */
export function issueRows(items: WorkItemSummary[], status: IssueStatus, { sort = defaultSort(status), q = "" }: IssueRowOptions = {}): WorkItemSummary[] {
  const under = status === "all" ? items : items.filter((item) => pillOf(item.status) === status);
  const sorted = sortWorkItems(under, sort);
  const isDone = (item: WorkItemSummary) => item.status === "done";
  const ordered = status === "all" && sort !== "number" ? [...sorted.filter((item) => !isDone(item)), ...sorted.filter(isDone)] : sorted;
  return searchWorkItems(ordered, q);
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

/** The empty list's title and subline: the status's own text, unless the search narrows the list. */
export function issueEmpty(status: IssueStatus, q: string): { title: string; sub: string } {
  const query = q.trim();
  if (query === "") return ISSUE_EMPTY[status];
  const label = status === "all" ? "any status" : ISSUE_STATUSES.find((s) => s.key === status)?.label;
  return { title: `No work items match “${query}”`, sub: `in ${label}` };
}

/** The state of `#issues[/state=…][/q=<encoded>][/sort=waiting|recent|number][/sort-menu][/status-menu]`. */
export interface IssuesRoute {
  status: IssueStatus;
  q: string;
  /** Null until a sort is chosen, so the status's own sort applies. */
  sort: IssueSort | null;
  sortMenu: boolean;
  statusMenu: boolean;
}

/** The plain `#issues` page: All, no search, All's own sort, every menu closed. */
export const ISSUES_START: IssuesRoute = { status: "all", q: "", sort: null, sortMenu: false, statusMenu: false };

function queryOf(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

/**
 * The route of an `#issues` hash; null for a hash of another page. An unknown `state=` reads as All and an unknown
 * `sort=` as no sort chosen.
 */
export function issuesRouteFromHash(hash: string): IssuesRoute | null {
  const segments = hash.split(/[/?]/);
  if (segments[0] !== "#issues") return null;
  const value = (key: string) => segments.find((part) => part.startsWith(`${key}=`))?.slice(key.length + 1);
  const state = value("state");
  const sort = value("sort");
  return {
    status: ISSUE_STATUSES.find((s) => s.key === state)?.key ?? "all",
    q: queryOf(value("q") ?? ""),
    sort: ISSUE_SORTS.find((s) => s.key === sort)?.key ?? null,
    sortMenu: segments.includes("sort-menu"),
    statusMenu: segments.includes("status-menu"),
  };
}

/** The hash of a route with its defaults left out: `#issues`, `#issues/state=need/q=snap`, `#issues/sort=number`. */
export function issuesHash(route: IssuesRoute): string {
  const segments = ["#issues"];
  if (route.status !== "all") segments.push(`state=${route.status}`);
  if (route.q !== "") segments.push(`q=${encodeURIComponent(route.q)}`);
  if (route.sort !== null) segments.push(`sort=${route.sort}`);
  if (route.sortMenu) segments.push("sort-menu");
  if (route.statusMenu) segments.push("status-menu");
  return segments.join("/");
}
