import {
  listedPullRequests,
  pullRequestFactoryCounts,
  pullRequestStatusCounts,
  type PullRequestRow,
} from '../lib/pullRequests';
import {
  PULL_REQUEST_SORTS,
  PULL_REQUEST_STATUSES,
  type PullRequestStatus,
  type PullRequestsRoute,
} from '../lib/pullRequestsRoute';
import { agoText } from '../lib/time';
import type { WorkItemWire } from '../types';
import { FilterRow, type FilterPicker } from './FilterRow';

/** A factory as the Factory picker lists it. */
export interface PullRequestFactory {
  key: string;
  name: string;
  /** A CSS colour, drawn as a dot before the name. */
  color: string;
}

/** `replace` writes the route over the current history entry instead of adding one. */
export type RouteWrite = 'push' | 'replace';

export interface PullRequestsPageProps {
  rows: PullRequestRow[];
  /** Every factory, in the server's order. */
  factories: PullRequestFactory[];
  /** The status, factory, sort, search and open menu the page shows. A factory key no factory has lists every factory. */
  route: PullRequestsRoute;
  onRoute: (route: PullRequestsRoute, write?: RouteWrite) => void;
  /** Epoch ms the rows' ages count to. */
  now: number;
}

const STATUS_DOTS: Record<PullRequestStatus, string | undefined> = {
  open: 'var(--pr-open)',
  need: 'var(--need-dot)',
  merged: 'var(--pr-merged)',
  all: undefined,
};

type MenuFlag = 'statusMenu' | 'factoryMenu' | 'sortMenu';

const HELD_TEXT: Record<NonNullable<WorkItemWire['waitingFor']>, string> = {
  pr_merged: 'Approved · waiting for you to merge',
  person_approval: 'Waiting for your approval',
  person_reply: 'Waiting for your reply',
};

function stateText({ state, workItem }: PullRequestRow): string {
  if (state === 'merged') return 'Merged';
  if (state === 'open' || workItem.waitingFor === undefined) return 'In review';
  return HELD_TEXT[workItem.waitingFor];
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

function PullRequestRowView({ row, now }: { row: PullRequestRow; now: number }) {
  const { pr, workItem, state, since } = row;
  return (
    <div className={`pr-row pr-${state}`} data-testid={`pr-row-${workItem.id}`}>
      <span className="pr-glyph" data-state={state}><PrGlyph /></span>
      <span className="pr-text">
        <span className="pr-title">
          <span className="pr-repo">{workItem.repo}</span>{' '}
          <a className="pr-link" data-testid={`pr-link-${workItem.id}`} href={pr.url} target="_blank" rel="noopener noreferrer">
            #{pr.number}
          </a>
        </span>
        <span className="pr-sub">
          <span className="pr-state" data-testid={`pr-state-${workItem.id}`}>{stateText(row)}</span>
          <span className="pr-dot"> · </span>
          <a className="pr-work-item" data-testid={`pr-work-item-${workItem.id}`} href={`#work-item/${workItem.id}`}>
            {workItem.title}
          </a>
        </span>
      </span>
      <span className="pr-age" data-testid={`pr-age-${workItem.id}`}>{agoText((now - since) / 1000)}</span>
    </div>
  );
}

/** The Pull requests page: one row per work item with a pull request, filtered, searched and sorted as its route says. */
export function PullRequestsPage({ rows: all, factories, route, onRoute, now }: PullRequestsPageProps) {
  const { status, sort, q: query } = route;
  const factory = factories.some((f) => f.key === route.factory) ? route.factory : null;
  const statusCounts = pullRequestStatusCounts(all, factory);
  const factoryCounts = pullRequestFactoryCounts(all, status, factories.map((f) => f.key));
  const rows = listedPullRequests(all, { status, factory, q: query, sort });

  const toggleMenu = (flag: MenuFlag) => (open: boolean) => {
    const next: PullRequestsRoute = open ? { ...route, statusMenu: false, factoryMenu: false, sortMenu: false } : { ...route };
    next[flag] = open;
    onRoute(next);
  };

  const statusPicker: FilterPicker = {
    id: 'prs-status',
    label: 'Status',
    value: PULL_REQUEST_STATUSES.find((s) => s.key === status)?.label ?? '',
    valueCount: statusCounts[status],
    open: route.statusMenu,
    onOpen: toggleMenu('statusMenu'),
    options: PULL_REQUEST_STATUSES.map(({ key, label }) => ({
      key,
      label,
      checked: status === key,
      count: statusCounts[key],
      dot: STATUS_DOTS[key],
      onChoose: () => onRoute({ ...route, status: key, statusMenu: false }),
    })),
  };

  const factoryPicker: FilterPicker = {
    id: 'prs-factory',
    label: 'Factory',
    value: factories.find((f) => f.key === factory)?.name ?? 'All',
    open: route.factoryMenu,
    onOpen: toggleMenu('factoryMenu'),
    options: [
      { key: 'all', label: 'All factories', checked: factory === null, count: factoryCounts.all, onChoose: () => onRoute({ ...route, factory: null, factoryMenu: false }) },
      ...factories.map((f) => ({
        key: f.key,
        label: f.name,
        checked: factory === f.key,
        count: factoryCounts.byFactory[f.key] ?? 0,
        dot: f.color,
        onChoose: () => onRoute({ ...route, factory: f.key, factoryMenu: false }),
      })),
    ],
  };

  return (
    <div className="pr-page" data-testid="page-prs">
      <div className="bar" data-testid="page-bar">
        <h1 className="bar-title">Pull requests</h1>
      </div>
      <div className="pr-scroll">
        <div className="pr-col">
          <FilterRow
            search={{ id: 'prs-search', query, onQuery: (q) => onRoute({ ...route, q }, 'replace'), placeholder: 'Search pull requests' }}
            pickers={[statusPicker, factoryPicker]}
            sort={{
              id: 'prs-sort',
              label: PULL_REQUEST_SORTS.find((s) => s.key === sort)?.label ?? '',
              open: route.sortMenu,
              onOpen: toggleMenu('sortMenu'),
              options: PULL_REQUEST_SORTS.map(({ key, label }) => ({ key, label, checked: sort === key, onChoose: () => onRoute({ ...route, sort: key, sortMenu: false }) })),
            }}
          />
          <div data-testid="pr-list">
            {rows.map((row) => <PullRequestRowView key={row.workItem.id} row={row} now={now} />)}
          </div>
          {all.length === 0 && (
            <div className="empty pr-empty" data-testid="prs-empty">
              <span className="empty-title">No pull requests yet.</span>
            </div>
          )}
          {all.length > 0 && rows.length === 0 && (
            <div className="empty pr-empty" data-testid="prs-empty">
              <span className="empty-title">{query.trim() === '' ? 'No pull requests match' : `No pull requests match “${query.trim()}”`}</span>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
