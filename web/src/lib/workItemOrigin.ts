import type { BackPage } from "./backRoute";
import { overviewHash } from "./overviewRoute";

/** The page a work item was opened from, read from its address; `factory` names the floor whose map it was. */
export interface WorkItemOrigin {
  page: BackPage | null;
  factory: string | null;
}

/** The origin of a work item address's `back=` and `factory=` params; none when absent or unknown. */
export function originOf(params: Record<string, string>): WorkItemOrigin {
  const { back, factory } = params;
  if (back === "overview") return factory ? { page: "floor", factory } : { page: "building", factory: null };
  if (back === "issues" || back === "prs" || back === "activity") return { page: back, factory: null };
  // The old client's Inbox opened work items with `back=inbox`; such links now lead back to Work items.
  if (back === "inbox") return { page: "issues", factory: null };
  return { page: null, factory: null };
}

/** The segments a work item's address carries its origin in, `/back=activity`; empty without one. */
export function originSegments(origin: WorkItemOrigin): string {
  switch (origin.page) {
    case null:
      return "";
    case "building":
      return "/back=overview";
    case "floor":
      return `/back=overview/factory=${encodeURIComponent(origin.factory ?? "")}`;
    default:
      return `/back=${origin.page}`;
  }
}

/** The address of the page the origin names; Work items without one. */
export function originHash(origin: WorkItemOrigin): string {
  switch (origin.page) {
    case null:
      return "#work-items";
    case "issues":
      return "#issues";
    case "prs":
      return "#prs";
    case "activity":
      return "#activity";
    case "building":
      return "#overview";
    case "floor":
      return overviewHash(origin.factory);
  }
}
