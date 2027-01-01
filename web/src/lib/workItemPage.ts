import type { AgentView, StationInfo, StationView, SubIssueLink, WorkItem } from "../issueTypes";
import type { AgentWire, FactoryWire, RunEntryWire, WorkItemDetailResponse } from "../types";
import { stationTitle } from "./agents";
import { issueLinks, pullRequestLinks, stationsOf, statusOf, workItemStatus } from "./issueItems";
import { issueUrl } from "./text";

/** A work item as the old work item page draws it, with its factory's stations. */
export interface PageWorkItem {
  workItem: WorkItem;
  stations: StationInfo[];
}

// Go names no chat session; the old page only asks whether a station has one, so each agent's key stands in.
const sessionOf = (agent: Pick<AgentWire, "station" | "number">) => `${agent.station}/${agent.number}`;

function toAgentView(wire: AgentWire): AgentView {
  const agent: AgentView = {
    station: wire.station,
    number: wire.number,
    session: sessionOf(wire),
    state: wire.status,
    startedAt: Date.parse(wire.startedAt),
    provider: wire.provider,
  };
  if (wire.endedAt !== undefined) agent.finishedAt = Date.parse(wire.endedAt);
  if (wire.short !== undefined) agent.short = wire.short;
  if (wire.parent !== undefined) agent.parent = { station: wire.parent.station, number: wire.parent.number };
  if (wire.title !== undefined) agent.title = wire.title;
  return agent;
}

// Each station as its latest started agent left it; a queued spawn has not touched its station yet.
function stationViews(agents: AgentView[]): Record<string, StationView> {
  const views: Record<string, StationView> = {};
  for (const agent of agents.toSorted((a, b) => a.startedAt - b.startedAt)) {
    if (agent.state === "queued") continue;
    views[agent.station] = { state: agent.state, session: agent.session, startedAt: agent.startedAt };
  }
  return views;
}

// Go reports an agent that waits on its spawns as waiting; the old page has it running with the spawns open.
function spawnerRuns(wire: WorkItemDetailResponse, agents: AgentView[]): AgentView[] {
  if (wire.waitingOnSpawns === 0) return agents;
  const spawner = agents.findLast((agent) => agent.station === wire.station && agent.parent === undefined);
  return agents.map((agent) => (agent === spawner && agent.state === "waiting" ? { ...agent, state: "running" } : agent));
}

function openSpawnStations(agents: AgentView[], spawner: AgentView | undefined): string[] {
  if (spawner === undefined) return [];
  return agents
    .filter((agent) => agent.parent?.station === spawner.station && agent.parent.number === spawner.number)
    .filter((agent) => agent.state !== "done" && agent.state !== "failed")
    .map((agent) => agent.station);
}

const SUBISSUE_DONE: ReadonlySet<string> = new Set(["merged", "skipped"]);

// The run's sub-issue entries, one row per sub-issue in the order first named, at its latest action. An issue whose
// latest action is unlinked is no sub-issue on GitHub, so it is left out.
function subIssuesOf(repo: string, entries: RunEntryWire[]): SubIssueLink[] {
  const byNumber = new Map<number, SubIssueLink | null>();
  for (const entry of entries) {
    if (entry.kind !== "subissue") continue;
    // An empty url is no link: the page opens a sub-issue only through safeIssueUrl.
    const url = entry.key !== undefined ? (entry.url ?? "") : (issueUrl({ repo, number: entry.number }) ?? "");
    const link: SubIssueLink = { number: entry.number, title: entry.title, url, done: SUBISSUE_DONE.has(entry.action) };
    if (entry.key !== undefined) link.key = entry.key;
    byNumber.set(entry.number, entry.action === "unlinked" ? null : link);
  }
  return [...byNumber.values()].filter((link) => link !== null);
}

/** Go's GET /api/work-items/{id} answer, with its factory from GET /api/factories, as the old work item page's work item. */
export function toPageWorkItem(wire: WorkItemDetailResponse, factory: FactoryWire | undefined): PageWorkItem {
  const status = statusOf(wire);
  const agents = spawnerRuns(wire, wire.agents.map(toAgentView));
  const stations = factory ? stationsOf(factory) : [];
  const views = stationViews(agents);
  const heldOnGithub = wire.waitingOn === "github";
  if (heldOnGithub) views[wire.station] = { ...views[wire.station], state: "waiting" };
  const workItem: WorkItem = {
    id: wire.id,
    ref: wire.id,
    links: issueLinks(wire),
    title: wire.title,
    repo: wire.repo,
    route: stations.map((s) => s.name),
    currentStation: wire.station,
    currentTitle: stationTitle(wire.station),
    status: workItemStatus(wire, status),
    since: Date.parse(wire.startedAt),
    stations: views,
    agents,
    pullRequests: pullRequestLinks(wire),
    subIssues: subIssuesOf(wire.repo, wire.run.entries),
  };
  const ran = agents.filter((agent) => agent.parent === undefined && agent.state !== "queued").at(-1);
  const open = views[wire.station]?.session !== undefined ? wire.station : ran?.station;
  if (open !== undefined) workItem.open = open;
  if (wire.issue !== 0) workItem.number = wire.issue;
  if (wire.scheduledBy !== undefined) workItem.startedBy = stationTitle(wire.scheduledBy);
  if (wire.openedBy !== undefined) workItem.openedBy = wire.openedBy;
  if (wire.openedAt !== undefined) workItem.openedAt = Date.parse(wire.openedAt);
  if (status === "needs-input") workItem.waitingOn = wire.waitingOn ?? "person";
  if (wire.waitingFor !== undefined && wire.waitingFor !== "mcp_sign_in") workItem.waitingFor = wire.waitingFor;
  if (wire.waitingPr !== undefined) workItem.waitingPr = wire.waitingPr;
  if (wire.waitingServer !== undefined) workItem.waitingServer = wire.waitingServer;
  if (wire.reviewerSilent !== undefined) workItem.reviewerSilent = wire.reviewerSilent;
  if (wire.askingStation !== undefined) workItem.askingStation = wire.askingStation;
  if (wire.askingAgent !== undefined) workItem.askingAgent = wire.askingAgent;
  if (wire.pr !== undefined) workItem.pr = wire.pr.number;
  if (wire.failReason !== undefined) workItem.failReason = wire.failReason;
  const failedAgent = agents.findLast((agent) => agent.station === wire.station && agent.parent === undefined && agent.state === "failed");
  if (status === "failed" && failedAgent?.finishedAt !== undefined) workItem.failedAt = failedAgent.finishedAt;
  const spawner = agents.findLast((agent) => agent.station === wire.station && agent.parent === undefined);
  const spawnStations = wire.spawnStations ?? (wire.waitingOnSpawns > 0 ? openSpawnStations(agents, spawner) : undefined);
  if (spawnStations !== undefined) workItem.waitingOnSpawns = spawnStations;
  const waitsFor = wire.waitingFor;
  const pageStations = heldOnGithub && waitsFor !== undefined
    ? stations.map((s) => (s.name === wire.station ? { ...s, waitsFor } : s))
    : stations;
  return { workItem, stations: pageStations };
}
