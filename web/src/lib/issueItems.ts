import type { AgentState, AgentView, Factory, FactoryWorkItem, PullRequestLink, Snapshot, StationInfo, WorkItem, WorkItemLink } from "../issueTypes";
import type { FactoryWire, WorkItemWire } from "../types";
import { stationTitle } from "./agents";
import type { IssueFloor } from "./issues";

/** A factory's stations in the old shape: titled from their names, with a chat at agent stations. */
export function stationsOf(factory: FactoryWire): StationInfo[] {
  return factory.stations.map((s) => ({ name: s.name, title: stationTitle(s.name), agent: s.kind === "agent" }));
}

/** Go's factories as the Issues page's floors: key, name, colour and stations, in the server's order. */
export function issueFloors(factories: FactoryWire[]): IssueFloor[] {
  return factories.map((f) => ({ key: f.key, name: f.name, color: f.color, stations: stationsOf(f) }));
}

const AGENT_STATE: Record<WorkItemWire["status"], AgentState> = { running: "running", "needs-input": "waiting", done: "done", failed: "failed" };

// Go's list names only the current agent's number, so the station's earlier agents stand in as done ones; the Issues
// page reads no more of them than their count and numbers.
function currentStationAgents(wire: WorkItemWire, status: WorkItemWire["status"], since: number): AgentView[] {
  const count = wire.agentNumber ?? 0;
  return Array.from({ length: count }, (_, i) => ({
    station: wire.station,
    number: i + 1,
    session: "",
    state: i + 1 === count ? AGENT_STATE[status] : "done",
    startedAt: since,
  }));
}

// An answered question waits only for its agent to resume on the reply, so the work item runs; a spawn's question
// leaves Go's work item running, where the old snapshot had it need input.
export function statusOf(wire: WorkItemWire): WorkItemWire["status"] {
  if (wire.status === "needs-input" && wire.replied === true) return "running";
  if (wire.status === "running" && wire.askingStation !== undefined) return "needs-input";
  return wire.status;
}

// The old snapshot told a spawn's question by its station waiting while the spawner's runs, with the spawned agent
// listed there.
function askingSpawn(wire: WorkItemWire, asking: string, since: number): Pick<WorkItem, "stations" | "agents"> {
  return {
    stations: { [wire.station]: { state: "running" }, [asking]: { state: "waiting" } },
    agents: [
      ...currentStationAgents(wire, "running", since),
      { station: asking, number: 1, session: "", state: "waiting", startedAt: since, parent: { station: wire.station, number: wire.agentNumber ?? 1 } },
    ],
  };
}

/** The work item's GitHub issue as its one link; none for a scheduled work item. */
export function issueLinks(wire: WorkItemWire): WorkItemLink[] {
  if (wire.issue === 0) return [];
  return [{ tracker: "github", key: `${wire.repo}#${wire.issue}`, url: `https://github.com/${wire.repo}/issues/${wire.issue}` }];
}

/** The work item's pull requests, or its one PR without a title when the server lists none. */
export function pullRequestLinks(wire: WorkItemWire): PullRequestLink[] {
  if (wire.pullRequests) {
    return wire.pullRequests.map((pr) => ({
      number: pr.number,
      title: pr.title,
      url: pr.url,
      merged: pr.merged,
      spec: pr.spec,
      additions: pr.additions ?? null,
      deletions: pr.deletions ?? null,
    }));
  }
  return wire.pr ? [{ number: wire.pr.number, title: "", url: wire.pr.url, merged: wire.pr.merged === true, spec: false }] : [];
}

// Go's id is the work item's floor ref (C-42). Go sends no sub-issues or held blockers in its list, so those stay empty.
function toWorkItem(wire: WorkItemWire, factory: FactoryWire | undefined): WorkItem {
  const since = Date.parse(wire.startedAt);
  const status = statusOf(wire);
  const workItem: WorkItem = {
    id: wire.id,
    ref: wire.id,
    links: issueLinks(wire),
    title: wire.title,
    repo: wire.repo,
    route: factory?.stations.map((s) => s.name) ?? [],
    currentStation: wire.station,
    currentTitle: stationTitle(wire.station),
    status,
    since,
    stations: {},
    agents: currentStationAgents(wire, status, since),
    pullRequests: pullRequestLinks(wire),
    subIssues: [],
  };
  if (wire.issue !== 0) workItem.number = wire.issue;
  if (status === "needs-input") workItem.waitingOn = wire.waitingOn ?? "person";
  if (status === "needs-input" && wire.askingStation !== undefined) Object.assign(workItem, askingSpawn(wire, wire.askingStation, since));
  if (wire.waitingFor !== undefined) workItem.waitingFor = wire.waitingFor;
  if (wire.waitingPr !== undefined) workItem.waitingPr = wire.waitingPr;
  if (wire.failReason !== undefined) workItem.failReason = wire.failReason;
  if (wire.spawnStations !== undefined) workItem.waitingOnSpawns = wire.spawnStations;
  return workItem;
}

/**
 * Go's work items as the Issues page lists them, each tagged with its factory as its floor and that floor's stations.
 * A work item whose factory is not among `factories` keeps its key, so it is listed while the Floor menu is All.
 */
export function issueWorkItems(items: WorkItemWire[], factories: FactoryWire[]): FactoryWorkItem[] {
  const byKey = new Map(factories.map((f) => [f.key, f]));
  return items.map((wire) => {
    const factory = byKey.get(wire.factory);
    const row: FactoryWorkItem = { factory: wire.factory, workItem: toWorkItem(wire, factory) };
    if (factory) row.stations = stationsOf(factory);
    return row;
  });
}

/**
 * Go's factories as the building's floors, in the server's order, with each floor's stations and work items. A work
 * item whose factory is not among `factories` has no floor to stand on, so the building leaves it out.
 */
export function buildingFloors(factories: FactoryWire[], items: WorkItemWire[]): { floors: Factory[]; snapshots: Record<string, Snapshot> } {
  const snapshots: Record<string, Snapshot> = Object.fromEntries(factories.map((f) => [f.key, { stations: stationsOf(f), workItems: [] as WorkItem[] }]));
  for (const row of issueWorkItems(items, factories)) snapshots[row.factory]?.workItems.push(row.workItem);
  return { floors: factories, snapshots };
}
