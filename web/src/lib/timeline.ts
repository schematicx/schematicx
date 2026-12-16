import type { AgentSummary, WorkItemDetail, WorkItemStatus } from "../data/types";
import { agentName, agentParam } from "./agents";

/** How many visits the Timeline shows before it folds the older ones into "N more visits". */
export const TIMELINE_FOLD_LIMIT = 6;

export type TimelineRow =
  | { kind: "visit"; key: string; href: string; when: string; name: string; status: WorkItemStatus; duration: string }
  | { kind: "done"; key: "done"; when: string };

export interface Timeline {
  /** Oldest first. */
  rows: TimelineRow[];
  /** The number of visits, folded ones included. */
  visits: number;
  /** Older visits left out of `rows`; 0 when unfolded or within the fold limit. */
  folded: number;
}

/** The work item's current agent: its last, or one standing in for it at its station before the server lists any. */
export function currentAgent(item: WorkItemDetail): AgentSummary {
  return (
    item.agents.at(-1) ?? {
      station: item.station,
      number: 1,
      status: item.status,
      startTime: item.startTime,
      duration: item.duration,
    }
  );
}

function agentsOf(item: WorkItemDetail): AgentSummary[] {
  return item.agents.length > 0 ? item.agents : [currentAgent(item)];
}

/** The address of the agent's chat on the work item's page. */
export function agentHref(item: WorkItemDetail, agent: AgentSummary): string {
  return `#work-item/${item.id}/agent=${agentParam(agentsOf(item), agent)}`;
}

/** The work item's Timeline: one row per station visit, oldest first, then a Done row once the work item is done. */
export function timelineOf(item: WorkItemDetail, { unfolded = false } = {}): Timeline {
  const agents = agentsOf(item);
  const folded = unfolded || agents.length <= TIMELINE_FOLD_LIMIT ? 0 : agents.length - TIMELINE_FOLD_LIMIT;
  const rows: TimelineRow[] = agents.slice(folded).map((agent) => ({
    kind: "visit",
    key: `${agent.station}-${agent.number}`,
    href: agentHref(item, agent),
    when: agent.startTime,
    name: agentName(agents, agent),
    status: agent.status,
    duration: agent.duration,
  }));
  // A lone visit's own done row already ends the Timeline, as the design's single-agent states show.
  if (item.status === "done" && agents.length > 1) {
    rows.push({ kind: "done", key: "done", when: currentAgent(item).endTime ?? "" });
  }
  return { rows, visits: agents.length, folded };
}
