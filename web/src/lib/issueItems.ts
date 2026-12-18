import type { AgentState, AgentView, FactoryWorkItem, StationInfo, WorkItem, WorkItemLink } from "../issueTypes";
import type { FactoryWire, WorkItemWire } from "../types";
import { stationTitle } from "./agents";
import type { IssueFloor } from "./issues";

function stationsOf(factory: FactoryWire): StationInfo[] {
  return factory.stations.map((s) => ({ name: s.name, title: stationTitle(s.name), agent: s.kind === "agent" }));
}

/** Go's factories as the Issues page's floors: key, name, colour and stations, in the server's order. */
export function issueFloors(factories: FactoryWire[]): IssueFloor[] {
  return factories.map((f) => ({ key: f.key, name: f.name, color: f.color, stations: stationsOf(f) }));
}

const AGENT_STATE: Record<WorkItemWire["status"], AgentState> = { running: "running", "needs-input": "waiting", done: "done", failed: "failed" };

// Go's list names only the current agent's number, so the station's earlier agents stand in as done ones; the Issues
// page reads no more of them than their count and numbers.
function currentStationAgents(wire: WorkItemWire, since: number): AgentView[] {
  const count = wire.agentNumber ?? 0;
  return Array.from({ length: count }, (_, i) => ({
    station: wire.station,
    number: i + 1,
    session: "",
    state: i + 1 === count ? AGENT_STATE[wire.status] : "done",
    startedAt: since,
  }));
}

function issueLinks(wire: WorkItemWire): WorkItemLink[] {
  if (wire.issue === 0) return [];
  return [{ tracker: "github", key: `${wire.repo}#${wire.issue}`, url: `https://github.com/${wire.repo}/issues/${wire.issue}` }];
}

// Go's id is the work item's floor ref (C-42). Go sends no sub-issues, spec PR or held blockers in its list, so those
// stay empty.
function toWorkItem(wire: WorkItemWire, factory: FactoryWire | undefined): WorkItem {
  const workItem: WorkItem = {
    id: wire.id,
    ref: wire.id,
    links: issueLinks(wire),
    title: wire.title,
    repo: wire.repo,
    route: factory?.stations.map((s) => s.name) ?? [],
    currentStation: wire.station,
    currentTitle: stationTitle(wire.station),
    status: wire.status,
    since: Date.parse(wire.startedAt),
    stations: {},
    agents: currentStationAgents(wire, Date.parse(wire.startedAt)),
    pullRequests: wire.pr ? [{ number: wire.pr.number, title: "", url: wire.pr.url, merged: wire.pr.merged === true, spec: false }] : [],
    subIssues: [],
  };
  if (wire.issue !== 0) workItem.number = wire.issue;
  if (wire.status === "needs-input") workItem.waitingOn = wire.waitingOn ?? "person";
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
