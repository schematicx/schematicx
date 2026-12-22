import type { PullRequestLink, WorkItem } from "../issueTypes";
import type { FactoryWorkItem } from "./inbox";
import { decodedSegment, queryFromHash } from "./issues";
import { cleanText } from "./text";
import { searchKeys } from "./workItemLabel";

export type PrState = "needs-you" | "in-review" | "merged";

export interface PrRow {
  pr: PullRequestLink;
  workItem: WorkItem;
  state: PrState;
  age: number;
}

function stateOf(pr: PullRequestLink, workItem: WorkItem): PrState {
  if (pr.merged) return "merged";
  return pr.number === workItem.waitingPr && workItem.waitingFor !== "pr_settled" ? "needs-you" : "in-review";
}

const rowsOf = (workItem: WorkItem): PrRow[] =>
  workItem.pullRequests.map((pr) => ({ pr, workItem, state: stateOf(pr, workItem), age: workItem.since }));

/** Every pull request of every work item, unsorted. */
export function pullRequestRows(workItems: WorkItem[]): PrRow[] {
  return workItems.flatMap(rowsOf);
}

/** A pull request row tagged with the key of the floor its work item belongs to. */
export interface FloorPrRow extends PrRow {
  floor: string;
}

/** Every pull request of every work item, each tagged with its work item's floor, unsorted. */
export function floorPullRequestRows(workItems: FactoryWorkItem[]): FloorPrRow[] {
  return workItems.flatMap(({ factory, workItem }) => rowsOf(workItem).map((row) => ({ ...row, floor: factory })));
}

/** A choice of the Status picker: every unmerged PR, only those waiting for the person, merged ones, or every PR. */
export type PrStatus = "open" | "need" | "merged" | "all";

export const PR_STATUSES: { key: PrStatus; label: string }[] = [
  { key: "open", label: "Open" },
  { key: "need", label: "Needs you" },
  { key: "merged", label: "Merged" },
  { key: "all", label: "All" },
];

const STATUS_STATES: Record<PrStatus, readonly PrState[]> = {
  open: ["needs-you", "in-review"],
  need: ["needs-you"],
  merged: ["merged"],
  all: ["needs-you", "in-review", "merged"],
};

export function prMatchesStatus(row: PrRow, status: PrStatus): boolean {
  return STATUS_STATES[status].includes(row.state);
}

/** A floor of the building as the Floor picker shows it. */
export interface PrFloor {
  key: string;
  name: string;
  /** The floor's CSS colour, drawn as a dot beside it in the Floor menu. */
  color?: string;
}

/** The rows of the floor with that key; every row when the key is null. */
function prsOnFloor<R extends FloorPrRow>(rows: R[], floor: string | null): R[] {
  return floor === null ? rows : rows.filter((row) => row.floor === floor);
}

/** The rows each status lists on the floor (null for every floor); the search plays no part. */
export function prStatusCounts(rows: FloorPrRow[], floor: string | null): Record<PrStatus, number> {
  const onFloor = prsOnFloor(rows, floor);
  const count = (status: PrStatus) => onFloor.filter((row) => prMatchesStatus(row, status)).length;
  return { open: count("open"), need: count("need"), merged: count("merged"), all: count("all") };
}

export interface PrFloorCounts {
  /** The rows the status lists, whatever floor they are on. */
  all: number;
  /** The rows the status lists on each floor; 0 for floors with none. */
  byFloor: Record<string, number>;
}

/** The rows the status lists on every floor and on each one; the search plays no part. */
export function prFloorCounts(rows: FloorPrRow[], status: PrStatus, floors: readonly PrFloor[]): PrFloorCounts {
  const matching = rows.filter((row) => prMatchesStatus(row, status));
  const byFloor: Record<string, number> = {};
  for (const floor of floors) byFloor[floor.key] = prsOnFloor(matching, floor.key).length;
  return { all: matching.length, byFloor };
}

/** An order of the list: by the work item's `since`, newest or oldest first, or the biggest change first. */
export type PrSort = "newest" | "oldest" | "biggest";

export const PR_SORTS: { key: PrSort; label: string }[] = [
  { key: "newest", label: "Newest" },
  { key: "oldest", label: "Oldest" },
  { key: "biggest", label: "Biggest change" },
];

