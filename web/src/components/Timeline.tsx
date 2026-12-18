import { Fragment, useEffect, useState } from "react";
import { stationSlug } from "../lib/building";
import { cleanText, clockTime } from "../lib/text";
import { collapsed, timelineOf, visibleRows, type TimelineRow } from "../lib/timeline";
import type { AgentState, StationInfo, WorkItem } from "../issueTypes";

interface Props {
  workItem: WorkItem;
  stations: StationInfo[];
  /** The work item's long timeline is shown in full. */
  expanded: boolean;
  onExpand: () => void;
  /** Opens the row's agent: its station and its number there. */
  onOpenStation: (station: string, agent: number) => void;
}

type IconKind = "done" | "run" | "need" | "fail" | "queued" | "final" | "pastfail";
interface RailEnds {
  top: boolean;
  bottom: boolean;
}

const ICON_CLASS: Record<AgentState, IconKind> = { done: "done", running: "run", waiting: "need", failed: "fail", queued: "queued" };

function Icon({ kind }: { kind: IconKind }) {
  const check = kind === "done" || kind === "final";
  const className = kind === "pastfail" ? "done pastfail" : kind;
  return (
    <span className={`tl-icon ${className}${kind === "run" ? " pulse" : ""}`} aria-hidden="true">
      {kind === "pastfail" ? (
        <svg width="8" height="8" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round">
          <path d="M3 3l6 6M9 3l-6 6" />
        </svg>
      ) : check ? (
        <svg width="8" height="8" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round">
          <path d="M2.5 6.3l2.3 2.3 4.7-5" />
        </svg>
      ) : (
        <span className="tl-mark" />
      )}
    </span>
  );
}

function Rail({ kind, top, bottom }: RailEnds & { kind: IconKind }) {
  return (
    <span className="tl-rail" aria-hidden="true">
      {top && <span className="tl-seg top" />}
      <Icon kind={kind} />
      {bottom && <span className="tl-seg bottom" />}
    </span>
  );
}

// Re-renders every second while a run is going, so its elapsed time counts up.
function useNow(ticking: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    setNow(Date.now());
    if (!ticking) return;
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, [ticking]);
  return now;
}

export function Timeline({ workItem, stations, expanded, onExpand, onOpenStation }: Props) {
  const [closed, setClosed] = useState(collapsed.read);
  const running = workItem.agents.some((entry) => entry.state === "running");
  const timeline = timelineOf(workItem, useNow(running), stations);
  const { head, hidden, tail } = visibleRows(timeline, expanded);
  const toggle = () => {
    collapsed.write(!closed);
    setClosed(!closed);
  };

  const item = (row: TimelineRow, rail: RailEnds) => {
    const title = cleanText(row.label);
    const kind = row.pastFailure ? "pastfail" : ICON_CLASS[row.state];
    return (
      <button
        key={`${row.station}-${row.agent}`}
        type="button"
        className={`tl-row${row.state === "done" || row.pastFailure ? " done" : ""}${row.spawned ? " spawn" : ""}${timeline.done ? " dimmed" : ""}`}
        title={`Open ${title}`}
        data-testid={`tl-agent-${stationSlug(row.station)}-${row.agent}`}
        onClick={() => onOpenStation(row.station, row.agent)}
      >
        <span className="tl-when">{clockTime(row.startedAt)}</span>
        <Rail kind={kind} {...rail} />
        <span className="tl-name">
          {title}
          {row.from !== undefined && <span className="tl-from">← {cleanText(row.from)}</span>}
        </span>
        <span className={`tl-dur${row.pastFailure ? " failed" : ""}`}>{row.pastFailure ? `failed · ${row.duration}` : row.duration}</span>
      </button>
    );
  };
  const doneRow = (rail: RailEnds) => (
    <div key="done" className="tl-row final">
      <span className="tl-when">{timeline.finish === undefined ? "" : clockTime(timeline.finish)}</span>
      <Rail kind="final" {...rail} />
      <span className="tl-name">
        Done
        {timeline.mergedPr !== undefined && <span className="tl-merged">Merged PR #{timeline.mergedPr}</span>}
      </span>
      <span className="tl-dur total">{timeline.total === "" ? "" : `${timeline.total} total`}</span>
    </div>
  );
  // Items are the visit rows plus the Done row of a finished work item.
  const rendered = [...timeline.rows, ...(timeline.done ? ["done" as const] : [])];
  // The rail joins neighbouring rows but breaks at the "N more visits" divider.
  const items = rendered.map((entry, i) => {
    const rail = {
      top: i > 0 && !(hidden > 0 && i === rendered.length - tail),
      bottom: i < rendered.length - 1 && !(hidden > 0 && i === head - 1),
    };
    return entry === "done" ? doneRow(rail) : item(entry, rail);
  });

  return (
    <section className="timeline" aria-label="Timeline">
      <button type="button" className="section-head" aria-expanded={!closed} onClick={toggle}>
        <svg className={`chevron${closed ? " closed" : ""}`} width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <path d="M3 4.5l3 3 3-3" />
        </svg>
        <span className="section-title">Timeline</span>
        <span className="section-count">{timeline.count}</span>
      </button>
      {!closed &&
        (hidden === 0 ? (
          items
        ) : (
          <Fragment>
            {items.slice(0, head)}
            <div className="tl-gap">
              <span className="tl-gap-line" />
              <button type="button" className="tl-gap-pill" onClick={onExpand}>
                {hidden} more visits
              </button>
              <span className="tl-gap-line" />
            </div>
            {items.slice(items.length - tail)}
          </Fragment>
        ))}
    </section>
  );
}
