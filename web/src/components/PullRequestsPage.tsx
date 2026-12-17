import type { PullRequestRow, PullRequestState } from '../lib/pullRequests';
import { agoText } from '../lib/time';

export interface PullRequestsPageProps {
  /** Newest first. */
  rows: PullRequestRow[];
  /** Epoch ms the rows' ages count to. */
  now: number;
}

const STATE_TEXT: Record<PullRequestState, string> = {
  'needs-you': 'Approved · waiting for you to merge',
  open: 'In review',
  merged: 'Merged',
};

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
          <span className="pr-state" data-testid={`pr-state-${workItem.id}`}>{STATE_TEXT[state]}</span>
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

/** The Pull requests page: one row per work item with a pull request, linking to it on GitHub and to the work item. */
export function PullRequestsPage({ rows, now }: PullRequestsPageProps) {
  return (
    <div className="pr-page" data-testid="page-prs">
      <div className="bar" data-testid="page-bar">
        <h1 className="bar-title">Pull requests</h1>
      </div>
      <div className="pr-scroll">
        <div className="pr-col">
          <div data-testid="pr-list">
            {rows.map((row) => <PullRequestRowView key={row.workItem.id} row={row} now={now} />)}
          </div>
          {rows.length === 0 && (
            <div className="empty pr-empty" data-testid="prs-empty">
              <span className="empty-title">No pull requests yet.</span>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
