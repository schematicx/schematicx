import { useState } from "react";
import { linkCollapsed, type LinkSectionKey } from "../lib/links";
import { diffBlocks } from "../lib/diffBlocks";
import { cleanText } from "../lib/text";
import type { PullRequestReview } from "../types";
import { ReviewFaces } from "./PrReviews";

interface LinkRow {
  number: number;
  title: string;
  // Null when the link is not a GitHub URL; the row is then shown but not clickable.
  url: string | null;
  finished: boolean;
  diff?: { added: number; removed: number } | undefined;
  role?: "parent" | "sub";
  // Only meaningful for the final sub-issue: its vertical tree line stops at the elbow.
  last?: boolean;
  /** A ticket key to show in place of `#<number>`, for a ticket of another tracker than GitHub (`LS-412`). */
  label?: string;
  /** A pull request's reviewers; with any, the diff moves under the title and the reviewers end the row. */
  reviews?: PullRequestReview[] | undefined;
}

export function DiffStat({ added, removed }: { added: number; removed: number }) {
  const { green, red, empty } = diffBlocks(added, removed);
  const kinds = [...Array<string>(green).fill("add"), ...Array<string>(red).fill("del"), ...Array<string>(empty).fill("none")];
  return (
    <span className="diff-stat" data-testid="diff-stat">
      <span className="diff-add">+{added}</span>
      <span className="diff-del">{"−"}{removed}</span>
      <span className="diff-blocks" aria-hidden="true">
        {kinds.map((kind, i) => (
          <span key={i} className={`diff-block ${kind}`} />
        ))}
      </span>
    </span>
  );
}

interface Props {
  section: LinkSectionKey;
  label: string;
  kind: "pr" | "issue";
  rows: LinkRow[];
  /** A line shown before the rows, such as why there is no issue to link. */
  note?: string | undefined;
}

function Check() {
  return (
    <span className="link-icon done" aria-hidden="true">
      <svg data-icon="check" width="8" height="8" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round">
        <path d="M2.5 6.3l2.3 2.3 4.7-5" />
      </svg>
    </span>
  );
}

function OpenIcon({ kind }: { kind: "pr" | "issue" }) {
  if (kind === "issue") {
    return (
      <span className="link-icon issue" aria-hidden="true">
        <span className="link-dot" data-icon="open-dot" />
      </span>
    );
  }
  return (
    <span className="link-icon pr-open" aria-hidden="true">
      <svg data-icon="pull-request" width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round">
        <circle cx="4.5" cy="3.5" r="1.6" />
        <circle cx="4.5" cy="12.5" r="1.6" />
        <circle cx="11.5" cy="12.5" r="1.6" />
        <path d="M4.5 5.1v5.8M11.5 10.9V6.5a2 2 0 0 0-2-2H7" />
        <path d="M8.6 2.9L7 4.5l1.6 1.6" strokeLinejoin="round" />
      </svg>
    </span>
  );
}

function MergeIcon() {
  return (
    <span className="link-icon pr-merged" aria-hidden="true">
      <svg data-icon="merge" width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
        <circle cx="4.5" cy="3.5" r="1.6" />
        <circle cx="4.5" cy="12.5" r="1.6" />
        <circle cx="11.5" cy="8" r="1.6" />
        <path d="M4.5 5.1v5.8M4.5 5.5c0 2.5 2 2.5 5.4 2.5" />
      </svg>
    </span>
  );
}

export function LinkSection({ section, label, kind, rows, note }: Props) {
  const [closed, setClosed] = useState(() => linkCollapsed.read(section));

  const toggle = () => {
    linkCollapsed.write(section, !closed);
    setClosed(!closed);
  };

  return (
    <section className={`link-section ${section}`} aria-label={label}>
      <button type="button" className="section-head" aria-expanded={!closed} onClick={toggle}>
        <svg className={`chevron${closed ? " closed" : ""}`} width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <path d="M3 4.5l3 3 3-3" />
        </svg>
        <span className="section-title">{label}</span>
        <span className="section-count">{rows.length}</span>
      </button>
      {!closed && note !== undefined && (
        <p className="link-note" data-testid={`${section}-none`}>
          {note}
        </p>
      )}
      {!closed &&
        rows.map((row) => {
          const content = (
            <>
              {row.role === "sub" && (
                <>
                  <span className="tree-v" aria-hidden="true" />
                  <span className="tree-h" aria-hidden="true" />
                </>
              )}
              {row.finished ? kind === "pr" ? <MergeIcon /> : <Check /> : <OpenIcon kind={kind} />}
              {kind === "pr" && row.reviews && row.reviews.length > 0 ? (
                <>
                  <span className="link-text pr-title-stack">
                    <span className="pr-title-line">
                      {cleanText(row.title)} <span className="link-number">{row.label ?? `#${row.number}`}</span>
                    </span>
                    {row.diff && <DiffStat added={row.diff.added} removed={row.diff.removed} />}
                  </span>
                  <ReviewFaces reviews={row.reviews} />
                </>
              ) : (
                <>
                  <span className="link-text">
                    {cleanText(row.title)} <span className="link-number">{row.label ?? `#${row.number}`}</span>
                  </span>
                  {row.diff && <DiffStat added={row.diff.added} removed={row.diff.removed} />}
                </>
              )}
            </>
          );
          const roleClass = row.role === "parent" ? " issue-parent" : row.role === "sub" ? ` issue-sub${row.last ? " last" : ""}` : "";
          const className = `link-row${row.finished ? " finished" : ""}${roleClass}`;
          return row.url ? (
            <a key={row.label ?? row.number} className={className} href={row.url} target="_blank" rel="noopener noreferrer">
              {content}
            </a>
          ) : (
            <div key={row.label ?? row.number} className={className}>
              {content}
            </div>
          );
        })}
    </section>
  );
}
