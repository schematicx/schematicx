import type { AgentSummary } from "../data/types";

type AgentKey = Pick<AgentSummary, "station" | "number">;

const atStation = (agents: readonly AgentKey[], station: string) => agents.filter((a) => a.station === station);

/** How the agent is named everywhere: "Review" when its station has one agent, else "Review (1)", "Review (2)". */
export function agentName(agents: readonly AgentKey[], agent: AgentKey): string {
  return atStation(agents, agent.station).length > 1 ? `${agent.station} (${agent.number})` : agent.station;
}

/** The agent's part of a chat address: "review" when its station has one agent, else "review-1", "review-2". */
export function agentParam(agents: readonly AgentKey[], agent: AgentKey): string {
  const station = agent.station.toLowerCase();
  return atStation(agents, agent.station).length > 1 ? `${station}-${agent.number}` : station;
}

/** The agent an address's `agent=` names (see agentParam), or undefined when it names none. */
export function findAgent<A extends AgentKey>(agents: readonly A[], param: string): A | undefined {
  return agents.find((agent) => agentParam(agents, agent) === param);
}

