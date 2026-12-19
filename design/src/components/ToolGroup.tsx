import { useRef } from "react";
import { doingLabel, formatDuration, toolSummary, type Entry } from "../lib/chat";
import { Presence } from "./Presence";

const MIN_DURATION_MS = 1000;

type Group = Extract<Entry, { kind: "tools" }>;

interface Props {
  group: Group;
  open: boolean;
  onToggle: () => void;
}

function headline(group: Group): string {
  if (group.state === "stopped") return `Stopped: ${group.reason ?? "the run failed"}`;
  const last = group.steps[group.steps.length - 1];
  if (group.state === "running") return last ? doingLabel(last) : "Thinking";
  return toolSummary(group.steps);
}

function meta(group: Group): string {
  const steps = `${group.steps.length} ${group.steps.length === 1 ? "step" : "steps"}`;
  if (group.state === "running") return steps;
  const took = group.endedAt - group.startedAt;
  return group.startedAt > 0 && took > 0 ? formatDuration(Math.max(MIN_DURATION_MS, took)) : steps;
}

export function ToolGroup({ group, open, onToggle }: Props) {
  const mounted = useRef(group.steps.length);
  const running = group.state === "running";
  return (
    <div className={`tools ${group.state}`}>
      <button type="button" className="tools-head" aria-expanded={open} onClick={onToggle}>
        {running ? (
          <Presence label={headline(group)} mode="ring" pulse={group.steps.length} />
        ) : (
          <span className="presence">
            <span className={`pdot ${group.state === "stopped" ? "failed" : "done"}`} />
            <span className="plabel">{headline(group)}</span>
          </span>
        )}
        <span className="tools-meta">{meta(group)}</span>
        <span className="chev" aria-hidden="true">
          ›
        </span>
      </button>
      <div className={`tools-body${open ? " open" : ""}`}>
        <div className="tools-inner" inert={!open}>
          <div className="tools-list">
            {group.steps.map((step, i) => (
              <div className={`tools-line${i >= mounted.current ? " row-in" : ""}`} key={i}>
                <span className="tools-verb">{step.verb}</span>
                <span className="tools-target">{step.target}</span>
                <span className={`tools-result${step.failed ? " failed" : ""}`}>{step.result ?? (running && step.id !== undefined ? "…" : "")}</span>
              </div>
            ))}
          </div>
        </div>
      </div>
    </div>
  );
}
