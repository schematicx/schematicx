import type { AgentStatus, AgentSummary, ChatEntry, ToolCall, WorkItemDetail, WorkItemStatus, WorkItemSummary } from "../data/types";
import { bannerOf } from "./banner";
import { providerLine } from "./provider";
import { branchUpdatedText, NO_ANSWER_TEXT, skippedText, unreportedText } from "./text";
import { clockText, elapsedText } from "./time";
import type {
  AgentRefWire,
  AgentStatusWire,
  AgentWire,
  RunEntryWire,
  RunWire,
  WorkItemDetailResponse,
  WorkItemEventWire,
  WorkItemWire,
} from "../types";

function shownStatus(status: WorkItemWire["status"] | AgentStatusWire): WorkItemStatus;
function shownStatus(status: WorkItemWire["status"] | AgentStatusWire | "queued"): AgentStatus;
function shownStatus(status: WorkItemWire["status"] | AgentStatusWire | "queued"): AgentStatus {
  return status === "needs-input" ? "waiting" : status;
}

const EVENT_VERBS = {
  merged: "Merged", approved: "Approved", replied: "Replied on",
  changes_requested: "Changes requested on", threads_open: "Review threads to answer on",
  conflict: "Conflicts with its base on",
  settled: "GitHub finished the checks on",
  closed: "Closed",
} as const;

const ISSUE_UPDATED_TEXT = "Issue text updated from GitHub";

const SESSION_NOT_RESUMED_TEXT = "Could not resume the last session; attempting a fresh start";
const NO_SUB_TASKS_TEXT = "The tracker cannot create sub-tasks";

const SUBISSUE_VERBS = {
  planned: "Planned",
  started: "Started",
  merged: "Merged",
  failed: "Failed",
  skipped: "Skipped",
  unlinked: "Created without a parent link",
} as const;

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

/** A wire work item as the list shows it: started "3 Dec 14:20" in `timeZone` (default local), elapsed "4m 12s". */
export function toWorkItemSummary(wire: WorkItemWire, timeZone?: string): WorkItemSummary {
  const summary: WorkItemSummary = {
    id: wire.id,
    issue: wire.issue,
    factory: wire.factory,
    title: wire.title,
    repo: wire.repo,
    station: wire.station,
    status: shownStatus(wire.status),
    started: startedText(wire.startedAt, timeZone),
    startedAt: wire.startedAt,
  };
  if (wire.scheduledBy !== undefined) summary.scheduledBy = wire.scheduledBy;
  if (wire.waitingFor !== undefined && wire.waitingFor !== "mcp_sign_in") summary.waitingFor = wire.waitingFor;
  if (wire.waitingPr !== undefined) summary.waitingPr = wire.waitingPr;
  if (wire.status === "running" && wire.elapsedSeconds !== undefined) {
    summary.elapsed = elapsedText(wire.elapsedSeconds);
  }
  return summary;
}

function signInNeededText(server: string | undefined): string {
  return server === undefined
    ? "Waiting for a sign-in to an MCP server"
    : `Waiting for a sign-in to MCP server ${server}: run schematicx mcp connect ${server}`;
}

function signedInText(server: string | undefined): string {
  return server === undefined ? "Signed in to an MCP server" : `Signed in to MCP server ${server}`;
}

/** The opening entry's label; a work item without a GitHub issue has issue 0 and, started by hand, no label. */
function issueEntryLabel(issue: number, label: string, clock: string): string {
  const parts = issue > 0 ? [`Issue #${issue}`] : ["Started"];
  if (label !== "") parts.push(`labelled ${label}`);
  return [...parts, clock].join(" · ");
}

