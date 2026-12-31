import { useEffect, useRef, useState } from "react";
import { workItemDot } from "../lib/building";
import {
  closedLine,
  floorCounts,
  floorIssueRows,
  issueEmpty,
  ISSUE_PAGE_SIZE,
  ISSUE_PILLS,
  knownFloor,
  openLine,
  knownStation,
  stationCounts,
  stationMenu,
  statusCounts,
  mergedPullRequest,
  nextVisibleCount,
  openPullRequest,
  ISSUE_SORTS,
  visibleRows,
  defaultSort,
  pillOf,
  type IssueFloor,
  type IssueStatus,
  type IssuesRoute,
} from "../lib/issues";
import { cleanText } from "../lib/text";
import type { FactoryWorkItem, StationInfo, WorkItem } from "../issueTypes";
import type { RouteWrite } from "./ActivityPage";
import { FilterRow, type FilterPicker } from "./FilterRow";
import { TopBar } from "./TopBar";
import { RowLinks } from "./RowLinks";
import { WorkItemNumber } from "./WorkItemNumber";

interface Props {
  /** The work items of every floor, each tagged with its floor, in floor order. */
  workItems: FactoryWorkItem[];
  /** Every floor with its stations, in floor order. */
  floors: IssueFloor[];
  /**
   * The status, search, floor, station, sort and open menu the page shows. A floor key no floor has, or a station no floor
   * has as an agent station, counts as All.
   */
  route: IssuesRoute;
  onRoute: (route: IssuesRoute, write?: RouteWrite) => void;
  /** WorkItem ids repeat across floors, so a work item is named by its floor and id. */
  onOpen: (floor: string, workItemId: string) => void;
  /** How to start a work item, shown in place of the list and its filters when there are no work items at all. */
  start?: IssuesStart;
  /** GitHub can't be read: the tool and the command that fixes it, shown above the list. */
  githubError?: { tool: string; fix: string } | null | undefined;
  /** Jira can't be read: the variable or tool at fault and what fixes it, shown above the list beside GitHub's. */
  jiraError?: { tool: string; fix: string } | null | undefined;
  /** Repositories (`owner/repo`) GitHub can't read, named above the list. */
  unreadableRepos?: string[] | undefined;
}

/** The labels an issue needs, and the repositories it may be in, to start a work item. */
interface IssuesStart {
  repositories: string[];
  factoryLabel: string;
  triggerLabel: string;
}

function NoWorkItems({ repositories, factoryLabel, triggerLabel }: IssuesStart) {
  return (
    <div className="empty is-start" data-testid="work-items-empty">
      <span className="empty-title">No work items yet</span>
      <span className="empty-text is-start-how" data-testid="work-items-empty-how">
        To start one, add the labels <code className="is-label">{factoryLabel}</code> and <code className="is-label">{triggerLabel}</code> to an
        open issue in{" "}
        {repositories.map((r, i) => (
          <span key={r}>
            {i > 0 && (i === repositories.length - 1 ? " or " : ", ")}
            <span className="is-repo">{r}</span>
          </span>
        ))}
        . It shows up here within a minute.
      </span>
    </div>
  );
}

function GithubError({ tool, fix }: { tool: string; fix: string }) {
  return (
    <div className="is-gh-error" role="alert" data-testid="work-items-github-error">
      <span className="mark-fail" aria-hidden="true" />
      <span>
        GitHub can’t be read, so new issues won’t be picked up: <code>{tool}</code> is not signed in. Run <code>{fix}</code> in a terminal.
      </span>
    </div>
  );
}

function JiraError({ tool, fix }: { tool: string; fix: string }) {
  return (
    <div className="is-gh-error" role="alert" data-testid="work-items-jira-error">
      <span className="mark-fail" aria-hidden="true" />
      <span>
        Some or all Jira projects can’t be read, so new Jira tickets may not be picked up (<code>{tool}</code>). To fix it, {fix}.
      </span>
    </div>
  );
}

function UnreadableRepos({ repos }: { repos: string[] }) {
  return (
    <div className="is-gh-error" role="alert" data-testid="work-items-unreadable-repos">
      <span className="mark-fail" aria-hidden="true" />
      <span>
        Can’t read{" "}
        {repos.map((r, i) => (
          <span key={r}>
            {i > 0 && (i === repos.length - 1 ? " and " : ", ")}
            <code>{r}</code>
          </span>
        ))}
        , so {repos.length === 1 ? "its" : "their"} new issues won’t be picked up. Check the name, and that your GitHub key has access to{" "}
        {repos.length === 1 ? "it" : "them"}.
      </span>
    </div>
  );
}

