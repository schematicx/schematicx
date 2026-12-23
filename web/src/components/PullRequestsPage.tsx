import type { FocusEvent } from "react";
import { ago } from "../lib/age";
import type { FactoryWorkItem } from "../lib/inbox";
import {
  floorPullRequestRows,
  listedPullRequests,
  prFloorCounts,
  prStatusCounts,
  PR_SORTS,
  PR_STATUSES,
  type PrFloor,
  type PrState,
  type PrStatus,
  type PrsRoute,
} from "../lib/pullRequests";
import { cleanText } from "../lib/text";
import type { PullRequestLink, WorkItem } from "../issueTypes";
import type { RouteWrite } from "./ActivityPage";
import { FilterRow, type FilterPicker } from "./FilterRow";
import { TopBar } from "./TopBar";

interface Props {
  /** The work items of every floor, in floor order. */
  workItems: FactoryWorkItem[];
  /** Every floor, in floor order. */
  floors: PrFloor[];
  /** The status, floor, sort, search and open menu the page shows. A floor key no floor has counts as All. */
  route: PrsRoute;
  onRoute: (route: PrsRoute, write?: RouteWrite) => void;
  onSelect: (floor: string, workItemId: string) => void;
  now?: number;
}

const STATE_TEXT: Record<PrState, string> = {
  "needs-you": "Approved · waiting for you to merge",
  "in-review": "In review",
  merged: "Merged",
};

// Go also holds a work item on its PR for the person's approval or reply, not only for the merge.
const NEEDS_YOU_TEXT: Record<Exclude<NonNullable<WorkItem["waitingFor"]>, "pr_settled">, string> = {
  pr_merged: STATE_TEXT["needs-you"],
  person_approval: "Waiting for you to approve",
  person_reply: "Waiting for your reply",
  github_approvals: "Waiting for approvals",
};

const stateText = (state: PrState, workItem: WorkItem) => {
  if (state === "in-review" && workItem.waitingFor === "pr_settled") return "Waiting for its checks";
  return state === "needs-you" && workItem.waitingFor && workItem.waitingFor !== "pr_settled" ? NEEDS_YOU_TEXT[workItem.waitingFor] : STATE_TEXT[state];
};

const STATUS_DOTS: Record<PrStatus, string | undefined> = {
  open: "var(--pr-open)",
  need: "var(--need-dot)",
  merged: "var(--pr-merged)",
  all: undefined,
};

function diffOf(pr: PullRequestLink): string | null {
  const { additions, deletions } = pr;
  if (typeof additions !== "number" && typeof deletions !== "number") return null;
  return `+${additions ?? 0} −${deletions ?? 0}`;
}

function PrGlyph() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <circle cx="4.5" cy="3.5" r="1.6" />
      <circle cx="4.5" cy="12.5" r="1.6" />
      <circle cx="11.5" cy="12.5" r="1.6" />
      <path d="M4.5 5.1v5.8M11.5 10.9V7a2 2 0 0 0-2-2H7" />
    </svg>
  );
}

function emptyText(query: string): string {
  const q = query.trim();
  return q === "" ? "No pull requests match" : `No pull requests match “${q}”`;
}

// Chromium leaves a focused row that is wider than a sideways-scrolled page where it is, which can hide its start.
// oxlint-disable-next-line typescript/no-unnecessary-condition -- jsdom has no scrollIntoView
const showRowStart = (event: FocusEvent<HTMLButtonElement>) => event.currentTarget.scrollIntoView?.({ block: "nearest", inline: "start" });

type MenuFlag = "statusMenu" | "floorMenu" | "sortMenu";

