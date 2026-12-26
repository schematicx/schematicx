import type { FactoryWorkItem, StationInfo, WorkItem } from "../issueTypes";
import { currentAgentLabel, ownAgentName, workItemAgent } from "./agents";
import { githubWaitTitle } from "./banner";
import { issueReason } from "./issues";
import { cleanText } from "./text";
import { searchKeys } from "./workItemLabel";

export type { FactoryWorkItem };

export interface InboxItem {
  factory: string;
  workItem: WorkItem;
  /** The row's second line: who asks and why, `<station> · <reason>`. */
  line: string;
}

// A spawned agent asks from its own station while the work item stays at its spawner's, which keeps running.
function spawnedAsker(workItem: WorkItem, stations: StationInfo[]): string | undefined {
  if (workItem.waitingOn !== "person" || workItem.stations[workItem.currentStation]?.state === "waiting") return undefined;
  const station = workItem.route.find((name) => name !== workItem.currentStation && workItem.stations[name]?.state === "waiting");
  const agent = station === undefined ? undefined : workItemAgent(workItem, station, null);
  if (station === undefined || agent === undefined) return undefined;
  return ownAgentName(workItem, station, cleanText(stations.find((s) => s.name === station)?.title ?? station), agent.number);
}

function reasonOf(workItem: WorkItem): string {
  if (workItem.status === "held") return cleanText(workItem.heldReason ?? "");
  if (workItem.status === "needs-input" && workItem.waitingOn === "github" && workItem.waitingFor !== undefined && workItem.waitingPr !== undefined) {
    return githubWaitTitle(workItem.waitingFor, workItem.waitingPr);
  }
  return issueReason(workItem);
}

function lineOf(workItem: WorkItem, stations: StationInfo[]): string {
  const asker = spawnedAsker(workItem, stations);
  if (asker !== undefined) return `${asker} · Waiting for your reply`;
  const who = currentAgentLabel(workItem);
  const reason = reasonOf(workItem);
  return reason === "" ? who : `${who} · ${reason}`;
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
    .map(({ factory, workItem, stations = [] }) => ({ factory, workItem, line: lineOf(workItem, stations) }))
    .filter(matches)
    .sort((a, b) => b.workItem.since - a.workItem.since || (b.workItem.number ?? 0) - (a.workItem.number ?? 0));
}
