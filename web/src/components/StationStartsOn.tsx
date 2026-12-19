import { useState } from "react";
import { parseStartsOn, type DraftProblem } from "../lib/draftProblems";
import { cleanText } from "../lib/text";
import type { StationPatch } from "./StationEditPanel";

const NEW_SCHEDULE = "0 6 * * 1";

const issueItem = (labels: string[]) => ({ issue: { labels } });

/** The field that adds a label to an issue trigger; it adds on Enter or blur, and never a label the trigger has. */
function LabelAdd({ index, labels, onAdd }: { index: number; labels: string[]; onAdd: (label: string) => void }) {
  const [text, setText] = useState("");
  const commit = () => {
    const label = text.trim();
    if (label !== "" && !labels.includes(label)) onAdd(label);
    setText("");
  };
  return (
    <input
      className="fe-chip-add"
      data-testid={`fe-label-add-${index}`}
      value={text}
      placeholder="+ label"
      size={6}
      spellCheck={false}
      autoComplete="off"
      onChange={(e) => setText(e.target.value)}
      onKeyDown={(e) => {
        if (e.key === "Enter") commit();
      }}
      onBlur={commit}
    />
  );
}

interface Props {
  startsOn: unknown;
  /** The station's starts_on problems; one with a label flags that label's chip. */
  problems: DraftProblem[];
  onChange: (patch: StationPatch) => void;
}

/** The STARTS ON list of a station: one row per starts_on item, then buttons to add an issue, schedule or manual trigger. */
export function StationStartsOn({ startsOn, problems, onChange }: Props) {
  const items: unknown[] = Array.isArray(startsOn) ? startsOn : [];
  const triggers = parseStartsOn(startsOn);
  const write = (next: unknown[]) => onChange({ starts_on: next.length === 0 ? undefined : next });
  const replace = (index: number, item: unknown) => write(items.map((old, i) => (i === index ? item : old)));
  const flagsOf = (label: string) => problems.filter((p) => p.label === label);
  const hasManual = triggers.some((t) => t.kind === "manual");
  return (
    <div className="fe-starts" data-testid="fe-starts-on">
      <div className="fe-key">starts_on</div>
      {triggers.length === 0 && <div className="fe-tnote none">Nothing starts work here; work comes from other stations.</div>}
      {triggers.map((trigger, index) => {
        const labels = trigger.kind === "issue" ? trigger.labels : [];
        const flagged = labels.filter((l) => flagsOf(l).length > 0);
        return (
          <div key={index}>
            <div className="fe-trig" data-testid={`fe-trigger-${index}`}>
              <span className="fe-tk">{trigger.kind === "other" ? "?" : trigger.kind}</span>
              {trigger.kind === "issue" && (
                <>
                  {labels.map((label) => (
                    <span
                      key={label}
                      className={flagged.includes(label) ? "fe-chip bad" : "fe-chip"}
                      data-testid={`fe-label-${index}-${label}`}
                      title={flagsOf(label)[0]?.message}
                    >
                      {cleanText(label)}
                      <button
                        type="button"
                        className="fe-chip-x"
                        data-testid={`fe-label-remove-${index}-${label}`}
                        title="Remove"
                        onClick={() => replace(index, issueItem(labels.filter((l) => l !== label)))}
                      >
                        ×
                      </button>
                    </span>
                  ))}
                  <LabelAdd index={index} labels={labels} onAdd={(label) => replace(index, issueItem([...labels, label]))} />
                </>
              )}
              {trigger.kind === "schedule" && (
                <input
                  className="fe-input fe-cron"
                  data-testid={`fe-cron-${index}`}
                  value={trigger.schedule}
                  spellCheck={false}
                  autoComplete="off"
                  onChange={(e) => replace(index, { schedule: e.target.value })}
                />
              )}
              {trigger.kind === "manual" && <span className="fe-tnote">Run on the floor</span>}
              {trigger.kind === "other" && <span className="fe-tnote">{cleanText(trigger.text)}</span>}
              <button
                type="button"
                className="fe-x"
                data-testid={`fe-trigger-remove-${index}`}
                title="Remove"
                onClick={() => write(items.filter((_, i) => i !== index))}
              >
                ×
              </button>
            </div>
            {flagged.map((label) => (
              <div key={label} className="fe-trig-msg error" data-testid={`fe-msg-label-${label}`}>
                {flagsOf(label)[0]!.message}
              </div>
            ))}
          </div>
        );
      })}
      <div className="fe-trig-adds">
        <button type="button" className="fe-link" data-testid="fe-add-issue" onClick={() => write([...items, issueItem([])])}>
          + issue label
        </button>
        <button type="button" className="fe-link" data-testid="fe-add-schedule" onClick={() => write([...items, { schedule: NEW_SCHEDULE }])}>
          + schedule
        </button>
        {!hasManual && (
          <button type="button" className="fe-link" data-testid="fe-add-manual" onClick={() => write([...items, "manual"])}>
            + manual
          </button>
        )}
      </div>
    </div>
  );
}
