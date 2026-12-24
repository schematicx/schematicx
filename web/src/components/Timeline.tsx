import { Fragment, useEffect, useState, type CSSProperties } from "react";
import { stationSlug } from "../lib/building";
import { clockTime } from "../lib/text";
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
  /** Spawned rows: how far in the icon sits, and the branch lines that pass the row, by level (1 is the first branch). */
  depth?: number;
  branches?: Branch[];
}
interface Branch {
  level: number;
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

// The main line runs at the rail's left; a spawned agent's icon sits one step (22px) in per depth, joined to the line
// it hangs from by an elbow, like the Issues tree.
function Rail({ kind, top, bottom, depth = 0, branches = [] }: RailEnds & { kind: IconKind }) {
  const stepped: CSSProperties & { "--depth": number } = { "--depth": depth };
  return (
    <span className="tl-rail" style={depth > 0 ? stepped : undefined} aria-hidden="true">
      {top && <span className="tl-seg top" />}
      {branches.map((b) => (
        <Fragment key={b.level}>
          {b.top && <span className="tl-seg top" style={{ left: 7 + 22 * b.level }} />}
          {b.bottom && <span className="tl-seg bottom" style={{ left: 7 + 22 * b.level }} />}
        </Fragment>
      ))}
      {depth > 0 && <span className="tl-elbow" />}
      <Icon kind={kind} />
      {bottom && <span className="tl-seg bottom" />}
    </span>
  );
}

// The branch lines at row i. Level 0 is the main line (the rail's own top and bottom); level L ≥ 1 runs down from a
// depth-L agent's icon to the last agent it spawned. A depth-d row hangs from level d − 1 and passes the lines above it.
function branchesAt(rows: TimelineRow[], i: number): Branch[] {
  const below = (level: number) => {
    for (let j = i + 1; j < rows.length; j++) {
      const depth = rows[j]!.depth;
      if (depth <= level) return false;
      if (depth === level + 1) return true;
    }
    return false;
  };
  const d = rows[i]!.depth;
  const out: Branch[] = [];
  for (let level = 1; level < d - 1; level++) if (below(level)) out.push({ level, top: true, bottom: true });
  if (d >= 2) out.push({ level: d - 1, top: true, bottom: below(d - 1) });
  if (d >= 1 && rows[i + 1]?.depth === d + 1) out.push({ level: d, top: false, bottom: true });
  return out;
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
  const { head, hidden, hiddenSpawned, tail } = visibleRows(timeline, expanded);
  const folded = hidden + hiddenSpawned > 0;
  const visits = hidden === 0 ? [] : [`${hidden} more ${hidden === 1 ? "visit" : "visits"}`];
  const pill = [...visits, ...(hiddenSpawned === 0 ? [] : [`${hiddenSpawned} spawned`])].join(" · ");
  const toggle = () => {
    collapsed.write(!closed);
    setClosed(!closed);
  };

  const item = (row: TimelineRow, rail: RailEnds) => {
    const failed = row.pastFailure || (row.state === "failed" && row.spawned);
    const from = row.from && (row.from.task === undefined ? row.from.name : `${row.from.name} · ${row.from.task}`);
    const title = from === undefined ? row.label : `${row.label} ← ${from}`;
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
          <span className="tl-station">{row.name}</span>
          {row.task !== undefined && <span className="tl-task">{row.task}</span>}
          {row.from !== undefined && <span className="tl-from">← {row.from.name}</span>}
          {row.from?.task !== undefined && <span className="tl-from-task"> · {row.from.task}</span>}
          {row.spawnedCount > 0 && <span className="tl-spawned">spawned {row.spawnedCount}</span>}
        </span>
        <span className={`tl-dur${failed ? " failed" : ""}`}>{failed ? `${row.duration} · failed` : row.duration}</span>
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
      top: i > 0 && !(folded && i === rendered.length - tail),
      bottom: i < rendered.length - 1 && !(folded && i === head - 1),
    };
    return entry === "done" ? doneRow(rail) : item(entry, { ...rail, depth: entry.depth, branches: branchesAt(timeline.rows, i) });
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
        (!folded ? (
          items
        ) : (
          <Fragment>
            {items.slice(0, head)}
            <div className="tl-gap">
              <span className="tl-gap-line" />
              <button type="button" className="tl-gap-pill" onClick={onExpand}>
                {pill}
              </button>
              <span className="tl-gap-line" />
            </div>
            {items.slice(items.length - tail)}
          </Fragment>
        ))}
    </section>
  );
}
