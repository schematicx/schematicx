import type { WorkItemLink } from "../issueTypes";
import { cleanText, safeIssueUrl } from "../lib/text";

function GitHubMark({ size }: { size: number }) {
  return (
    <svg data-testid="github-mark" width={size} height={size} viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
      <path d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27.68 0 1.36.09 2 .27 1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.013 8.013 0 0016 8c0-4.42-3.58-8-8-8z" />
    </svg>
  );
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

/** A work item's external tickets: a GitHub issue as `#<n>` with the GitHub mark, any other tracker's as its key. */
export function TrackerLinks({ links, className = "tracker-links" }: { links: WorkItemLink[]; className?: string }) {
  if (links.length === 0) return null;
  return (
    <span className={className}>
      {links.map((link) => {
        const href = hrefOf(link);
        const content = (
          <>
            {link.tracker === "github" && <GitHubMark size={12} />}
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
