import { useState } from "react";
import { startsOnOf, type DraftProblem, type StartsOn } from "../lib/draftProblems";
import { cleanText } from "../lib/text";
import type { StationPatch } from "./StationEditPanel";

const NEW_SCHEDULE = "0 6 * * 1";

// The starts_on map as the file writes it: only the parts that are set, and no key at all when none is.
function written(on: StartsOn): Record<string, unknown> | undefined {
  const map: Record<string, unknown> = {};
  if (on.label !== "") map['label'] = on.label;
  if (on.schedule !== "") map['schedule'] = on.schedule;
  if (on.schedule !== "" && on.repos.length > 0) map['repos'] = on.repos;
  if (on.manual) map['manual'] = true;
  return Object.keys(map).length === 0 ? undefined : map;
}

/** The field that sets the issue label; it sets it on Enter or blur, and never to a blank one. */
function LabelAdd({ index, onAdd }: { index: number; onAdd: (label: string) => void }) {
  const [text, setText] = useState("");
  const commit = () => {
    const label = text.trim();
    if (label !== "") onAdd(label);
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

type Row = "issue" | "schedule" | "manual";

interface Props {
  startsOn: unknown;
  /** The station's starts_on problems; one with a label flags that label's chip. */
  problems: DraftProblem[];
  onChange: (patch: StationPatch) => void;
}

/** The STARTS ON list of a station: a row each for its label, its schedule and manual, then buttons to add the others. */
export function StationStartsOn({ startsOn, problems, onChange }: Props) {
  const on = startsOnOf({ starts_on: startsOn });
  // An issue row waits here for its label, since starts_on cannot hold an empty one.
  const [labelPending, setLabelPending] = useState(false);
  const set = (patch: Partial<StartsOn>) => onChange({ starts_on: written({ ...on, ...patch }) });
  const rows: Row[] = [
    ...(on.label !== "" || labelPending ? ["issue" as const] : []),
    ...(on.schedule !== "" ? ["schedule" as const] : []),
    ...(on.manual ? ["manual" as const] : []),
  ];
  const remove: Record<Row, () => void> = {
    issue: () => {
      setLabelPending(false);
      if (on.label !== "") set({ label: "" });
    },
    schedule: () => set({ schedule: "", repos: [] }),
    manual: () => set({ manual: false }),
  };
  const flags = problems.filter((p) => p.label !== undefined && p.label === on.label);
  return (
    <div className="fe-starts" data-testid="fe-starts-on">
      <div className="fe-key">starts_on</div>
      {rows.length === 0 && <div className="fe-tnote none">Nothing starts work here; work comes from other stations.</div>}
      {rows.map((row, index) => (
        <div key={row}>
          <div className="fe-trig" data-testid={`fe-trigger-${index}`}>
            <span className="fe-tk">{row}</span>
            {row === "issue" &&
              (on.label === "" ? (
                <LabelAdd
                  index={index}
                  onAdd={(label) => {
                    setLabelPending(false);
                    set({ label });
                  }}
                />
              ) : (
                <span className={flags.length > 0 ? "fe-chip bad" : "fe-chip"} data-testid={`fe-label-${index}-${on.label}`} title={flags[0]?.message}>
                  {cleanText(on.label)}
                  <button type="button" className="fe-chip-x" data-testid={`fe-label-remove-${index}-${on.label}`} title="Remove" onClick={remove.issue}>
                    ×
                  </button>
                </span>
              ))}
            {row === "schedule" && (
              <input
                className="fe-input fe-cron"
                data-testid={`fe-cron-${index}`}
                value={on.schedule}
                spellCheck={false}
                autoComplete="off"
                onChange={(e) => set({ schedule: e.target.value })}
              />
            )}
            {row === "manual" && <span className="fe-tnote">Run on the floor</span>}
            <button type="button" className="fe-x" data-testid={`fe-trigger-remove-${index}`} title="Remove" onClick={remove[row]}>
              ×
            </button>
          </div>
          {row === "issue" && flags.length > 0 && (
            <div className="fe-trig-msg error" data-testid={`fe-msg-label-${on.label}`}>
              {flags[0]!.message}
            </div>
          )}
        </div>
      ))}
      <div className="fe-trig-adds">
        {!rows.includes("issue") && (
          <button type="button" className="fe-link" data-testid="fe-add-issue" onClick={() => setLabelPending(true)}>
            + issue label
          </button>
        )}
        {!rows.includes("schedule") && (
          <button type="button" className="fe-link" data-testid="fe-add-schedule" onClick={() => set({ schedule: NEW_SCHEDULE })}>
            + schedule
          </button>
        )}
        {!rows.includes("manual") && (
          <button type="button" className="fe-link" data-testid="fe-add-manual" onClick={() => set({ manual: true })}>
            + manual
          </button>
        )}
      </div>
    </div>
  );
}
