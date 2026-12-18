import type { WorkItemWire } from "../types";
import { WAITED_FOR } from "./pullRequests";

export interface InboxRow {
  workItem: WorkItemWire;
  /** What the work item waits for the person to do, as one sentence. */
  line: string;
  /** When the work item's current station started, in epoch ms; the row's age counts from it. */
  since: number;
}

// Go has no "held" status: a work item held at a wait station keeps its status and sets `waitingFor`.
const waitsForPerson = (workItem: WorkItemWire) =>
  workItem.status === "needs-input" || workItem.status === "failed" || workItem.waitingFor !== undefined;

function lineOf({ title, status, station, waitingFor }: WorkItemWire): string {
  if (status === "failed") return `${title} stopped at ${station}.`;
  if (waitingFor !== undefined) return `${title} is waiting for ${WAITED_FOR[waitingFor]}.`;
  return `${title} is waiting for your answer.`;
}

/** The work items of every factory waiting for the person, newest `startedAt` first, then issue number descending. */
export function inboxRows(items: WorkItemWire[]): InboxRow[] {
  return items
    .filter(waitsForPerson)
    .map((workItem) => ({ workItem, line: lineOf(workItem), since: Date.parse(workItem.startedAt) }))
    .sort((a, b) => b.since - a.since || b.workItem.issue - a.workItem.issue);
}
