import type { FactoryWorkItem, StationInfo, WorkItem } from "../issueTypes";
import { currentAgentLabel } from "./agents";
import { blockedByText } from "./blockedBy";
import { cleanText } from "./text";
import { matchesRef } from "./workItemLabel";

export interface IssueCounts {
  open: number;
  needsYou: number;
}

export function issueCounts(workItems: WorkItem[]): IssueCounts {
  return {
    open: workItems.filter((t) => t.status !== "done" && t.status !== "closed").length,
    needsYou: workItems.filter((t) => t.status === "needs-input" || t.status === "failed").length,
  };
}

export type IssuePill = "need" | "fail" | "run" | "done";

/** A Status picker choice: one pill, or all of them. */
export type IssueStatus = "all" | IssuePill;

/** The Status menu in order, All first. */
export const ISSUE_PILLS: { key: IssueStatus; label: string }[] = [
  { key: "all", label: "All" },
  { key: "need", label: "Needs you" },
  { key: "fail", label: "Failed" },
  { key: "run", label: "Running" },
  { key: "done", label: "Done" },
];

/** The status line of a work item whose issue was closed on GitHub outside the factory. */
export function closedLine(workItem: WorkItem): string {
  return workItem.closedReason === "not_planned" ? "Closed on GitHub as not planned" : "Closed on GitHub";
}

/** The pill a work item is listed under; idle and held work items sit under none, as in the design, and closed ones under done. */
export function pillOf(workItem: WorkItem): IssuePill | null {
  switch (workItem.status) {
    case "needs-input":
      return "need";
    case "failed":
      return "fail";
    case "running":
      return "run";
    case "done":
    case "closed":
      return "done";
    case "held":
    case "idle":
      return null;
  }
}

export function pillCounts(workItems: WorkItem[]): Record<IssuePill, number> {
  const counts: Record<IssuePill, number> = { need: 0, fail: 0, run: 0, done: 0 };
  for (const workItem of workItems) {
    const pill = pillOf(workItem);
    if (pill) counts[pill] += 1;
  }
  return counts;
}

export type IssueSort = "waiting" | "recent" | "number";

export const ISSUE_SORTS: { key: IssueSort; label: string }[] = [
  { key: "waiting", label: "Longest waiting" },
  { key: "recent", label: "Newest" },
  { key: "number", label: "Number" },
];

/** The sort a status uses until one is chosen: newest for done, longest waiting otherwise. */
export function defaultSort(pill: IssueStatus): IssueSort {
  return pill === "done" ? "recent" : "waiting";
}

/**
 * The rows in sort order, as a new array. `since` is when the work item entered its current station.
 * Waiting is `since` ascending, recent is `since` descending, each breaking a tie with `compareByIssue`.
 * Number is highest first, with work items without an issue last, ordered by ref highest first.
 */
export function sortWorkItems(rows: WorkItem[], sort: IssueSort): WorkItem[] {
  const copy = [...rows];
  switch (sort) {
    case "recent":
      return copy.sort((a, b) => b.since - a.since || compareByIssue(b, a));
    case "number":
      return copy.sort((a, b) => Number(a.number === undefined) - Number(b.number === undefined) || compareByIssue(b, a));
    case "waiting":
      return copy.sort((a, b) => a.since - b.since || compareByIssue(a, b));
  }
}

/** Ascending by issue number when both have one, otherwise by ref with its digits read as numbers (C-39 before C-135). */
export function compareByIssue(a: WorkItem, b: WorkItem): number {
  if (a.number !== undefined && b.number !== undefined) return a.number - b.number;
  return a.ref.localeCompare(b.ref, undefined, { numeric: true });
}

export const ISSUE_PAGE_SIZE = 30;

/** The first `count` rows of a list that is revealed a page at a time. */
export function visibleRows<T>(rows: T[], count: number): T[] {
  return rows.slice(0, count);
}

/** The visible count after one more page, never beyond the rows there are. */
export function nextVisibleCount(count: number, total: number): number {
  return Math.min(count + ISSUE_PAGE_SIZE, total);
}

const ISSUE_EMPTY: Record<IssueStatus, { title: string; sub: string }> = {
  all: { title: "No work items yet", sub: "Work items show up here when a trigger starts one." },
  need: { title: "Nothing needs you", sub: "Work items waiting for your reply or approval show up here." },
  fail: { title: "Nothing failed", sub: "Work items that stop at a station show up here." },
  run: { title: "Nothing running", sub: "Work items being worked on show up here." },
  done: { title: "Nothing done yet", sub: "Merged work items and issues closed on GitHub show up here." },
};

