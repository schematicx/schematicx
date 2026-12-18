import type { ReactNode } from 'react';
import { Logo } from './Brand';
import { useRoute } from '../router';

export function Chevron() {
  return (
    <svg className="wk-chev" width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M3 4.5L6 7.5L9 4.5" />
    </svg>
  );
}

export function CheckIcon() {
  return (
    <svg viewBox="0 0 8 8" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M1.5 4.2L3.3 6L6.5 2" />
    </svg>
  );
}

type SidebarPage = 'overview' | 'work-items' | 'issues' | 'prs' | 'activity' | 'metrics' | 'inbox';

function routePage(page: string): SidebarPage {
  return page === 'overview' || page === 'issues' || page === 'prs' || page === 'activity' || page === 'metrics' || page === 'inbox'
    ? page
    : 'work-items';
}

/** The sidebar: the Schematicx name and one tab per page. Nothing at the bottom. */
export function Sidebar() {
  const open = routePage(useRoute().page);
  const current = (row: SidebarPage) => (row === open ? 'page' : undefined);
  return (
    <aside className="sb" data-testid="sidebar">
      <div className="sb-head" data-testid="sidebar-header">
        <Logo className="sb-logo" />
        <span className="sb-divider" aria-hidden="true" />
        <span className="sb-name" data-testid="sidebar-name">Schematicx</span>
      </div>
      <nav className="sb-nav" aria-label="Main">
        <a className="sb-row" data-testid="nav-overview" href="#overview" aria-current={current('overview')}>
          <span className="sb-icon">
            <svg width="18" height="18" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" aria-hidden="true">
              <rect x="2" y="2.5" width="5" height="4" rx="1" />
              <rect x="9" y="9.5" width="5" height="4" rx="1" />
              <path d="M4.5 6.5V11.5H9" />
            </svg>
          </span>
          <span>Overview</span>
        </a>
        <a className="sb-row" data-testid="nav-work-items" href="#work-items" aria-current={current('work-items')}>
          <span className="sb-icon">
            <svg width="18" height="18" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" aria-hidden="true">
              <circle cx="8" cy="8" r="5.5" />
              <circle cx="8" cy="8" r="1.4" fill="currentColor" />
            </svg>
          </span>
          <span>Work items</span>
        </a>
        <a className="sb-row" data-testid="nav-issues" href="#issues" aria-current={current('issues')}>
          <span className="sb-icon">
            <svg width="18" height="18" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" aria-hidden="true">
              <circle cx="3" cy="4" r="0.9" fill="currentColor" />
              <circle cx="3" cy="8" r="0.9" fill="currentColor" />
              <circle cx="3" cy="12" r="0.9" fill="currentColor" />
              <path d="M6 4H13.5M6 8H13.5M6 12H13.5" />
            </svg>
          </span>
          <span>Issues</span>
        </a>
        <a className="sb-row" data-testid="nav-prs" href="#prs" aria-current={current('prs')}>
          <span className="sb-icon">
            <svg width="18" height="18" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <circle cx="4.5" cy="3.5" r="1.6" />
              <circle cx="4.5" cy="12.5" r="1.6" />
              <circle cx="11.5" cy="12.5" r="1.6" />
              <path d="M4.5 5.1v5.8M11.5 10.9V7a2 2 0 0 0-2-2H7" />
            </svg>
          </span>
          <span>Pull requests</span>
        </a>
        <a className="sb-row" data-testid="nav-activity" href="#activity" aria-current={current('activity')}>
          <span className="sb-icon">
            <svg width="18" height="18" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M1.5 8H4.5L6.5 3.5L9.5 12.5L11.5 8H14.5" />
            </svg>
          </span>
          <span>Activity</span>
        </a>
        <a className="sb-row" data-testid="nav-metrics" href="#metrics" aria-current={current('metrics')}>
          <span className="sb-icon">
            <svg width="18" height="18" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M2.5 13.5V9M6.5 13.5V5M10.5 13.5V7.5M14 13.5V3" />
            </svg>
          </span>
          <span>Metrics</span>
        </a>
        <a className="sb-row" data-testid="nav-inbox" href="#inbox" aria-current={current('inbox')}>
          <span className="sb-icon">
            <svg width="18" height="18" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M2.5 9.5L4.2 3.5H11.8L13.5 9.5V12.5H2.5Z" />
              <path d="M2.5 9.5H5.5L6.5 11H9.5L10.5 9.5H13.5" />
            </svg>
          </span>
          <span>Inbox</span>
        </a>
      </nav>
    </aside>
  );
}

export function Shell({ children }: { children: ReactNode }) {
  return (
    <div className="app-shell">
      <Sidebar />
      <main className="app-main" data-testid="main">{children}</main>
    </div>
  );
}
