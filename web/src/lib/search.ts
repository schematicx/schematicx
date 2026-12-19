import type { Factory } from "../issueTypes";
import { floorStats } from "./building";
import type { FactoryWorkItem } from "./inbox";
import { matchesRef, numberLabel } from "./workItemLabel";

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
  /** The work item's floor ref, `C-37`. */
  shortKey: string;
  title: string;
  floorName: string;
}

export type SearchResult = FloorResult | WorkItemResult;

export const MAX_RESULTS = 8;

const NUMBER = /^#?\d+$/;

/**
 * The sidebar search's results for `text`, ignoring case: floors whose name contains it, then work items of every floor,
 * in floor order, whose title or ref contains it or, when the text is a number with or without `#`, whose number contains it.
 * At most {@link MAX_RESULTS}; an empty text finds nothing.
 */
export function searchResults(text: string, floors: Factory[], everyWorkItem: FactoryWorkItem[]): SearchResult[] {
  const query = text.trim().toLowerCase();
  if (query === "") return [];
  const number = NUMBER.test(query) ? query.replace("#", "") : null;
  const workItemsOf = (key: string) => everyWorkItem.filter((t) => t.factory === key).map((t) => t.workItem);
  const floorResults = floors.flatMap((floor, index): FloorResult[] =>
    floor.name.toLowerCase().includes(query)
      ? [{ kind: "floor", key: floor.key, shortKey: `Floor ${index + 1}`, name: floor.name, open: floorStats(workItemsOf(floor.key)).open }]
      : [],
  );
  const workItemResults = floors.flatMap((floor) =>
    workItemsOf(floor.key)
      .filter((t) => t.title.toLowerCase().includes(query) || matchesRef(t, query) || (number !== null && t.number !== undefined && String(t.number).includes(number)))
      .map((t): WorkItemResult => ({ kind: "workItem", floor: floor.key, id: t.id, shortKey: numberLabel(t), title: t.title, floorName: floor.name })),
  );
  return [...floorResults, ...workItemResults].slice(0, MAX_RESULTS);
}

const FIND = "find=";

/** The text of a `/find=<text>` route segment on any page, URL-decoded; empty when absent. */
export function findFromHash(hash: string): string {
  const value = hash.replace(/^#/, "").split(/[/?]/).find((part) => part.startsWith(FIND))?.slice(FIND.length) ?? "";
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

/**
 * The hash with its `find=` segment set to `text`, after every other segment and before a `?` query; an empty text
 * removes the segment. A hash left with no segment and no query is the empty string.
 */
export function hashWithFind(hash: string, text: string): string {
  const at = hash.indexOf("?");
  const path = at < 0 ? hash : hash.slice(0, at);
  const query = at < 0 ? "" : hash.slice(at);
  const segments = path.replace(/^#/, "").split("/").filter((part) => part !== "" && !part.startsWith(FIND));
  if (text !== "") segments.push(`${FIND}${encodeURIComponent(text)}`);
  return segments.length === 0 && query === "" ? "" : `#${segments.join("/")}${query}`;
}