/** The empty list's title and subline: the status's own text unless a floor, a station or the search narrows the list. */
export function issueEmpty(pill: IssueStatus, q: string, floorName: string | null, stationTitle: string | null): { title: string; sub: string } {
  const query = q.trim();
  if (query === "" && floorName === null && stationTitle === null) return ISSUE_EMPTY[pill];
  const status = pill === "all" ? "any status" : (ISSUE_PILLS.find((p) => p.key === pill)?.label ?? "");
  const title = query === "" ? "No work items match" : `No work items match “${query}”`;
  const sub = `in ${status}${floorName === null ? "" : ` on ${floorName}`}${stationTitle === null ? "" : ` at ${stationTitle}`}`;
  return { title, sub };
}

/** The number of the pull request that merged a done work item, shown on the right of its row. */
export function mergedPullRequest(workItem: WorkItem): number | null {
  const merged = workItem.pullRequests.filter((pr) => pr.merged);
  return (merged.filter((pr) => !pr.spec).pop() ?? merged.pop())?.number ?? null;
}

function withoutTrailingDots(text: string): string {
  let end = text.length;
  while (end > 0 && text[end - 1] === ".") end--;
  return text.slice(0, end);
}

/** What a work item held for a sign-in waits for, with the command that signs in. */
export function signInWaitText(server: string): string {
  return `Waiting for a sign-in to MCP server ${server}: run schematicx mcp connect ${server}`;
}

/** The reason on an open row's second line, after the station title; a held work item's reason before its blockers. */
export function issueReason(workItem: WorkItem): string {
  if (workItem.status === "held") return workItem.heldReason !== undefined ? "Held by a blocker" : (blockedByText(workItem.blockers) ?? "");
  switch (pillOf(workItem)) {
    case "need":
      if (workItem.waitingOn === "sign_in" && workItem.waitingServer !== undefined) return signInWaitText(cleanText(workItem.waitingServer));
      return workItem.waitingPr !== undefined ? `Review approved PR #${workItem.waitingPr}` : "Waiting for your reply";
    case "fail":
      return withoutTrailingDots(cleanText(workItem.failReason ?? "Stopped"));
    case "run":
      return "Working";
    case null:
      return workItem.waitingFor === "pr_settled" && workItem.waitingPr !== undefined ? `Waiting for the checks on PR #${workItem.waitingPr}` : "";
    case "done":
      return "";
  }
}

/**
 * An open row's second line: the current agent and its reason (the agent alone when there is no reason), or, while it
 * has spawns out, `Build · waiting on 2 at Coder` with the title of the first spawn's station.
 */
export function openLine(workItem: WorkItem, stations: StationInfo[]): string {
  const who = currentAgentLabel(workItem);
  const out = workItem.waitingOnSpawns ?? [];
  const [first] = out;
  if (first === undefined) {
    const reason = issueReason(workItem);
    return reason === "" ? who : `${who} · ${reason}`;
  }
  return `${who} · waiting on ${out.length} at ${cleanText(stations.find((s) => s.name === first)?.title ?? first)}`;
}

/** The number of the open pull request shown on the right of a running row. */
export function openPullRequest(workItem: WorkItem): number | null {
  const open = workItem.pullRequests.filter((pr) => !pr.merged);
  return (open.find((pr) => !pr.spec) ?? open[0])?.number ?? null;
}

/** The state of `#issues[/state=need|fail|run|done]`; all when absent or unknown. */
export function pillFromHash(hash: string): IssueStatus {
  const value = hash.split(/[/?]/).find((part) => part.startsWith("state="))?.slice("state=".length);
  return ISSUE_PILLS.find((p) => p.key === value)?.key ?? "all";
}

/** The sort of a `/sort=waiting|recent|number` route segment; null when absent or unknown. */
export function sortFromHash(hash: string): IssueSort | null {
  const value = hash.split(/[/?]/).find((part) => part.startsWith("sort="))?.slice("sort=".length);
  return ISSUE_SORTS.find((s) => s.key === value)?.key ?? null;
}

/** Whether the hash has a `/sort-menu` segment, which loads the Sort menu open. */
export function menuFromHash(hash: string): boolean {
  return hash.split(/[/?]/).includes("sort-menu");
}

