import { useEffect, useRef, useState } from "react";
import type { WorkItemSummary } from "../data/types";
import {
  defaultSort,
  factoryCounts,
  ISSUE_PAGE_SIZE,
  ISSUE_SORTS,
  ISSUE_STATUSES,
  type IssueStatus,
  type IssuesRoute,
  issueEmpty,
  issueReason,
  issueRows,
  knownFactory,
  knownStation,
  nextVisibleCount,
  pillOf,
  stationCounts,
  stationMenu,
  statusCounts,
  visibleRows,
} from "../lib/issues";
import type { FactoryWire } from "../types";
import { FilterRow, type FilterPicker, type FilterSort } from "./FilterRow";

interface Props {
  /** Newest first, as GET /api/work-items lists them. */
  items: WorkItemSummary[];
  /** In GET /api/factories order. */
  factories: FactoryWire[];
  route: IssuesRoute;
  /** `replace` asks for the current history entry to be replaced, so typing a search adds no entry per keystroke. */
  onRoute: (route: IssuesRoute, how?: { replace: boolean }) => void;
}

// The old page's All dot is this fixed grey in both themes.
const STATUS_DOTS: Record<IssueStatus, string> = {
  all: "oklch(0.75 0.002 250)",
  need: "var(--need-dot)",
  fail: "var(--fail-dot)",
  run: "var(--run-dot)",
  done: "var(--done-ring)",
};

function IssueRow({ item }: { item: WorkItemSummary }) {
  const pill = pillOf(item.status);
  return (
    <button
      type="button"
      className={`is-row is-${pill}`}
      data-testid={`issue-row-${item.id}`}
      onClick={() => {
        window.location.hash = `#work-item/${encodeURIComponent(item.id)}`;
      }}
    >
      <span className="is-dot" aria-hidden="true" style={{ backgroundColor: STATUS_DOTS[pill] }} />
      <span className="is-text">
        <span className="is-title">
          {!item.scheduledBy && <span className="is-num">#{item.issue} </span>}
          {item.title}
        </span>
        <span className="is-sub">
          {item.repo} · {item.station} · {issueReason(item)}
        </span>
      </span>
      <span className="is-chev" aria-hidden="true">›</span>
    </button>
  );
}

function IssueList({ rows, status }: { rows: WorkItemSummary[]; status: IssueStatus }) {
  const [visible, setVisible] = useState(ISSUE_PAGE_SIZE);
  const sentinel = useRef<HTMLDivElement>(null);
  const paged = status === "done" || status === "all";
  const shown = paged ? visibleRows(rows, visible) : rows;
  const hasMore = shown.length < rows.length;

  useEffect(() => {
    const node = sentinel.current;
    if (!hasMore || !node || typeof IntersectionObserver === "undefined") return;
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting)) setVisible((count) => nextVisibleCount(count, rows.length));
    });
    observer.observe(node);
    return () => observer.disconnect();
  }, [hasMore, visible, rows.length]);

  return (
    <>
      {shown.map((item) => (
        <IssueRow key={item.id} item={item} />
      ))}
      {hasMore && <div ref={sentinel} data-testid="issues-more" aria-hidden="true" style={{ height: 1 }} />}
    </>
  );
}

const MENUS_CLOSED = { sortMenu: false, statusMenu: false, factoryMenu: false, stationMenu: false };

