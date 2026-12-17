import type { WorkItemWire } from "../types";

const NUMBER = /^#?\d+$/;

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
