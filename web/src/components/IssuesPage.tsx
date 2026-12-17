import type { WorkItemSummary } from "../data/types";
import { ISSUE_EMPTY, ISSUE_STATUSES, type IssueStatus, type IssuesRoute, issueReason, issueRows, pillOf, statusCounts } from "../lib/issues";
import { FilterRow, type FilterPicker } from "./FilterRow";

interface Props {
  /** Newest first, as GET /api/work-items lists them. */
  items: WorkItemSummary[];
  route: IssuesRoute;
  onRoute: (route: IssuesRoute) => void;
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

/** Every work item as an issue, narrowed by a Status picker whose choice lives in the route. */
export function IssuesPage({ items, route, onRoute }: Props) {
  const { status } = route;
  const counts = statusCounts(items);
  const rows = issueRows(items, status);
  const empty = ISSUE_EMPTY[status];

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

  return (
    <div className="is-root" data-testid="page-issues">
      <div className="bar" data-testid="page-bar">
        <h1 className="bar-title">Issues</h1>
      </div>
      <div className="is-scroll">
        <div className="is-page">
          <FilterRow pickers={[statusPicker]} />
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
