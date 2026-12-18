import type { WorkItemStatus, WorkItemSummary } from "../data/types";
import type { FactoryWire } from "../types";
import { githubWaitTitle } from "./banner";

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

function inFactory(items: WorkItemSummary[], factory: string | null): WorkItemSummary[] {
  return factory === null ? items : items.filter((item) => item.factory === factory);
}

function atStation(items: WorkItemSummary[], station: string | null): WorkItemSummary[] {
  return station === null ? items : items.filter((item) => item.station === station);
}

function underStatus(items: WorkItemSummary[], status: IssueStatus): WorkItemSummary[] {
  return status === "all" ? items : items.filter((item) => pillOf(item.status) === status);
}

/**
 * How many of a factory's work items at a station each status lists, each null for every one; All counts every one.
 */
export function statusCounts(items: WorkItemSummary[], factory: string | null = null, station: string | null = null): Record<IssueStatus, number> {
  const mine = atStation(inFactory(items, factory), station);
  const counts: Record<IssueStatus, number> = { all: mine.length, need: 0, fail: 0, run: 0, done: 0 };
  for (const item of mine) counts[pillOf(item.status)] += 1;
  return counts;
}

/** How many work items at a station (null for every one) each factory of `keys` lists under a status, 0 for none. */
export function factoryCounts(items: WorkItemSummary[], status: IssueStatus, keys: string[], station: string | null = null): Record<string, number> {
  const counts: Record<string, number> = Object.fromEntries(keys.map((key) => [key, 0]));
  for (const item of underStatus(atStation(items, station), status)) if (item.factory in counts) counts[item.factory]! += 1;
  return counts;
}

/** How many of a factory's work items (null for every factory's) each station of `names` has under a status. */
export function stationCounts(items: WorkItemSummary[], status: IssueStatus, factory: string | null, names: string[]): Record<string, number> {
  const counts: Record<string, number> = Object.fromEntries(names.map((name) => [name, 0]));
  for (const item of underStatus(inFactory(items, factory), status)) if (item.station in counts) counts[item.station]! += 1;
  return counts;
}

/**
 * The Station menu: every factory's agent stations, each station a work item is at and the chosen one, `kept`; once each,
 * in alphabetical order. A wait station shows only while a work item is held there, as no agent works at it.
 */
export function stationMenu(factories: FactoryWire[], items: WorkItemSummary[], kept: string | null = null): string[] {
  const agentStations = factories.flatMap((f) => f.stations.filter((s) => s.kind === "agent").map((s) => s.name));
  const names = new Set([...agentStations, ...items.map((item) => item.station)]);
  if (kept !== null) names.add(kept);
  return [...names].sort((a, b) => a.localeCompare(b));
}

/** The chosen station: `name` when `known` has it, else null for All. */
export function knownStation(name: string | null, known: string[]): string | null {
  return name !== null && known.includes(name) ? name : null;
}

/** The chosen factory: `key` when a factory has it, else null for All. */
export function knownFactory(key: string | null, keys: string[]): string | null {
  return key !== null && keys.includes(key) ? key : null;
}

export type IssueSort = "waiting" | "recent" | "number";

/** Done and All are revealed this many rows at a time, since Done grows without bound. */
export const ISSUE_PAGE_SIZE = 30;

/** The first `count` rows of a list that is revealed a page at a time. */
export function visibleRows<T>(rows: T[], count: number): T[] {
  return rows.slice(0, count);
}

/** The visible count after one more page, never beyond the rows there are. */
export function nextVisibleCount(count: number, total: number): number {
  return Math.min(count + ISSUE_PAGE_SIZE, total);
}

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
  /** Every factory's work items when null or left out. */
  factory?: string | null;
  /** The work items at every station when null or left out. */
  station?: string | null;
}

/**
 * The work items of a factory at a station under a status matching the search, in the chosen order; under All a time sort lists
 * open ones first.
 */
