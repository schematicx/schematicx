import { Fragment, useEffect, useRef, type ReactNode } from "react";
import type { AgentView, StationInfo, WorkItem } from "../issueTypes";
import { workItemAgentLabel as agentLabel, agentStateWord, stationTitleIn as stationTitle } from "../lib/agents";
import { sourceLine } from "../lib/sourceLine";
import { cleanText } from "../lib/text";
import { LayersIcon } from "./LayersIcon";
import { WorkItemNumber } from "./WorkItemNumber";
import { TrackerLinks } from "./TrackerLinks";

interface Props {
  /** Shown before the title; the expand-sidebar button while the sidebar is hidden. */
  leading?: ReactNode;
  workItem: WorkItem;
  stations: StationInfo[];
  /** The agent whose page this is; absent on the work item's overview. */
  agent?: AgentView | undefined;
  /** Each new value focuses the page title once. The mount value counts as handled. */
  focusTitle?: number;
  /** The work item's own floor; with onFloor, its button shows on the right of the title row on the overview. */
  floor?: { key: string; name: string } | undefined;
  onFloor?: (key: string) => void;
}

interface FloorButton {
  key: string;
  name: string;
  open: (key: string) => void;
}

function OverviewHead({ workItem, stations, floor }: { workItem: WorkItem; stations: StationInfo[]; floor: FloorButton | null }) {
  const source = sourceLine(workItem, stations);
  const title = cleanText(workItem.title);
  return (
    <>
      <h2 className="ticket-head-title" tabIndex={-1} title={title}>
        <WorkItemNumber workItemRef={workItem.ref} className="ticket-num" />
        {title}
      </h2>
      <div className="ticket-head-side">
        <TrackerLinks links={workItem.links} className="ticket-links" />
        {workItem.startedBy && <span className="ticket-started-by">{`started by ${cleanText(workItem.startedBy)}`}</span>}
        {floor && (
          <button type="button" className="ticket-floor" data-testid="ticket-floor" aria-label={`Go to ${floor.name} floor`} onClick={() => floor.open(floor.key)}>
            <LayersIcon size={14} />
            <span className="ticket-floor-name">{floor.name}</span>
          </button>
        )}
      </div>
      <div className="ticket-source" data-testid="ticket-source">
        <span className="src-key">{source.key}</span>
        {source.parts.map((part) => (
          <Fragment key={part}>
            <span className="src-dot"> · </span>
            <span>{part}</span>
          </Fragment>
        ))}
      </div>
    </>
  );
}

function AgentHead({ workItem, stations, agent }: { workItem: WorkItem; stations: StationInfo[]; agent: AgentView }) {
  return (
    <>
      <h2 className="agent-head-title" data-testid="agent-title" tabIndex={-1}>
        {agentLabel(workItem, agent, stationTitle(stations))}
      </h2>
      <div className="agent-head-sub" data-testid="agent-sub">
        <span>{workItem.ref}</span>
        <span className="src-dot"> · </span>
        {agent.provider === "codex" && (
          <>
            <span>Codex</span>
            <span className="src-dot"> · </span>
          </>
        )}
        <span>{agentStateWord(agent.state)}</span>
      </div>
    </>
  );
}

export function WorkItemHeader({ leading, workItem, stations, agent, focusTitle = 0, floor, onFloor }: Props) {
  const header = useRef<HTMLElement>(null);
  const handledFocus = useRef(focusTitle);
  const floorButton: FloorButton | null = floor && onFloor ? { key: floor.key, name: cleanText(floor.name), open: onFloor } : null;
  // A passive effect runs after every layout effect, so it wins over ChatView focusing its Reply box on mount.
  useEffect(() => {
    if (handledFocus.current === focusTitle) return;
    handledFocus.current = focusTitle;
    header.current?.querySelector<HTMLElement>(".ticket-head-title, .agent-head-title")?.focus();
  }, [focusTitle]);

  return (
    <header ref={header} className="ticket-header">
      {leading}
      {agent ? <AgentHead workItem={workItem} stations={stations} agent={agent} /> : <OverviewHead workItem={workItem} stations={stations} floor={floorButton} />}
    </header>
  );
}
