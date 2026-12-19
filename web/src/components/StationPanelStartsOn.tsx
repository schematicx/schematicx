import { cleanText } from "../lib/text";
import type { StationTrigger } from "../issueTypes";

interface Props {
  triggers: StationTrigger[];
  /** Starts a work item at the station; without it a manual trigger shows no Run button. */
  onRun?: () => void;
}

/** The read-only "Starts on" list of a station panel: one row per trigger, with Run on a manual one; nothing when empty. */
export function StationPanelStartsOn({ triggers, onRun }: Props) {
  if (triggers.length === 0) return null;
  return (
    <div className="panel-starts" data-testid="station-panel-starts">
      <div className="panel-starts-key">Starts on</div>
      {triggers.map((trigger, index) => (
        <div key={index} className="panel-trig" data-testid={`station-panel-trigger-${index}`}>
          <span className="fe-tk">{trigger.kind}</span>
          {trigger.kind === "issue" &&
            trigger.labels.map((label) => (
              <span key={label} className="fe-chip">
                {cleanText(label)}
              </span>
            ))}
          {trigger.kind === "schedule" && <span className="panel-cron">{cleanText(trigger.schedule)}</span>}
          {trigger.kind === "manual" && onRun && (
            <button type="button" className="panel-edit panel-run" data-testid="station-panel-run" onClick={onRun}>
              ▶ Run
            </button>
          )}
        </div>
      ))}
    </div>
  );
}