export function issueRows(items: WorkItemSummary[], status: IssueStatus, { sort = defaultSort(status), q = "", factory = null, station = null }: IssueRowOptions = {}): WorkItemSummary[] {
  const under = underStatus(atStation(inFactory(items, factory), station), status);
  const sorted = sortWorkItems(under, sort);
  const isDone = (item: WorkItemSummary) => item.status === "done";
  const ordered = status === "all" && sort !== "number" ? [...sorted.filter((item) => !isDone(item)), ...sorted.filter(isDone)] : sorted;
  return searchWorkItems(ordered, q);
}

/** The reason after the repository and station on a row's second line. */
export function issueReason(item: WorkItemSummary): string {
  switch (pillOf(item.status)) {
    case "need":
      if (item.waitingFor === undefined) return "Waiting for your reply";
      return item.waitingPr === undefined ? "Waiting for a PR" : githubWaitTitle(item.waitingFor, item.waitingPr);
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

/** The empty list's title and subline: the status's own text, unless a factory, a station or the search narrows it. */
export function issueEmpty(status: IssueStatus, q: string, factoryName: string | null = null, station: string | null = null): { title: string; sub: string } {
  const query = q.trim();
  if (query === "" && factoryName === null && station === null) return ISSUE_EMPTY[status];
  const label = status === "all" ? "any status" : ISSUE_STATUSES.find((s) => s.key === status)?.label;
  const title = query === "" ? "No work items match" : `No work items match “${query}”`;
  const sub = `in ${label}${factoryName === null ? "" : ` on ${factoryName}`}${station === null ? "" : ` at ${station}`}`;
  return { title, sub };
}

/**
 * The state of
 * `#issues[/state=…][/factory=<key>][/station=<encoded>][/q=<encoded>][/sort=waiting|recent|number][/sort-menu][/status-menu]
 * [/factory-menu][/station-menu]`.
 */
export interface IssuesRoute {
  status: IssueStatus;
  /** The factory key as the hash gives it, null for All; a key no factory has also reads as All (see knownFactory). */
  factory: string | null;
  /** The station name as the hash gives it, null for All; a name not in the menu also reads as All (see knownStation). */
  station: string | null;
  q: string;
  /** Null until a sort is chosen, so the status's own sort applies. */
  sort: IssueSort | null;
  sortMenu: boolean;
  statusMenu: boolean;
  factoryMenu: boolean;
  stationMenu: boolean;
}

/** The plain `#issues` page: All, no search, All's own sort, every menu closed. */
export const ISSUES_START: IssuesRoute = {
  status: "all",
  factory: null,
  station: null,
  q: "",
  sort: null,
  sortMenu: false,
  statusMenu: false,
  factoryMenu: false,
  stationMenu: false,
};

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
  const factory = value("factory");
  const station = value("station");
  return {
    status: ISSUE_STATUSES.find((s) => s.key === state)?.key ?? "all",
    factory: factory ? queryOf(factory) : null,
    station: station ? queryOf(station) : null,
    q: queryOf(value("q") ?? ""),
    sort: ISSUE_SORTS.find((s) => s.key === sort)?.key ?? null,
    sortMenu: segments.includes("sort-menu"),
    statusMenu: segments.includes("status-menu"),
    factoryMenu: segments.includes("factory-menu"),
    stationMenu: segments.includes("station-menu"),
  };
}

/** The hash of a route with its defaults left out: `#issues`, `#issues/state=need/q=snap`, `#issues/sort=number`. */
export function issuesHash(route: IssuesRoute): string {
  const segments = ["#issues"];
  if (route.status !== "all") segments.push(`state=${route.status}`);
  if (route.factory !== null) segments.push(`factory=${encodeURIComponent(route.factory)}`);
  if (route.station !== null) segments.push(`station=${encodeURIComponent(route.station)}`);
  if (route.q !== "") segments.push(`q=${encodeURIComponent(route.q)}`);
  if (route.sort !== null) segments.push(`sort=${route.sort}`);
  if (route.sortMenu) segments.push("sort-menu");
  if (route.statusMenu) segments.push("status-menu");
  if (route.factoryMenu) segments.push("factory-menu");
  if (route.stationMenu) segments.push("station-menu");
  return segments.join("/");
}
