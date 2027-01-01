import type { WorkItemLink } from "../issueTypes";

/** A Jira or Linear ticket and the tracker's name as the page writes it (`Jira`). */
export interface TrackerTicket {
  link: WorkItemLink;
  trackerName: string;
}

/** The work item's Jira or Linear ticket, which it shows where a GitHub one shows its issue; undefined without one. */
export function trackerTicket(links: WorkItemLink[]): TrackerTicket | undefined {
  for (const link of links) {
    if (link.tracker === "jira") return { link, trackerName: "Jira" };
    if (link.tracker === "linear") return { link, trackerName: "Linear" };
  }
  return undefined;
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
