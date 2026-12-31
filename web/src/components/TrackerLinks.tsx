import type { WorkItemLink } from "../issueTypes";
import { cleanText, safeIssueUrl } from "../lib/text";

function GitHubMark({ size }: { size: number }) {
  return (
    <svg data-testid="github-mark" width={size} height={size} viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
      <path d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27.68 0 1.36.09 2 .27 1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.013 8.013 0 0016 8c0-4.42-3.58-8-8-8z" />
    </svg>
  );
}

// Jira's and Linear's marks, one colour like the GitHub mark (Simple Icons, CC0).
const MARKS: Record<string, string> = {
  jira: "M11.571 11.513H0a5.218 5.218 0 0 0 5.232 5.215h2.13v2.057A5.215 5.215 0 0 0 12.575 24V12.518a1.005 1.005 0 0 0-1.005-1.005zm5.723-5.756H5.736a5.215 5.215 0 0 0 5.215 5.214h2.129v2.058a5.218 5.218 0 0 0 5.215 5.214V6.758a1.001 1.001 0 0 0-1.001-1.001zM23.013 0H11.455a5.215 5.215 0 0 0 5.215 5.215h2.129v2.057A5.215 5.215 0 0 0 24 12.483V1.005A1.001 1.001 0 0 0 23.013 0Z",
  linear: "M2.886 4.18A11.982 11.982 0 0 1 11.99 0C18.624 0 24 5.376 24 12.009c0 3.64-1.62 6.903-4.18 9.105L2.887 4.18ZM1.817 5.626l16.556 16.556c-.524.33-1.075.62-1.65.866L.951 7.277c.247-.575.537-1.126.866-1.65ZM.322 9.163l14.515 14.515c-.71.172-1.443.282-2.195.322L0 11.358a12 12 0 0 1 .322-2.195Zm-.17 4.862 9.823 9.824a12.02 12.02 0 0 1-9.824-9.824Z",
};

/** A tracker's mark: GitHub, Jira or Linear; none for another tracker. */
export function TrackerMark({ tracker, size = 12 }: { tracker: string; size?: number }) {
  if (tracker === "github") return <GitHubMark size={size} />;
  const d = MARKS[tracker];
  if (d === undefined) return null;
  return (
    <svg data-testid={`${tracker}-mark`} width={size} height={size} viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
      <path d={d} />
    </svg>
  );
}

/** A Jira or Linear ticket of the work item, which it lists where a GitHub one lists its issue; undefined without one. */
export function trackerTicket(links: WorkItemLink[]): WorkItemLink | undefined {
  return links.find((link) => link.tracker === "jira" || link.tracker === "linear");
}

// This machine's hosts as URL.hostname writes them, where Jira may be on http; [::ffff:7f00:1] is 127.0.0.1 in IPv6.
const LOOPBACK = /^(localhost|127\.\d+\.\d+\.\d+|\[::1\]|\[::ffff:7f[\da-f]{2}:[\da-f]{1,4}\])$/;

// Not URL.canParse or URL.parse, which older browsers lack.
function parseUrl(url: unknown): URL | null {
  if (typeof url !== "string") return null;
  try {
    return new URL(url);
  } catch {
    return null;
  }
}

/** Another tracker's ticket URL if it may be opened: https, or http on this machine; null otherwise. */
export function safeTicketUrl(link: unknown): string | null {
  const url = parseUrl(link);
  if (url === null) return null;
  return url.protocol === "https:" || (url.protocol === "http:" && LOOPBACK.test(url.hostname)) ? url.href : null;
}

// Links come from the server; only a github.com issue, or another tracker's https (on this machine http) URL, is opened.
function hrefOf(link: WorkItemLink): string | null {
  if (link.tracker === "github") return safeIssueUrl(link.url);
  const url = parseUrl(link.url);
  if (url === null) return null;
  return url.protocol === "https:" || (url.protocol === "http:" && LOOPBACK.test(url.hostname)) ? url.href : null;
}

function labelOf(link: WorkItemLink): string {
  if (link.tracker !== "github") return cleanText(link.key);
  const number = link.key.slice(link.key.lastIndexOf("#") + 1);
  return `#${cleanText(number)}`;
}

/** A work item's external tickets: a GitHub issue as `#<n>` with the GitHub mark, a Jira or Linear ticket as its key with its mark, any other tracker's as its key. */
export function TrackerLinks({ links, className = "tracker-links" }: { links: WorkItemLink[]; className?: string }) {
  if (links.length === 0) return null;
  return (
    <span className={className}>
      {links.map((link) => {
        const href = hrefOf(link);
        const content = (
          <>
            <TrackerMark tracker={link.tracker} />
            {labelOf(link)}
          </>
        );
        const key = `${link.tracker}:${link.key}`;
        return href === null ? (
          <span key={key} className="tracker-link">{content}</span>
        ) : (
          <a key={key} className="tracker-link" href={href} target="_blank" rel="noreferrer" onClick={(event) => event.stopPropagation()}>
            {content}
          </a>
        );
      })}
    </span>
  );
}
