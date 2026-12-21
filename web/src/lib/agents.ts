import type { AgentSummary, WorkItemDetail } from "../data/types";
import type { AgentState, AgentView, StationInfo, WorkItem } from "../issueTypes";
import { cleanText } from "./text";

type AgentKey = Pick<AgentSummary, "station" | "number">;

const atStation = <A extends AgentKey>(agents: readonly A[], station: string) => agents.filter((a) => a.station === station);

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

type SpawnKey = AgentKey & Pick<AgentSummary, "parent" | "title">;

/** How a Timeline row names the agent: "<Station> · <title>" for a spawned agent, its agentName otherwise. */
export function agentLabel(agents: readonly AgentKey[], agent: SpawnKey): string {
  return agent.parent && agent.title ? `${stationTitle(agent.station)} · ${agent.title}` : agentName(agents, agent);
}

/** "← <spawner's name>" for a spawned agent, undefined for an agent on the main line. */
export function parentLabel(agents: readonly AgentKey[], agent: SpawnKey): string | undefined {
  return agent.parent && `← ${agentName(agents, agent.parent)}`;
}

/** The agent's part of a chat address: "review" when its station has one agent, else "review-1", "review-2". */
export function agentParam(agents: readonly AgentKey[], agent: AgentKey): string {
  const station = agent.station.toLowerCase();
  return atStation(agents, agent.station).length > 1 ? `${station}-${agent.number}` : station;
}

/**
 * The work item's newest agent on the main line, or, for a work item without agents yet, its agent 1 at its current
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

/** Whether `agent` is the work item's newest main-line agent, the only one Retry restarts. */
export function isCurrentAgent(item: WorkItemDetail, agent: AgentKey): boolean {
  const current = currentAgent(item);
  return current.station === agent.station && current.number === agent.number;
}

/** The address of the agent's own page, as the old client names it; `origin` holds the segments naming where it was opened from. */
export function agentPageHref(itemId: string, agent: AgentKey, origin = ""): string {
  return `#work-item/${encodeURIComponent(itemId)}/agent/${encodeURIComponent(agent.station)}/${agent.number}${origin}`;
}

/** The address of the agent's chat on the work item's page; `origin` holds the segments naming where it was opened from. */
export function agentHref(item: WorkItemDetail, agent: AgentSummary, origin = ""): string {
  const agents = item.agents.length > 0 ? item.agents : [currentAgent(item)];
  return `#work-item/${item.id}/agent=${agentParam(agents, agent)}${origin}`;
}

/** The agent an address's `agent=` names (see agentParam), or undefined when it names none. */
export function findAgent<A extends AgentKey>(agents: readonly A[], param: string): A | undefined {
  return agents.find((agent) => agentParam(agents, agent) === param);
}

/**
 * The agent a chat address's `agent=` opens: "<station>" for the newest agent at that station, "<station>-<k>" for its
 * agent k, or undefined when there is none.
 */
export function chatAgent<A extends AgentKey>(agents: readonly A[], param: string): A | undefined {
  const found = findAgent(agents, param);
  if (found) return found;
  const numbered = /^(.+)-(\d+)$/.exec(param);
  if (numbered) {
    const [, station, number] = numbered;
    const agent = agents.find((a) => a.station.toLowerCase() === station && a.number === Number(number));
    if (agent) return agent;
  }
  return agents.findLast((a) => a.station.toLowerCase() === param);
}

/** Another agent of the same station, for a link beside the path: the newest, or the one before it on the newest's page. */
export function otherAgent<A extends AgentKey>(agents: readonly A[], agent: AgentKey): A | undefined {
  const station = atStation(agents, agent.station).toSorted((a, b) => a.number - b.number);
  if (station.length < 2) return undefined;
  const newest = station.at(-1);
  return newest?.number === agent.number ? station.at(-2) : newest;
}

/** The agent whose handoff `agent` started from: the latest done agent before it, as the engine picks it. */
export function handedFrom<A extends AgentKey & Pick<AgentSummary, "status">>(agents: readonly A[], agent: A): A | undefined {
  return agents.slice(0, agents.indexOf(agent)).findLast((a) => a.status === "done");
}

/** An Issues page work item's agents at the station by number; one without `agents` gives its one session as agent 1. */
export function stationAgents(workItem: WorkItem, station: string): AgentView[] {
  const listed = workItem.agents.filter((agent) => agent.station === station);
  if (listed.length > 0) return listed.toSorted((a, b) => a.number - b.number);
  const view = workItem.stations[station];
  if (view?.session === undefined) return [];
  return [{ station, number: 1, session: view.session, state: view.state, startedAt: view.startedAt ?? 0 }];
}

/** Agent `number` of an Issues page work item's station, or its newest when `number` is null; undefined when none. */
export function workItemAgent(workItem: WorkItem, station: string, number: number | null): AgentView | undefined {
  const agents = stationAgents(workItem, station);
  return number === null ? agents.at(-1) : agents.find((agent) => agent.number === number);
}

/**
 * How an agent of an Issues page work item is named: `title` alone when its station has one own agent, `Review (2)`
 * when it has two or more. Spawned agents do not count.
 */
export function ownAgentName(workItem: WorkItem, station: string, title: string, number: number): string {
  const own = stationAgents(workItem, station).filter((agent) => agent.parent === undefined);
  return own.length > 1 ? `${title} (${number})` : title;
}

/**
 * The newest own agent of an Issues page work item's current station, as list lines name it: the station title, or
 * `Review (2)` when the station has two or more own agents. Spawned agents do not count.
 */
export function currentAgentLabel(workItem: WorkItem): string {
  const title = cleanText(workItem.currentTitle);
  const own = workItem.agents.filter((agent) => agent.station === workItem.currentStation && agent.parent === undefined);
  const newest = own.toSorted((a, b) => a.number - b.number).at(-1);
  if (newest === undefined) return title;
  return own.length > 1 ? `${title} (${newest.number})` : title;
}

/** A station's title by its name among `stations`, or the name itself when no station carries it. */
export const stationTitleIn = (stations: StationInfo[]) => (name: string) => stations.find((s) => s.name === name)?.title ?? name;

/**
 * How any agent of an Issues page work item is named, with `titleOf` giving a station's title: a spawned agent as
 * `<station title> · <task>`, an own agent as `ownAgentName` does.
 */
export function workItemAgentLabel(workItem: WorkItem, agent: AgentView, titleOf: (station: string) => string): string {
  const title = cleanText(titleOf(agent.station));
  if (agent.parent === undefined) return ownAgentName(workItem, agent.station, title, agent.number);
  return agent.title === undefined ? title : `${title} · ${cleanText(agent.title)}`;
}

/** The label of the agent that spawned `agent`; undefined for an own agent or a parent the work item does not list. */
export function workItemParentLabel(workItem: WorkItem, agent: AgentView, titleOf: (station: string) => string): string | undefined {
  if (agent.parent === undefined) return undefined;
  const parent = workItemAgent(workItem, agent.parent.station, agent.parent.number);
  return parent === undefined ? undefined : workItemAgentLabel(workItem, parent, titleOf);
}

const STATE_WORDS: Record<AgentState, string> = { running: "running", done: "finished", failed: "failed", waiting: "waiting for you", queued: "queued" };

/** An agent's state as its page's head line reads it. */
export const agentStateWord = (state: AgentState) => STATE_WORDS[state];
