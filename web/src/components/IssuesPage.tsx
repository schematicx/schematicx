import type { WorkItemSummary } from "../data/types";
import { defaultSort, ISSUE_SORTS, ISSUE_STATUSES, type IssueStatus, type IssuesRoute, issueEmpty, issueReason, issueRows, pillOf, statusCounts } from "../lib/issues";
import { FilterRow, type FilterPicker, type FilterSort } from "./FilterRow";

interface Props {
  /** Newest first, as GET /api/work-items lists them. */
  items: WorkItemSummary[];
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

/** Every work item as an issue, searched, narrowed by a Status picker and sorted, all kept in the route. */
export function IssuesPage({ items, route, onRoute }: Props) {
  const { status, q } = route;
  const sort = route.sort ?? defaultSort(status);
  const counts = statusCounts(items);
  const rows = issueRows(items, status, { sort, q });
  const empty = issueEmpty(status, q);

  const statusPicker: FilterPicker = {
    id: "issues-status",
    label: "Status",
    value: ISSUE_STATUSES.find((s) => s.key === status)?.label ?? "",
    // Done grows without bound, so its count stays in the menu only.
    valueCount: status === "done" ? undefined : counts[status],
    open: route.statusMenu,
    onOpen: (open) => onRoute({ ...route, statusMenu: open }),
    options: ISSUE_STATUSES.map(({ key, label }) => ({
      key,
      label,
      checked: status === key,
      count: counts[key],
      dot: STATUS_DOTS[key],
      onChoose: () => onRoute({ ...route, status: key, statusMenu: false }),
    })),
  };

  const sortMenu: FilterSort = {
    id: "issues-sort",
    label: ISSUE_SORTS.find((s) => s.key === sort)?.label ?? "",
    open: route.sortMenu,
    onOpen: (open) => onRoute({ ...route, sortMenu: open }),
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
            pickers={[statusPicker]}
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
              rows.map((item) => <IssueRow key={item.id} item={item} />)
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