/** Every work item as an issue, searched, narrowed by Status, Factory and Station pickers and sorted, all kept in the route. */
export function IssuesPage({ items, factories, route, onRoute }: Props) {
  const { status, q } = route;
  const sort = route.sort ?? defaultSort(status);
  const keys = factories.map((f) => f.key);
  const factory = knownFactory(route.factory, keys);
  // A station the page has listed stays chosen when a refresh moves its last work item on; a name never listed reads as All.
  const listed = useRef(new Set<string>());
  for (const item of items) listed.current.add(item.station);
  const stations = stationMenu(items, route.station !== null && listed.current.has(route.station) ? route.station : null);
  const station = knownStation(route.station, stations);
  const counts = statusCounts(items, factory, station);
  const perFactory = factoryCounts(items, status, keys, station);
  const perStation = stationCounts(items, status, factory, stations);
  const rows = issueRows(items, status, { sort, q, factory, station });
  const empty = issueEmpty(status, q, factories.find((f) => f.key === factory)?.name ?? null, station);
  const openMenu = (menu: keyof typeof MENUS_CLOSED, open: boolean) => onRoute({ ...route, ...(open ? MENUS_CLOSED : {}), [menu]: open });

  const statusPicker: FilterPicker = {
    id: "issues-status",
    label: "Status",
    value: ISSUE_STATUSES.find((s) => s.key === status)?.label ?? "",
    // Done grows without bound, so its count stays in the menu only.
    valueCount: status === "done" ? undefined : counts[status],
    open: route.statusMenu,
    onOpen: (open) => openMenu("statusMenu", open),
    options: ISSUE_STATUSES.map(({ key, label }) => ({
      key,
      label,
      checked: status === key,
      count: counts[key],
      dot: STATUS_DOTS[key],
      onChoose: () => onRoute({ ...route, status: key, statusMenu: false }),
    })),
  };

  const factoryPicker: FilterPicker = {
    id: "issues-factory",
    label: "Factory",
    value: factories.find((f) => f.key === factory)?.name ?? "All",
    open: route.factoryMenu,
    onOpen: (open) => openMenu("factoryMenu", open),
    options: [
      {
        key: "all",
        label: "All factories",
        checked: factory === null,
        count: statusCounts(items, null, station)[status],
        onChoose: () => onRoute({ ...route, factory: null, factoryMenu: false }),
      },
      ...factories.map((f) => ({
        key: f.key,
        label: f.name,
        checked: factory === f.key,
        count: perFactory[f.key] ?? 0,
        dot: f.color,
        onChoose: () => onRoute({ ...route, factory: f.key, factoryMenu: false }),
      })),
    ],
  };

  const stationPicker: FilterPicker = {
    id: "issues-station",
    label: "Station",
    value: station ?? "All",
    open: route.stationMenu,
    onOpen: (open) => openMenu("stationMenu", open),
    options: [
      {
        key: "all",
        label: "All stations",
        checked: station === null,
        count: statusCounts(items, factory)[status],
        onChoose: () => onRoute({ ...route, station: null, stationMenu: false }),
      },
      ...stations.map((name) => ({
        key: name,
        label: name,
        checked: station === name,
        count: perStation[name] ?? 0,
        onChoose: () => onRoute({ ...route, station: name, stationMenu: false }),
      })),
    ],
  };

  const sortMenu: FilterSort = {
    id: "issues-sort",
    label: ISSUE_SORTS.find((s) => s.key === sort)?.label ?? "",
    open: route.sortMenu,
    onOpen: (open) => openMenu("sortMenu", open),
    options: ISSUE_SORTS.map(({ key, label }) => ({
      key,
      label,
      checked: sort === key,
      onChoose: () => onRoute({ ...route, sort: key, sortMenu: false }),
    })),
  };

  return (
    <div className="is-root" data-testid="page-issues">
      <div className="bar" data-testid="page-bar">
        <h1 className="bar-title">Issues</h1>
      </div>
      <div className="is-scroll">
        <div className="is-page">
          <FilterRow
            pickers={[statusPicker, factoryPicker, stationPicker]}
            search={{
              id: "issues-search",
              query: q,
              placeholder: "Search issues",
              onQuery: (query) => onRoute({ ...route, q: query }, { replace: true }),
            }}
            sort={sortMenu}
          />
          <div className="is-list" data-testid="issues-list">
            {rows.length === 0 ? (
              <div className="is-empty" data-testid="issues-empty">
                <span className="is-empty-title">{empty.title}</span>
                <span className="is-empty-sub">{empty.sub}</span>
              </div>
            ) : (
              <IssueList key={status} rows={rows} status={status} />
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
