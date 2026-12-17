import { useState } from "react";
import type { ShownProblem } from "../lib/dryRun";

export type StationPatch = Record<string, unknown>;

const isMap = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);

interface StartsOn {
  label: string;
  schedule: string;
  repos: string[];
  manual: boolean;
}

function startsOnOf(value: unknown): StartsOn {
  const on = isMap(value) ? value : {};
  return {
    label: typeof on.label === "string" ? on.label : "",
    schedule: typeof on.schedule === "string" ? on.schedule : "",
    repos: Array.isArray(on.repos) ? on.repos.filter((r): r is string => typeof r === "string") : [],
    manual: on.manual === true,
  };
}

// The starts_on map as the file writes it: only the parts that are set, and no key at all when none is.
function written(on: StartsOn): Record<string, unknown> | undefined {
  const map: Record<string, unknown> = {};
  if (on.label !== "") map.label = on.label;
  if (on.schedule !== "") map.schedule = on.schedule;
  if (on.repos.length > 0) map.repos = on.repos;
  if (on.manual) map.manual = true;
  return Object.keys(map).length === 0 ? undefined : map;
}

interface ChipAddProps {
  id: string;
  items: string[];
  placeholder: string;
  /** The only names it adds, offered as suggestions; any name when absent. */
  allowed?: string[];
  onAdd: (item: string) => void;
}

/** The field that adds a name to a list; it adds on Enter or blur, and never a name the list has. */
function ChipAdd({ id, items, placeholder, allowed, onAdd }: ChipAddProps) {
  const [text, setText] = useState("");
  const commit = () => {
    const item = text.trim();
    if (item !== "" && !items.includes(item) && (allowed === undefined || allowed.includes(item))) onAdd(item);
    setText("");
  };
  return (
    <>
    <input
      className="fe-chip-add"
      data-testid={`${id}-add`}
      value={text}
      placeholder={placeholder}
      size={8}
      spellCheck={false}
      autoComplete="off"
      onChange={(e) => setText(e.target.value)}
      onKeyDown={(e) => {
        if (e.key === "Enter") commit();
      }}
      onBlur={commit}
      list={allowed === undefined ? undefined : `${id}-options`}
    />
    {allowed !== undefined && (
      <datalist id={`${id}-options`}>
        {allowed.filter((a) => !items.includes(a)).map((a) => (
          <option key={a} value={a} />
        ))}
      </datalist>
    )}
    </>
  );
}

/** A list of names as removable chips, then a field that adds one, of `allowed` when it is given. */
export function Chips({ id, items, add, allowed, onChange }: { id: string; items: string[]; add: string; allowed?: string[]; onChange: (items: string[]) => void }) {
  return (
    <span className="fe-chips" data-testid={id}>
      {items.map((item) => (
        <span key={item} className="fe-chip" data-testid={`${id}-${item}`}>
          {item}
          <button type="button" className="fe-chip-x" data-testid={`${id}-remove-${item}`} title="Remove" onClick={() => onChange(items.filter((i) => i !== item))}>
            ×
          </button>
        </span>
      ))}
      <ChipAdd id={id} items={items} placeholder={add} allowed={allowed} onAdd={(item) => onChange([...items, item])} />
    </span>
  );
}

interface Props {
  startsOn: unknown;
  /** The station's starts_on problems; one with a label flags the label field. */
  problems: ShownProblem[];
  onChange: (patch: StationPatch) => void;
}

/** The station's starts_on: one label, a schedule with its repos, and the manual switch, the three ways work starts here. */
export function StationStartsOn({ startsOn, problems, onChange }: Props) {
  const on = startsOnOf(startsOn);
  const set = (patch: Partial<StartsOn>) => onChange({ starts_on: written({ ...on, ...patch }) });
  const labelProblems = problems.filter((p) => p.label !== undefined);
  const flagged = labelProblems.some((p) => p.label === on.label.trim());
  return (
    <div className="fe-starts" data-testid="fe-starts-on">
      <div className="fe-key">starts_on</div>
      <div className="fe-row">
        <span className="fe-key">label</span>
        <span className="fe-val">
          <input
            className={flagged ? "fe-input bad" : "fe-input"}
            data-testid="fe-starts-label"
            value={on.label}
            placeholder="—"
            spellCheck={false}
            autoComplete="off"
            onChange={(e) => set({ label: e.target.value })}
          />
        </span>
      </div>
      {labelProblems.map((p) => (
        <div key={p.label} className="fe-trig-msg error" data-testid={`fe-msg-label-${p.label}`}>
          {p.message}
        </div>
      ))}
      <div className="fe-row">
        <span className="fe-key">schedule</span>
        <span className="fe-val">
          <input
            className="fe-input"
            data-testid="fe-starts-schedule"
            value={on.schedule}
            placeholder="cron or @daily"
            spellCheck={false}
            autoComplete="off"
            onChange={(e) => set({ schedule: e.target.value })}
          />
        </span>
      </div>
      <div className="fe-row">
        <span className="fe-key">repos</span>
        <span className="fe-val">
          <Chips id="fe-starts-repos" items={on.repos} add="+ repo" onChange={(repos) => set({ repos })} />
        </span>
      </div>
      {on.repos.length === 0 && <div className="fe-tnote none">Every repo, when there is a schedule.</div>}
      <div className="fe-row">
        <span className="fe-key">manual</span>
        <span className="fe-val">
          <label className={on.manual ? "fe-switch on" : "fe-switch"}>
            <input type="checkbox" className="fe-native" data-testid="fe-starts-manual" checked={on.manual} onChange={(e) => set({ manual: e.target.checked })} />
            <span className="fe-switch-track" />
            Run on the page
          </label>
        </span>
      </div>
    </div>
  );
}
