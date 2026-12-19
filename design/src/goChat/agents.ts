import type { AgentSummary } from "./types";

type AgentKey = Pick<AgentSummary, "station" | "number">;

const atStation = (agents: readonly AgentKey[], station: string) => agents.filter((a) => a.station === station);

/** A station key as people read it, as the engine names it: "code_review" reads "Code review". */
export function stationTitle(station: string): string {
  const spaced = station.replaceAll("_", " ");
  return spaced.charAt(0).toUpperCase() + spaced.slice(1);
}

/** How the agent is named everywhere: "Review" when its station has one agent, else "Review (1)", "Review (2)". */
export function agentName(agents: readonly AgentKey[], agent: AgentKey): string {
  const title = stationTitle(agent.station);
  return atStation(agents, agent.station).length > 1 ? `${title} (${agent.number})` : title;
}

/** The agent's part of a chat address: "review" when its station has one agent, else "review-1", "review-2". */
export function agentParam(agents: readonly AgentKey[], agent: AgentKey): string {
  const station = agent.station.toLowerCase();
  return atStation(agents, agent.station).length > 1 ? `${station}-${agent.number}` : station;
}

/** The agent whose handoff `agent` started from: the latest done agent before it, as the engine picks it. */
export function handedFrom<A extends AgentKey & Pick<AgentSummary, "status">>(agents: readonly A[], agent: A): A | undefined {
  return agents.slice(0, agents.indexOf(agent)).findLast((a) => a.status === "done");
}
