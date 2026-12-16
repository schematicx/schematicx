import type { AgentSummary, ChatEntry, WorkItemDetail, WorkItemStatus, WorkItemSummary } from "../data/types";
import { agentName, stationTitle } from "./agents";
import type {
  AgentStatusWire,
  AgentWire,
  RunEntryWire,
  RunWire,
  WorkItemDetailResponse,
  WorkItemEventWire,
  WorkItemWire,
} from "../types";

// The page has no waiting state yet (#143), so a waiting agent shows as running.
function shownStatus(status: WorkItemWire["status"] | AgentStatusWire): WorkItemStatus {
  return status === "needs-input" || status === "waiting" ? "running" : status;
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

function startedText(startedAt: string, timeZone?: string): string {
  const parts = new Intl.DateTimeFormat("en-GB", {
    day: "numeric",
    month: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
    timeZone,
  }).formatToParts(new Date(startedAt));
  const part = (type: Intl.DateTimeFormatPartTypes) => parts.find((p) => p.type === type)?.value ?? "";
  return `${Number(part("day"))} ${MONTHS[Number(part("month")) - 1]} ${part("hour")}:${part("minute")}`;
}

function elapsedText(seconds: number): string {
  const whole = Math.max(0, Math.floor(seconds));
  const h = Math.floor(whole / 3600);
  const m = Math.floor((whole % 3600) / 60);
  const s = whole % 60;
  const two = (n: number) => String(n).padStart(2, "0");
  return h > 0 ? `${h}h ${two(m)}m` : `${m}m ${two(s)}s`;
}

/** A wire work item as the list shows it: started "3 Dec 14:20" in `timeZone` (default local), elapsed "4m 12s". */
export function toWorkItemSummary(wire: WorkItemWire, timeZone?: string): WorkItemSummary {
  const summary: WorkItemSummary = {
    id: wire.id,
    issue: wire.issue,
    title: wire.title,
    repo: wire.repo,
    station: wire.station,
    status: shownStatus(wire.status),
    started: startedText(wire.startedAt, timeZone),
  };
  if (wire.status === "running" && wire.elapsedSeconds !== undefined) {
    summary.elapsed = elapsedText(wire.elapsedSeconds);
  }
  return summary;
}

function clockText(at: string, timeZone?: string): string {
  return new Intl.DateTimeFormat("en-GB", { hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone }).format(
    new Date(at),
  );
}

function bannerOf(wire: WorkItemDetailResponse, timeZone?: string): WorkItemDetail["banner"] {
  const { run } = wire;
  const current = wire.agents.findLast((agent) => agent.station === wire.station);
  const station = current ? agentName(wire.agents, current) : stationTitle(wire.station);
  const elapsed = elapsedText(run.elapsedSeconds);
  if (wire.status === "running") {
    const body = `Started at ${clockText(run.startedAt, timeZone)}, running for ${elapsed}. Open its chat to follow along.`;
    return { title: `${station} is running`, body };
  }
  if (wire.status === "failed") return { title: `${station} failed`, body: run.failureReason ?? "" };
  const ended = run.endedAt ? clockText(run.endedAt, timeZone) : "";
  return {
    title: `${station} finished`,
    body: `Done at ${ended} after ${elapsed}. Its summary is the last message in its chat.`,
  };
}

function toChatEntry(issue: number, entry: RunEntryWire, timeZone?: string): ChatEntry {
  switch (entry.kind) {
    case "issue":
      return {
        kind: "issue",
        label: `Issue #${issue} · labelled ${entry.label} · ${clockText(entry.at, timeZone)}`,
        title: entry.title,
        body: entry.body,
      };
    case "handoff": {
      const { at, kind: _kind, ...handoff } = entry;
      return { kind: "handoff", label: `Handoff from ${entry.from} · ${clockText(at, timeZone)}`, ...handoff };
    }
    case "done": {
      const { at, kind: _kind, ...done } = entry;
      return { kind: "done", label: `Done · ${clockText(at, timeZone)}`, ...done };
    }
    case "failed":
      return { kind: "failed", label: `Failed · ${clockText(entry.at, timeZone)}`, text: entry.text };
    case "question":
    case "reply":
      return { kind: "message", text: entry.text };
    default:
      return entry;
  }
}

/** The chat of an agent's run that is not running, as given by the agent endpoint, times in `timeZone`. */
export function toAgentChat(issue: number, run: RunWire, timeZone?: string): ChatEntry[] {
  return run.entries.map((entry) => toChatEntry(issue, entry, timeZone));
}

function toAgentSummary(wire: AgentWire, timeZone?: string): AgentSummary {
  const { station, number, status, startedAt, endedAt, outcome, short } = wire;
  const agent: AgentSummary = {
    station,
    number,
    status: shownStatus(status),
    startTime: clockText(startedAt, timeZone),
    duration: endedAt ? elapsedText((Date.parse(endedAt) - Date.parse(startedAt)) / 1000) : "",
  };
  if (endedAt !== undefined) agent.endTime = clockText(endedAt, timeZone);
  if (outcome !== undefined) agent.outcome = outcome;
  if (short !== undefined) agent.short = short;
  return agent;
}

/** A wire work item with its run as its page and chat show it, times in `timeZone` (default local). */
export function toWorkItemDetail(wire: WorkItemDetailResponse, timeZone?: string): WorkItemDetail {
  const { run, agents, pr, ...item } = wire;
  const chat = run.entries.map((entry) => toChatEntry(wire.issue, entry, timeZone));
  if (wire.status === "running") chat.push({ kind: "thinking" });
  const elapsed = elapsedText(run.elapsedSeconds);
  const issue = run.entries.find((entry) => entry.kind === "issue");
  const startTime = clockText(run.startedAt, timeZone);
  const duration = wire.status === "running" ? `${elapsed} · now` : elapsed;
  // The current agent's times come from its run, which the server keeps more exactly than the agents list.
  const summaries = agents.map((agent, i) =>
    i === agents.length - 1 ? { ...toAgentSummary(agent, timeZone), startTime, duration } : toAgentSummary(agent, timeZone),
  );
  const detail: WorkItemDetail = {
    ...toWorkItemSummary(item, timeZone),
    startTime,
    banner: bannerOf(wire, timeZone),
    issueLabel: issue?.label ?? "",
    duration,
    chat,
    agents: summaries,
  };
  if (pr) detail.pr = { number: pr.number, url: pr.url };
  return detail;
}

/**
 * A work item after one event of its live stream: a new entry goes before Thinking, and Thinking shows only while
 * the item is running.
 */
export function applyWorkItemEvent(item: WorkItemDetail, event: WorkItemEventWire, timeZone?: string): WorkItemDetail {
  const said: ChatEntry[] = item.chat.filter((entry) => entry.kind !== "thinking");
  if (event.type === "entry") said.push(toChatEntry(item.issue, event.entry, timeZone));
  const status = event.type === "status" ? shownStatus(event.status) : item.status;
  const chat: ChatEntry[] = status === "running" ? [...said, { kind: "thinking" }] : said;
  return { ...item, status, chat };
}

/** A chat's work item built from GET answers and stream events, which can arrive in any order. */
export interface LiveWorkItem {
  /** undefined until the first answer, null for an unknown id. */
  item: WorkItemDetail | null | undefined;
  /** The change count `item` holds. */
  seq: number;
  /** Events not applied yet: they came before the first answer, or after a change `item` lacks. */
  pending: WorkItemEventWire[];
}

export type LiveWorkItemChange =
  | { type: "answer"; item: WorkItemDetail; seq: number }
  | { type: "not-found" }
  | { type: "event"; event: WorkItemEventWire };

export const NO_LIVE_WORK_ITEM: LiveWorkItem = { item: undefined, seq: 0, pending: [] };

// A finished or failed item that runs again starts a new run, which only an answer can show.
const startsNewRun = (item: WorkItemDetail, event: WorkItemEventWire) =>
  event.type === "status" && event.status === "running" && item.status !== "running";

// Applies the pending events that follow on from `seq` without a gap or a new run; the rest wait for an answer.
function settle(live: LiveWorkItem): LiveWorkItem {
  if (!live.item) return live;
  let { item, seq } = live;
  const pending: WorkItemEventWire[] = [];
  for (const event of [...live.pending].sort((a, b) => a.seq - b.seq)) {
    if (event.seq <= seq) continue;
    if (event.seq === seq + 1 && pending.length === 0 && !startsNewRun(item, event)) {
      item = applyWorkItemEvent(item, event);
      seq = event.seq;
    } else pending.push(event);
  }
  return { item, seq, pending };
}

/**
 * Keeps the newest state without losing a change: an answer older than what is shown is dropped, an event the shown
 * state holds is skipped, and an event after a missed one waits until an answer brings the missed one.
 */
export function reduceLiveWorkItem(live: LiveWorkItem, change: LiveWorkItemChange): LiveWorkItem {
  switch (change.type) {
    case "not-found":
      return { item: null, seq: 0, pending: [] };
    case "answer":
      if (live.item && change.seq < live.seq) return live;
      return settle({ item: change.item, seq: change.seq, pending: live.pending });
    case "event":
      if (live.item === null) return live;
      return settle({ ...live, pending: [...live.pending, change.event] });
  }
}
