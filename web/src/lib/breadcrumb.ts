import type { BackPage } from "./backRoute";
import { labelled } from "./workItemLabel";

/** One level of a path; `open` goes to its page and is null on the last crumb. */
export interface Crumb {
  label: string;
  open: (() => void) | null;
  /** The crumb's data-testid; `crumb-<index>` when absent. */
  testId?: string;
}

/** What the crumbs above a work item do when clicked. */
export interface CrumbActions {
  /** The building, under the floor a work item was opened from. */
  building: () => void;
  /** The page the work item was opened from, or Work items when it has no origin. */
  back: () => void;
  /** The work item's Overview, from one of its agents' pages. */
  workItem: () => void;
}

export interface BreadcrumbInput {
  /** The page the work item was opened from; null starts the path at Work items. */
  origin: BackPage | null;
  /** The work item's own floor; its name is null when the floor list has not named it. */
  floor: { key: string; name: string | null } | null;
  /** `number` is absent for a work item without an issue, whose crumb is its title alone. */
  workItem: { ref: string; title: string };
  /** The agent whose page is shown, by its finished name (`Review` or `Review (2)`); null for the work item's Overview. */
  agent: { label: string } | null;
  actions: CrumbActions;
}

const PAGE_NAMES: Record<Exclude<BackPage, "building" | "floor">, string> = {
  issues: "Work items",
  prs: "Pull requests",
  activity: "Activity",
};

/** The crumbs of the page a work item was opened from, before the work item's own. */
export function originCrumbs(origin: BackPage | null, floor: BreadcrumbInput["floor"], actions: Pick<CrumbActions, "building" | "back">): Crumb[] {
  if (origin === null) return [{ label: PAGE_NAMES.issues, open: actions.back }];
  if (origin === "building") return [{ label: "Factory Overview", open: actions.back }];
  if (origin === "floor") {
    const overview = { label: "Factory Overview", open: actions.building };
    if (floor === null) return [overview];
    return [overview, { label: `${floor.name ?? floor.key} floor`, open: actions.back }];
  }
  return [{ label: PAGE_NAMES[origin], open: actions.back }];
}

/** The path from the page a work item was opened from down to the work item, or to the agent whose page is shown. */
export function breadcrumb({ origin, floor, workItem, agent, actions }: BreadcrumbInput): Crumb[] {
  const item = { label: labelled(workItem), open: agent === null ? null : actions.workItem };
  const crumbs = [...originCrumbs(origin, floor, actions), item];
  if (agent !== null) crumbs.push({ label: agent.label, open: null });
  return crumbs;
}

/** The crumb bar's link to another agent of the same station, by its finished name: `Review (2)` on Review (1)'s page. */
export function otherAgentCrumb(label: string, open: () => void): Crumb {
  return { label, open, testId: "agent-other" };
}
