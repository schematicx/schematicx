import type { WorkItemSummary } from "../data/types";
import type { FactoryWire, WorkItemWire } from "../types";

/** A work item tagged with the key of the factory it belongs to. */
export interface FactoryWorkItem {
  factory: string;
  workItem: WorkItemSummary;
}

const NUMBER = /^#?\d+$/;

export interface FloorResult {
  kind: "floor";
  key: string;
  /** `Floor N`, floor 1 being the first in floor order. */
  shortKey: string;
  name: string;
  open: number;
}

export interface WorkItemResult {
  kind: "workItem";
  /** The key of the work item's floor. */
  floor: string;
  id: string;
  /** `#<issue>`, or empty for a scheduled work item, which has no issue. */
  shortKey: string;
  title: string;
  floorName: string;
}

export type SearchResult = FloorResult | WorkItemResult;

export const MAX_RESULTS = 8;

const isOpen = (workItem: WorkItemSummary) => workItem.status !== "done";

/**
 * The sidebar search's results for `text`, ignoring case: floors whose name contains it, then work items of every floor,
 * in floor order, whose title contains it or, when the text is a number with or without `#`, whose issue number
 * contains it. At most {@link MAX_RESULTS}; an empty text finds nothing.
 */
export function searchResults(text: string, floors: FactoryWire[], everyWorkItem: FactoryWorkItem[]): SearchResult[] {
  const query = text.trim().toLowerCase();
  if (query === "") return [];
  const number = NUMBER.test(query) ? query.replace("#", "") : null;
  const workItemsOf = (key: string) => everyWorkItem.filter((t) => t.factory === key).map((t) => t.workItem);
  const floorResults = floors.flatMap((floor, index): FloorResult[] =>
    floor.name.toLowerCase().includes(query)
      ? [{ kind: "floor", key: floor.key, shortKey: `Floor ${index + 1}`, name: floor.name, open: workItemsOf(floor.key).filter(isOpen).length }]
      : [],
  );
  const workItemResults = floors.flatMap((floor) =>
    workItemsOf(floor.key)
      .filter((t) => t.title.toLowerCase().includes(query) || (number !== null && t.issue !== 0 && String(t.issue).includes(number)))
      .map((t): WorkItemResult => ({ kind: "workItem", floor: floor.key, id: t.id, shortKey: t.issue === 0 ? "" : `#${t.issue}`, title: t.title, floorName: floor.name })),
  );
  return [...floorResults, ...workItemResults].slice(0, MAX_RESULTS);
}

/**
 * Whether `workItem` matches the find text, ignoring case and surrounding spaces: a number, with or without `#`, matches
 * when the issue number contains it (a scheduled item, issue 0, has none); any other text when the title contains it.
 * An empty text matches nothing.
 */
export function matchesFind(workItem: WorkItemWire, text: string): boolean {
  const query = text.trim().toLowerCase();
  if (query === "") return false;
  if (NUMBER.test(query)) return workItem.issue !== 0 && String(workItem.issue).includes(query.replace("#", ""));
  return workItem.title.toLowerCase().includes(query);
}

const FIND = "find=";

// A malformed escape such as `%` is kept as typed instead of failing the page.
function decodeSegment(part: string): string {
  try {
    return decodeURIComponent(part);
  } catch {
    return part;
  }
}

/** The text of the hash's `find=<text>` segment, URL-decoded; empty when absent. */
export function findFromHash(hash: string): string {
  const segment = hash.replace(/^#/, "").split(/[/?]/).find((part) => part.startsWith(FIND));
  return segment === undefined ? "" : decodeSegment(segment.slice(FIND.length));
}

/**
 * The hash with its `find=` segment set to `text`, after every other segment and before a `?` query; an empty text
 * removes the segment.
 */
export function hashWithFind(hash: string, text: string): string {
  const at = hash.indexOf("?");
  const path = at < 0 ? hash : hash.slice(0, at);
  const query = at < 0 ? "" : hash.slice(at);
  const segments = path.replace(/^#/, "").split("/").filter((part) => part !== "" && !part.startsWith(FIND));
  if (text !== "") segments.push(`${FIND}${encodeURIComponent(text)}`);
  return `#${segments.join("/")}${query}`;
}
