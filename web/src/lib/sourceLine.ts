import type { StationInfo, WorkItem } from "../issueTypes";
import { cleanText, NO_REPO } from "./text";

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/**
 * Where a work item came from: the issue or ticket key, then the source and, when known, who opened it and on which day. For a
 * work item without an issue the key is its entry station and the source "Run".
 */
export interface SourceLine {
  key: string;
  parts: string[];
}

/** A day as the source line shows it, such as "3 Nov". */
function openedDay(at: number): string {
  const day = new Date(at);
  return `${day.getDate()} ${MONTHS[day.getMonth()]}`;
}

type Source = Pick<WorkItem, "repo" | "number" | "openedBy" | "openedAt"> & Partial<Pick<WorkItem, "links" | "currentStation" | "currentTitle" | "agents">>;

// The station of the first agent, else the current one: a work item that has not run yet is still at its entry station.
function entryTitle(workItem: Source, stations: Pick<StationInfo, "name" | "title">[]): string {
  const first = [...(workItem.agents ?? [])].sort((a, b) => a.startedAt - b.startedAt)[0]?.station ?? workItem.currentStation ?? "";
  const title = stations.find((s) => s.name === first)?.title ?? (first === workItem.currentStation ? workItem.currentTitle : undefined) ?? first;
  return cleanText(title);
}

export function sourceLine(workItem: Source, stations: Pick<StationInfo, "name" | "title">[] = []): SourceLine {
  const author = typeof workItem.openedBy === "string" ? cleanText(workItem.openedBy) : "";
  const at = workItem.openedAt;
  const day = typeof at === "number" && Number.isFinite(at) ? openedDay(at) : "";
  const by = (verb: string) => (author !== "" && day !== "" ? [`${verb} by ${author} on ${day}`] : []);
  // A work item from a Jira or Linear ticket names the ticket as a GitHub one names its issue.
  const ticket = workItem.links?.find((link) => link.tracker === "jira" || link.tracker === "linear");
  if (ticket !== undefined) return { key: cleanText(ticket.key), parts: [ticket.tracker === "jira" ? "Jira" : "Linear", ...by("opened")] };
  if (workItem.repo === "") return { key: entryTitle(workItem, stations), parts: [NO_REPO, ...by("started")] };
  if (workItem.number === undefined) return { key: entryTitle(workItem, stations), parts: ["Run", ...by("started")] };
  return { key: `${cleanText(workItem.repo)}#${workItem.number}`, parts: ["GitHub", ...by("opened")] };
}

export function sourceText(line: SourceLine): string {
  return [line.key, ...line.parts].join(" · ");
}
