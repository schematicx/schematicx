import type { WorkItemSummary } from "../data/types";
import { workItemFromMapHash } from "../lib/overviewRoute";
import type { StartsOnWire } from "../types";

export interface StationPanelProps {
  title: string;
  /** The key of the station's factory, which each work item link leads back to. */
  factoryKey: string;
  startsOn?: StartsOnWire;
  /** The open work items at the station. */
  workItems: WorkItemSummary[];
  /** Where "Edit this station" leads; without it the panel has none. */
  editHref?: string;
  onClose: () => void;
}

const DOT_CLASS: Record<WorkItemSummary["status"], string> = { running: "run", waiting: "need", failed: "fail", done: "idle" };

function StartsOn({ startsOn }: { startsOn: StartsOnWire }) {
  const rows = [
    startsOn.label !== undefined && (
      <>
        <span className="fe-tk">label</span>
        <span className="fe-chip">{startsOn.label}</span>
      </>
    ),
    startsOn.schedule !== undefined && (
      <>
        <span className="fe-tk">schedule</span>
        <span className="panel-cron">{startsOn.schedule}</span>
      </>
    ),
    startsOn.manual === true && <span className="fe-tk">Manual</span>,
  ].filter(Boolean);
  if (rows.length === 0) return null;
  return (
    <div className="panel-starts" data-testid="station-panel-starts">
      <div className="panel-starts-key">Starts on</div>
      {rows.map((row, i) => (
        <div key={i} className="panel-trig" data-testid={`station-panel-trigger-${i}`}>
          {row}
        </div>
      ))}
    </div>
  );
}

/** The read-only panel of one station: how work starts there and its open work items. */
export function StationPanel({ title, factoryKey, startsOn, workItems, editHref, onClose }: StationPanelProps) {
  return (
    <div className="panel" data-testid="station-panel">
      <div className="panel-head">
        <span className="panel-name">{title}</span>
        <span className="panel-count">{`${workItems.length} ${workItems.length === 1 ? "work item" : "work items"}`}</span>
        <button type="button" className="panel-close" data-testid="station-panel-close" aria-label="Close panel" onClick={onClose}>
          ✕
        </button>
      </div>
      {startsOn && <StartsOn startsOn={startsOn} />}
      <div className="panel-list">
        {workItems.length === 0 && (
          <div className="panel-empty" data-testid="station-panel-empty">
            No open work items at this station
          </div>
        )}
        {workItems.map((item) => (
          <a key={item.id} className="panel-row" href={workItemFromMapHash(item.id, factoryKey)} data-testid={`station-panel-row-${item.id}`}>
            <span className={`panel-dot ${DOT_CLASS[item.status]}`} />
            <span className="pid">{item.id}</span>
            <span className="ptitle">{item.title}</span>
          </a>
        ))}
      </div>
      {editHref && (
        <div className="panel-foot">
          <a className="panel-edit" data-testid="station-panel-edit" href={editHref}>
            ✎ Edit this station
          </a>
        </div>
      )}
    </div>
  );
}
