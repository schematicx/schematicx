import type { WorkItemDetail } from '../data/types';
import { CheckIcon } from './Shell';

export function chatHref(item: WorkItemDetail) {
  return `#work-item/${item.id}/agent=${item.station.toLowerCase()}`;
}

export function issueUrl(item: { repo: string; issue: number }) {
  return `https://github.com/${item.repo}/issues/${item.issue}`;
}

function Chevron() {
  return (
    <svg className="wk-chev" width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M3 4.5L6 7.5L9 4.5" />
    </svg>
  );
}

export interface WorkItemPageProps {
  /** The work item, or null for an unknown address. */
  item: WorkItemDetail | null;
  onRetry?: () => void;
  /** The factory whose map the work item was opened from: the breadcrumb starts with it instead of Work items. */
  back?: { key: string; name: string };
}

/** A work item's page: header, status banner, Timeline (its one agent) and Issue. */
export function WorkItemPage({ item, onRetry, back }: WorkItemPageProps) {
  if (!item) return <WorkItemNotFound />;
  const href = chatHref(item);
  return (
    <div className="wk-page" data-testid="page-work-item">
      <div className="bar" data-testid="breadcrumb">
        {back
          ? <a className="bar-crumb" href={`#overview/factory=${back.key}`} data-testid="crumb-factory">{back.name}</a>
          : <a className="bar-crumb" href="#work-items" data-testid="crumb-work-items">Work items</a>}
        <span className="bar-sep" aria-hidden="true">›</span>
        <span className="bar-cur" data-testid="crumb-current">#{item.issue} {item.title}</span>
      </div>
      <div className="wk-scroll">
        <div className="wk-col">
          <header className="wk-head">
            <h1 className="wk-title" data-testid="work-item-title"><span className="wk-num">#{item.issue}</span> {item.title}</h1>
            <div className="wk-source" data-testid="work-item-source">
              {item.repo}<span className="wk-dot">·</span>{item.station}<span className="wk-dot">·</span>{item.started}
            </div>
          </header>

          <section className={`wk-banner wk-banner-${item.status}`} aria-label="Status" data-testid="status-card">
            {item.status === 'running' && <span className="mark-run" aria-hidden="true" />}
            {item.status === 'failed' && <span className="mark-fail" aria-hidden="true" />}
            {item.status === 'done' && <span className="mark-done wk-done-mark" aria-hidden="true"><CheckIcon /></span>}
            <div className="wk-banner-text">
              <div className="wk-banner-title" data-testid="status-title">{item.banner.title}</div>
              <div className="wk-banner-body">{item.banner.body}</div>
            </div>
            <div className="wk-banner-buttons">
              {item.status === 'failed' && (
                <button type="button" className="wk-btn wk-btn-retry" data-testid="work-item-retry" onClick={onRetry}>Retry</button>
              )}
              <a className="wk-btn" href={href} data-testid="open-agent">Open {item.station}</a>
            </div>
          </section>

          <section aria-label="Timeline" data-testid="work-item-timeline">
            <div className="wk-section-head"><Chevron /><span className="wk-section-title">Timeline</span><span className="wk-section-count">1</span></div>
            <a className={`wk-tl wk-tl-${item.status}`} href={href} data-testid="tl-agent">
              <span className="wk-tl-when">{item.startTime}</span>
              <span className="wk-tl-icon" aria-hidden="true">{item.status === 'done' ? <CheckIcon /> : <span className="wk-tl-mark" />}</span>
              <span className="wk-tl-name">{item.station}</span>
              <span className="wk-tl-dur">{item.duration}</span>
            </a>
          </section>

          <section aria-label="Issue" data-testid="work-item-issue-section">
            <div className="wk-section-head wk-section-head-link"><Chevron /><span className="wk-section-title">Issue</span></div>
            <a className="wk-issue" href={issueUrl(item)} target="_blank" rel="noreferrer" data-testid="work-item-issue-link">
              <svg className="wk-issue-icon" width="15" height="15" viewBox="0 0 16 16" aria-hidden="true">
                <circle cx="8" cy="8" r="6.25" fill="none" stroke="currentColor" strokeWidth="1.5" />
                <circle cx="8" cy="8" r="2" fill="currentColor" />
              </svg>
              <span className="wk-issue-title">{item.title} <span className="wk-num">#{item.issue}</span></span>
              <span className="wk-issue-meta">{item.repo} · labelled <code>ready</code></span>
            </a>
          </section>
        </div>
      </div>
    </div>
  );
}

export function WorkItemNotFound() {
  return (
    <div className="wk-page" data-testid="page-work-item">
      <div className="bar" data-testid="breadcrumb">
        <a className="bar-crumb" href="#work-items" data-testid="crumb-work-items">Work items</a>
        <span className="bar-sep" aria-hidden="true">›</span>
        <span className="bar-cur" data-testid="crumb-current">Not found</span>
      </div>
      <div className="empty wk-not-found" data-testid="work-item-not-found">
        <span className="empty-title">No work item at this address</span>
        <span className="empty-text">Check the link, or find the work in the Work items list.</span>
        <a className="empty-action" href="#work-items" data-testid="work-item-back">Back to Work items</a>
      </div>
    </div>
  );
}
