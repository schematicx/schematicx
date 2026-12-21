import type { BackPage } from "./backRoute";
import { overviewHash } from "./overviewRoute";

/**
 * The page a work item was opened from, read from its address; `factory` names the floor whose map it was, null for a
 * `back=floor` address, whose floor is the work item's own.
 */
export interface WorkItemOrigin {
  page: BackPage | null;
  factory: string | null;
}

/** The origin of a work item address's `back=` and `factory=` params; none when absent or unknown. */
export function originOf(params: Record<string, string>): WorkItemOrigin {
  const { back } = params;
  const factory = params['factory'] || null;
  if (back === "building") return { page: "building", factory: null };
  if (back === "floor") return { page: "floor", factory };
  // Go's client wrote `back=overview`, with the floor's `factory=` for a map; such links still open.
  if (back === "overview") return factory ? { page: "floor", factory } : { page: "building", factory: null };
  if (back === "issues" || back === "prs" || back === "activity") return { page: back, factory: null };
  // The old client's Inbox opened work items with `back=inbox`; such links now lead back to Work items.
  if (back === "inbox") return { page: "issues", factory: null };
  return { page: null, factory: null };
}

/** The segments a work item's address carries its origin in, `/back=activity`; empty without one. */
export function originSegments(origin: WorkItemOrigin): string {
  if (origin.page === null) return "";
  if (origin.page === "floor" && origin.factory !== null) return `/back=floor/factory=${encodeURIComponent(origin.factory)}`;
  return `/back=${origin.page}`;
}

/** Where a work item's crumbs and Esc go back to, beyond what its address says. */
export interface OriginContext {
  /** The work item's own floor, the floor of a `back=floor` origin without a `factory=`; null until it is known. */
  ownFloor: string | null;
  /** The building as it was last left, `#overview/zoom=150`. */
  building: string;
  /** The Activity page as it was last left. */
  activity: string;
}

/** The floor an origin's floor crumb names; null for another origin or while a `back=floor` work item is unknown. */
export function originFloor(origin: WorkItemOrigin, ownFloor: string | null): string | null {
  return origin.page === "floor" ? (origin.factory ?? ownFloor) : null;
}

/** The address of the page the origin names; Work items without one. */
export function originHash(origin: WorkItemOrigin, context: OriginContext): string {
  switch (origin.page) {
    case null:
      return "#work-items";
    case "issues":
      return "#issues";
    case "prs":
      return "#prs";
    case "activity":
      return context.activity;
    case "building":
      return context.building;
    case "floor": {
      const floor = originFloor(origin, context.ownFloor);
      return floor === null ? context.building : overviewHash(floor);
    }
  }
}