// The design's All dot is this fixed grey in both themes; --t2 matches it only in dark.
const STATUS_DOTS: Record<IssueStatus, string> = {
  all: "oklch(0.75 0.002 250)",
  need: "var(--need-dot)",
  fail: "var(--fail-dot)",
  run: "var(--run-dot)",
  done: "var(--done-ring)",
};

function PrGlyph() {
  return (
    <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <circle cx="4.5" cy="3.5" r="1.6" />
      <circle cx="4.5" cy="12.5" r="1.6" />
      <circle cx="11.5" cy="12.5" r="1.6" />
      <path d="M4.5 5.1v5.8M11.5 10.9V7a2 2 0 0 0-2-2H7" />
    </svg>
  );
}

function CheckGlyph() {
  return (
    <svg width="7" height="7" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="2.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M2.5 6.3l2.3 2.3 4.7-5" />
    </svg>
  );
}

interface RowProps {
  floor: string;
  workItem: WorkItem;
  stations: StationInfo[];
  onOpen: (floor: string, workItemId: string) => void;
}

function IssueRow({ floor, workItem, stations, onOpen }: RowProps) {
  const pill = pillOf(workItem);
  const done = pill === "done";
  const closed = workItem.status === "closed";
  const pr = closed ? null : done ? mergedPullRequest(workItem) : pill === "run" ? openPullRequest(workItem) : null;
  const sub = closed
    ? closedLine(workItem)
    : done
      ? (pr !== null ? `Merged PR #${pr}` : "Merged")
      : openLine(workItem, stations);
  return (
    <RowLinks links={workItem.links}>
      <button type="button" className={done ? "is-row done" : "is-row"} data-testid={`issue-row-${floor}-${workItem.id}`} onClick={() => onOpen(floor, workItem.id)}>
        {done ? (
          <span className="is-check" aria-hidden="true">
            <CheckGlyph />
          </span>
        ) : (
          <span className={`dot dot-${workItem.status === "held" ? workItemDot(workItem) : (pill ?? "idle")}`} aria-hidden="true" />
        )}
        <span className="is-text">
          <span className="is-title">
            <WorkItemNumber workItemRef={workItem.ref} className="id" />
            {cleanText(workItem.title)}
          </span>
          <span className="is-sub">{sub}</span>
        </span>
        {pr !== null && (
          <span className={done ? "is-pr merged" : "is-pr"}>
            <PrGlyph />
            {`#${pr}`}
          </span>
        )}
        <span className="list-chev" aria-hidden="true">›</span>
      </button>
    </RowLinks>
  );
}

interface ListProps {
  rows: FactoryWorkItem[];
  pill: IssueStatus;
  query: string;
  floorName: string | null;
  stationTitle: string | null;
  onOpen: (floor: string, workItemId: string) => void;
}

function IssueList({ rows, pill, query, floorName, stationTitle, onOpen }: ListProps) {
  const [visible, setVisible] = useState(ISSUE_PAGE_SIZE);
  const sentinel = useRef<HTMLDivElement>(null);
  const paged = pill === "done" || pill === "all";
  const shown = paged ? visibleRows(rows, visible) : rows;
  const hasMore = paged && shown.length < rows.length;

  useEffect(() => {
    const node = sentinel.current;
    if (!hasMore || !node || typeof IntersectionObserver === "undefined") return;
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting)) setVisible((count) => nextVisibleCount(count, rows.length));
    });
    observer.observe(node);
    return () => observer.disconnect();
  }, [hasMore, visible, rows.length]);

  if (rows.length === 0) {
    const empty = issueEmpty(pill, query, floorName, stationTitle);
    return (
      <div className="is-empty" data-testid="issues-empty">
        <span className="is-empty-title">{empty.title}</span>
        <span className="is-empty-sub">{empty.sub}</span>
      </div>
    );
  }
  return (
    <>
      {shown.map(({ factory, workItem, stations }) => (
        <IssueRow key={`${factory}/${workItem.id}`} floor={factory} workItem={workItem} stations={stations ?? []} onOpen={onOpen} />
      ))}
      {hasMore && <div ref={sentinel} data-testid="issues-more" aria-hidden="true" style={{ height: 1 }} />}
    </>
  );
}

type MenuFlag = "statusMenu" | "floorMenu" | "stationMenu" | "sortMenu";

