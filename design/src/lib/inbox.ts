import type { StationInfo, WorkItem } from "../types";
import { agentName, currentAgentLabel, findAgent } from "./agents";
import { cleanText } from "./text";
import { searchKeys } from "./workItemLabel";

/** A work item tagged with the key of the factory it belongs to, and that factory's stations when known. */
export interface FactoryWorkItem {
  factory: string;
  workItem: WorkItem;
  stations?: StationInfo[];
}

export interface InboxItem {
  factory: string;
  workItem: WorkItem;
  line: string;
  stations: StationInfo[];
}

// A spawned agent asks from its own station while the work item stays at its spawner's, which keeps running.
function spawnedAsker(workItem: WorkItem, stations: StationInfo[]): string | undefined {
  if (workItem.waitingOn !== "person" || workItem.stations[workItem.currentStation]?.state === "waiting") return undefined;
  const station = workItem.route.find((name) => name !== workItem.currentStation && workItem.stations[name]?.state === "waiting");
  const agent = station === undefined ? undefined : findAgent(workItem, station, null);
  if (station === undefined || agent === undefined) return undefined;
  return agentName(workItem, station, cleanText(stations.find((s) => s.name === station)?.title ?? station), agent.number);
}

function lineOf(workItem: WorkItem, stations: StationInfo[]): string {
  const title = cleanText(workItem.title);
  if (workItem.status === "failed") return `${title} stopped at ${currentAgentLabel(workItem)}.`;
  if (workItem.status === "held") return `${title} is blocked: ${cleanText(workItem.heldReason ?? "")}.`;
  const asker = spawnedAsker(workItem, stations);
  return asker === undefined ? `${title} is waiting for your answer.` : `${title} is waiting for your answer to ${asker}.`;
}

export const waitsForPerson = (workItem: WorkItem) =>
  workItem.status === "needs-input" || workItem.status === "failed" || (workItem.status === "held" && workItem.heldReason !== undefined);

/** Work items of every factory waiting for the person, newest wait first; derived from the snapshots so nothing can go stale. */
export function inboxItems(workItems: FactoryWorkItem[], query = ""): InboxItem[] {
  const needle = query.trim().toLowerCase();
  const matches = ({ workItem, line }: InboxItem) =>
    [...searchKeys(workItem), cleanText(workItem.title), line].join("\n").toLowerCase().includes(needle);
  return workItems
    .filter(({ workItem }) => waitsForPerson(workItem))
    .map(({ factory, workItem, stations }) => ({ factory, workItem, line: lineOf(workItem, stations ?? []), stations: stations ?? [] }))
    .filter(matches)
    .sort((a, b) => b.workItem.since - a.workItem.since || (b.workItem.number ?? 0) - (a.workItem.number ?? 0));
}
