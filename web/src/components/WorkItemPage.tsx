import type { WorkItemDetail } from '../data/types';
import { agentName } from '../lib/agents';
import { overviewHash } from '../lib/overviewRoute';
import { providerBadge } from '../lib/provider';
import { agentHref, currentAgent } from '../lib/timeline';
import { RetryFailed } from './RetryFailed';
import { CheckIcon, Chevron } from './Shell';
import { Timeline } from './Timeline';

/** The address of the chat of the work item's current agent. */
export function chatHref(item: WorkItemDetail) {
  return agentHref(item, currentAgent(item));
}

export function issueUrl(item: { repo: string; issue: number }) {
  return `https://github.com/${item.repo}/issues/${item.issue}`;
}

/** The factory whose map the work item was opened from. */
export interface BackToFactory {
  key: string;
  name: string;
}

export interface WorkItemPageProps {
  /** The work item, or null for an unknown address. */
  item: WorkItemDetail | null;
  onRetry?: () => void;
  /** The last Retry did not reach the server. */
  retryFailed?: boolean;
  /** The breadcrumb starts with this factory, leading back to its map, instead of Work items. */
  back?: BackToFactory;
}

function FirstCrumb({ back }: { back?: BackToFactory }) {
  if (!back) return <a className="bar-crumb" href="#work-items" data-testid="crumb-work-items">Work items</a>;
  return <a className="bar-crumb" href={overviewHash(back.key)} data-testid="crumb-factory">{back.name}</a>;
}

/** A work item's page: header, status banner, Timeline (a row per station visit) and Issue. */
export function WorkItemPage({ item, onRetry, retryFailed = false, back }: WorkItemPageProps) {
  if (!item) return <WorkItemNotFound />;
  const href = chatHref(item);
  const current = currentAgent(item);
  const badge = providerBadge(current.provider);
  return (
    <div className="wk-page" data-testid="page-work-item">
      <div className="bar" data-testid="breadcrumb">
        <FirstCrumb back={back} />
        <span className="bar-sep" aria-hidden="true">›</span>
        <span className="bar-cur" data-testid="crumb-current">{item.scheduledBy ? item.title : `#${item.issue} ${item.title}`}</span>
      </div>
      <div className="wk-scroll">
        <div className="wk-col">
          <header className="wk-head">
            <h1 className="wk-title" data-testid="work-item-title">
              {!item.scheduledBy && <><span className="wk-num">#{item.issue}</span> </>}{item.title}
            </h1>
            <div className="wk-source" data-testid="work-item-source">
              {item.scheduledBy && (
                <>
                  <span data-testid="work-item-scheduled">Scheduled · {item.scheduledBy}</span>
                  <span className="wk-dot">·</span>
                </>
              )}
              {item.repo}<span className="wk-dot">·</span>{item.station}<span className="wk-dot">·</span>{item.started}
              {badge && (
                <>
                  <span className="wk-dot">·</span>
                  <span className="wk-provider" data-testid="work-item-provider">{badge}</span>
                </>
              )}
              {item.pr && (
                <>
                  <span className="wk-dot">·</span>
                  <a href={item.pr.url} target="_blank" rel="noreferrer" data-testid="work-item-pr-link">PR #{item.pr.number}</a>
                </>
              )}
            </div>
          </header>

          <section className={`wk-banner wk-banner-${item.status}`} aria-label="Status" data-testid="status-card">
            {(item.status === 'running' || item.status === 'waiting') && <span className="mark-run" aria-hidden="true" />}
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
              {item.banner.link && (
                <a className="wk-btn" href={item.banner.link.url} target="_blank" rel="noreferrer" data-testid="status-link">
                  {item.banner.link.text}
                </a>
              )}
              <a className="wk-btn" href={href} data-testid="open-agent">Open {agentName(item.agents, current)}</a>
            </div>
          </section>
          {retryFailed && <RetryFailed />}

          <Timeline item={item} />

          {!item.scheduledBy && <section aria-label="Issue" data-testid="work-item-issue-section">
            <div className="wk-section-head wk-section-head-link"><Chevron /><span className="wk-section-title">Issue</span></div>
            <a className="wk-issue" href={issueUrl(item)} target="_blank" rel="noreferrer" data-testid="work-item-issue-link">
              <svg className="wk-issue-icon" width="15" height="15" viewBox="0 0 16 16" aria-hidden="true">
                <circle cx="8" cy="8" r="6.25" fill="none" stroke="currentColor" strokeWidth="1.5" />
                <circle cx="8" cy="8" r="2" fill="currentColor" />
              </svg>
              <span className="wk-issue-title">{item.title} <span className="wk-num">#{item.issue}</span></span>
              <span className="wk-issue-meta">{item.repo} · labelled <code>{item.issueLabel}</code></span>
            </a>
          </section>}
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
