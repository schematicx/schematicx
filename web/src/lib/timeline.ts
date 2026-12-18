import type { AgentStatus, AgentSummary, WorkItemDetail } from "../data/types";
import { agentLabel, agentParam, parentLabel } from "./agents";

/** How many visits the Timeline shows before it folds the older ones into "N more visits". */
export const TIMELINE_FOLD_LIMIT = 6;

export type TimelineRow =
  | {
      kind: "visit";
      key: string;
      href: string;
      when: string;
      name: string;
      status: AgentStatus;
      duration: string;
      /** True for a spawned agent's row, shown indented under its spawner. */
      spawn: boolean;
      /** "← <spawner>" on a spawned agent's row. */
      parent?: string;
    }
  | { kind: "done"; key: "done"; when: string };

export interface Timeline {
  /** Oldest first. */
  rows: TimelineRow[];
  /** The number of visits, folded ones included. */
  visits: number;
  /** Older visits left out of `rows`; 0 when unfolded or within the fold limit. */
  folded: number;
}

/**
 * The work item's current agent: its last on the main line, spawned agents aside, or one standing in for it at its
 * station before the server lists any.
 */
export function currentAgent(item: WorkItemDetail): AgentSummary {
  return (
    item.agents.findLast((agent) => !agent.parent) ?? {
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

/** The address of the agent's chat on the work item's page; `origin` holds the segments naming where it was opened from. */
export function agentHref(item: WorkItemDetail, agent: AgentSummary, origin = ""): string {
  return `#work-item/${item.id}/agent=${agentParam(agentsOf(item), agent)}${origin}`;
}

const isAgent = (agent: AgentSummary, key: { station: string; number: number }) =>
  agent.station === key.station && agent.number === key.number;

// Each agent followed by the agents it spawned, so a spawn sits under its spawner whenever it started.
function spawnerOrder(agents: AgentSummary[]): AgentSummary[] {
  const ordered: AgentSummary[] = [];
  const place = (agent: AgentSummary) => {
    if (ordered.includes(agent)) return;
    ordered.push(agent);
    agents.filter((a) => a.parent && isAgent(agent, a.parent)).forEach(place);
  };
  agents.filter((a) => !a.parent || !agents.some((b) => isAgent(b, a.parent!))).forEach(place);
  return ordered;
}

/** The work item's Timeline: one row per station visit, oldest first, then a Done row once the work item is done. */
export function timelineOf(item: WorkItemDetail, { unfolded = false, origin = "" } = {}): Timeline {
  const agents = agentsOf(item);
  const folded = unfolded || agents.length <= TIMELINE_FOLD_LIMIT ? 0 : agents.length - TIMELINE_FOLD_LIMIT;
  const rows: TimelineRow[] = spawnerOrder(agents)
    .slice(folded)
    .map((agent) => {
      const row: TimelineRow = {
        kind: "visit",
        key: `${agent.station}-${agent.number}`,
        href: agentHref(item, agent, origin),
        when: agent.startTime,
        name: agentLabel(agents, agent),
        status: agent.status,
        duration: agent.duration,
        spawn: agent.parent !== undefined,
      };
      const parent = parentLabel(agents, agent);
      if (parent !== undefined) row.parent = parent;
      return row;
    });
  // A lone visit's own done row already ends the Timeline, as the design's single-agent states show.
  if (item.status === "done" && agents.length > 1) {
    rows.push({ kind: "done", key: "done", when: currentAgent(item).endTime ?? "" });
  }
  return { rows, visits: agents.length, folded };
}
