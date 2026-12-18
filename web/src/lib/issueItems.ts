import type { FactoryWorkItem, StationInfo, WorkItem } from "../issueTypes";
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

// Go sends no agents, tracker links, sub-issues, fail reason or held blockers in its list, so those stay empty.
function toWorkItem(wire: WorkItemWire, factory: FactoryWire | undefined): WorkItem {
  const workItem: WorkItem = {
    id: wire.id,
    ref: wire.issue !== 0 ? `#${wire.issue}` : "",
    links: [],
    title: wire.title,
    repo: wire.repo,
    route: factory?.stations.map((s) => s.name) ?? [],
    currentStation: wire.station,
    currentTitle: stationTitle(wire.station),
    status: wire.status,
    since: Date.parse(wire.startedAt),
    stations: {},
    agents: [],
    pullRequests: wire.pr ? [{ number: wire.pr.number, title: "", url: wire.pr.url, merged: wire.pr.merged === true, spec: false }] : [],
    subIssues: [],
  };
  if (wire.issue !== 0) workItem.number = wire.issue;
  if (wire.status === "needs-input") workItem.waitingOn = wire.waitingOn ?? "person";
  if (wire.waitingPr !== undefined) workItem.waitingPr = wire.waitingPr;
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
