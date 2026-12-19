import type { AgentState, AgentView, StationInfo, WorkItem } from "../types";
import { cleanText } from "./text";

/** One agent of a work item: the station it worked at and its number there, counted from 1. */
export interface AgentRef {
  station: string;
  number: number;
}

/** The station's agents by number; a snapshot without `agents` gives the station's one session as agent 1. */
export function stationAgents(workItem: WorkItem, station: string): AgentView[] {
  const listed = workItem.agents.filter((agent) => agent.station === station);
  if (listed.length > 0) return listed.toSorted((a, b) => a.number - b.number);
  const view = workItem.stations[station];
  if (view?.session === undefined) return [];
  return [{ station, number: 1, session: view.session, state: view.state, startedAt: view.startedAt ?? 0 }];
}

/** Agent `number` of the station, or its newest agent when `number` is null; undefined when there is none. */
export function findAgent(workItem: WorkItem, station: string, number: number | null): AgentView | undefined {
  const agents = stationAgents(workItem, station);
  return number === null ? agents.at(-1) : agents.find((agent) => agent.number === number);
}

const ownAgents = (workItem: WorkItem, station: string) => stationAgents(workItem, station).filter((agent) => agent.parent === undefined);

/**
 * How an agent of the work item's own route is named: the station title alone when the station has one such agent,
 * `Review (2)` when it has two or more. Spawned agents do not count.
 */
export function agentName(workItem: WorkItem, station: string, title: string, number: number): string {
  return ownAgents(workItem, station).length > 1 ? `${title} (${number})` : title;
}

/** A station's title by its name, or the name itself when no station carries it. */
export const stationTitle = (stations: StationInfo[]) => (name: string) => stations.find((s) => s.name === name)?.title ?? name;

/**
 * How any agent is named, with `titleOf` giving a station's title: a spawned agent as `<station title> · <task>`, an own
 * agent as `agentName` does.
 */
export function agentLabel(workItem: WorkItem, agent: AgentView, titleOf: (station: string) => string): string {
  const title = cleanText(titleOf(agent.station));
  if (agent.parent === undefined) return agentName(workItem, agent.station, title, agent.number);
  return agent.title === undefined ? title : `${title} · ${cleanText(agent.title)}`;
}

/** The label of the agent that spawned `agent`; undefined for an own agent or a parent the snapshot does not list. */
export function parentLabel(workItem: WorkItem, agent: AgentView, titleOf: (station: string) => string): string | undefined {
  if (agent.parent === undefined) return undefined;
  const parent = findAgent(workItem, agent.parent.station, agent.parent.number);
  return parent === undefined ? undefined : agentLabel(workItem, parent, titleOf);
}

/** The newest agent of the work item's current station, as list lines name it; the station title when it has none. */
export function currentAgentLabel(workItem: WorkItem): string {
  const title = cleanText(workItem.currentTitle);
  const agent = ownAgents(workItem, workItem.currentStation).at(-1);
  return agent === undefined ? title : agentName(workItem, workItem.currentStation, title, agent.number);
}

/** An agent's key, `<station>/<number>`, under which its draft and chat state are kept. */
export const agentKey = (agent: AgentRef) => `${agent.station}/${agent.number}`;

/** The station's agent the crumb bar links to: from the newest, the one before it; from an earlier one, the newest. */
export function otherAgent(workItem: WorkItem, agent: AgentRef): AgentView | undefined {
  const agents = stationAgents(workItem, agent.station);
  if (agents.length < 2) return undefined;
  const newest = agents.at(-1);
  return newest?.number === agent.number ? agents.at(-2) : newest;
}

const STATE_WORDS: Record<AgentState, string> = { running: "running", done: "finished", failed: "failed", waiting: "waiting for you", queued: "queued" };

/** An agent's state as its page's head line reads it. */
export const agentStateWord = (state: AgentState) => STATE_WORDS[state];