/** The decoded value of the hash's `/<name>=<value>` segment; null when absent or empty. */
export function decodedSegment(hash: string, name: string): string | null {
  const prefix = `${name}=`;
  const value = hash.split(/[/?]/).find((part) => part.startsWith(prefix))?.slice(prefix.length) ?? "";
  if (value === "") return null;
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

/** The slug of a `/station=<slug>` route segment; null when absent or empty. */
export function stationFromHash(hash: string): string | null {
  return decodedSegment(hash, "station");
}

/**
 * The key of a `/floor=<key>` route segment, else of a `/factory=<key>` one, the form of links to Go's earlier Issues
 * page; null when both are absent or empty.
 */
export function floorFromHash(hash: string): string | null {
  return decodedSegment(hash, "floor") ?? decodedSegment(hash, "factory");
}

/** Whether the hash has a `/floor-menu` segment, or the `/factory-menu` of Go's earlier Issues page, which loads the Floor menu open. */
export function floorMenuFromHash(hash: string): boolean {
  const segments = hash.split(/[/?]/);
  return segments.includes("floor-menu") || segments.includes("factory-menu");
}

/** Whether the hash has a `/station-menu` segment, which loads the Station menu open. */
export function stationMenuFromHash(hash: string): boolean {
  return hash.split(/[/?]/).includes("station-menu");
}

/** Whether the hash has a `/status-menu` segment, which loads the Status menu open. */
export function statusMenuFromHash(hash: string): boolean {
  return hash.split(/[/?]/).includes("status-menu");
}

/** A floor of the building with its stations in route order. */
export interface IssueFloor {
  key: string;
  /** The floor name the building and sidebar show. */
  name: string;
  /** The floor's CSS colour, drawn as a dot beside it in the Floor menu. */
  color?: string;
  stations: StationInfo[];
}

/** A Station menu entry: a station name that may occur on several floors. */
export interface MenuStation {
  name: string;
  title: string;
}

/**
 * The agent station names of every floor, each once, in floor order then station order. A name's title is the one of
 * the first floor that has it.
 */
export function stationMenu(floors: IssueFloor[]): MenuStation[] {
  const menu: MenuStation[] = [];
  for (const floor of floors) {
    for (const station of floor.stations) {
      if (station.agent && !menu.some((m) => m.name === station.name)) menu.push({ name: station.name, title: station.title });
    }
  }
  return menu;
}

/** The rows currently at a station of that name, whatever their floor; every row when the slug is null. */
export function filterByStation(rows: WorkItem[], slug: string | null): WorkItem[] {
  return slug === null ? rows : rows.filter((t) => t.currentStation === slug);
}

/** The rows of the floor with that key; every row when the key is null. */
function filterByFloor(rows: FactoryWorkItem[], key: string | null): FactoryWorkItem[] {
  return key === null ? rows : rows.filter((t) => t.factory === key);
}

/** The slug when the menu has a station of that name, else null so the menu falls back to All. */
export function knownStation(slug: string | null, stations: MenuStation[]): string | null {
  return slug !== null && stations.some((s) => s.name === slug) ? slug : null;
}

/** The key when the building has a floor with it, else null so the menu falls back to All. */
export function knownFloor(key: string | null, floors: IssueFloor[]): string | null {
  return key !== null && floors.some((f) => f.key === key) ? key : null;
}

/** Whether a work item is listed under the status; All lists every work item that has a pill, and held ones. */
function hasStatus(workItem: WorkItem, pill: IssueStatus): boolean {
  const own = pillOf(workItem);
  if (pill === "all") return own !== null || workItem.status === "held";
  return own === pill;
}

function inPill(workItems: WorkItem[], pill: IssueStatus): WorkItem[] {
  return workItems.filter((t) => hasStatus(t, pill));
}

/** Per-status counts on the floor and at the station (each null for all), Done and All included; the search plays no part. */
export function statusCounts(workItems: FactoryWorkItem[], floor: string | null, station: string | null): Record<IssueStatus, number> {
  const here = filterByStation(filterByFloor(workItems, floor).map((t) => t.workItem), station);
  return { all: inPill(here, "all").length, ...pillCounts(here) };
}

export interface FloorCounts {
  /** The work items under the pill at the station, whatever floor they are on. */
  all: number;
  /** The work items under the pill at the station on each floor; 0 for floors with none. */
  byFloor: Record<string, number>;
}

/** Per-floor counts for one pill at the station (null for every station), in floor order; the search plays no part. */
export function floorCounts(workItems: FactoryWorkItem[], pill: IssueStatus, station: string | null, floors: IssueFloor[]): FloorCounts {
  const matching = workItems.filter((t) => hasStatus(t.workItem, pill) && (station === null || t.workItem.currentStation === station));
  const byFloor: Record<string, number> = {};
  for (const floor of floors) byFloor[floor.key] = matching.filter((t) => t.factory === floor.key).length;
  return { all: matching.length, byFloor };
}

export interface StationCounts {
  /** The work items under the pill on the floor, whatever station they are at. */
  all: number;
  /** The work items under the pill on the floor at a station of each name; 0 for names with none. */
  byStation: Record<string, number>;
}

/** Per-station counts for one pill on the floor (null for every floor), in the order of `stations`; the search plays no part. */
export function stationCounts(workItems: FactoryWorkItem[], pill: IssueStatus, floor: string | null, stations: MenuStation[]): StationCounts {
  const matching = inPill(filterByFloor(workItems, floor).map((t) => t.workItem), pill);
  const byStation: Record<string, number> = {};
  for (const station of stations) byStation[station.name] = matching.filter((t) => t.currentStation === station.name).length;
  return { all: matching.length, byStation };
}

/** The text of a `/q=<text>` route segment, URL-decoded; empty when absent. */
export function queryFromHash(hash: string): string {
  const value = hash.split(/[/?]/).find((part) => part.startsWith("q="))?.slice("q=".length) ?? "";
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

/** The filters of the Issues page as the address hash holds them; `sort` is null until a sort is chosen. */
export interface IssuesRoute {
  pill: IssueStatus;
  q: string;
  floor: string | null;
  station: string | null;
  sort: IssueSort | null;
  sortMenu: boolean;
  stationMenu: boolean;
  statusMenu: boolean;
  floorMenu: boolean;
}

/** The plain `#issues` page: All, no search, every floor and station, All's own sort, every menu closed. */
export const ISSUES_START: IssuesRoute = {
  pill: "all",
  q: "",
  floor: null,
  station: null,
  sort: null,
  sortMenu: false,
  stationMenu: false,
  statusMenu: false,
  floorMenu: false,
};

/** The route of an `#issues` hash; null for a hash of another page. */
export function issuesRouteFromHash(hash: string): IssuesRoute | null {
  if (hash.split(/[/?]/)[0] !== "#issues") return null;
  return {
    pill: pillFromHash(hash),
    q: queryFromHash(hash),
    floor: floorFromHash(hash),
    station: stationFromHash(hash),
    sort: sortFromHash(hash),
    sortMenu: menuFromHash(hash),
    stationMenu: stationMenuFromHash(hash),
    statusMenu: statusMenuFromHash(hash),
    floorMenu: floorMenuFromHash(hash),
  };
}

/** The hash of a route; defaults are left out, so the clean page, All, is `#issues` and Needs you is `#issues/state=need`. */
export function issuesHash(route: IssuesRoute): string {
  const segments = ["#issues"];
  if (route.pill !== "all") segments.push(`state=${route.pill}`);
  if (route.q !== "") segments.push(`q=${encodeURIComponent(route.q)}`);
  if (route.floor !== null) segments.push(`floor=${encodeURIComponent(route.floor)}`);
  if (route.station !== null) segments.push(`station=${encodeURIComponent(route.station)}`);
  if (route.sort !== null) segments.push(`sort=${route.sort}`);
  if (route.sortMenu) segments.push("sort-menu");
  if (route.stationMenu) segments.push("station-menu");
  if (route.statusMenu) segments.push("status-menu");
  if (route.floorMenu) segments.push("floor-menu");
  return segments.join("/");
}

/** The rows whose ref, number or cleaned title contains the query, ignoring case and a leading `#`. */
export function searchWorkItems(rows: WorkItem[], q: string): WorkItem[] {
  const needle = q.trim().replace(/^#/, "").toLowerCase();
  if (needle === "") return rows;
  return rows.filter(
    (t) =>
      matchesRef(t, needle) ||
      (t.number !== undefined && String(t.number).includes(needle)) ||
      cleanText(t.title).toLowerCase().includes(needle),
  );
}

export interface IssueRowOptions {
  /** Defaults to the pill's own order. */
  sort?: IssueSort;
  /** A station slug the factory has; null for every station. */
  station?: string | null;
  q?: string;
}

export interface FloorIssueRowOptions extends IssueRowOptions {
  /** A floor key; null for every floor. */
  floor?: string | null;
}

/**
 * The work items under a status, narrowed by station and search text, in the chosen order. In All, longest waiting and
 * newest list every open row before the done ones; number mixes them.
 */
export function issueRows(workItems: WorkItem[], pill: IssueStatus, { sort = defaultSort(pill), station = null, q = "" }: IssueRowOptions = {}): WorkItem[] {
  const sorted = sortWorkItems(inPill(workItems, pill), sort);
  const ordered = pill === "all" && sort !== "number" ? [...sorted.filter((t) => pillOf(t) !== "done"), ...sorted.filter((t) => pillOf(t) === "done")] : sorted;
  return searchWorkItems(filterByStation(ordered, station), q);
}

/** The rows under a status on the chosen floor, as `issueRows` orders and narrows them, each still tagged with its floor. */
export function floorIssueRows(
  workItems: FactoryWorkItem[],
  pill: IssueStatus,
  { floor = null, ...options }: FloorIssueRowOptions = {},
): FactoryWorkItem[] {
  const onFloor = filterByFloor(workItems, floor);
  const tagged = new Map(onFloor.map((t) => [t.workItem, t]));
  return issueRows(onFloor.map((t) => t.workItem), pill, options).flatMap((t) => {
    const row = tagged.get(t);
    return row ? [row] : [];
  });
}