export function IssuesPage({ workItems, floors, route, onRoute, onOpen, start, githubError, jiraError, unreadableRepos }: Props) {
  return (
    <div className="page" data-testid="page-issues">
      <TopBar title="Work items" />
      <div className="list-page is-page">
        {start && workItems.length === 0 ? (
          <>
            {githubError && <GithubError {...githubError} />}
            {jiraError && <JiraError {...jiraError} />}
            {!githubError && unreadableRepos && unreadableRepos.length > 0 && <UnreadableRepos repos={unreadableRepos} />}
            <NoWorkItems {...start} />
          </>
        ) : (
          <IssuesList
            workItems={workItems}
            floors={floors}
            route={route}
            onRoute={onRoute}
            onOpen={onOpen}
            githubError={githubError}
            jiraError={jiraError}
            unreadableRepos={unreadableRepos}
          />
        )}
      </div>
    </div>
  );
}

function IssuesList({ workItems, floors, route, onRoute, onOpen, githubError, jiraError, unreadableRepos }: Omit<Props, "start">) {
  const { pill, q: query } = route;
  const sort = route.sort ?? defaultSort(pill);
  const floor = knownFloor(route.floor, floors);
  const floorName = floors.find((f) => f.key === floor)?.name ?? null;
  const stations = stationMenu(floors);
  const station = knownStation(route.station, stations);
  const stationTitle = stations.find((s) => s.name === station)?.title ?? null;
  const statusTotals = statusCounts(workItems, floor, station);
  const floorTotals = floorCounts(workItems, pill, station, floors);
  const stationTotals = stationCounts(workItems, pill, floor, stations);
  const rows = floorIssueRows(workItems, pill, { sort, floor, station, q: query });
  const pillLabel = ISSUE_PILLS.find((p) => p.key === pill)?.label ?? "";

  const toggleMenu = (flag: MenuFlag) => (open: boolean) => {
    const next: IssuesRoute = open ? { ...route, statusMenu: false, floorMenu: false, stationMenu: false, sortMenu: false } : { ...route };
    next[flag] = open;
    onRoute(next);
  };

  const statusPicker: FilterPicker = {
    id: "issues-status",
    label: "Status",
    value: pillLabel,
    // Done grows without bound, so its count stays in the menu only.
    valueCount: pill === "done" ? undefined : statusTotals[pill],
    open: route.statusMenu,
    onOpen: toggleMenu("statusMenu"),
    options: ISSUE_PILLS.map(({ key, label }) => ({
      key,
      label,
      checked: pill === key,
      count: statusTotals[key],
      dot: STATUS_DOTS[key],
      onChoose: () => onRoute({ ...route, pill: key, statusMenu: false }),
    })),
  };

  const floorPicker: FilterPicker = {
    id: "issues-floor",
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

  const stationPicker: FilterPicker = {
    id: "issues-station",
    label: "Station",
    value: stationTitle ?? "All",
    open: route.stationMenu,
    onOpen: toggleMenu("stationMenu"),
    options: [
      { key: "all", label: "All stations", checked: station === null, count: stationTotals.all, onChoose: () => onRoute({ ...route, station: null, stationMenu: false }) },
      ...stations.map((s) => ({
        key: s.name,
        label: s.title,
        checked: station === s.name,
        count: stationTotals.byStation[s.name] ?? 0,
        onChoose: () => onRoute({ ...route, station: s.name, stationMenu: false }),
      })),
    ],
  };

  return (
    <>
        <FilterRow
          className="is-head"
          searchId="issues-search"
          query={query}
          onQuery={(q) => onRoute({ ...route, q }, "replace")}
          placeholder="Search work items"
          pickers={[statusPicker, floorPicker, stationPicker]}
          sort={{
            id: "issues-sort",
            label: ISSUE_SORTS.find((s) => s.key === sort)?.label ?? "",
            open: route.sortMenu,
            onOpen: toggleMenu("sortMenu"),
            options: ISSUE_SORTS.map(({ key, label }) => ({ key, label, checked: sort === key, onChoose: () => onRoute({ ...route, sort: key, sortMenu: false }) })),
          }}
        />
        {githubError && <GithubError {...githubError} />}
        {jiraError && <JiraError {...jiraError} />}
        {!githubError && unreadableRepos && unreadableRepos.length > 0 && <UnreadableRepos repos={unreadableRepos} />}
        <div data-testid="issues-list" id="issues-list">
          <IssueList key={pill} rows={rows} pill={pill} query={query} floorName={floorName} stationTitle={stationTitle} onOpen={onOpen} />
        </div>
    </>
  );
}
