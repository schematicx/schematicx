import type { WorkItemSummary } from '../data/types';
import { CheckIcon } from './Shell';

export interface WorkItemsPageProps {
  items: WorkItemSummary[];
  /** Show the empty state (no work items at all). */
  empty?: boolean;
  /** Search text; filters by title. */
  query?: string;
  onQueryChange?: (query: string) => void;
  /** GitHub can't be read: the tool and the command that fixes it. */
  githubError?: { tool: string; fix: string } | null;
  repositories: string[];
  factoryLabel: string;
  triggerLabel: string;
}

function StatusMark({ status }: { status: WorkItemSummary['status'] }) {
  if (status === 'running' || status === 'waiting') return <span className="mark-run" aria-hidden="true" />;
  if (status === 'failed') return <span className="mark-fail" aria-hidden="true" />;
  return <span className="mark-done" aria-hidden="true"><CheckIcon /></span>;
}

function statusText(it: WorkItemSummary) {
  if (it.status === 'running') return `Running · ${it.elapsed}`;
  if (it.status === 'waiting') return 'Your turn';
  return it.status === 'done' ? 'Done' : 'Failed';
}

// The design has no chip of its own for an item that waits for the person, so it looks like a running one.
const ROW_LOOK = { running: 'running', waiting: 'running', done: 'done', failed: 'failed' } as const;

function WorkItemRow({ item }: { item: WorkItemSummary }) {
  return (
    <a className={`wi-row wi-${ROW_LOOK[item.status]}`} data-testid={`work-item-row-${item.id}`} href={`#work-item/${item.id}`}>
      <span className="wi-mark"><StatusMark status={item.status} /></span>
      <span className="wi-text">
        <span className="wi-title">{!item.scheduledBy && <><span className="wi-num">#{item.issue}</span> </>}{item.title}</span>
        <span className="wi-sub">
          {item.repo}<span className="wi-dot"> · </span>{item.station}<span className="wi-dot"> · </span>{item.started}
        </span>
      </span>
      <span className="wi-status" data-testid={`work-item-status-${item.id}`}>{statusText(item)}</span>
      <span className="wi-chev" aria-hidden="true">›</span>
    </a>
  );
}

export function WorkItemsPage({ items, empty = false, query = '', onQueryChange, githubError, repositories, factoryLabel, triggerLabel }: WorkItemsPageProps) {
  const q = query.trim().toLowerCase();
  const shown = empty ? [] : items.filter((it) => !q || it.title.toLowerCase().includes(q));
  const count = q ? (shown.length === 1 ? '1 match' : `${shown.length} matches`) : `${items.length} work items`;

  return (
    <div className="wi-page" data-testid="page-work-items">
      <div className="bar" data-testid="page-bar">
        <h1 className="bar-title">Work items</h1>
      </div>
      <div className="wi-scroll">
        <div className="wi-col">
          {!empty && (
            <div className="wi-filter">
              <label className={`wi-search${q ? ' has-query' : ''}`}>
                <span className="wi-mag" aria-hidden="true">⌕</span>
                <input
                  data-testid="work-items-search"
                  type="search"
                  aria-label="Search work items"
                  placeholder="Search work items"
                  spellCheck={false}
                  autoComplete="off"
                  value={query}
                  onChange={(e) => onQueryChange?.(e.target.value)}
                  readOnly={!onQueryChange}
                />
                <span className="wi-kbd" aria-hidden="true">/</span>
              </label>
              <span className="wi-count" data-testid="work-items-count">{q && shown.length === 0 ? '' : count}</span>
            </div>
          )}

          {githubError && (
            <div className="wi-gh-error" role="alert" data-testid="work-items-github-error">
              <span className="mark-fail" aria-hidden="true" />
              <span>
                GitHub can’t be read, so new issues won’t be picked up: <code>{githubError.tool}</code> is not signed in.
                Run <code>{githubError.fix}</code> in a terminal.
              </span>
            </div>
          )}

          <div data-testid="work-items-list">
            {shown.map((it) => <WorkItemRow key={it.id} item={it} />)}
          </div>

          {empty && (
            <div className="empty wi-empty" data-testid="work-items-empty">
              <span className="empty-title">No work items yet</span>
              <span className="empty-text wi-empty-how" data-testid="work-items-empty-how">
                To start one, add the labels <code className="wi-label">{factoryLabel}</code> and{' '}
                <code className="wi-label">{triggerLabel}</code> to an open issue in{' '}
                {repositories.map((r, i) => (
                  <span key={r}>
                    {i > 0 && (i === repositories.length - 1 ? ' or ' : ', ')}
                    <span className="wi-repo">{r}</span>
                  </span>
                ))}
                . It shows up here within a minute.
              </span>
            </div>
          )}

          {!empty && q && shown.length === 0 && (
            <div className="empty wi-no-match" data-testid="work-items-no-match">
              <span className="empty-title">No work items match “{query}”</span>
              <span className="empty-text">Search looks at titles only.</span>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