export function PullRequestsPage({ workItems, floors, route, onRoute, onSelect, now = Date.now() }: Props) {
  const { status, sort, q: query } = route;
  const floor = floors.some((f) => f.key === route.floor) ? route.floor : null;
  const floorName = floors.find((f) => f.key === floor)?.name ?? null;
  const all = floorPullRequestRows(workItems);
  const statusTotals = prStatusCounts(all, floor);
  const floorTotals = prFloorCounts(all, status, floors);
  const rows = listedPullRequests(all, { status, floor, q: query, sort });

  const toggleMenu = (flag: MenuFlag) => (open: boolean) => {
    const next: PrsRoute = open ? { ...route, statusMenu: false, floorMenu: false, sortMenu: false } : { ...route };
    next[flag] = open;
    onRoute(next);
  };

  const statusPicker: FilterPicker = {
    id: "prs-status",
    label: "Status",
    value: PR_STATUSES.find((s) => s.key === status)?.label ?? "",
    valueCount: statusTotals[status],
    open: route.statusMenu,
    onOpen: toggleMenu("statusMenu"),
    options: PR_STATUSES.map(({ key, label }) => ({
      key,
      label,
      checked: status === key,
      count: statusTotals[key],
      dot: STATUS_DOTS[key],
      onChoose: () => onRoute({ ...route, status: key, statusMenu: false }),
    })),
  };

  const floorPicker: FilterPicker = {
    id: "prs-floor",
    label: "Floor",
    value: floorName ?? "All",
    open: route.floorMenu,
    onOpen: toggleMenu("floorMenu"),
    options: [
      { key: "all", label: "All floors", checked: floor === null, count: floorTotals.all, onChoose: () => onRoute({ ...route, floor: null, floorMenu: false }) },
      ...floors.map((f) => ({
        key: f.key,
        label: f.name,
        checked: floor === f.key,
        count: floorTotals.byFloor[f.key] ?? 0,
        dot: f.color,
        onChoose: () => onRoute({ ...route, floor: f.key, floorMenu: false }),
      })),
    ],
  };

  return (
    <div className="page" data-testid="page-prs">
      <TopBar title="Pull requests" />
      <div className="list-page pr-page">
        <FilterRow
          searchId="prs-search"
          query={query}
          onQuery={(q) => onRoute({ ...route, q }, "replace")}
          placeholder="Search pull requests"
          pickers={[statusPicker, floorPicker]}
          sort={{
            id: "prs-sort",
            label: PR_SORTS.find((s) => s.key === sort)?.label ?? "",
            open: route.sortMenu,
            onOpen: toggleMenu("sortMenu"),
            options: PR_SORTS.map(({ key, label }) => ({ key, label, checked: sort === key, onChoose: () => onRoute({ ...route, sort: key, sortMenu: false }) })),
          }}
        />
        <div data-testid="pr-list">
          {all.length === 0 && <div className="empty" data-testid="prs-empty">No pull requests yet.</div>}
          {all.length > 0 && rows.length === 0 && (
            <div className="is-empty" data-testid="prs-empty">
              <span className="is-empty-title">{emptyText(query)}</span>
            </div>
          )}
          {rows.map(({ pr, workItem, state, age, floor: rowFloor }) => {
            const diff = diffOf(pr);
            return (
              <button key={`${rowFloor}-${workItem.id}-${pr.number}`} type="button" className="list-row" data-testid={`pr-row-${pr.number}`} onClick={() => onSelect(rowFloor, workItem.id)} onFocus={showRowStart}>
                <span className={`list-glyph pr-${state}`} data-state={state} aria-hidden="true"><PrGlyph /></span>
                <span className="list-text">
                  <span className="list-title">
                    <span className="id">{`#${pr.number}`}</span> {cleanText(pr.title)}
                  </span>
                  <span className="list-sub">{`Work item ${workItem.ref} · ${stateText(state, workItem)}`}</span>
                </span>
                {diff && <span className="list-diff">{diff}</span>}
                <span className="list-age fixed">{ago(age, now)}</span>
                <span className="list-chev" aria-hidden="true">›</span>
              </button>
            );
          })}
        </div>
      </div>
    </div>
  );
}
