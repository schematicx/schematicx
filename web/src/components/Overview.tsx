import { useState } from "react";
import { overviewBanner as bannerOf, type BannerAction } from "../lib/banner";
import type { RetryResult } from "../lib/retry";
import { cleanText, issueUrl, safeIssueUrl, safePullUrl } from "../lib/text";
import { safeTicketUrl, trackerTicket } from "../lib/ticket";
import { LinkSection } from "./LinkSection";
import { Timeline } from "./Timeline";
import type { StationInfo, WorkItem } from "../issueTypes";

interface Props {
  workItem: WorkItem;
  stations: StationInfo[];
  /** Opens agent `agent` of the station, or its newest agent when `agent` is absent. */
  onOpenStation: (station: string, agent?: number) => void;
  /** Opens that agent's chat as `onOpenStation` does, with its reply box focused. */
  onMessageStation: (station: string, agent?: number) => void;
  /** The work item's long timeline is shown in full. */
  timelineExpanded: boolean;
  onExpandTimeline: () => void;
  /** Asks the server to run the failed station again; a refusal's message shows under the banner. */
  onRetry: () => Promise<RetryResult>;
}

const NO_ISSUE = "No issue. The factory reports on this page.";

export function Overview({ workItem, stations, onOpenStation, onMessageStation, timelineExpanded, onExpandTimeline, onRetry }: Props) {
  const [error, setError] = useState("");
  const banner = bannerOf(workItem, stations);
  // A work item from another tracker's ticket lists the ticket where a GitHub one lists its issue.
  const ticket = trackerTicket(workItem.links);
  const finished = workItem.status === "done" || workItem.status === "closed";

  const retry = async () => {
    setError("");
    const result = await onRetry();
    if (!result.ok) setError(result.message);
  };

  const button = (action: BannerAction | undefined, tone: "primary" | "secondary") => {
    if (!action) return null;
    const className = `banner-btn ${tone} ${banner.tone}`;
    if (action.kind === "pr") {
      return (
        <a className={className} href={action.url} target="_blank" rel="noopener noreferrer">
          {action.label}
        </a>
      );
    }
    const press = () => {
      if (action.kind === "retry") void retry();
      else if (action.kind === "message") onMessageStation(action.station, action.agent);
      else onOpenStation(action.station, action.agent);
    };
    return (
      <button type="button" className={className} onClick={press}>
        {action.label}
      </button>
    );
  };

  return (
    <div className="overview">
      <div className="overview-col">
        <section className="banner" aria-label="Status">
          <span className={`dot dot-${banner.tone}${banner.tone === "run" ? " pulse" : ""}`} />
          <div className="banner-text">
            <div className="banner-title">{banner.title}</div>
            <div className="banner-body">{banner.body}</div>
          </div>
          <div className="banner-buttons">
            {button(banner.primary, "primary")}
            {button(banner.secondary, "secondary")}
          </div>
        </section>
        {error && (
          <div className="chat-error" role="alert">
            {error}
          </div>
        )}
        <Timeline workItem={workItem} stations={stations} expanded={timelineExpanded} onExpand={onExpandTimeline} onOpenStation={onOpenStation} />
        <LinkSection
          section="issues"
          label="Issues"
          kind="issue"
          rows={[
            ...(ticket !== undefined
              ? [{ number: 0, label: cleanText(ticket.link.key), title: workItem.title, url: safeTicketUrl(ticket.link.url), finished, role: "parent" as const }]
              : workItem.number === undefined
                ? []
                : [{ number: workItem.number, title: workItem.title, url: issueUrl(workItem), finished, role: "parent" as const }]),
            ...workItem.subIssues.map((sub, i, all) => ({ number: sub.number, ...(sub.key !== undefined && { label: cleanText(sub.key) }), title: sub.title, url: sub.key === undefined ? safeIssueUrl(sub.url) : safeTicketUrl(sub.url), finished: sub.done, role: "sub" as const, last: i === all.length - 1 })),
          ]}
          note={workItem.number === undefined && ticket === undefined ? NO_ISSUE : undefined}
        />
        {workItem.pullRequests.length > 0 && (
          <LinkSection section="pulls" label="Pull requests" kind="pr" rows={workItem.pullRequests.map((pr) => ({ number: pr.number, title: cleanText(pr.title) || "Pull request", url: safePullUrl(pr.url), finished: pr.merged, reviews: pr.reviews, diff: pr.additions != null && pr.deletions != null ? { added: pr.additions, removed: pr.deletions } : undefined }))} />
        )}
      </div>
    </div>
  );
}