const changeSize = (pr: PullRequestLink) => (pr.additions ?? 0) + (pr.deletions ?? 0);
const byNewest = (a: PrRow, b: PrRow) => b.age - a.age || b.pr.number - a.pr.number;
const SORT_ORDERS: Record<PrSort, (a: PrRow, b: PrRow) => number> = {
  newest: byNewest,
  oldest: (a, b) => byNewest(b, a),
  biggest: (a, b) => changeSize(b.pr) - changeSize(a.pr) || byNewest(a, b),
};

/**
 * The rows in the sort's order. Newest: the work item's `since` descending, then PR number descending; Oldest the reverse;
 * Biggest change: additions plus deletions descending (a missing value counts as 0), then Newest.
 */
export function sortPullRequests<R extends PrRow>(rows: R[], sort: PrSort): R[] {
  return [...rows].sort(SORT_ORDERS[sort]);
}

/** What the list shows: the rows under the status on the floor (null for all) that match the search, in the sort. */
export function listedPullRequests(rows: FloorPrRow[], filters: { status: PrStatus; floor: string | null; q: string; sort: PrSort }): FloorPrRow[] {
  const filtered = prsOnFloor(rows, filters.floor).filter((row) => prMatchesStatus(row, filters.status));
  return sortPullRequests(searchPullRequests(filtered, filters.q), filters.sort);
}

/** The rows whose PR title, `#<PR number>`, work item ref or `#<work item number>` contains the query, ignoring case. */
export function searchPullRequests<R extends PrRow>(rows: R[], q: string): R[] {
  const needle = q.trim().toLowerCase();
  if (needle === "") return rows;
  return rows.filter((row) =>
    [`#${row.pr.number}`, ...searchKeys(row.workItem), cleanText(row.pr.title)].some((field) => field.toLowerCase().includes(needle)),
  );
}

/** The filters of the Pull requests page as the address hash holds them. */
export interface PrsRoute {
  status: PrStatus;
  /** A floor key; null, or a key no floor has, lists every floor. */
  floor: string | null;
  sort: PrSort;
  q: string;
  statusMenu: boolean;
  floorMenu: boolean;
  sortMenu: boolean;
}

/** The plain `#prs` page: Open on every floor, Newest, no search, every menu closed. */
export const PRS_START: PrsRoute = { status: "open", floor: null, sort: "newest", q: "", statusMenu: false, floorMenu: false, sortMenu: false };

const segmentValue = (segments: string[], key: string) => segments.find((part) => part.startsWith(`${key}=`))?.slice(key.length + 1);

/** The route of a `#prs` hash; null for a hash of another page. An unknown `state=` reads as Open, an unknown `sort=` as Newest. */
export function prsRouteFromHash(hash: string): PrsRoute | null {
  const segments = hash.split(/[/?]/);
  if (segments[0] !== "#prs") return null;
  const state = segmentValue(segments, "state");
  const sort = segmentValue(segments, "sort");
  return {
    status: PR_STATUSES.find((s) => s.key === state)?.key ?? "open",
    floor: decodedSegment(hash, "floor"),
    sort: PR_SORTS.find((s) => s.key === sort)?.key ?? "newest",
    q: queryFromHash(hash),
    statusMenu: segments.includes("status-menu"),
    floorMenu: segments.includes("floor-menu"),
    sortMenu: segments.includes("sort-menu"),
  };
}

/** The hash of a route; Open, every floor, Newest and an empty search are left out, so the clean page is `#prs`. */
export function prsHash(route: PrsRoute): string {
  const segments = ["#prs"];
  if (route.status !== "open") segments.push(`state=${route.status}`);
  if (route.floor !== null) segments.push(`floor=${encodeURIComponent(route.floor)}`);
  if (route.q !== "") segments.push(`q=${encodeURIComponent(route.q)}`);
  if (route.sort !== "newest") segments.push(`sort=${route.sort}`);
  if (route.statusMenu) segments.push("status-menu");
  if (route.floorMenu) segments.push("floor-menu");
  if (route.sortMenu) segments.push("sort-menu");
  return segments.join("/");
}
