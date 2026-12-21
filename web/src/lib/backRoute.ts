import { overviewHash } from "./overviewRoute";

/** The page a work item was opened from, where its breadcrumb starts; a jump (Inbox, search) starts at `issues`. */
export type BackPage = "building" | "floor" | "issues" | "prs" | "activity";

const BACK = "back=";

const PAGES: readonly BackPage[] = ["building", "floor", "issues", "prs", "activity"];

const isBackPage = (value: string): value is BackPage => (PAGES as readonly string[]).includes(value);

/** The first segment of a work item's hash, `#work-item/<ref>/...`. */
const WORK_ITEM_ROUTE = "#work-item";

const OLD_PREFIX = "#ticket/";

/** The page of the `back=<page>` segment of a `#work-item/<n>/...` hash; null when absent, unknown or on another route. */
export function backFromHash(hash: string): BackPage | null {
  const segments = hash.split(/[/?]/);
  if (segments[0] !== WORK_ITEM_ROUTE) return null;
  const value = segments.find((part) => part.startsWith(BACK))?.slice(BACK.length) ?? "";
  return isBackPage(value) ? value : null;
}

const withBack = (base: string, back: BackPage | null) => (back === null ? base : `${base}/${BACK}${back}`);

/** What a hash names a work item by: its floor ref, else its issue number, else its id. */
export interface WorkItemAddress {
  id: string;
  ref?: string;
  number?: number;
}

// The `w` keeps an id apart from an issue number.
const ID_PREFIX = "w";

const REF_SEGMENT = /^[a-z]+-[1-9]\d*$/i;

/** The segment naming a work item: its ref (`F-37`); `<n>` or `w<id>` only for an address without a ref. */
export function workItemSegment(item: WorkItemAddress): string {
  if (item.ref !== undefined) return item.ref;
  return item.number === undefined ? `${ID_PREFIX}${encodeURIComponent(item.id)}` : String(item.number);
}

/** The work item segment of a `#work-item/...` hash: `<letters>-<n>`, `<n>` or `w<id>`; null otherwise. */
export function workItemSegmentFromHash(hash: string): string | null {
  const segments = hash.split(/[/?]/);
  if (segments[0] !== WORK_ITEM_ROUTE) return null;
  const segment = segments[1] ?? "";
  if (REF_SEGMENT.test(segment)) return segment;
  if (segment.length > ID_PREFIX.length && segment.startsWith(ID_PREFIX)) return segment;
  const number = Number(segment);
  return /^\d+$/.test(segment) && number > 0 ? String(number) : null;
}

const GITHUB_KEY = /#(\d+)$/;

function issueNumber(item: { number?: number; links?: { tracker: string; key: string }[] }): number | undefined {
  if (item.number !== undefined) return item.number;
  const key = item.links?.find((link) => link.tracker === "github")?.key;
  const match = key === undefined ? null : GITHUB_KEY.exec(key);
  return match === null ? undefined : Number(match[1]);
}

/**
 * True when `segment` names the work item: a ref segment by its ref, a number by its issue number (its `number` or its
 * GitHub link), `w<id>` by its id. Old addresses keep working through the last two.
 */
export function namesWorkItem(item: { id: string; ref: string; number?: number; links?: { tracker: string; key: string }[] }, segment: string): boolean {
  if (item.ref.toLowerCase() === segment.toLowerCase()) return true;
  if (/^\d+$/.test(segment)) return issueNumber(item) === Number(segment);
  // An id may itself look like a ref (`wstarted-1`), so the id form is tried after a ref that did not match.
  return segment === `${ID_PREFIX}${encodeURIComponent(item.id)}`;
}

/** The `#work-item/...` hash with its work item segment replaced by `segment`, every other segment kept. */
export function withWorkItemSegment(hash: string, segment: string): string {
  const rest = hash.slice(WORK_ITEM_ROUTE.length + 1);
  const cut = rest.search(/[/?]/);
  return `${WORK_ITEM_ROUTE}/${segment}${cut === -1 ? "" : rest.slice(cut)}`;
}

/** `#work-item/<ref>`, with `/back=<page>` when the work item was opened from a page. */
export function workItemHash(item: WorkItemAddress, back: BackPage | null): string {
  return withBack(`${WORK_ITEM_ROUTE}/${workItemSegment(item)}`, back);
}

const AGENT = "agent";

/** The agent a work item hash names; `number` is null for the station's newest agent. */
export interface AgentRoute {
  station: string;
  number: number | null;
}

/** `#work-item/<ref>/agent/<station>/<k>`, with `/back=<page>` when the work item was opened from a page. */
export function agentHash(item: WorkItemAddress, back: BackPage | null, agent: { station: string; number: number }): string {
  return withBack(`${WORK_ITEM_ROUTE}/${workItemSegment(item)}/${AGENT}/${encodeURIComponent(agent.station)}/${agent.number}`, back);
}

function decoded(segment: string): string | null {
  try {
    return decodeURIComponent(segment);
  } catch {
    return null;
  }
}

const isNamed = (segment: string | undefined): segment is string => segment !== undefined && segment !== "" && !segment.includes("=");

/**
 * The agent of `#work-item/<n>/agent/<station>/<k>`; `#work-item/<n>/agent/<station>` and the older
 * `#work-item/<n>/<station>` name the station's newest agent. Null for a work item's overview, another route or an agent
 * number that is not a positive integer.
 */
export function agentRouteFromHash(hash: string): AgentRoute | null {
  const segments = hash.split(/[/?]/);
  if (segments[0] !== WORK_ITEM_ROUTE) return null;
  const [, , first, second, third] = segments;
  if (!isNamed(first)) return null;
  if (first !== AGENT) {
    const station = decoded(first);
    return station === null ? null : { station, number: null };
  }
  const station = isNamed(second) ? decoded(second) : null;
  if (station === null) return null;
  if (!isNamed(third)) return { station, number: null };
  const number = Number(third);
  return Number.isInteger(number) && number > 0 ? { station, number } : null;
}

/** The `#work-item/...` hash an old `#ticket/...` hash now names, every following segment kept; null for any other hash. */
export function redirectedHash(hash: string): string | null {
  return hash.startsWith(OLD_PREFIX) ? `${WORK_ITEM_ROUTE}/${hash.slice(OLD_PREFIX.length)}` : null;
}

/** The hash a page opens at when nothing of it was remembered; a floor with no key is the building. */
export function backDefault(page: BackPage, floor: string | null): string {
  switch (page) {
    case "building":
      return "#overview";
    case "floor":
      return floor === null ? "#overview" : overviewHash(floor, null);
    case "activity":
    case "issues":
    case "prs":
      return `#${page}`;
  }
}