function toChatEntry(issue: number, entry: RunEntryWire, timeZone?: string): ChatEntry | ChatEntry[] {
  switch (entry.kind) {
    case "issue":
      return {
        kind: "issue",
        label: issueEntryLabel(issue, entry.label, clockText(entry.at, timeZone)),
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
      return { kind: "message", text: entry.text };
    case "reply":
      return { kind: "reply", text: entry.text };
    case "event": {
      const { at, kind, ...event } = entry;
      const text =
        entry.event === "issue_updated"
          ? ISSUE_UPDATED_TEXT
          : entry.event === "session_not_resumed"
            ? SESSION_NOT_RESUMED_TEXT
          : entry.event === "no_sub_tasks"
            ? NO_SUB_TASKS_TEXT
          : entry.event === "skipped"
            ? skippedText(entry.station ?? "the station")
          : entry.event === "branch_updated"
            ? branchUpdatedText(entry.pr)
          : entry.event === "sign_in_needed"
            ? signInNeededText(entry.server)
          : entry.event === "signed_in"
            ? signedInText(entry.server)
          : entry.event === "settled" && entry.unreported === true
            ? unreportedText(entry.pr)
            : `${EVENT_VERBS[entry.event]} ${entry.pr === undefined ? "the PR" : `PR #${entry.pr}`}`;
      return { kind, ...event, text, label: clockText(at, timeZone) };
    }
    case "subissue": {
      const { at, kind, ...subissue } = entry;
      const text = `${SUBISSUE_VERBS[entry.action]} #${entry.number} ${entry.title}`;
      return { kind, ...subissue, text, label: clockText(at, timeZone) };
    }
    case "comment":
      return [
        { kind: "tools", tools: [{ name: `Commented on PR #${entry.pr}`, arg: "", detail: "", state: "ok" }] },
        { kind: "message", text: entry.text },
      ];
    case "message":
    case "report":
    case "tools":
      return entry;
  }
}

/** A run's entries as its chat shows them, after a line naming the provider for a codex run. */
function runChat(issue: number, run: RunWire, timeZone?: string): ChatEntry[] {
  const chat = run.entries.flatMap((entry) => toChatEntry(issue, entry, timeZone));
  const line = providerLine(run);
  return line === undefined ? chat : [{ kind: "provider", text: line }, ...chat];
}

/** The chat of an agent's run that is not running, as given by the agent endpoint, times in `timeZone`. */
export function toAgentChat(issue: number, run: RunWire, timeZone?: string): ChatEntry[] {
  return runChat(issue, run, timeZone);
}

function toAgentSummary(wire: AgentWire, timeZone?: string): AgentSummary {
  const { station, number, status, startedAt, endedAt, outcome, short, parent, title, provider } = wire;
  const agent: AgentSummary = {
    station,
    number,
    status: shownStatus(status),
    startTime: clockText(startedAt, timeZone),
    duration: endedAt ? elapsedText((Date.parse(endedAt) - Date.parse(startedAt)) / 1000) : "",
    provider,
  };
  if (endedAt !== undefined) agent.endTime = clockText(endedAt, timeZone);
  if (outcome !== undefined) agent.outcome = outcome;
  if (short !== undefined) agent.short = short;
  if (parent !== undefined) agent.parent = { station: parent.station, number: parent.number };
  if (title !== undefined) agent.title = title;
  return agent;
}

/** A wire work item with its run as its page and chat show it, times in `timeZone` (default local). */
export function toWorkItemDetail(wire: WorkItemDetailResponse, timeZone?: string): WorkItemDetail {
  const { run, agents, pr, ...item } = wire;
  const chat = runChat(wire.issue, run, timeZone);
  if (wire.status === "running") chat.push({ kind: "thinking" });
  const elapsed = elapsedText(run.elapsedSeconds);
  const issue = run.entries.find((entry) => entry.kind === "issue");
  const startTime = clockText(run.startedAt, timeZone);
  const duration = wire.status === "running" || wire.status === "needs-input" ? `${elapsed} · now` : elapsed;
  // The current agent's times come from its run, which the server keeps more exactly than the agents list.
  const current = agents.findLastIndex((agent) => !agent.parent);
  const summaries = agents.map((agent, i) =>
    i === current ? { ...toAgentSummary(agent, timeZone), startTime, duration } : toAgentSummary(agent, timeZone),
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
  if (wire.status === "needs-input" && wire.waitingOn === "github") detail.waitingOnGitHub = true;
  return detail;
}

/** The chat with `entry` added, or put in the place of the tools entry of the same seq, whose calls it answers. */
function withEntry(chat: ChatEntry[], issue: number, entry: RunEntryWire, timeZone?: string): ChatEntry[] {
  const added = [toChatEntry(issue, entry, timeZone)].flat();
  const seq = entry.kind === "tools" ? entry.seq : undefined;
  const at = seq === undefined ? -1 : chat.findIndex((shown) => shown.kind === "tools" && shown.seq === seq);
  return at < 0 ? [...chat, ...added] : chat.toSpliced(at, 1, ...added);
}

/** The chat as a run of `status` shows it: its calls without an answer are running only while the run is. */
function withRunStatus(chat: ChatEntry[], status: AgentStatus): ChatEntry[] {
  const shown = (tool: ToolCall): ToolCall =>
    tool.state !== "running" && tool.state !== "unanswered"
      ? tool
      : status === "running"
        ? { ...tool, state: "running", detail: "" }
        : { ...tool, state: "unanswered", detail: NO_ANSWER_TEXT };
  return chat.map((entry) => (entry.kind === "tools" ? { ...entry, tools: entry.tools.map(shown) } : entry));
}

/**
 * A work item after one event of its live stream: a new entry goes before Thinking, an answered tools entry takes the
 * place of the one it answers, and Thinking shows only while the item is running, not while it waits for the person's
 * reply.
 */
export function applyWorkItemEvent(item: WorkItemDetail, event: WorkItemEventWire, timeZone?: string): WorkItemDetail {
  if (event.type !== "moved" && event.agent) return applySpawnEvent(item, event, event.agent);
  const shown: ChatEntry[] = item.chat.filter((entry) => entry.kind !== "thinking");
  const status = event.type === "status" ? shownStatus(event.status) : item.status;
  const said =
    event.type === "entry" ? withEntry(shown, item.issue, event.entry, timeZone)
    : event.type === "status" ? withRunStatus(shown, status)
    : withRunStatus(shown, "done");
  const chat: ChatEntry[] = status === "running" ? [...said, { kind: "thinking" }] : said;
  const next: WorkItemDetail = { ...item, status, chat };
  // Only a question to the person waits right after the question; every other wait, after a done or event entry, is a
  // hold on GitHub.
  if (event.type === "status") {
    if (status === "waiting" && said.at(-1)?.kind !== "message") next.waitingOnGitHub = true;
    else delete next.waitingOnGitHub;
  }
  return next;
}

/**
 * A spawned agent's event leaves the main line's chat and status as they are. It gives that agent a new summary, with
 * the new status for a status event, so a chat showing the agent knows to read its entries again.
 */
function applySpawnEvent(item: WorkItemDetail, event: WorkItemEventWire, agent: AgentRefWire): WorkItemDetail {
  const agents = item.agents.map((a) => {
    if (a.parent === undefined || a.station !== agent.station || a.number !== agent.number) return a;
    return event.type === "status" ? { ...a, status: shownStatus(event.status) } : { ...a };
  });
  return { ...item, agents };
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

// After a done entry or a failure the item goes on in a new run; a wait for the person or for spawned agents ends in the
// same run. An issue entry opens a run at each start. Only an answer says which run is shown.
const startsRun = (item: WorkItemDetail, event: WorkItemEventWire) => {
  if (event.type === "moved" || event.agent) return false;
  if (event.type === "entry") return event.entry.kind === "issue";
  if (event.status !== "running") return false;
  return item.status === "done" || item.status === "failed" || item.chat.some((entry) => entry.kind === "done");
};

// Applies the pending events that follow on from `seq` without a gap or a run's start; the rest wait for an answer.
function settle(live: LiveWorkItem): LiveWorkItem {
  if (!live.item) return live;
  let { item, seq } = live;
  const pending: WorkItemEventWire[] = [];
  for (const event of [...live.pending].sort((a, b) => a.seq - b.seq)) {
    if (event.seq <= seq) continue;
    if (event.seq === seq + 1 && pending.length === 0 && !startsRun(item, event)) {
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
