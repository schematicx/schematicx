import type { FactoryWorkItem, StationInfo, WorkItem } from "../issueTypes";
import { currentAgentLabel, ownAgentName, stationTitle, workItemAgent } from "./agents";
import { githubWaitTitle } from "./banner";
import { compareByIssue, issueReason } from "./issues";
import { cleanText } from "./text";
import { searchKeys } from "./workItemLabel";

export type { FactoryWorkItem };

export interface InboxItem {
  factory: string;
  workItem: WorkItem;
  /** The row's second line: who asks and why, `<station> · <reason>`. */
  line: string;
  /** What the person is asked to do, as the line tells it. */
  ask: InboxAsk;
}

// A spawned agent asks from its own station while the work item stays at its spawner's, which keeps running.
function spawnedAsker(workItem: WorkItem, stations: StationInfo[]): string | undefined {
  if (workItem.waitingOn !== "person" || workItem.stations[workItem.currentStation]?.state === "waiting") return undefined;
  const station = Object.keys(workItem.stations).find((name) => name !== workItem.currentStation && workItem.stations[name]?.state === "waiting");
  const agent = station === undefined ? undefined : workItemAgent(workItem, station, null);
  if (station === undefined || agent === undefined) return undefined;
  const title = stations.find((s) => s.name === station)?.title ?? stationTitle(station);
  return ownAgentName(workItem, station, cleanText(title), agent.number);
}

function reasonOf(workItem: WorkItem): string {
  if (workItem.status === "held") return cleanText(workItem.heldReason ?? "");
  if (workItem.status === "needs-input" && workItem.waitingOn === "github" && workItem.waitingFor !== undefined) {
    const pr = workItem.waitingPr ?? workItem.pr;
    return pr === undefined ? "Waiting for a PR" : githubWaitTitle(workItem.waitingFor, pr);
  }
  return issueReason(workItem);
}

// Only a reply is Answer, also on a work item with a pull request; a wait on its merge or an approval is Merge.
const MERGE_WAITS: NonNullable<WorkItem["waitingFor"]>[] = ["pr_merged", "person_approval", "github_approvals"];

function askOf(workItem: WorkItem): InboxAsk {
  if (workItem.status === "failed") return "failed";
  if (workItem.status === "held" || workItem.waitingOn === "sign_in") return "blocked";
  if (workItem.waitingFor !== undefined && MERGE_WAITS.includes(workItem.waitingFor)) return "merge";
  return "question";
}

function rowOf(workItem: WorkItem, stations: StationInfo[]): Pick<InboxItem, "line" | "ask"> {
  const asker = spawnedAsker(workItem, stations);
  if (asker !== undefined) return { line: `${asker} · Waiting for your reply`, ask: "question" };
  const who = currentAgentLabel(workItem);
  const reason = reasonOf(workItem);
  return { line: reason === "" ? who : `${who} · ${reason}`, ask: askOf(workItem) };
}

export const waitsForPerson = (workItem: WorkItem) =>
  workItem.status === "needs-input" || workItem.status === "failed" || (workItem.status === "held" && workItem.heldReason !== undefined);

/** Work items of every factory waiting for the person, newest wait first; derived from the snapshots so nothing can go stale. */
export function inboxItems(workItems: FactoryWorkItem[], query = ""): InboxItem[] {
  const needle = query.trim().toLowerCase();
  const matches = ({ workItem, line }: InboxItem) =>
    [...searchKeys(workItem), cleanText(workItem.title), line].join("\n").toLowerCase().includes(needle);
  return workItems
    .filter(({ workItem }) => waitsForPerson(workItem))
    .map(({ factory, workItem, stations = [] }) => ({ factory, workItem, ...rowOf(workItem, stations) }))
    .filter(matches)
    .sort((a, b) => b.workItem.since - a.workItem.since || compareByIssue(b.workItem, a.workItem));
}

/** What the person is asked to do about a work item: the Inbox's Asks picker. */
export type InboxAsk = "question" | "merge" | "failed" | "blocked";

export const INBOX_ASKS: { key: InboxAsk; label: string }[] = [
  { key: "question", label: "Answer" },
  { key: "merge", label: "Merge" },
  { key: "failed", label: "Failed" },
  { key: "blocked", label: "Blocked" },
];

export type InboxMenu = "ask" | "floor";

/** The state of `#inbox[/q=<text>][/ask=question|merge|failed|blocked][/floor=<key>][/ask-menu|/floor-menu]`. */
export interface InboxRoute {
  q: string;
  ask: InboxAsk | null;
  floor: string | null;
  menu: InboxMenu | null;
}

/** The Inbox with no search and both pickers on All, as `#inbox` names it. */
export const INBOX_START: InboxRoute = { q: "", ask: null, floor: null, menu: null };

function decoded(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

/** The route of an `#inbox` hash; null for a hash of another page. An unknown ask falls back to All. */
export function inboxRouteFromHash(hash: string): InboxRoute | null {
  const segments = hash.split("/");
  if (segments[0] !== "#inbox") return null;
  const value = (name: string) => segments.find((part) => part.startsWith(`${name}=`))?.slice(name.length + 1);
  const floor = decoded(value("floor") ?? "");
  let menu: InboxMenu | null = null;
  if (segments.includes("ask-menu")) menu = "ask";
  else if (segments.includes("floor-menu")) menu = "floor";
  return {
    q: decoded(value("q") ?? ""),
    ask: INBOX_ASKS.find((a) => a.key === value("ask"))?.key ?? null,
    floor: floor === "" ? null : floor,
    menu,
  };
}

/** The hash of a route; All and an empty search are left out, so the clean Inbox is `#inbox`. */
export function inboxHash(route: InboxRoute): string {
  const segments = ["#inbox"];
  if (route.q !== "") segments.push(`q=${encodeURIComponent(route.q)}`);
  if (route.ask !== null) segments.push(`ask=${route.ask}`);
  if (route.floor !== null) segments.push(`floor=${encodeURIComponent(route.floor)}`);
  if (route.menu !== null) segments.push(`${route.menu}-menu`);
  return segments.join("/");
}

export interface InboxView {
  /** The rows the pickers leave. */
  shown: InboxItem[];
  /** The rows on the picked floor, whatever is asked: the count of Asks' All. */
  onFloor: number;
  /** The asks that occur on the picked floor, and the picked ask, in picker order, each with its count there. */
  asks: { key: InboxAsk; label: string; count: number }[];
  /** The floors that occur among the items. */
  floors: string[];
  /** The picked floor, or null for All when none is picked. */
  floor: string | null;
}

/**
 * The items under the route's Asks and Floor picks. A floor that is not among `knownFloors` counts as All, unless no
 * floors are known yet, so a pick from the address is kept while the factories load.
 */
export function inboxView(items: InboxItem[], route: InboxRoute, knownFloors: string[]): InboxView {
  const floor = route.floor !== null && (knownFloors.length === 0 || knownFloors.includes(route.floor)) ? route.floor : null;
  const onFloor = items.filter((i) => floor === null || i.factory === floor);
  const shown = onFloor.filter((i) => route.ask === null || i.ask === route.ask);
  const asks = INBOX_ASKS.map((a) => ({ ...a, count: onFloor.filter((i) => i.ask === a.key).length })).filter((a) => a.count > 0 || a.key === route.ask);
  const floors = knownFloors.filter((key) => items.some((i) => i.factory === key));
  return { shown, onFloor: onFloor.length, asks, floors, floor };
}
